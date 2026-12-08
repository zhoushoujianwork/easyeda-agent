package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestZonesArrangePinnedZoneStaysWhereDroppedAndOthersAvoidIt(t *testing.T) {
	sheet, ko := zaSheetA4()
	opts := defaultPartitionOpts()
	base := zonesArrange(zaCompactZones(), sheet, ko, opts)
	if !base.OK {
		t.Fatalf("baseline blocked: %s", base.Tried)
	}
	zones := zaCompactZones()
	name := zones[0].Name
	var want layoutBBox
	for _, p := range base.Placed {
		if p.Name == name {
			want = p.Rect
		}
	}
	pin := [2]float64{want.MinX, want.MinY}
	zones[0].Pin = &pin
	res := zonesArrange(zones, sheet, ko, opts)
	if !res.OK {
		t.Fatalf("pinned layout blocked: %s %s", res.Blocked, res.Tried)
	}
	var pinned *zaPlaced
	for i := range res.Placed {
		if res.Placed[i].Name == name {
			pinned = &res.Placed[i]
		}
	}
	if pinned == nil || pinned.Edge != zaPinnedEdge || pinned.Rect.MinX != want.MinX || pinned.Rect.MinY != want.MinY {
		t.Fatalf("pinned zone not kept at its drop point: %+v want %+v", pinned, want)
	}
	if v := zaValidate(res, sheet, ko, opts); v.PartitionOverlap != 0 || v.SheetOverflow != 0 || v.TitleBlockHits != 0 {
		t.Fatalf("pinned plan does not validate: %+v", v)
	}
	// Deterministic: the same pins give the same plan.
	again := zonesArrange(zones, sheet, ko, opts)
	a, _ := json.Marshal(res)
	b, _ := json.Marshal(again)
	if string(a) != string(b) {
		t.Fatal("pinned plan is not deterministic")
	}
}

func TestZonesArrangeInvalidPinIsBlockedByName(t *testing.T) {
	sheet, ko := zaSheetA4()
	opts := defaultPartitionOpts()
	zones := zaCompactZones()
	off := [2]float64{sheet.MaxX - 10, 100}
	zones[1].Pin = &off
	res := zonesArrange(zones, sheet, ko, opts)
	if res.OK || res.Blocked != zones[1].Name || !strings.Contains(res.Tried, "越出纸面") {
		t.Fatalf("off-sheet pin must block by name: %+v", res)
	}

	zones = zaCompactZones()
	a, b := [2]float64{100, 100}, [2]float64{110, 110}
	zones[0].Pin, zones[1].Pin = &a, &b
	res = zonesArrange(zones, sheet, ko, opts)
	if res.OK || !strings.Contains(res.Tried, "重叠") {
		t.Fatalf("overlapping pins must block: %+v", res)
	}
}

func TestZoneArrangeSceneHashIgnoresOrderButNotGeometry(t *testing.T) {
	comps, wires, _ := zfPinsScene(true)
	claims := zfMCUIOZoneClaims()
	h := zoneArrangeSceneHash(claims, comps, wires, map[string]zoneNoteSize{})
	rc := append([]layoutComp(nil), comps...)
	for i, j := 0, len(rc)-1; i < j; i, j = i+1, j-1 {
		rc[i], rc[j] = rc[j], rc[i]
	}
	rw := append([]schGroupWire(nil), wires...)
	for i, j := 0, len(rw)-1; i < j; i, j = i+1, j-1 {
		rw[i], rw[j] = rw[j], rw[i]
	}
	if got := zoneArrangeSceneHash(claims, rc, rw, map[string]zoneNoteSize{}); got != h {
		t.Fatal("hash depends on listing order")
	}
	moved := append([]layoutComp(nil), comps...)
	moved[0].X += 5
	if zoneArrangeSceneHash(claims, moved, wires, map[string]zoneNoteSize{}) == h {
		t.Fatal("hash must change when a component moves")
	}
}

func TestZoneArrangePlanCarriesSchemaHashAndPins(t *testing.T) {
	comps, wires, _ := zfPinsScene(true)
	claims := zfMCUIOZoneClaims()
	opts := defaultPartitionOpts()
	out, err := planZoneArrangeScene(claims, comps, wires, map[string]zoneNoteSize{}, opts)
	if err != nil || out.Verdict != "pass" {
		t.Fatalf("plan: %v %+v", err, out)
	}
	if out.Schema != zoneArrangeSchema || out.PageSemanticSha256 != zoneArrangeSceneHash(claims, comps, wires, map[string]zoneNoteSize{}) {
		t.Fatalf("schema/hash missing: %q %q", out.Schema, out.PageSemanticSha256)
	}
	// Pin one zone at its own planned corner: the pinned plan must still pass
	// and record the pin.
	first := out.Arrange.Placed[0]
	pins := map[string][2]float64{first.Name: {first.Rect.MinX, first.Rect.MinY}}
	pinned, err := planZoneArrangeScenePinned(claims, comps, wires, map[string]zoneNoteSize{}, opts, pins)
	if err != nil || pinned.Verdict != "pass" {
		t.Fatalf("pinned plan: %v %+v", err, pinned.Arrange)
	}
	if pinned.Pins[first.Name] != pins[first.Name] {
		t.Fatalf("pins not recorded: %+v", pinned.Pins)
	}

	// A plan written to disk and read back compares equal to a recompute.
	path := filepath.Join(t.TempDir(), "plan.json")
	blob, _ := json.Marshal(pinned)
	if err := os.WriteFile(path, blob, 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := readZoneArrangePlan(path)
	if err != nil {
		t.Fatal(err)
	}
	req := pinsOfPlan(loaded)
	got, err := checkZoneArrangePins(req, pinned.PageSemanticSha256, claims)
	if err != nil {
		t.Fatal(err)
	}
	re, err := planZoneArrangeScenePinned(claims, comps, wires, map[string]zoneNoteSize{}, opts, got)
	if err != nil {
		t.Fatal(err)
	}
	if same, err := samePlan(re, loaded); err != nil || !same {
		t.Fatalf("recomputed plan differs from the saved one (err=%v)", err)
	}
	if same, _ := samePlan(out, loaded); same && len(out.Arrange.Placed) > 1 && out.Arrange.Placed[0].Edge != zaPinnedEdge {
		// the unpinned plan marks no zone as pinned, so it must differ
		t.Fatal("samePlan did not notice the pinned edge")
	}
}

func TestCheckZoneArrangePinsRefusesStaleOrUnknown(t *testing.T) {
	claims := map[string]*schZoneClaim{"POWER": {Parts: []string{"U1"}}}
	if _, err := checkZoneArrangePins(&zoneArrangePins{PageSemanticSha256: "old", Zones: map[string]zonePinXY{}}, "new", claims); err == nil {
		t.Fatal("stale hash must be refused")
	}
	if _, err := checkZoneArrangePins(&zoneArrangePins{PageSemanticSha256: "h", Zones: map[string]zonePinXY{"MCU": {}}}, "h", claims); err == nil {
		t.Fatal("unknown zone must be refused")
	}
}

func TestReadZoneArrangePlanRefusesNonPassingOrForeignPlans(t *testing.T) {
	dir := t.TempDir()
	write := func(v any) string {
		p := filepath.Join(dir, "p.json")
		b, _ := json.Marshal(v)
		_ = os.WriteFile(p, b, 0o600)
		return p
	}
	if _, err := readZoneArrangePlan(write(map[string]any{"schema": "other", "pageSemanticSha256": "h", "verdict": "pass"})); err == nil {
		t.Fatal("foreign schema must be refused")
	}
	if _, err := readZoneArrangePlan(write(map[string]any{"schema": zoneArrangeSchema, "pageSemanticSha256": "h", "verdict": "blocked"})); err == nil {
		t.Fatal("blocked plan must be refused")
	}
}

// A previewing host draws each zone from contentOrigin and current alone:
// the content placed at rect.Min + contentOrigin must end pad + title band
// below the frame top, and current must have the raw frame's size.
func TestZoneArrangeOutputCarriesPreviewGeometry(t *testing.T) {
	comps, wires, _ := zfPinsScene(true)
	claims := zfMCUIOZoneClaims()
	opts := defaultPartitionOpts()
	// A registered note widens this zone's band. The zone is named: picking one
	// by map order made the plan blocked whenever it landed on wroom-core.
	notes := map[string]zoneNoteSize{"led_indicator_gpio(LED1)": {W: 200, H: 80}}
	out, err := planZoneArrangeScene(claims, comps, wires, notes, opts)
	if err != nil || out.Verdict != "pass" {
		t.Fatalf("plan: %v %+v", err, out)
	}
	rectOf := map[string]layoutBBox{}
	for _, p := range out.Arrange.Placed {
		rectOf[p.Name] = p.Rect
	}
	near := func(a, b float64) bool { return a-b < 1e-9 && b-a < 1e-9 }
	for _, z := range out.Zones {
		rect := rectOf[z.Name]
		cw, ch := z.Content.MaxX-z.Content.MinX, z.Content.MaxY-z.Content.MinY
		if !near(z.ContentOrigin[0], partitionContentPad) || !near(rect.MinX+z.ContentOrigin[0]+cw+partitionContentPad, rect.MaxX) {
			t.Fatalf("%s: x origin %v does not frame content in %+v", z.Name, z.ContentOrigin, rect)
		}
		if !near(rect.MinY+z.ContentOrigin[1]+ch+partitionContentPad+opts.TitleBand, rect.MaxY) {
			t.Fatalf("%s: y origin %v does not frame content in %+v", z.Name, z.ContentOrigin, rect)
		}
		if !near(z.Current.MaxX-z.Current.MinX, z.RawW) || !near(z.Current.MaxY-z.Current.MinY, z.RawH) {
			t.Fatalf("%s: current %+v is not the raw frame %vx%v", z.Name, z.Current, z.RawW, z.RawH)
		}
	}
}

// 页上有不属于任何功能区的器件时:规划照出并点名,落地在动画布之前拒绝。
// 2026-12-02 真机(ceshi P1):1 区只认领 4/17 件,页级清扫后 +5V/GND 短路。
func TestZoneArrangeRefusesApplyWithUnzonedParts(t *testing.T) {
	opts := defaultPartitionOpts()
	comps, wires, _ := zfPinsScene(true)
	out := zfPinsPlanPage(t, comps, wires, opts)
	if len(out.Unzoned) != 0 {
		t.Fatalf("全员入区的页不该有区外器件:%v", out.Unzoned)
	}
	if err := zaUnzonedRefusal(out.Unzoned); err != nil {
		t.Fatalf("全员入区的页不该被拒:%v", err)
	}
	stray := layoutBBox{MinX: 900, MinY: 600, MaxX: 940, MaxY: 620}
	comps = append(comps, layoutComp{ID: "pid-R99", Designator: "R99", ComponentType: "part", BBox: &stray})
	got := zaUnzonedParts(out.Zones, comps)
	if len(got) != 1 || got[0] != "R99" {
		t.Fatalf("区外器件应只有 R99,得到 %v", got)
	}
	err := zaUnzonedRefusal(got)
	if err == nil || !strings.Contains(err.Error(), "R99") || !strings.Contains(err.Error(), "画布零改动") {
		t.Fatalf("拒绝文案应点名 R99 并说明未改画布:%v", err)
	}
}
