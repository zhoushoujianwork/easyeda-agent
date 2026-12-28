package app

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/jlcdfm"
)

func TestPcbDfmCmd_OfflineFromSnapshot(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "board.json")

	vis := true
	strokeMil := 8.0 // ~0.203 mm
	arcsAvail := true
	snap := boardSnapshot{
		Project:      "demo-dfm",
		CopperLayers: 2,
		Outline: &boardOutline{
			Source: "polygon",
			BBox:   layoutBBox{MinX: 0, MinY: 0, MaxX: 1500, MaxY: 1200}, // ~38.1 x 30.48 mm
		},
		Availability: map[string]string{"silk": "available"},
		Components: []boardComp{
			{
				ID: "c1", Designator: "R1", Footprint: "R0603", Layer: 1,
				Pads: []boardPad{
					{ID: "p1", Number: "1", Net: "VCC", Layer: 1, X: 200, Y: 200, W: 30, H: 30, Shape: []any{"RECT", 30, 30, 0}},
					{ID: "p2", Number: "2", Net: "GND", Layer: 1, X: 260, Y: 200, W: 30, H: 30, Shape: []any{"RECT", 30, 30, 0}},
				},
			},
		},
		Silk: []pcbSilkText{
			{ID: "s1", Text: "R1", Layer: 3, X: 200, Y: 240, FontSize: 40, LineWidth: &strokeMil, Visible: &vis},
		},
		Copper: &boardCopperSnapshot{
			Availability:  map[string]string{"routing": "available", "vias": "available"},
			ArcsAvailable: &arcsAvail,
			Lines: []any{
				map[string]any{"primitiveId": "l1", "net": "VCC", "layer": 1, "startX": 200, "startY": 200, "endX": 200, "endY": 600, "lineWidth": 10},
				map[string]any{"primitiveId": "l2", "net": "GND", "layer": 1, "startX": 260, "startY": 200, "endX": 260, "endY": 600, "lineWidth": 10},
			},
			Arcs: []any{},
			Vias: []any{
				map[string]any{"primitiveId": "v1", "net": "GND", "x": 500, "y": 500, "holeDiameter": 12, "diameter": 24},
			},
		},
	}
	blob, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("marshal snapshot: %v", err)
	}
	if err := os.WriteFile(path, blob, 0o600); err != nil {
		t.Fatalf("write snapshot: %v", err)
	}

	var stdout, stderr bytes.Buffer
	win := ""
	cmd := newPcbDfmCmd(&appConfig{}, &win, &stdout, &stderr)
	cmd.SetArgs([]string{"--from", path, "--material", "FR4", "--smt", "economy", "--json"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("expected clean FR4+SMT economy board to pass, got err=%v stdout=%s", err, stdout.String())
	}

	var rep jlcdfm.Report
	if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
		t.Fatalf("unmarshal report: %v", err)
	}
	if rep.Verdict != "pass" || !rep.OK {
		t.Fatalf("expected verdict=pass, got %+v", rep)
	}

	// Now inject a 2-mil (~0.05mm) trace and verify CLI exits non-zero and reports pcb.trace_width failure.
	snap.Copper.Lines = append(snap.Copper.Lines, map[string]any{
		"primitiveId": "l_bad", "net": "SIG", "layer": 1, "startX": 800, "startY": 200, "endX": 900, "endY": 200, "lineWidth": 2,
	})
	blob2, _ := json.Marshal(snap)
	badPath := filepath.Join(dir, "board-bad.json")
	_ = os.WriteFile(badPath, blob2, 0o600)

	stdout.Reset()
	cmd2 := newPcbDfmCmd(&appConfig{}, &win, &stdout, &stderr)
	cmd2.SetArgs([]string{"--from", badPath, "--material", "FR4", "--json"})
	if err := cmd2.Execute(); err == nil {
		t.Fatalf("expected non-zero error for 2-mil trace violation")
	}
	var rep2 jlcdfm.Report
	if err := json.Unmarshal(stdout.Bytes(), &rep2); err != nil {
		t.Fatalf("unmarshal failed report: %v", err)
	}
	if rep2.Verdict != "fail" || rep2.Summary.Fail == 0 {
		t.Fatalf("expected fail verdict, got %+v", rep2)
	}
}

func TestPcbDfmIncompleteSnapshots(t *testing.T) {
	for name, mutate := range map[string]func(*boardSnapshot){
		"incomplete rectangle": func(s *boardSnapshot) {
			s.Components = []boardComp{{ID: "c", Designator: "U1", Pads: []boardPad{{Layer: 1, W: 30, H: 30, Shape: []any{"RECT", 30.0, 30.0}}}}}
		},
		"components":            func(s *boardSnapshot) { s.Components = nil },
		"failed component read": func(s *boardSnapshot) { s.ComponentsAvailability = "unavailable" },
		"pads":                  func(s *boardSnapshot) { s.Components = []boardComp{{ID: "c", Designator: "U1"}} },
		"missing lines":         func(s *boardSnapshot) { s.Copper.Lines = nil },
		"missing vias":          func(s *boardSnapshot) { s.Copper.Vias = nil },
		"arc support unknown":   func(s *boardSnapshot) { s.Copper.ArcsAvailable = nil },
		"failed silk read": func(s *boardSnapshot) {
			s.Availability["silk"] = "unknown"
			s.Silk = []pcbSilkText{{Text: "A", FontSize: 50}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			yes := true
			s := boardSnapshot{CopperLayers: 2, Outline: &boardOutline{Source: "polygon", BBox: layoutBBox{MaxX: 1500, MaxY: 1200}}, Components: []boardComp{},
				Availability: map[string]string{"silk": "available"},
				Copper:       &boardCopperSnapshot{Availability: map[string]string{"routing": "available", "vias": "available"}, Lines: []any{}, Arcs: []any{}, ArcsAvailable: &yes, Vias: []any{}}}
			mutate(&s)
			in, err := boardSnapshotToJlcDfmInput(&s)
			if err != nil {
				t.Fatal(err)
			}
			rep, err := jlcdfm.Check(in, jlcdfm.Options{Material: "FR4", SMT: "economy"})
			if err != nil || rep.OK || rep.Verdict != "incomplete" || rep.Summary.Unknown == 0 {
				t.Fatalf("expected incomplete, got %s (%v)", rep.Verdict, err)
			}
		})
	}
}

// 使用脱敏重建的排针快照（mil）。DFM 必须从原始孔元组重算，不能信任旧投影。
func TestPcbDfmRoundHoleReadback(t *testing.T) {
	raw, err := os.ReadFile("testdata/pcb_dfm/pth.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		change func(*boardPad)
		want   string
	}{
		{"round", func(p *boardPad) { p.HoleGeometry = nil }, "pass"},
		{"ellipse", func(p *boardPad) { p.Shape = []any{"ELLIPSE", 66.9, 66.9}; p.Hole = []any{"ROUND", 4.3308} }, "pass"},
		{"thin ring", func(p *boardPad) { p.Hole = []any{"ROUND", 62.0} }, "fail"},
		{"missing offset", func(p *boardPad) { p.HoleOffsetY = nil }, "unknown"},
		{"missing tuple", func(p *boardPad) { p.Hole = nil }, "unknown"},
		{"slot", func(p *boardPad) { p.Hole = []any{"SLOT", 30.0, 64.0} }, "unknown"},
		{"polygonal land", func(p *boardPad) { p.Shape = []any{"NGON", 66.9, 6.0} }, "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var snap boardSnapshot
			if err := json.Unmarshal(raw, &snap); err != nil {
				t.Fatal(err)
			}
			tc.change(&snap.Components[0].Pads[0])
			input, err := boardSnapshotToJlcDfmInput(&snap)
			if err != nil {
				t.Fatal(err)
			}
			if len(input.Pads) != 1 || !input.Pads[0].ThroughHole {
				t.Fatalf("lost PTH pad: %+v", input.Pads)
			}
			if tc.want == "pass" && math.Abs(input.Pads[0].DrillMM-1.1000232) > 1e-8 {
				t.Fatalf("drill = %v mm", input.Pads[0].DrillMM)
			}
			rep, err := jlcdfm.Check(input, jlcdfm.Options{Material: "FR4"})
			if err != nil {
				t.Fatal(err)
			}
			for _, item := range rep.Items {
				if item.ID == "pcb.pth_pad_ring" {
					if item.Status != tc.want {
						t.Fatalf("want %s, got %+v", tc.want, item)
					}
					return
				}
			}
			t.Fatal("missing PTH ring check")
		})
	}
}
