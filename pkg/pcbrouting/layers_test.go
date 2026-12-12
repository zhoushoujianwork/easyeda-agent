package pcbrouting

import (
	"context"
	"math"
	"testing"
)

// wallClear blocks layer 1 with a full-height wall at x in [45,55]; layer 2 is
// free except where blocked2 says so.
func wallClear(blocked2 func(a, z Point) bool) LayerSegmentClear {
	return func(layer int, a, z Point) bool {
		if layer == 1 {
			lo, hi := math.Min(a[0], z[0]), math.Max(a[0], z[0])
			return hi < 45 || lo > 55
		}
		return blocked2 == nil || !blocked2(a, z)
	}
}

func layerRequest() LayerRequest {
	return LayerRequest{From: Point{0, 0}, To: Point{100, 0}, FromLayers: []int{1}, ToLayers: []int{1}, Layers: []int{1, 2},
		Step: 5, MaxDetour: 30, MaxStates: 200000, MaxVias: 2, ViaCost: 20, ViaSpacing: 10}
}

func TestSolveLayersCrossesWallThroughTwoVias(t *testing.T) {
	r := layerRequest()
	clear := wallClear(nil)
	via := func(p Point) bool { return true }
	res, err := SolveLayers(context.Background(), r, clear, via)
	if err != nil || res.Status != Found {
		t.Fatalf("want found, got %+v err %v", res, err)
	}
	if len(res.Vias) != 2 || len(res.Legs) != 3 || res.Legs[0].Layer != 1 || res.Legs[1].Layer != 2 || res.Legs[2].Layer != 1 {
		t.Fatalf("want TOP→BOTTOM→TOP with two vias, got legs %+v vias %v", res.Legs, res.Vias)
	}
	if res.Vias[0][0] >= 45 || res.Vias[1][0] <= 55 {
		t.Fatalf("vias must sit outside the wall: %v", res.Vias)
	}
	if err := CheckLayers(context.Background(), r, res.Legs, res.Vias, clear, via); err != nil {
		t.Fatalf("independent check: %v", err)
	}
}

func TestSolveLayersPrefersSingleLayer(t *testing.T) {
	r := layerRequest()
	free := func(int, Point, Point) bool { return true }
	res, err := SolveLayers(context.Background(), r, free, func(Point) bool { return true })
	if err != nil || res.Status != Found || len(res.Vias) != 0 || len(res.Legs) != 1 || res.Legs[0].Layer != 1 {
		t.Fatalf("free board must route on TOP with no via: %+v %v", res, err)
	}
}

func TestSolveLayersRespectsViaBudgetAndSites(t *testing.T) {
	r := layerRequest()
	r.MaxVias = 0
	res, err := SolveLayers(context.Background(), r, wallClear(nil), func(Point) bool { return true })
	if err != nil || res.Status != Incomplete || res.Reason != "no-path-within-bounds" {
		t.Fatalf("zero via budget must not cross the wall: %+v %v", res, err)
	}
	r.MaxVias = 2
	res, err = SolveLayers(context.Background(), r, wallClear(nil), func(p Point) bool { return p[0] > 40 && p[0] < 60 })
	if err != nil || res.Status != Incomplete {
		t.Fatalf("via sites only inside the wall must leave no route: %+v %v", res, err)
	}
	// TO is a through-hole pad: one via is enough to finish on BOTTOM.
	r.ToLayers = []int{1, 2}
	res, err = SolveLayers(context.Background(), r, wallClear(nil), func(Point) bool { return true })
	if err != nil || res.Status != Found || len(res.Vias) != 1 || res.Legs[1].Layer != 2 {
		t.Fatalf("through-hole target needs only one via: %+v %v", res, err)
	}
}

func TestCheckLayersRejectsTamperedRoutes(t *testing.T) {
	r := layerRequest()
	clear := wallClear(nil)
	via := func(Point) bool { return true }
	res, err := SolveLayers(context.Background(), r, clear, via)
	if err != nil || res.Status != Found {
		t.Fatalf("setup: %+v %v", res, err)
	}
	clone := func() ([]LayerLeg, []Point) {
		legs := make([]LayerLeg, len(res.Legs))
		for i, l := range res.Legs {
			legs[i] = LayerLeg{Layer: l.Layer, Points: append([]Point(nil), l.Points...)}
		}
		return legs, append([]Point(nil), res.Vias...)
	}
	cases := map[string]func([]LayerLeg, []Point) ([]LayerLeg, []Point){
		"middle leg on TOP crosses wall": func(l []LayerLeg, v []Point) ([]LayerLeg, []Point) { l[1].Layer = 1; return l, v },
		"via dropped":                    func(l []LayerLeg, v []Point) ([]LayerLeg, []Point) { return l, v[:1] },
		"via moved off leg end": func(l []LayerLeg, v []Point) ([]LayerLeg, []Point) {
			v[0] = Point{v[0][0] - 5, v[0][1]}
			return l, v
		},
		"ends on BOTTOM": func(l []LayerLeg, v []Point) ([]LayerLeg, []Point) { l[2].Layer = 2; return l, v },
	}
	for name, mutate := range cases {
		legs, vias := mutate(clone())
		if CheckLayers(context.Background(), r, legs, vias, clear, via) == nil {
			t.Errorf("%s: check must fail", name)
		}
	}
	r2 := r
	r2.MaxVias = 1
	if CheckLayers(context.Background(), r2, res.Legs, res.Vias, clear, via) == nil {
		t.Error("check must enforce the via budget")
	}
	if CheckLayers(context.Background(), r, res.Legs, res.Vias, clear, func(Point) bool { return false }) == nil {
		t.Error("check must re-test via sites")
	}
}

func TestLayerRequestValidate(t *testing.T) {
	bad := []func(*LayerRequest){
		func(r *LayerRequest) { r.Layers = nil },
		func(r *LayerRequest) { r.Layers = []int{1, 1} },
		func(r *LayerRequest) { r.FromLayers = []int{3} },
		func(r *LayerRequest) { r.MaxVias = MaxLayerVias + 1 },
		func(r *LayerRequest) { r.ViaCost = math.NaN() },
	}
	for i, mutate := range bad {
		r := layerRequest()
		mutate(&r)
		if r.Validate() == nil {
			t.Errorf("case %d must be invalid", i)
		}
	}
}
