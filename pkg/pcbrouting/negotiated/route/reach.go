package route

// BlockedPairs identifies two-pad nets that cannot cross the fixed copper.
// Four-neighbour reach is sufficient: the router allows a diagonal only
// when both adjacent orthogonal cells are open. Ignore turn penalties,
// dynamic copper and via spacing, so a positive reach is not a route.
func BlockedPairs(p *Problem) []bool {
	blocked := make([]bool, len(p.Nets))
	n := p.NX * p.NY
	seen := make([]int32, NL*n)
	var q []int
	for i, in := range p.Nets {
		if len(in.Pads) != 2 {
			continue
		}
		id, mark := int16(i+1), int32(i+1)
		q = q[:0]
		for k, pad := range in.Pads {
			for j, c := range pad.Cells {
				for l := 0; l < NL; l++ {
					if pad.Masks[j]>>l&1 == 0 {
						continue
					}
					pos := l*n + int(c)
					if k == 0 {
						q = append(q, pos)
						seen[pos] = mark
					} else {
						seen[pos] = -mark
					}
				}
			}
		}
		visit := func(l, c int) {
			pos := l*n + c
			if seen[pos] == mark {
				return
			}
			if v := p.St[l][c]; v != 0 && v != id {
				return
			}
			if seen[pos] != -mark {
				seen[pos] = mark
			}
			q = append(q, pos)
		}
		blocked[i] = true
		for h := 0; h < len(q); h++ {
			pos := q[h]
			if seen[pos] == -mark {
				blocked[i] = false
				break
			}
			l, c := pos/n, pos%n
			if c%p.NX != 0 {
				visit(l, c-1)
			}
			if c%p.NX != p.NX-1 {
				visit(l, c+1)
			}
			if c >= p.NX {
				visit(l, c-p.NX)
			}
			if c < n-p.NX {
				visit(l, c+p.NX)
			}
			if v := p.Sv[c]; v == 0 || v == id {
				for other := 0; other < NL; other++ {
					if other != l {
						visit(other, c)
					}
				}
			}
		}
	}
	return blocked
}
