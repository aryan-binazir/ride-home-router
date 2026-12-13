package routing

import (
	"context"
	"errors"
	"math"

	"github.com/aryan-binazir/ride-home-router/internal/distance"
	"github.com/aryan-binazir/ride-home-router/internal/models"
)

func prepareSolveDistances(ctx context.Context, source distance.SolveSource, req *RoutingRequest) (*solveDistanceLookup, error) {
	if local, ok := source.(interface{ NoPrewarm() bool }); !ok || !local.NoPrewarm() {
		pairs, err := collectSolveDistancePairs(ctx, normalizeRouteMode(req.Mode), req.InstituteCoords, req.Participants, req.Drivers)
		if err != nil {
			return nil, err
		}
		if len(pairs) > 0 {
			if err := source.PrewarmPairs(ctx, pairs); err != nil {
				return nil, err
			}
		}
	}

	lookup := &solveDistanceLookup{
		source: source,
		points: make(map[[2]uint64]int, 1+len(req.Participants)+len(req.Drivers)),
		values: make(map[solvePairKey]distance.DistanceResult),
	}
	addPoint := func(coords models.Coordinates) {
		key := makeSolvePointKey(coords)
		if _, ok := lookup.points[key]; !ok {
			lookup.points[key] = len(lookup.keys)
			lookup.keys = append(lookup.keys, key)
		}
	}
	addPoint(req.InstituteCoords)
	for i := range req.Participants {
		addPoint(req.Participants[i].GetCoords())
	}
	for i := range req.Drivers {
		addPoint(req.Drivers[i].GetCoords())
	}
	if n := len(lookup.keys); n <= denseDistancePointCap {
		lookup.dense = make([]distance.DistanceResult, n*n)
		lookup.valid = make([]bool, n*n)
	}
	return lookup, nil
}

func collectSolveDistancePairs(ctx context.Context, mode RouteMode, institute models.Coordinates, participants []models.Participant, drivers []models.Driver) ([]distance.DistancePair, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	type point struct {
		coords models.Coordinates
		key    [2]uint64
	}
	preparePoint := func(coords models.Coordinates) point {
		return point{coords: coords, key: makeSolvePointKey(coords)}
	}
	institutePoint := preparePoint(institute)
	participantKeys := make(map[[2]uint64]struct{}, len(participants))
	for i := range participants {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		participantKeys[preparePoint(participants[i].GetCoords()).key] = struct{}{}
	}
	driverKeys := make(map[[2]uint64]struct{}, len(drivers))
	for i := range drivers {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		driverKeys[preparePoint(drivers[i].GetCoords()).key] = struct{}{}
	}
	n, d := min(len(participantKeys), pairHintLocationCap), min(len(driverKeys), pairHintLocationCap)
	hint := min(n*n+n*d+d, pairHintCap)
	seen := make(map[solvePairKey]struct{}, hint)
	pairs := make([]distance.DistancePair, 0, hint)

	addPair := func(origin, dest point) {
		if distance.SamePoint(origin.coords, dest.coords) {
			return
		}
		key := solvePairKey{origin.key[0], origin.key[1], dest.key[0], dest.key[1]}
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		pairs = append(pairs, distance.DistancePair{Origin: origin.coords, Destination: dest.coords})
	}

	participantCoords := make([]point, len(participants))
	for i := range participants {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		participantCoords[i] = preparePoint(participants[i].GetCoords())
	}

	driverCoords := make([]point, len(drivers))
	for i := range drivers {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		driverCoords[i] = preparePoint(drivers[i].GetCoords())
	}

	if mode == RouteModePickup {
		for _, driverCoord := range driverCoords {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			for _, participantCoord := range participantCoords {
				addPair(driverCoord, participantCoord)
			}
			addPair(driverCoord, institutePoint)
		}
		for i := range participantCoords {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			for j := range participantCoords {
				if i == j {
					continue
				}
				addPair(participantCoords[i], participantCoords[j])
			}
			addPair(participantCoords[i], institutePoint)
		}
		return pairs, nil
	}

	for _, participantCoord := range participantCoords {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		addPair(institutePoint, participantCoord)
	}
	for i := range participantCoords {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for j := range participantCoords {
			if i == j {
				continue
			}
			addPair(participantCoords[i], participantCoords[j])
		}
		for _, driverCoord := range driverCoords {
			addPair(participantCoords[i], driverCoord)
		}
	}
	for _, driverCoord := range driverCoords {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		addPair(institutePoint, driverCoord)
	}

	return pairs, nil
}

// solveDistanceLookup memoizes source distances for one solve. Each rounded
// coordinate in the request has a point index; pairs of indexed points live in
// the dense table, and every other pair in values.
type solveDistanceLookup struct {
	source distance.Lookup
	points map[[2]uint64]int
	keys   [][2]uint64
	dense  []distance.DistanceResult
	valid  []bool
	values map[solvePairKey]distance.DistanceResult
}

type solvePairKey [4]uint64

const (
	pairHintLocationCap   = 1024
	pairHintCap           = 1 << 20
	denseDistancePointCap = 1024
	canonicalNaNBits      = 0x7ff8000000000000
	noSolvePoint          = -1
)

func makeSolvePointKey(coords models.Coordinates) [2]uint64 {
	var key [2]uint64
	for i, value := range [2]float64{coords.Lat, coords.Lng} {
		value = models.RoundCoordinate(value)
		if math.IsNaN(value) {
			key[i] = canonicalNaNBits
		} else {
			key[i] = math.Float64bits(value)
		}
	}
	return key
}

func makeSolvePairKey(origin, dest models.Coordinates) solvePairKey {
	originKey, destKey := makeSolvePointKey(origin), makeSolvePointKey(dest)
	return solvePairKey{originKey[0], originKey[1], destKey[0], destKey[1]}
}

func (l *solveDistanceLookup) pointIndex(coords models.Coordinates) int {
	if l == nil {
		return noSolvePoint
	}
	if index, ok := l.points[makeSolvePointKey(coords)]; ok {
		return index
	}
	return noSolvePoint
}

func (l *solveDistanceLookup) GetDistance(ctx context.Context, origin, dest models.Coordinates) (*distance.DistanceResult, error) {
	value, err := l.distanceValue(ctx, origin, dest)
	if err != nil {
		return nil, err
	}
	return &value, nil
}

func (l *solveDistanceLookup) distanceValue(ctx context.Context, origin, dest models.Coordinates) (distance.DistanceResult, error) {
	return l.distanceByIdx(ctx, l.pointIndex(origin), l.pointIndex(dest), origin, dest)
}

// distanceByIdx looks a pair up by point index, or by coordinates when either
// index is noSolvePoint. A miss asks the source with the caller's unrounded
// coordinates, so the indexes cannot stand in for them.
func (l *solveDistanceLookup) distanceByIdx(ctx context.Context, fromIdx, toIdx int, origin, dest models.Coordinates) (distance.DistanceResult, error) {
	if err := ctx.Err(); err != nil {
		return distance.DistanceResult{}, err
	}
	if fromIdx >= 0 && toIdx >= 0 && l.dense != nil {
		off := fromIdx*len(l.keys) + toIdx
		if l.valid[off] {
			return l.dense[off], nil
		}
		result, err := l.sourceDistance(ctx, origin, dest)
		if err != nil {
			return distance.DistanceResult{}, err
		}
		l.dense[off], l.valid[off] = result, true
		return result, nil
	}
	var key solvePairKey
	if fromIdx >= 0 && toIdx >= 0 {
		key = solvePairKey{l.keys[fromIdx][0], l.keys[fromIdx][1], l.keys[toIdx][0], l.keys[toIdx][1]}
	} else {
		key = makeSolvePairKey(origin, dest)
	}
	if cached, ok := l.values[key]; ok {
		return cached, nil
	}
	result, err := l.sourceDistance(ctx, origin, dest)
	if err != nil {
		return distance.DistanceResult{}, err
	}
	l.values[key] = result
	return result, nil
}

func (l *solveDistanceLookup) sourceDistance(ctx context.Context, origin, dest models.Coordinates) (distance.DistanceResult, error) {
	result, err := l.source.GetDistance(ctx, origin, dest)
	if err != nil {
		return distance.DistanceResult{}, err
	}
	if result == nil {
		return distance.DistanceResult{}, errors.New("distance lookup returned no result")
	}
	return *result, nil
}
