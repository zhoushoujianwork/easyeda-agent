package pcbsolve

import (
	"math"
	"testing"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbmodel"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting"
)

func planeBoard() pcbmodel.Board {
	board := pcbmodel.Board{
		SchemaVersion: 1, Units: "mil", SemanticHash: "plane-fixture-v1",
		Outline: pcbmodel.Outline{Source: "polygon", BBox: pcbmodel.BBox{MinX: 0, MinY: 0, MaxX: 300, MaxY: 220}, Points: []pcbmodel.Point{{0, 0}, {300, 0}, {300, 220}, {0, 220}}},
		Stackup: pcbmodel.Stackup{Copper: []pcbmodel.Layer{
			{ID: 1, Name: "TOP", Role: "signal"},
			{ID: 15, Name: "IN1", Role: "plane", PlaneNet: "GND"},
			{ID: 2, Name: "BOTTOM", Role: "signal"},
		}},
		Rules: pcbmodel.Rules{Source: "fixture", Clearance: 5, TrackTrack: 5, CopperToEdge: 5, TrackWidthMinimum: 4, ViaDiameter: 16, ViaDrill: 8},
		Regions: []pcbmodel.Region{{
			ID: "plane-gnd", Kind: "copper", Net: "GND", Layer: 15,
			Contours: [][]pcbmodel.Point{{{20, 20}, {280, 20}, {280, 200}, {20, 200}}},
		}},
	}
	return board
}

func TestPlaneViaSitesAreOrderedAndBounded(t *testing.T) {
	board := planeBoard()
	planes := planeRegionsFor(board, "GND")
	if len(planes) != 1 {
		t.Fatalf("plane regions: %+v", planes)
	}
	sites := planeViaSitesForNet(board, "GND", pcbmodel.Point{150, 110}, planes[0], nil, nil, 5)
	if len(sites) != 5 {
		t.Fatalf("expected five sites, got %d", len(sites))
	}
	step := board.Rules.ViaDiameter + board.Rules.Clearance
	if sites[0] != (pcbmodel.Point{150 + step, 110}) {
		t.Fatalf("first site = %v, want +x ring 1", sites[0])
	}
	for _, site := range sites {
		if !planes[0].contains(site) {
			t.Fatalf("site %v outside the island", site)
		}
		// Sites sit on the ring grid: each coordinate offset is an integer
		// multiple of the via+clearance step.
		if math.Mod(math.Abs(site[0]-150), step) > 1e-9 || math.Mod(math.Abs(site[1]-110), step) > 1e-9 {
			t.Fatalf("site %v is not on the ring grid", site)
		}
	}
	if got := planeViaSitesForNet(board, "GND", pcbmodel.Point{150, 110}, planes[0], nil, nil, 0); got != nil {
		t.Fatalf("zero limit must return no sites: %v", got)
	}
}

func TestPlaneStitchesRequireSameNetAndSpan(t *testing.T) {
	board := planeBoard()
	gnd := []pcbrouting.JointCandidate{{DemandID: "d1", Vias: []pcbrouting.RouteVia{
		{ID: "gnd-via", Net: "GND", At: pcbmodel.Point{150, 110}, From: 1, To: 2},
	}}}
	if stitches := planeStitches(board, gnd); len(stitches) != 1 || stitches[0].Layer != 15 || stitches[0].Region != "plane-gnd" {
		t.Fatalf("same-net through via not recorded: %+v", stitches)
	}
	// A via of another net passes through the plane with clearance; it is not a stitch.
	other := []pcbrouting.JointCandidate{{DemandID: "d2", Vias: []pcbrouting.RouteVia{
		{ID: "sig-via", Net: "A", At: pcbmodel.Point{150, 110}, From: 1, To: 2},
	}}}
	if stitches := planeStitches(board, other); len(stitches) != 0 {
		t.Fatalf("other-net via claimed a plane stitch: %+v", stitches)
	}
	// Outside the filled island there is no copper contact.
	outside := []pcbrouting.JointCandidate{{DemandID: "d3", Vias: []pcbrouting.RouteVia{
		{ID: "gnd-via-out", Net: "GND", At: pcbmodel.Point{290, 210}, From: 1, To: 2},
	}}}
	if stitches := planeStitches(board, outside); len(stitches) != 0 {
		t.Fatalf("via outside the island claimed a stitch: %+v", stitches)
	}
}

func TestPlaneStitchesOnlyOnTwoLayerSpans(t *testing.T) {
	board := planeBoard() // three copper layers => modelled vias are through vias
	via := pcbrouting.RouteVia{ID: "v", Net: "GND", At: pcbmodel.Point{150, 110}, From: 1, To: 2}
	if !viaSpansLayer(board, via, 15) {
		t.Fatal("through via should span the inner plane")
	}
	twoLayer := board
	twoLayer.Stackup.Copper = twoLayer.Stackup.Copper[:1]
	if !viaSpansLayer(twoLayer, via, 1) || viaSpansLayer(twoLayer, via, 15) {
		t.Fatal("two-layer via span mapping is wrong")
	}
}
