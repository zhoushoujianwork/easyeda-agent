package route

import (
	"slices"
	"testing"
)

func capacityGrid(w int) *Problem {
	p := &Problem{NX: w, NY: 1, Rules: Rules{Grid: 1, ViaD: 2, Clr: 1}, Sv: make([]int16, w)}
	for i := range p.St {
		p.St[i] = make([]int16, w)
	}
	for i := range p.Sv {
		p.Sv[i] = -1
	}
	for _, name := range []string{"A", "B", "C"} {
		p.Nets = append(p.Nets, NetIn{Name: name, Pads: []PadCells{
			{Cells: []int32{0}, Masks: []uint8{1}},
			{Cells: []int32{int32(w - 1)}, Masks: []uint8{2}},
		}})
	}
	return p
}

func TestViaConflict(t *testing.T) {
	p := capacityGrid(10)
	for _, i := range []int{1, 2, 7, 8} {
		p.Sv[i] = 0
	}
	// Every pair can escape, but the three nets compete for two openings.
	p.Nets[2].Pads = append(p.Nets[2].Pads, p.Nets[2].Pads[1])
	names, k := ViaConflict(p)
	if !slices.Equal(names, []string{"A", "B", "C"}) || k != 2 {
		t.Fatal(names, k)
	}
	p.Sv[4] = 0
	if names, _ := ViaConflict(p); len(names) != 0 {
		t.Fatal("exact spacing is legal", names)
	}
	p.Sv[4] = -1
	p.Nets[2].Pads[2].Masks = []uint8{3}
	if names, _ := ViaConflict(p); len(names) != 0 {
		t.Fatal("reachable plated pad", names)
	}
}

func TestViaConflictConservative(t *testing.T) {
	for _, edit := range []func(*NetIn){
		func(n *NetIn) { n.Join = true },
		func(n *NetIn) { n.Fan = []Fanout{{}} },
		func(n *NetIn) { n.Pads[0].Virtual = true },
		func(n *NetIn) { n.Pads[0].Masks[0] = 2 },
	} {
		p := capacityGrid(10)
		p.Sv[1], p.Sv[7] = 0, 0
		edit(&p.Nets[0])
		if names, _ := ViaConflict(p); len(names) != 0 {
			t.Fatal(names)
		}
	}
	p := capacityGrid(20000)
	p.Sv[1], p.Sv[19998] = 0, 0
	if names, _ := ViaConflict(p); len(names) != 0 {
		t.Fatal("truncated flood", names)
	}
}

// Compare every nonempty subset of nine sites against exact packing on a line.
func TestViaConflictNeverRejectsFeasible(t *testing.T) {
	for mask := 1; mask < 1<<9; mask++ {
		p := capacityGrid(9)
		count, last := 0, -3
		for i := range p.Sv {
			if mask&(1<<i) != 0 {
				p.Sv[i] = 0
				if i-last >= 3 {
					last = i
					count++
				}
			}
		}
		if names, cap := ViaConflict(p); len(names) > 0 && (cap < count || cap >= len(names)) {
			t.Fatalf("mask %09b: %v cap %d exact %d", mask, names, cap, count)
		}
	}
}

// Different owners may see different openings. For every assignment of
// six sites to a net or to all nets, retain any feasible three-way choice.
func TestViaConflictOwners(t *testing.T) {
	sites := []int{0, 2, 4, 10, 12, 24}
	for code := 0; code < 1<<(2*len(sites)); code++ {
		p := capacityGrid(25)
		p.NX, p.NY = 5, 5
		var choices [3][]int
		for i, c := range sites {
			owner := (code >> (2 * i)) & 3
			p.Sv[c] = int16(owner)
			for j := range choices {
				if owner == 0 || owner == j+1 {
					choices[j] = append(choices[j], c)
				}
			}
		}
		names, _ := ViaConflict(p)
		if len(names) == 0 {
			continue
		}
		spaced := func(a, b int) bool { dx, dy := a%5-b%5, a/5-b/5; return dx*dx+dy*dy >= 9 }
		for _, a := range choices[0] {
			for _, b := range choices[1] {
				for _, c := range choices[2] {
					if spaced(a, b) && spaced(b, c) && spaced(c, a) {
						t.Fatalf("owners %d rejected %v despite %d %d %d", code, names, a, b, c)
					}
				}
			}
		}
	}
}
