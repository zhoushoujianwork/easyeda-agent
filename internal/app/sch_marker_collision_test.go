package app

import (
	"testing"

	"github.com/zhoushoujianwork/easyeda-agent/internal/schguard"
)

// Minimal native P2 geometry from one fresh complete snapshot. The two marker
// symbols and the GND text estimate are retained; R210 and its SIM_VDD flag sit
// 10 lower than in the snapshot, because the sideways flag's upright name
// (sideFlagTextBand, measured 2026-12-17) would otherwise cross the GND stub.
func markerCollisionP2Fixture() ([]layoutComp, []schGroupWire) {
	gndRotation, simRotation := 270.0, 90.0
	comps := []layoutComp{
		clPart("J201", 1389.5, 359.5, 1440.5, 450.5, [2]float64{1380, 400}),
		clPart("R210", 1339.5, 370.5, 1360.5, 379.5, [2]float64{1330, 375}),
		{ID: "gnd-marker", ComponentType: "netflag", Net: "GND", X: 1255, Y: 400, AnchorAvailable: true, Rotation: &gndRotation,
			BBox: &layoutBBox{MinX: 1235.5, MinY: 389.5, MaxX: 1245.5, MaxY: 410.5}},
		{ID: "sim-vdd-marker", ComponentType: "netflag", Net: "SIM_VDD", X: 1280, Y: 375, AnchorAvailable: true, Rotation: &simRotation,
			BBox: &layoutBBox{MinX: 1269.5, MinY: 369.5, MaxX: 1275.5, MaxY: 380.5}},
	}
	wires := []schGroupWire{
		{ID: "gnd-stub", Points: []float64{1380, 400, 1255, 400}, ObservedSegments: [][4]float64{{1380, 400, 1255, 400}}},
		{ID: "sim-stub", Points: []float64{1330, 375, 1280, 375}, ObservedSegments: [][4]float64{{1330, 375, 1280, 375}}},
	}
	return comps, wires
}

func TestMarkerCollisionP2EmptyUnionCorner(t *testing.T) {
	comps, wires := markerCollisionP2Fixture()
	gnd, sim := comps[2], comps[3]
	band, simBand := flagTextBand(gnd), flagTextBand(sim)
	if band == nil || simBand == nil || boxesIntersect(*band, *simBand) || boxesIntersect(*band, *sim.BBox) {
		t.Fatal("fixture: the two names stand apart")
	}
	cs, unowned := buildSchClusters(comps, wires)
	if unowned != 0 {
		t.Fatalf("fresh owned marker geometry became unowned: %d", unowned)
	}
	if got := judgeSchClusters(cs, nil, 0); len(got) != 0 {
		t.Fatalf("no marker text or symbol is occupied by another: %+v", got)
	}
	// The sideways 5V flag's symbol and upright name leave an empty corner in
	// their joint envelope (beside the symbol, along the name): something there
	// touches the envelope but neither the symbol nor the text.
	corner := layoutComp{ID: "corner-label", ComponentType: "netlabel", Net: "SIG", X: 1273, Y: 387,
		BBox: &layoutBBox{MinX: 1271, MinY: 385, MaxX: 1275, MaxY: 390}}
	x, y, hit := overlapExtent(markerJudgeBBox(sim), *corner.BBox)
	if !hit || x <= 0 || y <= 0 {
		t.Fatalf("corner must lie inside the envelope: hit=%v x=%v y=%v", hit, x, y)
	}
	// eps=0 proves this comes from actual occupancy, not the checker's eps floor.
	if got := markerOverlapFindings([]layoutComp{sim, corner}, 0); len(got) != 0 {
		t.Fatalf("checker must judge symbol and text separately, not their envelope: %+v", got)
	}
}

func TestMarkerCollisionPreservesTerminalEnvelopeAndSheetGuard(t *testing.T) {
	comps, wires := markerCollisionP2Fixture()
	cs, _ := buildSchClusters(comps, wires)
	var j *schCluster
	for i := range cs {
		if cs[i].Designator == "J201" {
			j = &cs[i]
		}
	}
	if j == nil || j.Markers != 1 || len(j.Typed) != len(j.Members) {
		t.Fatalf("legacy marker count/member alignment changed: %+v", j)
	}
	envelope := markerJudgeBBox(comps[2])
	seen := 0
	for i, member := range j.Typed {
		if member.Kind != "netflag" {
			continue
		}
		seen++
		if member.BBox != envelope || j.Members[i] != envelope || len(member.CollisionBoxes) != 2 {
			t.Fatalf("terminal envelope must remain separate from collision rectangles: %+v", member)
		}
		if member.CollisionBoxes[0] != *comps[2].BBox || member.CollisionBoxes[1] != *flagTextBand(comps[2]) {
			t.Fatalf("collision geometry lost symbol or text: %+v", member)
		}
	}
	g := zfGroupFromCluster(*j, 1, nil)
	if seen != 1 || len(g.Terms) != 1 || g.Terms[0].W != 21.5 || g.Terms[0].H != 21 {
		t.Fatalf("fallback terminal count and occupied envelope must remain unchanged: %+v", g)
	}
	usable := &layoutBBox{MinX: 1240, MinY: 0, MaxX: 1500, MaxY: 500}
	got := judgeSchClusters(cs, usable, 0)
	if len(got) != 1 || got[0].Type != "out-of-sheet" || got[0].A != "J201" || got[0].Level != "ERROR" {
		t.Fatalf("sheet occupancy must still use the complete envelope: %+v", got)
	}
}

func TestMarkerCollisionRealOccupiedIntersectionsRemainErrors(t *testing.T) {
	for _, kind := range []string{"symbol-part", "text-part", "text-marker", "text-wire", "symbol-wire"} {
		t.Run(kind, func(t *testing.T) {
			fixture, lead := markerCollisionP2Fixture()
			comps := []layoutComp{fixture[0], fixture[2]}
			wires := []schGroupWire{lead[0]}
			switch kind {
			case "symbol-part":
				comps = append(comps, clPart("C1", 1237, 393, 1243, 397))
			// The GND flag points left: its name stands upright beyond the symbol,
			// centred at x=1230 (sideFlagTextBand), x 1224–1236, y 391–409.
			case "text-part":
				comps = append(comps, clPart("C1", 1226, 395, 1232, 401))
			case "text-marker":
				comps = append(comps, clPart("C1", 1160, 425, 1200, 445, [2]float64{1200, 405}),
					layoutComp{ID: "foreign-marker", ComponentType: "netlabel", Net: "SIG", X: 1226, Y: 405,
						BBox: &layoutBBox{MinX: 1226, MinY: 404, MaxX: 1232, MaxY: 410}})
				wires = append(wires, schGroupWire{ID: "foreign-lead", Points: []float64{1200, 405, 1226, 405}, ObservedSegments: [][4]float64{{1200, 405, 1226, 405}}})
			case "text-wire":
				comps = append(comps, clPart("C1", 1160, 425, 1200, 445, [2]float64{1200, 405}))
				wires = append(wires, schGroupWire{ID: "foreign-wire", Points: []float64{1200, 405, 1232, 405}, ObservedSegments: [][4]float64{{1200, 405, 1232, 405}}})
			case "symbol-wire":
				comps = append(comps, clPart("C1", 1200, 425, 1250, 445, [2]float64{1200, 395}))
				wires = append(wires, schGroupWire{ID: "foreign-wire", Points: []float64{1200, 395, 1240, 395}, ObservedSegments: [][4]float64{{1200, 395, 1240, 395}}})
			}
			cs, unowned := buildSchClusters(comps, wires)
			if unowned != 0 {
				t.Fatalf("fixture marker lost ownership: %d", unowned)
			}
			got := judgeSchClusters(cs, nil, 0)
			if len(got) != 1 || got[0].Type != "overlap" || got[0].Level != "ERROR" {
				t.Fatalf("real occupied %s collision must remain an ERROR: %+v", kind, got)
			}
			if kind != "text-wire" && kind != "symbol-wire" {
				got := markerOverlapFindings(comps, schMarkerOverlapEps)
				if len(got) != 1 || got[0].Type != "marker-overlap" || got[0].Level != "warn" {
					t.Fatalf("checker lost real %s collision: %+v", kind, got)
				}
			}
		})
	}
}

func TestMarkerCollisionTextNeverExemptedByWireCrossingProof(t *testing.T) {
	r := clusterP2Snapshot(t)
	comps, err := parseLayoutComps(r)
	if err != nil {
		t.Fatal(err)
	}
	wires, err := schClusterSnapshotWires(r)
	if err != nil {
		t.Fatal(err)
	}
	proof, err := schguard.VerifiedWireCrossings(r)
	if err != nil {
		t.Fatal(err)
	}
	cs, _ := buildSchClusters(comps, wires)
	for i := range cs {
		if cs[i].Designator != "R5" {
			continue
		}
		text := layoutBBox{MinX: 259.5, MinY: 429.5, MaxX: 260.5, MaxY: 430.5}
		body := layoutBBox{MinX: 280, MinY: 429, MaxX: 281, MaxY: 431}
		envelope := schUnionBBox(body, text)
		cs[i].Members = append(cs[i].Members, envelope)
		cs[i].Typed = append(cs[i].Typed, schClusterTyped{Kind: "netflag", Net: "GND", BBox: envelope, CollisionBoxes: []layoutBBox{body, text}})
		cs[i].Box = schUnionBBox(cs[i].Box, envelope)
	}
	if !clusterSW2R5Overlap(judgeSchClustersWithCrossings(cs, nil, 0, nil, proof)) {
		t.Fatal("verified bare wire crossing must never exempt occupied marker text")
	}
}

// DEV 2026-12-17:LDO 左侧 VIN/EN 两支 5V 电源旗(网名 USB_5V,朝左,相距 20),
// 名字竖排在符号外端,互相交叠。网名不像电源时过去不算文字带,check 报 0。
func TestMarkerOverlapSeesSideways5VFlagNames(t *testing.T) {
	rot := 90.0
	flag := func(id string, y float64) layoutComp {
		return layoutComp{ID: id, ComponentType: "netflag", Net: "USB_5V", X: 280, Y: y, Rotation: &rot, AnchorAvailable: true,
			BBox: &layoutBBox{MinX: 269.5, MinY: y - 5.5, MaxX: 275.5, MaxY: y + 5.5}}
	}
	got := markerOverlapFindings([]layoutComp{flag("vin", 725), flag("en", 705)}, schMarkerOverlapEps)
	if len(got) != 1 || got[0].Type != "marker-overlap" {
		t.Fatalf("两支 USB_5V 旗的名字交叠,应报 marker-overlap:%+v", got)
	}
	// 拉开到名字放得下(6×6=36 > 间距)就不报。
	if got := markerOverlapFindings([]layoutComp{flag("vin", 745), flag("en", 705)}, schMarkerOverlapEps); len(got) != 0 {
		t.Fatalf("相距 40 时名字不交叠:%+v", got)
	}
	// 检查与落点评分器同一把尺。
	body := *flag("vin", 725).BBox
	if a, b := flagTextBand(flag("vin", 725)), predictedFlagTextBand(280, 725, body, "power", "left", "USB_5V"); a == nil || b == nil || *a != *b {
		t.Fatalf("check 与评分器的文字带不一致:%v vs %v", a, b)
	}
}
