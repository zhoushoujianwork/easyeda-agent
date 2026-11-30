package evalcheck_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbmodel"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbsolve"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbsolve/evalcheck"
)

func loadCase(t *testing.T) (pcbmodel.Board, pcbsolve.Request, []pcbrouting.JointCandidate) {
	t.Helper()
	dir := filepath.Join("..", "testdata", "fixed-route-order")
	var board pcbmodel.Board
	var request pcbsolve.Request
	var witness []pcbrouting.JointCandidate
	read := func(name string, dst any) {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, dst); err != nil {
			t.Fatalf("decode %s: %v", name, err)
		}
	}
	read("board.json", &board)
	read("request.json", &request)
	read("witness.json", &witness)
	return board, request, witness
}

func TestVerifyPublishedWitness(t *testing.T) {
	board, request, witness := loadCase(t)
	report, err := evalcheck.Verify(board, request, witness)
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != evalcheck.Pass {
		t.Fatalf("witness should pass: %+v", report)
	}
	if report.RouteLength <= 0 || report.Bends != 4 {
		t.Fatalf("unexpected witness metrics: %+v", report)
	}
	if len(report.CheckedRules) == 0 || len(report.Unsupported) == 0 {
		t.Fatal("report must declare what it covered and what it did not")
	}
}

func TestVerifyRejectsCrossingStraightRoute(t *testing.T) {
	board, request, witness := loadCase(t)
	for i := range witness {
		if witness[i].DemandID == "a" {
			witness[i].Routes[0].Points = []pcbmodel.Point{{30, 100}, {270, 100}}
		}
	}
	report, err := evalcheck.Verify(board, request, witness)
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != evalcheck.Fail {
		t.Fatalf("crossing witness should fail: %+v", report)
	}
}

func TestVerifyRejectsWrongNetAndThinTrack(t *testing.T) {
	board, request, witness := loadCase(t)
	for i := range witness {
		if witness[i].DemandID == "b" {
			witness[i].Routes[0].Net = "A"
		}
	}
	report, err := evalcheck.Verify(board, request, witness)
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != evalcheck.Fail {
		t.Fatalf("wrong net should fail: %+v", report)
	}

	_, _, witness = loadCase(t)
	for i := range witness {
		if witness[i].DemandID == "a" {
			witness[i].Routes[0].Width = 3
		}
	}
	report, err = evalcheck.Verify(board, request, witness)
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != evalcheck.Fail {
		t.Fatalf("thin track should fail: %+v", report)
	}
}

func TestVerifyDeclaresViaWitnessUnsupported(t *testing.T) {
	board, request, witness := loadCase(t)
	for i := range witness {
		if witness[i].DemandID == "a" {
			witness[i].Vias = []pcbrouting.RouteVia{{ID: "v1", Net: "A", At: pcbmodel.Point{80, 100}, Diameter: 16, Drill: 8, From: 1, To: 2}}
		}
	}
	report, err := evalcheck.Verify(board, request, witness)
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != evalcheck.Unsupported {
		t.Fatalf("via witness must be declared unsupported: %+v", report)
	}
}
