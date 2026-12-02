package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"time"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbmodel"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbsolve"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbsolve/evalcheck"
)

// A1 evaluation entry. It is intentionally a comparison tool, not a second
// regression runner: every case carries its own expectation and, where a
// witness exists, an independent verdict that never calls pcbsolve.Solve.
type pcbLayoutEvalExpect struct {
	Status                  string `json:"status"`
	MinCandidates           int    `json:"minCandidates"`
	MovedGroups             int    `json:"movedGroups"`
	NewVias                 int    `json:"newVias"`
	RequireIndependentCheck bool   `json:"requireIndependentCheck"`
}

type pcbLayoutEvalSolve struct {
	Status         string `json:"status"`
	Reason         string `json:"reason,omitempty"`
	Candidates     int    `json:"candidates"`
	States         int    `json:"states"`
	Budget         int    `json:"budget"`
	SearchComplete bool   `json:"searchComplete"`
}

type pcbLayoutEvalCheck struct {
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
}

type pcbLayoutEvalCost struct {
	States        int    `json:"states"`
	ElapsedMillis int64  `json:"elapsedMillis"`
	AllocBytes    uint64 `json:"allocBytes"`
}

type pcbLayoutEvalCase struct {
	ID               string              `json:"id"`
	Status           string              `json:"status"`
	Reason           string              `json:"reason,omitempty"`
	Solve            pcbLayoutEvalSolve  `json:"solve"`
	IndependentCheck *pcbLayoutEvalCheck `json:"independentCheck,omitempty"`
	Witness          *evalcheck.Report   `json:"witness,omitempty"`
	Metrics          *pcbsolve.Metrics   `json:"metrics,omitempty"`
	Cost             pcbLayoutEvalCost   `json:"cost"`
}

type pcbLayoutEvalSummary struct {
	Cases  int `json:"cases"`
	Passed int `json:"passed"`
	Failed int `json:"failed"`
}

type pcbLayoutEvalReport struct {
	SchemaVersion int                  `json:"schemaVersion"`
	Status        string               `json:"status"`
	Cases         []pcbLayoutEvalCase  `json:"cases"`
	Summary       pcbLayoutEvalSummary `json:"summary"`
}

func runPCBLayoutEval(casesDir, onlyCase string) (*pcbLayoutEvalReport, error) {
	entries, err := os.ReadDir(casesDir)
	if err != nil {
		return nil, fmt.Errorf("read eval cases: %w", err)
	}
	report := &pcbLayoutEvalReport{SchemaVersion: 1, Status: "fail", Cases: []pcbLayoutEvalCase{}}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		id := entry.Name()
		if onlyCase != "" && id != onlyCase {
			continue
		}
		caseReport, err := runPCBLayoutEvalCase(filepath.Join(casesDir, id), id)
		if err != nil {
			return nil, fmt.Errorf("case %s: %w", id, err)
		}
		report.Cases = append(report.Cases, caseReport)
	}
	sort.Slice(report.Cases, func(i, j int) bool { return report.Cases[i].ID < report.Cases[j].ID })
	if len(report.Cases) == 0 {
		return nil, fmt.Errorf("no eval case found under %s", casesDir)
	}
	for _, c := range report.Cases {
		if c.Status == "pass" {
			report.Summary.Passed++
		} else {
			report.Summary.Failed++
		}
	}
	report.Summary.Cases = len(report.Cases)
	if report.Summary.Failed == 0 {
		report.Status = "pass"
	}
	return report, nil
}

func runPCBLayoutEvalCase(dir, id string) (pcbLayoutEvalCase, error) {
	out := pcbLayoutEvalCase{ID: id, Status: "fail"}
	load := func(name string, dst any) (bool, error) {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if os.IsNotExist(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if err := decodeStrict(raw, dst); err != nil {
			return false, fmt.Errorf("decode %s: %w", name, err)
		}
		return true, nil
	}
	var board pcbmodel.Board
	var request pcbsolve.Request
	var expect pcbLayoutEvalExpect
	if _, err := load("board.json", &board); err != nil {
		return out, err
	}
	if _, err := load("request.json", &request); err != nil {
		return out, err
	}
	if ok, err := load("expect.json", &expect); err != nil {
		return out, err
	} else if !ok {
		return out, fmt.Errorf("expect.json is missing")
	}
	var witness []pcbrouting.JointCandidate
	hasWitness, err := load("witness.json", &witness)
	if err != nil {
		return out, err
	}

	start := time.Now()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	solve, solveErr := pcbsolve.Solve(context.Background(), board, request)
	runtime.ReadMemStats(&after)
	elapsed := time.Since(start)
	out.Solve = pcbLayoutEvalSolve{
		Status: solve.Status, Reason: solve.Reason, Candidates: len(solve.Candidates),
		States: solve.States, Budget: solve.Budget, SearchComplete: solve.SearchComplete,
	}
	out.Cost = pcbLayoutEvalCost{
		States: solve.States, ElapsedMillis: elapsed.Milliseconds(), AllocBytes: after.TotalAlloc - before.TotalAlloc,
	}
	if solveErr != nil {
		out.Reason = "solve error: " + solveErr.Error()
		return out, nil
	}
	if solve.Status != expect.Status {
		out.Reason = fmt.Sprintf("solve status %s, expected %s (%s)", solve.Status, expect.Status, solve.Reason)
		return out, nil
	}
	if len(solve.Candidates) < expect.MinCandidates {
		out.Reason = fmt.Sprintf("%d candidate(s), expected at least %d", len(solve.Candidates), expect.MinCandidates)
		return out, nil
	}
	if len(solve.Candidates) > 0 {
		candidate := solve.Candidates[0]
		metrics := candidate.Metrics
		out.Metrics = &metrics
		if metrics.MovedGroups != expect.MovedGroups || metrics.NewVias != expect.NewVias {
			out.Reason = fmt.Sprintf("metrics movedGroups=%d newVias=%d, expected %d/%d",
				metrics.MovedGroups, metrics.NewVias, expect.MovedGroups, expect.NewVias)
			return out, nil
		}
		if expect.RequireIndependentCheck {
			err := pcbsolve.Check(context.Background(), board, request, candidate)
			check := &pcbLayoutEvalCheck{Status: "pass"}
			if err != nil {
				check.Status, check.Reason = "fail", err.Error()
			}
			out.IndependentCheck = check
			if err != nil {
				out.Reason = "independent check: " + err.Error()
				return out, nil
			}
		}
	}
	if hasWitness {
		verdict, err := evalcheck.Verify(board, request, witness)
		if err != nil {
			return out, err
		}
		out.Witness = &verdict
		if verdict.Status != evalcheck.Pass {
			out.Reason = "witness " + verdict.Status + ": " + verdict.Reason
			return out, nil
		}
	}
	out.Status = "pass"
	return out, nil
}
