package app

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestViaStitchFiltersArcAndRefusesUnknownGeometry(t *testing.T) {
	_, snap := escapeFixture()
	snap.Rules.Measured = []string{pcbRuleFieldClearance, pcbRuleFieldClearanceTrackTrack, pcbRuleFieldCopperToEdge}
	snap.Copper.Arcs = []any{map[string]any{
		"primitiveId": "arc", "net": "SIG", "layer": 2.0,
		"startX": 100.0, "startY": 100.0, "endX": 200.0, "endY": 100.0,
		"arcAngle": 180.0, "lineWidth": 5.0,
	}}
	points := [][2]float64{{150, 50}, {150, 100}, {150, 150}}
	safe, err := filterViaStitchSites(snap, "GND", points, 50, 8, 16)
	if err != nil || len(safe) != 2 || safe[0] != points[1] || safe[1] != points[2] {
		t.Fatalf("arc clearance = %v, %v", safe, err)
	}
	snap.Copper.ArcsAvailable = nil
	if _, err := filterViaStitchSites(snap, "GND", points, 50, 8, 16); err == nil {
		t.Fatal("unknown arc inventory should stop placement")
	}
}

func TestViaStitchDryRunReadsLiveLayerCount(t *testing.T) {
	layersRead := false
	cfg := captureFixture(t, func(action string, response map[string]any) {
		switch action {
		case "pcb.layers.list":
			layersRead = true
		case "pcb.outline.get":
			response["result"] = map[string]any{"points": [][]float64{{0, 0}, {300, 0}, {300, 300}, {0, 300}}}
		case "pcb.drc.rules":
			response["result"] = ceshiRuleResult()
		case "pcb.via.create":
			t.Error("dry run must not create a via")
		}
	})
	var stdout, stderr bytes.Buffer
	cmd := newPcbCmd(cfg, &stdout, &stderr)
	cmd.SetArgs([]string{"via-stitch", "--window", "window", "--rect", "50,50,150,150", "--pitch", "100", "--avoid-copper", "--dry-run"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	var report struct {
		Count  int
		DryRun bool
	}
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil || !layersRead || !report.DryRun || report.Count != 4 {
		t.Fatalf("layerRead=%t report=%s error=%v", layersRead, stdout.String(), err)
	}
}
