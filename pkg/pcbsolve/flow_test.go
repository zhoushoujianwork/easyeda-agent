package pcbsolve

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbmodel"
)

func flowNets(ys []float64) []LaneFlowNet {
	nets := make([]LaneFlowNet, 0, len(ys))
	for _, y := range ys {
		nets = append(nets, LaneFlowNet{
			Starts: []LaneCell{{Layer: 1, Point: pcbmodel.Point{100, y}}},
			Goals:  []LaneCell{{Layer: 1, Point: pcbmodel.Point{600, y}}},
		})
	}
	return nets
}

func TestLaneMaxFlowOpenCorridor(t *testing.T) {
	board := escapeBoard()
	result := LaneMaxFlow(board, LaneFlowRequest{Pitch: 20, Width: 9.84, Nets: flowNets([]float64{100, 200, 300})})
	if result.MaxFlow != 3 {
		t.Fatalf("open corridor flow = %d, want 3", result.MaxFlow)
	}
	if len(result.Paths) != 3 {
		t.Fatalf("path count = %d, want one per net", len(result.Paths))
	}
	for i, path := range result.Paths {
		if len(path) < 2 {
			t.Fatalf("net %d path length = %d, want at least start and goal", i, len(path))
		}
	}
	if len(result.Cut) != 0 {
		t.Fatalf("open corridor should have no cut cells, got %d", len(result.Cut))
	}
}

func TestLaneMaxFlowBottleneckGap(t *testing.T) {
	board := escapeBoard()
	board.Stackup.Copper = board.Stackup.Copper[:1]
	board.Regions = []pcbmodel.Region{
		{ID: "wall-top", Kind: "rule", Layer: pcbmodel.LayerMulti, Rules: []string{"no-wires"},
			Points: []pcbmodel.Point{{330, 240}, {370, 240}, {370, 400}, {330, 400}}},
		{ID: "wall-bottom", Kind: "rule", Layer: pcbmodel.LayerMulti, Rules: []string{"no-wires"},
			Points: []pcbmodel.Point{{330, 0}, {370, 0}, {370, 180}, {330, 180}}},
	}
	result := LaneMaxFlow(board, LaneFlowRequest{Pitch: 20, Width: 9.84, Nets: flowNets([]float64{100, 200, 300})})
	if result.MaxFlow != 2 {
		t.Fatalf("two-lane gap flow = %d, want 2 (cut cells %d)", result.MaxFlow, len(result.Cut))
	}
	if len(result.Cut) == 0 {
		t.Fatal("bottleneck should report a cut certificate")
	}
}

func TestLaneMaxFlowClosedWall(t *testing.T) {
	board := escapeBoard()
	board.Regions = []pcbmodel.Region{{ID: "wall", Kind: "rule", Layer: pcbmodel.LayerMulti, Rules: []string{"no-wires"},
		Points: []pcbmodel.Point{{330, 0}, {370, 0}, {370, 400}, {330, 400}}}}
	result := LaneMaxFlow(board, LaneFlowRequest{Pitch: 20, Width: 9.84, Nets: flowNets([]float64{100, 200, 300})})
	if result.MaxFlow != 0 {
		t.Fatalf("closed wall flow = %d, want 0", result.MaxFlow)
	}
}

func TestLaneAssignDiagonalCrossingBlocksBlockedPort(t *testing.T) {
	board := escapeBoard()
	board.Outline = pcbmodel.Outline{
		Source: "polygon", BBox: pcbmodel.BBox{MinX: 0, MinY: 0, MaxX: 60, MaxY: 60},
		Points: []pcbmodel.Point{{0, 0}, {60, 0}, {60, 60}, {0, 60}},
	}
	board.Stackup.Copper = board.Stackup.Copper[:1]
	// Only the four interior cells (20/40, 20/40) are passable. The first
	// diagonal uses two of them and the other net's start port; the second net
	// must become unavailable rather than snapping to its own goal cell.
	nets := []LaneFlowNet{
		{Starts: []LaneCell{{Layer: 1, Point: pcbmodel.Point{20, 20}}}, Goals: []LaneCell{{Layer: 1, Point: pcbmodel.Point{40, 40}}}},
		{Starts: []LaneCell{{Layer: 1, Point: pcbmodel.Point{40, 20}}}, Goals: []LaneCell{{Layer: 1, Point: pcbmodel.Point{20, 40}}}},
	}
	result := LaneAssign(board, LaneFlowRequest{Pitch: 20, Width: 9.84, AvoidVias: true, Nets: nets}, LaneAssignOptions{})
	if result.Flow != 1 {
		t.Fatalf("crossing single-layer assignment flow = %d, want 1 (paths=%v)", result.Flow, result.Paths)
	}
	for _, path := range result.Paths {
		if len(path) == 1 {
			t.Fatalf("distinct start/goal collapsed to a single-cell path: %v", result.Paths)
		}
	}
}

func TestLaneMaxFlowDiagonalCenterResourceBlocksCrossing(t *testing.T) {
	board := escapeBoard()
	board.Outline = pcbmodel.Outline{
		Source: "polygon", BBox: pcbmodel.BBox{MinX: 0, MinY: 0, MaxX: 60, MaxY: 60},
		Points: []pcbmodel.Point{{0, 0}, {60, 0}, {60, 60}, {0, 60}},
	}
	board.Stackup.Copper = board.Stackup.Copper[:1]
	from := pcbmodel.Point{40, 20} // B=(2,1)
	to := pcbmodel.Point{20, 40}   // C=(1,2)
	var blocked []LaneCell
	for x := 0; x <= 3; x++ {
		for y := 0; y <= 3; y++ {
			pt := pcbmodel.Point{float64(x) * 20, float64(y) * 20}
			if pt == from || pt == to {
				continue
			}
			blocked = append(blocked, LaneCell{Layer: 1, Point: pt})
		}
	}
	net := LaneFlowNet{
		Starts: []LaneCell{{Layer: 1, Point: from}},
		Goals:  []LaneCell{{Layer: 1, Point: to}},
	}
	// Use narrow tracks so pitch/sqrt(2) meets track spacing and diagonal
	// edges remain allowed; this test exercises the diagonal center resource.
	board.Rules.TrackWidthMinimum = 5
	req := LaneFlowRequest{Pitch: 20, Width: 5, Blocked: blocked, Nets: []LaneFlowNet{net}}
	result := LaneMaxFlow(board, req)
	if result.MaxFlow != 1 {
		t.Fatalf("diagonal flow = %d, want 1 (paths=%v centers=%v)", result.MaxFlow, result.Paths, result.PathCenters)
	}
	if len(result.PathCenters) != 1 || len(result.PathCenters[0]) != 1 {
		t.Fatalf("diagonal path must record its shared square center: %+v", result.PathCenters)
	}
	center := result.PathCenters[0][0]
	if center.Layer != 1 || center.Point != (pcbmodel.Point{30, 30}) {
		t.Fatalf("diagonal center = %+v, want layer 1 point [30 30]", center)
	}
	req.BlockedCenters = []LaneCell{center}
	if blocked := LaneMaxFlow(board, req); blocked.MaxFlow != 0 {
		t.Fatalf("blocked square center still allowed crossing flow = %d (paths=%v)", blocked.MaxFlow, blocked.Paths)
	}
}

func TestLaneMaxFlowOrthogonalOnly(t *testing.T) {
	board := escapeBoard()
	result := LaneMaxFlow(board, LaneFlowRequest{Pitch: 20, Width: 9.84, OrthogonalOnly: true, Nets: flowNets([]float64{100, 200, 300})})
	if result.MaxFlow != 3 {
		t.Fatalf("orthogonal corridor flow = %d, want 3", result.MaxFlow)
	}
}

func TestLaneMaxFlowBlockedVia(t *testing.T) {
	board := escapeBoard()
	net := LaneFlowNet{
		Starts: []LaneCell{{Layer: 1, Point: pcbmodel.Point{100, 200}}},
		Goals:  []LaneCell{{Layer: 2, Point: pcbmodel.Point{600, 200}}},
	}
	if result := LaneMaxFlow(board, LaneFlowRequest{Pitch: 20, Width: 9.84, Nets: []LaneFlowNet{net}}); result.MaxFlow != 1 {
		t.Fatalf("cross-layer flow = %d, want 1", result.MaxFlow)
	}
	var blocked []LaneCell
	for x := 0.0; x <= 700; x += 20 {
		for y := 0.0; y <= 400; y += 20 {
			blocked = append(blocked, LaneCell{Layer: 1, Point: pcbmodel.Point{x, y}})
		}
	}
	if result := LaneMaxFlow(board, LaneFlowRequest{Pitch: 20, Width: 9.84, BlockedVia: blocked, Nets: []LaneFlowNet{net}}); result.MaxFlow != 0 {
		t.Fatalf("via-blocked cross-layer flow = %d, want 0", result.MaxFlow)
	}
	if result := LaneMaxFlow(board, LaneFlowRequest{Pitch: 20, Width: 9.84, AvoidVias: true, Nets: []LaneFlowNet{net}}); result.MaxFlow != 0 {
		t.Fatalf("avoid-via cross-layer flow = %d, want 0", result.MaxFlow)
	}
}

func TestLaneAssignOpenCorridor(t *testing.T) {
	board := escapeBoard()
	result := LaneAssign(board, LaneFlowRequest{Pitch: 20, Width: 9.84, Nets: flowNets([]float64{100, 200, 300})}, LaneAssignOptions{})
	if result.Flow != 3 || len(result.Unassigned) != 0 {
		t.Fatalf("open corridor assignment flow = %d, unassigned = %v", result.Flow, result.Unassigned)
	}
	for i, path := range result.Paths {
		if len(path) < 2 {
			t.Fatalf("net %d path length = %d, want at least start and goal", i, len(path))
		}
	}
}

func TestLaneAssignBottleneckGap(t *testing.T) {
	board := escapeBoard()
	board.Stackup.Copper = board.Stackup.Copper[:1]
	board.Regions = []pcbmodel.Region{
		{ID: "wall-top", Kind: "rule", Layer: pcbmodel.LayerMulti, Rules: []string{"no-wires"},
			Points: []pcbmodel.Point{{330, 240}, {370, 240}, {370, 400}, {330, 400}}},
		{ID: "wall-bottom", Kind: "rule", Layer: pcbmodel.LayerMulti, Rules: []string{"no-wires"},
			Points: []pcbmodel.Point{{330, 0}, {370, 0}, {370, 180}, {330, 180}}},
	}
	result := LaneAssign(board, LaneFlowRequest{Pitch: 20, Width: 9.84, Nets: flowNets([]float64{100, 200, 300})}, LaneAssignOptions{})
	if result.Flow != 2 || len(result.Unassigned) != 1 {
		t.Fatalf("bottleneck assignment flow = %d, unassigned = %v, want 2 and one", result.Flow, result.Unassigned)
	}
}

func TestLaneMaxFlowSeedIsDeterministic(t *testing.T) {
	board := escapeBoard()
	net := LaneFlowNet{
		Starts: []LaneCell{{Layer: 1, Point: pcbmodel.Point{100, 100}}, {Layer: 1, Point: pcbmodel.Point{100, 300}}},
		Goals:  []LaneCell{{Layer: 1, Point: pcbmodel.Point{600, 100}}, {Layer: 1, Point: pcbmodel.Point{600, 300}}},
	}
	req := LaneFlowRequest{Pitch: 20, Width: 9.84, Seed: 7, Nets: []LaneFlowNet{net}}
	first := LaneMaxFlow(board, req)
	second := LaneMaxFlow(board, req)
	if first.MaxFlow != 1 {
		t.Fatalf("flow = %d, want 1", first.MaxFlow)
	}
	if !reflect.DeepEqual(first.Paths, second.Paths) {
		t.Fatalf("same seed produced different paths:\n%v\n%v", first.Paths, second.Paths)
	}
}

func TestLaneAssignNoVias(t *testing.T) {
	board := escapeBoard()
	crossLayer := LaneFlowNet{
		Starts: []LaneCell{{Layer: 1, Point: pcbmodel.Point{100, 200}}},
		Goals:  []LaneCell{{Layer: 2, Point: pcbmodel.Point{600, 200}}},
	}
	if result := LaneAssign(board, LaneFlowRequest{Pitch: 20, Width: 9.84, Nets: []LaneFlowNet{crossLayer}}, LaneAssignOptions{}); result.Flow != 1 {
		t.Fatalf("cross-layer flow = %d, want 1", result.Flow)
	}
	crossLayer.NoVias = true
	if result := LaneAssign(board, LaneFlowRequest{Pitch: 20, Width: 9.84, Nets: []LaneFlowNet{crossLayer}}, LaneAssignOptions{}); result.Flow != 0 {
		t.Fatalf("NoVias keeps cross-layer flow = %d, want 0", result.Flow)
	}
	sameLayer := LaneFlowNet{
		Starts: []LaneCell{{Layer: 1, Point: pcbmodel.Point{100, 200}}},
		Goals:  []LaneCell{{Layer: 1, Point: pcbmodel.Point{600, 200}}},
		NoVias: true,
	}
	if result := LaneAssign(board, LaneFlowRequest{Pitch: 20, Width: 9.84, Nets: []LaneFlowNet{sameLayer}}, LaneAssignOptions{}); result.Flow != 1 {
		t.Fatalf("NoVias same-layer flow = %d, want 1", result.Flow)
	}
}

func TestLaneAssignReservationsKeepOpenCorridor(t *testing.T) {
	board := escapeBoard()
	result := LaneAssign(board, LaneFlowRequest{Pitch: 20, Width: 9.84, OrthogonalOnly: true, Nets: flowNets([]float64{100, 200, 300})}, LaneAssignOptions{ReserveCorners: true, ReserveViaTracks: true})
	if result.Flow != 3 {
		t.Fatalf("open corridor with reservations flow = %d, want 3", result.Flow)
	}
}

func TestLanePortCorridorFallbackAndOccupiedIssue(t *testing.T) {
	board := escapeBoard()
	board.Stackup.Copper = board.Stackup.Copper[:1]
	goal := LaneCell{Layer: 1, Point: pcbmodel.Point{600, 200}}
	nearestBlocked := []LaneCell{{Layer: 1, Point: pcbmodel.Point{200, 200}}}
	// Without corridor geometry an occupied nearest cell leaves the port
	// unavailable and records its reason.
	withoutRun := LaneFlowNet{
		Starts: []LaneCell{{Layer: 1, Point: pcbmodel.Point{200, 200}}},
		Goals:  []LaneCell{goal},
	}
	req := LaneFlowRequest{Pitch: 20, Width: 9.84, Blocked: nearestBlocked, Nets: []LaneFlowNet{withoutRun}}
	result := LaneMaxFlow(board, req)
	if result.MaxFlow != 0 {
		t.Fatalf("blocked nearest port without corridor flow = %d, want 0", result.MaxFlow)
	}
	if len(result.PortIssues) != 1 || result.PortIssues[0].Side != "start" || result.PortIssues[0].Reason != "occupied" {
		t.Fatalf("missing occupied port issue: %+v", result.PortIssues)
	}
	// With the EscapePort corridor, a nearby clear cell on the same corridor
	// remains a legal fallback while the nearest cell stays blocked.
	withRun := LaneFlowNet{
		Starts: []LaneCell{{
			Layer: 1, Point: pcbmodel.Point{200, 200},
			Run: []pcbmodel.Point{{180, 200}, {240, 200}},
		}},
		Goals: []LaneCell{goal},
	}
	req.Nets = []LaneFlowNet{withRun}
	result = LaneMaxFlow(board, req)
	if result.MaxFlow != 1 {
		t.Fatalf("corridor fallback flow = %d, want 1 (issues=%+v)", result.MaxFlow, result.PortIssues)
	}
	if len(result.PortIssues) != 0 {
		t.Fatalf("corridor fallback unexpectedly reported port issues: %+v", result.PortIssues)
	}
	// If every cell on the corridor is blocked, the port is recorded occupied.
	var blockAll []LaneCell
	for x := 160.0; x <= 260; x += 20 {
		for y := 180.0; y <= 220; y += 20 {
			blockAll = append(blockAll, LaneCell{Layer: 1, Point: pcbmodel.Point{x, y}})
		}
	}
	req.Blocked = blockAll
	result = LaneMaxFlow(board, req)
	if result.MaxFlow != 0 || len(result.PortIssues) == 0 || result.PortIssues[0].Reason != "occupied" {
		t.Fatalf("fully blocked corridor result flow=%d issues=%+v", result.MaxFlow, result.PortIssues)
	}
}

func TestLaneFlowContextCancellation(t *testing.T) {
	board := escapeBoard()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := LaneFlowRequest{Pitch: 20, Width: 9.84, Nets: flowNets([]float64{100, 200, 300})}
	if _, err := LaneMaxFlowContext(ctx, board, req); !errors.Is(err, context.Canceled) {
		t.Fatalf("LaneMaxFlowContext canceled err = %v, want context.Canceled", err)
	}
	assign, err := LaneAssignContext(ctx, board, req, LaneAssignOptions{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("LaneAssignContext canceled err = %v, want context.Canceled", err)
	}
	if !assign.Interrupted || assign.Reason == "" {
		t.Fatalf("canceled assignment was not marked interrupted: %+v", assign)
	}
}

func TestLaneDiagonalClearanceDisablesUnsafeEdges(t *testing.T) {
	board := escapeBoard()
	board.Outline = pcbmodel.Outline{
		Source: "polygon", BBox: pcbmodel.BBox{MinX: 0, MinY: 0, MaxX: 60, MaxY: 60},
		Points: []pcbmodel.Point{{0, 0}, {60, 0}, {60, 60}, {0, 60}},
	}
	board.Stackup.Copper = board.Stackup.Copper[:1]
	from, to := pcbmodel.Point{20, 20}, pcbmodel.Point{40, 40}
	var blocked []LaneCell
	for x := 0.0; x <= 60; x += 20 {
		for y := 0.0; y <= 60; y += 20 {
			pt := pcbmodel.Point{x, y}
			if pt == from || pt == to {
				continue
			}
			blocked = append(blocked, LaneCell{Layer: 1, Point: pt})
		}
	}
	net := LaneFlowNet{
		Starts: []LaneCell{{Layer: 1, Point: from}},
		Goals:  []LaneCell{{Layer: 1, Point: to}},
	}
	// Required spacing is 9.84 + 7.87 = 17.71, above 20/sqrt(2) = 14.14,
	// so diagonal edges are omitted instead of allowing adjacent paths to
	// violate exact clearance.
	req := LaneFlowRequest{Pitch: 20, Width: 9.84, Blocked: blocked, Nets: []LaneFlowNet{net}}
	if result := LaneMaxFlow(board, req); result.MaxFlow != 0 || !result.DiagonalEdgesDisabled {
		t.Fatalf("unsafe diagonal grid flow=%d diagonalDisabled=%t, want 0/true", result.MaxFlow, result.DiagonalEdgesDisabled)
	}
	// With narrower tracks the required spacing drops below 14.14 and the
	// same diagonal connection is legal.
	board.Rules.TrackWidthMinimum = 5
	req.Width = 5
	if result := LaneMaxFlow(board, req); result.MaxFlow != 1 || result.DiagonalEdgesDisabled || len(result.Paths[0]) < 2 {
		t.Fatalf("clear diagonal grid flow=%d diagonalDisabled=%t path=%v, want 1/false", result.MaxFlow, result.DiagonalEdgesDisabled, result.Paths)
	}
}

func TestLaneParallelDiagonalClearance(t *testing.T) {
	board := escapeBoard()
	board.Outline = pcbmodel.Outline{
		Source: "polygon", BBox: pcbmodel.BBox{MinX: 0, MinY: 0, MaxX: 80, MaxY: 60},
		Points: []pcbmodel.Point{{0, 0}, {80, 0}, {80, 60}, {0, 60}},
	}
	board.Stackup.Copper = board.Stackup.Copper[:1]
	cells := map[pcbmodel.Point]bool{
		{20, 20}: true, // net A start
		{40, 40}: true, // net A goal
		{40, 20}: true, // net B start
		{60, 40}: true, // net B goal
	}
	var blocked []LaneCell
	for x := 0.0; x <= 80; x += 20 {
		for y := 0.0; y <= 60; y += 20 {
			pt := pcbmodel.Point{x, y}
			if !cells[pt] {
				blocked = append(blocked, LaneCell{Layer: 1, Point: pt})
			}
		}
	}
	nets := []LaneFlowNet{
		{Starts: []LaneCell{{Layer: 1, Point: pcbmodel.Point{20, 20}}}, Goals: []LaneCell{{Layer: 1, Point: pcbmodel.Point{40, 40}}}},
		{Starts: []LaneCell{{Layer: 1, Point: pcbmodel.Point{40, 20}}}, Goals: []LaneCell{{Layer: 1, Point: pcbmodel.Point{60, 40}}}},
	}
	// Two adjacent parallel diagonals are only 20/sqrt(2) = 14.14 apart,
	// below the 17.71 required spacing. Omitting diagonal edges leaves only a
	// single orthogonal chain, so the union flow is 1 rather than 2.
	req := LaneFlowRequest{Pitch: 20, Width: 9.84, Blocked: blocked, Nets: nets}
	if result := LaneMaxFlow(board, req); result.MaxFlow != 1 || !result.DiagonalEdgesDisabled {
		t.Fatalf("unsafe parallel diagonal flow=%d disabled=%t, want 1/true (paths=%v)", result.MaxFlow, result.DiagonalEdgesDisabled, result.Paths)
	}
	// With narrow tracks the diagonals meet spacing and both nets fit.
	board.Rules.TrackWidthMinimum = 5
	req.Width = 5
	if result := LaneMaxFlow(board, req); result.MaxFlow != 2 || result.DiagonalEdgesDisabled {
		t.Fatalf("safe parallel diagonal flow=%d disabled=%t, want 2/false (paths=%v)", result.MaxFlow, result.DiagonalEdgesDisabled, result.Paths)
	}
}
