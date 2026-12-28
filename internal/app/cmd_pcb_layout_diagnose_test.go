package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fixedDiagnoseSnapshot(t *testing.T) boardSnapshot {
	t.Helper()
	snap := solveCLISnapshot(t)
	snap.Components = snap.Components[:2] // U1 and J1 only; no blocker group.
	hash, err := boardSnapshotSemanticSHA256(&snap)
	if err != nil {
		t.Fatal(err)
	}
	snap.SemanticSHA256 = hash
	return snap
}

func TestPCBLayoutDiagnosePassAndLanePlan(t *testing.T) {
	dir := t.TempDir()
	boardPath, requestPath, outPath := filepath.Join(dir, "board.json"), filepath.Join(dir, "request.json"), filepath.Join(dir, "diagnose.json")
	writeSolveCLIJSON(t, boardPath, fixedDiagnoseSnapshot(t))
	request := solveCLIRequest()
	request.Layout.Groups = nil
	request.Routing.MaxDetour = 1000
	writeSolveCLIJSON(t, requestPath, request)
	var stdout, stderr bytes.Buffer
	cmd := newPcbLayoutDiagnoseCmd(&stdout, &stderr)
	cmd.SetArgs([]string{"--board", boardPath, "--from", requestPath, "--out", outPath})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("diagnose: %v\n%s", err, stderr.String())
	}
	var report struct {
		Status        string `json:"status"`
		RoutedDemands int    `json:"routedDemands"`
		TotalDemands  int    `json:"totalDemands"`
		Demands       []struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		} `json:"demands"`
		Lane *struct {
			Complete bool `json:"complete"`
			Checked  bool `json:"checked"`
		} `json:"lane"`
	}
	raw, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &report); err != nil {
		t.Fatal(err)
	}
	if report.Status != "pass" || report.RoutedDemands != 2 || report.TotalDemands != 2 || len(report.Demands) != 2 || report.Lane != nil {
		t.Fatalf("unexpected diagnosis report: %s", raw)
	}

	lanePath := filepath.Join(dir, "lane-plan.json")
	if err := os.WriteFile(lanePath, []byte(`{"pitch":10,"width":4,"exactFallback":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd = newPcbLayoutDiagnoseCmd(&stdout, &stderr)
	cmd.SetArgs([]string{"--board", boardPath, "--from", requestPath, "--out", outPath, "--lane-plan", lanePath})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("diagnose with lane plan: %v\n%s", err, stderr.String())
	}
	raw, err = os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &report); err != nil {
		t.Fatal(err)
	}
	if report.Lane == nil || !report.Lane.Checked || !report.Lane.Complete {
		t.Fatalf("lane plan did not complete independently: %s", raw)
	}

	cmd = newPcbLayoutDiagnoseCmd(&stdout, &stderr)
	cmd.SetArgs([]string{"--board", boardPath, "--from", requestPath, "--lane-auto", "--out", outPath})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("diagnose with auto lane plan: %v\n%s", err, stderr.String())
	}
	raw, err = os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	var autoReport struct {
		LaneAdvice string `json:"laneAdvice"`
		Lane       *struct {
			Complete bool `json:"complete"`
			Checked  bool `json:"checked"`
		} `json:"lane"`
	}
	if err := json.Unmarshal(raw, &autoReport); err != nil {
		t.Fatal(err)
	}
	if autoReport.Lane == nil || !autoReport.Lane.Complete || !autoReport.Lane.Checked || autoReport.LaneAdvice == "" {
		t.Fatalf("auto lane diagnosis did not complete: %s", raw)
	}
}

func TestPCBLayoutDiagnoseLanePassExitsZeroWhenDefaultIncomplete(t *testing.T) {
	dir := t.TempDir()
	boardPath, requestPath, outPath := filepath.Join(dir, "board.json"), filepath.Join(dir, "request.json"), filepath.Join(dir, "diagnose.json")
	writeSolveCLIJSON(t, boardPath, fixedDiagnoseSnapshot(t))
	request := solveCLIRequest()
	request.Layout.Groups = nil
	request.Routing.MaxDetour = 1000
	// A one-state default budget makes the default fixed-layout diagnosis
	// incomplete while the independent opt-in lane plan can still complete.
	request.Routing.MaxStates = 1
	writeSolveCLIJSON(t, requestPath, request)
	var stdout, stderr bytes.Buffer
	cmd := newPcbLayoutDiagnoseCmd(&stdout, &stderr)
	cmd.SetArgs([]string{"--board", boardPath, "--from", requestPath, "--lane-auto", "--lane-auto-attempts", "2", "--out", outPath})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("lane-pass should exit zero: %v\n%s", err, stderr.String())
	}
	raw, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	var report struct {
		Status          string `json:"status"`
		EffectiveStatus string `json:"effectiveStatus"`
		Lane            *struct {
			Complete bool `json:"complete"`
			Checked  bool `json:"checked"`
		} `json:"lane"`
	}
	if err := json.Unmarshal(raw, &report); err != nil {
		t.Fatal(err)
	}
	if report.Status == "pass" || report.EffectiveStatus != "lane-pass" || report.Lane == nil || !report.Lane.Complete || !report.Lane.Checked {
		t.Fatalf("unexpected lane-pass report: %s", raw)
	}
	if !strings.Contains(stderr.String(), "lane plan passed independent Check") {
		t.Fatalf("stderr did not explain lane-pass override: %s", stderr.String())
	}

	cmd = newPcbLayoutDiagnoseCmd(&stdout, &stderr)
	cmd.SetArgs([]string{"--board", boardPath, "--from", requestPath, "--lane-auto", "--lane-auto-attempts", "0", "--out", outPath})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "between 1 and 32") {
		t.Fatalf("invalid --lane-auto-attempts was accepted: %v", err)
	}
	timeoutPath := filepath.Join(dir, "timeout.json")
	cmd = newPcbLayoutDiagnoseCmd(&stdout, &stderr)
	cmd.SetArgs([]string{"--board", boardPath, "--from", requestPath, "--timeout", "1ns", "--out", timeoutPath})
	if err := cmd.Execute(); err == nil {
		t.Fatal("--timeout 1ns did not stop diagnosis")
	}
	raw, err = os.ReadFile(timeoutPath)
	if err != nil || !strings.Contains(string(raw), `"effectiveStatus": "incomplete"`) || !strings.Contains(string(raw), "timeout") {
		t.Fatalf("timeout did not write an incomplete bounded report: %v %s", err, raw)
	}
}

func TestPCBLayoutDiagnoseWritesIncompleteReportForBlockedPlacement(t *testing.T) {
	dir := t.TempDir()
	boardPath, requestPath, outPath := filepath.Join(dir, "board.json"), filepath.Join(dir, "request.json"), filepath.Join(dir, "diagnose.json")
	writeSolveCLIJSON(t, boardPath, solveCLISnapshot(t))
	request := solveCLIRequest()
	request.Layout.Groups = nil
	writeSolveCLIJSON(t, requestPath, request)
	var stdout, stderr bytes.Buffer
	cmd := newPcbLayoutDiagnoseCmd(&stdout, &stderr)
	cmd.SetArgs([]string{"--board", boardPath, "--from", requestPath, "--out", outPath})
	if err := cmd.Execute(); err == nil {
		t.Fatal("blocked fixed placement was reported as pass")
	}
	raw, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"status": "`) || strings.Contains(string(raw), `"status": "pass"`) {
		t.Fatalf("blocked diagnosis report wrong: %s", raw)
	}
	if !strings.Contains(string(raw), `"demands"`) || !strings.Contains(string(raw), `"limitations"`) {
		t.Fatalf("blocked diagnosis omitted reason sections: %s", raw)
	}
}
