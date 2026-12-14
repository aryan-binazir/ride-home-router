package server

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/aryan-binazir/ride-home-router/internal/access/accesstest"
	"github.com/aryan-binazir/ride-home-router/internal/postgres/postgrestest"
	"github.com/jackc/pgx/v5"
)

func TestRouteActivityAdminHistory(t *testing.T) {
	const endpoint = "/api/v1/settings/route-activity"
	db := postgrestest.DatabaseURL(t)
	f := accesstest.New(t)
	admin := f.Admin()
	f.User("member", []string{"member@example.test"}, nil)
	f.Session("member_session", "member", "active")
	member := f.Token("member", "member_session")
	_, base := startAccessServer(t, db, f)
	client := accessHTTP{t, &http.Client{Timeout: 10 * time.Second}}
	status, _, _ := client.request(base, "POST", "/api/v1/access", admin, `{"email":"member@example.test"}`, "", nil)
	if status != http.StatusOK {
		t.Fatalf("approve member: %d", status)
	}
	for _, user := range []string{member, admin} {
		status, body, _ := client.request(base, "GET", "/settings", user, "", "", nil)
		if status != http.StatusOK || strings.Contains(body, `aria-controls="activity"`) != (user == admin) {
			t.Fatalf("unexpected Activity visibility for admin=%v, status=%d", user == admin, status)
		}
	}
	status, body, headers := client.request(base, "GET", endpoint, member, "", "", nil)
	assertAccessDenied(t, status, body, headers, http.StatusForbidden, "GET")
	get := func(query string, want int) string {
		t.Helper()
		status, body, headers := client.request(base, "GET", endpoint+query, admin, "", "", map[string]string{"HX-Request": "true"})
		if status != want || headers.Get("Cache-Control") != "no-store" {
			t.Fatalf("activity %s: status=%d cache=%q", query, status, headers.Get("Cache-Control"))
		}
		return body
	}
	if !strings.Contains(get("", 200), "No route calculations yet.") {
		t.Fatal("missing empty state")
	}
	get("?before=invalid", 400)

	conn, err := pgx.Connect(t.Context(), db)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	// The 14th day contains both occurrences of 1:30 AM when clocks fall back.
	_, err = conn.Exec(t.Context(), `
		INSERT INTO route_calculations (calculated_at)
		SELECT '2024-11-03 12:00+00'::timestamptz + n * interval '1 day' FROM generate_series(1,13) AS n;
		INSERT INTO route_calculations VALUES ('2024-11-03 06:30+00'), ('2024-11-03 05:30+00'),
			('2024-11-03 04:00+00'), ('2024-11-03 03:59+00')`)
	if err != nil {
		t.Fatal(err)
	}
	page := get("", 200)
	if strings.Count(page, "<details") != 14 || strings.Count(page, "<time ") != 16 ||
		!strings.Contains(page, "3 calculations") || !strings.Contains(page, "?before=2024-11-03") {
		t.Fatalf("expected 14 complete days and an older page: %s", page)
	}
	standard, daylight := strings.Index(page, "1:30:00 AM EST"), strings.Index(page, "1:30:00 AM EDT")
	if standard < 0 || daylight <= standard {
		t.Fatal("repeated local hour missing or out of order")
	}
	older := get("?before=2024-11-03", 200)
	if strings.Count(older, "<time ") != 1 || !strings.Contains(older, "11:59 PM") || strings.Contains(older, "Show older days") {
		t.Fatalf("unexpected final page: %s", older)
	}
}
