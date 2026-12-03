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
	if !reflect.DeepEqual(ties[0].Pins, want) {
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

// 短接符随与它相连的区一起摆:规划里是区的一个成员,两端各有端子;登记分组时不写进去。
func TestZoneShortSymbolIsPlacedWithItsZone(t *testing.T) {
	// 一颗 4 脚芯片,左侧两只脚经短接符相连(两段导线都没有名字);右侧两只脚接电源和地。
	box := func(x0, y0, x1, y1 float64) *layoutBBox { return &layoutBBox{MinX: x0, MinY: y0, MaxX: x1, MaxY: y1} }
	comps := []layoutComp{
		{ID: "sheet", ComponentType: "sheet", AnchorAvailable: true, BBox: box(0, 0, 1170, 825)},
		{ID: "u", Designator: "U2", ComponentType: "part", X: 600, Y: 580, AnchorAvailable: true, BBox: box(574.5, 564.5, 625.5, 595.5),
			Pins: []layoutPin{{Number: "2", X: 565, Y: 585}, {Number: "3", X: 565, Y: 575}, {Number: "1", X: 635, Y: 585}, {Number: "4", X: 635, Y: 575}}},
		{ID: "short1", ComponentType: schShortSymbolType, X: 525, Y: 585, AnchorAvailable: true, BBox: box(519.5, 581.5, 530.5, 588.5),
			Pins: []layoutPin{{Number: "2", X: 535, Y: 585}, {Number: "1", X: 515, Y: 585}}},
		{ID: "f1", ComponentType: "netflag", Net: "+3V3", X: 655, Y: 585, AnchorAvailable: true, BBox: box(655, 580, 665, 590)},
		{ID: "f2", ComponentType: "netflag", Net: "GND", X: 655, Y: 575, AnchorAvailable: true, BBox: box(655, 570, 665, 580)},
	}
	seg := func(id string, pts ...float64) schGroupWire {
		w := schGroupWire{ID: id, Points: pts}
		for i := 0; i+3 < len(pts); i += 4 {
			w.ObservedSegments = append(w.ObservedSegments, [4]float64{pts[i], pts[i+1], pts[i+2], pts[i+3]})
		}
		return w
	}
	wires := []schGroupWire{
		seg("ta", 565, 585, 535, 585),
		seg("tb", 565, 575, 505, 575, 505, 575, 505, 585, 505, 585, 515, 585),
		seg("p1", 635, 585, 655, 585), seg("p4", 635, 575, 655, 575),
	}
	grouped := map[string]*schZoneClaim{"core": {Parts: []string{"U2"}}}
	before := len(grouped["core"].Parts)
	placedZones, placed := zaPlaceShorts(grouped, comps, wires)
	if !reflect.DeepEqual(placed, map[string]string{"short1": "SHORT1"}) {
		t.Fatalf("应随区摆放:%v", placed)
	}
	if len(grouped["core"].Parts) != before || len(placedZones["core"].Parts) != before+1 {
		t.Fatalf("成员只加在副本上:%d → %d / %d", before, len(grouped["core"].Parts), len(placedZones["core"].Parts))
	}
	pc := zaShortsAsParts(comps, placed)
	vc, vw, dec := zaDecoupleWires(pc, wires)
	names := map[string][]string{}
	for _, d := range dec {
		names[d.Net] = d.Pins
	}
	if !reflect.DeepEqual(names["U2_2"], []string{"SHORT1:2", "U2:2"}) || !reflect.DeepEqual(names["U2_3"], []string{"SHORT1:1", "U2:3"}) {
		t.Fatalf("短接符两端随各自的导线解耦,名字取自 U2:%v", names)
	}
	ties, err := zaShortTies(comps, wires, dec)
	if err != nil || len(ties) != 1 || ties[0].Pins[0].Net != "U2_2" || ties[0].Pins[1].Net != "U2_3" {
		t.Fatalf("短接符两端:%v %+v", err, ties)
	}
	opts := defaultPartitionOpts()
	out, err := planZoneArrangeScene(placedZones, vc, vw, nil, opts)
	if err != nil || out.Verdict != "pass" {
		t.Fatalf("规划:%v %v", err, out)
	}
	execs, _, err := zaaBuildExec(out, &zaScene{comps: vc, wires: vw}, opts)
	if err != nil {
		t.Fatalf("落地硬门:%v", err)
	}
	var short *zaaMemberExec
	for i := range execs {
		if execs[i].Desig == "SHORT1" {
			short = &execs[i]
		}
	}
	if short == nil || short.PrimID != "short1" || short.Rotate || len(short.Terms) != 2 {
		t.Fatalf("短接符的执行指令:%+v", short)
	}
	got := map[string]string{}
	for _, term := range short.Terms {
		got[term.Pin] = term.Net + "/" + term.Dir + "/" + term.Jog
	}
	if !reflect.DeepEqual(got, map[string]string{"2": "U2_2/right/", "1": "U2_3/left/"}) {
		t.Fatalf("短接符两端的端子:%v", got)
	}
	// 内核的网表快照里没有替身引脚:改名表不带它。
	for ref := range zaTiePinNets(&zoneArrangeOut{Decoupled: dec}, ties) {
		if strings.HasPrefix(ref, zaShortPrefix) {
			t.Fatalf("改名表里有替身引脚 %s", ref)
		}
	}
	// 登记自动分组时不把替身位号写进去。
	st := &pcbStageState{}
	for i := range out.Zones {
		out.Zones[i].Origin = zaOriginAuto
	}
	zaRegisterAutoGroups(st, "doc", out)
	for _, g := range st.GroupsForPage("doc") {
		for _, m := range g.Members {
			if zaIsShortPart(m) {
				t.Fatalf("替身位号被登记了:%v", g.Members)
			}
		}
	}
	if !zaIsShortPart("SHORT12") || zaIsShortPart("SHORT") || zaIsShortPart("SHORTY1") || zaIsShortPart("U2") {
		t.Fatal("替身位号判定不符")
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

// 留在原位的短接符和只挂在它身上的短桩、端口不算进任何区的实测框;挂在器件引脚
// 导线上的标记、随区摆放的短接符(已当作成员)不受影响。
func TestZoneLandedCheckIgnoresShortSymbolsKeptInPlace(t *testing.T) {
	box := func(x0, y0, x1, y1 float64) *layoutBBox { return &layoutBBox{MinX: x0, MinY: y0, MaxX: x1, MaxY: y1} }
	comps := []layoutComp{
		{ID: "u", Designator: "U2", ComponentType: "part", X: 600, Y: 580, AnchorAvailable: true, BBox: box(574.5, 564.5, 625.5, 595.5),
			Pins: []layoutPin{{Number: "2", X: 565, Y: 585}}},
		{ID: "pu", ComponentType: "netport", Net: "TA", X: 545, Y: 585, AnchorAvailable: true, BBox: box(505, 580, 545, 590)},
		{ID: "short1", ComponentType: schShortSymbolType, X: 525, Y: 640, AnchorAvailable: true, BBox: box(519.5, 636.5, 530.5, 643.5),
			Pins: []layoutPin{{Number: "2", X: 535, Y: 640}, {Number: "1", X: 515, Y: 640}}},
		{ID: "pa", ComponentType: "netport", Net: "TA", X: 555, Y: 640, AnchorAvailable: true, BBox: box(555, 635, 595, 645)},
		{ID: "pb", ComponentType: "netport", Net: "TB", X: 495, Y: 640, AnchorAvailable: true, BBox: box(455, 635, 495, 645)},
	}
	wires := []schGroupWire{
		{ID: "wu", Points: []float64{565, 585, 545, 585}, ObservedSegments: [][4]float64{{565, 585, 545, 585}}},
		{ID: "wa", Points: []float64{535, 640, 555, 640}, ObservedSegments: [][4]float64{{535, 640, 555, 640}}},
		{ID: "wb", Points: []float64{515, 640, 495, 640}, ObservedSegments: [][4]float64{{515, 640, 495, 640}}},
	}
	withShort, _ := buildSchClusters(comps, wires)
	gc, gw := zaWithoutLooseShorts(comps, wires)
	without, _ := buildSchClusters(gc, gw)
	if len(gc) != 2 || len(gw) != 1 || gc[1].ID != "pu" {
		t.Fatalf("应只留下器件和它自己的端口:%d 件 %d 线", len(gc), len(gw))
	}
	if len(withShort) != 1 || len(without) != 1 || withShort[0].Box.MaxY <= without[0].Box.MaxY || without[0].Box.MaxY > 596 {
		t.Fatalf("留在原位的短接符不该撑大 U2 的实测框:带 %v / 不带 %v", withShort[0].Box, without[0].Box)
	}
	// 随区摆放的短接符已被当作成员(part),不在剔除之列。
	pc, pw := zaWithoutLooseShorts(zaShortsAsParts(comps, map[string]string{"short1": "SHORT1"}), wires)
	if len(pc) != len(comps) || len(pw) != len(wires) {
		t.Fatalf("随区摆放的短接符被剔除了:%d 件 %d 线", len(pc), len(pw))
	}
}
