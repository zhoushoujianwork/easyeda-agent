package app

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPluginBatchGuide(t *testing.T) {
	r, err := commandGuide(newRootCmd(io.Discard, io.Discard), `{"commands":["pcb modify","pcb via-modify","pcb modify typo","sch modify","pcb move","apply"]}`)
	if err != nil {
		t.Fatal(err)
	}
	for i, row := range r["items"].([]pluginObject) {
		b, ok := row["batchPlan"].(pluginObject)
		if i >= 2 {
			if ok {
				t.Fatalf("unexpected batch for %s", row["query"])
			}
			continue
		}
		if !ok {
			t.Fatal(row)
		}
		plan := b["example"].(playbook)
		if !plan.RequireFullExecution || plan.Meta.Project == "" || plan.Meta.Doc == "" {
			t.Fatal(plan)
		}
		step := plan.Steps[0]
		if i == 0 && (step.Run != "pcb modify" || !json.Valid([]byte(step.Flags["patch"].(string)))) {
			t.Fatal(step)
		}
		if i == 1 && (step.Action != "pcb.via.modify" || step.Payload["diameter"] != 20) {
			t.Fatal(step)
		}
		step.ID = "second"
		if i == 0 {
			step.Flags = map[string]any{"id": "second-component", "patch": `{"x":250,"y":350}`}
		} else {
			step.Payload = map[string]any{"primitiveId": "second-via", "diameter": 21}
		}
		plan.Steps = append(plan.Steps, step)
		raw, err := json.Marshal(plan)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(t.TempDir(), "batch.json")
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
		var out, errs bytes.Buffer
		args := []string{"apply", path, "--dry-run", "--json"}
		if Run(args, &out, &errs) != 0 || !strings.Contains(out.String(), `"steps":2`) {
			t.Fatal(out.String(), errs.String())
		}
		for _, extra := range [][]string{{"--resume"}, {"--doc", "other"}, {"--project", "other"}} {
			if Run(append(args, extra...), io.Discard, io.Discard) == 0 {
				t.Fatal(extra)
			}
		}
	}
}
