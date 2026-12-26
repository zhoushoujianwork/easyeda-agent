package app

import "testing"

func TestFilterSafeViaPointsClearsCopperOutlineAndKeepouts(t *testing.T) {
	bb := layoutBBox{MinX: 0, MinY: 0, MaxX: 200, MaxY: 200}
	snap := &boardSnapshot{
		Outline: &boardOutline{BBox: bb, Source: "bbox", Format: "fixture"},
		Rules:   &boardRules{ClearanceMil: 6, CopperToEdgeMil: 11.8},
		Components: []boardComp{{
			ID: "c1", Designator: "C1", BBox: &layoutBBox{MinX: 8, MinY: 8, MaxX: 32, MaxY: 32},
			Pads: []boardPad{{ID: "p1", Number: "1", Net: "GND", Layer: 1, X: 20, Y: 20, W: 20, H: 20}},
		}},
		Copper: &boardCopperSnapshot{
			Lines:   []any{map[string]any{"primitiveId": "l1", "net": "SIG", "startX": 0.0, "startY": 100.0, "endX": 200.0, "endY": 100.0, "lineWidth": 10.0}},
			Vias:    []any{map[string]any{"primitiveId": "v1", "net": "GND", "x": 160.0, "y": 30.0, "diameter": 24.0}},
			Regions: []any{map[string]any{"primitiveId": "r1", "bbox": map[string]any{"minX": 60.0, "minY": 60.0, "maxX": 80.0, "maxY": 80.0}}},
		},
	}
	pts := [][2]float64{
		{5, 5},     // too close to outline
		{20, 20},   // on pad
		{120, 100}, // on track
		{160, 30},  // existing via
		{70, 70},   // inside keepout
		{45, 45},   // inside expanded keepout
		{120, 40},  // safe
		{150, 150}, // safe
		{30, 150},  // safe
	}
	safe, err := filterSafeViaPoints(snap, pts, 24, 6, 11.8)
	if err != nil {
		t.Fatal(err)
	}
	want := map[[2]float64]bool{{120, 40}: true, {150, 150}: true, {30, 150}: true}
	if len(safe) != len(want) {
		t.Fatalf("safe=%v want %v", safe, want)
	}
	for _, p := range safe {
		if !want[p] {
			t.Fatalf("unexpected unsafe point kept: %v", p)
		}
	}
}

func TestFilterSafeViaPointsFailsClosedOnUnknownArcGeometry(t *testing.T) {
	snap := &boardSnapshot{
		Outline: &boardOutline{BBox: layoutBBox{MinX: 0, MinY: 0, MaxX: 100, MaxY: 100}, Source: "bbox"},
		Copper:  &boardCopperSnapshot{Arcs: []any{map[string]any{"primitiveId": "a1"}}},
	}
	if _, err := filterSafeViaPoints(snap, [][2]float64{{50, 50}}, 24, 6, 11.8); err == nil {
		t.Fatal("unknown arc geometry must fail closed")
	}
}
