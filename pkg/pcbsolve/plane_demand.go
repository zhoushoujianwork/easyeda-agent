package pcbsolve

import (
	"context"
	"fmt"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbmodel"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting"
)

// PlaneTermination is the verified witness that one pad joins its same-net
// plane. With no vias the pad itself overlaps the plane (a plated through-hole
// passing an inner plane); otherwise one short escape reaches a via inside the
// island.
type PlaneTermination struct {
	DemandID    string                  `json:"demandId"`
	Pad         string                  `json:"pad"`
	Net         string                  `json:"net"`
	PlaneLayer  int                     `json:"planeLayer"`
	PlaneRegion string                  `json:"planeRegion"`
	Vias        []pcbrouting.RouteVia   `json:"vias,omitempty"`
	Routes      []pcbrouting.LayerRoute `json:"routes,omitempty"`
}

// planePadCoverage reports the plane layer a pad already overlaps. Only a pad
// whose copper exists on that layer counts: a plated through-hole pad spans all
// declared copper layers, an SMD pad only its own.
func planePadCoverage(board pcbmodel.Board, pad pcbmodel.Pad, net string) (planeRegion, bool) {
	planes := map[int]bool{}
	for _, layer := range board.Stackup.Copper {
		if layer.Role == "plane" && layer.PlaneNet == net {
			planes[layer.ID] = true
		}
	}
	for _, plane := range planeRegionsFor(board, net) {
		if !planes[plane.Layer] || !plane.contains(pad.Center) {
			continue
		}
		if pad.Layer == pcbmodel.LayerMulti || pad.Layer == plane.Layer {
			return plane, true
		}
	}
	return planeRegion{}, false
}

// planeDemandStartLayer picks the signal layer a pad-to-via escape starts on.
func planeDemandStartLayer(board pcbmodel.Board, pad pcbmodel.Pad, pd PlaneDemand) int {
	if len(pd.Layers) > 0 {
		for _, layer := range pd.Layers {
			if padOnLayer(pad, layer) {
				return layer
			}
		}
		return 0
	}
	if pad.Layer != pcbmodel.LayerMulti && pad.Layer != 0 {
		return pad.Layer
	}
	if layers := board.Stackup.SignalLayers(); len(layers) > 0 {
		return layers[0]
	}
	return 0
}

// buildPlaneTermination derives the witness for one plane demand against the
// already selected two-point routes and any earlier plane terminations, trying
// each same-net island until one fits.
func buildPlaneTermination(ctx context.Context, board pcbmodel.Board, req RoutingRequest, pd PlaneDemand, selected []pcbrouting.JointCandidate, ownVias []pcbmodel.Point) (PlaneTermination, bool, error) {
	if _, _, ok := board.Pad(pd.Pad); !ok {
		return PlaneTermination{}, false, fmt.Errorf("plane demand %s pad %s is missing or ambiguous", pd.ID, pd.Pad)
	}
	for _, plane := range planeRegionsFor(board, pd.Net) {
		if term, ok := placePlaneDemand(ctx, board, req, pd, plane, selected, ownVias); ok {
			return term, true, nil
		}
	}
	return PlaneTermination{}, false, nil
}

// placePlaneDemand places one pad on a specific plane island. It returns the
// witness and whether the pad can join that island.
func placePlaneDemand(ctx context.Context, board pcbmodel.Board, req RoutingRequest, pd PlaneDemand, plane planeRegion, selected []pcbrouting.JointCandidate, ownVias []pcbmodel.Point) (PlaneTermination, bool) {
	pad, _, ok := board.Pad(pd.Pad)
	if !ok {
		return PlaneTermination{}, false
	}
	term := PlaneTermination{DemandID: pd.ID, Pad: pd.Pad, Net: pd.Net, PlaneLayer: plane.Layer, PlaneRegion: plane.Region.ID}
	if (pad.Layer == pcbmodel.LayerMulti || pad.Layer == plane.Layer) && plane.contains(pad.Center) {
		return term, true
	}
	if pd.MaxVias < 1 {
		return PlaneTermination{}, false
	}
	startLayer := planeDemandStartLayer(board, pad, pd)
	if startLayer == 0 {
		return PlaneTermination{}, false
	}
	d := Demand{ID: pd.ID, Net: pd.Net, Width: board.Rules.TrackWidthMinimum}
	// The nearest clear via site can still be unreachable: its straight escape
	// may cross other-net copper that the via itself clears. Try several sites
	// in distance order instead of giving up on the first one. Each attempt and
	// the whole loop are bounded so a walled-in pad cannot spend the routing
	// budget on escape retries.
	budget := req.MaxStates
	if budget > planeEscapeSearchStates {
		budget = planeEscapeSearchStates
	}
	spent := 0
	for _, site := range planeViaSitesForNet(board, pd.Net, pad.Center, plane, selected, ownVias, planeEscapeSiteLimit) {
		if budget < 1 || spent >= planeEscapeTotalStates {
			break
		}
		via := pcbrouting.RouteVia{ID: pd.ID + "/plane-via", Net: pd.Net, At: site, Diameter: board.Rules.ViaDiameter, Drill: board.Rules.ViaDrill, From: startLayer, To: plane.Layer}
		provisional := appendSelected(selected, pcbrouting.JointCandidate{DemandID: pd.ID, Vias: []pcbrouting.RouteVia{via}})
		result, err := pcbrouting.Solve(ctx, pcbrouting.Request{From: pad.Center, To: site, Step: req.Step, MaxDetour: req.MaxDetour, MaxStates: budget}, segmentClearObserved(board, d, startLayer, provisional, nil))
		spent += result.States
		if err != nil || result.Status != pcbrouting.Found {
			continue
		}
		term.Vias = []pcbrouting.RouteVia{via}
		term.Routes = []pcbrouting.LayerRoute{{ID: pd.ID + "/to-plane", Net: pd.Net, Layer: startLayer, Width: board.Rules.TrackWidthMinimum, Points: result.Points}}
		return term, true
	}
	return PlaneTermination{}, false
}

const (
	// planeEscapeSiteLimit bounds how many via sites one plane demand tries.
	planeEscapeSiteLimit = 24
	// planeEscapeSearchStates bounds one pad→via escape A* run.
	planeEscapeSearchStates = 100_000
	// planeEscapeTotalStates bounds all escape retries for one demand.
	planeEscapeTotalStates = 400_000
)

// planeViaSitesForNet lists clear via sites inside one plane island near a pad,
// ordered by distance, keeping clearance against routed copper and earlier
// plane vias.
func planeViaSitesForNet(board pcbmodel.Board, net string, near pcbmodel.Point, plane planeRegion, selected []pcbrouting.JointCandidate, own []pcbmodel.Point, limit int) []pcbmodel.Point {
	d := Demand{ID: "plane", Net: net, Width: board.Rules.TrackWidthMinimum}
	dirs := []pcbmodel.Point{{1, 0}, {1, 1}, {0, 1}, {-1, 1}, {-1, 0}, {-1, -1}, {0, -1}, {1, -1}}
	step := board.Rules.ViaDiameter + board.Rules.Clearance
	if step <= 0 || limit < 1 {
		return nil
	}
	var sites []pcbmodel.Point
	for ring := 1; ring <= 24; ring++ {
		for _, dir := range dirs {
			at := pcbmodel.Point{near[0] + dir[0]*step*float64(ring), near[1] + dir[1]*step*float64(ring)}
			if !plane.contains(at) {
				continue
			}
			if !viaClear(board, d, at, selected, own) {
				continue
			}
			sites = append(sites, at)
			if len(sites) >= limit {
				return sites
			}
		}
	}
	return sites
}

// verifyPlaneTermination recomputes one witness from board geometry.
func verifyPlaneTermination(ctx context.Context, board pcbmodel.Board, req RoutingRequest, pd PlaneDemand, term PlaneTermination, selected []pcbrouting.JointCandidate, ownVias []pcbmodel.Point) error {
	pad, _, ok := board.Pad(pd.Pad)
	if !ok {
		return fmt.Errorf("plane demand %s pad %s is missing", pd.ID, pd.Pad)
	}
	if term.DemandID != pd.ID || term.Pad != pd.Pad || term.Net != pd.Net {
		return fmt.Errorf("plane termination identity mismatch for %s", pd.ID)
	}
	if plane, covered := planePadCoverage(board, pad, pd.Net); covered {
		if len(term.Vias) != 0 || len(term.Routes) != 0 {
			return fmt.Errorf("plane demand %s is already covered but claims extra copper", pd.ID)
		}
		if term.PlaneLayer != plane.Layer || term.PlaneRegion != plane.Region.ID {
			return fmt.Errorf("plane demand %s claims the wrong covering island", pd.ID)
		}
		return nil
	}
	if len(term.Vias) != 1 || len(term.Routes) != 1 {
		return fmt.Errorf("plane demand %s needs exactly one via and one escape", pd.ID)
	}
	if pd.MaxVias < 1 {
		return fmt.Errorf("plane demand %s forbids vias but declares one", pd.ID)
	}
	via := term.Vias[0]
	if via.Net != pd.Net || via.Diameter != board.Rules.ViaDiameter || via.Drill != board.Rules.ViaDrill {
		return fmt.Errorf("plane demand %s via net or size mismatch", pd.ID)
	}
	plane, ok := samePlaneRegionContaining(board, pd.Net, via.To, via.At)
	if !ok {
		return fmt.Errorf("plane demand %s via is not inside a same-net plane island", pd.ID)
	}
	if term.PlaneLayer != plane.Layer || term.PlaneRegion != plane.ID {
		return fmt.Errorf("plane demand %s claims the wrong via island", pd.ID)
	}
	if !viaClear(board, Demand{ID: pd.ID, Net: pd.Net, Width: board.Rules.TrackWidthMinimum}, via.At, selected, ownVias) {
		return fmt.Errorf("plane demand %s via violates clearance", pd.ID)
	}
	route := term.Routes[0]
	if route.Net != pd.Net || len(route.Points) < 2 || route.Points[0] != pad.Center || route.Points[len(route.Points)-1] != via.At {
		return fmt.Errorf("plane demand %s escape endpoints mismatch", pd.ID)
	}
	if route.Layer != via.From || !padOnLayer(pad, route.Layer) {
		return fmt.Errorf("plane demand %s escape layer does not meet the pad/via", pd.ID)
	}
	d := Demand{ID: pd.ID, Net: pd.Net, Width: route.Width}
	if err := pcbrouting.Check(ctx, pcbrouting.Request{From: route.Points[0], To: route.Points[len(route.Points)-1], Step: req.Step, MaxDetour: req.MaxDetour, MaxStates: req.MaxStates}, route.Points, segmentClear(board, d, route.Layer, selected, nil)); err != nil {
		return fmt.Errorf("plane demand %s escape: %w", pd.ID, err)
	}
	return nil
}

func planeTerminationRoutes(terms []PlaneTermination) []pcbrouting.JointCandidate {
	out := make([]pcbrouting.JointCandidate, 0, len(terms))
	for _, term := range terms {
		out = append(out, pcbrouting.JointCandidate{DemandID: term.DemandID, Vias: term.Vias, Routes: term.Routes})
	}
	return out
}

// buildPlaneTerminations derives one witness per declared plane demand and
// lists the pads it could not connect. Unmet pads are reported, not dropped.
func buildPlaneTerminations(ctx context.Context, board pcbmodel.Board, req RoutingRequest, selected []pcbrouting.JointCandidate) ([]PlaneTermination, []string, int) {
	var out []PlaneTermination
	var unmet []string
	var ownVias []pcbmodel.Point
	vias := 0
	add := func(term PlaneTermination) {
		out = append(out, term)
		vias += len(term.Vias)
		for _, via := range term.Vias {
			ownVias = append(ownVias, via.At)
		}
	}
	groups := map[string][]PlaneDemand{}
	var groupOrder []string
	var singles []PlaneDemand
	for _, pd := range req.PlaneDemands {
		if pd.Group == "" {
			singles = append(singles, pd)
			continue
		}
		if _, seen := groups[pd.Group]; !seen {
			groupOrder = append(groupOrder, pd.Group)
		}
		groups[pd.Group] = append(groups[pd.Group], pd)
	}
	// A group must share one island: try each island of the net until every
	// member fits, otherwise the whole group stays unmet.
	for _, key := range groupOrder {
		members := groups[key]
		placed := false
		for _, plane := range planeRegionsFor(board, members[0].Net) {
			terms := make([]PlaneTermination, 0, len(members))
			clearanceVias := append([]pcbmodel.Point(nil), ownVias...)
			ok := true
			for _, pd := range members {
				term, good := placePlaneDemand(ctx, board, req, pd, plane, selected, clearanceVias)
				if !good {
					ok = false
					break
				}
				terms = append(terms, term)
				for _, via := range term.Vias {
					clearanceVias = append(clearanceVias, via.At)
				}
			}
			if !ok {
				continue
			}
			for _, term := range terms {
				add(term)
			}
			placed = true
			break
		}
		if !placed {
			for _, pd := range members {
				unmet = append(unmet, pd.ID)
			}
		}
	}
	for _, pd := range singles {
		term, ok, err := buildPlaneTermination(ctx, board, req, pd, selected, ownVias)
		if err != nil || !ok {
			unmet = append(unmet, pd.ID)
			continue
		}
		add(term)
	}
	return out, unmet, vias
}

func checkPlaneTerminations(ctx context.Context, board pcbmodel.Board, req Request, candidate Candidate) error {
	demands := req.Routing.PlaneDemands
	if len(demands) == 0 {
		if len(candidate.PlaneTerminations) != 0 {
			return fmt.Errorf("candidate carries plane terminations for an empty plane demand list")
		}
		return nil
	}
	byID := map[string]PlaneTermination{}
	for _, term := range candidate.PlaneTerminations {
		if _, duplicate := byID[term.DemandID]; duplicate {
			return fmt.Errorf("duplicate plane termination for %s", term.DemandID)
		}
		byID[term.DemandID] = term
	}
	var allVias []pcbmodel.Point
	for _, term := range candidate.PlaneTerminations {
		for _, via := range term.Vias {
			allVias = append(allVias, via.At)
		}
	}
	pdByID := map[string]PlaneDemand{}
	for _, pd := range demands {
		pdByID[pd.ID] = pd
	}
	seenGroups := map[string]PlaneTermination{}
	for _, term := range candidate.PlaneTerminations {
		pd, ok := pdByID[term.DemandID]
		if !ok {
			return fmt.Errorf("plane termination %s does not match a declared plane demand", term.DemandID)
		}
		if err := verifyPlaneTermination(ctx, board, req.Routing, pd, term, candidate.Routes, excludePoints(allVias, term.Vias)); err != nil {
			return err
		}
		if pd.Group != "" {
			if first, seen := seenGroups[pd.Group]; seen {
				if first.PlaneLayer != term.PlaneLayer || first.PlaneRegion != term.PlaneRegion {
					return fmt.Errorf("plane group %q spans different islands", pd.Group)
				}
			} else {
				seenGroups[pd.Group] = term
			}
		}
	}
	return nil
}

func excludePoints(points []pcbmodel.Point, vias []pcbrouting.RouteVia) []pcbmodel.Point {
	out := make([]pcbmodel.Point, 0, len(points))
	for _, point := range points {
		own := false
		for _, via := range vias {
			if point == via.At {
				own = true
				break
			}
		}
		if !own {
			out = append(out, point)
		}
	}
	return out
}

// PlaneCoverage measures pad-to-plane coverage against the board's existing
// copper only, without a routed candidate. It reports an upper bound: future
// routes may block some escape vias. Callers must label it separately from
// coverage verified on a complete routed candidate.
func PlaneCoverage(ctx context.Context, board pcbmodel.Board, req RoutingRequest) ([]PlaneTermination, []string, int, error) {
	if len(req.PlaneDemands) == 0 {
		return nil, nil, 0, nil
	}
	terminations, unmet, vias := buildPlaneTerminations(ctx, board, req, nil)
	// Verify the derived witnesses with the same independent contract.
	for _, term := range terminations {
		var pd PlaneDemand
		for _, demand := range req.PlaneDemands {
			if demand.ID == term.DemandID {
				pd = demand
				break
			}
		}
		if err := verifyPlaneTermination(ctx, board, req, pd, term, nil, excludePoints(planeViaPoints(terminations), term.Vias)); err != nil {
			return nil, nil, 0, err
		}
	}
	return terminations, unmet, vias, nil
}

func planeViaPoints(terms []PlaneTermination) []pcbmodel.Point {
	var out []pcbmodel.Point
	for _, term := range terms {
		for _, via := range term.Vias {
			out = append(out, via.At)
		}
	}
	return out
}
