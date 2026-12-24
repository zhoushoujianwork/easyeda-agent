package pcbsolve

import (
	"context"
	"fmt"
	"math"
	"math/rand"
	"testing"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbmodel"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting"
)

func directRouteBoard() pcbmodel.Board {
	return pcbmodel.Board{
		SchemaVersion: 1, Units: "mil", SemanticHash: "geometry-fixture-v1",
		Outline: pcbmodel.Outline{Source: "polygon", BBox: pcbmodel.BBox{MinX: 0, MinY: 0, MaxX: 300, MaxY: 220}, Points: []pcbmodel.Point{{0, 0}, {300, 0}, {300, 220}, {0, 220}}},
		Stackup: pcbmodel.Stackup{Copper: []pcbmodel.Layer{{ID: 1, Name: "TOP", Role: "signal"}, {ID: 2, Name: "BOTTOM", Role: "signal"}}},
		Rules:   pcbmodel.Rules{Source: "fixture", Clearance: 5, TrackTrack: 5, CopperToEdge: 5, TrackWidthMinimum: 4, ViaDiameter: 16, ViaDrill: 8},
		Components: []pcbmodel.Component{
			{Ref: "U1", Side: 1, Anchor: pcbmodel.Point{50, 110}, Pads: []pcbmodel.Pad{{Number: "1", Net: "A", Layer: 1, Center: pcbmodel.Point{50, 110}, Width: 10, Height: 10, Shape: "rect"}}},
			{Ref: "J1", Side: 1, Anchor: pcbmodel.Point{250, 110}, Pads: []pcbmodel.Pad{{Number: "1", Net: "A", Layer: 1, Center: pcbmodel.Point{250, 110}, Width: 10, Height: 10, Shape: "rect"}}},
		},
	}
}

func TestFactoryBudgetLeftSharesOneAllowance(t *testing.T) {
	cases := []struct{ used, remaining, want int }{
		{0, 2_000_000, candidateFactoryStates},
		{100_000, 2_000_000, candidateFactoryStates - 100_000},
		{candidateFactoryStates, 2_000_000, 0},
		{5_000, 20_000, 15_000},
		{0, 5_000, 5_000},
		{300_000, 2_000_000, 0},
	}
	for _, tc := range cases {
		if got := factoryBudgetLeft(candidateFactoryStates, tc.used, tc.remaining); got != tc.want {
			t.Fatalf("factoryBudgetLeft(%d, %d) = %d, want %d", tc.used, tc.remaining, got, tc.want)
		}
	}
	// A larger declared budget scales the per-demand allowance without changing
	// the 2M baseline.
	if cap := demandFactoryCap(2_000_000); cap != candidateFactoryStates {
		t.Fatalf("2M factory cap = %d, want %d", cap, candidateFactoryStates)
	}
	if cap := demandFactoryCap(16_000_000); cap != 1_000_000 {
		t.Fatalf("16M factory cap = %d, want 1000000", cap)
	}
	if cap := demandSearchCap(2_000_000); cap != candidateSearchStates {
		t.Fatalf("2M search cap = %d, want %d", cap, candidateSearchStates)
	}
	if cap := demandSearchCap(16_000_000); cap != 500_000 {
		t.Fatalf("16M search cap = %d, want 500000", cap)
	}
	if cap := demandFactoryCap(32_000_000); cap != 2_000_000 {
		t.Fatalf("32M factory cap = %d, want 2000000", cap)
	}
	if cap := demandSearchCap(32_000_000); cap != 1_000_000 {
		t.Fatalf("32M search cap = %d, want 1000000", cap)
	}
}

// One factory call must not spend candidateFactoryStates on the direct layer
// searches and then a second full allowance on the via plans.
func TestRouteCandidatesSharesFactoryBudgetAcrossDirectAndViaPlans(t *testing.T) {
	board := directRouteBoard()
	board.Outline = pcbmodel.Outline{Source: "polygon", BBox: pcbmodel.BBox{MinX: 0, MinY: 0, MaxX: 2000, MaxY: 2000}, Points: []pcbmodel.Point{{0, 0}, {2000, 0}, {2000, 2000}, {0, 2000}}}
	board.Components = []pcbmodel.Component{
		{Ref: "U1", Side: 1, Anchor: pcbmodel.Point{100, 1000}, Pads: []pcbmodel.Pad{{Number: "1", Net: "A", Layer: pcbmodel.LayerMulti, Center: pcbmodel.Point{100, 1000}, Width: 10, Height: 10, Shape: "rect", Drill: 6}}},
		{Ref: "J1", Side: 1, Anchor: pcbmodel.Point{1900, 1000}, Pads: []pcbmodel.Pad{{Number: "1", Net: "A", Layer: pcbmodel.LayerMulti, Center: pcbmodel.Point{1900, 1000}, Width: 10, Height: 10, Shape: "rect", Drill: 6}}},
	}
	board.Tracks = []pcbmodel.Track{
		{ID: "wall-top", Net: "WALL", Layer: 1, Width: 4, Points: []pcbmodel.Point{{1000, -20}, {1000, 2020}}},
		{ID: "wall-bottom", Net: "WALL", Layer: 2, Width: 4, Points: []pcbmodel.Point{{1000, -20}, {1000, 2020}}},
	}
	req := RoutingRequest{Step: 5, MaxDetour: 200, MaxStates: 2_000_000}
	demand := Demand{ID: "D1", Net: "A", From: "U1.1", To: "J1.1", Width: 4, Layers: []int{1, 2}, MaxVias: 2}
	_, used, reason, err := routeCandidates(context.Background(), board, req, demand, nil, req.MaxStates, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("states=%d reason=%q", used, reason)
	if used > candidateFactoryStates {
		t.Fatalf("one factory call spent %d states, above the %d allowance", used, candidateFactoryStates)
	}
	if used == 0 {
		t.Fatal("candidate factory reported no state usage; the capped branches were not exercised")
	}
}

// The bounding-box prefilter must not change the exact clearance verdict at the
// margin boundary for pads and keepout regions.
func TestClearancePrefilterKeepsMarginBoundary(t *testing.T) {
	board := directRouteBoard()
	board.Components = append(board.Components, pcbmodel.Component{
		Ref: "BLK", Side: 1, Anchor: pcbmodel.Point{150, 110},
		Pads: []pcbmodel.Pad{{Number: "1", Net: "X", Layer: 1, Center: pcbmodel.Point{150, 110}, Width: 10, Height: 10, Shape: "rect"}},
	})
	board.Regions = []pcbmodel.Region{{
		ID: "keepout", Kind: "rule", Layer: pcbmodel.LayerMulti, Rules: []string{"no-wires"},
		Contours: [][]pcbmodel.Point{{{145, 105}, {155, 105}, {155, 115}, {145, 115}}},
	}}
	d := Demand{ID: "d", Net: "A", Width: 4}
	clear := segmentClearObserved(board, d, 1, nil, nil)
	cases := []struct {
		name string
		a, z pcbmodel.Point
		want bool
	}{
		{"far from pad and keepout", pcbmodel.Point{100, 100}, pcbmodel.Point{100, 120}, true},
		{"inside pad margin", pcbmodel.Point{140, 100}, pcbmodel.Point{140, 120}, false},
		{"inside keepout margin", pcbmodel.Point{140, 105}, pcbmodel.Point{140, 115}, false},
		{"outside keepout margin", pcbmodel.Point{130, 105}, pcbmodel.Point{130, 115}, true},
	}
	for _, tc := range cases {
		if got := clear(tc.a, tc.z); got != tc.want {
			t.Fatalf("%s: clear=%v want %v", tc.name, got, tc.want)
		}
	}
}

// A via-only keepout must block vias without forbidding tracks; no-wires
// blocks both.
func TestViaKeepoutBlocksViasButNotTracks(t *testing.T) {
	board := directRouteBoard()
	board.Regions = []pcbmodel.Region{{
		ID: "via-keepout", Kind: "rule", Layer: 1, Rules: []string{"no-vias"},
		Contours: [][]pcbmodel.Point{{{140, 100}, {160, 100}, {160, 120}, {140, 120}}},
	}}
	d := Demand{ID: "d", Net: "A", Width: 4}
	clear := segmentClearObserved(board, d, 1, nil, nil)
	if !clear(pcbmodel.Point{130, 110}, pcbmodel.Point{170, 110}) {
		t.Fatal("via-only keepout blocked a track")
	}
	if viaClear(board, d, pcbmodel.Point{150, 110}, nil, nil) {
		t.Fatal("via-only keepout did not block a via")
	}
	board.Regions[0].Rules = []string{"no-wires"}
	clear = segmentClearObserved(board, d, 1, nil, nil)
	if clear(pcbmodel.Point{130, 110}, pcbmodel.Point{170, 110}) {
		t.Fatal("no-wires keepout allowed a track")
	}
}

// Two tracks use TrackTrack, not the larger pad/via clearance.
func TestTrackSpacingUsesTrackTrack(t *testing.T) {
	board := directRouteBoard()
	board.Rules.Clearance = 7.87
	board.Rules.TrackTrack = 5
	board.Tracks = []pcbmodel.Track{{ID: "x", Net: "X", Layer: 1, Width: 4, Points: []pcbmodel.Point{{100, 60}, {100, 160}}}}
	d := Demand{ID: "d", Net: "A", Width: 4}
	clear := segmentClearObserved(board, d, 1, nil, nil)
	// Edges are 6 apart: above TrackTrack 5, below Clearance 7.87.
	if !clear(pcbmodel.Point{110, 80}, pcbmodel.Point{110, 140}) {
		t.Fatal("track-track spacing used the larger pad clearance")
	}
	board.Rules.TrackTrack = board.Rules.Clearance
	clear = segmentClearObserved(board, d, 1, nil, nil)
	if clear(pcbmodel.Point{110, 80}, pcbmodel.Point{110, 140}) {
		t.Fatal("track-track spacing ignored the declared clearance")
	}
}

func TestOrderViaSitesPrefersShortestCombinedPath(t *testing.T) {
	from := pcbmodel.Point{0, 0}
	to := pcbmodel.Point{100, 0}
	left := []pcbmodel.Point{{10, 80}}
	right := []pcbmodel.Point{{90, 10}}
	sites := orderViaSites(from, to, left, right)
	if len(sites) != 2 {
		t.Fatalf("site merge lost entries: %+v", sites)
	}
	if sites[0] != right[0] {
		t.Fatalf("shortest combined path not first: %+v", sites)
	}
	if sites[1] != left[0] {
		t.Fatalf("start-pad site not merged: %+v", sites)
	}
}

// A direct route already satisfies the demand, so the factory must not spend
// its bounded budget enumerating two-via detours. Those are regenerated against
// a later selected set if the direct route becomes blocked.
// A multilayer direct route must keep one bounded via alternative so the joint
// search can swap an earlier route instead of enumerating demand order.
func TestMultilayerDirectRouteKeepsViaAlternative(t *testing.T) {
	board := directRouteBoard()
	board.Stackup.Copper = []pcbmodel.Layer{
		{ID: 1, Name: "TOP", Role: "signal"},
		{ID: 15, Name: "IN1", Role: "plane", PlaneNet: "A"},
		{ID: 2, Name: "BOTTOM", Role: "signal"},
	}
	req := RoutingRequest{Step: 10, MaxDetour: 100, MaxStates: 1_000_000}
	demand := Demand{ID: "D1", Net: "A", From: "U1.1", To: "J1.1", Width: 4, Layers: []int{1, 2}, MaxVias: 2}
	candidates, _, reason, err := routeCandidates(context.Background(), board, req, demand, nil, 1_000_000, nil)
	if err != nil {
		t.Fatal(err)
	}
	if reason != "" || len(candidates) < 2 {
		t.Fatalf("multilayer direct route kept no alternative: reason=%q candidates=%d", reason, len(candidates))
	}
	if len(candidates[0].Vias) != 0 {
		t.Fatalf("direct route is not first: %+v", candidates[0].Vias)
	}
	foundVia := false
	for _, candidate := range candidates[1:] {
		if len(candidate.Vias) > 0 {
			foundVia = true
		}
	}
	if !foundVia {
		t.Fatalf("no via alternative among %d candidates", len(candidates))
	}
}

func TestRouteCandidatesDefersViaPlansWhenDirectRouteExists(t *testing.T) {
	board := directRouteBoard()
	req := RoutingRequest{Step: 10, MaxDetour: 30, MaxStates: 1_000_000}
	demand := Demand{ID: "D1", Net: "A", From: "U1.1", To: "J1.1", Width: 4, Layers: []int{1, 2}, MaxVias: 2}
	candidates, used, reason, err := routeCandidates(context.Background(), board, req, demand, nil, 1_000_000, nil)
	if err != nil {
		t.Fatal(err)
	}
	if reason != "" || len(candidates) == 0 {
		t.Fatalf("direct route candidates: reason=%q candidates=%d used=%d", reason, len(candidates), used)
	}
	for _, candidate := range candidates {
		if len(candidate.Vias) != 0 {
			t.Fatalf("direct route present but factory still enumerated a via plan: %+v", candidate.Vias)
		}
	}
}

func TestSegmentClearSnapshotIndexMatchesLinear(t *testing.T) {
	board := pcbmodel.Board{
		Outline: pcbmodel.Outline{
			Source: "polygon",
			BBox:   pcbmodel.BBox{MinX: 0, MinY: 0, MaxX: 500, MaxY: 400},
			Points: []pcbmodel.Point{{0, 0}, {500, 0}, {500, 400}, {0, 400}},
		},
		Rules: pcbmodel.Rules{
			Source: "fixture", Clearance: 6, TrackTrack: 5, CopperToEdge: 5,
			ViaDiameter: 12, ViaDrill: 6, HoleClearance: 4, HoleToHole: 4,
		},
	}
	for ci := 0; ci < 4; ci++ {
		comp := pcbmodel.Component{Ref: fmt.Sprintf("U%d", ci), Side: 1}
		for pi := 0; pi < 10; pi++ {
			x := 30 + float64(ci)*110 + float64(pi%5)*18
			y := 40 + float64(pi/5)*70 + float64(ci%2)*35
			net := "N2"
			layer := 1
			if pi%5 == 0 {
				net = "N1"
			}
			if pi%7 == 0 {
				layer = 2
			}
			if pi%9 == 0 {
				layer = pcbmodel.LayerMulti
			}
			shape := "rect"
			switch {
			case pi%4 == 0:
				shape = "circle"
			case pi%3 == 0:
				shape = "oval"
			}
			drill := 0.0
			if pi%2 == 0 {
				drill = 4
			}
			comp.Pads = append(comp.Pads, pcbmodel.Pad{
				Number: fmt.Sprintf("%d", pi+1), Net: net, Layer: layer,
				Center: pcbmodel.Point{x, y}, Width: 10 + float64(pi%3)*2,
				Height: 6 + float64(pi%2)*4, Shape: shape,
				Rotation: float64(pi%2) * 30, Drill: drill,
			})
		}
		board.Components = append(board.Components, comp)
	}
	board.Tracks = []pcbmodel.Track{
		{ID: "T1", Net: "N2", Layer: 1, Width: 8, Points: []pcbmodel.Point{{40, 210}, {220, 210}, {300, 260}}},
		{ID: "T2", Net: "N1", Layer: 1, Width: 8, Points: []pcbmodel.Point{{40, 230}, {300, 230}}},
		{ID: "T3", Net: "N2", Layer: 2, Width: 8, Points: []pcbmodel.Point{{40, 150}, {400, 150}}},
	}
	board.Vias = []pcbmodel.Via{
		{ID: "V1", Net: "N2", At: pcbmodel.Point{150, 250}, Diameter: 12, Drill: 6},
		{ID: "V2", Net: "N1", At: pcbmodel.Point{200, 250}, Diameter: 12, Drill: 6},
		{ID: "V3", Net: "N3", At: pcbmodel.Point{360, 120}, Diameter: 12, Drill: 6},
	}
	board.Regions = []pcbmodel.Region{
		{ID: "RG1", Kind: "copper", Net: "N2", Layer: 1, Points: []pcbmodel.Point{{250, 20}, {340, 20}, {340, 90}, {250, 90}}},
		{ID: "RG2", Kind: "rule", Net: "", Layer: 1, Rules: []string{"no-wires", "copper-edge"}, Points: []pcbmodel.Point{{410, 280}, {470, 280}, {470, 360}, {410, 360}}},
	}
	d := Demand{ID: "D1", Net: "N1", Width: 8, Layers: []int{1}, MaxVias: 2}
	selected := []pcbrouting.JointCandidate{
		{
			DemandID: "S1",
			Routes: []pcbrouting.LayerRoute{
				{ID: "S1R1", Net: "N2", Layer: 1, Width: 8, Points: []pcbmodel.Point{{20, 320}, {480, 320}}},
				{ID: "S1R2", Net: "N2", Layer: 2, Width: 8, Points: []pcbmodel.Point{{20, 100}, {480, 100}}},
			},
			Vias: []pcbrouting.RouteVia{{ID: "SV1", Net: "N2", At: pcbmodel.Point{90, 320}, Diameter: 12, Drill: 6, From: 1, To: 2}},
		},
		{
			DemandID: "S2",
			Routes: []pcbrouting.LayerRoute{
				{ID: "S2R1", Net: "N1", Layer: 1, Width: 8, Points: []pcbmodel.Point{{20, 340}, {480, 340}}},
			},
			Vias: []pcbrouting.RouteVia{{ID: "SV2", Net: "N2", At: pcbmodel.Point{420, 320}, Diameter: 12, Drill: 6, From: 1, To: 2}},
		},
	}
	base := buildSegmentClearBase(board, d, 1)
	if base.index == nil || len(base.index.grid.boxes) < segmentClearIndexMinItems {
		t.Fatalf("expected spatial index for many obstacles, got %+v", base.index)
	}
	linear := base.clearLinearObserved(selected, func(Conflict) {})
	rt := base.newRuntime(buildSegmentClearReservation(base, selected))
	indexed := rt.clear
	clearCount, blockedCount := 0, 0
	for gx := 0; gx < 48; gx++ {
		for gy := 0; gy < 38; gy++ {
			a := pcbmodel.Point{float64(gx)*10 + 2.5, float64(gy)*10 + 1.5}
			z := pcbmodel.Point{a[0] + 17, a[1] + 13}
			want := linear(a, z)
			got := indexed(a, z)
			if want != got {
				t.Fatalf("indexed clear mismatch at %v-%v: got %v want %v", a, z, got, want)
			}
			if want {
				clearCount++
			} else {
				blockedCount++
			}
		}
	}
	if clearCount == 0 || blockedCount == 0 {
		t.Fatalf("fixture did not cover clear(%d)/blocked(%d)", clearCount, blockedCount)
	}
	if rt.baseQuery.grid == nil || rt.baseQuery.queries == 0 || rt.baseQuery.candidates == 0 {
		t.Fatalf("spatial index was not exercised: %+v", rt.baseQuery)
	}
	if rt.baseQuery.candidates >= rt.baseQuery.queries*len(base.index.grid.boxes) {
		t.Fatalf("spatial index did not filter: candidates=%d queries=%d items=%d",
			rt.baseQuery.candidates, rt.baseQuery.queries, len(base.index.grid.boxes))
	}
	// Static snapshot and selected reservations are separate: the same base
	// combined with a different selected set must change only reservation checks.
	empty := base.clearFast(nil)
	withSel := base.clearFast(buildSegmentClearReservation(base, selected))
	found := false
	for x := 25.0; x < 470; x += 5 {
		a, z := pcbmodel.Point{x, 320}, pcbmodel.Point{x + 1, 320}
		if empty(a, z) && !withSel(a, z) {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("selected route reservation did not affect clear result on shared static base")
	}
	// Unbounded region obstacles have no contour box and must always be checked.
	unbounded := board
	unbounded.Regions = append(append([]pcbmodel.Region(nil), board.Regions...), pcbmodel.Region{
		ID: "RU", Kind: "rule", Layer: 1, Rules: []string{"no-wires"},
	})
	baseU := buildSegmentClearBase(unbounded, d, 1)
	if baseU.index == nil || baseU.index.grid == nil || len(baseU.index.grid.always) == 0 {
		t.Fatalf("unbounded region missing from always list: %+v", baseU.index)
	}
	if baseU.clearFast(nil)(pcbmodel.Point{200, 200}, pcbmodel.Point{210, 210}) {
		t.Fatal("unbounded no-wires region was skipped by spatial index")
	}
}

func TestSegmentClearReservationIndexMatchesLinear(t *testing.T) {
	board := pcbmodel.Board{
		Outline: pcbmodel.Outline{
			Source: "polygon",
			BBox:   pcbmodel.BBox{MinX: 0, MinY: 0, MaxX: 600, MaxY: 400},
			Points: []pcbmodel.Point{{0, 0}, {600, 0}, {600, 400}, {0, 400}},
		},
		Rules: pcbmodel.Rules{
			Source: "fixture", Clearance: 6, TrackTrack: 5, CopperToEdge: 5,
			ViaDiameter: 12, ViaDrill: 6, HoleClearance: 4, HoleToHole: 4,
		},
	}
	d := Demand{ID: "D1", Net: "N1", Width: 8, Layers: []int{1}, MaxVias: 2}
	points := make([]pcbmodel.Point, 0, 26)
	for i := 0; i < 25; i++ {
		points = append(points, pcbmodel.Point{40 + float64(i)*20, 120 + float64(i%2)*60})
	}
	selected := []pcbrouting.JointCandidate{{
		DemandID: "S1",
		Routes: []pcbrouting.LayerRoute{{
			ID: "S1R1", Net: "N2", Layer: 1, Width: 8, Points: points,
		}},
		Vias: []pcbrouting.RouteVia{
			{ID: "SV1", Net: "N2", At: pcbmodel.Point{120, 260}, Diameter: 12, Drill: 6, From: 1, To: 2},
			{ID: "SV2", Net: "N2", At: pcbmodel.Point{300, 260}, Diameter: 12, Drill: 6, From: 1, To: 2},
		},
	}}
	base := buildSegmentClearBase(board, d, 1)
	res := buildSegmentClearReservation(base, selected)
	if res.index == nil || res.index.grid == nil || len(res.index.grid.boxes) < segmentClearReservationIndexMinItems {
		t.Fatalf("reservation spatial index not built: %+v", res.index)
	}
	indexedRT := base.newRuntime(res)
	linearRes := *res
	linearRes.index = nil
	linearRT := base.newRuntime(&linearRes)
	clearCount, blockedCount := 0, 0
	for gx := 0; gx < 58; gx++ {
		for gy := 0; gy < 38; gy++ {
			a := pcbmodel.Point{float64(gx)*10 + 3.5, float64(gy)*10 + 2.5}
			z := pcbmodel.Point{a[0] + 21, a[1] + 14}
			want := linearRT.clear(a, z)
			got := indexedRT.clear(a, z)
			if want != got {
				t.Fatalf("reservation indexed clear mismatch at %v-%v: got %v want %v", a, z, got, want)
			}
			if want {
				clearCount++
			} else {
				blockedCount++
			}
		}
	}
	if clearCount == 0 || blockedCount == 0 {
		t.Fatalf("reservation fixture covered clear(%d)/blocked(%d)", clearCount, blockedCount)
	}
	if indexedRT.resQuery.grid == nil || indexedRT.resQuery.queries == 0 || indexedRT.resQuery.candidates == 0 {
		t.Fatalf("reservation index was not exercised: %+v", indexedRT.resQuery)
	}
	if indexedRT.resQuery.candidates >= indexedRT.resQuery.queries*len(res.index.grid.boxes) {
		t.Fatalf("reservation index did not filter: candidates=%d queries=%d items=%d",
			indexedRT.resQuery.candidates, indexedRT.resQuery.queries, len(res.index.grid.boxes))
	}
}

func TestCompiledOutlineMatchesOriginal(t *testing.T) {
	rect := pcbmodel.Outline{
		Source: "polygon",
		BBox:   pcbmodel.BBox{MinX: 0, MinY: 0, MaxX: 100, MaxY: 60},
		Points: []pcbmodel.Point{{0, 0}, {100, 0}, {100, 60}, {0, 60}},
	}
	bboxOnly := pcbmodel.Outline{
		Source: "bbox",
		BBox:   pcbmodel.BBox{MinX: 0, MinY: 0, MaxX: 100, MaxY: 60},
	}
	bboxRectPoints := pcbmodel.Outline{
		Source: "bbox",
		BBox:   pcbmodel.BBox{MinX: 0, MinY: 0, MaxX: 100, MaxY: 60},
		Points: []pcbmodel.Point{{0, 60}, {100, 60}, {100, 0}, {0, 0}},
	}
	concave := pcbmodel.Outline{
		Source: "polygon",
		BBox:   pcbmodel.BBox{MinX: 0, MinY: 0, MaxX: 100, MaxY: 100},
		Points: []pcbmodel.Point{{0, 0}, {100, 0}, {100, 40}, {40, 40}, {40, 100}, {0, 100}},
	}
	singlePoint := pcbmodel.Outline{
		Source: "bbox",
		BBox:   pcbmodel.BBox{MinX: 0, MinY: 0, MaxX: 100, MaxY: 60},
		Points: []pcbmodel.Point{{50, 30}},
	}
	outlines := []pcbmodel.Outline{rect, bboxOnly, bboxRectPoints, concave, singlePoint}
	for oi, outline := range outlines {
		compiled := compileOutline(outline)
		for _, p := range []pcbmodel.Point{{0, 0}, {50, 30}, {100, 60}, {40, 40}, {20, 80}, {-1, 30}, {110, 20}} {
			if got, want := compiled.containsPoint(p), outline.Contains(p); got != want {
				t.Fatalf("outline %d contains(%v) = %v, want %v", oi, p, got, want)
			}
			gotDist := compiled.distanceToBoundary(p)
			wantDist := distanceToOutline(outline, p)
			if math.IsInf(gotDist, 1) != math.IsInf(wantDist, 1) || (!math.IsInf(wantDist, 1) && math.Abs(gotDist-wantDist) > 1e-7) {
				t.Fatalf("outline %d distance(%v) = %v, want %v", oi, p, gotDist, wantDist)
			}
		}
		segments := [][2]pcbmodel.Point{
			{{10, 10}, {90, 50}},
			{{50, 30}, {50, 30}},
			{{-10, 30}, {110, 30}},
			{{20, 5}, {80, 5}},
			{{50, 20}, {150, 80}},
			{{45, 35}, {55, 45}},
			{{10, 90}, {90, 90}},
		}
		for _, margin := range []float64{-1, 0, 2, 5, 10} {
			for _, seg := range segments {
				got := compiled.segmentInside(seg[0], seg[1], margin)
				want := segmentInsideOutline(outline, seg[0], seg[1], margin)
				if got != want {
					t.Fatalf("outline %d margin %v segment %v-%v: got %v want %v", oi, margin, seg[0], seg[1], got, want)
				}
			}
		}
	}
	// Verify the rectangle path is actually selected.
	if c := compileOutline(rect); !c.rect || c.rect == false {
		t.Fatal("rectangle outline did not use compiled rect path")
	}
}

func TestCompiledPadGeometryMatchesDistance(t *testing.T) {
	shapes := []string{"rect", "circle", "oval", "roundrect", "custom"}
	rotations := []float64{0, 30, -45, 90}
	for si, shape := range shapes {
		for ri, rotation := range rotations {
			pad := pcbmodel.Pad{
				Number: "1", Net: "A", Layer: 1, Center: pcbmodel.Point{40, 30},
				Width: 18 + float64(si), Height: 10 + float64(ri), Shape: shape,
				Rotation: rotation, CornerRadius: 3,
			}
			geom := compilePadGeometry(pad)
			for gx := -10; gx <= 90; gx += 7 {
				for gy := -10; gy <= 70; gy += 6 {
					a := pcbmodel.Point{float64(gx) + 0.5, float64(gy) + 0.25}
					for _, point := range []pcbmodel.Point{{0, 0}, {40, 30}, {30, 30}, {50, 26}, {60, 40}, {25, 15}} {
						for _, limit := range []float64{0.5, 2.2, 4.7, 8.3} {
							if got, want := geom.pointBelow(point, limit), padPointDistance(pad, point) < limit; got != want {
								t.Fatalf("shape=%s rot=%v point=%v limit=%v: below=%v want=%v dist=%v",
									shape, rotation, point, limit, got, want, padPointDistance(pad, point))
							}
						}
					}
					for _, d := range [][2]float64{{0, 0}, {5, 3}, {-7, 11}, {13, -4}} {
						z := pcbmodel.Point{a[0] + d[0], a[1] + d[1]}
						for _, limit := range []float64{0.5, 2.2, 5.7, 9.3} {
							want := padSegmentDistance(pad, a, z) < limit
							got := geom.segmentBelow(a, z, limit)
							if got != want {
								t.Fatalf("shape=%s rot=%v a=%v z=%v limit=%v: below=%v want=%v dist=%v",
									shape, rotation, a, z, limit, got, want, padSegmentDistance(pad, a, z))
							}
						}
					}
				}
			}
		}
	}
}

func TestSquaredDistanceBelowMatchesDistance(t *testing.T) {
	segments := [][4]pcbmodel.Point{
		{{0, 0}, {0, 0}, {0, 0}, {0, 0}},
		{{5, 3}, {5, 3}, {10, 20}, {13, 25}},
		{{-4, 2}, {15, 11}, {3, -9}, {12, 14}},
		{{0, 0}, {30, 0}, {10, 5}, {10, -5}},
		{{0, 0}, {20, 0}, {10, 0}, {30, 0}},
	}
	for _, s := range segments {
		a, b, c, d := s[0], s[1], s[2], s[3]
		for _, limit := range []float64{0.3, 1.7, 4.9, 11.2} {
			if got, want := segmentDistanceBelow(a, b, c, d, limit), segmentDistance(a, b, c, d) < limit; got != want {
				t.Fatalf("segment below %v-%v %v-%v limit %v: got %v want %v dist=%v",
					a, b, c, d, limit, got, want, segmentDistance(a, b, c, d))
			}
		}
		for _, p := range []pcbmodel.Point{{5, 3}, {0, 0}, {-8, 10}, {100, -20}} {
			for _, limit := range []float64{0.3, 2.1, 7.4} {
				if got, want := pointSegmentDistanceBelow(p, a, b, limit), pointSegmentDistance(p, a, b) < limit; got != want {
					t.Fatalf("point below %v %v-%v limit %v: got %v want %v dist=%v",
						p, a, b, limit, got, want, pointSegmentDistance(p, a, b))
				}
			}
		}
	}
}

func TestPointSegmentDistanceSquaredFastPathsMatchGeneric(t *testing.T) {
	segments := [][4]pcbmodel.Point{
		{{5, 3}, {5, 3}, {15, 3}, {15, 3}},
		{{0, 0}, {30, 0}, {10, 5}, {10, -5}},
		{{0, 0}, {20, 0}, {10, 0}, {30, 0}},
		{{0, 0}, {0, 40}, {-5, 10}, {5, 10}},
		{{0, 0}, {20, 20}, {5, 15}, {15, 5}},
		{{10, 30}, {30, 10}, {10, 10}, {20, 20}},
		{{-5, -5}, {-25, 5}, {0, 0}, {14, 9}},
	}
	check := func(p, a, b pcbmodel.Point) {
		t.Helper()
		got := pointSegmentDistanceSquared(p, a, b)
		want := pointSegmentDistance(p, a, b)
		if math.Abs(math.Sqrt(got)-want) > 1e-9 {
			t.Fatalf("squared distance %v to %v-%v = %v (sqrt %v), want %v", p, a, b, got, math.Sqrt(got), want)
		}
		for _, limit := range []float64{0.3, 2.5, 7.5, 25} {
			if below, ref := pointSegmentDistanceBelow(p, a, b, limit), (want < limit); below != ref {
				t.Fatalf("below %v %v-%v limit %v = %v, want %v (dist %v)", p, a, b, limit, below, ref, want)
			}
		}
	}
	for _, s := range segments {
		a, b, c, d := s[0], s[1], s[2], s[3]
		check(a, c, d)
		check(b, c, d)
		for _, p := range []pcbmodel.Point{{0, 0}, {5, 5}, {-10, 7}, {30, 30}, {12, 18}} {
			check(p, c, d)
			check(p, a, b)
		}
	}
	rng := rand.New(rand.NewSource(19))
	for i := 0; i < 500; i++ {
		a := pcbmodel.Point{rng.Float64()*80 - 40, rng.Float64()*80 - 40}
		b := a
		switch i % 4 {
		case 0:
			b[0] += float64(rng.Intn(60)+1) * 5
		case 1:
			b[1] += float64(rng.Intn(60)+1) * 5
		case 2:
			step := float64(rng.Intn(30)+1) * 5
			if rng.Intn(2) == 0 {
				step = -step
			}
			b[0] += step
			b[1] += step
		default:
			b[0] += rng.Float64()*60 - 30
			b[1] += rng.Float64()*60 - 30
		}
		p := pcbmodel.Point{rng.Float64()*140 - 70, rng.Float64()*140 - 70}
		check(p, a, b)
	}
}

func TestViaClearCheckerMatchesViaClear(t *testing.T) {
	board := pcbmodel.Board{
		Outline: pcbmodel.Outline{
			Source: "polygon",
			BBox:   pcbmodel.BBox{MinX: 0, MinY: 0, MaxX: 240, MaxY: 180},
			Points: []pcbmodel.Point{{0, 0}, {240, 0}, {240, 180}, {0, 180}},
		},
		Rules: pcbmodel.Rules{
			Source: "fixture", Clearance: 6, TrackTrack: 5, CopperToEdge: 5,
			ViaDiameter: 12, ViaDrill: 6, HoleClearance: 4, HoleToHole: 4,
		},
		Components: []pcbmodel.Component{
			{Ref: "U1", Side: 1, Pads: []pcbmodel.Pad{
				{Number: "1", Net: "N1", Layer: 1, Center: pcbmodel.Point{30, 40}, Width: 14, Height: 10, Shape: "rect"},
				{Number: "2", Net: "N2", Layer: 1, Center: pcbmodel.Point{70, 40}, Width: 12, Height: 12, Shape: "circle", Drill: 6},
				{Number: "3", Net: "N2", Layer: 1, Center: pcbmodel.Point{110, 40}, Width: 16, Height: 8, Shape: "oval", Rotation: 30},
				{Number: "4", Net: "N2", Layer: 1, Center: pcbmodel.Point{150, 40}, Width: 14, Height: 10, Shape: "roundrect", CornerRadius: 3, Rotation: -20, Drill: 5},
				{Number: "5", Net: "N1", Layer: 1, Center: pcbmodel.Point{190, 40}, Width: 10, Height: 10, Shape: "rect", Drill: 5},
			}},
		},
		Tracks: []pcbmodel.Track{
			{ID: "T1", Net: "N2", Layer: 1, Width: 8, Points: []pcbmodel.Point{{20, 100}, {100, 110}, {180, 95}}},
			{ID: "T2", Net: "N1", Layer: 1, Width: 8, Points: []pcbmodel.Point{{20, 130}, {200, 130}}},
		},
		Vias: []pcbmodel.Via{
			{ID: "V1", Net: "N2", At: pcbmodel.Point{60, 80}, Diameter: 12, Drill: 6},
			{ID: "V2", Net: "N1", At: pcbmodel.Point{120, 80}, Diameter: 12, Drill: 6},
			{ID: "V3", Net: "N2", At: pcbmodel.Point{170, 140}, Diameter: 10, Drill: 5},
		},
		Regions: []pcbmodel.Region{
			{ID: "RG1", Kind: "copper", Net: "N2", Layer: 1, Points: []pcbmodel.Point{{200, 70}, {230, 70}, {230, 100}, {200, 100}}},
			{ID: "RG2", Kind: "rule", Layer: 1, Rules: []string{"no-vias", "copper-edge"}, Points: []pcbmodel.Point{{10, 150}, {80, 150}, {80, 170}, {10, 170}}},
			{ID: "RG3", Kind: "copper", Net: "N1", Layer: 1, Points: []pcbmodel.Point{{100, 140}, {130, 140}, {130, 165}, {100, 165}}},
		},
	}
	d := Demand{ID: "D", Net: "N1", Width: 8, Layers: []int{1, 2}, MaxVias: 2}
	checker := newViaClearChecker(board, d)
	clears, blocks := 0, 0
	for x := -5; x <= 245; x += 7 {
		for y := -5; y <= 185; y += 6 {
			p := pcbmodel.Point{float64(x) + 0.25, float64(y) + 0.5}
			want := viaClear(board, d, p, nil, nil)
			got := checker.clear(p)
			if got != want {
				t.Fatalf("via checker mismatch at %v: got %v want %v", p, got, want)
			}
			if want {
				clears++
			} else {
				blocks++
			}
		}
	}
	if clears == 0 || blocks == 0 {
		t.Fatalf("via checker fixture coverage clear=%d blocked=%d", clears, blocks)
	}
	// A blocked region without contour geometry blocks every point.
	unbounded := board
	unbounded.Regions = append(append([]pcbmodel.Region(nil), board.Regions...), pcbmodel.Region{
		ID: "RU", Kind: "rule", Layer: 1, Rules: []string{"no-vias"},
	})
	uchecker := newViaClearChecker(unbounded, d)
	if uchecker.clear(pcbmodel.Point{50, 50}) {
		t.Fatal("unbounded blocked region was skipped by via checker")
	}
}

func TestSegmentRectDistanceBelowMatchesGeneric(t *testing.T) {
	rects := [][4]float64{{0, 0, 20, 10}, {-5, -3, 15, 25}, {10, 10, 40, 18}}
	segments := [][4]pcbmodel.Point{
		{{-10, 5}, {30, 5}},
		{{-10, -10}, {30, 20}},
		{{5, 5}, {12, 8}},
		{{20, 12}, {22, 9}},
		{{-8, 30}, {50, -10}},
		{{25, 2}, {25, 14}},
		{{0, 0}, {20, 10}},
		{{-15, 2}, {-12, 2}},
	}
	for _, r := range rects {
		x0, y0, x1, y1 := r[0], r[1], r[2], r[3]
		edges := [][2]pcbmodel.Point{
			{{x0, y0}, {x1, y0}}, {{x1, y0}, {x1, y1}},
			{{x1, y1}, {x0, y1}}, {{x0, y1}, {x0, y0}},
		}
		for _, seg := range segments {
			a, b := seg[0], seg[1]
			for _, limit := range []float64{0.25, 1.7, 4.2, 9.8} {
				want := pointInRect(a, x0, y0, x1, y1) || pointInRect(b, x0, y0, x1, y1)
				if !want {
					for _, e := range edges {
						if segmentDistanceBelow(a, b, e[0], e[1], limit) {
							want = true
							break
						}
					}
				}
				if got := segmentRectDistanceBelow(a, b, x0, y0, x1, y1, limit); got != want {
					t.Fatalf("rect %v segment %v-%v limit %v: got %v want %v", r, a, b, limit, got, want)
				}
			}
		}
	}
}
