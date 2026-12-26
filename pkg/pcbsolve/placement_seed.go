package pcbsolve

import (
	"math"
	"sort"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcblayout"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbmodel"
)

// PlacementSeed selects how the initial finite layout candidate pool is
// ordered before joint routing. The default/minimum-movement order is frozen
// for local repair; congestion mode is an explicit opt-in that only reorders
// the same candidates using a cheap routing-demand estimate. It never rejects
// a mechanically legal candidate, never changes routeChecker/Check, and never
// proves a layout unroutable.
const (
	PlacementSeedMovement   = "movement"
	PlacementSeedCongestion = "congestion"
)

// PlacementEstimate records the cheap estimate used to order one layout seed.
// These values are heuristic guidance, not measured route lengths or
// feasibility evidence.
type PlacementEstimate struct {
	LayoutID            string  `json:"layoutId"`
	EstimatedLength     float64 `json:"estimatedLength"`
	EstimatedCongestion float64 `json:"estimatedCongestion"`
	PeakOccupancy       float64 `json:"peakOccupancy"`
	Score               float64 `json:"score"`
}

const (
	placementCongestionWeight = 2.0
	placementEstimateMaxAxis  = 512
)

func normalizePlacementSeed(value string) string {
	if value == "" {
		return PlacementSeedMovement
	}
	return value
}

// estimatePlacementSeeds computes one deterministic estimate per candidate
// board. Demands are routed as two alternative L-shaped occupancy corridors on
// their declared signal layers; each corridor pays its Manhattan length plus an
// overlap penalty when cell load exceeds one cell of routing capacity. Existing
// copper/walls are intentionally not consulted here: this is only an ordering
// estimate, and a low estimate can still be physically unroutable.
func estimatePlacementSeeds(req Request, candidates []pcblayout.Candidate) (map[string]PlacementEstimate, []PlacementEstimate) {
	byID := make(map[string]PlacementEstimate, len(candidates))
	ordered := make([]PlacementEstimate, 0, len(candidates))
	for _, candidate := range candidates {
		length, congestion, peak, score := estimatePlacementBoard(candidate.Board, req.Routing)
		estimate := PlacementEstimate{
			LayoutID:            candidate.ID,
			EstimatedLength:     length,
			EstimatedCongestion: congestion,
			PeakOccupancy:       peak,
			Score:               score,
		}
		byID[candidate.ID] = estimate
		ordered = append(ordered, estimate)
	}
	sort.SliceStable(ordered, func(i, j int) bool {
		if math.Abs(ordered[i].Score-ordered[j].Score) > 1e-9 {
			return ordered[i].Score < ordered[j].Score
		}
		if math.Abs(ordered[i].EstimatedLength-ordered[j].EstimatedLength) > 1e-9 {
			return ordered[i].EstimatedLength < ordered[j].EstimatedLength
		}
		return ordered[i].LayoutID < ordered[j].LayoutID
	})
	return byID, ordered
}

func estimatePlacementBoard(board pcbmodel.Board, req RoutingRequest) (length, congestion, peak, score float64) {
	cell := estimateCellSize(board, req)
	spacing := trackSpacing(board.Rules)
	occupied := map[int]map[[2]int]float64{}
	for _, demand := range req.Demands {
		from, _, okFrom := board.Pad(demand.From)
		to, _, okTo := board.Pad(demand.To)
		if !okFrom || !okTo {
			continue
		}
		load := demand.Width + spacing
		if load <= 0 {
			load = 1
		}
		start, end := estimateCellOf(from.Center, cell), estimateCellOf(to.Center, cell)
		bestSet := false
		var bestLayer int
		bestHorizontalFirst := true
		bestIncrement := math.Inf(1)
		for _, layer := range demand.Layers {
			if stack, ok := board.Stackup.Layer(layer); !ok || stack.Role != "signal" {
				continue
			}
			// A nil map is a valid empty read; allocate only for the layer that
			// actually receives the committed corridor below.
			layerOccupied := occupied[layer]
			if increment := lPathOverlapIncrement(layerOccupied, start, end, true, load, cell); !bestSet || increment < bestIncrement-1e-9 {
				bestSet, bestLayer, bestHorizontalFirst, bestIncrement = true, layer, true, increment
			}
			if increment := lPathOverlapIncrement(layerOccupied, start, end, false, load, cell); increment < bestIncrement-1e-9 {
				bestSet, bestLayer, bestHorizontalFirst, bestIncrement = true, layer, false, increment
			}
		}
		if !bestSet {
			continue
		}
		if occupied[bestLayer] == nil {
			occupied[bestLayer] = map[[2]int]float64{}
		}
		delta, layerPeak := commitLCells(occupied[bestLayer], start, end, bestHorizontalFirst, load, cell)
		congestion += delta
		if layerPeak > peak {
			peak = layerPeak
		}
		length += math.Abs(to.Center[0]-from.Center[0]) + math.Abs(to.Center[1]-from.Center[1])
	}
	score = length + placementCongestionWeight*congestion
	return length, congestion, peak, score
}

func estimateCellSize(board pcbmodel.Board, req RoutingRequest) float64 {
	cell := req.Step
	if cell <= 0 {
		cell = 1
	}
	if minimum := board.Rules.TrackWidthMinimum + trackSpacing(board.Rules); minimum > cell {
		cell = minimum
	}
	if diagonal := math.Hypot(board.Outline.BBox.Width(), board.Outline.BBox.Height()); diagonal > 0 {
		if capped := diagonal / placementEstimateMaxAxis; capped > cell {
			cell = capped
		}
	}
	return cell
}

func estimateCellOf(p pcbmodel.Point, cell float64) [2]int {
	return [2]int{int(math.Floor(p[0] / cell)), int(math.Floor(p[1] / cell))}
}

func stepSign(from, to int) int {
	if to < from {
		return -1
	}
	return 1
}

// lPathOverlapIncrement and commitLCells walk the same L-shaped corridor without
// allocating a cell slice or seen map: the two axis-aligned legs share only
// their corner, so skipping the second leg's first cell deduplicates it.
func lPathOverlapIncrement(occupied map[[2]int]float64, start, end [2]int, horizontalFirst bool, load, cell float64) float64 {
	increment := 0.0
	if horizontalFirst {
		stepX := stepSign(start[0], end[0])
		for x := start[0]; ; x += stepX {
			increment += cellOverlapIncrement(occupied, [2]int{x, start[1]}, load, cell)
			if x == end[0] {
				break
			}
		}
		if start[1] != end[1] {
			stepY := stepSign(start[1], end[1])
			for y := start[1] + stepY; ; y += stepY {
				increment += cellOverlapIncrement(occupied, [2]int{end[0], y}, load, cell)
				if y == end[1] {
					break
				}
			}
		}
		return increment
	}
	stepY := stepSign(start[1], end[1])
	for y := start[1]; ; y += stepY {
		increment += cellOverlapIncrement(occupied, [2]int{start[0], y}, load, cell)
		if y == end[1] {
			break
		}
	}
	if start[0] != end[0] {
		stepX := stepSign(start[0], end[0])
		for x := start[0] + stepX; ; x += stepX {
			increment += cellOverlapIncrement(occupied, [2]int{x, end[1]}, load, cell)
			if x == end[0] {
				break
			}
		}
	}
	return increment
}

func cellOverlapIncrement(occupied map[[2]int]float64, key [2]int, load, cell float64) float64 {
	before := occupied[key]
	return positive(before+load-cell) - positive(before-cell)
}

func commitLCells(occupied map[[2]int]float64, start, end [2]int, horizontalFirst bool, load, cell float64) (congestion, peak float64) {
	commit := func(key [2]int) {
		before := occupied[key]
		after := before + load
		congestion += positive(after-cell) - positive(before-cell)
		occupied[key] = after
		if ratio := after / cell; ratio > peak {
			peak = ratio
		}
	}
	if horizontalFirst {
		stepX := stepSign(start[0], end[0])
		for x := start[0]; ; x += stepX {
			commit([2]int{x, start[1]})
			if x == end[0] {
				break
			}
		}
		if start[1] != end[1] {
			stepY := stepSign(start[1], end[1])
			for y := start[1] + stepY; ; y += stepY {
				commit([2]int{end[0], y})
				if y == end[1] {
					break
				}
			}
		}
		return congestion, peak
	}
	stepY := stepSign(start[1], end[1])
	for y := start[1]; ; y += stepY {
		commit([2]int{start[0], y})
		if y == end[1] {
			break
		}
	}
	if start[0] != end[0] {
		stepX := stepSign(start[0], end[0])
		for x := start[0] + stepX; ; x += stepX {
			commit([2]int{x, end[1]})
			if x == end[0] {
				break
			}
		}
	}
	return congestion, peak
}

func positive(value float64) float64 {
	if value <= 0 {
		return 0
	}
	return value
}
