package postgres_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aryan-binazir/ride-home-router/internal/database"
	"github.com/aryan-binazir/ride-home-router/internal/models"
	"github.com/aryan-binazir/ride-home-router/internal/postgres/postgrestest"
)

func TestParticipantCoordinateFreshness(t *testing.T) {
	s := postgrestest.Open(t)
	ctx := t.Context()
	p, err := s.Participants().Create(ctx, &models.Participant{Name: "Rider", Address: "1 Main", Lat: 1, Lng: 2})
	if err != nil {
		t.Fatal(err)
	}
	p, err = s.Participants().GetByID(ctx, p.ID)
	if err != nil || p.GeocodedAt.IsZero() {
		t.Fatalf("create freshness: %#v %v", p, err)
	}
	old := time.Now().Add(-26 * 24 * time.Hour).UTC().Truncate(time.Microsecond)
	if err := s.Participants().UpdateCoordinates(ctx, p.ID, p.Address, models.Coordinates{Lat: 3, Lng: 4}, old); err != nil {
		t.Fatal(err)
	}
	p, err = s.Participants().GetByID(ctx, p.ID)
	if err != nil || p.Lat != 3 || p.Lng != 4 || !p.GeocodedAt.Equal(old) {
		t.Fatalf("coordinate update: %#v %v", p, err)
	}
	p.Name = "Renamed"
	if _, err = s.Participants().Update(ctx, p); err != nil {
		t.Fatal(err)
	}
	p, err = s.Participants().GetByID(ctx, p.ID)
	if err != nil || !p.GeocodedAt.Equal(old) {
		t.Fatalf("unchanged address freshness: %#v %v", p, err)
	}
}

func TestDriverAndLocationCoordinateFreshness(t *testing.T) {
	s := postgrestest.Open(t)
	ctx := t.Context()
	old := time.Now().Add(-26 * 24 * time.Hour).UTC().Truncate(time.Microsecond)
	d, err := s.Drivers().Create(ctx, &models.Driver{Name: "Driver", Address: "Home", Lat: 1, Lng: 2, VehicleCapacity: 4})
	if err != nil {
		t.Fatal(err)
	}
	loc, err := s.ActivityLocations().Create(ctx, &models.ActivityLocation{Name: "Gym", Address: "Gym address", Lat: 3, Lng: 4})
	if err != nil {
		t.Fatal(err)
	}
	d, err = s.Drivers().GetByID(ctx, d.ID)
	if err != nil || d.GeocodedAt.IsZero() {
		t.Fatalf("driver create=%#v %v", d, err)
	}
	loc, err = s.ActivityLocations().GetByID(ctx, loc.ID)
	if err != nil || loc.GeocodedAt.IsZero() {
		t.Fatalf("location create=%#v %v", loc, err)
	}
	for _, tc := range []struct {
		name    string
		id      int64
		address string
		update  func(context.Context, int64, string, models.Coordinates, time.Time) error
	}{
		{"driver", d.ID, d.Address, s.Drivers().UpdateCoordinates},
		{"location", loc.ID, loc.Address, s.ActivityLocations().UpdateCoordinates},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.update(ctx, tc.id, tc.address, models.Coordinates{Lat: 41, Lng: -72}, old); err != nil {
				t.Fatal(err)
			}
			if err := tc.update(ctx, tc.id, "changed meanwhile", models.Coordinates{Lat: 99, Lng: 99}, time.Now()); !errors.Is(err, database.ErrNotFound) {
				t.Fatalf("address guard=%v", err)
			}
		})
	}
	d, err = s.Drivers().GetByID(ctx, d.ID)
	if err != nil || d.Lat != 41 || d.Lng != -72 || !d.GeocodedAt.Equal(old) {
		t.Fatalf("driver refresh=%#v %v", d, err)
	}
	loc, err = s.ActivityLocations().GetByID(ctx, loc.ID)
	if err != nil || loc.Lat != 41 || loc.Lng != -72 || !loc.GeocodedAt.Equal(old) {
		t.Fatalf("location refresh=%#v %v", loc, err)
	}
	d.Name = "Renamed driver"
	loc.Name = "Renamed gym"
	if _, err := s.Drivers().Update(ctx, d); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ActivityLocations().Update(ctx, loc); err != nil {
		t.Fatal(err)
	}
	d, err = s.Drivers().GetByID(ctx, d.ID)
	if err != nil || !d.GeocodedAt.Equal(old) {
		t.Fatalf("driver retain=%#v %v", d, err)
	}
	loc, err = s.ActivityLocations().GetByID(ctx, loc.ID)
	if err != nil || !loc.GeocodedAt.Equal(old) {
		t.Fatalf("location retain=%#v %v", loc, err)
	}
}

func TestImportsRetainLookupTime(t *testing.T) {
	s := postgrestest.Open(t)
	ctx := t.Context()
	lookup := time.Now().Add(-time.Hour).UTC().Truncate(time.Microsecond)
	if _, err := s.Participants().UpsertBatch(ctx, []*models.Participant{{Name: "Rider", Address: "Home", Lat: 1, Lng: 2, GeocodedAt: lookup}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Drivers().UpsertBatch(ctx, []*models.Driver{{Name: "Driver", Address: "Home", Lat: 1, Lng: 2, VehicleCapacity: 4, GeocodedAt: lookup}}); err != nil {
		t.Fatal(err)
	}
	ps, err := s.Participants().List(ctx, "")
	if err != nil || len(ps) != 1 || !ps[0].GeocodedAt.Equal(lookup) {
		t.Fatalf("participant import=%#v %v", ps, err)
	}
	ds, err := s.Drivers().List(ctx, "")
	if err != nil || len(ds) != 1 || !ds[0].GeocodedAt.Equal(lookup) {
		t.Fatalf("driver import=%#v %v", ds, err)
	}
	if _, err := s.Participants().UpsertBatch(ctx, []*models.Participant{{Name: "Rider", Address: "Home", Lat: 3, Lng: 4, GeocodedAt: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Drivers().UpsertBatch(ctx, []*models.Driver{{Name: "Driver", Address: "Home", Lat: 3, Lng: 4, VehicleCapacity: 5, GeocodedAt: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	ps, err = s.Participants().List(ctx, "")
	if err != nil || ps[0].Lat != 1 || !ps[0].GeocodedAt.Equal(lookup) {
		t.Fatalf("duplicate participant=%#v %v", ps, err)
	}
	ds, err = s.Drivers().List(ctx, "")
	if err != nil || ds[0].Lat != 1 || !ds[0].GeocodedAt.Equal(lookup) {
		t.Fatalf("duplicate driver=%#v %v", ds, err)
	}
}

func TestPurgeExpiredMapData(t *testing.T) {
	store, conn, _ := openRosterEncryptionStore(t)
	ctx := t.Context()
	p, err := store.Participants().Create(ctx, &models.Participant{Name: "Rider", Address: "Typed", Lat: 1, Lng: 2})
	if err != nil {
		t.Fatal(err)
	}
	if sealedRosterRow(t, conn, "participants", "participant_private", p.ID) == "" {
		t.Fatal("expected an encrypted point")
	}
	if _, err = conn.Exec(ctx, `UPDATE participants SET geocoded_at=now()-interval '27 days';
        INSERT INTO drivers(name,address,lat,lng,geocoded_at,deleted_at,private_enc) VALUES ('Driver','Other',3,4,now()-interval '28 days',now(),'v1:old');
        INSERT INTO activity_locations(name,address,lat,lng,geocoded_at) VALUES ('Gym','Venue',5,6,now()-interval '26 days'),('Old','Unknown',7,8,NULL),('Future','Clock',9,10,now()+interval '1 day')`); err != nil {
		t.Fatal(err)
	}
	got, err := store.Participants().GetByID(ctx, p.ID)
	if err != nil || got.Lat != 0 || got.Lng != 0 {
		t.Fatalf("exposed expired point before sweep: %+v %v", got, err)
	}
	for range 2 {
		if err := store.PurgeExpiredMapData(ctx); err != nil {
			t.Fatal(err)
		}
	}
	for _, query := range []string{
		`SELECT address='Typed' AND lat=0 AND lng=0 AND geocoded_at IS NULL AND private_enc IS NULL FROM participants`,
		`SELECT deleted_at IS NOT NULL AND address='Other' AND lat=0 AND lng=0 AND geocoded_at IS NULL AND private_enc IS NULL FROM drivers`,
		`SELECT count(*)=3 AND bool_and(CASE WHEN name='Gym' THEN lat=5 AND lng=6 ELSE lat=0 AND lng=0 AND geocoded_at IS NULL END) FROM activity_locations`,
	} {
		var ok bool
		if err := conn.QueryRow(ctx, query).Scan(&ok); err != nil || !ok {
			t.Fatalf("purge failed %s: %v", query, err)
		}
	}
}

func TestMapDataWorkflowRetentionCannotSlide(t *testing.T) {
	store, conn, _ := openRosterEncryptionStore(t)
	ctx := t.Context()
	repo := store.Workflows()
	for _, kind := range []string{"route", "import"} {
		if err := repo.Create(ctx, kind, "test", []byte(`{"lat":1}`), time.Hour); err != nil {
			t.Fatal(err)
		}
		var bounded bool
		if err := conn.QueryRow(ctx, `SELECT retain_until BETWEEN now()+interval '23 hours' AND now()+interval '24 hours' FROM workflow_sessions WHERE kind=$1`, kind).Scan(&bounded); err != nil || !bounded {
			t.Fatalf("%s missing hard deadline: %v", kind, err)
		}
		if _, err := conn.Exec(ctx, `UPDATE workflow_sessions SET retain_until=now()+interval '2 minutes' WHERE kind=$1`, kind); err != nil {
			t.Fatal(err)
		}
		if _, err := repo.Load(ctx, kind, "test", time.Hour); err != nil {
			t.Fatal(err)
		}
		if err := conn.QueryRow(ctx, `SELECT expires_at=retain_until FROM workflow_sessions WHERE kind=$1`, kind).Scan(&bounded); err != nil || !bounded {
			t.Fatalf("%s read extended lifetime: %v", kind, err)
		}
		if err := repo.Update(ctx, kind, "test", time.Hour, func(*database.WorkflowRecord) error { return nil }); err != nil {
			t.Fatal(err)
		}
		if err := conn.QueryRow(ctx, `SELECT expires_at=retain_until FROM workflow_sessions WHERE kind=$1`, kind).Scan(&bounded); err != nil || !bounded {
			t.Fatalf("%s edit extended lifetime: %v", kind, err)
		}
	}
	if _, err := conn.Exec(ctx, `INSERT INTO import_rows(session_id,row_index,payload,selected) VALUES ('test',1,'{"Lat":1}',true);
        UPDATE workflow_sessions SET expires_at=now()-interval '1 minute'`); err != nil {
		t.Fatal(err)
	}
	if err := store.PurgeExpiredMapData(ctx); err != nil {
		t.Fatal(err)
	}
	var removed bool
	if err := conn.QueryRow(ctx, `SELECT NOT EXISTS(SELECT FROM workflow_sessions) AND NOT EXISTS(SELECT FROM import_rows)`).Scan(&removed); err != nil || !removed {
		t.Fatalf("retained expired workflow data: %v", err)
	}
}
