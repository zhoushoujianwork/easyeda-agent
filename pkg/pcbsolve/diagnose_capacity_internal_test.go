package pcbsolve

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbmodel"
)

func TestLaneCapacitySeparatesUnionFromPairedFlow(t *testing.T) {
	board := escapeBoard()
	board.Outline = pcbmodel.Outline{
		Source: "polygon", BBox: pcbmodel.BBox{MinX: 0, MinY: 0, MaxX: 60, MaxY: 60},
		Points: []pcbmodel.Point{{0, 0}, {60, 0}, {60, 60}, {0, 60}},
	}
	board.Stackup.Copper = board.Stackup.Copper[:1]
	req := LaneFlowRequest{
		Pitch: 20, Width: 9.84, AvoidVias: true,
		Nets: []LaneFlowNet{
			{Starts: []LaneCell{{Layer: 1, Point: pcbmodel.Point{20, 20}}}, Goals: []LaneCell{{Layer: 1, Point: pcbmodel.Point{40, 40}}}},
			{Starts: []LaneCell{{Layer: 1, Point: pcbmodel.Point{40, 20}}}, Goals: []LaneCell{{Layer: 1, Point: pcbmodel.Point{20, 40}}}},
		},
	}
	base, ok := buildLaneBaseGrid(board, req)
	if !ok {
		t.Fatal("base grid unavailable")
	}
	union := laneMaxFlowWithBase(board, req, &base)
	if union.MaxFlow != 2 {
		t.Fatalf("union max-flow = %d, want 2 (paired union can swap goals)", union.MaxFlow)
	}
	outcome := laneAssignPhase(board, req, LaneAssignOptions{}, []int{1}, 0, laneOrders(2), 2)
	if outcome.complete != nil || outcome.bestAssigned != 1 {
		t.Fatalf("paired sequential flow = %d complete=%v, want 1 and incomplete (union=%d)", outcome.bestAssigned, outcome.complete != nil, outcome.union.MaxFlow)
	}
	if outcome.union.MaxFlow != 2 {
		t.Fatalf("phase union flow = %d, want 2", outcome.union.MaxFlow)
	}
}

func TestProbeLanePlanCapacityHonorsCanceledContext(t *testing.T) {
	dir := filepath.Join("testdata", "lane", "four-layer-cross-ten")
	var board pcbmodel.Board
	var req Request
	for file, dst := range map[string]any{"board.json": &board, "request.json": &req} {
		raw, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, dst); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	capacity, _, err := probeLanePlanCapacity(ctx, board, req.Routing.Demands, LanePlanConfig{Pitch: 20}, laneCapacityProbeLimits{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled probe err = %v, want context.Canceled", err)
	}
	if capacity == nil || !capacity.Incomplete || capacity.Reason == "" {
		t.Fatalf("canceled probe did not return bounded incomplete result: %+v", capacity)
	}
}
