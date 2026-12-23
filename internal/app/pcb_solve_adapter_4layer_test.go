package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func fourLayerStackupSnapshot(t *testing.T) boardSnapshot {
	t.Helper()
	snap := solveCLISnapshot(t)
	snap.CopperLayers = 4
	snap.Stackup = &boardStackup{
		CopperLayerCount: 4,
		Source:           "test-explicit-stackup",
		Layers: []boardStackupLayer{
			{ID: 1, Name: "TOP", Type: "TOP"},
			{ID: 15, Name: "IN1", Type: "SIGNAL"},
			{ID: 16, Name: "IN2", Type: "SIGNAL"},
			{ID: 2, Name: "BOTTOM", Type: "BOTTOM"},
		},
	}
	hash, err := boardSnapshotSemanticSHA256(&snap)
	if err != nil {
		t.Fatal(err)
	}
	snap.SemanticSHA256 = hash
	return snap
}

func TestParseBoardStackupUsesEnabledInnerLayers(t *testing.T) {
	raw := []any{
		map[string]any{"id": 1.0, "name": "Top Layer", "type": "TOP", "layerStatus": 1.0},
		map[string]any{"id": 2.0, "name": "Bottom Layer", "type": "BOTTOM", "layerStatus": 1.0},
		map[string]any{"id": 15.0, "name": "Inner1", "type": "PLANE", "layerStatus": 1.0},
		map[string]any{"id": 16.0, "name": "Inner2", "type": "SIGNAL", "layerStatus": 2.0},
		map[string]any{"id": 17.0, "name": "Inner3", "type": "SIGNAL", "layerStatus": 0.0},
	}
	stackup, ok := parseBoardStackup(raw, 4)
	if !ok || stackup == nil || len(stackup.Layers) != 4 {
		t.Fatalf("parseBoardStackup = %+v ok=%v", stackup, ok)
	}
	wantIDs := []int{1, 15, 16, 2}
	for i, want := range wantIDs {
		if stackup.Layers[i].ID != want {
			t.Fatalf("stackup layer %d id=%d want %d (%+v)", i, stackup.Layers[i].ID, want, stackup.Layers)
		}
	}
	if stackup.Layers[1].Type != "PLANE" || stackup.Layers[2].Type != "SIGNAL" {
		t.Fatalf("inner roles lost: %+v", stackup.Layers)
	}
	if _, ok := parseBoardStackup(raw, 6); ok {
		t.Fatal("six-layer stackup was accepted by the 2..4 solver adapter")
	}
}

func TestBoardSnapshotToModelFourLayerRolesAndPlaneNet(t *testing.T) {
	snap := fourLayerStackupSnapshot(t)
	board, err := boardSnapshotToModel(&snap)
	if err != nil {
		t.Fatal(err)
	}
	if len(board.Stackup.Copper) != 4 || board.Stackup.Copper[0].ID != 1 || board.Stackup.Copper[3].ID != 2 {
		t.Fatalf("copper stackup = %+v", board.Stackup.Copper)
	}
	if board.Stackup.Copper[1].Role != "signal" || board.Stackup.Copper[2].Role != "signal" {
		t.Fatalf("inner roles = %+v", board.Stackup.Copper)
	}

	snap.Stackup.Layers[2] = boardStackupLayer{ID: 16, Name: "GND", Type: "PLANE"}
	snap.Copper.Pours = []any{map[string]any{"primitiveId": "pour", "net": "GND", "layer": 16.0}}
	hash, err := boardSnapshotSemanticSHA256(&snap)
	if err != nil {
		t.Fatal(err)
	}
	snap.SemanticSHA256 = hash
	board, err = boardSnapshotToModel(&snap)
	if err != nil {
		t.Fatal(err)
	}
	if board.Stackup.Copper[2].Role != "plane" || board.Stackup.Copper[2].PlaneNet != "GND" {
		t.Fatalf("plane layer inference failed: %+v", board.Stackup.Copper[2])
	}

	snap.Stackup.Layers[1].ID = 15
	snap.Stackup.Layers[2].ID = 15
	if _, err := boardSnapshotToModel(&snap); err == nil {
		t.Fatal("duplicate inner layer id was accepted")
	}
}

func TestPCBLayoutDiagnoseFourLayerLanePlan(t *testing.T) {
	dir := t.TempDir()
	boardPath, requestPath, outPath, lanePath := filepath.Join(dir, "board.json"), filepath.Join(dir, "request.json"), filepath.Join(dir, "diagnose.json"), filepath.Join(dir, "lane.json")
	snap := fourLayerStackupSnapshot(t)
	// Make the two fixture pads through-hole so all declared signal layers are
	// legal escape layers; the explicit plan routes them on different inner layers.
	for ci := range snap.Components {
		for pi := range snap.Components[ci].Pads {
			snap.Components[ci].Pads[pi].Layer = pcbLayerMulti
		}
	}
	hash, err := boardSnapshotSemanticSHA256(&snap)
	if err != nil {
		t.Fatal(err)
	}
	snap.SemanticSHA256 = hash
	writeSolveCLIJSON(t, boardPath, snap)
	request := solveCLIRequest()
	request.Layout.Groups = nil
	request.Routing.MaxDetour = 1000
	for i := range request.Routing.Demands {
		request.Routing.Demands[i].Layers = []int{1, 15, 16, 2}
		request.Routing.Demands[i].MaxVias = 0
	}
	writeSolveCLIJSON(t, requestPath, request)
	plan := `{"pitch":20,"width":4,"exactFallback":true,"layers":{"a":[15],"b":[16]}}`
	if err := os.WriteFile(lanePath, []byte(plan), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	cmd := newPcbLayoutDiagnoseCmd(&stdout, &stderr)
	cmd.SetArgs([]string{"--board", boardPath, "--from", requestPath, "--lane-plan", lanePath, "--out", outPath})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("4-layer diagnose: %v\n%s", err, stderr.String())
	}
	var report struct {
		Status string `json:"status"`
		Lane   *struct {
			Complete bool `json:"complete"`
			Checked  bool `json:"checked"`
			Demands  []struct {
				ID     string `json:"id"`
				Layers []int  `json:"layers"`
			} `json:"demands"`
		} `json:"lane"`
	}
	raw, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &report); err != nil {
		t.Fatal(err)
	}
	if report.Status != "pass" || report.Lane == nil || !report.Lane.Checked || !report.Lane.Complete || len(report.Lane.Demands) != 2 {
		t.Fatalf("4-layer diagnosis report = %s", raw)
	}
	if len(report.Lane.Demands[0].Layers) != 1 || report.Lane.Demands[0].Layers[0] != 15 || report.Lane.Demands[1].Layers[0] != 16 {
		t.Fatalf("4-layer plan layers = %+v", report.Lane.Demands)
	}
}
