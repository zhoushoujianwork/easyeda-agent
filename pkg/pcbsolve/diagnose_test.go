package pcbsolve_test

import (
	"context"
	"strings"
	"testing"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbsolve"
)

func TestDiagnoseFixedLayoutPassesAndReportsAllDemands(t *testing.T) {
	board, req := solveBoard(), solveRequest()
	board.Components = append(board.Components[:0], board.Components[0], board.Components[1])
	req.Layout.Groups = nil
	report, err := pcbsolve.DiagnoseFixedLayout(context.Background(), board, req)
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != pcbsolve.Pass || report.RoutedDemands != 2 || report.TotalDemands != 2 || len(report.Unrouted) != 0 {
		t.Fatalf("fixed-layout diagnosis = %+v", report)
	}
	if len(report.Demands) != 2 || !report.FixedLayout {
		t.Fatalf("missing per-demand details: %+v", report)
	}
	for _, demand := range report.Demands {
		if demand.Status != "routed" || demand.Partial || demand.RouteCount == 0 {
			t.Fatalf("unexpected demand diagnosis: %+v", demand)
		}
	}
}

func TestDiagnoseFixedLayoutRejectsMovableGroups(t *testing.T) {
	board, req := solveBoard(), solveRequest()
	report, err := pcbsolve.DiagnoseFixedLayout(context.Background(), board, req)
	if err == nil || !strings.Contains(err.Error(), "fixed-layout") {
		t.Fatalf("movable groups were accepted: report=%+v err=%v", report, err)
	}
}

func TestDiagnoseFixedLayoutReportsBlockedDemandAndReasons(t *testing.T) {
	board, req := solveBoard(), solveRequest()
	req.Layout.Groups = nil
	req.Layout.FixedRefs = []string{"U1", "J1"}
	report, err := pcbsolve.DiagnoseFixedLayout(context.Background(), board, req)
	if err != nil {
		t.Fatal(err)
	}
	if report.Status == pcbsolve.Pass || report.RoutedDemands == report.TotalDemands || len(report.Unrouted) == 0 {
		t.Fatalf("blocked fixed placement passed: %+v", report)
	}
	if len(report.Conflicts) == 0 && len(report.Blockers) == 0 {
		t.Fatalf("blocked diagnosis omitted conflict/blocker reasons: %+v", report)
	}
	if len(report.Demands) != 2 {
		t.Fatalf("missing per-demand diagnosis: %+v", report.Demands)
	}
	for _, demand := range report.Demands {
		if demand.Status == "routed" && !demand.Partial {
			t.Fatalf("non-pass routed demand is not marked partial: %+v", demand)
		}
	}
	if len(report.Limitations) == 0 {
		t.Fatalf("bounded failure omitted limitations: %+v", report)
	}
	if len(report.ConflictSummary) == 0 || len(report.Causes) == 0 {
		t.Fatalf("aggregated conflict/cause report missing: summary=%+v causes=%+v", report.ConflictSummary, report.Causes)
	}
	for _, cause := range report.Causes {
		if cause.Category == "" || cause.Advice == "" || cause.Count <= 0 {
			t.Fatalf("incomplete cause advice: %+v", cause)
		}
	}
	if report.Capacity == nil || report.Capacity.Advice == "" || report.Capacity.Demands != 2 {
		t.Fatalf("lane capacity diagnosis missing: %+v", report.Capacity)
	}
}

func TestDiagnoseFixedLayoutRejectsInvalidRequest(t *testing.T) {
	board, req := solveBoard(), solveRequest()
	req.Routing.Demands[0].Layers = nil
	if _, err := pcbsolve.DiagnoseFixedLayout(context.Background(), board, req); err == nil {
		t.Fatal("invalid request was accepted")
	}
}
