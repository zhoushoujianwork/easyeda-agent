package app

import "testing"

func spreadFinalBoard(ratsnest float64, crossings int, p2 int) *lsResult {
	r := &lsResult{}
	r.Metrics.RatsnestMil, r.Metrics.Crossings = ratsnest, crossings
	for i := 0; i < p2; i++ {
		r.Issues = append(r.Issues, lsIssue{Severity: "P2", Message: "decap far"})
	}
	return r
}

func spreadFinalClaim(res *lsResult) *lsResult {
	res.Spread = &lsSpreadSummary{Improved: true, Outcome: spreadOutcomeImproved,
		Before: lsSpreadScore{RatsnestMil: 200000, Crossings: 2024}, After: lsSpreadScore{RatsnestMil: res.Metrics.RatsnestMil, Crossings: res.Metrics.Crossings}}
	return res
}

// The board a spread produced is held to the search's rules: worse (more P2) or
// not clearly better falls back to the board as it is, reported as no-better.
func TestLayoutSpread_FinalGate(t *testing.T) {
	base := spreadFinalBoard(200000, 2024, 32)
	for _, c := range []struct {
		name  string
		res   *lsResult
		keeps bool // the spread's result stands
		best  bool // reported as best when falling back
	}{
		{"C3: P2 32 -> 35 for 7 crossings", spreadFinalBoard(201000, 2017, 35), false, false},
		{"RK3568-2-like: 2 fewer crossings only", spreadFinalBoard(199900, 2022, 32), false, true},
		{"clearly shorter: 5% of the whole score", spreadFinalBoard(100000, 2024, 32), true, false},
		{"5% fewer crossings", spreadFinalBoard(199000, 1920, 32), true, false},
	} {
		got := spreadFinalGate(spreadFinalClaim(c.res), base, rfCtx{})
		if c.keeps {
			if got != nil {
				t.Errorf("%s: the spread should stand", c.name)
			}
			continue
		}
		if got == nil || got.Spread == nil || got.Spread.Improved || got.Spread.Outcome != spreadOutcomeNoBetter {
			t.Fatalf("%s: should fall back to the board as it is as no-better, got %+v", c.name, got)
		}
		if got.Metrics != base.Metrics || (got.Spread.Best != nil) != c.best {
			t.Errorf("%s: kept metrics %+v best %v", c.name, got.Metrics, got.Spread.Best)
		}
	}
	// Main chips overlapping on the board as it is: a spread that keeps them
	// overlapped gets no repair exemption; one that separates them stands.
	overlapped := func(r *lsResult, gap float64) *lsResult {
		r.Components = []lsComponent{{Designator: "U1", Role: "main", BBox: &layoutBBox{MinX: 0, MinY: 0, MaxX: 100, MaxY: 100}},
			{Designator: "U2", Role: "main", BBox: &layoutBBox{MinX: gap, MinY: 0, MaxX: gap + 100, MaxY: 100}}}
		return r
	}
	ovBase := overlapped(spreadFinalBoard(433682, 8266, 118), 50)
	if spreadFinalGate(spreadFinalClaim(overlapped(spreadFinalBoard(433596, 8264, 118), 50)), ovBase, rfCtx{}) == nil {
		t.Error("RK3568-2-like: overlaps kept, 2 fewer crossings: should fall back")
	}
	if spreadFinalGate(spreadFinalClaim(overlapped(spreadFinalBoard(433596, 8264, 118), 300)), ovBase, rfCtx{}) != nil {
		t.Error("overlap separated: the spread should stand")
	}
	if spreadFinalGate(spreadFinalBoard(1, 1, 0), base, rfCtx{}) != nil {
		t.Error("a result without a spread claim is left alone")
	}
}
