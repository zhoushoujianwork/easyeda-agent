package pcbrouting

import (
	"container/heap"
	"context"
	"fmt"
	"math"
)

// MaxLayerVias bounds new vias in one LayerRequest; each via multiplies the
// search space, and a short point-to-point connection never needs more.
const MaxLayerVias = 4

// LayerRequest describes one connection that may change layers through new
// through vias. Layers lists the routable copper layers in preference order;
// FromLayers/ToLayers are the layers each endpoint's copper is on (a plated
// through-hole pad lists every layer). Step, MaxDetour and MaxStates mean the
// same as in Request. ViaCost is the extra path cost charged per new via, so
// the search prefers a single-layer route unless a via saves more than that.
// ViaSpacing is the minimum center distance between two new vias.
type LayerRequest struct {
	From       Point   `json:"from"`
	To         Point   `json:"to"`
	FromLayers []int   `json:"fromLayers"`
	ToLayers   []int   `json:"toLayers"`
	Layers     []int   `json:"layers"`
	Step       float64 `json:"step"`
	MaxDetour  float64 `json:"maxDetour"`
	MaxStates  int     `json:"maxStates"`
	MaxVias    int     `json:"maxVias"`
	ViaCost    float64 `json:"viaCost"`
	ViaSpacing float64 `json:"viaSpacing"`
}

// LayerSegmentClear checks an ENTIRE segment on one copper layer, with the
// same contract as SegmentClear.
type LayerSegmentClear func(layer int, from, to Point) bool

// ViaSiteClear reports whether a new through via centered at a point clears
// every copper layer, hole, cutout and the board edge. It must be
// deterministic and must reject sites inside any pad.
type ViaSiteClear func(at Point) bool

// LayerLeg is one single-layer polyline of a layered route.
type LayerLeg struct {
	Layer  int     `json:"layer"`
	Points []Point `json:"points"`
}

// LayerResult retains search diagnostics. Only Found carries a route: Legs[i]
// ends where Vias[i] is and Legs[i+1] starts there, on a different layer.
type LayerResult struct {
	Status string     `json:"status"`
	Reason string     `json:"reason,omitempty"`
	Legs   []LayerLeg `json:"legs,omitempty"`
	Vias   []Point    `json:"vias,omitempty"`
	States int        `json:"states"`
	Length float64    `json:"length"`
	Bends  int        `json:"bends"`
}

func (r LayerRequest) bound() Request {
	return Request{From: r.From, To: r.To, Step: r.Step, MaxDetour: r.MaxDetour, MaxStates: r.MaxStates}
}

func layerIndex(layers []int, layer int) int {
	for i, l := range layers {
		if l == layer {
			return i
		}
	}
	return -1
}

// Validate checks the request before any geometry callback or allocation.
func (r LayerRequest) Validate() error {
	if err := r.bound().Validate(); err != nil {
		return err
	}
	if len(r.Layers) == 0 || len(r.Layers) > 32 {
		return fmt.Errorf("layered routing needs 1..32 routable layers")
	}
	for i, l := range r.Layers {
		if layerIndex(r.Layers[:i], l) >= 0 {
			return fmt.Errorf("routable layer %d is listed twice", l)
		}
	}
	for name, ends := range map[string][]int{"from": r.FromLayers, "to": r.ToLayers} {
		ok := false
		for _, l := range ends {
			ok = ok || layerIndex(r.Layers, l) >= 0
		}
		if !ok {
			return fmt.Errorf("%s endpoint is on no routable layer", name)
		}
	}
	if r.MaxVias < 0 || r.MaxVias > MaxLayerVias {
		return fmt.Errorf("layered routing requires 0 <= maxVias <= %d", MaxLayerVias)
	}
	if !finite(r.ViaCost) || r.ViaCost < 0 || !finite(r.ViaSpacing) || r.ViaSpacing < 0 {
		return fmt.Errorf("viaCost and viaSpacing must be finite and >= 0")
	}
	return nil
}

// checkPolyline applies Check's per-path rules (bound, direction, turn and
// whole-segment clearance) to one leg with explicit endpoints.
func checkPolyline(ctx context.Context, bound Request, path []Point, from, to Point, clear SegmentClear) error {
	if len(path) < 2 || len(path) > 2*MaxSearchStates+4 {
		return fmt.Errorf("leg has fewer than two points or exceeds the point limit")
	}
	if distance(path[0], from) > epsilon || distance(path[len(path)-1], to) > epsilon {
		return fmt.Errorf("leg endpoints differ from the route")
	}
	for i, p := range path {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !finite(p[0]) || !finite(p[1]) || !within(bound, p) {
			return fmt.Errorf("point %d is non-finite or outside maxDetour", i)
		}
		if i == 0 {
			if !clear(p, p) {
				return fmt.Errorf("leg start is blocked")
			}
			continue
		}
		a := path[i-1]
		dx, dy := math.Abs(p[0]-a[0]), math.Abs(p[1]-a[1])
		if distance(a, p) <= epsilon {
			return fmt.Errorf("segment %d is degenerate", i-1)
		}
		if dx > epsilon && dy > epsilon && math.Abs(dx-dy) > epsilon {
			return fmt.Errorf("segment %d is not straight/45-degree", i-1)
		}
		if i > 1 {
			b := path[i-2]
			ux, uy := (a[0]-b[0])/distance(b, a), (a[1]-b[1])/distance(b, a)
			vx, vy := (p[0]-a[0])/distance(a, p), (p[1]-a[1])/distance(a, p)
			if ux*vx+uy*vy < math.Sqrt(.5)-epsilon {
				return fmt.Errorf("turn %d exceeds 45 degrees", i-1)
			}
		}
		if !clear(a, p) {
			return fmt.Errorf("segment %d violates clearance", i-1)
		}
	}
	return nil
}

// CheckLayers validates a layered route independently of search: endpoint
// layers, leg/via chaining, the via budget and spacing, every via site, and
// each leg under Check's per-path rules on its own layer.
func CheckLayers(ctx context.Context, r LayerRequest, legs []LayerLeg, vias []Point, clear LayerSegmentClear, via ViaSiteClear) error {
	if err := r.Validate(); err != nil {
		return err
	}
	if ctx == nil || clear == nil || via == nil {
		return fmt.Errorf("layered routing requires a context, segment checker and via checker")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(legs) == 0 || len(vias) != len(legs)-1 || len(vias) > r.MaxVias {
		return fmt.Errorf("route needs one more leg than vias and at most %d vias", r.MaxVias)
	}
	if layerIndex(r.FromLayers, legs[0].Layer) < 0 || layerIndex(r.ToLayers, legs[len(legs)-1].Layer) < 0 {
		return fmt.Errorf("route starts or ends on a layer its endpoint copper is not on")
	}
	for i, v := range vias {
		if !finite(v[0]) || !finite(v[1]) || !within(r.bound(), v) {
			return fmt.Errorf("via %d is non-finite or outside maxDetour", i)
		}
		if legs[i].Layer == legs[i+1].Layer {
			return fmt.Errorf("via %d does not change layers", i)
		}
		for j := 0; j < i; j++ {
			if distance(vias[j], v) < r.ViaSpacing-epsilon {
				return fmt.Errorf("vias %d and %d are closer than viaSpacing", j, i)
			}
		}
		if !via(v) {
			return fmt.Errorf("via %d site violates clearance", i)
		}
	}
	for i, leg := range legs {
		if layerIndex(r.Layers, leg.Layer) < 0 {
			return fmt.Errorf("leg %d layer %d is not routable", i, leg.Layer)
		}
		from, to := r.From, r.To
		if i > 0 {
			from = vias[i-1]
		}
		if i < len(vias) {
			to = vias[i]
		}
		layer := leg.Layer
		if err := checkPolyline(ctx, r.bound(), leg.Points, from, to, func(a, z Point) bool { return clear(layer, a, z) }); err != nil {
			return fmt.Errorf("leg %d: %w", i, err)
		}
	}
	return ctx.Err()
}

// LayerMetrics sums centerline length and in-leg direction changes.
func LayerMetrics(legs []LayerLeg) (length float64, bends int) {
	for _, leg := range legs {
		l, b := Metrics(leg.Points)
		length += l
		bends += b
	}
	return length, bends
}

type layerState struct{ x, y, layer, heading, vias int }
type layerNode struct {
	layerState
	cost, estimate float64
	sequence       int
}
type layerQueue []layerNode

func (q layerQueue) Len() int { return len(q) }
func (q layerQueue) Less(i, j int) bool {
	if q[i].estimate != q[j].estimate {
		return q[i].estimate < q[j].estimate
	}
	if q[i].cost != q[j].cost {
		return q[i].cost > q[j].cost
	}
	return q[i].sequence < q[j].sequence
}
func (q layerQueue) Swap(i, j int) { q[i], q[j] = q[j], q[i] }
func (q *layerQueue) Push(v any)   { *q = append(*q, v.(layerNode)) }
func (q *layerQueue) Pop() any     { v := (*q)[len(*q)-1]; *q = (*q)[:len(*q)-1]; return v }

// SolveLayers finds a feasible route that may change layers through at most
// MaxVias new vias. It first tries Direct45 on each shared endpoint layer,
// then a direction- and layer-aware A* on the same bounded grid as Solve. A
// via may be placed at any grid point reached by a track move (never twice in
// a row) whose site passes the via checker; each via adds ViaCost. Every
// accepted route is smoothed per leg and independently re-checked with
// CheckLayers. Like Solve, exhaustion is Incomplete, not a proof of no route.
func SolveLayers(ctx context.Context, r LayerRequest, clear LayerSegmentClear, via ViaSiteClear) (LayerResult, error) {
	result := LayerResult{Status: Incomplete}
	if err := r.Validate(); err != nil {
		result.Reason = "invalid-request"
		return result, err
	}
	if ctx == nil || clear == nil || via == nil {
		result.Reason = "invalid-request"
		return result, fmt.Errorf("layered routing requires a context, segment checker and via checker")
	}
	canceled := func() (LayerResult, error) { result.Reason = "canceled"; return result, ctx.Err() }
	if ctx.Err() != nil {
		return canceled()
	}
	var startLayers, goalLayers []int
	for i, l := range r.Layers {
		if layerIndex(r.FromLayers, l) >= 0 && clear(l, r.From, r.From) {
			startLayers = append(startLayers, i)
		}
		if layerIndex(r.ToLayers, l) >= 0 && clear(l, r.To, r.To) {
			goalLayers = append(goalLayers, i)
		}
	}
	if ctx.Err() != nil {
		return canceled()
	}
	if len(startLayers) == 0 || len(goalLayers) == 0 {
		result.Reason = "endpoint-blocked"
		return result, nil
	}
	found := func(legs []LayerLeg, vias []Point) LayerResult {
		result.Status, result.Reason, result.Legs, result.Vias = Found, "", legs, vias
		result.Length, result.Bends = LayerMetrics(legs)
		return result
	}
	for _, i := range startLayers {
		layer := r.Layers[i]
		legs := []LayerLeg{{Layer: layer, Points: Direct45(r.From, r.To)}}
		if CheckLayers(ctx, r, legs, nil, clear, via) == nil {
			return found(legs, nil), nil
		}
	}
	if ctx.Err() != nil {
		return canceled()
	}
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
	bound := r.bound()
	point := func(k layerState) Point {
		return Point{r.From[0] + float64(k.x)*r.Step, r.From[1] + float64(k.y)*r.Step}
	}
	viaSites := map[[2]int]bool{}
	viaAt := func(k layerState) bool {
		key := [2]int{k.x, k.y}
		ok, seen := viaSites[key]
		if !seen {
			ok = via(point(k))
			viaSites[key] = ok
		}
		return ok
	}
	dist := map[layerState]float64{}
	parent := map[layerState]layerState{}
	isStart := map[layerState]bool{}
	q := &layerQueue{}
	sequence := 0
	for _, i := range startLayers {
		s := layerState{0, 0, i, 8, 0}
		dist[s], isStart[s] = 0, true
		sequence++
		*q = append(*q, layerNode{layerState: s, estimate: distance(r.From, r.To), sequence: sequence})
	}
	heap.Init(q)
	result.States = len(startLayers)
	dirs := [][2]int{{1, 0}, {1, 1}, {0, 1}, {-1, 1}, {-1, 0}, {-1, -1}, {0, -1}, {1, -1}}
	for q.Len() > 0 {
		if ctx.Err() != nil {
			return canceled()
		}
		n := heap.Pop(q).(layerNode)
		key := n.layerState
		if n.cost > dist[key]+epsilon {
			continue
		}
		p := point(key)
		layer := r.Layers[key.layer]
		if layerIndex(r.ToLayers, layer) >= 0 && distance(p, r.To) <= r.Step*2 {
			if legs, vias, ok := layerRouteFrom(ctx, r, bound, key, parent, isStart, point, clear, via); ok {
				return found(legs, vias), nil
			}
			if ctx.Err() != nil {
				return canceled()
			}
		}
		push := func(k layerState, cost float64) bool {
			old, seen := dist[k]
			if seen && cost >= old-epsilon {
				return true
			}
			if !seen && result.States >= r.MaxStates {
				result.Reason = "state-budget"
				return false
			}
			if !seen {
				result.States++
			}
			dist[k], parent[k] = cost, key
			sequence++
			heap.Push(q, layerNode{layerState: k, cost: cost, estimate: cost + distance(point(k), r.To), sequence: sequence})
			return true
		}
		// Layer change: only after a track move, so vias never stack.
		if key.heading < 8 && key.vias < r.MaxVias && len(r.Layers) > 1 && viaAt(key) && !tooCloseToVias(r, key, parent, isStart, point) {
			for li := range r.Layers {
				if li == key.layer {
					continue
				}
				k := layerState{key.x, key.y, li, 8, key.vias + 1}
				if !clear(r.Layers[li], p, p) {
					continue
				}
				if !push(k, n.cost+r.ViaCost) {
					return result, nil
				}
			}
		}
		for heading, d := range dirs {
			if key.heading < 8 {
				turn := int(math.Abs(float64(heading - key.heading)))
				if turn > 4 {
					turn = 8 - turn
				}
				if turn > 1 {
					continue
				}
			}
			k := layerState{key.x + d[0], key.y + d[1], key.layer, heading, key.vias}
			if k.x < minX || k.x > maxX || k.y < minY || k.y > maxY {
				continue
			}
			t := point(k)
			if !within(bound, t) {
				continue
			}
			cost := n.cost + distance(p, t)
			if old, seen := dist[k]; seen && cost >= old-epsilon {
				continue
			}
			if !clear(layer, p, t) {
				continue
			}
			if !push(k, cost) {
				return result, nil
			}
		}
	}
	if ctx.Err() != nil {
		return canceled()
	}
	result.Reason = "no-path-within-bounds"
	return result, nil
}

// tooCloseToVias rejects a new via within ViaSpacing of an earlier via on
// the same search branch.
func tooCloseToVias(r LayerRequest, key layerState, parent map[layerState]layerState, isStart map[layerState]bool, point func(layerState) Point) bool {
	if key.vias == 0 || r.ViaSpacing <= 0 {
		return false
	}
	here := point(key)
	for cursor := key; !isStart[cursor]; {
		prev := parent[cursor]
		if prev.layer != cursor.layer && distance(point(prev), here) < r.ViaSpacing-epsilon {
			return true
		}
		cursor = prev
	}
	return false
}

// layerRouteFrom rebuilds the branch ending at key, appends the off-grid
// tail to To, smooths each leg and accepts it only if CheckLayers passes.
func layerRouteFrom(ctx context.Context, r LayerRequest, bound Request, key layerState, parent map[layerState]layerState, isStart map[layerState]bool, point func(layerState) Point, clear LayerSegmentClear, via ViaSiteClear) ([]LayerLeg, []Point, bool) {
	layer := r.Layers[key.layer]
	p := point(key)
	tail := Direct45(p, r.To)
	for i := 1; i < len(tail); i++ {
		if !clear(layer, tail[i-1], tail[i]) {
			return nil, nil, false
		}
	}
	chain := []layerState{key}
	for cursor := key; !isStart[cursor]; {
		cursor = parent[cursor]
		chain = append(chain, cursor)
	}
	var legs []LayerLeg
	var vias []Point
	for i := len(chain) - 1; i >= 0; i-- {
		s := chain[i]
		l := r.Layers[s.layer]
		if len(legs) == 0 || legs[len(legs)-1].Layer != l {
			if len(legs) > 0 {
				vias = append(vias, point(s))
			}
			legs = append(legs, LayerLeg{Layer: l})
			if len(legs) > 1 {
				prev := legs[len(legs)-2].Points
				legs[len(legs)-1].Points = []Point{prev[len(prev)-1]}
				continue
			}
		}
		legs[len(legs)-1].Points = append(legs[len(legs)-1].Points, point(s))
	}
	last := &legs[len(legs)-1]
	last.Points = append(last.Points, tail[1:]...)
	// Smooth each leg on its own layer; keep the first variant that passes.
	smoothed := make([]LayerLeg, len(legs))
	for i, leg := range legs {
		l := leg.Layer
		layerClear := func(a, z Point) bool { return clear(l, a, z) }
		points := Compress(leg.Points)
		if bevel, ok := Bevel45(points, layerClear); ok {
			points = bevel
			sub := Request{From: points[0], To: points[len(points)-1], Step: r.Step, MaxDetour: r.MaxDetour + distance(r.From, r.To), MaxStates: r.MaxStates}
			if opt, err := Optimize45(ctx, sub, points, layerClear); err == nil && checkPolyline(ctx, bound, opt, opt[0], opt[len(opt)-1], layerClear) == nil {
				points = opt
			}
		}
		smoothed[i] = LayerLeg{Layer: l, Points: points}
	}
	if CheckLayers(ctx, r, smoothed, vias, clear, via) != nil {
		return nil, nil, false
	}
	return smoothed, vias, true
}
