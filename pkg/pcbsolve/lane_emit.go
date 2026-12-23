package pcbsolve

import (
	"context"
	"fmt"
	"math"
	"sort"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbmodel"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting"
)

// LaneEmitOptions controls conversion of lane cell paths into 45-degree routes.
// Pitch defaults to the routing step times two; Chamfer lists the corner cuts
// to retry, defaulting to pitch/2, pitch/4, pitch/8 and zero.
type LaneEmitOptions struct {
	Pitch   float64
	Chamfer []float64
	Orders  [][]int
}

// LaneEmitResult reports the accepted candidates and per-demand failures.
// FailureDetails carries structured causes for failed demand indices; Failed
// keeps a short human-readable summary for callers that only need a reason.
type LaneEmitResult struct {
	Routes               []pcbrouting.JointCandidate
	Failed               map[int]string
	FailureDetails       map[int]LaneDetailFailure
	BranchStates         int
	BranchesTruncated    bool
	RouteSolves          int
	SolveStates          int
	SolveBudgetExhausted bool
	StateBudgetExhausted bool
}

type laneSegment struct {
	layer  int
	points []pcbmodel.Point
}

// LaneEmit converts each lane path into per-layer 45-degree routes with vias at
// layer changes. The exact route checker validates every candidate against the
// already accepted nets; the first accepted port/chamfer combination wins. It
// tries the declared, reversed and rotated emission orders and returns the
// order that emits the most nets.
func LaneEmit(ctx context.Context, board pcbmodel.Board, req RoutingRequest, assignment LaneAssignment, opts LaneEmitOptions) LaneEmitResult {
	if len(assignment.Paths) != len(req.Demands) {
		result := LaneEmitResult{Failed: map[int]string{}}
		for i := range req.Demands {
			result.Failed[i] = "assignment and demand count differ"
		}
		return result
	}
	pitch := opts.Pitch
	if pitch <= 0 {
		pitch = req.Step * 2
	}
	chamfers := opts.Chamfer
	if len(chamfers) == 0 {
		chamfers = []float64{pitch / 2, pitch / 4, pitch / 8, 0}
	}
	demandMap := map[string]Demand{}
	for _, d := range req.Demands {
		demandMap[d.ID] = d
	}
	checker := routeChecker(board, req, demandMap)
	orders := opts.Orders
	if len(orders) == 0 {
		n := len(req.Demands)
		base := make([]int, n)
		for i := range base {
			base[i] = i
		}
		orders = append(orders, base)
		reverse := make([]int, n)
		for i := range reverse {
			reverse[i] = n - 1 - i
		}
		orders = append(orders, reverse)
		for shift := 1; shift < n; shift++ {
			rotated := make([]int, n)
			for i := range rotated {
				rotated[i] = (i + shift) % n
			}
			orders = append(orders, rotated)
		}
	}
	best := LaneEmitResult{Failed: map[int]string{}}
	bestCount := -1
	for _, order := range orders {
		result := LaneEmitResult{Failed: map[int]string{}}
		for _, i := range order {
			d := req.Demands[i]
			path := assignment.Paths[i]
			if len(path) == 0 {
				result.Failed[i] = "lane path is empty"
				continue
			}
			candidates := laneCandidates(board, d, path, pitch, chamfers, result.Routes)
			if len(candidates) == 0 {
				result.Failed[i] = "no legal escape connector or chamfer"
				continue
			}
			chosen, ok := firstValidCandidate(ctx, checker, d, candidates, result.Routes)
			if !ok {
				for k := 0; k < len(candidates) && k < 8; k++ {
					if repaired, repairedOK := laneRepair(ctx, board, d, req, candidates[k], result.Routes); repairedOK {
						chosen, ok = repaired, true
						break
					}
				}
			}
			if !ok {
				result.Failed[i] = "exact checker rejected every connector/chamfer"
				continue
			}
			result.Routes = append(result.Routes, chosen)
		}
		if len(result.Routes) > bestCount {
			best, bestCount = result, len(result.Routes)
		}
		if bestCount == len(req.Demands) {
			break
		}
	}
	return best
}

func laneCandidates(board pcbmodel.Board, d Demand, path []LaneCell, pitch float64, chamfers []float64, selected []pcbrouting.JointCandidate) []pcbrouting.JointCandidate {
	escapes := EscapePortsForDemand(board, d, pitch, 4)
	starts := laneStartConnectors(board, d, path, escapes.From, selected)
	goals := laneGoalConnectors(board, d, path, escapes.To, selected)
	if len(starts) == 0 || len(goals) == 0 {
		return nil
	}
	if len(starts) > 6 {
		starts = starts[:6]
	}
	if len(goals) > 6 {
		goals = goals[:6]
	}
	var out []pcbrouting.JointCandidate
	for _, start := range starts {
		for _, goal := range goals {
			segs, ok := laneSegments(path, start, goal)
			if !ok {
				continue
			}
			for _, chamfer := range chamfers {
				candidate, ok := laneCandidate(board, d, segs, chamfer)
				if ok {
					out = append(out, candidate)
				}
			}
		}
	}
	return out
}

func laneStartConnectors(board pcbmodel.Board, d Demand, path []LaneCell, ports []EscapePort, selected []pcbrouting.JointCandidate) [][]pcbmodel.Point {
	first := path[0]
	clear := segmentClearObserved(board, d, first.Layer, selected, nil)
	type ranked struct {
		points []pcbmodel.Point
		length float64
	}
	var list []ranked
	for _, port := range ports {
		if port.Layer != first.Layer || len(port.Run) < 2 {
			continue
		}
		runOK := true
		for i := 1; i < len(port.Run); i++ {
			if !clear(port.Run[i-1], port.Run[i]) {
				runOK = false
				break
			}
		}
		if !runOK {
			continue
		}
		link := pcbrouting.Direct45(port.End, first.Point)
		if len(link) < 2 {
			continue
		}
		linkOK := true
		for i := 1; i < len(link); i++ {
			if !clear(link[i-1], link[i]) {
				linkOK = false
				break
			}
		}
		if !linkOK || !turnWithin90(port.Run[len(port.Run)-2], port.End, link[1]) {
			continue
		}
		if len(path) > 1 && !turnWithin90(link[len(link)-2], first.Point, path[1].Point) {
			continue
		}
		points := append([]pcbmodel.Point(nil), port.Run...)
		points = append(points, link[1:]...)
		list = append(list, ranked{points: points, length: pointDistance(port.End, first.Point)})
	}
	direct := pcbrouting.Direct45(padCenter(board, d.From), first.Point)
	if len(direct) >= 2 {
		ok := true
		for i := 1; i < len(direct); i++ {
			if !clear(direct[i-1], direct[i]) {
				ok = false
				break
			}
		}
		if ok && (len(path) == 1 || turnWithin90(direct[len(direct)-2], first.Point, path[1].Point)) {
			list = append(list, ranked{points: direct, length: pointDistance(direct[0], direct[len(direct)-1])})
		}
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].length < list[j].length })
	var out [][]pcbmodel.Point
	for _, item := range list {
		out = append(out, item.points)
	}
	return out
}

func laneGoalConnectors(board pcbmodel.Board, d Demand, path []LaneCell, ports []EscapePort, selected []pcbrouting.JointCandidate) [][]pcbmodel.Point {
	last := path[len(path)-1]
	clear := segmentClearObserved(board, d, last.Layer, selected, nil)
	type ranked struct {
		points []pcbmodel.Point
		length float64
	}
	var list []ranked
	for _, port := range ports {
		if port.Layer != last.Layer || len(port.Run) < 2 {
			continue
		}
		runOK := true
		for i := 1; i < len(port.Run); i++ {
			if !clear(port.Run[i-1], port.Run[i]) {
				runOK = false
				break
			}
		}
		if !runOK {
			continue
		}
		link := pcbrouting.Direct45(last.Point, port.End)
		if len(link) < 2 {
			continue
		}
		linkOK := true
		for i := 1; i < len(link); i++ {
			if !clear(link[i-1], link[i]) {
				linkOK = false
				break
			}
		}
		if !linkOK || !turnWithin90(link[len(link)-2], port.End, port.Run[len(port.Run)-2]) {
			continue
		}
		if len(path) > 1 && !turnWithin90(path[len(path)-2].Point, last.Point, link[1]) {
			continue
		}
		points := append([]pcbmodel.Point(nil), link...)
		for i := len(port.Run) - 2; i >= 0; i-- {
			points = append(points, port.Run[i])
		}
		list = append(list, ranked{points: points, length: pointDistance(last.Point, port.End)})
	}
	direct := pcbrouting.Direct45(last.Point, padCenter(board, d.To))
	if len(direct) >= 2 {
		ok := true
		for i := 1; i < len(direct); i++ {
			if !clear(direct[i-1], direct[i]) {
				ok = false
				break
			}
		}
		if ok && (len(path) == 1 || turnWithin90(path[len(path)-2].Point, last.Point, direct[1])) {
			list = append(list, ranked{points: direct, length: pointDistance(last.Point, direct[len(direct)-1])})
		}
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].length < list[j].length })
	var out [][]pcbmodel.Point
	for _, item := range list {
		out = append(out, item.points)
	}
	return out
}

func laneSegments(path []LaneCell, start, goal []pcbmodel.Point) ([]laneSegment, bool) {
	segs := []laneSegment{{layer: path[0].Layer, points: append([]pcbmodel.Point(nil), start...)}}
	cur := path[0]
	for i := 1; i < len(path); i++ {
		cell := path[i]
		if cell.Layer != cur.Layer {
			if cell.Point != cur.Point {
				return nil, false
			}
			last := len(segs) - 1
			segs[last].points = append(segs[last].points, cell.Point)
			segs = append(segs, laneSegment{layer: cell.Layer, points: []pcbmodel.Point{cell.Point}})
			cur = cell
			continue
		}
		last := len(segs) - 1
		segs[last].points = append(segs[last].points, cell.Point)
		cur = cell
	}
	last := len(segs) - 1
	segs[last].points = append(segs[last].points, goal...)
	return segs, true
}

func laneCandidate(board pcbmodel.Board, d Demand, segs []laneSegment, chamfer float64) (pcbrouting.JointCandidate, bool) {
	candidate := pcbrouting.JointCandidate{DemandID: d.ID}
	for i, seg := range segs {
		points := pcbrouting.Compress(seg.points)
		if len(points) < 2 {
			return pcbrouting.JointCandidate{}, false
		}
		points = chamferLane(points, chamfer)
		candidate.Routes = append(candidate.Routes, pcbrouting.LayerRoute{ID: d.ID, Net: d.Net, Layer: seg.layer, Width: d.Width, Points: points})
		if i > 0 {
			at := segs[i].points[0]
			if segs[i-1].points[len(segs[i-1].points)-1] != at {
				return pcbrouting.JointCandidate{}, false
			}
			candidate.Vias = append(candidate.Vias, pcbrouting.RouteVia{ID: fmt.Sprintf("%s/via-%d", d.ID, i), Net: d.Net, At: at, Diameter: board.Rules.ViaDiameter, Drill: board.Rules.ViaDrill, From: segs[i-1].layer, To: seg.layer})
		}
	}
	return candidate, true
}

// chamferLane replaces 90-degree corners with a 45-degree cut of length c.
func chamferLane(points []pcbmodel.Point, c float64) []pcbmodel.Point {
	if c <= 0 || len(points) < 3 {
		return points
	}
	out := make([]pcbmodel.Point, 0, len(points)+4)
	out = append(out, points[0])
	for i := 1; i < len(points)-1; i++ {
		a, b, z := points[i-1], points[i], points[i+1]
		inLen := pointDistance(a, b)
		outLen := pointDistance(b, z)
		if inLen < 1e-9 || outLen < 1e-9 {
			out = append(out, b)
			continue
		}
		din := pcbmodel.Point{(b[0] - a[0]) / inLen, (b[1] - a[1]) / inLen}
		dout := pcbmodel.Point{(z[0] - b[0]) / outLen, (z[1] - b[1]) / outLen}
		dot := din[0]*dout[0] + din[1]*dout[1]
		if math.Abs(dot) < 1e-6 {
			cut := math.Min(c, math.Min(inLen, outLen)/2)
			out = append(out, pcbmodel.Point{b[0] - din[0]*cut, b[1] - din[1]*cut}, pcbmodel.Point{b[0] + dout[0]*cut, b[1] + dout[1]*cut})
			continue
		}
		if dot < -1e-6 {
			dx, dy := math.Abs(z[0]-a[0]), math.Abs(z[1]-a[1])
			if dx < 1e-9 || dy < 1e-9 || math.Abs(dx-dy) < 1e-9 {
				continue // drop the sharp corner; the shortcut is 45/straight
			}
		}
		out = append(out, b)
	}
	out = append(out, points[len(points)-1])
	return out
}

func turnWithin90(a, b, c pcbmodel.Point) bool {
	ux, uy := b[0]-a[0], b[1]-a[1]
	vx, vy := c[0]-b[0], c[1]-b[1]
	lu := math.Hypot(ux, uy)
	lv := math.Hypot(vx, vy)
	if lu < 1e-9 || lv < 1e-9 {
		return true
	}
	return (ux*vx+uy*vy)/(lu*lv) >= -1e-6
}

func padCenter(board pcbmodel.Board, id string) pcbmodel.Point {
	pad, _, ok := board.Pad(id)
	if !ok {
		return pcbmodel.Point{}
	}
	return pad.Center
}

// laneRepair reroutes each layer segment of one candidate on the exact grid
// with the already selected routes as obstacles. It keeps the candidate's via
// sites and accepts only when the independent checker agrees.
func laneRepair(ctx context.Context, board pcbmodel.Board, d Demand, req RoutingRequest, candidate pcbrouting.JointCandidate, selected []pcbrouting.JointCandidate) (pcbrouting.JointCandidate, bool) {
	repaired := candidate
	for i := range repaired.Routes {
		route := &repaired.Routes[i]
		if len(route.Points) < 2 {
			return pcbrouting.JointCandidate{}, false
		}
		from, to := route.Points[0], route.Points[len(route.Points)-1]
		clearSel := withoutDemand(appendSelected(selected, repaired), d.ID)
		clear := segmentClear(board, d, route.Layer, clearSel, nil)
		maxDetour := req.MaxDetour
		if maxDetour < 1000 {
			maxDetour = 1000
		}
		maxStates := req.MaxStates
		if maxStates > 200_000 {
			maxStates = 200_000
		}
		if maxStates < 1 {
			maxStates = 1
		}
		result, err := pcbrouting.Solve(ctx, pcbrouting.Request{From: from, To: to, Step: req.Step, MaxDetour: maxDetour, MaxStates: maxStates}, clear)
		if err != nil || len(result.Points) < 2 {
			return pcbrouting.JointCandidate{}, false
		}
		route.Points = result.Points
	}
	checker := routeChecker(board, req, map[string]Demand{d.ID: d})
	if err := checker(ctx, pcbrouting.Demand{ID: d.ID, Net: d.Net}, repaired, selected); err != nil {
		return pcbrouting.JointCandidate{}, false
	}
	return repaired, true
}
