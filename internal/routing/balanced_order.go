package routing

import (
	"context"
	"math"
	"slices"

	"github.com/aryan-binazir/ride-home-router/internal/models"
)

func (rc routeContext) optimizeRouteOrders(ctx context.Context, routes map[int64]*balancedRoute, driverIDs []int64) error {
	drivers := make([]*models.Driver, len(driverIDs))
	affected := make([]int, len(driverIDs))
	stops := make([][]*models.Participant, len(driverIDs))
	for i, driverID := range driverIDs {
		drivers[i], affected[i], stops[i] = routes[driverID].driver, i, routes[driverID].stops
	}
	if _, err := rc.optimizeStopsForSolution(ctx, drivers, make([]routeObjectiveMetrics, len(driverIDs)), affected, stops, true); err != nil {
		return err
	}
	for i, driverID := range driverIDs {
		routes[driverID].stops = stops[i]
	}
	return nil
}

const (
	maxRelocationEvaluations = 10000
	// Adding the same float64 terms in another order moves the total by less
	// than this fraction of their combined magnitude for each term added.
	summationOrderSlack = 1e-15
)

// optimizeStopsForSolution reorders the stops of the affected drivers in place
// and returns the score of the resulting solution. drivers and base follow the
// solution's driver order. affected lists ascending positions in that order and
// stops holds their routes. base is only read, and its entries at the affected
// positions are ignored.
func (rc routeContext) optimizeStopsForSolution(
	ctx context.Context,
	drivers []*models.Driver,
	base []routeObjectiveMetrics,
	affected []int,
	stops [][]*models.Participant,
	relocations bool,
) (solutionScore, error) {
	relocationEvaluations := 0
	var currentBuffer [2]routeObjectiveMetrics
	current := currentBuffer[:0]
	for k, index := range affected {
		select {
		case <-ctx.Done():
			return solutionScore{}, ctx.Err()
		default:
		}

		stops[k] = rc.coalesceHouseholdStops(stops[k])
		metrics, err := rc.evaluateRouteObjective(ctx, drivers[index], stops[k])
		if err != nil {
			return solutionScore{}, err
		}
		current = append(current, metrics)
	}

	unaffected := orderTotals{detour: math.Inf(-1)}
	next := 0
	for i := range base {
		if next < len(affected) && affected[next] == i {
			next++
			continue
		}
		unaffected.add(&base[i])
	}

	currentScore := scoreOrderedSolution(base, affected, current)
	var blocksBuffer, candidateBlocksBuffer [16]householdBlock
	var candidateStopsBuffer [16]*models.Participant
	blocks, candidateBlocks, candidateStops := blocksBuffer[:0], candidateBlocksBuffer[:0], candidateStopsBuffer[:0]
	const maxOrderIterations = 50
	for range maxOrderIterations {
		select {
		case <-ctx.Done():
			return solutionScore{}, ctx.Err()
		default:
		}

		bestPosition := 0
		var bestStops []*models.Participant
		var bestMetrics routeObjectiveMetrics
		bestScore := currentScore
		found := false

		for k, index := range affected {
			routeStops := stops[k]
			blocks = rc.appendRouteHouseholdBlocks(blocks[:0], routeStops)
			candidateBlocks = append(candidateBlocks[:0], blocks...)
			others := unaffected
			for j := range current {
				if j != k {
					others.add(&current[j])
				}
			}
			consider := func() error {
				select {
				case <-ctx.Done():
					return ctx.Err()
				default:
				}
				candidateStops = candidateStops[:0]
				for _, block := range candidateBlocks {
					candidateStops = append(candidateStops, routeStops[block.start:block.end]...)
				}
				candidateMetrics, err := rc.evaluateRouteObjective(ctx, drivers[index], candidateStops, current[k].corridorSpread)
				if err != nil {
					return err
				}

				prefix := currentScore
				prefix.latestParticipantCompletion = max(others.latest, candidateMetrics.latestParticipantCompletion)
				prefix.maxDriverDetour = max(others.detour, candidateMetrics.driverDetour)
				beatsCurrent, decided := prefix.comparePrefix(currentScore)
				if decided && !beatsCurrent {
					return nil
				}
				if found {
					if beatsBest, decided := prefix.comparePrefix(bestScore); decided && !beatsBest {
						return nil
					}
				}
				if !decided {
					// These totals add the score's terms in another order, so
					// they may differ from it in the last bits. They reject a
					// candidate only when it loses to the current solution by
					// more than that; the rest are scored exactly below.
					slack := summationOrderSlack * float64(len(base)) *
						(others.magnitude + math.Abs(candidateMetrics.aggregateParticipantCompletion) + math.Abs(candidateMetrics.driveDuration))
					completionAtLeast := others.completion + candidateMetrics.aggregateParticipantCompletion - slack
					durationAtLeast := others.duration + candidateMetrics.driveDuration - slack
					if completionAtLeast > currentScore.aggregateParticipantCompletion+scoreImprovementEpsilon ||
						completionAtLeast >= currentScore.aggregateParticipantCompletion-scoreImprovementEpsilon &&
							durationAtLeast >= currentScore.aggregateDriveDuration-scoreImprovementEpsilon {
						return nil
					}
				}
				previousMetrics := current[k]
				current[k] = candidateMetrics
				candidateScore := scoreOrderedSolution(base, affected, current)
				current[k] = previousMetrics
				if !candidateScore.betterThan(currentScore) || found && !candidateScore.betterThan(bestScore) {
					return nil
				}
				bestPosition = k
				bestStops = slices.Clone(candidateStops)
				bestMetrics = candidateMetrics
				bestScore = candidateScore
				found = true
				return nil
			}
			for i := 0; i < len(blocks)-1; i++ {
				for j := i + 2; j <= len(blocks); j++ {
					copy(candidateBlocks, blocks)
					slices.Reverse(candidateBlocks[i:j])
					if err := consider(); err != nil {
						return solutionScore{}, err
					}
				}
			}
			if !relocations {
				continue
			}
			for from := range blocks {
				for to := 0; to <= len(blocks); to++ {
					if blockRelocationAlreadyTried(from, to) || relocationEvaluations >= maxRelocationEvaluations {
						continue
					}
					relocationEvaluations++
					candidateBlocks = candidateBlocks[:0]
					for position, block := range blocks {
						if position == to {
							candidateBlocks = append(candidateBlocks, blocks[from])
						}
						if position != from {
							candidateBlocks = append(candidateBlocks, block)
						}
					}
					if to == len(blocks) {
						candidateBlocks = append(candidateBlocks, blocks[from])
					}
					if err := consider(); err != nil {
						return solutionScore{}, err
					}
				}
			}
		}

		if !found {
			return currentScore, nil
		}
		stops[bestPosition] = bestStops
		current[bestPosition] = bestMetrics
		currentScore = bestScore
	}

	return currentScore, nil
}

// orderTotals sums up the routes that a candidate stop order leaves as they are.
type orderTotals struct {
	latest, detour, completion, duration, magnitude float64
}

func (totals *orderTotals) add(metrics *routeObjectiveMetrics) {
	if !metrics.used {
		return
	}
	totals.latest = max(totals.latest, metrics.latestParticipantCompletion)
	totals.detour = max(totals.detour, metrics.driverDetour)
	totals.completion += metrics.aggregateParticipantCompletion
	totals.duration += metrics.driveDuration
	totals.magnitude += math.Abs(metrics.aggregateParticipantCompletion) + math.Abs(metrics.driveDuration)
}

func blockRelocationAlreadyTried(from, to int) bool {
	return to == from || to == from+1 || to == from+2 || to == from-1
}
