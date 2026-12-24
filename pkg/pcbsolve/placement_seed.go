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
	byKey := make(map[string]PlacementEstimate, len(candidates))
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
		byKey[pcblayout.StateKey(candidate)] = estimate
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
	return byKey, ordered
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
		bestSet := false
		var bestLayer int
		var bestCells [][2]int
		bestIncrement := math.Inf(1)
		for _, layer := range demand.Layers {
			if stack, ok := board.Stackup.Layer(layer); !ok || stack.Role != "signal" {
				continue
			}
			layerOccupied := occupied[layer]
			if layerOccupied == nil {
				layerOccupied = map[[2]int]float64{}
			}
			for _, horizontalFirst := range []bool{true, false} {
				cells := lPathCells(from.Center, to.Center, horizontalFirst, cell)
				increment := pathOverlapIncrement(layerOccupied, cells, load, cell)
				if !bestSet || increment < bestIncrement-1e-9 {
					bestSet = true
					bestLayer = layer
					bestCells = cells
					bestIncrement = increment
				}
			}
		}
		if !bestSet {
			continue
		}
		if occupied[bestLayer] == nil {
			occupied[bestLayer] = map[[2]int]float64{}
		}
		layerOccupied := occupied[bestLayer]
		for _, key := range bestCells {
			before := layerOccupied[key]
			after := before + load
			congestion += positive(after-cell) - positive(before-cell)
			layerOccupied[key] = after
			if ratio := after / cell; ratio > peak {
				peak = ratio
			}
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

func lPathCells(from, to pcbmodel.Point, horizontalFirst bool, cell float64) [][2]int {
	cellOf := func(p pcbmodel.Point) [2]int {
		return [2]int{int(math.Floor(p[0] / cell)), int(math.Floor(p[1] / cell))}
	}
	start, end := cellOf(from), cellOf(to)
	var cells [][2]int
	seen := map[[2]int]bool{}
	add := func(x, y int) {
		key := [2]int{x, y}
		if !seen[key] {
			seen[key] = true
			cells = append(cells, key)
		}
	}
	if horizontalFirst {
		stepX := stepSign(start[0], end[0])
		for x := start[0]; ; x += stepX {
			add(x, start[1])
			if x == end[0] {
				break
			}
		}
		stepY := stepSign(start[1], end[1])
		for y := start[1]; ; y += stepY {
			add(end[0], y)
			if y == end[1] {
				break
			}
		}
	} else {
		stepY := stepSign(start[1], end[1])
		for y := start[1]; ; y += stepY {
			add(start[0], y)
			if y == end[1] {
				break
			}
		}
		stepX := stepSign(start[0], end[0])
		for x := start[0]; ; x += stepX {
			add(x, end[1])
			if x == end[0] {
				break
			}
		}
	}
	return cells
}

func stepSign(from, to int) int {
	if to < from {
		return -1
	}
	return 1
}

func pathOverlapIncrement(occupied map[[2]int]float64, cells [][2]int, load, cell float64) float64 {
	increment := 0.0
	for _, key := range cells {
		before := occupied[key]
		increment += positive(before+load-cell) - positive(before-cell)
	}
	return increment
}

func positive(value float64) float64 {
	if value <= 0 {
		return 0
	}
	return value
}
