package app

// sch_zone_arrange_ties.go — short symbols (短接符) on a page being re-laid.
//
// A short symbol is a two-pin component that joins the nets on its two pins;
// the netlist then shows one net under one of the two names. It is not a part
// of any group, so the plan does not move it — but the apply sweeps every wire
// tree that touches a moved part, and a short symbol wired into such a tree is
// left hanging: the two sides come apart and nothing in a per-pin name check
// says so once the pins carry the names the plan gave them (live ceshi P1,
// 2026-12-03: U2:2 —短接符— U2:3 planned as two separate nets and passed).
//
// So the apply keeps the tie itself: after the move it gives each swept pin of
// a short symbol a port (or flag) of the name written on that side, then reads
// the netlist again and requires every pin to be grouped with the same pins as
// before. While the tie is open, inside the move kernel, the names on its two
// sides are judged as one (moveKernelOpts.NetAlias).

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

const schShortSymbolType = "short_symbol"

// zaTiePin is one connected pin of a short symbol.
type zaTiePin struct {
	X, Y float64
	Net  string // the name written on this side
	Kind string // connect_pin kind that rebuilds it
	Dir  string // outward from the symbol
	// Swept: this side's wire tree touches a part pin, so the apply deletes it
	// and the pin must be reconnected afterwards.
	Swept bool
	// Stub lists this side's own wires and markers when it is not swept (a stub
	// that touches no part pin): moving the symbol leaves them behind, so the
	// apply deletes them before it lays the planned ones.
	Stub []string
}

// zaShortPrefix starts the stand-in designator of a short symbol the plan
// places with a group ("SHORT1"). The symbol has no designator of its own.
const zaShortPrefix = "SHORT"

// zaIsShortPart reports whether a designator is a placed short symbol's.
func zaIsShortPart(desig string) bool {
	rest := strings.TrimPrefix(strings.ToUpper(desig), zaShortPrefix)
	if rest == strings.ToUpper(desig) || rest == "" {
		return false
	}
	for _, r := range rest {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// zaShortsAsParts returns comps with each listed short symbol (primitive id →
// stand-in designator) presented as a part, so the planner, the terminal
// mapping and the read-back checks treat it as a small two-pin member.
func zaShortsAsParts(comps []layoutComp, placed map[string]string) []layoutComp {
	if len(placed) == 0 {
		return comps
	}
	out := append([]layoutComp(nil), comps...)
	for i, c := range out {
		if d, ok := placed[c.ID]; ok && c.ComponentType == schShortSymbolType {
			out[i].ComponentType, out[i].Designator = "part", d
		}
	}
	return out
}

// zaPlaceShorts decides which short symbols the plan places with a group: one
// with both pins connected joins the zone whose parts share the most
// connections with it (same wire tree or same net name on either pin; ties by
// zone name). It returns the zones with those members added — copies; the
// registered claims are not touched — and the stand-in designator of each
// placed symbol. A symbol that shares nothing with any zone stays as it is and
// is reconnected in place.
func zaPlaceShorts(zones map[string]*schZoneClaim, comps []layoutComp, wires []schGroupWire) (map[string]*schZoneClaim, map[string]string) {
	roots := tidyWireRoots(wires)
	var markers []layoutComp
	for _, c := range comps {
		if isSchMarker(c.ComponentType) && c.ComponentType != schShortSymbolType {
			markers = append(markers, c)
		}
	}
	zoneOf, used := map[string]string{}, map[string]bool{}
	for name, zc := range zones {
		if zc == nil {
			continue
		}
		for _, d := range zc.Parts {
			zoneOf[strings.ToUpper(d)] = name
		}
	}
	keyCount := map[string]map[string]int{} // net key → zone → pins
	for _, c := range comps {
		if c.ComponentType != "part" && c.ComponentType != "" && c.ComponentType != schLayoutPartType {
			continue
		}
		used[strings.ToUpper(label(c))] = true
		z, ok := zoneOf[strings.ToUpper(label(c))]
		if !ok {
			continue
		}
		for _, p := range c.Pins {
			if key, _, on := zaPinNetKey(p, wires, roots, markers); on {
				if keyCount[key] == nil {
					keyCount[key] = map[string]int{}
				}
				keyCount[key][z]++
			}
		}
	}
	var shorts []layoutComp
	for _, c := range comps {
		if c.ComponentType == schShortSymbolType && len(c.Pins) == 2 {
			shorts = append(shorts, c)
		}
	}
	sort.Slice(shorts, func(i, j int) bool { return shorts[i].ID < shorts[j].ID })
	out := zones
	placed := map[string]string{}
	n := 0
	for _, c := range shorts {
		score := map[string]int{}
		connected := 0
		for _, p := range c.Pins {
			key, _, on := zaPinNetKey(p, wires, roots, markers)
			if !on {
				continue
			}
			connected++
			for z, k := range keyCount[key] {
				score[z] += k
			}
		}
		if connected != 2 || len(score) == 0 {
			continue
		}
		best := ""
		for z, k := range score {
			if best == "" || k > score[best] || (k == score[best] && z < best) {
				best = z
			}
		}
		d := ""
		for {
			n++
			if d = fmt.Sprintf("%s%d", zaShortPrefix, n); !used[d] {
				break
			}
		}
		if len(placed) == 0 {
			out = map[string]*schZoneClaim{}
			for name, zc := range zones {
				out[name] = zc
			}
		}
		cp := *out[best]
		cp.Parts = append(append([]string(nil), cp.Parts...), d)
		out[best] = &cp
		placed[c.ID] = d
	}
	return out, placed
}

// zaTie is a short symbol with both pins connected.
type zaTie struct {
	ID   string
	Pins [2]zaTiePin
}

// zaTieOut is a tie as the plan reports it.
type zaTieOut struct {
	Nets [2]string `json:"nets"`
	// At is where the symbol stands now.
	At [2]float64 `json:"at"`
	// Part is its stand-in designator in zones[].groups when the plan places it
	// with a group; empty = it stays where it is and is reconnected in place.
	Part string `json:"part,omitempty"`
	// Why says why a symbol that could have been placed stays where it is.
	Why string `json:"why,omitempty"`
}

// zaShortTies finds the page's short symbols and what each side is called.
// comps and wires are the page as read (not the decoupled scene); decoupled
// names the plain-wire trees the plan turns into ports. It fails when a
// connected side has no name to rebuild it under.
func zaShortTies(comps []layoutComp, wires []schGroupWire, decoupled []zaDecoupledNet) ([]zaTie, error) {
	roots := tidyWireRoots(wires)
	var markers []layoutComp
	for _, c := range comps {
		if isSchMarker(c.ComponentType) && c.ComponentType != schShortSymbolType {
			markers = append(markers, c)
		}
	}
	netOfPin := map[string]string{}
	for _, n := range decoupled {
		for _, p := range n.Pins {
			netOfPin[strings.ToUpper(p)] = n.Net
		}
	}
	onRoots := func(x, y float64) map[int]bool {
		out := map[int]bool{}
		for i, w := range wires {
			if w.hasPoint(x, y, schGroupEps) {
				out[roots[i]] = true
			}
		}
		return out
	}
	var ties []zaTie
	for _, c := range comps {
		if c.ComponentType != schShortSymbolType || len(c.Pins) != 2 {
			continue
		}
		tie := zaTie{ID: c.ID}
		connected := 0
		for i, p := range c.Pins {
			touched := onRoots(p.X, p.Y)
			if len(touched) == 0 {
				continue
			}
			connected++
			tp := zaTiePin{X: p.X, Y: p.Y}
			if dx, dy := p.X-c.X, p.Y-c.Y; math.Abs(dx) >= math.Abs(dy) {
				tp.Dir = "right"
				if dx < 0 {
					tp.Dir = "left"
				}
			} else {
				tp.Dir = "up"
				if dy < 0 {
					tp.Dir = "down"
				}
			}
			// Part pins on this side's tree: any means the apply sweeps it.
			var partPins []string
			for _, o := range comps {
				if o.ComponentType != "part" && o.ComponentType != "" && o.ComponentType != schLayoutPartType {
					continue
				}
				for _, op := range o.Pins {
					for r := range onRoots(op.X, op.Y) {
						if touched[r] {
							partPins = append(partPins, strings.ToUpper(label(o)+":"+op.Number))
						}
					}
				}
			}
			tp.Swept = len(partPins) > 0
			if !tp.Swept {
				for wi, w := range wires {
					if touched[roots[wi]] {
						tp.Stub = append(tp.Stub, w.ID)
					}
				}
				for _, m := range markers {
					if !m.AnchorAvailable {
						continue
					}
					for r := range onRoots(m.X, m.Y) {
						if touched[r] {
							tp.Stub = append(tp.Stub, m.ID)
							break
						}
					}
				}
				sort.Strings(tp.Stub)
			}
			if m, hasM, _ := tidyPinAttachment(p.X, p.Y, wires, roots, markers); hasM && m.Net != "" {
				tp.Net, tp.Kind = m.Net, tidyRestoreKind(m.ComponentType, m.Net)
			} else {
				sort.Strings(partPins)
				for _, ref := range partPins {
					if n := netOfPin[ref]; n != "" {
						tp.Net, tp.Kind = n, "net_port_bi"
						break
					}
				}
			}
			if tp.Net == "" || (tp.Swept && tp.Kind == "") {
				return nil, fmt.Errorf("短接符(%.0f,%.0f)一端的连线没有可用的网络名,应用后无法把它接回 —— 拒绝落地(给这一端的导线命名,或加 --decouple-wires)", c.X, c.Y)
			}
			tie.Pins[i] = tp
		}
		if connected == 2 {
			ties = append(ties, tie)
		}
	}
	sort.Slice(ties, func(i, j int) bool { return ties[i].ID < ties[j].ID })
	return ties, nil
}

// zaTieAliases maps every name joined by short symbols to one name per joined
// set (the smallest), so two sides of an open tie compare as one net.
func zaTieAliases(ties []zaTie) map[string]string {
	parent := map[string]string{}
	var find func(string) string
	find = func(n string) string {
		if parent[n] == "" || parent[n] == n {
			parent[n] = n
			return n
		}
		parent[n] = find(parent[n])
		return parent[n]
	}
	for _, t := range ties {
		a, b := find(t.Pins[0].Net), find(t.Pins[1].Net)
		if a == b {
			continue
		}
		if b < a {
			a, b = b, a
		}
		parent[b] = a
	}
	out := map[string]string{}
	for n := range parent {
		if r := find(n); r != n {
			out[n] = r
		}
	}
	return out
}

// zaSamePartition reports whether two netlists group the pins the same way,
// whatever the nets are called; on a difference it names one pin that moved.
func zaSamePartition(before, after map[string]map[string]bool) (bool, string) {
	netOf := func(live map[string]map[string]bool) map[string]string {
		out := map[string]string{}
		for net, pins := range live {
			for ref := range pins {
				out[strings.ToUpper(ref)] = net
			}
		}
		return out
	}
	b, a := netOf(before), netOf(after)
	refs := make([]string, 0, len(b))
	for ref := range b {
		refs = append(refs, ref)
	}
	sort.Strings(refs)
	fwd, back := map[string]string{}, map[string]string{}
	for _, ref := range refs {
		bn, an := b[ref], a[ref]
		if an == "" {
			return false, ref + " 原在 " + bn + ",现在没有网络"
		}
		if f, ok := fwd[bn]; ok && f != an {
			return false, fmt.Sprintf("%s 原与 %s 的其他引脚同网,现在分开了(%s / %s)", ref, bn, f, an)
		}
		if k, ok := back[an]; ok && k != bn {
			return false, fmt.Sprintf("%s:原来分开的 %s 与 %s 现在连到了一起", ref, k, bn)
		}
		fwd[bn], back[an] = an, bn
	}
	for ref := range a {
		if _, ok := b[ref]; !ok {
			if k, joined := back[a[ref]]; joined {
				return false, fmt.Sprintf("%s 原本没有网络,现在连进了 %s", ref, k)
			}
		}
	}
	return true, ""
}

// zaWithoutLooseShorts returns the scene without the short symbols that are not
// placed with a zone, and without the wires and markers that hang only on them.
// A zone's landed frame is measured from its members and their own markers; a
// marker on no member's wire is counted to the nearest part, so a short symbol
// kept in place beside a zone, with its two ports, made that zone's frame
// measure fatter than planned and failed the landed check on a page that was
// laid exactly as planned (live ceshi P1, 2026-12-03: 978×402 against 990×382).
func zaWithoutLooseShorts(comps []layoutComp, wires []schGroupWire) ([]layoutComp, []schGroupWire) {
	roots := tidyWireRoots(wires)
	rootsAt := func(x, y float64) map[int]bool {
		out := map[int]bool{}
		for i, w := range wires {
			if w.hasPoint(x, y, schGroupEps) {
				out[roots[i]] = true
			}
		}
		return out
	}
	loose, onPart := map[int]bool{}, map[int]bool{}
	any := false
	for _, c := range comps {
		isPart := c.ComponentType == "part" || c.ComponentType == "" || c.ComponentType == schLayoutPartType
		if !isPart && c.ComponentType != schShortSymbolType {
			continue
		}
		any = any || !isPart
		for _, p := range c.Pins {
			for r := range rootsAt(p.X, p.Y) {
				if isPart {
					onPart[r] = true
				} else {
					loose[r] = true
				}
			}
		}
	}
	if !any {
		return comps, wires
	}
	drop := func(r int) bool { return loose[r] && !onPart[r] }
	var outC []layoutComp
	for _, c := range comps {
		if c.ComponentType == schShortSymbolType {
			continue
		}
		if isSchMarker(c.ComponentType) && c.AnchorAvailable {
			own := false
			for r := range rootsAt(c.X, c.Y) {
				own = own || drop(r)
			}
			if own {
				continue
			}
		}
		outC = append(outC, c)
	}
	var outW []schGroupWire
	for i, w := range wires {
		if !drop(roots[i]) {
			outW = append(outW, w)
		}
	}
	return outC, outW
}
