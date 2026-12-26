package pcbsolve

import (
	"context"
	"fmt"
	"math"
	"math/bits"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbmodel"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting"
)

// LaneDemandRestriction is the per-demand layer/no-via contract carried from a
// lane layer plan into exact detail and exact fallback. A restriction must not
// be silently widened by fallback routing.
type LaneDemandRestriction struct {
	Layers []int
	NoVias bool
}

// LaneDetailBlocker describes one already-selected exact route that lies near
// a failed demand's lane path. Distance is the minimum centerline distance
// between the failed lane cells and that route on the same layer/route.
type LaneDetailBlocker struct {
	DemandID  string  `json:"demandId"`
	Net       string  `json:"net,omitempty"`
	Layer     int     `json:"layer,omitempty"`
	Distance  float64 `json:"distance"`
	SameLayer bool    `json:"sameLayer,omitempty"`
}

// LaneDetailBranchAttempt records one candidate branch evaluated by the
// bounded recursive detail search. Score orders partial branches; Selected
// marks the branch whose outcome was kept in the reported failure details.
type LaneDetailBranchAttempt struct {
	DemandID       string `json:"demandId"`
	Candidate      int    `json:"candidate"`
	Layer          int    `json:"layer,omitempty"`
	Routed         int    `json:"routed"`
	FailedDemandID string `json:"failedDemandId,omitempty"`
	FailureReason  string `json:"failureReason,omitempty"`
	Score          int    `json:"score"`
	Selected       bool   `json:"selected,omitempty"`
	// Pruned marks a candidate skipped by the best-first score bound; the
	// candidate list itself is left unchanged for deterministic replay.
	Pruned      bool   `json:"pruned,omitempty"`
	PruneReason string `json:"pruneReason,omitempty"`
}

// LaneDetailFailure is the structured reason a demand was not emitted by the
// lane-guided exact detail pass or its exact fallback. Reasons include
// "exact-same-layer-conflict", "no-path-within-bounds", "state-budget",
// "grid-limit", "via-sites-unavailable", "via-clearance-conflict",
// "empty-lane-path", "too-many-layer-changes", "unknown-pad" and
// "not-selected". Branches records bounded candidate routing attempts and
// their scores. It is a bounded-search diagnosis, not an infeasibility proof.
type LaneDetailFailure struct {
	DemandID              string                    `json:"demandId"`
	Reason                string                    `json:"reason"`
	Layer                 int                       `json:"layer,omitempty"`
	Detail                string                    `json:"detail,omitempty"`
	Blockers              []LaneDetailBlocker       `json:"blockers,omitempty"`
	Branches              []LaneDetailBranchAttempt `json:"branches,omitempty"`
	BranchesTruncated     bool                      `json:"branchesTruncated,omitempty"`
	BranchBudgetExhausted bool                      `json:"branchBudgetExhausted,omitempty"`
	SolveBudgetExhausted  bool                      `json:"solveBudgetExhausted,omitempty"`
	StateBudgetExhausted  bool                      `json:"stateBudgetExhausted,omitempty"`
}

// LaneDetailOptions controls the exact detail router that follows a lane
// assignment. GuideWeight pulls each leg toward its lane cell path; RipUp is
// the number of nearby selected nets to move earlier when a net fails.
type LaneDetailOptions struct {
	Pitch       float64
	GuideWeight float64
	MaxDetour   float64
	MaxStates   int
	Orders      [][]int
	RipUp       int
	Rounds      int
	// GuideChamfer cuts 90-degree cell-guide corners into 45-degree chamfers
	// before routing. Zero defaults to Pitch/2; a negative value keeps the raw
	// cell polyline.
	GuideChamfer float64
	// MaxBranchStates bounds recursive candidate branches evaluated by one
	// order/rip-up trajectory. Zero defaults to 128.
	MaxBranchStates int
	// MaxBranchRecords bounds the LaneDetailFailure.Branches records kept per
	// failure. Zero defaults to 32; exceeding it sets BranchesTruncated.
	MaxBranchRecords int
	// MaxRouteSolves bounds SolveCost calls per order/rip-up trajectory. Zero
	// defaults to 128.
	MaxRouteSolves int
	// MaxSolveStates bounds accumulated SolveCost states per trajectory. Zero
	// defaults to 8000000; each SolveCost MaxStates is also clipped to the
	// remaining state budget.
	MaxSolveStates int
	// routeCache is an internal per-trajectory route result cache.
	routeCache *laneDetailRouteCache
	// keyState holds precomputed static cache key parts for one LaneDetailEmit.
	keyState *laneDetailKeyState
	// geom is an internal per-trajectory pure geometry memo. It never affects
	// solve/state budget accounting and is safe to share across trials of one
	// order trajectory.
	geom *laneDetailGeometryMemo
	// sharedBases is an immutable static segmentClearBase cache shared by
	// trajectories of one LaneDetailEmit and across Auto trials.
	sharedBases *laneDetailSharedBases
	// avoidKeyTags and selectedHash are set by recursion per route call.
	avoidKeyTags    map[string]string
	selectedHash    laneHash
	selectedHashSet bool
	// solveBudget is the trajectory budget used by route candidate solving.
	solveBudget *laneDetailBudget
	// ExactFallback routes each net left over by the lane-guided detail pass
	// through the exact routeCandidates factory against the already selected
	// routes. It is opt-in because the candidate search can be expensive.
	ExactFallback bool
	// Restrictions, when present, keeps exact fallback inside the planned
	// allowed layers and applies NoVias as maxVias=0. It is normally filled by
	// RouteLanePlan from LanePlanConfig.
	Restrictions map[string]LaneDemandRestriction
}

// LaneDetailEmit reroutes each lane path on the exact grid with a guide cost,
// relocates vias, and applies a bounded rip-up/reorder loop when a net fails.
func LaneDetailEmit(ctx context.Context, board pcbmodel.Board, req RoutingRequest, assignment LaneAssignment, opts LaneDetailOptions) LaneEmitResult {
	n := len(req.Demands)
	if len(assignment.Paths) != n {
		result := LaneEmitResult{Failed: map[int]string{}, FailureDetails: map[int]LaneDetailFailure{}}
		for i := 0; i < n; i++ {
			failure := LaneDetailFailure{
				DemandID: req.Demands[i].ID, Reason: "assignment-mismatch",
				Detail: "assignment and demand count differ",
			}
			result.Failed[i] = laneFailureSummary(failure)
			result.FailureDetails[i] = failure
		}
		return result
	}
	if opts.Pitch <= 0 {
		opts.Pitch = req.Step * 2
	}
	if opts.GuideWeight <= 0 {
		opts.GuideWeight = 0.2
	}
	if opts.MaxDetour < 300 {
		opts.MaxDetour = 700
	}
	if opts.MaxStates <= 0 {
		opts.MaxStates = 300_000
	}
	if opts.RipUp <= 0 {
		opts.RipUp = 2
	}
	if opts.Rounds <= 0 {
		opts.Rounds = 3
	}
	if opts.GuideChamfer == 0 {
		opts.GuideChamfer = opts.Pitch / 2
	}
	if opts.GuideChamfer < 0 {
		opts.GuideChamfer = 0
	}
	opts.keyState = newLaneDetailKeyState(board, req, assignment, opts)
	if opts.sharedBases == nil {
		opts.sharedBases = newLaneDetailSharedBases()
	}
	orders := opts.Orders
	if len(orders) == 0 {
		base := make([]int, n)
		for i := range base {
			base[i] = i
		}
		orders = append(orders, base)
		reverse := make([]int, n)
		for i := range reverse {
			reverse[i] = n - 1 - i
		}
		orders = append(orders, reverse)
		for shift := 1; shift < n; shift++ {
			rotated := make([]int, n)
			for i := range rotated {
				rotated[i] = (i + shift) % n
			}
			orders = append(orders, rotated)
		}
	}
	best, found := laneDetailSearch(ctx, board, req, assignment, orders, opts)
	if found {
		return best
	}
	if opts.ExactFallback && len(best.Routes) > 0 && len(best.Routes) < n {
		if best.FailureDetails == nil {
			best.FailureDetails = map[int]LaneDetailFailure{}
		}
		selected := append([]pcbrouting.JointCandidate(nil), best.Routes...)
		demandMap := map[string]Demand{}
		for _, d := range req.Demands {
			demandMap[d.ID] = d
		}
		checker := routeChecker(board, req, demandMap)
		for i := 0; i < n; i++ {
			if ctx.Err() != nil {
				break
			}
			if _, failed := best.Failed[i]; !failed {
				continue
			}
			failure, ok := best.FailureDetails[i]
			if !ok {
				failure = LaneDetailFailure{DemandID: req.Demands[i].ID, Reason: "not-selected"}
			}
			d := req.Demands[i]
			if restriction, ok := opts.Restrictions[d.ID]; ok {
				if len(restriction.Layers) > 0 {
					d.Layers = append([]int(nil), restriction.Layers...)
				}
				if restriction.NoVias {
					d.MaxVias = 0
				}
			}
			cands, _, reason, err := routeCandidates(ctx, board, req, d, selected, 1_500_000, nil)
			if err != nil {
				failure.Detail = appendFailureDetail(failure.Detail, "exact fallback error: "+err.Error())
				best.FailureDetails[i] = failure
				continue
			}
			if len(cands) == 0 {
				note := "exact fallback returned no candidate"
				if reason != "" {
					note += " (" + reason + ")"
				}
				failure.Detail = appendFailureDetail(failure.Detail, note)
				best.FailureDetails[i] = failure
				continue
			}
			accepted := false
			lastCheck := ""
			for _, cand := range cands {
				if err := checker(ctx, pcbrouting.Demand{ID: d.ID, Net: d.Net}, cand, selected); err == nil {
					selected = append(selected, cand)
					delete(best.Failed, i)
					delete(best.FailureDetails, i)
					accepted = true
					break
				} else {
					lastCheck = err.Error()
				}
			}
			if !accepted {
				note := "exact fallback rejected every candidate"
				if lastCheck != "" {
					note += ": " + lastCheck
				}
				failure.Detail = appendFailureDetail(failure.Detail, note)
				best.FailureDetails[i] = failure
				if failure.BranchesTruncated {
					best.BranchesTruncated = true
				}
			}
		}
		best.Routes = selected
	}
	return best
}

func appendFailureDetail(existing, note string) string {
	if existing == "" {
		return note
	}
	return existing + "; " + note
}

func laneFailureSummary(failure LaneDetailFailure) string {
	if failure.Reason == "" {
		return "detail routing failed"
	}
	summary := failure.Reason
	if len(failure.Blockers) > 0 {
		parts := make([]string, 0, len(failure.Blockers))
		for _, blocker := range failure.Blockers {
			label := blocker.DemandID
			if label == "" {
				label = blocker.Net
			}
			if label != "" {
				if blocker.Layer != 0 {
					label += fmt.Sprintf("@L%d", blocker.Layer)
				}
				parts = append(parts, label)
			}
		}
		if len(parts) > 0 {
			summary += " blocked by " + strings.Join(parts, ",")
		}
	}
	if failure.Detail != "" && len(failure.Blockers) == 0 {
		summary += ": " + failure.Detail
	}
	return summary
}

type laneDetailBudget struct {
	max             int
	used            int
	branchExhausted bool
	maxSolves       int
	solves          int
	solveExhausted  bool
	maxStates       int
	states          int
	stateExhausted  bool
}

func newLaneDetailBudget(maxBranch, maxSolves, maxStates int) *laneDetailBudget {
	if maxBranch <= 0 {
		maxBranch = laneDetailDefaultBranchStates
	}
	if maxSolves <= 0 {
		maxSolves = laneDetailDefaultRouteSolves
	}
	if maxStates <= 0 {
		maxStates = laneDetailDefaultSolveStates
	}
	return &laneDetailBudget{
		max: maxBranch, maxSolves: maxSolves, maxStates: maxStates,
	}
}

func (b *laneDetailBudget) take() bool {
	if b == nil {
		return true
	}
	if b.used >= b.max {
		b.branchExhausted = true
		return false
	}
	b.used++
	return true
}

func (b *laneDetailBudget) takeSolve() bool {
	if b == nil {
		return true
	}
	if b.solveExhausted || b.stateExhausted {
		return false
	}
	if b.maxSolves > 0 && b.solves >= b.maxSolves {
		b.solveExhausted = true
		return false
	}
	if b.maxStates > 0 && b.states >= b.maxStates {
		b.stateExhausted = true
		return false
	}
	b.solves++
	return true
}

func (b *laneDetailBudget) stateLimit(defaultMax int) int {
	if b == nil || b.maxStates <= 0 {
		return defaultMax
	}
	remaining := b.maxStates - b.states
	if remaining <= 0 {
		b.stateExhausted = true
		return 0
	}
	if defaultMax <= 0 || remaining < defaultMax {
		return remaining
	}
	return defaultMax
}

func (b *laneDetailBudget) chargeStates(states int) {
	if b == nil || states <= 0 {
		return
	}
	b.states += states
	if b.maxStates > 0 && b.states >= b.maxStates {
		b.stateExhausted = true
	}
}

func (b *laneDetailBudget) anyExhausted() bool {
	return b != nil && (b.branchExhausted || b.solveExhausted || b.stateExhausted)
}

func (b *laneDetailBudget) failure(demandID string, layer int) *LaneDetailFailure {
	reason := "solve-budget"
	detail := fmt.Sprintf("route solve budget %d exhausted", b.maxSolves)
	if b.stateExhausted {
		reason = "state-budget"
		detail = fmt.Sprintf("route state budget %d exhausted", b.maxStates)
	}
	return &LaneDetailFailure{
		DemandID: demandID, Reason: reason, Layer: layer, Detail: detail,
		SolveBudgetExhausted: b.solveExhausted, StateBudgetExhausted: b.stateExhausted,
	}
}

const laneDetailDefaultRouteCacheEntries = 512
const laneDetailDefaultGeometryEntries = 256

// laneBoundedMap is a deterministic FIFO cache map used by internal route and
// geometry caches. It is intentionally small and lock-free; callers that may
// be shared across goroutines put their own lock around it.
type laneBoundedMap[K comparable, V any] struct {
	entries   map[K]V
	order     []K
	head      int
	max       int
	evictions int
}

func newLaneBoundedMap[K comparable, V any](max int) *laneBoundedMap[K, V] {
	return newLaneBoundedMapHint[K, V](max, 0)
}

func newLaneBoundedMapHint[K comparable, V any](max, hint int) *laneBoundedMap[K, V] {
	if max > 0 && hint > max {
		hint = max
	}
	if hint <= 0 {
		return &laneBoundedMap[K, V]{entries: map[K]V{}, max: max}
	}
	orderCap := hint
	if orderCap > 4 {
		orderCap = 4
	}
	return &laneBoundedMap[K, V]{
		entries: make(map[K]V, hint),
		order:   make([]K, 0, orderCap),
		max:     max,
	}
}

func (m *laneBoundedMap[K, V]) size() int {
	if m == nil {
		return 0
	}
	return len(m.entries)
}

func (m *laneBoundedMap[K, V]) reset() {
	if m == nil {
		return
	}
	clear(m.entries)
	clear(m.order)
	m.order = m.order[:0]
	m.head = 0
	m.evictions = 0
}

func (m *laneBoundedMap[K, V]) get(key K) (V, bool) {
	var zero V
	if m == nil {
		return zero, false
	}
	value, ok := m.entries[key]
	return value, ok
}

func (m *laneBoundedMap[K, V]) put(key K, value V) {
	if m == nil {
		return
	}
	if _, exists := m.entries[key]; exists {
		m.entries[key] = value
		return
	}
	if m.max > 0 && len(m.entries) >= m.max {
		for m.head < len(m.order) {
			old := m.order[m.head]
			m.head++
			if _, ok := m.entries[old]; ok {
				delete(m.entries, old)
				m.evictions++
				break
			}
		}
		if m.head > 0 && (m.head >= len(m.order) || (m.head > 64 && m.head*2 >= len(m.order))) {
			m.order = append([]K(nil), m.order[m.head:]...)
			m.head = 0
		}
	}
	m.entries[key] = value
	m.order = append(m.order, key)
}

type laneDetailCacheEntry struct {
	candidates []pcbrouting.JointCandidate
	metas      []laneDetailCandidateMeta
	failure    *LaneDetailFailure
}

type laneDetailRouteCache struct {
	mu      sync.Mutex
	entries *laneBoundedMap[laneHash, laneDetailCacheEntry]
	hits    int
	misses  int
}

func newLaneDetailRouteCache() *laneDetailRouteCache {
	return newLaneDetailRouteCacheLimit(laneDetailDefaultRouteCacheEntries)
}

func newLaneDetailRouteCacheLimit(limit int) *laneDetailRouteCache {
	if limit <= 0 {
		limit = laneDetailDefaultRouteCacheEntries
	}
	return &laneDetailRouteCache{entries: newLaneBoundedMapHint[laneHash, laneDetailCacheEntry](limit, 8)}
}

var laneDetailRouteCachePool = make(chan *laneDetailRouteCache, 64)

func acquireLaneDetailRouteCache() *laneDetailRouteCache {
	select {
	case c := <-laneDetailRouteCachePool:
		return c
	default:
		return newLaneDetailRouteCache()
	}
}

func (c *laneDetailRouteCache) release() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.entries.reset()
	c.hits = 0
	c.misses = 0
	c.mu.Unlock()
	select {
	case laneDetailRouteCachePool <- c:
	default:
	}
}

func (c *laneDetailRouteCache) evictionCount() int {
	if c == nil || c.entries == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.entries.evictions
}

func (c *laneDetailRouteCache) getWithMeta(key laneHash) ([]pcbrouting.JointCandidate, []laneDetailCandidateMeta, *LaneDetailFailure, bool) {
	if c == nil {
		return nil, nil, nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries.get(key)
	if !ok {
		c.misses++
		return nil, nil, nil, false
	}
	c.hits++
	var metas []laneDetailCandidateMeta
	if len(entry.metas) > 0 {
		metas = append([]laneDetailCandidateMeta(nil), entry.metas...)
	}
	return cloneLaneCandidates(entry.candidates), metas, cloneLaneDetailFailure(entry.failure), true
}

func (c *laneDetailRouteCache) get(key laneHash) ([]pcbrouting.JointCandidate, *LaneDetailFailure, bool) {
	candidates, _, failure, ok := c.getWithMeta(key)
	return candidates, failure, ok
}

func (c *laneDetailRouteCache) put(key laneHash, candidates []pcbrouting.JointCandidate, failure *LaneDetailFailure) {
	c.putMeta(key, candidates, nil, failure)
}

func (c *laneDetailRouteCache) putMeta(key laneHash, candidates []pcbrouting.JointCandidate, metas []laneDetailCandidateMeta, failure *LaneDetailFailure) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	var copiedMetas []laneDetailCandidateMeta
	if len(metas) > 0 {
		copiedMetas = append([]laneDetailCandidateMeta(nil), metas...)
	}
	c.entries.put(key, laneDetailCacheEntry{
		candidates: cloneLaneCandidates(candidates),
		metas:      copiedMetas,
		failure:    cloneLaneDetailFailure(failure),
	})
}

func cloneLaneCandidates(in []pcbrouting.JointCandidate) []pcbrouting.JointCandidate {
	if in == nil {
		return nil
	}
	out := make([]pcbrouting.JointCandidate, len(in))
	routesTotal, pointsTotal, viasTotal := 0, 0, 0
	for i := range in {
		routesTotal += len(in[i].Routes)
		viasTotal += len(in[i].Vias)
		for j := range in[i].Routes {
			pointsTotal += len(in[i].Routes[j].Points)
		}
	}
	var routeStore []pcbrouting.LayerRoute
	if routesTotal > 0 {
		routeStore = make([]pcbrouting.LayerRoute, routesTotal)
	}
	var pointStore []pcbmodel.Point
	if pointsTotal > 0 {
		pointStore = make([]pcbmodel.Point, pointsTotal)
	}
	var viaStore []pcbrouting.RouteVia
	if viasTotal > 0 {
		viaStore = make([]pcbrouting.RouteVia, viasTotal)
	}
	ri, pi, vi := 0, 0, 0
	for i := range in {
		cand := &in[i]
		cloned := &out[i]
		cloned.DemandID = cand.DemandID
		if n := len(cand.Routes); n > 0 {
			routes := routeStore[ri : ri+n : ri+n]
			ri += n
			cloned.Routes = routes
			for j := range cand.Routes {
				route := cand.Routes[j]
				routes[j] = route
				if pn := len(route.Points); pn > 0 {
					points := pointStore[pi : pi+pn : pi+pn]
					pi += pn
					copy(points, route.Points)
					routes[j].Points = points
				} else {
					routes[j].Points = nil
				}
			}
		}
		if n := len(cand.Vias); n > 0 {
			vias := viaStore[vi : vi+n : vi+n]
			vi += n
			copy(vias, cand.Vias)
			cloned.Vias = vias
		}
	}
	return out
}

func cloneLaneDetailFailure(in *LaneDetailFailure) *LaneDetailFailure {
	if in == nil {
		return nil
	}
	out := *in
	out.Blockers = append([]LaneDetailBlocker(nil), in.Blockers...)
	out.Branches = append([]LaneDetailBranchAttempt(nil), in.Branches...)
	return &out
}

type laneHash [16]byte

func laneHashSum(sum []byte) laneHash {
	var out laneHash
	copy(out[:], sum)
	return out
}

func xorLaneHash(a, b laneHash) laneHash {
	var out laneHash
	for i := range out {
		out[i] = a[i] ^ b[i]
	}
	return out
}

const laneHexDigits = "0123456789abcdef"

func laneHashHex(h laneHash) string {
	var buf [32]byte
	for i, b := range h {
		buf[i*2] = laneHexDigits[b>>4]
		buf[i*2+1] = laneHexDigits[b&15]
	}
	return string(buf[:])
}

// laneHasher is an allocation-free FNV-1a 128-bit streaming hash over binary
// field encodings. It replaces fmt.Fprintf/fnv.Hash allocations on hot candidate
// cache paths while remaining fully deterministic across processes.
type laneHasher struct {
	lo, hi uint64
}

const (
	laneFNV128OffsetLo = uint64(0x62b821756295c58d)
	laneFNV128OffsetHi = uint64(0x6c62272e07bb0142)
	laneFNV128PrimeLo  = uint64(0x13b)
	laneFNV128PrimeHi  = uint64(0x1000000)
)

func newLaneHasher() laneHasher {
	return laneHasher{lo: laneFNV128OffsetLo, hi: laneFNV128OffsetHi}
}

func (h *laneHasher) addByte(b byte) {
	lo := h.lo ^ uint64(b)
	mulHi, mulLo := bits.Mul64(lo, laneFNV128PrimeLo)
	h.hi = mulHi + lo*laneFNV128PrimeHi + h.hi*laneFNV128PrimeLo
	h.lo = mulLo
}

func (h *laneHasher) addUint64(v uint64) {
	lo, hi := h.lo, h.hi
	lo ^= v & 0xff
	mulHi, mulLo := bits.Mul64(lo, laneFNV128PrimeLo)
	hi = mulHi + lo*laneFNV128PrimeHi + hi*laneFNV128PrimeLo
	lo = mulLo
	v >>= 8
	lo ^= v & 0xff
	mulHi, mulLo = bits.Mul64(lo, laneFNV128PrimeLo)
	hi = mulHi + lo*laneFNV128PrimeHi + hi*laneFNV128PrimeLo
	lo = mulLo
	v >>= 8
	lo ^= v & 0xff
	mulHi, mulLo = bits.Mul64(lo, laneFNV128PrimeLo)
	hi = mulHi + lo*laneFNV128PrimeHi + hi*laneFNV128PrimeLo
	lo = mulLo
	v >>= 8
	lo ^= v & 0xff
	mulHi, mulLo = bits.Mul64(lo, laneFNV128PrimeLo)
	hi = mulHi + lo*laneFNV128PrimeHi + hi*laneFNV128PrimeLo
	lo = mulLo
	v >>= 8
	lo ^= v & 0xff
	mulHi, mulLo = bits.Mul64(lo, laneFNV128PrimeLo)
	hi = mulHi + lo*laneFNV128PrimeHi + hi*laneFNV128PrimeLo
	lo = mulLo
	v >>= 8
	lo ^= v & 0xff
	mulHi, mulLo = bits.Mul64(lo, laneFNV128PrimeLo)
	hi = mulHi + lo*laneFNV128PrimeHi + hi*laneFNV128PrimeLo
	lo = mulLo
	v >>= 8
	lo ^= v & 0xff
	mulHi, mulLo = bits.Mul64(lo, laneFNV128PrimeLo)
	hi = mulHi + lo*laneFNV128PrimeHi + hi*laneFNV128PrimeLo
	lo = mulLo
	v >>= 8
	lo ^= v & 0xff
	mulHi, mulLo = bits.Mul64(lo, laneFNV128PrimeLo)
	hi = mulHi + lo*laneFNV128PrimeHi + hi*laneFNV128PrimeLo
	lo = mulLo
	h.lo, h.hi = lo, hi
}

func (h *laneHasher) addInt(v int) {
	h.addUint64(uint64(v))
}

func (h *laneHasher) addFloat64(v float64) {
	h.addUint64(math.Float64bits(v))
}

func (h *laneHasher) addHash(v laneHash) {
	h.addUint64(uint64(v[0]) | uint64(v[1])<<8 | uint64(v[2])<<16 | uint64(v[3])<<24 |
		uint64(v[4])<<32 | uint64(v[5])<<40 | uint64(v[6])<<48 | uint64(v[7])<<56)
	h.addUint64(uint64(v[8]) | uint64(v[9])<<8 | uint64(v[10])<<16 | uint64(v[11])<<24 |
		uint64(v[12])<<32 | uint64(v[13])<<40 | uint64(v[14])<<48 | uint64(v[15])<<56)
}

func (h *laneHasher) addString(s string) {
	h.addUint64(uint64(len(s)))
	for len(s) >= 8 {
		h.addUint64(uint64(s[0]) | uint64(s[1])<<8 | uint64(s[2])<<16 | uint64(s[3])<<24 |
			uint64(s[4])<<32 | uint64(s[5])<<40 | uint64(s[6])<<48 | uint64(s[7])<<56)
		s = s[8:]
	}
	if len(s) > 0 {
		lo, hi := h.lo, h.hi
		for i := 0; i < len(s); i++ {
			lo ^= uint64(s[i])
			mulHi, mulLo := bits.Mul64(lo, laneFNV128PrimeLo)
			hi = mulHi + lo*laneFNV128PrimeHi + hi*laneFNV128PrimeLo
			lo = mulLo
		}
		h.lo, h.hi = lo, hi
	}
}

func (h *laneHasher) sum() laneHash {
	var out laneHash
	lo, hi := h.lo, h.hi
	for i := 0; i < 8; i++ {
		out[i] = byte(lo)
		lo >>= 8
		out[8+i] = byte(hi)
		hi >>= 8
	}
	return out
}

func laneCandidateHash(c pcbrouting.JointCandidate) laneHash {
	h := newLaneHasher()
	h.addString(c.DemandID)
	h.addInt(len(c.Routes))
	for _, route := range c.Routes {
		h.addString(route.ID)
		h.addString(route.Net)
		h.addInt(route.Layer)
		h.addFloat64(route.Width)
		h.addInt(len(route.Points))
		for _, point := range route.Points {
			h.addFloat64(point[0])
			h.addFloat64(point[1])
		}
	}
	h.addInt(len(c.Vias))
	for _, via := range c.Vias {
		h.addString(via.ID)
		h.addString(via.Net)
		h.addInt(via.From)
		h.addInt(via.To)
		h.addFloat64(via.At[0])
		h.addFloat64(via.At[1])
		h.addFloat64(via.Diameter)
		h.addFloat64(via.Drill)
	}
	return h.sum()
}

// sameLaneCandidate mirrors the previous formatted lane candidate key fields:
// demand id, route layers/points and via endpoints/coordinates.
func sameLaneCandidate(a, b pcbrouting.JointCandidate) bool {
	if a.DemandID != b.DemandID || len(a.Routes) != len(b.Routes) || len(a.Vias) != len(b.Vias) {
		return false
	}
	for i := range a.Routes {
		ar, br := &a.Routes[i], &b.Routes[i]
		if ar.Layer != br.Layer || len(ar.Points) != len(br.Points) {
			return false
		}
		for j := range ar.Points {
			if ar.Points[j] != br.Points[j] {
				return false
			}
		}
	}
	for i := range a.Vias {
		av, bv := &a.Vias[i], &b.Vias[i]
		if av.From != bv.From || av.To != bv.To || av.At != bv.At {
			return false
		}
	}
	return true
}

func hashSelectedCandidates(selected []pcbrouting.JointCandidate) laneHash {
	var out laneHash
	for _, cand := range selected {
		out = xorLaneHash(out, laneCandidateHash(cand))
	}
	return out
}

func laneReservationLayerHash(selected []pcbrouting.JointCandidate, net string, layer int) laneHash {
	h := newLaneHasher()
	for _, cand := range selected {
		contributed := false
		for _, route := range cand.Routes {
			if route.Net == net || route.Layer != layer || len(route.Points) < 2 {
				continue
			}
			if !contributed {
				h.addString(cand.DemandID)
				contributed = true
			}
			h.addByte(1)
			h.addString(route.ID)
			h.addString(route.Net)
			h.addFloat64(route.Width)
			h.addInt(len(route.Points))
			for _, pt := range route.Points {
				h.addFloat64(pt[0])
				h.addFloat64(pt[1])
			}
		}
		for _, via := range cand.Vias {
			if via.Net == net {
				continue
			}
			if !contributed {
				h.addString(cand.DemandID)
				contributed = true
			}
			h.addByte(2)
			h.addString(via.ID)
			h.addString(via.Net)
			h.addInt(via.From)
			h.addInt(via.To)
			h.addFloat64(via.At[0])
			h.addFloat64(via.At[1])
			h.addFloat64(via.Diameter)
			h.addFloat64(via.Drill)
		}
	}
	return h.sum()
}

func laneAvoidListKey(avoids []laneDetailAvoid) string {
	if len(avoids) == 0 {
		return ""
	}
	h := newLaneHasher()
	h.addInt(len(avoids))
	for _, avoid := range avoids {
		h.addInt(avoid.layer)
		h.addInt(len(avoid.points))
		for _, point := range avoid.points {
			h.addFloat64(point[0])
			h.addFloat64(point[1])
		}
	}
	return laneHashHex(h.sum())
}

func laneDemandPathKey(d Demand, path []LaneCell) string {
	h := newLaneHasher()
	h.addString(d.ID)
	h.addString(d.Net)
	h.addString(d.From)
	h.addString(d.To)
	h.addFloat64(d.Width)
	h.addInt(len(d.Layers))
	for _, layer := range d.Layers {
		h.addInt(layer)
	}
	h.addInt(d.MaxVias)
	h.addInt(len(path))
	for _, cell := range path {
		h.addInt(cell.Layer)
		h.addFloat64(cell.Point[0])
		h.addFloat64(cell.Point[1])
	}
	return laneHashHex(h.sum())
}

type laneDetailKeyState struct {
	prefix         string
	optionsKey     string
	optionPitch    float64
	optionGuide    float64
	optionChamfer  float64
	optionDetour   float64
	optionMaxState int
	demandPaths    map[string]string
}

func newLaneDetailKeyState(board pcbmodel.Board, req RoutingRequest, assignment LaneAssignment, opts LaneDetailOptions) *laneDetailKeyState {
	h := newLaneHasher()
	h.addString(board.SemanticHash)
	h.addFloat64(req.Step)
	state := &laneDetailKeyState{
		prefix:         laneHashHex(h.sum()),
		optionsKey:     laneDetailRouteOptionsKey(opts),
		optionPitch:    opts.Pitch,
		optionGuide:    opts.GuideWeight,
		optionChamfer:  opts.GuideChamfer,
		optionDetour:   opts.MaxDetour,
		optionMaxState: opts.MaxStates,
		demandPaths:    make(map[string]string, len(req.Demands)),
	}
	for i, demand := range req.Demands {
		var path []LaneCell
		if i < len(assignment.Paths) {
			path = assignment.Paths[i]
		}
		state.demandPaths[demand.ID] = laneDemandPathKey(demand, path)
	}
	return state
}

// laneDetailGeometryMemo caches pure geometry lookups within one
// order/rip-up trajectory. Keys include the precomputed demand/path tag and
// selected-route hash so entries cannot leak across demands, layers or selected
// route sets. All tables are FIFO-bounded to cap memory on long searches.
// Counters exist only for internal tests.
type laneDetailGeometryMemo struct {
	clearRuntimeChunk *laneDetailClearRuntimeChunk
	clearRuntimeFree  *laneDetailClearRuntimeChunk
	clearRuntimeUsed  int
	sharedBases       *laneDetailSharedBases
	clears            *laneBoundedMap[laneDetailClearKey, pcbrouting.SegmentClear]
	bases             *laneBoundedMap[laneDetailClearBaseKey, *segmentClearBase]
	reservations      *laneBoundedMap[laneDetailReservationKey, *segmentClearReservation]
	guides            *laneBoundedMap[laneDetailGuideKey, [][]pcbmodel.Point]
	selectedAvoid     *laneBoundedMap[laneDetailSelectedAvoidKey, map[int][][]pcbmodel.Point]
	vias              *laneBoundedMap[laneDetailViaKey, []pcbmodel.Point]
	blockers          *laneBoundedMap[laneDetailBlockerKey, []LaneDetailBlocker]
	clearHits         int
	clearMisses       int
	baseHits          int
	baseMisses        int
	reserveHits       int
	reserveMisses     int
	guideHits         int
	guideMisses       int
	avoidHits         int
	avoidMisses       int
	viaHits           int
	viaMisses         int
	blockerHits       int
	blockerMisses     int
	modeDedup         int
	earlyStops        int
}

type laneDetailClearKey struct {
	demand   string
	layer    int
	selected laneHash
}

type laneDetailClearBaseKey struct {
	demand string
	layer  int
}

type laneDetailReservationKey struct {
	demand   string
	layer    int
	selected laneHash
}

type laneDetailGuideKey struct {
	demand    string
	layer     int
	lo, hi    int
	chamfer   float64
	alternate bool
}

type laneDetailSelectedAvoidKey struct {
	selected  laneHash
	pitch     float64
	maxPoints int
}

type laneDetailViaKey struct {
	demand     string
	transition int
	step       float64
	pitch      float64
	selected   laneHash
}

type laneDetailBlockerKey struct {
	path     string
	layer    int
	pitch    float64
	selected laneHash
}

const laneDetailDefaultSharedBaseEntries = 64
const laneDetailDefaultSharedReservationEntries = 256

type segmentClearBaseKey struct {
	board  string
	demand laneHash
	layer  int
}

type segmentClearReservationKey struct {
	board    string
	demand   laneHash
	layer    int
	selected laneHash
}

func laneDemandGeometryKey(d Demand) laneHash {
	h := newLaneHasher()
	h.addString(d.ID)
	h.addString(d.Net)
	h.addString(d.From)
	h.addString(d.To)
	h.addFloat64(d.Width)
	h.addInt(len(d.Layers))
	for _, layer := range d.Layers {
		h.addInt(layer)
	}
	h.addInt(d.MaxVias)
	return h.sum()
}

// laneDetailSharedBases is a bounded, thread-safe cache of immutable static
// segmentClearBase snapshots. It is scoped to one LaneDetailEmit or one
// AutoRouteLanePlan so parallel orders and Auto trials reuse board obstacle
// snapshots without sharing selected reservations or solve budgets.
type laneDetailSharedBases struct {
	mu              sync.Mutex
	boards          *laneBoundedMap[string, *compiledBoardGeometry]
	bases           *laneBoundedMap[segmentClearBaseKey, *segmentClearBase]
	reservations    *laneBoundedMap[segmentClearReservationKey, *segmentClearReservation]
	escapes         *laneBoundedMap[laneDetailEscapeCacheKey, DemandEscapes]
	baseGrids       *laneBoundedMap[laneDetailBaseGridCacheKey, laneBaseGrid]
	guides          *laneBoundedMap[laneDetailGuideKey, [][]pcbmodel.Point]
	hits            int
	misses          int
	reservationHits int
	reserveMisses   int
	boardHits       int
	boardMisses     int
	escapeHits      int
	escapeMisses    int
	baseGridHits    int
	baseGridMisses  int
}

func newLaneDetailSharedBases() *laneDetailSharedBases {
	return newLaneDetailSharedBasesLimits(laneDetailDefaultSharedBaseEntries, laneDetailDefaultSharedReservationEntries)
}

// release returns pooled static buffers owned by s and clears all cache maps.
// Callers must only invoke it once they own s exclusively and no goroutine or
// returned result can still reference its cached geometry.
func (s *laneDetailSharedBases) release() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, grid := range s.baseGrids.entries {
		releaseLaneBaseGrid(&grid)
	}
	for _, base := range s.bases.entries {
		releaseSegmentClearBase(base)
	}
	for _, res := range s.reservations.entries {
		releaseSegmentClearReservation(res)
	}
	for _, esc := range s.escapes.entries {
		releaseDemandEscapes(esc)
	}
	s.baseGrids.reset()
	s.bases.reset()
	s.reservations.reset()
	s.escapes.reset()
	s.guides.reset()
	s.boards.reset()
	s.hits, s.misses = 0, 0
	s.reservationHits, s.reserveMisses = 0, 0
	s.boardHits, s.boardMisses = 0, 0
	s.escapeHits, s.escapeMisses = 0, 0
	s.baseGridHits, s.baseGridMisses = 0, 0
}

func newLaneDetailSharedBasesLimit(limit int) *laneDetailSharedBases {
	return newLaneDetailSharedBasesLimits(limit, limit)
}

func newLaneDetailSharedBasesLimits(baseLimit, reservationLimit int) *laneDetailSharedBases {
	if baseLimit <= 0 {
		baseLimit = laneDetailDefaultSharedBaseEntries
	}
	if reservationLimit <= 0 {
		reservationLimit = laneDetailDefaultSharedReservationEntries
	}
	return &laneDetailSharedBases{
		boards:       newLaneBoundedMap[string, *compiledBoardGeometry](16),
		bases:        newLaneBoundedMapHint[segmentClearBaseKey, *segmentClearBase](baseLimit, 8),
		reservations: newLaneBoundedMapHint[segmentClearReservationKey, *segmentClearReservation](reservationLimit, 16),
		escapes:      newLaneBoundedMapHint[laneDetailEscapeCacheKey, DemandEscapes](64, 8),
		baseGrids:    newLaneBoundedMap[laneDetailBaseGridCacheKey, laneBaseGrid](64),
		guides:       newLaneBoundedMapHint[laneDetailGuideKey, [][]pcbmodel.Point](256, 8),
	}
}

func (s *laneDetailSharedBases) compiledBoard(board pcbmodel.Board) *compiledBoardGeometry {
	if s == nil {
		return newCompiledBoardGeometry(board)
	}
	key := board.SemanticHash
	s.mu.Lock()
	if geom, ok := s.boards.get(key); ok {
		s.boardHits++
		s.mu.Unlock()
		return geom
	}
	s.boardMisses++
	s.mu.Unlock()
	geom := newCompiledBoardGeometry(board)
	s.mu.Lock()
	if existing, ok := s.boards.get(key); ok {
		s.boardHits++
		s.mu.Unlock()
		return existing
	}
	s.boards.put(key, geom)
	s.mu.Unlock()
	return geom
}

func (s *laneDetailSharedBases) compiledBoardStats() (hits, misses, size, evictions int) {
	if s == nil {
		return 0, 0, 0, 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.boardHits, s.boardMisses, s.boards.size(), s.boards.evictions
}

func (s *laneDetailSharedBases) guideVariants(demand string, path []LaneCell, layer, lo, hi int, chamfer float64, alternate bool) [][]pcbmodel.Point {
	if s == nil {
		variants := laneGuideVariantsFor(path, layer, lo, hi, chamfer, alternate)
		if len(variants) == 0 {
			variants = [][]pcbmodel.Point{nil}
		}
		return variants
	}
	key := laneDetailGuideKey{demand: demand, layer: layer, lo: lo, hi: hi, chamfer: chamfer, alternate: alternate}
	s.mu.Lock()
	if variants, ok := s.guides.get(key); ok {
		s.mu.Unlock()
		return variants
	}
	s.mu.Unlock()
	variants := laneGuideVariantsFor(path, layer, lo, hi, chamfer, alternate)
	if len(variants) == 0 {
		variants = [][]pcbmodel.Point{nil}
	}
	s.mu.Lock()
	if existing, ok := s.guides.get(key); ok {
		s.mu.Unlock()
		return existing
	}
	s.guides.put(key, variants)
	s.mu.Unlock()
	return variants
}

func (s *laneDetailSharedBases) getOrBuild(board pcbmodel.Board, d Demand, layer int) *segmentClearBase {
	if s == nil {
		return buildSegmentClearBase(board, d, layer)
	}
	key := segmentClearBaseKey{board: board.SemanticHash, demand: laneDemandGeometryKey(d), layer: layer}
	s.mu.Lock()
	if base, ok := s.bases.get(key); ok {
		s.hits++
		s.mu.Unlock()
		return base
	}
	s.misses++
	s.mu.Unlock()
	boardGeom := s.compiledBoard(board)
	base := buildSegmentClearBaseParts(board, d, layer, boardGeom.outline, boardGeom.pads)
	s.mu.Lock()
	if existing, ok := s.bases.get(key); ok {
		s.hits++
		s.mu.Unlock()
		return existing
	}
	s.bases.put(key, base)
	s.mu.Unlock()
	return base
}

func (s *laneDetailSharedBases) getOrBuildReservation(base *segmentClearBase, d Demand, layer int, selected []pcbrouting.JointCandidate, reservationHash laneHash) *segmentClearReservation {
	if s == nil || base == nil {
		return buildSegmentClearReservation(base, selected)
	}
	key := segmentClearReservationKey{
		board: base.board.SemanticHash, demand: laneDemandGeometryKey(d),
		layer: layer, selected: reservationHash,
	}
	s.mu.Lock()
	if reservation, ok := s.reservations.get(key); ok {
		s.reservationHits++
		s.mu.Unlock()
		return reservation
	}
	s.reserveMisses++
	s.mu.Unlock()
	reservation := buildSegmentClearReservation(base, selected)
	s.mu.Lock()
	if existing, ok := s.reservations.get(key); ok {
		s.reservationHits++
		s.mu.Unlock()
		return existing
	}
	s.reservations.put(key, reservation)
	s.mu.Unlock()
	return reservation
}

func (s *laneDetailSharedBases) stats() (hits, misses, size, evictions int) {
	if s == nil {
		return 0, 0, 0, 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hits, s.misses, s.bases.size(), s.bases.evictions
}

func (s *laneDetailSharedBases) reservationStats() (hits, misses, size, evictions int) {
	if s == nil {
		return 0, 0, 0, 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reservationHits, s.reserveMisses, s.reservations.size(), s.reservations.evictions
}

const laneDetailClearRuntimeChunkSize = 8

type laneDetailClearRuntimeChunk struct {
	runtimes [laneDetailClearRuntimeChunkSize]segmentClearRuntime
	next     *laneDetailClearRuntimeChunk
}

var laneDetailGeometryMemoPool = make(chan *laneDetailGeometryMemo, 64)

func newLaneDetailGeometryMemo() *laneDetailGeometryMemo {
	return newLaneDetailGeometryMemoLimit(laneDetailDefaultGeometryEntries)
}

func acquireLaneDetailGeometryMemo() *laneDetailGeometryMemo {
	select {
	case m := <-laneDetailGeometryMemoPool:
		return m
	default:
		return newLaneDetailGeometryMemo()
	}
}

func (m *laneDetailGeometryMemo) reset() {
	if m == nil {
		return
	}
	for chunk := m.clearRuntimeChunk; chunk != nil; {
		next := chunk.next
		for i := range chunk.runtimes {
			chunk.runtimes[i].releaseForReuse()
		}
		chunk.next = m.clearRuntimeFree
		m.clearRuntimeFree = chunk
		chunk = next
	}
	m.clearRuntimeChunk = nil
	m.clearRuntimeUsed = 0
	m.sharedBases = nil
	m.clears.reset()
	m.bases.reset()
	m.reservations.reset()
	m.guides.reset()
	m.selectedAvoid.reset()
	m.vias.reset()
	m.blockers.reset()
	m.clearHits = 0
	m.clearMisses = 0
	m.baseHits = 0
	m.baseMisses = 0
	m.reserveHits = 0
	m.reserveMisses = 0
	m.guideHits = 0
	m.guideMisses = 0
	m.avoidHits = 0
	m.avoidMisses = 0
	m.viaHits = 0
	m.viaMisses = 0
	m.blockerHits = 0
	m.blockerMisses = 0
	m.modeDedup = 0
	m.earlyStops = 0
}

func (m *laneDetailGeometryMemo) release() {
	if m == nil {
		return
	}
	m.reset()
	select {
	case laneDetailGeometryMemoPool <- m:
	default:
	}
}

func newLaneDetailGeometryMemoLimit(limit int) *laneDetailGeometryMemo {
	if limit <= 0 {
		limit = laneDetailDefaultGeometryEntries
	}
	return &laneDetailGeometryMemo{
		clears:        newLaneBoundedMapHint[laneDetailClearKey, pcbrouting.SegmentClear](limit, 16),
		bases:         newLaneBoundedMapHint[laneDetailClearBaseKey, *segmentClearBase](limit, 8),
		reservations:  newLaneBoundedMapHint[laneDetailReservationKey, *segmentClearReservation](limit, 16),
		guides:        newLaneBoundedMapHint[laneDetailGuideKey, [][]pcbmodel.Point](limit, 8),
		selectedAvoid: newLaneBoundedMapHint[laneDetailSelectedAvoidKey, map[int][][]pcbmodel.Point](limit, 8),
		vias:          newLaneBoundedMap[laneDetailViaKey, []pcbmodel.Point](limit),
		blockers:      newLaneBoundedMapHint[laneDetailBlockerKey, []LaneDetailBlocker](limit, 8),
	}
}

func (m *laneDetailGeometryMemo) guideVariants(demand string, path []LaneCell, layer, lo, hi int, chamfer float64, alternate bool) [][]pcbmodel.Point {
	key := laneDetailGuideKey{demand: demand, layer: layer, lo: lo, hi: hi, chamfer: chamfer, alternate: alternate}
	if m != nil {
		if variants, ok := m.guides.get(key); ok {
			m.guideHits++
			return variants
		}
	}
	var variants [][]pcbmodel.Point
	if m != nil && m.sharedBases != nil {
		variants = m.sharedBases.guideVariants(demand, path, layer, lo, hi, chamfer, alternate)
	} else {
		variants = laneGuideVariantsFor(path, layer, lo, hi, chamfer, alternate)
		if len(variants) == 0 {
			variants = [][]pcbmodel.Point{nil}
		}
	}
	if m != nil {
		m.guideMisses++
		m.guides.put(key, variants)
	}
	return variants
}

func (m *laneDetailGeometryMemo) clearBase(board pcbmodel.Board, d Demand, layer int, demandTag string) *segmentClearBase {
	key := laneDetailClearBaseKey{demand: demandTag, layer: layer}
	if m != nil {
		if base, ok := m.bases.get(key); ok {
			m.baseHits++
			return base
		}
	}
	var base *segmentClearBase
	if m != nil && m.sharedBases != nil {
		base = m.sharedBases.getOrBuild(board, d, layer)
	} else {
		base = buildSegmentClearBase(board, d, layer)
	}
	if m != nil {
		m.baseMisses++
		m.bases.put(key, base)
	}
	return base
}

func (m *laneDetailGeometryMemo) selectedReservation(base *segmentClearBase, d Demand, selected []pcbrouting.JointCandidate, demandTag string, layer int, _ laneHash) *segmentClearReservation {
	reservationHash := laneReservationLayerHash(selected, d.Net, layer)
	key := laneDetailReservationKey{demand: demandTag, layer: layer, selected: reservationHash}
	if m != nil {
		if reservation, ok := m.reservations.get(key); ok {
			m.reserveHits++
			return reservation
		}
	}
	var reservation *segmentClearReservation
	if m != nil && m.sharedBases != nil {
		reservation = m.sharedBases.getOrBuildReservation(base, d, layer, selected, reservationHash)
	} else {
		reservation = buildSegmentClearReservation(base, selected)
	}
	if m != nil {
		m.reserveMisses++
		m.reservations.put(key, reservation)
	}
	return reservation
}

func (m *laneDetailGeometryMemo) segmentClear(board pcbmodel.Board, d Demand, layer int, selected []pcbrouting.JointCandidate, demandTag string, selectedHash laneHash) pcbrouting.SegmentClear {
	key := laneDetailClearKey{demand: demandTag, layer: layer, selected: selectedHash}
	if m != nil {
		if clear, ok := m.clears.get(key); ok {
			m.clearHits++
			return clear
		}
		m.clearMisses++
	}
	base := m.clearBase(board, d, layer, demandTag)
	reservation := m.selectedReservation(base, d, selected, demandTag, layer, selectedHash)
	var clear pcbrouting.SegmentClear
	if m == nil {
		clear = base.clearFast(reservation)
	} else {
		if m.clearRuntimeChunk == nil || m.clearRuntimeUsed >= len(m.clearRuntimeChunk.runtimes) {
			if m.clearRuntimeFree != nil {
				chunk := m.clearRuntimeFree
				m.clearRuntimeFree = chunk.next
				chunk.next = m.clearRuntimeChunk
				m.clearRuntimeChunk = chunk
			} else {
				m.clearRuntimeChunk = &laneDetailClearRuntimeChunk{next: m.clearRuntimeChunk}
			}
			m.clearRuntimeUsed = 0
		}
		rt := &m.clearRuntimeChunk.runtimes[m.clearRuntimeUsed]
		m.clearRuntimeUsed++
		rt.begin(base, reservation)
		if rt.clearFn == nil {
			rt.clearFn = rt.clear
		}
		clear = rt.clearFn
	}
	if m != nil {
		m.clears.put(key, clear)
	}
	return clear
}

func (m *laneDetailGeometryMemo) selectedAvoidGroups(selected []pcbrouting.JointCandidate, selectedHash laneHash, pitch float64) map[int][][]pcbmodel.Point {
	key := laneDetailSelectedAvoidKey{selected: selectedHash, pitch: pitch, maxPoints: 32}
	if m != nil {
		if groups, ok := m.selectedAvoid.get(key); ok {
			m.avoidHits++
			return groups
		}
		m.avoidMisses++
	}
	groups := map[int][][]pcbmodel.Point{}
	for _, cand := range selected {
		for _, route := range cand.Routes {
			if len(route.Points) < 2 {
				continue
			}
			if sampled := resampleLaneRoute(route.Points, pitch, 32); len(sampled) > 0 {
				groups[route.Layer] = append(groups[route.Layer], sampled)
			}
		}
	}
	if m != nil {
		m.selectedAvoid.put(key, groups)
	}
	return groups
}

func (m *laneDetailGeometryMemo) viaLegalSites(board pcbmodel.Board, d Demand, req RoutingRequest, selected []pcbrouting.JointCandidate, demandTag string, transition int, at, toward pcbmodel.Point, pitch float64, selectedHash laneHash) []pcbmodel.Point {
	key := laneDetailViaKey{demand: demandTag, transition: transition, step: req.Step, pitch: pitch, selected: selectedHash}
	if m != nil {
		if sites, ok := m.vias.get(key); ok {
			m.viaHits++
			return sites
		}
		m.viaMisses++
	}
	sites := viaSites(board, d, req, selected, at, toward)
	var legal []pcbmodel.Point
	for _, site := range sites {
		if pointDistance(site, at) > 3*pitch {
			continue
		}
		if !laneViaTrackClear(board, d, site, selected) {
			continue
		}
		legal = append(legal, site)
		if len(legal) >= 4 {
			break
		}
	}
	if m != nil {
		m.vias.put(key, legal)
	}
	return legal
}

func (m *laneDetailGeometryMemo) blockerDetails(req RoutingRequest, entries []laneDetailSelectedEntry, path []LaneCell, layer int, pitch float64, pathTag string, selectedHash laneHash) []LaneDetailBlocker {
	key := laneDetailBlockerKey{path: pathTag, layer: layer, pitch: pitch, selected: selectedHash}
	if m != nil {
		if blockers, ok := m.blockers.get(key); ok {
			m.blockerHits++
			return append([]LaneDetailBlocker(nil), blockers...)
		}
		m.blockerMisses++
	}
	blockers := laneBlockerDetailsEntries(req, entries, path, layer, pitch, 8)
	if m != nil {
		m.blockers.put(key, append([]LaneDetailBlocker(nil), blockers...))
	}
	return blockers
}

type laneOrderOutcome struct {
	index   int
	result  LaneEmitResult
	count   int
	success bool
}

// laneDetailAvoid makes a demand's route avoid another lane corridor on one
// layer. It is used only by blocker alternative-route attempts.
type laneDetailAvoid struct {
	layer  int
	points []pcbmodel.Point
}

const laneDetailAvoidWeight = 2.0

type laneDetailAttempt struct {
	order           []int
	avoids          map[int][]laneDetailAvoid
	avoidWeight     float64
	avoidSelected   bool
	alternateGuides bool
}

func laneAvoidGuides(path []LaneCell) []laneDetailAvoid {
	type layerCount struct {
		layer int
		count int
	}
	var layerBuf [4]layerCount
	layers := layerBuf[:0]
	for _, cell := range path {
		idx := -1
		for i := range layers {
			if layers[i].layer == cell.Layer {
				idx = i
				break
			}
		}
		if idx < 0 {
			idx = len(layers)
			layers = append(layers, layerCount{layer: cell.Layer})
		}
		layers[idx].count++
	}
	for i := 1; i < len(layers); i++ {
		entry := layers[i]
		j := i - 1
		for j >= 0 && layers[j].layer > entry.layer {
			layers[j+1] = layers[j]
			j--
		}
		layers[j+1] = entry
	}
	out := make([]laneDetailAvoid, len(layers))
	for i := range layers {
		out[i].layer = layers[i].layer
		out[i].points = make([]pcbmodel.Point, 0, layers[i].count)
	}
	for _, cell := range path {
		for i := range out {
			if out[i].layer == cell.Layer {
				out[i].points = append(out[i].points, cell.Point)
				break
			}
		}
	}
	return out
}

func laneDetailAttemptKey(attempt laneDetailAttempt) laneHash {
	h := newLaneHasher()
	h.addInt(len(attempt.order))
	for _, id := range attempt.order {
		h.addInt(id)
	}
	if attempt.alternateGuides {
		h.addByte(1)
	} else {
		h.addByte(0)
	}
	if attempt.avoidSelected {
		h.addByte(1)
	} else {
		h.addByte(0)
	}
	h.addFloat64(attempt.avoidWeight)
	if len(attempt.avoids) > 0 {
		var stackIDs [16]int
		ids := stackIDs[:0]
		if len(attempt.avoids) > len(stackIDs) {
			ids = make([]int, 0, len(attempt.avoids))
		}
		for id := range attempt.avoids {
			ids = append(ids, id)
		}
		sort.Ints(ids)
		h.addInt(len(ids))
		for _, id := range ids {
			h.addInt(id)
			list := attempt.avoids[id]
			h.addInt(len(list))
			for _, guide := range list {
				h.addInt(guide.layer)
				h.addInt(len(guide.points))
				for _, point := range guide.points {
					h.addFloat64(point[0])
					h.addFloat64(point[1])
				}
			}
		}
	}
	return h.sum()
}

func orderKey(order []int) string {
	var b strings.Builder
	for i, id := range order {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, "%d", id)
	}
	return b.String()
}

func demandIndex(req RoutingRequest, id string) (int, bool) {
	for i, d := range req.Demands {
		if d.ID == id {
			return i, true
		}
	}
	return 0, false
}

// laneDetailOrderRounds runs one deterministic order/rip-up trajectory and
// returns its best partial result or its first complete success. Failed
// attempts queue bounded successor attempts that reorder the failed demand and
// its blockers, and also try blocker alternative routes that avoid the failed
// lane corridor (with extra chamfer guides).
func laneDetailOrderRounds(ctx context.Context, board pcbmodel.Board, req RoutingRequest, assignment LaneAssignment, order []int, opts LaneDetailOptions) (LaneEmitResult, int, bool) {
	n := len(req.Demands)
	best := LaneEmitResult{Failed: map[int]string{}, FailureDetails: map[int]LaneDetailFailure{}}
	bestCount := -1
	maxTrials := opts.Rounds
	if maxTrials < 1 {
		maxTrials = 1
	}
	initial := laneDetailAttempt{order: order}
	queue := make([]laneDetailAttempt, 1, 4)
	queue[0] = initial
	seen := map[laneHash]bool{laneDetailAttemptKey(initial): true}
	trajectoryOpts := opts
	var ownedRouteCache *laneDetailRouteCache
	defer func() {
		if ownedRouteCache != nil {
			ownedRouteCache.release()
		}
	}()
	if trajectoryOpts.geom == nil {
		trajectoryOpts.geom = acquireLaneDetailGeometryMemo()
		defer trajectoryOpts.geom.release()
	}
	if trajectoryOpts.geom.sharedBases == nil && trajectoryOpts.sharedBases != nil {
		trajectoryOpts.geom.sharedBases = trajectoryOpts.sharedBases
	}
	budget := newLaneDetailBudget(trajectoryOpts.MaxBranchStates, trajectoryOpts.MaxRouteSolves, trajectoryOpts.MaxSolveStates)
	trials := 0
	for trials < maxTrials && len(queue) > 0 {
		if ctx.Err() != nil {
			break
		}
		attempt := queue[0]
		queue = queue[1:]
		trials++
		if trajectoryOpts.routeCache == nil && trials > 1 {
			// A successful first attempt rarely repeats the same route key, so
			// avoid paying copy/cache overhead until a retry actually exists.
			ownedRouteCache = acquireLaneDetailRouteCache()
			trajectoryOpts.routeCache = ownedRouteCache
		}
		selected, failed, failures := laneDetailOrderDetailedWithBudget(ctx, board, req, assignment, attempt.order, trajectoryOpts, attempt.avoids, attempt.alternateGuides, attempt.avoidSelected, budget)
		if len(failed) == 0 {
			return LaneEmitResult{
				Routes: laneSelectedRoutes(selected), Failed: map[int]string{},
				FailureDetails:       map[int]LaneDetailFailure{},
				BranchStates:         budget.used,
				BranchesTruncated:    budget.anyExhausted(),
				RouteSolves:          budget.solves,
				SolveStates:          budget.states,
				SolveBudgetExhausted: budget.solveExhausted,
				StateBudgetExhausted: budget.stateExhausted,
			}, len(selected), true
		}
		if len(selected) > bestCount {
			bestCount = len(selected)
			clear(best.Failed)
			clear(best.FailureDetails)
			if cap(best.Routes) < len(selected) {
				best.Routes = make([]pcbrouting.JointCandidate, 0, len(selected))
			} else {
				best.Routes = best.Routes[:0]
			}
			var idBuf [16]int
			var ids []int
			if len(selected) <= len(idBuf) {
				ids = idBuf[:0]
			} else {
				ids = make([]int, 0, len(selected))
			}
			for id := range selected {
				ids = append(ids, id)
			}
			sort.Ints(ids)
			for _, id := range ids {
				best.Routes = append(best.Routes, selected[id])
			}
			for i := 0; i < n; i++ {
				if _, ok := selected[i]; ok {
					continue
				}
				failure, ok := failures[i]
				if !ok {
					failure = LaneDetailFailure{DemandID: req.Demands[i].ID, Reason: "not-selected"}
				}
				best.Failed[i] = laneFailureSummary(failure)
				best.FailureDetails[i] = failure
			}
		}
		f := failed[0]
		failure := failures[f]
		var blockerIdx []int
		for _, blocker := range failure.Blockers {
			if len(blockerIdx) >= opts.RipUp {
				break
			}
			if idx, ok := demandIndex(req, blocker.DemandID); ok {
				blockerIdx = append(blockerIdx, idx)
			}
		}
		if len(blockerIdx) == 0 {
			continue
		}
		enqueue := func(candidate laneDetailAttempt) {
			key := laneDetailAttemptKey(candidate)
			if seen[key] {
				return
			}
			seen[key] = true
			queue = append(queue, candidate)
		}
		// Alternative route search: route the blocker away from the failed
		// lane corridor, both after and before the failed demand, with extra
		// 45-degree chamfer guide cuts.
		avoid := map[int][]laneDetailAvoid{}
		for _, blocker := range blockerIdx {
			avoid[blocker] = laneAvoidGuides(assignment.Paths[f])
		}
		for _, blocker := range blockerIdx {
			single := avoid
			if len(blockerIdx) != 1 {
				single = map[int][]laneDetailAvoid{blocker: avoid[blocker]}
			}
			singleOrders := laneDetailRipUpOrders(attempt.order, f, []int{blocker}, 1)
			for i := 0; i < len(singleOrders) && i < 2; i++ {
				enqueue(laneDetailAttempt{
					order: singleOrders[i], avoids: single,
					avoidWeight: laneDetailAvoidWeight, avoidSelected: true, alternateGuides: true,
				})
			}
		}
		for _, next := range laneDetailRipUpOrders(attempt.order, f, blockerIdx, opts.RipUp) {
			enqueue(laneDetailAttempt{order: next})
		}
	}
	best.BranchStates = budget.used
	best.RouteSolves = budget.solves
	best.SolveStates = budget.states
	best.SolveBudgetExhausted = budget.solveExhausted
	best.StateBudgetExhausted = budget.stateExhausted
	if budget.anyExhausted() {
		best.BranchesTruncated = true
	}
	if trials > 1 {
		for i, failure := range best.FailureDetails {
			if failure.Reason == "exact-same-layer-conflict" {
				failure.Detail = appendFailureDetail(failure.Detail, fmt.Sprintf("rip-up/alternative attempts=%d", trials))
				best.FailureDetails[i] = failure
				best.Failed[i] = laneFailureSummary(failure)
			}
		}
	}
	return best, bestCount, false
}

func laneDetailRipUpOrders(current []int, failed int, blockers []int, limit int) [][]int {
	if limit <= 0 {
		limit = 1
	}
	if len(blockers) > limit {
		blockers = blockers[:limit]
	}
	orderCount := 2
	if len(blockers) > 1 {
		orderCount += 2 * len(blockers)
	}
	out := make([][]int, 0, orderCount)
	backing := make([]int, orderCount*len(current))
	nextOrder := func() []int {
		start := len(out) * len(current)
		return backing[start : start : start+len(current)]
	}
	build := func(front []int, out []int) []int {
		var seenBuf [128]bool
		seen := seenBuf[:]
		var seenMap map[int]bool
		appendID := func(id int) {
			if id >= 0 && id < len(seen) {
				if seen[id] {
					return
				}
				seen[id] = true
			} else {
				if seenMap == nil {
					seenMap = map[int]bool{}
				}
				if seenMap[id] {
					return
				}
				seenMap[id] = true
			}
			out = append(out, id)
		}
		for _, id := range front {
			appendID(id)
		}
		for _, id := range current {
			appendID(id)
		}
		return out
	}
	var frontBuf [8]int
	front := frontBuf[:0]
	front = append(front, failed)
	front = append(front, blockers...)
	out = append(out, build(front, nextOrder()))
	front = front[:0]
	front = append(front, blockers...)
	front = append(front, failed)
	out = append(out, build(front, nextOrder()))
	if len(blockers) == 1 {
		return out
	}
	for _, blocker := range blockers {
		front = append(front[:0], failed, blocker)
		out = append(out, build(front, nextOrder()))
		front = append(front[:0], blocker, failed)
		out = append(out, build(front, nextOrder()))
	}
	return out
}

// laneDetailSearch evaluates independent order trajectories concurrently while
// choosing results in original order order. The earliest complete order wins,
// and ties for the best partial result keep the earlier order, so the result
// is identical to the previous sequential loop.
func laneDetailSearch(ctx context.Context, board pcbmodel.Board, req RoutingRequest, assignment LaneAssignment, orders [][]int, opts LaneDetailOptions) (LaneEmitResult, bool) {
	if len(orders) == 0 {
		return LaneEmitResult{Failed: map[int]string{}, FailureDetails: map[int]LaneDetailFailure{}}, false
	}
	searchCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	workers := runtime.GOMAXPROCS(0)
	if workers < 1 {
		workers = 1
	}
	if workers > len(orders) {
		workers = len(orders)
	}
	jobs := make(chan int, len(orders))
	for i := range orders {
		jobs <- i
	}
	close(jobs)
	results := make(chan laneOrderOutcome, len(orders))
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for index := range jobs {
				result, count, success := laneDetailOrderRounds(searchCtx, board, req, assignment, orders[index], opts)
				results <- laneOrderOutcome{index: index, result: result, count: count, success: success}
			}
		}()
	}
	best := LaneEmitResult{Failed: map[int]string{}, FailureDetails: map[int]LaneDetailFailure{}}
	bestCount := -1
	next := 0
	received := 0
	pending := map[int]laneOrderOutcome{}
	for received < len(orders) {
		outcome := <-results
		received++
		pending[outcome.index] = outcome
		for {
			ready, ok := pending[next]
			if !ok {
				break
			}
			delete(pending, next)
			if ready.success {
				cancel()
				wg.Wait()
				return ready.result, true
			}
			if ready.count > bestCount {
				bestCount = ready.count
				best = ready.result
			}
			next++
		}
	}
	wg.Wait()
	return best, false
}

func laneDetailOrderDetailed(ctx context.Context, board pcbmodel.Board, req RoutingRequest, assignment LaneAssignment, order []int, opts LaneDetailOptions) (map[int]pcbrouting.JointCandidate, []int, map[int]LaneDetailFailure) {
	return laneDetailOrderDetailedWithAvoid(ctx, board, req, assignment, order, opts, nil, false, false)
}

// laneDetailCandidatePriority is a cheap deterministic best-first ordering
// heuristic for bounded candidate branches. Lower values are explored first:
// route length in excess of the lane guide, via count and proximity to avoided
// guides. It uses no SolveCost states.
func laneDetailCandidatePriority(path []LaneCell, cand pcbrouting.JointCandidate, avoids []laneDetailAvoid, pitch float64) float64 {
	if pitch <= 0 {
		pitch = 20
	}
	routeLength := 0.0
	for _, route := range cand.Routes {
		for i := 1; i < len(route.Points); i++ {
			routeLength += pointDistance(route.Points[i-1], route.Points[i])
		}
	}
	guideLength := 0.0
	for i := 1; i < len(path); i++ {
		guideLength += pointDistance(path[i-1].Point, path[i].Point)
	}
	excess := routeLength - guideLength
	if excess < 0 {
		excess = 0
	}
	cost := excess + float64(len(cand.Vias))*pitch
	if len(avoids) == 0 {
		return cost
	}
	for _, route := range cand.Routes {
		sampled := resampleLaneRoute(route.Points, 2*pitch, 16)
		if len(sampled) == 0 {
			continue
		}
		for _, avoid := range avoids {
			if avoid.layer != route.Layer {
				continue
			}
			step := 1
			if len(avoid.points) > 64 {
				step = (len(avoid.points) + 63) / 64
			}
			for ai := 0; ai < len(avoid.points); ai += step {
				best := math.Inf(1)
				for _, p := range sampled {
					if d := pointDistance(p, avoid.points[ai]); d < best {
						best = d
					}
				}
				if best < 4*pitch {
					cost += 4*pitch - best
				}
			}
		}
	}
	return cost
}

// laneDetailCandidateOrder returns the bounded best-first exploration order
// for candidate branches. Lower priority is explored first; ties keep the
// original candidate index for deterministic replay.
type laneDetailCandidateMeta struct {
	index    int
	layer    int
	hash     laneHash
	priority float64
}

// laneDetailCandidateMetas precomputes the candidate hash and best-first
// priority once per multi-candidate node. Recursion branches reuse both instead
// of rescanning route points.
func laneDetailCandidateMetas(candidates []pcbrouting.JointCandidate, path []LaneCell, avoids []laneDetailAvoid, pitch float64) []laneDetailCandidateMeta {
	metas := make([]laneDetailCandidateMeta, len(candidates))
	for ci, cand := range candidates {
		metas[ci] = laneDetailCandidateMeta{
			index:    ci,
			layer:    laneDetailCandidateLayer(cand),
			hash:     laneCandidateHash(cand),
			priority: laneDetailCandidatePriority(path, cand, avoids, pitch),
		}
	}
	sort.SliceStable(metas, func(a, b int) bool {
		if metas[a].priority != metas[b].priority {
			return metas[a].priority < metas[b].priority
		}
		return metas[a].index < metas[b].index
	})
	return metas
}

func laneDetailCandidateOrder(candidates []pcbrouting.JointCandidate, path []LaneCell, avoids []laneDetailAvoid, pitch float64) []int {
	metas := laneDetailCandidateMetas(candidates, path, avoids, pitch)
	order := make([]int, len(metas))
	for i, meta := range metas {
		order[i] = meta.index
	}
	return order
}

func laneDetailCandidateLayer(cand pcbrouting.JointCandidate) int {
	if len(cand.Routes) > 0 {
		return cand.Routes[0].Layer
	}
	return 0
}

func laneDetailBranchScore(selected map[int]pcbrouting.JointCandidate, failure LaneDetailFailure) int {
	return laneDetailBranchScoreCount(len(selected), failure)
}

func laneDetailBranchScoreCount(routed int, failure LaneDetailFailure) int {
	score := routed * 1000
	if len(failure.Blockers) > 0 {
		score -= len(failure.Blockers) * 10
	}
	switch failure.Reason {
	case "state-budget", "grid-limit":
		score -= 5
	case "via-clearance-conflict", "via-sites-unavailable":
		score -= 3
	case "exact-same-layer-conflict":
		score -= 2
	case "no-path-within-bounds":
		score--
	}
	return score
}

func laneDetailOrderDetailedWithAvoid(ctx context.Context, board pcbmodel.Board, req RoutingRequest, assignment LaneAssignment, order []int, opts LaneDetailOptions, avoids map[int][]laneDetailAvoid, alternateGuides, avoidSelected bool) (map[int]pcbrouting.JointCandidate, []int, map[int]LaneDetailFailure) {
	return laneDetailOrderDetailedWithBudget(ctx, board, req, assignment, order, opts, avoids, alternateGuides, avoidSelected, newLaneDetailBudget(opts.MaxBranchStates, opts.MaxRouteSolves, opts.MaxSolveStates))
}

func laneDetailOrderDetailedWithBudget(ctx context.Context, board pcbmodel.Board, req RoutingRequest, assignment LaneAssignment, order []int, opts LaneDetailOptions, avoids map[int][]laneDetailAvoid, alternateGuides, avoidSelected bool, budget *laneDetailBudget) (map[int]pcbrouting.JointCandidate, []int, map[int]LaneDetailFailure) {
	opts.solveBudget = budget
	if opts.geom == nil {
		opts.geom = acquireLaneDetailGeometryMemo()
		defer opts.geom.release()
	}
	if opts.geom.sharedBases == nil && opts.sharedBases != nil {
		opts.geom.sharedBases = opts.sharedBases
	}
	if len(avoids) > 0 {
		opts.avoidKeyTags = make(map[string]string, len(avoids))
		for i, list := range avoids {
			if i >= 0 && i < len(req.Demands) {
				opts.avoidKeyTags[req.Demands[i].ID] = laneAvoidListKey(list)
			}
		}
	}
	demandTags := make([]string, len(req.Demands))
	for i := range req.Demands {
		if opts.keyState != nil {
			if tag := opts.keyState.demandPaths[req.Demands[i].ID]; tag != "" {
				demandTags[i] = tag
				continue
			}
		}
		if i < len(assignment.Paths) {
			demandTags[i] = laneDemandPathKey(req.Demands[i], assignment.Paths[i])
		}
	}
	maxRecords := opts.MaxBranchRecords
	if maxRecords <= 0 {
		maxRecords = laneDetailMaxBranchRecords
	}
	branchHint := maxRecords
	if branchHint > 8 {
		branchHint = 8
	}
	branchLog := make([]LaneDetailBranchAttempt, 0, branchHint)
	branchTruncated := false
	appendBranch := func(entry LaneDetailBranchAttempt) int {
		if len(branchLog) >= maxRecords {
			branchTruncated = true
			return -1
		}
		index := len(branchLog)
		branchLog = append(branchLog, entry)
		return index
	}
	updateBranch := func(index int, update func(*LaneDetailBranchAttempt)) {
		if index >= 0 {
			update(&branchLog[index])
		}
	}
	type laneVisitedState struct {
		pos  int
		hash laneHash
	}
	visitedStates := map[laneVisitedState]bool{}
	// rec carries an immutable linked choice path instead of cloning the
	// selected map at every candidate branch. Returned *laneDetailChoice is a
	// stable snapshot of the successful or best partial path.
	var choiceChunk *laneDetailChoiceChunk
	choiceUsed := laneDetailChoiceChunkSize
	var rec func(pos int, head *laneDetailChoice, count int, selectedHash laneHash) (bool, *laneDetailChoice, int, int, LaneDetailFailure)
	rec = func(pos int, head *laneDetailChoice, count int, selectedHash laneHash) (bool, *laneDetailChoice, int, int, LaneDetailFailure) {
		if pos >= len(order) {
			return true, head, count, -1, LaneDetailFailure{}
		}
		i := order[pos]
		if err := ctx.Err(); err != nil {
			failure := LaneDetailFailure{DemandID: req.Demands[i].ID, Reason: "context-canceled", Detail: err.Error()}
			return false, head, count, i, failure
		}
		// Duplicate-state pruning: the same selected route set at the same
		// recursion depth cannot produce a different outcome.
		stateKey := laneVisitedState{pos: pos, hash: selectedHash}
		if visitedStates[stateKey] {
			return false, head, count, i, LaneDetailFailure{
				DemandID: req.Demands[i].ID, Reason: "duplicate-state",
				Detail: "selected route state already explored",
			}
		}
		visitedStates[stateKey] = true
		avoid := avoids[i]
		weight := 0.0
		if len(avoid) > 0 || avoidSelected {
			weight = laneDetailAvoidWeight
		}
		maxCandidates := 1
		if len(avoid) > 0 {
			maxCandidates = laneDetailBranchCandidates
		} else if alternateGuides {
			maxCandidates = laneDetailSecondaryCandidates
		}
		routeOpts := opts
		routeOpts.selectedHash = selectedHash
		routeOpts.selectedHashSet = true
		var selectedRoutesBuf [16]pcbrouting.JointCandidate
		selectedRoutes := laneDetailChoiceRoutesInto(selectedRoutesBuf[:0], head)
		if maxCandidates > 1 {
			candidates, metas, failure := laneDetailRouteCandidatesWithAvoidMeta(ctx, board, req, req.Demands[i], assignment.Paths[i], selectedRoutes, routeOpts, avoid, weight, alternateGuides, avoidSelected, maxCandidates)
			if err := ctx.Err(); err != nil && len(candidates) == 0 {
				return false, head, count, i, LaneDetailFailure{DemandID: req.Demands[i].ID, Reason: "context-canceled", Detail: err.Error()}
			}
			if len(candidates) == 0 {
				item := LaneDetailFailure{DemandID: req.Demands[i].ID, Reason: "detail-routing-failed"}
				if failure != nil {
					item = *failure
				}
				item = annotateLaneFailureWithMemo(req, laneDetailChoiceEntries(head), i, assignment.Paths[i], opts.Pitch, item, opts.geom, demandTags[i], selectedHash)
				return false, head, count, i, item
			}
			var bestHead *laneDetailChoice
			bestCount := 0
			haveBest := false
			bestFailIdx := -1
			var bestFail LaneDetailFailure
			bestScore := -1 << 30
			bestBranchLogIndex := -1
			// Bounded best-first: explore the most promising candidate first
			// using cached priority/hash metadata so a tight branch/solve
			// budget is spent on the best candidate first. The candidate list is
			// not mutated, so branch Candidate indices stay stable.
			if len(metas) != len(candidates) {
				metas = laneDetailCandidateMetas(candidates, assignment.Paths[i], avoid, opts.Pitch)
			}
			for _, meta := range metas {
				ci := meta.index
				cand := candidates[ci]
				if !budget.take() {
					item := LaneDetailFailure{
						DemandID: req.Demands[i].ID, Reason: "branch-budget",
						Detail: fmt.Sprintf("branch budget %d exhausted", budget.max),
					}
					index := appendBranch(LaneDetailBranchAttempt{
						DemandID: req.Demands[i].ID, Candidate: ci, Routed: count,
						FailedDemandID: req.Demands[i].ID, FailureReason: "branch-budget",
						Score:  laneDetailBranchScoreCount(count, item),
						Pruned: true, PruneReason: "branch-budget",
					})
					if haveBest {
						if bestBranchLogIndex >= 0 {
							branchLog[bestBranchLogIndex].Selected = true
						}
						return false, bestHead, bestCount, bestFailIdx, bestFail
					}
					updateBranch(index, func(attempt *LaneDetailBranchAttempt) { attempt.Selected = true })
					return false, head, count, i, item
				}
				layer := meta.layer
				branchIndex := appendBranch(LaneDetailBranchAttempt{
					DemandID: req.Demands[i].ID, Candidate: ci, Layer: layer,
				})
				if choiceUsed >= laneDetailChoiceChunkSize {
					choiceChunk = &laneDetailChoiceChunk{next: choiceChunk}
					choiceUsed = 0
				}
				nextHead := &choiceChunk.nodes[choiceUsed]
				choiceUsed++
				*nextHead = laneDetailChoice{demand: i, cand: cand, prev: head}
				nextHash := xorLaneHash(selectedHash, meta.hash)
				ok, resHead, resCount, failIdx, fail := rec(pos+1, nextHead, count+1, nextHash)
				if ok {
					score := laneDetailBranchScoreCount(resCount, LaneDetailFailure{})
					updateBranch(branchIndex, func(attempt *LaneDetailBranchAttempt) {
						attempt.Routed = resCount
						attempt.FailureReason = "complete"
						attempt.Score = score
						attempt.Selected = true
					})
					return true, resHead, resCount, -1, LaneDetailFailure{}
				}
				score := laneDetailBranchScoreCount(resCount, fail)
				updateBranch(branchIndex, func(attempt *LaneDetailBranchAttempt) {
					attempt.Routed = resCount
					if failIdx >= 0 && failIdx < len(req.Demands) {
						attempt.FailedDemandID = req.Demands[failIdx].ID
					}
					attempt.FailureReason = fail.Reason
					attempt.Score = score
					if fail.Reason == "duplicate-state" {
						attempt.Pruned = true
						attempt.PruneReason = "duplicate-state"
					}
				})
				if !haveBest || score > bestScore {
					bestScore = score
					bestHead = resHead
					bestCount = resCount
					haveBest = true
					bestFailIdx = failIdx
					bestFail = fail
					bestBranchLogIndex = branchIndex
				}
			}
			if !haveBest {
				bestHead = head
				bestCount = count
			}
			if bestBranchLogIndex >= 0 {
				branchLog[bestBranchLogIndex].Selected = true
			}
			return false, bestHead, bestCount, bestFailIdx, bestFail
		}
		layer := 0
		if len(assignment.Paths[i]) > 0 {
			layer = assignment.Paths[i][0].Layer
		}
		if !budget.take() {
			item := LaneDetailFailure{
				DemandID: req.Demands[i].ID, Reason: "branch-budget",
				Detail: fmt.Sprintf("branch budget %d exhausted", budget.max),
			}
			index := appendBranch(LaneDetailBranchAttempt{
				DemandID: req.Demands[i].ID, Candidate: 0, Layer: layer, Routed: count,
				FailedDemandID: req.Demands[i].ID, FailureReason: "branch-budget",
				Score:  laneDetailBranchScoreCount(count, item),
				Pruned: true, PruneReason: "branch-budget",
			})
			updateBranch(index, func(attempt *LaneDetailBranchAttempt) { attempt.Selected = true })
			return false, head, count, i, item
		}
		branchIndex := appendBranch(LaneDetailBranchAttempt{
			DemandID: req.Demands[i].ID, Candidate: 0, Layer: layer,
		})
		cand, ok, failure := laneDetailRouteDetailedWithAvoid(ctx, board, req, req.Demands[i], assignment.Paths[i], selectedRoutes, routeOpts, avoid, weight, alternateGuides, avoidSelected)
		if !ok {
			item := LaneDetailFailure{DemandID: req.Demands[i].ID, Reason: "detail-routing-failed"}
			if failure != nil {
				item = *failure
			}
			item = annotateLaneFailureWithMemo(req, laneDetailChoiceEntries(head), i, assignment.Paths[i], opts.Pitch, item, opts.geom, demandTags[i], selectedHash)
			updateBranch(branchIndex, func(attempt *LaneDetailBranchAttempt) {
				attempt.Routed = count
				attempt.FailedDemandID = item.DemandID
				attempt.FailureReason = item.Reason
				attempt.Score = laneDetailBranchScoreCount(count, item)
				attempt.Selected = true
			})
			return false, head, count, i, item
		}
		if choiceUsed >= laneDetailChoiceChunkSize {
			choiceChunk = &laneDetailChoiceChunk{next: choiceChunk}
			choiceUsed = 0
		}
		nextHead := &choiceChunk.nodes[choiceUsed]
		choiceUsed++
		*nextHead = laneDetailChoice{demand: i, cand: cand, prev: head}
		nextHash := xorLaneHash(selectedHash, laneCandidateHash(cand))
		ok, resHead, resCount, failIdx, fail := rec(pos+1, nextHead, count+1, nextHash)
		if ok {
			updateBranch(branchIndex, func(attempt *LaneDetailBranchAttempt) {
				attempt.Routed = resCount
				attempt.FailureReason = "complete"
				attempt.Score = laneDetailBranchScoreCount(resCount, LaneDetailFailure{})
				attempt.Selected = true
			})
			return true, resHead, resCount, -1, LaneDetailFailure{}
		}
		updateBranch(branchIndex, func(attempt *LaneDetailBranchAttempt) {
			attempt.Routed = resCount
			if failIdx >= 0 && failIdx < len(req.Demands) {
				attempt.FailedDemandID = req.Demands[failIdx].ID
			}
			attempt.FailureReason = fail.Reason
			attempt.Score = laneDetailBranchScoreCount(resCount, fail)
			if fail.Reason == "duplicate-state" {
				attempt.Pruned = true
				attempt.PruneReason = "duplicate-state"
			}
		})
		return false, resHead, resCount, failIdx, fail
	}
	ok, resultHead, _, failIdx, failure := rec(0, nil, 0, laneHash{})
	resultSelected := laneDetailChoiceMap(resultHead)
	if ok {
		return resultSelected, nil, map[int]LaneDetailFailure{}
	}
	if failIdx < 0 {
		for _, i := range order {
			if !laneDetailChoiceHas(resultHead, i) {
				failIdx = i
				failure = LaneDetailFailure{DemandID: req.Demands[i].ID, Reason: "not-selected"}
				break
			}
		}
	}
	if failIdx < 0 {
		failIdx = 0
		if len(order) > 0 {
			failIdx = order[0]
		}
		failure = LaneDetailFailure{Reason: "detail-routing-failed"}
	}
	if len(branchLog) > 0 {
		failure.Branches = append([]LaneDetailBranchAttempt(nil), branchLog...)
	}
	if branchTruncated || budget.anyExhausted() {
		failure.BranchesTruncated = true
	}
	if budget.branchExhausted {
		failure.BranchBudgetExhausted = true
		if failure.Reason != "branch-budget" {
			failure.Detail = appendFailureDetail(failure.Detail, fmt.Sprintf("branch budget %d exhausted", budget.max))
		}
	}
	if budget.solveExhausted {
		failure.SolveBudgetExhausted = true
		if failure.Reason != "solve-budget" {
			failure.Detail = appendFailureDetail(failure.Detail, fmt.Sprintf("route solve budget %d exhausted", budget.maxSolves))
		}
	}
	if budget.stateExhausted {
		failure.StateBudgetExhausted = true
		if failure.Reason != "state-budget" {
			failure.Detail = appendFailureDetail(failure.Detail, fmt.Sprintf("route state budget %d exhausted", budget.maxStates))
		}
	}
	return resultSelected, []int{failIdx}, map[int]LaneDetailFailure{failIdx: failure}
}

func laneDetailOrder(ctx context.Context, board pcbmodel.Board, req RoutingRequest, assignment LaneAssignment, order []int, opts LaneDetailOptions) (map[int]pcbrouting.JointCandidate, []int) {
	selected, failed, _ := laneDetailOrderDetailed(ctx, board, req, assignment, order, opts)
	return selected, failed
}

type laneDetailChoice struct {
	demand int
	cand   pcbrouting.JointCandidate
	prev   *laneDetailChoice
}

const laneDetailChoiceChunkSize = 8

type laneDetailChoiceChunk struct {
	nodes [laneDetailChoiceChunkSize]laneDetailChoice
	next  *laneDetailChoiceChunk
}

type laneDetailSelectedEntry struct {
	index int
	cand  pcbrouting.JointCandidate
}

func laneDetailChoiceEntries(head *laneDetailChoice) []laneDetailSelectedEntry {
	count := 0
	for c := head; c != nil; c = c.prev {
		count++
	}
	entries := make([]laneDetailSelectedEntry, 0, count)
	for c := head; c != nil; c = c.prev {
		entries = append(entries, laneDetailSelectedEntry{index: c.demand, cand: c.cand})
	}
	sort.Slice(entries, func(a, b int) bool { return entries[a].index < entries[b].index })
	return entries
}

func laneDetailChoiceRoutesInto(out []pcbrouting.JointCandidate, head *laneDetailChoice) []pcbrouting.JointCandidate {
	count := 0
	for c := head; c != nil; c = c.prev {
		count++
	}
	var stackEntries [16]laneDetailSelectedEntry
	var entries []laneDetailSelectedEntry
	if count <= len(stackEntries) {
		entries = stackEntries[:0]
	} else {
		entries = make([]laneDetailSelectedEntry, 0, count)
	}
	for c := head; c != nil; c = c.prev {
		entries = append(entries, laneDetailSelectedEntry{index: c.demand, cand: c.cand})
	}
	for i := 1; i < len(entries); i++ {
		entry := entries[i]
		j := i - 1
		for j >= 0 && entries[j].index > entry.index {
			entries[j+1] = entries[j]
			j--
		}
		entries[j+1] = entry
	}
	out = out[:0]
	if cap(out) < count {
		out = make([]pcbrouting.JointCandidate, 0, count)
	}
	for _, entry := range entries {
		out = append(out, entry.cand)
	}
	return out
}

func laneDetailChoiceRoutes(head *laneDetailChoice) []pcbrouting.JointCandidate {
	count := 0
	for c := head; c != nil; c = c.prev {
		count++
	}
	return laneDetailChoiceRoutesInto(make([]pcbrouting.JointCandidate, 0, count), head)
}

func laneDetailChoiceMap(head *laneDetailChoice) map[int]pcbrouting.JointCandidate {
	out := map[int]pcbrouting.JointCandidate{}
	for c := head; c != nil; c = c.prev {
		out[c.demand] = c.cand
	}
	return out
}

func laneDetailChoiceHas(head *laneDetailChoice, demand int) bool {
	for c := head; c != nil; c = c.prev {
		if c.demand == demand {
			return true
		}
	}
	return false
}

func laneDetailEntriesFromMap(selected map[int]pcbrouting.JointCandidate) []laneDetailSelectedEntry {
	if len(selected) == 0 {
		return nil
	}
	entries := make([]laneDetailSelectedEntry, 0, len(selected))
	for id, cand := range selected {
		entries = append(entries, laneDetailSelectedEntry{index: id, cand: cand})
	}
	sort.Slice(entries, func(a, b int) bool { return entries[a].index < entries[b].index })
	return entries
}

func laneSelectedRoutes(selected map[int]pcbrouting.JointCandidate) []pcbrouting.JointCandidate {
	ids := make([]int, 0, len(selected))
	for id := range selected {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	out := make([]pcbrouting.JointCandidate, 0, len(ids))
	for _, id := range ids {
		out = append(out, selected[id])
	}
	return out
}

// laneBlockerDetails finds selected routes near a failed demand's lane path.
// Matching layers are required so opposite-side routes do not pollute the
// blocker explanation.
func laneBlockerDetails(req RoutingRequest, selected map[int]pcbrouting.JointCandidate, path []LaneCell, pathLayer int, pitch float64, limit int) []LaneDetailBlocker {
	return laneBlockerDetailsEntries(req, laneDetailEntriesFromMap(selected), path, pathLayer, pitch, limit)
}

func laneBlockerDetailsEntries(req RoutingRequest, entries []laneDetailSelectedEntry, path []LaneCell, pathLayer int, pitch float64, limit int) []LaneDetailBlocker {
	if limit <= 0 || len(path) == 0 {
		return nil
	}
	var layerBuf [4]int
	pathLayers := layerBuf[:0]
	for _, cell := range path {
		seen := false
		for _, layer := range pathLayers {
			if layer == cell.Layer {
				seen = true
				break
			}
		}
		if !seen {
			pathLayers = append(pathLayers, cell.Layer)
		}
	}
	var blockers []LaneDetailBlocker
	for _, entry := range entries {
		id, cand := entry.index, entry.cand
		bestSq := math.Inf(1)
		bestLayer := 0
		bestNet := ""
		for _, route := range cand.Routes {
			hasLayerCell := false
			for _, layer := range pathLayers {
				if layer == route.Layer {
					hasLayerCell = true
					break
				}
			}
			if !hasLayerCell {
				continue
			}
			points := route.Points
			for _, cell := range path {
				if cell.Layer != route.Layer {
					continue
				}
				for i := 1; i < len(points); i++ {
					if d2 := pointSegmentDistanceSquared(cell.Point, points[i-1], points[i]); d2 < bestSq {
						bestSq = d2
						bestLayer = route.Layer
						bestNet = route.Net
					}
				}
			}
		}
		best := math.Sqrt(bestSq)
		if best >= 4*pitch {
			continue
		}
		demandID := fmt.Sprintf("demand-%d", id)
		netName := bestNet
		if id >= 0 && id < len(req.Demands) {
			demandID = req.Demands[id].ID
			if netName == "" {
				netName = req.Demands[id].Net
			}
		}
		blockers = append(blockers, LaneDetailBlocker{
			DemandID: demandID, Net: netName, Layer: bestLayer,
			Distance: best, SameLayer: pathLayer == 0 || bestLayer == pathLayer,
		})
	}
	sort.SliceStable(blockers, func(i, j int) bool {
		if blockers[i].Distance != blockers[j].Distance {
			return blockers[i].Distance < blockers[j].Distance
		}
		return blockers[i].DemandID < blockers[j].DemandID
	})
	if len(blockers) > limit {
		blockers = blockers[:limit]
	}
	return blockers
}

func annotateLaneFailure(req RoutingRequest, selected map[int]pcbrouting.JointCandidate, index int, path []LaneCell, pitch float64, failure LaneDetailFailure) LaneDetailFailure {
	return annotateLaneFailureWithMemo(req, laneDetailEntriesFromMap(selected), index, path, pitch, failure, nil, "", laneHash{})
}

func annotateLaneFailureWithMemo(req RoutingRequest, entries []laneDetailSelectedEntry, index int, path []LaneCell, pitch float64, failure LaneDetailFailure, memo *laneDetailGeometryMemo, pathTag string, selectedHash laneHash) LaneDetailFailure {
	if failure.DemandID == "" && index >= 0 && index < len(req.Demands) {
		failure.DemandID = req.Demands[index].ID
	}
	if failure.Layer == 0 && len(path) > 0 {
		failure.Layer = path[0].Layer
	}
	if len(entries) > 0 && len(path) > 0 {
		if memo != nil {
			failure.Blockers = memo.blockerDetails(req, entries, path, failure.Layer, pitch, pathTag, selectedHash)
		} else {
			failure.Blockers = laneBlockerDetailsEntries(req, entries, path, failure.Layer, pitch, 8)
		}
	}
	if len(failure.Blockers) > 0 {
		sameLayer := false
		for _, blocker := range failure.Blockers {
			if blocker.SameLayer {
				sameLayer = true
				break
			}
		}
		if sameLayer && (failure.Reason == "" || failure.Reason == "no-path-within-bounds" || failure.Reason == "exact-route-failed") {
			if failure.Detail == "" {
				failure.Detail = "blocked by same-layer selected route(s)"
			}
			failure.Reason = "exact-same-layer-conflict"
		}
	}
	if failure.Reason == "" {
		failure.Reason = "detail-routing-failed"
	}
	return failure
}

func laneRipUpBlockers(board pcbmodel.Board, selected map[int]pcbrouting.JointCandidate, d Demand, path []LaneCell, pitch float64, limit int) []int {
	if limit <= 0 || len(path) == 0 {
		return nil
	}
	type ranked struct {
		id   int
		dist float64
	}
	var list []ranked
	for id, cand := range selected {
		bestSq := math.Inf(1)
		for _, route := range cand.Routes {
			for i := 1; i < len(route.Points); i++ {
				for _, cell := range path {
					if d2 := pointSegmentDistanceSquared(cell.Point, route.Points[i-1], route.Points[i]); d2 < bestSq {
						bestSq = d2
					}
				}
			}
		}
		best := math.Sqrt(bestSq)
		if best < 4*pitch {
			list = append(list, ranked{id: id, dist: best})
		}
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].dist == list[j].dist {
			return list[i].id < list[j].id
		}
		return list[i].dist < list[j].dist
	})
	var out []int
	for i, item := range list {
		if i >= limit {
			break
		}
		out = append(out, item.id)
	}
	return out
}

func containsInt(values []int, value int) bool {
	for _, item := range values {
		if item == value {
			return true
		}
	}
	return false
}

func laneRouteFailureReason(reason string) string {
	switch reason {
	case "state-budget":
		return "state-budget"
	case "grid-limit":
		return "grid-limit"
	case "no-path-within-bounds":
		return "no-path-within-bounds"
	default:
		return "exact-route-failed"
	}
}

func laneFailurePriority(reason string) int {
	switch reason {
	case "solve-budget":
		return 5
	case "state-budget":
		return 4
	case "grid-limit":
		return 3
	case "via-clearance-conflict":
		return 2
	case "no-path-within-bounds":
		return 1
	default:
		return 0
	}
}

const laneDetailBranchCandidates = 3

const laneDetailSecondaryCandidates = 2

const laneDetailDiversityWeight = 8.0

const laneDetailDefaultBranchStates = 128

const laneDetailDefaultRouteSolves = 128

const laneDetailDefaultSolveStates = 8_000_000

const laneDetailMaxBranchRecords = 32

func laneDetailRoute(ctx context.Context, board pcbmodel.Board, req RoutingRequest, d Demand, path []LaneCell, selected []pcbrouting.JointCandidate, opts LaneDetailOptions) (pcbrouting.JointCandidate, bool) {
	candidate, ok, _ := laneDetailRouteDetailed(ctx, board, req, d, path, selected, opts)
	return candidate, ok
}

func laneDetailRouteDetailed(ctx context.Context, board pcbmodel.Board, req RoutingRequest, d Demand, path []LaneCell, selected []pcbrouting.JointCandidate, opts LaneDetailOptions) (pcbrouting.JointCandidate, bool, *LaneDetailFailure) {
	return laneDetailRouteDetailedWithAvoid(ctx, board, req, d, path, selected, opts, nil, 0, false, false)
}

func laneDetailRouteDetailedWithAvoid(ctx context.Context, board pcbmodel.Board, req RoutingRequest, d Demand, path []LaneCell, selected []pcbrouting.JointCandidate, opts LaneDetailOptions, avoids []laneDetailAvoid, avoidWeight float64, alternateGuides, avoidSelected bool) (pcbrouting.JointCandidate, bool, *LaneDetailFailure) {
	cand, failure := laneDetailRouteSingleWithAvoid(ctx, board, req, d, path, selected, opts, avoids, avoidWeight, alternateGuides, avoidSelected)
	if failure != nil {
		return pcbrouting.JointCandidate{}, false, failure
	}
	return cand, true, nil
}

func laneDetailRouteSingleWithAvoid(ctx context.Context, board pcbmodel.Board, req RoutingRequest, d Demand, path []LaneCell, selected []pcbrouting.JointCandidate, opts LaneDetailOptions, avoids []laneDetailAvoid, avoidWeight float64, alternateGuides, avoidSelected bool) (pcbrouting.JointCandidate, *LaneDetailFailure) {
	if opts.routeCache != nil {
		candidates, _, failure := laneDetailRouteCandidatesWithAvoidMeta(ctx, board, req, d, path, selected, opts, avoids, avoidWeight, alternateGuides, avoidSelected, 1)
		if len(candidates) == 0 {
			return pcbrouting.JointCandidate{}, failure
		}
		return candidates[0], failure
	}
	var cand pcbrouting.JointCandidate
	_, failure := laneDetailRouteCandidatesWithAvoidUncached(ctx, board, req, d, path, selected, opts, avoids, avoidWeight, alternateGuides, avoidSelected, 1, &cand)
	if failure != nil {
		return pcbrouting.JointCandidate{}, failure
	}
	return cand, nil
}

func laneDetailRouteCandidatesWithAvoid(ctx context.Context, board pcbmodel.Board, req RoutingRequest, d Demand, path []LaneCell, selected []pcbrouting.JointCandidate, opts LaneDetailOptions, avoids []laneDetailAvoid, avoidWeight float64, alternateGuides, avoidSelected bool, maxCandidates int) ([]pcbrouting.JointCandidate, *LaneDetailFailure) {
	candidates, _, failure := laneDetailRouteCandidatesWithAvoidMeta(ctx, board, req, d, path, selected, opts, avoids, avoidWeight, alternateGuides, avoidSelected, maxCandidates)
	return candidates, failure
}

func laneDetailRouteCandidatesWithAvoidMeta(ctx context.Context, board pcbmodel.Board, req RoutingRequest, d Demand, path []LaneCell, selected []pcbrouting.JointCandidate, opts LaneDetailOptions, avoids []laneDetailAvoid, avoidWeight float64, alternateGuides, avoidSelected bool, maxCandidates int) ([]pcbrouting.JointCandidate, []laneDetailCandidateMeta, *LaneDetailFailure) {
	if opts.routeCache == nil {
		candidates, failure := laneDetailRouteCandidatesWithAvoidUncached(ctx, board, req, d, path, selected, opts, avoids, avoidWeight, alternateGuides, avoidSelected, maxCandidates, nil)
		var metas []laneDetailCandidateMeta
		if maxCandidates > 1 && len(candidates) > 0 {
			metas = laneDetailCandidateMetas(candidates, path, avoids, opts.Pitch)
		}
		return candidates, metas, failure
	}
	key := makeLaneDetailRouteCacheKey(board, req, d, path, selected, opts, avoids, avoidWeight, alternateGuides, avoidSelected, maxCandidates)
	if candidates, metas, failure, ok := opts.routeCache.getWithMeta(key); ok {
		if maxCandidates > 1 && len(candidates) > 0 && len(metas) != len(candidates) {
			metas = laneDetailCandidateMetas(candidates, path, avoids, opts.Pitch)
		}
		return candidates, metas, failure
	}
	candidates, failure := laneDetailRouteCandidatesWithAvoidUncached(ctx, board, req, d, path, selected, opts, avoids, avoidWeight, alternateGuides, avoidSelected, maxCandidates, nil)
	var metas []laneDetailCandidateMeta
	if maxCandidates > 1 && len(candidates) > 0 {
		metas = laneDetailCandidateMetas(candidates, path, avoids, opts.Pitch)
	}
	if opts.solveBudget == nil || (!opts.solveBudget.solveExhausted && !opts.solveBudget.stateExhausted) {
		opts.routeCache.putMeta(key, candidates, metas, failure)
	}
	return candidates, metas, failure
}

func laneDetailRouteOptionsKey(opts LaneDetailOptions) string {
	h := newLaneHasher()
	h.addFloat64(opts.Pitch)
	h.addFloat64(opts.GuideWeight)
	h.addFloat64(opts.GuideChamfer)
	h.addFloat64(opts.MaxDetour)
	h.addInt(opts.MaxStates)
	return laneHashHex(h.sum())
}

func laneDetailRouteCacheFields(ks *laneDetailKeyState, d Demand, path []LaneCell, opts LaneDetailOptions, avoids []laneDetailAvoid) (demandKey, avoidKey, optionsKey string) {
	demandKey = ks.demandPaths[d.ID]
	if demandKey == "" {
		demandKey = laneDemandPathKey(d, path)
	}
	if len(avoids) > 0 {
		if opts.avoidKeyTags != nil {
			avoidKey = opts.avoidKeyTags[d.ID]
		}
		if avoidKey == "" || opts.avoidKeyTags == nil {
			avoidKey = laneAvoidListKey(avoids)
		}
	}
	optionsKey = ""
	if opts.Pitch == ks.optionPitch && opts.GuideWeight == ks.optionGuide &&
		opts.GuideChamfer == ks.optionChamfer && opts.MaxDetour == ks.optionDetour &&
		opts.MaxStates == ks.optionMaxState {
		optionsKey = ks.optionsKey
	}
	if optionsKey == "" {
		optionsKey = laneDetailRouteOptionsKey(opts)
	}
	return demandKey, avoidKey, optionsKey
}

func makeLaneDetailRouteCacheKey(board pcbmodel.Board, req RoutingRequest, d Demand, path []LaneCell, selected []pcbrouting.JointCandidate, opts LaneDetailOptions, avoids []laneDetailAvoid, avoidWeight float64, alternateGuides, avoidSelected bool, maxCandidates int) laneHash {
	h := newLaneHasher()
	if opts.keyState != nil && opts.selectedHashSet {
		ks := opts.keyState
		demandKey, avoidKey, optionsKey := laneDetailRouteCacheFields(ks, d, path, opts, avoids)
		h.addString(ks.prefix)
		h.addString(optionsKey)
		h.addString(demandKey)
		h.addHash(opts.selectedHash)
		h.addString(avoidKey)
		h.addFloat64(avoidWeight)
		if alternateGuides {
			h.addByte(1)
		} else {
			h.addByte(0)
		}
		if avoidSelected {
			h.addByte(1)
		} else {
			h.addByte(0)
		}
		h.addInt(maxCandidates)
		return h.sum()
	}
	// Direct helper calls without LaneDetailEmit key state fall back to a
	// complete dynamic key.
	h.addString(board.SemanticHash)
	h.addFloat64(req.Step)
	h.addString(d.ID)
	h.addString(d.Net)
	h.addString(d.From)
	h.addString(d.To)
	h.addFloat64(d.Width)
	h.addInt(len(d.Layers))
	for _, layer := range d.Layers {
		h.addInt(layer)
	}
	h.addInt(d.MaxVias)
	h.addFloat64(opts.Pitch)
	h.addFloat64(opts.GuideWeight)
	h.addFloat64(opts.GuideChamfer)
	h.addFloat64(opts.MaxDetour)
	h.addInt(opts.MaxStates)
	if alternateGuides {
		h.addByte(1)
	} else {
		h.addByte(0)
	}
	if avoidSelected {
		h.addByte(1)
	} else {
		h.addByte(0)
	}
	h.addFloat64(avoidWeight)
	h.addInt(maxCandidates)
	h.addInt(len(path))
	for _, cell := range path {
		h.addInt(cell.Layer)
		h.addFloat64(cell.Point[0])
		h.addFloat64(cell.Point[1])
	}
	h.addInt(len(selected))
	for _, cand := range selected {
		h.addHash(laneCandidateHash(cand))
	}
	h.addInt(len(avoids))
	for _, avoid := range avoids {
		h.addInt(avoid.layer)
		h.addInt(len(avoid.points))
		for _, point := range avoid.points {
			h.addFloat64(point[0])
			h.addFloat64(point[1])
		}
	}
	return h.sum()
}

func laneDetailRouteCacheKey(board pcbmodel.Board, req RoutingRequest, d Demand, path []LaneCell, selected []pcbrouting.JointCandidate, opts LaneDetailOptions, avoids []laneDetailAvoid, avoidWeight float64, alternateGuides, avoidSelected bool, maxCandidates int) string {
	if opts.keyState != nil && opts.selectedHashSet {
		ks := opts.keyState
		demandKey, avoidKey, optionsKey := laneDetailRouteCacheFields(ks, d, path, opts, avoids)
		return ks.prefix + "|o=" + optionsKey + "|d=" + demandKey +
			"|selh=" + laneHashHex(opts.selectedHash) + "|avoid=" + avoidKey +
			"|aw=" + strconv.FormatFloat(avoidWeight, 'g', -1, 64) +
			"|alt=" + strconv.FormatBool(alternateGuides) +
			"|sel=" + strconv.FormatBool(avoidSelected) +
			"|mc=" + strconv.Itoa(maxCandidates)
	}
	return laneHashHex(makeLaneDetailRouteCacheKey(board, req, d, path, selected, opts, avoids, avoidWeight, alternateGuides, avoidSelected, maxCandidates))
}

// lanePointCostSlot is one open-addressing point-cost memo entry. Empty slots
// carry a NaN value sentinel, avoiding a separate occupancy bitmap.
type lanePointCostSlot struct {
	key   pcbmodel.Point
	value float64
}

type lanePointCostTable struct {
	slots []lanePointCostSlot
	used  []int32
	count int
}

const lanePointCostInitialSlots = 32
const lanePointCostTablePoolMax = 64

// lanePointCostTablePool is a bounded GC-stable channel pool; released tables
// keep their backing slots for later route legs instead of reallocating maps.
type lanePointCostTablePool struct {
	ch chan *lanePointCostTable
}

func newLanePointCostTablePool(max int) *lanePointCostTablePool {
	return &lanePointCostTablePool{ch: make(chan *lanePointCostTable, max)}
}

var lanePointCostTables = newLanePointCostTablePool(lanePointCostTablePoolMax)

func newLanePointCostTable() *lanePointCostTable {
	t := &lanePointCostTable{}
	t.alloc(lanePointCostInitialSlots)
	return t
}

func (t *lanePointCostTable) alloc(n int) {
	slots := make([]lanePointCostSlot, n)
	for i := range slots {
		slots[i].value = math.NaN()
	}
	t.slots = slots
	t.used = make([]int32, 0, n)
	t.count = 0
}

func acquireLanePointCostTable() *lanePointCostTable {
	select {
	case t := <-lanePointCostTables.ch:
		return t
	default:
		return newLanePointCostTable()
	}
}

func releaseLanePointCostTable(t *lanePointCostTable) {
	if t == nil || len(t.slots) == 0 {
		return
	}
	for _, idx := range t.used {
		t.slots[idx].value = math.NaN()
	}
	t.used = t.used[:0]
	t.count = 0
	select {
	case lanePointCostTables.ch <- t:
	default:
	}
}

func lanePointCostHash(p pcbmodel.Point) uint64 {
	x, y := p[0], p[1]
	if x == 0 {
		x = 0
	}
	if y == 0 {
		y = 0
	}
	h := math.Float64bits(x)
	h ^= math.Float64bits(y) + 0x9e3779b97f4a7c15 + (h << 6) + (h >> 2)
	h ^= h >> 30
	h *= 0xbf58476d1ce4e5b9
	h ^= h >> 27
	h *= 0x94d049bb133111eb
	h ^= h >> 31
	return h
}

func (t *lanePointCostTable) probe(p pcbmodel.Point) (int, bool) {
	mask := uint64(len(t.slots) - 1)
	idx := lanePointCostHash(p) & mask
	for {
		slot := &t.slots[idx]
		if slot.value != slot.value {
			return int(idx), false
		}
		if slot.key == p {
			return int(idx), true
		}
		idx = (idx + 1) & mask
	}
}

func (t *lanePointCostTable) lookup(p pcbmodel.Point) (float64, bool) {
	idx, found := t.probe(p)
	if !found {
		return 0, false
	}
	return t.slots[idx].value, true
}

func (t *lanePointCostTable) setAt(idx int, p pcbmodel.Point, value float64) {
	slot := &t.slots[idx]
	slot.key = p
	slot.value = value
	t.used = append(t.used, int32(idx))
	t.count++
}

func (t *lanePointCostTable) grow() {
	oldSlots := t.slots
	oldUsed := t.used
	t.alloc(len(oldSlots) * 2)
	for _, idx := range oldUsed {
		slot := oldSlots[idx]
		t.insert(slot.key, slot.value)
	}
}

func (t *lanePointCostTable) insert(p pcbmodel.Point, value float64) {
	if (t.count+1)*3 >= len(t.slots)*2 {
		t.grow()
	}
	idx, found := t.probe(p)
	if found {
		t.slots[idx].value = value
		return
	}
	t.setAt(idx, p, value)
}

// laneDetailPointCostMemo caches base (weight-1) guide/avoid geometry cost per
// grid point for the lifetime of one route leg. Modes with different weights
// reuse the same base values.
type laneDetailPointCostMemo struct {
	fn    func(p pcbmodel.Point) float64
	table *lanePointCostTable
	calls int
	hits  int
}

func newLaneDetailPointCostMemo(fn func(p pcbmodel.Point) float64) *laneDetailPointCostMemo {
	return &laneDetailPointCostMemo{fn: fn}
}

func (m *laneDetailPointCostMemo) cost(p pcbmodel.Point) float64 {
	m.calls++
	t := m.table
	if t == nil {
		value := m.fn(p)
		t = acquireLanePointCostTable()
		idx := int(lanePointCostHash(p) & uint64(len(t.slots)-1))
		t.setAt(idx, p, value)
		m.table = t
		return value
	}
	mask := uint64(len(t.slots) - 1)
	probeIdx := lanePointCostHash(p) & mask
	for {
		slot := &t.slots[probeIdx]
		if slot.value != slot.value {
			break
		}
		if slot.key == p {
			m.hits++
			return slot.value
		}
		probeIdx = (probeIdx + 1) & mask
	}
	idx := int(probeIdx)
	value := m.fn(p)
	if (t.count+1)*3 < len(t.slots)*2 {
		t.setAt(idx, p, value)
		return value
	}
	t.grow()
	t.insert(p, value)
	return value
}

func (m *laneDetailPointCostMemo) release() {
	if m == nil {
		return
	}
	if m.table != nil {
		releaseLanePointCostTable(m.table)
		m.table = nil
	}
	m.fn = nil
	m.calls = 0
	m.hits = 0
}

type laneGuidePointBlock struct {
	minX, minY float64
	maxX, maxY float64
	start, end int32
}

type laneGuidePointIndex struct {
	points []pcbmodel.Point
	blocks []laneGuidePointBlock
}

var laneGuidePointIndexPool = make(chan *laneGuidePointIndex, 64)

func releaseLaneGuidePointIndex(idx *laneGuidePointIndex) {
	if idx == nil {
		return
	}
	idx.points = nil
	idx.blocks = idx.blocks[:0]
	select {
	case laneGuidePointIndexPool <- idx:
	default:
	}
}

const laneGuideIndexMinPoints = 9
const laneGuideBlockSize = 8

func newLaneGuidePointIndex(points []pcbmodel.Point, cellSize float64) *laneGuidePointIndex {
	if len(points) < laneGuideIndexMinPoints || cellSize <= 0 {
		return nil
	}
	var idx *laneGuidePointIndex
	select {
	case idx = <-laneGuidePointIndexPool:
	default:
		idx = &laneGuidePointIndex{}
	}
	blockCount := (len(points) + laneGuideBlockSize - 1) / laneGuideBlockSize
	if cap(idx.blocks) < blockCount {
		idx.blocks = make([]laneGuidePointBlock, blockCount)
	} else {
		idx.blocks = idx.blocks[:blockCount]
	}
	for bi := range idx.blocks {
		start := bi * laneGuideBlockSize
		end := start + laneGuideBlockSize
		if end > len(points) {
			end = len(points)
		}
		minX, minY := points[start][0], points[start][1]
		maxX, maxY := minX, minY
		for i := start + 1; i < end; i++ {
			pt := points[i]
			if pt[0] < minX {
				minX = pt[0]
			}
			if pt[0] > maxX {
				maxX = pt[0]
			}
			if pt[1] < minY {
				minY = pt[1]
			}
			if pt[1] > maxY {
				maxY = pt[1]
			}
		}
		idx.blocks[bi] = laneGuidePointBlock{
			minX: minX, minY: minY, maxX: maxX, maxY: maxY,
			start: int32(start), end: int32(end),
		}
	}
	idx.points = points
	return idx
}

func pointRectDistSq(px, py, minX, minY, maxX, maxY float64) float64 {
	dx, dy := 0.0, 0.0
	if px < minX {
		dx = minX - px
	} else if px > maxX {
		dx = px - maxX
	}
	if py < minY {
		dy = minY - py
	} else if py > maxY {
		dy = py - maxY
	}
	return dx*dx + dy*dy
}

func (ix *laneGuidePointIndex) scanBlockBest(block *laneGuidePointBlock, px, py, bestSq float64) float64 {
	points := ix.points
	start, end := int(block.start), int(block.end)
	for i := start; i < end; i++ {
		pt := points[i]
		dx, dy := px-pt[0], py-pt[1]
		if d := dx*dx + dy*dy; d < bestSq {
			if d == 0 {
				return 0
			}
			bestSq = d
		}
	}
	return bestSq
}

func (ix *laneGuidePointIndex) nearestSq(p pcbmodel.Point) float64 {
	blocks := ix.blocks
	if len(blocks) == 0 {
		return math.Inf(1)
	}
	px, py := p[0], p[1]
	bestBlock := 0
	bestBox := pointRectDistSq(px, py, blocks[0].minX, blocks[0].minY, blocks[0].maxX, blocks[0].maxY)
	for i := 1; i < len(blocks); i++ {
		b := &blocks[i]
		if d := pointRectDistSq(px, py, b.minX, b.minY, b.maxX, b.maxY); d < bestBox {
			bestBox = d
			bestBlock = i
		}
	}
	bestSq := ix.scanBlockBest(&blocks[bestBlock], px, py, math.Inf(1))
	if bestSq == 0 {
		return 0
	}
	for i := range blocks {
		if i == bestBlock {
			continue
		}
		b := &blocks[i]
		if pointRectDistSq(px, py, b.minX, b.minY, b.maxX, b.maxY) < bestSq {
			bestSq = ix.scanBlockBest(b, px, py, bestSq)
			if bestSq == 0 {
				return 0
			}
		}
	}
	return bestSq
}

type laneDetailGuideCostCache struct {
	pitch   float64
	guides  [][]pcbmodel.Point
	memos   []laneDetailPointCostMemo
	indices []*laneGuidePointIndex
}

var laneDetailGuideCostCachePool = make(chan *laneDetailGuideCostCache, 64)
var laneDetailAvoidCostCachePool = make(chan *laneDetailAvoidCostCache, 128)

func newLaneDetailGuideCostCache(guides [][]pcbmodel.Point, pitch float64) *laneDetailGuideCostCache {
	var c *laneDetailGuideCostCache
	select {
	case c = <-laneDetailGuideCostCachePool:
	default:
		c = &laneDetailGuideCostCache{}
	}
	c.pitch = pitch
	c.guides = guides
	if cap(c.memos) < len(guides) {
		c.memos = make([]laneDetailPointCostMemo, len(guides))
	} else {
		c.memos = c.memos[:len(guides)]
		clear(c.memos)
	}
	if cap(c.indices) < len(guides) {
		c.indices = make([]*laneGuidePointIndex, len(guides))
	} else {
		c.indices = c.indices[:len(guides)]
		clear(c.indices)
	}
	return c
}

func (c *laneDetailGuideCostCache) release() {
	if c == nil {
		return
	}
	for i := range c.memos {
		c.memos[i].release()
	}
	clear(c.memos)
	c.memos = c.memos[:0]
	for i, idx := range c.indices {
		releaseLaneGuidePointIndex(idx)
		c.indices[i] = nil
	}
	c.indices = c.indices[:0]
	c.guides = nil
	c.pitch = 0
	select {
	case laneDetailGuideCostCachePool <- c:
	default:
	}
}

func laneZeroPointCost(pcbmodel.Point) float64 { return 0 }

func laneGuidePointCost(p pcbmodel.Point, guide []pcbmodel.Point, index *laneGuidePointIndex, half float64) float64 {
	var bestSq float64
	if index != nil {
		bestSq = index.nearestSq(p)
	} else {
		bestSq = math.Inf(1)
		for _, g := range guide {
			dx, dy := p[0]-g[0], p[1]-g[1]
			if d := dx*dx + dy*dy; d < bestSq {
				bestSq = d
			}
		}
	}
	if bestSq < half*half {
		return 0
	}
	best := math.Sqrt(bestSq)
	if best <= half {
		return 0
	}
	return best - half
}

func (c *laneDetailGuideCostCache) costDirect(index int, weight float64) func(p pcbmodel.Point) float64 {
	if index < 0 || index >= len(c.guides) {
		return nil
	}
	guide := c.guides[index]
	if len(guide) == 0 {
		return nil
	}
	if weight == 0 {
		return laneZeroPointCost
	}
	pitch := c.pitch
	half := pitch / 2
	var guideIndex *laneGuidePointIndex
	indexBuilt := false
	return func(p pcbmodel.Point) float64 {
		if !indexBuilt {
			indexBuilt = true
			guideIndex = c.indices[index]
			if guideIndex == nil && len(guide) >= laneGuideIndexMinPoints {
				guideIndex = newLaneGuidePointIndex(guide, pitch)
				c.indices[index] = guideIndex
			}
		}
		return laneGuidePointCost(p, guide, guideIndex, half) * weight
	}
}

func (c *laneDetailGuideCostCache) cost(index int, weight float64) func(p pcbmodel.Point) float64 {
	if index < 0 || index >= len(c.guides) {
		return nil
	}
	guide := c.guides[index]
	if len(guide) == 0 {
		return nil
	}
	if weight == 0 {
		return laneZeroPointCost
	}
	memo := &c.memos[index]
	if memo.fn == nil {
		pitch := c.pitch
		half := pitch / 2
		var guideIndex *laneGuidePointIndex
		indexBuilt := false
		memo.fn = func(p pcbmodel.Point) float64 {
			if !indexBuilt {
				indexBuilt = true
				guideIndex = c.indices[index]
				if guideIndex == nil && len(guide) >= laneGuideIndexMinPoints {
					guideIndex = newLaneGuidePointIndex(guide, pitch)
					c.indices[index] = guideIndex
				}
			}
			return laneGuidePointCost(p, guide, guideIndex, half)
		}
		memo.table = nil
		memo.calls = 0
		memo.hits = 0
	}
	return func(p pcbmodel.Point) float64 { return memo.cost(p) * weight }
}

type laneDetailAvoidCostCache struct {
	pitch  float64
	groups [][]pcbmodel.Point
	memos  []laneDetailPointCostMemo
	active []int
}

func newLaneDetailAvoidCostCache(groups [][]pcbmodel.Point, pitch float64) *laneDetailAvoidCostCache {
	var c *laneDetailAvoidCostCache
	select {
	case c = <-laneDetailAvoidCostCachePool:
	default:
		c = &laneDetailAvoidCostCache{}
	}
	c.pitch = pitch
	c.sync(groups)
	return c
}

func (c *laneDetailAvoidCostCache) sync(groups [][]pcbmodel.Point) {
	if len(groups) == len(c.groups) && len(c.memos) == len(groups) {
		return
	}
	if len(groups) < len(c.memos) {
		for i := len(groups); i < len(c.memos); i++ {
			c.memos[i].release()
		}
		c.memos = c.memos[:len(groups)]
	}
	for len(c.memos) < len(groups) {
		i := len(c.memos)
		guide := append([]pcbmodel.Point(nil), groups[i]...)
		pitch := c.pitch
		memo := laneDetailPointCostMemo{}
		memo.fn = func(p pcbmodel.Point) float64 {
			bestSq := math.Inf(1)
			if len(guide) == 1 {
				dx, dy := p[0]-guide[0][0], p[1]-guide[0][1]
				bestSq = dx*dx + dy*dy
			} else {
				for j := 1; j < len(guide); j++ {
					if d := pointSegmentDistanceSquared(p, guide[j-1], guide[j]); d < bestSq {
						bestSq = d
					}
				}
			}
			best := math.Sqrt(bestSq)
			if best >= pitch {
				return 0
			}
			return pitch - best
		}
		c.memos = append(c.memos, memo)
	}
	c.groups = groups
	c.active = c.active[:0]
	for i := range groups {
		if len(groups[i]) > 0 {
			c.active = append(c.active, i)
		}
	}
}

func (c *laneDetailAvoidCostCache) cost(weight float64) func(p pcbmodel.Point) float64 {
	if len(c.active) == 0 || weight <= 0 {
		return nil
	}
	return func(p pcbmodel.Point) float64 {
		total := 0.0
		for _, i := range c.active {
			total += c.memos[i].cost(p) * weight
		}
		return total
	}
}

func (c *laneDetailAvoidCostCache) release() {
	if c == nil {
		return
	}
	for i := range c.memos {
		c.memos[i].release()
	}
	clear(c.memos)
	c.memos = c.memos[:0]
	c.groups = nil
	c.active = c.active[:0]
	c.pitch = 0
	select {
	case laneDetailAvoidCostCachePool <- c:
	default:
	}
}

type laneDetailRouteMode struct {
	guideIndex  int
	guideWeight float64
	avoidWeight float64
}

type laneDetailRouteModeKey struct {
	guideIndex      int
	guideWeight     float64
	avoidWeight     float64
	diversifyPoints int
}

func laneDetailRouteModeKeyFor(guides [][]pcbmodel.Point, groups [][]pcbmodel.Point, diversifyPoints int, mode laneDetailRouteMode) laneDetailRouteModeKey {
	key := laneDetailRouteModeKey{diversifyPoints: diversifyPoints}
	guide := guides[mode.guideIndex]
	if len(guide) > 0 && mode.guideWeight != 0 {
		key.guideIndex = mode.guideIndex
		key.guideWeight = mode.guideWeight
	}
	if len(groups) > 0 && mode.avoidWeight > 0 {
		key.avoidWeight = mode.avoidWeight
	}
	return key
}

// laneDetailRouteReasonStopsLeg reports result reasons where trying another
// mode on the same leg cannot help (unreachable, exhausted state/grid budget).
func laneDetailRouteReasonStopsLeg(reason string, budget *laneDetailBudget) bool {
	switch reason {
	case "no-path-within-bounds", "state-budget", "grid-limit":
		return true
	}
	return budget != nil && budget.anyExhausted()
}

func laneDetailRouteErrorStopsLeg(ctx context.Context, err error, budget *laneDetailBudget) bool {
	if ctx.Err() != nil || err == context.Canceled || err == context.DeadlineExceeded {
		return true
	}
	return budget != nil && budget.anyExhausted()
}

func laneDetailRouteCandidatesWithAvoidUncached(ctx context.Context, board pcbmodel.Board, req RoutingRequest, d Demand, path []LaneCell, selected []pcbrouting.JointCandidate, opts LaneDetailOptions, avoids []laneDetailAvoid, avoidWeight float64, alternateGuides, avoidSelected bool, maxCandidates int, singleOut *pcbrouting.JointCandidate) ([]pcbrouting.JointCandidate, *LaneDetailFailure) {
	if maxCandidates < 1 {
		maxCandidates = 1
	}
	memo := opts.geom
	if memo == nil {
		memo = acquireLaneDetailGeometryMemo()
		defer memo.release()
	}
	demandTag := ""
	if opts.keyState != nil {
		demandTag = opts.keyState.demandPaths[d.ID]
	}
	if demandTag == "" {
		demandTag = laneDemandPathKey(d, path)
	}
	selectedHash := opts.selectedHash
	if !opts.selectedHashSet {
		selectedHash = hashSelectedCandidates(selected)
	}
	fail := func(reason string, layer int, detail string) *LaneDetailFailure {
		return &LaneDetailFailure{DemandID: d.ID, Reason: reason, Layer: layer, Detail: detail}
	}
	if len(path) == 0 {
		return nil, fail("empty-lane-path", 0, "no lane path assigned")
	}
	from, _, ok := board.Pad(d.From)
	if !ok {
		return nil, fail("unknown-pad", path[0].Layer, "missing pad "+d.From)
	}
	to, _, ok := board.Pad(d.To)
	if !ok {
		return nil, fail("unknown-pad", path[0].Layer, "missing pad "+d.To)
	}
	var changesBuf [2]int
	changes := changesBuf[:0]
	for k := 1; k < len(path); k++ {
		if path[k].Layer != path[k-1].Layer {
			changes = append(changes, k)
		}
	}
	if len(changes) > 2 {
		return nil, fail("too-many-layer-changes", path[0].Layer, fmt.Sprintf("path changes layer %d times; limit is 2", len(changes)))
	}
	var viaOptionsBuf [2][]pcbmodel.Point
	viaOptions := viaOptionsBuf[:len(changes)]
	for ci, k := range changes {
		toward := to.Center
		if k+1 < len(path) {
			toward = path[k+1].Point
		}
		legal := memo.viaLegalSites(board, d, req, selected, demandTag, ci, path[k].Point, toward, opts.Pitch, selectedHash)
		if len(legal) == 0 {
			return nil, fail("via-sites-unavailable", path[k].Layer, fmt.Sprintf("no legal via site at lane transition %d", k))
		}
		viaOptions[ci] = legal
	}
	var layersBuf [3]int
	layers := layersBuf[:1]
	layers[0] = path[0].Layer
	type guideRange struct {
		layer  int
		lo, hi int
	}
	var rangesBuf [3]guideRange
	ranges := rangesBuf[:0]
	prev := 0
	for _, k := range changes {
		ranges = append(ranges, guideRange{layer: path[prev].Layer, lo: prev, hi: k})
		layers = append(layers, path[k].Layer)
		prev = k
	}
	ranges = append(ranges, guideRange{layer: path[prev].Layer, lo: prev, hi: len(path)})
	guideOptions := make([][][]pcbmodel.Point, len(ranges))
	for li, currentRange := range ranges {
		guideOptions[li] = memo.guideVariants(demandTag, path, currentRange.layer, currentRange.lo, currentRange.hi, opts.GuideChamfer, alternateGuides)
	}
	type avoidGroupSet struct {
		layer  int
		groups [][]pcbmodel.Point
	}
	var avoidSetsBuf [8]avoidGroupSet
	avoidSets := avoidSetsBuf[:0]
	for _, guide := range avoids {
		if len(guide.points) == 0 {
			continue
		}
		idx := -1
		for i := range avoidSets {
			if avoidSets[i].layer == guide.layer {
				idx = i
				break
			}
		}
		if idx < 0 {
			idx = len(avoidSets)
			avoidSets = append(avoidSets, avoidGroupSet{layer: guide.layer})
		}
		avoidSets[idx].groups = append(avoidSets[idx].groups, guide.points)
	}
	if avoidSelected {
		for layer, groups := range memo.selectedAvoidGroups(selected, selectedHash, opts.Pitch) {
			idx := -1
			for i := range avoidSets {
				if avoidSets[i].layer == layer {
					idx = i
					break
				}
			}
			if idx < 0 {
				idx = len(avoidSets)
				avoidSets = append(avoidSets, avoidGroupSet{layer: layer})
			}
			avoidSets[idx].groups = append(avoidSets[idx].groups, groups...)
		}
	}
	combos := [][]pcbmodel.Point{{}}
	for _, options := range viaOptions {
		var next [][]pcbmodel.Point
		for _, combo := range combos {
			for _, option := range options {
				c := append([]pcbmodel.Point(nil), combo...)
				c = append(c, option)
				next = append(next, c)
				if len(next) >= 8 {
					break
				}
			}
			if len(next) >= 8 {
				break
			}
		}
		combos = next
	}
	var bestFailure *LaneDetailFailure
	recordFailure := func(candidate *LaneDetailFailure) {
		if candidate == nil {
			return
		}
		if bestFailure == nil || laneFailurePriority(candidate.Reason) > laneFailurePriority(bestFailure.Reason) {
			bestFailure = candidate
		}
	}
	var allCandidates []pcbrouting.JointCandidate
	var seenHashBuf [16]laneHash
	var seenIdxBuf [16]int
	seenHashes := seenHashBuf[:0]
	seenIndices := seenIdxBuf[:0]
	var seenCandidateMap map[laneHash]int
	if maxCandidates > len(seenHashBuf) {
		seenCandidateMap = make(map[laneHash]int, maxCandidates)
	}
	var collisionCandidates []int
	for _, combo := range combos {
		var startsBuf [3]pcbmodel.Point
		var endsBuf [3]pcbmodel.Point
		starts := startsBuf[:0]
		ends := endsBuf[:0]
		starts = append(starts, from.Center)
		for ci := range changes {
			ends = append(ends, combo[ci])
			starts = append(starts, combo[ci])
		}
		ends = append(ends, to.Center)
		var legOptionsBuf [3][][]pcbmodel.Point
		legOptions := legOptionsBuf[:len(layers)]
		comboOK := true
		for li := range layers {
			guides := guideOptions[li]
			clear := memo.segmentClear(board, d, layers[li], selected, demandTag, selectedHash)
			var groups [][]pcbmodel.Point
			for ai := range avoidSets {
				if avoidSets[ai].layer == layers[li] {
					groups = avoidSets[ai].groups
					break
				}
			}
			guideCostCache := newLaneDetailGuideCostCache(guides, opts.Pitch)
			var avoidCostCache *laneDetailAvoidCostCache
			if len(groups) > 0 {
				avoidCostCache = newLaneDetailAvoidCostCache(groups, opts.Pitch)
			}
			var diversifyCostCache *laneDetailAvoidCostCache
			var legPaths [][]pcbmodel.Point
			var diversify [][]pcbmodel.Point
			stopLeg := false
			var modes []laneDetailRouteMode
			if maxCandidates <= 1 {
				for vi := range guides {
					modes = append(modes, laneDetailRouteMode{vi, opts.GuideWeight, avoidWeight})
				}
			} else {
				primaryChamfer := opts.GuideWeight
				modes = append(modes,
					laneDetailRouteMode{0, primaryChamfer, avoidWeight},
					laneDetailRouteMode{0, 0, avoidWeight},
				)
				if avoidWeight > 0 {
					modes = append(modes,
						laneDetailRouteMode{0, primaryChamfer, avoidWeight * 0.25},
						laneDetailRouteMode{0, 0, avoidWeight * 0.25},
						laneDetailRouteMode{0, primaryChamfer, avoidWeight * 2},
						laneDetailRouteMode{0, 0, avoidWeight * 2},
					)
				}
				for vi := 1; vi < len(guides); vi++ {
					modes = append(modes, laneDetailRouteMode{vi, opts.GuideWeight, avoidWeight})
				}
				modes = append(modes, laneDetailRouteMode{0, opts.GuideWeight, 0})
			}
			maxSolves := 0
			if maxCandidates > 1 {
				maxSolves = maxCandidates + 3
			}
			var seenModeBuf [16]laneDetailRouteModeKey
			seenModes := seenModeBuf[:0]
			solveAttempts := 0
			for _, mode := range modes {
				if stopLeg {
					break
				}
				// Deduplicate modes whose effective extra cost is identical on
				// this leg (e.g. zero guide weight collapses guide index, empty
				// avoid groups collapse avoid weight, and repeated primary mode
				// with avoidWeight=0). Skipped duplicates consume no solve budget.
				key := laneDetailRouteModeKeyFor(guides, groups, len(diversify), mode)
				duplicateMode := false
				for _, seenKey := range seenModes {
					if seenKey == key {
						duplicateMode = true
						break
					}
				}
				if duplicateMode {
					memo.modeDedup++
					continue
				}
				seenModes = append(seenModes, key)
				if maxSolves > 0 && solveAttempts >= maxSolves {
					break
				}
				solveAttempts++
				if opts.solveBudget != nil {
					if !opts.solveBudget.takeSolve() {
						recordFailure(opts.solveBudget.failure(d.ID, layers[li]))
						memo.earlyStops++
						stopLeg = true
						break
					}
					if opts.solveBudget.stateLimit(opts.MaxStates) <= 0 {
						recordFailure(opts.solveBudget.failure(d.ID, layers[li]))
						memo.earlyStops++
						stopLeg = true
						break
					}
				}
				var avoidCost func(p pcbmodel.Point) float64
				if avoidCostCache != nil {
					avoidCost = avoidCostCache.cost(mode.avoidWeight)
				}
				if len(diversify) > 0 {
					if diversifyCostCache == nil {
						diversifyCostCache = newLaneDetailAvoidCostCache(diversify, opts.Pitch)
					} else {
						diversifyCostCache.sync(diversify)
					}
					avoidCost = combineLaneCosts(avoidCost, diversifyCostCache.cost(laneDetailDiversityWeight))
				}
				var guideCost func(p pcbmodel.Point) float64
				if maxCandidates > 1 && mode.guideIndex == 0 {
					guideCost = guideCostCache.cost(mode.guideIndex, mode.guideWeight)
				} else {
					guideCost = guideCostCache.costDirect(mode.guideIndex, mode.guideWeight)
				}
				extra := combineLaneCosts(guideCost, avoidCost)
				maxStates := opts.MaxStates
				if opts.solveBudget != nil {
					maxStates = opts.solveBudget.stateLimit(maxStates)
				}
				result, err := pcbrouting.SolveCost(ctx, pcbrouting.Request{From: starts[li], To: ends[li], Step: req.Step, MaxDetour: opts.MaxDetour, MaxStates: maxStates}, clear, extra)
				if opts.solveBudget != nil {
					opts.solveBudget.chargeStates(result.States)
				}
				if err == nil && len(result.Points) >= 2 {
					if len(layers) == 1 {
						if singleOut != nil {
							*singleOut = pcbrouting.JointCandidate{
								DemandID: d.ID,
								Routes: []pcbrouting.LayerRoute{{
									ID: d.ID, Net: d.Net, Layer: layers[0], Width: d.Width, Points: result.Points,
								}},
							}
							guideCostCache.release()
							if avoidCostCache != nil {
								avoidCostCache.release()
							}
							if diversifyCostCache != nil {
								diversifyCostCache.release()
							}
							return nil, nil
						}
						duplicate := false
						for i := range allCandidates {
							if samePointSlice(allCandidates[i].Routes[0].Points, result.Points) {
								duplicate = true
								break
							}
						}
						if !duplicate {
							if allCandidates == nil {
								allCandidates = make([]pcbrouting.JointCandidate, 0, 1)
							}
							allCandidates = append(allCandidates, pcbrouting.JointCandidate{
								DemandID: d.ID,
								Routes: []pcbrouting.LayerRoute{{
									ID: d.ID, Net: d.Net, Layer: layers[0], Width: d.Width, Points: result.Points,
								}},
							})
							if maxCandidates > 1 {
								if sampled := resampleLaneRoute(result.Points, opts.Pitch, 32); len(sampled) > 0 {
									diversify = append(diversify, sampled)
								}
							}
						}
						if maxCandidates <= 1 || len(allCandidates) >= maxCandidates {
							stopLeg = true
							break
						}
						continue
					}
					duplicate := false
					for _, existing := range legPaths {
						if samePointSlice(existing, result.Points) {
							duplicate = true
							break
						}
					}
					if !duplicate {
						legPaths = append(legPaths, result.Points)
						if maxCandidates > 1 {
							if sampled := resampleLaneRoute(result.Points, opts.Pitch, 32); len(sampled) > 0 {
								diversify = append(diversify, sampled)
							}
						}
					}
					if maxCandidates <= 1 || len(legPaths) >= maxCandidates {
						stopLeg = true
						break
					}
					continue
				}
				if err != nil {
					recordFailure(fail("exact-route-failed", layers[li], fmt.Sprintf("leg %d guide %d gw=%.3g aw=%.3g: %v", li+1, mode.guideIndex, mode.guideWeight, mode.avoidWeight, err)))
					if laneDetailRouteErrorStopsLeg(ctx, err, opts.solveBudget) {
						memo.earlyStops++
						stopLeg = true
						break
					}
					continue
				}
				detail := fmt.Sprintf("leg %d guide %d gw=%.3g aw=%.3g: status=%s reason=%s states=%d", li+1, mode.guideIndex, mode.guideWeight, mode.avoidWeight, result.Status, result.Reason, result.States)
				recordFailure(fail(laneRouteFailureReason(result.Reason), layers[li], detail))
				if laneDetailRouteReasonStopsLeg(result.Reason, opts.solveBudget) {
					memo.earlyStops++
					stopLeg = true
					break
				}
			}
			guideCostCache.release()
			if avoidCostCache != nil {
				avoidCostCache.release()
			}
			if diversifyCostCache != nil {
				diversifyCostCache.release()
			}
			if len(layers) == 1 {
				if len(allCandidates) == 0 {
					comboOK = false
					break
				}
				continue
			}
			if len(legPaths) == 0 {
				comboOK = false
				break
			}
			legOptions[li] = legPaths
		}
		if !comboOK {
			continue
		}
		limit := maxCandidates * 2
		pathCombos := [][][]pcbmodel.Point{{}}
		for li := range layers {
			var next [][][]pcbmodel.Point
			for _, existing := range pathCombos {
				for _, legPath := range legOptions[li] {
					comboPaths := append([][]pcbmodel.Point(nil), existing...)
					comboPaths = append(comboPaths, legPath)
					next = append(next, comboPaths)
					if len(next) >= limit {
						break
					}
				}
				if len(next) >= limit {
					break
				}
			}
			pathCombos = next
		}
		for _, routePaths := range pathCombos {
			candidate := pcbrouting.JointCandidate{DemandID: d.ID}
			if len(routePaths) > 0 {
				candidate.Routes = make([]pcbrouting.LayerRoute, len(routePaths))
			}
			if len(routePaths) > 1 {
				candidate.Vias = make([]pcbrouting.RouteVia, 0, len(routePaths)-1)
			}
			for li, points := range routePaths {
				candidate.Routes[li] = pcbrouting.LayerRoute{ID: d.ID, Net: d.Net, Layer: layers[li], Width: d.Width, Points: points}
				if li > 0 {
					candidate.Vias = append(candidate.Vias, pcbrouting.RouteVia{ID: fmt.Sprintf("%s/via-%d", d.ID, li), Net: d.Net, At: starts[li], Diameter: board.Rules.ViaDiameter, Drill: board.Rules.ViaDrill, From: layers[li-1], To: layers[li]})
				}
			}
			valid := true
			for _, via := range candidate.Vias {
				if !laneViaTrackClear(board, d, via.At, selected) {
					recordFailure(fail("via-clearance-conflict", via.From, fmt.Sprintf("via at %v violates selected route clearance", via.At)))
					valid = false
					break
				}
			}
			if !valid {
				continue
			}
			if singleOut != nil {
				*singleOut = candidate
				return nil, nil
			}
			hash := laneCandidateHash(candidate)
			firstIdx, found := -1, false
			if seenCandidateMap != nil {
				firstIdx, found = seenCandidateMap[hash]
			} else {
				for si := range seenHashes {
					if seenHashes[si] == hash {
						firstIdx, found = seenIndices[si], true
						break
					}
				}
			}
			if found {
				if sameLaneCandidate(allCandidates[firstIdx], candidate) {
					continue
				}
				duplicate := false
				for _, idx := range collisionCandidates {
					if sameLaneCandidate(allCandidates[idx], candidate) {
						duplicate = true
						break
					}
				}
				if duplicate {
					continue
				}
				collisionCandidates = append(collisionCandidates, len(allCandidates))
			} else if seenCandidateMap != nil {
				seenCandidateMap[hash] = len(allCandidates)
			} else {
				seenHashes = append(seenHashes, hash)
				seenIndices = append(seenIndices, len(allCandidates))
			}
			if allCandidates == nil {
				allCandidates = make([]pcbrouting.JointCandidate, 0, 1)
			}
			allCandidates = append(allCandidates, candidate)
			if maxCandidates <= 1 || len(allCandidates) >= maxCandidates {
				return allCandidates, nil
			}
		}
	}
	if len(allCandidates) > 0 {
		return allCandidates, nil
	}
	if bestFailure == nil {
		bestFailure = fail("exact-route-failed", path[0].Layer, "no route candidate accepted")
	}
	return nil, bestFailure
}

func resampleLaneRoute(points []pcbmodel.Point, spacing float64, maxPoints int) []pcbmodel.Point {
	if len(points) < 2 || spacing <= 0 || maxPoints < 2 {
		return nil
	}
	var out []pcbmodel.Point
	appendPoint := func(p pcbmodel.Point) {
		if len(out) == 0 || pointDistance(out[len(out)-1], p) > 1e-6 {
			out = append(out, p)
		}
	}
	for i := 1; i < len(points); i++ {
		a, b := points[i-1], points[i]
		length := pointDistance(a, b)
		steps := int(math.Ceil(length / spacing))
		if steps < 1 {
			steps = 1
		}
		for k := 0; k < steps; k++ {
			t := float64(k) / float64(steps)
			appendPoint(pcbmodel.Point{a[0] + (b[0]-a[0])*t, a[1] + (b[1]-a[1])*t})
		}
	}
	appendPoint(points[len(points)-1])
	if len(out) <= maxPoints {
		return out
	}
	stride := int(math.Ceil(float64(len(out)) / float64(maxPoints)))
	capped := make([]pcbmodel.Point, 0, maxPoints)
	for i := 0; i < len(out); i += stride {
		capped = append(capped, out[i])
	}
	if capped[len(capped)-1] != out[len(out)-1] {
		capped = append(capped, out[len(out)-1])
	}
	return capped
}

func combinedAvoidCost(groups [][]pcbmodel.Point, pitch, weight float64) func(p pcbmodel.Point) float64 {
	if len(groups) == 0 || weight <= 0 {
		return nil
	}
	costs := make([]func(p pcbmodel.Point) float64, 0, len(groups))
	for _, guide := range groups {
		if cost := laneAvoidCost(guide, pitch, weight); cost != nil {
			costs = append(costs, cost)
		}
	}
	if len(costs) == 0 {
		return nil
	}
	return func(p pcbmodel.Point) float64 {
		total := 0.0
		for _, cost := range costs {
			total += cost(p)
		}
		return total
	}
}

func laneGuide(path []LaneCell, layer, lo, hi int) []pcbmodel.Point {
	if lo >= hi || lo >= len(path) {
		return nil
	}
	capHint := hi - lo
	if hi > len(path) {
		capHint = len(path) - lo
	}
	out := make([]pcbmodel.Point, 0, capHint)
	for i := lo; i < hi && i < len(path); i++ {
		if path[i].Layer == layer {
			out = append(out, path[i].Point)
		}
	}
	return out
}

func samePointSlice(a, b []pcbmodel.Point) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// laneGuideVariants returns a 45-degree chamfered guide first (when the cut
// changes the cell polyline) followed by the raw orthogonal guide. The raw
// guide remains as a fallback when a chamfer cannot fit in a tight corridor.
func laneGuideVariants(path []LaneCell, layer, lo, hi int, chamfer float64) [][]pcbmodel.Point {
	return laneGuideVariantsFor(path, layer, lo, hi, chamfer, false)
}

func laneGuideVariantsFor(path []LaneCell, layer, lo, hi int, chamfer float64, alternate bool) [][]pcbmodel.Point {
	raw := laneGuide(path, layer, lo, hi)
	if len(raw) == 0 {
		return nil
	}
	var out [][]pcbmodel.Point
	add := func(points []pcbmodel.Point) {
		if samePointSlice(points, raw) {
			return
		}
		for _, existing := range out {
			if samePointSlice(existing, points) {
				return
			}
		}
		out = append(out, points)
	}
	if chamfer > 0 && len(raw) >= 3 {
		add(chamferLane(raw, chamfer))
		if alternate {
			if half := chamfer / 2; half > 1e-6 {
				add(chamferLane(raw, half))
			}
			if quarter := chamfer / 4; quarter > 1e-6 {
				add(chamferLane(raw, quarter))
			}
		}
	}
	out = append(out, raw)
	return out
}

// laneAvoidCost adds a soft penalty inside one pitch of another lane corridor.
// It is used only by blocker alternative-route search and never loosens the
// exact clearance checker.
func laneAvoidCost(guide []pcbmodel.Point, pitch, weight float64) func(p pcbmodel.Point) float64 {
	if len(guide) == 0 || weight <= 0 {
		return nil
	}
	radius := pitch
	radiusSq := radius * radius
	return func(p pcbmodel.Point) float64 {
		var bestSq float64
		if len(guide) == 1 {
			dx, dy := p[0]-guide[0][0], p[1]-guide[0][1]
			bestSq = dx*dx + dy*dy
		} else {
			bestSq = math.Inf(1)
			for i := 1; i < len(guide); i++ {
				if d2 := pointSegmentDistanceSquared(p, guide[i-1], guide[i]); d2 < bestSq {
					bestSq = d2
				}
			}
		}
		if bestSq > radiusSq {
			return 0
		}
		best := math.Sqrt(bestSq)
		if best >= radius {
			return 0
		}
		return (radius - best) * weight
	}
}

func combineLaneCosts(own, avoid func(p pcbmodel.Point) float64) func(p pcbmodel.Point) float64 {
	if own == nil {
		return avoid
	}
	if avoid == nil {
		return own
	}
	return func(p pcbmodel.Point) float64 {
		return own(p) + avoid(p)
	}
}

// laneGuideCost measures distance to the guide polyline rather than only its
// sampled vertices, so chamfered 45-degree corners have a continuous corridor.
func laneGuideCost(guide []pcbmodel.Point, pitch, weight float64) func(p pcbmodel.Point) float64 {
	if len(guide) == 0 {
		return nil
	}
	return func(p pcbmodel.Point) float64 {
		best := math.Inf(1)
		for _, g := range guide {
			if d := pointDistance(p, g); d < best {
				best = d
			}
		}
		if best <= pitch/2 {
			return 0
		}
		return (best - pitch/2) * weight
	}
}

func laneViaTrackClear(board pcbmodel.Board, d Demand, at pcbmodel.Point, selected []pcbrouting.JointCandidate) bool {
	viaRadius := board.Rules.ViaDiameter / 2
	for _, cand := range selected {
		for _, route := range cand.Routes {
			if route.Net == d.Net {
				continue
			}
			for i := 1; i < len(route.Points); i++ {
				if pointSegmentDistance(at, route.Points[i-1], route.Points[i]) < viaRadius+route.Width/2+board.Rules.Clearance-1e-7 {
					return false
				}
			}
		}
	}
	return true
}
