package routing

import (
	"context"
	"errors"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/aryan-binazir/ride-home-router/internal/distance"
	"github.com/aryan-binazir/ride-home-router/internal/models"
)

const (
	assignmentBatchSize       = 32
	maxExtraAssignmentWorkers = 3
)

var assignmentWorkerSlots = make(chan struct{}, maxExtraAssignmentWorkers)

var errUncachedCandidate = errors.New("candidate needs a serial distance lookup")

// uncachedCandidateSource stands in for the real source in the lookup that
// search workers share, so they only read distances the solve already holds.
type uncachedCandidateSource struct{}

func (uncachedCandidateSource) GetDistance(context.Context, models.Coordinates, models.Coordinates) (*distance.DistanceResult, error) {
	return nil, errUncachedCandidate
}

// assignmentCandidate gives two drivers new stops. first and second are
// positions in the solution's driver order, with first before second.
type assignmentCandidate struct {
	first, second           int
	firstStops, secondStops []*models.Participant
}

type assignmentEvaluation struct {
	firstStops, secondStops []*models.Participant
	score                   solutionScore
	err                     error
	panicked                bool
	panicValue              any
}

func (candidate assignmentCandidate) evaluate(ctx context.Context, rc routeContext, drivers []*models.Driver, metrics []routeObjectiveMetrics) assignmentEvaluation {
	affected := [2]int{candidate.first, candidate.second}
	stops := [2][]*models.Participant{candidate.firstStops, candidate.secondStops}
	score, err := rc.optimizeStopsForSolution(ctx, drivers, metrics, affected[:], stops[:], false)
	return assignmentEvaluation{firstStops: stops[0], secondStops: stops[1], score: score, err: err}
}

func evaluateAssignmentBatch(parent context.Context, rc routeContext, drivers []*models.Driver, metrics []routeObjectiveMetrics, candidates []assignmentCandidate) []assignmentEvaluation {
	results := make([]assignmentEvaluation, len(candidates))
	extra := 0
	for range min(runtime.GOMAXPROCS(0)-1, cap(assignmentWorkerSlots), len(candidates)-1) {
		select {
		case assignmentWorkerSlots <- struct{}{}:
			extra++
		default:
		}
	}
	if extra == 0 {
		for i, candidate := range candidates {
			results[i] = candidate.evaluate(parent, rc, drivers, metrics)
			if results[i].err != nil {
				break
			}
		}
		return results
	}
	ctx, cancel := context.WithCancel(parent)
	var workers sync.WaitGroup
	defer func() {
		cancel()
		workers.Wait()
		for range extra {
			<-assignmentWorkerSlots
		}
	}()
	cached := *rc.solveDistances
	cached.source = uncachedCandidateSource{}
	local := rc
	local.distanceCalc, local.solveDistances = &cached, &cached
	var next atomic.Int64
	run := func() {
		for {
			if ctx.Err() != nil {
				return
			}
			i := int(next.Add(1)) - 1
			if i >= len(candidates) {
				return
			}
			func() {
				completed := false
				defer func() {
					if !completed {
						results[i] = assignmentEvaluation{panicked: true, panicValue: recover()}
					}
				}()
				results[i] = candidates[i].evaluate(ctx, local, drivers, metrics)
				completed = true
			}()
		}
	}
	for range extra {
		workers.Go(run)
	}
	run()
	workers.Wait()
	return results
}

type assignmentChange struct {
	first, second           int
	firstStops, secondStops []*models.Participant
	score                   solutionScore
	found                   bool
}

func optimizeAssignments(ctx context.Context, rc routeContext, routes map[int64]*balancedRoute, driverIDs []int64) (int, error) {
	slices.Sort(driverIDs)
	candidateEvaluations := 0
	drivers := make([]*models.Driver, len(driverIDs))
	routeMetrics := make([]routeObjectiveMetrics, len(driverIDs))
	for i, driverID := range driverIDs {
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		default:
		}

		drivers[i] = routes[driverID].driver
		metrics, err := rc.evaluateRouteObjective(ctx, drivers[i], routes[driverID].stops)
		if err != nil {
			return 0, err
		}
		routeMetrics[i] = metrics
	}

	const maxIterations = 50
	for iteration := range maxIterations {
		select {
		case <-ctx.Done():
			return iteration, ctx.Err()
		default:
		}

		currentScore := scoreOrderedSolution(routeMetrics, nil, nil)
		best := assignmentChange{}
		budgetExhausted := false

		parallel := rc.solveDistances != nil && runtime.GOMAXPROCS(0) > 1
		var pending []assignmentCandidate
		if parallel {
			pending = make([]assignmentCandidate, 0, assignmentBatchSize)
		}
		accept := func(candidate assignmentCandidate, result assignmentEvaluation) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if result.panicked {
				panic(result.panicValue)
			}
			if result.err == errUncachedCandidate {
				result = candidate.evaluate(ctx, rc, drivers, routeMetrics)
			}
			if result.err != nil {
				return result.err
			}
			if !result.score.betterThan(currentScore) || best.found && !result.score.betterThan(best.score) {
				return nil
			}
			best = assignmentChange{
				first: candidate.first, second: candidate.second,
				firstStops: result.firstStops, secondStops: result.secondStops, score: result.score, found: true,
			}
			return nil
		}
		flush := func() error {
			if len(pending) == 0 {
				return ctx.Err()
			}
			results := evaluateAssignmentBatch(ctx, rc, drivers, routeMetrics, pending)
			misses := 0
			for _, result := range results {
				if result.err == errUncachedCandidate {
					misses++
				}
			}
			if misses*2 > len(pending) {
				parallel = false
			}
			for i, candidate := range pending {
				if err := accept(candidate, results[i]); err != nil {
					return err
				}
			}
			clear(pending)
			pending = pending[:0]
			return nil
		}
		considerCandidate := func(candidate assignmentCandidate) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if candidateEvaluations >= maxAssignmentCandidateEvaluations {
				budgetExhausted = true
				return nil
			}
			candidateEvaluations++
			if !parallel {
				return accept(candidate, candidate.evaluate(ctx, rc, drivers, routeMetrics))
			}
			pending = append(pending, candidate)
			if len(pending) == assignmentBatchSize {
				return flush()
			}
			return nil
		}
		consider := func(first, second int, firstStops, secondStops []*models.Participant) error {
			if first > second {
				first, second, firstStops, secondStops = second, first, secondStops, firstStops
			}
			return considerCandidate(assignmentCandidate{first: first, second: second, firstStops: firstStops, secondStops: secondStops})
		}

	routeActivationSearch:
		for sourceIndex, sourceDriverID := range driverIDs {
			sourceRoute := routes[sourceDriverID]
			sourceBlocks := rc.routeHouseholdBlocks(sourceRoute.stops)
			if len(sourceBlocks) < 2 {
				continue
			}
			for _, sourceBlock := range sourceBlocks {
				groupSize := sourceBlock.end - sourceBlock.start
				for destinationIndex, destinationDriverID := range driverIDs {
					select {
					case <-ctx.Done():
						return iteration, ctx.Err()
					default:
					}

					destinationRoute := routes[destinationDriverID]
					if len(destinationRoute.stops) != 0 || groupSize > destinationRoute.driver.VehicleCapacity {
						continue
					}
					newSourceStops := removeRange(sourceRoute.stops, sourceBlock.start, sourceBlock.end)
					newDestinationStops := slices.Clone(sourceRoute.stops[sourceBlock.start:sourceBlock.end])
					if err := consider(sourceIndex, destinationIndex, newSourceStops, newDestinationStops); err != nil {
						return iteration, err
					}
					if budgetExhausted {
						break routeActivationSearch
					}
				}
			}
		}

		if err := flush(); err != nil {
			return iteration, err
		}

		if !best.found && !budgetExhausted {
		relocationSearch:
			for sourceIndex, sourceDriverID := range driverIDs {
				sourceRoute := routes[sourceDriverID]
				for _, sourceBlock := range rc.routeHouseholdBlocks(sourceRoute.stops) {
					groupSize := sourceBlock.end - sourceBlock.start
					members := sourceRoute.stops[sourceBlock.start:sourceBlock.end]
					for destinationIndex, destinationDriverID := range driverIDs {
						select {
						case <-ctx.Done():
							return iteration, ctx.Err()
						default:
						}

						if destinationDriverID == sourceDriverID {
							continue
						}
						destinationRoute := routes[destinationDriverID]
						if len(destinationRoute.stops)+groupSize > destinationRoute.driver.VehicleCapacity {
							continue
						}

						for _, destinationPosition := range rc.householdBoundaryPositions(destinationRoute.stops) {
							newSourceStops := removeRange(sourceRoute.stops, sourceBlock.start, sourceBlock.end)
							newDestinationStops := insertParticipantsAt(destinationRoute.stops, members, destinationPosition)
							if err := consider(sourceIndex, destinationIndex, newSourceStops, newDestinationStops); err != nil {
								return iteration, err
							}
							if budgetExhausted {
								break relocationSearch
							}
						}
					}
				}
			}

		swapSearch:
			for firstIndex, firstDriverID := range driverIDs {
				if budgetExhausted {
					break
				}
				firstRoute := routes[firstDriverID]
				for _, firstBlock := range rc.routeHouseholdBlocks(firstRoute.stops) {
					firstSize := firstBlock.end - firstBlock.start
					firstMembers := firstRoute.stops[firstBlock.start:firstBlock.end]
					for secondOffset, secondDriverID := range driverIDs[firstIndex+1:] {
						select {
						case <-ctx.Done():
							return iteration, ctx.Err()
						default:
						}

						secondRoute := routes[secondDriverID]
						for _, secondBlock := range rc.routeHouseholdBlocks(secondRoute.stops) {
							select {
							case <-ctx.Done():
								return iteration, ctx.Err()
							default:
							}

							secondSize := secondBlock.end - secondBlock.start
							if len(firstRoute.stops)-firstSize+secondSize <= firstRoute.driver.VehicleCapacity &&
								len(secondRoute.stops)-secondSize+firstSize <= secondRoute.driver.VehicleCapacity {
								secondMembers := secondRoute.stops[secondBlock.start:secondBlock.end]
								newFirstStops := replaceRangeWithParticipants(firstRoute.stops, firstBlock.start, firstBlock.end, secondMembers)
								newSecondStops := replaceRangeWithParticipants(secondRoute.stops, secondBlock.start, secondBlock.end, firstMembers)
								if err := consider(firstIndex, firstIndex+1+secondOffset, newFirstStops, newSecondStops); err != nil {
									return iteration, err
								}
								if budgetExhausted {
									break swapSearch
								}
							}
						}
					}
				}
			}
		}

		if err := flush(); err != nil {
			return iteration, err
		}

		if err := flush(); err != nil {
			return iteration, err
		}

		if !best.found {
			return iteration, nil
		}
		routes[driverIDs[best.first]].stops = best.firstStops
		routes[driverIDs[best.second]].stops = best.secondStops

		if err := rc.optimizeRouteOrders(ctx, routes, driverIDs); err != nil {
			return iteration, err
		}
		for i, driverID := range driverIDs {
			metrics, err := rc.evaluateRouteObjective(ctx, drivers[i], routes[driverID].stops)
			if err != nil {
				return iteration, err
			}
			routeMetrics[i] = metrics
		}
		if budgetExhausted {
			return iteration + 1, nil
		}
	}

	return maxIterations, nil
}

func replaceRangeWithParticipants(stops []*models.Participant, start, end int, members []*models.Participant) []*models.Participant {
	result := make([]*models.Participant, len(stops)-(end-start)+len(members))
	copy(result, stops[:start])
	copy(result[start:], members)
	copy(result[start+len(members):], stops[end:])
	return result
}
