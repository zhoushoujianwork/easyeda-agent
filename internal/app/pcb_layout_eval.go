package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbsolve/solvecase"
)

// A1 evaluation entry. It is a comparison tool over frozen solver cases: each
// case is loaded and judged by pkg/pcbsolve/solvecase, the same code the
// pcbsolve file-case regression test uses, so the two never disagree on what a
// case expects. A broken case is reported as failed; the run continues.
type pcbLayoutEvalSummary struct {
	Cases  int `json:"cases"`
	Passed int `json:"passed"`
	Failed int `json:"failed"`
}

type pcbLayoutEvalReport struct {
	SchemaVersion int                  `json:"schemaVersion"`
	Status        string               `json:"status"`
	Cases         []solvecase.Result   `json:"cases"`
	Summary       pcbLayoutEvalSummary `json:"summary"`
}

func runPCBLayoutEval(casesDir, onlyCase string) (*pcbLayoutEvalReport, error) {
	entries, err := os.ReadDir(casesDir)
	if err != nil {
		return nil, fmt.Errorf("read eval cases: %w", err)
	}
	report := &pcbLayoutEvalReport{SchemaVersion: 1, Status: solvecase.Fail, Cases: []solvecase.Result{}}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		id := entry.Name()
		if onlyCase != "" && id != onlyCase {
			continue
		}
		// Only directories carrying the frozen expect.json contract are eval
		// cases; testdata/lane fixtures are judged by the pcbsolve tests.
		if _, err := os.Stat(filepath.Join(casesDir, id, "expect.json")); err != nil {
			continue
		}
		report.Cases = append(report.Cases, solvecase.Run(context.Background(), filepath.Join(casesDir, id), id))
	}
	sort.Slice(report.Cases, func(i, j int) bool { return report.Cases[i].ID < report.Cases[j].ID })
	if len(report.Cases) == 0 {
		return nil, fmt.Errorf("no eval case found under %s", casesDir)
	}
	for _, c := range report.Cases {
		if c.Status == solvecase.Pass {
			report.Summary.Passed++
		} else {
			report.Summary.Failed++
		}
	}
	report.Summary.Cases = len(report.Cases)
	if report.Summary.Failed == 0 {
		report.Status = solvecase.Pass
	}
	return report, nil
}
