package pcbsolve

import (
	"context"
	"math"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbmodel"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting"
)

// negotiationRounds bounds the grid-level negotiated-congestion iterations.
const negotiationRounds = 12

type gridCell struct {
	layer int
	x, y  int
}

// negotiateRoutes reroutes demands with a per-cell congestion cost. Routes are
// allowed to overlap during the iterations; acceptance still requires every
// route to pass the exact checker. History penalties grow on cells shared by
// two or more routes, steering later iterations into unused channels.
func negotiateRoutes(ctx context.Context, board pcbmodel.Board, req RoutingRequest, seed []pcbrouting.JointCandidate, budget int, observe func(Conflict)) ([]pcbrouting.JointCandidate, int, bool, error) {
	demands := map[string]Demand{}
	var order []string
	for _, d := range req.Demands {
		demands[d.ID] = d
		order = append(order, d.ID)
	}
	checker := routeChecker(board, req, demands)
	step := req.Step
	if step <= 0 {
		return seed, 0, false, nil
	}
	cellOf := func(layer int, p pcbmodel.Point) gridCell {
		return gridCell{layer: layer, x: int(math.Floor(p[0] / step)), y: int(math.Floor(p[1] / step))}
	}
	cellRadius := func(d Demand) int {
		margin := d.Width/2 + math.Max(board.Rules.TrackTrack, board.Rules.Clearance)
		radius := int(math.Ceil(margin / step))
		if radius < 0 {
			return 0
		}
		return radius
	}
	cellsOf := func(candidate pcbrouting.JointCandidate, d Demand) []gridCell {
		seen := map[gridCell]bool{}
		var cells []gridCell
		radius := cellRadius(d)
		add := func(layer int, p pcbmodel.Point) {
			base := cellOf(layer, p)
			for dx := -radius; dx <= radius; dx++ {
				for dy := -radius; dy <= radius; dy++ {
					cell := gridCell{layer: base.layer, x: base.x + dx, y: base.y + dy}
					if !seen[cell] {
						seen[cell] = true
						cells = append(cells, cell)
					}
				}
			}
		}
		for _, route := range candidate.Routes {
			for i := 1; i < len(route.Points); i++ {
				a, z := route.Points[i-1], route.Points[i]
				length := math.Hypot(z[0]-a[0], z[1]-a[1])
				steps := int(math.Ceil(length / (step / 2)))
				if steps < 1 {
					steps = 1
				}
				for s := 1; s <= steps; s++ {
					t := float64(s) / float64(steps)
					add(route.Layer, pcbmodel.Point{a[0] + (z[0]-a[0])*t, a[1] + (z[1]-a[1])*t})
				}
			}
		}
		return cells
	}
	routes := map[string]pcbrouting.JointCandidate{}
	for _, candidate := range seed {
		routes[candidate.DemandID] = candidate
	}
	history := map[gridCell]float64{}
	penaltyUnit := step * 40
	states := 0
	for round := 0; round < negotiationRounds; round++ {
		usage := map[gridCell]int{}
		for _, candidate := range routes {
			for _, cell := range cellsOf(candidate, demands[candidate.DemandID]) {
				usage[cell]++
			}
		}
		progress := false
		for _, id := range order {
			if states >= budget || ctx.Err() != nil {
				break
			}
			old, hasOld := routes[id]
			others := othersOf(routes, id)
			// Reroute every demand each round. PathFinder-style negotiation
			// must be able to move the routes that block an invalid one; only
			// rerouting the invalid demands leaves them boxed in by frozen
			// neighbours.
			if hasOld {
				for _, cell := range cellsOf(old, demands[id]) {
					usage[cell]--
				}
			}
			extra := func(layer int, p pcbmodel.Point) float64 {
				return history[cellOf(layer, p)] * penaltyUnit
			}
			candidates, used, _, err := routeCandidatesWith(ctx, board, req, demands[id], nil, budget-states, observe, extra)
			states += used
			if err != nil {
				return seed, states, false, err
			}
			chosen, ok := bestCandidate(ctx, checker, demands[id], candidates, others, history, cellOf, cellRadius(demands[id]))
			if !ok {
				if hasOld {
					routes[id] = old
					for _, cell := range cellsOf(old, demands[id]) {
						usage[cell]++
					}
				}
				continue
			}
			routes[id] = chosen
			for _, cell := range cellsOf(chosen, demands[id]) {
				usage[cell]++
			}
			progress = true
		}
		if verifyRouteMap(ctx, checker, demands, routes) {
			return orderedRoutes(routes, order), states, true, nil
		}
		for cell, count := range usage {
			if count >= 2 {
				history[cell] += float64(count - 1)
			}
		}
		if !progress {
			break
		}
	}
	return orderedRoutes(routes, order), states, false, nil
}

func othersOf(routes map[string]pcbrouting.JointCandidate, id string) []pcbrouting.JointCandidate {
	out := make([]pcbrouting.JointCandidate, 0, len(routes)-1)
	for key, candidate := range routes {
		if key == id {
			continue
		}
		out = append(out, candidate)
	}
	return out
}

func bestCandidate(ctx context.Context, checker pcbrouting.CandidateChecker, d Demand, candidates []pcbrouting.JointCandidate, others []pcbrouting.JointCandidate, history map[gridCell]float64, cellOf func(int, pcbmodel.Point) gridCell, radius int) (pcbrouting.JointCandidate, bool) {
	generic := pcbrouting.Demand{ID: d.ID, Net: d.Net}
	best := pcbrouting.JointCandidate{}
	bestCost := math.Inf(1)
	found := false
	for _, candidate := range candidates {
		if checker(ctx, generic, candidate, others) != nil {
			continue
		}
		cost := congestionCost(candidate, d, history, cellOf, radius)
		if !found || cost < bestCost {
			best, bestCost, found = candidate, cost, true
		}
	}
	if found {
		return best, true
	}
	// No exact-valid candidate: take the least congested one so the next
	// iteration can negotiate it.
	for _, candidate := range candidates {
		cost := congestionCost(candidate, d, history, cellOf, radius)
		if !found || cost < bestCost {
			best, bestCost, found = candidate, cost, true
		}
	}
	return best, found
}

func congestionCost(candidate pcbrouting.JointCandidate, d Demand, history map[gridCell]float64, cellOf func(int, pcbmodel.Point) gridCell, radius int) float64 {
	cost := 0.0
	for _, route := range candidate.Routes {
		for i := 1; i < len(route.Points); i++ {
			a, z := route.Points[i-1], route.Points[i]
			length := math.Hypot(z[0]-a[0], z[1]-a[1])
			steps := int(math.Ceil(length / 6))
			if steps < 1 {
				steps = 1
			}
			for s := 0; s <= steps; s++ {
				t := float64(s) / float64(steps)
				base := cellOf(route.Layer, pcbmodel.Point{a[0] + (z[0]-a[0])*t, a[1] + (z[1]-a[1])*t})
				for dx := -radius; dx <= radius; dx++ {
					for dy := -radius; dy <= radius; dy++ {
						cost += history[gridCell{layer: base.layer, x: base.x + dx, y: base.y + dy}]
					}
				}
			}
		}
	}
	return cost
}

func verifyRouteMap(ctx context.Context, checker pcbrouting.CandidateChecker, demands map[string]Demand, routes map[string]pcbrouting.JointCandidate) bool {
	for id, candidate := range routes {
		d, ok := demands[id]
		if !ok {
			return false
		}
		if checker(ctx, pcbrouting.Demand{ID: id, Net: d.Net}, candidate, othersOf(routes, id)) != nil {
			return false
		}
	}
	return len(routes) == len(demands)
}

func orderedRoutes(routes map[string]pcbrouting.JointCandidate, order []string) []pcbrouting.JointCandidate {
	out := make([]pcbrouting.JointCandidate, 0, len(routes))
	for _, id := range order {
		if candidate, ok := routes[id]; ok {
			out = append(out, candidate)
		}
	}
	return out
}
