// Package solvecase loads and judges one frozen solver case directory
// (board.json, request.json, expect.json and an optional witness.json).
//
// It is the single definition of what a case expects and when it passes, used
// by both the pcbsolve file-case regression test and `easyeda pcb layout eval`.
// Every problem with one case, including unreadable or missing input, is
// reported as that case's failure so a run over many cases always finishes.
package solvecase

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbmodel"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbsolve"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbsolve/evalcheck"
)

const (
	Pass = "pass"
	Fail = "fail"
)

// Expect is the strict content of expect.json.
type Expect struct {
	Status                  string `json:"status"`
	MinCandidates           int    `json:"minCandidates"`
	MovedGroups             int    `json:"movedGroups"`
	NewVias                 int    `json:"newVias"`
	RequireIndependentCheck bool   `json:"requireIndependentCheck"`
	// ErrorContains turns a case into an explicit-refusal case: the solver must
	// fail with an error containing this text instead of returning a candidate.
	ErrorContains string `json:"errorContains"`
	// PlaneStitches requires at least this many independently verified same-net
	// plane contacts in the first candidate.
	PlaneStitches int `json:"planeStitches"`
	// PlaneTerminations requires at least this many verified pad-to-plane
	// witnesses.
	PlaneTerminations int `json:"planeTerminations"`
}

// Case is one loaded case directory.
type Case struct {
	Board      pcbmodel.Board
	Request    pcbsolve.Request
	Expect     Expect
	Witness    []pcbrouting.JointCandidate
	HasWitness bool // witness.json exists (even if it decodes to null or [])
}

type SolveSummary struct {
	Status         string `json:"status"`
	Reason         string `json:"reason,omitempty"`
	Candidates     int    `json:"candidates"`
	States         int    `json:"states"`
	Budget         int    `json:"budget"`
	SearchComplete bool   `json:"searchComplete"`
}

type CheckResult struct {
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
}

// Cost is measured around the production Solve call only. AllocBytes is the
// process-wide runtime.MemStats.TotalAlloc delta over that call: it includes
// goroutines Solve starts, and also anything else the process allocates at the
// same time, so it is only a clean per-case figure when cases run one after
// another with nothing else running (as `pcb layout eval` does).
type Cost struct {
	States        int    `json:"states"`
	ElapsedMillis int64  `json:"elapsedMillis"`
	AllocBytes    uint64 `json:"allocBytes"`
}

type Result struct {
	ID               string            `json:"id"`
	Status           string            `json:"status"`
	Reason           string            `json:"reason,omitempty"`
	Solve            SolveSummary      `json:"solve"`
	IndependentCheck *CheckResult      `json:"independentCheck,omitempty"`
	Witness          *evalcheck.Report `json:"witness,omitempty"`
	Metrics          *pcbsolve.Metrics `json:"metrics,omitempty"`
	Cost             Cost              `json:"cost"`
}

// Load reads a case directory. board.json, request.json and expect.json are
// required; witness.json is optional. All files are decoded strictly.
func Load(dir string) (Case, error) {
	var c Case
	for _, f := range []struct {
		name     string
		dst      any
		optional bool
	}{
		{"board.json", &c.Board, false},
		{"request.json", &c.Request, false},
		{"expect.json", &c.Expect, false},
		{"witness.json", &c.Witness, true},
	} {
		raw, err := os.ReadFile(filepath.Join(dir, f.name))
		if os.IsNotExist(err) {
			if f.optional {
				continue
			}
			return Case{}, fmt.Errorf("%s is missing", f.name)
		}
		if err != nil {
			return Case{}, err
		}
		if err := decodeStrict(raw, f.dst); err != nil {
			return Case{}, fmt.Errorf("decode %s: %w", f.name, err)
		}
		if f.name == "witness.json" {
			c.HasWitness = true
		}
	}
	return c, nil
}

// Run loads and judges the case in dir. It never returns an error: a case that
// cannot be loaded or judged is a failed Result with the reason.
func Run(ctx context.Context, dir, id string) Result {
	c, err := Load(dir)
	if err != nil {
		return Result{ID: id, Status: Fail, Reason: "load: " + err.Error()}
	}
	return Judge(ctx, id, c)
}

// Judge runs the production solver on the case and compares it with the
// expectation, the production independent Check and, when present, the
// witness verdict from evalcheck (which never calls the production solver).
func Judge(ctx context.Context, id string, c Case) Result {
	out := Result{ID: id, Status: Fail}
	start := time.Now()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	solve, solveErr := pcbsolve.Solve(ctx, c.Board, c.Request)
	runtime.ReadMemStats(&after)
	out.Solve = SolveSummary{
		Status: solve.Status, Reason: solve.Reason, Candidates: len(solve.Candidates),
		States: solve.States, Budget: solve.Budget, SearchComplete: solve.SearchComplete,
	}
	out.Cost = Cost{States: solve.States, ElapsedMillis: time.Since(start).Milliseconds(), AllocBytes: after.TotalAlloc - before.TotalAlloc}
	want := c.Expect
	if want.ErrorContains != "" {
		if solveErr == nil || !strings.Contains(solveErr.Error(), want.ErrorContains) {
			out.Reason = fmt.Sprintf("expected refusal containing %q, got error %v / status %s", want.ErrorContains, solveErr, solve.Status)
			return out
		}
		out.Status = Pass
		return out
	}
	if solveErr != nil {
		out.Reason = "solve error: " + solveErr.Error()
		return out
	}
	if solve.Status != want.Status {
		out.Reason = fmt.Sprintf("solve status %s, expected %s (%s)", solve.Status, want.Status, solve.Reason)
		return out
	}
	if len(solve.Candidates) < want.MinCandidates {
		out.Reason = fmt.Sprintf("%d candidate(s), expected at least %d", len(solve.Candidates), want.MinCandidates)
		return out
	}
	if len(solve.Candidates) > 0 {
		candidate := solve.Candidates[0]
		metrics := candidate.Metrics
		out.Metrics = &metrics
		if metrics.MovedGroups != want.MovedGroups || metrics.NewVias != want.NewVias {
			out.Reason = fmt.Sprintf("metrics movedGroups=%d newVias=%d, expected %d/%d",
				metrics.MovedGroups, metrics.NewVias, want.MovedGroups, want.NewVias)
			return out
		}
		if len(candidate.PlaneTerminations) < want.PlaneTerminations {
			out.Reason = fmt.Sprintf("plane terminations %d, expected at least %d", len(candidate.PlaneTerminations), want.PlaneTerminations)
			return out
		}
		if len(candidate.PlaneStitches) < want.PlaneStitches {
			out.Reason = fmt.Sprintf("plane stitches %d, expected at least %d", len(candidate.PlaneStitches), want.PlaneStitches)
			return out
		}
		if want.RequireIndependentCheck {
			check := &CheckResult{Status: Pass}
			out.IndependentCheck = check
			if err := pcbsolve.Check(ctx, c.Board, c.Request, candidate); err != nil {
				check.Status, check.Reason = Fail, err.Error()
				out.Reason = "independent check: " + err.Error()
				return out
			}
		}
	}
	if c.HasWitness {
		verdict, err := evalcheck.Verify(c.Board, c.Request, c.Witness)
		if err != nil {
			out.Reason = "witness: " + err.Error()
			return out
		}
		out.Witness = &verdict
		if verdict.Status != evalcheck.Pass {
			out.Reason = "witness " + verdict.Status + ": " + verdict.Reason
			return out
		}
	}
	out.Status = Pass
	return out
}

func decodeStrict(raw []byte, dst any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return fmt.Errorf("multiple JSON values are not allowed")
		}
		return err
	}
	return nil
}
