package route

import "math"

func pairedSplice(p *Problem) bool {
	if len(p.Nets) != 3 || len(p.Nets[0].Fan) != 1 || len(p.Nets[1].Fan) != 1 {
		return false
	}
	for _, in := range p.Nets {
		if len(in.Pads) != 2 || in.Join {
			return false
		}
	}
	return true
}

// 从终点反推固定铜下的最短代价。忽略转角、动态占用和同网孔距，
// 只用于引导 A*，实际落线仍由正向搜索检查。两端不变时可跨轮复用。
func (s *solver) potential(id int) []float32 {
	p, n := s.p, s.n
	d := make([]float32, NL*n)
	for i := range d {
		d[i] = float32(math.Inf(1))
	}
	dst := p.Nets[id].Pads[1]
	s.heap = s.heap[:0]
	relax := func(i int, cost float32) {
		if cost < d[i] {
			d[i] = cost
			s.push(cost, int32(i))
		}
	}
	for j, c := range dst.Cells {
		for l := 0; l < NL; l++ {
			if dst.Masks[j]>>l&1 != 0 {
				relax(l*n+int(c), 0)
			}
		}
	}
	open := func(v int16) bool { return v == 0 || v == int16(id+1) }
	for len(s.heap) > 0 {
		h := s.pop()
		if h.f > d[h.s] {
			continue
		}
		l, c := int(h.s)/n, int(h.s)%n
		x, y := c%p.NX, c/p.NX
		for k, dx := range dx8 {
			a, b := x+dx, y+dy8[k]
			if a < 0 || a >= p.NX || b < 0 || b >= p.NY {
				continue
			}
			j := b*p.NX + a
			if !open(p.St[l][j]) {
				continue
			}
			cost := s.o.LayerCost[l]
			if dx != 0 && dy8[k] != 0 {
				if !open(p.St[l][y*p.NX+a]) || !open(p.St[l][b*p.NX+x]) {
					continue
				}
				cost *= 1.4142
			}
			relax(l*n+j, h.f+float32(cost))
		}
		if open(p.Sv[c]) {
			for m := 0; m < NL; m++ {
				if m != l && open(p.St[m][c]) {
					relax(m*n+c, h.f+float32(s.o.ViaCost))
				}
			}
		}
	}
	// 无穷值不能作为堆的优先级，否则同一格的旧记录无法淘汰。
	for i, v := range d {
		if math.IsInf(float64(v), 1) {
			d[i] = 0
		}
	}
	return d
}
