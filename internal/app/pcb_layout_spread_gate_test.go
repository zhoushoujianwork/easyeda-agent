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

// The probe pass ends when its first tries after the seeds all lose parts, and
// carries on when one of them does not.
func TestLayoutSpread_ProbeStopsWhenEveryTryLosesParts(t *testing.T) {
	base := gateResult(10000, 0)
	for _, keepsOne := range []bool{false, true} {
		s := &spreadSearch{p: &spreadPlan{mains: []spreadMain{{idx: 0}}}, cur: []spreadPose{{0, 0, 0}}, budget: 20, used: 1,
			cache: map[string]spreadEval{}, base: spreadCountsOf(base), mode: spreadModeProbe, probeFrom: 1}
		s.eval = func(cfg []spreadPose) (*lsResult, error) {
			if keepsOne && cfg[0].x == 2 {
				return gateResult(100, 0), nil
			}
			return gateResult(100, 3), nil
		}
		for x := 1.0; x <= spreadProbeTries; x++ {
			if _, ok := s.score([]spreadPose{{x, 0, 0}}); !ok {
				t.Fatalf("keepsOne=%v: try %v not scored", keepsOne, x)
			}
		}
		_, more := s.score([]spreadPose{{99, 0, 0}})
		if more == keepsOne {
			continue
		}
		t.Errorf("keepsOne=%v: a further try scored=%v", keepsOne, more)
	}
}

// rigidFixture: main U1 (0..100) with satellite C1 drawn 10 mil to its right,
// an obstacle R9 10 mil right of C1, and main U2 far away. Gap 40.
func rigidFixture() (*spreadSearch, []spreadPose) {
	box := func(des string, x0, y0, x1, y1 float64) apComp {
		return apComp{designator: des, x: (x0 + x1) / 2, y: (y0 + y1) / 2, layer: 1, hasBBox: true, minX: x0, minY: y0, maxX: x1, maxY: y1}
	}
	ap := []apComp{
		box("U1", 0, 0, 100, 100),
		box("C1", 110, 40, 130, 60),
		box("R9", 140, 40, 160, 60),
		box("U2", 1000, 0, 1100, 100),
	}
	p := &spreadPlan{
		board:   layoutBBox{MinX: -500, MinY: -500, MaxX: 2000, MaxY: 2000},
		mains:   []spreadMain{{idx: 0, side: 1}, {idx: 3, side: 1}},
		satIdx:  [][]int{{1}, nil},
		obstIdx: []int{2},
		gap:     40,
	}
	cur := []spreadPose{{50, 50, 0}, {1050, 50, 0}}
	s := &spreadSearch{p: p, ap: ap, cur: cur, mode: spreadModeRigid}
	s.rigid = newSpreadRigid(s, ap, cur)
	return s, cur
}

// A group keeps the clearance it was drawn with (C1 sits 10 mil from R9), never
// more than the planner gap, and may not touch another group.
func TestLayoutSpread_RigidKeepsDrawnClearance(t *testing.T) {
	s, cur := rigidFixture()
	if got := s.rigid.req[1]; got != 10 {
		t.Errorf("C1 required clearance %v, want its drawn 10", got)
	}
	if got := s.rigid.req[0]; got != 40 {
		t.Errorf("U1 required clearance %v, want the gap 40 (drawn 110 > gap)", got)
	}
	cases := []struct {
		name string
		q    spreadPose
		ok   bool
	}{
		{"as drawn", cur[0], true},
		{"away from R9", spreadPose{45, 50, 0}, true},
		{"closer to R9 than drawn", spreadPose{55, 50, 0}, false},
		{"C1 onto U2", spreadPose{940, 50, 0}, false},
		{"off the board", spreadPose{-500, 50, 0}, false},
	}
	for _, c := range cases {
		cfg := []spreadPose{c.q, cur[1]}
		if got := s.rigidLegal(cfg, 0); got != c.ok {
			t.Errorf("%s: legal=%v, want %v", c.name, got, c.ok)
		}
	}
}

// Turning a group turns its satellites about the chip's anchor.
func TestLayoutSpread_RigidGroupTurnsTogether(t *testing.T) {
	s, _ := rigidFixture()
	g := s.groupAt(0, spreadPose{50, 50, 180})
	c1 := g[1].box
	if math.Abs(c1.MinX-(-30)) > 1e-6 || math.Abs(c1.MaxX-(-10)) > 1e-6 || math.Abs(c1.MinY-40) > 1e-6 || math.Abs(c1.MaxY-60) > 1e-6 {
		t.Errorf("C1 after a 180 degree turn of U1: %+v, want x -30..-10, y 40..60", c1)
	}
	if !s.rigidLegal([]spreadPose{{50, 50, 180}, {1050, 50, 0}}, 0) {
		t.Error("the turned group should be legal: C1 now has free room on the left")
	}
}

// A spread is worth moving parts for when it removes a crossing or a problem, or
// lowers the score by at least spreadMinGain of it. A smaller gain with nothing
// else better is no better (a sample board: 16 parts for 1.6% of airwire).
// Repairing overlapping chips takes any gain.
func TestLayoutSpread_MinimumGain(t *testing.T) {
	const base = 906779.04 // RK3568-1 as drawn
	was := spreadCounts{p2: 4, crossings: 11}
	for _, c := range []struct {
		name   string
		repair bool
		score  float64
		got    spreadCounts
		want   bool
	}{
		{"8 mil", false, 906770.97, was, false},
		{"1.6% only", false, base * 0.984, was, false},
		{"just under the minimum", false, base * (1 - spreadMinGain/2), was, false},
		{"the minimum", false, base * (1 - spreadMinGain), was, true},
		{"one crossing fewer of 11", false, base * 0.995, spreadCounts{p2: 4, crossings: 10}, true},
		{"one P2 fewer of 4", false, base * 0.995, spreadCounts{p2: 3, crossings: 11}, true},
		{"fewer crossings but no score gain", false, base, spreadCounts{p2: 4, crossings: 10}, false},
		{"repair", true, base - 1, was, true},
		{"repair without gain", true, base, was, false},
	} {
		s := &spreadSearch{repair: c.repair, base: was}
		if got := s.gainEnough(base, c.score, c.got); got != c.want {
			t.Errorf("%s: gainEnough=%v, want %v", c.name, got, c.want)
		}
	}
}

// On a dense board a few fewer crossings or one fewer P2 is noise: C3 moved 138
// parts for 5 of 2024 crossings and 1 of 34 P2, RK3568-2 33 parts for 2 of 8266.
func TestLayoutSpread_RelativeCountGain(t *testing.T) {
	const base = 1000000.0
	for _, c := range []struct {
		name     string
		was, got spreadCounts
		want     bool
	}{
		{"C3", spreadCounts{p1: 2, p2: 34, crossings: 2024}, spreadCounts{p1: 2, p2: 33, crossings: 2019}, false},
		{"RK3568-2", spreadCounts{p2: 118, crossings: 8266}, spreadCounts{p2: 118, crossings: 8264}, false},
		{"S3R8N8", spreadCounts{p2: 9, crossings: 239}, spreadCounts{p2: 9, crossings: 232}, false},
		{"5341704A", spreadCounts{p2: 14, crossings: 154}, spreadCounts{p2: 8, crossings: 150}, true},
		{"MIPI", spreadCounts{p1: 3, p2: 6, crossings: 126}, spreadCounts{p1: 3, p2: 0, crossings: 89}, true},
		{"an unplaced part placed", spreadCounts{unplaced: 1, crossings: 2024}, spreadCounts{crossings: 2024}, true},
		{"a P1 gone", spreadCounts{p1: 1, crossings: 2024}, spreadCounts{crossings: 2024}, true},
	} {
		s := &spreadSearch{base: c.was}
		if got := s.gainEnough(base, base*0.995, c.got); got != c.want {
			t.Errorf("%s: gainEnough=%v, want %v", c.name, got, c.want)
		}
	}
}
