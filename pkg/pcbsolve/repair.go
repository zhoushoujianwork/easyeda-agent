package pcbsolve

import (
	"context"
	"sort"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbmodel"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting"
)

// repairRounds bounds how many times each missing demand is retried.
const repairRounds = 3

// repairRoutes is a bounded rip-up-and-reroute pass over the best partial set
// from the joint search. When a missing demand is blocked, it removes the
// routes that the exact checker named as blockers, places the missing demand
// first, then re-routes the ripped demands against it. Every accepted set is
// re-verified with the same checker; the independent Check still runs later.
func repairRoutes(ctx context.Context, board pcbmodel.Board, req RoutingRequest, partial []pcbrouting.JointCandidate, budget int, observe func(Conflict)) ([]pcbrouting.JointCandidate, int, bool, error) {
	demands := map[string]Demand{}
	var order []string
	for _, d := range req.Demands {
		demands[d.ID] = d
		order = append(order, d.ID)
	}
	checker := routeChecker(board, req, demands)
	selected := cloneCandidates(partial)
	routed := map[string]bool{}
	for _, candidate := range selected {
		routed[candidate.DemandID] = true
	}
	var missing []string
	for _, id := range order {
		if !routed[id] {
			missing = append(missing, id)
		}
	}
	if len(missing) == 0 {
		return selected, 0, verifyCandidates(ctx, checker, demands, selected), nil
	}
	states := 0
	for round := 0; round < repairRounds && len(missing) > 0; round++ {
		progress := false
		for _, pivot := range append([]string(nil), missing...) {
			if states >= budget || ctx.Err() != nil {
				break
			}
			blockers := map[string]bool{}
			localObserve := func(c Conflict) {
				if c.ConflictDemandID != "" && c.ConflictDemandID != pivot {
					blockers[c.ConflictDemandID] = true
				}
				if observe != nil {
					observe(c)
				}
			}
			candidates, used, _, err := routeCandidates(ctx, board, req, demands[pivot], selected, budget-states, localObserve)
			states += used
			if err != nil {
				return selected, states, false, err
			}
			if chosen, ok := firstValidCandidate(ctx, checker, demands[pivot], candidates, selected); ok {
				selected = append(selected, chosen)
				missing = removeString(missing, pivot)
				progress = true
				continue
			}
			if len(blockers) == 0 {
				continue
			}
			var ripped []string
			for id := range blockers {
				ripped = append(ripped, id)
			}
			sort.Strings(ripped)
			// Ripping every blocker is disruptive; try one blocker at a time
			// first and fall back to the full set. The pivot always routes
			// first so it gets the contested corridor.
			ripSets := make([][]string, 0, len(ripped)+1)
			for _, id := range ripped {
				ripSets = append(ripSets, []string{id})
			}
			if len(ripped) > 1 {
				ripSets = append(ripSets, ripped)
			}
			for _, rip := range ripSets {
				if states >= budget || ctx.Err() != nil {
					break
				}
				trial := cloneCandidates(selected)
				rippedSet := map[string]bool{}
				for _, id := range rip {
					trial = withoutDemand(trial, id)
					rippedSet[id] = true
				}
				candidates, used, _, err = routeCandidates(ctx, board, req, demands[pivot], trial, budget-states, observe)
				states += used
				if err != nil {
					return selected, states, false, err
				}
				chosen, ok := firstValidCandidate(ctx, checker, demands[pivot], candidates, trial)
				if !ok {
					continue
				}
				trial = append(trial, chosen)
				rerouted := true
				for _, id := range order {
					if !rippedSet[id] {
						continue
					}
					if states >= budget || ctx.Err() != nil {
						rerouted = false
						break
					}
					candidates, used, _, err = routeCandidates(ctx, board, req, demands[id], trial, budget-states, observe)
					states += used
					if err != nil {
						return selected, states, false, err
					}
					chosen, ok := firstValidCandidate(ctx, checker, demands[id], candidates, trial)
					if !ok {
						rerouted = false
						break
					}
					trial = append(trial, chosen)
				}
				if !rerouted || !verifyCandidates(ctx, checker, demands, trial) {
					continue
				}
				selected = trial
				missing = removeString(missing, pivot)
				progress = true
				break
			}
		}
		if !progress {
			break
		}
	}
	ok := len(missing) == 0 && verifyCandidates(ctx, checker, demands, selected)
	return selected, states, ok, nil
}

func cloneCandidates(in []pcbrouting.JointCandidate) []pcbrouting.JointCandidate {
	out := make([]pcbrouting.JointCandidate, len(in))
	for i, candidate := range in {
		out[i] = candidate
		out[i].Routes = append([]pcbrouting.LayerRoute(nil), candidate.Routes...)
		out[i].Vias = append([]pcbrouting.RouteVia(nil), candidate.Vias...)
	}
	return out
}

func firstValidCandidate(ctx context.Context, checker pcbrouting.CandidateChecker, d Demand, candidates []pcbrouting.JointCandidate, selected []pcbrouting.JointCandidate) (pcbrouting.JointCandidate, bool) {
	generic := pcbrouting.Demand{ID: d.ID, Net: d.Net}
	for _, candidate := range candidates {
		if checker(ctx, generic, candidate, selected) == nil {
			return candidate, true
		}
	}
	return pcbrouting.JointCandidate{}, false
}

func verifyCandidates(ctx context.Context, checker pcbrouting.CandidateChecker, demands map[string]Demand, selected []pcbrouting.JointCandidate) bool {
	for i, candidate := range selected {
		others := make([]pcbrouting.JointCandidate, 0, len(selected)-1)
		others = append(others, selected[:i]...)
		others = append(others, selected[i+1:]...)
		d, ok := demands[candidate.DemandID]
		if !ok {
			return false
		}
		if checker(ctx, pcbrouting.Demand{ID: d.ID, Net: d.Net}, candidate, others) != nil {
			return false
		}
	}
	return true
}

func removeString(values []string, value string) []string {
	out := values[:0]
	for _, item := range values {
		if item != value {
			out = append(out, item)
		}
	}
	return out
}
