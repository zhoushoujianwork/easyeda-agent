package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// zaSceneFileOf writes a page read as the scene file an offline caller would
// hand in: components in the schematic.components.list shape, wires in the
// schematic.wire.list shape.
func zaSceneFileOf(t *testing.T, comps []layoutComp, wires []schGroupWire, mutate func(map[string]any)) string {
	t.Helper()
	var cs, ws []any
	for _, c := range comps {
		m := map[string]any{"primitiveId": c.ID, "designator": c.Designator, "componentType": c.ComponentType, "net": c.Net,
			"x": c.X, "y": c.Y, "pinsAvailable": true, "netlistAvailable": true}
		if c.Rotation != nil {
			m["rotation"] = *c.Rotation
		}
		if c.BBox != nil {
			m["bbox"] = map[string]any{"minX": c.BBox.MinX, "minY": c.BBox.MinY, "maxX": c.BBox.MaxX, "maxY": c.BBox.MaxY}
		}
		pins := []any{}
		for _, p := range c.Pins {
			pins = append(pins, map[string]any{"pinNumber": p.Number, "x": p.X, "y": p.Y, "net": "N_" + c.Designator + "_" + p.Number})
		}
		m["pins"] = pins
		cs = append(cs, m)
	}
	for _, w := range wires {
		line := []any{}
		for _, v := range w.Points {
			line = append(line, v)
		}
		ws = append(ws, map[string]any{"primitiveId": w.ID, "line": line, "net": w.Net})
	}
	file := map[string]any{"schema": zoneArrangeSceneFileSchema, "project": "ceshi", "components": cs, "wires": ws}
	if mutate != nil {
		mutate(file)
	}
	raw, err := json.Marshal(file)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "scene.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// A scene file plans exactly like the same page read from the editor: same
// groups, same frames, same positions. The page version is a hash of the read
// records themselves (proof flags included), so it is compared on its own: the
// same file gives the same version.
func TestZoneArrangeSceneFilePlansLikeTheLiveRead(t *testing.T) {
	_, comps, wires := zaP1Scene(t)
	in, err := readZoneArrangeScene(zaSceneFileOf(t, comps, wires, nil))
	if err != nil {
		t.Fatal(err)
	}
	if in.wireRead != schWireReadScene || in.project != "ceshi" {
		t.Fatalf("wireRead=%q project=%q", in.wireRead, in.project)
	}
	got, _, err := planZoneArrangeInput(in, defaultPartitionOpts(), nil, zaAutoReq{On: true}, zaDecoupleNone)
	if err != nil {
		t.Fatal(err)
	}
	want, _, err := planZoneArrangeInput(zaInput{project: "ceshi", comps: comps, wires: wires, wireRead: schWireReadScene,
		noteSizes: map[string]zoneNoteSize{}}, defaultPartitionOpts(), nil, zaAutoReq{On: true}, zaDecoupleNone)
	if err != nil {
		t.Fatal(err)
	}
	if got.Verdict != "pass" || len(got.Unzoned) != 0 || got.WireRead != schWireReadScene {
		t.Fatalf("verdict=%s unzoned=%v wireRead=%s", got.Verdict, got.Unzoned, got.WireRead)
	}
	if got.PageSemanticSha256 == "" {
		t.Fatal("场景规划没有页面版本")
	}
	again, _, err := planZoneArrangeInput(in, defaultPartitionOpts(), nil, zaAutoReq{On: true}, zaDecoupleNone)
	if err != nil || again.PageSemanticSha256 != got.PageSemanticSha256 {
		t.Fatalf("同一份场景得到不同的页面版本:%v", err)
	}
	got.PageSemanticSha256, want.PageSemanticSha256 = "", ""
	a, _ := json.Marshal(got)
	b, _ := json.Marshal(want)
	if !bytes.Equal(a, b) {
		t.Fatalf("场景文件的规划与同一读数的规划不同(%d 与 %d 字节)", len(a), len(b))
	}
	// 网络问题由文件自己回答:引脚上的网络名都在,按 DESIG:PIN 可查。
	names, ok := in.nets.project()
	pinNet, ok2 := in.nets.pinNet()
	if !ok || !ok2 || !names["N_U2_1"] || pinNet["U2:1"] != "N_U2_1" {
		t.Fatalf("网络来源不符:names[N_U2_1]=%v pinNet[U2:1]=%q", names["N_U2_1"], pinNet["U2:1"])
	}
}

func TestZoneArrangeSceneFileRefusals(t *testing.T) {
	_, comps, wires := zaP1Scene(t)
	for name, tc := range map[string]struct {
		mutate func(map[string]any)
		want   string
	}{
		"schema":     {func(f map[string]any) { f["schema"] = "other/v1" }, "schema"},
		"unknown":    {func(f map[string]any) { f["extra"] = 1 }, "parse --scene"},
		"empty":      {func(f map[string]any) { f["components"] = []any{} }, "no components"},
		"bad wire":   {func(f map[string]any) { f["wires"] = []any{map[string]any{"primitiveId": "w", "line": []any{1, 2}}} }, "wires"},
		"bad anchor": {func(f map[string]any) { f["components"].([]any)[0].(map[string]any)["x"] = "left" }, "anchor"},
	} {
		_, err := readZoneArrangeScene(zaSceneFileOf(t, comps, wires, tc.mutate))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: err=%v, want %q", name, err, tc.want)
		}
	}
	if _, err := readZoneArrangeScene(filepath.Join(t.TempDir(), "missing.json")); err == nil {
		t.Fatal("missing file accepted")
	}
}

// --scene never reaches a daemon: it plans with no server configured at all,
// and refuses the flags that would write a canvas.
func TestZoneArrangeSceneCommandIsOffline(t *testing.T) {
	_, comps, wires := zaP1Scene(t)
	path := zaSceneFileOf(t, comps, wires, nil)
	run := func(args ...string) (string, error) {
		var stdout, stderr bytes.Buffer
		window := ""
		cmd := newSchZoneArrangeCmd(&appConfig{}, &window, &stdout, &stderr)
		cmd.SetArgs(args)
		cmd.SetOut(&stdout)
		cmd.SetErr(&stderr)
		err := cmd.Execute()
		return stdout.String(), err
	}
	out, err := run("--scene", path, "--auto-group", "--json")
	if err != nil {
		t.Fatalf("offline plan failed: %v", err)
	}
	var plan zoneArrangeOut
	if err := json.Unmarshal([]byte(out), &plan); err != nil {
		t.Fatalf("output is not a plan: %v", err)
	}
	if plan.Verdict != "pass" || plan.WireRead != schWireReadScene || plan.PageSemanticSha256 == "" {
		t.Fatalf("verdict=%s wireRead=%s hash=%q", plan.Verdict, plan.WireRead, plan.PageSemanticSha256)
	}
	var names []string
	for _, z := range plan.Zones {
		names = append(names, z.Name)
	}
	if !reflect.DeepEqual(names, []string{"auto_U1", "auto_U2"}) {
		t.Fatalf("groups: %v", names)
	}
	for _, args := range [][]string{
		{"--scene", path, "--auto-group", "--apply"},
		{"--scene", path, "--auto-group", "--apply", "--plan", path},
		{"--scene", path},
	} {
		if _, err := run(args...); err == nil || !strings.Contains(err.Error(), "--scene") {
			t.Fatalf("%v: err=%v", args, err)
		}
	}
}

// --out writes the same plan --json prints, readable as the --apply --plan
// input, and keeps stdout to the human summary — an agent host that cannot
// redirect stdout still gets a plan file. It never pairs with --apply.
func TestZoneArrangeOutWritesTheApplyPlan(t *testing.T) {
	_, comps, wires := zaP1Scene(t)
	path := zaSceneFileOf(t, comps, wires, nil)
	run := func(args ...string) (string, error) {
		var stdout, stderr bytes.Buffer
		window := ""
		cmd := newSchZoneArrangeCmd(&appConfig{}, &window, &stdout, &stderr)
		cmd.SetArgs(args)
		cmd.SetOut(&stdout)
		cmd.SetErr(&stderr)
		err := cmd.Execute()
		return stdout.String(), err
	}
	want, err := run("--scene", path, "--auto-group", "--json")
	if err != nil {
		t.Fatalf("json plan: %v", err)
	}
	planFile := filepath.Join(t.TempDir(), "zone-plan.json")
	out, err := run("--scene", path, "--auto-group", "--json", "--out", planFile)
	if err != nil {
		t.Fatalf("--out plan: %v", err)
	}
	if strings.HasPrefix(strings.TrimSpace(out), "{") || !strings.Contains(out, planFile) {
		t.Fatalf("stdout should be the summary naming the file:\n%s", out)
	}
	got, err := os.ReadFile(planFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Fatalf("plan file differs from --json output")
	}
	plan, err := readZoneArrangePlan(planFile)
	if err != nil || plan.Verdict != "pass" {
		t.Fatalf("plan file not an --apply --plan input: %v", err)
	}
	if _, err := run("--auto-group", "--apply", "--out", planFile); err == nil || !strings.Contains(err.Error(), "--out") {
		t.Fatalf("--out with --apply: err=%v", err)
	}
}

// The next-step line after a passing --out plan is copied verbatim by agents:
// it must carry exactly the planning flags --apply --plan checks for.
func TestZaApplyCommandCarriesPlanningFlags(t *testing.T) {
	got := zaApplyCommand(true, zaDecoupleCrossZone, "", "zone-plan.json")
	if got != "easyeda sch zone-arrange --auto-group --decouple-wires --apply --plan zone-plan.json" {
		t.Fatalf("apply command: %s", got)
	}
	if got := zaApplyCommand(true, zaDecoupleNone, "g.json", "p.json"); got != "easyeda sch zone-arrange --auto-group --groups g.json --apply --plan p.json" {
		t.Fatalf("apply command with groups: %s", got)
	}
}
