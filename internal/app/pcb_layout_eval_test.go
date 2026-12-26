package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbmodel"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbsolve/evalcheck"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbsolve/solvecase"
)

const evalCaseSource = "../../pkg/pcbsolve/testdata"

func copyEvalCase(t *testing.T, src, dst, name string) {
	t.Helper()
	if err := os.MkdirAll(dst, 0o755); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(src, name))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dst, name), raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPCBLayoutEvalCases(t *testing.T) {
	report, err := runPCBLayoutEval(evalCaseSource, "")
	if err != nil {
		t.Fatal(err)
	}
	if report.Summary.Cases < 6 || report.Summary.Failed != 0 || report.Status != "pass" {
		t.Fatalf("unexpected eval summary: %+v", report.Summary)
	}
	var fixed *solvecase.Result
	for i := range report.Cases {
		if report.Cases[i].ID == "fixed-route-order" {
			fixed = &report.Cases[i]
		}
	}
	if fixed == nil || fixed.Witness == nil || fixed.Witness.Status != evalcheck.Pass {
		t.Fatalf("fixed-route-order witness was not independently verified: %+v", fixed)
	}
	if fixed.IndependentCheck == nil || fixed.IndependentCheck.Status != "pass" {
		t.Fatalf("production independent check missing: %+v", fixed)
	}
}

func TestPCBLayoutEvalRejectsBadWitness(t *testing.T) {
	src := filepath.Join(evalCaseSource, "fixed-route-order")
	root := t.TempDir()
	dst := filepath.Join(root, "bad-witness")
	for _, name := range []string{"board.json", "request.json", "expect.json", "witness.json"} {
		copyEvalCase(t, src, dst, name)
	}
	path := filepath.Join(dst, "witness.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var witness []pcbrouting.JointCandidate
	if err := json.Unmarshal(raw, &witness); err != nil {
		t.Fatal(err)
	}
	for i := range witness {
		if witness[i].DemandID == "a" {
			witness[i].Routes[0].Points = []pcbmodel.Point{{30, 100}, {270, 100}}
		}
	}
	raw, err = json.Marshal(witness)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	report, err := runPCBLayoutEval(root, "bad-witness")
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != "fail" || report.Summary.Failed != 1 {
		t.Fatalf("bad witness should fail: %+v", report)
	}
	caseReport := report.Cases[0]
	if caseReport.Solve.Status != "pass" || caseReport.Witness == nil || caseReport.Witness.Status != evalcheck.Fail {
		t.Fatalf("solve may pass while the independent witness fails: %+v", caseReport)
	}
}

func TestPCBLayoutEvalCLI(t *testing.T) {
	out := filepath.Join(t.TempDir(), "eval-report.json")
	cmd := newPcbLayoutEvalCmd(&bytes.Buffer{}, &bytes.Buffer{})
	cmd.SetArgs([]string{"--cases", evalCaseSource, "--case", "fixed-route-order", "--out", out})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var report pcbLayoutEvalReport
	if err := json.Unmarshal(raw, &report); err != nil {
		t.Fatal(err)
	}
	if report.Status != "pass" || report.Summary.Cases != 1 || report.Cases[0].Witness == nil {
		t.Fatalf("unexpected CLI report: %+v", report)
	}
}

// A broken case is that case's failure; the other cases still run and the
// report is still produced.
func TestPCBLayoutEvalBrokenCaseDoesNotAbortRun(t *testing.T) {
	src := filepath.Join(evalCaseSource, "fixed-route-order")
	root := t.TempDir()
	for _, name := range []string{"board.json", "request.json", "expect.json", "witness.json"} {
		copyEvalCase(t, src, filepath.Join(root, "good"), name)
	}
	for _, name := range []string{"board.json", "expect.json"} {
		copyEvalCase(t, src, filepath.Join(root, "no-request"), name)
	}
	report, err := runPCBLayoutEval(root, "")
	if err != nil {
		t.Fatalf("a broken case must not abort the run: %v", err)
	}
	if report.Status != solvecase.Fail || report.Summary.Cases != 2 || report.Summary.Passed != 1 || report.Summary.Failed != 1 {
		t.Fatalf("unexpected summary: %+v", report.Summary)
	}
	broken := report.Cases[1]
	if broken.ID != "no-request" || !strings.Contains(broken.Reason, "request.json is missing") {
		t.Fatalf("missing input must be named, got %+v", broken)
	}
}
