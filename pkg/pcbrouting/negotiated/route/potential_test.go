package route

import "testing"

func TestStaticPotential(t *testing.T) {
	// 两层各三格。终点在底层右侧，唯一过孔在中间，第三层完全隔离。
	p := &Problem{NX: 3, NY: 1, Sv: []int16{-1, 1, -1}, Nets: []NetIn{{Pads: []PadCells{{}, {Cells: []int32{2}, Masks: []uint8{2}}}}}}
	p.St[0] = []int16{0, 1, 2}
	p.St[1] = []int16{0, 0, 0}
	p.St[2] = []int16{-1, -1, -1}
	s := solver{p: p, n: 3, o: Options{LayerCost: [NL]float64{2, 3, 1}, ViaCost: 10}}
	d := s.potential(0)
	for i, want := range []float32{15, 13, 0, 6, 3, 0, 0, 0, 0} {
		if d[i] != want {
			t.Fatalf("cell %d: got %v, want %v", i, d[i], want)
		}
	}
	p.Sv[1] = 2
	if d := s.potential(0); d[0] != 0 {
		t.Fatalf("crossed foreign via: %v", d)
	}
}
