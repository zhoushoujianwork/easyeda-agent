package app

import (
	"bytes"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/route"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func batchFixture() *boardSnapshot {
	_, s := routeSolverFixture()
	s.ComponentsAvailability = "available"
	s.Stackup = &boardStackup{CopperLayerCount: 2}
	s.Rules.ClearanceTrackTrackMil = 6
	return s
}
func TestPCBRouteBatchOffline(t *testing.T) {
	d := t.TempDir()
	in, out := filepath.Join(d, "board.json"), filepath.Join(d, "plan.json")
	s := batchFixture()
	writeRouteJSON(t, in, s)
	var stdout, stderr bytes.Buffer
	run := func(args ...string) error {
		stdout.Reset()
		stderr.Reset()
		cmd := newPcbRouteCmd(&stdout, &stderr)
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true
		cmd.SetArgs(append([]string{"batch", "--board", in, "--out", out}, args...))
		return cmd.Execute()
	}
	if err := run("--net", "A", "--net", "B"); err != nil {
		t.Fatal(err, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), `"nativeDRC":"not-run"`) {
		t.Fatal(stdout.String())
	}
	target, err := loadPlanApplyTarget(out, map[int]int{0: 1, 1: 2}, nil)
	if err != nil || len(target.Replace) != 2 || len(target.Lines) == 0 {
		t.Fatal(target, err)
	}
	if err := run("--net", "A"); err == nil {
		t.Fatal("overwrote existing plan")
	}
	out = filepath.Join(d, "blocked.json")
	for _, args := range [][]string{{"--net", "A", "--movable", "A"}, {"--net", "unknown"}, {"--net", "A", "--width", "2"}, {"--net", "A", "--seeds", "0"}} {
		if err := run(args...); err == nil {
			t.Fatal(args)
		}
	}
	// Block both layers from edge to edge.
	for _, layer := range []int{1, 2} {
		s.Copper.Lines = append(s.Copper.Lines, map[string]any{"net": "wall", "layer": layer, "startX": 150, "startY": 0, "endX": 150, "endY": 200, "lineWidth": 20, "locked": true})
	}
	writeRouteJSON(t, in, s)
	if err := run("--net", "A"); err == nil || !strings.Contains(stdout.String(), `"planWritten":false`) {
		t.Fatal(err, stdout.String())
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatal("partial plan exported")
	}
}

func TestPCBRouteBatchRejectsUnsupported(t *testing.T) {
	for _, mutate := range []func(*boardSnapshot){
		func(s *boardSnapshot) { s.CopperLayers = 4 },
		func(s *boardSnapshot) { s.Copper.ArcsAvailable = nil },
		func(s *boardSnapshot) { s.Copper.Availability["vias"] = "unknown" },
		func(s *boardSnapshot) { s.Copper.Lines = []any{map[string]any{"net": "A", "layer": 1, "locked": true}} },
		func(s *boardSnapshot) { s.Copper.Pours = []any{map[string]any{"net": "A", "layer": 1}} },
		func(s *boardSnapshot) { s.Partial = []string{"missing"} },
		func(s *boardSnapshot) { s.Rules = nil },
		func(s *boardSnapshot) { s.FootprintHoles = []boardFootprintHole{{Status: "unknown"}} },
	} {
		s := batchFixture()
		mutate(s)
		opt := negotiated.Options{Rules: route.DefaultRules()}
		if _, err := batchBoard(routeJSON(t, s), []string{"A"}, &opt); err == nil {
			t.Fatal("unsupported input accepted", s)
		}
	}
}

func TestPCBRouteBatchPourClearance(t *testing.T) {
	for _, tt := range []struct {
		cell        string
		value, want float64
	}{
		{"Copper/Plane Zone↔Track", 10, 10},
		{"Via↔Copper/Plane Zone", 12, 12},
		{"Copper/Plane Zone↔TH Pad", 11, 11},
		{"Board Outline↔Copper/Plane Zone", 20, 0},
		{"Copper/Plane Zone↔Track", 5, 0},
	} {
		s := batchFixture()
		s.Rules.SpacingMil = map[string]float64{tt.cell: tt.value}
		o := negotiated.Options{Rules: route.DefaultRules()}
		if _, err := batchBoard(routeJSON(t, s), []string{"A"}, &o); err != nil {
			t.Fatal(err)
		}
		got := 0.
		if o.Classes != nil {
			got = o.Classes.PourClearance
		}
		if got != tt.want {
			t.Fatalf("%s: override %g, want %g", tt.cell, got, tt.want)
		}
	}
}
