package migrations_test

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"io/fs"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/aryan-binazir/ride-home-router/internal/postgres/postgrestest"
	"github.com/aryan-binazir/ride-home-router/migrations"

	"github.com/golang-migrate/migrate/v4"
	migratedatabase "github.com/golang-migrate/migrate/v4/database"
	migratepgx "github.com/golang-migrate/migrate/v4/database/pgx/v5"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

//go:embed *.sql
var migrationFiles embed.FS

func TestLatestVersionMatchesNewestEmbeddedMigration(t *testing.T) {
	version, err := migrations.LatestVersion()
	if err != nil {
		t.Fatalf("LatestVersion() error = %v", err)
	}
	if version != 20261214030000 {
		t.Fatalf("LatestVersion() = %d, want 20261214030000", version)
	}
}

func TestEmbeddedMigrationsArePairedAndParseable(t *testing.T) {
	entries, err := fs.ReadDir(migrationFiles, ".")
	if err != nil {
		t.Fatalf("read embedded migrations: %v", err)
	}
	filename := regexp.MustCompile(`^([0-9]+_[a-z0-9_]+)\.(up|down)\.sql$`)
	directions := make(map[string]map[string]bool)
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		matches := filename.FindStringSubmatch(entry.Name())
		if matches == nil {
			t.Errorf("migration filename %q is not parseable", entry.Name())
			continue
		}
		if directions[matches[1]] == nil {
			directions[matches[1]] = make(map[string]bool)
		}
		directions[matches[1]][matches[2]] = true
	}
	if len(directions) == 0 {
		t.Fatal("no embedded migrations found")
	}
	for migration, found := range directions {
		if !found["up"] || !found["down"] {
			t.Errorf("migration %s directions = %v, want paired up and down", migration, found)
		}
	}
}

func TestDisabledDownMigrationsContainNoExecutableSQL(t *testing.T) {
	entries, err := fs.ReadDir(migrationFiles, ".")
	if err != nil {
		t.Fatalf("read embedded migrations: %v", err)
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".down.sql") {
			continue
		}
		body, err := fs.ReadFile(migrationFiles, entry.Name())
		if err != nil {
			t.Fatalf("read %s: %v", entry.Name(), err)
		}
		if !strings.Contains(string(body), "ride-home-router: down migration disabled") {
			continue
		}
		for line := range strings.SplitSeq(string(body), "\n") {
			line = strings.TrimSpace(line)
			if line != "" && !strings.HasPrefix(line, "--") {
				t.Errorf("disabled down migration %s contains executable SQL: %q", entry.Name(), line)
			}
		}
	}
}

func TestVersionReportsLatestCleanMigration(t *testing.T) {
	databaseURL := postgrestest.DatabaseURL(t)

	version, dirty, err := migrations.Version(t.Context(), databaseURL)
	if err != nil {
		t.Fatalf("Version() error = %v", err)
	}
	if version != 20261214030000 || dirty {
		t.Fatalf("Version() = (%d, %t), want (20261214030000, false)", version, dirty)
	}
}

func TestVersionDoesNotCreateMigrationState(t *testing.T) {
	databaseURL := postgrestest.UnmigratedDatabase(t)

	version, dirty, err := migrations.Version(t.Context(), databaseURL)
	if err != nil {
		t.Fatalf("Version() error = %v", err)
	}
	if version != 0 || dirty {
		t.Fatalf("Version() = (%d, %t), want (0, false)", version, dirty)
	}

	connection, err := pgx.Connect(t.Context(), databaseURL)
	if err != nil {
		t.Fatalf("connect after Version: %v", err)
	}
	defer func() {
		if err := connection.Close(context.Background()); err != nil {
			t.Errorf("close Version inspection connection: %v", err)
		}
	}()
	var migrationTable bool
	if err := connection.QueryRow(t.Context(), "SELECT to_regclass(current_schema() || '.schema_migrations') IS NOT NULL").Scan(&migrationTable); err != nil {
		t.Fatalf("inspect schema after Version: %v", err)
	}
	if migrationTable {
		t.Fatal("Version() created schema_migrations, want read-only inspection")
	}
}

func TestVersionRejectsMissingCurrentSchema(t *testing.T) {
	databaseURL := postgrestest.UnmigratedDatabase(t)
	parsed, err := url.Parse(databaseURL)
	if err != nil {
		t.Fatalf("parse database URL: %v", err)
	}
	query := parsed.Query()
	query.Set("search_path", "schema_that_does_not_exist")
	parsed.RawQuery = query.Encode()

	_, _, err = migrations.Version(t.Context(), parsed.String())
	if err == nil || !strings.Contains(err.Error(), "current schema") {
		t.Fatalf("Version() error = %v, want missing current schema", err)
	}
}

func TestVersionSupportsQuotedSchemaNames(t *testing.T) {
	databaseURL := postgrestest.UnmigratedDatabase(t)
	parsed, err := url.Parse(databaseURL)
	if err != nil {
		t.Fatalf("parse database URL: %v", err)
	}
	originalSchema := parsed.Query().Get("search_path")
	quotedSchema := "MixedCase_" + strings.TrimPrefix(originalSchema, "t_")
	if len(quotedSchema) > 63 {
		quotedSchema = quotedSchema[:63]
	}

	connection, err := pgx.Connect(t.Context(), databaseURL)
	if err != nil {
		t.Fatalf("connect schema rename fixture: %v", err)
	}
	t.Cleanup(func() {
		if err := connection.Close(context.Background()); err != nil {
			t.Errorf("close schema rename fixture: %v", err)
		}
	})
	if _, err := connection.Exec(t.Context(), "ALTER SCHEMA "+pgx.Identifier{originalSchema}.Sanitize()+" RENAME TO "+pgx.Identifier{quotedSchema}.Sanitize()); err != nil {
		t.Fatalf("rename test schema: %v", err)
	}
	t.Cleanup(func() {
		if _, err := connection.Exec(context.Background(), "ALTER SCHEMA "+pgx.Identifier{quotedSchema}.Sanitize()+" RENAME TO "+pgx.Identifier{originalSchema}.Sanitize()); err != nil {
			t.Errorf("restore test schema name: %v", err)
		}
	})
	query := parsed.Query()
	query.Set("search_path", pgx.Identifier{quotedSchema}.Sanitize())
	parsed.RawQuery = query.Encode()

	if err := migrations.Run(t.Context(), parsed.String()); err != nil {
		t.Fatalf("Run() in quoted schema error = %v", err)
	}
	version, dirty, err := migrations.Version(t.Context(), parsed.String())
	if err != nil {
		t.Fatalf("Version() in quoted schema error = %v", err)
	}
	if version != 20261214030000 || dirty {
		t.Fatalf("Version() in quoted schema = (%d, %t), want (20261214030000, false)", version, dirty)
	}
}

func TestDownRollsBackExactlyOneMigration(t *testing.T) {
	databaseURL := postgrestest.DatabaseURL(t)

	if err := migrations.Down(t.Context(), databaseURL); err != nil {
		t.Fatalf("Down() error = %v", err)
	}
	version, dirty, err := migrations.Version(t.Context(), databaseURL)
	if err != nil {
		t.Fatalf("Version() after Down error = %v", err)
	}
	if version != 20261213010000 || dirty {
		t.Fatalf("Version() after Down = (%d, %t), want (20261213010000, false)", version, dirty)
	}

	if err := migrations.Run(t.Context(), databaseURL); err != nil {
		t.Fatalf("Run() after Down error = %v", err)
	}
	version, dirty, err = migrations.Version(t.Context(), databaseURL)
	if err != nil {
		t.Fatalf("Version() after Run error = %v", err)
	}
	if version != 20261214030000 || dirty {
		t.Fatalf("Version() after Run = (%d, %t), want (20261214030000, false)", version, dirty)
	}
}

func TestDownRefusesDisabledMigrationWithoutChangingVersion(t *testing.T) {
	databaseURL := postgrestest.DatabaseURL(t)
	for range 19 {
		if err := migrations.Down(t.Context(), databaseURL); err != nil {
			t.Fatalf("Down() to baseline error = %v", err)
		}
	}

	err := migrations.Down(t.Context(), databaseURL)
	if err == nil || !strings.Contains(err.Error(), "down migration disabled") {
		t.Fatalf("Down() baseline error = %v, want disabled migration refusal", err)
	}
	version, dirty, versionErr := migrations.Version(t.Context(), databaseURL)
	if versionErr != nil {
		t.Fatalf("Version() after refused Down error = %v", versionErr)
	}
	if version != 20260826000000 || dirty {
		t.Fatalf("Version() after refused Down = (%d, %t), want (20260826000000, false)", version, dirty)
	}
}

func TestDownRefusesMissingMigrationWithoutChangingVersion(t *testing.T) {
	databaseURL := postgrestest.DatabaseURL(t)
	connection, err := pgx.Connect(t.Context(), databaseURL)
	if err != nil {
		t.Fatalf("connect missing-down fixture: %v", err)
	}
	defer func() {
		if err := connection.Close(context.Background()); err != nil {
			t.Errorf("close missing-down fixture: %v", err)
		}
	}()
	const missingVersion = 99999999999999
	if _, err := connection.Exec(t.Context(), "UPDATE schema_migrations SET version = $1", missingVersion); err != nil {
		t.Fatalf("set missing migration version: %v", err)
	}

	err = migrations.Down(t.Context(), databaseURL)
	if err == nil || !strings.Contains(err.Error(), "missing down migration") {
		t.Fatalf("Down() error = %v, want missing down migration refusal", err)
	}
	version, dirty, versionErr := migrations.Version(t.Context(), databaseURL)
	if versionErr != nil {
		t.Fatalf("Version() after refused Down error = %v", versionErr)
	}
	if version != missingVersion || dirty {
		t.Fatalf("Version() after refused Down = (%d, %t), want (%d, false)", version, dirty, missingVersion)
	}
}

func TestRunBoundsConcurrentMigrationWait(t *testing.T) {
	databaseURL := postgrestest.DatabaseURL(t)
	connection, err := pgx.Connect(t.Context(), databaseURL)
	if err != nil {
		t.Fatalf("connect lock holder: %v", err)
	}
	t.Cleanup(func() {
		if err := connection.Close(context.Background()); err != nil {
			t.Errorf("close lock holder: %v", err)
		}
	})

	var databaseName, schemaName string
	if err := connection.QueryRow(t.Context(), "SELECT current_database(), current_schema()").Scan(&databaseName, &schemaName); err != nil {
		t.Fatalf("resolve migration lock scope: %v", err)
	}
	lockID, err := migratedatabase.GenerateAdvisoryLockId(databaseName, schemaName, "schema_migrations")
	if err != nil {
		t.Fatalf("generate migration lock id: %v", err)
	}
	if _, err := connection.Exec(t.Context(), "SELECT pg_advisory_lock($1)", lockID); err != nil {
		t.Fatalf("hold migration lock: %v", err)
	}
	locked := true
	unlock := func() {
		if !locked {
			return
		}
		locked = false
		if _, err := connection.Exec(context.Background(), "SELECT pg_advisory_unlock($1)", lockID); err != nil {
			t.Errorf("release migration lock: %v", err)
		}
	}
	t.Cleanup(unlock)

	result := make(chan error, 1)
	go func() {
		result <- migrations.Run(context.Background(), databaseURL)
	}()

	select {
	case err := <-result:
		if err == nil {
			t.Fatal("Run() with held migration lock returned nil, want bounded lock error")
		}
		if !strings.Contains(strings.ToLower(err.Error()), "lock timeout") {
			t.Fatalf("Run() with held migration lock error = %v, want lock timeout", err)
		}
	case <-time.After(15 * time.Second):
		unlock()
		if err := <-result; err != nil {
			t.Fatalf("Run() exceeded bounded lock wait before returning %v", err)
		}
		t.Fatal("Run() waited for the held migration lock instead of failing within 15 seconds")
	}
}

func TestRunRefusesDirtyStateWithRecoveryGuidance(t *testing.T) {
	databaseURL := postgrestest.DatabaseURL(t)
	connection, err := pgx.Connect(t.Context(), databaseURL)
	if err != nil {
		t.Fatalf("connect dirty-state fixture: %v", err)
	}
	defer func() {
		if err := connection.Close(context.Background()); err != nil {
			t.Errorf("close dirty-state fixture: %v", err)
		}
	}()
	if _, err := connection.Exec(t.Context(), "UPDATE schema_migrations SET dirty = true"); err != nil {
		t.Fatalf("mark migration state dirty: %v", err)
	}

	err = migrations.Run(t.Context(), databaseURL)
	for _, want := range []string{"dirty at version 20261214030000", "repair or restore"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("Run() dirty-state error = %v, want containing %q", err, want)
		}
	}
}

func TestSMERouteFeedbackMigrationAppliesDownAndUp(t *testing.T) {
	db, migrator := openMigrator(t)

	assertFeedbackSchema(t, db, true)
	if err := migrator.Migrate(20260826000000); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	assertFeedbackSchema(t, db, false)
	if err := migrator.Migrate(20260830000000); err != nil {
		t.Fatalf("migrate up: %v", err)
	}
	assertFeedbackSchema(t, db, true)
}

func TestSoftDeleteRosterMigrationRefusesDownWithArchivedRows(t *testing.T) {
	tests := []struct {
		name      string
		table     string
		insertSQL string
		wantError string
	}{
		{name: "participant", table: "participants", insertSQL: `INSERT INTO participants (name, address, lat, lng, deleted_at) VALUES ('Archived Rider', '2 Main St', 40, -73, now())`, wantError: "archived participants"},
		{name: "driver", table: "drivers", insertSQL: `INSERT INTO drivers (name, address, lat, lng, deleted_at) VALUES ('Archived Driver', '4 Main St', 40, -73, now())`, wantError: "archived drivers"},
		{name: "activity location", table: "activity_locations", insertSQL: `INSERT INTO activity_locations (name, address, lat, lng, deleted_at) VALUES ('Archived Gym', '6 Main St', 40, -73, now())`, wantError: "archived activity locations"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			db, migrator := openMigrator(t)
			ctx := t.Context()
			if _, err := db.ExecContext(ctx, test.insertSQL); err != nil {
				t.Fatalf("insert archived %s: %v", test.name, err)
			}

			err := migrator.Migrate(20260829000000)
			for _, want := range []string{test.wantError, "export or explicitly purge"} {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Fatalf("migrate soft-delete roster down error = %v, want containing %q", err, want)
				}
			}
			var count int
			if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+test.table+` WHERE deleted_at IS NOT NULL`).Scan(&count); err != nil || count != 1 {
				t.Fatalf("archived %s after refused down = %d, err=%v; want 1", test.name, count, err)
			}
			assertSoftDeleteColumns(t, db, true)

			var version uint
			var dirty bool
			if err := db.QueryRowContext(ctx, `SELECT version, dirty FROM schema_migrations`).Scan(&version, &dirty); err != nil {
				t.Fatalf("inspect migration state after refused down: %v", err)
			}
			if version != 20260829000000 || !dirty {
				t.Fatalf("migration state after refused down = (%d, %t), want (20260829000000, true)", version, dirty)
			}
		})
	}
}

func TestSoftDeleteRosterMigrationDownSucceedsWithoutArchivedRows(t *testing.T) {
	db, migrator := openMigrator(t)
	ctx := t.Context()
	liveRows := map[string]string{
		"participants":       `INSERT INTO participants (name, address, lat, lng) VALUES ('Live Rider', '1 Main St', 40, -73)`,
		"drivers":            `INSERT INTO drivers (name, address, lat, lng) VALUES ('Live Driver', '3 Main St', 40, -73)`,
		"activity_locations": `INSERT INTO activity_locations (name, address, lat, lng) VALUES ('Live Gym', '5 Main St', 40, -73)`,
	}
	for table, insertSQL := range liveRows {
		if _, err := db.ExecContext(ctx, insertSQL); err != nil {
			t.Fatalf("insert live row in %s: %v", table, err)
		}
	}

	if err := migrator.Migrate(20260829000000); err != nil {
		t.Fatalf("migrate soft-delete roster down: %v", err)
	}
	assertSoftDeleteColumns(t, db, false)
	for table := range liveRows {
		var count int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table).Scan(&count); err != nil || count != 1 {
			t.Fatalf("live rows in %s after down = %d, err=%v; want 1", table, count, err)
		}
	}
	if err := migrator.Migrate(20260830000000); err != nil {
		t.Fatalf("migrate soft-delete roster up: %v", err)
	}
	assertSoftDeleteColumns(t, db, true)
}

func TestSoftDeleteRosterMigrationDownWaitsForWriterBeforeCheckingArchivedRows(t *testing.T) {
	db, migrator := openMigrator(t)
	ctx := t.Context()
	if err := migrator.Migrate(20260830000000); err != nil {
		t.Fatalf("prepare soft-delete migration: %v", err)
	}

	var participantID int64
	if err := db.QueryRowContext(ctx, `INSERT INTO participants (name, address, lat, lng) VALUES ('Concurrent Rider', '7 Main St', 40, -73) RETURNING id`).Scan(&participantID); err != nil {
		t.Fatalf("insert participant: %v", err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin concurrent writer: %v", err)
	}
	t.Cleanup(func() { _ = tx.Rollback() })
	if _, err := tx.ExecContext(ctx, `UPDATE participants SET deleted_at = now() WHERE id = $1`, participantID); err != nil {
		t.Fatalf("archive participant in concurrent writer: %v", err)
	}

	downResult := make(chan error, 1)
	go func() { downResult <- migrator.Migrate(20260829000000) }()
	waitingForTableLock := false
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if err := db.QueryRowContext(ctx, `
			SELECT EXISTS (
				SELECT 1
				FROM pg_locks AS lock
				JOIN pg_class AS class ON class.oid = lock.relation
				JOIN pg_namespace AS namespace ON namespace.oid = class.relnamespace
				WHERE namespace.nspname = current_schema()
				  AND class.relname = 'participants'
				  AND lock.mode = 'AccessExclusiveLock'
				  AND NOT lock.granted
			)
		`).Scan(&waitingForTableLock); err != nil {
			t.Fatalf("inspect migration table lock: %v", err)
		}
		if waitingForTableLock {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !waitingForTableLock {
		t.Fatal("down migration did not wait for the concurrent roster writer")
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit concurrent archive: %v", err)
	}

	select {
	case err := <-downResult:
		if err == nil || !strings.Contains(err.Error(), "archived participants") {
			t.Fatalf("down migration after concurrent archive error = %v, want archived participant guard", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("down migration did not finish after concurrent writer committed")
	}
	assertSoftDeleteColumns(t, db, true)
}

func openMigrator(t *testing.T) (*sql.DB, *migrate.Migrate) {
	t.Helper()
	databaseURL := postgrestest.DatabaseURL(t)
	config, err := pgx.ParseConfig(databaseURL)
	if err != nil {
		t.Fatalf("parse database URL: %v", err)
	}
	db := stdlib.OpenDB(*config)
	db.SetMaxOpenConns(3)

	source, err := iofs.New(migrationFiles, ".")
	if err != nil {
		t.Fatalf("open embedded migrations: %v", err)
	}
	driver, err := migratepgx.WithInstance(db, &migratepgx.Config{MigrationsTable: "schema_migrations"})
	if err != nil {
		t.Fatalf("open migration database driver: %v", err)
	}
	migrator, err := migrate.NewWithInstance("iofs", source, "pgx5", driver)
	if err != nil {
		t.Fatalf("create migrator: %v", err)
	}
	t.Cleanup(func() {
		if sourceErr, databaseErr := migrator.Close(); sourceErr != nil || databaseErr != nil {
			t.Errorf("close migrator: source=%v database=%v", sourceErr, databaseErr)
		}
	})
	return db, migrator
}

func assertFeedbackSchema(t *testing.T, db *sql.DB, want bool) {
	t.Helper()
	var tableExists bool
	if err := db.QueryRowContext(t.Context(), `SELECT to_regclass(current_schema() || '.route_feedback') IS NOT NULL`).Scan(&tableExists); err != nil {
		t.Fatalf("query route_feedback table: %v", err)
	}
	var columnExists bool
	if err := db.QueryRowContext(t.Context(), `
		SELECT EXISTS (
			SELECT 1
			FROM information_schema.columns
			WHERE table_schema = current_schema()
			  AND table_name = 'settings'
			  AND column_name = 'sme_email'
		)`).Scan(&columnExists); err != nil {
		t.Fatalf("query settings.sme_email: %v", err)
	}
	if tableExists != want || columnExists != want {
		t.Fatalf("feedback schema exists = table:%v column:%v, want %v", tableExists, columnExists, want)
	}
}

func assertSoftDeleteColumns(t *testing.T, db *sql.DB, want bool) {
	t.Helper()
	for _, table := range []string{"participants", "drivers", "activity_locations"} {
		var exists bool
		if err := db.QueryRowContext(t.Context(), `
			SELECT EXISTS (
				SELECT 1 FROM information_schema.columns
				WHERE table_schema = current_schema() AND table_name = $1 AND column_name = 'deleted_at'
			)`, table).Scan(&exists); err != nil {
			t.Fatalf("query %s.deleted_at: %v", table, err)
		}
		if exists != want {
			t.Fatalf("%s.deleted_at exists = %v, want %v", table, exists, want)
		}
	}
}

func clearCredentialStorageForLaterMigrations(t *testing.T, connection *pgx.Conn) {
	t.Helper()
	if _, err := connection.Exec(t.Context(), `DELETE FROM google_maps_credentials`); err != nil {
		t.Fatal(err)
	}
}

func TestDownPreservesConfiguredGoogleMapsKey(t *testing.T) {
	databaseURL := postgrestest.DatabaseURL(t)
	for range 13 {
		if err := migrations.Down(t.Context(), databaseURL); err != nil {
			t.Fatalf("Down() to Google Maps key migration: %v", err)
		}
	}
	connection, err := pgx.Connect(t.Context(), databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := connection.Close(context.Background()); err != nil {
			t.Error(err)
		}
	}()
	if _, err := connection.Exec(t.Context(), `INSERT INTO google_maps_credentials (id, api_key) VALUES (1, 'synthetic-rollback-secret')`); err != nil {
		t.Fatal(err)
	}
	err = migrations.Down(t.Context(), databaseURL)
	if err == nil || !strings.Contains(err.Error(), "Delete the configured Google Maps credential") || strings.Contains(err.Error(), "synthetic-rollback-secret") {
		t.Fatalf("rollback error=%v", err)
	}
	version, dirty, err := migrations.Version(t.Context(), databaseURL)
	if err != nil || version != 20260912210000 || dirty {
		t.Fatalf("refused rollback changed migration state: version=%d dirty=%t err=%v", version, dirty, err)
	}
	var count int
	if err := connection.QueryRow(t.Context(), `SELECT count(*) FROM google_maps_credentials`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("credential count=%d err=%v", count, err)
	}
	clearCredentialStorageForLaterMigrations(t, connection)
	if err := migrations.Run(t.Context(), databaseURL); err != nil {
		t.Fatal(err)
	}
}

func TestGeocodeFreshnessMigrationBackfillsAndRollsBack(t *testing.T) {
	databaseURL := postgrestest.DatabaseURL(t)
	for range 11 {
		if err := migrations.Down(t.Context(), databaseURL); err != nil {
			t.Fatal(err)
		}
	}
	conn, err := pgx.Connect(t.Context(), databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	for _, statement := range []string{
		`INSERT INTO participants(name,address,lat,lng) VALUES ('Rider','Home',1,2)`,
		`INSERT INTO drivers(name,address,lat,lng,vehicle_capacity) VALUES ('Driver','Home',1,2,4)`,
		`INSERT INTO activity_locations(name,address,lat,lng) VALUES ('Gym','Gym',1,2)`,
		`INSERT INTO distance_cache(origin_lat,origin_lng,dest_lat,dest_lng,distance_meters,duration_secs) VALUES (1,2,3,4,100,10)`,
	} {
		if _, err := conn.Exec(t.Context(), statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := migrations.Run(t.Context(), databaseURL); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"participants", "drivers", "activity_locations"} {
		var fresh bool
		if err := conn.QueryRow(t.Context(), `SELECT geocoded_at > now()-interval '1 minute' AND lat=1 AND lng=2 FROM `+table).Scan(&fresh); err != nil || !fresh {
			t.Fatalf("%s backfill=%v %v", table, fresh, err)
		}
	}
	var removed bool
	if err := conn.QueryRow(t.Context(), `SELECT to_regclass(current_schema() || '.distance_cache') IS NULL`).Scan(&removed); err != nil || !removed {
		t.Fatalf("legacy distance cache still present: %v", err)
	}
	for range 11 {
		if err := migrations.Down(t.Context(), databaseURL); err != nil {
			t.Fatal(err)
		}
	}
	var count int
	if err := conn.QueryRow(t.Context(), `SELECT count(*) FROM information_schema.columns WHERE table_schema=current_schema() AND column_name IN ('geocoded_at','cached_at')`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("columns after rollback=%d %v", count, err)
	}
}

func TestCredentialEncryptionMigrationPreservesUnexpectedKeys(t *testing.T) {
	for _, direction := range []string{"up", "down"} {
		t.Run(direction, func(t *testing.T) {
			db, migrator := openMigrator(t)
			insertSQL, readSQL, target := `INSERT INTO google_maps_credentials(id,encrypted_api_key) VALUES(1,$1)`, `SELECT encrypted_api_key FROM google_maps_credentials`, uint(20260913150000)
			storedValue := "v1:" + strings.Repeat("a", 40)
			if direction == "up" {
				if err := migrator.Migrate(20260913150000); err != nil {
					t.Fatal(err)
				}
				insertSQL, readSQL, target, storedValue = `INSERT INTO google_maps_credentials(id,api_key) VALUES(1,$1)`, `SELECT api_key FROM google_maps_credentials`, 20260914130000, "unexpected-plaintext-credential"
			}
			if _, err := db.ExecContext(t.Context(), insertSQL, storedValue); err != nil {
				t.Fatal(err)
			}
			if err := migrator.Migrate(target); err == nil || !strings.Contains(err.Error(), "Delete the configured Google Maps credential") {
				t.Fatalf("populated storage migration: %v", err)
			}
			var got string
			if err := db.QueryRowContext(t.Context(), readSQL).Scan(&got); err != nil || got != storedValue {
				t.Fatal("migration discarded a credential")
			}
		})
	}
}

func TestFeedbackAddressScrubRemovesAddressesFromExistingRows(t *testing.T) {
	db, migrator := openMigrator(t)
	ctx := t.Context()
	if err := migrator.Migrate(20261201000000); err != nil {
		t.Fatal(err)
	}
	var eventID int64
	if err := db.QueryRowContext(ctx, `INSERT INTO events(event_date, mode) VALUES (now(), 'dropoff') RETURNING id`).Scan(&eventID); err != nil {
		t.Fatal(err)
	}
	const untouched = `[{"driver_id":1,"participant_ids":[10],"total_distance_meters":1200}]`
	insert := `INSERT INTO route_feedback(event_id, session_id, sme_email, schema_version, mode, input, proposed, final, changes, reviewer_note)
		VALUES ($1, $2, 'sme@example.test', $3, 'dropoff', $4, $5, $5, '[{"kind":"participant_moved","participant_id":10}]', 'Rider asked for this driver')`
	rows := map[string]struct {
		version     int
		input, want string
	}{
		"legacy": {
			1,
			`{"activity":{"id":100,"lat":35.9,"lng":-78.9},"analysis_tag":"keep","drivers":[{"id":2,"address":"2 Driver Road","lat":35.1,"lng":-78.1,"capacity":4,"org_vehicle_id":50},{"id":1,"address":"1 Driver Road","lat":0,"lng":0,"capacity":8}],"participants":[{"id":11,"address":"11 Rider Road","lat":35.2,"lng":-78.2},{"id":10,"address":"10 Rider Road","lat":0,"lng":0}]}`,
			`{"activity":{"id":100},"analysis_tag":"keep","drivers":[{"id":2,"capacity":4,"org_vehicle_id":50},{"id":1,"capacity":8}],"participants":[{"id":11},{"id":10}]}`,
		},
		"empty":   {1, `{"activity":{"id":0,"lat":0,"lng":0},"drivers":[],"participants":[]}`, `{"activity":{"id":0},"drivers":[],"participants":[]}`},
		"sparse":  {1, `{"drivers":[{"id":1,"address":"1 Driver Road","capacity":8}]}`, `{"drivers":[{"id":1,"capacity":8}]}`},
		"current": {2, `{"activity":{"id":100},"drivers":[{"id":1,"capacity":8}],"participants":[{"id":10}]}`, `{"activity":{"id":100},"drivers":[{"id":1,"capacity":8}],"participants":[{"id":10}]}`},
	}
	for session, row := range rows {
		if _, err := db.ExecContext(ctx, insert, eventID, session, row.version, row.input, untouched); err != nil {
			t.Fatal(err)
		}
	}
	var currentRowVersion string
	if err := db.QueryRowContext(ctx, `SELECT xmin::text FROM route_feedback WHERE session_id = 'current'`).Scan(&currentRowVersion); err != nil {
		t.Fatal(err)
	}

	if err := migrator.Migrate(20261202000000); err != nil {
		t.Fatal(err)
	}

	decode := func(document string) any {
		t.Helper()
		var decoded any
		if err := json.Unmarshal([]byte(document), &decoded); err != nil {
			t.Fatal(err)
		}
		return decoded
	}
	for session, row := range rows {
		var input, proposed, final, changes, note, rowVersion string
		var version int
		if err := db.QueryRowContext(ctx, `SELECT input::text, schema_version, proposed::text, final::text, changes::text, reviewer_note, xmin::text FROM route_feedback WHERE session_id = $1`, session).
			Scan(&input, &version, &proposed, &final, &changes, &note, &rowVersion); err != nil {
			t.Fatal(err)
		}
		// Postgres orders jsonb keys its own way, so compare the decoded documents.
		if !reflect.DeepEqual(decode(input), decode(row.want)) || version != 2 {
			t.Fatalf("%s feedback after scrub = version %d %s, want version 2 %s", session, version, input, row.want)
		}
		if !reflect.DeepEqual(decode(proposed), decode(untouched)) || !reflect.DeepEqual(decode(final), decode(untouched)) ||
			!reflect.DeepEqual(decode(changes), decode(`[{"kind":"participant_moved","participant_id":10}]`)) || note != "Rider asked for this driver" {
			t.Fatalf("%s feedback lost data outside input: proposed=%s final=%s changes=%s note=%q", session, proposed, final, changes, note)
		}
		if session == "current" && rowVersion != currentRowVersion {
			t.Fatal("the scrub rewrote a row that was already at schema version 2")
		}
	}
}

func TestMapRetentionUpgrade(t *testing.T) {
	db, migrator := openMigrator(t)
	ctx := t.Context()
	if err := migrator.Migrate(20261213010000); err != nil {
		t.Fatal(err)
	}
	_, err := db.ExecContext(ctx, `
        INSERT INTO distance_cache VALUES (1,2,3,4,555,666,now());
        INSERT INTO participants(name,address,matched_address,lat,lng,geocoded_at,private_enc)
            VALUES ('Pat','Typed','Provider',1,2,now()-interval '1 day','v1:opaque');
        INSERT INTO drivers(name,address,matched_address,lat,lng,geocoded_at,deleted_at,private_enc)
            VALUES ('Sam','Other','Provider',3,4,now()-interval '31 days',now(),'v1:opaque');
        INSERT INTO activity_locations(name,address,lat,lng) VALUES ('Venue','Center',5,6);
        INSERT INTO workflow_sessions(kind,id,payload,expires_at) VALUES
            ('route','r','{"lat":1}',now()+interval '1 hour'),('import','i','{}',now()+interval '1 hour');
        INSERT INTO import_rows(session_id,row_index,payload,selected) VALUES ('i',1,'{"MatchedAddress":"Provider"}',true);
        INSERT INTO events(id,event_date,notes) VALUES (1,now(),'keep');
        INSERT INTO event_routes(id,event_id,route_order,driver_id,driver_name,driver_address,total_dropoff_distance_meters,
            distance_to_driver_home_meters,total_distance_meters,baseline_duration_secs,route_duration_secs,detour_secs,
            driver_handoff,parent_handoff) VALUES (1,1,0,2,'Sam','Other',1,2,3,4,5,6,
            E'Depart at 6:00 PM\n1. 6:30 PM - Pat - Typed\n\nMaps leg 1 of 2: https://www.google.com/maps/dir/?destination=1%2C2\n\nMaps leg 2 of 2: https://www.google.com/maps/dir/?destination=3%2C4\n',
            E'1. 11:05 AM - Pat\n');
        INSERT INTO event_route_stops(event_route_id,route_order,participant_id,participant_name,participant_address,
            distance_from_prev_meters,cumulative_distance_meters,duration_from_prev_secs,cumulative_duration_secs)
            VALUES (1,0,1,'Pat','Typed',1,2,3,4);
        INSERT INTO event_summaries(event_id,total_participants,total_distance_meters) VALUES (1,1,555);
        INSERT INTO route_feedback(event_id,session_id,sme_email,mode,input,proposed,final)
            VALUES (1,'r','test','pickup','{}','[{"driver_id":2,"route_duration_secs":444}]',
                '[{"participant_ids":[1],"total_distance_meters":555,"detour_secs":666}]');
    `)
	if err != nil {
		t.Fatal(err)
	}
	if err = migrator.Up(); err != nil {
		t.Fatal(err)
	}
	for name, query := range map[string]string{
		"cache":        `SELECT to_regclass(current_schema() || '.distance_cache') IS NULL`,
		"old sessions": `SELECT NOT EXISTS (SELECT FROM workflow_sessions) AND NOT EXISTS (SELECT FROM import_rows)`,
		"fresh":        `SELECT address='Typed' AND lat=1 AND lng=2 AND private_enc IS NULL AND NOT (to_jsonb(p) ? 'matched_address') FROM participants p`,
		"archived":     `SELECT address='Other' AND lat=0 AND lng=0 AND private_enc IS NULL AND NOT (to_jsonb(d) ? 'matched_address') FROM drivers d`,
		"unknown":      `SELECT address='Center' AND lat=0 AND lng=0 FROM activity_locations`,
		"event":        `SELECT notes='keep' AND total_participants=1 AND total_distance_meters=0 FROM events JOIN event_summaries ON events.id=event_id`,
		"route":        `SELECT NOT metrics_complete AND total_distance_meters+total_dropoff_distance_meters+distance_to_driver_home_meters+baseline_duration_secs+route_duration_secs+detour_secs=0 AND driver_address='Other' AND trim(trailing E'\n' FROM driver_handoff)=E'Depart at 6:00 PM\n1. Pat - Typed' AND parent_handoff=E'1. Pat\n' FROM event_routes`,
		"stops":        `SELECT participant_address='Typed' AND distance_from_prev_meters+cumulative_distance_meters+duration_from_prev_secs+cumulative_duration_secs=0 FROM event_route_stops`,
		"feedback":     `SELECT proposed='[{"driver_id":2}]' AND final='[{"participant_ids":[1]}]' FROM route_feedback`,
	} {
		var ok bool
		if err := db.QueryRowContext(ctx, query).Scan(&ok); err != nil || !ok {
			t.Errorf("%s retention failed: %v", name, err)
		}
	}
}
