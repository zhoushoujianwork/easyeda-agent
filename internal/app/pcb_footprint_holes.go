package app

import (
	"fmt"
	"math"
	"sort"
)

// boardFootprintHole is a drill drawn inside a footprint as a fill on the Multi
// (12) or Hole (47) layer, placed on the board. The component API returns pads
// only; `pcb.footprint.holes` reads these fills from the official footprint
// source (#406: TYPE-C-31-M-12's two Ø0.6 mm NPTH pegs are
// `FILL layerId 12 [["CIRCLE", x, y, r]]`, matching its Excellon NPTH file).
// HoleGeometry is absolute board mil and only present when status is
// available; such a fill has no net and is non-plated.
type boardFootprintHole struct {
	ComponentPrimitiveID string           `json:"componentPrimitiveId"`
	Designator           string           `json:"designator"`
	SourceID             string           `json:"sourceId,omitempty"`
	SourceLayer          int              `json:"sourceLayer"`
	Status               string           `json:"status"` // available | unknown
	Reason               string           `json:"reason,omitempty"`
	HoleGeometry         *pcbHoleGeometry `json:"holeGeometry,omitempty"`
}

// pcbFootprintPadTolMil is how far a footprint-source pad, placed by the
// instance transform, may sit from the captured pad of the same number. Live
// residuals are ≤0.05 mil (rotation 0 and -90, 2026-12-03); a wrong rotation
// sense or side mirror moves pads by whole footprint dimensions.
const pcbFootprintPadTolMil = 0.25

type pcbFootprintSourcePad struct {
	Number string
	X, Y   float64
}

type pcbFootprintSource struct {
	Status, Reason, ReasonCode string
	Pads                       []pcbFootprintSourcePad
	Fills                      []map[string]any
}

// parseFootprintHoles places every Multi/Hole-layer footprint fill of the
// `pcb.footprint.holes` result on the board. The transform (bottom side
// mirrored in x, then rotated counter-clockwise, then translated) is accepted
// for a component only when it reproduces every captured pad; otherwise its
// holes stay unknown. problems lists components whose holes cannot be known
// at all (unreadable source or missing record).
func parseFootprintHoles(result map[string]any, comps []boardComp) (holes []boardFootprintHole, problems []string) {
	sources := map[string]pcbFootprintSource{}
	rawFootprints, _ := result["footprints"].([]any)
	for _, raw := range rawFootprints {
		m, _ := raw.(map[string]any)
		key, _ := m["key"].(string)
		if key == "" {
			continue
		}
		src := pcbFootprintSource{}
		src.Status, _ = m["status"].(string)
		src.Reason, _ = m["reason"].(string)
		src.ReasonCode, _ = m["reasonCode"].(string)
		if src.Status == "available" {
			if err := parseFootprintSourceRecord(m, &src); err != nil {
				src.Status, src.Reason, src.ReasonCode = "unknown", err.Error(), "malformed-source"
			}
		}
		sources[key] = src
	}
	byID := make(map[string]boardComp, len(comps))
	for _, c := range comps {
		byID[c.ID] = c
	}
	rawComponents, ok := result["components"].([]any)
	if !ok {
		return nil, []string{"footprint hole inventory has no components array"}
	}
	seen := map[string]bool{}
	for _, raw := range rawComponents {
		m, _ := raw.(map[string]any)
		id, _ := m["primitiveId"].(string)
		designator, _ := m["designator"].(string)
		key, _ := m["footprintKey"].(string)
		seen[id] = true
		src, found := sources[key]
		switch {
		case key == "":
			problems = append(problems, designator+": placed footprint has no uuid/library reference")
			continue
		case !found:
			problems = append(problems, designator+": footprint source missing from the response")
			continue
		case src.Status != "available":
			detail := src.Reason
			if src.ReasonCode != "" {
				detail = src.ReasonCode + ": " + detail
			}
			problems = append(problems, fmt.Sprintf("%s: footprint source unreadable (%s)", designator, detail))
			continue
		case len(src.Fills) == 0:
			continue
		}
		comp, inSnapshot := byID[id]
		reason := ""
		if !inSnapshot {
			reason = "component is not in the captured component inventory"
		} else if designator == "" {
			designator = comp.Designator
		}
		if reason == "" {
			reason = verifyFootprintTransform(comp, src.Pads)
		}
		for _, fill := range src.Fills {
			h := boardFootprintHole{ComponentPrimitiveID: id, Designator: designator, Status: "unknown"}
			h.SourceID, _ = fill["id"].(string)
			if layer, ok := asFloatOK(fill["layer"]); ok {
				h.SourceLayer = int(layer)
			}
			if reason != "" {
				h.Reason = reason
			} else if g, why := footprintFillHole(fill["path"], comp); g != nil {
				h.Status, h.HoleGeometry = "available", g
			} else {
				h.Reason = why
			}
			holes = append(holes, h)
		}
	}
	for _, c := range comps {
		if !seen[c.ID] {
			problems = append(problems, c.Designator+": component absent from the footprint hole inventory")
		}
	}
	sort.SliceStable(holes, func(i, j int) bool {
		if holes[i].Designator != holes[j].Designator {
			return holes[i].Designator < holes[j].Designator
		}
		return holes[i].SourceID < holes[j].SourceID
	})
	return holes, problems
}

func parseFootprintSourceRecord(m map[string]any, src *pcbFootprintSource) error {
	pads, ok := m["pads"].([]any)
	if !ok {
		return fmt.Errorf("footprint source has no pads array")
	}
	for _, raw := range pads {
		p, _ := raw.(map[string]any)
		number, _ := p["number"].(string)
		x, okX := asFloatOK(p["x"])
		y, okY := asFloatOK(p["y"])
		if number == "" || !okX || !okY {
			return fmt.Errorf("footprint source pad lacks number/x/y")
		}
		src.Pads = append(src.Pads, pcbFootprintSourcePad{Number: number, X: x, Y: y})
	}
	fills, ok := m["fills"].([]any)
	if !ok {
		return fmt.Errorf("footprint source has no fills array")
	}
	for _, raw := range fills {
		f, ok := raw.(map[string]any)
		if !ok {
			return fmt.Errorf("footprint source fill is not an object")
		}
		src.Fills = append(src.Fills, f)
	}
	return nil
}

// footprintPlace maps a footprint-local point onto the board for comp.
func footprintPlace(comp boardComp, x, y float64) (float64, float64) {
	if comp.Layer == 2 {
		x = -x
	}
	rx, ry := rotateVec(x, y, comp.Rotation)
	return comp.X + rx, comp.Y + ry
}

// verifyFootprintTransform returns "" when every footprint-source pad lands on
// a captured pad of the same number, else why the placement is unproven.
func verifyFootprintTransform(comp boardComp, sourcePads []pcbFootprintSourcePad) string {
	if comp.Layer != 1 && comp.Layer != 2 {
		return "component side is unknown"
	}
	if !allFinite(comp.X, comp.Y, comp.Rotation) {
		return "component pose is non-finite"
	}
	if len(sourcePads) < 2 {
		return "footprint has fewer than 2 pads to verify its placement"
	}
	if len(sourcePads) != len(comp.Pads) {
		return fmt.Sprintf("footprint source has %d pads, the board instance %d", len(sourcePads), len(comp.Pads))
	}
	used := make([]bool, len(comp.Pads))
	for _, sp := range sourcePads {
		x, y := footprintPlace(comp, sp.X, sp.Y)
		best, bestD := -1, math.Inf(1)
		for i, p := range comp.Pads {
			if used[i] || p.Number != sp.Number {
				continue
			}
			if d := math.Hypot(p.X-x, p.Y-y); d < bestD {
				best, bestD = i, d
			}
		}
		if best < 0 {
			return "the board instance has no pad numbered " + sp.Number
		}
		if bestD > pcbFootprintPadTolMil {
			return fmt.Sprintf("instance transform does not reproduce captured pad %s (off by %s mil)", sp.Number, fmtMil(bestD))
		}
		used[best] = true
	}
	return ""
}

// footprintFillHole reads a single-circle fill path as a round non-plated drill.
func footprintFillHole(path any, comp boardComp) (*pcbHoleGeometry, string) {
	outer, ok := path.([]any)
	if !ok || len(outer) != 1 {
		return nil, "fill path is not a single contour"
	}
	c, ok := outer[0].([]any)
	if !ok || len(c) != 4 || c[0] != "CIRCLE" {
		return nil, "only a CIRCLE fill is read as a drill; other fill shapes are not decoded"
	}
	x, okX := asFloatOK(c[1])
	y, okY := asFloatOK(c[2])
	r, okR := asFloatOK(c[3])
	if !okX || !okY || !okR || !allFinite(x, y, r) || r <= 0 {
		return nil, "CIRCLE fill has a non-finite or non-positive center/radius"
	}
	cx, cy := footprintPlace(comp, x, y)
	plated := false
	return &pcbHoleGeometry{Status: "available", Kind: "ROUND", Units: "mil", Plated: &plated,
		DiameterMil: round4(2 * r), CenterX: round4(cx), CenterY: round4(cy),
		Model: "circle (footprint Multi/Hole-layer fill, non-plated)"}, ""
}
