package pcbsolve

import "testing"

func testFlowTemplateA() *flowStaticTemplate {
	return buildFlowStaticTemplate(
		[]flowPair{
			{from: 0, to: 1, cap: 1},
			{from: 1, to: 2, cap: 1},
			{from: 2, to: 3, cap: 1},
			{from: 3, to: 4, cap: 1},
		},
		[]flowTemplateMeta{
			{baseA: 0, baseB: 0},
			{baseA: 1, baseB: 1},
			{baseA: 2, baseB: 2},
			{baseA: 3, baseB: 4, via: true},
		},
		10,
	)
}

func assertFlowCaps(t *testing.T, g *flowGraph, want []int8) {
	t.Helper()
	if len(g.caps) != len(want) {
		t.Fatalf("caps len = %d, want %d", len(g.caps), len(want))
	}
	for i := range want {
		if g.caps[i] != want[i] {
			t.Fatalf("caps[%d] = %d, want %d (caps=%v want=%v)", i, g.caps[i], want[i], g.caps, want)
		}
	}
}

func TestFlowGraphStaticCapsDirtyRestore(t *testing.T) {
	tpl := testFlowTemplateA()
	g := &flowGraph{}
	g.reset(6, tpl, 4)
	assertFlowCaps(t, g, tpl.origCaps)
	if len(g.capsTouched) != 0 {
		t.Fatalf("clean reset recorded touched caps: %v", g.capsTouched)
	}

	blockedNode := make([]bool, 6)
	blockedVia := make([]bool, 6)
	g.maskStatic(blockedNode, blockedVia, false)
	assertFlowCaps(t, g, tpl.origCaps)
	if len(g.capsTouched) != 0 {
		t.Fatalf("no-op maskStatic recorded touched caps: %v", g.capsTouched)
	}

	blockedNode[0] = true
	blockedVia[3] = true
	g.maskStatic(blockedNode, blockedVia, false)
	touchedLen := len(g.capsTouched)
	g.maskStatic(blockedNode, blockedVia, false)
	if len(g.capsTouched) != touchedLen {
		t.Fatalf("repeated maskStatic duplicated touched caps: %v", g.capsTouched)
	}
	for fi := range tpl.edgeTo {
		if tpl.origCaps[fi] != 1 {
			continue
		}
		rev := tpl.edgeRev[fi]
		from, to := int(tpl.edgeTo[rev]), int(tpl.edgeTo[fi])
		skip := (from == 0 && to == 1) || (from == 1 && to == 2) || (from == 3 && to == 4)
		if skip {
			if g.caps[fi] != -1 || g.caps[rev] != -1 {
				t.Fatalf("edge %d->%d masked caps = (%d,%d), want (-1,-1)", from, to, g.caps[fi], g.caps[rev])
			}
			continue
		}
		if g.caps[fi] != tpl.origCaps[fi] || g.caps[rev] != tpl.origCaps[rev] {
			t.Fatalf("edge %d->%d changed by mask: caps=(%d,%d) orig=(%d,%d)", from, to, g.caps[fi], g.caps[rev], tpl.origCaps[fi], tpl.origCaps[rev])
		}
	}
	if len(g.capsTouched) == 0 || len(g.capsTouched) > 8 {
		t.Fatalf("masked caps touched = %v", g.capsTouched)
	}
	// Same-template reset restores only dirty caps from the immutable template.
	g.reset(6, tpl, 4)
	assertFlowCaps(t, g, tpl.origCaps)
	if len(g.capsTouched) != 0 {
		t.Fatalf("reset retained touched caps: %v", g.capsTouched)
	}

	// avoidVias masks via pairs even when no blockedVia cell is set.
	g.maskStatic(make([]bool, 6), make([]bool, 6), true)
	for fi := range tpl.edgeTo {
		if tpl.origCaps[fi] != 1 {
			continue
		}
		rev := tpl.edgeRev[fi]
		from, to := int(tpl.edgeTo[rev]), int(tpl.edgeTo[fi])
		if from == 3 && to == 4 {
			if g.caps[fi] != -1 || g.caps[rev] != -1 {
				t.Fatalf("avoidVias did not mask via pair: (%d,%d)", g.caps[fi], g.caps[rev])
			}
		} else if g.caps[fi] != tpl.origCaps[fi] || g.caps[rev] != tpl.origCaps[rev] {
			t.Fatalf("avoidVias changed non-via edge %d->%d", from, to)
		}
	}
	g.reset(6, tpl, 4)

	// A real flow mutates residual caps; reset must restore every touched one.
	if got := g.maxFlow(0, 4); got != 1 {
		t.Fatalf("corridor maxFlow = %d, want 1", got)
	}
	if len(g.capsTouched) == 0 {
		t.Fatal("maxFlow did not record dirty static caps")
	}
	dirty := false
	for i := 0; i < len(tpl.origCaps); i++ {
		if g.caps[i] != tpl.origCaps[i] {
			dirty = true
			break
		}
	}
	if !dirty {
		t.Fatal("maxFlow left caps identical to origCaps; residual test is ineffective")
	}
	g.reset(6, tpl, 4)
	assertFlowCaps(t, g, tpl.origCaps)
	if len(g.capsTouched) != 0 {
		t.Fatalf("flow reset retained touched caps: %v", g.capsTouched)
	}
	if got := g.maxFlow(0, 4); got != 1 {
		t.Fatalf("corridor maxFlow after reset = %d, want 1", got)
	}

	// Dynamic edges grow caps past staticLen; reset truncates and rewrites them.
	g.reset(6, tpl, 4)
	g.addEdge(4, 5, 2)
	if got := g.maxFlow(0, 5); got != 1 {
		t.Fatalf("dynamic corridor maxFlow = %d, want 1", got)
	}
	if len(g.caps) != len(tpl.origCaps)+2 {
		t.Fatalf("dynamic caps len = %d, want %d", len(g.caps), len(tpl.origCaps)+2)
	}
	g.reset(6, tpl, 4)
	assertFlowCaps(t, g, tpl.origCaps)
	if len(g.dynPairs) != 0 || len(g.dynEdges) != 0 {
		t.Fatalf("reset retained dynamic edges: pairs=%d edges=%d", len(g.dynPairs), len(g.dynEdges))
	}
	g.addEdge(4, 5, 1)
	if got := g.maxFlow(0, 5); got != 1 {
		t.Fatalf("dynamic corridor maxFlow after reset = %d, want 1", got)
	}

	// Masking the corridor then growing caps for dynamic edges must still
	// restore the masked static caps after reset.
	g.reset(6, tpl, 4)
	blockedNode[0] = true
	g.maskStatic(blockedNode, make([]bool, 6), false)
	g.addEdge(4, 5, 1)
	if got := g.maxFlow(0, 5); got != 0 {
		t.Fatalf("masked dynamic corridor maxFlow = %d, want 0", got)
	}
	blockedNode[0] = false
	g.reset(6, tpl, 4)
	assertFlowCaps(t, g, tpl.origCaps)
	g.addEdge(4, 5, 1)
	if got := g.maxFlow(0, 5); got != 1 {
		t.Fatalf("masked+dynamic corridor maxFlow after reset = %d, want 1", got)
	}

	// Switching templates must not restore old dirty indices into the new CSR.
	g.reset(6, tpl, 4)
	blockedNode[0] = true
	g.maskStatic(blockedNode, make([]bool, 6), false)
	tplB := buildFlowStaticTemplate(
		[]flowPair{{from: 0, to: 3, cap: 1}},
		[]flowTemplateMeta{{baseA: 0, baseB: 0}},
		4,
	)
	g.reset(6, tplB, 1)
	if g.capsTemplate != tplB {
		t.Fatal("reset did not switch template identity")
	}
	assertFlowCaps(t, g, tplB.origCaps)
	if got := g.maxFlow(0, 3); got != 1 {
		t.Fatalf("template B maxFlow = %d, want 1", got)
	}
	// Dirty B then switch back to A: A is copied in full from its template.
	g.reset(6, tpl, 4)
	assertFlowCaps(t, g, tpl.origCaps)
	if g.capsTemplate != tpl {
		t.Fatal("reset did not switch back to template A")
	}
	if got := g.maxFlow(0, 4); got != 1 {
		t.Fatalf("template A maxFlow after switch = %d, want 1", got)
	}

	// Nil template clears caps; switching back again copies fresh origCaps.
	g.reset(6, nil, 0)
	if g.capsTemplate != nil || len(g.caps) != 0 {
		t.Fatalf("nil template reset left caps=%v template=%v", g.caps, g.capsTemplate)
	}
	g.reset(6, tpl, 4)
	assertFlowCaps(t, g, tpl.origCaps)
}

func TestNearestTiedCellsFixedReturn(t *testing.T) {
	cases := []struct {
		f    float64
		want [2]int
		n    int
	}{
		{2.3, [2]int{2, 0}, 1},
		{2.5, [2]int{2, 3}, 2},
		{-1.5, [2]int{-2, -1}, 2},
		{0, [2]int{0, 0}, 1},
		{7, [2]int{7, 0}, 1},
	}
	for _, tc := range cases {
		got, n := nearestTiedCells(tc.f)
		if n != tc.n || got[0] != tc.want[0] || (n == 2 && got[1] != tc.want[1]) {
			t.Fatalf("nearestTiedCells(%v) = %v,%d want %v,%d", tc.f, got, n, tc.want, tc.n)
		}
	}
}

func TestFlowGraphUsesActivatedReverseEdgesInLaterBFS(t *testing.T) {
	pairs := []flowPair{
		{from: 0, to: 1, cap: 1}, // s -> L1
		{from: 0, to: 2, cap: 1}, // s -> L2
		{from: 1, to: 3, cap: 1}, // L1 -> R1 (first blocking flow uses this)
		{from: 1, to: 4, cap: 1}, // L1 -> R2
		{from: 2, to: 3, cap: 1}, // L2 -> R1
		{from: 3, to: 5, cap: 1}, // R1 -> t
		{from: 4, to: 5, cap: 1}, // R2 -> t
	}
	meta := make([]flowTemplateMeta, len(pairs))
	tpl := buildFlowStaticTemplate(pairs, meta, 6)
	g := acquireFlowGraph(6, tpl, 0)
	defer releaseFlowGraph(g)
	if got := g.maxFlow(0, 5); got != 2 {
		t.Fatalf("augmenting maxFlow = %d, want 2 (reverse residual edge must be visited)", got)
	}
	g.reset(6, tpl, 0)
	if got := g.maxFlow(0, 5); got != 2 {
		t.Fatalf("reset augmenting maxFlow = %d, want 2", got)
	}
}
