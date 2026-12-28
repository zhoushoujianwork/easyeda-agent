package route

import "math"

// 拆线前按路径顺序分段，避免相隔很远的冲突被合成一个大框。
// 占用表仍含本网络，所以至少两份占用才算竞争。跨层过孔单列。
func (s *solver) logHotspots() {
	emitted := 0
	for i, t := range s.nets {
		name := s.p.Nets[i].Name
		for j := 0; j < len(t.cells); {
			l, c := t.lays[j], t.cells[j]
			j++
			if s.po[l][c] != 0 || s.to[l][c] < 2 {
				continue
			}
			if emitted == 8 {
				s.o.Log("hotspot: more regions omitted")
				return
			}
			x, y := s.p.XY(c)
			x0, y0, x1, y1 := x, y, x, y
			start := j - 1
			for j < len(t.cells) && t.lays[j] == l {
				k := t.cells[j]
				if s.po[l][k] != 0 || s.to[l][k] < 2 {
					break
				}
				u, v := s.p.XY(k)
				if max(math.Abs(u-x), math.Abs(v-y)) > 1.5*s.p.Rules.Grid {
					break
				}
				x0, y0, x1, y1 = min(x0, u), min(y0, v), max(x1, u), max(y1, v)
				x, y = u, v
				j++
			}
			s.o.Log("hotspot %q L%d: %d cells, bounds (%g,%g)-(%g,%g) mil", name, l, j-start, x0, y0, x1, y1)
			emitted++
		}
		for _, c := range t.vias {
			if s.vo[c] < 2 {
				continue
			}
			if emitted == 8 {
				s.o.Log("hotspot: more regions omitted")
				return
			}
			x, y := s.p.XY(c)
			s.o.Log("hotspot %q via at (%g,%g) mil", name, x, y)
			emitted++
		}
	}
}
