package handlers

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/aryan-binazir/ride-home-router/internal/database"
	"github.com/aryan-binazir/ride-home-router/internal/geocoding"
	"github.com/aryan-binazir/ride-home-router/internal/models"
	"github.com/aryan-binazir/ride-home-router/internal/routesession"
	"github.com/aryan-binazir/ride-home-router/internal/routing"
)

type routeCalculationKind int

var (
	errCoordinateRefresh        = errors.New("coordinate refresh failed")
	errActivityLocationNotFound = errors.New("activity location not found")
	errSomeParticipantsNotFound = errors.New("some participants not found")
	errSomeDriversNotFound      = errors.New("some drivers not found")
)

const (
	routeCalculationUnknown routeCalculationKind = iota
	routeCalculationSuccess
	routeCalculationShortage
	routeCalculationValidationFailure
	routeCalculationRouteFailure
	routeCalculationInternalFailure
)

type routeCalculationInput struct {
	ParticipantIDs        []int64
	DriverIDs             []int64
	ActivityLocationID    int64
	RouteTime             string
	Mode                  models.RouteMode
	OrgVehicleAssignments map[int64]int64
}

type routeCalculationOutcome struct {
	Kind     routeCalculationKind
	Result   *models.RoutingResult
	Session  routesession.Snapshot
	Shortage *routeCalculationShortageContext
	Err      error
}

type routeCalculationShortageContext struct {
	RoutingError          *routing.ErrRoutingFailed
	Drivers               []models.Driver
	AvailableOrgVehicles  []models.OrganizationVehicle
	ParticipantIDs        []int64
	DriverIDs             []int64
	ActivityLocation      *models.ActivityLocation
	Mode                  models.RouteMode
	UseMiles              bool
	RouteTime             string
	OrgVehicleAssignments map[int64]int64
	DriverOrgVehicles     map[int64]*models.OrganizationVehicle
}

type routeCalculation struct {
	geocoder geocoding.Geocoder
	db       database.DataStore
	router   routing.Router
	sessions *routesession.Store
}

func newRouteCalculation(db database.DataStore, router routing.Router, sessions *routesession.Store, geocoder geocoding.Geocoder) *routeCalculation {
	return &routeCalculation{db: db, router: router, sessions: sessions, geocoder: geocoder}
}

func (c *routeCalculation) calculate(ctx context.Context, input routeCalculationInput) routeCalculationOutcome {
	settings, err := c.db.Settings().Get(ctx)
	if err != nil {
		return routeCalculationOutcome{Kind: routeCalculationInternalFailure, Err: err}
	}
	activityLocation, err := c.db.ActivityLocations().GetByID(ctx, input.ActivityLocationID)
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			return routeCalculationOutcome{Kind: routeCalculationValidationFailure, Err: errActivityLocationNotFound}
		}
		return routeCalculationOutcome{Kind: routeCalculationInternalFailure, Err: err}
	}
	participants, err := c.db.Participants().GetByIDs(ctx, input.ParticipantIDs)
	if err != nil {
		return routeCalculationOutcome{Kind: routeCalculationInternalFailure, Err: err}
	}
	if len(participants) != len(input.ParticipantIDs) {
		return routeCalculationOutcome{Kind: routeCalculationValidationFailure, Err: errSomeParticipantsNotFound}
	}
	drivers, err := c.db.Drivers().GetByIDs(ctx, input.DriverIDs)
	if err != nil {
		return routeCalculationOutcome{Kind: routeCalculationInternalFailure, Err: err}
	}
	if len(drivers) != len(input.DriverIDs) {
		return routeCalculationOutcome{Kind: routeCalculationValidationFailure, Err: errSomeDriversNotFound}
	}
	driverVehicles, allFound, err := loadAssignedOrgVehicles(ctx, c.db.OrganizationVehicles(), input.OrgVehicleAssignments)
	if err != nil {
		return routeCalculationOutcome{Kind: routeCalculationInternalFailure, Err: err}
	}
	if !allFound {
		return routeCalculationOutcome{Kind: routeCalculationValidationFailure, Err: errSelectedVanNotFound}
	}
	if !c.refreshCoordinates(ctx, participants, drivers, activityLocation) {
		return routeCalculationOutcome{Kind: routeCalculationRouteFailure, Err: errCoordinateRefresh}
	}
	modifiedDrivers, driverOrgVehicles := applyOrgVehicleAssignments(drivers, driverVehicles)

	result, err := c.router.CalculateRoutes(ctx, &routing.RoutingRequest{
		InstituteCoords: activityLocation.GetCoords(),
		Participants:    participants,
		Drivers:         modifiedDrivers,
		Mode:            input.Mode,
	})
	if err != nil {
		if routingFailure, ok := err.(*routing.ErrRoutingFailed); ok {
			availableOrgVehicles, _ := c.db.OrganizationVehicles().List(ctx)
			return routeCalculationOutcome{
				Kind: routeCalculationShortage,
				Shortage: &routeCalculationShortageContext{
					RoutingError:          routingFailure,
					Drivers:               drivers,
					AvailableOrgVehicles:  availableOrgVehicles,
					ParticipantIDs:        input.ParticipantIDs,
					DriverIDs:             input.DriverIDs,
					ActivityLocation:      activityLocation,
					Mode:                  input.Mode,
					UseMiles:              settings.UseMiles,
					RouteTime:             input.RouteTime,
					OrgVehicleAssignments: input.OrgVehicleAssignments,
					DriverOrgVehicles:     driverOrgVehicles,
				},
			}
		}
		return routeCalculationOutcome{Kind: routeCalculationRouteFailure, Err: err}
	}
	if err := ctx.Err(); err != nil {
		return routeCalculationOutcome{Kind: routeCalculationRouteFailure, Err: err}
	}

	applyAssignedOrgVehicleMetadata(result.Routes, driverOrgVehicles)
	result.Summary.OrgVehiclesUsed = countUsedOrgVehicles(result.Routes)
	session, err := c.sessions.CreateContext(ctx, routesession.CreateInput{
		Routes: result.Routes, SelectedDrivers: modifiedDrivers, ActivityLocation: activityLocation,
		UseMiles: settings.UseMiles, RouteTime: input.RouteTime, Mode: input.Mode, DriverOrgVehicles: driverOrgVehicles,
	})
	if err != nil {
		return routeCalculationOutcome{Kind: routeCalculationInternalFailure, Err: err}
	}
	if err := ctx.Err(); err != nil {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		if cleanupErr := c.sessions.DeleteContext(cleanupCtx, session.ID); cleanupErr != nil {
			slog.Error("Delete canceled route session", "error", fmt.Sprint(cleanupErr))
		}
		return routeCalculationOutcome{Kind: routeCalculationRouteFailure, Err: err}
	}

	return routeCalculationOutcome{
		Kind:    routeCalculationSuccess,
		Result:  result,
		Session: session,
	}
}

const refreshBudget = 5 * time.Second

func (c *routeCalculation) refreshCoordinates(ctx context.Context, participants []models.Participant, drivers []models.Driver, location *models.ActivityLocation) bool {
	started := time.Now()
	type target struct {
		lat, lng *float64
		at       *time.Time
		persist  func(context.Context, models.Coordinates, time.Time) error
	}
	byAddress := make(map[string][]target)
	addressFor := make(map[string]string)
	var order []string
	add := func(address string, at *time.Time, lat, lng *float64, persist func(context.Context, models.Coordinates, time.Time) error) {
		if models.CoordinatesFresh(*at, started) {
			return
		}
		key := strings.ToLower(strings.Join(strings.Fields(address), " "))
		if _, seen := byAddress[key]; !seen {
			order = append(order, key)
			addressFor[key] = address
		}
		byAddress[key] = append(byAddress[key], target{lat: lat, lng: lng, at: at, persist: persist})
	}
	for i := range participants {
		p := &participants[i]
		add(p.Address, &p.GeocodedAt, &p.Lat, &p.Lng, func(ctx context.Context, coords models.Coordinates, at time.Time) error {
			return c.db.Participants().UpdateCoordinates(ctx, p.ID, p.Address, coords, at)
		})
	}
	for i := range drivers {
		d := &drivers[i]
		add(d.Address, &d.GeocodedAt, &d.Lat, &d.Lng, func(ctx context.Context, coords models.Coordinates, at time.Time) error {
			return c.db.Drivers().UpdateCoordinates(ctx, d.ID, d.Address, coords, at)
		})
	}
	if location != nil {
		add(location.Address, &location.GeocodedAt, &location.Lat, &location.Lng, func(ctx context.Context, coords models.Coordinates, at time.Time) error {
			return c.db.ActivityLocations().UpdateCoordinates(ctx, location.ID, location.Address, coords, at)
		})
	}
	if len(order) == 0 {
		return true
	}
	if c.geocoder == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, refreshBudget)
	defer cancel()
	var refreshed, failed atomic.Int32
	var wg sync.WaitGroup
	slots := make(chan struct{}, 4)
	for _, key := range order {
		targets := byAddress[key]
		address := addressFor[key]
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			result, err := c.geocoder.GeocodeWithRetry(ctx, address, 3)
			if err != nil || result == nil {
				failed.Add(1)
				return
			}
			now := time.Now()
			for _, t := range targets {
				if err := t.persist(ctx, result.Coords, now); err != nil {
					failed.Add(1)
					continue
				}
				*t.lat, *t.lng, *t.at = result.Coords.Lat, result.Coords.Lng, now
				refreshed.Add(1)
			}
		})
	}
	wg.Wait()
	slog.Info("Refresh addresses",
		"component", "geocoding",
		"addresses", len(order),
		"refreshed", refreshed.Load(),
		"failed", failed.Load(),
	)
	return failed.Load() == 0
}
