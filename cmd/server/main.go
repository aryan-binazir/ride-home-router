package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	_ "time/tzdata" // Pacific-time month boundaries must work on images without zoneinfo.

	"github.com/aryan-binazir/ride-home-router/internal/access"
	"github.com/aryan-binazir/ride-home-router/internal/database"
	"github.com/aryan-binazir/ride-home-router/internal/routefeedback"
	"github.com/aryan-binazir/ride-home-router/internal/server"

	"github.com/jackc/pgx/v5"
)

const (
	defaultPort           = "8080"
	serverShutdownTimeout = 20 * time.Second
)

type options struct {
	Addr         string
	AllowedHosts []string
	DatabaseURL  string
}

type applicationServer interface {
	Start() (string, error)
	Errors() <-chan error
	Shutdown(context.Context) error
}

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	if err := run(os.Args[1:]); err != nil {
		slog.Error("Fatal error", "error", fmt.Sprint(err))
		os.Exit(1)
	}
}

func run(args []string) error {
	opts, err := parseArgs(args)
	if err != nil {
		return err
	}

	routefeedback.SetTrustCFAccessHeader(os.Getenv("TRUST_CF_ACCESS_HEADER") == "true")
	shutdown := make(chan os.Signal, 1)
	signal.Notify(shutdown, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(shutdown)

	srv, err := server.New(context.Background(), server.Config{
		CredentialEncryptionKey:         os.Getenv("CREDENTIAL_ENCRYPTION_KEY"),
		CredentialEncryptionPreviousKey: os.Getenv("CREDENTIAL_ENCRYPTION_PREVIOUS_KEY"),
		DataEncryptionKey:               os.Getenv("DATA_ENCRYPTION_KEY"),
		DataEncryptionPreviousKey:       os.Getenv("DATA_ENCRYPTION_PREVIOUS_KEY"),
		Auth: access.Config{
			SecretKey:         os.Getenv("CLERK_SECRET_KEY"),
			PublishableKey:    os.Getenv("CLERK_PUBLISHABLE_KEY"),
			JWTKey:            os.Getenv("CLERK_JWT_KEY"),
			AuthorizedParties: os.Getenv("CLERK_AUTHORIZED_PARTIES"),
			AdminEmails:       os.Getenv("ADMIN_EMAILS"),
		},
		Addr:            opts.Addr,
		AllowedHosts:    opts.AllowedHosts,
		DatabaseURL:     opts.DatabaseURL,
		RoutingEngine:   os.Getenv("ROUTING_ENGINE"),
		GoogleUsageSeed: googleUsageSeed(os.Getenv("GOOGLE_USAGE_SEED"), time.Now()),
	})
	if err != nil {
		return fmt.Errorf("failed to create server: %w", err)
	}

	return serve(srv, shutdown)
}

func serve(srv applicationServer, shutdown <-chan os.Signal) error {
	actualAddr, err := srv.Start()
	if err != nil {
		return fmt.Errorf("failed to start server: %w", err)
	}
	slog.Info("Ride Home Router listening", "url", "http://"+actualAddr)

	var serveErr error
	select {
	case sig := <-shutdown:
		slog.Info("Received signal, starting graceful shutdown", "signal", fmt.Sprint(sig))
	case err := <-srv.Errors():
		serveErr = fmt.Errorf("server stopped unexpectedly: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), serverShutdownTimeout)
	defer cancel()

	shutdownErr := srv.Shutdown(ctx)
	if serveErr == nil {
		select {
		case err := <-srv.Errors():
			serveErr = fmt.Errorf("server stopped unexpectedly: %w", err)
		default:
		}
	}
	if shutdownErr != nil {
		shutdownErr = fmt.Errorf("could not gracefully shutdown the server: %w", shutdownErr)
	}
	if err := errors.Join(serveErr, shutdownErr); err != nil {
		return err
	}

	slog.Info("Server stopped")
	return nil
}

func parseArgs(args []string) (options, error) {
	flags := flag.NewFlagSet("server", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	addr := flags.String("addr", "", "listen address (default 127.0.0.1:$PORT, falling back to 127.0.0.1:"+defaultPort+")")
	allowedHosts := flags.String("allowed-hosts", "", "comma-separated public hostnames forwarded in Host/Origin by the tunnel or proxy in front of this server")
	if err := flags.Parse(args); err != nil {
		return options{}, err
	}
	if flags.NArg() != 0 {
		return options{}, errors.New("usage: server [--addr address] [--allowed-hosts host,...]")
	}

	opts := options{
		Addr:        *addr,
		DatabaseURL: os.Getenv("DATABASE_URL"),
	}
	if opts.DatabaseURL == "" {
		return options{}, errors.New("DATABASE_URL is required (Postgres connection string)")
	}
	if opts.Addr == "" {
		port := os.Getenv("PORT")
		if port == "" {
			port = defaultPort
		}
		opts.Addr = net.JoinHostPort("127.0.0.1", port)
	}
	for host := range strings.SplitSeq(*allowedHosts, ",") {
		host = strings.TrimSpace(host)
		if host == "" {
			continue
		}
		if !isBareHostnameOrIP(host) {
			return options{}, fmt.Errorf("--allowed-hosts entry %q must be a bare hostname or IP without scheme, port, or path; the listener port and the scheme default are matched automatically", host)
		}
		opts.AllowedHosts = append(opts.AllowedHosts, host)
	}

	host, _, err := net.SplitHostPort(opts.Addr)
	if err != nil {
		return options{}, fmt.Errorf("invalid --addr %q: %w", opts.Addr, err)
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	loopback := host == "localhost" || (ip != nil && ip.IsLoopback())
	if !loopback && len(opts.AllowedHosts) == 0 {
		return options{}, fmt.Errorf(
			"refusing to bind server to non-loopback address %q without --allowed-hosts naming the public hostname(s) it is reached by",
			opts.Addr,
		)
	}
	config, err := pgx.ParseConfig(opts.DatabaseURL)
	if err != nil {
		return options{}, errors.New("DATABASE_URL is not a valid Postgres connection string")
	}
	insecure := config.TLSConfig == nil
	for _, fallback := range config.Fallbacks {
		insecure = insecure || fallback.TLSConfig == nil
	}
	if !loopback && insecure {
		slog.Warn("Database connection permits unencrypted transport on a public listener")
	}
	return opts, nil
}

var hostnamePattern = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?)*$`)

func isBareHostnameOrIP(host string) bool {
	if hostnamePattern.MatchString(host) {
		return true
	}
	if inner, ok := strings.CutPrefix(host, "["); ok {
		inner, ok = strings.CutSuffix(inner, "]")
		return ok && net.ParseIP(inner) != nil && strings.Contains(inner, ":")
	}
	return net.ParseIP(host) != nil && !strings.Contains(host, ":")
}

var googleFreeUsageBillingLocation = mustLoadLocation("America/Los_Angeles")

func mustLoadLocation(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return loc
}

func googleUsageSeed(value string, now time.Time) map[database.UsageSKU]int {
	seeds := map[database.UsageSKU]int{}
	month := now.In(googleFreeUsageBillingLocation).Format("2006-01")
	for entry := range strings.SplitSeq(value, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		sku, rest, ok := strings.Cut(entry, "=")
		if !ok {
			slog.Warn("GOOGLE_USAGE_SEED entry ignored: expected sku=YYYY-MM:count")
			continue
		}
		seedMonth, count, ok := strings.Cut(rest, ":")
		n, err := strconv.Atoi(strings.TrimSpace(count))
		if !ok || err != nil || n < 0 {
			slog.Warn("GOOGLE_USAGE_SEED entry ignored: expected sku=YYYY-MM:count")
			continue
		}
		if strings.TrimSpace(seedMonth) != month {
			slog.Info("GOOGLE_USAGE_SEED entry ignored", "seed_month", strings.TrimSpace(seedMonth), "month", month)
			continue
		}
		name := database.UsageSKU(strings.ToLower(strings.TrimSpace(sku)))
		switch name {
		case database.UsageSKURouteMatrix, database.UsageSKURoutes, database.UsageSKUGeocoding, database.UsageSKUAutocomplete:
			seeds[name] = n
		default:
			slog.Warn("GOOGLE_USAGE_SEED entry ignored: unknown sku")
		}
	}
	return seeds
}
