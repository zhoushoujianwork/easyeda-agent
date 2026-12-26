package app

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

// ceshi P1 的真实读数(2026-12-03):17 件,只有 U1 + C1–C3 登记在一个区里。
func zaP1Scene(t *testing.T) (map[string]*schZoneClaim, []layoutComp, []schGroupWire) {
	t.Helper()
	raw, err := os.ReadFile("testdata/zone_arrange_ceshi_p1_scene.json")
	if err != nil {
		t.Fatal(err)
	}
	var d struct {
		Zones map[string]*schZoneClaim
		Comps []layoutComp
		Wires []schGroupWire
	}
	if err := json.Unmarshal(raw, &d); err != nil {
		t.Fatal(err)
	}
	return d.Zones, d.Comps, d.Wires
}

func zaPartsOf(zones map[string]*schZoneClaim) map[string][]string {
	out := map[string][]string{}
	for n, z := range zones {
		out[n] = z.Parts
	}
	return out
}

func TestZoneAutoGroupCoversCeshiP1(t *testing.T) {
	zones, comps, wires := zaP1Scene(t)
	got, meta, err := zaAutoGroup(zones, comps, wires, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{
		"ams1117_ldo_3v3(C1)": zones["ams1117_ldo_3v3(C1)"].Parts,
		"auto_U2":             {"C10", "C11", "C12", "C4", "C5", "C6", "C7", "C8", "C9", "R1", "R2", "U2", "Y1"},
	}
	if !reflect.DeepEqual(zaPartsOf(got), want) {
		t.Fatalf("分组不符:%v", zaPartsOf(got))
	}
	if len(meta) != 1 || meta["auto_U2"].Core != "U2" {
		t.Fatalf("自动组来源不符:%v", meta)
	}
	if len(zones) != 1 {
		t.Fatalf("入参认领表被改了:%v", zaPartsOf(zones))
	}
	// 同一读数换个图元顺序,分组相同。
	rev := make([]layoutComp, len(comps))
	for i, c := range comps {
		rev[len(comps)-1-i] = c
	}
	again, _, err := zaAutoGroup(zones, rev, wires, nil)
	if err != nil || !reflect.DeepEqual(zaPartsOf(again), want) {
		t.Fatalf("分组依赖图元顺序:%v %v", zaPartsOf(again), err)
	}
	// 整页入组后规划能出,且没有区外器件。
	out, err := planZoneArrangeScene(got, comps, wires, map[string]zoneNoteSize{}, defaultPartitionOpts())
	if err != nil {
		t.Fatalf("规划失败:%v", err)
	}
	if out.Verdict != "pass" || len(out.Unzoned) != 0 {
		t.Fatalf("verdict=%s unzoned=%v", out.Verdict, out.Unzoned)
	}
	// P1 上 U2 与晶振、复位等是导线直连:落地硬门会拒绝,规划要把这句话带出来。
	_, _, gerr := zaaBuildExec(out, &zaScene{comps: comps, wires: wires}, defaultPartitionOpts())
	if gerr == nil || !strings.Contains(gerr.Error(), "普通导线直连") {
		t.Fatalf("P1 的直连线应被断言①拒绝:%v", gerr)
	}
}

// 合成页:两颗芯片 + 外围,验证归属规则与人工修改。
//
//	U1(8 脚)—R1—U2(4 脚,U 前缀)   R1 两端各连一颗 → 归引脚多的 U1
//	U2—R2—D1—GND                    D1 经 R2 串到 U2
//	C1:VCC/GND,靠 U2;C2:VCC/GND,靠 U1(U1、U2 都接 VCC/GND)
//	R9—R8:互相连着,不连任何芯片 → 散件组;TP1 孤立
func zaSynthScene() ([]layoutComp, []schGroupWire) {
	var comps []layoutComp
	var wires []schGroupWire
	part := func(d string, x, y float64, pins ...[2]float64) {
		bb := layoutBBox{MinX: x - 10, MinY: y - 10, MaxX: x + 10, MaxY: y + 10}
		c := layoutComp{ID: "id-" + d, Designator: d, ComponentType: "part", X: x, Y: y, AnchorAvailable: true, BBox: &bb, PinsAvailable: true}
		for i, p := range pins {
			c.Pins = append(c.Pins, layoutPin{Number: string(rune('1' + i)), X: p[0], Y: p[1]})
		}
		comps = append(comps, c)
	}
	wire := func(id string, pts ...float64) { wires = append(wires, schGroupWire{ID: id, Points: pts}) }
	flag := func(id, net string, x, y float64) {
		comps = append(comps, layoutComp{ID: id, ComponentType: "netflag", Net: net, X: x, Y: y, AnchorAvailable: true})
	}
	u1 := [][2]float64{{100, 100}, {100, 110}, {100, 120}, {100, 130}, {100, 140}, {100, 150}, {100, 160}, {100, 170}}
	part("U1", 80, 135, u1...)
	part("U2", 420, 105, [2]float64{400, 100}, [2]float64{440, 100}, [2]float64{400, 110}, [2]float64{440, 110})
	part("R1", 250, 100, [2]float64{240, 100}, [2]float64{260, 100})
	wire("w1", 100, 100, 240, 100)
	wire("w2", 260, 100, 400, 100)
	part("R2", 500, 100, [2]float64{490, 100}, [2]float64{510, 100})
	wire("w3", 440, 100, 490, 100)
	part("D1", 560, 100, [2]float64{550, 100}, [2]float64{570, 100})
	wire("w4", 510, 100, 550, 100)
	wire("w5", 570, 100, 600, 100)
	flag("f1", "GND", 600, 100)
	// 电源:U1.2 / U2.3 接 VCC,U1.3 / U2.4 接 GND(各自一根桩线 + 旗)。
	stub := func(id, net string, x, y, dx float64) {
		wire(id, x, y, x+dx, y)
		flag("f-"+id, net, x+dx, y)
	}
	stub("s1", "VCC", 100, 110, 20)
	stub("s2", "GND", 100, 120, 20)
	stub("s3", "VCC", 400, 110, -20)
	stub("s4", "GND", 440, 110, 20)
	part("C1", 430, 200, [2]float64{430, 190}, [2]float64{430, 210})
	stub("s5", "VCC", 430, 190, 20)
	stub("s6", "GND", 430, 210, 20)
	part("C2", 90, 250, [2]float64{90, 240}, [2]float64{90, 260})
	stub("s7", "VCC", 90, 240, 20)
	stub("s8", "GND", 90, 260, 20)
	part("R8", 800, 300, [2]float64{790, 300}, [2]float64{810, 300})
	part("R9", 860, 300, [2]float64{850, 300}, [2]float64{870, 300})
	wire("w9", 810, 300, 850, 300)
	part("TP1", 900, 500, [2]float64{900, 490})
	return comps, wires
}

func TestZoneAutoGroupRules(t *testing.T) {
	comps, wires := zaSynthScene()
	got, meta, err := zaAutoGroup(nil, comps, wires, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{
		"auto_U1":       {"C2", "R1", "U1"},
		"auto_U2":       {"C1", "D1", "R2", "U2"},
		"auto_misc_R8":  {"R8", "R9"},
		"auto_misc_TP1": {"TP1"},
	}
	if !reflect.DeepEqual(zaPartsOf(got), want) {
		t.Fatalf("分组不符:%v", zaPartsOf(got))
	}
	if meta["auto_U1"].Core != "U1" || meta["auto_misc_R8"].Core != "" {
		t.Fatalf("来源不符:%v", meta)
	}

	// 人工修改:R1 改归 U2,R8 设为核心器件(R9 跟着它),C2 不归任何核心。
	u2 := "U2"
	req := &zoneArrangeGroups{Groups: map[string]*string{"R1": &u2, "C2": nil}, Cores: []string{"r8"}}
	got, _, err = zaAutoGroup(nil, comps, wires, req)
	if err != nil {
		t.Fatal(err)
	}
	want = map[string][]string{
		"auto_U1":       {"U1"},
		"auto_U2":       {"C1", "D1", "R1", "R2", "U2"},
		"auto_R8":       {"R8", "R9"},
		"auto_misc_C2":  {"C2"},
		"auto_misc_TP1": {"TP1"},
	}
	if !reflect.DeepEqual(zaPartsOf(got), want) {
		t.Fatalf("人工修改后分组不符:%v", zaPartsOf(got))
	}

	// 已登记的区不动,区名冲突时自动组改名。
	reg := map[string]*schZoneClaim{"auto_U2": {Zone: "auto_U2", Parts: []string{"U1", "R1", "C2"}}}
	got, meta, err = zaAutoGroup(reg, comps, wires, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got["auto_U2"].Parts, []string{"U1", "R1", "C2"}) || meta["auto_U2_2"].Core != "U2" {
		t.Fatalf("已登记区被改动或重名未处理:%v %v", zaPartsOf(got), meta)
	}

	bad := "R2"
	for _, tc := range []struct {
		req  *zoneArrangeGroups
		want string
	}{
		{&zoneArrangeGroups{Cores: []string{"X9"}}, "不在本页"},
		{&zoneArrangeGroups{Groups: map[string]*string{"X9": &u2}}, "不在本页"},
		{&zoneArrangeGroups{Groups: map[string]*string{"U1": &u2}}, "核心器件"},
		{&zoneArrangeGroups{Groups: map[string]*string{"R1": &bad}}, "不是本页区外的核心器件"},
	} {
		if _, _, err := zaAutoGroup(nil, comps, wires, tc.req); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("应拒绝(%s):%v", tc.want, err)
		}
	}
}
