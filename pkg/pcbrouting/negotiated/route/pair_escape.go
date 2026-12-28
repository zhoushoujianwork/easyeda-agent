package route

import (
	"math"
	"math/bits"
	"time"
)

// EscapePair 在一次性网格中预留首孔，再尝试让两条引线同时到达各自的首孔。
// 预留成功但引线失败时保留原预留，调用方仍可用原协商算法。
func EscapePair(p *Problem, variant int, deadline time.Time) ([]Fanout, bool) {
	var source [2]int
	sites, ok := reservePairVias(p, variant, &source)
	if !ok {
		return nil, false
	}
	if !deadline.IsZero() && !time.Now().Before(deadline) {
		return nil, true
	}
	// 只求焊盘到首孔的同层段，禁止中途换层。
	local := *p
	local.Nets = make([]NetIn, 2)
	for i, c := range sites {
		n := p.Nets[i]
		pad := n.Pads[source[i]]
		if pad.Key == "" || pad.Key == n.Pads[1-source[i]].Key {
			return nil, true
		}
		mask := pad.Masks[0]
		layer := bits.TrailingZeros8(mask)
		if p.St[layer][c] != int16(i+1) {
			return nil, true
		}
		end := PadCells{Virtual: true, Cells: []int32{c}, Masks: []uint8{mask}}
		local.Nets[i] = NetIn{Name: n.Name, Pads: []PadCells{pad, end}}
	}
	cropEscape(&local)
	if blocked := BlockedPairs(&local); blocked[0] || blocked[1] {
		return nil, true
	}
	if !deadline.IsZero() && !time.Now().Before(deadline) {
		return nil, true
	}
	outs, st := Solve(&local, Options{Iters: 5, RipRounds: 2, Margin: 12, Deadline: deadline})
	if st.Unrouted != 0 {
		return nil, true
	}
	fans := make([]Fanout, 2)
	for i, plan := range ToPlan(&local, outs) {
		if len(plan.Lines) == 0 {
			return nil, true
		}
		pad := local.Nets[i].Pads[0]
		x, y := p.XY(sites[i])
		f := Fanout{Net: plan.Net, Pad: pad.Key, Layer: plan.Lines[0].Layer, Via: [2]float64{x, y}}
		if math.Hypot(plan.Lines[0].X1-x, plan.Lines[0].Y1-y) > 1e-6 {
			return nil, true
		}
		f.Pts = append(f.Pts, f.Via)
		for _, l := range plan.Lines {
			f.Pts = append(f.Pts, [2]float64{l.X2, l.Y2})
		}
		fans[i] = f
	}
	return fans, true
}

// cropEscape 只为引线附近的区域分配方向搜索状态。网格编号需重新映射，
// 原问题的障碍、焊盘坐标和焊盘栅格均保持不变。
func cropEscape(p *Problem) {
	x0, y0, x1, y1 := p.NX, p.NY, 0, 0
	for _, n := range p.Nets {
		for _, pad := range n.Pads {
			for _, c := range pad.Cells {
				x, y := int(c)%p.NX, int(c)/p.NX
				x0, y0 = min(x0, x), min(y0, y)
				x1, y1 = max(x1, x), max(y1, y)
			}
		}
	}
	const border = 24
	x0, y0 = max(0, x0-border), max(0, y0-border)
	x1, y1 = min(p.NX-1, x1+border), min(p.NY-1, y1+border)
	w, h := x1-x0+1, y1-y0+1
	for l, src := range p.St {
		dst := make([]int16, w*h)
		for y := 0; y < h; y++ {
			pos := (y+y0)*p.NX + x0
			copy(dst[y*w:(y+1)*w], src[pos:pos+w])
		}
		p.St[l] = dst
	}
	p.Sv = make([]int16, w*h)
	for i := range p.Sv {
		p.Sv[i] = -1
	}
	for _, n := range p.Nets {
		for j, pad := range n.Pads {
			cells := make([]int32, len(pad.Cells))
			for k, c := range pad.Cells {
				cells[k] = int32((int(c)/p.NX-y0)*w + int(c)%p.NX - x0)
			}
			n.Pads[j].Cells = cells
		}
	}
	p.X0, p.Y0 = p.XY(int32(y0*p.NX + x0))
	p.NX, p.NY = w, h
}
