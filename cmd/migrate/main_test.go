package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/aryan-binazir/ride-home-router/internal/models"
	"github.com/aryan-binazir/ride-home-router/internal/postgres/postgrestest"
	"github.com/aryan-binazir/ride-home-router/migrations"
)

func TestRunUpPrintsLatestCleanVersion(t *testing.T) {
	for name, args := range map[string][]string{
		"default":  nil,
		"explicit": {"up"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("DATABASE_URL", postgrestest.DatabaseURL(t))
			var stdout, stderr bytes.Buffer

			code := run(args, &stdout, &stderr)

			if code != 0 {
				t.Fatalf("run(%v) code = %d stderr = %q, want 0", args, code, stderr.String())
			}
			if stdout.String() != "migration version 20261201000000 dirty=false\n" {
				t.Fatalf("run(%v) stdout = %q", args, stdout.String())
			}
			if stderr.Len() != 0 {
				t.Fatalf("run(%v) stderr = %q, want empty", args, stderr.String())
			}
		})
	}
}

func TestRunVersionPrintsCurrentState(t *testing.T) {
	t.Setenv("DATABASE_URL", postgrestest.DatabaseURL(t))
	var stdout, stderr bytes.Buffer

	code := run([]string{"version"}, &stdout, &stderr)

	if code != 0 {
		t.Fatalf("run(version) code = %d stderr = %q, want 0", code, stderr.String())
	}
	if stdout.String() != "migration version 20261201000000 dirty=false\n" {
		t.Fatalf("run(version) stdout = %q", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("run(version) stderr = %q, want empty", stderr.String())
	}
}

func TestRunRequiresConfirmationBeforeDown(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	var stdout, stderr bytes.Buffer

	code := run([]string{"down"}, &stdout, &stderr)

	if code != 1 {
		t.Fatalf("run(down) code = %d, want 1", code)
	}
	if stdout.Len() != 0 {
		t.Fatalf("run(down) stdout = %q, want empty", stdout.String())
	}
	if !strings.Contains(stderr.String(), "down requires --confirm") {
		t.Fatalf("run(down) stderr = %q, want confirmation refusal", stderr.String())
	}
	if strings.Contains(stderr.String(), "DATABASE_URL") {
		t.Fatalf("run(down) loaded config before confirmation: %q", stderr.String())
	}
}

func TestRunConfirmedDownRollsBackOneMigration(t *testing.T) {
	databaseURL := postgrestest.DatabaseURL(t)
	t.Setenv("DATABASE_URL", databaseURL)
	var stdout, stderr bytes.Buffer

	code := run([]string{"down", "--confirm"}, &stdout, &stderr)

	if code != 0 {
		t.Fatalf("run(down --confirm) code = %d stderr = %q, want 0", code, stderr.String())
	}
	if stdout.String() != "migration version 20260917120000 dirty=false\n" || stderr.Len() != 0 {
		t.Fatalf("run(down --confirm) output = stdout %q stderr %q", stdout.String(), stderr.String())
	}
	version, dirty, err := migrations.Version(t.Context(), databaseURL)
	if err != nil {
		t.Fatalf("Version() after down error = %v", err)
	}
	if version != 20260917120000 || dirty {
		t.Fatalf("Version() after down = (%d, %t), want (20260917120000, false)", version, dirty)
	}
}

func TestRunConfirmedDownWarnsAgainstRetryAfterFailure(t *testing.T) {
	databaseURL := postgrestest.DatabaseURL(t)
	for range 15 {
		if err := migrations.Down(t.Context(), databaseURL); err != nil {
			t.Fatalf("Down() to baseline error = %v", err)
		}
	}
	t.Setenv("DATABASE_URL", databaseURL)
	var stdout, stderr bytes.Buffer

	code := run([]string{"down", "--confirm"}, &stdout, &stderr)

	if code != 1 {
		t.Fatalf("run(down --confirm) code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "outcome is uncertain") || !strings.Contains(stderr.String(), "inspect migration version before retrying") {
		t.Fatalf("run(down --confirm) stderr = %q, want retry warning", stderr.String())
	}
	version, dirty, err := migrations.Version(t.Context(), databaseURL)
	if err != nil {
		t.Fatalf("Version() after refused down error = %v", err)
	}
	if version != 20260826000000 || dirty {
		t.Fatalf("Version() after refused down = (%d, %t), want (20260826000000, false)", version, dirty)
	}
}

func TestRunEncryptRosterSealsExistingRows(t *testing.T) {
	databaseURL := postgrestest.DatabaseURL(t)
	store := postgrestest.OpenURL(t, databaseURL)
	if _, err := store.Participants().CreateWithLabels(t.Context(), &models.Participant{Name: "Rider", Address: "1 Home Road", Lat: 1, Lng: 2}, nil); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DATABASE_URL", databaseURL)
	var stdout, stderr bytes.Buffer

	t.Setenv("DATA_ENCRYPTION_KEY", "")
	t.Setenv("DATA_ENCRYPTION_PREVIOUS_KEY", "")
	if code := run([]string{"encrypt-roster"}, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "DATA_ENCRYPTION_KEY is required") {
		t.Fatalf("run(encrypt-roster) without a key: code = %d stderr = %q", code, stderr.String())
	}

	stderr.Reset()
	t.Setenv("DATA_ENCRYPTION_KEY", "ZGRkZGRkZGRkZGRkZGRkZGRkZGRkZGRkZGRkZGRkZGQ=")
	if code := run([]string{"encrypt-roster"}, &stdout, &stderr); code != 0 || stdout.String() != "encrypt-roster: sealed 1 rows, 0 already current\n" {
		t.Fatalf("run(encrypt-roster) code = %d stdout = %q stderr = %q", code, stdout.String(), stderr.String())
	}
	stdout.Reset()
	if code := run([]string{"encrypt-roster"}, &stdout, &stderr); code != 0 || stdout.String() != "encrypt-roster: sealed 0 rows, 1 already current\n" {
		t.Fatalf("second run(encrypt-roster) code = %d stdout = %q stderr = %q", code, stdout.String(), stderr.String())
	}
}
