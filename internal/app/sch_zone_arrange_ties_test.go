package app

import (
	"reflect"
	"strings"
	"testing"
)

func zaTieScene() ([]layoutComp, []schGroupWire) {
	box := func(x0, y0, x1, y1 float64) *layoutBBox { return &layoutBBox{MinX: x0, MinY: y0, MaxX: x1, MaxY: y1} }
	comps := []layoutComp{
		{ID: "u", Designator: "U2", ComponentType: "part", BBox: box(730, 600, 880, 730),
			Pins: []layoutPin{{Number: "2", X: 720, Y: 715}, {Number: "3", X: 720, Y: 705}}},
		{ID: "short1", ComponentType: schShortSymbolType, X: 680, Y: 715, AnchorAvailable: true, BBox: box(674.5, 711.5, 685.5, 718.5),
			Pins: []layoutPin{{Number: "2", X: 690, Y: 715}, {Number: "1", X: 670, Y: 715}}},
	}
	wires := []schGroupWire{
		{ID: "a", Points: []float64{720, 715, 690, 715}, ObservedSegments: [][4]float64{{720, 715, 690, 715}}},
		{ID: "b", Points: []float64{720, 705, 660, 705, 660, 705, 660, 715, 660, 715, 670, 715},
			ObservedSegments: [][4]float64{{720, 705, 660, 705}, {660, 705, 660, 715}, {660, 715, 670, 715}}},
	}
	return comps, wires
}

// ceshi P1 真机形态:U2:2 —导线— 短接符 —导线— U2:3,两段导线都没有名字。
func TestZoneShortTieKeepsBothSides(t *testing.T) {
	comps, wires := zaTieScene()
	_, _, dec := zaDecoupleWires(comps, wires)
	if len(dec) != 2 || dec[0].Net != "U2_2" || dec[1].Net != "U2_3" {
		t.Fatalf("两段导线各自命名:%+v", dec)
	}
	ties, err := zaShortTies(comps, wires, dec)
	if err != nil || len(ties) != 1 {
		t.Fatalf("应识别出一个短接符:%v %+v", err, ties)
	}
	want := [2]zaTiePin{
		{X: 690, Y: 715, Net: "U2_2", Kind: "net_port_bi", Dir: "right", Swept: true},
		{X: 670, Y: 715, Net: "U2_3", Kind: "net_port_bi", Dir: "left", Swept: true},
	}
	if ties[0].Pins != want {
		t.Fatalf("短接符两端:%+v", ties[0].Pins)
	}
	if got := zaTieAliases(ties); !reflect.DeepEqual(got, map[string]string{"U2_3": "U2_2"}) {
		t.Fatalf("别名:%v", got)
	}
	// 落地内核看到的快照:原来同在平台自动名下的两只脚,改名后经别名仍是一个网络;
	// 落位后短接符断开期间两只脚各在自己的名字下,经别名也是同一个网络。
	out := &zoneArrangeOut{Decoupled: dec}
	before := moveKernelAliasNets(moveKernelRenamePins(map[string]map[string]bool{"$1N372": {"U2.2": true, "U2.3": true}},
		zaTiePinNets(out, ties)), zaTieAliases(ties))
	open := moveKernelAliasNets(map[string]map[string]bool{"U2_2": {"U2.2": true}, "U2_3": {"U2.3": true}}, zaTieAliases(ties))
	if !reflect.DeepEqual(before, open) || len(before) != 1 {
		t.Fatalf("内核口径不一致:%v / %v", before, open)
	}
	// 没给直连线命名(不解耦)时,短接符的一端没有可用的名字:拒绝。
	if _, err := zaShortTies(comps, wires, nil); err == nil || !strings.Contains(err.Error(), "短接符") {
		t.Fatalf("没有名字应拒绝:%v", err)
	}
	// 只接了一端的短接符不是连接,不管它。
	if ties, err := zaShortTies(comps, wires[:1], dec[:1]); err != nil || len(ties) != 0 {
		t.Fatalf("单端短接符:%v %+v", err, ties)
	}
}

// 两端各是一段带端口的短桩(不碰器件引脚):落地不清扫它,不用接回。
func TestZoneShortTieOnPortStubsIsLeftAlone(t *testing.T) {
	comps, _ := zaTieScene()
	comps = append(comps,
		layoutComp{ID: "pa", ComponentType: "netport", Net: "TA", X: 710, Y: 715, AnchorAvailable: true},
		layoutComp{ID: "pb", ComponentType: "netport", Net: "TB", X: 650, Y: 715, AnchorAvailable: true})
	wires := []schGroupWire{
		{ID: "a", Points: []float64{690, 715, 710, 715}, ObservedSegments: [][4]float64{{690, 715, 710, 715}}},
		{ID: "b", Points: []float64{670, 715, 650, 715}, ObservedSegments: [][4]float64{{670, 715, 650, 715}}},
	}
	ties, err := zaShortTies(comps, wires, nil)
	if err != nil || len(ties) != 1 || ties[0].Pins[0].Swept || ties[0].Pins[1].Swept ||
		ties[0].Pins[0].Net != "TA" || ties[0].Pins[1].Net != "TB" {
		t.Fatalf("端口短桩上的短接符:%v %+v", err, ties)
	}
}

func TestZoneSamePartition(t *testing.T) {
	before := map[string]map[string]bool{"TA": {"U2.2": true, "U2.3": true}, "GND": {"C1.2": true}}
	for name, tc := range map[string]struct {
		after map[string]map[string]bool
		ok    bool
	}{
		"名字变了分组没变": {after: map[string]map[string]bool{"TB": {"U2.2": true, "U2.3": true}, "GND": {"C1.2": true}}, ok: true},
		"短接断开":     {after: map[string]map[string]bool{"TA": {"U2.2": true}, "TB": {"U2.3": true}, "GND": {"C1.2": true}}},
		"并进了别的网":   {after: map[string]map[string]bool{"GND": {"U2.2": true, "U2.3": true, "C1.2": true}}},
		"引脚掉了":     {after: map[string]map[string]bool{"TA": {"U2.2": true}, "GND": {"C1.2": true}}},
		"悬空脚被连进来":  {after: map[string]map[string]bool{"TA": {"U2.2": true, "U2.3": true, "U2.4": true}, "GND": {"C1.2": true}}},
	} {
		if ok, why := zaSamePartition(before, tc.after); ok != tc.ok {
			t.Fatalf("%s:%v %s", name, ok, why)
		}
	}
}
