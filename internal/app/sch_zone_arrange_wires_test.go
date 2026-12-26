package app

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/zhoushoujianwork/easyeda-agent/internal/schguard"
)

// testdata/zone_arrange_usb_ldo_scene.json:一页 USB 5V → 3.3V LDO 加指示灯,agent 在
// DEV 上按一句话需求画出来的(2026-12-16)。坐标单位 0.01 inch、y 向上;器件、引脚、
// 引脚朝向、导线取自该页的 `sch geometry` 与页面源,标记的 bbox 按 markerBBoxProfile
// 补(页面源不带)。图元 id 已换成顺序编号,不含工程、账号或路径信息。
//
// 那一次 agent 规划 pass 却没落地:J201.A5–R201、J201.B5–R202、R203–D201 三条直连会被
// 拆成端口。
func zaLdoInput(t *testing.T) zaInput {
	t.Helper()
	in, err := readZoneArrangeScene("testdata/zone_arrange_usb_ldo_scene.json")
	if err != nil {
		t.Fatal(err)
	}
	return in
}

func zaPlanMode(t *testing.T, in zaInput, mode zaDecoupleMode) (*zoneArrangeOut, *zaScene) {
	t.Helper()
	out, scene, err := planZoneArrangeInput(in, defaultPartitionOpts(), nil, zaAutoReq{On: true}, mode)
	if err != nil {
		t.Fatal(err)
	}
	return out, scene
}

// 夹具另有一棵带标记的 LDO_3V3 树。三条普通直连的试布仍须完整，
// 整页写入则必须报告这棵树会被拆散。
const zaLdoMarkedRefusal = "带标记的区内直连会被拆成独立端子，拒绝落地：auto_U201 LDO_3V3 [C202:2 U201:5]"

func TestZoneArrangeKeepsWiresInsideAZone(t *testing.T) {
	out, scene := zaPlanMode(t, zaLdoInput(t), zaDecoupleCrossZone)
	if out.Verdict != "pass" || out.ApplyRefusal != zaLdoMarkedRefusal {
		t.Fatalf("verdict=%s applyRefusal=%q", out.Verdict, out.ApplyRefusal)
	}
	if len(out.Decoupled) != 0 || len(out.WireFallbacks) != 0 {
		t.Fatalf("三条区内直连都该保留:decoupled=%+v fallbacks=%+v", out.Decoupled, out.WireFallbacks)
	}
	var got []string
	for _, k := range out.KeptWires {
		got = append(got, strings.Join(k.Pins, "-"))
	}
	if want := []string{"D201:1-R203:1", "J201:A5-R201:2", "J201:B5-R202:2"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("保留的直连:%v,应为 %v", got, want)
	}

	// 独立复核画出来的线:端点就是落位后的引脚,整页过几何守卫,异网不相接。
	read, err := zaLandedRead(out, scene)
	if err != nil {
		t.Fatal(err)
	}
	var comps []any
	for _, c := range scene.planned.parts {
		pins := []any{}
		for _, p := range c.Pins {
			pins = append(pins, map[string]any{"pinNumber": p.Number, "x": p.X, "y": p.Y, "rotation": *p.Rotation})
		}
		comps = append(comps, map[string]any{"componentType": "part", "designator": c.Designator, "primitiveId": c.ID, "pins": pins,
			"bbox": map[string]any{"minX": c.BBox.MinX, "minY": c.BBox.MinY, "maxX": c.BBox.MaxX, "maxY": c.BBox.MaxY}})
	}
	if f := schguard.AnalyzeWireGeometry(map[string]any{"components": comps, "wires": read["wires"], "wiresAvailable": true}); len(f) > 0 {
		t.Fatalf("几何守卫有 %d 条发现,首条 %s %s", len(f), f[0].Type, f[0].Message)
	}
	seg := func(w any) (string, [2]float64, [2]float64) {
		m := w.(map[string]any)
		return m["net"].(string), [2]float64{m["x0"].(float64), m["y0"].(float64)}, [2]float64{m["x1"].(float64), m["y1"].(float64)}
	}
	ws := read["wires"].([]any)
	for i := range ws {
		na, a, b := seg(ws[i])
		for j := range ws[:i] {
			if nb, c, d := seg(ws[j]); na != nb && plSegmentsContact(a, b, c, d) {
				t.Fatalf("%s 与 %s 的导线相接:%v-%v / %v-%v", na, nb, a, b, c, d)
			}
		}
	}
	// 落位后的页面读回来,三棵树都是真实导线。
	landedC, landedW := zaLandedComps(out, scene)
	if lost := zaKeptTreeErrors(out.KeptWires, landedC, landedW); len(lost) != 0 {
		t.Fatalf("断言②应绿:%v", lost)
	}
	// 指示灯区只靠保留的导线相连:继续受 peripheral-not-direct 检查。USB 区的 C201 靠
	// 同名旗相连,仍记为按标签连接。
	for _, z := range out.Zones {
		if want := z.Name == "auto_misc_D201"; z.WireJoined != want {
			t.Fatalf("区 %s 的 wireJoined=%v", z.Name, z.WireJoined)
		}
	}
	st := &pcbStageState{}
	zaRegisterAutoGroups(st, "doc", out)
	for _, g := range st.GroupsForPage("doc") {
		if g.LabelJoined != (g.Name != "misc_D201") {
			t.Fatalf("组 %s 的 labelJoined=%v", g.Name, g.LabelJoined)
		}
	}
	if f := peripheralDirectFindingsFor(read, st.GroupsForPage("doc")); len(f) != 0 {
		t.Fatalf("落地后的组不该报 peripheral-not-direct:%+v", f)
	}

	// 同一输入两次规划逐字节相同;少一段导线就不是同一份方案。
	again, _ := zaPlanMode(t, zaLdoInput(t), zaDecoupleCrossZone)
	if same, err := samePlan(out, again); err != nil || !same {
		t.Fatalf("同一场景的两次规划不同(err=%v)", err)
	}
	raw, _ := json.Marshal(out)
	var edited zoneArrangeOut
	if err := json.Unmarshal(raw, &edited); err != nil {
		t.Fatal(err)
	}
	if same, _ := samePlan(out, &edited); !same {
		t.Fatal("方案写出再读回应当相同")
	}
	edited.KeptWires[0].Wires[0][0][0] += 5
	if same, _ := samePlan(out, &edited); same {
		t.Fatal("改了保留导线的折线,--plan 核对却没发现")
	}
}

// zaLandedComps is the planned page as a later read would give it.
func zaLandedComps(out *zoneArrangeOut, scene *zaScene) ([]layoutComp, []schGroupWire) {
	var comps []layoutComp
	var wires []schGroupWire
	add := func(id string, pts [][2]float64) {
		w := schGroupWire{ID: id}
		for _, p := range pts {
			w.Points = append(w.Points, p[0], p[1])
		}
		wires = append(wires, w)
	}
	for _, c := range scene.planned.parts {
		comps = append(comps, c)
	}
	comps = append(comps, scene.planned.marks...)
	for _, s := range scene.planned.stubs {
		add("stub-"+s.Member, s.Points)
	}
	for _, k := range out.KeptWires {
		for i, w := range k.Wires {
			add(strings.Join(k.Pins, "-")+string(rune('a'+i)), w)
		}
	}
	return comps, wires
}

// 引脚分在两个区的直连改端口;--decouple-all-wires 全部改端口;不带开关照旧拒绝。
func TestZoneArrangeDecouplesOnlyWiresThatLeaveTheZone(t *testing.T) {
	split := func() zaInput {
		in := zaLdoInput(t)
		in.zones = map[string]*schZoneClaim{"LED": {Zone: "LED", Parts: []string{"D201"}}, "LIMIT": {Zone: "LIMIT", Parts: []string{"R203"}}}
		return in
	}
	out, _ := zaPlanMode(t, split(), zaDecoupleCrossZone)
	if out.Verdict != "pass" || out.ApplyRefusal != zaLdoMarkedRefusal {
		t.Fatalf("verdict=%s applyRefusal=%q", out.Verdict, out.ApplyRefusal)
	}
	if len(out.Decoupled) != 1 || strings.Join(out.Decoupled[0].Pins, " ") != "D201:1 R203:1" || len(out.KeptWires) != 2 {
		t.Fatalf("跨区的一条应改端口、另两条保留:decoupled=%+v kept=%d", out.Decoupled, len(out.KeptWires))
	}
	if len(out.WireFallbacks) != 0 {
		t.Fatalf("跨区改端口不算退回:%+v", out.WireFallbacks)
	}
	all, _ := zaPlanMode(t, zaLdoInput(t), zaDecoupleAll)
	if all.Verdict != "pass" || all.ApplyRefusal != zaLdoMarkedRefusal || len(all.Decoupled) != 3 || len(all.KeptWires) != 0 {
		t.Fatalf("全部改端口:verdict=%s refusal=%q decoupled=%d kept=%d", all.Verdict, all.ApplyRefusal, len(all.Decoupled), len(all.KeptWires))
	}
	plain, _ := zaPlanMode(t, zaLdoInput(t), zaDecoupleNone)
	if !strings.Contains(plain.ApplyRefusal, "普通导线直连") || len(plain.KeptWires) != 0 {
		t.Fatalf("不带开关应拒绝落地:%q", plain.ApplyRefusal)
	}
}

// 引脚没有实测朝向就画不了线:改端口,并逐条写出树、引脚和原因。
func TestZoneArrangeFallsBackToPortsWithAReason(t *testing.T) {
	in := zaLdoInput(t)
	for i := range in.comps {
		if in.comps[i].Designator == "R202" {
			for j := range in.comps[i].Pins {
				in.comps[i].Pins[j].Rotation = nil
			}
		}
	}
	out, _ := zaPlanMode(t, in, zaDecoupleCrossZone)
	if out.Verdict != "pass" || out.ApplyRefusal != zaLdoMarkedRefusal || len(out.KeptWires) != 2 || len(out.Decoupled) != 1 {
		t.Fatalf("verdict=%s refusal=%q kept=%d decoupled=%+v", out.Verdict, out.ApplyRefusal, len(out.KeptWires), out.Decoupled)
	}
	if len(out.WireFallbacks) != 1 {
		t.Fatalf("应有一条退回记录:%+v", out.WireFallbacks)
	}
	f := out.WireFallbacks[0]
	if !reflect.DeepEqual(f.Pins, []string{"J201:B5", "R202:2"}) || f.Zone != "auto_J201" || !strings.Contains(f.Reason, "R202:2") {
		t.Fatalf("退回记录不全:%+v", f)
	}
}

// 落地核对:少画、只靠同名端口接上、或混进别的引脚,都不算保留为导线。
func TestZoneKeptTreeErrors(t *testing.T) {
	kept := []zaKeptWire{{Zone: "z", Pins: []string{"R1:2", "U1:3"}, Wires: [][][2]float64{{{10, 0}, {50, 0}}}}}
	part := func(d, pin string, x float64) layoutComp {
		return layoutComp{ID: d, Designator: d, ComponentType: "part", Pins: []layoutPin{{Number: pin, X: x}}}
	}
	port := layoutComp{ID: "p", ComponentType: "netport", Net: "S", X: 30, AnchorAvailable: true}
	wire := []schGroupWire{{ID: "w", Points: []float64{10, 0, 50, 0}}}
	comps := []layoutComp{part("R1", "2", 10), part("U1", "3", 50)}
	for name, tc := range map[string]struct {
		comps []layoutComp
		wires []schGroupWire
		ok    bool
	}{
		"画回了":     {comps, wire, true},
		"没有导线":    {comps, nil, false},
		"断成两段":    {comps, []schGroupWire{{ID: "a", Points: []float64{10, 0, 20, 0}}, {ID: "b", Points: []float64{40, 0, 50, 0}}}, false},
		"树上挂了端口":  {append(append([]layoutComp(nil), comps...), port), wire, false},
		"混进别的引脚":  {append(append([]layoutComp(nil), comps...), part("C1", "1", 30)), wire, false},
		"远处的端口不碍": {append(append([]layoutComp(nil), comps...), layoutComp{ID: "q", ComponentType: "netport", X: 300, AnchorAvailable: true}), wire, true},
	} {
		if lost := zaKeptTreeErrors(kept, tc.comps, tc.wires); (len(lost) == 0) != tc.ok {
			t.Errorf("%s:%v", name, lost)
		}
	}
	if fresh := zaNewDirectFindings([]checkFinding{{Designator: "U1", Message: "旧"}}, []checkFinding{{Designator: "U1", Message: "旧"}, {Designator: "J1", Message: "新"}}); !reflect.DeepEqual(fresh, []string{"新"}) {
		t.Fatalf("新增的未直连:%v", fresh)
	}
}

// LED 符号竖放时本体仍宽大于高:引脚已在上下两侧,不能再转一次。
func TestZoneFollowKeepsAnUprightWideBody(t *testing.T) {
	out, scene := zaPlanMode(t, zaLdoInput(t), zaDecoupleAll)
	for _, z := range out.Zones {
		for _, g := range z.Groups {
			if g.Designator == "D201" && g.Rotated {
				t.Fatal("D201 已经是竖的,方案又把它转 90°")
			}
			if strings.HasPrefix(g.Designator, "R20") && g.Designator != "R203" && !g.Rotated {
				t.Fatalf("%s 横放,应转竖", g.Designator)
			}
		}
	}
	if _, err := zaPlanScene(scene, scene.execs); err != nil {
		t.Fatalf("落位后的姿态算不出来:%v", err)
	}
}

// 内核:计划导线在落位后画出,它的引脚不再接标记;平台给无名导线换了名字也判得一致。
func TestMoveKernelDrawsPlannedWires(t *testing.T) {
	scene := func() *fakeMoveOps {
		f := kernelFixture()
		f.comps[1].Pins = append(f.comps[1].Pins, layoutPin{Number: "2", X: 505, Y: 500})
		f.netSeq = []map[string]map[string]bool{
			{"5V": {"R1.1": true}, "$1N3": {"R1.2": true, "U9.1": true}},
			{"5V": {"R1.1": true}, "$1N8": {"R1.2": true, "U9.1": true}},
		}
		f.comps = f.comps[:3]
		f.wires = []schGroupWire{f.wires[0], {ID: "w2", Points: []float64{105, 100, 105, 500, 495, 500}}}
		return f
	}
	items := func() []moveItem {
		none := func([]layoutPin) ([]moveConnTerm, error) { return nil, nil }
		return []moveItem{{Designator: "R1", HasTarget: true, X: 100, Y: 100, Terms: none}, {Designator: "U9", HasTarget: true, X: 500, Y: 500, Terms: none}}
	}
	tree := moveWireTree{Name: "U9_1", Pins: map[string][2]float64{"R1:2": {105, 100}, "U9:1": {495, 500}},
		Lines: [][][2]float64{{{105, 100}, {105, 500}, {495, 500}}}}
	opts := kernelTestOpts()
	opts.PinNets = map[string]string{"R1:2": "U9_1", "U9:1": "U9_1"}
	opts.Wires = []moveWireTree{tree}

	f := scene()
	if _, err := schMoveKernelWith(f, items(), opts); err != nil {
		t.Fatalf("导线画回、网表一致,不该报错:%v", err)
	}
	if !reflect.DeepEqual(f.polylines, tree.Lines) {
		t.Fatalf("画出的折线:%v", f.polylines)
	}
	for _, l := range f.log {
		if strings.HasPrefix(l, "autoconnect ") && (strings.Contains(l, "R1:2") || strings.Contains(l, "U9:1")) {
			t.Fatalf("导线的引脚又接了标记:%s", l)
		}
	}

	// 引脚没落在方案位置:不画,引脚按标记接回,并说明。
	f = scene()
	off := tree
	off.Pins = map[string][2]float64{"R1:2": {125, 100}, "U9:1": {495, 500}}
	opts.Wires = []moveWireTree{off}
	rep, _ := schMoveKernelWith(f, items(), opts)
	if len(f.polylines) != 0 || f.calls("autoconnect R1:2,U9:1") == 0 && f.calls("autoconnect ") == 0 {
		t.Fatalf("引脚不在方案位置却画了线,或没按标记接回:%v", f.log)
	}
	if !strings.Contains(strings.Join(rep.Notes, " "), "没有画回导线") {
		t.Fatalf("没说明哪条导线没画回:%v", rep.Notes)
	}
	if !reflect.DeepEqual(rep.WiresNotDrawn, []int{0}) {
		t.Fatalf("没画回的树要报给调用方(apply 据此改记 wireFallbacks):%v", rep.WiresNotDrawn)
	}

	// 网上多出别的引脚时改名不掩盖它。
	live := map[string]map[string]bool{"$1N8": {"R1.2": true, "U9.1": true, "C1.1": true}}
	if got := moveKernelNameWires(live, []moveWireTree{tree}); !got["U9_1"]["C1.1"] {
		t.Fatalf("多出的引脚不见了:%v", got)
	}
	if got := moveKernelNameWires(map[string]map[string]bool{"$1": {"R1.2": true}, "$2": {"U9.1": true}}, []moveWireTree{tree}); got["U9_1"] != nil {
		t.Fatalf("两只脚分在两张网上,却被当成一张:%v", got)
	}
}

func TestZaMoveWireTreesNamesUnnamedTrees(t *testing.T) {
	out, scene := zaPlanMode(t, zaLdoInput(t), zaDecoupleCrossZone)
	trees, err := zaMoveWireTrees(out, scene, func() (map[string]bool, error) { return map[string]bool{"J201_A5": true}, nil })
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tr := range trees {
		if tr.Net != "" || len(tr.Pins) != 2 {
			t.Fatalf("无名导线应不带网名画出:%+v", tr)
		}
		names = append(names, tr.Name)
	}
	if !reflect.DeepEqual(names, []string{"D201_1", "J201_A5_2", "J201_B5"}) {
		t.Fatalf("对账用名:%v", names)
	}
	if _, err := zaMoveWireTrees(out, scene, func() (map[string]bool, error) { return nil, errors.New("读不到") }); err == nil || !strings.Contains(err.Error(), "未改动画布") {
		t.Fatalf("读不到全工程网络名应在动画布前停下:%v", err)
	}
}

func TestSchCompactWaiveRefusal(t *testing.T) {
	out, _ := zaPlanMode(t, zaUnmarkedBranchInput(t), zaDecoupleCrossZone)
	if why := schCompactWaiveRefusal(out, nil); !strings.Contains(why, "不接受豁免") || !strings.Contains(why, "--by-user") || !strings.Contains(why, "--apply --plan") {
		t.Fatalf("能落地的方案应拒绝豁免并指出落地命令:%q", why)
	}
	for name, o := range map[string]*zoneArrangeOut{
		"blocked": {Verdict: "blocked"},
		"拒绝落地":    {Verdict: "pass", ApplyRefusal: "断言①红"},
		"有直连退回端口": {Verdict: "pass", WireFallbacks: []zaWireFallback{{Pins: []string{"R1:1", "U1:2"}, Reason: "画不通"}}},
	} {
		if why := schCompactWaiveRefusal(o, nil); why != "" {
			t.Errorf("%s:应接受豁免,却拒绝:%s", name, why)
		}
	}
	if why := schCompactWaiveRefusal(nil, &zoneArrangePhaseAError{Zone: "U1", Err: errors.New("摆不开")}); why != "" {
		t.Errorf("区内排不出来是豁免理由:%s", why)
	}
	if why := schCompactWaiveRefusal(nil, &schCompactPlanError{Err: errors.New("自动分组失败")}); why != "" {
		t.Fatalf("页面读到了但规划不出来,算不能落地:%s", why)
	}
	if why := schCompactWaiveRefusal(nil, errors.New("daemon 没响应")); !strings.Contains(why, "daemon 没响应") {
		t.Errorf("读不到页面不能当成落不了地:%q", why)
	}
}

// 13 件的单片机区(ceshi P1):三脚的复位、晶振网络和绕到另一侧的 BOOT0 也都保留。
// 这份读数没有引脚朝向,按引脚所在的本体边补。
func TestZoneArrangeKeepsMultiPinWireTrees(t *testing.T) {
	zones, comps, wires := zaP1Scene(t)
	for i := range comps {
		for j, p := range comps[i].Pins {
			r := bapDirRotation(zfPointSideOf(*comps[i].BBox, p.X, p.Y))
			comps[i].Pins[j].Rotation = &r
		}
	}
	out, scene := zaPlanMode(t, zaInput{project: "ceshi", zones: zones, comps: comps, wires: wires, noteSizes: map[string]zoneNoteSize{}}, zaDecoupleCrossZone)
	if out.Verdict != "pass" || !strings.Contains(out.ApplyRefusal, "+3V3 [C1:1 C3:1 U1:4]") || len(out.KeptWires) != 4 || len(out.WireFallbacks) != 0 {
		t.Fatalf("verdict=%s refusal=%q kept=%d fallbacks=%+v", out.Verdict, out.ApplyRefusal, len(out.KeptWires), out.WireFallbacks)
	}
	landedC, landedW := zaLandedComps(out, scene)
	if lost := zaKeptTreeErrors(out.KeptWires, landedC, landedW); len(lost) != 0 {
		t.Fatalf("断言②应绿:%v", lost)
	}
	for _, z := range out.Zones {
		for _, g := range z.Groups {
			if g.Terms == nil {
				t.Fatalf("%s 两脚都是导线,terms 应为空数组而不是 null", g.Designator)
			}
		}
	}
}

// 一棵树画到一半失败:已画的线删掉并回读确认,不留半截导线。
func TestDrawPlannedWiresRemovesAHalfDrawnTree(t *testing.T) {
	f := &fakeMoveOps{comps: []layoutComp{
		{Designator: "R1", Pins: []layoutPin{{Number: "2", X: 105, Y: 100}}},
		{Designator: "U9", Pins: []layoutPin{{Number: "1", X: 495, Y: 500}, {Number: "2", X: 495, Y: 520}}},
	}, polyFailAfter: 1}
	tree := moveWireTree{Name: "T", Pins: map[string][2]float64{"R1:2": {105, 100}, "U9:1": {495, 500}, "U9:2": {495, 520}},
		Lines: [][][2]float64{{{105, 100}, {105, 500}, {495, 500}}, {{495, 500}, {495, 520}}}}
	drawn, notes := drawPlannedWires(f, []moveWireTree{tree}, 0)
	if len(drawn) != 0 || len(notes) != 1 {
		t.Fatalf("失败的树不该算画回:drawn=%v notes=%v", drawn, notes)
	}
	if segs, _, _ := f.wireSnapshot(); len(segs) != 0 {
		t.Fatalf("半画的导线还在页面上:%v", segs)
	}
	if f.calls("delete poly-1") != 1 || f.calls("present left=0") != 1 {
		t.Fatalf("没有删除并回读:%v", f.log)
	}
}

// 平台报失败但线其实落了(超时):重试前复读页面,不再画第二根。
func TestDrawPlannedWiresDoesNotDoubleALandedLine(t *testing.T) {
	f := &fakeMoveOps{comps: []layoutComp{
		{Designator: "R1", Pins: []layoutPin{{Number: "2", X: 105, Y: 100}}},
		{Designator: "U9", Pins: []layoutPin{{Number: "1", X: 495, Y: 500}}},
	}, polyLandsAnyway: 1}
	tree := moveWireTree{Name: "T", Pins: map[string][2]float64{"R1:2": {105, 100}, "U9:1": {495, 500}},
		Lines: [][][2]float64{{{105, 100}, {105, 500}, {495, 500}}}}
	drawn, notes := drawPlannedWires(f, []moveWireTree{tree}, 0)
	if len(notes) != 0 || len(drawn) != 2 {
		t.Fatalf("线已落地,该算画回:drawn=%v notes=%v", drawn, notes)
	}
	if len(f.polylines) != 1 {
		t.Fatalf("同一条线画了 %d 次", len(f.polylines))
	}
}
