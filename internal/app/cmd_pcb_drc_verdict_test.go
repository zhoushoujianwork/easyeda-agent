package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// drcSnapshotResult returns a complete read-only board snapshot result for the
// target-binding pre/post snapshots that `pcb drc --json` now performs.
func drcSnapshotResult(action string) (map[string]any, bool) {
	switch action {
	case "pcb.components.list":
		return map[string]any{"components": []any{}}, true
	case "pcb.outline.get":
		return map[string]any{"bbox": map[string]any{"minX": 0, "minY": 0, "maxX": 100, "maxY": 100}}, true
	case "pcb.line.list":
		return map[string]any{"lines": []any{}, "arcs": []any{}, "arcsAvailable": true}, true
	case "pcb.silk.list":
		return map[string]any{"texts": []any{}}, true
	case "pcb.drc.rules":
		return ceshiRuleResult(), true
	case "pcb.layers.list":
		return map[string]any{"copperLayerCount": 2, "layers": []any{
			map[string]any{"id": 1, "name": "TopLayer", "type": "SIGNAL"},
			map[string]any{"id": 2, "name": "BottomLayer", "type": "SIGNAL"},
		}}, true
	case "pcb.via.list":
		return map[string]any{"vias": []any{}}, true
	case "pcb.pour.list":
		return map[string]any{"pours": []any{}}, true
	case "pcb.poured.list":
		return map[string]any{"poured": []any{}}, true
	case "pcb.region.list":
		return map[string]any{"regions": []any{}}, true
	case "pcb.fill.list":
		return map[string]any{"fills": []any{}}, true
	case "pcb.footprint.holes":
		return map[string]any{"components": []any{}, "footprints": []any{}}, true
	}
	return nil, false
}

func drcSnapshotResponse(action string, result map[string]any) string {
	b, _ := json.Marshal(map[string]any{
		"id": "req-" + action, "windowId": "w1", "createdAt": "2026-12-28T10:00:00Z", "ok": true,
		"context": map[string]any{"projectUuid": "P1", "projectName": "fixture", "documentUuid": "PCB1", "documentType": "pcb", "tabId": "t1"},
		"result":  result,
	})
	return string(b)
}

func drcCallCount(calls []autolayoutTestCall) int {
	n := 0
	for _, c := range calls {
		if c.Action == "pcb.drc.check" {
			n++
		}
	}
	return n
}

func TestPcbDrcCommandRequiresNativePassed(t *testing.T) {
	for _, tc := range []struct {
		name, result string
		wantError    bool
	}{
		{"passed", `{"passed":true,"violations":[],"partial":false}`, false},
		{"failed", `{"passed":false,"violations":[{"name":"new-native-group","list":[{"newDetail":"keep me"}]}],"partial":true}`, true},
		{"missing verdict", `{"violations":[],"diagnostic":"native verdict missing"}`, true},
		{"null verdict", `{"passed":null,"violations":[]}`, true},
		{"string verdict", `{"passed":"true","violations":[]}`, true},
		{"numeric verdict", `{"passed":1,"violations":[]}`, true},
		{"null result", `null`, true},
	} {
		for _, flat := range []bool{false, true} {
			for _, strict := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/json=%t/strict=%t", tc.name, flat, strict), func(t *testing.T) {
					response := `{"id":"drc-result","type":"response","version":"v1","ok":true,"windowId":"w1","createdAt":"2026-12-28T10:00:00Z",` +
						`"context":{"projectUuid":"P1","projectName":"fixture","documentUuid":"PCB1","documentType":"pcb","tabId":"t1"},` +
						`"result":` + tc.result + `}`
					cfg, calls, cleanup := newAutolayoutTestDaemon(t, func(_ int, call autolayoutTestCall) string {
						if call.Action == "pcb.drc.check" {
							return response
						}
						if res, ok := drcSnapshotResult(call.Action); ok {
							return drcSnapshotResponse(call.Action, res)
						}
						t.Errorf("unexpected action: %s", call.Action)
						return `{"ok":false}`
					})
					defer cleanup()
					var stdout, stderr bytes.Buffer
					cmd := newPcbCmd(cfg, &stdout, &stderr)
					cmd.SetOut(&stdout)
					cmd.SetErr(&stderr)
					cmd.SilenceErrors, cmd.SilenceUsage = true, true
					args := []string{"drc", "--timeout", "120"}
					if flat {
						args = append(args, "--json")
					}
					if strict {
						args = append(args, "--strict")
					}
					cmd.SetArgs(args)
					err := cmd.Execute()
					if (err != nil) != tc.wantError {
						t.Fatalf("error=%v, wantError=%t; stdout=%s", err, tc.wantError, stdout.String())
					}
					if tc.wantError && !strings.Contains(err.Error(), "native verdict") {
						t.Fatalf("lost native verdict diagnostic: %v", err)
					}
					if !flat {
						if strings.TrimSpace(stdout.String()) != response {
							t.Fatalf("raw result changed or was discarded: %s", stdout.String())
						}
					} else {
						var out struct {
							drcFlatReport
							NativeResult map[string]any `json:"nativeResult"`
						}
						if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
							t.Fatalf("invalid flat output: %v\n%s", err, stdout.String())
						}
						var want map[string]any
						if err := json.Unmarshal([]byte(tc.result), &want); err != nil {
							t.Fatal(err)
						}
						if !reflect.DeepEqual(out.NativeResult, want) {
							t.Fatalf("native result lost: got=%#v want=%#v", out.NativeResult, want)
						}
						if out.Passed != !tc.wantError {
							t.Fatalf("flat passed=%t, want=%t", out.Passed, !tc.wantError)
						}
					}
					gotCalls := calls.snapshot()
					var drcCalls []autolayoutTestCall
					for _, c := range gotCalls {
						if c.Action == "pcb.drc.check" {
							drcCalls = append(drcCalls, c)
						}
					}
					if len(drcCalls) != 1 || drcCalls[0].TimeoutMs != 120000 || (drcCalls[0].Payload["strict"] == true) != strict {
						t.Fatalf("unexpected retry/timeout/strict dispatch: %+v", drcCalls)
					}
				})
			}
		}
	}
}

func TestPcbDrcJSONTargetFailureStillWritesEvidenceWithTargetError(t *testing.T) {
	drcResponse := `{"id":"drc-result","type":"response","version":"v1","ok":true,"windowId":"w1","createdAt":"2026-12-28T10:00:00Z",` +
		`"context":{"projectUuid":"P1","projectName":"fixture","documentUuid":"PCB1","documentType":"pcb","tabId":"t1"},` +
		`"result":{"passed":true,"violations":[]}}`
	cfg, calls, cleanup := newAutolayoutTestDaemon(t, func(_ int, call autolayoutTestCall) string {
		if call.Action == "pcb.drc.check" {
			return drcResponse
		}
		// Identity-free snapshot responses keep the target unverifiable.
		if res, ok := drcSnapshotResult(call.Action); ok {
			b, _ := json.Marshal(map[string]any{"ok": true, "result": res})
			return string(b)
		}
		t.Errorf("unexpected action: %s", call.Action)
		return `{"ok":false}`
	})
	defer cleanup()
	var stdout, stderr bytes.Buffer
	cmd := newPcbCmd(cfg, &stdout, &stderr)
	cmd.SetArgs([]string{"drc", "--json"})
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	if err := cmd.Execute(); err == nil {
		t.Fatal("target-less evidence exited successfully")
	}
	var out struct {
		Passed      bool        `json:"passed"`
		Target      *riskTarget `json:"target"`
		TargetError string      `json:"targetError"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		t.Fatalf("invalid JSON output: %v\n%s", err, stdout.String())
	}
	if !out.Passed || out.Target != nil || out.TargetError == "" || drcCallCount(calls.snapshot()) != 1 {
		t.Fatalf("target failure output wrong: %+v\n%s", out, stdout.String())
	}
}

func TestPcbDrcCommandStillEmitsRecognizedViolationsOnFailure(t *testing.T) {
	result, err := json.Marshal(loadDrcFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	cfg, calls, cleanup := newAutolayoutTestDaemon(t, func(_ int, call autolayoutTestCall) string {
		if call.Action == "pcb.drc.check" {
			return `{"ok":true,"windowId":"w1","createdAt":"2026-12-28T10:00:00Z",` +
				`"context":{"projectUuid":"P1","projectName":"fixture","documentUuid":"PCB1","documentType":"pcb","tabId":"t1"},` +
				`"result":` + string(result) + `}`
		}
		if res, ok := drcSnapshotResult(call.Action); ok {
			return drcSnapshotResponse(call.Action, res)
		}
		t.Errorf("unexpected action: %s", call.Action)
		return `{"ok":false}`
	})
	defer cleanup()
	var stdout, stderr bytes.Buffer
	cmd := newPcbCmd(cfg, &stdout, &stderr)
	cmd.SetArgs([]string{"drc", "--json"})
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	if err := cmd.Execute(); err == nil {
		t.Fatal("failed native DRC exited successfully")
	}
	var out drcFlatReport
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Passed || out.Total != 4 || out.Counts["Connection Error"] != 2 || len(out.Violations) != 4 || drcCallCount(calls.snapshot()) != 1 {
		t.Fatalf("failure output or dispatch changed: %+v", out)
	}
}

func TestPcbDrcCommandPreservesFailedActionAndMalformedResult(t *testing.T) {
	for _, response := range []string{
		`{"ok":false,"result":{"passed":false,"partial":true,"diagnostic":"native partial evidence"},"error":{"code":"DRC_FAILED","message":"host failed"}}`,
		`{"ok":true,"result":[{"nativeUnknown":"keep this result"}]}`,
		`{"ok":true,"result":"native result is unreadable"}`,
		`{"ok":true,"result":{"passed":true}`, // malformed JSON remains evidence
	} {
		for _, flat := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/json=%t", response, flat), func(t *testing.T) {
				cfg, calls, cleanup := newAutolayoutTestDaemon(t, func(_ int, _ autolayoutTestCall) string { return response })
				defer cleanup()
				var stdout, stderr bytes.Buffer
				cmd := newPcbCmd(cfg, &stdout, &stderr)
				cmd.SilenceErrors, cmd.SilenceUsage = true, true
				args := []string{"drc"}
				if flat {
					args = append(args, "--json")
				}
				cmd.SetArgs(args)
				if err := cmd.Execute(); err == nil {
					t.Fatal("failed action/malformed native result exited successfully")
				}
				if strings.TrimSpace(stdout.String()) != response || drcCallCount(calls.snapshot()) != 1 {
					t.Fatalf("native evidence discarded or action retried: %s", stdout.String())
				}
			})
		}
	}
}
