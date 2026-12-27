package pcbsolve

import (
	"context"
	"fmt"
	"math"
	"math/rand"
	"sort"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbmodel"
)

// LaneCell identifies one lane cell on a specific copper layer. When a cell
// describes a port start/goal it may optionally carry the EscapePort corridor
// (Run) from the pad centre to the port end; flow path cells leave Run nil.
type LaneCell struct {
	Layer int
	Point pcbmodel.Point
	Run   []pcbmodel.Point
}

// LanePortIssue records why a declared start/goal port could not be mapped to
// any usable lane cell. Reasons are "unknown-layer", "out-of-grid",
// "no-clear-lane-cell" (all corridor cells blocked by geometry) or "occupied"
// (corridor cells exist but are blocked by the current request/earlier routes).
type LanePortIssue struct {
	Net    int            `json:"net"`
	Side   string         `json:"side"`
	Layer  int            `json:"layer"`
	Point  pcbmodel.Point `json:"point"`
	Reason string         `json:"reason"`
}

// LaneFlowNet groups the legal escape points of one net. The flow sends at most
// one unit through each net, so a result below len(req.Nets) is a capacity
// deficit, not a multi-net pairing artifact.
type LaneFlowNet struct {
	Starts []LaneCell
	Goals  []LaneCell
	// NoVias keeps the net on its start layer during sequential assignment;
	// layer-restricted nets set it together with starts/goals on one layer.
	NoVias bool
}

// LaneFlowRequest describes a cell-disjoint escape capacity check on a uniform
// lane grid. Width is the track width used for clearance; every net shares the
// same layer set and geometry. Blocked removes cells already used by earlier
// paths in a paired assignment.
type LaneFlowRequest struct {
	Pitch          float64
	Width          float64
	Shift          pcbmodel.Point
	OrthogonalOnly bool
	AvoidVias      bool
	// Seed shuffles the snapped start/goal nodes before the max-flow. Zero
	// keeps the sorted deterministic order; a nonzero seed reproduces a
	// specific variant across runs.
	Seed           int64
	Blocked        []LaneCell
	BlockedVia     []LaneCell
	BlockedCenters []LaneCell
	Nets           []LaneFlowNet
	shared         *laneDetailSharedBases
}

// LaneFlowResult reports the maximum number of cell-disjoint lane paths. A
// value below the net count is a hard capacity certificate; Cut lists lane
// cells on the reachable side of a minimum cut for diagnosis.
type LaneFlowResult struct {
	MaxFlow     int
	Unreachable []int
	Cut         []pcbmodel.Point
	// Paths holds the decomposed lane path for each net that received flow.
	// Paired reports whether that path ends at one of the net's own goals; a
	// false entry means the max-flow used another net's goal and the result is
	// only a capacity bound, not an assignment.
	Paths  [][]LaneCell
	Paired []bool
	// CutCells carries the binding cut with its copper layer, up to 64 cells.
	CutCells []LaneCell
	// PathCenters lists diagonal square-center resources consumed by each
	// returned path. Sequential assignments use it to block later paths from
	// reusing a crossing square.
	PathCenters [][]LaneCell
	// PortIssues lists start/goal ports that had no usable lane cell.
	PortIssues []LanePortIssue
	// DiagonalEdgesDisabled reports that the lane grid omitted diagonal edges
	// because pitch/sqrt(2) was below the required track-to-track center
	// spacing. Cell-disjoint orthogonal paths then keep at least pitch spacing;
	// keeping diagonal edges would allow adjacent diagonal/orthogonal paths to
	// pass closer than exact clearance.
	DiagonalEdgesDisabled bool
}

type flowPair struct {
	from, to, cap int
}

type flowTemplateMeta struct {
	baseA, baseB int
	via          bool
}

type flowStaticEdge struct {
	to, rev int32
}

// flowStaticTemplate is the immutable CSR adjacency of the static entity
// graph (capacity edges, crossing-center edges, lane/via edges). Per solve we
// only copy/mask residual caps and add tiny dynamic source/net/port edges.
type flowViaPair struct {
	edge, baseA int32
}

// viaBaseB returns the second base cell of the indexed via pair. Lane
// templates derive it from the target node (2*baseB); generic templates keep
// an explicit side slice because their test pairs need not encode that layout.
func (tpl *flowStaticTemplate) viaBaseB(index int) int {
	if tpl.viaBaseBs != nil {
		return int(tpl.viaBaseBs[index])
	}
	return int(tpl.edgeTo[int(tpl.viaPairs[index].edge)]) >> 1
}

type flowStaticTemplate struct {
	nodes       int
	offsets     []int32
	fwdEnd      []int32
	edgeTo      []int32
	edgeRev     []int32
	origCaps    []int8
	forwardCaps bool
	viaPairs    []flowViaPair
	viaBaseBs   []int32
}

const flowForwardEdgeBit int32 = -0x80000000

// origCap returns the initial residual capacity of a template edge. Lane
// templates mark forward unit-capacity edges with the sign bit of edgeRev
// instead of storing a separate capacity slice; generic templates retain
// arbitrary per-edge capacities in origCaps.
func (tpl *flowStaticTemplate) origCap(edge int) int8 {
	if tpl.forwardCaps {
		if tpl.edgeRev[edge] < 0 {
			return 1
		}
		return 0
	}
	return tpl.origCaps[edge]
}

func (tpl *flowStaticTemplate) edgeRevIndex(edge int) int {
	return int(tpl.edgeRev[edge] & 0x7fffffff)
}

type flowDynEdge struct {
	to, rev, orig int
}

type flowGraph struct {
	nodes          int
	template       *flowStaticTemplate
	capsTemplate   *flowStaticTemplate
	staticLen      int
	caps           []int8
	capsTouched    []int32
	capsTouchGen   []uint32
	capsTouchStamp uint32
	dynPairs       []flowPair
	dynOffsets     []int
	dynCursor      []int
	dynEdges       []flowDynEdge
	dynReady       bool
	queue          []int
	levels         []uint64
	levelStamp     uint32
	iter           []int
	iterGen        []uint32
	iterStamp      uint32
	revCount       []uint16
	revGen         []uint32
	revStamp       uint32
}

// flowGraphChanPool is a bounded GC-stable pool; sync.Pool clears entries on
// GC and caused repeated head/tail/edges/level allocations in profiles.
type flowGraphChanPool struct {
	ch chan *flowGraph
}

func newFlowGraphChanPool(max int) *flowGraphChanPool {
	return &flowGraphChanPool{ch: make(chan *flowGraph, max)}
}

var flowGraphPool = newFlowGraphChanPool(32)

func acquireFlowGraph(nodes int, template *flowStaticTemplate, dynHint int) *flowGraph {
	var g *flowGraph
	select {
	case g = <-flowGraphPool.ch:
	default:
		g = &flowGraph{}
	}
	g.reset(nodes, template, dynHint)
	return g
}

func releaseFlowGraph(g *flowGraph) {
	if g == nil {
		return
	}
	select {
	case flowGraphPool.ch <- g:
	default:
	}
}

func (g *flowGraph) reset(nodes int, template *flowStaticTemplate, dynHint int) {
	if dynHint < 0 {
		dynHint = 0
	}
	if len(g.levels) < nodes {
		g.levels = make([]uint64, nodes)
		g.iter = make([]int, nodes)
		g.iterGen = make([]uint32, nodes)
	}
	if len(g.dynOffsets) < nodes+1 {
		g.dynOffsets = make([]int, nodes+1)
		g.dynCursor = make([]int, nodes)
	}
	g.nodes = nodes
	g.template = template
	g.staticLen = 0
	if template != nil {
		g.staticLen = len(template.edgeTo)
	}
	if template == nil {
		g.capsTemplate = nil
		g.caps = g.caps[:0]
	} else if g.capsTemplate == template && len(g.caps) >= g.staticLen {
		for _, ei := range g.capsTouched {
			g.caps[ei] = template.origCap(int(ei))
		}
		g.caps = g.caps[:g.staticLen]
	} else {
		if cap(g.caps) < g.staticLen {
			g.caps = make([]int8, g.staticLen)
		} else {
			g.caps = g.caps[:g.staticLen]
		}
		if template.forwardCaps {
			for i := range g.caps {
				g.caps[i] = template.origCap(i)
			}
		} else {
			copy(g.caps, template.origCaps)
		}
		g.capsTemplate = template
	}
	g.capsTouched = g.capsTouched[:0]
	g.capsTouchStamp++
	if g.capsTouchStamp == 0 {
		clear(g.capsTouchGen)
		g.capsTouchStamp = 1
	}
	if len(g.capsTouchGen) < g.staticLen {
		g.capsTouchGen = make([]uint32, g.staticLen)
	}
	if len(g.revGen) < nodes {
		g.revGen = make([]uint32, nodes)
		g.revCount = make([]uint16, nodes)
	}
	g.revStamp++
	if g.revStamp == 0 {
		clear(g.revGen)
		g.revStamp = 1
	}
	g.dynPairs = g.dynPairs[:0]
	if cap(g.dynPairs) < dynHint {
		g.dynPairs = make([]flowPair, 0, dynHint)
	}
	g.dynEdges = g.dynEdges[:0]
	g.dynReady = false
	g.queue = g.queue[:0]
}

func (g *flowGraph) adjustRevCount(v, delta int) {
	if g.revGen[v] != g.revStamp {
		g.revGen[v] = g.revStamp
		g.revCount[v] = 0
	}
	g.revCount[v] = uint16(int(g.revCount[v]) + delta)
}

func (g *flowGraph) touchCap(edgeIndex int) {
	if g.capsTouchGen[edgeIndex] == g.capsTouchStamp {
		return
	}
	g.capsTouchGen[edgeIndex] = g.capsTouchStamp
	g.capsTouched = append(g.capsTouched, int32(edgeIndex))
}

func (g *flowGraph) addEdge(from, to, cap int) {
	g.dynPairs = append(g.dynPairs, flowPair{from: from, to: to, cap: cap})
	g.dynReady = false
}

func (g *flowGraph) maskStaticPair(tpl *flowStaticTemplate, fi int) {
	rev := tpl.edgeRevIndex(fi)
	g.caps[fi] = -1
	g.caps[rev] = -1
	g.touchCap(fi)
	g.touchCap(rev)
}

func (g *flowGraph) maskStatic(blockedNode, blockedVia []bool, avoidVias bool) {
	tpl := g.template
	if tpl == nil {
		return
	}
	if len(blockedNode) > 0 {
		for entity, blocked := range blockedNode {
			if !blocked {
				continue
			}
			first := 2 * entity
			if first >= tpl.nodes {
				break
			}
			last := first + 1
			if last >= tpl.nodes {
				last = tpl.nodes - 1
			}
			for node := first; node <= last; node++ {
				for ei := tpl.offsets[node]; ei < tpl.offsets[node+1]; ei++ {
					fi := int(ei)
					rev := tpl.edgeRevIndex(fi)
					if g.caps[fi] != -1 {
						g.caps[fi] = -1
						g.touchCap(fi)
					}
					if g.caps[rev] != -1 {
						g.caps[rev] = -1
						g.touchCap(rev)
					}
				}
			}
		}
	}
	if avoidVias {
		for _, vp := range tpl.viaPairs {
			g.maskStaticPair(tpl, int(vp.edge))
		}
		return
	}
	limit := int32(len(blockedVia))
	for i := range tpl.viaPairs {
		vp := &tpl.viaPairs[i]
		baseB := int32(tpl.viaBaseB(i))
		if vp.baseA >= 0 && vp.baseA < limit && blockedVia[vp.baseA] ||
			baseB >= 0 && baseB < limit && blockedVia[baseB] {
			g.maskStaticPair(tpl, int(vp.edge))
		}
	}
}

func (g *flowGraph) finalizeDynamic() {
	if g.dynReady {
		return
	}
	nodes := g.nodes
	offsets := g.dynOffsets[:nodes+1]
	for i := range offsets {
		offsets[i] = 0
	}
	for i := range g.dynPairs {
		p := &g.dynPairs[i]
		offsets[p.from+1]++
		offsets[p.to+1]++
	}
	for i := 0; i < nodes; i++ {
		offsets[i+1] += offsets[i]
	}
	cursor := g.dynCursor[:nodes]
	copy(cursor, offsets[:nodes])
	edgeCount := len(g.dynPairs) * 2
	if cap(g.dynEdges) < edgeCount {
		g.dynEdges = make([]flowDynEdge, edgeCount)
	} else {
		g.dynEdges = g.dynEdges[:edgeCount]
	}
	totalCap := g.staticLen + edgeCount
	if cap(g.caps) < totalCap {
		newCaps := make([]int8, totalCap)
		copy(newCaps, g.caps[:g.staticLen])
		g.caps = newCaps
	} else {
		g.caps = g.caps[:totalCap]
	}
	for i := range g.dynPairs {
		p := &g.dynPairs[i]
		fi := cursor[p.from]
		cursor[p.from]++
		ri := cursor[p.to]
		cursor[p.to]++
		g.dynEdges[fi] = flowDynEdge{to: p.to, rev: ri, orig: p.cap}
		g.dynEdges[ri] = flowDynEdge{to: p.from, rev: fi, orig: 0}
		g.caps[g.staticLen+fi] = int8(p.cap)
		g.caps[g.staticLen+ri] = 0
	}
	g.dynReady = true
}

func (g *flowGraph) levelOf(node int) int {
	if node < 0 || node >= g.nodes || node >= len(g.levels) {
		return -1
	}
	slot := g.levels[node]
	if uint32(slot>>32) != g.levelStamp {
		return -1
	}
	return int(uint32(slot))
}

func (g *flowGraph) bfs(s, t int) bool {
	g.levelStamp++
	if g.levelStamp == 0 {
		clear(g.levels)
		g.levelStamp = 1
	}
	stamp := g.levelStamp
	stampBits := uint64(stamp) << 32
	levels := g.levels
	caps := g.caps
	levels[s] = stampBits
	queue := g.queue[:0]
	queue = append(queue, s)
	tplNodes := 0
	var tplOffsets, tplFwdEnd, tplEdgeTo []int32
	if tpl := g.template; tpl != nil {
		tplNodes = tpl.nodes
		tplOffsets = tpl.offsets
		tplFwdEnd = tpl.fwdEnd
		tplEdgeTo = tpl.edgeTo
	}
	revCount, revGen, revStamp := g.revCount, g.revGen, g.revStamp
	dynOffsets, dynEdges, staticLen := g.dynOffsets, g.dynEdges, g.staticLen
	for qi := 0; qi < len(queue); qi++ {
		v := queue[qi]
		nextLevel := uint32(levels[v]) + 1
		if v < tplNodes {
			start := int(tplOffsets[v])
			end := int(tplOffsets[v+1])
			fwdEnd := end
			if tplFwdEnd != nil {
				fwdEnd = int(tplFwdEnd[v])
			}
			for ei := start; ei < fwdEnd; ei++ {
				if caps[ei] <= 0 {
					continue
				}
				to := int(tplEdgeTo[ei])
				if uint32(levels[to]>>32) != stamp {
					levels[to] = stampBits | uint64(nextLevel)
					if to == t {
						g.queue = queue
						return true
					}
					queue = append(queue, to)
				}
			}
			if tplFwdEnd != nil && revGen[v] == revStamp && revCount[v] > 0 {
				for ei := fwdEnd; ei < end; ei++ {
					if caps[ei] <= 0 {
						continue
					}
					to := int(tplEdgeTo[ei])
					if uint32(levels[to]>>32) != stamp {
						levels[to] = stampBits | uint64(nextLevel)
						if to == t {
							g.queue = queue
							return true
						}
						queue = append(queue, to)
					}
				}
			}
		}
		startDy, endDy := dynOffsets[v], dynOffsets[v+1]
		for di := startDy; di < endDy; di++ {
			if caps[staticLen+di] <= 0 {
				continue
			}
			to := dynEdges[di].to
			if uint32(levels[to]>>32) != stamp {
				levels[to] = stampBits | uint64(nextLevel)
				if to == t {
					g.queue = queue
					return true
				}
				queue = append(queue, to)
			}
		}
	}
	g.queue = queue
	return uint32(levels[t]>>32) == stamp
}

func (g *flowGraph) beginIter() {
	g.iterStamp++
	if g.iterStamp == 0 {
		clear(g.iterGen)
		g.iterStamp = 1
	}
}

func (g *flowGraph) initIter(v int) {
	if g.iterGen[v] == g.iterStamp {
		return
	}
	g.iterGen[v] = g.iterStamp
	tpl := g.template
	if tpl != nil && v < tpl.nodes && tpl.offsets[v] < tpl.offsets[v+1] {
		g.iter[v] = int(tpl.offsets[v])
		return
	}
	g.iter[v] = g.staticLen + g.dynOffsets[v]
}

func (g *flowGraph) dfs(v, t, f int) int {
	if v == t {
		return f
	}
	g.initIter(v)
	stamp := g.levelStamp
	levels := g.levels
	caps := g.caps
	iter := g.iter
	staticLen := g.staticLen
	levelV := uint32(levels[v]) + 1
	tpl := g.template
	var tplEdgeTo, tplEdgeRev []int32
	staticEnd, fwdEnd := 0, 0
	if tpl != nil && v < tpl.nodes && iter[v] < staticLen {
		tplEdgeTo, tplEdgeRev = tpl.edgeTo, tpl.edgeRev
		staticEnd = int(tpl.offsets[v+1])
		if tpl.fwdEnd != nil {
			fwdEnd = int(tpl.fwdEnd[v])
		} else {
			fwdEnd = staticEnd
		}
	}
	revCount, revGen, revStamp := g.revCount, g.revGen, g.revStamp
	for {
		pos := iter[v]
		if pos < staticLen {
			if pos >= fwdEnd && (revGen[v] != revStamp || revCount[v] == 0) {
				iter[v] = staticLen + g.dynOffsets[v]
				continue
			}
			to := int(tplEdgeTo[pos])
			toLevel := levels[to]
			if uint32(toLevel>>32) == stamp && uint32(toLevel) == levelV {
				if capPos := caps[pos]; capPos > 0 {
					pass := f
					if capV := int(capPos); capV < pass {
						pass = capV
					}
					d := g.dfs(to, t, pass)
					if d > 0 {
						rev := int(tplEdgeRev[pos] & 0x7fffffff)
						if tplEdgeRev[pos] < 0 {
							if caps[rev] == 0 {
								g.adjustRevCount(to, 1)
							}
						} else if caps[pos] == int8(d) {
							g.adjustRevCount(v, -1)
						}
						g.touchCap(pos)
						g.touchCap(rev)
						caps[pos] -= int8(d)
						caps[rev] += int8(d)
						return d
					}
				}
			}
			next := pos + 1
			if next >= staticEnd {
				next = staticLen + g.dynOffsets[v]
			}
			iter[v] = next
			continue
		}
		di := pos - staticLen
		if di < g.dynOffsets[v] || di >= g.dynOffsets[v+1] {
			return 0
		}
		to := g.dynEdges[di].to
		toLevel := levels[to]
		if uint32(toLevel>>32) == stamp && uint32(toLevel) == levelV {
			if capPos := caps[pos]; capPos > 0 {
				pass := f
				if capV := int(capPos); capV < pass {
					pass = capV
				}
				d := g.dfs(to, t, pass)
				if d > 0 {
					e := &g.dynEdges[di]
					caps[pos] -= int8(d)
					caps[staticLen+e.rev] += int8(d)
					return d
				}
			}
		}
		iter[v] = pos + 1
	}
}

func (g *flowGraph) maxFlow(s, t int) int {
	total, _ := g.maxFlowContext(context.Background(), s, t)
	return total
}

func (g *flowGraph) maxFlowContext(ctx context.Context, s, t int) (int, error) {
	g.finalizeDynamic()
	total := 0
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		if !g.bfs(s, t) {
			break
		}
		g.beginIter()
		for {
			if err := ctx.Err(); err != nil {
				return total, err
			}
			f := g.dfs(s, t, math.MaxInt32)
			if f == 0 {
				break
			}
			total += f
		}
	}
	return total, nil
}

type flowTemplateGroup struct {
	pairs []flowPair
	meta  []flowTemplateMeta
}

var flowTemplateCursorPool = make(chan []int32, 8)

func acquireFlowTemplateCursor(n int) []int32 {
	select {
	case buf := <-flowTemplateCursorPool:
		if cap(buf) >= n {
			return buf[:n]
		}
	default:
	}
	return make([]int32, n)
}

func releaseFlowTemplateCursor(buf []int32) {
	select {
	case flowTemplateCursorPool <- buf[:0]:
	default:
	}
}

func buildFlowStaticTemplate(pairs []flowPair, meta []flowTemplateMeta, nodes int) *flowStaticTemplate {
	return buildFlowStaticTemplateGroups([]flowTemplateGroup{{pairs: pairs, meta: meta}}, nodes)
}

func buildFlowStaticTemplateGroups(groups []flowTemplateGroup, nodes int) *flowStaticTemplate {
	if nodes <= 0 {
		return nil
	}
	totalPairs := 0
	for i := range groups {
		totalPairs += len(groups[i].pairs)
	}
	offsets := make([]int32, nodes+1)
	fwdEnd := make([]int32, nodes)
	for gi := range groups {
		pairs := groups[gi].pairs
		for i := range pairs {
			p := &pairs[i]
			offsets[p.from+1]++
			offsets[p.to+1]++
			fwdEnd[p.from]++
		}
	}
	for i := 0; i < nodes; i++ {
		offsets[i+1] += offsets[i]
	}
	for v := 0; v < nodes; v++ {
		fwdEnd[v] += offsets[v]
	}
	cursorF := acquireFlowTemplateCursor(nodes)
	cursorR := acquireFlowTemplateCursor(nodes)
	defer releaseFlowTemplateCursor(cursorF)
	defer releaseFlowTemplateCursor(cursorR)
	copy(cursorF, offsets[:nodes])
	copy(cursorR, fwdEnd)
	edgeTo := make([]int32, totalPairs*2)
	edgeRev := make([]int32, totalPairs*2)
	origCaps := make([]int8, totalPairs*2)
	viaCount := 0
	for gi := range groups {
		for i := range groups[gi].meta {
			if groups[gi].meta[i].via {
				viaCount++
			}
		}
	}
	viaPairs := make([]flowViaPair, 0, viaCount)
	var viaBaseBs []int32
	if viaCount > 0 {
		viaBaseBs = make([]int32, 0, viaCount)
	}
	for gi := range groups {
		pairs := groups[gi].pairs
		meta := groups[gi].meta
		for i := range pairs {
			p := &pairs[i]
			fi := cursorF[p.from]
			cursorF[p.from]++
			ri := cursorR[p.to]
			cursorR[p.to]++
			edgeTo[fi], edgeRev[fi] = int32(p.to), int32(ri)
			edgeTo[ri], edgeRev[ri] = int32(p.from), int32(fi)
			origCaps[fi] = int8(p.cap)
			if meta[i].via {
				viaPairs = append(viaPairs, flowViaPair{
					edge: int32(fi), baseA: int32(meta[i].baseA),
				})
				viaBaseBs = append(viaBaseBs, int32(meta[i].baseB))
			}
		}
	}
	return &flowStaticTemplate{
		nodes: nodes, offsets: offsets, fwdEnd: fwdEnd, edgeTo: edgeTo, edgeRev: edgeRev, origCaps: origCaps,
		viaPairs: viaPairs, viaBaseBs: viaBaseBs,
	}
}

var (
	flowTemplateOffsetPool  = newLaneSlicePool[int32](8, 1<<18, false)
	flowTemplateFwdEndPool  = newLaneSlicePool[int32](8, 1<<18, false)
	flowTemplateEdgeToPool  = newLaneSlicePool[int32](4, 1<<18, false)
	flowTemplateEdgeRevPool = newLaneSlicePool[int32](4, 1<<18, false)
	flowTemplateViaPool     = newLaneSlicePool[flowViaPair](8, 1<<16, false)
	laneBasePassablePool    = newLaneSlicePool[bool](8, 1<<18, false)
	laneBaseCenterPool      = newLaneSlicePool[bool](8, 1<<16, false)
	laneBaseNeighborPool    = newLaneSlicePool[uint8](8, 1<<18, false)
)

func releaseLaneFlowStaticTemplate(tpl *flowStaticTemplate) {
	if tpl == nil {
		return
	}
	flowTemplateOffsetPool.put(tpl.offsets)
	flowTemplateFwdEndPool.put(tpl.fwdEnd)
	flowTemplateEdgeToPool.put(tpl.edgeTo)
	flowTemplateEdgeRevPool.put(tpl.edgeRev)
	flowTemplateViaPool.put(tpl.viaPairs)
	tpl.offsets = nil
	tpl.fwdEnd = nil
	tpl.edgeTo = nil
	tpl.edgeRev = nil
	tpl.viaPairs = nil
	tpl.viaBaseBs = nil
}

func releaseLaneBaseGrid(grid *laneBaseGrid) {
	if grid == nil {
		return
	}
	releaseLaneFlowStaticTemplate(grid.staticTemplate)
	grid.staticTemplate = nil
	laneBasePassablePool.put(grid.passable)
	grid.passable = nil
	laneBaseCenterPool.put(grid.centerUsed)
	grid.centerUsed = nil
	if grid.edges != nil {
		releaseLaneBaseEdgeBuffer(grid.edges)
		grid.edges = nil
	}
}

func buildLaneFlowStaticTemplate(grid *laneBaseGrid) *flowStaticTemplate {
	if grid == nil {
		return nil
	}
	nodeCount := len(grid.passable)
	entityCount := nodeCount + len(grid.centerUsed)
	nodes := 2 * entityCount
	if nodes <= 0 {
		return nil
	}
	offsets := flowTemplateOffsetPool.get(nodes + 1)
	offsets = offsets[:nodes+1]
	clear(offsets)
	fwdEnd := flowTemplateFwdEndPool.get(nodes)
	fwdEnd = fwdEnd[:nodes]
	clear(fwdEnd)
	totalPairs, viaPairCount := 0, 0
	for baseIdx, ok := range grid.passable {
		if !ok {
			continue
		}
		from := 2 * baseIdx
		totalPairs++
		offsets[from+1]++
		offsets[from+2]++
		fwdEnd[from]++
	}
	for ci, used := range grid.centerUsed {
		if !used {
			continue
		}
		from := 2 * (nodeCount + ci)
		totalPairs++
		offsets[from+1]++
		offsets[from+2]++
		fwdEnd[from]++
	}
	for i := range grid.edges {
		e := &grid.edges[i]
		fromCell, toCell := e.fromCell(), int(e.to)
		from := 2*fromCell + 1
		to := 2 * toCell
		totalPairs++
		offsets[from+1]++
		offsets[to+1]++
		fwdEnd[from]++
		if e.viaEdge() {
			viaPairCount++
		}
	}
	for i := 0; i < nodes; i++ {
		offsets[i+1] += offsets[i]
	}
	for v := 0; v < nodes; v++ {
		fwdEnd[v] += offsets[v]
	}
	edgeTo := flowTemplateEdgeToPool.get(totalPairs * 2)
	edgeTo = edgeTo[:totalPairs*2]
	edgeRev := flowTemplateEdgeRevPool.get(totalPairs * 2)
	edgeRev = edgeRev[:totalPairs*2]
	viaPairs := flowTemplateViaPool.get(viaPairCount)
	viaPairs = viaPairs[:viaPairCount]
	viaIdx := 0
	cursorF := acquireFlowTemplateCursor(nodes)
	cursorR := acquireFlowTemplateCursor(nodes)
	defer releaseFlowTemplateCursor(cursorF)
	defer releaseFlowTemplateCursor(cursorR)
	copy(cursorF, offsets[:nodes])
	copy(cursorR, fwdEnd)
	for baseIdx, ok := range grid.passable {
		if !ok {
			continue
		}
		from, to := 2*baseIdx, 2*baseIdx+1
		fi := int(cursorF[from])
		cursorF[from]++
		ri := int(cursorR[to])
		cursorR[to]++
		edgeTo[fi], edgeRev[fi] = int32(to), int32(ri)|flowForwardEdgeBit
		edgeTo[ri], edgeRev[ri] = int32(from), int32(fi)
	}
	for ci, used := range grid.centerUsed {
		if !used {
			continue
		}
		from := 2 * (nodeCount + ci)
		to := from + 1
		fi := int(cursorF[from])
		cursorF[from]++
		ri := int(cursorR[to])
		cursorR[to]++
		edgeTo[fi], edgeRev[fi] = int32(to), int32(ri)|flowForwardEdgeBit
		edgeTo[ri], edgeRev[ri] = int32(from), int32(fi)
	}
	for i := range grid.edges {
		e := &grid.edges[i]
		fromCell, toCell := e.fromCell(), int(e.to)
		from, to := 2*fromCell+1, 2*toCell
		fi := int(cursorF[from])
		cursorF[from]++
		ri := int(cursorR[to])
		cursorR[to]++
		edgeTo[fi], edgeRev[fi] = int32(to), int32(ri)|flowForwardEdgeBit
		edgeTo[ri], edgeRev[ri] = int32(from), int32(fi)
		if e.viaEdge() {
			viaPairs[viaIdx] = flowViaPair{edge: int32(fi), baseA: int32(fromCell)}
			viaIdx++
		}
	}
	return &flowStaticTemplate{
		nodes: nodes, offsets: offsets, fwdEnd: fwdEnd, edgeTo: edgeTo, edgeRev: edgeRev, forwardCaps: true,
		viaPairs: viaPairs,
	}
}
func buildLaneFlowTemplate(grid *laneBaseGrid) ([]flowPair, []flowTemplateMeta) {
	nodeCount := len(grid.layers) * grid.nx * grid.ny
	in := func(base int) int { return 2 * base }
	out := func(base int) int { return 2*base + 1 }
	capacity := len(grid.passable) + len(grid.centerUsed) + len(grid.edges)
	pairs := make([]flowPair, 0, capacity)
	meta := make([]flowTemplateMeta, 0, capacity)
	for baseIdx, ok := range grid.passable {
		if ok {
			pairs = append(pairs, flowPair{from: in(baseIdx), to: out(baseIdx), cap: 1})
			meta = append(meta, flowTemplateMeta{baseA: baseIdx, baseB: baseIdx})
		}
	}
	for ci, used := range grid.centerUsed {
		if used {
			entity := nodeCount + ci
			pairs = append(pairs, flowPair{from: in(entity), to: out(entity), cap: 1})
			meta = append(meta, flowTemplateMeta{baseA: -1, baseB: -1})
		}
	}
	for _, edge := range grid.edges {
		from, to := edge.fromCell(), int(edge.to)
		pairs = append(pairs, flowPair{from: out(from), to: in(to), cap: 1})
		meta = append(meta, flowTemplateMeta{baseA: from, baseB: to, via: edge.viaEdge()})
	}
	return pairs, meta
}

// LaneMaxFlow builds the union lane graph on every signal layer, splits each
// lane cell to enforce capacity 1, and runs a max-flow from the net start sets
// to the goal sets. All pads are treated as other-net obstacles, so the result
// is the shared corridor capacity rather than a per-net free-space estimate.
func LaneMaxFlow(board pcbmodel.Board, req LaneFlowRequest) LaneFlowResult {
	result, _ := LaneMaxFlowContext(context.Background(), board, req)
	return result
}

// LaneMaxFlowContext is LaneMaxFlow with cancellation checked throughout grid
// construction, graph building and max-flow augmentation. A cancelled call
// returns the context error rather than a partial flow value.
func LaneMaxFlowContext(ctx context.Context, board pcbmodel.Board, req LaneFlowRequest) (LaneFlowResult, error) {
	if req.Pitch <= 0 || len(req.Nets) == 0 {
		return LaneFlowResult{}, nil
	}
	if err := ctx.Err(); err != nil {
		return LaneFlowResult{}, err
	}
	base, ok := buildLaneBaseGridContext(ctx, board, req)
	if !ok {
		if err := ctx.Err(); err != nil {
			return LaneFlowResult{}, err
		}
		return LaneFlowResult{}, nil
	}
	return laneMaxFlowWithBaseContext(ctx, board, req, &base)
}

// laneBaseEdge is one directed geometric adjacency edge of the lane grid.
// via marks an edge between two copper layers; it is disabled when the call
// forbids vias or when either endpoint is in BlockedVia.
const laneBaseEdgeViaFlag int32 = -1 << 31

type laneBaseEdge struct {
	from, to int32
}

func makeLaneBaseEdge(from, to int, via bool) laneBaseEdge {
	f := int32(from)
	if via {
		f |= laneBaseEdgeViaFlag
	}
	return laneBaseEdge{from: f, to: int32(to)}
}

func (e laneBaseEdge) fromCell() int { return int(e.from & ^laneBaseEdgeViaFlag) }
func (e laneBaseEdge) viaEdge() bool { return e.from < 0 }

// laneBaseGrid caches the geometry-dependent passability and adjacency of one
// shifted lane grid. LaneAssign reuses it across the full max-flow and every
// per-net max-flow at the same phase; only Blocked/BlockedVia/Nets differ.
type laneBaseGrid struct {
	layers           []int
	nx, ny           int
	origin           pcbmodel.Point
	passable         []bool
	centerUsed       []bool
	edges            []laneBaseEdge
	diagonalDisabled bool
	trackSpacing     float64
	staticTemplate   *flowStaticTemplate
}

// laneTrackSpacing returns the center-to-center distance two equal-width lane
// tracks need on the same copper layer.
func laneTrackSpacing(board pcbmodel.Board, width float64) float64 {
	if width < board.Rules.TrackWidthMinimum {
		width = board.Rules.TrackWidthMinimum
	}
	return width + trackSpacing(board.Rules)
}

// laneDiagonalEdgesClear reports whether cell-disjoint paths using diagonal
// edges have a guaranteed minimum separation of pitch/sqrt(2) that still meets
// the required track spacing. When false, diagonal edges are omitted so
// orthogonal cell-disjoint paths keep at least one full pitch of spacing.
func laneDiagonalEdgesClear(pitch, spacing float64) bool {
	return pitch/math.Sqrt2 >= spacing-1e-9
}

// laneClearanceLimitations describes when the lane grid spacing model cannot
// certify exact track clearance.
func laneClearanceLimitations(board pcbmodel.Board, pitch, width float64) []string {
	spacing := laneTrackSpacing(board, width)
	var notes []string
	if pitch < spacing-1e-9 {
		notes = append(notes, fmt.Sprintf("lane pitch %.2f is below required track spacing %.2f; cell-disjoint lane capacity is optimistic even without diagonal edges", pitch, spacing))
	} else if !laneDiagonalEdgesClear(pitch, spacing) {
		notes = append(notes, fmt.Sprintf("diagonal lane edges disabled: pitch/sqrt(2)=%.2f is below required track spacing %.2f; cell-disjoint orthogonal paths keep %.2f spacing", pitch/math.Sqrt2, spacing, pitch))
	}
	return notes
}

func buildLaneBaseGrid(board pcbmodel.Board, req LaneFlowRequest) (laneBaseGrid, bool) {
	grid, ok := buildLaneBaseGridContext(context.Background(), board, req)
	return grid, ok
}

type laneDetailBaseGridCacheKey struct {
	board          string
	pitch          float64
	width          float64
	shiftX, shiftY float64
	orthogonal     bool
	avoidVias      bool
}

func (s *laneDetailSharedBases) baseGridStats() (hits, misses, size, evictions int) {
	if s == nil {
		return 0, 0, 0, 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.baseGridHits, s.baseGridMisses, s.baseGrids.size(), s.baseGrids.evictions
}

func (s *laneDetailSharedBases) getOrBuildLaneBaseGrid(ctx context.Context, board pcbmodel.Board, req LaneFlowRequest, build func() (laneBaseGrid, bool)) (laneBaseGrid, bool) {
	if s == nil {
		return build()
	}
	width := req.Width
	if width < board.Rules.TrackWidthMinimum {
		width = board.Rules.TrackWidthMinimum
	}
	key := laneDetailBaseGridCacheKey{
		board: board.SemanticHash, pitch: req.Pitch, width: width,
		shiftX: req.Shift[0], shiftY: req.Shift[1],
		orthogonal: req.OrthogonalOnly, avoidVias: req.AvoidVias,
	}
	s.mu.Lock()
	if grid, ok := s.baseGrids.get(key); ok {
		s.baseGridHits++
		s.mu.Unlock()
		return grid, true
	}
	s.baseGridMisses++
	s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return laneBaseGrid{}, false
	}
	grid, ok := build()
	if !ok {
		return laneBaseGrid{}, false
	}
	s.mu.Lock()
	if existing, ok := s.baseGrids.get(key); ok {
		s.baseGridHits++
		s.mu.Unlock()
		return existing, true
	}
	s.baseGrids.put(key, grid)
	s.mu.Unlock()
	return grid, true
}

func buildLaneBaseGridContext(ctx context.Context, board pcbmodel.Board, req LaneFlowRequest) (laneBaseGrid, bool) {
	if err := ctx.Err(); err != nil {
		return laneBaseGrid{}, false
	}
	if req.shared != nil {
		return req.shared.getOrBuildLaneBaseGrid(ctx, board, req, func() (laneBaseGrid, bool) {
			return buildLaneBaseGridUncached(ctx, board, req)
		})
	}
	return buildLaneBaseGridUncached(ctx, board, req)
}

var laneBaseEdgePool = make(chan []laneBaseEdge, 8)

func acquireLaneBaseEdgeBuffer(capacity int) []laneBaseEdge {
	if capacity < 0 {
		capacity = 0
	}
	select {
	case buf := <-laneBaseEdgePool:
		if cap(buf) >= capacity {
			return buf[:0]
		}
	default:
	}
	return make([]laneBaseEdge, 0, capacity)
}

func releaseLaneBaseEdgeBuffer(buf []laneBaseEdge) {
	select {
	case laneBaseEdgePool <- buf[:0]:
	default:
	}
}

func buildLaneBaseGridUncached(ctx context.Context, board pcbmodel.Board, req LaneFlowRequest) (laneBaseGrid, bool) {
	return buildLaneBaseGridUncachedMode(ctx, board, req, false)
}

func buildLaneBaseGridUncachedKeepEdges(ctx context.Context, board pcbmodel.Board, req LaneFlowRequest) (laneBaseGrid, bool) {
	return buildLaneBaseGridUncachedMode(ctx, board, req, true)
}

func buildLaneBaseGridUncachedMode(ctx context.Context, board pcbmodel.Board, req LaneFlowRequest, keepEdges bool) (laneBaseGrid, bool) {
	if err := ctx.Err(); err != nil {
		return laneBaseGrid{}, false
	}
	var layers []int
	for _, layer := range board.Stackup.Copper {
		if layer.Role == "signal" {
			layers = append(layers, layer.ID)
		}
	}
	if req.Pitch <= 0 || len(layers) == 0 {
		return laneBaseGrid{}, false
	}
	width := req.Width
	if width < board.Rules.TrackWidthMinimum {
		width = board.Rules.TrackWidthMinimum
	}
	demand := Demand{ID: "lane-flow", Net: "\x00lane-flow", Width: width, Layers: layers}
	origin := pcbmodel.Point{board.Outline.BBox.MinX + req.Shift[0], board.Outline.BBox.MinY + req.Shift[1]}
	nx := int(math.Ceil((board.Outline.BBox.MaxX-origin[0])/req.Pitch)) + 1
	ny := int(math.Ceil((board.Outline.BBox.MaxY-origin[1])/req.Pitch)) + 1
	pointOf := func(x, y int) pcbmodel.Point {
		return pcbmodel.Point{origin[0] + float64(x)*req.Pitch, origin[1] + float64(y)*req.Pitch}
	}
	cellBase := func(layerIndex, x, y int) int {
		return (layerIndex*ny+y)*nx + x
	}
	var runtimeBuf [8]segmentClearRuntime
	var runtimes []segmentClearRuntime
	if len(layers) <= len(runtimeBuf) {
		runtimes = runtimeBuf[:len(layers)]
	} else {
		runtimes = make([]segmentClearRuntime, len(layers))
	}
	for i, layer := range layers {
		var base *segmentClearBase
		if req.shared != nil {
			base = req.shared.getOrBuild(board, demand, layer)
		} else {
			base = buildSegmentClearBase(board, demand, layer)
		}
		runtimes[i].begin(base, nil)
	}
	centerPerLayer := 0
	if nx >= 2 && ny >= 2 {
		centerPerLayer = (nx - 1) * (ny - 1)
	}
	nodeCount := len(layers) * nx * ny
	layerPassable := make([]int, len(layers))
	passableCount := 0
	passable := laneBasePassablePool.get(nodeCount)
	passable = passable[:nodeCount]
	for li := range layers {
		for x := 0; x < nx; x++ {
			if err := ctx.Err(); err != nil {
				return laneBaseGrid{}, false
			}
			for y := 0; y < ny; y++ {
				p := pointOf(x, y)
				base := cellBase(li, x, y)
				ok := runtimes[li].clearPoint(p)
				passable[base] = ok
				if ok {
					layerPassable[li]++
					passableCount++
				}
			}
		}
	}
	dirs := [][2]int{{1, 0}, {0, 1}, {-1, 0}, {0, -1}}
	spacing := laneTrackSpacing(board, width)
	diagonalDisabled := false
	if !req.OrthogonalOnly {
		if laneDiagonalEdgesClear(req.Pitch, spacing) {
			dirs = [][2]int{{1, 0}, {1, 1}, {0, 1}, {-1, 1}, {-1, 0}, {-1, -1}, {0, -1}, {1, -1}}
		} else {
			diagonalDisabled = true
		}
	}
	centerCount := len(layers) * centerPerLayer
	centerUsed := laneBaseCenterPool.get(centerCount)
	centerUsed = centerUsed[:centerCount]
	for i := range centerUsed {
		centerUsed[i] = false
	}
	// Clearance is symmetric, so evaluate each undirected grid neighbor once
	// and remember both directed edge results in a bitmask. The edge-building
	// loop below still walks cells and directions in the original order, which
	// keeps grid edge order and flow determinism unchanged.
	neighborClear := laneBaseNeighborPool.get(nodeCount)
	neighborClear = neighborClear[:nodeCount]
	for i := range neighborClear {
		neighborClear[i] = 0
	}
	defer laneBaseNeighborPool.put(neighborClear)
	halfDirs := len(dirs) / 2
	for li := range layers {
		for x := 0; x < nx; x++ {
			if err := ctx.Err(); err != nil {
				return laneBaseGrid{}, false
			}
			for y := 0; y < ny; y++ {
				base := cellBase(li, x, y)
				if !passable[base] {
					continue
				}
				from := pointOf(x, y)
				for di := 0; di < halfDirs; di++ {
					dir := dirs[di]
					nx2, ny2 := x+dir[0], y+dir[1]
					if nx2 < 0 || nx2 >= nx || ny2 < 0 || ny2 >= ny {
						continue
					}
					next := cellBase(li, nx2, ny2)
					if !passable[next] {
						continue
					}
					if !runtimes[li].clear(from, pointOf(nx2, ny2)) {
						continue
					}
					neighborClear[base] |= 1 << uint(di)
					neighborClear[next] |= 1 << uint(di+halfDirs)
				}
			}
		}
	}
	perCellCap := len(dirs)
	if len(dirs) == 8 && centerPerLayer > 0 {
		// Each diagonal edge routes through a shared center node and emits two pairs.
		perCellCap += 4
	}
	edgeCap := passableCount * perCellCap
	if !req.AvoidVias && len(layers) > 1 {
		for li := 0; li < len(layers); li++ {
			for lj := li + 1; lj < len(layers); lj++ {
				n := layerPassable[li]
				if layerPassable[lj] < n {
					n = layerPassable[lj]
				}
				edgeCap += 2 * n
			}
		}
	}
	var edges []laneBaseEdge
	if keepEdges {
		edges = make([]laneBaseEdge, 0, edgeCap)
	} else {
		edges = acquireLaneBaseEdgeBuffer(edgeCap)
		defer releaseLaneBaseEdgeBuffer(edges)
	}
	addEdge := func(from, to int, via bool) {
		edges = append(edges, makeLaneBaseEdge(from, to, via))
	}
	for li := range layers {
		for x := 0; x < nx; x++ {
			if err := ctx.Err(); err != nil {
				return laneBaseGrid{}, false
			}
			for y := 0; y < ny; y++ {
				base := cellBase(li, x, y)
				if !passable[base] {
					continue
				}
				for di, dir := range dirs {
					if neighborClear[base]&(1<<uint(di)) == 0 {
						continue
					}
					nx2, ny2 := x+dir[0], y+dir[1]
					next := cellBase(li, nx2, ny2)
					if dir[0] != 0 && dir[1] != 0 && centerPerLayer > 0 {
						// Two opposite diagonals of the same unit square cross at
						// its center. Route diagonals through a shared capacity-1
						// center node per layer so crossing paths cannot both use
						// the cell graph without consuming one shared resource.
						sx, sy := x, y
						if dir[0] < 0 {
							sx = x - 1
						}
						if dir[1] < 0 {
							sy = y - 1
						}
						ci := li*centerPerLayer + sy*(nx-1) + sx
						centerNode := nodeCount + ci
						centerUsed[ci] = true
						addEdge(base, centerNode, false)
						addEdge(centerNode, next, false)
					} else {
						addEdge(base, next, false)
					}
				}
			}
		}
	}
	if !req.AvoidVias {
		// viaClear is layer-independent for a grid point: the same via site is
		// checked for every layer pair. Compile the board obstacles once and
		// cache the boolean per grid point instead of rescanning every
		// pad/track/via/region for all N*(N-1)/2 pairs.
		viaChecker := newViaClearChecker(board, demand)
		viaOK := make([]bool, nx*ny)
		viaKnown := make([]bool, nx*ny)
		cellViaClear := func(x, y int) bool {
			idx := y*nx + x
			if !viaKnown[idx] {
				viaKnown[idx] = true
				viaOK[idx] = viaChecker.clear(pointOf(x, y))
			}
			return viaOK[idx]
		}
		for li := 0; li < len(layers); li++ {
			for lj := li + 1; lj < len(layers); lj++ {
				for x := 0; x < nx; x++ {
					if err := ctx.Err(); err != nil {
						return laneBaseGrid{}, false
					}
					for y := 0; y < ny; y++ {
						a := cellBase(li, x, y)
						b := cellBase(lj, x, y)
						if !passable[a] || !passable[b] {
							continue
						}
						if !cellViaClear(x, y) {
							continue
						}
						addEdge(a, b, true)
						addEdge(b, a, true)
					}
				}
			}
		}
	}
	grid := laneBaseGrid{
		layers: layers, nx: nx, ny: ny, origin: origin,
		passable: passable, centerUsed: centerUsed, edges: edges,
		diagonalDisabled: diagonalDisabled, trackSpacing: spacing,
	}
	grid.staticTemplate = buildLaneFlowStaticTemplate(&grid)
	if !keepEdges {
		grid.edges = nil
	}
	return grid, true
}

func laneMaxFlowWithBase(board pcbmodel.Board, req LaneFlowRequest, grid *laneBaseGrid) LaneFlowResult {
	result, _ := laneMaxFlowWithBaseContext(context.Background(), board, req, grid)
	return result
}

type flowPortPosition [2]int

// flowPortScratch reuses port snapping/positions slices across max-flow calls.
// The pool is a bounded GC-stable channel pool and each call owns its scratch.
type flowPortScratch struct {
	positions   []flowPortPosition
	available   []int
	seen        []int32
	blockedNode []bool
	blockedVia  []bool
	startBases  []int
	goalBases   []int
	pathBuf     []LaneCell
	centerBuf   []LaneCell
}

func flowContainsInt(values []int, value int) bool {
	for _, v := range values {
		if v == value {
			return true
		}
	}
	return false
}

type flowPortScratchPool struct {
	ch chan *flowPortScratch
}

func newFlowPortScratchPool(max int) *flowPortScratchPool {
	return &flowPortScratchPool{ch: make(chan *flowPortScratch, max)}
}

var flowPortScratches = newFlowPortScratchPool(64)

func acquireFlowPortScratch() *flowPortScratch {
	select {
	case s := <-flowPortScratches.ch:
		return s
	default:
		return &flowPortScratch{
			positions: make([]flowPortPosition, 0, 64),
			available: make([]int, 0, 32),
			seen:      make([]int32, 0, 64),
		}
	}
}

func releaseFlowPortScratch(s *flowPortScratch) {
	if s == nil {
		return
	}
	s.positions = s.positions[:0]
	s.available = s.available[:0]
	s.seen = s.seen[:0]
	if len(s.blockedNode) > 0 {
		clear(s.blockedNode)
		s.blockedNode = s.blockedNode[:0]
	}
	if len(s.blockedVia) > 0 {
		clear(s.blockedVia)
		s.blockedVia = s.blockedVia[:0]
	}
	s.startBases = s.startBases[:0]
	s.goalBases = s.goalBases[:0]
	s.pathBuf = s.pathBuf[:0]
	s.centerBuf = s.centerBuf[:0]
	select {
	case flowPortScratches.ch <- s:
	default:
	}
}

func laneMaxFlowWithBaseContext(ctx context.Context, board pcbmodel.Board, req LaneFlowRequest, grid *laneBaseGrid) (LaneFlowResult, error) {
	return laneMaxFlowWithBaseContextMode(ctx, board, req, grid, true)
}

// laneMaxFlowWithBaseContextNoPaths skips per-net path extraction for callers
// that only need the flow value, port issues and min-cut (for example the
// union capacity probe in laneAssignPhaseContext).
func laneMaxFlowWithBaseContextNoPaths(ctx context.Context, board pcbmodel.Board, req LaneFlowRequest, grid *laneBaseGrid) (LaneFlowResult, error) {
	return laneMaxFlowWithBaseContextMode(ctx, board, req, grid, false)
}

func laneMaxFlowWithBaseContextMode(ctx context.Context, board pcbmodel.Board, req LaneFlowRequest, grid *laneBaseGrid, extractPaths bool) (LaneFlowResult, error) {
	if err := ctx.Err(); err != nil {
		return LaneFlowResult{}, err
	}
	if req.Pitch <= 0 || len(req.Nets) == 0 {
		return LaneFlowResult{}, nil
	}
	layers, nx, ny, origin := grid.layers, grid.nx, grid.ny, grid.origin
	pointOf := func(x, y int) pcbmodel.Point {
		return pcbmodel.Point{origin[0] + float64(x)*req.Pitch, origin[1] + float64(y)*req.Pitch}
	}
	cellBase := func(layerIndex, x, y int) int {
		return (layerIndex*ny+y)*nx + x
	}
	layerIndexFor := func(layer int) (int, bool) {
		for i, candidate := range layers {
			if candidate == layer {
				return i, true
			}
		}
		return 0, false
	}
	nodeCount := len(layers) * nx * ny
	centerPerLayer := 0
	if nx >= 2 && ny >= 2 {
		centerPerLayer = (nx - 1) * (ny - 1)
	}
	centerCount := len(layers) * centerPerLayer
	totalEntities := nodeCount + centerCount
	flowScratch := acquireFlowPortScratch()
	defer releaseFlowPortScratch(flowScratch)
	if cap(flowScratch.blockedNode) < totalEntities {
		flowScratch.blockedNode = make([]bool, totalEntities)
	} else {
		flowScratch.blockedNode = flowScratch.blockedNode[:totalEntities]
		clear(flowScratch.blockedNode)
	}
	if cap(flowScratch.blockedVia) < totalEntities {
		flowScratch.blockedVia = make([]bool, totalEntities)
	} else {
		flowScratch.blockedVia = flowScratch.blockedVia[:totalEntities]
		clear(flowScratch.blockedVia)
	}
	blockedNode := flowScratch.blockedNode
	blockedVia := flowScratch.blockedVia
	for _, cell := range req.Blocked {
		li, ok := layerIndexFor(cell.Layer)
		if !ok {
			continue
		}
		center := cellOfPoint(origin, req.Pitch, cell.Point)
		cx, cy := center[0], center[1]
		if cx < 0 || cx >= nx || cy < 0 || cy >= ny {
			continue
		}
		blockedNode[cellBase(li, cx, cy)] = true
	}
	for _, cell := range req.BlockedVia {
		li, ok := layerIndexFor(cell.Layer)
		if !ok {
			continue
		}
		center := cellOfPoint(origin, req.Pitch, cell.Point)
		cx, cy := center[0], center[1]
		if cx < 0 || cx >= nx || cy < 0 || cy >= ny {
			continue
		}
		blockedVia[cellBase(li, cx, cy)] = true
	}
	for _, cell := range req.BlockedCenters {
		if centerPerLayer == 0 {
			continue
		}
		li, ok := layerIndexFor(cell.Layer)
		if !ok {
			continue
		}
		sx := int(math.Round((cell.Point[0]-origin[0])/req.Pitch - 0.5))
		sy := int(math.Round((cell.Point[1]-origin[1])/req.Pitch - 0.5))
		if sx < 0 || sx >= nx-1 || sy < 0 || sy >= ny-1 {
			continue
		}
		ci := li*centerPerLayer + sy*(nx-1) + sx
		blockedNode[nodeCount+ci] = true
	}
	pointOfBase := func(idx int) pcbmodel.Point {
		rem := idx % (nx * ny)
		return pointOf(rem%nx, rem/nx)
	}
	pointOfCenter := func(ci int) pcbmodel.Point {
		if centerPerLayer == 0 {
			return pcbmodel.Point{}
		}
		rem := ci % centerPerLayer
		sx, sy := rem%(nx-1), rem/(nx-1)
		return pcbmodel.Point{origin[0] + (float64(sx)+0.5)*req.Pitch, origin[1] + (float64(sy)+0.5)*req.Pitch}
	}
	source := 2*totalEntities + 2*len(req.Nets)
	sink := source + 1
	template := grid.staticTemplate
	if template == nil {
		pairs, meta := buildLaneFlowTemplate(grid)
		template = buildFlowStaticTemplate(pairs, meta, 2*totalEntities)
	}
	graph := acquireFlowGraph(sink+1, template, 16*len(req.Nets))
	defer releaseFlowGraph(graph)
	in := func(base int) int { return 2 * base }
	out := func(base int) int { return 2*base + 1 }
	hasBlocked := len(req.Blocked) > 0 || len(req.BlockedVia) > 0 || len(req.BlockedCenters) > 0
	if hasBlocked || req.AvoidVias {
		graph.maskStatic(blockedNode, blockedVia, req.AvoidVias)
	}
	// snap maps one escape port to legal lane cells. A port without corridor
	// geometry uses its nearest lane cell only (with exact half-cell ties
	// included). A port carrying EscapePort.Run uses lane cells whose centre is
	// within one lane pitch of that corridor and that are geometrically clear;
	// this replaces the old arbitrary 鍗? cell search while still allowing a
	// blocked nearest cell to fall back to another cell along the same port.
	// snap maps one escape port to legal lane cells: its nearest lane cell plus,
	// when EscapePort corridor geometry is present, clear cells whose centre is
	// within one lane pitch of that corridor. Nearest cells are preferred later
	// by source/goal edge order, while corridor cells remain as fallback on the
	// same port instead of the old arbitrary 鍗? cell search.
	portScratch := flowScratch
	portPositions := portScratch.positions[:0]
	portAvailable := portScratch.available[:0]
	seenBases := portScratch.seen[:0]
	filterPort := func(li int, positions []flowPortPosition) (available []int, inBounds, laneClear bool) {
		available = portAvailable[:0]
		seenBases = seenBases[:0]
		for _, pos := range positions {
			x, y := pos[0], pos[1]
			if x < 0 || x >= nx || y < 0 || y >= ny {
				continue
			}
			inBounds = true
			base := cellBase(li, x, y)
			duplicate := false
			for _, seenBase := range seenBases {
				if int(seenBase) == base {
					duplicate = true
					break
				}
			}
			if duplicate {
				continue
			}
			seenBases = append(seenBases, int32(base))
			if !grid.passable[base] {
				continue
			}
			laneClear = true
			if !blockedNode[base] {
				available = append(available, base)
			}
		}
		sort.Ints(available)
		portAvailable = available
		portScratch.available = available
		portScratch.seen = seenBases
		return available, inBounds, laneClear
	}
	snap := func(cell LaneCell) ([]int, string) {
		li, ok := layerIndexFor(cell.Layer)
		if !ok {
			return nil, "unknown-layer"
		}
		positions := portPositions[:0]
		fx := (cell.Point[0] - origin[0]) / req.Pitch
		fy := (cell.Point[1] - origin[1]) / req.Pitch
		xs, xn := nearestTiedCells(fx)
		ys, yn := nearestTiedCells(fy)
		for ix := 0; ix < xn; ix++ {
			for iy := 0; iy < yn; iy++ {
				positions = append(positions, flowPortPosition{xs[ix], ys[iy]})
			}
		}
		if len(cell.Run) >= 2 {
			minX, minY := cell.Run[0][0], cell.Run[0][1]
			maxX, maxY := minX, minY
			for _, point := range cell.Run[1:] {
				if point[0] < minX {
					minX = point[0]
				}
				if point[0] > maxX {
					maxX = point[0]
				}
				if point[1] < minY {
					minY = point[1]
				}
				if point[1] > maxY {
					maxY = point[1]
				}
			}
			loX := int(math.Floor((minX-origin[0])/req.Pitch)) - 1
			hiX := int(math.Ceil((maxX-origin[0])/req.Pitch)) + 1
			loY := int(math.Floor((minY-origin[1])/req.Pitch)) - 1
			hiY := int(math.Ceil((maxY-origin[1])/req.Pitch)) + 1
			for x := loX; x <= hiX; x++ {
				for y := loY; y <= hiY; y++ {
					pt := pointOf(x, y)
					best := math.Inf(1)
					for k := 1; k < len(cell.Run); k++ {
						if d := pointSegmentDistance(pt, cell.Run[k-1], cell.Run[k]); d < best {
							best = d
						}
					}
					if best <= req.Pitch+1e-9 {
						positions = append(positions, flowPortPosition{x, y})
					}
				}
			}
		}
		portPositions = positions
		portScratch.positions = positions
		available, inBounds, laneClear := filterPort(li, positions)
		if len(available) > 0 {
			return available, ""
		}
		if !inBounds {
			return nil, "out-of-grid"
		}
		if laneClear {
			return nil, "occupied"
		}
		return nil, "no-clear-lane-cell"
	}
	var unreachable []int
	var portIssues []LanePortIssue
	addPortIssues := func(netIndex int, side string, cell LaneCell, reason string) {
		if len(portIssues) >= 64 {
			return
		}
		portIssues = append(portIssues, LanePortIssue{
			Net: netIndex, Side: side, Layer: cell.Layer, Point: cell.Point, Reason: reason,
		})
	}
	for i, net := range req.Nets {
		if err := ctx.Err(); err != nil {
			return LaneFlowResult{}, err
		}
		netIn := 2*totalEntities + i
		netOut := 2*totalEntities + len(req.Nets) + i
		graph.addEdge(source, netIn, 1)
		graph.addEdge(netOut, sink, 1)
		startBases := flowScratch.startBases[:0]
		goalBases := flowScratch.goalBases[:0]
		for _, cell := range net.Starts {
			bases, reason := snap(cell)
			if len(bases) == 0 {
				addPortIssues(i, "start", cell, reason)
				continue
			}
			for _, base := range bases {
				if !flowContainsInt(startBases, base) {
					startBases = append(startBases, base)
				}
			}
		}
		for _, cell := range net.Goals {
			bases, reason := snap(cell)
			if len(bases) == 0 {
				addPortIssues(i, "goal", cell, reason)
				continue
			}
			for _, base := range bases {
				if !flowContainsInt(goalBases, base) {
					goalBases = append(goalBases, base)
				}
			}
		}
		coincident := false
		for _, start := range net.Starts {
			for _, goal := range net.Goals {
				if start.Layer == goal.Layer && start.Point == goal.Point {
					coincident = true
				}
			}
		}
		if !coincident {
			kept := startBases[:0]
			for _, base := range startBases {
				if !flowContainsInt(goalBases, base) {
					kept = append(kept, base)
				}
			}
			startBases = kept
			kept = goalBases[:0]
			for _, base := range goalBases {
				if !flowContainsInt(startBases, base) {
					kept = append(kept, base)
				}
			}
			goalBases = kept
		}
		if len(startBases) == 0 || len(goalBases) == 0 {
			unreachable = append(unreachable, i)
		}
		sort.Ints(startBases)
		if req.Seed != 0 {
			rand.New(rand.NewSource(req.Seed)).Shuffle(len(startBases), func(i, j int) {
				startBases[i], startBases[j] = startBases[j], startBases[i]
			})
		}
		for _, b := range startBases {
			graph.addEdge(netIn, in(b), 1)
		}
		sort.Ints(goalBases)
		if req.Seed != 0 {
			rand.New(rand.NewSource(req.Seed)).Shuffle(len(goalBases), func(i, j int) {
				goalBases[i], goalBases[j] = goalBases[j], goalBases[i]
			})
		}
		for _, b := range goalBases {
			graph.addEdge(out(b), netOut, 1)
		}
		flowScratch.startBases = startBases
		flowScratch.goalBases = goalBases
	}
	flow, err := graph.maxFlowContext(ctx, source, sink)
	if err != nil {
		return LaneFlowResult{}, err
	}
	result := LaneFlowResult{
		MaxFlow: flow, Unreachable: unreachable, PortIssues: portIssues,
		DiagonalEdgesDisabled: grid.diagonalDisabled,
	}
	if extractPaths {
		result.Paths = make([][]LaneCell, len(req.Nets))
		result.Paired = make([]bool, len(req.Nets))
		result.PathCenters = make([][]LaneCell, len(req.Nets))
		for i := range req.Nets {
			if err := ctx.Err(); err != nil {
				return LaneFlowResult{}, err
			}
			netIn := 2*totalEntities + i
			netOut := 2*totalEntities + len(req.Nets) + i
			if !flowEdgeUsed(graph, source, netIn) {
				continue
			}
			path := flowScratch.pathBuf[:0]
			centers := flowScratch.centerBuf[:0]
			paired := false
			node := netIn
			for steps := 0; steps < 8*totalEntities; steps++ {
				next := -1
				if graph.template != nil && node < graph.template.nodes {
					tpl := graph.template
					for ei := int(tpl.offsets[node]); ei < int(tpl.offsets[node+1]); ei++ {
						if orig := tpl.origCap(ei); orig > 0 && graph.caps[ei] >= 0 && graph.caps[ei] < orig {
							next = int(tpl.edgeTo[ei])
							break
						}
					}
				}
				if next < 0 {
					for di := graph.dynOffsets[node]; di < graph.dynOffsets[node+1]; di++ {
						e := &graph.dynEdges[di]
						gid := graph.staticLen + di
						if e.orig > 0 && int32(graph.caps[gid]) < int32(e.orig) {
							next = e.to
							break
						}
					}
				}
				if next < 0 {
					break
				}
				node = next
				if node >= 2*totalEntities {
					if node == netOut {
						paired = true
						break
					}
					continue
				}
				if node%2 == 1 {
					baseIdx := (node - 1) / 2
					if baseIdx < nodeCount {
						li := baseIdx / (nx * ny)
						path = append(path, LaneCell{Layer: layers[li], Point: pointOfBase(baseIdx)})
					} else if centerPerLayer > 0 {
						ci := baseIdx - nodeCount
						li := ci / centerPerLayer
						centers = append(centers, LaneCell{Layer: layers[li], Point: pointOfCenter(ci)})
					}
				}
			}
			if len(path) > 0 {
				out := make([]LaneCell, len(path))
				copy(out, path)
				result.Paths[i] = out
			} else {
				result.Paths[i] = []LaneCell{}
			}
			result.Paired[i] = paired
			if len(centers) > 0 {
				out := make([]LaneCell, len(centers))
				copy(out, centers)
				result.PathCenters[i] = out
			} else {
				result.PathCenters[i] = []LaneCell{}
			}
			flowScratch.pathBuf = path
			flowScratch.centerBuf = centers
		}
	}
	if err := ctx.Err(); err != nil {
		return LaneFlowResult{}, err
	}
	for li := range layers {
		for x := 0; x < nx; x++ {
			if err := ctx.Err(); err != nil {
				return LaneFlowResult{}, err
			}
			for y := 0; y < ny; y++ {
				baseIdx := cellBase(li, x, y)
				if !grid.passable[baseIdx] || blockedNode[baseIdx] {
					continue
				}
				if graph.levelOf(in(baseIdx)) >= 0 && graph.levelOf(out(baseIdx)) < 0 {
					result.Cut = append(result.Cut, pointOfBase(baseIdx))
					result.CutCells = append(result.CutCells, LaneCell{Layer: layers[li], Point: pointOfBase(baseIdx)})
				}
			}
		}
	}
	if centerPerLayer > 0 {
		for ci, used := range grid.centerUsed {
			if !used {
				continue
			}
			entity := nodeCount + ci
			if entity < len(blockedNode) && blockedNode[entity] {
				continue
			}
			if graph.levelOf(in(entity)) >= 0 && graph.levelOf(out(entity)) < 0 {
				pt := pointOfCenter(ci)
				li := ci / centerPerLayer
				result.Cut = append(result.Cut, pt)
				result.CutCells = append(result.CutCells, LaneCell{Layer: layers[li], Point: pt})
			}
		}
	}
	if len(result.Cut) > 64 {
		result.Cut = result.Cut[:64]
	}
	if len(result.CutCells) > 64 {
		result.CutCells = result.CutCells[:64]
	}
	return result, nil
}
func cellOfPoint(origin pcbmodel.Point, pitch float64, p pcbmodel.Point) [2]int {
	return [2]int{
		int(math.Round((p[0] - origin[0]) / pitch)),
		int(math.Round((p[1] - origin[1]) / pitch)),
	}
}

// nearestTiedCells returns the integer cell index nearest to a grid coordinate,
// including both candidates when the point lies on an exact half-cell boundary.
func nearestTiedCells(f float64) ([2]int, int) {
	lo := int(math.Floor(f - 1e-9))
	hi := int(math.Ceil(f + 1e-9))
	var out [2]int
	n := 0
	for v := lo; v <= hi; v++ {
		if math.Abs(f-float64(v)) <= 0.5+1e-9 {
			if n < len(out) {
				out[n] = v
			}
			n++
		}
	}
	if n == 0 {
		out[0] = int(math.Round(f))
		return out, 1
	}
	if n > len(out) {
		n = len(out)
	}
	return out, n
}

func flowEdgeUsed(g *flowGraph, from, to int) bool {
	if g.template != nil && from < g.template.nodes {
		tpl := g.template
		for ei := int(tpl.offsets[from]); ei < int(tpl.offsets[from+1]); ei++ {
			if int(tpl.edgeTo[ei]) == to {
				if orig := tpl.origCap(ei); orig > 0 && g.caps[ei] >= 0 && g.caps[ei] < orig {
					return true
				}
			}
		}
	}
	for di := g.dynOffsets[from]; di < g.dynOffsets[from+1]; di++ {
		e := &g.dynEdges[di]
		gid := g.staticLen + di
		if e.to == to && e.orig > 0 && int32(g.caps[gid]) < int32(e.orig) {
			return true
		}
	}
	return false
}

// LaneAssignOptions controls the paired assignment search. Phases samples the
// grid phase across the x axis; Orders lists net-index permutations to try.
// Empty slices use eight phase samples and the declared, reversed and rotated
// orders.
type LaneAssignOptions struct {
	Phases []float64
	Orders [][]int
	Seed   int64
	// ReserveCorners blocks the two side cells of every 90-degree turn so a
	// 45-degree chamfer has clearance.
	ReserveCorners bool
	// ReserveViaTracks blocks via sites within two cells of every selected
	// track, modeling the via-to-track clearance. It is conservative and can
	// reduce capacity below the net count.
	ReserveViaTracks bool
}

// LaneAssignment is the paired, cell-disjoint result: each Paths entry ends at
// the same net's goal, unlike the raw union max-flow.
type LaneAssignment struct {
	Phase      float64
	Flow       int
	Paths      [][]LaneCell
	Unassigned []int
	// Interrupted marks a partial assignment whose search stopped because the
	// caller's context was cancelled (for example a timeout).
	Interrupted bool
	Reason      string
}

// LaneAssign searches grid phases, then routes nets one at a time with the
// cells used by earlier paths blocked. It returns a full assignment when one
// exists in the searched space, otherwise the best partial assignment.
func laneOrders(n int) [][]int {
	count := n + 1
	orders := make([][]int, 0, count)
	if n <= 0 {
		orders = append(orders, []int{}, []int{})
		return orders
	}
	backing := make([]int, count*n)
	next := func() []int {
		start := len(orders) * n
		return backing[start : start+n : start+n]
	}
	base := next()
	for i := range base {
		base[i] = i
	}
	orders = append(orders, base)
	reverse := next()
	for i := range reverse {
		reverse[i] = n - 1 - i
	}
	orders = append(orders, reverse)
	for shift := 1; shift < n; shift++ {
		rotated := next()
		for i := range rotated {
			rotated[i] = (i + shift) % n
		}
		orders = append(orders, rotated)
	}
	return orders
}

type laneAssignPhaseResult struct {
	complete     *LaneAssignment
	best         LaneAssignment
	bestAssigned int
	union        LaneFlowResult
}

func laneAssignPhase(board pcbmodel.Board, req LaneFlowRequest, opts LaneAssignOptions, signalLayers []int, phase float64, orders [][]int, n int) laneAssignPhaseResult {
	out, _ := laneAssignPhaseContext(context.Background(), board, req, opts, signalLayers, phase, orders, n)
	return out
}

func laneAssignPhaseContext(ctx context.Context, board pcbmodel.Board, req LaneFlowRequest, opts LaneAssignOptions, signalLayers []int, phase float64, orders [][]int, n int) (laneAssignPhaseResult, error) {
	out := laneAssignPhaseResult{
		best:         LaneAssignment{Paths: make([][]LaneCell, n), Unassigned: allIndices(n)},
		bestAssigned: -1,
	}
	if err := ctx.Err(); err != nil {
		return out, err
	}
	shifted := req
	shifted.Seed = opts.Seed
	shifted.Shift = pcbmodel.Point{req.Shift[0] + phase, req.Shift[1]}
	base, ok := buildLaneBaseGridContext(ctx, board, shifted)
	if !ok {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		return out, nil
	}
	full, err := laneMaxFlowWithBaseContextNoPaths(ctx, board, shifted, &base)
	if err != nil {
		return out, err
	}
	out.union = full
	ordersToTry := orders
	if full.MaxFlow < n && len(ordersToTry) > 2 {
		ordersToTry = ordersToTry[:2]
	}
	partial := func(order []int, paths [][]LaneCell) {
		assigned := 0
		for _, path := range paths {
			if len(path) > 0 {
				assigned++
			}
		}
		if assigned > out.bestAssigned {
			out.bestAssigned = assigned
			out.best = LaneAssignment{Phase: phase, Flow: assigned, Paths: paths, Unassigned: missingPaths(paths)}
		}
	}
	for _, order := range ordersToTry {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		var used []LaneCell
		var usedVia []LaneCell
		var usedCenters []LaneCell
		paths := make([][]LaneCell, n)
		complete := true
		for _, index := range order {
			if err := ctx.Err(); err != nil {
				partial(order, paths)
				return out, err
			}
			one := shifted
			one.Seed = opts.Seed
			one.AvoidVias = one.AvoidVias || req.Nets[index].NoVias
			one.Nets = []LaneFlowNet{req.Nets[index]}
			one.Blocked = used
			one.BlockedVia = usedVia
			one.BlockedCenters = usedCenters
			result, err := laneMaxFlowWithBaseContext(ctx, board, one, &base)
			if err != nil {
				partial(order, paths)
				return out, err
			}
			if result.MaxFlow < 1 || !result.Paired[0] || len(result.Paths[0]) == 0 {
				complete = false
				break
			}
			paths[index] = result.Paths[0]
			path := result.Paths[0]
			used = append(used, path...)
			if len(result.PathCenters) > 0 {
				usedCenters = append(usedCenters, result.PathCenters[0]...)
			}
			if opts.ReserveCorners {
				for k := 1; k < len(path)-1; k++ {
					if path[k].Layer != path[k-1].Layer || path[k].Layer != path[k+1].Layer {
						continue
					}
					ux := sign(path[k].Point[0] - path[k-1].Point[0])
					uy := sign(path[k].Point[1] - path[k-1].Point[1])
					vx := sign(path[k+1].Point[0] - path[k].Point[0])
					vy := sign(path[k+1].Point[1] - path[k].Point[1])
					if ux*vx+uy*vy != 0 {
						continue
					}
					used = append(used,
						LaneCell{Layer: path[k].Layer, Point: pcbmodel.Point{path[k].Point[0] + ux*req.Pitch, path[k].Point[1] + uy*req.Pitch}},
						LaneCell{Layer: path[k].Layer, Point: pcbmodel.Point{path[k].Point[0] + vx*req.Pitch, path[k].Point[1] + vy*req.Pitch}},
					)
				}
			}
			if opts.ReserveViaTracks {
				for _, cell := range path {
					for dx := -2; dx <= 2; dx++ {
						for dy := -2; dy <= 2; dy++ {
							at := pcbmodel.Point{cell.Point[0] + float64(dx)*req.Pitch, cell.Point[1] + float64(dy)*req.Pitch}
							for _, layer := range signalLayers {
								usedVia = append(usedVia, LaneCell{Layer: layer, Point: at})
							}
						}
					}
				}
			} else {
				for k := 1; k < len(path); k++ {
					if path[k].Layer == path[k-1].Layer {
						continue
					}
					for dx := -2; dx <= 2; dx++ {
						for dy := -2; dy <= 2; dy++ {
							at := pcbmodel.Point{path[k].Point[0] + float64(dx)*req.Pitch, path[k].Point[1] + float64(dy)*req.Pitch}
							for _, layer := range signalLayers {
								usedVia = append(usedVia, LaneCell{Layer: layer, Point: at})
							}
						}
					}
				}
			}
		}
		if complete {
			assignment := LaneAssignment{Phase: phase, Flow: n, Paths: paths}
			out.complete = &assignment
			return out, nil
		}
		partial(order, paths)
	}
	return out, nil
}

// LaneAssign searches grid phases, then routes nets one at a time with the
// cells used by earlier paths blocked. It returns a full assignment when one
// exists in the searched space, otherwise the best partial assignment.
func LaneAssign(board pcbmodel.Board, req LaneFlowRequest, opts LaneAssignOptions) LaneAssignment {
	assignment, _ := LaneAssignContext(context.Background(), board, req, opts)
	return assignment
}

// LaneAssignContext is LaneAssign with cancellation checked at every phase,
// order and net boundary. On cancellation it returns the best partial
// assignment found so far, marked Interrupted, together with the context error.
func LaneAssignContext(ctx context.Context, board pcbmodel.Board, req LaneFlowRequest, opts LaneAssignOptions) (LaneAssignment, error) {
	n := len(req.Nets)
	if n == 0 || req.Pitch <= 0 {
		return LaneAssignment{}, nil
	}
	if err := ctx.Err(); err != nil {
		return LaneAssignment{Paths: make([][]LaneCell, n), Unassigned: allIndices(n), Interrupted: true, Reason: err.Error()}, err
	}
	phases := opts.Phases
	if len(phases) == 0 {
		for i := 0; i < 8; i++ {
			phases = append(phases, float64(i)*req.Pitch/8)
		}
	}
	orders := opts.Orders
	if len(orders) == 0 {
		orders = laneOrders(n)
	}
	var signalLayers []int
	for _, layer := range board.Stackup.Copper {
		if layer.Role == "signal" {
			signalLayers = append(signalLayers, layer.ID)
		}
	}
	best := LaneAssignment{Paths: make([][]LaneCell, n), Unassigned: allIndices(n)}
	bestAssigned := -1
	for _, phase := range phases {
		outcome, err := laneAssignPhaseContext(ctx, board, req, opts, signalLayers, phase, orders, n)
		if outcome.bestAssigned > bestAssigned {
			bestAssigned = outcome.bestAssigned
			best = outcome.best
		}
		if err != nil {
			best.Interrupted = true
			best.Reason = err.Error()
			return best, err
		}
		if outcome.complete != nil {
			return *outcome.complete, nil
		}
	}
	return best, nil
}
func allIndices(n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = i
	}
	return out
}

func missingPaths(paths [][]LaneCell) []int {
	var out []int
	for i, path := range paths {
		if len(path) == 0 {
			out = append(out, i)
		}
	}
	return out
}

func sign(v float64) float64 {
	if v > 0 {
		return 1
	}
	if v < 0 {
		return -1
	}
	return 0
}
