package app

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting"
)

func routeSolverFixture() (pcbRouteRequest, *boardSnapshot) {
	_, s := escapeFixture()
	return pcbRouteRequest{SchemaVersion: 1, Units: "mil", Net: "A", Layer: 1, WidthMil: 4, From: "U1.1", To: "J1.1", StepMil: 5, MaxDetourMil: 50, MaxStates: 100000}, s
}

func routeJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
func writeRouteJSON(t *testing.T, path string, v any) []byte {
	t.Helper()
	b := routeJSON(t, v)
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
	return b
}

func requireRouteSVG(t *testing.T, path string, fragments ...string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, fragment := range fragments {
		if !bytes.Contains(raw, []byte(fragment)) {
			t.Fatalf("preview %s lacks %q", path, fragment)
		}
	}
	decoder := xml.NewDecoder(bytes.NewReader(raw))
	for {
		if _, err := decoder.Token(); err == io.EOF {
			break
		} else if err != nil {
			t.Fatalf("invalid SVG %s: %v", path, err)
		}
	}
	return raw
}

func TestPCBRouteSubcommandsOfflineRoundTrip(t *testing.T) {
	in, s := routeSolverFixture()
	dir := t.TempDir()
	board := filepath.Join(dir, "board.json")
	request := filepath.Join(dir, "request.json")
	plan := filepath.Join(dir, "plan.json")
	check := filepath.Join(dir, "check.json")
	braw := writeRouteJSON(t, board, s)
	rraw := writeRouteJSON(t, request, in)
	var stdout, stderr bytes.Buffer
	// Exercise the real root/subcommand registration with an unusable daemon.
	for _, args := range [][]string{
		{"--host", "127.0.0.1", "--ports", "1", "pcb", "route", "solve", "--board", board, "--from", request, "--out", plan},
		{"--host", "127.0.0.1", "--ports", "1", "pcb", "route", "check", "--board", board, "--from", request, "--plan", plan, "--out", check},
	} {
		if code := Run(args, &stdout, &stderr); code != 0 {
			t.Fatalf("code %d: %s", code, stderr.String())
		}
	}
	for _, path := range []string{plan, check} {
		var rep pcbRouteReport
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &rep); err != nil {
			t.Fatal(err)
		}
		if rep.Status != "pass" || rep.BoardSHA256 != sha256String(braw) || rep.RequestSHA256 != sha256String(rraw) || rep.LengthMil != 200 || rep.Preview != strings.TrimSuffix(path, ".json")+".svg" {
			t.Fatalf("missing proof %+v", rep)
		}
		requireRouteSVG(t, rep.Preview, "PASS", "candidate route", "FROM U1.1", "TO J1.1", "bounded search envelope")
	}
	for path, want := range map[string][]byte{board: braw, request: rraw} {
		if got, _ := os.ReadFile(path); !bytes.Equal(got, want) {
			t.Fatal("offline command changed inputs")
		}
	}
	stdout.Reset()
	stderr.Reset()
	if code := Run([]string{"pcb", "route", "solve", "--help"}, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), "--board") || !strings.Contains(stdout.String(), "maxStates") {
		t.Fatalf("help missing contract: %s %s", stdout.String(), stderr.String())
	}
}

func TestPCBRouteCheckerDoesNotTrustPlanStatusOrMetrics(t *testing.T) {
	in, s := routeSolverFixture()
	s.Copper.Lines = []any{map[string]any{"primitiveId": "upper-obstacle", "net": "OTHER", "layer": 1.0, "startX": 150.0, "startY": 115.0, "endX": 150.0, "endY": 125.0, "lineWidth": 4.0}}
	braw, rraw := routeJSON(t, s), routeJSON(t, in)
	plan := newPCBRouteReport(braw, rraw)
	if err := solvePCBRoute(context.Background(), in, s, &plan); err != nil {
		t.Fatal(err)
	}
	// Reported metrics are informational. The checker computes them independently.
	plan.LengthMil = -123
	plan.Bends = 99
	plan.Search.Points = nil
	report := newPCBRouteReport(braw, rraw)
	if err := checkPCBRoute(context.Background(), in, s, plan, &report); err != nil || report.LengthMil != 200 || report.Bends != 0 {
		t.Fatalf("trusted stored metrics %+v %v", report, err)
	}
	for _, tc := range []struct {
		name   string
		change func(*pcbRouteReport)
	}{
		{"endpoint", func(p *pcbRouteReport) { p.Candidate.Points[0][0]++ }},
		{"net", func(p *pcbRouteReport) { p.Candidate.Net = "B" }},
		{"layer", func(p *pcbRouteReport) { p.Candidate.Layer = 2 }},
		{"width", func(p *pcbRouteReport) { p.Candidate.WidthMil = 1 }},
		{"provenance", func(p *pcbRouteReport) { p.BoardSHA256 = "stale" }},
		{"missing candidate", func(p *pcbRouteReport) { p.Candidate = nil }},
		{"collision", func(p *pcbRouteReport) { p.Candidate.Points = [][2]float64{{50, 80}, {90, 120}, {210, 120}, {250, 80}} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var copy pcbRouteReport
			_ = json.Unmarshal(routeJSON(t, plan), &copy)
			tc.change(&copy)
			rep := newPCBRouteReport(braw, rraw)
			if err := checkPCBRoute(context.Background(), in, s, copy, &rep); err == nil || rep.Status == "pass" {
				t.Fatalf("tampered plan passed %+v", rep)
			}
		})
	}
}

func TestPCBRouteCheckRendersRejectedCandidate(t *testing.T) {
	in, s := routeSolverFixture()
	s.Copper.Lines = []any{map[string]any{"primitiveId": "block", "net": "OTHER", "layer": 1.0, "startX": 150.0, "startY": 70.0, "endX": 150.0, "endY": 90.0, "lineWidth": 12.0}}
	dir := t.TempDir()
	board := filepath.Join(dir, "board.json")
	request := filepath.Join(dir, "request.json")
	planPath := filepath.Join(dir, "plan.json")
	checkPath := filepath.Join(dir, "check.json")
	braw, rraw := writeRouteJSON(t, board, s), writeRouteJSON(t, request, in)
	plan := newPCBRouteReport(braw, rraw)
	plan.Status = "pass"
	plan.Candidate = &pcbRouteCandidate{Net: in.Net, Layer: in.Layer, WidthMil: in.WidthMil, Points: [][2]float64{{50, 80}, {250, 80}}}
	writeRouteJSON(t, planPath, plan)
	var stdout, stderr bytes.Buffer
	if code := Run([]string{"pcb", "route", "check", "--board", board, "--from", request, "--plan", planPath, "--out", checkPath}, &stdout, &stderr); code == 0 {
		t.Fatal("colliding candidate check exited zero")
	}
	var report pcbRouteReport
	raw, err := os.ReadFile(checkPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &report); err != nil {
		t.Fatal(err)
	}
	if report.Status != "fail" || report.Candidate == nil {
		t.Fatalf("rejected candidate was lost: %+v", report)
	}
	requireRouteSVG(t, filepath.Join(dir, "check.svg"), "FAIL", "candidate route", "#fb7185", "violates clearance")
}

func TestPCBRouteRequestRejectsUnknownAndUnsupportedGeometry(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*pcbRouteRequest, *boardSnapshot)
		status string
	}{
		{"missing pad shape", func(in *pcbRouteRequest, s *boardSnapshot) { s.Components[1].Pads[0].Shape = nil }, "incomplete"},
		{"partial snapshot", func(in *pcbRouteRequest, s *boardSnapshot) { s.Partial = []string{"pads unavailable"} }, "incomplete"},
		{"unknown inventory", func(in *pcbRouteRequest, s *boardSnapshot) { s.Copper.Availability["poured"] = "unknown" }, "incomplete"},
		{"null inventory", func(in *pcbRouteRequest, s *boardSnapshot) { s.Copper.Vias = nil }, "incomplete"},
		{"fallback rules", func(in *pcbRouteRequest, s *boardSnapshot) { s.Rules.Source = "fallback" }, "incomplete"},
		{"unknown stackup", func(in *pcbRouteRequest, s *boardSnapshot) { s.CopperLayers = 0 }, "incomplete"},
		{"inner layer", func(in *pcbRouteRequest, s *boardSnapshot) { in.Layer = 15 }, "incomplete"},
		{"bad width", func(in *pcbRouteRequest, s *boardSnapshot) { in.WidthMil = 1 }, "fail"},
		{"net mismatch", func(in *pcbRouteRequest, s *boardSnapshot) { in.Net = "B" }, "fail"},
		{"unknown endpoint", func(in *pcbRouteRequest, s *boardSnapshot) { in.To = "J9.1" }, "incomplete"},
		{"duplicate endpoint", func(in *pcbRouteRequest, s *boardSnapshot) {
			s.Components[1].Pads = append(s.Components[1].Pads, s.Components[1].Pads[0])
		}, "incomplete"},
		{"wrong units", func(in *pcbRouteRequest, s *boardSnapshot) { in.Units = "mm" }, "fail"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in, s := routeSolverFixture()
			tc.change(&in, s)
			rep := newPCBRouteReport(nil, nil)
			if err := solvePCBRoute(context.Background(), in, s, &rep); err == nil || rep.Status != tc.status || rep.Candidate != nil {
				t.Fatalf("%+v %v", rep, err)
			}
		})
	}
}

func TestPCBRouteHonorsCutoutsRegionsAndStrokedFills(t *testing.T) {
	poly := []any{140.0, 70.0, "L", 160.0, 70.0, 160.0, 90.0, 140.0, 90.0, 140.0, 70.0}
	for _, kind := range []string{"slot", "no-wires", "static-copper", "poured-copper"} {
		t.Run(kind, func(t *testing.T) {
			in, s := routeSolverFixture()
			switch kind {
			case "slot":
				s.Copper.Fills = []any{map[string]any{"primitiveId": "slot", "layer": 12.0, "source": poly, "geometryAvailable": true, "fillMode": "solid", "lineWidth": 0.0}}
			case "no-wires":
				s.Copper.Regions = []any{map[string]any{"primitiveId": "ban", "layer": 1.0, "ruleType": []any{5.0}, "source": poly}}
			case "static-copper":
				s.Copper.Fills = []any{map[string]any{"primitiveId": "fill", "net": "OTHER", "layer": 1.0, "source": poly, "geometryAvailable": true, "fillMode": "solid", "lineWidth": 10.0}}
			case "poured-copper":
				s.Copper.Poured = []any{map[string]any{"primitiveId": "pour", "net": "OTHER", "layer": 1.0, "fills": []any{map[string]any{"id": "f1", "source": poly, "fill": true, "lineWidth": 10.0}}}}
			}
			rep := newPCBRouteReport(nil, nil)
			if err := solvePCBRoute(context.Background(), in, s, &rep); err != nil || rep.LengthMil <= 200 {
				t.Fatalf("did not detour around %s: %+v %v", kind, rep, err)
			}
			req, clear, _, err := preparePCBRouteRequest(in, s)
			if err != nil {
				t.Fatal(err)
			}
			if clear(req.From, req.To) {
				t.Fatal("straight copper crossed obstacle")
			}
			if kind == "static-copper" || kind == "poured-copper" {
				if clear([2]float64{120, 98}, [2]float64{180, 98}) {
					t.Fatal("polygon stroke width omitted")
				}
			}
			check := newPCBRouteReport(nil, nil)
			if err := checkPCBRoute(context.Background(), in, s, rep, &check); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestPCBRouteReportsIncompleteSearchAndProtectsFiles(t *testing.T) {
	in, s := routeSolverFixture()
	in.MaxStates = 1
	s.Copper.Lines = []any{map[string]any{"primitiveId": "wall", "net": "OTHER", "layer": 1.0, "startX": 150.0, "startY": 65.0, "endX": 150.0, "endY": 95.0, "lineWidth": 4.0}}
	dir := t.TempDir()
	board := filepath.Join(dir, "board.json")
	request := filepath.Join(dir, "request.json")
	plan := filepath.Join(dir, "plan.json")
	braw := writeRouteJSON(t, board, s)
	writeRouteJSON(t, request, in)
	var stdout, stderr bytes.Buffer
	args := []string{"pcb", "route", "solve", "--board", board, "--from", request, "--out", plan}
	if code := Run(args, &stdout, &stderr); code == 0 {
		t.Fatal("budget exhaustion exited zero")
	}
	raw, err := os.ReadFile(plan)
	if err != nil {
		t.Fatal("missing diagnostic report", err)
	}
	var rep pcbRouteReport
	_ = json.Unmarshal(raw, &rep)
	if rep.Status != "incomplete" || rep.Search == nil || rep.Search.Reason != "state-budget" || rep.Candidate != nil {
		t.Fatalf("%+v", rep)
	}
	requireRouteSVG(t, filepath.Join(dir, "plan.svg"), "INCOMPLETE", "state-budget", "bounded search envelope")
	alias := filepath.Join(dir, "alias.json")
	if err := os.Link(board, alias); err != nil {
		t.Fatal(err)
	}
	for _, out := range []string{board, request, alias} {
		args[len(args)-1] = out
		if code := Run(args, &stdout, &stderr); code == 0 {
			t.Fatal("overwrote input", out)
		}
	}
	args[len(args)-1] = filepath.Join(dir, "bad.svg")
	if code := Run(args, &stdout, &stderr); code == 0 {
		t.Fatal("accepted SVG as JSON report path")
	}
	if got, _ := os.ReadFile(board); !bytes.Equal(got, braw) {
		t.Fatal("input changed")
	}
	for _, bad := range []string{`{"schemaVersion":1,"units":"mil","maxVia":1}`, `{} {}`} {
		if err := decodePCBRouteJSON([]byte(bad), &pcbRouteRequest{}, true); err == nil {
			t.Fatal("unknown/trailing request accepted")
		}
	}
}

func TestPCBRouteRejectsUnknownAreaSemantics(t *testing.T) {
	poly := []any{140.0, 70.0, "L", 160.0, 70.0, 160.0, 90.0, 140.0, 90.0, 140.0, 70.0}
	for _, mutate := range []func(map[string]any){
		func(m map[string]any) { m["fill"] = false }, func(m map[string]any) { delete(m, "lineWidth") },
	} {
		in, s := routeSolverFixture()
		fill := map[string]any{"id": "f", "source": poly, "fill": true, "lineWidth": 0.0}
		mutate(fill)
		s.Copper.Poured = []any{map[string]any{"primitiveId": "p", "net": "OTHER", "layer": 1.0, "fills": []any{fill}}}
		rep := newPCBRouteReport(nil, nil)
		if err := solvePCBRoute(context.Background(), in, s, &rep); err == nil || rep.Status != "incomplete" {
			t.Fatalf("unknown area accepted %+v %v", rep, err)
		}
	}
}

// #473: poured copper with ARC edges (a live GND pour had 414 of them) no
// longer makes route solve incomplete. Arcs are flattened to chords and the
// stroke is widened by the chord error, so the true bulge is still an obstacle.
func TestPCBRouteFlattensCurvedPourConservatively(t *testing.T) {
	// A 20 mil square whose top edge is a half circle bulging to y=100.
	bulge := []any{140.0, 70.0, "L", 160.0, 70.0, 160.0, 90.0, "ARC", 180.0, 140.0, 90.0, "L", 140.0, 70.0}
	for _, sweep := range []float64{180, -180} {
		in, s := routeSolverFixture()
		src := append([]any(nil), bulge...)
		src[7] = sweep
		s.Copper.Poured = []any{map[string]any{"primitiveId": "gnd", "net": "GND", "layer": 1.0, "fills": []any{map[string]any{"id": "f1", "source": src, "fill": true, "lineWidth": 0.0}}}}
		rep := newPCBRouteReport(nil, nil)
		if err := solvePCBRoute(context.Background(), in, s, &rep); err != nil || rep.Status != "pass" || rep.LengthMil <= 200 {
			t.Fatalf("sweep %v: curved pour not routed around: %+v %v", sweep, rep, err)
		}
		_, clear, _, err := preparePCBRouteRequest(in, s)
		if err != nil {
			t.Fatal(err)
		}
		// The bulge sits on one side of the chord y=90 depending on the sweep;
		// a track 2 mil beyond the bulge edge on that side must be refused.
		y := 102.0 + in.WidthMil/2
		if sweep < 0 {
			y = 92.0 + in.WidthMil/2 // bulges into the square: the corners at y=90 are outermost
		}
		if clear([2]float64{120, y}, [2]float64{180, y}) {
			t.Fatalf("sweep %v: track at y=%v crosses the pour clearance", sweep, y)
		}
		check := newPCBRouteReport(nil, nil)
		if err := checkPCBRoute(context.Background(), in, s, rep, &check); err != nil || check.Status != "pass" {
			t.Fatalf("independent check: %s %v", check.Status, err)
		}
	}
	// Same-net copper is not an obstacle at all.
	in, s := routeSolverFixture()
	s.Copper.Poured = []any{map[string]any{"primitiveId": "a", "net": "A", "layer": 1.0, "fills": []any{map[string]any{"id": "f1", "source": bulge, "fill": true, "lineWidth": 0.0}}}}
	if rep := newPCBRouteReport(nil, nil); solvePCBRoute(context.Background(), in, s, &rep) != nil || rep.Status != "pass" {
		t.Fatalf("same-net curved pour: %+v", rep)
	}
}

// Blue Pill (2026-12-10): a board-wide GND pour left no channel on TOP, so
// every signal net was no-path-within-bounds. ignorePoured treats pours as
// rebuildable and says so; the default stays conservative and names the way out.
func TestPCBRouteIgnorePouredAndSearchHints(t *testing.T) {
	poly := []any{140.0, 70.0, "L", 160.0, 70.0, 160.0, 90.0, 140.0, 90.0, 140.0, 70.0}
	pour := []any{map[string]any{"primitiveId": "gnd", "net": "GND", "layer": 1.0, "fills": []any{map[string]any{"id": "f1", "source": poly, "fill": true, "lineWidth": 0.0}}}}
	in, s := routeSolverFixture()
	s.Copper.Poured = pour
	in.IgnorePoured = true
	rep := newPCBRouteReport(nil, nil)
	if err := solvePCBRoute(context.Background(), in, s, &rep); err != nil || rep.Status != "pass" || math.Abs(rep.LengthMil-200) > 1e-6 {
		t.Fatalf("ignorePoured still detoured: %+v %v", rep, err)
	}
	if !strings.Contains(strings.Join(rep.Limitations, "\n"), "rebuild every pour") {
		t.Fatalf("limitation missing: %v", rep.Limitations)
	}
	check := newPCBRouteReport(nil, nil)
	if err := checkPCBRoute(context.Background(), in, s, rep, &check); err != nil || check.Status != "pass" {
		t.Fatalf("independent check: %s %v", check.Status, err)
	}

	// A pour that walls off the route names ignorePoured.
	in, s = routeSolverFixture()
	in.MaxDetourMil = 5
	s.Copper.Poured = []any{map[string]any{"primitiveId": "gnd", "net": "GND", "layer": 1.0, "fills": []any{map[string]any{"id": "f1",
		"source": []any{145.0, 0.0, "L", 155.0, 0.0, 155.0, 200.0, 145.0, 200.0, 145.0, 0.0}, "fill": true, "lineWidth": 0.0}}}}
	rep = newPCBRouteReport(nil, nil)
	if err := solvePCBRoute(context.Background(), in, s, &rep); err == nil || len(rep.Reasons) != 1 || !strings.Contains(rep.Reasons[0], "ignorePoured") {
		t.Fatalf("walled-off pour: %+v %v", rep.Reasons, err)
	}

	// An oversized grid is coarsened automatically and the report says so.
	in, s = routeSolverFixture()
	in.StepMil, in.MaxDetourMil = 1, 2000
	s.Copper.Lines = []any{map[string]any{"primitiveId": "wall", "net": "OTHER", "layer": 1.0, "startX": 150.0, "startY": 65.0, "endX": 150.0, "endY": 95.0, "lineWidth": 4.0}}
	rep = newPCBRouteReport(nil, nil)
	if err := solvePCBRoute(context.Background(), in, s, &rep); err != nil || rep.Status != "pass" || !strings.Contains(strings.Join(rep.Limitations, "\n"), "searched at stepMil") {
		t.Fatalf("grid auto-coarsen: %+v %v", rep, err)
	}
	check = newPCBRouteReport(nil, nil)
	if err := checkPCBRoute(context.Background(), in, s, rep, &check); err != nil || check.Status != "pass" {
		t.Fatalf("check after coarsening: %+v %v", check, err)
	}
	if hint := pcbRouteSearchHint("grid-limit", in, s); !strings.Contains(hint, "lower maxDetourMil or raise stepMil") {
		t.Fatalf("grid-limit hint: %s", hint)
	}
}

// Agents write layer as "TOP"/"BOTTOM"; unknown fields are still refused.
func TestPCBRouteRequestLayerNames(t *testing.T) {
	for raw, want := range map[string]int{`"TOP"`: 1, `"bottom"`: 2, `2`: 2, `"1"`: 1} {
		var in pcbRouteRequest
		if err := decodePCBRouteJSON([]byte(`{"schemaVersion":1,"units":"mil","net":"A","layer":`+raw+`,"widthMil":4,"from":"U1.1","to":"J1.1","stepMil":5,"maxDetourMil":50,"maxStates":1000,"maxVias":2}`), &in, true); err != nil || in.Layer != want || in.MaxVias != 2 || in.Net != "A" {
			t.Fatalf("layer %s: %+v %v", raw, in, err)
		}
	}
	var in pcbRouteRequest
	if err := decodePCBRouteJSON([]byte(`{"schemaVersion":1,"layer":"INNER3"}`), &in, true); err == nil {
		t.Fatal("unknown layer name accepted")
	}
	if err := decodePCBRouteJSON([]byte(`{"schemaVersion":1,"layer":1,"bogus":true}`), &in, true); err == nil {
		t.Fatal("unknown field accepted")
	}
}

// #404 ①: thermal spokes (unfilled 2-point stroked paths) no longer make
// route solve incomplete. Spokes on other layers are ignored; an other-net
// spoke on the route layer is a stroked obstacle; curved spokes on the route
// layer are flattened and widened to cover the true arc (#473).
func TestPCBRouteThermalSpokes(t *testing.T) {
	spoke := func(net string, layer float64, source []any) []any {
		return []any{map[string]any{"primitiveId": "pour-" + net, "net": net, "layer": layer, "fills": []any{
			map[string]any{"id": "spoke", "fill": false, "lineWidth": 4.0, "geometryKind": "stroked-thermal-spoke-path", "source": source},
		}}}
	}
	across := []any{[]any{150.0, 60.0, "L", 150.0, 100.0}} // crosses the straight U1.1→J1.1 path at y=80
	curved := []any{[]any{150.0, 60.0, "ARC", 90.0, 150.0, 100.0}}
	for _, tc := range []struct {
		name    string
		poured  []any
		status  string
		detours bool
	}{
		{"inner-layer spoke", spoke("GND", 15, across), "pass", false},
		{"inner-layer curved spoke is not read", spoke("GND", 15, curved), "pass", false},
		{"same-net spoke on route layer", spoke("A", 1, across), "pass", false},
		{"other-net spoke on route layer", spoke("GND", 1, across), "pass", true},
		{"curved spoke on route layer", spoke("GND", 1, curved), "pass", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in, s := routeSolverFixture()
			s.Copper.Poured = tc.poured
			rep := newPCBRouteReport(nil, nil)
			err := solvePCBRoute(context.Background(), in, s, &rep)
			if rep.Status != tc.status {
				t.Fatalf("status %s, want %s: %v", rep.Status, tc.status, err)
			}
			if tc.status != "pass" {
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if detoured := rep.LengthMil > 200+1e-6; detoured != tc.detours {
				t.Fatalf("length %.2f: detoured=%t, want %t", rep.LengthMil, detoured, tc.detours)
			}
			check := newPCBRouteReport(nil, nil)
			if err := checkPCBRoute(context.Background(), in, s, rep, &check); err != nil || check.Status != "pass" {
				t.Fatalf("independent check: %s %v", check.Status, err)
			}
		})
	}
}

// A TOP-only wall between the pads: single-layer search names maxVias, and
// maxVias 2 crosses on BOTTOM through two vias of the measured via rule.
func TestPCBRouteLayersCrossWallThroughVias(t *testing.T) {
	wall := func(layer float64) map[string]any {
		return map[string]any{"primitiveId": fmt.Sprintf("wall%v", layer), "net": "OTHER", "layer": layer, "startX": 150.0, "startY": 20.0, "endX": 150.0, "endY": 180.0, "lineWidth": 4.0}
	}
	in, s := routeSolverFixture()
	s.Copper.Lines = []any{wall(1)}
	rep := newPCBRouteReport(nil, nil)
	if err := solvePCBRoute(context.Background(), in, s, &rep); err == nil || len(rep.Reasons) != 1 || !strings.Contains(rep.Reasons[0], `"maxVias": 2`) {
		t.Fatalf("single-layer hint: %+v %v", rep.Reasons, err)
	}

	in.MaxVias = 2
	rep = newPCBRouteReport(nil, nil)
	if err := solvePCBRoute(context.Background(), in, s, &rep); err != nil || rep.Status != "pass" {
		t.Fatalf("layered solve: %+v %v", rep, err)
	}
	c := rep.Candidate
	if rep.NewVias != 2 || len(c.Legs) != 3 || c.Legs[1].Layer != 2 || len(c.Points) != 0 || c.Vias[0].DiameterMil != 16 || c.Vias[0].DrillMil != 8 {
		t.Fatalf("want TOP→BOTTOM→TOP with two 16/8 vias: %+v", c)
	}
	for _, v := range c.Vias {
		if math.Abs(v.X-150) < 8+5+2 {
			t.Fatalf("via %v sits on the TOP wall", v)
		}
	}
	if !strings.Contains(strings.Join(rep.Limitations, "\n"), "drill-to-drill") {
		t.Fatalf("layered limitation missing: %v", rep.Limitations)
	}
	check := newPCBRouteReport(nil, nil)
	if err := checkPCBRoute(context.Background(), in, s, rep, &check); err != nil || check.Status != "pass" || check.NewVias != 2 {
		t.Fatalf("independent check: %+v %v", check, err)
	}

	// The check re-derives the via rule and the leg layers.
	tampered := rep
	cc := *c
	cc.Vias = append([]pcbRouteVia(nil), c.Vias...)
	cc.Vias[0].DiameterMil = 12
	tampered.Candidate = &cc
	if err := checkPCBRoute(context.Background(), in, s, tampered, &check); err == nil {
		t.Fatal("check accepted a via smaller than the measured rule")
	}
	cc = *c
	cc.Legs = append([]pcbrouting.LayerLeg(nil), c.Legs...)
	cc.Legs[1].Layer = 1
	tampered.Candidate = &cc
	if err := checkPCBRoute(context.Background(), in, s, tampered, &check); err == nil {
		t.Fatal("check accepted a middle leg moved onto the walled TOP layer")
	}

	// Walls on both layers leave no route; a missing via rule is incomplete.
	s.Copper.Lines = []any{wall(1), wall(2)}
	rep = newPCBRouteReport(nil, nil)
	if err := solvePCBRoute(context.Background(), in, s, &rep); err == nil || rep.Status != "incomplete" {
		t.Fatalf("both layers walled: %+v %v", rep, err)
	}
	s.Copper.Lines = []any{wall(1)}
	s.Rules.ViaDiameterMil = 0
	rep = newPCBRouteReport(nil, nil)
	if err := solvePCBRoute(context.Background(), in, s, &rep); err == nil || rep.Status != "incomplete" || !strings.Contains(strings.Join(rep.Reasons, ";"), "via drill/diameter") {
		t.Fatalf("missing via rule: %+v %v", rep, err)
	}
}

func TestPCBRouteLayersCLIRoundTripAndPreview(t *testing.T) {
	in, s := routeSolverFixture()
	in.MaxVias = 2
	s.Copper.Lines = []any{map[string]any{"primitiveId": "wall", "net": "OTHER", "layer": 1.0, "startX": 150.0, "startY": 20.0, "endX": 150.0, "endY": 180.0, "lineWidth": 4.0}}
	dir := t.TempDir()
	board, request := filepath.Join(dir, "board.json"), filepath.Join(dir, "request.json")
	plan, check := filepath.Join(dir, "plan.json"), filepath.Join(dir, "check.json")
	writeRouteJSON(t, board, s)
	writeRouteJSON(t, request, in)
	var stdout, stderr bytes.Buffer
	for _, args := range [][]string{
		{"--host", "127.0.0.1", "--ports", "1", "pcb", "route", "solve", "--board", board, "--from", request, "--out", plan},
		{"--host", "127.0.0.1", "--ports", "1", "pcb", "route", "check", "--board", board, "--from", request, "--plan", plan, "--out", check},
	} {
		if code := Run(args, &stdout, &stderr); code != 0 {
			t.Fatalf("code %d: %s", code, stderr.String())
		}
	}
	requireRouteSVG(t, filepath.Join(dir, "plan.svg"), "PASS", "leg 1 route (layer 2)", "new via 0", "vias 2")
}

func TestPCBRouteDefaultOut(t *testing.T) {
	in, s := routeSolverFixture()
	dir := t.TempDir()
	board, request := filepath.Join(dir, "board.json"), filepath.Join(dir, "req.json")
	writeRouteJSON(t, board, s)
	writeRouteJSON(t, request, in)
	var stdout, stderr bytes.Buffer
	if code := Run([]string{"--host", "127.0.0.1", "--ports", "1", "pcb", "route", "solve", "--board", board, "--from", request}, &stdout, &stderr); code != 0 {
		t.Fatalf("solve without --out: %d %s", code, stderr.String())
	}
	plan := filepath.Join(dir, "req.solve.json")
	if code := Run([]string{"--host", "127.0.0.1", "--ports", "1", "pcb", "route", "check", "--board", board, "--from", request, "--plan", plan}, &stdout, &stderr); code != 0 {
		t.Fatalf("check without --out: %d %s", code, stderr.String())
	}
	for _, name := range []string{"req.solve.json", "req.solve.svg", "req.check.json", "req.check.svg"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("default output %s missing: %v", name, err)
		}
	}
}
