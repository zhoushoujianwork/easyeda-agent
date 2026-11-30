package app

import (
	"math"
	"strings"
	"testing"
)

func gateResult(ratsnest float64, unplaced int, sev ...string) *lsResult {
	r := &lsResult{Metrics: lsMetrics{RatsnestMil: ratsnest, Unplaced: unplaced}}
	for _, s := range sev {
		r.Issues = append(r.Issues, lsIssue{Severity: s, Message: "x"})
	}
	return r
}

// A candidate that adds a P1, a P2 or an unplaced part is never taken, however
// much airwire it saves; one that adds nothing is scored normally.
func TestLayoutSpread_GateRejectsAddedProblems(t *testing.T) {
	base := gateResult(10000, 1, "P1", "P2", "P3")
	cases := []struct {
		name string
		res  *lsResult
		inf  bool
	}{
		{"adds P1", gateResult(100, 1, "P1", "P1", "P2"), true},
		{"adds P2", gateResult(100, 1, "P1", "P2", "P2"), true},
		{"adds unplaced", gateResult(100, 2, "P1", "P2"), true},
		{"adds only P3", gateResult(100, 1, "P1", "P2", "P3", "P3"), false},
		{"removes problems", gateResult(100, 0), false},
	}
	for i, c := range cases {
		s := &spreadSearch{p: &spreadPlan{mains: []spreadMain{{idx: 0}}}, cur: []spreadPose{{0, 0, 0}}, budget: 10, cache: map[string]spreadEval{}, base: spreadCountsOf(base)}
		s.eval = func([]spreadPose) (*lsResult, error) { return c.res, nil }
		e, ok := s.score([]spreadPose{{float64(i + 1), 0, 0}})
		if !ok {
			t.Fatalf("%s: not scored", c.name)
		}
		if math.IsInf(e.score, 1) != c.inf {
			t.Errorf("%s: score %v, want +Inf=%v", c.name, e.score, c.inf)
		}
	}
}

// Rejected counts fresh evaluations the gate refused; a cache hit is not counted again.
func TestLayoutSpread_RejectedCountsFreshEvaluations(t *testing.T) {
	base := gateResult(10000, 0)
	bad, good := gateResult(100, 1), gateResult(100, 0)
	s := &spreadSearch{p: &spreadPlan{mains: []spreadMain{{idx: 0}}}, cur: []spreadPose{{0, 0, 0}}, budget: 10, cache: map[string]spreadEval{}, base: spreadCountsOf(base)}
	s.eval = func(cfg []spreadPose) (*lsResult, error) {
		if cfg[0].x < 3 {
			return bad, nil
		}
		return good, nil
	}
	for _, x := range []float64{1, 2, 1, 3} { // the second 1 is a cache hit
		if _, ok := s.score([]spreadPose{{x, 0, 0}}); !ok {
			t.Fatalf("x=%v not scored", x)
		}
	}
	if s.rejected != 2 || s.used != 3 {
		t.Errorf("rejected = %d, used = %d; want 2 and 3", s.rejected, s.used)
	}
}

// Only mains whose pose changes are posed; an unchanged main keeps its satellites.
func TestLayoutSpread_OnlyMovedMainsArePosed(t *testing.T) {
	s := &spreadSearch{p: &spreadPlan{mains: []spreadMain{{idx: 3}, {idx: 7}, {idx: 9}}},
		cur: []spreadPose{{100, 100, 0}, {200, 200, 90}, {300, 300, 180}}}
	got := s.moved([]spreadPose{{100.004, 100, 0}, {250, 200, 90}, {300, 300, -180}})
	if len(got) != 1 || got[7] != (spreadPose{250, 200, 90}) {
		t.Fatalf("want only main 7 posed, got %+v", got)
	}
}

// The distance limit is measured on the final layout for every satellite with
// one: kept parts included, packer duplicates replaced, unplaced parts left alone.
func TestLayoutSim_LimitIssuesUseOneRuler(t *testing.T) {
	box := func(c apComp, x0, x1 float64) apComp {
		c.hasBBox, c.minX, c.maxX, c.minY, c.maxY = true, x0, x1, -5, 5
		return c
	}
	chip := apComp{designator: "U1", pads: []apPad{{num: "1", net: "3V3", x: 0, y: 0}, {num: "2", net: "VBAT", x: 0, y: 0}}}
	final := []apComp{chip,
		box(apComp{designator: "C1"}, 300, 320), // kept in place, too far
		box(apComp{designator: "C2"}, 40, 60),   // close enough
		box(apComp{designator: "C3"}, 150, 170), // placed by the packer, too far
		box(apComp{designator: "C4"}, 900, 920), // unplaced
		box(apComp{designator: "Y1"}, 120, 140), // crystal, 160 mil limit
	}
	info := apPlanInfo{Owner: map[int]int{1: 0, 2: 0, 3: 0, 4: 0, 5: 0}, Target: map[int]apTarget{
		1: {"1", "3V3", 100}, 2: {"1", "3V3", 100}, 3: {"2", "VBAT", 100}, 4: {"1", "3V3", 100}, 5: {"1", "3V3", 160}}}
	diags := []apDiag{
		{"C3", "placed 150mil from U1.VBAT (limit 100mil) — crowded: too many satellites on U1 right edge"},
		{"C4", "no free slot on U1's right edge within 2000mil of its pin — no closer free slot"},
		{"J1", "board-edge connector — skipped"},
	}
	kept, issues := simLimitIssues(final, info, diags)
	if len(kept) != 2 || kept[0].Designator != "C4" || kept[1].Designator != "J1" {
		t.Errorf("kept diags: %+v", kept)
	}
	got := map[string]lsIssue{}
	for _, is := range issues {
		if is.Severity != "P2" {
			t.Errorf("severity %+v", is)
		}
		got[is.Designator] = is
	}
	if len(issues) != 2 {
		t.Fatalf("want P2 for C1 and C3 only, got %+v", issues)
	}
	if is := got["C1"]; is.Message != "placed 300mil from U1.3V3 (limit 100mil)" || !strings.Contains(is.Fix, "within 100mil of U1 pad 1") {
		t.Errorf("kept part: %+v", is)
	}
	if is := got["C3"]; is.Message != "placed 150mil from U1.VBAT (limit 100mil) — crowded: too many satellites on U1 right edge" || is.Fix != "crowded: too many satellites on U1 right edge" {
		t.Errorf("packer part: %+v", is)
	}
}

func TestLayoutSpread_FootprintMarginReservesSatelliteRing(t *testing.T) {
	const gap = 40.0
	// No satellites: half the chip clearance.
	if got := spreadFootprintMargin(200, 200, 0, 0, gap); got != gap/2 {
		t.Fatalf("no satellites: margin %v, want %v", got, gap/2)
	}
	// Small ring: the area-derived width (above gap/2, below the cap).
	w, h, sat, side := 200.0, 200.0, 40000.0, 80.0
	r := spreadRingWidth(w, h, spreadSatAreaFactor*sat)
	if area := (w+2*r)*(h+2*r) - w*h; math.Abs(area-spreadSatAreaFactor*sat) > 1e-6 {
		t.Fatalf("ring area %v, want %v", area, spreadSatAreaFactor*sat)
	}
	if got := spreadFootprintMargin(w, h, sat, side, gap); math.Abs(got-r) > 1e-9 || r <= gap/2 {
		t.Fatalf("small ring: margin %v, want ring width %v (> gap/2)", got, r)
	}
	// Large ring: capped at spreadRingCapSides rows of the largest satellite.
	want := spreadRingCapSides*side + gap/2
	if got := spreadFootprintMargin(w, h, 400000, side, gap); math.Abs(got-want) > 1e-9 {
		t.Fatalf("large ring: margin %v, want cap %v", got, want)
	}
	// Tiny ring: never below gap/2.
	if got := spreadFootprintMargin(w, h, 1, side, gap); got != gap/2 {
		t.Fatalf("tiny ring: margin %v, want %v", got, gap/2)
	}
}

// Crossings are no hard gate (the search may pass through them) but the answer
// never has more than the current board, unless the current board is a repair.
func TestLayoutSpread_AnswerAddsNoCrossings(t *testing.T) {
	for _, repair := range []bool{false, true} {
		base := gateResult(10000, 0)
		base.Metrics.Crossings = 5
		more := gateResult(100, 0)
		more.Metrics.Crossings = 6
		same := gateResult(500, 0)
		same.Metrics.Crossings = 5
		s := &spreadSearch{p: &spreadPlan{mains: []spreadMain{{idx: 0}}}, cur: []spreadPose{{0, 0, 0}}, budget: 10, cache: map[string]spreadEval{}, base: spreadCountsOf(base), repair: repair}
		s.eval = func(cfg []spreadPose) (*lsResult, error) {
			if cfg[0].x == 1 {
				return more, nil
			}
			return same, nil
		}
		e, _ := s.score([]spreadPose{{1, 0, 0}})
		if math.IsInf(e.score, 1) {
			t.Fatalf("repair=%v: an added crossing must not be a hard gate", repair)
		}
		s.score([]spreadPose{{2, 0, 0}})
		want := 2.0
		if repair {
			want = 1
		}
		if s.pick == nil || s.pick[0].x != want {
			t.Fatalf("repair=%v: pick %v, want x=%v", repair, s.pick, want)
		}
	}
}

// With keepSats a moved main may not land on the satellites of a main that stays;
// without it (or when that main moves too) it may.
func TestLayoutSpread_KeepSatsBlocksStayingSatellites(t *testing.T) {
	p := &spreadPlan{
		board: layoutBBox{MinX: 0, MinY: 0, MaxX: 2000, MaxY: 2000},
		mains: []spreadMain{{idx: 0, w: 100, h: 100}, {idx: 1, w: 100, h: 100}},
		W:     []float64{100, 100}, H: []float64{100, 100},
		sats: [][]spreadBlock{nil, {{box: layoutBBox{MinX: 500, MinY: 500, MaxX: 560, MaxY: 530}}}},
	}
	cur := []spreadPose{{100, 100, 0}, {1500, 1500, 0}}
	onSat := []spreadPose{{530, 515, 0}, {1500, 1500, 0}}
	for _, keep := range []bool{false, true} {
		s := &spreadSearch{p: p, cur: cur, keepSats: keep}
		pl := spreadPlaced{fp: layoutBBox{MinX: 480, MinY: 465, MaxX: 580, MaxY: 565}}
		if got := s.clearsStaying(onSat, 0, pl); got == keep {
			t.Errorf("keepSats=%v: clearsStaying = %v", keep, got)
		}
		both := []spreadPose{{530, 515, 0}, {1200, 1200, 0}} // the owner moves too: its satellites go with it
		if !s.clearsStaying(both, 0, pl) {
			t.Errorf("keepSats=%v: the satellites of a moving main must not block", keep)
		}
	}
}
