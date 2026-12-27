package pcbsolve

import (
	"testing"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbmodel"
)

func TestClearPointLinearMatchesGenericPointClear(t *testing.T) {
	board := directRouteBoard()
	d := Demand{ID: "D", Net: "A", Width: 8, Layers: []int{1}, MaxVias: 2}
	base := buildSegmentClearBase(board, d, 1)
	rt := segmentClearRuntime{}
	rt.begin(base, nil)
	for x := -20.0; x <= 220.0; x += 7.5 {
		for y := -20.0; y <= 220.0; y += 7.5 {
			p := pcbmodel.Point{x, y}
			got := rt.clearPoint(p)
			want := rt.clear(p, p)
			if got != want {
				t.Fatalf("clearPoint(%v) = %v, generic clear(p,p) = %v", p, got, want)
			}
		}
	}
}

func TestLaneDetailSharedBasesReleaseRecyclesEscapes(t *testing.T) {
	board := directRouteBoard()
	d := Demand{ID: "D", Net: "A", From: "U1.1", To: "J1.1", Width: 8, Layers: []int{1, 2}, MaxVias: 2}
	shared := newLaneDetailSharedBases()
	first := escapePortsForDemandCachedRaw(shared, board, d, 20, 4)
	snapshot := cloneDemandEscapes(first)
	shared.release()
	if shared.escapes.size() != 0 {
		t.Fatalf("release retained escape entries: %d", shared.escapes.size())
	}
	again := escapePortsForDemandCachedRaw(shared, board, d, 20, 4)
	if len(again.From) != len(snapshot.From) || len(again.To) != len(snapshot.To) {
		t.Fatalf("escape counts changed after release: from %d/%d to %d/%d",
			len(again.From), len(snapshot.From), len(again.To), len(snapshot.To))
	}
	for i := range snapshot.From {
		if again.From[i].Pad != snapshot.From[i].Pad || again.From[i].Layer != snapshot.From[i].Layer ||
			again.From[i].End != snapshot.From[i].End || !samePointSlice(again.From[i].Run, snapshot.From[i].Run) {
			t.Fatalf("from escape %d changed after release: %+v vs %+v", i, again.From[i], snapshot.From[i])
		}
	}
	for i := range snapshot.To {
		if again.To[i].Pad != snapshot.To[i].Pad || again.To[i].Layer != snapshot.To[i].Layer ||
			again.To[i].End != snapshot.To[i].End || !samePointSlice(again.To[i].Run, snapshot.To[i].Run) {
			t.Fatalf("to escape %d changed after release: %+v vs %+v", i, again.To[i], snapshot.To[i])
		}
	}
}
