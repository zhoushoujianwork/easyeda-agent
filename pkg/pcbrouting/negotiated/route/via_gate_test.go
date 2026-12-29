package route

import (
	"slices"
	"testing"
)

// A and B start on the left, with their destinations on the other
// layer. The first via cuts the entire channel to the second one.
func gateGrid(rows int) *Problem {
	p := capacityGrid(20 * rows)
	p.NX, p.NY = 20, rows
	p.Rules.Width = 2 // 3 cells from track centre to via centre
	p.Nets = p.Nets[:2]
	p.Sv[6], p.Sv[14] = 0, 0
	return p
}

func TestViaGate(t *testing.T) {
	p := gateGrid(3)
	if names, _ := ViaConflict(p); len(names) != 0 {
		t.Fatal("spacing alone allows both")
	}
	before := slices.Clone(p.Sv)
	names, k, gate := ViaEscapeConflict(p)
	if !gate || k != 1 || !slices.Equal(names, []string{"A", "B"}) || !slices.Equal(before, p.Sv) {
		t.Fatal(names, k, gate)
	}
	// A centre line exactly three cells away remains legal.
	if names, _, _ := ViaEscapeConflict(gateGrid(4)); len(names) != 0 {
		t.Fatal("legal bypass", names)
	}
	// One source starts on the far side.
	p.Nets[1].Pads[0].Cells = []int32{19}
	if names, _, _ := ViaEscapeConflict(p); len(names) != 0 {
		t.Fatal("independent access", names)
	}
}

func TestReserveAvoidsBlockedAccess(t *testing.T) {
	p := gateGrid(8)
	for i := 20; i < len(p.St[0]); i++ {
		if i%20 != 6 {
			p.St[0][i] = -1
		}
	}
	// A branches off the channel. Its nearest via would block B.
	p.Nets[0].Pads[0] = PadCells{Cells: []int32{66}, Masks: []uint8{1}, X: 6, Y: 3}
	p.Sv[6], p.Sv[146], p.Sv[14] = 1, 1, 2
	if names, _, _ := ViaEscapeConflict(p); len(names) != 0 {
		t.Fatal("alternate site", names)
	}
	got, ok := ReservePairVias(p, 0)
	if !ok || !slices.Equal(got, []int32{146, 14}) {
		t.Fatal(got, ok)
	}
}

func TestViaGatePartialOpening(t *testing.T) {
	p := gateGrid(4)
	// Two sites in one box. The inner site cuts the channel, the outer
	// site leaves a legal bypass. A single blocked sample proves nothing.
	p.Sv[26] = 0
	if names, _, _ := ViaEscapeConflict(p); len(names) != 0 {
		t.Fatal(names)
	}
	p.Sv[6] = -1
	if _, _, gate := ViaEscapeConflict(p); !gate {
		t.Fatal("expected blocked access")
	}
}

func TestViaGateBudget(t *testing.T) {
	p := gateGrid(1)
	needs := []viaDemand{{net: 0, sites: []int32{6, 14}}, {net: 1, sites: []int32{6, 14}}}
	boxes := []viaBox{{6, 6, 0, 0}, {14, 14, 0, 0}}
	for _, tc := range [][2]int{{1, 100}, {96, 2}} {
		budget := tc[0]
		if blockedOpening(p, needs, boxes, &viaFlood{limit: tc[1]}, &budget) {
			t.Fatal("truncated proof", tc)
		}
	}
}

// Independently enumerate both via sites and all legal approaches on
// small channels. Ignore track-track conflicts, as the screen must do.
func TestViaGateExhaustive(t *testing.T) {
	for rows := 1; rows <= 5; rows++ {
		for _, start := range []int{0, 19} {
			p := gateGrid(rows)
			p.Nets[1].Pads[0].Cells = []int32{int32(start)}
			sites := []int{3, 5, 6, 10, 14, 15, 17}
			for i := range sites {
				sites[i] += 20 * (i % rows)
			}
			dist2 := func(a, b int) int { x, y := a%20-b%20, a/20-b/20; return x*x + y*y }
			reaches := func(src, target, via int) bool {
				if dist2(src, via) < 9 {
					return false
				}
				seen := map[int]bool{src: true}
				q := []int{src}
				for h := 0; h < len(q); h++ {
					c := q[h]
					if c == target {
						return true
					}
					for _, d := range []int{-20, 20, -1, 1} {
						a := c + d
						if a >= 0 && a < 20*rows && !seen[a] && dist2(a, c) == 1 && dist2(a, via) >= 9 {
							seen[a] = true
							q = append(q, a)
						}
					}
				}
				return false
			}
			for mask := 1; mask < 1<<len(sites); mask++ {
				for i := range p.Sv {
					p.Sv[i] = -1
				}
				for i, c := range sites {
					if mask&(1<<i) != 0 {
						p.Sv[c] = 0
					}
				}
				if names, _, _ := ViaEscapeConflict(p); len(names) == 0 {
					continue
				}
				for _, a := range sites {
					for _, b := range sites {
						if p.Sv[a] == 0 && p.Sv[b] == 0 && dist2(a, b) >= 9 && reaches(0, a, b) && reaches(start, b, a) {
							t.Fatalf("rows %d start %d sites %b: rejected %d and %d", rows, start, mask, a, b)
						}
					}
				}
			}
		}
	}
}
