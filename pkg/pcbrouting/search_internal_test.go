package pcbrouting

import (
	"context"
	"math"
	"math/rand"
	"testing"
)

func TestSolveDenseWorkspaceGenerationReuse(t *testing.T) {
	w := &solveDenseWorkspace{}
	w.beginStates(100)
	if w.seenState(5) {
		t.Fatal("fresh workspace reported stale state seen")
	}
	w.markState(5)
	w.dist[5] = 3
	if !w.seenState(5) {
		t.Fatal("marked state not seen")
	}
	w.beginStates(100)
	if w.seenState(5) {
		t.Fatal("next solve generation leaked previous seen state")
	}
	w.markState(5)
	if !w.seenState(5) {
		t.Fatal("state not seen after re-mark")
	}
	w.beginExtra(50)
	if w.extraSeenAt(5) {
		t.Fatal("fresh extra cache reported seen")
	}
	w.markExtra(5)
	w.extraValues[5] = 7
	if !w.extraSeenAt(5) || w.extraValues[5] != 7 {
		t.Fatal("extra mark/value lost")
	}
	w.beginExtra(50)
	if w.extraSeenAt(5) {
		t.Fatal("next solve generation leaked previous extra state")
	}
	// Generation wrap clears old stamps and reuses generation 1.
	w.gen = math.MaxUint32
	w.beginStates(100)
	if w.gen != 1 || w.seenState(5) {
		t.Fatalf("generation wrap did not clear states: gen=%d seen=%t", w.gen, w.seenState(5))
	}
	w.markState(5)
	if !w.seenState(5) {
		t.Fatal("state not seen after wrap")
	}
}

func TestSolveClearCacheGrowAndGenerationReset(t *testing.T) {
	if canonicalClearKey(Point{1, 2}, Point{3, 4}) != canonicalClearKey(Point{3, 4}, Point{1, 2}) {
		t.Fatal("canonical clear key is not undirected")
	}
	if canonicalClearKey(Point{0, -0}, Point{1, 2}) != canonicalClearKey(Point{0, 0}, Point{1, 2}) {
		t.Fatal("canonical clear key did not normalize negative zero")
	}
	cache := &solveClearCache{}
	cache.reset()
	initialCap := len(cache.entries)
	for i := 0; i < 500; i++ {
		key := canonicalClearKey(Point{float64(i), 0}, Point{float64(i) + 1, 2})
		slot, found := cache.reserve(key)
		if found {
			t.Fatalf("unexpected existing key at insert %d", i)
		}
		cache.fill(slot, key, i%2 == 0)
	}
	if len(cache.entries) <= initialCap || cache.count != 500 {
		t.Fatalf("clear cache did not grow: cap=%d count=%d", len(cache.entries), cache.count)
	}
	for i := 0; i < 500; i++ {
		key := canonicalClearKey(Point{float64(i) + 1, 2}, Point{float64(i), 0})
		slot, found := cache.reserve(key)
		if !found || cache.entries[slot].value != (i%2 == 0) {
			t.Fatalf("grown clear cache lookup %d found=%v", i, found)
		}
	}
	cache.reset()
	oldKey := canonicalClearKey(Point{10, 0}, Point{11, 2})
	if _, found := cache.reserve(oldKey); found {
		t.Fatal("reset clear cache retained previous generation key")
	}
	slot, found := cache.reserve(oldKey)
	if found {
		t.Fatal("old key unexpectedly found twice")
	}
	cache.fill(slot, oldKey, true)
	if slot2, found := cache.reserve(oldKey); !found || slot2 != slot || !cache.entries[slot2].value {
		t.Fatal("new generation key not found")
	}
	// Generation wrap clears stamps without relying on table reset.
	cache.gen = math.MaxUint32
	cache.reset()
	if cache.gen != 1 {
		t.Fatalf("clear cache generation wrap = %d, want 1", cache.gen)
	}
	if _, found := cache.reserve(oldKey); found {
		t.Fatal("generation wrap retained old key")
	}
}

func TestWithinDetourBoxMatchesWithin(t *testing.T) {
	check := func(req Request, p Point) {
		t.Helper()
		minX, maxX := math.Min(req.From[0], req.To[0]), math.Max(req.From[0], req.To[0])
		minY, maxY := math.Min(req.From[1], req.To[1]), math.Max(req.From[1], req.To[1])
		limit := req.MaxDetour + epsilon
		want := within(req, p)
		got := withinDetourBox(p, minX, maxX, minY, maxY, limit*limit)
		if got != want {
			t.Fatalf("within mismatch for %+v -> %+v: box=%v within=%v", req, p, got, want)
		}
	}
	req := Request{From: Point{10, 20}, To: Point{50, 20}, MaxDetour: 5, Step: 1, MaxStates: 100}
	limit := req.MaxDetour + epsilon
	points := []Point{
		{10, 20}, {50, 20}, {30, 20},
		{10 - limit, 20}, {50 + limit, 20},
		{10 - limit - 1e-6, 20}, {50 + limit + 1e-6, 20},
		{30, 20 + limit}, {30, 20 - limit - 1e-6},
		{10 - 3, 20 + 4}, {10 - 3, 20 - 4},
		{50 + 3, 20 + 4}, {50 + 3, 20 - 4},
		{10 - 4, 20 - 4}, {0, 0},
	}
	for _, p := range points {
		check(req, p)
	}
	reversed := req
	reversed.From, reversed.To = req.To, req.From
	for _, p := range points {
		check(reversed, p)
	}
	rng := rand.New(rand.NewSource(11))
	for i := 0; i < 4000; i++ {
		p := Point{-20 + rng.Float64()*110, -20 + rng.Float64()*80}
		check(req, p)
		check(reversed, p)
	}
	zero := Request{From: Point{-10, -20}, To: Point{-5, -20}, MaxDetour: 0, Step: 1, MaxStates: 100}
	for i := 0; i < 500; i++ {
		check(zero, Point{-20 + rng.Float64()*30, -30 + rng.Float64()*20})
	}
}

func TestSolveIndexedHeapMatchesReference(t *testing.T) {
	const n = 96
	w := &solveDenseWorkspace{}
	w.beginHeap(n)
	var q []denseNode
	active := make(map[int]denseNode)
	seq := 0
	rng := rand.New(rand.NewSource(23))
	checkHeap := func() {
		t.Helper()
		if len(q) != len(active) {
			t.Fatalf("heap length %d != active %d", len(q), len(active))
		}
		for i, v := range q {
			id := int(v.id)
			if got := w.heapPosOf(id); got != i {
				t.Fatalf("heap position of id %d = %d, want %d", id, got, i)
			}
			if old, ok := active[id]; !ok || old != v {
				t.Fatalf("heap entry id %d = %+v, reference %+v (ok=%v)", id, v, old, ok)
			}
			if i > 0 && solveDenseNodeLess(v, q[(i-1)/2]) {
				t.Fatalf("heap invariant broken at %d: %+v < parent %+v", i, v, q[(i-1)/2])
			}
		}
	}
	for step := 0; step < 600; step++ {
		if len(q) > 0 && rng.Intn(100) < 45 {
			var root, want denseNode
			root, q = w.heapPop(q)
			wantID := -1
			for id, v := range active {
				if wantID < 0 || solveDenseNodeLess(v, want) {
					wantID, want = id, v
				}
			}
			if root != want || int(root.id) != wantID {
				t.Fatalf("pop %d = %+v, want %+v", step, root, want)
			}
			delete(active, wantID)
			if got := w.heapPosOf(wantID); got != -1 {
				t.Fatalf("popped id %d still positioned at %d", wantID, got)
			}
			checkHeap()
			continue
		}
		id := rng.Intn(n)
		old, exists := active[id]
		seq++
		if exists {
			// Production decrease-key always lowers both cost and estimate by
			// the same delta (heuristic depends only on the state coordinates).
			delta := 0.05 + 0.35*float64(1+rng.Intn(3))
			if old.cost < delta {
				delta = old.cost * 0.5
			}
			next := old
			next.cost -= delta
			next.estimate -= delta
			next.sequence = int32(seq)
			active[id] = next
			q = w.heapUpdate(q, next)
		} else {
			// Quantized estimates exercise the cost-descending and sequence
			// tie-breaks against the duplicate-push reference semantics.
			estimate := 0.25 * float64(rng.Intn(40))
			cost := estimate - 0.25*float64(rng.Intn(8))
			next := denseNode{cost: cost, estimate: estimate, sequence: int32(seq), id: int32(id)}
			active[id] = next
			q = w.heapPush(q, next)
		}
		checkHeap()
	}
	for len(q) > 0 {
		var root denseNode
		root, q = w.heapPop(q)
		var want denseNode
		first := true
		for _, v := range active {
			if first || solveDenseNodeLess(v, want) {
				want, first = v, false
			}
		}
		if root != want {
			t.Fatalf("final pop = %+v, want %+v", root, want)
		}
		delete(active, int(root.id))
		checkHeap()
	}
	// A popped id may be reinserted; a new generation ignores stale positions.
	reinsert := denseNode{id: 5, estimate: 1, cost: 0.5, sequence: 1000}
	q = w.heapPush(q, reinsert)
	if w.heapPosOf(5) != 0 {
		t.Fatalf("reinserted position = %d, want 0", w.heapPosOf(5))
	}
	q = q[:0]
	w.heapStamp = math.MaxUint32
	w.beginHeap(n * 2)
	if w.heapStamp != 1 || len(w.heapSlots) < n*2 {
		t.Fatalf("heap generation wrap: stamp=%d lenSlots=%d", w.heapStamp, len(w.heapSlots))
	}
	if w.heapPosOf(5) != -1 {
		t.Fatal("stale heap position survived generation wrap")
	}
	q = w.heapPush(q, reinsert)
	if w.heapPosOf(5) != 0 {
		t.Fatal("push after generation wrap did not record position")
	}
	root, q := w.heapPop(q)
	if root != reinsert || len(q) != 0 || w.heapPosOf(5) != -1 {
		t.Fatalf("pop after wrap: root=%+v len=%d pos=%d", root, len(q), w.heapPosOf(5))
	}
}

func TestCheckPathGridClearFastPathAndFallback(t *testing.T) {
	r := Request{From: Point{0, 0}, To: Point{20, 0}, Step: 10, MaxDetour: 100, MaxStates: 1000}
	path := []Point{{0, 0}, {10, 0}, {20, 0}}
	grid := &solveGridClear{
		from: r.From, step: r.Step,
		minX: 0, minY: 0, maxX: 2, maxY: 0, gridH: 1,
		coordX: []float64{0, 10, 20}, coordY: []float64{0},
		geSeen: make([]uint32, 3*8), geVal: make([]uint8, 3*8), geStamp: 1,
	}
	grid.geSeen[0], grid.geVal[0] = 1, 1
	grid.geSeen[8], grid.geVal[8] = 1, 1
	onlyPointsClear := func(a, b Point) bool { return a == b }
	if err := checkPath(context.Background(), r, path, onlyPointsClear, grid); err != nil {
		t.Fatalf("grid fast path did not reuse verified path edges: %v", err)
	}
	grid.geSeen[8] = 0
	if err := checkPath(context.Background(), r, path, onlyPointsClear, grid); err == nil {
		t.Fatal("uncached path segment did not fall back to exact clear")
	}
	grid.geSeen[8], grid.geVal[8] = 1, 2
	if err := checkPath(context.Background(), r, path, func(Point, Point) bool { return true }, grid); err == nil {
		t.Fatal("blocked cached grid edge was accepted")
	}
}
