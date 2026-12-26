package jlcdfm

import (
	"testing"
)

func cleanFR4Board() BoardInput {
	return BoardInput{
		Project:       "clean-demo",
		CopperLayers:  2,
		BoardWidthMM:  40,
		BoardLengthMM: 60,
		OutlineKnown:  true,
		OutlineSource: "polygon",
		PadsKnown:     true,
		LinesKnown:    true,
		ViasKnown:     true,
		SilkKnown:     true,
		Components: []Component{
			{ID: "c1", Designator: "R1", Footprint: "R0603", Layer: 1, PadCount: 2, IsSMD: true},
			{ID: "c2", Designator: "U1", Footprint: "SOIC-8", Layer: 1, PadCount: 8, IsSMD: true},
		},
		Pads: []Pad{
			{ID: "p1", Designator: "R1", Number: "1", Net: "VCC", Layer: 1, X: 10, Y: 10, W: 0.8, H: 0.9, ShapeKind: "RECT"},
			{ID: "p2", Designator: "R1", Number: "2", Net: "SIG", Layer: 1, X: 11.6, Y: 10, W: 0.8, H: 0.9, ShapeKind: "RECT"},
			{ID: "p3", Designator: "U1", Number: "1", Net: "VCC", Layer: 1, X: 20, Y: 20, W: 0.6, H: 1.5, ShapeKind: "RECT"},
			{ID: "p4", Designator: "U1", Number: "2", Net: "SIG", Layer: 1, X: 21.27, Y: 20, W: 0.6, H: 1.5, ShapeKind: "RECT"},
			{ID: "p5", Designator: "J1", Number: "1", Net: "GND", Layer: 12, X: 5, Y: 5, W: 1.8, H: 1.8, ShapeKind: "ELLIPSE", ThroughHole: true, DrillMM: 1.0, DrillKnown: true},
		},
		Tracks: []Track{
			{ID: "t1", Net: "VCC", Layer: 1, X1: 10, Y1: 10, X2: 10, Y2: 20, WidthMM: 0.25},
			{ID: "t1b", Net: "VCC", Layer: 1, X1: 10, Y1: 20, X2: 20, Y2: 20, WidthMM: 0.25},
			{ID: "t2", Net: "SIG", Layer: 1, X1: 11.6, Y1: 10, X2: 21.27, Y2: 10, WidthMM: 0.20},
			{ID: "t2b", Net: "SIG", Layer: 1, X1: 21.27, Y1: 10, X2: 21.27, Y2: 20, WidthMM: 0.20},
		},
		Vias: []Via{
			{ID: "v1", Net: "GND", X: 30, Y: 30, DrillMM: 0.30, DiameterMM: 0.60},
		},
		Silk: []SilkText{
			{ID: "s1", Text: "R1", Layer: 3, X: 10, Y: 12, HeightMM: 1.0, StrokeMM: 0.18, Visible: true},
		},
	}
}

func findItem(t *testing.T, rep Report, id string) CheckItem {
	t.Helper()
	for _, it := range rep.Items {
		if it.ID == id {
			return it
		}
	}
	t.Fatalf("item %q not found in report", id)
	return CheckItem{}
}

func TestCheck_CleanFR4BoardPasses(t *testing.T) {
	rep, err := Check(cleanFR4Board(), Options{
		Material:      "FR4",
		ThicknessMM:   1.6,
		OuterCopperOz: 1.0,
		SMT:           "economy",
	})
	if err != nil {
		t.Fatalf("Check error: %v", err)
	}
	if rep.Verdict != "pass" || !rep.OK {
		t.Fatalf("expected pass, got verdict=%s summary=%+v items=%+v", rep.Verdict, rep.Summary, rep.Items)
	}
}

func TestCheck_TraceWidthSpacingAndRotatedPad(t *testing.T) {
	b := cleanFR4Board()
	// 0.08 mm trace violates 1oz 2-layer FR4 minimum 0.10 mm.
	b.Tracks = []Track{
		{ID: "t_thin", Net: "A", Layer: 1, X1: 0, Y1: 0, X2: 10, Y2: 0, WidthMM: 0.08},
		// Parallel track on net B: centerline y=0.16, widths 0.08 and 0.12 => edge gap = 0.16 - 0.10 = 0.06 mm < 0.10 mm
		{ID: "t_close", Net: "B", Layer: 1, X1: 0, Y1: 0.16, X2: 10, Y2: 0.16, WidthMM: 0.12},
		// Track passing 0.05 mm from rotated rectangular pad p_rot
		{ID: "t_pad", Net: "C", Layer: 1, X1: 20, Y1: 10.65, X2: 24, Y2: 10.65, WidthMM: 0.10},
	}
	b.Pads = []Pad{
		// 2.0 x 1.0 rect rotated 90 deg => vertical half-extent is 1.0 mm, so top edge is at y=11.0 mm, colliding with t_pad at y=10.65
		{ID: "p_rot", Designator: "U2", Number: "1", Net: "D", Layer: 1, X: 22, Y: 10, W: 2.0, H: 1.0, RotationDeg: 90, ShapeKind: "RECT"},
	}

	rep, err := Check(b, Options{Material: "FR4", OuterCopperOz: 1.0})
	if err != nil {
		t.Fatalf("Check error: %v", err)
	}
	if rep.Verdict != "fail" {
		t.Fatalf("expected fail, got %s", rep.Verdict)
	}
	if it := findItem(t, rep, "pcb.trace_width"); it.Status != "fail" || it.ViolationCount != 1 {
		t.Fatalf("expected trace_width fail=1, got %+v", it)
	}
	if it := findItem(t, rep, "pcb.trace_spacing"); it.Status != "fail" || it.ViolationCount != 1 {
		t.Fatalf("expected trace_spacing fail=1, got %+v", it)
	}
	if it := findItem(t, rep, "pcb.pad_to_trace_spacing"); it.Status != "fail" || it.ViolationCount != 1 {
		t.Fatalf("expected pad_to_trace_spacing fail=1, got %+v", it)
	}
}

func TestCheck_CopperTierAndMultilayerRules(t *testing.T) {
	b := cleanFR4Board()
	b.CopperLayers = 4
	b.Tracks = []Track{
		// 0.095 mm passes 4-layer 1oz FR4 (min 0.09 mm), fails 2-layer 1oz FR4 (min 0.10 mm).
		{ID: "t1", Net: "A", Layer: 1, X1: 0, Y1: 0, X2: 10, Y2: 0, WidthMM: 0.095},
	}
	rep4, err := Check(b, Options{Material: "FR4", OuterCopperOz: 1.0, InnerCopperOz: 0.5})
	if err != nil {
		t.Fatalf("Check 4L error: %v", err)
	}
	if it := findItem(t, rep4, "pcb.trace_width"); it.Status != "pass" {
		t.Fatalf("expected 4L 1oz 0.095mm to pass (min 0.09), got %+v", it)
	}
	// Outer copper 3.5 oz is forbidden on >=3-layer FR4 (only 1/2 oz allowed).
	repHeavy, err := Check(b, Options{Material: "FR4", OuterCopperOz: 3.5, InnerCopperOz: 0.5})
	if err != nil {
		t.Fatalf("Check heavy copper error: %v", err)
	}
	if it := findItem(t, repHeavy, "pcb.outer_copper"); it.Status != "fail" {
		t.Fatalf("expected 4L 3.5oz outer copper to fail, got %+v", it)
	}
}

func TestCheck_SMTEconomyViolations(t *testing.T) {
	b := cleanFR4Board()
	b.Components = append(b.Components,
		Component{ID: "c_bot", Designator: "C2", Footprint: "C0201", Layer: 2, PadCount: 2, IsSMD: true},
		Component{ID: "c_bga", Designator: "U9", Footprint: "BGA-16", Layer: 1, PadCount: 16, IsSMD: true, IsBGA: true},
	)
	b.Pads = append(b.Pads,
		Pad{ID: "b1", Designator: "U9", Number: "A1", Net: "N1", Layer: 1, X: 30, Y: 10, W: 0.25, H: 0.25, ShapeKind: "ELLIPSE", IsBGA: true},
		Pad{ID: "b2", Designator: "U9", Number: "A2", Net: "N2", Layer: 1, X: 30.4, Y: 10, W: 0.25, H: 0.25, ShapeKind: "ELLIPSE", IsBGA: true},
	)
	rep, err := Check(b, Options{Material: "FR4", SMT: "economy"})
	if err != nil {
		t.Fatalf("Check error: %v", err)
	}
	if it := findItem(t, rep, "smt.sides"); it.Status != "fail" {
		t.Fatalf("expected smt.sides fail on dual-sided economy SMT, got %+v", it)
	}
	if it := findItem(t, rep, "smt.min_package"); it.Status != "fail" {
		t.Fatalf("expected smt.min_package fail for 0201 on economy SMT, got %+v", it)
	}
	if it := findItem(t, rep, "smt.bga_pitch"); it.Status != "fail" {
		t.Fatalf("expected smt.bga_pitch fail for 0.40mm on economy SMT (min 0.50mm), got %+v", it)
	}
}

func TestCheck_SameNetPadSpacingAndUnknownInventory(t *testing.T) {
	b := cleanFR4Board()
	b.LinesKnown = false
	b.ViasKnown = false
	b.Pads = []Pad{
		{ID: "p1", Designator: "C1", Number: "1", Net: "GND", Layer: 1, X: 0, Y: 0, W: 1.0, H: 1.0, ShapeKind: "RECT"},
		// Edge-to-edge gap = 1.15 - 1.0 = 0.15 mm < 0.20 mm threshold
		{ID: "p2", Designator: "C2", Number: "1", Net: "GND", Layer: 1, X: 1.15, Y: 0, W: 1.0, H: 1.0, ShapeKind: "RECT"},
	}
	rep, err := Check(b, Options{Material: "FR4", SameNetPadSpaceMM: 0.20})
	if err != nil {
		t.Fatalf("Check error: %v", err)
	}
	if it := findItem(t, rep, "pcb.same_net_pad_spacing"); it.Status != "fail" || it.ViolationCount != 1 {
		t.Fatalf("expected same_net_pad_spacing fail=1, got %+v", it)
	}
	if it := findItem(t, rep, "pcb.trace_width"); it.Status != "unknown" {
		t.Fatalf("expected unknown trace_width when LinesKnown=false, got %+v", it)
	}
	if rep.Summary.Unknown == 0 {
		t.Fatalf("expected unknown items to be counted")
	}

	// Without violations, missing inventory must produce verdict="incomplete", never "pass".
	b2 := cleanFR4Board()
	b2.LinesKnown = false
	rep2, err := Check(b2, Options{Material: "FR4"})
	if err != nil {
		t.Fatalf("Check b2 error: %v", err)
	}
	if rep2.Verdict != "incomplete" || rep2.OK {
		t.Fatalf("expected incomplete when copper lines unknown, got verdict=%s ok=%v", rep2.Verdict, rep2.OK)
	}
}

func TestNormalizeEIAPackage(t *testing.T) {
	cases := map[string]string{
		"R0402":       "0402",
		"C0201M":      "0201",
		"0603-W":      "0603",
		"RES-01005":   "01005",
		"SOT-23-5":    "",
		"LQFP-48_7x7": "",
	}
	for in, want := range cases {
		if got := NormalizeEIAPackage(in); got != want {
			t.Errorf("NormalizeEIAPackage(%q) = %q, want %q", in, got, want)
		}
	}
}
