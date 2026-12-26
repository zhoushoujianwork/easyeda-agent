package app

import (
	"fmt"
	"math"
	"strings"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbmodel"
)

// pcb_pad_geometry.go — derived, unit-labelled pad facts for `pcb dump` and the
// offline route solver (#309). Raw connector fields stay authoritative; these
// projections are recomputed from them and never assume a missing value is 0.

// pcbHoleGeometry is one pad drill in absolute board mil.
//
// The host has reported the drill tuple in 10 mil and, since 2026-12-10, in
// mil; pcbmodel.DrillTupleMil decides the unit per pad from its copper size.
// Hole offsets have no verified unit, so only an offset that is 0 up to noise
// (|v| <= pcbHoleOffsetNoise) yields an exact position. Hole rotation has been
// read in radians (a vertical USB-C slot reported exactly π/2) and, since
// 2026-12-10, in degrees (the same slot reports 90); it is accepted only at
// whole quarter turns in either unit, which never coincide except at 0.
// SLOT length is the overall (outer) length, as for an OVAL pad: the USB-C
// shell slot is 0.8 × 1.5 mm, and the same footprint's Excellon slot is a
// 0.8 mm drill whose end points are 0.70 mm apart (#404). The drill is the
// stadium of spine length - diameter.
type pcbHoleGeometry struct {
	Status      string  `json:"status"` // available | unknown
	Reason      string  `json:"reason,omitempty"`
	Kind        string  `json:"kind,omitempty"` // ROUND | SLOT
	Units       string  `json:"units"`
	Plated      *bool   `json:"plated,omitempty"`
	DiameterMil float64 `json:"diameterMil,omitempty"`
	LengthMil   float64 `json:"lengthMil,omitempty"`
	CenterX     float64 `json:"centerX,omitempty"`
	CenterY     float64 `json:"centerY,omitempty"`
	RotationDeg float64 `json:"rotationDeg,omitempty"` // absolute: pad rotation + hole rotation
	Model       string  `json:"model,omitempty"`
}

// pcbHoleOffsetNoise is the largest hole offset still read as 0: 0.01 mil if
// the unit is mil, 0.39 mil even if it were mm — below any clearance rule.
// Footprints carry export noise: the TYPE-C-31-M-12 shell slots read ±0.0007
// (2026-11) and ±0.003–0.007 (2026-12-10, padOffsetX/Y in the footprint
// source), and that board's Excellon slots sit within 0.0013 mm of the pad
// centres.
const pcbHoleOffsetNoise = 1e-2

// pcbHoleRotationDeg converts a hole rotation to degrees when it is a whole
// quarter turn in radians (k·π/2) or in degrees (k·90). Any other value has no
// verified unit and is rejected.
func pcbHoleRotationDeg(r float64) (float64, bool) {
	if !allFinite(r) {
		return 0, false
	}
	if k := math.Round(r / (math.Pi / 2)); math.Abs(r-k*math.Pi/2) <= 1e-6 {
		return normalizeDeg(k * 90), true
	}
	if k := math.Round(r / 90); math.Abs(r-k*90) <= 1e-6 {
		return normalizeDeg(k * 90), true
	}
	return 0, false
}

// pcbPadHoleGeometry derives the drill shape of p, or nil when the pad has no
// hole. Any missing or unverifiable input yields Status "unknown" with a reason.
// Only MULTI-layer (through-hole) pads are drilled: the host keeps a default
// hole tuple on single-layer SMD pads (#406: 16P USB-C A1B12 on TOP reports
// ROUND 14.17 mil) that never reaches the Excellon file, so it is not a drill.
func pcbPadHoleGeometry(p boardPad) *pcbHoleGeometry {
	if netPathCopperLayer(p.Layer) {
		return nil
	}
	if p.Hole == nil {
		if state, declared := p.Availability["hole"]; declared && state != "available" || p.CaptureErrors["hole"] != nil {
			return &pcbHoleGeometry{Status: "unknown", Units: "mil", Reason: "hole capture failed"}
		}
		return nil
	}
	g := &pcbHoleGeometry{Status: "unknown", Units: "mil", Plated: p.Metallization}
	tuple, ok := p.Hole.([]any)
	if !ok || len(tuple) < 2 {
		g.Reason = "hole tuple is malformed"
		return g
	}
	kind, _ := tuple[0].(string)
	g.Kind = strings.ToUpper(strings.TrimSpace(kind))
	d, ok := netPathOptionalFinite(tuple[1])
	if !ok || d <= 0 {
		g.Reason = "hole diameter is missing or not positive"
		return g
	}
	diameterMil, ok := pcbmodel.DrillTupleMil(d, pcbPadMinCopperMil(p))
	if !ok {
		g.Reason = fmt.Sprintf("hole size %v has no unit consistent with the pad copper (10 mil or mil)", d)
		return g
	}
	unit := diameterMil / d
	g.DiameterMil = round4(diameterMil)
	switch g.Kind {
	case "ROUND":
		g.Model = "circle"
	case "SLOT":
		if len(tuple) < 3 {
			g.Reason = "SLOT hole length is missing"
			return g
		}
		l, ok := netPathOptionalFinite(tuple[2])
		if !ok || l <= 0 {
			g.Reason = "SLOT hole length is not positive"
			return g
		}
		g.LengthMil = round4(l * unit)
		g.Model = "stadium: spine = max(0, lengthMil - diameterMil), radius = diameterMil/2"
	default:
		g.Reason = fmt.Sprintf("hole type %q is unsupported", kind)
		return g
	}
	if !allFinite(p.X, p.Y, p.Rotation) {
		g.Reason = "pad pose is unknown"
		return g
	}
	for _, field := range []string{"holeOffsetX", "holeOffsetY"} {
		v := p.HoleOffsetX
		if field == "holeOffsetY" {
			v = p.HoleOffsetY
		}
		if v == nil || p.Availability[field] != "" && p.Availability[field] != "available" {
			g.Reason = field + " was not captured (connector predates hole placement capture; re-dump)"
			return g
		}
		if math.Abs(*v) > pcbHoleOffsetNoise {
			g.Reason = field + " is nonzero and its unit is unverified"
			return g
		}
	}
	g.CenterX, g.CenterY = p.X, p.Y
	g.RotationDeg = p.Rotation
	if g.Kind == "SLOT" {
		if p.HoleRotation == nil || p.Availability["holeRotation"] != "" && p.Availability["holeRotation"] != "available" {
			g.Reason = "holeRotation was not captured (connector predates hole placement capture; re-dump)"
			return g
		}
		holeDeg, ok := pcbHoleRotationDeg(*p.HoleRotation)
		if !ok {
			g.Reason = fmt.Sprintf("holeRotation %v is not a quarter turn in radians or degrees; its unit is unverified", *p.HoleRotation)
			return g
		}
		g.RotationDeg = normalizeDeg(p.Rotation + holeDeg)
	}
	g.Status = "available"
	return g
}

// segmentGap is the distance from segment a–z to the drill wall (0 if they
// intersect). Only valid when Status is "available".
func (g pcbHoleGeometry) segmentGap(a, z [2]float64) float64 {
	r := g.DiameterMil / 2
	if g.Kind != "SLOT" {
		return math.Max(0, segPtDist(g.CenterX, g.CenterY, a[0], a[1], z[0], z[1])-r)
	}
	// A length below the diameter cannot be a stadium along this axis; the
	// circle of the diameter still contains it.
	hx, hy := rotateVec(math.Max(0, g.LengthMil-g.DiameterMil)/2, 0, g.RotationDeg)
	return math.Max(0, segSegDist(a[0], a[1], z[0], z[1], g.CenterX-hx, g.CenterY-hy, g.CenterX+hx, g.CenterY+hy)-r)
}

// enrichPolygonPadExtent fills a POLYGON pad's missing width/height with the
// centered envelope of its exact contour and records the exact bbox, so
// external consumers never see an empty size for a measurable pad.
func enrichPolygonPadExtent(p *boardPad) {
	parsed := pcbPadP{X: p.X, Y: p.Y}
	if err := parseNetPathPadShape(map[string]any{"shape": p.Shape, "specialPad": p.SpecialPad}, &parsed, "pad"); err != nil ||
		parsed.Shape != "POLYGON" || !parsed.exactClearanceKnown() || !allFinite(p.X, p.Y) {
		return
	}
	bb := layoutBBox{MinX: math.Inf(1), MinY: math.Inf(1), MaxX: math.Inf(-1), MaxY: math.Inf(-1)}
	for _, contour := range parsed.Contours {
		for _, pt := range contour {
			bb.MinX, bb.MinY = math.Min(bb.MinX, pt[0]), math.Min(bb.MinY, pt[1])
			bb.MaxX, bb.MaxY = math.Max(bb.MaxX, pt[0]), math.Max(bb.MaxY, pt[1])
		}
	}
	p.ShapeBBox = &bb
	if p.W <= 0 || p.H <= 0 {
		p.W, p.H = round4(parsed.W), round4(parsed.H)
		p.ExtentSource = "polygon-centered-envelope"
	}
}

// pcbPadMinCopperMil is the smaller copper extent of p in mil, or 0 when the
// pad size was not captured.
func pcbPadMinCopperMil(p boardPad) float64 {
	if p.W > 0 && p.H > 0 {
		return math.Min(p.W, p.H)
	}
	return 0
}
