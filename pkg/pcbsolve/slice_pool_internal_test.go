package pcbsolve

import (
	"testing"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbmodel"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting"
)

type laneSlicePoolProbe struct {
	ptr *int
}

func TestLaneSlicePoolScansForCapacityAndClearsPointers(t *testing.T) {
	pool := newLaneSlicePool[laneSlicePoolProbe](4, 16, true)
	small := pool.get(2)
	pool.put(small)
	big := make([]laneSlicePoolProbe, 0, 5)
	value := 42
	big = append(big, laneSlicePoolProbe{ptr: &value})
	pool.put(big)

	got := pool.get(5)
	if got == nil || cap(got) < 5 {
		t.Fatalf("pooled get returned len/cap %d/%d, want cap >= 5", len(got), cap(got))
	}
	full := got[:cap(got)]
	for i := range full {
		if full[i].ptr != nil {
			t.Fatalf("recycled buffer retained pointer at %d", i)
		}
	}
	pool.put(got)

	oversized := make([]laneSlicePoolProbe, 0, 17)
	pool.put(oversized)
	if cap(pool.get(17)) < 17 {
		t.Fatal("oversized request did not allocate sufficient capacity")
	}
}

func TestLaneDetailSharedBasesReleaseResetsCaches(t *testing.T) {
	board := directRouteBoard()
	d := Demand{ID: "D", Net: "A", Width: 8, Layers: []int{1}, MaxVias: 2}
	selected := []pcbrouting.JointCandidate{{
		DemandID: "S",
		Routes: []pcbrouting.LayerRoute{{
			ID: "S1", Net: "B", Layer: 1, Width: 8,
			Points: []pcbmodel.Point{{10, 10}, {100, 10}},
		}},
	}}
	reservationHash := laneReservationLayerHash(selected, d.Net, 1)
	shared := newLaneDetailSharedBasesLimits(4, 4)
	base := shared.getOrBuild(board, d, 1)
	reservation := shared.getOrBuildReservation(base, d, 1, selected, reservationHash)
	if base == nil || reservation == nil {
		t.Fatal("shared base/reservation missing before release")
	}
	shared.release()
	if shared.bases.size() != 0 || shared.reservations.size() != 0 || shared.baseGrids.size() != 0 {
		t.Fatalf("release retained cache entries: bases=%d reservations=%d grids=%d",
			shared.bases.size(), shared.reservations.size(), shared.baseGrids.size())
	}
	baseAgain := shared.getOrBuild(board, d, 1)
	reservationAgain := shared.getOrBuildReservation(baseAgain, d, 1, selected, reservationHash)
	if baseAgain == nil || reservationAgain == nil || len(reservationAgain.segments) != 1 {
		t.Fatalf("reused shared bases after release: base=%v reservation=%+v", baseAgain, reservationAgain)
	}
}
