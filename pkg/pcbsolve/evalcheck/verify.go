// Package evalcheck independently verifies human-authored routing witnesses.
//
// It deliberately does not call pcbsolve.Solve, pcbsolve.Check or
// pcbrouting.CheckJoint: a witness must be able to challenge the production
// solver without being certified by the same code path that produced the
// candidate. The checker is intentionally narrow. It covers single-layer,
// zero-via witnesses whose segments run at 0/45/90 degrees and turn by at most
// 45 degrees (the same limit as pcbrouting), measured pad endpoints,
// route-to-route and route-to-existing-copper clearance against other nets on
// the same layer (pads as circumscribed circles) and route-to-outline clearance.
// Multi-layer or via-bearing witnesses, plane/zone connectivity, differential
// pairs, equal length and return paths are reported as unsupported rather than
// silently assumed clean.
package evalcheck

import (
	"fmt"
	"math"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbmodel"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbsolve"
)

const (
	SchemaVersion = 1
	Pass          = "pass"
	Fail          = "fail"
	Unsupported   = "unsupported"
)

const epsilon = 1e-6

// Report records what an independent witness check actually covered. A route
// that is merely "not rejected" is not evidence of global optimality.
type Report struct {
	SchemaVersion int      `json:"schemaVersion"`
	Status        string   `json:"status"`
	Reason        string   `json:"reason,omitempty"`
	CheckedRules  []string `json:"checkedRules,omitempty"`
	Unsupported   []string `json:"unsupported,omitempty"`
	RouteLength   float64  `json:"routeLength"`
	Bends         int      `json:"bends"`
}

var checkedRules = []string{
	"demand-identity",
	"pad-endpoint-and-net",
	"allowed-layer-and-min-width",
	"straight-45-segments-and-turns",
	"route-to-route-clearance-other-nets-same-layer",
	"route-to-existing-track-and-via-clearance-other-nets",
	"route-to-foreign-pad-clearance-circumscribed",
	"route-to-outline-clearance",
}

var unsupportedRules = []string{
	"multi-layer-and-via-witness",
	"pad-shape-exact-clearance",
	"plane-zone-and-fill-connectivity",
	"differential-pair-equal-length-and-return-path",
	"global-optimality-or-impossibility",
}

// Verify checks a complete witness set against the declared demands using only
// the board data and independent geometry arithmetic. It never calls a solver.
func Verify(board pcbmodel.Board, req pcbsolve.Request, selected []pcbrouting.JointCandidate) (Report, error) {
	rep := Report{SchemaVersion: SchemaVersion, Status: Fail, CheckedRules: append([]string(nil), checkedRules...), Unsupported: append([]string(nil), unsupportedRules...)}
	if err := req.Validate(board); err != nil {
		return rep, fmt.Errorf("invalid eval input: %w", err)
	}
	if len(selected) == 0 {
		rep.Reason = "witness has no route candidates"
		return rep, nil
	}
	byID := make(map[string]pcbrouting.JointCandidate, len(selected))
	for _, c := range selected {
		if _, dup := byID[c.DemandID]; dup {
			rep.Reason = fmt.Sprintf("duplicate witness demand %q", c.DemandID)
			return rep, nil
		}
		byID[c.DemandID] = c
	}
	if len(byID) != len(req.Routing.Demands) {
		rep.Reason = "witness demand set does not match the request"
		return rep, nil
	}
	for _, d := range req.Routing.Demands {
		candidate, ok := byID[d.ID]
		if !ok {
			rep.Reason = fmt.Sprintf("missing witness demand %q", d.ID)
			return rep, nil
		}
		status, reason, length, bends := verifyDemand(board, d, candidate)
		if status != Pass {
			rep.Status, rep.Reason = status, reason
			return rep, nil
		}
		rep.RouteLength += length
		rep.Bends += bends
	}
	if reason := verifyCrossRoutes(board, selected); reason != "" {
		rep.Reason = reason
		return rep, nil
	}
	rep.Status, rep.Reason = Pass, ""
	return rep, nil
}

func verifyDemand(board pcbmodel.Board, d pcbsolve.Demand, c pcbrouting.JointCandidate) (string, string, float64, int) {
	if c.DemandID != d.ID {
		return Fail, fmt.Sprintf("candidate identity %q differs from demand %q", c.DemandID, d.ID), 0, 0
	}
	if len(c.Vias) > 0 || len(c.Routes) != 1 {
		return Unsupported, fmt.Sprintf("demand %s witness uses unsupported multi-layer/via form", d.ID), 0, 0
	}
	if d.MaxVias < 0 {
		return Fail, fmt.Sprintf("demand %s has a negative via budget", d.ID), 0, 0
	}
	route := c.Routes[0]
	if route.Net != d.Net {
		return Fail, fmt.Sprintf("demand %s route net %q differs from %q", d.ID, route.Net, d.Net), 0, 0
	}
	layerAllowed := false
	for _, layer := range d.Layers {
		if route.Layer == layer {
			layerAllowed = true
		}
	}
	if !layerAllowed {
		return Fail, fmt.Sprintf("demand %s route uses undeclared layer %d", d.ID, route.Layer), 0, 0
	}
	if route.Width < board.Rules.TrackWidthMinimum {
		return Fail, fmt.Sprintf("demand %s width %.3f is below minimum %.3f", d.ID, route.Width, board.Rules.TrackWidthMinimum), 0, 0
	}
	from, _, okFrom := board.Pad(d.From)
	to, _, okTo := board.Pad(d.To)
	if !okFrom || !okTo || from.Net != d.Net || to.Net != d.Net {
		return Fail, fmt.Sprintf("demand %s endpoints are missing or on another net", d.ID), 0, 0
	}
	pts := route.Points
	if len(pts) < 2 || !samePoint(pts[0], from.Center) && !samePoint(pts[0], to.Center) {
		return Fail, fmt.Sprintf("demand %s route does not start at a declared pad", d.ID), 0, 0
	}
	last := pts[len(pts)-1]
	if !samePoint(last, from.Center) && !samePoint(last, to.Center) || samePoint(pts[0], last) {
		return Fail, fmt.Sprintf("demand %s route does not end at the other declared pad", d.ID), 0, 0
	}
	length, bends, reason := verifyPath(board, route)
	if reason != "" {
		return Fail, fmt.Sprintf("demand %s: %s", d.ID, reason), 0, 0
	}
	return Pass, "", length, bends
}

func verifyPath(board pcbmodel.Board, route pcbrouting.LayerRoute) (float64, int, string) {
	pts := compactPoints(route.Points)
	if len(pts) < 2 {
		return 0, 0, "route has fewer than two distinct points"
	}
	length := 0.0
	for i, p := range pts {
		if !finitePoint(p) || !board.Outline.Contains(p) {
			return 0, 0, fmt.Sprintf("route point %d is non-finite or outside the outline", i)
		}
		if i == 0 {
			continue
		}
		a := pts[i-1]
		dx, dy := math.Abs(p[0]-a[0]), math.Abs(p[1]-a[1])
		if dx <= epsilon && dy <= epsilon {
			return 0, 0, fmt.Sprintf("route segment %d is degenerate", i-1)
		}
		if dx > epsilon && dy > epsilon && math.Abs(dx-dy) > epsilon {
			return 0, 0, fmt.Sprintf("route segment %d is not straight or 45 degrees", i-1)
		}
		length += math.Hypot(dx, dy)
		if i > 1 {
			b := pts[i-2]
			ux, uy := (a[0]-b[0])/math.Hypot(a[0]-b[0], a[1]-b[1]), (a[1]-b[1])/math.Hypot(a[0]-b[0], a[1]-b[1])
			vx, vy := (p[0]-a[0])/math.Hypot(p[0]-a[0], p[1]-a[1]), (p[1]-a[1])/math.Hypot(p[0]-a[0], p[1]-a[1])
			if ux*vx+uy*vy < math.Sqrt(.5)-epsilon {
				return 0, 0, fmt.Sprintf("route turn %d exceeds 45 degrees", i-1)
			}
		}
	}
	edgeNeed := board.Rules.CopperToEdge + route.Width/2
	for i := 1; i < len(pts); i++ {
		for _, edge := range outlineEdges(board) {
			if segmentDistance(pts[i-1], pts[i], edge[0], edge[1])+epsilon < edgeNeed {
				return 0, 0, "route violates copper-to-edge clearance"
			}
		}
	}
	return length, max0(len(pts) - 2), ""
}

// verifyCrossRoutes checks the witness against itself and against existing
// copper. Only witness segments are checked: existing copper is the fixed
// input, not something the witness has to certify. Copper on the same named
// net may touch, and copper on another layer cannot collide with a
// single-layer witness. Pads use their circumscribed circle, which can reject
// a legal route next to a long pad but never accepts one that runs into it.
func verifyCrossRoutes(board pcbmodel.Board, selected []pcbrouting.JointCandidate) string {
	need := math.Max(board.Rules.Clearance, board.Rules.TrackTrack)
	type segment struct {
		a, b  pcbmodel.Point
		width float64
		net   string
		layer int
	}
	var witness []segment
	for _, c := range selected {
		for _, r := range c.Routes {
			pts := compactPoints(r.Points)
			for i := 1; i < len(pts); i++ {
				witness = append(witness, segment{a: pts[i-1], b: pts[i], width: r.Width, net: r.Net, layer: r.Layer})
			}
		}
	}
	for i, a := range witness {
		for _, b := range witness[i+1:] {
			if a.layer != b.layer || sameNet(a.net, b.net) {
				continue
			}
			if segmentDistance(a.a, a.b, b.a, b.b)+epsilon < need+(a.width+b.width)/2 {
				return fmt.Sprintf("witness routes on nets %s and %s violate copper clearance", a.net, b.net)
			}
		}
	}
	for _, s := range witness {
		for _, t := range board.Tracks {
			if t.Layer != s.layer || sameNet(t.Net, s.net) {
				continue
			}
			pts := compactPoints(t.Points)
			for i := 1; i < len(pts); i++ {
				if segmentDistance(s.a, s.b, pts[i-1], pts[i])+epsilon < need+(s.width+t.Width)/2 {
					return fmt.Sprintf("witness route on net %s violates clearance to existing track %s (%s)", s.net, t.ID, t.Net)
				}
			}
		}
		for _, via := range board.Vias {
			if !viaSpans(via, s.layer) || sameNet(via.Net, s.net) {
				continue
			}
			if pointSegmentDistance(via.At, s.a, s.b)+epsilon < need+(via.Diameter+s.width)/2 {
				return fmt.Sprintf("witness route on net %s violates clearance to existing via %s (%s)", s.net, via.ID, via.Net)
			}
		}
		for _, comp := range board.Components {
			for _, pad := range comp.Pads {
				if (pad.Layer != s.layer && !pad.ThroughHole()) || sameNet(pad.Net, s.net) {
					continue
				}
				radius := math.Hypot(pad.Width, pad.Height) / 2
				if pointSegmentDistance(pad.Center, s.a, s.b)+epsilon < need+radius+s.width/2 {
					return fmt.Sprintf("witness route on net %s violates clearance to pad %s (%s)", s.net, pad.Ref(comp.Ref), pad.Net)
				}
			}
		}
	}
	return ""
}

// sameNet treats an empty net name as unknown, never as a match.
func sameNet(a, b string) bool { return a != "" && a == b }

func viaSpans(via pcbmodel.Via, layer int) bool {
	lo, hi := via.From, via.To
	if lo > hi {
		lo, hi = hi, lo
	}
	return layer >= lo && layer <= hi
}

func outlineEdges(board pcbmodel.Board) [][2]pcbmodel.Point {
	points := board.Outline.Points
	if !board.Outline.Exact() || len(points) < 3 {
		return nil
	}
	edges := make([][2]pcbmodel.Point, 0, len(points))
	for i, a := range points {
		edges = append(edges, [2]pcbmodel.Point{a, points[(i+1)%len(points)]})
	}
	return edges
}

func compactPoints(points []pcbmodel.Point) []pcbmodel.Point {
	var out []pcbmodel.Point
	for _, p := range points {
		if len(out) > 0 && samePoint(out[len(out)-1], p) {
			continue
		}
		for len(out) >= 2 {
			a, b, c := out[len(out)-2], out[len(out)-1], p
			ux, uy := b[0]-a[0], b[1]-a[1]
			vx, vy := c[0]-b[0], c[1]-b[1]
			if math.Abs(ux*vy-uy*vx) > epsilon || ux*vx+uy*vy <= 0 {
				break
			}
			out = out[:len(out)-1]
		}
		out = append(out, p)
	}
	return out
}

func max0(v int) int {
	if v < 0 {
		return 0
	}
	return v
}

func samePoint(a, b pcbmodel.Point) bool {
	return math.Abs(a[0]-b[0]) <= epsilon && math.Abs(a[1]-b[1]) <= epsilon
}

func finitePoint(p pcbmodel.Point) bool {
	return !math.IsNaN(p[0]) && !math.IsInf(p[0], 0) && !math.IsNaN(p[1]) && !math.IsInf(p[1], 0)
}

// segmentDistance is deliberately implemented here rather than reusing the
// production router's geometry helper, so a shared arithmetic bug cannot make
// a witness and the solver agree on the same wrong answer.
func segmentDistance(a, b, c, d pcbmodel.Point) float64 {
	if segmentsIntersect(a, b, c, d) {
		return 0
	}
	return math.Min(
		math.Min(pointSegmentDistance(a, c, d), pointSegmentDistance(b, c, d)),
		math.Min(pointSegmentDistance(c, a, b), pointSegmentDistance(d, a, b)),
	)
}

func pointSegmentDistance(p, a, b pcbmodel.Point) float64 {
	dx, dy := b[0]-a[0], b[1]-a[1]
	denominator := dx*dx + dy*dy
	if denominator <= epsilon {
		return math.Hypot(p[0]-a[0], p[1]-a[1])
	}
	t := ((p[0]-a[0])*dx + (p[1]-a[1])*dy) / denominator
	t = math.Max(0, math.Min(1, t))
	return math.Hypot(p[0]-(a[0]+t*dx), p[1]-(a[1]+t*dy))
}

func segmentsIntersect(a, b, c, d pcbmodel.Point) bool {
	o1, o2 := cross(c, d, a), cross(c, d, b)
	o3, o4 := cross(a, b, c), cross(a, b, d)
	if ((o1 > epsilon && o2 < -epsilon) || (o1 < -epsilon && o2 > epsilon)) &&
		((o3 > epsilon && o4 < -epsilon) || (o3 < -epsilon && o4 > epsilon)) {
		return true
	}
	if math.Abs(o1) <= epsilon && onSegment(a, c, d) {
		return true
	}
	if math.Abs(o2) <= epsilon && onSegment(b, c, d) {
		return true
	}
	if math.Abs(o3) <= epsilon && onSegment(c, a, b) {
		return true
	}
	return math.Abs(o4) <= epsilon && onSegment(d, a, b)
}

func onSegment(p, a, b pcbmodel.Point) bool {
	return p[0] >= math.Min(a[0], b[0])-epsilon && p[0] <= math.Max(a[0], b[0])+epsilon &&
		p[1] >= math.Min(a[1], b[1])-epsilon && p[1] <= math.Max(a[1], b[1])+epsilon
}

func cross(a, b, c pcbmodel.Point) float64 {
	return (b[0]-a[0])*(c[1]-a[1]) - (b[1]-a[1])*(c[0]-a[0])
}
