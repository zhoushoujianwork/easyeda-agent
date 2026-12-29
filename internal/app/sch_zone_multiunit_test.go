package app

import (
	"fmt"
	"strings"
	"testing"
)

// #524:同一位号的多个子件不能被当成一个器件落地。
func TestZaMultiUnitRefusal(t *testing.T) {
	single := []layoutComp{
		{ID: "a", Designator: "U1", ComponentType: "part"},
		{ID: "b", Designator: "C1", ComponentType: "part"},
		{ID: "c", Designator: "C?", ComponentType: "part"},
		{ID: "d", Designator: "C?", ComponentType: "part"},
		{ID: "e", Designator: "GND", ComponentType: "netflag"},
		{ID: "f", Designator: "GND", ComponentType: "netflag"},
	}
	if err := zaMultiUnitRefusal(single); err != nil {
		t.Fatalf("no multi-unit part, got %v", err)
	}
	multi := append(single, layoutComp{ID: "g", Designator: "u1", ComponentType: "part"},
		layoutComp{ID: "h", Designator: "U1", ComponentType: ""})
	err := zaMultiUnitRefusal(multi)
	if err == nil || !strings.Contains(err.Error(), "U1(3 个子件)") || !strings.Contains(err.Error(), "未改动画布") {
		t.Fatalf("want multi-unit refusal for U1, got %v", err)
	}
	if _, _, berr := zaaBuildExec(&zoneArrangeOut{}, &zaScene{comps: multi}, defaultPartitionOpts()); berr == nil {
		t.Fatal("zaaBuildExec must refuse a page with a multi-unit part")
	}
}

func TestZaUnitPlan(t *testing.T) {
	var cs []layoutComp
	for i := 0; i < 8; i++ {
		x := float64(80 + 100*i)
		cs = append(cs, layoutComp{ID: fmt.Sprintf("p%d", i), UniqueID: "uid", Designator: "U1", ComponentType: "part", X: x, Y: 100, AnchorAvailable: true, BBox: &layoutBBox{MinX: x - 15, MaxX: x + 15, MinY: 85, MaxY: 115}, PinsAvailable: true, Pins: []layoutPin{{Number: fmt.Sprint(2*i + 1), X: x - 25, Y: 100}, {Number: fmt.Sprint(2*i + 2), X: x + 25, Y: 100}}})
	}
	in := zaInput{comps: cs, zones: map[string]*schZoneClaim{"analog": {Parts: []string{"U1"}}}}
	out, scene := zaPlanMode(t, in, zaDecoupleNone)
	if out.Verdict != "pass" || out.ApplyRefusal != "" || len(scene.execs) != 8 {
		t.Fatalf("verdict=%s refusal=%s members=%d", out.Verdict, out.ApplyRefusal, len(scene.execs))
	}
	seen := map[[2]float64]bool{}
	for _, m := range scene.execs {
		pos := [2]float64{m.OrigX + m.DX, m.OrigY + m.DY}
		if seen[pos] || out.UnitKeys[m.PrimID] != m.Desig {
			t.Fatalf("子件叠放或绑定错误: %+v", m)
		}
		seen[pos] = true
	}
	if cs[0].Designator != "U1" || len(in.zones["analog"].Parts) != 1 {
		t.Fatal("修改了源场景")
	}
	u := scene.units
	if u.pinKey("U1.15", ".") != "U1_UNIT8.15" || u.pinKey("U1:2", ":") != "U1_UNIT1:2" {
		t.Fatal("引脚错配")
	}
	cs[0], cs[7] = cs[7], cs[0]
	if err := u.bind(append([]layoutComp(nil), cs...)); err != nil {
		t.Fatal(err)
	}
	cs[0].UniqueID = "other"
	if zaIndexUnits(cs) != nil || u.bind(cs) == nil {
		t.Fatal("同名异件必须拒绝")
	}
	cs[0].UniqueID = "uid"
	cs[0].Pins[0].Number = "1"
	if zaIndexUnits(cs) != nil || u.bind(cs) == nil {
		t.Fatal("重复引脚必须拒绝")
	}
}

func TestZaUnitConnectedParts(t *testing.T) {
	cs, wires := zaSynthScene()
	cs[0].UniqueID = "same"
	cs[1].Designator, cs[1].UniqueID = "U1", "same"
	for i := range cs[1].Pins {
		cs[1].Pins[i].Number = fmt.Sprint(i + 9)
	}
	in := zaInput{comps: cs, wires: wires, nets: zaNetSource{
		project: func() (map[string]bool, bool) { return map[string]bool{}, true },
		pinNet:  func() (map[string]string, bool) { return map[string]string{"U1:11": "VCC", "U1:12": "GND"}, true },
	}}
	out, scene := zaPlanMode(t, in, zaDecoupleAll)
	if out.Verdict != "pass" || out.ApplyRefusal != "" {
		t.Fatalf("%s %s", out.Verdict, out.ApplyRefusal)
	}
	pins, _ := scene.source.nets.pinNet()
	if pins["U1_UNIT2:11"] != "VCC" {
		t.Fatalf("%v", pins)
	}
	got := map[string]string{}
	for _, m := range scene.execs {
		for _, term := range m.Terms {
			got[m.PrimID+":"+term.Pin] = term.Net
		}
	}
	for k, n := range map[string]string{"id-U1:2": "VCC", "id-U1:3": "GND", "id-U2:11": "VCC", "id-U2:12": "GND"} {
		if got[k] != n {
			t.Fatalf("%s: %v", k, got)
		}
	}
}

func TestZaNoPhantomGroup(t *testing.T) {
	out := &zoneArrangeOut{UnitKeys: map[string]string{"p": "U1_UNIT1"}, Zones: []zoneArrangeZoneOut{
		{Name: "auto_U1_UNIT1", Origin: zaOriginAuto, Groups: []zfPlacedGroup{{Designator: "U1_UNIT1"}, {Designator: "C4"}}},
		{Name: "auto_R2", Origin: zaOriginAuto, Groups: []zfPlacedGroup{{Designator: "R2"}}},
	}}
	names := zaRegisterAutoGroups(&pcbStageState{}, "doc", out)
	if len(names) != 1 || names[0] != "R2" {
		t.Fatalf("规划键不应登记为位号: %v", names)
	}
}
