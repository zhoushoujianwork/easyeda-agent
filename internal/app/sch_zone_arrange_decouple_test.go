package app

import (
	"reflect"
	"strings"
	"testing"
)

// ceshi P1:U2 与晶振、复位、启动电阻之间 4 条有名字的直连线,解耦后整页能过落地硬门。
func TestZoneDecoupleWiresCeshiP1(t *testing.T) {
	zones, comps, wires := zaP1Scene(t)
	vc, vw, nets := zaDecoupleWires(comps, wires)
	want := []zaDecoupledNet{
		{Net: "BOOT0", Pins: []string{"R2:1", "U2:44"}},
		{Net: "NRST", Pins: []string{"C10:1", "R1:2", "U2:7"}},
		{Net: "OSC_IN", Pins: []string{"C11:1", "U2:5", "Y1:1"}},
		{Net: "OSC_OUT", Pins: []string{"C12:1", "U2:6", "Y1:2"}},
	}
	if !reflect.DeepEqual(nets, want) {
		t.Fatalf("解耦的网络不符:%+v", nets)
	}
	if len(comps) != 28 || len(wires) != 14 {
		t.Fatalf("入参被改了:%d 件 %d 线", len(comps), len(wires))
	}
	grouped, _, err := zaAutoGroup(zones, comps, wires, nil)
	if err != nil {
		t.Fatal(err)
	}
	opts := defaultPartitionOpts()
	out, err := planZoneArrangeScene(grouped, vc, vw, nil, opts)
	if err != nil {
		t.Fatal(err)
	}
	if out.Verdict != "pass" {
		t.Fatalf("verdict %s", out.Verdict)
	}
	// 同一件上侧面的 port 不压同侧的旗(U2 的 NRST port 与相邻脚的 GND 旗,真机压过 10×6)。
	for _, z := range out.Zones {
		for _, g := range z.Groups {
			for i, a := range g.Terms {
				for _, b := range g.Terms[i+1:] {
					if a.Dir == b.Dir && a.Kind != b.Kind && zfMarkerCollides(a.BBox, b.BBox) {
						t.Fatalf("%s 的 %s(%s) 与 %s(%s) 重叠", g.Designator, a.Net, a.Kind, b.Net, b.Kind)
					}
				}
			}
		}
	}
	execs, _, err := zaaBuildExec(out, &zaScene{comps: vc, wires: vw}, opts)
	if err != nil {
		t.Fatalf("解耦后落地硬门仍拒绝:%v", err)
	}
	// 每只原来直连的引脚都有一条同名网络端口的重连指令。
	got := map[string]string{}
	for _, m := range execs {
		for _, term := range m.Terms {
			if term.Kind == "net_port_bi" {
				got[m.Desig+":"+term.Pin] = term.Net
			}
			// 端子横着引出而引脚朝上/下(或反过来)时必须带拐点,否则连接器的几何门拒绝;
			// 顺着引脚引出的不带。
			vertical := func(d string) bool { return d == "up" || d == "down" }
			if term.Jog != "" && vertical(term.Jog) == vertical(term.Dir) {
				t.Fatalf("%s:%s 的拐点方向 %s 与引出方向 %s 同轴", m.Desig, term.Pin, term.Jog, term.Dir)
			}
			if m.Desig == "U2" && term.Jog != "" {
				t.Fatalf("U2:%s 引脚本来就朝左右,不该带拐点", term.Pin)
			}
			if m.Desig == "C10" && term.Net == "NRST" && term.Dir == "right" && term.Jog == "" {
				t.Fatal("C10 的 NRST 端口横着引出,引脚朝上下,应带拐点")
			}
		}
	}
	// 端子不许朝本体里引:U2 左侧引脚的端子朝左,右侧的朝右(总线上的引脚也一样)。
	var u2 layoutComp
	for _, c := range vc {
		if c.Designator == "U2" {
			u2 = c
		}
	}
	for _, m := range execs {
		if m.Desig != "U2" {
			continue
		}
		for _, term := range m.Terms {
			for _, p := range u2.Pins {
				if p.Number == term.Pin && zfPointSideOf(*u2.BBox, p.X, p.Y) != term.Dir {
					t.Fatalf("U2:%s 在本体%s侧,端子却朝 %s", term.Pin, zfPointSideOf(*u2.BBox, p.X, p.Y), term.Dir)
				}
			}
		}
	}
	if zaaJog("up", "right") != "up" || zaaJog("left", "right") != "" || zaaJog("up", "up") != "" || zaaJog("", "right") != "" {
		t.Fatal("拐点判定不符")
	}
	for _, n := range want {
		for _, p := range n.Pins {
			if got[p] != n.Net {
				t.Fatalf("%s 应接回 %s,得到 %q", p, n.Net, got[p])
			}
		}
	}
	// 不解耦时仍被拒绝,文案指向解耦开关。
	plain, err := planZoneArrangeScene(grouped, comps, wires, nil, opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := zaaBuildExec(plain, &zaScene{comps: comps, wires: wires}, opts); err == nil ||
		!strings.Contains(err.Error(), "普通导线直连") || !strings.Contains(err.Error(), "--decouple-wires") {
		t.Fatalf("不解耦应被拒绝并指向开关:%v", err)
	}
}

func TestZoneDecoupleWiresLeavesUnusableTrees(t *testing.T) {
	box := func(x0, y0, x1, y1 float64) *layoutBBox { return &layoutBBox{MinX: x0, MinY: y0, MaxX: x1, MaxY: y1} }
	part := func(d string, b *layoutBBox, pins ...layoutPin) layoutComp {
		return layoutComp{ID: d, Designator: d, ComponentType: "part", BBox: b, Pins: pins}
	}
	comps := []layoutComp{
		part("R1", box(100, 95, 140, 105), layoutPin{Number: "1", X: 90, Y: 100}, layoutPin{Number: "2", X: 150, Y: 100}),
		part("R2", box(300, 95, 340, 105), layoutPin{Number: "1", X: 290, Y: 100}, layoutPin{Number: "2", X: 350, Y: 100}),
	}
	wire := func(id, net string, pts ...float64) schGroupWire { return schGroupWire{ID: id, Net: net, Points: pts} }
	for name, tc := range map[string]struct {
		wires []schGroupWire
		extra []layoutComp
		want  int
	}{
		"有名字的直连线": {wires: []schGroupWire{wire("w1", "SIG", 150, 100, 290, 100)}, want: 1},
		// 没有网表可问时,两个名字的导线树不处理。
		"同树两个名字": {wires: []schGroupWire{wire("w1", "A", 150, 100, 220, 100), wire("w2", "B", 220, 100, 290, 100)}},
		"树上已有标记": {wires: []schGroupWire{wire("w1", "SIG", 150, 100, 290, 100)},
			extra: []layoutComp{{ID: "m", ComponentType: "netport", Net: "SIG", X: 220, Y: 100, AnchorAvailable: true}}},
		// R1 脚 2 朝右的短桩会压在另一条线上:这棵树不解耦。
		"短桩碰到别的线": {wires: []schGroupWire{wire("w1", "SIG", 150, 100, 150, 200, 290, 200, 290, 100),
			wire("w2", "OTHER", 155, 100, 155, 140)}},
	} {
		in := append(append([]layoutComp(nil), comps...), tc.extra...)
		vc, vw, nets := zaDecoupleWires(in, tc.wires)
		if len(nets) != tc.want {
			t.Fatalf("%s:解耦了 %d 条网络,应为 %d", name, len(nets), tc.want)
		}
		if tc.want == 0 && (len(vc) != len(in) || len(vw) != len(tc.wires)) {
			t.Fatalf("%s:没解耦却改了场景", name)
		}
	}
}

// 没有网络名的直连线(含平台自动名)按所连引脚自动命名:取引脚数最多的那一件的引脚。
func TestZoneDecoupleWiresNamesUnnamedTrees(t *testing.T) {
	box := func(x0, y0, x1, y1 float64) *layoutBBox { return &layoutBBox{MinX: x0, MinY: y0, MaxX: x1, MaxY: y1} }
	comps := []layoutComp{
		{ID: "R1", Designator: "R1", ComponentType: "part", BBox: box(100, 95, 140, 105),
			Pins: []layoutPin{{Number: "1", X: 90, Y: 100}, {Number: "2", X: 150, Y: 100}}},
		{ID: "U3", Designator: "U3", ComponentType: "part", BBox: box(300, 60, 360, 140),
			Pins: []layoutPin{{Number: "1", X: 290, Y: 120}, {Number: "2", X: 290, Y: 100}, {Number: "3", X: 290, Y: 80}, {Number: "4", X: 370, Y: 100}}},
	}
	for _, net := range []string{"", "$1N3"} {
		wires := []schGroupWire{{ID: "w1", Net: net, Points: []float64{150, 100, 290, 100}}}
		_, _, nets := zaDecoupleWires(comps, wires)
		want := []zaDecoupledNet{{Net: "U3_2", Pins: []string{"R1:2", "U3:2"}, Generated: true}}
		if !reflect.DeepEqual(nets, want) {
			t.Fatalf("导线网名 %q:解耦结果 %+v", net, nets)
		}
	}
	// 查重:本页已有 U3_2(一个端口),别的页有 U3_2_2 —— 自动名顺延到 U3_2_3。
	wires := []schGroupWire{{ID: "w1", Points: []float64{150, 100, 290, 100}}}
	withPort := append(append([]layoutComp(nil), comps...),
		layoutComp{ID: "m", ComponentType: "netport", Net: "U3_2", X: 600, Y: 600, AnchorAvailable: true})
	asks := 0
	noPins := func() (map[string]string, bool) { return nil, false }
	_, _, nets := zaDecoupleWiresIn(withPort, wires, zaNetSource{pinNet: noPins, project: func() (map[string]bool, bool) {
		asks++
		return map[string]bool{"U3_2_2": true, "GND": true}, true
	}})
	if asks != 1 || len(nets) != 1 || nets[0].Net != "U3_2_3" || !nets[0].Generated {
		t.Fatalf("跨页查重不符:问了 %d 次,得到 %+v", asks, nets)
	}
	// 读不到全工程网名:不起名,这条线保持原样;有名字的线不受影响,也不去读。
	if _, vw, nets := zaDecoupleWiresIn(comps, wires, zaNetSource{pinNet: noPins, project: func() (map[string]bool, bool) { return nil, false }}); len(nets) != 0 || len(vw) != 1 {
		t.Fatalf("读不到全工程网名时不该起名:%+v", nets)
	}
	namedWire := []schGroupWire{{ID: "w1", Net: "SIG", Points: []float64{150, 100, 290, 100}}}
	if _, _, nets := zaDecoupleWiresIn(comps, namedWire, zaNetSource{project: func() (map[string]bool, bool) {
		t.Fatal("页上没有无名直连线,不该读全工程网表")
		return nil, false
	}, pinNet: func() (map[string]string, bool) {
		t.Fatal("页上没有两个名字的导线树,不该读网表")
		return nil, false
	}}); len(nets) != 1 || nets[0].Net != "SIG" {
		t.Fatalf("有名字的直连线:%+v", nets)
	}
	// 同一棵导线树上写着两个名字:以网表里引脚所在的网络为准,另一个名字记为别名。
	two := []schGroupWire{{ID: "w1", Net: "TA", Points: []float64{150, 100, 220, 100}}, {ID: "w2", Net: "TB", Points: []float64{220, 100, 290, 100}}}
	none := func() (map[string]bool, bool) { return nil, true }
	for name, tc := range map[string]struct {
		pins map[string]string
		ok   bool
		want []zaDecoupledNet
	}{
		"网表定为 TB": {pins: map[string]string{"R1:2": "TB", "U3:2": "TB"}, ok: true, want: []zaDecoupledNet{{Net: "TB", Pins: []string{"R1:2", "U3:2"}, Aliases: []string{"TA"}}}},
		"两只脚不同网":  {pins: map[string]string{"R1:2": "TA", "U3:2": "TB"}, ok: true},
		"网表名不在线上": {pins: map[string]string{"R1:2": "X", "U3:2": "X"}, ok: true},
		"读不到网表":   {ok: false},
	} {
		tc := tc
		_, _, got := zaDecoupleWiresIn(comps, two, zaNetSource{project: none, pinNet: func() (map[string]string, bool) { return tc.pins, tc.ok }})
		if !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("%s:%+v", name, got)
		}
	}
	// 落地内核的快照按新名字判:原来在平台自动名下的两只脚改记到 U3_2,其他网不动。
	live := map[string]map[string]bool{"$1N3": {"R1.2": true, "U3.2": true}, "GND": {"R1.1": true}}
	got := moveKernelRenamePins(live, zaGeneratedPinNets(&zoneArrangeOut{Decoupled: []zaDecoupledNet{
		{Net: "U3_2", Pins: []string{"R1:2", "U3:2"}, Generated: true}, {Net: "NRST", Pins: []string{"R1:1"}}}}))
	if !reflect.DeepEqual(got, map[string]map[string]bool{"U3_2": {"R1.2": true, "U3.2": true}, "GND": {"R1.1": true}}) {
		t.Fatalf("快照改名不符:%v", got)
	}
	if len(live["$1N3"]) != 2 {
		t.Fatal("入参快照被改了")
	}
}

func TestZoneRegisterAutoGroups(t *testing.T) {
	st := &pcbStageState{}
	st.SetGroupsForPage("doc", []*schGroup{{ID: "g3", Name: "blk/U2", Members: []string{"U9"}}, {ID: "g1", Name: "ldo", Members: []string{"U1"}}})
	out := &zoneArrangeOut{Zones: []zoneArrangeZoneOut{
		{Name: "ldo", Groups: []zfPlacedGroup{{Designator: "U1"}}},
		{Name: "auto_U2", Origin: zaOriginAuto, Groups: []zfPlacedGroup{{Designator: "U2"}, {Designator: "C4"}}},
		{Name: "auto_misc_R5", Origin: zaOriginAuto, Groups: []zfPlacedGroup{{Designator: "R5"}}},
	}}
	names := zaRegisterAutoGroups(st, "doc", out)
	if !reflect.DeepEqual(names, []string{"U2", "misc_R5"}) {
		t.Fatalf("登记的组名不符:%v", names)
	}
	gs := st.GroupsForPage("doc")
	// 落地过的组(原有的 ldo、新登记的两个)记为按标签连接;方案里没有的 g3 不记。
	flags := map[string]bool{}
	for _, g := range gs {
		flags[g.Name] = g.LabelJoined
	}
	if !reflect.DeepEqual(flags, map[string]bool{"blk/U2": false, "ldo": true, "U2": true, "misc_R5": true}) {
		t.Fatalf("标签连接标记不符:%v", flags)
	}
	if len(gs) != 4 || gs[2].ID != "g4" || !reflect.DeepEqual(gs[2].Members, []string{"U2", "C4"}) || gs[3].ID != "g5" {
		t.Fatalf("登记结果不符:%+v %+v", gs[2], gs[3])
	}
}
