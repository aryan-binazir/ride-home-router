package routing

import (
	"context"
	"fmt"
	"math"
	"slices"

	"github.com/aryan-binazir/ride-home-router/internal/models"
)

type routeObjectiveMetrics struct {
	latestParticipantCompletion    float64
	aggregateParticipantCompletion float64
	driverDetour                   float64
	driveDuration                  float64
	corridorSpread                 int
	used                           bool
}

type solutionScore struct {
	corridorSpread                 int
	latestParticipantCompletion    float64
	maxDriverDetour                float64
	aggregateParticipantCompletion float64
	aggregateDriveDuration         float64
	usedDrivers                    int
}

func (score solutionScore) comparePrefix(other solutionScore) (better, decided bool) {
	if score.usedDrivers != other.usedDrivers {
		return score.usedDrivers > other.usedDrivers, true
	}
	if score.corridorSpread != other.corridorSpread {
		return score.corridorSpread < other.corridorSpread, true
	}
	for _, values := range [][2]float64{{score.latestParticipantCompletion, other.latestParticipantCompletion}, {score.maxDriverDetour, other.maxDriverDetour}} {
		if values[0] < values[1]-scoreImprovementEpsilon {
			return true, true
		}
		if values[0] > values[1]+scoreImprovementEpsilon {
			return false, true
		}
	}
	return false, false
}

func (score solutionScore) betterThan(other solutionScore) bool {
	if better, decided := score.comparePrefix(other); decided {
		return better
	}
	for _, values := range [][2]float64{{score.aggregateParticipantCompletion, other.aggregateParticipantCompletion}, {score.aggregateDriveDuration, other.aggregateDriveDuration}} {
		if values[0] < values[1]-scoreImprovementEpsilon {
			return true
		}
		if values[0] > values[1]+scoreImprovementEpsilon {
			return false
		}
	}
	return false
}

func (rc routeContext) evaluateRouteObjective(ctx context.Context, driver *models.Driver, stops []*models.Participant, knownSpread ...int) (routeObjectiveMetrics, error) {
	if len(stops) == 0 {
		return routeObjectiveMetrics{}, nil
	}
	if driver == nil {
		return routeObjectiveMetrics{}, fmt.Errorf("route driver is required")
	}
	result := routeObjectiveMetrics{used: true}
	origin, destination := rc.origin(driver), rc.destination(driver)
	originPoint, destinationPoint := rc.institutePoint, noSolvePoint
	if point, ok := rc.driverPoints[driver]; ok {
		destinationPoint = point
	}
	if rc.mode == RouteModePickup {
		originPoint, destinationPoint = destinationPoint, originPoint
	}
	prev, prevPoint := origin, originPoint
	cumulative := 0.0
	sumOfPickupTimes := 0.0
	firstRiderBoardedAt := -1.0
	for i, stop := range stops {
		if stop == nil {
			return routeObjectiveMetrics{}, fmt.Errorf("route stop %d is missing participant data", i)
		}
		coords, point := stop.GetCoords(), noSolvePoint
		if facts, ok := rc.participants[stop]; ok {
			point = facts.point
		}
		leg, err := rc.pointDistance(ctx, prevPoint, point, prev, coords)
		if err != nil {
			return routeObjectiveMetrics{}, err
		}
		cumulative += leg.DurationSecs
		if rc.mode != RouteModePickup {
			result.latestParticipantCompletion = max(result.latestParticipantCompletion, cumulative)
			result.aggregateParticipantCompletion += cumulative
		}
		if rc.mode == RouteModePickup {
			sumOfPickupTimes += cumulative
			if firstRiderBoardedAt < 0 {
				firstRiderBoardedAt = cumulative
			}
		}
		prev, prevPoint = coords, point
	}
	finalLeg, err := rc.pointDistance(ctx, prevPoint, destinationPoint, prev, destination)
	if err != nil {
		return routeObjectiveMetrics{}, err
	}
	baseline, err := rc.pointDistance(ctx, originPoint, destinationPoint, origin, destination)
	if err != nil {
		return routeObjectiveMetrics{}, err
	}
	result.driveDuration = cumulative + finalLeg.DurationSecs
	result.driverDetour = result.driveDuration - baseline.DurationSecs
	if len(knownSpread) != 0 {
		result.corridorSpread = knownSpread[0]
	} else {
		result.corridorSpread = int(math.Round(rc.routeCorridorSpread(stops) / 10.0))
	}
	if rc.mode == RouteModePickup {
		result.latestParticipantCompletion, result.aggregateParticipantCompletion = pickupRiderTimeAboard(result.driveDuration, firstRiderBoardedAt, sumOfPickupTimes, len(stops))
	}
	return result, nil
}

func pickupRiderTimeAboard(driveDuration, firstRiderBoardedAt, sumOfPickupTimes float64, riders int) (longest, total float64) {
	return driveDuration - firstRiderBoardedAt, driveDuration*float64(riders) - sumOfPickupTimes
}

func scoreSolution(routeMetrics map[int64]routeObjectiveMetrics, driverIDs []int64) solutionScore {
	result := solutionScore{maxDriverDetour: math.Inf(-1)}
	for _, driverID := range driverIDs {
		metrics := routeMetrics[driverID]
		if !metrics.used {
			continue
		}
		result.latestParticipantCompletion = max(result.latestParticipantCompletion, metrics.latestParticipantCompletion)
		result.maxDriverDetour = max(result.maxDriverDetour, metrics.driverDetour)
		result.aggregateParticipantCompletion += metrics.aggregateParticipantCompletion
		result.aggregateDriveDuration += metrics.driveDuration
		result.corridorSpread += metrics.corridorSpread
		result.usedDrivers++
	}
	if result.usedDrivers == 0 {
		result.maxDriverDetour = 0
	}
	return result
}

// scoreOrderedSolution scores base with the entries at the ascending affected
// positions replaced by current. Totals are added in position order, which
// fixes their last bits.
func scoreOrderedSolution(base []routeObjectiveMetrics, affected []int, current []routeObjectiveMetrics) solutionScore {
	result := solutionScore{maxDriverDetour: math.Inf(-1)}
	next := 0
	for i := range base {
		metrics := &base[i]
		if next < len(affected) && affected[next] == i {
			metrics = &current[next]
			next++
		}
		if !metrics.used {
			continue
		}
		result.latestParticipantCompletion = max(result.latestParticipantCompletion, metrics.latestParticipantCompletion)
		result.maxDriverDetour = max(result.maxDriverDetour, metrics.driverDetour)
		result.aggregateParticipantCompletion += metrics.aggregateParticipantCompletion
		result.aggregateDriveDuration += metrics.driveDuration
		result.corridorSpread += metrics.corridorSpread
		result.usedDrivers++
	}
	if result.usedDrivers == 0 {
		result.maxDriverDetour = 0
	}
	return result
}

func bearingFromInstitute(institute, coordinate models.Coordinates) float64 {
	instituteLatitudeRadians := institute.Lat * math.Pi / 180
	deltaLatitude := coordinate.Lat - institute.Lat
	deltaLongitude := math.Remainder(coordinate.Lng-institute.Lng, 360)
	bearing := math.Atan2(deltaLongitude*math.Cos(instituteLatitudeRadians), deltaLatitude) * 180 / math.Pi
	return math.Mod(bearing+360, 360)
}

func (rc routeContext) routeCorridorSpread(stops []*models.Participant) float64 {
	if len(stops) <= 1 {
		return 0
	}

	var buffer [16]float64
	bearings := buffer[:0]
	for _, stop := range stops {
		if facts, ok := rc.participants[stop]; ok {
			bearings = append(bearings, facts.bearing)
		} else {
			bearings = append(bearings, bearingFromInstitute(rc.instituteCoords, stop.GetCoords()))
		}
	}
	slices.Sort(bearings)

	largestGap := bearings[0] + 360 - bearings[len(bearings)-1]
	for i := 1; i < len(bearings); i++ {
		largestGap = max(largestGap, bearings[i]-bearings[i-1])
	}
	return 360 - largestGap
}
