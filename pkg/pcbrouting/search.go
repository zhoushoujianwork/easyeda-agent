package pcbrouting

import (
	"context"
	"fmt"
	"math"
)

type state struct{ x, y, heading int }
type node struct {
	state
	cost, estimate float64
	sequence       int
	id             int
}

// denseNode is the compact heap entry used by dense solves. Its state is
// reconstructed from id when popped, cutting heap copies from 56 to 24 bytes.
type denseNode struct {
	cost, estimate float64
	sequence, id   int32
}

func solveNodeLess(a, b node) bool {
	if a.estimate != b.estimate {
		return a.estimate < b.estimate
	}
	if a.cost != b.cost {
		return a.cost > b.cost
	}
	return a.sequence < b.sequence
}

func solveDenseNodeLess(a, b denseNode) bool {
	if a.estimate != b.estimate {
		return a.estimate < b.estimate
	}
	if a.cost != b.cost {
		return a.cost > b.cost
	}
	return a.sequence < b.sequence
}

func solveHeapPush(q []node, v node) []node {
	i := len(q)
	q = append(q, v)
	for i > 0 {
		parent := (i - 1) >> 1
		if !solveNodeLess(v, q[parent]) {
			break
		}
		q[i] = q[parent]
		i = parent
	}
	q[i] = v
	return q
}

func solveHeapPop(q []node) (node, []node) {
	root := q[0]
	last := q[len(q)-1]
	q = q[:len(q)-1]
	if len(q) > 0 {
		i := 0
		for {
			child := 2*i + 1
			if child >= len(q) {
				break
			}
			if child+1 < len(q) && solveNodeLess(q[child+1], q[child]) {
				child++
			}
			if !solveNodeLess(q[child], last) {
				break
			}
			q[i] = q[child]
			i = child
		}
		q[i] = last
	}
	return root, q
}

var solveStepDirs = [8][2]int{{1, 0}, {1, 1}, {0, 1}, {-1, 1}, {-1, 0}, {-1, -1}, {0, -1}, {1, -1}}

// solveHeadingTable maps a one-step (dx,dy) delta to solveStepDirs heading.
var solveHeadingTable = [3][3]int8{
	{5, 6, 7},
	{4, -1, 0},
	{3, 2, 1},
}

// solveGridClear answers segment clearance queries from the dense grid edge
// cache populated during the current solve. Non-grid or uncached segments
// return decided=false so Check falls back to the exact clear callback.
type solveGridClear struct {
	from           Point
	step           float64
	minX, minY     int
	maxX, maxY     int
	gridH          int
	coordX, coordY []float64
	geSeen         []uint32
	geVal          []uint8
	geStamp        uint32
}

func (g *solveGridClear) gridIndex(p Point) (int, int, bool) {
	x := int(math.Round((p[0] - g.from[0]) / g.step))
	y := int(math.Round((p[1] - g.from[1]) / g.step))
	if x < g.minX || x > g.maxX || y < g.minY || y > g.maxY {
		return 0, 0, false
	}
	if g.coordX[x-g.minX] != p[0] || g.coordY[y-g.minY] != p[1] {
		return 0, 0, false
	}
	return x, y, true
}

func (g *solveGridClear) checkSegment(a, b Point) (bool, bool) {
	x1, y1, ok := g.gridIndex(a)
	if !ok {
		return false, false
	}
	x2, y2, ok := g.gridIndex(b)
	if !ok {
		return false, false
	}
	dx, dy := x2-x1, y2-y1
	if dx < -1 || dx > 1 || dy < -1 || dy > 1 || (dx == 0 && dy == 0) {
		return false, false
	}
	heading := solveHeadingTable[dy+1][dx+1]
	if heading < 0 {
		return false, false
	}
	cell1 := (x1-g.minX)*g.gridH + (y1 - g.minY)
	cell2 := (x2-g.minX)*g.gridH + (y2 - g.minY)
	slot := 0
	if cell1 <= cell2 {
		slot = cell1*8 + int(heading)
	} else {
		slot = cell2*8 + ((int(heading) + 4) & 7)
	}
	if g.geSeen[slot] != g.geStamp {
		return false, false
	}
	return g.geVal[slot] == 1, true
}

var (
	solveNextHeadings   [9][8]int8
	solveNextHeadingNum [9]int8
)

func init() {
	for h := 0; h <= 8; h++ {
		n := 0
		for heading := 0; heading < 8; heading++ {
			if h < 8 {
				turn := heading - h
				if turn < 0 {
					turn = -turn
				}
				if turn > 4 {
					turn = 8 - turn
				}
				if turn > 1 {
					continue
				}
			}
			solveNextHeadings[h][n] = int8(heading)
			n++
		}
		solveNextHeadingNum[h] = int8(n)
	}
}

const denseSolveStateLimit = 400_000

// solveDenseWorkspace reuses dense state/extra storage across solves. Each
// solve advances a generation counter instead of clearing the whole arrays, so
// only stale-index checks are needed on warm pools.
type solveDenseWorkspace struct {
	gen           uint32
	dist          []float64
	parent        []int32
	seen          []uint32
	extraGen      uint32
	extraValues   []float64
	extraSeen     []uint32
	gridEdgeStamp uint32
	gridEdgeVal   []uint8
	gridEdgeSeen  []uint32
	coordX        []float64
	coordY        []float64
	detourX       []float64
	detourY       []float64
	heap          []denseNode
	heapSlots     []uint64
	heapStamp     uint32
	heapStampBits uint64
	heapClearBits uint64
}

// solvePool is a bounded, GC-stable object pool. Unlike sync.Pool, entries
// survive GC cycles so warmed dense arrays are not repeatedly reallocated.
type solvePool[T any] struct {
	ch  chan *T
	new func() *T
}

func newSolvePool[T any](max int, create func() *T) *solvePool[T] {
	return &solvePool[T]{ch: make(chan *T, max), new: create}
}

func (p *solvePool[T]) get() *T {
	select {
	case v := <-p.ch:
		return v
	default:
		return p.new()
	}
}

func (p *solvePool[T]) put(v *T) {
	select {
	case p.ch <- v:
	default:
	}
}

var solveDenseWorkspacePool = newSolvePool(32, func() *solveDenseWorkspace { return &solveDenseWorkspace{} })

func (w *solveDenseWorkspace) beginStates(n int) {
	if len(w.seen) < n {
		w.dist = make([]float64, n)
		w.parent = make([]int32, n)
		w.seen = make([]uint32, n)
	}
	w.gen++
	if w.gen == 0 {
		clear(w.seen)
		w.gen = 1
	}
}

func (w *solveDenseWorkspace) seenState(idx int) bool { return w.seen[idx] == w.gen }
func (w *solveDenseWorkspace) markState(idx int)      { w.seen[idx] = w.gen }

func (w *solveDenseWorkspace) beginExtra(n int) {
	if len(w.extraSeen) < n {
		w.extraValues = make([]float64, n)
		w.extraSeen = make([]uint32, n)
	}
	w.extraGen++
	if w.extraGen == 0 {
		clear(w.extraSeen)
		w.extraGen = 1
	}
}

func (w *solveDenseWorkspace) extraSeenAt(idx int) bool { return w.extraSeen[idx] == w.extraGen }
func (w *solveDenseWorkspace) markExtra(idx int)        { w.extraSeen[idx] = w.extraGen }

func (w *solveDenseWorkspace) beginGridEdges(n int) {
	if len(w.gridEdgeSeen) < n {
		w.gridEdgeSeen = make([]uint32, n)
		w.gridEdgeVal = make([]uint8, n)
	}
	w.gridEdgeStamp++
	if w.gridEdgeStamp == 0 {
		clear(w.gridEdgeSeen)
		w.gridEdgeStamp = 1
	}
}

func (w *solveDenseWorkspace) gridEdgeState(slot int) uint8 {
	if w.gridEdgeSeen[slot] != w.gridEdgeStamp {
		return 0
	}
	return w.gridEdgeVal[slot]
}

func (w *solveDenseWorkspace) setGridEdge(slot int, clear bool) {
	w.gridEdgeSeen[slot] = w.gridEdgeStamp
	if clear {
		w.gridEdgeVal[slot] = 1
	} else {
		w.gridEdgeVal[slot] = 2
	}
}

func (w *solveDenseWorkspace) beginHeap(n int) {
	if len(w.heapSlots) < n {
		w.heapSlots = make([]uint64, n)
	}
	w.heapStamp++
	if w.heapStamp == 0 {
		clear(w.heapSlots)
		w.heapStamp = 1
	}
	w.heapStampBits = uint64(w.heapStamp) << 32
	w.heapClearBits = w.heapStampBits | uint64(^uint32(0))
}

func (w *solveDenseWorkspace) heapPosOf(id int) int {
	slot := w.heapSlots[id]
	if uint32(slot>>32) != w.heapStamp {
		return -1
	}
	return int(int32(uint32(slot)))
}

func (w *solveDenseWorkspace) setHeapPos(id, pos int) {
	w.heapSlots[id] = w.heapStampBits | uint64(uint32(pos))
}

func (w *solveDenseWorkspace) heapPush(q []denseNode, v denseNode) []denseNode {
	i := len(q)
	q = append(q, v)
	for i > 0 {
		parent := (i - 1) >> 1
		parentNode := q[parent]
		if !solveDenseNodeLess(v, parentNode) {
			break
		}
		q[i] = parentNode
		w.setHeapPos(int(parentNode.id), i)
		i = parent
	}
	q[i] = v
	w.setHeapPos(int(v.id), i)
	return q
}

func (w *solveDenseWorkspace) heapUpdate(q []denseNode, v denseNode) []denseNode {
	pos := w.heapPosOf(int(v.id))
	if pos < 0 {
		return w.heapPush(q, v)
	}
	i := pos
	for i > 0 {
		parent := (i - 1) >> 1
		parentNode := q[parent]
		if !solveDenseNodeLess(v, parentNode) {
			break
		}
		q[i] = parentNode
		w.setHeapPos(int(parentNode.id), i)
		i = parent
	}
	q[i] = v
	w.setHeapPos(int(v.id), i)
	return q
}

func (w *solveDenseWorkspace) heapPop(q []denseNode) (denseNode, []denseNode) {
	root := q[0]
	w.heapSlots[int(root.id)] = w.heapClearBits
	last := q[len(q)-1]
	q = q[:len(q)-1]
	if len(q) > 0 {
		i := 0
		end := len(q)
		for {
			child := 2*i + 1
			if child >= end {
				break
			}
			childNode := q[child]
			if child+1 < end {
				right := q[child+1]
				if solveDenseNodeLess(right, childNode) {
					child++
					childNode = right
				}
			}
			if !solveDenseNodeLess(childNode, last) {
				break
			}
			q[i] = childNode
			w.setHeapPos(int(childNode.id), i)
			i = child
		}
		q[i] = last
		w.setHeapPos(int(last.id), i)
	}
	return root, q
}

type solveClearEntry struct {
	key   [4]float64
	value bool
}

// solveClearCache is a compact open-addressing cache for undirected segment
// clearance. Generation stamps make reset O(1) on a pooled table; capacity
// doubles on load factor 0.6.
type solveClearCache struct {
	entries []solveClearEntry
	gens    []uint32
	gen     uint32
	mask    int
	count   int
}

var solveClearCachePool = newSolvePool(32, func() *solveClearCache { return &solveClearCache{} })

func canonicalClearKey(a, b Point) [4]float64 {
	norm := func(v float64) float64 {
		if v == 0 {
			return 0
		}
		return v
	}
	ax, ay := norm(a[0]), norm(a[1])
	bx, by := norm(b[0]), norm(b[1])
	if ax > bx || (ax == bx && ay > by) {
		ax, ay, bx, by = bx, by, ax, ay
	}
	return [4]float64{ax, ay, bx, by}
}

func solveClearHash(key [4]float64) uint64 {
	h := uint64(1469598103934665603)
	for _, v := range key {
		h ^= math.Float64bits(v)
		h *= 1099511628211
		h ^= h >> 32
	}
	return h
}

func (c *solveClearCache) reset() {
	if len(c.entries) == 0 {
		c.entries = make([]solveClearEntry, 256)
		c.gens = make([]uint32, 256)
	}
	c.mask = len(c.entries) - 1
	c.gen++
	if c.gen == 0 {
		clear(c.gens)
		c.gen = 1
	}
	c.count = 0
}

func (c *solveClearCache) grow() {
	newSize := len(c.entries) * 2
	if newSize < 256 {
		newSize = 256
	}
	newEntries := make([]solveClearEntry, newSize)
	newGens := make([]uint32, newSize)
	newMask := newSize - 1
	for i := range c.entries {
		if c.gens[i] != c.gen {
			continue
		}
		key := c.entries[i].key
		idx := int(solveClearHash(key) & uint64(newMask))
		for newGens[idx] == c.gen {
			idx = (idx + 1) & newMask
		}
		newGens[idx] = c.gen
		newEntries[idx] = c.entries[i]
	}
	c.entries = newEntries
	c.gens = newGens
	c.mask = newMask
}

func (c *solveClearCache) reserve(key [4]float64) (int, bool) {
	if (c.count+1)*10 >= len(c.entries)*6 {
		c.grow()
	}
	idx := int(solveClearHash(key) & uint64(c.mask))
	for {
		if c.gens[idx] != c.gen {
			return idx, false
		}
		if c.entries[idx].key == key {
			return idx, true
		}
		idx = (idx + 1) & c.mask
	}
}

func (c *solveClearCache) fill(slot int, key [4]float64, value bool) {
	c.gens[slot] = c.gen
	c.entries[slot] = solveClearEntry{key: key, value: value}
	c.count++
}

// Solve finds a feasible path using direction-aware A*. It first tries Direct45,
// then a bounded eight-direction grid anchored at From. Every accepted path is
// independently checked, including the off-grid tail to To. It returns Incomplete
// with a reason when a bound is exhausted; invalid inputs and cancellation also
// return an error. This is a feasibility search, not an optimality certificate.
func Solve(ctx context.Context, r Request, clear SegmentClear) (Result, error) {
	return solveWithCost(ctx, r, clear, nil)
}

// SolveCost is Solve with an extra non-negative cost per grid point. It is used
// by negotiated-congestion iterations; the heuristic stays admissible because
// the extra cost is never negative. With a cost hook the Direct45 shortcut is
// skipped so the A* can trade a little length for less congestion.
func SolveCost(ctx context.Context, r Request, clear SegmentClear, extra func(Point) float64) (Result, error) {
	return solveWithCost(ctx, r, clear, extra)
}

func solveWithCost(ctx context.Context, r Request, clear SegmentClear, extra func(Point) float64) (Result, error) {
	result := Result{Status: Incomplete}
	if err := r.Validate(); err != nil {
		result.Reason = "invalid-request"
		return result, err
	}
	if ctx == nil || clear == nil {
		result.Reason = "invalid-request"
		return result, fmt.Errorf("routing requires a context and segment checker")
	}
	canceled := func() (Result, error) { result.Reason = "canceled"; return result, ctx.Err() }
	if ctx.Err() != nil {
		return canceled()
	}
	// Cache boolean clearance per undirected segment for this solve. Endpoint
	// checks, repeated neighbor edges across headings, final Check, and
	// Bevel/Optimize all reuse the same geometric result.
	baseClear := clear
	edgeCache := solveClearCachePool.get()
	edgeCache.reset()
	defer solveClearCachePool.put(edgeCache)
	clear = func(a, b Point) bool {
		key := canonicalClearKey(a, b)
		slot, found := edgeCache.reserve(key)
		if found {
			return edgeCache.entries[slot].value
		}
		allowed := baseClear(a, b)
		edgeCache.fill(slot, key, allowed)
		return allowed
	}
	startClear, endClear := clear(r.From, r.From), clear(r.To, r.To)
	if ctx.Err() != nil {
		return canceled()
	}
	if !startClear || !endClear {
		result.Reason = "endpoint-blocked"
		return result, nil
	}
	found := func(path []Point) Result {
		result.Status, result.Reason, result.Points = Found, "", path
		result.Length, result.Bends = Metrics(path)
		return result
	}
	if extra == nil {
		if p := Direct45(r.From, r.To); Check(ctx, r, p, clear) == nil {
			return found(p), nil
		}
	}
	if ctx.Err() != nil {
		return canceled()
	}
	// Check in floating point before converting to int, including overflow of
	// either division. Large domains are diagnostic, never an unbounded allocation.
	lowX := math.Floor((math.Min(r.From[0], r.To[0]) - r.From[0] - r.MaxDetour) / r.Step)
	lowY := math.Floor((math.Min(r.From[1], r.To[1]) - r.From[1] - r.MaxDetour) / r.Step)
	highX := math.Ceil((math.Max(r.From[0], r.To[0]) - r.From[0] + r.MaxDetour) / r.Step)
	highY := math.Ceil((math.Max(r.From[1], r.To[1]) - r.From[1] + r.MaxDetour) / r.Step)
	cells := (highX - lowX + 1) * (highY - lowY + 1)
	if !finite(cells) || cells > maxGridCells {
		result.Reason = "grid-limit"
		return result, nil
	}
	minX, minY, maxX, maxY := int(lowX), int(lowY), int(highX), int(highY)
	gridW := maxX - minX + 1
	gridH := maxY - minY + 1
	gridCells := gridW * gridH
	stateIndex := func(k state) int {
		return ((k.x-minX)*gridH+(k.y-minY))*9 + k.heading
	}
	stateFromIndex := func(idx int) state {
		cell := idx / 9
		heading := idx - cell*9
		x := cell / gridH
		y := cell - x*gridH
		return state{x: x + minX, y: y + minY, heading: heading}
	}
	point := func(k state) Point { return Point{r.From[0] + float64(k.x)*r.Step, r.From[1] + float64(k.y)*r.Step} }
	start := state{0, 0, 8}
	startIdx := stateIndex(start)
	detourMinX := math.Min(r.From[0], r.To[0])
	detourMaxX := math.Max(r.From[0], r.To[0])
	detourMinY := math.Min(r.From[1], r.To[1])
	detourMaxY := math.Max(r.From[1], r.To[1])
	detourLimit := r.MaxDetour + epsilon
	detourLimitSq := detourLimit * detourLimit
	tailRadius := r.Step * 2
	tailRadiusSq := tailRadius * tailRadius
	denseStates := gridCells*9 <= denseSolveStateLimit
	denseExtra := extra != nil && gridCells <= denseSolveStateLimit
	var workspace *solveDenseWorkspace
	if denseStates || denseExtra {
		workspace = solveDenseWorkspacePool.get()
		defer solveDenseWorkspacePool.put(workspace)
	}
	var coordX, coordY []float64
	if denseStates {
		if cap(workspace.coordX) < gridW {
			workspace.coordX = make([]float64, gridW)
		} else {
			workspace.coordX = workspace.coordX[:gridW]
		}
		if cap(workspace.coordY) < gridH {
			workspace.coordY = make([]float64, gridH)
		} else {
			workspace.coordY = workspace.coordY[:gridH]
		}
		coordX, coordY = workspace.coordX, workspace.coordY
		for i := range coordX {
			coordX[i] = r.From[0] + float64(minX+i)*r.Step
		}
		for i := range coordY {
			coordY[i] = r.From[1] + float64(minY+i)*r.Step
		}
	}
	useDenseCells := denseStates || denseExtra
	var detourX, detourY []float64
	if useDenseCells {
		if cap(workspace.detourX) < gridW {
			workspace.detourX = make([]float64, gridW)
		} else {
			workspace.detourX = workspace.detourX[:gridW]
		}
		if cap(workspace.detourY) < gridH {
			workspace.detourY = make([]float64, gridH)
		} else {
			workspace.detourY = workspace.detourY[:gridH]
		}
		detourX, detourY = workspace.detourX, workspace.detourY
		for i := range detourX {
			x := r.From[0] + float64(minX+i)*r.Step
			var d float64
			if x < detourMinX {
				d = detourMinX - x
			} else if x > detourMaxX {
				d = x - detourMaxX
			}
			detourX[i] = d * d
		}
		for i := range detourY {
			y := r.From[1] + float64(minY+i)*r.Step
			var d float64
			if y < detourMinY {
				d = detourMinY - y
			} else if y > detourMaxY {
				d = y - detourMaxY
			}
			detourY[i] = d * d
		}
	}
	var distMap map[state]float64
	var parentMap map[state]state
	if denseStates {
		workspace.beginStates(gridCells * 9)
		workspace.markState(startIdx)
		workspace.dist[startIdx] = 0
	} else {
		capHint := gridCells * 2
		if capHint < 16 {
			capHint = 16
		}
		if r.MaxStates > 0 && capHint > r.MaxStates {
			capHint = r.MaxStates
		}
		if capHint > 65536 {
			capHint = 65536
		}
		distMap = make(map[state]float64, capHint)
		parentMap = make(map[state]state, capHint)
		distMap[start] = 0
	}
	var extraCache map[[2]int]float64
	if extra != nil {
		if denseExtra {
			workspace.beginExtra(gridCells)
		} else {
			extraCache = make(map[[2]int]float64)
		}
	}
	useGridEdgeCache := denseStates && workspace != nil
	if useGridEdgeCache {
		workspace.beginGridEdges(gridCells * 8)
		workspace.beginHeap(gridCells * 9)
	}
	var dSeen []uint32
	var dGen uint32
	var dDist []float64
	var dParent []int32
	if denseStates {
		dSeen, dGen = workspace.seen, workspace.gen
		dDist, dParent = workspace.dist, workspace.parent
	}
	var eSeen []uint32
	var eValues []float64
	var eGen uint32
	if denseExtra {
		eSeen, eValues, eGen = workspace.extraSeen, workspace.extraValues, workspace.extraGen
	}
	var geSeen []uint32
	var geVal []uint8
	var geStamp uint32
	if useGridEdgeCache {
		geSeen, geVal, geStamp = workspace.gridEdgeSeen, workspace.gridEdgeVal, workspace.gridEdgeStamp
	}
	reconstruct := func(key state, extra int) []Point {
		if denseStates {
			keyIdx := stateIndex(key)
			count := 1
			for idx := keyIdx; idx != startIdx; {
				pIdx := dParent[idx]
				if pIdx < 0 {
					break
				}
				idx = int(pIdx)
				count++
			}
			out := make([]Point, count, count+extra)
			pos := count - 1
			idx := keyIdx
			out[pos] = point(stateFromIndex(idx))
			for idx != startIdx {
				pIdx := dParent[idx]
				if pIdx < 0 {
					break
				}
				idx = int(pIdx)
				pos--
				out[pos] = point(stateFromIndex(idx))
			}
			return out
		}
		count := 1
		for cursor := key; cursor != start; {
			cursor = parentMap[cursor]
			count++
		}
		out := make([]Point, count, count+extra)
		pos := count - 1
		cursor := key
		out[pos] = point(cursor)
		for cursor != start {
			cursor = parentMap[cursor]
			pos--
			out[pos] = point(cursor)
		}
		return out
	}
	var q []denseNode
	var qMap []node
	if denseStates {
		q = workspace.heap[:0]
		defer func() { workspace.heap = q }()
	}
	if denseStates {
		q = workspace.heapPush(q, denseNode{estimate: distance(r.From, r.To), id: int32(startIdx)})
	} else {
		qMap = append(qMap, node{state: start, estimate: distance(r.From, r.To), id: startIdx})
	}
	result.States = 1
	sequence := 0
	diagStep := r.Step * math.Sqrt2
	dirCosts := [8]float64{r.Step, diagStep, r.Step, diagStep, r.Step, diagStep, r.Step, diagStep}
	var dirCellOffsets [8]int
	if useDenseCells {
		for i, d := range solveStepDirs {
			dirCellOffsets[i] = d[0]*gridH + d[1]
		}
	}
	for len(q) > 0 || len(qMap) > 0 {
		if ctx.Err() != nil {
			return canceled()
		}
		var key state
		var curCost float64
		curIdx := 0
		if denseStates {
			var n denseNode
			n, q = workspace.heapPop(q)
			curIdx = int(n.id)
			if dSeen[curIdx] != dGen || n.cost > dDist[curIdx]+epsilon {
				continue
			}
			key = stateFromIndex(curIdx)
			curCost = n.cost
		} else {
			var n node
			n, qMap = solveHeapPop(qMap)
			key = n.state
			if old, ok := distMap[key]; !ok || n.cost > old+epsilon {
				continue
			}
			curCost = n.cost
		}
		var p Point
		keyCell := 0
		if denseStates {
			p = Point{coordX[key.x-minX], coordY[key.y-minY]}
		} else {
			p = point(key)
		}
		if useDenseCells {
			keyCell = (key.x-minX)*gridH + (key.y - minY)
		}
		toDX := p[0] - r.To[0]
		toDY := p[1] - r.To[1]
		if toDX*toDX+toDY*toDY <= tailRadiusSq {
			var tailBuf [4]Point
			tail := direct45Into(tailBuf[:0], p, r.To)
			tailClear := true
			for i := 1; i < len(tail); i++ {
				if !clear(tail[i-1], tail[i]) {
					tailClear = false
					break
				}
			}
			if tailClear {
				path := reconstruct(key, len(tail)-1)
				path = append(path, tail[1:]...)
				if extra != nil {
					// Do not smooth or shorten a cost-aware path: Optimize45 is
					// penalty-blind and would pull the route back into the
					// congested cells the cost just avoided. Grid path segments
					// were already cleared during search; Check reuses that
					// per-solve edge cache and falls back to baseClear for tails.
					var gridClear solveGridClear
					var gridClearPtr *solveGridClear
					if useGridEdgeCache {
						gridClear = solveGridClear{
							from: r.From, step: r.Step,
							minX: minX, minY: minY, maxX: maxX, maxY: maxY, gridH: gridH,
							coordX: coordX, coordY: coordY,
							geSeen: geSeen, geVal: geVal, geStamp: geStamp,
						}
						gridClearPtr = &gridClear
					}
					checkClear := baseClear
					if gridClearPtr != nil {
						// Grid segments are answered by gridClear; start/end point
						// checks and tail segments hit the per-solve edgeCache
						// already populated by tailClear and endpoint checks.
						checkClear = clear
					}
					if checkPath(ctx, r, path, checkClear, gridClearPtr) == nil {
						return found(path), nil
					}
					continue
				}
				if smooth, ok := Bevel45(path, clear); ok && Check(ctx, r, smooth, clear) == nil {
					optimized, err := Optimize45(ctx, r, smooth, clear)
					if err != nil {
						if ctx.Err() != nil {
							return canceled()
						}
						continue
					}
					return found(optimized), nil
				}
			}
		}
		headings := solveNextHeadings[key.heading][:solveNextHeadingNum[key.heading]]
		for _, hs := range headings {
			heading := int(hs)
			d := solveStepDirs[heading]
			k := state{key.x + d[0], key.y + d[1], heading}
			if k.x < minX || k.x > maxX || k.y < minY || k.y > maxY {
				continue
			}
			cellIdx := 0
			if useDenseCells {
				cellIdx = keyCell + dirCellOffsets[heading]
				if detourX[k.x-minX]+detourY[k.y-minY] > detourLimitSq {
					continue
				}
			}
			var t Point
			if denseStates {
				t = Point{coordX[k.x-minX], coordY[k.y-minY]}
			} else {
				t = point(k)
			}
			if !useDenseCells && !withinDetourBox(t, detourMinX, detourMaxX, detourMinY, detourMaxY, detourLimitSq) {
				continue
			}
			allowed := false
			if useGridEdgeCache {
				slot := 0
				if keyCell <= cellIdx {
					slot = keyCell*8 + heading
				} else {
					slot = cellIdx*8 + ((heading + 4) & 7)
				}
				state := uint8(0)
				if geSeen[slot] == geStamp {
					state = geVal[slot]
				}
				switch state {
				case 1:
					allowed = true
				case 2:
					allowed = false
				default:
					allowed = baseClear(p, t)
					geSeen[slot] = geStamp
					if allowed {
						geVal[slot] = 1
					} else {
						geVal[slot] = 2
					}
				}
			} else {
				allowed = clear(p, t)
			}
			if !allowed {
				continue
			}
			cost := curCost + dirCosts[heading]
			if extra != nil {
				if denseExtra {
					if eSeen[cellIdx] != eGen {
						eSeen[cellIdx] = eGen
						eValues[cellIdx] = extra(t)
					}
					cost += eValues[cellIdx]
				} else {
					pointKey := [2]int{k.x, k.y}
					extraCost, cached := extraCache[pointKey]
					if !cached {
						extraCost = extra(t)
						extraCache[pointKey] = extraCost
					}
					cost += extraCost
				}
			}
			var seen bool
			kIdx := 0
			if denseStates {
				kIdx = cellIdx*9 + heading
				if dSeen[kIdx] == dGen {
					if cost >= dDist[kIdx]-epsilon {
						continue
					}
					seen = true
				}
			} else {
				old, ok := distMap[k]
				seen = ok
				if seen && cost >= old-epsilon {
					continue
				}
			}
			if !seen && result.States >= r.MaxStates {
				result.Reason = "state-budget"
				return result, nil
			}
			if !seen {
				result.States++
			}
			if denseStates {
				dSeen[kIdx] = dGen
				dDist[kIdx] = cost
				dParent[kIdx] = int32(curIdx)
			} else {
				distMap[k], parentMap[k] = cost, key
			}
			sequence++
			gx, gy := t[0]-r.To[0], t[1]-r.To[1]
			estimate := cost + math.Sqrt(gx*gx+gy*gy)
			if denseStates {
				entry := denseNode{cost: cost, estimate: estimate, sequence: int32(sequence), id: int32(kIdx)}
				if seen {
					q = workspace.heapUpdate(q, entry)
				} else {
					q = workspace.heapPush(q, entry)
				}
			} else {
				qMap = solveHeapPush(qMap, node{state: k, cost: cost, estimate: estimate, sequence: sequence, id: kIdx})
			}
		}
	}
	if ctx.Err() != nil {
		return canceled()
	}
	result.Reason = "no-path-within-bounds"
	return result, nil
}
