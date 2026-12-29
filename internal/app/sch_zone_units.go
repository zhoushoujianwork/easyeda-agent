package app

import (
	"fmt"
	"maps"
	"sort"
	"strings"
)

// A unit key exists only in the planner. The editor keeps the common reference;
// moves use primitive IDs, and the exported netlist uses the package pin number.
type zaUnits struct {
	refs     map[string]string // unit key -> real designator
	ids      map[string]string // primitive -> unit key
	packages map[string][]string
	pins     map[string]string // DESIGNATOR.PIN -> unit key
	unique   map[string]string
}

func zaIndexUnits(comps []layoutComp) *zaUnits {
	groups := map[string][]layoutComp{}
	counts := map[string]int{}
	for _, c := range comps {
		counts[c.ID]++
		if c.ComponentType != "" && c.ComponentType != "part" {
			continue
		}
		d := strings.ToUpper(strings.TrimSpace(label(c)))
		groups[d] = append(groups[d], c)
	}
	u := &zaUnits{refs: map[string]string{}, ids: map[string]string{}, packages: map[string][]string{}, pins: map[string]string{}, unique: map[string]string{}}
	for d, g := range groups {
		if len(g) < 2 {
			continue
		}
		sort.Slice(g, func(i, j int) bool { return g[i].ID < g[j].ID })
		for i, c := range g {
			key := fmt.Sprintf("%s_UNIT%d", d, i+1)
			if d == "" || strings.ToUpper(c.Designator) != d || c.Designator != g[0].Designator || len(groups[key]) != 0 ||
				strings.TrimSpace(c.UniqueID) == "" || c.UniqueID != g[0].UniqueID || c.ID == "" || counts[c.ID] != 1 ||
				!c.PinsAvailable || len(c.Pins) == 0 || len(c.GeometryErrors) > 0 {
				return nil
			}
			u.refs[key] = c.Designator
			u.ids[c.ID] = key
			u.packages[d] = append(u.packages[d], key)
			u.unique[d] = c.UniqueID
			for _, p := range c.Pins {
				ref := d + "." + strings.ToUpper(p.Number)
				if strings.TrimSpace(p.Number) == "" || strings.ContainsAny(p.Number, ".:") || u.pins[ref] != "" {
					return nil
				}
				u.pins[ref] = key
			}
		}
	}
	if len(u.refs) == 0 {
		return nil
	}
	return u
}

// Rebuild the index before sweeping and on readback. A changed pin owner or a
// replacement with the same display name must never inherit a planned move.
func (u *zaUnits) bind(comps []layoutComp) error {
	if u == nil {
		return nil
	}
	now := zaIndexUnits(comps)
	if now == nil || !maps.Equal(u.ids, now.ids) || !maps.Equal(u.pins, now.pins) || !maps.Equal(u.unique, now.unique) || !maps.Equal(u.refs, now.refs) {
		return fmt.Errorf("多单元器件身份或引脚归属已变化，请重新读取并规划")
	}
	for i, c := range comps {
		if key := u.ids[c.ID]; key != "" {
			comps[i].Designator = key
		}
	}
	return nil
}

func (u *zaUnits) pinKey(ref, sep string) string {
	d, p, ok := strings.Cut(ref, sep)
	if ok {
		if key := u.pins[strings.ToUpper(d+"."+p)]; key != "" {
			return key + sep + p
		}
	}
	return ref
}

func (u *zaUnits) prepare(in *zaInput) {
	in.comps = append([]layoutComp(nil), in.comps...)
	for i, c := range in.comps {
		if key := u.ids[c.ID]; key != "" {
			in.comps[i].Designator = key
		}
	}
	in.zones = maps.Clone(in.zones)
	for name, z := range in.zones {
		if z == nil {
			continue
		}
		copy := *z
		copy.Parts = nil
		for _, d := range z.Parts {
			if units := u.packages[strings.ToUpper(d)]; units != nil {
				copy.Parts = append(copy.Parts, units...)
			} else {
				copy.Parts = append(copy.Parts, d)
			}
		}
		in.zones[name] = &copy
	}
	if read := in.nets.pinNet; read != nil {
		in.nets.pinNet = func() (map[string]string, bool) {
			orig, ok := read()
			pins := map[string]string{}
			for ref, n := range orig {
				pins[u.pinKey(ref, ":")] = n
			}
			return pins, ok
		}
	}
}
