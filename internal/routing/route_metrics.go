package routing

import (
	"context"
	"fmt"

	"github.com/aryan-binazir/ride-home-router/internal/distance"
	"github.com/aryan-binazir/ride-home-router/internal/models"
)

type routeContext struct {
	distanceCalc    distance.Lookup
	solveDistances  *solveDistanceLookup
	instituteCoords models.Coordinates
	institutePoint  int
	mode            RouteMode
	participants    map[*models.Participant]participantFacts
	driverPoints    map[*models.Driver]int
}

type participantFacts struct {
	household string
	bearing   float64
	point     int
}

func (rc *routeContext) prepareParticipants(participants []*models.Participant) {
	rc.participants = make(map[*models.Participant]participantFacts, len(participants))
	for _, p := range participants {
		if p != nil {
			rc.participants[p] = participantFacts{
				household: householdKey(p),
				bearing:   bearingFromInstitute(rc.instituteCoords, p.GetCoords()),
				point:     rc.solveDistances.pointIndex(p.GetCoords()),
			}
		}
	}
}

func (rc routeContext) householdKey(p *models.Participant) string {
	if facts, ok := rc.participants[p]; ok {
		return facts.household
	}
	return householdKey(p)
}

type routeStopMetric struct {
	DistanceFromPrevMeters   float64
	CumulativeDistanceMeters float64
	DurationFromPrevSecs     float64
	CumulativeDurationSecs   float64
}

type routeMetrics struct {
	Stops                   []routeStopMetric
	TotalStopDistanceMeters float64
	FinalLegDistanceMeters  float64
	TotalDistanceMeters     float64
	TotalStopDurationSecs   float64
	RouteDurationSecs       float64
	BaselineDurationSecs    float64
	DetourSecs              float64
}

func newRouteContext(distanceCalc distance.Lookup, instituteCoords models.Coordinates, mode RouteMode) routeContext {
	solveDistances, _ := distanceCalc.(*solveDistanceLookup)
	return routeContext{
		distanceCalc:    distanceCalc,
		solveDistances:  solveDistances,
		instituteCoords: instituteCoords,
		institutePoint:  solveDistances.pointIndex(instituteCoords),
		mode:            normalizeRouteMode(mode),
	}
}

func (rc routeContext) distanceValue(ctx context.Context, origin, destination models.Coordinates) (distance.DistanceResult, error) {
	if rc.solveDistances != nil {
		return rc.solveDistances.distanceValue(ctx, origin, destination)
	}
	result, err := rc.distanceCalc.GetDistance(ctx, origin, destination)
	if err != nil {
		return distance.DistanceResult{}, err
	}
	return *result, nil
}

func (rc routeContext) pointDistance(ctx context.Context, fromPoint, toPoint int, origin, destination models.Coordinates) (distance.DistanceResult, error) {
	if fromPoint >= 0 && toPoint >= 0 {
		return rc.solveDistances.distanceByIdx(ctx, fromPoint, toPoint, origin, destination)
	}
	return rc.distanceValue(ctx, origin, destination)
}

func (rc routeContext) origin(driver *models.Driver) models.Coordinates {
	if rc.mode == RouteModePickup {
		return driver.GetCoords()
	}
	return rc.instituteCoords
}

func (rc routeContext) destination(driver *models.Driver) models.Coordinates {
	if rc.mode == RouteModePickup {
		return rc.instituteCoords
	}
	return driver.GetCoords()
}

func (rc routeContext) riderScore(ctx context.Context, driver *models.Driver, stops []*models.Participant) (float64, error) {
	if driver == nil {
		return 0, fmt.Errorf("route driver is required")
	}
	if len(stops) == 0 {
		return 0, nil
	}

	total := 0.0
	cumulative := 0.0
	prev := rc.origin(driver)
	for i, stop := range stops {
		if stop == nil {
			return 0, fmt.Errorf("route stop %d is missing participant data", i)
		}

		dist, err := rc.distanceValue(ctx, prev, stop.GetCoords())
		if err != nil {
			return 0, err
		}
		cumulative += dist.DurationSecs
		total += cumulative
		prev = stop.GetCoords()
	}

	return total, nil
}

func (rc routeContext) evaluateParticipants(ctx context.Context, driver *models.Driver, stops []*models.Participant) (*routeMetrics, error) {
	if driver == nil {
		return nil, fmt.Errorf("route driver is required")
	}

	metrics := &routeMetrics{
		Stops: make([]routeStopMetric, len(stops)),
	}

	if len(stops) == 0 {
		return metrics, nil
	}

	origin := rc.origin(driver)
	destination := rc.destination(driver)
	prev := origin

	for i, stop := range stops {
		if stop == nil {
			return nil, fmt.Errorf("route stop %d is missing participant data", i)
		}

		dist, err := rc.distanceValue(ctx, prev, stop.GetCoords())
		if err != nil {
			return nil, err
		}

		metrics.TotalStopDistanceMeters += dist.DistanceMeters
		metrics.TotalStopDurationSecs += dist.DurationSecs
		metrics.Stops[i] = routeStopMetric{
			DistanceFromPrevMeters:   dist.DistanceMeters,
			CumulativeDistanceMeters: metrics.TotalStopDistanceMeters,
			DurationFromPrevSecs:     dist.DurationSecs,
			CumulativeDurationSecs:   metrics.TotalStopDurationSecs,
		}
		prev = stop.GetCoords()
	}

	finalLeg, err := rc.distanceValue(ctx, prev, destination)
	if err != nil {
		return nil, err
	}
	baseline, err := rc.distanceValue(ctx, origin, destination)
	if err != nil {
		return nil, err
	}

	metrics.FinalLegDistanceMeters = finalLeg.DistanceMeters
	metrics.TotalDistanceMeters = metrics.TotalStopDistanceMeters + finalLeg.DistanceMeters
	metrics.RouteDurationSecs = metrics.TotalStopDurationSecs + finalLeg.DurationSecs
	metrics.BaselineDurationSecs = baseline.DurationSecs
	metrics.DetourSecs = metrics.RouteDurationSecs - baseline.DurationSecs

	return metrics, nil
}

func (rc routeContext) groupInsertionDeltaRiderScoreFrom(ctx context.Context, driver *models.Driver, stops []*models.Participant, group *participantGroup, pos int, before float64) (float64, error) {
	if driver == nil {
		return 0, fmt.Errorf("route driver is required")
	}
	if group == nil || len(group.members) == 0 {
		return 0, nil
	}

	afterStops := insertParticipantsAt(stops, group.members, pos)
	after, err := rc.riderScore(ctx, driver, afterStops)
	if err != nil {
		return 0, err
	}

	return after - before, nil
}

func (rc routeContext) applyMetrics(route *models.CalculatedRoute, metrics *routeMetrics) {
	for i := range route.Stops {
		route.Stops[i].Order = i
		route.Stops[i].DistanceFromPrevMeters = metrics.Stops[i].DistanceFromPrevMeters
		route.Stops[i].CumulativeDistanceMeters = metrics.Stops[i].CumulativeDistanceMeters
		route.Stops[i].DurationFromPrevSecs = metrics.Stops[i].DurationFromPrevSecs
		route.Stops[i].CumulativeDurationSecs = metrics.Stops[i].CumulativeDurationSecs
	}

	route.TotalDropoffDistanceMeters = metrics.TotalStopDistanceMeters
	route.DistanceToDriverHomeMeters = metrics.FinalLegDistanceMeters
	route.TotalDistanceMeters = metrics.TotalDistanceMeters
	route.BaselineDurationSecs = metrics.BaselineDurationSecs
	route.RouteDurationSecs = metrics.RouteDurationSecs
	route.DetourSecs = metrics.DetourSecs
	route.Mode = rc.mode
	if route.EffectiveCapacity == 0 && route.Driver != nil {
		route.EffectiveCapacity = route.Driver.VehicleCapacity
	}
}

func PopulateRouteMetrics(ctx context.Context, distanceCalc distance.Lookup, instituteCoords models.Coordinates, mode RouteMode, route *models.CalculatedRoute) error {
	if route == nil {
		return fmt.Errorf("route is required")
	}

	rc := newRouteContext(distanceCalc, instituteCoords, mode)
	participants := make([]*models.Participant, len(route.Stops))
	for i := range route.Stops {
		participants[i] = route.Stops[i].Participant
	}

	metrics, err := rc.evaluateParticipants(ctx, route.Driver, participants)
	if err != nil {
		return err
	}

	rc.applyMetrics(route, metrics)

	return nil
}

func OptimizeRouteOrder(ctx context.Context, distanceCalc distance.Lookup, instituteCoords models.Coordinates, mode RouteMode, route *models.CalculatedRoute) error {
	if route == nil {
		return fmt.Errorf("route is required")
	}
	if route.Driver == nil {
		return fmt.Errorf("route driver is required")
	}

	rc := newRouteContext(distanceCalc, instituteCoords, mode)
	participants := make([]*models.Participant, len(route.Stops))
	for i := range route.Stops {
		participants[i] = route.Stops[i].Participant
	}

	rc.prepareParticipants(participants)

	driverID := route.Driver.ID
	routes := map[int64]*balancedRoute{
		driverID: {
			driver: route.Driver,
			stops:  participants,
		},
	}
	if err := rc.optimizeRouteOrders(ctx, routes, []int64{driverID}); err != nil {
		return err
	}
	optimized := routes[driverID].stops

	working := *route
	working.Stops = make([]models.RouteStop, len(optimized))
	for i, participant := range optimized {
		working.Stops[i].Participant = participant
	}
	if err := PopulateRouteMetrics(ctx, distanceCalc, instituteCoords, mode, &working); err != nil {
		return err
	}

	*route = working
	return nil
}
