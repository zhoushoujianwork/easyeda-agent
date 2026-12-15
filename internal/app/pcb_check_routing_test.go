package app

import "testing"

func trk(id, net string, layer int, x1, y1, x2, y2 float64) pcbTrack {
	return pcbTrack{ID: id, Net: net, Layer: layer, X1: x1, Y1: y1, X2: x2, Y2: y2, Width: 6}
}

func findingTypes(fs []pcbCheckFinding) map[string]int {
	out := map[string]int{}
	for _, f := range fs {
		out[f.Type]++
	}
	return out
}

func TestFindShortSegments(t *testing.T) {
	// a ─ jog(10mil, 90° turns) ─ b : the jog is a fragment.
	jog := []pcbTrack{
		trk("a", "N", 1, 0, 0, 100, 0),
		trk("jog", "N", 1, 100, 0, 100, 10),
		trk("b", "N", 1, 100, 10, 200, 10),
	}
	out := findShortSegments(jog)
	if len(out) != 1 || out[0].Primitives[0] != "jog" || out[0].Level != "INFO" {
		t.Fatalf("jog: want one INFO on jog, got %+v", out)
	}

	// A collinear split is a fragment too.
	split := []pcbTrack{
		trk("a", "N", 1, 0, 0, 100, 0),
		trk("mid", "N", 1, 100, 0, 110, 0),
		trk("b", "N", 1, 110, 0, 200, 0),
	}
	if out := findShortSegments(split); len(out) != 1 || out[0].Primitives[0] != "mid" {
		t.Fatalf("collinear split: want one finding on mid, got %+v", out)
	}

	// A short 45° bend between two orthogonal runs is a normal corner.
	bend := []pcbTrack{
		trk("a", "N", 1, 0, 0, 100, 0),
		trk("c", "N", 1, 100, 0, 110, 10),
		trk("b", "N", 1, 110, 10, 110, 100),
	}
	if out := findShortSegments(bend); len(out) != 0 {
		t.Fatalf("45° bend must not be flagged: %+v", out)
	}

	// A short stub that ends on a pad or via has a track on one end only.
	stub := []pcbTrack{
		trk("a", "N", 1, 0, 0, 100, 0),
		trk("s", "N", 1, 100, 0, 100, 10),
	}
	if out := findShortSegments(stub); len(out) != 0 {
		t.Fatalf("escape stub must not be flagged: %+v", out)
	}

	// Other nets and layers do not count as neighbours.
	other := []pcbTrack{
		trk("a", "N", 1, 0, 0, 100, 0),
		trk("jog", "N", 1, 100, 0, 100, 10),
		trk("b", "M", 1, 100, 10, 200, 10),
	}
	if out := findShortSegments(other); len(out) != 0 {
		t.Fatalf("different-net neighbour must not join: %+v", out)
	}
}

func TestFindLongDiagonals(t *testing.T) {
	tracks := []pcbTrack{
		trk("long", "N", 1, 0, 0, 100, 100),   // 141 mil ≈ 3.6mm at 45°
		trk("short", "N", 1, 0, 0, 50, 50),    // 71 mil ≈ 1.8mm
		trk("anti", "N", 1, 0, 100, 100, 0),   // 135°, long
		trk("ortho", "N", 1, 0, 0, 500, 0),    // long but horizontal
		trk("free", "N", 1, 0, 0, 300, 100),   // off-grid: non-orthogonal's job
		trk("edge", "N", 1, 0, 0, 83.5, 83.5), // 118.09 mil, just under 3mm
	}
	out := findLongDiagonals(tracks)
	got := map[string]bool{}
	for _, f := range out {
		got[f.Primitives[0]] = true
	}
	if len(out) != 2 || !got["long"] || !got["anti"] {
		t.Fatalf("want long+anti, got %+v", out)
	}
}

func TestFindTJunctions(t *testing.T) {
	trunk := trk("trunk", "N", 1, 0, 0, 200, 0)
	branch := trk("branch", "N", 1, 100, 0, 100, 100)

	out := findTJunctions([]pcbTrack{trunk, branch}, nil, nil)
	if len(out) != 1 || out[0].At.X != 100 || out[0].At.Y != 0 {
		t.Fatalf("want one junction at (100,0), got %+v", out)
	}

	// Branching from a via or a pad at that point is the intended form.
	via := []pcbViaP{{ID: "v", Net: "N", X: 100, Y: 0, Dia: 24, Hole: 12}}
	if out := findTJunctions([]pcbTrack{trunk, branch}, via, nil); len(out) != 0 {
		t.Fatalf("junction on a via must not be flagged: %+v", out)
	}
	pad := []pcbPadP{{Designator: "R1", Number: "1", Net: "N", Layer: 1, X: 100, Y: 0, W: 30, H: 30}}
	if out := findTJunctions([]pcbTrack{trunk, branch}, nil, pad); len(out) != 0 {
		t.Fatalf("junction on a pad must not be flagged: %+v", out)
	}

	// Meeting at endpoints is a corner; another net or layer is no junction.
	corner := []pcbTrack{trk("a", "N", 1, 0, 0, 100, 0), trk("b", "N", 1, 100, 0, 100, 100)}
	if out := findTJunctions(corner, nil, nil); len(out) != 0 {
		t.Fatalf("corner must not be flagged: %+v", out)
	}
	crossLayer := []pcbTrack{trunk, trk("branch", "N", 2, 100, 0, 100, 100)}
	if out := findTJunctions(crossLayer, nil, nil); len(out) != 0 {
		t.Fatalf("other layer must not be flagged: %+v", out)
	}

	// Two branches leaving the same point report it once.
	two := []pcbTrack{trunk, branch, trk("branch2", "N", 1, 100, 0, 100, -100)}
	if out := findTJunctions(two, nil, nil); len(out) != 1 {
		t.Fatalf("same point must be reported once, got %+v", out)
	}
}

func TestFindTrackBetweenPads(t *testing.T) {
	// R1 is horizontal on top: pads at x=±20, centre at the origin.
	pads := []pcbPadP{
		{Designator: "R1", Number: "1", Net: "A", Layer: 1, X: -20, Y: 0, W: 20, H: 24},
		{Designator: "R1", Number: "2", Net: "B", Layer: 1, X: 20, Y: 0, W: 20, H: 24},
		{Designator: "U1", Number: "1", Net: "A", Layer: 1, X: 300, Y: 0, W: 20, H: 20},
		{Designator: "U1", Number: "2", Net: "B", Layer: 1, X: 320, Y: 0, W: 20, H: 20},
		{Designator: "U1", Number: "3", Net: "C", Layer: 1, X: 340, Y: 0, W: 20, H: 20},
	}
	through := trk("through", "X", 1, 0, -100, 0, 100)
	out := findTrackBetweenPads([]pcbTrack{through}, pads)
	if len(out) != 1 || out[0].Designator != "R1" || out[0].Primitives[0] != "through" {
		t.Fatalf("want one finding on R1/through, got %+v", out)
	}

	for name, tr := range map[string]pcbTrack{
		"other layer":          trk("t", "X", 2, 0, -100, 0, 100),
		"passes beside":        trk("t", "X", 1, -100, 40, 100, 40),
		"own pad connection":   trk("t", "A", 1, -20, 0, -20, 100),
		"through a 3-pad part": trk("t", "X", 1, 320, -100, 320, -40),
	} {
		if out := findTrackBetweenPads([]pcbTrack{tr}, pads); len(out) != 0 {
			t.Errorf("%s must not be flagged: %+v", name, out)
		}
	}

	// Through-hole parts are not judged (their pads are on every layer).
	tht := []pcbPadP{
		{Designator: "J1", Number: "1", Net: "A", Layer: pcbLayerMulti, X: -50, Y: 0, W: 60, H: 60},
		{Designator: "J1", Number: "2", Net: "B", Layer: pcbLayerMulti, X: 50, Y: 0, W: 60, H: 60},
	}
	if out := findTrackBetweenPads([]pcbTrack{through}, tht); len(out) != 0 {
		t.Fatalf("through-hole part must not be flagged: %+v", out)
	}
}

func TestFindReturnViaFar(t *testing.T) {
	vias := []pcbViaP{
		{ID: "near", Net: "SCL", X: 0, Y: 0},
		{ID: "g", Net: "GND", X: 30, Y: 0},     // 0.76mm from near
		{ID: "far", Net: "SDA", X: 500, Y: 0},  // 11.9mm from g
		{ID: "pwr", Net: "+3V3", X: 900, Y: 0}, // power rail — not a signal
		{ID: "agnd", Net: "AGND", X: 1500, Y: 0},
		{ID: "none", Net: "", X: 2000, Y: 0},
	}
	out := findReturnViaFar(vias)
	if len(out) != 1 || out[0].Primitives[0] != "far" || out[0].Net != "SDA" {
		t.Fatalf("want one finding on far, got %+v", out)
	}

	// No ground via anywhere: every signal via is reported, and says why.
	lone := findReturnViaFar([]pcbViaP{{ID: "v", Net: "SCL", X: 0, Y: 0}})
	if len(lone) != 1 {
		t.Fatalf("want one finding with no ground via, got %+v", lone)
	}
}

// The rules are wired into the report: counted in the summary, advisory only.
func TestRoutingRulesInReport(t *testing.T) {
	pads := []pcbPadP{
		{Designator: "R1", Number: "1", Net: "A", Layer: 1, X: 1000, Y: 0, W: 20, H: 24},
		{Designator: "R1", Number: "2", Net: "B", Layer: 1, X: 1040, Y: 0, W: 20, H: 24},
	}
	tracks := []pcbTrack{
		trk("a", "N", 1, 0, 0, 100, 0),
		trk("jog", "N", 1, 100, 0, 100, 10),
		trk("b", "N", 1, 100, 10, 200, 10),
		trk("diag", "N", 1, 200, 10, 400, 210),
		trk("branch", "N", 1, 50, 0, 50, 200),
		trk("through", "N", 1, 1020, -200, 1020, 200),
	}
	vias := []pcbViaP{{ID: "v", Net: "SCL", X: 3000, Y: 3000, Dia: 24, Hole: 12}}
	rep := analyzePcbCheck(pads, tracks, vias, 0)
	s := rep.Summary
	if s.ShortSegments != 1 || s.LongDiagonals != 1 || s.TJunctions != 1 || s.TrackBetweenPads != 1 || s.ReturnViaFar != 1 {
		t.Fatalf("summary counts wrong: %+v (types %v)", s, findingTypes(rep.Findings))
	}
	for _, f := range rep.Findings {
		switch f.Type {
		case "short-segment", "long-diagonal", "t-junction", "track-between-pads", "return-via-far":
			if f.Level != "INFO" {
				t.Errorf("%s must be INFO, got %s", f.Type, f.Level)
			}
		}
	}
}
