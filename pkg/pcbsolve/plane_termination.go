package pcbsolve

import (
	"context"
	"fmt"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbmodel"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting"
)

// planeRegion is one filled copper island of a plane layer that carries a net.
type planeRegion struct {
	Layer  int
	Region pcbmodel.Region
}

func hasPlaneLayerForNet(board pcbmodel.Board, net string) bool {
	for _, layer := range board.Stackup.Copper {
		if layer.Role == "plane" && layer.PlaneNet == net {
			return true
		}
	}
	return false
}

func planeRegionsFor(board pcbmodel.Board, net string) []planeRegion {
	planeLayers := map[int]bool{}
	for _, layer := range board.Stackup.Copper {
		if layer.Role == "plane" && layer.PlaneNet == net {
			planeLayers[layer.ID] = true
		}
	}
	var out []planeRegion
	for _, region := range board.Regions {
		if region.Kind != "copper" || region.Net != net || !planeLayers[region.Layer] {
			continue
		}
		if len(regionContours(region)) == 0 {
			continue
		}
		out = append(out, planeRegion{Layer: region.Layer, Region: region})
	}
	return out
}

func (p planeRegion) contains(point pcbmodel.Point) bool {
	return pointInCompound(point, regionContours(p.Region))
}

// planeTerminationCandidates completes an opt-in demand through a same-net
// plane: one via beside each pad lands on the same filled plane island, and the
// plane itself carries the connection between them.
func planeTerminationCandidates(ctx context.Context, board pcbmodel.Board, req RoutingRequest, d Demand, selected []pcbrouting.JointCandidate, remaining int, observe func(Conflict)) ([]pcbrouting.JointCandidate, int, string, error) {
	if !d.AllowPlaneTermination || d.MaxVias < 2 {
		return nil, 0, "", nil
	}
	from, _, okFrom := board.Pad(d.From)
	to, _, okTo := board.Pad(d.To)
	if !okFrom || !okTo {
		return nil, 0, "", nil
	}
	fromLayer := routeStartLayer(from, d.Layers)
	toLayer := routeStartLayer(to, d.Layers)
	if fromLayer == 0 || toLayer == 0 {
		return nil, 0, "", nil
	}
	var out []pcbrouting.JointCandidate
	used := 0
	limited := ""
	for _, plane := range planeRegionsFor(board, d.Net) {
		fromSite := planeViaSite(board, d, from.Center, to.Center, plane, d.Layers, selected)
		toSite := planeViaSite(board, d, to.Center, from.Center, plane, d.Layers, selected)
		if fromSite == nil || toSite == nil || *fromSite == *toSite {
			continue
		}
		viaFrom := pcbrouting.RouteVia{ID: d.ID + "/plane-via-from", Net: d.Net, At: *fromSite, Diameter: board.Rules.ViaDiameter, Drill: board.Rules.ViaDrill, From: fromLayer, To: plane.Layer}
		viaTo := pcbrouting.RouteVia{ID: d.ID + "/plane-via-to", Net: d.Net, At: *toSite, Diameter: board.Rules.ViaDiameter, Drill: board.Rules.ViaDrill, From: toLayer, To: plane.Layer}
		provisional := appendSelected(selected, pcbrouting.JointCandidate{DemandID: d.ID, Vias: []pcbrouting.RouteVia{viaFrom, viaTo}})
		candidate := pcbrouting.JointCandidate{DemandID: d.ID, Vias: []pcbrouting.RouteVia{viaFrom, viaTo}}
		segments := []struct {
			id       string
			layer    int
			from, to pcbmodel.Point
		}{{d.ID + "/to-plane-from", fromLayer, from.Center, *fromSite}, {d.ID + "/to-plane-to", toLayer, to.Center, *toSite}}
		ok := true
		for _, segment := range segments {
			budget := minInt(minInt(remaining-used, candidateSearchStates), candidateFactoryStates-used)
			if budget < 1 {
				limited = "state-budget"
				ok = false
				break
			}
			result, err := pcbrouting.Solve(ctx, pcbrouting.Request{From: segment.from, To: segment.to, Step: req.Step, MaxDetour: req.MaxDetour, MaxStates: budget}, segmentClearObserved(board, d, segment.layer, provisional, observe))
			used += result.States
			if result.Reason == "state-budget" || result.Reason == "grid-limit" {
				limited = result.Reason
			}
			if err != nil || result.Status != pcbrouting.Found {
				if ctx.Err() != nil {
					return nil, used, limited, ctx.Err()
				}
				ok = false
				break
			}
			candidate.Routes = append(candidate.Routes, pcbrouting.LayerRoute{ID: segment.id, Net: d.Net, Layer: segment.layer, Width: d.Width, Points: result.Points})
			provisional[len(provisional)-1].Routes = append(provisional[len(provisional)-1].Routes, candidate.Routes[len(candidate.Routes)-1])
		}
		if ok {
			out = append(out, candidate)
		}
		if len(out) >= 4 {
			break
		}
	}
	return out, used, limited, nil
}

// routeStartLayer picks the allowed signal layer a pad's escape segment starts
// on. A plated through-hole pad uses the first declared allowed layer.
func routeStartLayer(pad pcbmodel.Pad, allowed []int) int {
	for _, layer := range allowed {
		if padOnLayer(pad, layer) {
			return layer
		}
	}
	return 0
}

// planeViaSite finds a point near the pad that lies inside the plane island and
// keeps via clearance against all other copper.
func planeViaSite(board pcbmodel.Board, d Demand, near, away pcbmodel.Point, plane planeRegion, allowed []int, selected []pcbrouting.JointCandidate) *pcbmodel.Point {
	dirs := []pcbmodel.Point{{1, 0}, {1, 1}, {0, 1}, {-1, 1}, {-1, 0}, {-1, -1}, {0, -1}, {1, -1}}
	step := board.Rules.ViaDiameter + board.Rules.Clearance
	if step <= 0 {
		return nil
	}
	for ring := 1; ring <= 16; ring++ {
		for _, dir := range dirs {
			at := pcbmodel.Point{near[0] + dir[0]*step*float64(ring), near[1] + dir[1]*step*float64(ring)}
			if !plane.contains(at) {
				continue
			}
			if !viaClear(board, d, at, selected, nil) {
				continue
			}
			if pointDistance(at, away) <= step {
				continue
			}
			point := at
			return &point
		}
	}
	return nil
}

// checkPlaneTerminated validates a two-via, two-route candidate that completes
// the demand through a single plane island. Each route must start at its pad and
// end exactly on its via; both vias must land on the same filled plane region of
// the demand's net.
func checkPlaneTerminated(ctx context.Context, board pcbmodel.Board, req RoutingRequest, d Demand, candidate pcbrouting.JointCandidate, selected []pcbrouting.JointCandidate) error {
	if !d.AllowPlaneTermination || len(candidate.Vias) != 2 || len(candidate.Routes) != 2 || d.MaxVias < 2 {
		return fmt.Errorf("candidate is not a plane-terminated witness")
	}
	from, _, okFrom := board.Pad(d.From)
	to, _, okTo := board.Pad(d.To)
	if !okFrom || !okTo {
		return fmt.Errorf("plane-terminated demand has missing pads")
	}
	if candidate.Routes[0].Points[0] != from.Center || candidate.Routes[1].Points[0] != to.Center {
		return fmt.Errorf("plane-terminated routes must start at their pads")
	}
	viaFrom, viaTo := candidate.Vias[0], candidate.Vias[1]
	if candidate.Routes[0].Points[len(candidate.Routes[0].Points)-1] != viaFrom.At ||
		candidate.Routes[1].Points[len(candidate.Routes[1].Points)-1] != viaTo.At {
		return fmt.Errorf("plane-terminated routes must end at their plane vias")
	}
	allowed := map[int]bool{}
	for _, layer := range d.Layers {
		allowed[layer] = true
	}
	for i, via := range candidate.Vias {
		if via.Net != d.Net || !allowed[via.From] || via.Diameter != board.Rules.ViaDiameter || via.Drill != board.Rules.ViaDrill {
			return fmt.Errorf("plane via %d has wrong net, layer or size", i)
		}
		if candidate.Routes[i].Layer != via.From || via.To != candidate.Vias[0].To {
			return fmt.Errorf("plane via %d does not match its escape layer and plane", i)
		}
		if !viaClear(board, d, via.At, selected, []pcbmodel.Point{candidate.Vias[1-i].At}) {
			return fmt.Errorf("plane via %d violates clearance", i)
		}
	}
	region, ok := samePlaneRegionContaining(board, d.Net, viaFrom.To, viaFrom.At, viaTo.At)
	if !ok {
		return fmt.Errorf("plane vias do not land on the same filled plane island")
	}
	_ = region
	allowedLayers := map[int]bool{}
	for _, layer := range d.Layers {
		allowedLayers[layer] = true
	}
	for i, route := range candidate.Routes {
		if route.Net != d.Net || route.Width != d.Width || !allowedLayers[route.Layer] || len(route.Points) < 2 {
			return fmt.Errorf("plane route %d metadata mismatch", i)
		}
		if err := pcbrouting.Check(ctx, pcbrouting.Request{From: route.Points[0], To: route.Points[len(route.Points)-1], Step: req.Step, MaxDetour: req.MaxDetour, MaxStates: req.MaxStates}, route.Points, segmentClear(board, d, route.Layer, selected, candidate.Vias)); err != nil {
			return fmt.Errorf("plane route %d: %w", i, err)
		}
	}
	return nil
}

func samePlaneRegionContaining(board pcbmodel.Board, net string, layer int, points ...pcbmodel.Point) (pcbmodel.Region, bool) {
	for _, plane := range planeRegionsFor(board, net) {
		if plane.Layer != layer {
			continue
		}
		all := true
		for _, point := range points {
			if !plane.contains(point) {
				all = false
				break
			}
		}
		if all {
			return plane.Region, true
		}
	}
	return pcbmodel.Region{}, false
}
