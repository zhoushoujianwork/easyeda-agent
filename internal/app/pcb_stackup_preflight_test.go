package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/zhoushoujianwork/easyeda-agent/internal/protocol"
)

// The fake board has enough geometry to complete either power plan. This makes
// a missing stackup guard observable as a successful plan or a copper write,
// rather than an unrelated missing-outline error.
func stackupTestBoardResponse(c autolayoutTestCall, layersResponse string) string {
	switch c.Action {
	case "pcb.layers.list":
		return layersResponse
	case "pcb.components.list":
		return `{"ok":true,"result":{"components":[{"designator":"U1","pads":[{"net":"GND","padNumber":"1","x":100,"y":100,"rotation":0,"shape":["RECT",20,20,0],"width":20,"height":20,"layer":1},{"net":"GND","padNumber":"2","x":200,"y":100,"rotation":0,"shape":["RECT",20,20,0],"width":20,"height":20,"layer":1}]}]}}`
	case "pcb.outline.get":
		return `{"ok":true,"result":{"bbox":{"minX":0,"minY":0,"maxX":1000,"maxY":1000}}}`
	case "pcb.pour.create":
		return `{"ok":true,"result":{"primitiveId":"fixture-pour","verified":true,"poured":true}}`
	case "pcb.stackup.set":
		if raw, ok := c.Payload["layers"].([]any); ok && len(raw) > 0 {
			layer, typ := 15, "PLANE"
			if item, ok := raw[0].(map[string]any); ok {
				if n, ok := asFloatOK(item["id"]); ok {
					layer = int(n)
				}
				if value, ok := item["type"].(string); ok {
					typ = strings.ToUpper(value)
				}
			}
			return fmt.Sprintf(`{"ok":true,"result":{"verified":true,"partial":false,"modified":[{"layer":%d,"written":true,"verified":true,"outcome":"verified","actual":{"type":%q}}]}}`, layer, typ)
		}
		return `{"ok":true,"result":{"verified":true,"partial":false,"setCount":true}}`
	default:
		return `{"ok":true,"result":{}}`
	}
}

func assertNoStackupTestMutations(t *testing.T, calls []autolayoutTestCall) {
	t.Helper()
	mutates := map[string]bool{}
	for _, action := range protocol.AllActions() {
		mutates[action.Name] = action.Mutates
	}
	for _, call := range calls {
		if mutates[call.Action] {
			t.Errorf("unexpected mutation: %+v", call)
		}
	}
}

func TestPcbRouteCriticalStackupPreflightCLI(t *testing.T) {
	for _, tc := range []struct {
		name, response, wantError string
		declared                  int
		dryRun, skipPower         bool
	}{
		{"unknown-with-spec", `{"ok":true,"result":{}}`, "no reliable copper-layer evidence", 2, false, false},
		{"unknown-dry-run", `{"ok":true,"result":{}}`, "no reliable copper-layer evidence", 2, true, false},
		{"unknown-without-spec", `{"ok":true,"result":{}}`, "no reliable copper-layer evidence", 0, false, false},
		{"read-failure", `{"ok":false,"error":{"code":"EDA_API_ERROR","message":"unavailable"}}`, "read copper layers", 0, false, false},
		{"stale-read", `{"ok":false,"error":{"code":"STALE_READ","message":"reload required"}}`, "reload", 2, false, false},
		{"spec-conflict", `{"ok":true,"result":{"copperLayerCount":2}}`, "stackup conflict", 4, false, false},
		{"spec-conflict-dry-run", `{"ok":true,"result":{"copperLayerCount":2}}`, "stackup conflict", 4, true, false},
		{"spec-conflict-skip-power", `{"ok":true,"result":{"copperLayerCount":2}}`, "stackup conflict", 4, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, state, closeFn := newAutolayoutTestDaemon(t, func(_ int, c autolayoutTestCall) string {
				return stackupTestBoardResponse(c, tc.response)
			})
			defer closeFn()
			var out, errOut bytes.Buffer
			cmd := newPcbCmd(cfg, &out, &errOut)
			cmd.SilenceErrors, cmd.SilenceUsage = true, true
			args := []string{"route-critical", "--window", "w1", "--allow-stackup-change"}
			if tc.declared > 0 {
				path := filepath.Join(t.TempDir(), "spec.json")
				if err := os.WriteFile(path, []byte(fmt.Sprintf(`{"stackup":{"layers":%d}}`, tc.declared)), 0600); err != nil {
					t.Fatal(err)
				}
				args = append(args, "--spec", path)
			}
			if tc.dryRun {
				args = append(args, "--dry-run")
			}
			if tc.skipPower {
				args = append(args, "--skip-power")
			}
			cmd.SetArgs(args)
			err := cmd.Execute()
			if err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("want %q, got %v", tc.wantError, err)
			}
			calls := state.snapshot()
			assertNoStackupTestMutations(t, calls)
			if len(calls) != 1 || calls[0].Action != "pcb.layers.list" {
				t.Fatalf("preflight should stop before other board work: %+v", calls)
			}
		})
	}
}

func TestPcbRouteCriticalTwoLayerUsesPowerPourCLI(t *testing.T) {
	// Include all 32 disabled inner layers: the original incident's live shape.
	raw, err := json.Marshal(map[string]any{"ok": true, "result": map[string]any{"layers": twoLayerBoard()}})
	if err != nil {
		t.Fatal(err)
	}
	cfg, state, closeFn := newAutolayoutTestDaemon(t, func(_ int, c autolayoutTestCall) string { return stackupTestBoardResponse(c, string(raw)) })
	defer closeFn()
	var out, errOut bytes.Buffer
	cmd := newPcbCmd(cfg, &out, &errOut)
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	cmd.SetArgs([]string{"route-critical", "--window", "w1", "--allow-stackup-change", "--dry-run", "--skip-diff", "--no-lock"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("execute: %v; %s", err, errOut.String())
	}
	var result map[string]any
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatalf("decode %s: %v", out.String(), err)
	}
	if !strings.HasPrefix(asString(result["power"]), "power-pour (2-layer") {
		t.Fatalf("wrong power recipe: %s", out.String())
	}
	if result["copperLayerCount"] != float64(2) {
		t.Fatalf("wrong live layer count: %s", out.String())
	}
	assertNoStackupTestMutations(t, state.snapshot())
}

func TestPcbPowerPlanesStackupPreflightCLI(t *testing.T) {
	for _, tc := range []struct {
		name          string
		live          int
		allow, dryRun bool
		wantError     string
		wantTarget    int
	}{
		{"two-layer-refused", 2, false, false, "refusing to re-stack", 0},
		{"two-layer-dry-refused", 2, false, true, "refusing to re-stack", 0},
		{"unknown-refused", 0, false, false, "no reliable copper-layer evidence", 0},
		{"unknown-allow-refused", 0, true, false, "no reliable copper-layer evidence", 0},
		{"unknown-allow-dry-refused", 0, true, true, "no reliable copper-layer evidence", 0},
		{"read-failure-allow-refused", -1, true, false, "read copper layers", 0},
		{"read-failure-allow-dry-refused", -1, true, true, "read copper layers", 0},
		{"four-layer-dry-preserved", 4, false, true, "", 4},
		{"six-layer-dry-preserved", 6, true, true, "", 6},
		{"six-layer-execution-preserved", 6, true, false, "", 6},
		{"explicit-upgrade-plan", 2, true, true, "", 4},
		{"explicit-upgrade-execution", 2, true, false, "", 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			board := newStackupBoardFixture(tc.live, false)
			cfg, state, closeFn := newAutolayoutTestDaemon(t, func(_ int, c autolayoutTestCall) string {
				if tc.live >= 2 {
					return board.respond(c)
				}
				layers := fmt.Sprintf(`{"ok":true,"result":{"copperLayerCount":%d}}`, tc.live)
				if tc.live == -1 {
					layers = `{"ok":false,"error":{"code":"EDA_API_ERROR","message":"unavailable"}}`
				}
				return stackupTestBoardResponse(c, layers)
			})
			defer closeFn()
			var out, errOut bytes.Buffer
			cmd := newPcbCmd(cfg, &out, &errOut)
			cmd.SilenceErrors, cmd.SilenceUsage = true, true
			args := []string{"power-planes", "--window", "w1"}
			if tc.allow {
				args = append(args, "--allow-stackup-change")
			}
			if tc.dryRun {
				args = append(args, "--dry-run")
			}
			cmd.SetArgs(args)
			err := cmd.Execute()
			calls := state.snapshot()
			if tc.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantError) {
					t.Fatalf("want %q, got %v", tc.wantError, err)
				}
				assertNoStackupTestMutations(t, calls)
				if len(calls) != 1 || calls[0].Action != "pcb.layers.list" {
					t.Fatalf("preflight should stop immediately: %+v", calls)
				}
				return
			}
			if err != nil {
				t.Fatalf("execute: %v; %s", err, errOut.String())
			}
			if tc.dryRun {
				assertNoStackupTestMutations(t, calls)
				var result struct {
					Stackup struct {
						Current int    `json:"currentCopperLayers"`
						Target  int    `json:"targetCopperLayers"`
						Change  bool   `json:"changeRequired"`
						Source  string `json:"source"`
					} `json:"stackup"`
				}
				if err := json.Unmarshal(out.Bytes(), &result); err != nil {
					t.Fatalf("decode %s: %v", out.String(), err)
				}
				if result.Stackup.Current != tc.live || result.Stackup.Target != tc.wantTarget || result.Stackup.Change != (tc.live != tc.wantTarget) || result.Stackup.Source == "" {
					t.Fatalf("wrong stackup plan: %s", out.String())
				}
			} else {
				countWrites, copperWrites := 0, 0
				for _, c := range calls {
					if c.Action == "pcb.stackup.set" {
						if n, ok := asFloatOK(c.Payload["count"]); ok {
							countWrites++
							if int(n) != tc.wantTarget {
								t.Errorf("wrong count mutation: %+v", c)
							}
						}
					}
					if c.Action == "pcb.pour.create" {
						copperWrites++
					}
				}
				wantCountWrites := 0
				if tc.live != tc.wantTarget {
					wantCountWrites = 1
				}
				if countWrites != wantCountWrites || copperWrites == 0 {
					t.Fatalf("want %d layer-count writes and copper work; got %d and %d: %+v", wantCountWrites, countWrites, copperWrites, calls)
				}
			}
		})
	}
}

// stackupBoardFixture is a stateful fake board: pcb.layers.list and
// pcb.pour.list reflect earlier stackup/pour writes, so the command's
// post-rebuild readback sees what the host would actually report.
type stackupBoardFixture struct {
	mu              sync.Mutex
	count           int
	types           map[int]string
	pours           []map[string]any
	rejectPlane     bool // 4.1.100: modifyLayer refuses the inner-layer type change
	liePlane        bool // envelope claims PLANE but the layer stays SIGNAL
	dropPours       bool // pour.list cannot see the poured copper
	readbackPours   []map[string]any
	rebuildResponse string
}

func newStackupBoardFixture(count int, rejectPlane bool) *stackupBoardFixture {
	f := &stackupBoardFixture{types: map[int]string{}, rejectPlane: rejectPlane}
	f.setCount(count)
	return f
}

func (f *stackupBoardFixture) setCount(count int) {
	f.count = count
	for id := 15; id < 15+count-2; id++ {
		if _, ok := f.types[id]; !ok {
			f.types[id] = "SIGNAL"
		}
	}
}

func (f *stackupBoardFixture) respond(c autolayoutTestCall) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch c.Action {
	case "pcb.layers.list":
		layers := []map[string]any{{"id": 1, "name": "TopLayer", "type": "SIGNAL"}}
		for id := 15; id < 15+f.count-2; id++ {
			layers = append(layers, map[string]any{"id": id, "name": fmt.Sprintf("Inner%d", id-14), "type": f.types[id]})
		}
		layers = append(layers, map[string]any{"id": 2, "name": "BottomLayer", "type": "SIGNAL"})
		b, _ := json.Marshal(map[string]any{"ok": true, "result": map[string]any{"copperLayerCount": f.count, "layers": layers}})
		return string(b)
	case "pcb.stackup.set":
		if n, ok := asFloatOK(c.Payload["count"]); ok {
			f.setCount(int(n))
			return `{"ok":true,"result":{"verified":true,"partial":false,"setCount":true}}`
		}
		raw, _ := c.Payload["layers"].([]any)
		item, _ := raw[0].(map[string]any)
		id, _ := asFloatOK(item["id"])
		want, _ := item["type"].(string)
		want = strings.ToUpper(want)
		if want == "PLANE" && f.rejectPlane {
			return fmt.Sprintf(`{"ok":true,"result":{"verified":false,"partial":false,"hostVersion":"4.1.100","reason":"HOST_MODIFY_LAYER_REJECTED","layerTypeChangeSupport":{"status":"unsupported","hostVersion":"4.1.100"},"modified":[{"layer":%d,"written":false,"verified":false,"outcome":"host-rejected","reason":"HOST_MODIFY_LAYER_REJECTED","actual":{"type":%q}}]}}`, int(id), f.types[int(id)])
		}
		if !(want == "PLANE" && f.liePlane) {
			f.types[int(id)] = want
		}
		return fmt.Sprintf(`{"ok":true,"result":{"verified":true,"partial":false,"hostVersion":"4.1.117","modified":[{"layer":%d,"written":true,"verified":true,"outcome":"verified","actual":{"type":%q}}]}}`, int(id), want)
	case "pcb.pour.create":
		id := fmt.Sprintf("p%d", len(f.pours))
		f.pours = append(f.pours, map[string]any{"primitiveId": id, "net": c.Payload["net"], "layer": c.Payload["layer"]})
		return fmt.Sprintf(`{"ok":true,"result":{"primitiveId":%q,"verified":true,"poured":true}}`, id)
	case "pcb.pour.rebuild":
		if f.rebuildResponse != "" {
			return f.rebuildResponse
		}
		return fmt.Sprintf(`{"ok":true,"result":{"pours":%d,"rebuilt":%d}}`, len(f.pours), len(f.pours))
	case "pcb.pour.list":
		pours := f.pours
		if f.dropPours {
			pours = f.readbackPours
		}
		b, _ := json.Marshal(map[string]any{"ok": true, "result": map[string]any{"pours": pours, "count": len(pours)}})
		return string(b)
	}
	return stackupTestBoardResponse(c, "")
}

func runPowerPlanesFixture(t *testing.T, board *stackupBoardFixture, args ...string) (map[string]any, error, []autolayoutTestCall) {
	t.Helper()
	cfg, state, closeFn := newAutolayoutTestDaemon(t, func(_ int, c autolayoutTestCall) string {
		return board.respond(c)
	})
	defer closeFn()
	var out, errOut bytes.Buffer
	cmd := newPcbCmd(cfg, &out, &errOut)
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	cmd.SetArgs(append([]string{"power-planes", "--window", "w1"}, args...))
	err := cmd.Execute()
	var result map[string]any
	if jerr := json.Unmarshal(out.Bytes(), &result); jerr != nil {
		t.Fatalf("decode output: %v; stdout=%s stderr=%s err=%v", jerr, out.String(), errOut.String(), err)
	}
	return result, err, state.snapshot()
}

func TestPcbPowerPlanesRejectedPlaneIsNotReportedAsFlipped(t *testing.T) {
	board := newStackupBoardFixture(4, true)
	result, err, _ := runPowerPlanesFixture(t, board)
	if err == nil {
		t.Fatalf("want explicit plane rejection, got success: %v", result)
	}
	for _, want := range []string{"15 (Inner1)", "host 4.1.100", "HOST_MODIFY_LAYER_REJECTED", "--allow-signal-fallback"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error must name %q: %v", want, err)
		}
	}
	if result["ok"] != false || result["gndPlaneFlipped"] != false || result["partial"] != true {
		t.Fatalf("rejected plane claimed success: %v", result)
	}
	if result["gndPlaneStatus"] != "unsupported" || result["gndPlaneReason"] != "HOST_MODIFY_LAYER_REJECTED" || result["gndPlaneHostVersion"] != "4.1.100" {
		t.Fatalf("missing rejection evidence: %v", result)
	}
	rb, _ := result["gndReadback"].(map[string]any)
	if rb["type"] != "SIGNAL" || rb["name"] != "Inner1" {
		t.Fatalf("readback must show Inner1 still SIGNAL, not PLANE: %v", rb)
	}
}

func TestPcbPowerPlanesRefusesPourOnAlreadyPlaneLayer(t *testing.T) {
	layers := `{"ok":true,"result":{"copperLayerCount":4,"layers":[{"id":15,"name":"Inner1","type":"PLANE"}]}}`
	cfg, state, closeFn := newAutolayoutTestDaemon(t, func(_ int, c autolayoutTestCall) string {
		if c.Action == "pcb.stackup.set" {
			if _, ok := c.Payload["layers"]; ok {
				return `{"ok":true,"result":{"verified":false,"modified":[{"layer":15,"written":false,"verified":false,"outcome":"host-rejected","reason":"HOST_MODIFY_LAYER_REJECTED","actual":{"type":"PLANE"}}]}}`
			}
		}
		return stackupTestBoardResponse(c, layers)
	})
	defer closeFn()
	var out, errOut bytes.Buffer
	cmd := newPcbCmd(cfg, &out, &errOut)
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	cmd.SetArgs([]string{"power-planes", "--window", "w1"})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "netless-pour") {
		t.Fatalf("want refusal before pouring on PLANE, got %v; stdout=%s stderr=%s", err, out.String(), errOut.String())
	}
	for _, call := range state.snapshot() {
		if call.Action == "pcb.via.create" || call.Action == "pcb.pour.create" {
			t.Fatalf("must stop before copper writes: %+v", call)
		}
	}
}

func TestPcbPowerPlanesGndPlaneOffKeepsSignalPour(t *testing.T) {
	board := newStackupBoardFixture(4, true)
	result, err, calls := runPowerPlanesFixture(t, board, "--gnd-plane=false")
	if err != nil {
		t.Fatalf("explicit signal pour should succeed: %v; %v", err, result)
	}
	if result["ok"] != true || result["gndPlaneFlipped"] != false || result["gndPlaneStatus"] != "signal-pour" {
		t.Fatalf("wrong signal-pour result: %v", result)
	}
	for _, call := range calls {
		if call.Action == "pcb.stackup.set" {
			if _, ok := call.Payload["layers"]; ok {
				t.Fatalf("--gnd-plane=false must not attempt a layer type write: %+v", call)
			}
		}
	}
}

func TestPcbPowerPlanesExplicitSignalFallbackSucceeds(t *testing.T) {
	board := newStackupBoardFixture(4, true)
	result, err, _ := runPowerPlanesFixture(t, board, "--allow-signal-fallback")
	if err != nil {
		t.Fatalf("explicit fallback should succeed: %v; %v", err, result)
	}
	if result["ok"] != true || result["degraded"] != true || result["gndPlaneFlipped"] != false || result["gndPlaneStatus"] != "unsupported" {
		t.Fatalf("wrong fallback result: %v", result)
	}
	rb, _ := result["gndReadback"].(map[string]any)
	if rb["type"] != "SIGNAL" || rb["gndPours"].(float64) < 1 {
		t.Fatalf("fallback must read back GND copper on a SIGNAL Inner1: %v", rb)
	}
	warnings, _ := json.Marshal(result["warnings"])
	if !strings.Contains(string(warnings), "Explicit fallback accepted") || !strings.Contains(string(warnings), "4.1.100") {
		t.Fatalf("fallback must be stated with host: %s", warnings)
	}
}

func TestPcbPowerPlanesSignalFallbackNeedsGndCopperReadback(t *testing.T) {
	for _, tc := range []struct {
		name  string
		pours []map[string]any
	}{
		{name: "absent"},
		{name: "previous-pour", pours: []map[string]any{{"primitiveId": "old", "net": "GND", "layer": 15}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			board := newStackupBoardFixture(4, true)
			board.dropPours = true
			board.readbackPours = tc.pours
			result, err, _ := runPowerPlanesFixture(t, board, "--allow-signal-fallback")
			if err == nil || !strings.Contains(err.Error(), "could not verify the degraded result") {
				t.Fatalf("fallback without this run's GND pour must fail, got %v; %v", err, result)
			}
			if result["ok"] != false || result["degraded"] != nil {
				t.Fatalf("unverified fallback reported success: %v", result)
			}
			warnings := fmt.Sprint(result["warnings"])
			if strings.Contains(warnings, "fallback accepted") || strings.Contains(warnings, "remains a signal-layer pour") {
				t.Fatalf("failure claimed a verified fallback: %v", result)
			}
		})
	}
}

func TestPcbPowerPlanesRequiresCompleteRebuild(t *testing.T) {
	for _, tc := range []struct {
		name, reply, wantError string
		rejectPlane            bool
		args                   []string
	}{
		{name: "action-error", reply: `{"ok":false,"error":{"code":"EDA_API_ERROR","message":"rebuild unavailable"}}`, wantError: "rebuild unavailable"},
		{name: "partial-plane", reply: `{"ok":true,"result":{"pours":2,"rebuilt":1}}`, wantError: "rebuilt 1 of 2"},
		{name: "empty-inventory", reply: `{"ok":true,"result":{"pours":0,"rebuilt":0}}`, wantError: "rebuilt 0 of 0"},
		{name: "missing-counts", reply: `{"ok":true,"result":{}}`, wantError: "invalid counts"},
		{name: "fallback", reply: `{"ok":true,"result":{"pours":1,"rebuilt":0}}`, wantError: "rebuilt 0 of 1", rejectPlane: true, args: []string{"--allow-signal-fallback"}},
		{name: "signal-only", reply: `{"ok":true,"result":{"pours":1,"rebuilt":0}}`, wantError: "rebuilt 0 of 1", args: []string{"--gnd-plane=false"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			board := newStackupBoardFixture(4, tc.rejectPlane)
			board.rebuildResponse = tc.reply
			result, err, _ := runPowerPlanesFixture(t, board, tc.args...)
			if err == nil || !strings.Contains(err.Error(), tc.wantError) || !strings.Contains(asString(result["pourRebuildError"]), tc.wantError) {
				t.Fatalf("want rebuild failure %q in error and JSON, got %v; %v", tc.wantError, err, result)
			}
			if result["ok"] != false || result["partial"] != true || result["degraded"] != nil ||
				strings.Contains(fmt.Sprint(result["warnings"]), "fallback accepted") {
				t.Fatalf("failed rebuild reported success: %v", result)
			}
			if tc.name == "partial-plane" {
				rebuild, _ := result["pourRebuild"].(map[string]any)
				if rebuild["pours"] != float64(2) || rebuild["rebuilt"] != float64(1) || result["gndPlaneFlipped"] != true {
					t.Fatalf("missing partial-write evidence: %v", result)
				}
			}
		})
	}
}

func TestPcbPowerPlanesPlaneSuccessUsesIndependentReadback(t *testing.T) {
	board := newStackupBoardFixture(4, false)
	result, err, _ := runPowerPlanesFixture(t, board)
	if err != nil {
		t.Fatalf("accepted PLANE flip should succeed: %v; %v", err, result)
	}
	rb, _ := result["gndReadback"].(map[string]any)
	if result["ok"] != true || result["gndPlaneFlipped"] != true || result["gndPlaneStatus"] != "plane" || rb["type"] != "PLANE" {
		t.Fatalf("PLANE success must rest on readback: %v", result)
	}
}

func TestPcbPowerPlanesPlaneEnvelopeWithoutReadbackFails(t *testing.T) {
	board := newStackupBoardFixture(4, false)
	board.liePlane = true
	result, err, _ := runPowerPlanesFixture(t, board)
	if err == nil || !strings.Contains(err.Error(), "PLANE_READBACK_MISMATCH") {
		t.Fatalf("envelope PLANE without readback must fail, got %v; %v", err, result)
	}
	if result["gndPlaneFlipped"] != false {
		t.Fatalf("claimed PLANE the readback does not show: %v", result)
	}
}
