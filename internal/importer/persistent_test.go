package importer

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/aryan-binazir/ride-home-router/internal/geocoding"
	"github.com/aryan-binazir/ride-home-router/internal/models"
	"github.com/aryan-binazir/ride-home-router/internal/postgres"
	"github.com/aryan-binazir/ride-home-router/internal/postgres/postgrestest"
)

const (
	claimCooldown = 30 * time.Second
	resumeSlack   = 5 * time.Second
)

func TestPersistentImportResumesAfterWorkerShutdownAndCommitsOnce(t *testing.T) {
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
	started := make(chan struct{}, 1)
	slow := &fakeGeocoder{result: func(ctx context.Context, _ string, _ int) (*geocoding.GeocodingResult, error) {
		started <- struct{}{}
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	first := NewPersistentStore(t.Context(), slow, a, a.Workflows(), a.ImportJobs())
	defer first.Close()
	grid := testGrid(t, "name,address\nSynthetic Rider,1 Example St\n")
	created, err := first.CreateContext(t.Context(), KindParticipant, "riders.csv", grid)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = first.ApplyMapping(t.Context(), created.ID, AutoMap(grid.Headers)); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not claim address")
	}
	first.Close()
	fast := &fakeGeocoder{result: func(context.Context, string, int) (*geocoding.GeocodingResult, error) {
		return &geocoding.GeocodingResult{Coords: models.Coordinates{Lat: 35, Lng: -79}}, nil
	}}
	second := NewPersistentStore(t.Context(), fast, b, b.Workflows(), b.ImportJobs())
	defer second.Close()
	deadline := time.Now().Add(claimCooldown + geocoderIdleInterval + resumeSlack)
	for {
		snapshot, ok, err := second.Load(t.Context(), created.ID)
		if err != nil || !ok {
			t.Fatalf("load: %v %v", ok, err)
		}
		if !snapshot.GeocodeProgress.Running {
			if len(snapshot.Rows) != 1 || !snapshot.Rows[0].HasCoordinates {
				t.Fatalf("rows: %+v", snapshot.Rows)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("geocoding did not resume")
		}
		time.Sleep(20 * time.Millisecond)
	}
	committed, err := second.Commit(t.Context(), created.ID, nil)
	if err != nil || committed.Result.Created != 1 {
		t.Fatalf("commit: %+v %v", committed, err)
	}
	if _, err = second.Commit(t.Context(), created.ID, nil); !errors.Is(err, ErrCommitConsumed) {
		t.Fatalf("repeat commit: %v", err)
	}
	rows, err := a.Participants().List(t.Context(), "")
	if err != nil || len(rows) != 1 {
		t.Fatalf("roster: %d %v", len(rows), err)
	}
}

func TestPersistentImportPreservesDiagnosticsAndSkipsInvalidRows(t *testing.T) {
	db := postgrestest.Open(t)
	g := &fakeGeocoder{result: func(context.Context, string, int) (*geocoding.GeocodingResult, error) {
		return &geocoding.GeocodingResult{Coords: models.Coordinates{Lat: 35, Lng: -79}}, nil
	}}
	s := NewPersistentStore(t.Context(), g, db, db.Workflows(), db.ImportJobs())
	defer s.Close()
	grid := testGrid(t, "name,address\nGood,1 Example St\n,2 Example St\nBad\x00Name,3 Example St\n")
	grid.Warnings = []string{"synthetic file warning"}
	created, err := s.CreateContext(t.Context(), KindParticipant, "riders.csv", grid)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.ApplyMapping(t.Context(), created.ID, AutoMap(grid.Headers)); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		snap, ok, err := s.Load(t.Context(), created.ID)
		if err != nil || !ok {
			t.Fatalf("load: %v %v", ok, err)
		}
		if len(snap.Grid.Headers) != 2 || len(snap.Grid.Warnings) != 1 {
			t.Fatalf("lost diagnostics: %+v", snap.Grid)
		}
		if !snap.GeocodeProgress.Running {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("geocode timeout")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err = s.SelectRowsContext(t.Context(), created.ID, []bool{true}); !errors.Is(err, ErrInvalidSelection) {
		t.Fatalf("invalid selection: %v", err)
	}
	committed, err := s.Commit(t.Context(), created.ID, nil)
	if err != nil || committed.Result.Created != 1 {
		t.Fatalf("commit valid row: %+v %v", committed, err)
	}
}

func TestPersistentApplyMappingReturnsTheStagedSnapshot(t *testing.T) {
	db := postgrestest.Open(t)
	if _, err := db.Participants().Create(t.Context(), &models.Participant{Name: "Known", Address: "2 Main St", Lat: 40, Lng: -73}); err != nil {
		t.Fatal(err)
	}
	s := NewPersistentStore(t.Context(), &fakeGeocoder{}, db, db.Workflows(), db.ImportJobs())
	grid := testGrid(t, "name,address,notes\nFirst,1 Shared St,a\n,Invalid row,b\nThird,1 shared st,c\nKnown,2 Main St,d\n\"O'Brien, \"\"Zoë\"\"\",\"12\\3 Rue de l'Église, 東京\",e\n")
	grid.Warnings = []string{"synthetic file warning"}
	created, err := s.CreateContext(t.Context(), KindParticipant, "riders.csv", grid)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	applied, err := s.ApplyMapping(t.Context(), created.ID, AutoMap(grid.Headers))
	if err != nil {
		t.Fatal(err)
	}
	loaded, ok, err := s.Load(t.Context(), created.ID)
	if err != nil || !ok {
		t.Fatalf("load: %v %v", ok, err)
	}
	if !reflect.DeepEqual(applied, loaded) {
		t.Fatalf("mapping returned a snapshot that differs from the stored import:\n got %#v\nwant %#v", applied, loaded)
	}
	if applied.ID != created.ID || applied.Status != StatusPreviewing || applied.Grid.Len() != 0 || len(applied.Grid.Headers) != 3 || len(applied.Grid.Warnings) != 1 {
		t.Fatalf("staged header = %+v", applied)
	}
	if want := (GeocodeProgress{Total: 3, Running: true}); applied.GeocodeProgress != want {
		t.Fatalf("progress = %+v, want %+v", applied.GeocodeProgress, want)
	}
	if len(applied.Rows) != 5 || applied.Rows[1].NeedsGeocoding || !applied.Rows[0].NeedsGeocoding || !applied.Rows[3].DuplicateOfExisting || applied.Rows[4].Address != "12\\3 Rue de l'Église, 東京" {
		t.Fatalf("staged rows = %+v", applied.Rows)
	}
	if want := []bool{true, false, true, true, true}; !reflect.DeepEqual(applied.Selected, want) {
		t.Fatalf("selected = %v, want %v", applied.Selected, want)
	}
}

func TestPersistentImportProviderDeadlineRemainsRetryable(t *testing.T) {
	t.Parallel()
	db := postgrestest.Open(t)
	g := &fakeGeocoder{result: func(ctx context.Context, _ string, _ int) (*geocoding.GeocodingResult, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	s := NewPersistentStore(t.Context(), g, db, db.Workflows(), db.ImportJobs())
	defer s.Close()
	grid := testGrid(t, "name,address\nRider,1 Example St\n")
	created, err := s.CreateContext(t.Context(), KindParticipant, "riders.csv", grid)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.ApplyMapping(t.Context(), created.ID, AutoMap(grid.Headers)); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(32 * time.Second)
	for {
		snap, ok, err := s.Load(t.Context(), created.ID)
		if err != nil || !ok {
			t.Fatalf("load: %v %v", ok, err)
		}
		if !snap.GeocodeProgress.Running || len(snap.Rows[0].Errors) > 0 {
			t.Fatalf("temporary deadline failed address: %+v", snap)
		}
		if time.Now().After(deadline) {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func TestGeocodeProgressStaysRunningWhileARowNeedsGeocoding(t *testing.T) {
	pending := geocodeProgress(1, 1, []Row{{NeedsGeocoding: true}})
	if !pending.Running || pending.Done != 1 || pending.Total != 1 {
		t.Fatalf("progress = %+v, want running with the job counts", pending)
	}
	finished := geocodeProgress(1, 1, []Row{{}})
	if finished.Running {
		t.Fatalf("finished rows reported running: %+v", finished)
	}
	inFlight := geocodeProgress(0, 2, nil)
	if !inFlight.Running {
		t.Fatalf("unfinished jobs reported idle: %+v", inFlight)
	}
}
