package app

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

// #407 ①: drc.json alone says which board it judged.
func TestPcbDrcJSONKeepsDocumentContext(t *testing.T) {
	response := `{"id":"drc","type":"response","version":"v1","ok":true,"windowId":"w1","createdAt":"2026-12-02T10:00:00Z",` +
		`"context":{"projectUuid":"P1","projectName":"ceshi","documentUuid":"PCB1","documentType":"pcb","tabId":"t1"},` +
		`"result":{"passed":true,"violations":[]}}`
	cfg, _, cleanup := newAutolayoutTestDaemon(t, func(_ int, call autolayoutTestCall) string {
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
	cmd.SetArgs([]string{"drc", "--json"})
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	if err := cmd.Execute(); err != nil {
		t.Fatalf("passing DRC failed: %v", err)
	}
	var out struct {
		Context   *actionContext `json:"context"`
		WindowID  string         `json:"windowId"`
		CreatedAt string         `json:"createdAt"`
		Passed    bool           `json:"passed"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		t.Fatalf("invalid flat output: %v\n%s", err, stdout.String())
	}
	if out.Context == nil || out.Context.ProjectUUID != "P1" || out.Context.DocumentUUID != "PCB1" || out.Context.DocumentType != "pcb" ||
		out.WindowID != "w1" || out.CreatedAt != "2026-12-02T10:00:00Z" || !out.Passed {
		t.Fatalf("document identity lost: %+v\n%s", out, stdout.String())
	}
}

// #407 ②: an export that saved no file fails, whatever --enrich says, and
// names the active document when it is not a schematic.
func TestBomExportWithoutFileFails(t *testing.T) {
	for _, tc := range []struct {
		name, response, wantErr string
	}{
		{"pcb tab", `{"ok":true,"result":{"fileType":"csv"},"artifacts":[],"context":{"projectUuid":"P1","documentUuid":"PCB1","documentType":"pcb"}}`, "active document is a pcb (PCB1)"},
		{"no context", `{"ok":true,"result":{"fileType":"csv"},"artifacts":[]}`, "BOM export produced no file"},
		{"artifact without saved path", `{"ok":true,"result":{"fileType":"csv"},"artifacts":[{"id":"a1"}],"context":{"documentType":"schematic"}}`, "schematic page of the target project"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, _, cleanup := newAutolayoutTestDaemon(t, func(_ int, _ autolayoutTestCall) string { return tc.response })
			defer cleanup()
			var stdout, stderr bytes.Buffer
			window := ""
			cmd := newBomExportCmd(cfg, &window, &stdout, &stderr)
			cmd.SetArgs([]string{"--type", "csv", "--enrich=false"})
			cmd.SilenceErrors, cmd.SilenceUsage = true, true
			err := cmd.Execute()
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error = %v, want it to contain %q", err, tc.wantErr)
			}
			if !strings.Contains(stdout.String(), `"ok":true`) {
				t.Fatalf("raw response must still be printed: %s", stdout.String())
			}
		})
	}

	ok := `{"ok":true,"result":{"fileType":"csv"},"artifacts":[{"id":"a1","path":"/tmp/bom.csv"}],"context":{"documentType":"schematic"}}`
	cfg, _, cleanup := newAutolayoutTestDaemon(t, func(_ int, _ autolayoutTestCall) string { return ok })
	defer cleanup()
	var stdout, stderr bytes.Buffer
	window := ""
	cmd := newBomExportCmd(cfg, &window, &stdout, &stderr)
	cmd.SetArgs([]string{"--type", "csv", "--enrich=false"})
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	if err := cmd.Execute(); err != nil {
		t.Fatalf("export with a saved file must succeed: %v", err)
	}
}
