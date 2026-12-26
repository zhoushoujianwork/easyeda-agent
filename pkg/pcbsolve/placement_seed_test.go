package pcbsolve_test

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcblayout"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbmodel"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbsolve"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbsolve/solvecase"
)

func seedBoard(components []pcbmodel.Component, tracks []pcbmodel.Track) pcbmodel.Board {
	return pcbmodel.Board{
		SchemaVersion: 1, Units: "mil", SemanticHash: "placement-seed-fixture",
		Outline: pcbmodel.Outline{
			Source: "polygon",
			BBox:   pcbmodel.BBox{MinX: 0, MinY: 0, MaxX: 300, MaxY: 220},
			Points: []pcbmodel.Point{{0, 0}, {300, 0}, {300, 220}, {0, 220}},
		},
		Stackup: pcbmodel.Stackup{Copper: []pcbmodel.Layer{
			{ID: 1, Name: "TOP", Role: "signal"},
			{ID: 2, Name: "BOTTOM", Role: "signal"},
		}},
		Rules:      pcbmodel.Rules{Source: "fixture", Clearance: 5, TrackTrack: 5, CopperToEdge: 5, TrackWidthMinimum: 4, ViaDiameter: 16, ViaDrill: 8},
		Components: components,
		Tracks:     tracks,
	}
}

func seedPad(number, net string, x, y float64) pcbmodel.Pad {
	return pcbmodel.Pad{Number: number, Net: net, Layer: 1, Center: pcbmodel.Point{x, y}, Width: 6, Height: 6, Shape: "circle"}
}

// seedCrossedRotationBoard has two single-layer demands whose endpoints cross
// in the original (minimum-movement) orientation and do not cross after a 180°
// group rotation. The rotation estimate can see the corridor overlap without
// routing; exact routing still rejects the crossed candidate.
func seedCrossedRotationBoard() (pcbmodel.Board, pcbsolve.Request) {
	board := seedBoard([]pcbmodel.Component{
		{
			Ref: "U1", Side: 1, Anchor: pcbmodel.Point{30, 110}, Locked: true,
			BBox: pcbmodel.BBox{MinX: 20, MinY: 60, MaxX: 40, MaxY: 160},
			Pads: []pcbmodel.Pad{seedPad("1", "A", 30, 80), seedPad("2", "B", 30, 140)},
		},
		{
			Ref: "M1", Side: 1, Anchor: pcbmodel.Point{270, 110},
			BBox: pcbmodel.BBox{MinX: 260, MinY: 70, MaxX: 280, MaxY: 150},
			Pads: []pcbmodel.Pad{seedPad("1", "A", 270, 130), seedPad("2", "B", 270, 90)},
		},
	}, nil)
	request := pcbsolve.Request{
		SchemaVersion: 1, Units: "mil", MaxStates: 200000, MaxCandidates: 1,
		Layout: pcblayout.Request{
			MinGap: 5, MaxStates: 100, MaxCandidates: 4, FixedRefs: []string{"U1"},
			Groups: []pcblayout.Group{{
				ID: "rotating", AnchorRef: "M1", Refs: []string{"M1"},
				AllowedRotationDeltas: []float64{0, 180},
				Offsets:               []pcblayout.Offset{{}},
			}},
		},
		Routing: pcbsolve.RoutingRequest{
			Step: 10, MaxDetour: 0, MaxStates: 100000,
			Demands: []pcbsolve.Demand{
				{ID: "a", Net: "A", From: "U1.1", To: "M1.1", Width: 4, Layers: []int{1}, MaxVias: 0},
				{ID: "b", Net: "B", From: "U1.2", To: "M1.2", Width: 4, Layers: []int{1}, MaxVias: 0},
			},
		},
	}
	return board, request
}

func TestCongestionSeedOrdersCrossedRotationCandidateFirst(t *testing.T) {
	board, request := seedCrossedRotationBoard()
	ctx := context.Background()

	movement, err := pcbsolve.Solve(ctx, board, request)
	if err != nil {
		t.Fatal(err)
	}
	if movement.Status != pcbsolve.Pass || len(movement.Candidates) == 0 {
		t.Fatalf("frozen movement order should still solve the second candidate: %+v", movement)
	}
	if len(movement.Attempts) < 2 || movement.Attempts[0].Status == "found" {
		t.Fatalf("movement order should try the crossed rotation first: %+v", movement.Attempts)
	}
	if movement.PlacementSeed != pcbsolve.PlacementSeedMovement || math.Abs(movement.Candidates[0].Moves[0].RotationDelta-180) > 1e-7 {
		t.Fatalf("unexpected movement baseline: %+v %+v", movement.PlacementSeed, movement.Candidates[0].Moves)
	}

	seededReq := request
	seededReq.PlacementSeed = pcbsolve.PlacementSeedCongestion
	seeded, err := pcbsolve.Solve(ctx, board, seededReq)
	if err != nil {
		t.Fatal(err)
	}
	if seeded.Status != pcbsolve.Pass || len(seeded.Candidates) == 0 {
		t.Fatalf("congestion seed should solve: %+v", seeded)
	}
	if seeded.PlacementSeed != pcbsolve.PlacementSeedCongestion || len(seeded.PlacementEstimates) != 2 {
		t.Fatalf("missing estimates: %+v", seeded)
	}
	if seeded.PlacementEstimates[0].Score >= seeded.PlacementEstimates[1].Score {
		t.Fatalf("estimates not sorted best-first: %+v", seeded.PlacementEstimates)
	}
	if seeded.PlacementEstimates[0].PeakOccupancy >= seeded.PlacementEstimates[1].PeakOccupancy {
		t.Fatalf("crossed corridors should have higher estimated occupancy: %+v", seeded.PlacementEstimates)
	}
	if len(seeded.Attempts) != 1 || seeded.Attempts[0].Status != "found" {
		t.Fatalf("congestion seed should route the best estimate first: %+v", seeded.Attempts)
	}
	if seeded.States > movement.States {
		t.Fatalf("congestion order used more states than movement order: seeded=%d movement=%d", seeded.States, movement.States)
	}
	candidate := seeded.Candidates[0]
	if math.Abs(candidate.Moves[0].RotationDelta-180) > 1e-7 {
		t.Fatalf("expected rotated seed, got %+v", candidate.Moves)
	}
	if err := pcbsolve.Check(ctx, board, seededReq, candidate); err != nil {
		t.Fatalf("independent check rejected seeded candidate: %v", err)
	}
	t.Logf("movement: attempts=%d states=%d length=%.3f bends=%d; congestion: attempts=%d states=%d length=%.3f bends=%d estimates=%+v",
		len(movement.Attempts), movement.States, movement.Candidates[0].Metrics.RouteLength, movement.Candidates[0].Metrics.Bends,
		len(seeded.Attempts), seeded.States, candidate.Metrics.RouteLength, candidate.Metrics.Bends, seeded.PlacementEstimates)
}

// seedBlockedEstimateBoard has a cheap estimate for the unmoved layout whose
// straight path is physically blocked by an existing track; the moved layout
// has a longer estimate but is routable. The estimate may fail first, but it
// must never reject the legal candidate or replace the exact checker.
func seedBlockedEstimateBoard() (pcbmodel.Board, pcbsolve.Request) {
	board := seedBoard([]pcbmodel.Component{
		{
			Ref: "U1", Side: 1, Anchor: pcbmodel.Point{30, 80}, Locked: true,
			BBox: pcbmodel.BBox{MinX: 20, MinY: 70, MaxX: 40, MaxY: 90},
			Pads: []pcbmodel.Pad{seedPad("1", "A", 30, 80)},
		},
		{
			Ref: "M1", Side: 1, Anchor: pcbmodel.Point{270, 80},
			BBox: pcbmodel.BBox{MinX: 260, MinY: 70, MaxX: 280, MaxY: 90},
			Pads: []pcbmodel.Pad{seedPad("1", "A", 270, 80)},
		},
	}, []pcbmodel.Track{{ID: "wall", Net: "WALL", Layer: 1, Width: 4, Points: []pcbmodel.Point{{150, 60}, {150, 100}}}})
	request := pcbsolve.Request{
		SchemaVersion: 1, Units: "mil", MaxStates: 100000, MaxCandidates: 1,
		PlacementSeed: pcbsolve.PlacementSeedCongestion,
		Layout: pcblayout.Request{
			MinGap: 5, MaxStates: 100, MaxCandidates: 4, FixedRefs: []string{"U1"},
			Groups: []pcblayout.Group{{
				ID: "moving", AnchorRef: "M1", Refs: []string{"M1"},
				Offsets: []pcblayout.Offset{{}, {Y: 80}},
			}},
		},
		Routing: pcbsolve.RoutingRequest{
			Step: 10, MaxDetour: 0, MaxStates: 100000,
			Demands: []pcbsolve.Demand{{ID: "a", Net: "A", From: "U1.1", To: "M1.1", Width: 4, Layers: []int{1}, MaxVias: 0}},
		},
	}
	return board, request
}

func TestCongestionEstimateGoodButUnroutableDoesNotExcludeCandidate(t *testing.T) {
	board, request := seedBlockedEstimateBoard()
	ctx := context.Background()
	report, err := pcbsolve.Solve(ctx, board, request)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.PlacementEstimates) != 2 {
		t.Fatalf("expected two candidate estimates: %+v", report)
	}
	if report.PlacementEstimates[0].EstimatedLength >= report.PlacementEstimates[1].EstimatedLength {
		t.Fatalf("blocked unmoved layout should have the cheaper estimate: %+v", report.PlacementEstimates)
	}
	if len(report.Attempts) < 2 || report.Attempts[0].Status == "found" {
		t.Fatalf("estimate should try the physically blocked candidate first: %+v", report.Attempts)
	}
	if report.Status != pcbsolve.Pass || len(report.Candidates) == 0 {
		t.Fatalf("the longer-estimate legal candidate must still be tried: %+v", report)
	}
	candidate := report.Candidates[0]
	if len(candidate.Moves) != 1 || candidate.Moves[0].DY != 80 {
		t.Fatalf("expected the moved candidate, got %+v", candidate.Moves)
	}
	if err := pcbsolve.Check(ctx, board, request, candidate); err != nil {
		t.Fatalf("exact check rejected the selected candidate: %v", err)
	}
}

func TestInvalidPlacementSeedRejected(t *testing.T) {
	board, request := seedBlockedEstimateBoard()
	request.PlacementSeed = "shortest-hop"
	if _, err := pcbsolve.Solve(context.Background(), board, request); err == nil || !strings.Contains(err.Error(), "placementSeed") {
		t.Fatalf("invalid placementSeed must be rejected explicitly: %v", err)
	}
}

// TestCongestionSeedFileCaseComparison runs the same frozen router and budget
// on the complete file-case set with estimation off and on, records the
// observed pass counts and real route metrics, and requires every produced
// candidate to pass the unchanged independent Check.
func TestCongestionSeedFileCaseComparison(t *testing.T) {
	entries, err := os.ReadDir("testdata")
	if err != nil {
		t.Fatal(err)
	}
	var dirs []string
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if _, err := os.Stat(filepath.Join("testdata", entry.Name(), "expect.json")); err != nil {
			continue
		}
		dirs = append(dirs, entry.Name())
	}
	sort.Strings(dirs)
	ctx := context.Background()
	baselinePass, seededPass, compared := 0, 0, 0
	for _, id := range dirs {
		id := id
		t.Run(id, func(t *testing.T) {
			c, err := solvecase.Load(filepath.Join("testdata", id))
			if err != nil {
				t.Fatal(err)
			}
			baseline, baselineErr := pcbsolve.Solve(ctx, c.Board, c.Request)
			seededReq := c.Request
			seededReq.PlacementSeed = pcbsolve.PlacementSeedCongestion
			seeded, seededErr := pcbsolve.Solve(ctx, c.Board, seededReq)
			if (baselineErr == nil) != (seededErr == nil) {
				t.Fatalf("seed mode changed input acceptance: baseline=%v seeded=%v", baselineErr, seededErr)
			}
			if baselineErr != nil {
				return
			}
			compared++
			if baseline.Status == pcbsolve.Pass {
				baselinePass++
			}
			if seeded.Status == pcbsolve.Pass {
				seededPass++
			}
			for _, candidate := range seeded.Candidates {
				if err := pcbsolve.Check(ctx, c.Board, seededReq, candidate); err != nil {
					t.Fatalf("seeded candidate failed exact check: %v", err)
				}
			}
			t.Logf("baseline=%s/%d seeded=%s/%d attempts=%d/%d states=%d/%d",
				baseline.Status, len(baseline.Candidates), seeded.Status, len(seeded.Candidates),
				len(baseline.Attempts), len(seeded.Attempts), baseline.States, seeded.States)
		})
	}
	t.Logf("case comparison: compared=%d baselinePass=%d seededPass=%d", compared, baselinePass, seededPass)
}
