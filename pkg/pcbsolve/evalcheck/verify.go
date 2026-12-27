// Package evalcheck independently verifies human-authored routing witnesses.
//
// It deliberately does not call pcbsolve.Solve, pcbsolve.Check or
// pcbrouting.CheckJoint: a witness must be able to challenge the production
// solver without being certified by the same code path that produced the
// candidate. The checker is intentionally narrow but covers declared 2..4
// signal-layer routings with through vias: endpoints, per-leg layer/width/path
// legality, via layer transition and via budget, clearance on every copper layer
// crossed by a through via, clearance between witness routes/vias and existing
// tracks, vias, pads (circumscribed circles) and non-plane regions, and board
// outline clearance. Plane/fill connectivity, plane stitch/antipad and return
// paths, exact pad shapes and differential/equal-length rules remain
// unsupported rather than silently assumed clean.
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
	NewVias       int      `json:"newVias,omitempty"`
}

var checkedRules = []string{
	"demand-identity",
	"pad-endpoint-and-net",
	"allowed-layer-and-declared-width",
	"straight-45-segments-and-turns",
	"via-declared-layers-span-and-budget",
	"via-layer-chain-continuity",
	"route-to-route-clearance-other-nets-same-layer",
	"route-to-via-clearance-on-crossed-layers",
	"via-to-via-clearance",
	"route-to-existing-track-and-via-clearance-other-nets",
	"route-to-foreign-pad-clearance-circumscribed",
	"route-and-via-to-nonplane-region-clearance-and-keepout",
	"hole-clearance-and-hole-to-hole",
	"route-and-via-to-outline-clearance",
}

var unsupportedRules = []string{
	"pad-shape-exact-clearance",
	"plane-zone-and-fill-connectivity",
	"plane-stitch-antipad-and-return-path",
	"plane-demand-and-plane-termination-witness",
	"differential-pair-equal-length-and-return-path",
	"blind-buried-microvia-process-and-impedance-rules",
	"global-optimality-or-impossibility",
}

// Verify checks a complete witness set against the declared demands using only
// the board data and independent geometry arithmetic. It never calls a solver.
func Verify(board pcbmodel.Board, req pcbsolve.Request, selected []pcbrouting.JointCandidate) (Report, error) {
	rep := Report{
		SchemaVersion: SchemaVersion, Status: Fail,
		CheckedRules: append([]string(nil), checkedRules...),
		Unsupported:  append([]string(nil), unsupportedRules...),
	}
	if err := req.Validate(board); err != nil {
		return rep, fmt.Errorf("invalid eval input: %w", err)
	}
	if len(req.Routing.PlaneDemands) > 0 {
		rep.Unsupported = append(rep.Unsupported, "plane-demands-not-represented-in-joint-witness")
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
		status, reason, length, bends, vias := verifyDemand(board, d, candidate)
		if status != Pass {
			rep.Status, rep.Reason = status, reason
			return rep, nil
		}
		rep.RouteLength += length
		rep.Bends += bends
		rep.NewVias += vias
	}
	if reason := verifyCrossRoutes(board, selected); reason != "" {
		rep.Reason = reason
		return rep, nil
	}
	rep.Status, rep.Reason = Pass, ""
	return rep, nil
}

func verifyDemand(board pcbmodel.Board, d pcbsolve.Demand, c pcbrouting.JointCandidate) (string, string, float64, int, int) {
	if c.DemandID != d.ID {
		return Fail, fmt.Sprintf("candidate identity %q differs from demand %q", c.DemandID, d.ID), 0, 0, 0
	}
	if d.MaxVias < 0 {
		return Fail, fmt.Sprintf("demand %s has a negative via budget", d.ID), 0, 0, 0
	}
	if len(c.Routes) == 0 {
		return Fail, fmt.Sprintf("demand %s witness has no routes", d.ID), 0, 0, 0
	}
	if len(c.Vias) > d.MaxVias {
		return Fail, fmt.Sprintf("demand %s uses %d vias but maxVias is %d", d.ID, len(c.Vias), d.MaxVias), 0, 0, 0
	}
	if isPlaneTerminationWitness(board, d, c) {
		return Unsupported, fmt.Sprintf("demand %s witness uses unsupported plane-termination form", d.ID), 0, 0, 0
	}
	if len(c.Vias) != len(c.Routes)-1 {
		return Fail, fmt.Sprintf("demand %s has %d route legs and %d vias; expected one via between consecutive legs", d.ID, len(c.Routes), len(c.Vias)), 0, 0, 0
	}
	from, _, okFrom := board.Pad(d.From)
	to, _, okTo := board.Pad(d.To)
	if !okFrom || !okTo || from.Net != d.Net || to.Net != d.Net {
		return Fail, fmt.Sprintf("demand %s endpoints are missing or on another net", d.ID), 0, 0, 0
	}
	if len(c.Routes[0].Points) < 2 || len(c.Routes[len(c.Routes)-1].Points) < 2 {
		return Fail, fmt.Sprintf("demand %s route legs have fewer than two points", d.ID), 0, 0, 0
	}
	start := c.Routes[0].Points[0]
	end := c.Routes[len(c.Routes)-1].Points[len(c.Routes[len(c.Routes)-1].Points)-1]
	forward := samePoint(start, from.Center) && samePoint(end, to.Center)
	reverse := samePoint(start, to.Center) && samePoint(end, from.Center)
	if !forward && !reverse {
		return Fail, fmt.Sprintf("demand %s route does not connect the declared pads", d.ID), 0, 0, 0
	}
	firstPad, lastPad := from, to
	if reverse {
		firstPad, lastPad = to, from
	}
	if !padOnLayer(firstPad, c.Routes[0].Layer) || !padOnLayer(lastPad, c.Routes[len(c.Routes)-1].Layer) {
		return Fail, fmt.Sprintf("demand %s endpoint layer does not meet its pad", d.ID), 0, 0, 0
	}
	allowed := map[int]bool{}
	for _, layer := range d.Layers {
		allowed[layer] = true
	}
	length := 0.0
	bends := 0
	for i, route := range c.Routes {
		if route.Net != d.Net {
			return Fail, fmt.Sprintf("demand %s route %d net %q differs from %q", d.ID, i, route.Net, d.Net), 0, 0, 0
		}
		if !allowed[route.Layer] {
			return Fail, fmt.Sprintf("demand %s route %d uses undeclared layer %d", d.ID, i, route.Layer), 0, 0, 0
		}
		if layer, ok := board.Stackup.Layer(route.Layer); !ok || layer.Role != "signal" {
			return Fail, fmt.Sprintf("demand %s route %d uses non-signal or missing layer %d", d.ID, i, route.Layer), 0, 0, 0
		}
		if route.Width < board.Rules.TrackWidthMinimum || math.Abs(route.Width-d.Width) > epsilon {
			return Fail, fmt.Sprintf("demand %s route %d width %.3f must equal declared %.3f and be at least %.3f", d.ID, i, route.Width, d.Width, board.Rules.TrackWidthMinimum), 0, 0, 0
		}
		l, b, reason := verifyPath(board, route)
		if reason != "" {
			return Fail, fmt.Sprintf("demand %s route %d: %s", d.ID, i, reason), 0, 0, 0
		}
		length += l
		bends += b
	}
	used := make([]bool, len(c.Vias))
	for i := 0; i < len(c.Routes)-1; i++ {
		left, right := c.Routes[i], c.Routes[i+1]
		join := left.Points[len(left.Points)-1]
		if !samePoint(join, right.Points[0]) {
			return Fail, fmt.Sprintf("demand %s route %d and %d do not meet at a via", d.ID, i, i+1), 0, 0, 0
		}
		match := -1
		for j, via := range c.Vias {
			if used[j] {
				continue
			}
			if samePoint(via.At, join) && ((via.From == left.Layer && via.To == right.Layer) || (via.From == right.Layer && via.To == left.Layer)) {
				match = j
				break
			}
		}
		if match < 0 {
			return Fail, fmt.Sprintf("demand %s layer transition %d->%d at %v lacks an exact via witness", d.ID, left.Layer, right.Layer, join), 0, 0, 0
		}
		if reason := verifyVia(board, d, c.Vias[match], allowed); reason != "" {
			return Fail, fmt.Sprintf("demand %s via %d: %s", d.ID, match, reason), 0, 0, 0
		}
		used[match] = true
	}
	for j, via := range c.Vias {
		if !used[j] {
			return Fail, fmt.Sprintf("demand %s via %d at %v is not used by a route transition", d.ID, j, via.At), 0, 0, 0
		}
	}
	return Pass, "", length, bends, len(c.Vias)
}

// isPlaneTerminationWitness recognizes the two-route/two-via form where each
// route escapes one pad to a plane via. Plane connectivity and island identity
// are deliberately outside this checker's scope.
func isPlaneTerminationWitness(board pcbmodel.Board, d pcbsolve.Demand, c pcbrouting.JointCandidate) bool {
	if !d.AllowPlaneTermination || len(c.Routes) != 2 || len(c.Vias) != 2 {
		return false
	}
	r0, r1 := c.Routes[0], c.Routes[1]
	if len(r0.Points) < 2 || len(r1.Points) < 2 {
		return false
	}
	from, _, okFrom := board.Pad(d.From)
	to, _, okTo := board.Pad(d.To)
	if !okFrom || !okTo {
		return false
	}
	if samePoint(r0.Points[len(r0.Points)-1], r1.Points[0]) {
		return false
	}
	return samePoint(r0.Points[0], from.Center) && samePoint(r1.Points[0], to.Center) ||
		samePoint(r0.Points[0], to.Center) && samePoint(r1.Points[0], from.Center)
}

func verifyVia(board pcbmodel.Board, d pcbsolve.Demand, via pcbrouting.RouteVia, allowed map[int]bool) string {
	if !finitePoint(via.At) {
		return "via site is non-finite"
	}
	if via.Net != d.Net {
		return fmt.Sprintf("via net %q differs from %q", via.Net, d.Net)
	}
	if math.Abs(via.Diameter-board.Rules.ViaDiameter) > epsilon || math.Abs(via.Drill-board.Rules.ViaDrill) > epsilon {
		return fmt.Sprintf("via size %.3f/%.3f differs from board rules %.3f/%.3f", via.Diameter, via.Drill, board.Rules.ViaDiameter, board.Rules.ViaDrill)
	}
	if via.From == via.To {
		return "via does not change copper layer"
	}
	if !allowed[via.From] || !allowed[via.To] {
		return fmt.Sprintf("via span %d->%d uses a layer outside the demand's allowed layers", via.From, via.To)
	}
	for _, layer := range []int{via.From, via.To} {
		declared, ok := board.Stackup.Layer(layer)
		if !ok || declared.Role != "signal" {
			return fmt.Sprintf("via span %d->%d uses undeclared or non-signal layer %d", via.From, via.To, layer)
		}
	}
	// New vias are modelled as plated through vias spanning the whole declared
	// stackup. From/To name the two legs they join, not a blind or buried drill
	// that stops at an inner layer, so outline clearance is checked against the
	// full via diameter.
	if !board.Outline.Contains(via.At) {
		return "via center is outside the board outline"
	}
	if distanceToOutlineBoundary(board, via.At)+epsilon < via.Diameter/2+board.Rules.CopperToEdge {
		return "via violates copper-to-edge clearance"
	}
	return ""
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

type witnessSegment struct {
	a, b  pcbmodel.Point
	width float64
	net   string
	layer int
}

type witnessVia struct {
	via      pcbrouting.RouteVia
	demandID string
}

// verifyCrossRoutes checks the witness against itself and against existing
// copper. Only witness routes and vias are checked: existing copper is the
// fixed input, not something the witness has to certify. Copper on the same
// named net may touch. Through vias are checked against every declared copper
// layer, including inner layers not named by their From/To transition. Pads use
// their circumscribed circle, which can reject a legal route next to a long pad
// but never accepts one that runs into it. Plane-layer regions are ignored as
// solid obstacles (fabrication creates an antipad); plane stitch and return
// paths are reported unsupported rather than assumed clean.
func verifyCrossRoutes(board pcbmodel.Board, selected []pcbrouting.JointCandidate) string {
	need := board.Rules.Clearance
	trackNeed := board.Rules.TrackTrack
	if trackNeed <= 0 {
		trackNeed = need
	}
	var witness []witnessSegment
	var witnessVias []witnessVia
	for _, c := range selected {
		for _, r := range c.Routes {
			pts := compactPoints(r.Points)
			for i := 1; i < len(pts); i++ {
				witness = append(witness, witnessSegment{a: pts[i-1], b: pts[i], width: r.Width, net: r.Net, layer: r.Layer})
			}
		}
		for _, via := range c.Vias {
			witnessVias = append(witnessVias, witnessVia{via: via, demandID: c.DemandID})
		}
	}
	for i, a := range witness {
		for _, b := range witness[i+1:] {
			if a.layer != b.layer || sameNet(a.net, b.net) {
				continue
			}
			if segmentDistance(a.a, a.b, b.a, b.b)+epsilon < trackNeed+(a.width+b.width)/2 {
				return fmt.Sprintf("witness routes on nets %s and %s violate copper clearance", a.net, b.net)
			}
		}
		for _, via := range witnessVias {
			if sameNet(via.via.Net, a.net) || !candidateViaCoversLayer(board, a.layer) {
				continue
			}
			if pointSegmentDistance(via.via.At, a.a, a.b)+epsilon < need+(via.via.Diameter+a.width)/2 {
				return fmt.Sprintf("witness route on net %s violates clearance to witness via %s on net %s", a.net, via.via.ID, via.via.Net)
			}
			if board.Rules.HoleClearance > 0 && via.via.Drill > 0 {
				if pointSegmentDistance(via.via.At, a.a, a.b)+epsilon < board.Rules.HoleClearance+(via.via.Drill+a.width)/2 {
					return fmt.Sprintf("witness route on net %s violates hole clearance to witness via %s", a.net, via.via.ID)
				}
			}
		}
		for _, t := range board.Tracks {
			if t.Layer != a.layer || sameNet(t.Net, a.net) {
				continue
			}
			pts := compactPoints(t.Points)
			for i := 1; i < len(pts); i++ {
				if segmentDistance(a.a, a.b, pts[i-1], pts[i])+epsilon < trackNeed+(a.width+t.Width)/2 {
					return fmt.Sprintf("witness route on net %s violates clearance to existing track %s (%s)", a.net, t.ID, t.Net)
				}
			}
		}
		for _, via := range board.Vias {
			if !viaCoversLayer(board, via.From, via.To, a.layer) || sameNet(via.Net, a.net) {
				continue
			}
			if pointSegmentDistance(via.At, a.a, a.b)+epsilon < need+(via.Diameter+a.width)/2 {
				return fmt.Sprintf("witness route on net %s violates clearance to existing via %s (%s)", a.net, via.ID, via.Net)
			}
			if board.Rules.HoleClearance > 0 && via.Drill > 0 {
				if pointSegmentDistance(via.At, a.a, a.b)+epsilon < board.Rules.HoleClearance+(via.Drill+a.width)/2 {
					return fmt.Sprintf("witness route on net %s violates hole clearance to existing via %s", a.net, via.ID)
				}
			}
		}
		for _, comp := range board.Components {
			for _, pad := range comp.Pads {
				if (pad.Layer != a.layer && !pad.ThroughHole()) || sameNet(pad.Net, a.net) {
					continue
				}
				radius := math.Hypot(pad.Width, pad.Height) / 2
				if pointSegmentDistance(pad.Center, a.a, a.b)+epsilon < need+radius+a.width/2 {
					return fmt.Sprintf("witness route on net %s violates clearance to pad %s (%s)", a.net, pad.Ref(comp.Ref), pad.Net)
				}
				if board.Rules.HoleClearance > 0 && pad.Drill > 0 {
					if pointSegmentDistance(pad.Center, a.a, a.b)+epsilon < board.Rules.HoleClearance+(pad.Drill+a.width)/2 {
						return fmt.Sprintf("witness route on net %s violates hole clearance to pad %s", a.net, pad.Ref(comp.Ref))
					}
				}
			}
		}
		for _, region := range board.Regions {
			if regionIsPlane(board, region) || (region.Layer != a.layer && region.Layer != pcbmodel.LayerMulti) {
				continue
			}
			contours := regionContours(region)
			if region.Kind == "rule" && hasString(region.Rules, "no-wires") {
				margin := a.width/2 + board.Rules.Clearance
				if hasString(region.Rules, "copper-edge") {
					margin = a.width/2 + board.Rules.CopperToEdge
				}
				if segmentRegionDistance(a.a, a.b, contours)+epsilon < margin {
					return fmt.Sprintf("witness route on net %s violates rule region %s", a.net, region.ID)
				}
			}
			if region.Kind == "copper" && !sameNet(region.Net, a.net) {
				if segmentRegionDistance(a.a, a.b, contours)+epsilon < a.width/2+board.Rules.Clearance {
					return fmt.Sprintf("witness route on net %s violates clearance to existing copper region %s (%s)", a.net, region.ID, region.Net)
				}
			}
		}
	}
	for i, a := range witnessVias {
		for _, b := range witnessVias[i+1:] {
			d := distance(a.via.At, b.via.At)
			if d+epsilon < need+(a.via.Diameter+b.via.Diameter)/2 {
				return fmt.Sprintf("witness vias %s and %s violate copper spacing", a.via.ID, b.via.ID)
			}
			if board.Rules.HoleToHole > 0 && a.via.Drill > 0 && b.via.Drill > 0 &&
				d+epsilon < board.Rules.HoleToHole+(a.via.Drill+b.via.Drill)/2 {
				return fmt.Sprintf("witness vias %s and %s violate hole-to-hole clearance", a.via.ID, b.via.ID)
			}
		}
		// A through via crosses every declared copper layer.
		for _, t := range board.Tracks {
			if sameNet(t.Net, a.via.Net) || !candidateViaCoversLayer(board, t.Layer) {
				continue
			}
			pts := compactPoints(t.Points)
			for j := 1; j < len(pts); j++ {
				if pointSegmentDistance(a.via.At, pts[j-1], pts[j])+epsilon < need+(a.via.Diameter+t.Width)/2 {
					return fmt.Sprintf("witness via %s on net %s violates clearance to existing track %s (%s) on layer %d", a.via.ID, a.via.Net, t.ID, t.Net, t.Layer)
				}
				if board.Rules.HoleClearance > 0 && a.via.Drill > 0 {
					if pointSegmentDistance(a.via.At, pts[j-1], pts[j])+epsilon < board.Rules.HoleClearance+(a.via.Drill+t.Width)/2 {
						return fmt.Sprintf("witness via %s violates hole clearance to existing track %s", a.via.ID, t.ID)
					}
				}
			}
		}
		for _, via := range board.Vias {
			// The witness via is a through via spanning the full declared
			// stackup, so it shares at least one layer with every declared
			// existing via.
			d := distance(a.via.At, via.At)
			if !sameNet(a.via.Net, via.Net) && d+epsilon < need+(a.via.Diameter+via.Diameter)/2 {
				return fmt.Sprintf("witness via %s on net %s violates clearance to existing via %s (%s)", a.via.ID, a.via.Net, via.ID, via.Net)
			}
			if !sameNet(a.via.Net, via.Net) && board.Rules.HoleClearance > 0 && a.via.Drill > 0 && via.Drill > 0 &&
				d+epsilon < board.Rules.HoleClearance+(a.via.Drill+via.Drill)/2 {
				return fmt.Sprintf("witness via %s violates hole clearance to existing via %s", a.via.ID, via.ID)
			}
			if board.Rules.HoleToHole > 0 && a.via.Drill > 0 && via.Drill > 0 &&
				d+epsilon < board.Rules.HoleToHole+(a.via.Drill+via.Drill)/2 {
				return fmt.Sprintf("witness via %s violates hole-to-hole clearance to existing via %s", a.via.ID, via.ID)
			}
		}
		for _, comp := range board.Components {
			for _, pad := range comp.Pads {
				if !padInViaPhysicalSpan(board, pad) {
					continue
				}
				radius := math.Hypot(pad.Width, pad.Height) / 2
				d := distance(a.via.At, pad.Center)
				if !sameNet(pad.Net, a.via.Net) {
					if d+epsilon < need+radius+a.via.Diameter/2 {
						return fmt.Sprintf("witness via %s on net %s violates clearance to pad %s (%s)", a.via.ID, a.via.Net, pad.Ref(comp.Ref), pad.Net)
					}
					if board.Rules.HoleClearance > 0 && a.via.Drill > 0 {
						if d+epsilon < board.Rules.HoleClearance+radius+a.via.Drill/2 {
							return fmt.Sprintf("witness via %s violates hole clearance to pad %s", a.via.ID, pad.Ref(comp.Ref))
						}
					}
				}
				if board.Rules.HoleToHole > 0 && a.via.Drill > 0 && pad.Drill > 0 &&
					d+epsilon < board.Rules.HoleToHole+(a.via.Drill+pad.Drill)/2 {
					return fmt.Sprintf("witness via %s violates hole-to-hole clearance to pad %s", a.via.ID, pad.Ref(comp.Ref))
				}
			}
		}
		for _, region := range board.Regions {
			if regionIsPlane(board, region) {
				continue
			}
			if region.Layer != pcbmodel.LayerMulti {
				if _, ok := board.Stackup.Layer(region.Layer); !ok {
					continue
				}
			}
			contours := regionContours(region)
			if region.Kind == "rule" && (hasString(region.Rules, "no-wires") || hasString(region.Rules, "no-vias")) {
				margin := a.via.Diameter/2 + board.Rules.Clearance
				if hasString(region.Rules, "copper-edge") {
					margin = math.Max(margin, a.via.Diameter/2+board.Rules.CopperToEdge)
				}
				if pointRegionDistance(a.via.At, contours)+epsilon < margin {
					return fmt.Sprintf("witness via %s on net %s violates rule region %s", a.via.ID, a.via.Net, region.ID)
				}
			}
			if region.Kind == "copper" && !sameNet(region.Net, a.via.Net) {
				if pointRegionDistance(a.via.At, contours)+epsilon < a.via.Diameter/2+board.Rules.Clearance {
					return fmt.Sprintf("witness via %s on net %s violates clearance to existing copper region %s (%s)", a.via.ID, a.via.Net, region.ID, region.Net)
				}
				if board.Rules.HoleClearance > 0 && a.via.Drill > 0 &&
					pointRegionDistance(a.via.At, contours)+epsilon < a.via.Drill/2+board.Rules.HoleClearance {
					return fmt.Sprintf("witness via %s violates hole clearance to existing copper region %s", a.via.ID, region.ID)
				}
			}
		}
	}
	return ""
}

func candidateViaCoversLayer(board pcbmodel.Board, layer int) bool {
	_, ok := board.Stackup.Layer(layer)
	return ok
}

func padInViaPhysicalSpan(board pcbmodel.Board, pad pcbmodel.Pad) bool {
	if pad.ThroughHole() {
		return true
	}
	_, ok := board.Stackup.Layer(pad.Layer)
	return ok
}

// sameNet treats an empty net name as unknown, never as a match.
func sameNet(a, b string) bool { return a != "" && a == b }

func stackLayerIndex(board pcbmodel.Board, layer int) int {
	for i, l := range board.Stackup.Copper {
		if l.ID == layer {
			return i
		}
	}
	return -1
}

// viaCoversLayer uses the declared physical stackup order, never numeric layer
// IDs (for example 1,15,16,2 is not ascending by ID).
func viaCoversLayer(board pcbmodel.Board, from, to, layer int) bool {
	fi, ti, li := stackLayerIndex(board, from), stackLayerIndex(board, to), stackLayerIndex(board, layer)
	if fi < 0 || ti < 0 || li < 0 {
		return false
	}
	if fi > ti {
		fi, ti = ti, fi
	}
	return li >= fi && li <= ti
}

func padOnLayer(p pcbmodel.Pad, layer int) bool {
	return p.Layer == pcbmodel.LayerMulti || p.Layer == layer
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

func distanceToOutlineBoundary(board pcbmodel.Board, p pcbmodel.Point) float64 {
	best := math.Inf(1)
	for _, edge := range outlineEdges(board) {
		if d := pointSegmentDistance(p, edge[0], edge[1]); d < best {
			best = d
		}
	}
	return best
}

func regionContours(region pcbmodel.Region) [][]pcbmodel.Point {
	if len(region.Contours) > 0 {
		return region.Contours
	}
	if len(region.Points) > 0 {
		return [][]pcbmodel.Point{region.Points}
	}
	return nil
}

func regionIsPlane(board pcbmodel.Board, region pcbmodel.Region) bool {
	if hasString(region.Rules, "plane") {
		return true
	}
	if layer, ok := board.Stackup.Layer(region.Layer); ok && layer.Role == "plane" {
		return true
	}
	return false
}

func hasString(values []string, want string) bool {
	for _, v := range values {
		if v == want {
			return true
		}
	}
	return false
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

func pointRegionDistance(p pcbmodel.Point, contours [][]pcbmodel.Point) float64 {
	if len(contours) == 0 || pointInCompound(p, contours) {
		return 0
	}
	best := math.Inf(1)
	for _, poly := range contours {
		for i, a := range poly {
			b := poly[(i+1)%len(poly)]
			if d := pointSegmentDistance(p, a, b); d < best {
				best = d
			}
		}
	}
	return best
}

func segmentRegionDistance(a, b pcbmodel.Point, contours [][]pcbmodel.Point) float64 {
	if len(contours) == 0 || pointInCompound(a, contours) || pointInCompound(b, contours) {
		return 0
	}
	best := math.Inf(1)
	for _, poly := range contours {
		for i, c := range poly {
			d := poly[(i+1)%len(poly)]
			if dist := segmentDistance(a, b, c, d); dist < best {
				best = dist
			}
		}
	}
	return best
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

func distance(a, b pcbmodel.Point) float64 { return math.Hypot(a[0]-b[0], a[1]-b[1]) }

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
