package route

import (
	"math"
	"slices"
	"sort"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/board"
)

// ReservePairVias 在一次性试算网格中，为前两条网络预留互不冲突的首孔。
// 仅用于双层板。没有合适的预留位置时，调用方仍可继续常规搜索。
func ReservePairVias(p *Problem, variant int) ([]int32, bool) {
	return reservePairVias(p, variant, new([2]int))
}

func reservePairVias(p *Problem, variant int, source *[2]int) ([]int32, bool) {
	if len(p.Nets) < 2 || variant < 0 || variant > 3 {
		return nil, false
	}
	var choices [2][]int32
	for i := 0; i < 2; i++ {
		n := p.Nets[i]
		if len(n.Pads) != 2 || n.Join || len(n.Fan) != 0 {
			return nil, false
		}
		for j, pad := range n.Pads {
			var sites []int32
			if _, ok := firstViaBox(p, int16(i+1), pad, n.Pads[1-j], &sites); !ok {
				continue
			}
			if len(choices[i]) > 0 && len(sites) >= len(choices[i]) {
				continue
			}
			dist := func(c int32) float64 {
				x, y := p.XY(c)
				return math.Hypot(x-pad.X, y-pad.Y)
			}
			sort.SliceStable(sites, func(a, b int) bool { return dist(sites[a]) < dist(sites[b]) })
			source[i] = j
			choices[i] = sites[:min(len(sites), 1024)]
		}
		if len(choices[i]) == 0 {
			return nil, false
		}
	}
	// 另一个方向从较远的位置尝试，避免最近的两个孔封死同一条通道。
	for i := range choices {
		if variant&(1<<i) != 0 {
			slices.Reverse(choices[i])
		}
	}
	gap := p.Rules.ViaD + p.Rules.Clr
	var selected []int32
	best := math.MaxInt
	for i, a := range choices[0] {
		if i >= best {
			break
		}
		x, y := p.XY(a)
		for j, b := range choices[1] {
			if i+j >= best {
				break
			}
			u, v := p.XY(b)
			if math.Hypot(x-u, y-v) >= gap {
				selected = []int32{a, b}
				best = i + j
				break
			}
		}
	}
	if len(selected) == 0 {
		return nil, false
	}
	trackGap := p.Rules.ViaD/2 + p.Rules.Width/2 + p.Rules.Clr
	r := int(math.Ceil(max(gap, trackGap) / p.Rules.Grid))
	for i, c := range selected {
		x, y := int(c)%p.NX, int(c)/p.NX
		for row := max(0, y-r); row <= min(p.NY-1, y+r); row++ {
			for col := max(0, x-r); col <= min(p.NX-1, x+r); col++ {
				d := math.Hypot(float64(row-y), float64(col-x)) * p.Rules.Grid
				idx := row*p.NX + col
				if d < gap {
					put(p.Sv, idx, int16(i+1))
				}
				if d < trackGap {
					for l := range p.St {
						put(p.St[l], idx, int16(i+1))
					}
				}
			}
		}
	}
	return selected, true
}

// GuideTracks 标记旧线路径附近的栅格，仅改变搜索代价，不改变障碍和间距。
func GuideTracks(p *Problem, segs []board.Seg, name string) {
	var guide [NL][]bool
	for _, s := range segs {
		if s.Net != name || s.Layer < 0 || s.Layer >= NL {
			continue
		}
		if guide[s.Layer] == nil {
			guide[s.Layer] = make([]bool, p.NX*p.NY)
		}
		steps := max(1, int(math.Ceil(math.Hypot(s.X2-s.X1, s.Y2-s.Y1)/p.Rules.Grid)))
		if steps > p.NX+p.NY {
			continue
		}
		for k := 0; k <= steps; k++ {
			f := float64(k) / float64(steps)
			c := p.Cell(s.X1+f*(s.X2-s.X1), s.Y1+f*(s.Y2-s.Y1))
			if c >= 0 && int(c) < len(guide[s.Layer]) {
				guide[s.Layer][c] = true
			}
		}
	}
	for i, n := range p.Nets {
		if n.Name == name {
			p.Nets[i].guide = guide
		}
	}
}
