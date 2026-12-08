package app

import (
	"sort"
	"testing"
)

// ceshi P1 的真实读数:+3V3 与 GND 两条总线是两棵导线树。把平铺的线段记录当成
// 一条连续折线,会在记录之间凭空连出斜线,两棵树就被并成一棵。
func TestWireTreesFollowObservedSegments(t *testing.T) {
	zones, comps, wires := zaP1Scene(t)
	roots := tidyWireRoots(wires)
	rootOf := map[string]int{}
	for i, w := range wires {
		rootOf[w.ID] = roots[i]
	}
	if rootOf["ff6b960b5c920b93"] == rootOf["1808555fa5a0f4b7"] {
		t.Fatal("+3V3 与 GND 被并成了一棵导线树")
	}
	grouped, _, err := zaAutoGroup(zones, comps, wires, nil)
	if err != nil {
		t.Fatal(err)
	}
	out, err := planZoneArrangeScene(grouped, comps, wires, nil, defaultPartitionOpts())
	if err != nil {
		t.Fatal(err)
	}
	for _, z := range out.Zones {
		for _, g := range z.Groups {
			if g.Designator != "C4" {
				continue
			}
			var nets []string
			for _, term := range g.Terms {
				nets = append(nets, term.Net)
			}
			sort.Strings(nets)
			if len(nets) != 2 || nets[0] != "+3V3" || nets[1] != "GND" {
				t.Fatalf("去耦电容 C4 的两只脚应分别是 +3V3 和 GND,方案里是 %v", nets)
			}
			return
		}
	}
	t.Fatal("方案里没有 C4")
}
