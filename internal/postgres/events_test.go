package postgres_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/aryan-binazir/ride-home-router/internal/database"
	"github.com/aryan-binazir/ride-home-router/internal/models"
	"github.com/aryan-binazir/ride-home-router/internal/postgres/postgrestest"

	"github.com/jackc/pgx/v5"
)

func TestEventRepositoryListAndSummaries(t *testing.T) {
	store := postgrestest.Open(t)
	ctx := context.Background()
	createEvent := func(eventDate string, totalDistance float64) int64 {
		date, err := time.Parse("2006-01-02", eventDate)
		if err != nil {
			t.Fatalf("time.Parse() error = %v", err)
		}
		routes := []models.EventRoute{{
			DriverID: 1, DriverName: "Driver", DriverAddress: "1 Driver Way", EffectiveCapacity: 4,
			TotalDropoffDistanceMeters: totalDistance, TotalDistanceMeters: totalDistance, Mode: "dropoff",
			Stops: []models.EventRouteStop{{
				ParticipantID: 1, ParticipantName: "Passenger", ParticipantAddress: "1 Rider Road",
				DistanceFromPrevMeters: totalDistance,
			}},
		}}
		summary := &models.EventSummary{TotalParticipants: 1, TotalDrivers: 1, TotalDistanceMeters: totalDistance, Mode: "dropoff"}
		created, err := store.Events().Create(ctx, &models.Event{EventDate: date, Notes: eventDate, Mode: "dropoff"}, routes, summary)
		if err != nil {
			t.Fatalf("Create() error = %v", err)
		}
		return created.ID
	}

	firstID := createEvent("2026-03-14", 1500)
	secondID := createEvent("2026-03-15", 2300)

	summaries, err := store.Events().GetSummariesByEventIDs(ctx, []int64{firstID, secondID, 999})
	if err != nil {
		t.Fatalf("GetSummariesByEventIDs() error = %v", err)
	}
	if len(summaries) != 2 || summaries[firstID].TotalDistanceMeters != 1500 || summaries[secondID].TotalDistanceMeters != 2300 {
		t.Fatalf("summaries = %#v", summaries)
	}

	events, total, err := store.Events().List(ctx, 1, 0)
	if err != nil || total != 2 || len(events) != 1 || events[0].ID != secondID {
		t.Fatalf("List(1, 0) = %#v, %d, %v; want newest first with total 2", events, total, err)
	}
	if events[0].Notes != "2026-03-15" || events[0].Mode != models.RouteModeDropoff {
		t.Fatalf("listed event = %#v", events[0])
	}

	if err := store.Events().Delete(ctx, firstID); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if err := store.Events().Delete(ctx, firstID); err != database.ErrNotFound {
		t.Fatalf("second Delete() error = %v, want ErrNotFound", err)
	}
	if _, _, _, err := store.Events().GetByID(ctx, firstID); err != database.ErrNotFound {
		t.Fatalf("GetByID() after delete error = %v, want ErrNotFound", err)
	}
}

func TestEventRepositoryPersistsFullRouteSnapshot(t *testing.T) {
	store := postgrestest.Open(t)
	ctx := context.Background()
	eventDate := time.Date(2026, time.March, 14, 0, 0, 0, 0, time.UTC)

	fullRouteDistance := 2300.0
	dropoffDistance := 1700.0
	routes := []models.EventRoute{{
		DriverID: 42, DriverName: "Driver One", DriverAddress: "1 Driver Way", DriverAddressName: "North Lot",
		EffectiveCapacity: 4, OrgVehicleID: 3, OrgVehicleName: "Van A",
		TotalDropoffDistanceMeters: dropoffDistance, DistanceToDriverHomeMeters: 600, TotalDistanceMeters: fullRouteDistance,
		BaselineDurationSecs: 900, RouteDurationSecs: 1200, DetourSecs: 300, Mode: "pickup",
		Stops: []models.EventRouteStop{
			{Order: 0, ParticipantID: 7, ParticipantName: "Passenger One", ParticipantAddress: "7 Rider Road", ParticipantAddressName: "Rider Hall", DistanceFromPrevMeters: 1000, CumulativeDistanceMeters: 1000, DurationFromPrevSecs: 600, CumulativeDurationSecs: 600},
			{Order: 1, ParticipantID: 8, ParticipantName: "Passenger Two", ParticipantAddress: "8 Rider Road", ParticipantAddressName: "South Dorm", DistanceFromPrevMeters: 700, CumulativeDistanceMeters: dropoffDistance, DurationFromPrevSecs: 300, CumulativeDurationSecs: 900},
		},
	}}
	summary := &models.EventSummary{TotalParticipants: 2, TotalDrivers: 1, TotalDistanceMeters: fullRouteDistance, OrgVehiclesUsed: 1, Mode: "pickup"}

	created, err := store.Events().Create(ctx, &models.Event{EventDate: eventDate, Notes: "Persist full route totals", Mode: "pickup"}, routes, summary)
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	gotEvent, gotRoutes, gotSummary, err := store.Events().GetByID(ctx, created.ID)
	if err != nil {
		t.Fatalf("GetByID() error = %v", err)
	}
	if gotEvent.Mode != models.RouteModePickup || !gotEvent.EventDate.Equal(eventDate) || gotEvent.Notes != "Persist full route totals" {
		t.Fatalf("event = %#v", gotEvent)
	}
	if gotEvent.EventDate.Location() != time.UTC || gotEvent.EventDate.Format("2006-01-02") != "2026-03-14" {
		t.Fatalf("EventDate = %v, want UTC midnight so the calendar date renders unchanged in any TZ", gotEvent.EventDate)
	}
	if gotSummary == nil || gotSummary.TotalDistanceMeters != fullRouteDistance || gotSummary.Mode != models.RouteModePickup || gotSummary.OrgVehiclesUsed != 1 {
		t.Fatalf("summary = %#v", gotSummary)
	}
	if len(gotRoutes) != 1 {
		t.Fatalf("routes = %#v, want 1", gotRoutes)
	}
	route := gotRoutes[0]
	if route.TotalDistanceMeters != fullRouteDistance || route.TotalDropoffDistanceMeters != dropoffDistance || route.Mode != models.RouteModePickup {
		t.Fatalf("route distances/mode = %#v", route)
	}
	if route.OrgVehicleID != 3 || route.OrgVehicleName != "Van A" || route.DriverAddressName != "North Lot" {
		t.Fatalf("route vehicle/address snapshot = %#v", route)
	}
	if route.SnapshotVersion != 2 || !route.MetricsComplete {
		t.Fatalf("route snapshot version/metrics = %d/%v, want 2/true", route.SnapshotVersion, route.MetricsComplete)
	}
	if len(route.Stops) != 2 || route.Stops[0].ParticipantAddressName != "Rider Hall" || route.Stops[1].ParticipantAddressName != "South Dorm" || route.Stops[1].CumulativeDurationSecs != 900 {
		t.Fatalf("stops did not round-trip: %#v", route.Stops)
	}
}

func TestEventRepositoryPreservesLegacySnapshotVersion(t *testing.T) {
	store := postgrestest.Open(t)
	ctx := context.Background()

	created, err := store.Events().Create(ctx, &models.Event{EventDate: time.Now(), Mode: "dropoff"}, []models.EventRoute{{
		DriverID: 1, DriverName: "Driver", DriverAddress: "1 Driver Way", Mode: "dropoff", SnapshotVersion: 1,
	}}, nil)
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	_, routes, summary, err := store.Events().GetByID(ctx, created.ID)
	if err != nil {
		t.Fatalf("GetByID() error = %v", err)
	}
	if summary != nil {
		t.Fatalf("summary = %#v, want nil when none was saved", summary)
	}
	if len(routes) != 1 || routes[0].SnapshotVersion != 1 || routes[0].MetricsComplete || len(routes[0].Stops) != 0 {
		t.Fatalf("routes = %#v, want legacy v1 snapshot with incomplete metrics", routes)
	}
}

func TestEventRepositoryKeepsEveryStopOnItsOwnRoute(t *testing.T) {
	url := postgrestest.DatabaseURL(t)
	store := postgrestest.OpenURL(t, url)
	ctx := context.Background()

	stop := func(order int, participantID int64, addressName string, meters float64) models.EventRouteStop {
		return models.EventRouteStop{
			Order: order, ParticipantID: participantID, ParticipantName: "Passenger", ParticipantAddress: "1 Rider Road",
			ParticipantAddressName: addressName, DistanceFromPrevMeters: meters, CumulativeDistanceMeters: meters + 0.1,
			DurationFromPrevSecs: meters / 7, CumulativeDurationSecs: meters / 3,
		}
	}
	// Route order repeats and arrives unsorted, so only the generated ids keep saved routes in the order given.
	routes := []models.EventRoute{
		{
			RouteOrder: 1, DriverID: 1, DriverName: "Driver", DriverAddress: "1 Driver Way", DriverAddressName: "North Lot",
			EffectiveCapacity: 4, OrgVehicleID: 3, OrgVehicleName: "Van A",
			TotalDropoffDistanceMeters: 1700.25, DistanceToDriverHomeMeters: 600.5, TotalDistanceMeters: 2300.75,
			BaselineDurationSecs: 900.125, RouteDurationSecs: 1200.375, DetourSecs: 300.25, Mode: "pickup",
			DriverHandoff: "driver one", ParentHandoff: "parent one",
			Stops: []models.EventRouteStop{stop(2, 9, "South Dorm", 30), stop(0, 7, "", 10), stop(1, 8, "Rider Hall", 20)},
		},
		{
			RouteOrder: 0, DriverID: 1, DriverName: "Driver", DriverAddress: "1 Driver Way",
			OrgVehicleName: "Dropped without a vehicle id", Mode: "pickup", SnapshotVersion: 1,
		},
		{
			RouteOrder: 1, DriverID: 1, DriverName: "Driver", DriverAddress: "1 Driver Way", DriverAddressName: "North Lot",
			EffectiveCapacity: 4, OrgVehicleID: 5, Mode: "pickup", SnapshotVersion: 1, MetricsComplete: true,
			DriverHandoff: "driver three",
			Stops:         []models.EventRouteStop{stop(0, 7, "", 10)},
		},
		{
			RouteOrder: 0, DriverID: 2, DriverName: "Driver", DriverAddress: "1 Driver Way",
			EffectiveCapacity: 2, Mode: "pickup", SnapshotVersion: 2, ParentHandoff: "parent four",
			Stops: []models.EventRouteStop{stop(0, 8, "Rider Hall", 20), stop(1, 7, "South Dorm", 40)},
		},
	}

	created, err := store.Events().Create(ctx, &models.Event{EventDate: time.Now(), Mode: "pickup"}, routes, nil)
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	_, got, _, err := store.Events().GetByID(ctx, created.ID)
	if err != nil {
		t.Fatalf("GetByID() error = %v", err)
	}

	want := []models.EventRoute{routes[1], routes[3], routes[0], routes[2]}
	want[0].OrgVehicleName, want[0].Stops = "", []models.EventRouteStop{}
	want[1].MetricsComplete = true
	want[2].SnapshotVersion, want[2].MetricsComplete = 2, true
	want[2].Stops = []models.EventRouteStop{routes[0].Stops[1], routes[0].Stops[2], routes[0].Stops[0]}
	if len(got) != len(want) {
		t.Fatalf("routes = %#v, want %d", got, len(want))
	}
	for i := range got {
		if got[i].EventID != created.ID {
			t.Fatalf("route %d belongs to event %d, want %d", i, got[i].EventID, created.ID)
		}
		for j := range got[i].Stops {
			if got[i].Stops[j].EventRouteID != got[i].ID {
				t.Fatalf("route %d stop %d belongs to route id %d, want %d", i, j, got[i].Stops[j].EventRouteID, got[i].ID)
			}
			got[i].Stops[j].ID, got[i].Stops[j].EventRouteID = 0, 0
		}
		got[i].ID, got[i].EventID = 0, 0
		if !reflect.DeepEqual(got[i], want[i]) {
			t.Fatalf("route %d = %#v\nwant %#v", i, got[i], want[i])
		}
	}

	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	var addressNames, vehicleIDs, vehicleNames, emptyVehicleNames, stopAddressNames int
	if err := conn.QueryRow(ctx, `SELECT count(driver_address_name), count(org_vehicle_id), count(org_vehicle_name),
		count(*) FILTER (WHERE org_vehicle_name = ''),
		(SELECT count(participant_address_name) FROM event_route_stops) FROM event_routes`).Scan(
		&addressNames, &vehicleIDs, &vehicleNames, &emptyVehicleNames, &stopAddressNames); err != nil {
		t.Fatal(err)
	}
	if addressNames != 2 || vehicleIDs != 2 || vehicleNames != 2 || emptyVehicleNames != 1 || stopAddressNames != 4 {
		t.Fatalf("stored non-null address names/vehicle ids/vehicle names/empty vehicle names/stop address names = %d/%d/%d/%d/%d, want 2/2/2/1/4",
			addressNames, vehicleIDs, vehicleNames, emptyVehicleNames, stopAddressNames)
	}
}
