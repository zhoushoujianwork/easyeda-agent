package pcbsolve

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbmodel"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting"
)

const (
	// candidateSearchStates bounds one A* attempt so a single blocked
	// candidate cannot consume the whole joint-search budget before cheaper
	// alternatives (for example a different layer) are tried. Exhausting this
	// local cap marks the branch limited, not the board infeasible.
	candidateSearchStates = 100_000
	// candidateFactoryStates bounds one demand's complete candidate pass
	// against a selected set. A demand walled in by earlier routes must not
	// starve the joint search's ability to backtrack.
	candidateFactoryStates = 200_000
)

// demandFactoryCap scales one demand's candidate allowance with the declared
// routing budget. A larger tier may give a hard demand more room, while the
// 2,000,000 baseline keeps the historical 200,000/100,000 caps exactly.
func demandFactoryCap(total int) int {
	cap := candidateFactoryStates
	if scaled := total / 16; scaled > cap {
		cap = scaled
	}
	return cap
}

// demandSearchCap is the per-A*-attempt share of the same budget.
func demandSearchCap(total int) int {
	cap := candidateSearchStates
	if scaled := total / 32; scaled > cap {
		cap = scaled
	}
	return cap
}

// factoryBudgetLeft is one demand's remaining candidate allowance. The direct
// layer searches and every via plan draw from this same allowance so a single
// factory call cannot spend candidateFactoryStates on each part in turn.
func factoryBudgetLeft(cap, used, remaining int) int {
	left := minInt(cap-used, remaining-used)
	if left < 0 {
		return 0
	}
	return left
}

// solveLayerSegment routes one segment on one layer, using a congestion cost
// when provided.
func solveLayerSegment(ctx context.Context, req RoutingRequest, from, to pcbmodel.Point, layer, budget int, clear pcbrouting.SegmentClear, extra func(layer int, p pcbmodel.Point) float64) (pcbrouting.Result, error) {
	request := pcbrouting.Request{From: from, To: to, Step: req.Step, MaxDetour: req.MaxDetour, MaxStates: budget}
	if extra == nil {
		return pcbrouting.Solve(ctx, request, clear)
	}
	return pcbrouting.SolveCost(ctx, request, clear, func(p pcbrouting.Point) float64 {
		return extra(layer, p)
	})
}

func routeCandidates(ctx context.Context, board pcbmodel.Board, req RoutingRequest, d Demand, selected []pcbrouting.JointCandidate, remaining int, observe func(Conflict)) ([]pcbrouting.JointCandidate, int, string, error) {
	return routeCandidatesWith(ctx, board, req, d, selected, remaining, observe, nil)
}

// routeCandidatesWith generates candidates. A non-nil extra cost switches to
// negotiated mode: other routes are no longer hard obstacles, and the A* pays
// the per-point congestion cost instead. The caller must still accept the
// final set with the exact checker.
func routeCandidatesWith(ctx context.Context, board pcbmodel.Board, req RoutingRequest, d Demand, selected []pcbrouting.JointCandidate, remaining int, observe func(Conflict), extra func(layer int, p pcbmodel.Point) float64) ([]pcbrouting.JointCandidate, int, string, error) {
	factoryCap := demandFactoryCap(req.MaxStates)
	searchCap := demandSearchCap(req.MaxStates)
	from, _, _ := board.Pad(d.From)
	to, _, _ := board.Pad(d.To)
	var out []pcbrouting.JointCandidate
	used := 0
	limited := ""
	for _, layer := range d.Layers {
		if !padOnLayer(from, layer) || !padOnLayer(to, layer) {
			continue
		}
		if used >= factoryCap {
			return out, used, "state-budget", nil
		}
		clear := segmentClearObserved(board, d, layer, selected, observe)
		budget := minInt(factoryBudgetLeft(factoryCap, used, remaining), searchCap)
		if budget < 1 {
			return out, used, "state-budget", nil
		}
		result, err := solveLayerSegment(ctx, req, from.Center, to.Center, layer, budget, clear, extra)
		used += result.States
		if result.Reason == "state-budget" || result.Reason == "grid-limit" {
			limited = result.Reason
		}
		if err != nil {
			return nil, used, result.Reason, err
		}
		if result.Status == pcbrouting.Found {
			out = append(out, pcbrouting.JointCandidate{DemandID: d.ID, Routes: []pcbrouting.LayerRoute{{ID: d.ID, Net: d.Net, Layer: layer, Width: d.Width, Points: result.Points}}})
		}
	}
	// A direct route satisfies the declared layers, but a joint search that can
	// only branch on one path per demand cannot swap an earlier route when a
	// later demand is blocked; it degenerates into enumerating demand order.
	// Multilayer boards therefore keep one bounded via alternative alongside
	// the direct route. The extra path is capped by a small dedicated budget so
	// it cannot starve the joint search, and it sorts after zero-via routes.
	// The two-layer block below keeps its historical deferral for existing
	// boards.
	hadDirect := len(out) > 0
	if d.MaxVias >= 1 && len(d.Layers) >= 2 && len(board.Stackup.Copper) > 2 {
		altLimit := 0
		altBudget := factoryCap
		if hadDirect {
			altLimit = 1
			altBudget = minInt(factoryCap/16, factoryBudgetLeft(factoryCap, used, remaining))
		}
		altUsed := 0
		altCount := 0
	outer:
		for _, fromLayer := range padLayersIn(from, d.Layers) {
			for _, toLayer := range padLayersIn(to, d.Layers) {
				if hadDirect && altCount >= altLimit {
					break outer
				}
				left := factoryBudgetLeft(factoryCap, used, remaining)
				if hadDirect {
					left = minInt(left, altBudget-altUsed)
				}
				if left < 1 {
					break outer
				}
				if fromLayer == toLayer {
					for _, middle := range d.Layers {
						if middle == fromLayer {
							continue
						}
						viaCandidates, viaUsed, viaLimit := twoLayerCandidates(ctx, board, req, d, selected, from.Center, to.Center, fromLayer, middle, left, observe, extra)
						used += viaUsed
						altUsed += viaUsed
						if hadDirect && len(viaCandidates) > altLimit-altCount {
							viaCandidates = viaCandidates[:altLimit-altCount]
						}
						out = append(out, viaCandidates...)
						altCount += len(viaCandidates)
						if viaLimit != "" {
							limited = viaLimit
						}
						if ctx.Err() != nil {
							return nil, used, "canceled", ctx.Err()
						}
						if hadDirect {
							break
						}
					}
					continue
				}
				viaCandidates, viaUsed, viaLimit := mixedLayerCandidates(ctx, board, req, d, selected, from.Center, to.Center, fromLayer, toLayer, left, observe, extra)
				used += viaUsed
				altUsed += viaUsed
				if hadDirect && len(viaCandidates) > altLimit-altCount {
					viaCandidates = viaCandidates[:altLimit-altCount]
				}
				out = append(out, viaCandidates...)
				altCount += len(viaCandidates)
				if viaLimit != "" {
					limited = viaLimit
				}
				if ctx.Err() != nil {
					return nil, used, "canceled", ctx.Err()
				}
			}
		}
	}
	if len(out) == 0 && d.MaxVias >= 1 && len(d.Layers) == 2 && len(board.Stackup.Copper) == 2 {
		first, second := d.Layers[0], d.Layers[1]
		// factoryCap bounds one demand's complete candidate pass,
		// including the direct-layer searches above. Pass the remaining share
		// to the via plans instead of granting them a fresh 200,000-state
		// envelope; otherwise a single factory call could consume roughly
		// 300,000 states (100,000 direct + 200,000 via) and repeatedly eat the
		// joint budget without producing candidates.
		viaBudget := factoryBudgetLeft(factoryCap, used, remaining)
		if padOnLayer(from, first) && padOnLayer(to, first) {
			// Same-side plans: two vias for an SMD-to-SMD detour, one via
			// when a plated through-hole endpoint already joins the layers.
			viaCandidates, viaUsed, viaLimit := twoLayerCandidates(ctx, board, req, d, selected, from.Center, to.Center, first, second, viaBudget, observe, extra)
			used += viaUsed
			out = append(out, viaCandidates...)
			if viaLimit != "" {
				limited = viaLimit
			}
			if ctx.Err() != nil {
				return nil, used, "canceled", ctx.Err()
			}
		} else if !padOnLayer(from, first) && !padOnLayer(to, first) && padOnLayer(from, second) && padOnLayer(to, second) {
			// Both pads exist only on the second layer. A same-side detour
			// must anchor its entry/exit segments there and use the first layer
			// as the middle segment.
			viaCandidates, viaUsed, viaLimit := twoLayerCandidates(ctx, board, req, d, selected, from.Center, to.Center, second, first, viaBudget, observe, extra)
			used += viaUsed
			out = append(out, viaCandidates...)
			if viaLimit != "" {
				limited = viaLimit
			}
			if ctx.Err() != nil {
				return nil, used, "canceled", ctx.Err()
			}
		} else {
			// Mixed-layer plans: the entry segment runs on the start pad's
			// layer and the exit segment on the end pad's layer. This covers
			// cross-face SMD and L2 SMD-to-through-hole demands that the
			// same-side plans cannot express. Every layer combination shares
			// the same remaining factory allowance.
			for _, fromLayer := range padLayers(from, first, second) {
				for _, toLayer := range padLayers(to, first, second) {
					if fromLayer == toLayer {
						continue
					}
					left := factoryBudgetLeft(factoryCap, used, remaining)
					viaCandidates, viaUsed, viaLimit := mixedLayerCandidates(ctx, board, req, d, selected, from.Center, to.Center, fromLayer, toLayer, left, observe, extra)
					used += viaUsed
					out = append(out, viaCandidates...)
					if viaLimit != "" {
						limited = viaLimit
					}
					if ctx.Err() != nil {
						return nil, used, "canceled", ctx.Err()
					}
				}
			}
		}
	}
	// Opt-in plane termination: when nothing else satisfies the demand, each pad
	// can reach the same filled plane island and the plane carries the net.
	if len(out) == 0 && d.AllowPlaneTermination {
		planeCandidates, planeUsed, planeLimit, err := planeTerminationCandidates(ctx, board, req, d, selected, factoryBudgetLeft(factoryCap, used, remaining), observe)
		used += planeUsed
		out = append(out, planeCandidates...)
		if planeLimit != "" {
			limited = planeLimit
		}
		if err != nil {
			return nil, used, "canceled", err
		}
	}
	// Stable preference: zero vias, then shorter route and fewer bends.
	sort.SliceStable(out, func(i, j int) bool {
		if len(out[i].Vias) != len(out[j].Vias) {
			return len(out[i].Vias) < len(out[j].Vias)
		}
		li, bi := jointMetrics(out[i])
		lj, bj := jointMetrics(out[j])
		if li != lj {
			return li < lj
		}
		return bi < bj
	})
	if limited != "" {
		return out, used, limited, nil
	}
	if len(out) == 0 {
		return nil, used, "no route for demand " + d.ID + " within declared layers/via budget", nil
	}
	return out, used, "", nil
}

func viaSites(board pcbmodel.Board, d Demand, req RoutingRequest, selected []pcbrouting.JointCandidate, at, toward pcbmodel.Point) []pcbmodel.Point {
	var out []pcbmodel.Point
	dirs := []pcbmodel.Point{{1, 0}, {1, 1}, {0, 1}, {-1, 1}, {-1, 0}, {-1, -1}, {0, -1}, {1, -1}}
	// A through-hole pad already contains a drill. Placing the escape via
	// right next to it violates hole-to-hole clearance, so keep expanding
	// rings until sites clear both the pad copper and its drill.
	for ring := 1; ring <= 16 && len(out) < 8; ring++ {
		for _, dir := range dirs {
			p := pcbmodel.Point{at[0] + dir[0]*req.Step*float64(ring), at[1] + dir[1]*req.Step*float64(ring)}
			if viaClear(board, d, p, selected, nil) {
				out = append(out, p)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return pointDistance(out[i], toward) < pointDistance(out[j], toward) })
	return out
}

func twoLayerCandidates(ctx context.Context, board pcbmodel.Board, req RoutingRequest, d Demand, selected []pcbrouting.JointCandidate, from, to pcbmodel.Point, first, second, remaining int, observe func(Conflict), extra func(layer int, p pcbmodel.Point) float64) ([]pcbrouting.JointCandidate, int, string) {
	factoryCap := demandFactoryCap(req.MaxStates)
	searchCap := demandSearchCap(req.MaxStates)
	if board.Rules.ViaDiameter <= board.Rules.ViaDrill || board.Rules.ViaDrill <= 0 {
		return nil, 0, ""
	}
	fromPad, _, _ := board.Pad(d.From)
	toPad, _, _ := board.Pad(d.To)
	fromThrough := fromPad.Layer == pcbmodel.LayerMulti
	toThrough := toPad.Layer == pcbmodel.LayerMulti
	// A one-via plan only exists when a plated through-hole pad joins the
	// layers; two SMD pads need both vias.
	if d.MaxVias < 2 && !fromThrough && !toThrough {
		return nil, 0, ""
	}
	left, right := viaSites(board, d, req, selected, from, to), viaSites(board, d, req, selected, to, from)
	var out []pcbrouting.JointCandidate
	used := 0
	limited := ""
	if d.MaxVias >= 2 {
		type pair struct {
			a, z   pcbmodel.Point
			length float64
		}
		pairs := make([]pair, 0, len(left)*len(right))
		for _, a := range left {
			for _, z := range right {
				pairs = append(pairs, pair{a: a, z: z, length: pointDistance(from, a) + pointDistance(a, z) + pointDistance(z, to)})
			}
		}
		// Visit the shortest combined detour first. A blocked site on one pad
		// otherwise consumes the whole factory budget before a cheap site on
		// the other pad is tried.
		sort.SliceStable(pairs, func(i, j int) bool {
			if math.Abs(pairs[i].length-pairs[j].length) > 1e-9 {
				return pairs[i].length < pairs[j].length
			}
			if pairs[i].a[0] != pairs[j].a[0] {
				return pairs[i].a[0] < pairs[j].a[0]
			}
			if pairs[i].a[1] != pairs[j].a[1] {
				return pairs[i].a[1] < pairs[j].a[1]
			}
			return pairs[i].z[0] < pairs[j].z[0] || pairs[i].z[0] == pairs[j].z[0] && pairs[i].z[1] < pairs[j].z[1]
		})
		for _, p := range pairs {
			if len(out) >= 8 {
				break
			}
			a, z := p.a, p.z
			if used >= remaining {
				return out, used, "state-budget"
			}
			if used >= factoryCap {
				return out, used, "state-budget"
			}
			if !viaClear(board, d, z, selected, []pcbmodel.Point{a}) {
				continue
			}
			vias := []pcbrouting.RouteVia{{ID: d.ID + "/via-1", Net: d.Net, At: a, Diameter: board.Rules.ViaDiameter, Drill: board.Rules.ViaDrill, From: first, To: second}, {ID: d.ID + "/via-2", Net: d.Net, At: z, Diameter: board.Rules.ViaDiameter, Drill: board.Rules.ViaDrill, From: second, To: first}}
			provisional := appendSelected(selected, pcbrouting.JointCandidate{DemandID: d.ID, Vias: vias})
			segments := []struct {
				id       string
				layer    int
				from, to pcbmodel.Point
			}{{d.ID + "/entry", first, from, a}, {d.ID + "/middle", second, a, z}, {d.ID + "/exit", first, z, to}}
			candidate := pcbrouting.JointCandidate{DemandID: d.ID, Vias: vias}
			ok := true
			for _, segment := range segments {
				budget := minInt(minInt(remaining-used, searchCap), factoryCap-used)
				if budget < 1 {
					return out, used, "state-budget"
				}
				result, err := solveLayerSegment(ctx, req, segment.from, segment.to, segment.layer, budget, segmentClearObserved(board, d, segment.layer, provisional, observe), extra)
				used += result.States
				if result.Reason == "state-budget" || result.Reason == "grid-limit" {
					limited = result.Reason
				}
				if err != nil || result.Status != pcbrouting.Found {
					ok = false
					break
				}
				candidate.Routes = append(candidate.Routes, pcbrouting.LayerRoute{ID: segment.id, Net: d.Net, Layer: segment.layer, Width: d.Width, Points: result.Points})
				provisional[len(provisional)-1].Routes = append(provisional[len(provisional)-1].Routes, candidate.Routes[len(candidate.Routes)-1])
			}
			if ok {
				out = append(out, candidate)
			}
		}
	}
	// A plated through-hole pad already joins both layers. Requiring a second
	// via beside it is both redundant and often illegal: the drill must keep
	// hole-to-hole clearance from the pad's own hole. Generate the one-via
	// forms explicitly so through-hole connectors do not lose routability.
	solveSegment := func(layer int, a, z pcbmodel.Point, provisional []pcbrouting.JointCandidate) ([]pcbmodel.Point, bool) {
		budget := minInt(minInt(remaining-used, searchCap), factoryCap-used)
		if budget < 1 {
			return nil, false
		}
		result, err := solveLayerSegment(ctx, req, a, z, layer, budget, segmentClearObserved(board, d, layer, provisional, observe), extra)
		used += result.States
		if result.Reason == "state-budget" || result.Reason == "grid-limit" {
			limited = result.Reason
		}
		if err != nil || result.Status != pcbrouting.Found {
			return nil, false
		}
		return result.Points, true
	}
	addOneVia := func(at pcbmodel.Point, viaFrom, viaTo int, routes []struct {
		id       string
		layer    int
		from, to pcbmodel.Point
	}) {
		if len(out) >= 8 || used >= remaining || used >= factoryCap {
			return
		}
		via := pcbrouting.RouteVia{ID: d.ID + "/via-1", Net: d.Net, At: at, Diameter: board.Rules.ViaDiameter, Drill: board.Rules.ViaDrill, From: viaFrom, To: viaTo}
		provisional := appendSelected(selected, pcbrouting.JointCandidate{DemandID: d.ID, Vias: []pcbrouting.RouteVia{via}})
		candidate := pcbrouting.JointCandidate{DemandID: d.ID, Vias: []pcbrouting.RouteVia{via}}
		for _, segment := range routes {
			points, ok := solveSegment(segment.layer, segment.from, segment.to, provisional)
			if !ok {
				return
			}
			candidate.Routes = append(candidate.Routes, pcbrouting.LayerRoute{ID: segment.id, Net: d.Net, Layer: segment.layer, Width: d.Width, Points: points})
			provisional[len(provisional)-1].Routes = append(provisional[len(provisional)-1].Routes, candidate.Routes[len(candidate.Routes)-1])
		}
		out = append(out, candidate)
	}
	if fromThrough {
		for _, z := range right {
			addOneVia(z, second, first, []struct {
				id       string
				layer    int
				from, to pcbmodel.Point
			}{{d.ID + "/middle", second, from, z}, {d.ID + "/exit", first, z, to}})
		}
	}
	if toThrough {
		for _, a := range left {
			addOneVia(a, first, second, []struct {
				id       string
				layer    int
				from, to pcbmodel.Point
			}{{d.ID + "/entry", first, from, a}, {d.ID + "/middle", second, a, to}})
		}
	}
	return out, used, limited
}

// orderViaSites merges escape sites from both pads and visits the shortest
// combined path through the site first. Exhausting every site on one pad
// before trying the other lets a blocked exit consume the whole factory
// budget even when a cheap site beside the opposite pad is routable.
func orderViaSites(from, to pcbmodel.Point, left, right []pcbmodel.Point) []pcbmodel.Point {
	sites := make([]pcbmodel.Point, 0, len(left)+len(right))
	sites = append(sites, left...)
	sites = append(sites, right...)
	sort.SliceStable(sites, func(i, j int) bool {
		ti := pointDistance(from, sites[i]) + pointDistance(sites[i], to)
		tj := pointDistance(from, sites[j]) + pointDistance(sites[j], to)
		if math.Abs(ti-tj) > 1e-9 {
			return ti < tj
		}
		if sites[i][0] != sites[j][0] {
			return sites[i][0] < sites[j][0]
		}
		return sites[i][1] < sites[j][1]
	})
	return sites
}

func mixedLayerCandidates(ctx context.Context, board pcbmodel.Board, req RoutingRequest, d Demand, selected []pcbrouting.JointCandidate, from, to pcbmodel.Point, fromLayer, toLayer, remaining int, observe func(Conflict), extra func(layer int, p pcbmodel.Point) float64) ([]pcbrouting.JointCandidate, int, string) {
	factoryCap := demandFactoryCap(req.MaxStates)
	searchCap := demandSearchCap(req.MaxStates)
	if board.Rules.ViaDiameter <= board.Rules.ViaDrill || board.Rules.ViaDrill <= 0 || fromLayer == toLayer {
		return nil, 0, ""
	}
	left := viaSites(board, d, req, selected, from, to)
	right := viaSites(board, d, req, selected, to, from)
	sites := orderViaSites(from, to, left, right)
	var out []pcbrouting.JointCandidate
	used := 0
	limited := ""
	seen := map[pcbmodel.Point]bool{}
	add := func(at pcbmodel.Point) bool {
		if len(out) >= 8 {
			return false
		}
		if used >= remaining || used >= factoryCap {
			return false
		}
		if seen[at] {
			return true
		}
		seen[at] = true
		via := pcbrouting.RouteVia{ID: d.ID + "/via-1", Net: d.Net, At: at, Diameter: board.Rules.ViaDiameter, Drill: board.Rules.ViaDrill, From: fromLayer, To: toLayer}
		provisional := appendSelected(selected, pcbrouting.JointCandidate{DemandID: d.ID, Vias: []pcbrouting.RouteVia{via}})
		candidate := pcbrouting.JointCandidate{DemandID: d.ID, Vias: []pcbrouting.RouteVia{via}}
		segments := []struct {
			id       string
			layer    int
			from, to pcbmodel.Point
		}{{d.ID + "/entry", fromLayer, from, at}, {d.ID + "/exit", toLayer, at, to}}
		for _, segment := range segments {
			budget := minInt(minInt(remaining-used, searchCap), factoryCap-used)
			if budget < 1 {
				return false
			}
			result, err := solveLayerSegment(ctx, req, segment.from, segment.to, segment.layer, budget, segmentClearObserved(board, d, segment.layer, provisional, observe), extra)
			used += result.States
			if result.Reason == "state-budget" || result.Reason == "grid-limit" {
				limited = result.Reason
			}
			if err != nil || result.Status != pcbrouting.Found {
				if ctx.Err() != nil {
					return false
				}
				return true
			}
			candidate.Routes = append(candidate.Routes, pcbrouting.LayerRoute{ID: segment.id, Net: d.Net, Layer: segment.layer, Width: d.Width, Points: result.Points})
			provisional[len(provisional)-1].Routes = append(provisional[len(provisional)-1].Routes, candidate.Routes[len(candidate.Routes)-1])
		}
		out = append(out, candidate)
		return true
	}
	for _, at := range sites {
		if !add(at) {
			if ctx.Err() != nil {
				return out, used, limited
			}
			if len(out) >= 8 {
				return out, used, limited
			}
			return out, used, "state-budget"
		}
	}
	return out, used, limited
}

func routeChecker(board pcbmodel.Board, req RoutingRequest, demands map[string]Demand) pcbrouting.CandidateChecker {
	return routeCheckerWithSharedBases(board, req, demands, nil)
}

func routeCheckerWithSharedBases(board pcbmodel.Board, req RoutingRequest, demands map[string]Demand, sharedBases *laneDetailSharedBases) pcbrouting.CandidateChecker {
	if sharedBases == nil {
		sharedBases = newLaneDetailSharedBases()
	}
	return func(ctx context.Context, generic pcbrouting.Demand, candidate pcbrouting.JointCandidate, selected []pcbrouting.JointCandidate) error {
		d := demands[generic.ID]
		if candidate.DemandID != d.ID || len(candidate.Routes) == 0 || len(candidate.Vias) > d.MaxVias {
			return fmt.Errorf("candidate identity/route/via count mismatch")
		}
		for _, route := range candidate.Routes {
			if len(route.Points) < 2 {
				return fmt.Errorf("candidate contains an empty route")
			}
		}
		if d.AllowPlaneTermination && len(candidate.Routes) == 2 && len(candidate.Vias) == 2 {
			return checkPlaneTerminated(ctx, board, req, d, candidate, selected)
		}
		from, _, okFrom := board.Pad(d.From)
		to, _, okTo := board.Pad(d.To)
		if !okFrom || !okTo || candidate.Routes[0].Points[0] != from.Center || candidate.Routes[len(candidate.Routes)-1].Points[len(candidate.Routes[len(candidate.Routes)-1].Points)-1] != to.Center {
			return fmt.Errorf("candidate endpoints differ from measured pads")
		}
		if !padOnLayer(from, candidate.Routes[0].Layer) || !padOnLayer(to, candidate.Routes[len(candidate.Routes)-1].Layer) {
			return fmt.Errorf("candidate endpoint layer does not meet its pad")
		}
		allowed := map[int]bool{}
		for _, layer := range d.Layers {
			allowed[layer] = true
		}
		vias := make([]pcbmodel.Point, 0, len(candidate.Vias))
		for i, via := range candidate.Vias {
			if via.Net != d.Net || !allowed[via.From] || !allowed[via.To] {
				return fmt.Errorf("via %d has wrong net or layer span", i)
			}
			if via.Diameter != board.Rules.ViaDiameter || via.Drill != board.Rules.ViaDrill {
				return fmt.Errorf("via %d has wrong diameter or drill", i)
			}
			if !viaClear(board, d, via.At, selected, vias) {
				return fmt.Errorf("via %d at %v violates clearance", i, via.At)
			}
			vias = append(vias, via.At)
		}
		clearSelected := withoutDemand(selected, d.ID)
		for i, route := range candidate.Routes {
			if route.Net != d.Net || route.Width != d.Width || !allowed[route.Layer] || len(route.Points) < 2 {
				return fmt.Errorf("candidate route metadata mismatch")
			}
			base := sharedBases.getOrBuild(board, d, route.Layer)
			reservationHash := laneReservationLayerHash(clearSelected, d.Net, route.Layer)
			reservation := sharedBases.getOrBuildReservation(base, d, route.Layer, clearSelected, reservationHash)
			if err := pcbrouting.Check(ctx, pcbrouting.Request{From: route.Points[0], To: route.Points[len(route.Points)-1], Step: req.Step, MaxDetour: req.MaxDetour, MaxStates: req.MaxStates}, route.Points, base.clearFast(reservation)); err != nil {
				return fmt.Errorf("route %d: %w", i, err)
			}
			if i > 0 {
				prior := candidate.Routes[i-1]
				join := route.Points[0]
				if prior.Points[len(prior.Points)-1] != join || !hasVia(candidate.Vias, join, prior.Layer, route.Layer) {
					return fmt.Errorf("layer transition lacks an exact via witness")
				}
			}
		}
		return nil
	}
}

// trackSpacing is the track-to-track clearance. Custom DRC rules may relax it
// below the generic pad/via clearance, so the router must not use the larger
// of the two for two tracks.
func trackSpacing(rules pcbmodel.Rules) float64 {
	if rules.TrackTrack > 0 {
		return rules.TrackTrack
	}
	return rules.Clearance
}

func segmentClear(board pcbmodel.Board, d Demand, layer int, selected []pcbrouting.JointCandidate, ownVias any) pcbrouting.SegmentClear {
	return segmentClearObserved(board, d, layer, selected, nil)
}

type segmentClearSegment struct {
	a, z       pcbmodel.Point
	minX, minY float64
	maxX, maxY float64
}

func newSegmentClearSegment(a, z pcbmodel.Point) segmentClearSegment {
	minX, maxX := a[0], z[0]
	if minX > maxX {
		minX, maxX = maxX, minX
	}
	minY, maxY := a[1], z[1]
	if minY > maxY {
		minY, maxY = maxY, minY
	}
	return segmentClearSegment{a: a, z: z, minX: minX, minY: minY, maxX: maxX, maxY: maxY}
}

func (s *segmentClearSegment) intersectsBox(minX, minY, maxX, maxY float64) bool {
	return s.maxX >= minX && s.minX <= maxX && s.maxY >= minY && s.minY <= maxY
}

type segmentClearHit struct {
	kind, object, ref, net, demandID string
}

const (
	padHitRotated uint8 = iota
	padHitCircle
	padHitAlignedRect
	padHitAlignedOval
	padHitAlignedRoundRect
)

type segmentClearPad struct {
	minX, minY       float64
	maxX, maxY       float64
	boardPad         *compiledBoardPad
	hitKind          uint8
	padLimit         float64
	circleLimitSq    float64
	holePointLimitSq float64
}

func (o *segmentClearPad) hit(seg *segmentClearSegment) (segmentClearHit, bool) {
	if !seg.intersectsBox(o.minX, o.minY, o.maxX, o.maxY) {
		return segmentClearHit{}, false
	}
	return o.hitIndexed(seg)
}

func (o *segmentClearPad) hitIndexed(seg *segmentClearSegment) (segmentClearHit, bool) {
	bp := o.boardPad
	g := &bp.geom
	if g.shape == padShapeCircle {
		centerSq := pointSegmentDistanceSquared(g.center, seg.a, seg.z)
		if o.circleLimitSq > 0 && centerSq < o.circleLimitSq {
			return segmentClearHit{kind: "pad", object: bp.component, ref: bp.number, net: bp.net}, true
		}
		if o.holePointLimitSq > 0 && centerSq < o.holePointLimitSq {
			return segmentClearHit{kind: "hole", object: bp.component, ref: bp.number, net: bp.net}, true
		}
		return segmentClearHit{}, false
	}
	cx, cy := g.center[0], g.center[1]
	shapeHit := false
	switch o.hitKind {
	case padHitAlignedRect:
		shapeHit = segmentRectDistanceBelow(seg.a, seg.z, cx+g.rectX0, cy+g.rectY0, cx+g.rectX1, cy+g.rectY1, o.padLimit)
	case padHitAlignedRoundRect:
		shapeHit = segmentRectDistanceBelow(seg.a, seg.z, cx+g.rectX0, cy+g.rectY0, cx+g.rectX1, cy+g.rectY1, o.padLimit+g.roundRadius)
	case padHitAlignedOval:
		if g.halfW >= g.halfH {
			semi := g.halfW - g.halfH
			shapeHit = segmentDistanceBelow(seg.a, seg.z, pcbmodel.Point{cx - semi, cy}, pcbmodel.Point{cx + semi, cy}, o.padLimit+g.halfH)
		} else {
			semi := g.halfH - g.halfW
			shapeHit = segmentDistanceBelow(seg.a, seg.z, pcbmodel.Point{cx, cy - semi}, pcbmodel.Point{cx, cy + semi}, o.padLimit+g.halfW)
		}
	default:
		shapeHit = g.segmentBelow(seg.a, seg.z, o.padLimit)
	}
	if o.holePointLimitSq > 0 {
		centerSq := pointSegmentDistanceSquared(g.center, seg.a, seg.z)
		if shapeHit {
			return segmentClearHit{kind: "pad", object: bp.component, ref: bp.number, net: bp.net}, true
		}
		if centerSq < o.holePointLimitSq {
			return segmentClearHit{kind: "hole", object: bp.component, ref: bp.number, net: bp.net}, true
		}
		return segmentClearHit{}, false
	}
	if shapeHit {
		return segmentClearHit{kind: "pad", object: bp.component, ref: bp.number, net: bp.net}, true
	}
	return segmentClearHit{}, false
}

type segmentClearTrackSeg struct {
	id         string
	net        string
	a, b       pcbmodel.Point
	threshold  float64
	minX, minY float64
	maxX, maxY float64
}

func (o *segmentClearTrackSeg) hit(seg *segmentClearSegment) (segmentClearHit, bool) {
	if !seg.intersectsBox(o.minX, o.minY, o.maxX, o.maxY) {
		return segmentClearHit{}, false
	}
	return o.hitIndexed(seg)
}

func (o *segmentClearTrackSeg) hitIndexed(seg *segmentClearSegment) (segmentClearHit, bool) {
	if segmentDistanceBelow(seg.a, seg.z, o.a, o.b, o.threshold) {
		return segmentClearHit{kind: "track", object: o.id, net: o.net}, true
	}
	return segmentClearHit{}, false
}

func segmentIntersectsBox(a, z pcbmodel.Point, minX, minY, maxX, maxY float64) bool {
	loX, hiX := a[0], z[0]
	if loX > hiX {
		loX, hiX = hiX, loX
	}
	if hiX < minX || loX > maxX {
		return false
	}
	loY, hiY := a[1], z[1]
	if loY > hiY {
		loY, hiY = hiY, loY
	}
	return hiY >= minY && loY <= maxY
}

type segmentClearVia struct {
	via             pcbmodel.Via
	prefilterRadius float64
	copperLimitSq   float64
	holeLimitSq     float64
	minX, minY      float64
	maxX, maxY      float64
}

func (o *segmentClearVia) hit(seg *segmentClearSegment) (segmentClearHit, bool) {
	if !seg.intersectsBox(o.minX, o.minY, o.maxX, o.maxY) {
		return segmentClearHit{}, false
	}
	return o.hitIndexed(seg)
}

func (o *segmentClearVia) hitIndexed(seg *segmentClearSegment) (segmentClearHit, bool) {
	centerSq := pointSegmentDistanceSquared(o.via.At, seg.a, seg.z)
	if o.copperLimitSq > 0 && centerSq < o.copperLimitSq {
		return segmentClearHit{kind: "via", object: o.via.ID, net: o.via.Net}, true
	}
	if o.holeLimitSq > 0 && centerSq < o.holeLimitSq {
		return segmentClearHit{kind: "hole", object: o.via.ID, net: o.via.Net}, true
	}
	return segmentClearHit{}, false
}

type segmentClearRegion struct {
	region     pcbmodel.Region
	margin     float64
	minX, minY float64
	maxX, maxY float64
	boxed      bool
}

func (o *segmentClearRegion) hit(seg *segmentClearSegment) (segmentClearHit, bool) {
	if o.boxed {
		margin := o.margin + 1e-6
		if seg.maxX+margin < o.minX || seg.minX-margin > o.maxX ||
			seg.maxY+margin < o.minY || seg.minY-margin > o.maxY {
			return segmentClearHit{}, false
		}
	}
	return o.hitIndexed(seg)
}

func (o *segmentClearRegion) hitIndexed(seg *segmentClearSegment) (segmentClearHit, bool) {
	if polylineHitsRegion(seg.a, seg.z, o.region, o.margin) {
		return segmentClearHit{kind: "region", object: o.region.ID, net: o.region.Net}, true
	}
	return segmentClearHit{}, false
}

type segmentClearReservationMeta struct {
	id, net, demandID string
}

type segmentClearReservedSeg struct {
	meta      int32
	a, b      pcbmodel.Point
	threshold float64
}

func (o *segmentClearReservedSeg) hit(seg *segmentClearSegment, meta *segmentClearReservationMeta) (segmentClearHit, bool) {
	expand := o.threshold + 1e-6
	if !seg.intersectsBox(
		math.Min(o.a[0], o.b[0])-expand, math.Min(o.a[1], o.b[1])-expand,
		math.Max(o.a[0], o.b[0])+expand, math.Max(o.a[1], o.b[1])+expand,
	) {
		return segmentClearHit{}, false
	}
	return o.hitIndexed(seg, meta)
}

func (o *segmentClearReservedSeg) hitIndexed(seg *segmentClearSegment, meta *segmentClearReservationMeta) (segmentClearHit, bool) {
	if segmentDistanceBelow(seg.a, seg.z, o.a, o.b, o.threshold) {
		return segmentClearHit{kind: "reservation", object: meta.id, net: meta.net, demandID: meta.demandID}, true
	}
	return segmentClearHit{}, false
}

type segmentClearReservedVia struct {
	meta          int32
	at            pcbmodel.Point
	copperLimitSq float64
	holeLimitSq   float64
	expand        float64
}

func (o *segmentClearReservedVia) hit(seg *segmentClearSegment, meta *segmentClearReservationMeta) (segmentClearHit, bool) {
	if !seg.intersectsBox(
		o.at[0]-o.expand, o.at[1]-o.expand,
		o.at[0]+o.expand, o.at[1]+o.expand,
	) {
		return segmentClearHit{}, false
	}
	return o.hitIndexed(seg, meta)
}

func (o *segmentClearReservedVia) hitIndexed(seg *segmentClearSegment, meta *segmentClearReservationMeta) (segmentClearHit, bool) {
	centerSq := pointSegmentDistanceSquared(o.at, seg.a, seg.z)
	if o.copperLimitSq > 0 && centerSq < o.copperLimitSq {
		return segmentClearHit{kind: "reservation-via", object: meta.id, net: meta.net, demandID: meta.demandID}, true
	}
	if o.holeLimitSq > 0 && centerSq < o.holeLimitSq {
		return segmentClearHit{kind: "reservation-hole", object: meta.id, net: meta.net, demandID: meta.demandID}, true
	}
	return segmentClearHit{}, false
}

type segmentClearReservation struct {
	metas    []segmentClearReservationMeta
	segments []segmentClearReservedSeg
	vias     []segmentClearReservedVia
	index    *segmentClearReservationIndex
}

const (
	segmentClearIndexMinItems            = 24
	segmentClearReservationIndexMinItems = 8
	segmentClearIndexMaxCells            = 64
	segmentClearBoxHasBox                = uint32(1) << 29
	segmentClearBoxIndexMask             = (uint32(1) << 29) - 1
)

type segmentClearBox struct {
	minX, minY float64
	maxX, maxY float64
	payload    uint32
}

// segmentClearGrid is an immutable uniform spatial grid. Query scratch/state
// lives in segmentClearGridQuery so one snapshot can be shared by parallel
// order trajectories and Auto trials safely.
type segmentClearGrid struct {
	boxes       []segmentClearBox
	minX, minY  float64
	maxX, maxY  float64
	cellSize    float64
	invCellSize float64
	cols, rows  int
	storage     []int32
	cellOffsets []int32
	cellItems   []int32
	always      []int32
}

var (
	segmentClearBoxPool           = newLaneSlicePool[segmentClearBox](64, 1<<14, false)
	segmentClearGridStoragePool   = newLaneSlicePool[int32](64, 1<<14, false)
	segmentClearReservedSegPool   = newLaneSlicePool[segmentClearReservedSeg](64, 1<<13, false)
	segmentClearReservedViaPool   = newLaneSlicePool[segmentClearReservedVia](64, 1<<12, false)
	segmentClearReservedMetaPool  = newLaneSlicePool[segmentClearReservationMeta](64, 1<<10, true)
	segmentClearBasePadPool       = newLaneSlicePool[segmentClearPad](64, 1<<12, true)
	segmentClearBasePadBoundsPool = newLaneSlicePool[segmentClearPadBounds](64, 1<<12, false)
	segmentClearBaseTrackPool     = newLaneSlicePool[segmentClearTrackSeg](64, 1<<12, true)
	segmentClearBaseViaPool       = newLaneSlicePool[segmentClearVia](64, 1<<11, true)
	segmentClearBaseRegionPool    = newLaneSlicePool[segmentClearRegion](64, 1<<10, true)

	segmentClearBaseObjectPool             = make(chan *segmentClearBase, 64)
	segmentClearReservationObjectPool      = make(chan *segmentClearReservation, 64)
	segmentClearGridObjectPool             = make(chan *segmentClearGrid, 64)
	segmentClearIndexObjectPool            = make(chan *segmentClearIndex, 64)
	segmentClearReservationIndexObjectPool = make(chan *segmentClearReservationIndex, 64)
)

func acquireSegmentClearBase() *segmentClearBase {
	select {
	case base := <-segmentClearBaseObjectPool:
		return base
	default:
		return &segmentClearBase{}
	}
}

func releaseSegmentClearBase(base *segmentClearBase) {
	if base == nil {
		return
	}
	segmentClearBasePadPool.put(base.pads)
	segmentClearBasePadBoundsPool.put(base.padBounds)
	segmentClearBaseTrackPool.put(base.trackSegs)
	segmentClearBaseViaPool.put(base.vias)
	segmentClearBaseRegionPool.put(base.regions)
	if base.index != nil {
		releaseSegmentClearIndex(base.index)
	}
	*base = segmentClearBase{}
	select {
	case segmentClearBaseObjectPool <- base:
	default:
	}
}

func acquireSegmentClearReservation() *segmentClearReservation {
	select {
	case res := <-segmentClearReservationObjectPool:
		return res
	default:
		return &segmentClearReservation{}
	}
}

func releaseSegmentClearReservation(res *segmentClearReservation) {
	if res == nil {
		return
	}
	segmentClearReservedMetaPool.put(res.metas)
	segmentClearReservedSegPool.put(res.segments)
	segmentClearReservedViaPool.put(res.vias)
	if res.index != nil {
		releaseSegmentClearReservationIndex(res.index)
	}
	*res = segmentClearReservation{}
	select {
	case segmentClearReservationObjectPool <- res:
	default:
	}
}

func acquireSegmentClearGrid() *segmentClearGrid {
	select {
	case grid := <-segmentClearGridObjectPool:
		return grid
	default:
		return &segmentClearGrid{}
	}
}

func releaseSegmentClearGrid(grid *segmentClearGrid) {
	if grid == nil {
		return
	}
	segmentClearBoxPool.put(grid.boxes)
	segmentClearGridStoragePool.put(grid.storage)
	*grid = segmentClearGrid{}
	select {
	case segmentClearGridObjectPool <- grid:
	default:
	}
}

func releaseSegmentClearIndex(idx *segmentClearIndex) {
	if idx == nil {
		return
	}
	if idx.grid != nil {
		releaseSegmentClearGrid(idx.grid)
	}
	*idx = segmentClearIndex{}
	select {
	case segmentClearIndexObjectPool <- idx:
	default:
	}
}

func releaseSegmentClearReservationIndex(idx *segmentClearReservationIndex) {
	if idx == nil {
		return
	}
	if idx.grid != nil {
		releaseSegmentClearGrid(idx.grid)
	}
	*idx = segmentClearReservationIndex{}
	select {
	case segmentClearReservationIndexObjectPool <- idx:
	default:
	}
}

func segmentClearGridRange(grid *segmentClearGrid, box *segmentClearBox) (x0, y0, x1, y1 int, indexed bool) {
	if box.payload&segmentClearBoxHasBox == 0 {
		return 0, 0, 0, 0, false
	}
	x0 = gridCellCoord(box.minX, grid.minX, grid.invCellSize, grid.cols)
	x1 = gridCellCoord(box.maxX, grid.minX, grid.invCellSize, grid.cols)
	y0 = gridCellCoord(box.minY, grid.minY, grid.invCellSize, grid.rows)
	y1 = gridCellCoord(box.maxY, grid.minY, grid.invCellSize, grid.rows)
	if (x1-x0+1)*(y1-y0+1) > 64 {
		return 0, 0, 0, 0, false
	}
	return x0, y0, x1, y1, true
}

type segmentClearGridQuery struct {
	grid       *segmentClearGrid
	seen       []uint32
	stamp      uint32
	buckets    [4][]int32
	queries    int
	candidates int
}

func buildSegmentClearGrid(boxes []segmentClearBox, minItems int) *segmentClearGrid {
	if len(boxes) < minItems {
		return nil
	}
	first := true
	minX, minY, maxX, maxY := 0.0, 0.0, 0.0, 0.0
	for i := range boxes {
		box := &boxes[i]
		if box.payload&segmentClearBoxHasBox == 0 {
			continue
		}
		if first {
			minX, minY, maxX, maxY = box.minX, box.minY, box.maxX, box.maxY
			first = false
			continue
		}
		minX = math.Min(minX, box.minX)
		minY = math.Min(minY, box.minY)
		maxX = math.Max(maxX, box.maxX)
		maxY = math.Max(maxY, box.maxY)
	}
	if first {
		return nil
	}
	span := math.Max(maxX-minX, maxY-minY)
	if span <= 0 {
		span = 1
	}
	target := int(math.Ceil(math.Sqrt(float64(len(boxes)))))
	if target < 4 {
		target = 4
	}
	if target > segmentClearIndexMaxCells {
		target = segmentClearIndexMaxCells
	}
	grid := acquireSegmentClearGrid()
	*grid = segmentClearGrid{
		boxes: boxes, minX: minX, minY: minY, maxX: maxX, maxY: maxY,
		cellSize: span / float64(target),
	}
	if grid.cellSize <= 0 {
		grid.cellSize = 1
	}
	grid.invCellSize = 1 / grid.cellSize
	grid.cols = int(math.Floor((maxX-minX)*grid.invCellSize)) + 1
	grid.rows = int(math.Floor((maxY-minY)*grid.invCellSize)) + 1
	if grid.cols < 1 {
		grid.cols = 1
	}
	if grid.rows < 1 {
		grid.rows = 1
	}
	cellCount := grid.cols * grid.rows
	var offsetsStack [513]int32
	var offsets []int32
	if cellCount <= len(offsetsStack)-1 {
		offsets = offsetsStack[:cellCount+1]
	} else {
		offsets = make([]int32, cellCount+1)
	}
	for i := range boxes {
		x0, y0, x1, y1, indexed := segmentClearGridRange(grid, &boxes[i])
		if !indexed {
			grid.always = append(grid.always, int32(i))
			continue
		}
		for y := y0; y <= y1; y++ {
			for x := x0; x <= x1; x++ {
				offsets[y*grid.cols+x+1]++
			}
		}
	}
	for i := 0; i < cellCount; i++ {
		offsets[i+1] += offsets[i]
	}
	storageLen := cellCount + 1 + int(offsets[cellCount])
	storage := segmentClearGridStoragePool.get(storageLen)
	storage = storage[:storageLen]
	grid.storage = storage
	grid.cellOffsets = storage[: cellCount+1 : cellCount+1]
	grid.cellItems = storage[cellCount+1:]
	copy(grid.cellOffsets, offsets)
	var cursorStack [512]int32
	var cursor []int32
	if cellCount <= len(cursorStack) {
		cursor = cursorStack[:cellCount]
	} else {
		cursor = make([]int32, cellCount)
	}
	copy(cursor, grid.cellOffsets[:cellCount])
	for i := range boxes {
		x0, y0, x1, y1, indexed := segmentClearGridRange(grid, &boxes[i])
		if !indexed {
			continue
		}
		for y := y0; y <= y1; y++ {
			for x := x0; x <= x1; x++ {
				cell := y*grid.cols + x
				pos := cursor[cell]
				cursor[cell] = pos + 1
				grid.cellItems[pos] = int32(i)
			}
		}
	}
	return grid
}

func gridCellCoord(v, min, invCellSize float64, limit int) int {
	f := (v - min) * invCellSize
	if f <= 0 {
		return 0
	}
	if f >= float64(limit) {
		return limit - 1
	}
	return int(f)
}

func (q *segmentClearGridQuery) query(seg *segmentClearSegment) *[4][]int32 {
	q.queries++
	q.stamp++
	if q.stamp == 0 {
		clear(q.seen)
		q.stamp = 1
	}
	for i := range q.buckets {
		q.buckets[i] = q.buckets[i][:0]
	}
	grid := q.grid
	if seg.maxX < grid.minX || seg.minX > grid.maxX || seg.maxY < grid.minY || seg.minY > grid.maxY {
		return &q.buckets
	}
	qMinX := seg.minX - 1e-6
	qMaxX := seg.maxX + 1e-6
	qMinY := seg.minY - 1e-6
	qMaxY := seg.maxY + 1e-6
	x0 := gridCellCoord(qMinX, grid.minX, grid.invCellSize, grid.cols)
	x1 := gridCellCoord(qMaxX, grid.minX, grid.invCellSize, grid.cols)
	y0 := gridCellCoord(qMinY, grid.minY, grid.invCellSize, grid.rows)
	y1 := gridCellCoord(qMaxY, grid.minY, grid.invCellSize, grid.rows)
	if len(grid.always) == 0 && ((x0 == x1 && y1 == y0+1) || (y0 == y1 && x1 == x0+1)) {
		seen := q.seen
		if len(seen) != len(grid.boxes) {
			if cap(seen) < len(grid.boxes) {
				seen = make([]uint32, len(grid.boxes))
			} else {
				seen = seen[:len(grid.boxes)]
				clear(seen)
			}
			q.seen = seen
		}
		var cells [2]int
		if x0 == x1 {
			cells[0] = y0*grid.cols + x0
			cells[1] = y1*grid.cols + x0
		} else {
			cells[0] = y0*grid.cols + x0
			cells[1] = y0*grid.cols + x1
		}
		for _, cell := range cells {
			for p := grid.cellOffsets[cell]; p < grid.cellOffsets[cell+1]; p++ {
				id := int(grid.cellItems[p])
				if seen[id] == q.stamp {
					continue
				}
				seen[id] = q.stamp
				box := &grid.boxes[id]
				if box.minX > qMaxX || box.maxX < qMinX || box.minY > qMaxY || box.maxY < qMinY {
					continue
				}
				kind := box.payload >> 30
				q.buckets[kind] = append(q.buckets[kind], int32(box.payload&segmentClearBoxIndexMask))
			}
		}
		for i := range q.buckets {
			q.candidates += len(q.buckets[i])
		}
		return &q.buckets
	}
	if x0 == x1 && y0 == y1 && len(grid.always) == 0 {
		cell := y0*grid.cols + x0
		for p := grid.cellOffsets[cell]; p < grid.cellOffsets[cell+1]; p++ {
			box := &grid.boxes[int(grid.cellItems[p])]
			if box.minX > qMaxX || box.maxX < qMinX || box.minY > qMaxY || box.maxY < qMinY {
				continue
			}
			kind := box.payload >> 30
			q.buckets[kind] = append(q.buckets[kind], int32(box.payload&segmentClearBoxIndexMask))
		}
		for i := range q.buckets {
			q.candidates += len(q.buckets[i])
		}
		return &q.buckets
	}
	seen := q.seen
	if len(seen) != len(grid.boxes) {
		if cap(seen) < len(grid.boxes) {
			seen = make([]uint32, len(grid.boxes))
		} else {
			seen = seen[:len(grid.boxes)]
			clear(seen)
		}
		q.seen = seen
	}
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			cell := y*grid.cols + x
			if grid.cellOffsets[cell] == grid.cellOffsets[cell+1] {
				continue
			}
			for p := grid.cellOffsets[cell]; p < grid.cellOffsets[cell+1]; p++ {
				id := int(grid.cellItems[p])
				if seen[id] == q.stamp {
					continue
				}
				seen[id] = q.stamp
				box := &grid.boxes[id]
				if box.minX > qMaxX || box.maxX < qMinX || box.minY > qMaxY || box.maxY < qMinY {
					continue
				}
				kind := box.payload >> 30
				q.buckets[kind] = append(q.buckets[kind], int32(box.payload&segmentClearBoxIndexMask))
			}
		}
	}
	for _, raw := range grid.always {
		id := int(raw)
		if seen[id] == q.stamp {
			continue
		}
		seen[id] = q.stamp
		box := &grid.boxes[id]
		if box.payload&segmentClearBoxHasBox != 0 && (box.minX > qMaxX || box.maxX < qMinX || box.minY > qMaxY || box.maxY < qMinY) {
			continue
		}
		kind := box.payload >> 30
		q.buckets[kind] = append(q.buckets[kind], int32(box.payload&segmentClearBoxIndexMask))
	}
	for i := range q.buckets {
		q.candidates += len(q.buckets[i])
	}
	return &q.buckets
}

type segmentClearIndex struct {
	grid *segmentClearGrid
}

type segmentClearReservationIndex struct {
	grid *segmentClearGrid
}

type segmentClearPadBounds struct {
	minX, minY float64
	maxX, maxY float64
}

type segmentClearBase struct {
	board         pcbmodel.Board
	d             Demand
	layer         int
	margin        float64
	outlineMargin float64
	outlineLimit  float64
	outlineMinX   float64
	outlineMaxX   float64
	outlineMinY   float64
	outlineMaxY   float64
	trackBase     float64
	viaCopperBase float64
	viaHoleBase   float64
	pads          []segmentClearPad
	padBounds     []segmentClearPadBounds
	trackSegs     []segmentClearTrackSeg
	vias          []segmentClearVia
	regions       []segmentClearRegion
	index         *segmentClearIndex
	outline       compiledOutline
}

func segmentClearIndexPayload(kind uint32, index int) uint32 {
	return kind<<30 | uint32(index)&segmentClearBoxIndexMask
}

func buildSegmentClearReservationIndex(res *segmentClearReservation) *segmentClearReservationIndex {
	total := len(res.segments) + len(res.vias)
	if total < segmentClearReservationIndexMinItems {
		return nil
	}
	var idx *segmentClearReservationIndex
	select {
	case idx = <-segmentClearReservationIndexObjectPool:
	default:
		idx = &segmentClearReservationIndex{}
	}
	boxes := segmentClearBoxPool.get(total)
	boxes = boxes[:total]
	for i := range res.segments {
		seg := &res.segments[i]
		expand := seg.threshold + 1e-6
		boxes[i] = segmentClearBox{
			payload: segmentClearIndexPayload(0, i) | segmentClearBoxHasBox,
			minX:    math.Min(seg.a[0], seg.b[0]) - expand, minY: math.Min(seg.a[1], seg.b[1]) - expand,
			maxX: math.Max(seg.a[0], seg.b[0]) + expand, maxY: math.Max(seg.a[1], seg.b[1]) + expand,
		}
	}
	base := len(res.segments)
	for i := range res.vias {
		via := &res.vias[i]
		boxes[base+i] = segmentClearBox{
			payload: segmentClearIndexPayload(1, i) | segmentClearBoxHasBox,
			minX:    via.at[0] - via.expand, minY: via.at[1] - via.expand,
			maxX: via.at[0] + via.expand, maxY: via.at[1] + via.expand,
		}
	}
	grid := buildSegmentClearGrid(boxes, segmentClearReservationIndexMinItems)
	if grid == nil {
		segmentClearBoxPool.put(boxes)
		*idx = segmentClearReservationIndex{}
		select {
		case segmentClearReservationIndexObjectPool <- idx:
		default:
		}
		return nil
	}
	idx.grid = grid
	return idx
}

func buildSegmentClearReservation(base *segmentClearBase, selected []pcbrouting.JointCandidate) *segmentClearReservation {
	res := acquireSegmentClearReservation()
	if base == nil {
		return res
	}
	segCap, viaCap := 0, 0
	for _, cand := range selected {
		for _, route := range cand.Routes {
			if route.Net != base.d.Net && route.Layer == base.layer && len(route.Points) >= 2 {
				segCap += len(route.Points) - 1
			}
		}
		for _, via := range cand.Vias {
			if via.Net != base.d.Net {
				viaCap++
			}
		}
	}
	res.metas = segmentClearReservedMetaPool.get(len(selected) + viaCap)
	res.metas = res.metas[:0]
	res.segments = segmentClearReservedSegPool.get(segCap)
	res.segments = res.segments[:0]
	res.vias = segmentClearReservedViaPool.get(viaCap)
	res.vias = res.vias[:0]
	rules := base.board.Rules
	viaCopperBase := base.viaCopperBase
	viaHoleBase := base.viaHoleBase
	for _, cand := range selected {
		for _, route := range cand.Routes {
			if route.Net == base.d.Net || route.Layer != base.layer || len(route.Points) < 2 {
				continue
			}
			threshold := base.trackBase + route.Width/2
			if threshold <= 0 {
				continue
			}
			metaIdx := int32(len(res.metas))
			res.metas = append(res.metas, segmentClearReservationMeta{id: route.ID, net: route.Net, demandID: cand.DemandID})
			for i := 1; i < len(route.Points); i++ {
				a, z := route.Points[i-1], route.Points[i]
				res.segments = append(res.segments, segmentClearReservedSeg{
					meta: metaIdx, a: a, b: z, threshold: threshold,
				})
			}
		}
		for _, via := range cand.Vias {
			if via.Net == base.d.Net {
				continue
			}
			copperLimit := viaCopperBase + via.Diameter/2
			holeEnabled := rules.HoleClearance > 0 && via.Drill > 0
			holeLimit := viaHoleBase + via.Drill/2
			maxLimit := copperLimit
			if holeEnabled && holeLimit > maxLimit {
				maxLimit = holeLimit
			}
			if maxLimit <= 0 {
				continue
			}
			copperLimitSq, holeLimitSq := 0.0, 0.0
			if copperLimit > 0 {
				copperLimitSq = copperLimit * copperLimit
			}
			if holeEnabled && holeLimit > 0 {
				holeLimitSq = holeLimit * holeLimit
			}
			metaIdx := int32(len(res.metas))
			res.metas = append(res.metas, segmentClearReservationMeta{id: via.ID, net: via.Net, demandID: cand.DemandID})
			expand := maxLimit + 1e-6
			res.vias = append(res.vias, segmentClearReservedVia{
				meta: metaIdx, at: via.At,
				copperLimitSq: copperLimitSq, holeLimitSq: holeLimitSq, expand: expand,
			})
		}
	}
	res.index = buildSegmentClearReservationIndex(res)
	return res
}

func buildSegmentClearBase(board pcbmodel.Board, d Demand, layer int) *segmentClearBase {
	geom := newCompiledBoardGeometry(board)
	return buildSegmentClearBaseParts(board, d, layer, geom.outline, geom.pads)
}

func buildSegmentClearBaseWithOutline(board pcbmodel.Board, d Demand, layer int, outline compiledOutline) *segmentClearBase {
	return buildSegmentClearBaseParts(board, d, layer, outline, compileBoardPads(board))
}

func buildSegmentClearBaseParts(board pcbmodel.Board, d Demand, layer int, outline compiledOutline, boardPads []compiledBoardPad) *segmentClearBase {
	margin := d.Width/2 + board.Rules.Clearance
	holeExtra := 0.0
	if board.Rules.HoleClearance > board.Rules.Clearance {
		holeExtra = board.Rules.HoleClearance - board.Rules.Clearance
	}
	outlineMargin := d.Width/2 + board.Rules.CopperToEdge
	outlineLimit := outlineMargin - 1e-7
	if outlineLimit < 0 {
		outlineLimit = 0
	}
	base := acquireSegmentClearBase()
	*base = segmentClearBase{
		board: board, d: d, layer: layer, margin: margin,
		outlineMargin: outlineMargin, outlineLimit: outlineLimit,
		outline:       outline,
		trackBase:     d.Width/2 + trackSpacing(board.Rules) - 1e-7,
		viaCopperBase: d.Width/2 + board.Rules.Clearance - 1e-7,
		viaHoleBase:   d.Width/2 + board.Rules.HoleClearance - 1e-7,
	}
	if outline.rect {
		base.outlineMinX = outline.minX + outlineLimit
		base.outlineMaxX = outline.maxX - outlineLimit
		base.outlineMinY = outline.minY + outlineLimit
		base.outlineMaxY = outline.maxY - outlineLimit
	}
	padCap, trackSegCap, viaCap, regionCap := 0, 0, 0, 0
	for i := range boardPads {
		pad := &boardPads[i]
		if pad.net != d.Net && (pad.layer == pcbmodel.LayerMulti || pad.layer == layer) {
			padCap++
		}
	}
	for _, track := range board.Tracks {
		if track.Net == d.Net || track.Layer != layer || len(track.Points) < 2 {
			continue
		}
		if d.Width/2+track.Width/2+trackSpacing(board.Rules)-1e-7 > 0 {
			trackSegCap += len(track.Points) - 1
		}
	}
	for _, via := range board.Vias {
		if via.Net != d.Net {
			viaCap++
		}
	}
	for _, region := range board.Regions {
		if isPlaneRegion(region) || (region.Layer != layer && region.Layer != pcbmodel.LayerMulti) {
			continue
		}
		if region.Kind == "rule" && containsString(region.Rules, "no-wires") || region.Kind == "copper" && region.Net != d.Net {
			regionCap++
		}
	}
	base.pads = segmentClearBasePadPool.get(padCap)
	base.pads = base.pads[:0]
	base.padBounds = segmentClearBasePadBoundsPool.get(padCap)
	base.padBounds = base.padBounds[:0]
	base.trackSegs = segmentClearBaseTrackPool.get(trackSegCap)
	base.trackSegs = base.trackSegs[:0]
	base.vias = segmentClearBaseViaPool.get(viaCap)
	base.vias = base.vias[:0]
	base.regions = segmentClearBaseRegionPool.get(regionCap)
	base.regions = base.regions[:0]
	for i := range boardPads {
		cp := &boardPads[i]
		if cp.net == d.Net || (cp.layer != pcbmodel.LayerMulti && cp.layer != layer) {
			continue
		}
		geom := &cp.geom
		padLimit := margin - 1e-7
		circleLimitSq := 0.0
		if total := padLimit + geom.halfW; total > 0 {
			circleLimitSq = total * total
		}
		holePointLimitSq := 0.0
		if board.Rules.HoleClearance > 0 && cp.drill > 0 {
			if limit := cp.drill/2 + d.Width/2 + board.Rules.HoleClearance - 1e-7; limit > 0 {
				holePointLimitSq = limit * limit
			}
		}
		var extX, extY float64
		if geom.shape == padShapeCircle {
			extX, extY = geom.halfW, geom.halfW
		} else {
			absCos, absSin := math.Abs(geom.cos), math.Abs(geom.sin)
			extX = absCos*geom.halfW + absSin*geom.halfH
			extY = absSin*geom.halfW + absCos*geom.halfH
		}
		if padLimit > 0 {
			extX += padLimit
			extY += padLimit
		}
		if holePointLimitSq > 0 {
			hl := math.Sqrt(holePointLimitSq)
			if hl > extX {
				extX = hl
			}
			if hl > extY {
				extY = hl
			}
		}
		extX += 1e-6
		extY += 1e-6
		hitKind := padHitRotated
		if geom.shape == padShapeCircle {
			hitKind = padHitCircle
		} else if geom.cos == 1 && geom.sin == 0 {
			switch geom.shape {
			case padShapeOval:
				hitKind = padHitAlignedOval
			case padShapeRoundRect:
				hitKind = padHitAlignedRoundRect
			default:
				hitKind = padHitAlignedRect
			}
		}
		pad := segmentClearPad{
			boardPad: cp, hitKind: hitKind,
			padLimit: padLimit, circleLimitSq: circleLimitSq, holePointLimitSq: holePointLimitSq,
			minX: geom.center[0] - extX, maxX: geom.center[0] + extX,
			minY: geom.center[1] - extY, maxY: geom.center[1] + extY,
		}
		base.pads = append(base.pads, pad)
		base.padBounds = append(base.padBounds, segmentClearPadBounds{
			minX: pad.minX, minY: pad.minY, maxX: pad.maxX, maxY: pad.maxY,
		})
	}
	for _, track := range board.Tracks {
		if track.Net == d.Net || track.Layer != layer {
			continue
		}
		threshold := d.Width/2 + track.Width/2 + trackSpacing(board.Rules) - 1e-7
		if threshold <= 0 {
			continue
		}
		for i := 1; i < len(track.Points); i++ {
			a, z := track.Points[i-1], track.Points[i]
			expand := threshold + 1e-6
			base.trackSegs = append(base.trackSegs, segmentClearTrackSeg{
				id: track.ID, net: track.Net, a: a, b: z, threshold: threshold,
				minX: math.Min(a[0], z[0]) - expand, maxX: math.Max(a[0], z[0]) + expand,
				minY: math.Min(a[1], z[1]) - expand, maxY: math.Max(a[1], z[1]) + expand,
			})
		}
	}
	for _, via := range board.Vias {
		if via.Net == d.Net {
			continue
		}
		radius := via.Diameter / 2
		if via.Drill > 0 && via.Drill/2+holeExtra > radius {
			radius = via.Drill/2 + holeExtra
		}
		prefilter := radius + margin + 1e-6
		copperLimitSq := 0.0
		if limit := d.Width/2 + via.Diameter/2 + board.Rules.Clearance - 1e-7; limit > 0 {
			copperLimitSq = limit * limit
		}
		holeLimitSq := 0.0
		if board.Rules.HoleClearance > 0 && via.Drill > 0 {
			if limit := d.Width/2 + via.Drill/2 + board.Rules.HoleClearance - 1e-7; limit > 0 {
				holeLimitSq = limit * limit
			}
		}
		base.vias = append(base.vias, segmentClearVia{
			via: via, prefilterRadius: prefilter,
			copperLimitSq: copperLimitSq, holeLimitSq: holeLimitSq,
			minX: via.At[0] - prefilter, maxX: via.At[0] + prefilter,
			minY: via.At[1] - prefilter, maxY: via.At[1] + prefilter,
		})
	}
	for _, region := range board.Regions {
		if isPlaneRegion(region) {
			continue
		}
		if region.Layer != layer && region.Layer != pcbmodel.LayerMulti {
			continue
		}
		blocked := region.Kind == "rule" && containsString(region.Rules, "no-wires") || region.Kind == "copper" && region.Net != d.Net
		if !blocked {
			continue
		}
		regionMargin := margin
		if containsString(region.Rules, "copper-edge") {
			regionMargin = d.Width/2 + board.Rules.CopperToEdge
		}
		minX, minY, maxX, maxY, boxed := contourBox(region)
		base.regions = append(base.regions, segmentClearRegion{
			region: region, margin: regionMargin, minX: minX, minY: minY, maxX: maxX, maxY: maxY, boxed: boxed,
		})
	}
	base.index = buildSegmentClearIndex(base)
	return base
}
func buildSegmentClearIndex(base *segmentClearBase) *segmentClearIndex {
	total := len(base.pads) + len(base.trackSegs) + len(base.vias) + len(base.regions)
	if total < segmentClearIndexMinItems {
		return nil
	}
	var idx *segmentClearIndex
	select {
	case idx = <-segmentClearIndexObjectPool:
	default:
		idx = &segmentClearIndex{}
	}
	boxes := segmentClearBoxPool.get(total)
	boxes = boxes[:total]
	offset := 0
	for i := range base.pads {
		o := &base.pads[i]
		boxes[offset+i] = segmentClearBox{
			payload: segmentClearIndexPayload(0, i) | segmentClearBoxHasBox,
			minX:    o.minX, minY: o.minY, maxX: o.maxX, maxY: o.maxY,
		}
	}
	offset += len(base.pads)
	for i := range base.trackSegs {
		o := &base.trackSegs[i]
		boxes[offset+i] = segmentClearBox{
			payload: segmentClearIndexPayload(1, i) | segmentClearBoxHasBox,
			minX:    o.minX, minY: o.minY, maxX: o.maxX, maxY: o.maxY,
		}
	}
	offset += len(base.trackSegs)
	for i := range base.vias {
		o := &base.vias[i]
		boxes[offset+i] = segmentClearBox{
			payload: segmentClearIndexPayload(2, i) | segmentClearBoxHasBox,
			minX:    o.minX, minY: o.minY, maxX: o.maxX, maxY: o.maxY,
		}
	}
	offset += len(base.vias)
	for i := range base.regions {
		o := &base.regions[i]
		box := segmentClearBox{payload: segmentClearIndexPayload(3, i)}
		if o.boxed {
			expand := o.margin + 1e-6
			box.payload |= segmentClearBoxHasBox
			box.minX, box.maxX = o.minX-expand, o.maxX+expand
			box.minY, box.maxY = o.minY-expand, o.maxY+expand
		}
		boxes[offset+i] = box
	}
	grid := buildSegmentClearGrid(boxes, segmentClearIndexMinItems)
	if grid == nil {
		segmentClearBoxPool.put(boxes)
		*idx = segmentClearIndex{}
		select {
		case segmentClearIndexObjectPool <- idx:
		default:
		}
		return nil
	}
	idx.grid = grid
	return idx
}

func (base *segmentClearBase) rejectHit(hit segmentClearHit, a, z pcbmodel.Point, observe func(Conflict)) bool {
	if observe != nil {
		object, ref := hit.object, hit.ref
		if hit.kind == "pad" || hit.kind == "hole" {
			object, ref = object+"."+ref, object
		}
		observe(Conflict{
			DemandID: base.d.ID, Net: base.d.Net, Layer: base.layer, Kind: hit.kind,
			Object: object, Ref: ref, ConflictNet: hit.net,
			ConflictDemandID: hit.demandID, Segment: [2]pcbmodel.Point{a, z},
		})
	}
	return false
}

type segmentClearRuntime struct {
	base        *segmentClearBase
	reservation *segmentClearReservation
	baseQuery   segmentClearGridQuery
	resQuery    segmentClearGridQuery
	clearFn     pcbrouting.SegmentClear
}

func (base *segmentClearBase) newRuntime(reservation *segmentClearReservation) *segmentClearRuntime {
	rt := &segmentClearRuntime{base: base, reservation: reservation}
	if base != nil && base.index != nil && base.index.grid != nil {
		rt.baseQuery.grid = base.index.grid
	}
	if reservation != nil && reservation.index != nil && reservation.index.grid != nil {
		rt.resQuery.grid = reservation.index.grid
	}
	return rt
}

func (q *segmentClearGridQuery) reset() {
	q.grid = nil
	q.stamp = 0
	q.queries = 0
	q.candidates = 0
	q.seen = q.seen[:0]
	for i := range q.buckets {
		q.buckets[i] = q.buckets[i][:0]
	}
}

func (rt *segmentClearRuntime) begin(base *segmentClearBase, reservation *segmentClearReservation) {
	rt.base = base
	rt.reservation = reservation
	rt.baseQuery.reset()
	rt.resQuery.reset()
	if base != nil && base.index != nil && base.index.grid != nil {
		rt.baseQuery.grid = base.index.grid
	}
	if reservation != nil && reservation.index != nil && reservation.index.grid != nil {
		rt.resQuery.grid = reservation.index.grid
	}
}

func (rt *segmentClearRuntime) releaseForReuse() {
	rt.base = nil
	rt.reservation = nil
	rt.baseQuery.reset()
	rt.resQuery.reset()
}

func (rt *segmentClearRuntime) clearPointLinear(p pcbmodel.Point) bool {
	base := rt.base
	px, py := p[0], p[1]
	if px < base.outlineMinX || px > base.outlineMaxX || py < base.outlineMinY || py > base.outlineMaxY {
		return false
	}
	var seg segmentClearSegment
	segReady := false
	ensureSeg := func() *segmentClearSegment {
		if !segReady {
			seg = newSegmentClearSegment(p, p)
			segReady = true
		}
		return &seg
	}
	pads := base.pads
	if bounds := base.padBounds; len(bounds) == len(pads) {
		for i := range bounds {
			b := &bounds[i]
			if px < b.minX || px > b.maxX || py < b.minY || py > b.maxY {
				continue
			}
			if _, blocked := pads[i].hitIndexed(ensureSeg()); blocked {
				return false
			}
		}
	} else {
		for i := range pads {
			o := &pads[i]
			if px < o.minX || px > o.maxX || py < o.minY || py > o.maxY {
				continue
			}
			if _, blocked := o.hitIndexed(ensureSeg()); blocked {
				return false
			}
		}
	}
	tracks := base.trackSegs
	for i := range tracks {
		o := &tracks[i]
		if px < o.minX || px > o.maxX || py < o.minY || py > o.maxY {
			continue
		}
		if _, blocked := o.hitIndexed(ensureSeg()); blocked {
			return false
		}
	}
	vias := base.vias
	for i := range vias {
		o := &vias[i]
		if px < o.minX || px > o.maxX || py < o.minY || py > o.maxY {
			continue
		}
		if _, blocked := o.hitIndexed(ensureSeg()); blocked {
			return false
		}
	}
	for i := range base.regions {
		if _, blocked := base.regions[i].hit(ensureSeg()); blocked {
			return false
		}
	}
	return true
}

func (rt *segmentClearRuntime) clearPoint(p pcbmodel.Point) bool {
	base := rt.base
	if base == nil {
		return true
	}
	if rt.reservation == nil && rt.baseQuery.grid == nil && base.outline.rect {
		return rt.clearPointLinear(p)
	}
	return rt.clear(p, p)
}

func (rt *segmentClearRuntime) clear(a, z pcbmodel.Point) bool {
	base := rt.base
	if base == nil {
		return true
	}
	seg := newSegmentClearSegment(a, z)
	outline := &base.outline
	if outline.rect {
		if seg.minX < base.outlineMinX || seg.maxX > base.outlineMaxX ||
			seg.minY < base.outlineMinY || seg.maxY > base.outlineMaxY {
			return false
		}
	} else if !outline.segmentInsideSegmentPolygon(&seg, base.outlineMargin) {
		return false
	}
	if rt.baseQuery.grid != nil {
		buckets := rt.baseQuery.query(&seg)
		for _, raw := range buckets[0] {
			if _, blocked := base.pads[int(raw)].hitIndexed(&seg); blocked {
				return false
			}
		}
		for _, raw := range buckets[1] {
			if _, blocked := base.trackSegs[int(raw)].hitIndexed(&seg); blocked {
				return false
			}
		}
		for _, raw := range buckets[2] {
			if _, blocked := base.vias[int(raw)].hitIndexed(&seg); blocked {
				return false
			}
		}
		for _, raw := range buckets[3] {
			if _, blocked := base.regions[int(raw)].hitIndexed(&seg); blocked {
				return false
			}
		}
	} else {
		sMinX, sMaxX, sMinY, sMaxY := seg.minX, seg.maxX, seg.minY, seg.maxY
		pads := base.pads
		if bounds := base.padBounds; len(bounds) == len(pads) {
			for i := range bounds {
				b := &bounds[i]
				if sMaxX < b.minX || sMinX > b.maxX || sMaxY < b.minY || sMinY > b.maxY {
					continue
				}
				if _, blocked := pads[i].hitIndexed(&seg); blocked {
					return false
				}
			}
		} else {
			for i := range pads {
				o := &pads[i]
				if sMaxX < o.minX || sMinX > o.maxX || sMaxY < o.minY || sMinY > o.maxY {
					continue
				}
				if _, blocked := o.hitIndexed(&seg); blocked {
					return false
				}
			}
		}
		tracks := base.trackSegs
		for i := range tracks {
			o := &tracks[i]
			if sMaxX < o.minX || sMinX > o.maxX || sMaxY < o.minY || sMinY > o.maxY {
				continue
			}
			if _, blocked := o.hitIndexed(&seg); blocked {
				return false
			}
		}
		vias := base.vias
		for i := range vias {
			o := &vias[i]
			if sMaxX < o.minX || sMinX > o.maxX || sMaxY < o.minY || sMinY > o.maxY {
				continue
			}
			if _, blocked := o.hitIndexed(&seg); blocked {
				return false
			}
		}
		for i := range base.regions {
			if _, blocked := base.regions[i].hit(&seg); blocked {
				return false
			}
		}
	}
	if res := rt.reservation; res != nil {
		if rt.resQuery.grid != nil {
			buckets := rt.resQuery.query(&seg)
			for _, raw := range buckets[0] {
				item := &res.segments[int(raw)]
				if _, blocked := item.hitIndexed(&seg, &res.metas[item.meta]); blocked {
					return false
				}
			}
			for _, raw := range buckets[1] {
				item := &res.vias[int(raw)]
				if _, blocked := item.hitIndexed(&seg, &res.metas[item.meta]); blocked {
					return false
				}
			}
		} else {
			for i := range res.segments {
				item := &res.segments[i]
				if _, blocked := item.hit(&seg, &res.metas[item.meta]); blocked {
					return false
				}
			}
			for i := range res.vias {
				item := &res.vias[i]
				if _, blocked := item.hit(&seg, &res.metas[item.meta]); blocked {
					return false
				}
			}
		}
	}
	return true
}

func (base *segmentClearBase) clearFast(reservation *segmentClearReservation) pcbrouting.SegmentClear {
	return base.newRuntime(reservation).clear
}

func (base *segmentClearBase) clearLinearObserved(selected []pcbrouting.JointCandidate, observe func(Conflict)) pcbrouting.SegmentClear {
	return func(a, z pcbrouting.Point) bool {
		seg := newSegmentClearSegment(a, z)
		outline := &base.outline
		if outline.rect {
			if seg.minX < base.outlineMinX || seg.maxX > base.outlineMaxX ||
				seg.minY < base.outlineMinY || seg.maxY > base.outlineMaxY {
				return base.rejectHit(segmentClearHit{kind: "outline", object: "board-outline"}, a, z, observe)
			}
		} else if !outline.segmentInsideSegmentPolygon(&seg, base.outlineMargin) {
			return base.rejectHit(segmentClearHit{kind: "outline", object: "board-outline"}, a, z, observe)
		}
		for i := range base.pads {
			if hit, blocked := base.pads[i].hit(&seg); blocked {
				return base.rejectHit(hit, a, z, observe)
			}
		}
		for i := range base.trackSegs {
			if hit, blocked := base.trackSegs[i].hit(&seg); blocked {
				return base.rejectHit(hit, a, z, observe)
			}
		}
		for i := range base.vias {
			if hit, blocked := base.vias[i].hit(&seg); blocked {
				return base.rejectHit(hit, a, z, observe)
			}
		}
		for i := range base.regions {
			if hit, blocked := base.regions[i].hit(&seg); blocked {
				return base.rejectHit(hit, a, z, observe)
			}
		}
		// Preserve the original candidate -> route -> via observation order.
		for _, candidate := range selected {
			for _, route := range candidate.Routes {
				if route.Net == base.d.Net || route.Layer != base.layer {
					continue
				}
				threshold := base.d.Width/2 + route.Width/2 + trackSpacing(base.board.Rules) - 1e-7
				for i := 1; i < len(route.Points); i++ {
					if segmentDistance(a, z, route.Points[i-1], route.Points[i]) < threshold {
						return base.rejectHit(segmentClearHit{kind: "reservation", object: route.ID, net: route.Net, demandID: candidate.DemandID}, a, z, observe)
					}
				}
			}
			for _, via := range candidate.Vias {
				if via.Net == base.d.Net {
					continue
				}
				distance := pointSegmentDistance(via.At, a, z)
				if distance < base.d.Width/2+via.Diameter/2+base.board.Rules.Clearance-1e-7 {
					return base.rejectHit(segmentClearHit{kind: "reservation-via", object: via.ID, net: via.Net, demandID: candidate.DemandID}, a, z, observe)
				}
				if base.board.Rules.HoleClearance > 0 && via.Drill > 0 && distance < base.d.Width/2+via.Drill/2+base.board.Rules.HoleClearance-1e-7 {
					return base.rejectHit(segmentClearHit{kind: "reservation-hole", object: via.ID, net: via.Net, demandID: candidate.DemandID}, a, z, observe)
				}
			}
		}
		return true
	}
}

func segmentClearObserved(board pcbmodel.Board, d Demand, layer int, selected []pcbrouting.JointCandidate, observe func(Conflict)) pcbrouting.SegmentClear {
	base := buildSegmentClearBase(board, d, layer)
	if observe != nil {
		return base.clearLinearObserved(selected, observe)
	}
	return base.clearFast(buildSegmentClearReservation(base, selected))
}

type viaPadObstacle struct {
	geom              compiledPadGeometry
	center            pcbmodel.Point
	netOther          bool
	holeToHoleLimitSq float64
	minX, minY        float64
	maxX, maxY        float64
}

type viaTrackObstacle struct {
	a, b          pcbmodel.Point
	copperLimitSq float64
	holeLimitSq   float64
	minX, minY    float64
	maxX, maxY    float64
}

type viaObstacle struct {
	at                pcbmodel.Point
	copperLimitSq     float64
	holeLimitSq       float64
	holeToHoleLimitSq float64
}

type viaRegionObstacle struct {
	region     pcbmodel.Region
	margin     float64
	holeMargin float64
	checkHole  bool
	minX, minY float64
	maxX, maxY float64
}

type viaClearChecker struct {
	outline        compiledOutline
	outlineLimit   float64
	copperPadLimit float64
	holePadLimit   float64
	holeClearance  bool
	pads           []viaPadObstacle
	tracks         []viaTrackObstacle
	vias           []viaObstacle
	regions        []viaRegionObstacle
}

func newViaClearChecker(board pcbmodel.Board, d Demand) *viaClearChecker {
	rules := board.Rules
	viaRadius := rules.ViaDiameter / 2
	drillRadius := rules.ViaDrill / 2
	copperRadius := viaRadius + rules.Clearance
	holeRadius := drillRadius
	holeClearance := rules.HoleClearance > 0
	if holeClearance {
		holeRadius += rules.HoleClearance
	}
	edgeRadius := math.Max(viaRadius+rules.Clearance, viaRadius+rules.CopperToEdge)
	c := &viaClearChecker{
		outline:        compileOutline(board.Outline),
		outlineLimit:   viaRadius + rules.CopperToEdge - 1e-7,
		copperPadLimit: copperRadius - 1e-7,
		holePadLimit:   holeRadius - 1e-7,
		holeClearance:  holeClearance,
	}
	for _, comp := range board.Components {
		for _, pad := range comp.Pads {
			other := pad.Net != d.Net
			hasHoleToHole := rules.HoleToHole > 0 && pad.Drill > 0
			if !other && !hasHoleToHole {
				continue
			}
			ob := viaPadObstacle{center: pad.Center, netOther: other}
			var extX, extY float64
			if other {
				ob.geom = compilePadGeometry(pad)
				if ob.geom.shape == padShapeCircle {
					extX, extY = ob.geom.halfW, ob.geom.halfW
				} else {
					absCos, absSin := math.Abs(ob.geom.cos), math.Abs(ob.geom.sin)
					extX = absCos*ob.geom.halfW + absSin*ob.geom.halfH
					extY = absSin*ob.geom.halfW + absCos*ob.geom.halfH
				}
				padLimit := c.copperPadLimit
				if c.holeClearance && c.holePadLimit > padLimit {
					padLimit = c.holePadLimit
				}
				if padLimit > 0 {
					extX += padLimit
					extY += padLimit
				}
			}
			if hasHoleToHole {
				limit := drillRadius + pad.Drill/2 + rules.HoleToHole - 1e-7
				if limit > 0 {
					ob.holeToHoleLimitSq = limit * limit
					if limit > extX {
						extX = limit
					}
					if limit > extY {
						extY = limit
					}
				}
			}
			extX += 1e-6
			extY += 1e-6
			ob.minX, ob.maxX = pad.Center[0]-extX, pad.Center[0]+extX
			ob.minY, ob.maxY = pad.Center[1]-extY, pad.Center[1]+extY
			c.pads = append(c.pads, ob)
		}
	}
	for _, track := range board.Tracks {
		if track.Net == d.Net || len(track.Points) < 2 {
			continue
		}
		copperLimit := viaRadius + track.Width/2 + rules.Clearance - 1e-7
		holeLimit := drillRadius + track.Width/2 + rules.HoleClearance - 1e-7
		if holeClearance == false || holeLimit <= 0 {
			holeLimit = 0
		}
		if copperLimit <= 0 {
			copperLimit = 0
		}
		if copperLimit <= 0 && holeLimit <= 0 {
			continue
		}
		maxLimit := copperLimit
		if holeLimit > maxLimit {
			maxLimit = holeLimit
		}
		expand := maxLimit + 1e-6
		for i := 1; i < len(track.Points); i++ {
			a, b := track.Points[i-1], track.Points[i]
			ob := viaTrackObstacle{
				a: a, b: b,
				minX: math.Min(a[0], b[0]) - expand, maxX: math.Max(a[0], b[0]) + expand,
				minY: math.Min(a[1], b[1]) - expand, maxY: math.Max(a[1], b[1]) + expand,
			}
			if copperLimit > 0 {
				ob.copperLimitSq = copperLimit * copperLimit
			}
			if holeLimit > 0 {
				ob.holeLimitSq = holeLimit * holeLimit
			}
			c.tracks = append(c.tracks, ob)
		}
	}
	for _, via := range board.Vias {
		other := via.Net != d.Net
		ob := viaObstacle{at: via.At}
		if other {
			limit := viaRadius + via.Diameter/2 + rules.Clearance - 1e-7
			if limit > 0 {
				ob.copperLimitSq = limit * limit
			}
			if holeClearance {
				limit = drillRadius + via.Drill/2 + rules.HoleClearance - 1e-7
				if limit > 0 {
					ob.holeLimitSq = limit * limit
				}
			}
		}
		if rules.HoleToHole > 0 && via.Drill > 0 {
			limit := drillRadius + via.Drill/2 + rules.HoleToHole - 1e-7
			if limit > 0 {
				ob.holeToHoleLimitSq = limit * limit
			}
		}
		if ob.copperLimitSq > 0 || ob.holeLimitSq > 0 || ob.holeToHoleLimitSq > 0 {
			c.vias = append(c.vias, ob)
		}
	}
	for _, region := range board.Regions {
		if isPlaneRegion(region) {
			continue
		}
		blocked := region.Kind == "rule" && (containsString(region.Rules, "no-wires") || containsString(region.Rules, "no-vias")) || region.Kind == "copper" && region.Net != d.Net
		if !blocked {
			continue
		}
		margin := copperRadius
		if containsString(region.Rules, "copper-edge") {
			margin = edgeRadius
		}
		checkHole := region.Kind == "copper" && region.Net != d.Net && holeClearance
		minX, minY, maxX, maxY, boxed := contourBox(region)
		maxMargin := margin
		if checkHole && holeRadius > maxMargin {
			maxMargin = holeRadius
		}
		if !boxed {
			minX, minY, maxX, maxY = math.Inf(-1), math.Inf(-1), math.Inf(1), math.Inf(1)
		}
		c.regions = append(c.regions, viaRegionObstacle{
			region: region, margin: margin, holeMargin: holeRadius, checkHole: checkHole,
			minX: minX - maxMargin - 1e-6, maxX: maxX + maxMargin + 1e-6,
			minY: minY - maxMargin - 1e-6, maxY: maxY + maxMargin + 1e-6,
		})
	}
	return c
}

func (c *viaClearChecker) clear(at pcbmodel.Point) bool {
	if !c.outline.containsPoint(at) || c.outline.distanceToBoundary(at) < c.outlineLimit {
		return false
	}
	for i := range c.pads {
		ob := &c.pads[i]
		if at[0] < ob.minX || at[0] > ob.maxX || at[1] < ob.minY || at[1] > ob.maxY {
			continue
		}
		if ob.netOther {
			if ob.geom.pointBelow(at, c.copperPadLimit) {
				return false
			}
			if c.holeClearance && ob.geom.pointBelow(at, c.holePadLimit) {
				return false
			}
		}
		if ob.holeToHoleLimitSq > 0 {
			dx := at[0] - ob.center[0]
			dy := at[1] - ob.center[1]
			if dx*dx+dy*dy < ob.holeToHoleLimitSq {
				return false
			}
		}
	}
	for i := range c.tracks {
		ob := &c.tracks[i]
		if at[0] < ob.minX || at[0] > ob.maxX || at[1] < ob.minY || at[1] > ob.maxY {
			continue
		}
		d2 := pointSegmentDistanceSquared(at, ob.a, ob.b)
		if (ob.copperLimitSq > 0 && d2 < ob.copperLimitSq) || (ob.holeLimitSq > 0 && d2 < ob.holeLimitSq) {
			return false
		}
	}
	for i := range c.vias {
		ob := &c.vias[i]
		dx := at[0] - ob.at[0]
		dy := at[1] - ob.at[1]
		d2 := dx*dx + dy*dy
		if (ob.copperLimitSq > 0 && d2 < ob.copperLimitSq) ||
			(ob.holeLimitSq > 0 && d2 < ob.holeLimitSq) ||
			(ob.holeToHoleLimitSq > 0 && d2 < ob.holeToHoleLimitSq) {
			return false
		}
	}
	for i := range c.regions {
		ob := &c.regions[i]
		if at[0] < ob.minX || at[0] > ob.maxX || at[1] < ob.minY || at[1] > ob.maxY {
			continue
		}
		if polylineHitsRegion(at, at, ob.region, ob.margin) {
			return false
		}
		if ob.checkHole && polylineHitsRegion(at, at, ob.region, ob.holeMargin) {
			return false
		}
	}
	return true
}

func viaClear(board pcbmodel.Board, d Demand, at pcbmodel.Point, selected []pcbrouting.JointCandidate, own []pcbmodel.Point) bool {
	viaRadius := board.Rules.ViaDiameter / 2
	drillRadius := board.Rules.ViaDrill / 2
	copperRadius := viaRadius + board.Rules.Clearance
	holeRadius := drillRadius
	if board.Rules.HoleClearance > 0 {
		// KiCad measures hole clearance from the drill edge to different-net
		// copper, which is a separate constraint from copper-to-copper
		// clearance once the annulus is small.
		holeRadius += board.Rules.HoleClearance
	}
	edgeRadius := math.Max(viaRadius+board.Rules.Clearance, viaRadius+board.Rules.CopperToEdge)
	if !board.Outline.Contains(at) || distanceToOutline(board.Outline, at) < viaRadius+board.Rules.CopperToEdge-1e-7 {
		return false
	}
	for _, c := range board.Components {
		for _, pad := range c.Pads {
			if pad.Net != d.Net {
				if padPointDistance(pad, at) < copperRadius-1e-7 {
					return false
				}
				if board.Rules.HoleClearance > 0 && padPointDistance(pad, at) < holeRadius-1e-7 {
					return false
				}
			}
			if board.Rules.HoleToHole > 0 && pad.Drill > 0 && pointDistance(at, pad.Center) < drillRadius+pad.Drill/2+board.Rules.HoleToHole-1e-7 {
				return false
			}
		}
	}
	for _, track := range board.Tracks {
		if track.Net == d.Net {
			continue
		}
		for i := 1; i < len(track.Points); i++ {
			distance := pointSegmentDistance(at, track.Points[i-1], track.Points[i])
			if distance < viaRadius+track.Width/2+board.Rules.Clearance-1e-7 {
				return false
			}
			if board.Rules.HoleClearance > 0 && distance < drillRadius+track.Width/2+board.Rules.HoleClearance-1e-7 {
				return false
			}
		}
	}
	for _, via := range board.Vias {
		distance := pointDistance(at, via.At)
		if via.Net != d.Net && distance < viaRadius+via.Diameter/2+board.Rules.Clearance-1e-7 {
			return false
		}
		if via.Net != d.Net && board.Rules.HoleClearance > 0 && distance < drillRadius+via.Drill/2+board.Rules.HoleClearance-1e-7 {
			return false
		}
		if board.Rules.HoleToHole > 0 && via.Drill > 0 && distance < drillRadius+via.Drill/2+board.Rules.HoleToHole-1e-7 {
			return false
		}
	}
	for _, region := range board.Regions {
		if isPlaneRegion(region) {
			continue
		}
		blocked := region.Kind == "rule" && (containsString(region.Rules, "no-wires") || containsString(region.Rules, "no-vias")) || region.Kind == "copper" && region.Net != d.Net
		if !blocked {
			continue
		}
		margin := copperRadius
		if containsString(region.Rules, "copper-edge") {
			margin = edgeRadius
		}
		if polylineHitsRegion(at, at, region, margin) {
			return false
		}
		if region.Kind == "copper" && region.Net != d.Net && board.Rules.HoleClearance > 0 && polylineHitsRegion(at, at, region, holeRadius) {
			return false
		}
	}
	for _, candidate := range selected {
		for _, via := range candidate.Vias {
			distance := pointDistance(at, via.At)
			if via.Net != d.Net && distance < viaRadius+via.Diameter/2+board.Rules.Clearance-1e-7 {
				return false
			}
			if via.Net != d.Net && board.Rules.HoleClearance > 0 && distance < drillRadius+via.Drill/2+board.Rules.HoleClearance-1e-7 {
				return false
			}
			if board.Rules.HoleToHole > 0 && distance < drillRadius+via.Drill/2+board.Rules.HoleToHole-1e-7 {
				return false
			}
		}
		for _, route := range candidate.Routes {
			if route.Net == d.Net {
				continue
			}
			for i := 1; i < len(route.Points); i++ {
				distance := pointSegmentDistance(at, route.Points[i-1], route.Points[i])
				if distance < viaRadius+route.Width/2+board.Rules.Clearance-1e-7 {
					return false
				}
				if board.Rules.HoleClearance > 0 && distance < drillRadius+route.Width/2+board.Rules.HoleClearance-1e-7 {
					return false
				}
			}
		}
	}
	for _, p := range own {
		distance := pointDistance(at, p)
		if distance < board.Rules.ViaDiameter+board.Rules.Clearance-1e-7 {
			return false
		}
		if board.Rules.HoleToHole > 0 && distance < 2*drillRadius+board.Rules.HoleToHole-1e-7 {
			return false
		}
	}
	return true
}

func jointMetrics(c pcbrouting.JointCandidate) (float64, int) {
	var length float64
	var bends int
	for _, r := range c.Routes {
		l, b := pcbrouting.Metrics(r.Points)
		length += l
		bends += b
	}
	return length, bends
}

func padOnLayer(p pcbmodel.Pad, layer int) bool {
	return p.Layer == pcbmodel.LayerMulti || p.Layer == layer
}

func padLayers(p pcbmodel.Pad, first, second int) []int {
	return padLayersIn(p, []int{first, second})
}

// padLayersIn lists the allowed layers a pad can start a route from. A plated
// through-hole pad exists on every declared copper layer.
func padLayersIn(p pcbmodel.Pad, allowed []int) []int {
	if p.Layer == pcbmodel.LayerMulti {
		return allowed
	}
	for _, layer := range allowed {
		if p.Layer == layer {
			return []int{p.Layer}
		}
	}
	return nil
}

func hasVia(vias []pcbrouting.RouteVia, at pcbmodel.Point, from, to int) bool {
	for _, via := range vias {
		if via.At == at && (via.From == from && via.To == to || via.From == to && via.To == from) {
			return true
		}
	}
	return false
}

func appendSelected(in []pcbrouting.JointCandidate, value pcbrouting.JointCandidate) []pcbrouting.JointCandidate {
	out := make([]pcbrouting.JointCandidate, len(in)+1)
	copy(out, in)
	out[len(in)] = value
	return out
}

func withoutDemand(in []pcbrouting.JointCandidate, id string) []pcbrouting.JointCandidate {
	match := -1
	for i := range in {
		if in[i].DemandID == id {
			match = i
			break
		}
	}
	if match < 0 {
		return in
	}
	out := make([]pcbrouting.JointCandidate, 0, len(in)-1)
	out = append(out, in[:match]...)
	for i := match + 1; i < len(in); i++ {
		if in[i].DemandID != id {
			out = append(out, in[i])
		}
	}
	return out
}

func containsString(values []string, value string) bool {
	for _, v := range values {
		if v == value {
			return true
		}
	}
	return false
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// Geometry helpers intentionally operate on exact measured centers/extents.
type padShapeKind uint8

const (
	padShapeRect padShapeKind = iota
	padShapeCircle
	padShapeOval
	padShapeRoundRect
)

type compiledPadGeometry struct {
	shape       padShapeKind
	center      pcbmodel.Point
	cos, sin    float64
	halfW       float64
	halfH       float64
	roundRadius float64
	rectX0      float64
	rectY0      float64
	rectX1      float64
	rectY1      float64
}

func compilePadGeometry(p pcbmodel.Pad) compiledPadGeometry {
	g := compiledPadGeometry{
		shape: padShapeRect, center: p.Center,
		cos: 1, sin: 0, halfW: p.Width / 2, halfH: p.Height / 2,
	}
	if p.Rotation != 0 {
		angle := -p.Rotation * math.Pi / 180
		g.cos, g.sin = math.Cos(angle), math.Sin(angle)
	}
	g.rectX0, g.rectY0, g.rectX1, g.rectY1 = -g.halfW, -g.halfH, g.halfW, g.halfH
	switch strings.ToLower(p.Shape) {
	case "circle":
		g.shape = padShapeCircle
	case "oval":
		g.shape = padShapeOval
	case "roundrect":
		g.shape = padShapeRoundRect
		g.roundRadius = math.Max(0, math.Min(p.CornerRadius, math.Min(p.Width, p.Height)/2))
		g.rectX0, g.rectY0 = -g.halfW+g.roundRadius, -g.halfH+g.roundRadius
		g.rectX1, g.rectY1 = g.halfW-g.roundRadius, g.halfH-g.roundRadius
	}
	return g
}

func (g *compiledPadGeometry) local(p pcbmodel.Point) pcbmodel.Point {
	x, y := p[0]-g.center[0], p[1]-g.center[1]
	if g.cos == 1 && g.sin == 0 {
		return pcbmodel.Point{x, y}
	}
	return pcbmodel.Point{x*g.cos - y*g.sin, x*g.sin + y*g.cos}
}

func (g *compiledPadGeometry) segmentDistance(a, z pcbmodel.Point) float64 {
	la, lz := g.local(a), g.local(z)
	switch g.shape {
	case padShapeCircle:
		return math.Max(0, pointSegmentDistance(pcbmodel.Point{}, la, lz)-g.halfW)
	case padShapeOval:
		if g.halfW >= g.halfH {
			half := g.halfW - g.halfH
			return math.Max(0, segmentDistance(la, lz, pcbmodel.Point{-half, 0}, pcbmodel.Point{half, 0})-g.halfH)
		}
		half := g.halfH - g.halfW
		return math.Max(0, segmentDistance(la, lz, pcbmodel.Point{0, -half}, pcbmodel.Point{0, half})-g.halfW)
	case padShapeRoundRect:
		return math.Max(0, segmentRectDistance(la, lz, g.rectX0, g.rectY0, g.rectX1, g.rectY1)-g.roundRadius)
	default:
		return segmentRectDistance(la, lz, g.rectX0, g.rectY0, g.rectX1, g.rectY1)
	}
}

func (g *compiledPadGeometry) segmentBelow(a, z pcbmodel.Point, limit float64) bool {
	if limit <= 0 {
		return false
	}
	if g.cos == 1 && g.sin == 0 {
		cx, cy := g.center[0], g.center[1]
		switch g.shape {
		case padShapeCircle:
			return pointSegmentDistanceBelow(g.center, a, z, limit+g.halfW)
		case padShapeOval:
			if g.halfW >= g.halfH {
				half := g.halfW - g.halfH
				return segmentDistanceBelow(a, z, pcbmodel.Point{cx - half, cy}, pcbmodel.Point{cx + half, cy}, limit+g.halfH)
			}
			half := g.halfH - g.halfW
			return segmentDistanceBelow(a, z, pcbmodel.Point{cx, cy - half}, pcbmodel.Point{cx, cy + half}, limit+g.halfW)
		case padShapeRoundRect:
			return segmentRectDistanceBelow(a, z, cx+g.rectX0, cy+g.rectY0, cx+g.rectX1, cy+g.rectY1, limit+g.roundRadius)
		default:
			return segmentRectDistanceBelow(a, z, cx+g.rectX0, cy+g.rectY0, cx+g.rectX1, cy+g.rectY1, limit)
		}
	}
	la, lz := g.local(a), g.local(z)
	switch g.shape {
	case padShapeCircle:
		return pointSegmentDistanceBelow(pcbmodel.Point{}, la, lz, limit+g.halfW)
	case padShapeOval:
		if g.halfW >= g.halfH {
			half := g.halfW - g.halfH
			return segmentDistanceBelow(la, lz, pcbmodel.Point{-half, 0}, pcbmodel.Point{half, 0}, limit+g.halfH)
		}
		half := g.halfH - g.halfW
		return segmentDistanceBelow(la, lz, pcbmodel.Point{0, -half}, pcbmodel.Point{0, half}, limit+g.halfW)
	case padShapeRoundRect:
		return segmentRectDistanceBelow(la, lz, g.rectX0, g.rectY0, g.rectX1, g.rectY1, limit+g.roundRadius)
	default:
		return segmentRectDistanceBelow(la, lz, g.rectX0, g.rectY0, g.rectX1, g.rectY1, limit)
	}
}

func pointRectDistanceSquared(p pcbmodel.Point, x0, y0, x1, y1 float64) float64 {
	dx, dy := 0.0, 0.0
	if p[0] < x0 {
		dx = x0 - p[0]
	} else if p[0] > x1 {
		dx = p[0] - x1
	}
	if p[1] < y0 {
		dy = y0 - p[1]
	} else if p[1] > y1 {
		dy = p[1] - y1
	}
	return dx*dx + dy*dy
}

func pointRectBelow(p pcbmodel.Point, x0, y0, x1, y1, limit float64) bool {
	if limit <= 0 {
		return false
	}
	return pointRectDistanceSquared(p, x0, y0, x1, y1) < limit*limit
}

func (g *compiledPadGeometry) pointDistance(p pcbmodel.Point) float64 {
	lp := g.local(p)
	switch g.shape {
	case padShapeCircle:
		d := math.Sqrt(lp[0]*lp[0] + lp[1]*lp[1])
		return math.Max(0, d-g.halfW)
	case padShapeOval:
		if g.halfW >= g.halfH {
			half := g.halfW - g.halfH
			return math.Max(0, pointSegmentDistance(lp, pcbmodel.Point{-half, 0}, pcbmodel.Point{half, 0})-g.halfH)
		}
		half := g.halfH - g.halfW
		return math.Max(0, pointSegmentDistance(lp, pcbmodel.Point{0, -half}, pcbmodel.Point{0, half})-g.halfW)
	case padShapeRoundRect:
		return math.Max(0, math.Sqrt(pointRectDistanceSquared(lp, g.rectX0, g.rectY0, g.rectX1, g.rectY1))-g.roundRadius)
	default:
		return math.Sqrt(pointRectDistanceSquared(lp, g.rectX0, g.rectY0, g.rectX1, g.rectY1))
	}
}

func (g *compiledPadGeometry) pointBelow(p pcbmodel.Point, limit float64) bool {
	if limit <= 0 {
		return false
	}
	var lp pcbmodel.Point
	if g.cos == 1 && g.sin == 0 {
		lp = pcbmodel.Point{p[0] - g.center[0], p[1] - g.center[1]}
	} else {
		x, y := p[0]-g.center[0], p[1]-g.center[1]
		lp = pcbmodel.Point{x*g.cos - y*g.sin, x*g.sin + y*g.cos}
	}
	switch g.shape {
	case padShapeCircle:
		return lp[0]*lp[0]+lp[1]*lp[1] < (limit+g.halfW)*(limit+g.halfW)
	case padShapeOval:
		if g.halfW >= g.halfH {
			half := g.halfW - g.halfH
			return pointSegmentDistanceBelow(lp, pcbmodel.Point{-half, 0}, pcbmodel.Point{half, 0}, limit+g.halfH)
		}
		half := g.halfH - g.halfW
		return pointSegmentDistanceBelow(lp, pcbmodel.Point{0, -half}, pcbmodel.Point{0, half}, limit+g.halfW)
	case padShapeRoundRect:
		return pointRectBelow(lp, g.rectX0, g.rectY0, g.rectX1, g.rectY1, limit+g.roundRadius)
	default:
		return pointRectBelow(lp, g.rectX0, g.rectY0, g.rectX1, g.rectY1, limit)
	}
}

func padSegmentDistance(p pcbmodel.Pad, a, z pcbmodel.Point) float64 {
	g := compilePadGeometry(p)
	return g.segmentDistance(a, z)
}

func padPointDistance(p pcbmodel.Pad, at pcbmodel.Point) float64 {
	g := compilePadGeometry(p)
	return g.pointDistance(at)
}

func segmentRectDistance(a, b pcbmodel.Point, x0, y0, x1, y1 float64) float64 {
	if pointInRect(a, x0, y0, x1, y1) || pointInRect(b, x0, y0, x1, y1) {
		return 0
	}
	edges := [4][2]pcbmodel.Point{
		{{x0, y0}, {x1, y0}}, {{x1, y0}, {x1, y1}},
		{{x1, y1}, {x0, y1}}, {{x0, y1}, {x0, y0}},
	}
	best := math.Inf(1)
	for _, e := range edges {
		best = math.Min(best, segmentDistance(a, b, e[0], e[1]))
	}
	return best
}

func clipRectSlab(origin, delta, minV, maxV float64, tMin, tMax *float64) bool {
	if delta == 0 {
		return origin >= minV && origin <= maxV
	}
	t1 := (minV - origin) / delta
	t2 := (maxV - origin) / delta
	if t1 > t2 {
		t1, t2 = t2, t1
	}
	if t1 > *tMin {
		*tMin = t1
	}
	if t2 < *tMax {
		*tMax = t2
	}
	return *tMin <= *tMax
}

func segmentIntersectsRect(a, b pcbmodel.Point, x0, y0, x1, y1 float64) bool {
	tMin, tMax := 0.0, 1.0
	if !clipRectSlab(a[0], b[0]-a[0], x0, x1, &tMin, &tMax) {
		return false
	}
	return clipRectSlab(a[1], b[1]-a[1], y0, y1, &tMin, &tMax)
}

func segmentRectDistanceBelow(a, b pcbmodel.Point, x0, y0, x1, y1, limit float64) bool {
	if limit <= 0 {
		return false
	}
	if pointInRect(a, x0, y0, x1, y1) || pointInRect(b, x0, y0, x1, y1) {
		return true
	}
	limSq := limit * limit
	aminX, amaxX := a[0], b[0]
	if aminX > amaxX {
		aminX, amaxX = amaxX, aminX
	}
	aminY, amaxY := a[1], b[1]
	if aminY > amaxY {
		aminY, amaxY = amaxY, aminY
	}
	if amaxX < x0-limit || aminX > x1+limit || amaxY < y0-limit || aminY > y1+limit {
		return false
	}
	if segmentIntersectsRect(a, b, x0, y0, x1, y1) {
		return true
	}
	if pointRectDistanceSquared(a, x0, y0, x1, y1) < limSq || pointRectDistanceSquared(b, x0, y0, x1, y1) < limSq {
		return true
	}
	corners := [4]pcbmodel.Point{{x0, y0}, {x1, y0}, {x1, y1}, {x0, y1}}
	for _, c := range corners {
		if c[0] < aminX-limit || c[0] > amaxX+limit || c[1] < aminY-limit || c[1] > amaxY+limit {
			continue
		}
		if pointSegmentDistanceSquared(c, a, b) < limSq {
			return true
		}
	}
	return false
}

func pointInRect(p pcbmodel.Point, x0, y0, x1, y1 float64) bool {
	return p[0] >= x0 && p[0] <= x1 && p[1] >= y0 && p[1] <= y1
}

func pointSegmentDistanceSquared(p, a, b pcbmodel.Point) float64 {
	dx, dy := b[0]-a[0], b[1]-a[1]
	if dx == 0 {
		if dy == 0 {
			px, py := p[0]-a[0], p[1]-a[1]
			return px*px + py*py
		}
		if (dy > 0 && p[1] <= a[1]) || (dy < 0 && p[1] >= a[1]) {
			px, py := p[0]-a[0], p[1]-a[1]
			return px*px + py*py
		}
		if (dy > 0 && p[1] >= b[1]) || (dy < 0 && p[1] <= b[1]) {
			px, py := p[0]-b[0], p[1]-b[1]
			return px*px + py*py
		}
		px := p[0] - a[0]
		return px * px
	}
	if dy == 0 {
		if (dx > 0 && p[0] <= a[0]) || (dx < 0 && p[0] >= a[0]) {
			px, py := p[0]-a[0], p[1]-a[1]
			return px*px + py*py
		}
		if (dx > 0 && p[0] >= b[0]) || (dx < 0 && p[0] <= b[0]) {
			px, py := p[0]-b[0], p[1]-b[1]
			return px*px + py*py
		}
		py := p[1] - a[1]
		return py * py
	}
	if adx, ady := math.Abs(dx), math.Abs(dy); adx == ady {
		sx, sy := 1.0, 1.0
		if dx < 0 {
			sx = -1
		}
		if dy < 0 {
			sy = -1
		}
		rx, ry := p[0]-a[0], p[1]-a[1]
		dot := rx*sx + ry*sy
		if dot <= 0 {
			return rx*rx + ry*ry
		}
		if dot >= 2*adx {
			ex, ey := p[0]-b[0], p[1]-b[1]
			return ex*ex + ey*ey
		}
		perp := rx*sx - ry*sy
		return perp * perp * 0.5
	}
	t := ((p[0]-a[0])*dx + (p[1]-a[1])*dy) / (dx*dx + dy*dy)
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	px := p[0] - (a[0] + t*dx)
	py := p[1] - (a[1] + t*dy)
	return px*px + py*py
}

func pointSegmentDistanceBelow(p, a, b pcbmodel.Point, limit float64) bool {
	if limit <= 0 {
		return false
	}
	return pointSegmentDistanceSquared(p, a, b) < limit*limit
}

func pointSegmentDistance(p, a, b pcbmodel.Point) float64 {
	dx, dy := b[0]-a[0], b[1]-a[1]
	if dx == 0 && dy == 0 {
		return pointDistance(p, a)
	}
	t := ((p[0]-a[0])*dx + (p[1]-a[1])*dy) / (dx*dx + dy*dy)
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	px := p[0] - (a[0] + t*dx)
	py := p[1] - (a[1] + t*dy)
	return math.Sqrt(px*px + py*py)
}

func segmentDistanceBelow(a, b, c, d pcbmodel.Point, limit float64) bool {
	if limit <= 0 {
		return false
	}
	limSq := limit * limit
	aminX, amaxX := a[0], b[0]
	if aminX > amaxX {
		aminX, amaxX = amaxX, aminX
	}
	cminX, cmaxX := c[0], d[0]
	if cminX > cmaxX {
		cminX, cmaxX = cmaxX, cminX
	}
	aminY, amaxY := a[1], b[1]
	if aminY > amaxY {
		aminY, amaxY = amaxY, aminY
	}
	cminY, cmaxY := c[1], d[1]
	if cminY > cmaxY {
		cminY, cmaxY = cmaxY, cminY
	}
	dx, dy := 0.0, 0.0
	if amaxX < cminX {
		dx = cminX - amaxX
	} else if cmaxX < aminX {
		dx = aminX - cmaxX
	}
	if amaxY < cminY {
		dy = cminY - amaxY
	} else if cmaxY < aminY {
		dy = aminY - cmaxY
	}
	if dx*dx+dy*dy > limSq+1e-12 {
		return false
	}
	if segmentsIntersect(a, b, c, d) {
		return true
	}
	slack := limit + 1e-7
	if a[0] >= cminX-slack && a[0] <= cmaxX+slack && a[1] >= cminY-slack && a[1] <= cmaxY+slack &&
		pointSegmentDistanceSquared(a, c, d) < limSq {
		return true
	}
	if b[0] >= cminX-slack && b[0] <= cmaxX+slack && b[1] >= cminY-slack && b[1] <= cmaxY+slack &&
		pointSegmentDistanceSquared(b, c, d) < limSq {
		return true
	}
	if c[0] >= aminX-slack && c[0] <= amaxX+slack && c[1] >= aminY-slack && c[1] <= amaxY+slack &&
		pointSegmentDistanceSquared(c, a, b) < limSq {
		return true
	}
	if d[0] >= aminX-slack && d[0] <= amaxX+slack && d[1] >= aminY-slack && d[1] <= amaxY+slack &&
		pointSegmentDistanceSquared(d, a, b) < limSq {
		return true
	}
	return false
}

func segmentDistance(a, b, c, d pcbmodel.Point) float64 {
	if segmentsIntersect(a, b, c, d) {
		return 0
	}
	return math.Min(math.Min(pointSegmentDistance(a, c, d), pointSegmentDistance(b, c, d)), math.Min(pointSegmentDistance(c, a, b), pointSegmentDistance(d, a, b)))
}

func segmentsIntersect(a, b, c, d pcbmodel.Point) bool {
	orient := func(p, q, r pcbmodel.Point) float64 { return (q[0]-p[0])*(r[1]-p[1]) - (q[1]-p[1])*(r[0]-p[0]) }
	o1, o2, o3, o4 := orient(a, b, c), orient(a, b, d), orient(c, d, a), orient(c, d, b)
	if o1*o2 > 1e-12 || o3*o4 > 1e-12 {
		return false
	}
	aminX, amaxX := a[0], b[0]
	if aminX > amaxX {
		aminX, amaxX = amaxX, aminX
	}
	cminX, cmaxX := c[0], d[0]
	if cminX > cmaxX {
		cminX, cmaxX = cmaxX, cminX
	}
	loX, hiX := aminX, amaxX
	if cminX > loX {
		loX = cminX
	}
	if cmaxX < hiX {
		hiX = cmaxX
	}
	if loX > hiX+1e-7 {
		return false
	}
	aminY, amaxY := a[1], b[1]
	if aminY > amaxY {
		aminY, amaxY = amaxY, aminY
	}
	cminY, cmaxY := c[1], d[1]
	if cminY > cmaxY {
		cminY, cmaxY = cmaxY, cminY
	}
	loY, hiY := aminY, amaxY
	if cminY > loY {
		loY = cminY
	}
	if cmaxY < hiY {
		hiY = cmaxY
	}
	return loY <= hiY+1e-7
}

func segmentInsideOutline(o pcbmodel.Outline, a, b pcbmodel.Point, margin float64) bool {
	if !o.Contains(a) || !o.Contains(b) {
		return false
	}
	for i, p := range o.Points {
		q := o.Points[(i+1)%len(o.Points)]
		if segmentDistance(a, b, p, q) < margin-1e-7 {
			return false
		}
	}
	// Concave polygons can reject a segment whose endpoints are both inside.
	for i := 1; i < 16; i++ {
		t := float64(i) / 16
		if !o.Contains(pcbmodel.Point{a[0] + (b[0]-a[0])*t, a[1] + (b[1]-a[1])*t}) {
			return false
		}
	}
	return true
}

func distanceToOutline(o pcbmodel.Outline, p pcbmodel.Point) float64 {
	best := math.Inf(1)
	for i, a := range o.Points {
		best = math.Min(best, pointSegmentDistance(p, a, o.Points[(i+1)%len(o.Points)]))
	}
	return best
}

func polylineHitsRegion(a, b pcbmodel.Point, region pcbmodel.Region, margin float64) bool {
	contours := region.Contours
	if len(contours) == 0 && len(region.Points) > 0 {
		contours = [][]pcbmodel.Point{region.Points}
	}
	if len(contours) == 0 {
		return true
	}
	if pointInCompound(a, contours) || pointInCompound(b, contours) || pointInCompound(pcbmodel.Point{(a[0] + b[0]) / 2, (a[1] + b[1]) / 2}, contours) {
		return true
	}
	// The segment's expanded bounding box rejects most edges without any
	// distance math. This is a conservative skip: an edge outside the box
	// cannot be closer than margin.
	minX := math.Min(a[0], b[0]) - margin
	maxX := math.Max(a[0], b[0]) + margin
	minY := math.Min(a[1], b[1]) - margin
	maxY := math.Max(a[1], b[1]) + margin
	for _, poly := range contours {
		for i, p := range poly {
			q := poly[(i+1)%len(poly)]
			if math.Max(p[0], q[0]) < minX || math.Min(p[0], q[0]) > maxX ||
				math.Max(p[1], q[1]) < minY || math.Min(p[1], q[1]) > maxY {
				continue
			}
			if segmentDistanceBelow(a, b, p, q, margin-1e-7) {
				return true
			}
		}
	}
	return false
}

// bboxNearSegment reports whether the segment expanded by margin can reach the
// given box. A false result is a conservative skip: the box is farther than
// margin from every point of the segment.
func bboxNearSegment(a, b pcbmodel.Point, minX, minY, maxX, maxY, margin float64) bool {
	loX, hiX := a[0], b[0]
	if loX > hiX {
		loX, hiX = hiX, loX
	}
	if hiX+margin < minX || loX-margin > maxX {
		return false
	}
	loY, hiY := a[1], b[1]
	if loY > hiY {
		loY, hiY = hiY, loY
	}
	return hiY+margin >= minY && loY-margin <= maxY
}

// contourBox returns the bounding box of a region's contours.
func contourBox(region pcbmodel.Region) (minX, minY, maxX, maxY float64, ok bool) {
	contours := region.Contours
	if len(contours) == 0 && len(region.Points) > 0 {
		contours = [][]pcbmodel.Point{region.Points}
	}
	for _, poly := range contours {
		for _, p := range poly {
			if !ok {
				minX, minY, maxX, maxY, ok = p[0], p[1], p[0], p[1], true
				continue
			}
			minX = math.Min(minX, p[0])
			minY = math.Min(minY, p[1])
			maxX = math.Max(maxX, p[0])
			maxY = math.Max(maxY, p[1])
		}
	}
	return minX, minY, maxX, maxY, ok
}

func pointInCompound(p pcbmodel.Point, contours [][]pcbmodel.Point) bool {
	winding := 0
	for _, poly := range contours {
		for i, a := range poly {
			b := poly[(i+1)%len(poly)]
			if pointSegmentDistance(p, a, b) <= 1e-7 {
				return true
			}
			cross := (b[0]-a[0])*(p[1]-a[1]) - (p[0]-a[0])*(b[1]-a[1])
			if a[1] <= p[1] && b[1] > p[1] && cross > 0 {
				winding++
			} else if a[1] > p[1] && b[1] <= p[1] && cross < 0 {
				winding--
			}
		}
	}
	return winding != 0
}
