package app

import (
	"fmt"
	"math"
)

// filterSafeViaPoints removes grid points that would violate through-via
// clearance to existing pads, tracks/arcs, vias, keep-out regions or the board
// outline. It is deliberately conservative: unknown geometry fails closed.
func filterSafeViaPoints(snap *boardSnapshot, pts [][2]float64, viaDia, clearance, edgeClearance float64) ([][2]float64, error) {
	if snap == nil {
		return nil, fmt.Errorf("safe via plan: board snapshot unavailable")
	}
	if viaDia <= 0 {
		viaDia = 24
	}
	viaR := viaDia / 2
	if clearance <= 0 {
		clearance = 5.98
	}
	if edgeClearance <= 0 {
		edgeClearance = 11.8
	}

	type rect struct{ x, y, w, h, rot float64 }
	var pads []rect
	var bboxes []layoutBBox
	for _, comp := range snap.Components {
		if comp.BBox != nil {
			bboxes = append(bboxes, *comp.BBox)
		}
		for _, p := range comp.Pads {
			w, h := p.W, p.H
			if w <= 0 || h <= 0 {
				// Unknown pad extent: treat as a conservative 40 mil circle.
				w, h = 40, 40
			}
			pads = append(pads, rect{p.X, p.Y, w, h, p.Rotation})
		}
	}

	type seg struct{ x1, y1, x2, y2, hw float64 }
	var tracks []seg
	if snap.Copper != nil {
		parseSeg := func(raw any, what string) (seg, error) {
			m, ok := raw.(map[string]any)
			if !ok {
				return seg{}, fmt.Errorf("safe via plan: %s geometry unreadable", what)
			}
			x1, ok1 := asFloatOK(m["startX"])
			y1, ok2 := asFloatOK(m["startY"])
			x2, ok3 := asFloatOK(m["endX"])
			y2, ok4 := asFloatOK(m["endY"])
			if !ok1 || !ok2 || !ok3 || !ok4 {
				return seg{}, fmt.Errorf("safe via plan: %s geometry incomplete (arc/segment coordinates required)", what)
			}
			w, _ := asFloatOK(m["lineWidth"])
			if w <= 0 {
				w = 6
			}
			return seg{x1, y1, x2, y2, w / 2}, nil
		}
		for _, raw := range snap.Copper.Lines {
			s, err := parseSeg(raw, "track")
			if err != nil {
				return nil, err
			}
			tracks = append(tracks, s)
		}
		for _, raw := range snap.Copper.Arcs {
			s, err := parseSeg(raw, "arc")
			if err != nil {
				return nil, err
			}
			tracks = append(tracks, s)
		}
	}
	type via struct{ x, y, r float64 }
	var vias []via
	if snap.Copper != nil {
		for _, raw := range snap.Copper.Vias {
			m, ok := raw.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("safe via plan: via geometry unreadable")
			}
			x, ok1 := asFloatOK(m["x"])
			y, ok2 := asFloatOK(m["y"])
			if !ok1 || !ok2 {
				return nil, fmt.Errorf("safe via plan: via coordinates unavailable")
			}
			d, _ := asFloatOK(m["diameter"])
			if d <= 0 {
				d = 24
			}
			vias = append(vias, via{x, y, d / 2})
		}
	}
	type region struct{ x0, y0, x1, y1 float64 }
	var keepouts []region
	if snap.Copper != nil {
		for _, raw := range snap.Copper.Regions {
			m, ok := raw.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("safe via plan: region geometry unreadable")
			}
			bb, ok := m["bbox"].(map[string]any)
			if !ok {
				// Some host responses omit bbox while still carrying source/polygon.
				// Fail closed rather than placing vias inside an unmeasured keep-out.
				return nil, fmt.Errorf("safe via plan: keep-out region bbox unavailable")
			}
			x0, ok1 := asFloatOK(bb["minX"])
			y0, ok2 := asFloatOK(bb["minY"])
			x1, ok3 := asFloatOK(bb["maxX"])
			y1, ok4 := asFloatOK(bb["maxY"])
			if !ok1 || !ok2 || !ok3 || !ok4 {
				return nil, fmt.Errorf("safe via plan: keep-out region bbox incomplete")
			}
			keepouts = append(keepouts, region{x0, y0, x1, y1})
		}
	}
	var outline *boardOutline
	if snap.Outline != nil {
		outline = snap.Outline
	} else {
		return nil, fmt.Errorf("safe via plan: board outline unavailable")
	}

	clear := func(x, y float64) bool {
		// Pads (rotated rectangle approximation; conservative for ellipses).
		for _, p := range pads {
			if viaPointRotRectDist(x, y, p.x, p.y, p.w, p.h, p.rot) < viaR+clearance {
				return false
			}
		}
		// Component bodies: keep vias out from under parts / assembly bodies.
		for _, bb := range bboxes {
			dx := math.Max(math.Max(bb.MinX-x, 0), x-bb.MaxX)
			dy := math.Max(math.Max(bb.MinY-y, 0), y-bb.MaxY)
			if math.Hypot(dx, dy) < viaR+10 {
				return false
			}
		}
		// Tracks/arcs (all copper layers: through via spans them all).
		for _, s := range tracks {
			if viaPointSegDist(x, y, s.x1, s.y1, s.x2, s.y2) < viaR+s.hw+clearance {
				return false
			}
		}
		// Existing vias.
		for _, v := range vias {
			if math.Hypot(x-v.x, y-v.y) < viaR+v.r+clearance {
				return false
			}
		}
		// Keep-out / rule regions: avoid their bbox expanded by via radius + clearance.
		for _, k := range keepouts {
			if x >= k.x0-viaR-clearance && x <= k.x1+viaR+clearance &&
				y >= k.y0-viaR-clearance && y <= k.y1+viaR+clearance {
				return false
			}
		}
		// Board outline: copper edge clearance and inside the polygon/bbox.
		need := viaR + edgeClearance
		if len(outline.Points) >= 3 {
			if !viaPointInPolygon(x, y, outline.Points) {
				return false
			}
			for i := range outline.Points {
				a := outline.Points[i]
				b := outline.Points[(i+1)%len(outline.Points)]
				if viaPointSegDist(x, y, a[0], a[1], b[0], b[1]) < need {
					return false
				}
			}
		} else {
			bb := outline.BBox
			if x < bb.MinX+need || x > bb.MaxX-need || y < bb.MinY+need || y > bb.MaxY-need {
				return false
			}
		}
		return true
	}

	safe := make([][2]float64, 0, len(pts))
	for _, p := range pts {
		if clear(p[0], p[1]) {
			safe = append(safe, p)
		}
	}
	return safe, nil
}

func viaPointSegDist(px, py, x1, y1, x2, y2 float64) float64 {
	vx, vy := x2-x1, y2-y1
	wx, wy := px-x1, py-y1
	l2 := vx*vx + vy*vy
	if l2 == 0 {
		return math.Hypot(wx, wy)
	}
	u := (wx*vx + wy*vy) / l2
	if u < 0 {
		u = 0
	} else if u > 1 {
		u = 1
	}
	return math.Hypot(px-(x1+u*vx), py-(y1+u*vy))
}

func viaPointRotRectDist(px, py, cx, cy, w, h, rotDeg float64) float64 {
	ang := rotDeg * math.Pi / 180
	dx, dy := px-cx, py-cy
	x := dx*math.Cos(ang) + dy*math.Sin(ang)
	y := -dx*math.Sin(ang) + dy*math.Cos(ang)
	ddx := math.Max(math.Abs(x)-w/2, 0)
	ddy := math.Max(math.Abs(y)-h/2, 0)
	return math.Hypot(ddx, ddy)
}

func viaPointInPolygon(x, y float64, pts [][2]float64) bool {
	inside := false
	for i, j := 0, len(pts)-1; i < len(pts); j, i = i, i+1 {
		xi, yi := pts[i][0], pts[i][1]
		xj, yj := pts[j][0], pts[j][1]
		if (yi > y) != (yj > y) && x < (xj-xi)*(y-yi)/(yj-yi)+xi {
			inside = !inside
		}
	}
	return inside
}
