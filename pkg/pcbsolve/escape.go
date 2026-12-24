package pcbsolve

import (
	"math"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbmodel"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting"
)

// EscapePort is a legal exit from a pad to the lane graph: a straight 0/45/90
// run from the pad centre to a point beyond the neighbour band.
type EscapePort struct {
	Pad       string
	Layer     int
	Direction int
	End       pcbmodel.Point
	Run       []pcbmodel.Point
	Length    float64
}

var escapeDirs = [][2]float64{{1, 0}, {1, 1}, {0, 1}, {-1, 1}, {-1, 0}, {-1, -1}, {0, -1}, {1, -1}}

// escapeDirOrder returns the eight global directions ordered by the pad's long
// axis: the nearest direction to the long axis first, then its opposite, then
// the remaining directions by angle. Through-hole pads use natural order.
func escapeDirOrder(pad pcbmodel.Pad) [8]int {
	if pad.Drill > 0 && pad.Shape != "rect" && pad.Shape != "roundrect" {
		return [8]int{0, 1, 2, 3, 4, 5, 6, 7}
	}
	axis := pad.Rotation
	if pad.Height >= pad.Width {
		axis += 90
	}
	index := int(math.Round((axis*math.Pi/180)/(math.Pi/4))) % 8
	if index < 0 {
		index += 8
	}
	return [8]int{
		index, (index + 4) & 7,
		(index + 1) & 7, (index + 7) & 7,
		(index + 2) & 7, (index + 6) & 7,
		(index + 3) & 7, (index + 5) & 7,
	}
}

// padSupportAxes is the pad's half-extent along a unit direction for cached
// pad rotation cos/sin values.
func padSupportAxes(pad pcbmodel.Pad, cos, sin float64, dir [2]float64) float64 {
	return math.Abs(dir[0]*cos+dir[1]*sin)*pad.Width/2 +
		math.Abs(-dir[0]*sin+dir[1]*cos)*pad.Height/2
}

// EscapePorts derives up to limit legal escapes for one pad on one layer.
// A direction is valid only when the whole straight run is clear of other-net
// pads, keepouts and the board edge, and reaches at least one lane pitch beyond
// the pad's own extent plus clearance.
func EscapePorts(board pcbmodel.Board, d Demand, pad pcbmodel.Pad, layer int, pitch float64, limit int) []EscapePort {
	outline := compileOutline(board.Outline)
	return escapePortsWith(board, d, pad, layer, pitch, limit, nil, &outline, nil)
}

type laneDetailEscapeCacheKey struct {
	board  string
	demand laneHash
	pitch  float64
	limit  int
}

func cloneEscapePorts(in []EscapePort) []EscapePort {
	if in == nil {
		return nil
	}
	out := make([]EscapePort, len(in))
	for i, port := range in {
		out[i] = port
		out[i].Run = append([]pcbmodel.Point(nil), port.Run...)
	}
	return out
}

func cloneDemandEscapes(in DemandEscapes) DemandEscapes {
	return DemandEscapes{From: cloneEscapePorts(in.From), To: cloneEscapePorts(in.To)}
}

func (s *laneDetailSharedBases) escapeStats() (hits, misses, size, evictions int) {
	if s == nil {
		return 0, 0, 0, 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.escapeHits, s.escapeMisses, s.escapes.size(), s.escapes.evictions
}

// escapePortsForDemandCachedRaw returns immutable cached escape slices. Callers
// must not mutate the returned Runs or port slices; use escapePortsForDemandCached
// when a mutable copy is required.
func escapePortsForDemandCachedRaw(shared *laneDetailSharedBases, board pcbmodel.Board, d Demand, pitch float64, limit int) DemandEscapes {
	if shared == nil {
		outline := compileOutline(board.Outline)
		return escapePortsForDemandWithOutline(board, d, pitch, limit, &outline, nil)
	}
	key := laneDetailEscapeCacheKey{
		board: board.SemanticHash, demand: laneDemandGeometryKey(d), pitch: pitch, limit: limit,
	}
	shared.mu.Lock()
	if cached, ok := shared.escapes.get(key); ok {
		shared.escapeHits++
		shared.mu.Unlock()
		return cached
	}
	shared.escapeMisses++
	shared.mu.Unlock()
	outline := shared.compiledBoard(board).outline
	result := escapePortsForDemandWithOutline(board, d, pitch, limit, &outline, shared)
	shared.mu.Lock()
	if existing, ok := shared.escapes.get(key); ok {
		shared.escapeHits++
		shared.mu.Unlock()
		return existing
	}
	shared.escapes.put(key, result)
	shared.mu.Unlock()
	return result
}

func escapePortsForDemandCached(shared *laneDetailSharedBases, board pcbmodel.Board, d Demand, pitch float64, limit int) DemandEscapes {
	result := escapePortsForDemandCachedRaw(shared, board, d, pitch, limit)
	if shared == nil {
		return result
	}
	return cloneDemandEscapes(result)
}

// DemandEscapes groups the legal escape ports at both ends of a demand.
// portBacking/runBacking are only populated for shared-basis cached entries and
// let sharedBases.release recycle the combined From/To allocations.
type DemandEscapes struct {
	From        []EscapePort
	To          []EscapePort
	portBacking []EscapePort
	runBacking  []pcbmodel.Point
}

var (
	escapePortPool = newLaneSlicePool[EscapePort](64, 1<<10, true)
	escapeRunPool  = newLaneSlicePool[pcbmodel.Point](64, 1<<12, false)
)

func releaseDemandEscapes(esc DemandEscapes) {
	if esc.portBacking != nil {
		escapePortPool.put(esc.portBacking)
	}
	if esc.runBacking != nil {
		escapeRunPool.put(esc.runBacking)
	}
}

// EscapePortsForDemand derives escapes for both pads of a demand on every
// allowed layer where each pad exists. A plated through-hole pad therefore
// exposes ports on each allowed copper layer, while an SMD pad only exposes its
// own layer. limit applies per pad and layer.
func EscapePortsForDemand(board pcbmodel.Board, d Demand, pitch float64, limit int) DemandEscapes {
	outline := compileOutline(board.Outline)
	return escapePortsForDemandWithOutline(board, d, pitch, limit, &outline, nil)
}

func escapePortsForDemandWithOutline(board pcbmodel.Board, d Demand, pitch float64, limit int, outline *compiledOutline, shared *laneDetailSharedBases) DemandEscapes {
	var out DemandEscapes
	from, _, okFrom := board.Pad(d.From)
	to, _, okTo := board.Pad(d.To)
	var fromLayers, toLayers []int
	if okFrom {
		fromLayers = padLayersIn(from, d.Layers)
	}
	if okTo {
		toLayers = padLayersIn(to, d.Layers)
	}
	validFrom := len(fromLayers) > 0 && pitch > 0 && limit >= 1
	validTo := len(toLayers) > 0 && pitch > 0 && limit >= 1
	if !validFrom && !validTo {
		return out
	}
	portCap, runCap := 0, 0
	if validFrom {
		portCap += len(fromLayers) * limit
		runCap += 2 * len(fromLayers) * limit
	}
	if validTo {
		portCap += len(toLayers) * limit
		runCap += 2 * len(toLayers) * limit
	}
	pooled := shared != nil
	var portsAll []EscapePort
	var runs []pcbmodel.Point
	if pooled {
		portsAll = escapePortPool.get(portCap)
		portsAll = portsAll[:0]
		runs = escapeRunPool.get(runCap)
		runs = runs[:0]
	} else {
		portsAll = make([]EscapePort, 0, portCap)
		runs = make([]pcbmodel.Point, 0, runCap)
	}
	if validFrom {
		fromCap := len(fromLayers) * limit
		fromPorts := portsAll[:0:fromCap]
		for _, layer := range fromLayers {
			fromPorts, runs = appendEscapePorts(fromPorts, runs, board, d, from, layer, pitch, limit, nil, outline, shared)
		}
		out.From = fromPorts
		portsAll = portsAll[:len(fromPorts)]
	}
	if validTo {
		toCap := len(toLayers) * limit
		toStart := len(portsAll)
		toPorts := portsAll[toStart : toStart : toStart+toCap]
		for _, layer := range toLayers {
			toPorts, runs = appendEscapePorts(toPorts, runs, board, d, to, layer, pitch, limit, nil, outline, shared)
		}
		out.To = toPorts
	}
	if pooled {
		out.portBacking = portsAll[:cap(portsAll)]
		out.runBacking = runs[:cap(runs)]
	}
	return out
}

// escapePortsWith is EscapePorts with already selected routes treated as hard
// clearance, so sequential lane routing does not reuse blocked escapes.
func escapePortsWith(board pcbmodel.Board, d Demand, pad pcbmodel.Pad, layer int, pitch float64, limit int, selected []pcbrouting.JointCandidate, outline *compiledOutline, shared *laneDetailSharedBases) []EscapePort {
	if pitch <= 0 || limit < 1 {
		return nil
	}
	ports, _ := appendEscapePorts(make([]EscapePort, 0, limit), make([]pcbmodel.Point, 0, 2*limit), board, d, pad, layer, pitch, limit, selected, outline, shared)
	return ports
}

func appendEscapePorts(ports []EscapePort, runs []pcbmodel.Point, board pcbmodel.Board, d Demand, pad pcbmodel.Pad, layer int, pitch float64, limit int, selected []pcbrouting.JointCandidate, outline *compiledOutline, shared *laneDetailSharedBases) ([]EscapePort, []pcbmodel.Point) {
	if pitch <= 0 || limit < 1 {
		return ports, runs
	}
	if outline == nil {
		compiled := compileOutline(board.Outline)
		outline = &compiled
	}
	var clear pcbrouting.SegmentClear
	if shared != nil && len(selected) == 0 {
		clear = shared.getOrBuild(board, d, layer).clearFast(nil)
	} else {
		clear = segmentClearObserved(board, d, layer, selected, nil)
	}
	maxEscape := 4 * pitch
	startPorts := len(ports)
	used := uint8(0)
	angle := pad.Rotation * math.Pi / 180
	padCos, padSin := math.Cos(angle), math.Sin(angle)
	for _, dirIndex := range escapeDirOrder(pad) {
		if len(ports)-startPorts >= limit {
			break
		}
		bit := uint8(1) << uint(dirIndex&7)
		if used&bit != 0 {
			continue
		}
		dir := escapeDirs[dirIndex]
		normal := math.Hypot(dir[0], dir[1])
		unit := [2]float64{dir[0] / normal, dir[1] / normal}
		minEscape := padSupportAxes(pad, padCos, padSin, unit) + board.Rules.Clearance + pitch/2
		if minEscape < pitch {
			minEscape = pitch
		}
		var end pcbmodel.Point
		found := false
		for dist := pitch / 2; dist <= maxEscape; dist += pitch / 2 {
			p := pcbmodel.Point{pad.Center[0] + unit[0]*dist, pad.Center[1] + unit[1]*dist}
			if !outline.containsPoint(p) || outline.distanceToBoundary(p) < board.Rules.CopperToEdge {
				break
			}
			if !clear(pad.Center, p) {
				break
			}
			if dist >= minEscape {
				end, found = p, true
				break
			}
		}
		if !found {
			continue
		}
		used |= bit
		runStart := len(runs)
		runs = append(runs, pad.Center, end)
		ports = append(ports, EscapePort{
			Pad:       pad.Number,
			Layer:     layer,
			Direction: dirIndex,
			End:       end,
			Run:       runs[runStart:len(runs):len(runs)],
			Length:    pointDistance(pad.Center, end),
		})
	}
	return ports, runs
}
