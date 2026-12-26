package app

// pcb_check_routing.go — routing-tidiness rules: copper that is electrically
// legal (native DRC passes it) but reads as careless routing. All five are
// advisory (INFO): they are listed and counted, never block --strict.
//
//   short-segment       §4.5 碎线段 — a < 0.5mm piece inside a route that is not a 45° bend
//   long-diagonal       §4.5 长斜线 — a 45° run longer than 3mm (45° is for corners)
//   t-junction          §4.5 T 型分叉 — a track ending on another track's body
//   track-between-pads  §4.5 穿器件 — a track through the middle of a 2-pad SMD part
//   return-via-far      §4.3 回流地孔 — a signal via with no ground via within 1mm
//
// Pure Go over already-fetched primitives; thresholds are in mil (board units).

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

const (
	pcbShortSegMaxMil    = 0.5 * mmToMil  // a mid-route piece shorter than this is a fragment
	pcbLongDiagMinMil    = 3.0 * mmToMil  // a 45° run longer than this is a routed diagonal, not a corner
	pcbBetweenPadsMaxMil = 0.35 * mmToMil // track centre-line this close to the part centre = under the body
	pcbReturnViaMaxMil   = 1.0 * mmToMil  // nearest ground via farther than this = no local return path
)

// trackHeading is the segment's direction folded into [0,180).
func trackHeading(t pcbTrack) float64 {
	a := math.Atan2(t.Y2-t.Y1, t.X2-t.X1) * 180 / math.Pi
	if a < 0 {
		a += 180
	}
	if a >= 180 {
		a -= 180
	}
	return a
}

// headingTurn is the bend between two headings, folded into [0,90].
func headingTurn(a, b float64) float64 {
	d := math.Abs(a - b)
	if d > 90 {
		d = 180 - d
	}
	return d
}

func isDiagonalHeading(h float64) bool {
	return math.Abs(h-45) <= pcbOrthoTolDeg || math.Abs(h-135) <= pcbOrthoTolDeg
}

// ── short-segment ───────────────────────────────────────────────────────────
// A piece shorter than 0.5mm with a track continuing from BOTH ends is a
// fragment left by dragging or a router. Two shapes are legitimate and exempt:
// a segment that ends on a pad or via (an escape stub — it has no track
// neighbour on that end), and a 45° bend (the turn at each end is 45°).
func findShortSegments(tracks []pcbTrack) []pcbCheckFinding {
	var out []pcbCheckFinding
	for i, t := range tracks {
		l := segLen(t)
		if l >= pcbShortSegMaxMil {
			continue
		}
		h := trackHeading(t)
		ends := [2][2]float64{{t.X1, t.Y1}, {t.X2, t.Y2}}
		joined, bend45 := [2]bool{}, [2]bool{}
		for j, o := range tracks {
			if i == j || o.Net != t.Net || o.Layer != t.Layer {
				continue
			}
			for e, p := range ends {
				if math.Hypot(o.X1-p[0], o.Y1-p[1]) <= pcbCoincEps || math.Hypot(o.X2-p[0], o.Y2-p[1]) <= pcbCoincEps {
					joined[e] = true
					if math.Abs(headingTurn(h, trackHeading(o))-45) <= pcbOrthoTolDeg {
						bend45[e] = true
					}
				}
			}
		}
		if !joined[0] || !joined[1] || (bend45[0] && bend45[1]) {
			continue
		}
		out = append(out, pcbCheckFinding{
			Type: "short-segment", Level: "INFO", Net: t.Net, Layer: t.Layer,
			Primitives: []string{t.ID},
			At:         &pcbXY{round2((t.X1 + t.X2) / 2), round2((t.Y1 + t.Y2) / 2)},
			Message: fmt.Sprintf("%.2fmm fragment inside a route — merge it into its neighbours or redraw the corner", l/mmToMil) +
				docRule("4.5", "走线整洁"),
		})
	}
	return out
}

// ── long-diagonal ───────────────────────────────────────────────────────────
// 45° is the corner transition between two orthogonal runs. A 45° segment
// longer than 3mm is a shortest-path diagonal across the board.
func findLongDiagonals(tracks []pcbTrack) []pcbCheckFinding {
	var out []pcbCheckFinding
	for _, t := range tracks {
		l := segLen(t)
		if l <= pcbLongDiagMinMil || !isDiagonalHeading(trackHeading(t)) {
			continue
		}
		out = append(out, pcbCheckFinding{
			Type: "long-diagonal", Level: "INFO", Net: t.Net, Layer: t.Layer,
			Primitives: []string{t.ID}, AngleDeg: round2(trackHeading(t)),
			At: &pcbXY{round2((t.X1 + t.X2) / 2), round2((t.Y1 + t.Y2) / 2)},
			Message: fmt.Sprintf("%.1fmm run at 45° — keep 45° for corners and route the run horizontally/vertically", l/mmToMil) +
				docRule("4.5", "走线整洁"),
		})
	}
	return out
}

// ── t-junction ──────────────────────────────────────────────────────────────
// A track endpoint that lands on the BODY of another same-net track (not on
// its endpoint, a via or a pad) branches the net mid-trace. Branch from a pad
// or a via instead. One finding per junction point.
func findTJunctions(tracks []pcbTrack, vias []pcbViaP, pads []pcbPadP) []pcbCheckFinding {
	var out []pcbCheckFinding
	seen := map[string]bool{}
	for i, t := range tracks {
		for _, p := range [2][2]float64{{t.X1, t.Y1}, {t.X2, t.Y2}} {
			for j, o := range tracks {
				if i == j || o.Net != t.Net || o.Layer != t.Layer {
					continue
				}
				if segPtDist(p[0], p[1], o.X1, o.Y1, o.X2, o.Y2) > pcbCoincEps ||
					math.Hypot(o.X1-p[0], o.Y1-p[1]) <= pcbCoincEps || math.Hypot(o.X2-p[0], o.Y2-p[1]) <= pcbCoincEps {
					continue
				}
				if pointOnViaOrPad(p[0], p[1], t, vias, pads) {
					continue
				}
				key := fmt.Sprintf("%d|%.0f|%.0f", t.Layer, p[0], p[1])
				if seen[key] {
					continue
				}
				seen[key] = true
				out = append(out, pcbCheckFinding{
					Type: "t-junction", Level: "INFO", Net: t.Net, Layer: t.Layer,
					Primitives: []string{t.ID, o.ID}, At: &pcbXY{round2(p[0]), round2(p[1])},
					Message: "track branches off the middle of another track — branch from a pad or a via" +
						docRule("4.5", "走线整洁"),
				})
			}
		}
	}
	return out
}

func pointOnViaOrPad(x, y float64, t pcbTrack, vias []pcbViaP, pads []pcbPadP) bool {
	for _, v := range vias {
		if math.Hypot(v.X-x, v.Y-y) <= math.Max(v.Dia/2, pcbCoincEps) {
			return true
		}
	}
	for _, p := range pads {
		if pcbPadAnchorsPoint(p, x, y, t.Layer, t.Net, t.Width/2) {
			return true
		}
	}
	return false
}

// ── track-between-pads ──────────────────────────────────────────────────────
// A track running through the middle of a 2-pad SMD part (between its pads,
// under the body) on the part's own layer invites solder bridging and makes
// the part impossible to rework cleanly. Tracks that terminate on one of the
// part's pads are that part's own connection and are skipped.
func findTrackBetweenPads(tracks []pcbTrack, pads []pcbPadP) []pcbCheckFinding {
	byRef := map[string][]pcbPadP{}
	for _, p := range pads {
		if d := strings.TrimSpace(p.Designator); d != "" {
			byRef[d] = append(byRef[d], p)
		}
	}
	refs := make([]string, 0, len(byRef))
	for d, ps := range byRef {
		if len(ps) == 2 && ps[0].Layer == ps[1].Layer && (ps[0].Layer == pcbSideTop || ps[0].Layer == pcbSideBottom) {
			refs = append(refs, d)
		}
	}
	sort.Strings(refs)
	var out []pcbCheckFinding
	for _, d := range refs {
		a, b := byRef[d][0], byRef[d][1]
		cx, cy := (a.X+b.X)/2, (a.Y+b.Y)/2
		for _, t := range tracks {
			if t.Layer != a.Layer || segPtDist(cx, cy, t.X1, t.Y1, t.X2, t.Y2) > pcbBetweenPadsMaxMil {
				continue
			}
			if trackEndsOnPad(t, a) || trackEndsOnPad(t, b) {
				continue
			}
			out = append(out, pcbCheckFinding{
				Type: "track-between-pads", Level: "INFO", Net: t.Net, Layer: t.Layer, Designator: d,
				Primitives: []string{t.ID}, At: &pcbXY{round2(cx), round2(cy)},
				Message: fmt.Sprintf("track runs between the two pads of %s — route around the part", d) +
					docRule("4.5", "走线整洁"),
			})
		}
	}
	return out
}

func trackEndsOnPad(t pcbTrack, p pcbPadP) bool {
	r := p.halfExt()
	return math.Hypot(t.X1-p.X, t.Y1-p.Y) <= r || math.Hypot(t.X2-p.X, t.Y2-p.Y) <= r
}

// ── return-via-far ──────────────────────────────────────────────────────────
// A signal changing layers needs its return current to change layers with it.
// A signal via with no ground via within 1mm has no local return path. Ground
// and power-rail vias are not signals and are skipped.
func findReturnViaFar(vias []pcbViaP) []pcbCheckFinding {
	var gnd []pcbViaP
	for _, v := range vias {
		if isGndNetName(v.Net) {
			gnd = append(gnd, v)
		}
	}
	var out []pcbCheckFinding
	for _, v := range vias {
		net := strings.TrimSpace(v.Net)
		if net == "" || isPowerNetName(net) || isGndNetName(net) {
			continue
		}
		nearest := math.Inf(1)
		for _, g := range gnd {
			nearest = math.Min(nearest, math.Hypot(g.X-v.X, g.Y-v.Y))
		}
		if nearest <= pcbReturnViaMaxMil {
			continue
		}
		where := "the board has no ground via"
		evidence := map[string]any{
			"budgetMm": 1.0,
			"viaId":    v.ID,
		}
		if !math.IsInf(nearest, 1) {
			where = fmt.Sprintf("nearest ground via is %.2fmm away", nearest/mmToMil)
			evidence["nearestGndViaMm"] = round2(nearest / mmToMil)
		}
		out = append(out, pcbCheckFinding{
			Type: "return-via-far", Level: "INFO", Category: "return-path", Net: net,
			Primitives: []string{v.ID}, At: &pcbXY{round2(v.X), round2(v.Y)},
			Source: "geometry", Confidence: "high",
			Message: fmt.Sprintf("signal via has no ground via within 1mm (%s) — add a return via beside it", where) +
				docRule("4.3", "回流路径"),
			Suggestion: fmt.Sprintf("在信号过孔 %s (%s, %.0f, %.0f) 1mm 内增加 GND 回流/缝合过孔，保证换层回流路径短而连续；放置前避开焊盘/异网铜并重跑 pcb drc", v.ID, net, v.X, v.Y),
			Evidence:   evidence,
		})
	}
	return out
}
