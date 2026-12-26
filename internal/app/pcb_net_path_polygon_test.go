package app

import (
	"strings"
	"testing"
)

// netPathPolygonPad parses an L-shaped straight-edged POLYGON pad (absolute
// board mil) whose origin (0,0) lies outside its copper, like the TYPE-C shell
// and power pads in the Blue Pill trial (#473).
func netPathPolygonPad(t *testing.T, source []any) pcbPadP {
	t.Helper()
	p := pcbPadP{ID: "p-poly", Designator: "J1", Number: "A4B9", Net: "VBUS", Layer: 1, X: 0, Y: 0}
	if err := parseNetPathPadShape(map[string]any{"shape": []any{"POLYGON", source}}, &p, "J1.A4B9"); err != nil {
		t.Fatal(err)
	}
	return p
}

// L shape: (10,0)-(30,0)-(30,30)-(20,30)-(20,10)-(10,10).
var netPathLPolygon = []any{10.0, 0.0, "L", 30.0, 0.0, 30.0, 30.0, 20.0, 30.0, 20.0, 10.0, 10.0, 10.0}

func TestAnalyzePcbNetPath_PolygonPadContact(t *testing.T) {
	poly := netPathPolygonPad(t, netPathLPolygon)
	if !poly.exactClearanceKnown() || poly.ShapeIssue != "" {
		t.Fatalf("straight-edged polygon should be exact: %+v", poly)
	}
	pads := []pcbPadP{poly, netPathRectPad("p-u", "U1", "1", "VBUS", 1, 100, 25, 10, 10)}
	// Track lands on the upper arm of the L, far from the pad origin.
	tracks := []pcbTrack{{ID: "t1", Net: "VBUS", Layer: 1, X1: 25, Y1: 25, X2: 100, Y2: 25, Width: 6}}
	rep, err := analyzePcbNetPath(pads, tracks, nil, nil, pcbNetPathOptions{From: "J1.A4B9", To: "U1.1"})
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Connected {
		t.Fatalf("track entering the polygon must connect: %+v", rep)
	}
}

func TestAnalyzePcbNetPath_PolygonPadNotchIsNotContact(t *testing.T) {
	pads := []pcbPadP{netPathPolygonPad(t, netPathLPolygon), netPathRectPad("p-u", "U1", "1", "VBUS", 1, 100, 25, 10, 10)}
	// The track ends in the L's notch (x<20, y>10): inside the bbox, 5 mil
	// from the nearest copper edge, half width 2 → no contact.
	tracks := []pcbTrack{{ID: "t1", Net: "VBUS", Layer: 1, X1: 13, Y1: 20, X2: 13, Y2: 60, Width: 4},
		{ID: "t2", Net: "VBUS", Layer: 1, X1: 13, Y1: 60, X2: 100, Y2: 60, Width: 4},
		{ID: "t3", Net: "VBUS", Layer: 1, X1: 100, Y1: 60, X2: 100, Y2: 25, Width: 4}}
	rep, err := analyzePcbNetPath(pads, tracks, nil, nil, pcbNetPathOptions{From: "J1.A4B9", To: "U1.1"})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Connected {
		t.Fatalf("a track in the notch must not be counted as touching: %+v", rep)
	}
}

func TestAnalyzePcbNetPath_ArcPolygonPadStaysUnknown(t *testing.T) {
	poly := netPathPolygonPad(t, []any{10.0, 0.0, "ARC", 90.0, 30.0, 0.0, "L", 10.0, 10.0})
	if poly.exactClearanceKnown() || !strings.Contains(poly.ShapeIssue, "POLYGON pad geometry is not supported") {
		t.Fatalf("arc polygon must stay unknown: %+v", poly)
	}
	pads := []pcbPadP{poly, netPathRectPad("p-u", "U1", "1", "VBUS", 1, 100, 25, 10, 10)}
	_, err := analyzePcbNetPath(pads, nil, nil, nil, pcbNetPathOptions{From: "J1.A4B9", To: "U1.1"})
	if err == nil || !strings.Contains(err.Error(), "unsupported copper geometry") {
		t.Fatalf("want unsupported geometry error, got %v", err)
	}
}

func TestPadsTouch_PolygonAgainstInscribedCircle(t *testing.T) {
	poly := pcbNetPathNode{kind: "pad", shape: "POLYGON", contours: [][][2]float64{{{10, 0}, {30, 0}, {30, 30}, {20, 30}, {20, 10}, {10, 10}}}}
	onArm := pcbNetPathNode{kind: "pad", shape: "RECT", x: 25, y: 35, w: 10, h: 10}
	inNotch := pcbNetPathNode{kind: "pad", shape: "RECT", x: 12, y: 22, w: 4, h: 4}
	if !padsTouch(poly, onArm) || !padsTouch(onArm, poly) {
		t.Fatal("rect overlapping the polygon arm should touch")
	}
	if padsTouch(poly, inNotch) {
		t.Fatal("rect inside the notch must not touch")
	}
	if padsTouch(poly, poly) {
		t.Fatal("polygon↔polygon contact is not proven")
	}
}
