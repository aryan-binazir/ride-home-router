package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/aryan-binazir/ride-home-router/internal/database"
	"github.com/aryan-binazir/ride-home-router/internal/postgres"
	"github.com/aryan-binazir/ride-home-router/internal/postgres/postgrestest"
)

func TestWorkflowCapacityEvictsLeastRecentlyUsedDraft(t *testing.T) {
	db := postgrestest.Open(t)
	repo := db.Workflows()
	for i := range 256 {
		if err := repo.Create(t.Context(), "draft", fmt.Sprintf("%032x", i), []byte(`{}`), time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := repo.Load(t.Context(), "draft", fmt.Sprintf("%032x", 0), time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := repo.Create(t.Context(), "draft", fmt.Sprintf("%032x", 256), []byte(`{}`), time.Hour); err != nil {
		t.Fatalf("capacity error: %v", err)
	}
	if _, err := repo.Load(t.Context(), "draft", fmt.Sprintf("%032x", 0), time.Hour); err != nil {
		t.Fatalf("old draft was evicted: %v", err)
	}
	if _, err := repo.Load(t.Context(), "draft", fmt.Sprintf("%032x", 1), time.Hour); !errors.Is(err, database.ErrNotFound) {
		t.Fatalf("idle draft survived: %v", err)
	}
}

func TestSharedGeocodingCooldownHonorsOtherInstance(t *testing.T) {
	url := postgrestest.DatabaseURL(t)
	a, err := postgres.New(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = a.Close() }()
	b, err := postgres.New(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()
	for range 3 {
		if err = a.GeocodingGate().Wait(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if err = a.GeocodingGate().Defer(t.Context(), 5*time.Minute); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if err = b.GeocodingGate().Wait(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("second instance ignored the shared cooldown: %v", err)
	}
}

func TestProviderCooldownExpiresWithoutRestart(t *testing.T) {
	url := postgrestest.DatabaseURL(t)
	db := postgrestest.OpenURL(t, url)
	gate := db.GeocodingGate()
	if err := gate.Defer(t.Context(), time.Minute); err != nil {
		t.Fatal(err)
	}
	short, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	if err := gate.Wait(short); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("cooldown ignored: %v", err)
	}
	execSQL(t, url, `UPDATE provider_throttles SET next_at=clock_timestamp()-interval '1 second'`)
	recovered, stop := context.WithTimeout(t.Context(), 2*time.Second)
	defer stop()
	if err := gate.Wait(recovered); err != nil {
		t.Fatalf("cooldown did not recover: %v", err)
	}
}

func TestExpiredWorkflowDoesNotCountAgainstCapacity(t *testing.T) {
	db := postgrestest.Open(t)
	r := db.Workflows()
	for i := range 5 {
		if err := r.Create(t.Context(), "import", fmt.Sprint(i), []byte(`{}`), -time.Second); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.Create(t.Context(), "import", "live", []byte(`{}`), time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := db.PurgeExpiredMapData(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Load(t.Context(), "import", "live", time.Hour); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Load(t.Context(), "import", "0", time.Hour); !errors.Is(err, database.ErrNotFound) {
		t.Fatalf("expired: %v", err)
	}
}

func TestImportClaimsPauseDuringProviderCooldown(t *testing.T) {
	url := postgrestest.DatabaseURL(t)
	db := postgrestest.OpenURL(t, url)
	if err := db.Workflows().Create(t.Context(), "import", "cooldown", []byte(`{}`), time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := db.Workflows().Transact(t.Context(), "import", "cooldown", time.Hour, func(_ *database.WorkflowRecord, w database.WorkflowWrites) error {
		return w.StageImport(t.Context(), "cooldown", []database.ImportRow{{Index: 0, Data: []byte(`{}`)}}, []database.ImportJob{{Index: 0, Address: "Example", Rows: []int{0}}})
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.GeocodingGate().Defer(t.Context(), time.Minute); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := db.ImportJobs().Claim(t.Context(), "early", time.Minute); err != nil || ok {
		t.Fatalf("claim during cooldown: %v %v", ok, err)
	}
	execSQL(t, url, `UPDATE provider_throttles SET next_at=clock_timestamp()-interval '1 second'`)
	if _, ok, err := db.ImportJobs().Claim(t.Context(), "ready", time.Minute); err != nil || !ok {
		t.Fatalf("claim after cooldown: %v %v", ok, err)
	}
}
