package pcbsolve

import (
	"math"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbmodel"
)

// FanoutCut is a straight measurement segment across an escape corridor. The
// layer selects the copper layer under test; A and B are the cut endpoints in
// board coordinates.
type FanoutCut struct {
	Layer int
	A, B  pcbmodel.Point
}

// FanoutLanes samples the cut at pitch spacing and returns every position
// where a track centerline would be legal for the demand. The clearance is the
// same exact model the router uses (pads, keepouts, existing copper, board
// edge), so the count is the corridor's usable lane count, not a free-space
// estimate.
func FanoutLanes(board pcbmodel.Board, d Demand, cut FanoutCut, pitch float64) []pcbmodel.Point {
	if pitch <= 0 {
		return nil
	}
	clear := segmentClearObserved(board, d, cut.Layer, nil, nil)
	length := pointDistance(cut.A, cut.B)
	if length <= 0 {
		if clear(cut.A, cut.A) {
			return []pcbmodel.Point{cut.A}
		}
		return nil
	}
	ux := (cut.B[0] - cut.A[0]) / length
	uy := (cut.B[1] - cut.A[1]) / length
	steps := int(math.Floor(length/pitch + 1e-9))
	var lanes []pcbmodel.Point
	for i := 0; i <= steps; i++ {
		dist := float64(i) * pitch
		p := pcbmodel.Point{cut.A[0] + ux*dist, cut.A[1] + uy*dist}
		if clear(p, p) {
			lanes = append(lanes, p)
		}
	}
	return lanes
}

// FanoutCapacity counts the legal lane positions on the cut.
func FanoutCapacity(board pcbmodel.Board, d Demand, cut FanoutCut, pitch float64) int {
	return len(FanoutLanes(board, d, cut, pitch))
}
