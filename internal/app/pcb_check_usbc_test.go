package app

import (
	"encoding/json"
	"math"
	"os"
	"strings"
	"testing"
)

// loadUSBCComponentsResult wraps the live TYPE-C-31-M-12 readback
// (testdata/pcb_polygon_pad) as a pcb.components.list result.
func loadUSBCComponentsResult(t *testing.T, extraPads ...map[string]any) map[string]any {
	t.Helper()
	data, err := os.ReadFile("testdata/pcb_polygon_pad/usb-c-component.json")
	if err != nil {
		t.Fatal(err)
	}
	var comp map[string]any
	if err := json.Unmarshal(data, &comp); err != nil {
		t.Fatal(err)
	}
	// The 2026-09 capture predates per-pad rotation; these pads are unrotated.
	for _, raw := range comp["pads"].([]any) {
		if pad := raw.(map[string]any); pad["rotation"] == nil {
			pad["rotation"] = 0.0
		}
	}
	for _, p := range extraPads {
		p["rotation"] = 0.0
		comp["pads"] = append(comp["pads"].([]any), p)
	}
	return map[string]any{"components": []any{comp}}
}

// #404 ②: the 16P USB-C's four straight-edged POLYGON pads are exact copper
// for pcb check (contact and clearance), so they leave the unsupported list
// and coverage can be complete. net-path consumers keep them unsupported.
func TestPcbCheckCoversStraightPolygonUSBCPads(t *testing.T) {
	result := loadUSBCComponentsResult(t)
	cov := pcbReadbackCoverageFor(result, false, true)
	if !cov.Complete || cov.TotalPads != 16 || cov.KnownGeometryPads != 16 || cov.UnsupportedGeometryPads != 0 || len(cov.UnverifiedPads) != 0 {
		t.Fatalf("pcb check coverage = %+v", cov)
	}
	if generic := pcbReadbackCoverage(result, false); generic.Complete || generic.UnsupportedGeometryPads != 4 {
		t.Fatalf("pad-contact consumers outside pcb check must stay fail-closed: %+v", generic)
	}

	// An ARC-edged polygon is still reported, with its reason.
	arc := map[string]any{"primitiveId": "usb-j1-arc", "padNumber": "X1", "net": "GND", "layer": 1, "x": 1800.0, "y": -900.0,
		"shape": []any{"POLYGON", []any{1795.0, -905.0, "ARC", 90.0, 1805.0, -905.0, "L", 1805.0, -895.0, 1795.0, -895.0, 1795.0, -905.0}}, "specialPad": []any{}}
	withArc := pcbReadbackCoverageFor(loadUSBCComponentsResult(t, arc), false, true)
	if withArc.Complete || withArc.UnsupportedGeometryPads != 1 || len(withArc.UnverifiedPads) != 1 ||
		withArc.UnverifiedPads[0].PadNumber != "X1" || !strings.Contains(withArc.UnverifiedPads[0].Reason, "ARC is unsupported") {
		t.Fatalf("ARC polygon must stay unsupported: %+v", withArc)
	}
	// A POLYGON without a source is still a malformed (unknown) pad.
	missing := map[string]any{"primitiveId": "usb-j1-missing", "padNumber": "X2", "net": "GND", "layer": 1, "x": 1800.0, "y": -950.0,
		"shape": []any{"POLYGON", nil}, "specialPad": []any{}}
	if c := pcbReadbackCoverageFor(loadUSBCComponentsResult(t, missing), false, true); c.Complete || c.UnknownGeometryPads != 1 {
		t.Fatalf("missing POLYGON source must be unknown: %+v", c)
	}

	pads := (&boardSnapshot{Components: parseBoardComponents(result)}).toCheckPads()
	// A4B9 spans x 1700.03..1723.66, y -712.40..-661.22 around origin
	// (1711.8,-686.8). (1701,-712) is inside the contour near its corner,
	// outside the legacy centered-envelope ellipse the check used before.
	tracks := []pcbTrack{
		{ID: "vbus", Net: "USB_VBUS", Layer: 1, X1: 1701, Y1: -712, X2: 1701, Y2: -760, Width: 8},
		{ID: "vbus2", Net: "USB_VBUS", Layer: 1, X1: 1701, Y1: -760, X2: 1906, Y2: -760, Width: 8},
		{ID: "vbus3", Net: "USB_VBUS", Layer: 1, X1: 1906, Y1: -760, X2: 1906, Y2: -711, Width: 8}, // B4A9 corner
	}
	rep := analyzePcbCheck(pads, tracks, nil, 0)
	for _, f := range rep.Findings {
		if f.Type == "dangling-end" {
			t.Fatalf("track ends inside POLYGON pad copper must anchor: %+v", f)
		}
	}
	for _, l := range rep.Limitations {
		if strings.Contains(l, "POLYGON") {
			t.Fatalf("straight POLYGON pads must not be listed as unsupported: %q", l)
		}
	}
	// An end whose track copper (4 mil half-width) misses the contour dangles.
	tracks[0].Y1, tracks[0].Y2 = -720, -760
	rep = analyzePcbCheck(pads, tracks, nil, 0)
	if rep.Summary.DanglingEnds != 1 {
		t.Fatalf("end 7.6 mil outside A4B9 must dangle: %+v", rep.Findings)
	}
}

// #404 ③: the SLOT tuple length is the overall length. The live USB-C slot
// ["SLOT", 3.1496, 5.9055] is 0.8 × 1.5 mm, i.e. an Excellon slot of a 0.8 mm
// drill whose end points are 0.70 mm apart. Reading the length as the spine
// made the drill 15.75 mil longer at each end: an 8 mil track 18.62 mil from
// the drill end (native DRC: pass) read 2.87 mil against a 6.93 mil rule.
func TestHoleToTrackRotatedPlatedSlotUsesOverallLength(t *testing.T) {
	plated := true
	zero := 0.0
	quarter := math.Pi / 2
	const cx, cy = 1000.0, 500.0
	raw := boardPad{ID: "sh", Number: "1", Net: "GND", Layer: pcbLayerMulti, X: cx, Y: cy, Rotation: 180,
		Shape: []any{"OVAL", 47.2, 78.7}, Hole: []any{"SLOT", 3.1496, 5.9055}, Metallization: &plated,
		HoleOffsetX: &zero, HoleOffsetY: &zero, HoleRotation: &quarter}
	h := pcbPadHoleGeometry(raw)
	if h == nil || h.Status != "available" || h.RotationDeg != 270 {
		t.Fatalf("slot geometry = %+v", h)
	}
	// Excellon cross-check: drill 0.8 mm, end points 0.70 mm apart.
	if spine := h.LengthMil - h.DiameterMil; math.Abs(spine*0.0254-0.70) > 1e-3 || math.Abs(h.DiameterMil*0.0254-0.8) > 1e-3 {
		t.Fatalf("slot = %.4f mil drill, %.4f mil end-point span", h.DiameterMil, spine)
	}
	end := (h.LengthMil-h.DiameterMil)/2 + h.DiameterMil/2 // drill wall on the slot axis
	pad := pcbPadP{Designator: "J1", Number: "1", Net: "GND", Layer: pcbLayerMulti, X: cx, Y: cy, Hole: h}
	track := func(gap float64) pcbTrack {
		y := cy - end - gap - 4 // 8 mil track below the vertical slot's end
		return pcbTrack{ID: "cc1", Net: "CC1", Layer: 1, X1: cx - 100, Y1: y, X2: cx + 100, Y2: y, Width: 8}
	}
	ok := track(18.62)
	if d := h.segmentGap([2]float64{ok.X1, ok.Y1}, [2]float64{ok.X2, ok.Y2}) - ok.Width/2; math.Abs(d-18.62) > 1e-6 {
		t.Fatalf("hole-to-track gap = %.4f, want 18.62", d)
	}
	if out, limits := findHoleToTrackViolations([]pcbTrack{ok}, []pcbPadP{pad}, 6.93); len(out) != 0 || len(limits) != 0 {
		t.Fatalf("legal 18.62 mil track must pass: %+v %v", out, limits)
	}
	bad := track(5)
	out, _ := findHoleToTrackViolations([]pcbTrack{bad}, []pcbPadP{pad}, 6.93)
	if len(out) != 1 || !strings.Contains(out[0].Message, "runs 5.0mil") {
		t.Fatalf("5 mil track under the 6.93 mil rule must be reported: %+v", out)
	}
	// Beside the slot the length plays no part: the side wall is diameter/2.
	side := pcbTrack{ID: "cc1", Net: "CC1", Layer: 1, X1: cx + h.DiameterMil/2 + 5 + 4, Y1: cy - 20, X2: cx + h.DiameterMil/2 + 5 + 4, Y2: cy + 20, Width: 8}
	if out, _ := findHoleToTrackViolations([]pcbTrack{side}, []pcbPadP{pad}, 6.93); len(out) != 1 || !strings.Contains(out[0].Message, "runs 5.0mil") {
		t.Fatalf("side clearance = %+v", out)
	}
	// A length below the diameter falls back to the drill circle.
	short := pcbHoleGeometry{Status: "available", Kind: "SLOT", DiameterMil: 30, LengthMil: 20, CenterX: 0, CenterY: 0, RotationDeg: 0}
	if g := short.segmentGap([2]float64{25, -10}, [2]float64{25, 10}); math.Abs(g-10) > 1e-9 {
		t.Fatalf("short slot gap = %v, want 10", g)
	}
}
