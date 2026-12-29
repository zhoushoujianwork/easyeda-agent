package app

import (
	"bytes"
	"encoding/json"
	"math"
	"math/rand"
	"strings"
	"testing"

	"github.com/zhoushoujianwork/easyeda-agent/internal/spec"
)

func presimTestInput() pcbPreSimInput {
	return pcbPreSimInput{
		Rules:                    defaultPcbRules(),
		Config:                   defaultPcbPreSimConfig(),
		PoursKnown:               true,
		DeclaredConstraintsKnown: true,
		Report:                   pcbBoardReport{Available: true, NetLengths: map[string]float64{}},
	}
}

func presimFindingsByType(fs []pcbCheckFinding, typ string) []pcbCheckFinding {
	var out []pcbCheckFinding
	for _, f := range fs {
		if f.Type == typ {
			out = append(out, f)
		}
	}
	return out
}

func TestPresimDeclaredDiffPairSkewAndEqualLength(t *testing.T) {
	skew := 80.0
	lp, ln := 1000.0, 920.0
	spread := 120.0
	in := presimTestInput()
	in.DeclaredPairs = []pcbDiffPair{{Positive: "USB_DP", Negative: "USB_DM"}}
	in.Tracks = []pcbTrack{
		trk("p", "USB_DP", 1, 0, 0, 1000, 0),
		trk("n", "USB_DM", 1, 0, 100, 920, 100),
	}
	in.Report.DiffPairs = []pcbReportDiffPair{{
		Name: "usb", PositiveNet: "USB_DP", NegativeNet: "USB_DM",
		PositiveLength: &lp, NegativeLength: &ln, Skew: &skew,
	}}
	in.Report.EqualGroups = []pcbReportEqualGroup{{
		Name: "bus", Members: []string{"D0", "D1"}, Spread: &spread,
	}}

	rep := buildPcbPreSimReport(in)
	fs := presimFindingsByType(rep.Findings, "critical-net-length")
	if len(fs) != 2 {
		t.Fatalf("want diff skew + equal-length findings, got %d: %+v", len(fs), fs)
	}
	seenSkew, seenGroup := false, false
	for _, f := range fs {
		if f.Level != "INFO" || f.Category != "si" || f.Suggestion == "" || f.Evidence == nil {
			t.Errorf("bad finding shape: %+v", f)
		}
		if f.Source != "declared" || f.Confidence != "high" {
			t.Errorf("declared checks must be declared/high: %+v", f)
		}
		if len(f.Nets) == 2 && f.Nets[0] == "USB_DP" && strings.Contains(f.Message, "80.0mil") {
			seenSkew = true
			if f.Evidence["skewSource"] != "pcb.report" {
				t.Errorf("skew source evidence = %v", f.Evidence["skewSource"])
			}
		}
		if strings.Contains(f.Message, "equal-length group bus") && strings.Contains(f.Message, "120.0mil") {
			seenGroup = true
		}
	}
	if !seenSkew || !seenGroup {
		t.Fatalf("missing expected declared findings: %+v", fs)
	}
	if rep.Summary.CriticalNetLength != 2 || rep.Summary.HighConfidence != 2 || rep.Summary.Total != 2 {
		t.Fatalf("summary = %+v", rep.Summary)
	}
}

func TestPresimDeclaredPairLengthAndNameHeuristicGate(t *testing.T) {
	in := presimTestInput()
	in.DeclaredPairs = []pcbDiffPair{{Positive: "USB_DP", Negative: "USB_DM"}}
	in.Report.NetLengths = map[string]float64{
		"USB_DP": 2200, "USB_DM": 2200, // > 2000 length budget
		"XTAL_CLK": 900, // name heuristic; > 800 budget
	}
	in.Tracks = []pcbTrack{
		trk("p", "USB_DP", 1, 0, 0, 2200, 0),
		trk("n", "USB_DM", 1, 0, 100, 2200, 100),
		trk("c", "XTAL_CLK", 1, 0, 200, 900, 200),
	}
	in.Vias = []pcbViaP{
		{ID: "v1", Net: "XTAL_CLK", X: 100, Y: 200},
		{ID: "v2", Net: "XTAL_CLK", X: 200, Y: 200},
		{ID: "v3", Net: "XTAL_CLK", X: 300, Y: 200},
	}
	rep := buildPcbPreSimReport(in)
	if len(rep.Findings) != 2 {
		t.Fatalf("default (high/medium only) want 2 declared-pair net findings, got %d: %+v", len(rep.Findings), rep.Findings)
	}
	for _, f := range rep.Findings {
		if f.Source != "declared" || f.Confidence != "medium" {
			t.Fatalf("default findings must be declared/medium: %+v", f)
		}
	}
	if rep.IncludeNameHeuristics {
		t.Fatal("default report must not include name heuristics")
	}
	if strings.Contains(strings.Join(rep.Limitations, " "), "declared constraint inventory unavailable") {
		t.Fatalf("complete constraint inputs must not claim unavailable constraints: %v", rep.Limitations)
	}

	// includeNameHeuristics enables the low-confidence clock name heuristic.
	cfg := defaultPcbPreSimConfig()
	cfg.IncludeNameHeuristics = true
	in.Config = cfg
	rep = buildPcbPreSimReport(in)
	if len(rep.Findings) != 3 {
		t.Fatalf("includeNameHeuristics want 3 findings, got %d: %+v", len(rep.Findings), rep.Findings)
	}
	var clock *pcbCheckFinding
	for i := range rep.Findings {
		if rep.Findings[i].Net == "XTAL_CLK" {
			clock = &rep.Findings[i]
		}
	}
	if clock == nil || clock.Source != "name-heuristic" || clock.Confidence != "low" {
		t.Fatalf("clock heuristic must be marked name-heuristic/low: %+v", clock)
	}
	if !strings.Contains(clock.Message, "classified by net name only") {
		t.Errorf("name heuristic message must disclose classification: %s", clock.Message)
	}
	if !rep.IncludeNameHeuristics || rep.Summary.LowConfidence != 1 {
		t.Fatalf("report flags/counts wrong: %+v summary=%+v", rep, rep.Summary)
	}
}

func TestPresimReturnPathReferenceLayer(t *testing.T) {
	in := presimTestInput()
	in.Stackup = pcbStackupInfo{Order: []int{1, 15, 16, 2}, OrderKnown: true}
	in.Pours = []pcbPourP{{ID: "pg", Net: "GND", Layer: 15}}
	in.Tracks = []pcbTrack{
		trk("top", "SIG_TOP", 1, 0, 0, 100, 0),        // adjacent to layer 15 reference
		trk("bot", "SIG_BOTTOM", 2, 0, 200, 100, 200), // 2 layers from layer 15
	}
	in.Vias = []pcbViaP{{ID: "vb", Net: "SIG_BOTTOM", X: 0, Y: 200}}
	rep := buildPcbPreSimReport(in)
	fs := presimFindingsByType(rep.Findings, "return-path-risk")
	if len(fs) != 1 || fs[0].Net != "SIG_BOTTOM" || fs[0].Source != "geometry" || fs[0].Confidence != "medium" {
		t.Fatalf("want only bottom-layer reference risk, got %+v", fs)
	}
	if !strings.Contains(fs[0].Message, "layer 2 is 2 layer(s) from nearest GND reference layer 15") {
		t.Errorf("reference distance message wrong: %s", fs[0].Message)
	}
	if fs[0].Evidence["maxReferenceDistanceLayers"] != 2 {
		t.Errorf("maxReferenceDistanceLayers evidence = %v", fs[0].Evidence["maxReferenceDistanceLayers"])
	}

	// Blind PLANE (unknown net binding) must suppress reference judgement.
	in.Planes = []pcbPlaneLayer{{Layer: 16, Nets: nil}}
	rep = buildPcbPreSimReport(in)
	if got := len(presimFindingsByType(rep.Findings, "return-path-risk")); got != 0 {
		t.Fatalf("blind plane must suppress reference check, got %d", got)
	}
	if !strings.Contains(strings.Join(rep.Limitations, " "), "not judged") {
		t.Fatalf("blind-plane limitation missing: %v", rep.Limitations)
	}

	// Unknown stackup order: no reference finding, limitation recorded.
	in = presimTestInput()
	in.Tracks = []pcbTrack{trk("bot", "SIG_BOTTOM", 2, 0, 0, 100, 0)}
	rep = buildPcbPreSimReport(in)
	if got := len(presimFindingsByType(rep.Findings, "return-path-risk")); got != 0 {
		t.Fatalf("unknown stackup must skip reference check: %+v", rep.Findings)
	}
	if !strings.Contains(strings.Join(rep.Limitations, " "), "copper stackup order unavailable") {
		t.Fatalf("stackup limitation missing: %v", rep.Limitations)
	}
}

func TestPresimReturnPathBlindPlanePerLayer(t *testing.T) {
	in := presimTestInput()
	in.Stackup = pcbStackupInfo{Order: []int{1, 15, 16, 2}, OrderKnown: true}
	in.PouredFillsKnown = true
	in.Planes = []pcbPlaneLayer{{Layer: 16, Nets: nil}} // blind inner plane adjacent to bottom layer
	// Known GND fill on layer 15 (adjacent to top layer) with a 200mil gap.
	in.GNDFills = []pcbCopperArea{
		presimRectArea("g1", "GND", 15, 0, -50, 100, 50),
		presimRectArea("g2", "GND", 15, 300, -50, 400, 50),
	}
	in.Tracks = []pcbTrack{
		trk("top", "SIG_TOP", 1, 0, 0, 400, 0),
		trk("bot", "SIG_BOTTOM", 2, 0, 100, 400, 100), // adjacent layer 16 is blind -> skipped
	}
	rep := buildPcbPreSimReport(in)
	fs := presimFindingsByType(rep.Findings, "return-path-risk")
	if len(fs) != 1 || fs[0].Net != "SIG_TOP" || fs[0].Confidence != "high" {
		t.Fatalf("blind plane must only skip adjacent layers; want top-layer high finding, got %+v", fs)
	}
	if run, _ := fs[0].Evidence["maxUncoveredRunMil"].(float64); run < 199.9 || run > 200.1 {
		t.Fatalf("top-layer exact gap changed: %+v", fs[0].Evidence)
	}
	if fs[0].Evidence["gndFillLayers"] != nil {
		// []int is not directly comparable; assert through normalized slice
		if layers, ok := fs[0].Evidence["gndFillLayers"].([]int); !ok || len(layers) != 1 || layers[0] != 15 {
			t.Fatalf("blind-layer fills must not count as reference: %+v", fs[0].Evidence)
		}
	}
	lims := strings.Join(rep.Limitations, " ")
	if !strings.Contains(lims, "inner PLANE layer(s) [16]") || !strings.Contains(lims, "not judged") {
		t.Fatalf("partial blind-plane limitation missing: %v", rep.Limitations)
	}
	if rep.Summary.ReturnPathRisk != 1 {
		t.Fatalf("summary return path count = %d, want 1", rep.Summary.ReturnPathRisk)
	}
}

func TestPresimReturnPathNoGndReference(t *testing.T) {
	in := presimTestInput()
	in.Stackup = pcbStackupInfo{Order: []int{1, 2}, OrderKnown: true}
	in.Tracks = []pcbTrack{
		trk("t1", "SIG", 1, 0, 0, 100, 0),
		trk("t2", "SIG", 2, 100, 0, 200, 0),
	}
	rep := buildPcbPreSimReport(in)
	fs := presimFindingsByType(rep.Findings, "return-path-risk")
	if len(fs) != 1 || !strings.Contains(fs[0].Message, "no GND pour or GND-bound PLANE") {
		t.Fatalf("want no-reference finding, got %+v", rep.Findings)
	}
}

func TestPresimAnalogPowerNoise(t *testing.T) {
	in := presimTestInput()
	// Analog rail rules are low-confidence name heuristics: default excludes them.
	in.Pads = []pcbPadP{{Designator: "U1", Number: "1", Net: "AVREF", X: 0, Y: 0}}
	if fs := presimFindingsByType(buildPcbPreSimReport(in).Findings, "power-noise-risk"); len(fs) != 0 {
		t.Fatalf("default must exclude low-confidence analog findings: %+v", fs)
	}

	cfg := defaultPcbPreSimConfig()
	cfg.IncludeNameHeuristics = true
	in.Config = cfg
	in.Stackup = pcbStackupInfo{Order: []int{1, 2}, OrderKnown: true}
	in.Pours = []pcbPourP{{ID: "pg", Net: "GND", Layer: 2}}
	in.Pads = []pcbPadP{
		{Designator: "U1", Number: "1", Net: "AVREF", X: 0, Y: 0},
		{Designator: "C1", Number: "1", Net: "AVREF", X: 300, Y: 0},
		{Designator: "C1", Number: "2", Net: "GND", X: 300, Y: 20},
		{Designator: "U2", Number: "1", Net: "AVREF2", X: 0, Y: 1000},
	}
	in.Tracks = []pcbTrack{
		trk("a1", "AVREF", 1, 0, 0, 600, 0),
		trk("a2", "AVREF", 1, 600, 0, 1200, 0),
	}
	in.Tracks[0].Width, in.Tracks[1].Width = 8, 8
	in.Report.NetLengths["AVREF"] = 1200
	rep := buildPcbPreSimReport(in)
	fs := presimFindingsByType(rep.Findings, "power-noise-risk")
	if len(fs) != 2 {
		t.Fatalf("want AVREF + AVREF2 findings, got %d: %+v", len(fs), fs)
	}
	byNet := map[string]pcbCheckFinding{}
	for _, f := range fs {
		if f.Source != "name-heuristic" || f.Confidence != "low" || f.Suggestion == "" {
			t.Errorf("analog findings must disclose name-heuristic/low: %+v", f)
		}
		byNet[f.Net] = f
	}
	avdd := byNet["AVREF"]
	for _, want := range []string{"1200.0mil", "narrowest track 8.0mil", "no same-net pour/plane", "cap C1 is 300mil"} {
		if !strings.Contains(avdd.Message, want) {
			t.Errorf("AVREF message missing %q: %s", want, avdd.Message)
		}
	}
	if avdd.Evidence["nearestDecapMil"] != 300.0 || avdd.Evidence["decapBudgetMil"] != pcbDecapMaxMil {
		t.Errorf("AVREF evidence = %+v", avdd.Evidence)
	}
	if !strings.Contains(byNet["AVREF2"].Message, "no C*/GND decoupling capacitor") {
		t.Errorf("AVREF2 missing-cap finding wrong: %+v", byNet["AVREF2"])
	}

	// Global analog rail with a U* pin + cap is owned by existing decap-too-far:
	// pre-sim must not duplicate the same decap distance warning.
	dup := presimTestInput()
	dup.Pads = []pcbPadP{
		{Designator: "U1", Number: "1", Net: "+3V3A", X: 0, Y: 0},
		{Designator: "C1", Number: "1", Net: "+3V3A", X: 300, Y: 0},
		{Designator: "C1", Number: "2", Net: "GND", X: 300, Y: 20},
	}
	if fs := presimFindingsByType(buildPcbPreSimReport(dup).Findings, "power-noise-risk"); len(fs) != 0 {
		t.Fatalf("global analog decap should defer to existing decap-too-far, got %+v", fs)
	}

	// Name heuristics excluded (default): no analog findings.
	cfg2 := defaultPcbPreSimConfig()
	in.Config = cfg2
	if fs := presimFindingsByType(buildPcbPreSimReport(in).Findings, "power-noise-risk"); len(fs) != 0 {
		t.Fatalf("default config produced low-confidence analog findings: %+v", fs)
	}
}

func TestPresimThermalRequiresKnownNoPour(t *testing.T) {
	in := presimTestInput()
	in.Config.IncludeNameHeuristics = true
	in.Tracks = []pcbTrack{trk("vb", "VBUS", 1, 0, 0, 600, 0)}
	in.Tracks[0].Width = 12
	rep := buildPcbPreSimReport(in)
	fs := presimFindingsByType(rep.Findings, "thermal-risk")
	if len(fs) != 1 || fs[0].Source != "name-heuristic" || fs[0].Confidence != "low" {
		t.Fatalf("want low-confidence VBUS thermal hint, got %+v", fs)
	}
	if fs[0].Evidence["assumedCurrentDeclared"] != false || fs[0].Evidence["pourOrPlaneVisible"] != false {
		t.Errorf("thermal evidence must expose assumption: %+v", fs[0].Evidence)
	}
	if !strings.Contains(fs[0].Message, "thinnest 12.0mil") || !strings.Contains(fs[0].Message, "no declared current data") {
		t.Errorf("thermal message missing metrics/assumption: %s", fs[0].Message)
	}

	// A same-net pour carries current: no thermal width hint.
	in.Pours = []pcbPourP{{ID: "pv", Net: "VBUS", Layer: 1}}
	if fs := presimFindingsByType(buildPcbPreSimReport(in).Findings, "thermal-risk"); len(fs) != 0 {
		t.Fatalf("poured high-current rail must not get width hint: %+v", fs)
	}

	// Unknown pour inventory: skip (no guessing "no pour").
	in.Pours = nil
	in.PoursKnown = false
	if fs := presimFindingsByType(buildPcbPreSimReport(in).Findings, "thermal-risk"); len(fs) != 0 {
		t.Fatalf("unknown pour inventory must skip thermal hint: %+v", fs)
	}
	if !strings.Contains(strings.Join(buildPcbPreSimReport(in).Limitations, " "), "pour/plane inventory unavailable") {
		t.Errorf("missing-pour limitation not recorded: %v", buildPcbPreSimReport(in).Limitations)
	}
}

func presimRectArea(id, net string, layer int, minX, minY, maxX, maxY float64) pcbCopperArea {
	return pcbCopperArea{ID: id, Kind: "materialized poured copper", Net: net, Layer: layer,
		Contours: [][][2]float64{{{minX, minY}, {maxX, minY}, {maxX, maxY}, {minX, maxY}}}}
}

func TestPresimReturnPathMaterializedCoverage(t *testing.T) {
	base := func() pcbPreSimInput {
		in := presimTestInput()
		in.Stackup = pcbStackupInfo{Order: []int{1, 2}, OrderKnown: true}
		in.PouredFillsKnown = true
		in.GNDFills = []pcbCopperArea{presimRectArea("gnd-bottom", "GND", 2, -200, -200, 500, 200)}
		return in
	}

	// Track fully over the bottom GND fill: clean.
	in := base()
	in.Tracks = []pcbTrack{trk("ok", "SIG_OK", 1, 0, 0, 480, 0)}
	if rep := buildPcbPreSimReport(in); rep.Summary.ReturnPathRisk != 0 {
		t.Fatalf("covered track must not flag: %+v", rep.Findings)
	}

	// Short uncovered anti-pad-like gap < minReferenceGapMil (100) ignored.
	in = base()
	in.GNDFills = []pcbCopperArea{
		presimRectArea("g1", "GND", 2, -200, -200, 200, 200),
		presimRectArea("g2", "GND", 2, 240, -200, 700, 200),
	}
	in.Tracks = []pcbTrack{trk("short-gap", "SIG_SHORT", 1, 0, 0, 400, 0)} // 40mil gap between 200..240
	if rep := buildPcbPreSimReport(in); rep.Summary.ReturnPathRisk != 0 {
		t.Fatalf("short anti-pad gap must be ignored: %+v", rep.Findings)
	}

	// Long uncovered run over a real pour gap flags high-confidence geometry.
	in = base()
	in.Tracks = []pcbTrack{trk("gap-track", "SIG_GAP", 1, 0, 0, 700, 0)}
	rep := buildPcbPreSimReport(in)
	fs := presimFindingsByType(rep.Findings, "return-path-risk")
	if len(fs) != 1 || fs[0].Net != "SIG_GAP" || fs[0].Confidence != "high" || fs[0].Source != "geometry" {
		t.Fatalf("want one high-confidence geometry gap finding, got %+v", fs)
	}
	if fs[0].Evidence["coverageSource"] != "materialized-fill-polygons+plane-layers" ||
		fs[0].Evidence["gapLayer"] != 1 || fs[0].Evidence["gapPrimitive"] != "gap-track" ||
		fs[0].Evidence["maxUncoveredRunMil"].(float64) < 180 {
		t.Fatalf("coverage evidence wrong: %+v", fs[0].Evidence)
	}
	if fs[0].At == nil {
		t.Fatal("gap finding must carry coordinates")
	}

	// Configurable min gap raises the bar: same board is clean at 400mil.
	cfg := defaultPcbPreSimConfig()
	cfg.MinReferenceGapMil = 400
	in.Config = cfg
	if rep := buildPcbPreSimReport(in); rep.Summary.ReturnPathRisk != 0 {
		t.Fatalf("raised minReferenceGapMil must clear the 200mil-tail gap: %+v", rep.Findings)
	}

	// Known GND PLANE adjacent layer counts as continuous reference without fills.
	planeIn := base()
	planeIn.GNDFills = nil
	// 4-layer stackup: top(1) references inner1(15); use inner1 plane.
	planeIn.Stackup = pcbStackupInfo{Order: []int{1, 15, 16, 2}, OrderKnown: true}
	planeIn.Planes = []pcbPlaneLayer{{Layer: 15, Name: "Inner1", Nets: []string{"GND"}}}
	planeIn.Tracks = []pcbTrack{trk("plane-track", "SIG_PLANE", 1, 0, 0, 900, 0)}
	if rep := buildPcbPreSimReport(planeIn); rep.Summary.ReturnPathRisk != 0 {
		t.Fatalf("known adjacent GND plane must cover the track: %+v", rep.Findings)
	}
}

func TestPresimReturnPathExactGeometryAndArcs(t *testing.T) {
	base := func() pcbPreSimInput {
		in := presimTestInput()
		in.Stackup = pcbStackupInfo{Order: []int{1, 2}, OrderKnown: true}
		in.PouredFillsKnown = true
		return in
	}

	// Exact gap is 150mil (100..250) rather than a multiple of the legacy 20mil
	// sampling step; exact interval intersection reports the true boundaries.
	in := base()
	in.GNDFills = []pcbCopperArea{
		presimRectArea("g1", "GND", 2, 0, -50, 100, 50),
		presimRectArea("g2", "GND", 2, 250, -50, 400, 50),
	}
	in.Tracks = []pcbTrack{trk("exact", "SIG_EXACT", 1, 0, 0, 400, 0)}
	rep := buildPcbPreSimReport(in)
	fs := presimFindingsByType(rep.Findings, "return-path-risk")
	if len(fs) != 1 || fs[0].Net != "SIG_EXACT" || fs[0].Confidence != "high" {
		t.Fatalf("exact gap finding wrong: %+v", fs)
	}
	if fs[0].Evidence["coverageModel"] != "exact-interval-intersection" {
		t.Fatalf("coverage model provenance missing: %+v", fs[0].Evidence)
	}
	if run, _ := fs[0].Evidence["maxUncoveredRunMil"].(float64); run < 149.9 || run > 150.1 {
		t.Fatalf("exact uncovered run must be 150mil, got %.3f", run)
	}
	if fs[0].Evidence["gapStart"] != "100.0,0.0" {
		t.Fatalf("exact gap start wrong: %v", fs[0].Evidence["gapStart"])
	}

	// Width-aware edges: centerline is covered by the narrow strip, both copper
	// edges are outside it, so the whole track is uncovered.
	wide := base()
	wide.GNDFills = []pcbCopperArea{presimRectArea("strip", "GND", 2, 0, -3, 400, 3)}
	wide.Tracks = []pcbTrack{trk("wide", "SIG_WIDE", 1, 0, 0, 400, 0)}
	wide.Tracks[0].Width = 20
	rep = buildPcbPreSimReport(wide)
	fs = presimFindingsByType(rep.Findings, "return-path-risk")
	if len(fs) != 1 {
		t.Fatalf("wide track over narrow strip must flag: %+v", fs)
	}
	if run, _ := fs[0].Evidence["maxUncoveredRunMil"].(float64); run < 399.9 || run > 400.1 {
		t.Fatalf("wide track exact uncovered run must be 400mil, got %.3f", run)
	}

	// Arc-only net: the upper/right half of a 180° arc is outside the bottom GND
	// fill; arc length 2π*100/2 ≈ 314.16, uncovered half ≈ 157.08mil.
	arcIn := base()
	arcIn.GNDFills = []pcbCopperArea{presimRectArea("arc-fill", "GND", 2, -300, -300, 100, 300)}
	arcIn.Arcs = []pcbArc{{ID: "a1", Net: "SIG_ARC", Layer: 1, X1: 0, Y1: 0, X2: 200, Y2: 0, Width: 5, ArcAngle: 180}}
	rep = buildPcbPreSimReport(arcIn)
	fs = presimFindingsByType(rep.Findings, "return-path-risk")
	if len(fs) != 1 || fs[0].Net != "SIG_ARC" || fs[0].Evidence["gapPrimitive"] != "a1" {
		t.Fatalf("arc-only net coverage finding wrong: %+v", fs)
	}
	if run, _ := fs[0].Evidence["maxUncoveredRunMil"].(float64); run < 154 || run > 160 {
		t.Fatalf("arc uncovered half-length should be ~157.08mil, got %.2f", run)
	}
	if arcIn.Tracks != nil && len(arcIn.Tracks) != 0 {
		t.Fatal("test setup error: arc case must not have straight tracks")
	}

	// A fully covered arc is clean (arcs are included, not silently skipped).
	cleanArc := base()
	cleanArc.GNDFills = []pcbCopperArea{presimRectArea("arc-fill-all", "GND", 2, -300, -300, 500, 300)}
	cleanArc.Arcs = arcIn.Arcs
	if rep := buildPcbPreSimReport(cleanArc); rep.Summary.ReturnPathRisk != 0 {
		t.Fatalf("fully covered arc must be clean: %+v", rep.Findings)
	}
}

func TestPresimReferenceModelsCoplanarAndThroughVoid(t *testing.T) {
	// Adjacent mode: layer1 track with only a distant layer2 GND fill is uncovered.
	base := presimTestInput()
	base.Stackup = pcbStackupInfo{Order: []int{1, 2}, OrderKnown: true}
	base.PouredFillsKnown = true
	base.GNDFills = []pcbCopperArea{
		presimRectArea("far-l2", "GND", 2, -100, 100, 500, 150),
		presimRectArea("l1-top", "AGND", 1, -50, 10, 250, 80),
		presimRectArea("l1-bottom", "AGND", 1, -50, -80, 250, -10),
	}
	base.Tracks = []pcbTrack{trk("sig", "COPLANAR_SIG", 1, 0, 0, 200, 0)}
	base.Tracks[0].Width = 4
	rep := buildPcbPreSimReport(base)
	if fs := presimFindingsByType(rep.Findings, "return-path-risk"); len(fs) != 1 || fs[0].Evidence["maxUncoveredRunMil"].(float64) < 199.9 || fs[0].Evidence["referenceModel"] != "adjacent" {
		t.Fatalf("adjacent model should flag 200mil gap: %+v", fs)
	}
	// adjacent-coplanar credits same-layer GND fill within 20mil (edge at 2, fill at 10 -> 8mil).
	cop := base
	cop.Config = defaultPcbPreSimConfig()
	cop.Config.ReferenceModel = "adjacent-coplanar"
	cop.Config.CoplanarMaxGapMil = 20
	if rep := buildPcbPreSimReport(cop); rep.Summary.ReturnPathRisk != 0 {
		t.Fatalf("adjacent-coplanar should cover trace with nearby same-layer AGND: %+v", rep.Findings)
	}
	// Shrinking the coplanar reach below the 8mil gap restores the finding.
	tight := cop
	tight.Config.CoplanarMaxGapMil = 5
	if rep := buildPcbPreSimReport(tight); rep.Summary.ReturnPathRisk != 1 {
		t.Fatalf("coplanarMaxGapMil=5 should not reach fill at 8mil: %+v", rep.Findings)
	}

	// nearest-plane: layer2 track over void in adjacent layer16 but covered by layer15 GND fill.
	four := presimTestInput()
	four.Stackup = pcbStackupInfo{Order: []int{1, 15, 16, 2}, OrderKnown: true}
	four.PouredFillsKnown = true
	four.GNDFills = []pcbCopperArea{
		presimRectArea("far-l16", "GND", 16, -100, 100, 500, 150),
		presimRectArea("cover-l15", "AGND", 15, -50, -50, 300, 50),
	}
	four.Tracks = []pcbTrack{trk("sig", "VOID_SIG", 2, 0, 0, 200, 0)}
	four.Tracks[0].Width = 4
	rep = buildPcbPreSimReport(four)
	fs := presimFindingsByType(rep.Findings, "return-path-risk")
	if len(fs) != 1 || fs[0].Evidence["maxUncoveredRunMil"].(float64) < 199.9 {
		t.Fatalf("adjacent model should flag layer2 over layer16 void: %+v", fs)
	}
	np := four
	np.Config = defaultPcbPreSimConfig()
	np.Config.ReferenceModel = "nearest-plane"
	if rep := buildPcbPreSimReport(np); rep.Summary.ReturnPathRisk != 0 {
		t.Fatalf("nearest-plane should reach layer15 fill through layer16 void: %+v", rep.Findings)
	}
}

func TestPresimReferenceNetsFilterAndEvidence(t *testing.T) {
	in := presimTestInput()
	in.Stackup = pcbStackupInfo{Order: []int{1, 2}, OrderKnown: true}
	in.PouredFillsKnown = true
	in.GNDFills = []pcbCopperArea{
		presimRectArea("agnd-cover", "AGND", 2, -50, -50, 450, 50),
		presimRectArea("gnd-far", "GND", 2, -50, 100, 450, 150),
	}
	in.Tracks = []pcbTrack{trk("sig", "REF_SIG", 1, 0, 0, 600, 0)}
	in.Tracks[0].Width = 4
	// Default accepts both AGND and GND; coverage extends to x=450 -> 150mil tail gap.
	rep := buildPcbPreSimReport(in)
	fs := presimFindingsByType(rep.Findings, "return-path-risk")
	if len(fs) != 1 || fs[0].Evidence["maxUncoveredRunMil"].(float64) < 149.9 || fs[0].Evidence["maxUncoveredRunMil"].(float64) > 150.1 {
		t.Fatalf("default reference should use AGND cover with 150mil gap: %+v", fs)
	}
	if nets := fs[0].Evidence["gndFillNets"].([]string); len(nets) != 2 || nets[0] != "AGND" || nets[1] != "GND" {
		t.Fatalf("gndFillNets evidence wrong: %+v", nets)
	}
	// Filter to AGND only: same 150mil gap, evidence names only AGND.
	in.Config = defaultPcbPreSimConfig()
	in.Config.ReferenceNets = []string{"AGND"}
	rep = buildPcbPreSimReport(in)
	fs = presimFindingsByType(rep.Findings, "return-path-risk")
	if len(fs) != 1 {
		t.Fatalf("AGND filter should report gap: %+v", fs)
	}
	if nets := fs[0].Evidence["gndFillNets"].([]string); len(nets) != 1 || nets[0] != "AGND" {
		t.Fatalf("filtered gndFillNets wrong: %+v", nets)
	}
	if rn := fs[0].Evidence["referenceNets"].([]string); len(rn) != 1 || rn[0] != "AGND" {
		t.Fatalf("referenceNets evidence wrong: %+v", rn)
	}
	// Filter to GND only: AGND cover ignored, GND is far away -> full 600mil gap.
	in.Config.ReferenceNets = []string{"GND"}
	rep = buildPcbPreSimReport(in)
	fs = presimFindingsByType(rep.Findings, "return-path-risk")
	if len(fs) != 1 || fs[0].Evidence["maxUncoveredRunMil"].(float64) < 599.9 {
		t.Fatalf("GND filter should ignore AGND fill and report full run: %+v", fs)
	}
	if nets := fs[0].Evidence["gndFillNets"].([]string); len(nets) != 1 || nets[0] != "GND" {
		t.Fatalf("GND filtered nets wrong: %+v", nets)
	}
}

func TestPresimNetReferenceDomains(t *testing.T) {
	in := presimTestInput()
	in.Stackup = pcbStackupInfo{Order: []int{1, 2}, OrderKnown: true}
	in.PouredFillsKnown = true
	in.GNDFills = []pcbCopperArea{
		presimRectArea("agnd-cover", "AGND", 2, -50, -50, 300, 50),
		presimRectArea("gnd-cover", "GND", 2, -50, 150, 300, 250),
	}
	in.Tracks = []pcbTrack{
		trk("a", "SIG_ANALOG", 1, 0, 0, 400, 0),
		trk("b", "SIG_DIGITAL", 1, 0, 200, 500, 200),
	}
	for i := range in.Tracks {
		in.Tracks[i].Width = 4
	}
	// Global referenceNets AGND only: analog gap 100mil; digital sees no AGND cover -> 500mil.
	cfg := defaultPcbPreSimConfig()
	cfg.ReferenceNets = []string{"AGND"}
	in.Config = cfg
	rep := buildPcbPreSimReport(in)
	fs := presimFindingsByType(rep.Findings, "return-path-risk")
	if len(fs) != 2 {
		t.Fatalf("want 2 findings with global AGND filter, got %+v", fs)
	}
	byNet := map[string]pcbCheckFinding{}
	for _, f := range fs {
		byNet[f.Net] = f
	}
	if run := byNet["SIG_ANALOG"].Evidence["maxUncoveredRunMil"].(float64); run < 99.9 || run > 100.1 {
		t.Fatalf("analog global filter gap=%.2f want 100", run)
	}
	if run := byNet["SIG_DIGITAL"].Evidence["maxUncoveredRunMil"].(float64); run < 499.9 || run > 500.1 {
		t.Fatalf("digital global filter gap=%.2f want 500", run)
	}
	if byNet["SIG_ANALOG"].Evidence["referenceNetScope"] != "global-filter" || byNet["SIG_ANALOG"].Evidence["referenceNets"].([]string)[0] != "AGND" {
		t.Fatalf("global scope evidence wrong: %+v", byNet["SIG_ANALOG"].Evidence)
	}
	// Per-net domains override global: ANALOG->AGND (100mil gap), DIGITAL->GND (200mil gap).
	cfg.NetReferenceDomains = map[string][]string{
		"SIG_ANALOG":  {"AGND"},
		"SIG_DIGITAL": {"GND"},
		"ABSENT_NET":  {"GND"},
	}
	in.Config = cfg
	rep = buildPcbPreSimReport(in)
	fs = presimFindingsByType(rep.Findings, "return-path-risk")
	if len(fs) != 2 {
		t.Fatalf("want 2 findings with per-net domains, got %+v", fs)
	}
	byNet = map[string]pcbCheckFinding{}
	for _, f := range fs {
		byNet[f.Net] = f
	}
	if run := byNet["SIG_ANALOG"].Evidence["maxUncoveredRunMil"].(float64); run < 99.9 || run > 100.1 {
		t.Fatalf("analog net-domain gap=%.2f want 100", run)
	}
	if run := byNet["SIG_DIGITAL"].Evidence["maxUncoveredRunMil"].(float64); run < 199.9 || run > 200.1 {
		t.Fatalf("digital net-domain gap=%.2f want 200", run)
	}
	for net, wantRef := range map[string]string{"SIG_ANALOG": "AGND", "SIG_DIGITAL": "GND"} {
		ev := byNet[net].Evidence
		if ev["referenceNetScope"] != "net-domain" || len(ev["referenceNets"].([]string)) != 1 || ev["referenceNets"].([]string)[0] != wantRef || len(ev["gndFillNets"].([]string)) != 1 || ev["gndFillNets"].([]string)[0] != wantRef {
			t.Fatalf("%s net-domain evidence wrong: %+v", net, ev)
		}
	}
	if !strings.Contains(strings.Join(rep.Limitations, " "), `netReferenceDomains["ABSENT_NET"] net not present on board`) {
		t.Fatalf("missing absent net-domain limitation: %v", rep.Limitations)
	}
}

func TestPresimNetDomainPatternsAndAliases(t *testing.T) {
	for _, tc := range []struct {
		pattern, net string
		want         bool
	}{
		{"EL_CH*", "EL_CH1_P", true},
		{"EL_CH*", "el_ch16_n", true},
		{"EL_CH*", "BIAS_DRV12", false},
		{"*_N", "EL_CH1_N", true},
		{"*_N", "EL_CH1_P", false},
		{"A*C*E", "abcde", true},
		{"A*C*E", "abce", true},
		{"A*C*E", "abde", false},
		{"*", "ANY", true},
		{"", "ANY", false},
		{"EL_CH?", "EL_CH1", false},
	} {
		if got := presimNetPatternMatch(tc.pattern, tc.net); got != tc.want {
			t.Errorf("presimNetPatternMatch(%q, %q)=%v want %v", tc.pattern, tc.net, got, tc.want)
		}
	}
	cfg := defaultPcbPreSimConfig()
	cfg.NetReferenceDomains = map[string][]string{
		"*":       {"GND"},
		"SIG_*":   {"AGND"},
		"SIG_AN*": {"AGND", "VSS"},
	}
	allowed, scope, key := presimEffectiveReferenceNets("SIG_ANALOG", cfg)
	if scope != "net-domain" || key != "SIG_AN*" || len(allowed) != 2 || allowed[1] != "VSS" {
		t.Fatalf("most-specific wildcard resolution wrong: refs=%v scope=%s key=%s", allowed, scope, key)
	}
	cfg.NetReferenceDomains["sig_analog"] = []string{"GND"}
	allowed, scope, key = presimEffectiveReferenceNets("SIG_ANALOG", cfg)
	if scope != "net-domain" || key != "sig_analog" || len(allowed) != 1 || allowed[0] != "GND" {
		t.Fatalf("case-insensitive exact domain must beat patterns: refs=%v scope=%s key=%s", allowed, scope, key)
	}
	cfg.NetReferenceDomains = map[string][]string{"SIG_*": {"AGND"}}
	cfg.ReferenceNets = []string{"VSS"}
	allowed, scope, key = presimEffectiveReferenceNets("OTHER", cfg)
	if scope != "global-filter" || key != "" || len(allowed) != 1 || allowed[0] != "VSS" {
		t.Fatalf("non-matching domain should fall back to global filter: refs=%v scope=%s key=%s", allowed, scope, key)
	}
	if _, err := parsePcbPreSimConfig([]byte(`{"referenceNets":["VSS"],"netReferenceDomains":{"EL_CH*":["AGND","VSS"]}}`)); err != nil {
		t.Fatalf("wildcard domain / VSS alias config rejected: %v", err)
	}
}

func TestPresimNetReferenceDomainsWildcardReport(t *testing.T) {
	in := presimTestInput()
	in.Stackup = pcbStackupInfo{Order: []int{1, 2}, OrderKnown: true}
	in.PouredFillsKnown = true
	in.GNDFills = []pcbCopperArea{
		presimRectArea("agnd-cover", "AGND", 2, -50, -50, 300, 50),
		presimRectArea("gnd-cover", "GND", 2, -50, 150, 300, 250),
	}
	in.Tracks = []pcbTrack{
		trk("a", "SIG_ANALOG", 1, 0, 0, 400, 0),
		trk("b", "SIG_DIGITAL", 1, 0, 200, 500, 200),
	}
	for i := range in.Tracks {
		in.Tracks[i].Width = 4
	}
	cfg := defaultPcbPreSimConfig()
	cfg.NetReferenceDomains = map[string][]string{
		"SIG_*":       {"AGND"},
		"SIG_DIGITAL": {"GND"},
		"NO_SUCH_*":   {"GND"},
	}
	in.Config = cfg
	rep := buildPcbPreSimReport(in)
	fs := presimFindingsByType(rep.Findings, "return-path-risk")
	if len(fs) != 2 {
		t.Fatalf("want 2 findings with wildcard domains, got %+v", fs)
	}
	byNet := map[string]pcbCheckFinding{}
	for _, f := range fs {
		byNet[f.Net] = f
	}
	if run := byNet["SIG_ANALOG"].Evidence["maxUncoveredRunMil"].(float64); run < 99.9 || run > 100.1 {
		t.Fatalf("SIG_ANALOG wildcard AGND gap=%.2f want 100", run)
	}
	if run := byNet["SIG_DIGITAL"].Evidence["maxUncoveredRunMil"].(float64); run < 199.9 || run > 200.1 {
		t.Fatalf("SIG_DIGITAL exact GND gap=%.2f want 200", run)
	}
	if ev := byNet["SIG_ANALOG"].Evidence; ev["referenceNetScope"] != "net-domain" || ev["referenceDomainKey"] != "SIG_*" {
		t.Fatalf("wildcard evidence wrong: %+v", ev)
	}
	if ev := byNet["SIG_DIGITAL"].Evidence; ev["referenceNetScope"] != "net-domain" || ev["referenceDomainKey"] != "SIG_DIGITAL" {
		t.Fatalf("exact domain evidence wrong: %+v", ev)
	}
	if !strings.Contains(strings.Join(rep.Limitations, " "), `netReferenceDomains["NO_SUCH_*"] pattern matches no board net`) {
		t.Fatalf("missing absent pattern limitation: %v", rep.Limitations)
	}
}

func TestPresimVSSAliasCoverage(t *testing.T) {
	in := presimTestInput()
	in.Stackup = pcbStackupInfo{Order: []int{1, 2}, OrderKnown: true}
	in.PouredFillsKnown = true
	in.GNDFills = []pcbCopperArea{presimRectArea("vss-cover", "VSS", 2, -50, -50, 300, 50)}
	in.Tracks = []pcbTrack{trk("sig", "SIG", 1, 0, 0, 500, 0)}
	in.Tracks[0].Width = 4
	// Default any-GND-like now includes VSS-family aliases.
	rep := buildPcbPreSimReport(in)
	fs := presimFindingsByType(rep.Findings, "return-path-risk")
	if len(fs) != 1 {
		t.Fatalf("default coverage should use VSS fill: %+v", fs)
	}
	if run := fs[0].Evidence["maxUncoveredRunMil"].(float64); run < 199.9 || run > 200.1 {
		t.Fatalf("VSS default gap=%.2f want 200", run)
	}
	if nets := fs[0].Evidence["gndFillNets"].([]string); len(nets) != 1 || nets[0] != "VSS" {
		t.Fatalf("VSS gndFillNets evidence wrong: %+v", nets)
	}
	// Explicit referenceNets filter also accepts VSS.
	cfg := defaultPcbPreSimConfig()
	cfg.ReferenceNets = []string{"VSS"}
	in.Config = cfg
	rep = buildPcbPreSimReport(in)
	fs = presimFindingsByType(rep.Findings, "return-path-risk")
	if len(fs) != 1 || fs[0].Evidence["referenceNetScope"] != "global-filter" {
		t.Fatalf("VSS explicit filter wrong: %+v", fs)
	}
	if nets := fs[0].Evidence["referenceNets"].([]string); len(nets) != 1 || nets[0] != "VSS" {
		t.Fatalf("VSS referenceNets evidence wrong: %+v", nets)
	}
}

func TestParsePresimGNDFillsVSSAlias(t *testing.T) {
	outer := pointsPolygonSource([][2]float64{{0, 0}, {100, 0}, {100, 100}, {0, 100}})
	raw := []any{map[string]any{
		"primitiveId": "pour-vss", "net": "AVSS", "layer": 2.0,
		"fills": []any{
			map[string]any{"id": "vss-solid", "fill": true, "source": outer},
			map[string]any{"id": "vss-spoke", "fill": false, "source": outer},
		},
	}}
	areas, err := parsePresimGNDFills(raw)
	if err != nil {
		t.Fatalf("VSS alias fill rejected: %v", err)
	}
	if len(areas) != 1 || areas[0].Net != "AVSS" || areas[0].ID != "vss-solid" {
		t.Fatalf("VSS alias parsed areas wrong: %+v", areas)
	}
}

func TestPresimBoardNetSetIncludesArcsAndPatternLimitations(t *testing.T) {
	arcNets := presimBoardNetSet(nil, nil, []pcbArc{{ID: "a1", Net: "ARC_ONLY", Layer: 1, X1: 0, Y1: 0, X2: 0, Y2: 100, Width: 4, ArcAngle: 90}}, nil)
	if !arcNets["ARC_ONLY"] {
		t.Fatalf("arc-only net missing from board net inventory: %v", arcNets)
	}
	in := presimTestInput()
	in.Stackup = pcbStackupInfo{Order: []int{1, 2}, OrderKnown: true}
	in.PouredFillsKnown = true
	in.GNDFills = []pcbCopperArea{presimRectArea("gnd-cover", "GND", 2, -50, -50, 300, 50)}
	in.Arcs = []pcbArc{{ID: "a1", Net: "ARC_ONLY", Layer: 1, X1: 0, Y1: 0, X2: 0, Y2: 100, Width: 4, ArcAngle: 90}}
	cfg := defaultPcbPreSimConfig()
	cfg.NetReferenceDomains = map[string][]string{"ARC_*": {"GND"}, "MISSING_*": {"GND"}}
	cfg.NetDeclarations = map[string]pcbPreSimNetDecl{"ARC_ONLY": {Type: "clock", MaxLengthMil: 5000}}
	in.Config = cfg
	rep := buildPcbPreSimReport(in)
	joined := strings.Join(rep.Limitations, " ")
	if strings.Contains(joined, `netReferenceDomains["ARC_*"]`) {
		t.Fatalf("arc-only net erroneously reported absent for domain pattern: %v", rep.Limitations)
	}
	if strings.Contains(joined, `netDeclarations["ARC_ONLY"]`) {
		t.Fatalf("arc-only net erroneously reported absent for declaration: %v", rep.Limitations)
	}
	if !strings.Contains(joined, `netReferenceDomains["MISSING_*"] pattern matches no board net`) {
		t.Fatalf("missing unmatched pattern limitation: %v", rep.Limitations)
	}
}

func TestPresimReturnPathCycleMerge(t *testing.T) {
	in := presimTestInput()
	in.Stackup = pcbStackupInfo{Order: []int{1, 2}, OrderKnown: true}
	in.PouredFillsKnown = true
	in.GNDFills = []pcbCopperArea{presimRectArea("far", "GND", 2, -100, -100, -50, -50)}
	in.Tracks = []pcbTrack{
		trk("s1", "LOOP", 1, 0, 0, 100, 0),
		trk("s2", "LOOP", 1, 100, 0, 100, 100),
		trk("s3", "LOOP", 1, 100, 100, 0, 100),
		trk("s4", "LOOP", 1, 0, 100, 0, 0),
	}
	rep := buildPcbPreSimReport(in)
	fs := presimFindingsByType(rep.Findings, "return-path-risk")
	if len(fs) != 1 {
		t.Fatalf("loop finding wrong: %+v", fs)
	}
	if run, _ := fs[0].Evidence["maxUncoveredRunMil"].(float64); run < 399.9 || run > 400.1 {
		t.Fatalf("closed loop perimeter = %.2f, want 400", run)
	}
}

func TestPresimEdgeGridRandomizedMatchesBrute(t *testing.T) {
	circle := func(radius float64, n int) [][2]float64 {
		out := make([][2]float64, n)
		for i := range out {
			a := 2 * math.Pi * float64(i) / float64(n)
			out[i] = [2]float64{radius * math.Cos(a), radius * math.Sin(a)}
		}
		return out
	}
	inner := circle(200, 2200)
	for i, j := 0, len(inner)-1; i < j; i, j = i+1, j-1 {
		inner[i], inner[j] = inner[j], inner[i]
	}
	areas := []pcbCopperArea{
		{ID: "grid", Net: "GND", Layer: 2, Contours: [][][2]float64{circle(600, 2500), inner}},
		{ID: "rect", Net: "GND", Layer: 2, Contours: [][][2]float64{{{300, -150}, {900, -150}, {900, 250}, {300, 250}}}},
	}
	boxes := presimBoxesByLayer(areas)
	if len(boxes[2]) == 0 || boxes[2][0].grid == nil {
		t.Fatalf("expected grid index on large circle fill")
	}
	rawAreas := make([]pcbCopperArea, len(areas))
	copy(rawAreas, areas)
	noGrid := presimBoxesByLayer(rawAreas)
	for l, bs := range noGrid {
		for i := range bs {
			bs[i].grid = nil
		}
		noGrid[l] = bs
	}
	rng := rand.New(rand.NewSource(42))
	for i := 0; i < 40; i++ {
		x := -650 + rng.Float64()*1300
		y := -450 + rng.Float64()*900
		dx := -300 + rng.Float64()*600
		dy := -300 + rng.Float64()*600
		path := presimCoveragePath{
			id: "rand", kind: "track", layer: 1, width: 2 + rng.Float64()*8,
			points: []pcbXY{{X: x, Y: y}, {X: x + dx, Y: y + dy}},
			length: math.Hypot(dx, dy),
		}
		g := presimPathUncoveredIntervals(path, []int{2}, map[int]bool{}, boxes)
		b := presimPathUncoveredIntervals(path, []int{2}, map[int]bool{}, noGrid)
		if len(g) != len(b) {
			t.Fatalf("case %d grid/brute count differs: %v vs %v", i, g, b)
		}
		for k := range g {
			if math.Abs(g[k].a-b[k].a) > 0.05 || math.Abs(g[k].b-b[k].b) > 0.05 {
				t.Fatalf("case %d interval %d differs: %+v vs %+v", i, k, g[k], b[k])
			}
		}
	}
}

func TestPresimWidthCoverageMatchesDenseSampling(t *testing.T) {
	hole := [][2]float64{{60, 2}, {60, 8}, {100, 8}, {100, 2}}
	for i, j := 0, len(hole)-1; i < j; i, j = i+1, j-1 {
		hole[i], hole[j] = hole[j], hole[i]
	}
	areas := []pcbCopperArea{
		{ID: "outer-hole", Net: "GND", Layer: 2, Contours: [][][2]float64{{{0, 0}, {150, 0}, {150, 10}, {0, 10}}, hole}},
		{ID: "right", Net: "GND", Layer: 2, Contours: [][][2]float64{{{170, -10}, {250, -10}, {250, 20}, {170, 20}}}},
		{ID: "strip", Net: "GND", Layer: 2, Contours: [][][2]float64{{{-50, -1}, {350, -1}, {350, 1}, {-50, 1}}}},
	}
	boxes := presimBoxesByLayer(areas)
	cases := []struct {
		name              string
		x1, y1, x2, y2, w float64
	}{
		{"horizontal-over-hole", 0, 5, 300, 5, 6},
		{"diagonal-edge", 0, 8.8, 140, 1.2, 8},
		{"vertical-near-edge", 149.5, -5, 149.5, 25, 4},
		{"narrow-strip-wide-track", -20, 0, 120, 0, 10},
		{"gap-between-rects", 140, 5, 190, 5, 10},
		{"partial-overhang", 10, 9.7, 140, 9.7, 6},
	}
	const step = 0.05
	for _, tc := range cases {
		dx, dy := tc.x2-tc.x1, tc.y2-tc.y1
		L := math.Hypot(dx, dy)
		ux, uy := dx/L, dy/L
		path := presimCoveragePath{id: tc.name, kind: "track", layer: 1, width: tc.w,
			points: []pcbXY{{tc.x1, tc.y1}, {tc.x2, tc.y2}}, length: L}
		exact := presimPathUncoveredIntervals(path, []int{2}, map[int]bool{}, boxes)
		var got []presimInterval
		inRun, runStart := false, 0.0
		half := tc.w / 2
		offs := [5]float64{-half, -half / 2, 0, half / 2, half}
		n := int(math.Ceil(L / step))
		for k := 0; k <= n; k++ {
			s := math.Min(L, float64(k)*step)
			x, y := tc.x1+ux*s, tc.y1+uy*s
			coveredCount, center := 0, false
			for oi, off := range offs {
				qx, qy := x-uy*off, y+ux*off
				hit := false
				for _, b := range boxes[2] {
					if b.contains(qx, qy) {
						hit = true
						break
					}
				}
				if hit {
					coveredCount++
					if oi == 2 {
						center = true
					}
				}
			}
			covered := center && coveredCount >= 3
			if !covered && !inRun {
				inRun, runStart = true, s
			}
			if (covered || k == n) && inRun {
				end := s
				if !covered && k == n {
					end = L
				}
				if end-runStart > step*0.51 {
					got = append(got, presimInterval{a: runStart, b: end})
				}
				inRun = false
			}
		}
		var big []presimInterval
		for _, iv := range exact {
			if iv.b-iv.a > 0.2 {
				big = append(big, iv)
			}
		}
		if len(big) != len(got) {
			t.Fatalf("%s interval count exact=%v sample=%v", tc.name, big, got)
		}
		for i := range big {
			if math.Abs(big[i].a-got[i].a) > 0.25 || math.Abs(big[i].b-got[i].b) > 0.25 {
				t.Fatalf("%s interval %d differs exact=%+v sample=%+v", tc.name, i, big[i], got[i])
			}
		}
	}
}

func TestPresimReturnPathWidthBoundaryToleratesEdgeOverhang(t *testing.T) {
	base := func() pcbPreSimInput {
		in := presimTestInput()
		in.Stackup = pcbStackupInfo{Order: []int{1, 2}, OrderKnown: true}
		in.PouredFillsKnown = true
		// Plane spans y=0..10; a horizontal trace at y=9.7 has its centerline and
		// lower edge over copper, with only the upper edge overhanging.
		in.GNDFills = []pcbCopperArea{presimRectArea("plane", "GND", 2, 0, 0, 400, 10)}
		return in
	}
	// DRDY#-like edge overhang: centerline + one width edge covered -> clean.
	in := base()
	in.Tracks = []pcbTrack{trk("edge-run", "SIG_EDGE", 1, 0, 9.7, 400, 9.7)}
	if rep := buildPcbPreSimReport(in); rep.Summary.ReturnPathRisk != 0 {
		t.Fatalf("edge-overhang trace (centerline + one edge covered) must not flag: %+v", rep.Findings)
	}
	// Centerline outside copper stays uncovered even if an edge is inside.
	in = base()
	in.Tracks = []pcbTrack{trk("center-out", "SIG_OUT", 1, 0, 10.2, 400, 10.2)}
	rep := buildPcbPreSimReport(in)
	fs := presimFindingsByType(rep.Findings, "return-path-risk")
	if len(fs) != 1 {
		t.Fatalf("centerline outside copper must flag: %+v", fs)
	}
	if run, _ := fs[0].Evidence["maxUncoveredRunMil"].(float64); run < 399.9 || run > 400.1 {
		t.Fatalf("centerline-outside uncovered run = %.2f, want 400", run)
	}
	// Centerline covered but both width edges outside (narrow strip) still flags.
	in = base()
	in.GNDFills = []pcbCopperArea{presimRectArea("strip", "GND", 2, 0, -3, 400, 3)}
	in.Tracks = []pcbTrack{trk("narrow", "SIG_STRIP", 1, 0, 0, 400, 0)}
	in.Tracks[0].Width = 20
	if rep := buildPcbPreSimReport(in); rep.Summary.ReturnPathRisk != 1 {
		t.Fatalf("trace wider than narrow strip (both edges uncovered) must flag: %+v", rep.Findings)
	}
}

func TestPresimReturnPathMergesConnectedPrimitiveRuns(t *testing.T) {
	base := func() pcbPreSimInput {
		in := presimTestInput()
		in.Stackup = pcbStackupInfo{Order: []int{1, 2}, OrderKnown: true}
		in.PouredFillsKnown = true
		// Tiny GND fill elsewhere keeps the reference layer known/high-confidence
		// while leaving the routed segments uncovered.
		in.GNDFills = []pcbCopperArea{presimRectArea("ref", "GND", 2, -100, -100, -50, -50)}
		return in
	}
	// Two 200mil segments meet end-to-end at a bend: contiguous run is 400mil.
	in := base()
	in.Tracks = []pcbTrack{
		trk("seg1", "SIG_CHAIN", 1, 0, 0, 200, 0),
		trk("seg2", "SIG_CHAIN", 1, 200, 0, 200, 200),
	}
	rep := buildPcbPreSimReport(in)
	fs := presimFindingsByType(rep.Findings, "return-path-risk")
	if len(fs) != 1 || fs[0].Net != "SIG_CHAIN" || fs[0].Confidence != "high" {
		t.Fatalf("merged chain finding wrong: %+v", fs)
	}
	if run, _ := fs[0].Evidence["maxUncoveredRunMil"].(float64); run < 399.9 || run > 400.1 {
		t.Fatalf("merged contiguous run = %.2f, want 400 (seg1 200 + seg2 200)", run)
	}
	if prim := fs[0].Evidence["gapPrimitive"]; prim != "seg1" && prim != "seg2" {
		t.Fatalf("merged gap primitive = %v, want seg1 or seg2 (either chain end)", prim)
	}

	// Three-way junction follows the longest continuation through the branch:
	// seg1 (200) + seg2 (200) = 400mil beats seg1 + seg3 (300mil).
	branch := base()
	branch.Tracks = []pcbTrack{
		trk("seg1", "SIG_BRANCH", 1, 0, 0, 200, 0),
		trk("seg2", "SIG_BRANCH", 1, 200, 0, 200, 200),
		trk("seg3", "SIG_BRANCH", 1, 200, 0, 300, 0),
	}
	rep = buildPcbPreSimReport(branch)
	fs = presimFindingsByType(rep.Findings, "return-path-risk")
	if len(fs) != 1 {
		t.Fatalf("branch finding wrong: %+v", fs)
	}
	if run, _ := fs[0].Evidence["maxUncoveredRunMil"].(float64); run < 399.9 || run > 400.1 {
		t.Fatalf("branch junction must follow longest continuation (400mil), got %.2f", run)
	}

	// T-junction: vertical 300mil segment ends on the interior of a 400mil
	// horizontal primitive; longest path = 300 + 200 = 500mil.
	tj := base()
	tj.Tracks = []pcbTrack{
		trk("h", "SIG_TEE", 1, 0, 0, 400, 0),
		trk("v", "SIG_TEE", 1, 200, 300, 200, 0),
	}
	rep = buildPcbPreSimReport(tj)
	fs = presimFindingsByType(rep.Findings, "return-path-risk")
	if len(fs) != 1 {
		t.Fatalf("T-junction finding wrong: %+v", fs)
	}
	if run, _ := fs[0].Evidence["maxUncoveredRunMil"].(float64); run < 499.9 || run > 500.1 {
		t.Fatalf("T-junction longest path = %.2f, want 500 (300 + 200)", run)
	}

	// Endpoints within 0.05mil connect (tolerance snapping): 0.02mil gap still
	// merges the two 200mil runs into 400mil.
	snap := base()
	snap.Tracks = []pcbTrack{
		trk("s1", "SIG_SNAP", 1, 0, 0, 200, 0),
		trk("s2", "SIG_SNAP", 1, 200.02, 0, 400, 0),
	}
	rep = buildPcbPreSimReport(snap)
	fs = presimFindingsByType(rep.Findings, "return-path-risk")
	if len(fs) != 1 {
		t.Fatalf("snap finding wrong: %+v", fs)
	}
	if run, _ := fs[0].Evidence["maxUncoveredRunMil"].(float64); run < 399.9 || run > 400.1 {
		t.Fatalf("endpoint-tolerance merged run = %.2f, want 400", run)
	}
}

func TestPresimReturnPathGridIndexedCoverageMatchesBruteForce(t *testing.T) {
	circle := func(radius float64, n int) [][2]float64 {
		out := make([][2]float64, n)
		for i := range out {
			a := 2 * math.Pi * float64(i) / float64(n)
			out[i] = [2]float64{radius * math.Cos(a), radius * math.Sin(a)}
		}
		return out
	}
	// Outer disk (CCW) + inner hole with opposite winding, each with >2k edges
	// so the area uses the grid index.
	inner := circle(200, 2200)
	for i, j := 0, len(inner)-1; i < j; i, j = i+1, j-1 {
		inner[i], inner[j] = inner[j], inner[i]
	}
	area := pcbCopperArea{
		ID: "grid-fill", Net: "GND", Layer: 2,
		Contours: [][][2]float64{circle(600, 2500), inner},
	}
	boxes := presimBoxesByLayer([]pcbCopperArea{area})
	box := boxes[2][0]
	if box.grid == nil || len(box.edges) < presimGridMinEdges {
		t.Fatalf("expected grid index for %d edges", len(box.edges))
	}
	path := presimCoveragePath{
		id: "t", kind: "track", layer: 1, width: 10,
		points: []pcbXY{{X: -700, Y: 0}, {X: 700, Y: 0}}, length: 1400,
	}
	adj := []int{2}
	gridUncovered := presimPathUncoveredIntervals(path, adj, map[int]bool{}, map[int][]presimAreaBox{2: {box}})
	box.grid = nil
	bruteUncovered := presimPathUncoveredIntervals(path, adj, map[int]bool{}, map[int][]presimAreaBox{2: {box}})
	if len(gridUncovered) != len(bruteUncovered) {
		t.Fatalf("grid/brute interval count differs: grid=%v brute=%v", gridUncovered, bruteUncovered)
	}
	for i := range gridUncovered {
		g, b := gridUncovered[i], bruteUncovered[i]
		if math.Abs(g.a-b.a) > 0.05 || math.Abs(g.b-b.b) > 0.05 {
			t.Fatalf("grid/brute interval %d differs: grid=%+v brute=%+v", i, g, b)
		}
	}
	if len(gridUncovered) != 3 {
		t.Fatalf("want outside-left + hole + outside-right uncovered intervals, got %+v", gridUncovered)
	}
	run := gridUncovered[1].b - gridUncovered[1].a
	if run < 398 || run > 401 {
		t.Fatalf("hole gap length = %.3f, want ~399mil", run)
	}
}

func BenchmarkPresimGridPolygonCoverage(b *testing.B) {
	circle := func(radius float64, n int) [][2]float64 {
		out := make([][2]float64, n)
		for i := range out {
			a := 2 * math.Pi * float64(i) / float64(n)
			out[i] = [2]float64{radius * math.Cos(a), radius * math.Sin(a)}
		}
		return out
	}
	area := pcbCopperArea{ID: "b", Net: "GND", Layer: 2, Contours: [][][2]float64{circle(600, 2500), circle(200, 2200)}}
	boxes := presimBoxesByLayer([]pcbCopperArea{area})
	box := boxes[2][0]
	path := presimCoveragePath{id: "t", kind: "track", layer: 1, width: 10, points: []pcbXY{{X: -700, Y: 0}, {X: 700, Y: 0}}, length: 1400}
	adj := []int{2}
	byLayer := map[int][]presimAreaBox{2: {box}}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = presimPathUncoveredIntervals(path, adj, map[int]bool{}, byLayer)
	}
}

func TestPresimNetDeclarationsUpgradePowerAndThermal(t *testing.T) {
	// Declared analog rail overrides name heuristic and enters default subset.
	in := presimTestInput()
	in.Stackup = pcbStackupInfo{Order: []int{1, 2}, OrderKnown: true}
	in.Pads = []pcbPadP{
		{Designator: "U1", Number: "1", Net: "SENSE_RAIL", X: 0, Y: 0},
		{Designator: "C1", Number: "1", Net: "SENSE_RAIL", X: 300, Y: 0},
		{Designator: "C1", Number: "2", Net: "GND", X: 300, Y: 20},
	}
	in.Tracks = []pcbTrack{trk("s1", "SENSE_RAIL", 1, 0, 0, 600, 0)}
	in.Tracks[0].Width = 8
	cfg := defaultPcbPreSimConfig()
	cfg.NetDeclarations = map[string]pcbPreSimNetDecl{
		"SENSE_RAIL": {Type: "analog_sensitive", TrackWidthMil: 20, MaxLengthMil: 500, CurrentA: 0.2},
	}
	in.Config = cfg
	rep := buildPcbPreSimReport(in)
	fs := presimFindingsByType(rep.Findings, "power-noise-risk")
	if len(fs) != 1 || fs[0].Source != "declared" || fs[0].Confidence != "high" {
		t.Fatalf("declared analog rail must be declared/high finding, got %+v", fs)
	}
	if fs[0].Evidence["classification"] != "declared-analog-sensitive" || fs[0].Evidence["lengthBudgetMil"] != 500.0 || fs[0].Evidence["widthBudgetMil"] != 20.0 {
		t.Fatalf("declared analog evidence wrong: %+v", fs[0].Evidence)
	}
	if !strings.Contains(fs[0].Message, "declared analog_sensitive") {
		t.Fatalf("message must disclose declaration: %s", fs[0].Message)
	}

	// Declared clock net with maxLengthMil enters default subset and uses the declared budget.
	clk := presimTestInput()
	clk.Stackup = pcbStackupInfo{Order: []int{1, 2}, OrderKnown: true}
	clk.Tracks = []pcbTrack{trk("c1", "MY_CLOCK", 1, 0, 0, 600, 0)}
	clkCfg := defaultPcbPreSimConfig()
	clkCfg.NetDeclarations = map[string]pcbPreSimNetDecl{"MY_CLOCK": {Type: "clock", MaxLengthMil: 500}}
	clk.Config = clkCfg
	rep = buildPcbPreSimReport(clk)
	fs = presimFindingsByType(rep.Findings, "critical-net-length")
	if len(fs) != 1 || fs[0].Source != "declared" || fs[0].Confidence != "high" || fs[0].Evidence["lengthBudgetSource"] != "declared-maxLengthMil" || fs[0].Evidence["lengthBudgetMil"] != 500.0 {
		t.Fatalf("declared clock finding wrong: %+v", fs)
	}
	if !strings.Contains(fs[0].Message, "declared clock net MY_CLOCK") {
		t.Fatalf("clock message wrong: %s", fs[0].Message)
	}

	// Declared high-current rail with declared current + track width enters default subset.
	th := presimTestInput()
	th.Stackup = pcbStackupInfo{Order: []int{1, 2}, OrderKnown: true}
	th.Pours = []pcbPourP{{ID: "pg", Net: "GND", Layer: 2}}
	th.Tracks = []pcbTrack{trk("rail", "RAIL_X", 1, 0, 0, 300, 0)}
	th.Tracks[0].Width = 20
	thCfg := defaultPcbPreSimConfig()
	thCfg.NetDeclarations = map[string]pcbPreSimNetDecl{"RAIL_X": {Type: "high_current", CurrentA: 2.0, TrackWidthMil: 40}}
	th.Config = thCfg
	rep = buildPcbPreSimReport(th)
	fs = presimFindingsByType(rep.Findings, "thermal-risk")
	if len(fs) != 1 || fs[0].Source != "declared" || fs[0].Confidence != "high" {
		t.Fatalf("declared high-current finding wrong: %+v", fs)
	}
	ev := fs[0].Evidence
	if ev["classification"] != "declared-high-current" || ev["currentA"] != 2.0 || ev["assumedCurrentDeclared"] != true || ev["requiredWidthMil"] != 40.0 || ev["requiredWidthSource"] != "declared-trackWidthMil" {
		t.Fatalf("declared thermal evidence wrong: %+v", ev)
	}
	if !strings.Contains(fs[0].Message, "declared current 2.00A") {
		t.Fatalf("thermal message missing declared current: %s", fs[0].Message)
	}

	// Declared current without explicit width: medium confidence; IPC-2221
	// derives required width from current and config copper/temperature inputs.
	thCfg.NetDeclarations = map[string]pcbPreSimNetDecl{"RAIL_X": {Type: "high_current", CurrentA: 2.0}}
	th.Config = thCfg
	rep = buildPcbPreSimReport(th)
	fs = presimFindingsByType(rep.Findings, "thermal-risk")
	if len(fs) != 1 || fs[0].Source != "declared" || fs[0].Confidence != "medium" ||
		fs[0].Evidence["requiredWidthSource"] != "currentA-ipc2221" ||
		fs[0].Evidence["assumedCurrentDeclared"] != true {
		t.Fatalf("current-only declaration should be declared/medium with IPC-2221 width: %+v", fs)
	}
	ev = fs[0].Evidence
	if ev["currentA"] != 2.0 || ev["currentCopperThicknessOz"] != 1.0 || ev["currentMaxTempRiseC"] != 10.0 ||
		ev["outerLayerRequiredWidthMil"].(float64) <= 0 || ev["innerLayerRequiredWidthMil"].(float64) <= ev["outerLayerRequiredWidthMil"].(float64) ||
		ev["requiredWidthMil"] != ev["outerLayerRequiredWidthMil"] {
		t.Fatalf("IPC-2221 evidence wrong: %+v", ev)
	}
	// Inner-layer track must use the larger internal-layer width requirement.
	thInner := th
	thInner.Tracks = []pcbTrack{trk("rail-inner", "RAIL_X", 15, 0, 0, 300, 0)}
	thInner.Tracks[0].Width = 20
	thInner.Stackup = pcbStackupInfo{Order: []int{1, 15, 16, 2}, OrderKnown: true}
	rep = buildPcbPreSimReport(thInner)
	fs = presimFindingsByType(rep.Findings, "thermal-risk")
	if len(fs) != 1 || fs[0].Evidence["requiredWidthMil"] != fs[0].Evidence["innerLayerRequiredWidthMil"] || fs[0].Evidence["narrowLayer"] != 15 {
		t.Fatalf("inner-layer IPC-2221 requirement wrong: %+v", fs)
	}
	// 1 oz / 10°C 2A: IPC-2221 gives ≈30.8mil external, ≈80.0mil internal.
	if outer := fs[0].Evidence["outerLayerRequiredWidthMil"].(float64); outer < 30.2 || outer > 31.4 {
		t.Fatalf("IPC-2221 outer width out of expected range: %.2f", outer)
	}
	if inner := fs[0].Evidence["innerLayerRequiredWidthMil"].(float64); inner < 79.0 || inner > 81.0 {
		t.Fatalf("IPC-2221 inner width out of expected range: %.2f", inner)
	}
	// Declared width wins over currentA-derived width and is high confidence.
	thCfg.NetDeclarations = map[string]pcbPreSimNetDecl{"RAIL_X": {Type: "high_current", CurrentA: 2.0, TrackWidthMil: 40}}
	th.Config = thCfg
	rep = buildPcbPreSimReport(th)
	fs = presimFindingsByType(rep.Findings, "thermal-risk")
	if len(fs) != 1 || fs[0].Confidence != "high" || fs[0].Evidence["requiredWidthSource"] != "declared-trackWidthMil" || fs[0].Evidence["requiredWidthMil"] != 40.0 {
		t.Fatalf("explicit width must take precedence: %+v", fs)
	}
}

func TestPresimConfigNetDeclarationValidation(t *testing.T) {
	cfg, err := parsePcbPreSimConfig([]byte(`{"netDeclarations":{"VBUS":{"type":"high_current","currentA":2,"trackWidthMil":40,"maxVias":3},"VREF":{"type":"analog_sensitive"}}}`))
	if err != nil {
		t.Fatalf("valid netDeclarations rejected: %v", err)
	}
	if len(cfg.NetDeclarations) != 2 || cfg.NetDeclarations["VBUS"].CurrentA != 2 || cfg.NetDeclarations["VBUS"].MaxVias == nil || *cfg.NetDeclarations["VBUS"].MaxVias != 3 {
		t.Fatalf("netDeclarations not parsed: %+v", cfg.NetDeclarations)
	}
	for name, raw := range map[string]string{
		"unknown type":           `{"netDeclarations":{"N":{"type":"mystery"}}}`,
		"unsupported rf":         `{"netDeclarations":{"N":{"type":"rf"}}}`,
		"missing type":           `{"netDeclarations":{"N":{"currentA":1}}}`,
		"negative value":         `{"netDeclarations":{"N":{"type":"high_current","currentA":-1}}}`,
		"negative vias":          `{"netDeclarations":{"N":{"type":"clock","maxVias":-1}}}`,
		"pairWith non-diff pair": `{"netDeclarations":{"N":{"type":"clock","pairWith":"M"}}}`,
		"pairWith self":          `{"netDeclarations":{"N":{"type":"diff_pair","pairWith":"N"}}}`,
		"zero copper thickness":  `{"currentCopperThicknessOz":0}`,
		"negative temp rise":     `{"currentMaxTempRiseC":-1}`,
		"empty net":              `{"netDeclarations":{" ":{ "type":"clock"}}}`,
		"unknown field":          `{"netDeclarations":{"N":{"type":"clock","voltage":3.3}}}`,
	} {
		if _, err := parsePcbPreSimConfig([]byte(raw)); err == nil {
			t.Errorf("%s must be rejected", name)
		}
	}
}

func TestPresimDeclaredMaxViasZeroAndExplicitPairWith(t *testing.T) {
	// maxVias:0 is an explicit "stay on one layer" budget, distinct from omission.
	in := presimTestInput()
	in.Stackup = pcbStackupInfo{Order: []int{1, 2}, OrderKnown: true}
	in.PoursKnown = false // isolate critical-net-length from return-path fallback
	in.Tracks = []pcbTrack{trk("clk", "CLK0", 1, 0, 0, 200, 0)}
	in.Vias = []pcbViaP{{ID: "v1", Net: "CLK0", X: 100, Y: 0}}
	zero := 0
	cfg := defaultPcbPreSimConfig()
	cfg.NetDeclarations = map[string]pcbPreSimNetDecl{"CLK0": {Type: "clock", MaxLengthMil: 1000, MaxVias: &zero}}
	in.Config = cfg
	rep := buildPcbPreSimReport(in)
	fs := presimFindingsByType(rep.Findings, "critical-net-length")
	if len(fs) != 1 || fs[0].Source != "declared" || fs[0].Confidence != "high" ||
		fs[0].Evidence["maxLayerTransitions"] != 0 || fs[0].Evidence["maxLayerTransitionsSource"] != "declared-maxVias" ||
		!strings.Contains(fs[0].Message, "1 via(s) > 0 transition budget") {
		t.Fatalf("maxVias:0 must enforce zero transitions: %+v", fs)
	}
	// Omitted maxVias keeps the config default (2 transitions), so one via passes.
	cfg.NetDeclarations = map[string]pcbPreSimNetDecl{"CLK0": {Type: "clock", MaxLengthMil: 1000}}
	in.Config = cfg
	if rep := buildPcbPreSimReport(in); rep.Summary.Total != 0 {
		t.Fatalf("omitted maxVias should keep default transition budget: %+v", rep.Findings)
	}

	// pairWith declares pair membership without pcb.constraint.list/pcb.report metadata.
	pairIn := presimTestInput()
	pairIn.Stackup = pcbStackupInfo{Order: []int{1, 2}, OrderKnown: true}
	pairIn.PoursKnown = false // isolate critical-net-length from return-path fallback
	pairIn.Tracks = []pcbTrack{
		trk("p", "D_P", 1, 0, 0, 1000, 0),
		trk("n", "D_N", 1, 0, 10, 900, 10),
	}
	pairCfg := defaultPcbPreSimConfig()
	pairCfg.NetDeclarations = map[string]pcbPreSimNetDecl{"D_P": {Type: "diff_pair", PairWith: "D_N"}}
	pairIn.Config = pairCfg
	pairRep := buildPcbPreSimReport(pairIn)
	pfs := presimFindingsByType(pairRep.Findings, "critical-net-length")
	if len(pfs) != 1 || len(pfs[0].Nets) != 2 || pfs[0].Nets[0] != "D_P" || pfs[0].Nets[1] != "D_N" ||
		pfs[0].Source != "declared" || pfs[0].Confidence != "medium" ||
		pfs[0].Evidence["pairSource"] != "declared-pairWith" || pfs[0].Evidence["skewSource"] != "computed-from-lengths" {
		t.Fatalf("explicit pairWith skew finding wrong: %+v", pfs)
	}

	// Missing partner is reported as a limitation, not silently paired.
	missingCfg := defaultPcbPreSimConfig()
	missingCfg.NetDeclarations = map[string]pcbPreSimNetDecl{"D_P": {Type: "diff_pair", PairWith: "D_MISSING"}}
	pairIn.Config = missingCfg
	missingRep := buildPcbPreSimReport(pairIn)
	if len(presimFindingsByType(missingRep.Findings, "critical-net-length")) != 0 ||
		!strings.Contains(strings.Join(missingRep.Limitations, " "), `pairWith net "D_MISSING" not present on board`) {
		t.Fatalf("missing pairWith net must be limited and not paired: findings=%+v lim=%v", missingRep.Findings, missingRep.Limitations)
	}

	// Per-net maxVias:0 applies to explicit pair members and raises confidence.
	pairIn.Tracks[0].X2, pairIn.Tracks[0].Y2 = 900, 0 // equal lengths: no skew
	pairIn.Vias = []pcbViaP{{ID: "pv", Net: "D_P", X: 50, Y: 0}}
	pairCfg.NetDeclarations = map[string]pcbPreSimNetDecl{"D_P": {Type: "diff_pair", PairWith: "D_N", MaxVias: &zero}}
	pairIn.Config = pairCfg
	memberRep := buildPcbPreSimReport(pairIn)
	mfs := presimFindingsByType(memberRep.Findings, "critical-net-length")
	if len(mfs) != 1 || mfs[0].Net != "D_P" || mfs[0].Confidence != "high" ||
		mfs[0].Evidence["maxLayerTransitions"] != 0 || mfs[0].Evidence["maxLayerTransitionsSource"] != "declared-maxVias" ||
		mfs[0].Evidence["pairSource"] != "declared-pairWith" {
		t.Fatalf("explicit pair member maxVias:0 wrong: %+v", mfs)
	}
}

func TestParsePresimGNDFillsHandlesHolesStrokesAndMalformed(t *testing.T) {
	outer := pointsPolygonSource([][2]float64{{0, 0}, {100, 0}, {100, 100}, {0, 100}})
	inner := pointsPolygonSource([][2]float64{{20, 20}, {80, 20}, {80, 80}, {20, 80}})
	raw := []any{
		map[string]any{
			"primitiveId": "pour-gnd", "net": "GND", "layer": 2.0,
			"fills": []any{
				map[string]any{"id": "solid-hole", "fill": true, "source": []any{outer, inner}},
				map[string]any{"id": "spoke", "fill": false, "source": outer}, // stroked thermal spoke skipped
			},
		},
		map[string]any{
			"primitiveId": "pour-vcc", "net": "VCC", "layer": 1.0,
			"fills": []any{map[string]any{"id": "vcc-solid", "fill": true, "source": outer}},
		},
	}
	areas, err := parsePresimGNDFills(raw)
	if err != nil {
		t.Fatalf("valid GND fills rejected: %v", err)
	}
	if len(areas) != 1 || areas[0].ID != "solid-hole" || areas[0].Net != "GND" || areas[0].Layer != 2 || len(areas[0].Contours) != 2 {
		t.Fatalf("parsed areas wrong (want one GND fill with 2 contours, spoke ignored): %+v", areas)
	}
	for name, bad := range map[string][]any{
		"missing net":       {map[string]any{"primitiveId": "p", "layer": 2.0, "fills": []any{map[string]any{"fill": true, "source": outer}}}},
		"missing fill flag": {map[string]any{"primitiveId": "p", "net": "GND", "layer": 2.0, "fills": []any{map[string]any{"source": outer}}}},
		"malformed source":  {map[string]any{"primitiveId": "p", "net": "GND", "layer": 2.0, "fills": []any{map[string]any{"fill": true, "source": []any{"bad"}}}}},
		"bad layer":         {map[string]any{"primitiveId": "p", "net": "GND", "layer": 99.0, "fills": []any{map[string]any{"fill": true, "source": outer}}}},
	} {
		if _, err := parsePresimGNDFills(bad); err == nil {
			t.Errorf("%s must be rejected", name)
		}
	}
}

func TestFetchPcbDeclaredConstraintsReadsPairsAndEqualGroups(t *testing.T) {
	cfg := captureFixture(t, func(action string, response map[string]any) {
		if action == "pcb.constraint.list" {
			response["result"] = map[string]any{
				"differentialPairs": []any{map[string]any{"name": "usb", "positiveNet": "USB_DP", "negativeNet": "USB_DM"}},
				"equalLengthGroups": []any{map[string]any{"name": "bus", "nets": []any{"D0", "D1"}}},
			}
		}
	})
	c, err := fetchPcbDeclaredConstraints(cfg, "window")
	if err != nil {
		t.Fatal(err)
	}
	if len(c.DiffPairs) != 1 || c.DiffPairs[0].Positive != "USB_DP" ||
		len(c.EqualGroups) != 1 || c.EqualGroups[0].Name != "bus" || strings.Join(c.EqualGroups[0].Nets, ",") != "D0,D1" {
		t.Fatalf("constraints parsed wrong: %+v", c)
	}
}

func TestPresimBlockDeclarationsFromSpec(t *testing.T) {
	s0 := &spec.Spec{Modules: []spec.Module{{Name: "USB", Block: "block.ch340c_usb_serial"}}}
	boardNets := map[string]bool{"USB_DP": true, "USB_DM": true}
	decls, notes := presimBlockDeclarations(s0, boardNets)
	if len(notes) != 0 || len(decls) != 2 {
		t.Fatalf("block declarations not derived cleanly: decls=%+v notes=%v", decls, notes)
	}
	for _, net := range []string{"USB_DP", "USB_DM"} {
		d, ok := decls[net]
		if !ok || d.Type != "diff_pair" || d.MaxVias == nil || *d.MaxVias != 2 {
			t.Fatalf("net %s declaration wrong: %+v", net, d)
		}
	}
	// Missing board nets are reported, not silently applied.
	partial, notes := presimBlockDeclarations(s0, map[string]bool{"USB_DP": true})
	if len(partial) != 1 || partial["USB_DP"].Type != "diff_pair" || len(notes) == 0 || !strings.Contains(strings.Join(notes, " "), "USB_DM") {
		t.Fatalf("partial board mapping wrong: decls=%+v notes=%v", partial, notes)
	}
	// Explicit config overrides a block-derived declaration.
	merged := mergePresimDeclarations(decls, map[string]pcbPreSimNetDecl{
		"USB_DP": {Type: "single_high_speed", MaxLengthMil: 500},
	})
	if merged["USB_DP"].Type != "single_high_speed" || merged["USB_DP"].MaxLengthMil != 500 || merged["USB_DM"].Type != "diff_pair" {
		t.Fatalf("explicit override wrong: %+v", merged)
	}
	// Unknown block is reported as a limitation.
	if _, notes := presimBlockDeclarations(&spec.Spec{Modules: []spec.Module{{Block: "block.no_such_block"}}}, boardNets); len(notes) == 0 || !strings.Contains(notes[0], "unavailable") {
		t.Fatalf("unknown block not reported: %v", notes)
	}
}

func TestPresimMissingDeclaredNetIsIgnoredWithLimitation(t *testing.T) {
	in := presimTestInput()
	in.Stackup = pcbStackupInfo{Order: []int{1, 2}, OrderKnown: true}
	cfg := defaultPcbPreSimConfig()
	cfg.NetDeclarations = map[string]pcbPreSimNetDecl{"TYPO_NET": {Type: "clock", MaxLengthMil: 100}}
	in.Config = cfg
	rep := buildPcbPreSimReport(in)
	if len(rep.Findings) != 0 {
		t.Fatalf("missing declared net must not produce findings: %+v", rep.Findings)
	}
	if !strings.Contains(strings.Join(rep.Limitations, " "), `netDeclarations["TYPO_NET"] net not present on board`) {
		t.Fatalf("missing declared net limitation absent: %v", rep.Limitations)
	}
}

func TestPcbCheckPreSimPouredFailureFallsBackWithLimitation(t *testing.T) {
	cfg := newClearanceCheckFixture(t, 20, func(results map[string]map[string]any) {
		results["pcb.layers.list"] = map[string]any{
			"copperLayerCount": 2,
			"layers": []any{
				map[string]any{"id": 1, "name": "TopLayer", "type": "SIGNAL"},
				map[string]any{"id": 2, "name": "BottomLayer", "type": "SIGNAL"},
			},
		}
		results["pcb.pour.list"] = map[string]any{"pours": []any{
			map[string]any{"primitiveId": "pg", "net": "GND", "layer": 2},
		}}
		// No `poured` array: materialized geometry unavailable -> fallback.
		results["pcb.poured.list"] = map[string]any{}
	})
	var out, stderr bytes.Buffer
	checkSpec := &spec.Spec{Modules: []spec.Module{{Block: "block.no_such_block"}}}
	if err := runPcbCheckWithOptions(cfg, "w1", 3, checkSpec, false, true, pcbCheckOptions{}, &out, &stderr); err != nil {
		t.Fatalf("fallback pcb check failed: %v", err)
	}
	var report pcbCheckReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.PreSim == nil {
		t.Fatal("preSim report missing")
	}
	lims := strings.Join(report.PreSim.Limitations, " ")
	if !strings.Contains(lims, "block.no_such_block") {
		t.Fatalf("lost block declaration limitation during fill read: %v", report.PreSim.Limitations)
	}
	if !strings.Contains(lims, "pcb.poured.list returned no poured array") || !strings.Contains(lims, "fell back to layer-presence") {
		t.Fatalf("fallback limitation missing: %v", report.PreSim.Limitations)
	}
	if len(report.PreSim.Findings) != 0 {
		t.Fatalf("2-layer adjacent GND pour should pass layer-presence fallback: %+v", report.PreSim.Findings)
	}
}

func TestPresimZeroFindingLimitationsAreCompactInText(t *testing.T) {
	rep := &pcbPreSimReport{
		Enabled:     true,
		Findings:    []pcbCheckFinding{},
		Limitations: []string{"pcb.report unavailable — fallback", "copper stackup order unavailable"},
	}
	var buf bytes.Buffer
	renderPcbPreSimReport(rep, &buf)
	out := buf.String()
	if strings.Contains(out, "  LIMIT ") {
		t.Fatalf("zero-finding text must not expand dynamic limitations:\n%s", out)
	}
	if !strings.Contains(out, "2 dynamic data limitation(s)") || !strings.Contains(out, "✓ no pre-sim heuristic risks found") {
		t.Fatalf("compact zero-finding summary missing:\n%s", out)
	}
	if len(rep.Limitations) != 2 {
		t.Fatal("renderer must not mutate report limitations")
	}
}

func TestPresimConfigParseValidation(t *testing.T) {
	cfg, err := parsePcbPreSimConfig([]byte(`{"disabledRules":["thermal-risk"],"maxDiffSkewMil":25,"includeNameHeuristics":true,"coverageStepMil":10,"minReferenceGapMil":150,"referenceModel":"adjacent-coplanar","coplanarMaxGapMil":15,"referenceNets":["AGND","GND"],"netReferenceDomains":{"SIG":["AGND"]}}`))
	if err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	if cfg.MaxDiffSkewMil != 25 || !cfg.IncludeNameHeuristics || len(cfg.DisabledRules) != 1 || cfg.DecapMaxMil != pcbDecapMaxMil || cfg.CoverageStepMil != 10 || cfg.MinReferenceGapMil != 150 ||
		cfg.ReferenceModel != "adjacent-coplanar" || cfg.CoplanarMaxGapMil != 15 || len(cfg.ReferenceNets) != 2 || len(cfg.NetReferenceDomains["SIG"]) != 1 {
		t.Fatalf("config not applied over defaults: %+v", cfg)
	}
	// coverageStepMil is a deprecated compatibility key: accepted for any numeric
	// value (including 0/negative) and ignored by exact geometry; defaults do not
	// carry it.
	if defaultPcbPreSimConfig().CoverageStepMil != 0 {
		t.Fatalf("deprecated coverageStepMil must not have a default")
	}
	for _, raw := range []string{`{"coverageStepMil":0}`, `{"coverageStepMil":-5}`} {
		if _, err := parsePcbPreSimConfig([]byte(raw)); err != nil {
			t.Errorf("deprecated coverageStepMil must be accepted and ignored (%s): %v", raw, err)
		}
	}
	for name, raw := range map[string]string{
		"unknown field":          `{"typoField":1}`,
		"unknown disabled rule":  `{"disabledRules":["via-density-risk"]}`,
		"non-positive":           `{"maxClockLengthMil":0}`,
		"negative gap":           `{"minReferenceGapMil":-1}`,
		"unknown referenceModel": `{"referenceModel":"mystery"}`,
		"zero coplanar gap":      `{"coplanarMaxGapMil":0}`,
		"empty referenceNets":    `{"referenceNets":[""]}`,
		"non-gnd referenceNets":  `{"referenceNets":["VCC"]}`,
		"empty net domain key":   `{"netReferenceDomains":{" ":["GND"]}}`,
		"empty net domain list":  `{"netReferenceDomains":{"SIG":[]}}`,
		"non-gnd net domain":     `{"netReferenceDomains":{"SIG":["VCC"]}}`,
		"trailing data":          `{} {}`,
	} {
		if _, err := parsePcbPreSimConfig([]byte(raw)); err == nil {
			t.Errorf("%s must be rejected", name)
		}
	}
}

func TestPresimIPC2221PerSideCopperThickness(t *testing.T) {
	build := func(outerOz, innerOz float64, layer int) map[string]any {
		in := presimTestInput()
		in.Stackup = pcbStackupInfo{Order: []int{1, 15, 16, 2}, OrderKnown: true}
		in.Pours = []pcbPourP{{ID: "pg", Net: "GND", Layer: 2}}
		in.Tracks = []pcbTrack{trk("rail", "RAIL_X", layer, 0, 0, 300, 0)}
		in.Tracks[0].Width = 10
		cfg := defaultPcbPreSimConfig()
		cfg.CurrentCopperThicknessOz = 1
		cfg.CurrentOuterCopperThicknessOz = outerOz
		cfg.CurrentInnerCopperThicknessOz = innerOz
		cfg.NetDeclarations = map[string]pcbPreSimNetDecl{"RAIL_X": {Type: "high_current", CurrentA: 2.0}}
		in.Config = cfg
		fs := presimFindingsByType(buildPcbPreSimReport(in).Findings, "thermal-risk")
		if len(fs) != 1 {
			t.Fatalf("expected one thermal finding, got %+v", fs)
		}
		return fs[0].Evidence
	}
	// 0.5oz outer doubles width vs 1oz (~61.5mil); 2oz inner halves (~40.0mil).
	ev := build(0.5, 2.0, 1)
	if ev["outerCopperThicknessOz"] != 0.5 || ev["innerCopperThicknessOz"] != 2.0 || ev["currentCopperThicknessOz"] != 1.0 {
		t.Fatalf("per-side thickness evidence wrong: %+v", ev)
	}
	if outer := ev["outerLayerRequiredWidthMil"].(float64); outer < 60.5 || outer > 62.5 {
		t.Fatalf("0.5oz outer IPC-2221 width = %.2f, want ~61.5", outer)
	}
	if inner := ev["innerLayerRequiredWidthMil"].(float64); inner < 39.0 || inner > 41.0 {
		t.Fatalf("2oz inner IPC-2221 width = %.2f, want ~40.0", inner)
	}
	// Inner layer must use the per-side inner thickness requirement.
	evInner := build(0.5, 2.0, 15)
	if evInner["requiredWidthMil"] != evInner["innerLayerRequiredWidthMil"] || evInner["narrowLayer"] != 15 {
		t.Fatalf("inner layer did not use per-side inner thickness: %+v", evInner)
	}
	// 0/omitted per-side fields inherit currentCopperThicknessOz.
	evInherit := build(0, 0, 1)
	if evInherit["outerCopperThicknessOz"] != 1.0 || evInherit["innerCopperThicknessOz"] != 1.0 {
		t.Fatalf("zero per-side thickness must inherit base: %+v", evInherit)
	}
	if _, err := parsePcbPreSimConfig([]byte(`{"currentOuterCopperThicknessOz":0.5,"currentInnerCopperThicknessOz":2}`)); err != nil {
		t.Fatalf("valid per-side thickness rejected: %v", err)
	}
	if _, err := parsePcbPreSimConfig([]byte(`{"currentInnerCopperThicknessOz":-1}`)); err == nil {
		t.Fatal("negative per-side copper thickness must be rejected")
	}
}

func TestPresimTextGroupsAndCompactsRepeatedMedium(t *testing.T) {
	rep := &pcbPreSimReport{
		Enabled: true,
		Findings: []pcbCheckFinding{
			{Type: "return-path-risk", Level: "INFO", Net: "N1", Confidence: "medium", Message: "gap one", Suggestion: "fix one", Evidence: map[string]any{"k": "m1"}, At: &pcbXY{X: 1, Y: 2}},
			{Type: "return-path-risk", Level: "INFO", Net: "N2", Confidence: "medium", Message: "gap two", Suggestion: "fix two", Evidence: map[string]any{"k": "m2"}, At: &pcbXY{X: 3, Y: 4}},
			{Type: "return-path-risk", Level: "INFO", Net: "H1", Confidence: "high", Source: "geometry", Message: "gap high", Suggestion: "fix high", Evidence: map[string]any{"k": "h"}},
		},
	}
	var buf bytes.Buffer
	renderPcbPreSimReport(rep, &buf)
	out := buf.String()
	for _, want := range []string{
		"return-path-risk / high: 1 hint(s)", "return-path-risk / medium: 2 hint(s)",
		"N1", "N2", "H1", "gap high", "fix high", "evidence:",
		"compact text for 2 repeated medium hint(s); full evidence + suggestions in JSON preSim.findings",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("grouped render missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "fix one") || strings.Contains(out, "k=m1") {
		t.Fatalf("compact repeated-medium group must omit per-hint suggestion/evidence:\n%s", out)
	}
	if strings.Count(out, "evidence:") != 1 {
		t.Fatalf("only the high group should expand evidence, got %d:\n%s", strings.Count(out, "evidence:"), out)
	}
	if len(rep.Findings) != 3 || rep.Findings[0].Net != "N1" || rep.Findings[1].Net != "N2" || rep.Findings[2].Net != "H1" {
		t.Fatalf("renderer must not mutate or reorder findings: %+v", rep.Findings)
	}
}

func TestPresimDisabledRulesAndReportShape(t *testing.T) {
	in := presimTestInput()
	in.Config.IncludeNameHeuristics = true
	in.Tracks = []pcbTrack{trk("x", "XTAL_CLK", 1, 0, 0, 900, 0)}
	in.Report.NetLengths["XTAL_CLK"] = 900
	cfg := defaultPcbPreSimConfig()
	cfg.IncludeNameHeuristics = true
	cfg.DisabledRules = []string{"critical-net-length"}
	in.Config = cfg
	rep := buildPcbPreSimReport(in)
	if len(rep.Findings) != 0 || rep.Summary.Total != 0 {
		t.Fatalf("disabled rule still produced findings: %+v", rep.Findings)
	}
	if len(rep.DisabledRules) != 1 || rep.DisabledRules[0] != "critical-net-length" {
		t.Fatalf("disabled rules not reported: %+v", rep.DisabledRules)
	}
	if !rep.Enabled {
		t.Fatal("preSim report must be enabled")
	}

	// Render shows separate advisory header, confidence, evidence and suggestion.
	cfg = defaultPcbPreSimConfig()
	cfg.IncludeNameHeuristics = true
	in.Config = cfg
	rep = buildPcbPreSimReport(in)
	var buf bytes.Buffer
	renderPcbCheckReport(pcbCheckReport{Summary: pcbCheckSummary{}, PreSim: rep}, &buf)
	out := buf.String()
	for _, want := range []string{"✓ no DFM issues found", "Pre-sim heuristic review", "criticalNetLength=1", "confidence", "evidence:", "suggestion:"} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered output missing %q:\n%s", want, out)
		}
	}
}

func TestPcbCheckPreSimSkipsUnneededOptionalRequests(t *testing.T) {
	var actions []string
	cfg2 := captureFixture(t, func(action string, response map[string]any) {
		actions = append(actions, action)
		switch action {
		case "pcb.layers.list":
			response["result"] = map[string]any{"copperLayerCount": 2, "layers": []any{
				map[string]any{"id": 1, "name": "TopLayer", "type": "SIGNAL"},
				map[string]any{"id": 2, "name": "BottomLayer", "type": "SIGNAL"},
			}}
		case "pcb.constraint.list":
			response["result"] = map[string]any{"differentialPairs": []any{}, "equalLengthGroups": []any{}}
		}
	})
	var out, stderr bytes.Buffer
	if err := runPcbCheckWithOptions(cfg2, "window", 3, nil, false, false, pcbCheckOptions{}, &out, &stderr); err != nil {
		t.Fatalf("default pcb check failed: %v", err)
	}
	for _, a := range actions {
		if a == "pcb.report" || a == "pcb.poured.list" {
			t.Fatalf("default high/medium pre-sim made unnecessary optional request %s (actions: %v)", a, actions)
		}
	}

	// With a declared constraint, pcb.report is requested (one call) even in
	// default mode; pcb.poured.list stays skipped without a GND pour boundary.
	actions = nil
	cfg3 := captureFixture(t, func(action string, response map[string]any) {
		actions = append(actions, action)
		switch action {
		case "pcb.layers.list":
			response["result"] = map[string]any{"copperLayerCount": 2, "layers": []any{
				map[string]any{"id": 1, "name": "TopLayer", "type": "SIGNAL"},
				map[string]any{"id": 2, "name": "BottomLayer", "type": "SIGNAL"},
			}}
		case "pcb.constraint.list":
			response["result"] = map[string]any{"differentialPairs": []any{map[string]any{
				"name": "usb", "positiveNet": "USB_DP", "negativeNet": "USB_DM",
			}}, "equalLengthGroups": []any{}}
		case "pcb.report":
			response["result"] = map[string]any{"nets": []any{}, "differentialPairs": []any{map[string]any{
				"name": "usb", "positiveNet": "USB_DP", "negativeNet": "USB_DM",
				"positiveLength": 1000, "negativeLength": 920, "skew": 80,
			}}, "equalLengthNetGroups": []any{}}
		}
	})
	out.Reset()
	stderr.Reset()
	if err := runPcbCheckWithOptions(cfg3, "window", 3, nil, false, false, pcbCheckOptions{}, &out, &stderr); err != nil {
		t.Fatalf("declared-constraint pcb check failed: %v", err)
	}
	reportCount := 0
	for _, a := range actions {
		if a == "pcb.report" {
			reportCount++
		}
		if a == "pcb.poured.list" {
			t.Fatalf("pcb.poured.list requested without GND pour boundary (actions: %v)", actions)
		}
	}
	if reportCount != 1 {
		t.Fatalf("declared constraints must trigger exactly one pcb.report call, got %d (actions: %v)", reportCount, actions)
	}
}

// End-to-end read-only fixture: --pre-sim is separate from DFM Summary/Passed,
// does not block --strict, and appears under JSON `preSim` + text section.
func TestPcbCheckPreSimFlagSeparateFromDFM(t *testing.T) {
	pad := func(id, number, net string, x, y float64) map[string]any {
		return map[string]any{"primitiveId": id, "padNumber": number, "net": net, "layer": 1, "x": x, "y": y, "shape": []any{"ELLIPSE", 10, 10}, "rotation": 0, "width": 10, "height": 10}
	}
	cfg := newClearanceCheckFixture(t, 20, func(results map[string]map[string]any) {
		comps := results["pcb.components.list"]["components"].([]any)
		comps = append(comps, map[string]any{
			"primitiveId": "x1", "designator": "X1", "name": "crystal", "layer": 1, "x": 450, "y": 500, "rotation": 0,
			"pads": []any{pad("xp1", "1", "XTAL_CLK", 0, 500), pad("xp2", "2", "XTAL_CLK", 900, 500)},
		})
		results["pcb.components.list"]["components"] = comps
		lines := results["pcb.line.list"]["lines"].([]any)
		lines = append(lines, map[string]any{"primitiveId": "clk", "net": "XTAL_CLK", "layer": 1, "startX": 0, "startY": 500, "endX": 900, "endY": 500, "lineWidth": 8})
		results["pcb.line.list"]["lines"] = lines
		results["pcb.layers.list"] = map[string]any{
			"copperLayerCount": 4,
			"layers": []any{
				map[string]any{"id": 1, "name": "TopLayer", "type": "SIGNAL"},
				map[string]any{"id": 15, "name": "Inner1", "type": "SIGNAL"},
				map[string]any{"id": 16, "name": "Inner2", "type": "SIGNAL"},
				map[string]any{"id": 2, "name": "BottomLayer", "type": "SIGNAL"},
			},
		}
		results["pcb.pour.list"] = map[string]any{"pours": []any{
			map[string]any{"primitiveId": "pg", "net": "GND", "layer": 15},
		}}
		results["pcb.poured.list"] = map[string]any{"available": true, "poured": []any{
			map[string]any{
				"primitiveId": "poured-gnd", "pourPrimitiveId": "pg", "net": "GND", "layer": 15,
				"fills": []any{map[string]any{
					"id": "fill-gnd", "fill": true,
					"source": pointsPolygonSource([][2]float64{{-100, -100}, {2000, -100}, {2000, 2000}, {-100, 2000}}),
				}},
			},
		}}
		results["pcb.constraint.list"] = map[string]any{"differentialPairs": []any{map[string]any{
			"name": "usb", "positiveNet": "USB_DP", "negativeNet": "USB_DM",
		}}}
		results["pcb.report"] = map[string]any{
			"nets": []any{map[string]any{"net": "XTAL_CLK", "length": 900}},
			"differentialPairs": []any{map[string]any{
				"name": "usb", "positiveNet": "USB_DP", "negativeNet": "USB_DM",
				"positiveLength": 1000, "negativeLength": 920, "skew": 80,
			}},
			"equalLengthNetGroups": []any{},
		}
	})
	var stdout, stderr bytes.Buffer
	// Default options: pre-sim ON, high/medium-confidence subset only.
	err := runPcbCheckWithOptions(cfg, "w1", 3, nil, true, true, pcbCheckOptions{}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("pre-sim hints must not block --strict: %v\nstderr=%s\nstdout=%s", err, stderr.String(), stdout.String())
	}
	var report pcbCheckReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("decode report: %v\n%s", err, stdout.String())
	}
	if report.Summary.Total != 0 || !report.Passed {
		t.Fatalf("pre-sim polluted DFM summary/passed: summary=%+v passed=%v preSim=%+v", report.Summary, report.Passed, report.PreSim)
	}
	if report.PreSim == nil || !report.PreSim.Enabled || len(report.PreSim.Findings) != 1 {
		t.Fatalf("default preSim must contain only the declared diff-pair finding: %+v", report.PreSim)
	}
	if report.PreSim.IncludeNameHeuristics {
		t.Fatal("default preSim must not include name heuristics")
	}
	found := report.PreSim.Findings[0]
	if found.Type != "critical-net-length" || found.Source != "declared" || found.Confidence != "high" {
		t.Fatalf("unexpected default preSim finding: %+v", found)
	}

	// --pre-sim-all adds the low-confidence clock name heuristic.
	stdout.Reset()
	stderr.Reset()
	if err := runPcbCheckWithOptions(cfg, "w1", 3, nil, true, true, pcbCheckOptions{PreSimAll: true}, &stdout, &stderr); err != nil {
		t.Fatalf("pre-sim-all failed: %v", err)
	}
	report = pcbCheckReport{}
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.PreSim == nil || !report.PreSim.IncludeNameHeuristics || len(report.PreSim.Findings) != 2 {
		t.Fatalf("pre-sim-all must include declared + clock low findings: %+v", report.PreSim)
	}
	hasClock := false
	for _, f := range report.PreSim.Findings {
		if f.Source == "name-heuristic" && f.Net == "XTAL_CLK" {
			hasClock = true
		}
	}
	if !hasClock {
		t.Fatalf("pre-sim-all missing clock heuristic: %+v", report.PreSim.Findings)
	}

	// --pre-sim=false disables the separate layer entirely.
	stdout.Reset()
	stderr.Reset()
	if err := runPcbCheckWithOptions(cfg, "w1", 3, nil, true, true, pcbCheckOptions{DisablePreSim: true}, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	report = pcbCheckReport{}
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.PreSim != nil {
		t.Fatalf("--pre-sim=false must omit preSim: %+v", report.PreSim)
	}

	// Text output: DFM clean + separate pre-sim section with suggestion.
	stdout.Reset()
	stderr.Reset()
	if err := runPcbCheckWithOptions(cfg, "w1", 3, nil, true, false, pcbCheckOptions{}, &stdout, &stderr); err != nil {
		t.Fatalf("text pre-sim failed: %v", err)
	}
	out := stdout.String()
	for _, want := range []string{"✓ no DFM issues found", "Pre-sim heuristic review", "suggestion:", "evidence:"} {
		if !strings.Contains(out, want) {
			t.Errorf("text output missing %q:\n%s", want, out)
		}
	}
}

func TestPresimGroundAliasesAreAdvisoryOnly(t *testing.T) {
	for _, net := range []string{"VSS", " avss ", "DVSS", "vssa", "VSSD"} {
		if !presimGroundNet(net) || isGndNetName(net) {
			t.Errorf("expected a pre-simulation-only alias: %q", net)
		}
	}
	for _, net := range []string{"VSS_SENSE", "NOTVSS", "DVSS2", "VSS_ENABLE"} {
		if presimReferenceNetAllowedList(net, nil) {
			t.Errorf("unrelated signal accepted as reference: %q", net)
		}
	}
	if _, err := parsePcbPreSimConfig([]byte(`{"referenceNets":["VSS_SENSE"]}`)); err == nil {
		t.Fatal("signal accepted as configured reference")
	}
	if !presimGroundNet("AGND") || !isGndNetName("AGND") {
		t.Fatal("existing GND classification changed")
	}
}

func TestPresimFetchUsesRoutedSignalsAndEffectiveDomains(t *testing.T) {
	in := presimTestInput()
	in.Stackup = pcbStackupInfo{Order: []int{1, 2}, OrderKnown: true}
	in.Pours = []pcbPourP{{Net: "AGND", Layer: 2}}
	in.Arcs = []pcbArc{{Net: "ADC_OUT", Layer: 1, X2: 200, ArcAngle: 180, Width: 5}}
	cfg := defaultPcbPreSimConfig()
	if !presimNeedsMaterializedGND(&in, cfg) {
		t.Error("arc-only signal requires fill geometry")
	}
	in.Arcs = nil
	in.Tracks = []pcbTrack{trk("sig", "ADC_OUT", 1, 0, 0, 500, 0)}
	cfg.ReferenceNets = []string{"GND"}
	cfg.NetReferenceDomains = map[string][]string{"ADC_*": {"AGND"}}
	if !presimNeedsMaterializedGND(&in, cfg) {
		t.Error("signal domain overrides global reference filter")
	}
	cfg.NetReferenceDomains["ADC_OUT"] = []string{"DGND"}
	if presimNeedsMaterializedGND(&in, cfg) {
		t.Error("exact reference domain excludes AGND")
	}
	in.Tracks = nil
	if presimNeedsMaterializedGND(&in, cfg) {
		t.Error("no routed signals")
	}
}
