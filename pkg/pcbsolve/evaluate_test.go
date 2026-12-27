package pcbsolve_test

import (
	"context"
	"strings"
	"testing"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcblayout"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbsolve"
)

func TestEvaluateLayoutReproducesSolvedCandidate(t *testing.T) {
	board, req := solveBoard(), solveRequest()
	rep, err := pcbsolve.Solve(context.Background(), board, req)
	if err != nil || len(rep.Candidates) == 0 {
		t.Fatalf("solve fixture: %v %+v", err, rep)
	}
	want := rep.Candidates[0]
	out, err := pcbsolve.EvaluateLayout(context.Background(), board, req, want.Moves)
	if err != nil {
		t.Fatal(err)
	}
	if out.Candidate == nil {
		t.Fatalf("evaluation rejected a solved layout: %+v", out.Attempt)
	}
	if out.Candidate.Metrics != want.Metrics {
		t.Fatalf("evaluation metrics %+v differ from solve %+v", out.Candidate.Metrics, want.Metrics)
	}
	if err := pcbsolve.Check(context.Background(), board, req, *out.Candidate); err != nil {
		t.Fatal(err)
	}
}

func TestEvaluateLayoutRejectsUndeclaredMove(t *testing.T) {
	board, req := solveBoard(), solveRequest()
	rep, err := pcbsolve.Solve(context.Background(), board, req)
	if err != nil || len(rep.Candidates) == 0 {
		t.Fatal(err)
	}
	moves := append([]pcblayout.Move(nil), rep.Candidates[0].Moves...)
	moves[0].DY = 61 // Outside both declared offsets.
	if _, err := pcbsolve.EvaluateLayout(context.Background(), board, req, moves); err == nil {
		t.Fatal("evaluation accepted a move outside the declared offset bounds")
	}
}

func TestEvaluateLayoutDoesNotShareCallerMoves(t *testing.T) {
	board, req := solveBoard(), solveRequest()
	rep, err := pcbsolve.Solve(context.Background(), board, req)
	if err != nil || len(rep.Candidates) == 0 {
		t.Fatal(err)
	}
	moves := rep.Candidates[0].Moves
	if len(moves) == 0 || len(moves[0].Refs) == 0 {
		t.Fatal("fixture has no move members")
	}
	want := moves[0].Refs[0]
	out, err := pcbsolve.EvaluateLayout(context.Background(), board, req, moves)
	if err != nil || out.Candidate == nil {
		t.Fatalf("evaluation: %v %+v", err, out)
	}
	out.Candidate.Moves[0].Refs[0] = "tampered"
	if moves[0].Refs[0] != want {
		t.Fatalf("candidate shares member slices with the caller: %q", moves[0].Refs[0])
	}
}

func TestEvaluateLayoutReportsMechanicalFinding(t *testing.T) {
	board, req := solveBoard(), automaticRequest(t)
	anchor, _ := board.Component("M1")
	out, err := pcbsolve.EvaluateLayout(context.Background(), board, req, []pcblayout.Move{{
		Group: "blocker", Refs: []string{"M1", "C1"}, Pivot: anchor.Anchor, DY: -80,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if out.Candidate != nil || len(out.Findings) == 0 {
		t.Fatalf("expected a mechanical finding without a candidate: %+v", out)
	}
	if out.Attempt.Status != pcbsolve.Fail || !strings.Contains(out.Attempt.Reason, "layout finding") {
		t.Fatalf("finding was not attributed: %+v", out.Attempt)
	}
}

func TestEvaluateLayoutReportsUnroutableWithoutCandidate(t *testing.T) {
	board, req := solveBoard(), solveRequest()
	out, err := pcbsolve.EvaluateLayout(context.Background(), board, req, nil)
	if err != nil {
		t.Fatal(err)
	}
	if out.Candidate != nil || len(out.Findings) != 0 {
		t.Fatalf("base layout should be mechanically legal but unroutable: %+v", out)
	}
	if out.Attempt.Status == "found" {
		t.Fatalf("unroutable layout reported as routed: %+v", out.Attempt)
	}
}
