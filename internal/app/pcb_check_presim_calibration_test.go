package app

// Real-board calibration for the pre-simulation layer.
//
// Fixtures live in testdata/presim-calibration/*.presim.json and point at an
// open-source board copper dump. Each fixture freezes the geometric baseline
// (net/layer/longest uncovered run) and carries a human-adjudication sidecar:
//   reviewStatus: provisional | pending-human | human-confirmed
//   verdict per finding: pending | true-positive | accepted-feature | false-positive
// A human-confirmed fixture requires a non-empty reviewer and no pending verdict.
//
// Adding another real board: drop its copper dump in a stable open location,
// add <name>.presim.json next to this testdata folder, run the test, and record
// the observed nets/runs plus human verdicts.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

const (
	presimCalibrationDir    = "testdata/presim-calibration"
	presimRealBoardPath     = "../../pkg/pcbsolve/testdata/public-board-easyduck/source.json"
	presimRealBoardBaseline = "easyduck.presim.json"
)

type presimCalFinding struct {
	Type               string  `json:"type,omitempty"` // default return-path-risk
	Classification     string  `json:"classification,omitempty"`
	MatchKey           string  `json:"matchKey,omitempty"`
	Net                string  `json:"net"`
	Layer              int     `json:"layer,omitempty"`
	MaxUncoveredRunMil float64 `json:"maxUncoveredRunMil,omitempty"`
	Confidence         string  `json:"confidence,omitempty"`
	Verdict            string  `json:"verdict"`
	Note               string  `json:"note,omitempty"`
}

type presimCalPair struct {
	PositiveNet string `json:"positiveNet"`
	NegativeNet string `json:"negativeNet"`
}

type presimCalExpectedExtension struct {
	Name     string   `json:"name"`
	Status   string   `json:"status"`
	Blockers []string `json:"blockers,omitempty"`
}

type presimCalFixture struct {
	Title                      string                            `json:"title"`
	Source                     string                            `json:"source"`
	Provenance                 string                            `json:"provenance"`
	ReviewStatus               string                            `json:"reviewStatus"`
	Reviewer                   string                            `json:"reviewer,omitempty"`
	ClearThresholdMil          float64                           `json:"clearThresholdMil,omitempty"`
	NegativeControlRemoveFills bool                              `json:"negativeControlRemoveFills,omitempty"`
	DeclaredPairs              []presimCalPair                   `json:"declaredPairs,omitempty"`
	ReferenceModel             string                            `json:"referenceModel,omitempty"`
	CoplanarMaxGapMil          float64                           `json:"coplanarMaxGapMil,omitempty"`
	ReferenceNets              []string                          `json:"referenceNets,omitempty"`
	NetReferenceDomains        map[string][]string               `json:"netReferenceDomains,omitempty"`
	Extensions                 pcbPreSimExtensionConfigs         `json:"extensions,omitempty"`
	MinGndBulkAreaMil2         float64                           `json:"minGndBulkAreaMil2,omitempty"`
	GndAreaSamplingGridMil     float64                           `json:"gndAreaSamplingGridMil,omitempty"`
	ThermalTargets             []pcbPreSimThermalTarget          `json:"thermalTargets,omitempty"`
	ViaDensityExemptRegions    []pcbPreSimViaDensityExemptRegion `json:"viaDensityExemptRegions,omitempty"`
	ExpectedExtensions         []presimCalExpectedExtension      `json:"expectedExtensions,omitempty"`
	Findings                   []presimCalFinding                `json:"findings"`
}

var presimCalFindingTypes = map[string]bool{
	"return-path-risk":    true,
	"critical-net-length": true,
	"via-density-risk":    true,
	"power-noise-risk":    true,
	"thermal-risk":        true,
}

func presimCalType(f presimCalFinding) string {
	if t := strings.TrimSpace(f.Type); t != "" {
		return t
	}
	return "return-path-risk"
}

func presimCalKey(typ, net string) string {
	return typ + "\x00" + strings.TrimSpace(net)
}

func loadPresimBoardDump(t testing.TB, path string) pcbPreSimInput {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read board dump %s: %v", path, err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse board dump %s: %v", path, err)
	}
	copper, ok := doc["copper"].(map[string]any)
	if !ok {
		t.Fatalf("%s has no copper object", path)
	}
	layersF, ok := asFloatOK(doc["copperLayers"])
	if !ok || layersF < 2 {
		t.Fatalf("%s copperLayers unavailable: %v", path, doc["copperLayers"])
	}
	layerCount := int(layersF)
	order := []int{1}
	for i := 0; i < layerCount-2; i++ {
		order = append(order, 15+i)
	}
	order = append(order, 2)

	in := pcbPreSimInput{
		Rules:                    defaultPcbRules(),
		Config:                   defaultPcbPreSimConfig(),
		DeclaredConstraintsKnown: true,
		PoursKnown:               true,
		Stackup:                  pcbStackupInfo{Order: order, OrderKnown: true},
		Report:                   pcbBoardReport{NetLengths: map[string]float64{}},
	}
	for _, rc := range mnavSlice(doc, "components") {
		cm, ok := rc.(map[string]any)
		if !ok {
			continue
		}
		designator := strings.TrimSpace(asString(cm["designator"]))
		for _, rp := range mnavSlice(cm, "pads") {
			pm, ok := rp.(map[string]any)
			if !ok {
				continue
			}
			x, _ := asFloatOK(pm["x"])
			y, _ := asFloatOK(pm["y"])
			layer, _ := asFloatOK(pm["layer"])
			w, _ := asFloatOK(pm["width"])
			h, _ := asFloatOK(pm["height"])
			rot, _ := asFloatOK(pm["rotation"])
			in.Pads = append(in.Pads, pcbPadP{
				ID: asString(pm["primitiveId"]), Designator: designator, Number: asString(pm["padNumber"]),
				Net: asString(pm["net"]), Layer: int(layer), X: x, Y: y, W: w, H: h, Rotation: rot,
			})
		}
	}
	for _, rt := range mnavSlice(copper, "lines") {
		tm, ok := rt.(map[string]any)
		if !ok {
			continue
		}
		layer, _ := asFloatOK(tm["layer"])
		x1, _ := asFloatOK(tm["startX"])
		y1, _ := asFloatOK(tm["startY"])
		x2, _ := asFloatOK(tm["endX"])
		y2, _ := asFloatOK(tm["endY"])
		width, _ := asFloatOK(tm["lineWidth"])
		in.Tracks = append(in.Tracks, pcbTrack{
			ID: asString(tm["primitiveId"]), Net: asString(tm["net"]), Layer: int(layer),
			X1: x1, Y1: y1, X2: x2, Y2: y2, Width: width,
		})
	}
	for _, ra := range mnavSlice(copper, "arcs") {
		am, ok := ra.(map[string]any)
		if !ok {
			continue
		}
		layer, _ := asFloatOK(am["layer"])
		x1, _ := asFloatOK(am["startX"])
		y1, _ := asFloatOK(am["startY"])
		x2, _ := asFloatOK(am["endX"])
		y2, _ := asFloatOK(am["endY"])
		width, _ := asFloatOK(am["lineWidth"])
		angle, _ := asFloatOK(am["arcAngle"])
		in.Arcs = append(in.Arcs, pcbArc{
			ID: asString(am["primitiveId"]), Net: asString(am["net"]), Layer: int(layer),
			X1: x1, Y1: y1, X2: x2, Y2: y2, Width: width, ArcAngle: angle,
		})
	}
	for _, rv := range mnavSlice(copper, "vias") {
		vm, ok := rv.(map[string]any)
		if !ok {
			continue
		}
		x, _ := asFloatOK(vm["x"])
		y, _ := asFloatOK(vm["y"])
		hole, _ := asFloatOK(vm["holeDiameter"])
		dia, _ := asFloatOK(vm["diameter"])
		in.Vias = append(in.Vias, pcbViaP{
			ID: asString(vm["primitiveId"]), Net: asString(vm["net"]), X: x, Y: y, Hole: hole, Dia: dia,
		})
	}
	for _, rp := range mnavSlice(copper, "pours") {
		pm, ok := rp.(map[string]any)
		if !ok {
			continue
		}
		layer, _ := asFloatOK(pm["layer"])
		in.Pours = append(in.Pours, pcbPourP{ID: asString(pm["primitiveId"]), Net: asString(pm["net"]), Layer: int(layer)})
	}
	poured, ok := copper["poured"].([]any)
	if !ok {
		t.Fatalf("%s has no materialized poured inventory", path)
	}
	fills, err := parsePresimGNDFills(poured)
	if err != nil {
		t.Fatalf("%s parse materialized GND fills: %v", path, err)
	}
	if len(fills) == 0 {
		t.Fatalf("%s materialized GND fills parsed empty", path)
	}
	in.GNDFills = fills
	in.PouredFillsKnown = true
	return in
}

func loadPresimRealBoardInput(t testing.TB) pcbPreSimInput {
	t.Helper()
	return loadPresimBoardDump(t, presimRealBoardPath)
}

func loadPresimCalibrationFixtures(t testing.TB) ([]string, []presimCalFixture) {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(presimCalibrationDir, "*.presim.json"))
	if err != nil {
		t.Fatalf("scan calibration fixtures: %v", err)
	}
	if len(paths) == 0 {
		t.Fatalf("%s has no *.presim.json fixture — calibration regression must not become a no-op", presimCalibrationDir)
	}
	sort.Strings(paths)
	var out []presimCalFixture
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read fixture %s: %v", p, err)
		}
		var fx presimCalFixture
		dec := json.NewDecoder(strings.NewReader(string(raw)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&fx); err != nil {
			t.Fatalf("parse fixture %s: %v", p, err)
		}
		if err := validatePresimCalFixture(p, fx); err != nil {
			t.Fatal(err)
		}
		out = append(out, fx)
	}
	return paths, out
}

// validatePresimCalFixture enforces the human-review sidecar contract before
// any fixture is treated as calibration evidence. A pending/provisional fixture
// may still contain pending verdicts, but every entry must be well-formed. A
// human-confirmed fixture is a signed claim: reviewer, non-pending verdicts and
// review notes are all mandatory, so an unsigned or half-signed sidecar cannot
// silently pass as human calibration.
func validatePresimCalFixture(path string, fx presimCalFixture) error {
	if strings.TrimSpace(fx.Title) == "" || strings.TrimSpace(fx.Source) == "" || strings.TrimSpace(fx.Provenance) == "" {
		return fmt.Errorf("%s must declare title, source and provenance", path)
	}
	switch fx.ReviewStatus {
	case "provisional", "pending-human", "human-confirmed":
	default:
		return fmt.Errorf("%s reviewStatus=%q (want provisional|pending-human|human-confirmed)", path, fx.ReviewStatus)
	}
	if fx.ClearThresholdMil < 0 {
		return fmt.Errorf("%s clearThresholdMil must be >= 0", path)
	}
	if len(fx.Findings) == 0 {
		return fmt.Errorf("%s has no findings to review", path)
	}
	if fx.ReviewStatus == "human-confirmed" && strings.TrimSpace(fx.Reviewer) == "" {
		return fmt.Errorf("%s human-confirmed fixture requires reviewer", path)
	}
	for _, p := range fx.DeclaredPairs {
		pos, neg := strings.TrimSpace(p.PositiveNet), strings.TrimSpace(p.NegativeNet)
		if pos == "" || neg == "" || pos == neg {
			return fmt.Errorf("%s declaredPairs entry invalid: %+v", path, p)
		}
	}
	cfg := defaultPcbPreSimConfig()
	if fx.ReferenceModel != "" {
		cfg.ReferenceModel = fx.ReferenceModel
	}
	if fx.CoplanarMaxGapMil != 0 {
		cfg.CoplanarMaxGapMil = fx.CoplanarMaxGapMil
	}
	cfg.ReferenceNets = fx.ReferenceNets
	cfg.NetReferenceDomains = fx.NetReferenceDomains
	cfg.Extensions = fx.Extensions
	if fx.MinGndBulkAreaMil2 != 0 {
		cfg.MinGndBulkAreaMil2 = fx.MinGndBulkAreaMil2
	}
	if fx.GndAreaSamplingGridMil != 0 {
		cfg.GndAreaSamplingGridMil = fx.GndAreaSamplingGridMil
	}
	cfg.ThermalTargets = fx.ThermalTargets
	cfg.ViaDensityExemptRegions = fx.ViaDensityExemptRegions
	if err := validatePcbPreSimConfig(cfg); err != nil {
		return fmt.Errorf("%s reference config: %w", path, err)
	}
	expectedExt := map[string]bool{}
	for _, ex := range fx.ExpectedExtensions {
		switch strings.TrimSpace(ex.Name) {
		case "critical-length-v2", "via-density", "power-noise-zone", "thermal-spread":
		default:
			return fmt.Errorf("%s expectedExtensions name %q invalid", path, ex.Name)
		}
		switch strings.TrimSpace(ex.Status) {
		case "ran", "not_applicable", "incomplete", "unsupported", "disabled":
		default:
			return fmt.Errorf("%s expectedExtensions[%s] status %q invalid", path, ex.Name, ex.Status)
		}
		if expectedExt[ex.Name] {
			return fmt.Errorf("%s duplicate expectedExtensions %s", path, ex.Name)
		}
		expectedExt[ex.Name] = true
	}
	seen := map[string]bool{}
	for _, f := range fx.Findings {
		typ := presimCalType(f)
		if !presimCalFindingTypes[typ] {
			return fmt.Errorf("%s finding %s type=%q invalid", path, f.Net, typ)
		}
		if strings.TrimSpace(f.Net) == "" && typ != "via-density-risk" {
			return fmt.Errorf("%s finding has empty net: %+v", path, f)
		}
		if typ == "return-path-risk" {
			if f.Layer <= 0 || f.MaxUncoveredRunMil <= 0 {
				return fmt.Errorf("%s return-path-risk finding %s has empty layer/run", path, f.Net)
			}
			key := presimCalKey(typ, f.Net)
			if seen[key] {
				return fmt.Errorf("%s duplicate finding net %s", path, f.Net)
			}
			seen[key] = true
		} else {
			if f.Layer != 0 || f.MaxUncoveredRunMil != 0 {
				return fmt.Errorf("%s non-return-path finding %s must not set layer/maxUncoveredRunMil", path, f.Net)
			}
			if typ == "via-density-risk" && strings.TrimSpace(f.Net) != "" {
				return fmt.Errorf("%s via-density-risk finding must leave net empty (use matchKey)", path)
			}
			if typ == "via-density-risk" && strings.TrimSpace(f.MatchKey) == "" {
				return fmt.Errorf("%s via-density-risk finding requires matchKey", path)
			}
		}
		switch f.Verdict {
		case "pending", "true-positive", "accepted-feature", "false-positive":
		default:
			return fmt.Errorf("%s finding %s verdict=%q invalid", path, f.Net, f.Verdict)
		}
		switch f.Confidence {
		case "high", "medium", "low":
		default:
			return fmt.Errorf("%s finding %s confidence=%q invalid (high|medium|low required)", path, f.Net, f.Confidence)
		}
		if strings.TrimSpace(f.Note) == "" {
			return fmt.Errorf("%s finding %s requires a review note", path, f.Net)
		}
		if fx.ReviewStatus == "human-confirmed" && f.Verdict == "pending" {
			return fmt.Errorf("%s human-confirmed fixture still has pending verdict for net %s", path, f.Net)
		}
	}
	return nil
}

func applyPresimCalFixtureConfig(in *pcbPreSimInput, fx presimCalFixture) {
	if fx.ReferenceModel != "" {
		in.Config.ReferenceModel = fx.ReferenceModel
	}
	if fx.CoplanarMaxGapMil != 0 {
		in.Config.CoplanarMaxGapMil = fx.CoplanarMaxGapMil
	}
	if len(fx.ReferenceNets) > 0 {
		in.Config.ReferenceNets = fx.ReferenceNets
	}
	if len(fx.NetReferenceDomains) > 0 {
		in.Config.NetReferenceDomains = fx.NetReferenceDomains
	}
	in.Config.Extensions = fx.Extensions
	if fx.MinGndBulkAreaMil2 != 0 {
		in.Config.MinGndBulkAreaMil2 = fx.MinGndBulkAreaMil2
	}
	if fx.GndAreaSamplingGridMil != 0 {
		in.Config.GndAreaSamplingGridMil = fx.GndAreaSamplingGridMil
	}
	if len(fx.ThermalTargets) > 0 {
		in.Config.ThermalTargets = fx.ThermalTargets
	}
	if len(fx.ViaDensityExemptRegions) > 0 {
		in.Config.ViaDensityExemptRegions = fx.ViaDensityExemptRegions
	}
	if len(fx.DeclaredPairs) > 0 {
		in.DeclaredConstraintsKnown = true
		in.DeclaredPairs = nil
		for _, p := range fx.DeclaredPairs {
			in.DeclaredPairs = append(in.DeclaredPairs, pcbDiffPair{Positive: p.PositiveNet, Negative: p.NegativeNet})
		}
	}
}

func presimCalFixtureSourcePath(fixturePath string, fx presimCalFixture) string {
	if filepath.IsAbs(fx.Source) {
		return fx.Source
	}
	return filepath.Join(filepath.Dir(fixturePath), fx.Source)
}

func TestPresimCalibrationFixtures(t *testing.T) {
	paths, fixtures := loadPresimCalibrationFixtures(t)
	for i, fx := range fixtures {
		fixturePath := paths[i]
		t.Run(fx.Title, func(t *testing.T) {
			in := loadPresimBoardDump(t, presimCalFixtureSourcePath(fixturePath, fx))
			applyPresimCalFixtureConfig(&in, fx)
			rep := buildPcbPreSimReport(in)
			for _, ex := range fx.ExpectedExtensions {
				var got *pcbPreSimExtensionStatus
				for i := range rep.Extensions {
					if rep.Extensions[i].Name == ex.Name {
						got = &rep.Extensions[i]
						break
					}
				}
				if got == nil {
					t.Fatalf("expected extension %s missing from preSim.extensions", ex.Name)
				}
				if got.Status != ex.Status {
					t.Fatalf("extension %s status drifted: got %s want %s", ex.Name, got.Status, ex.Status)
				}
				codes := map[string]bool{}
				for _, b := range got.Blockers {
					codes[b.Code] = true
				}
				for _, want := range ex.Blockers {
					if !codes[want] {
						t.Fatalf("extension %s missing blocker %s (got %+v)", ex.Name, want, got.Blockers)
					}
				}
			}
			expected := append([]presimCalFinding(nil), fx.Findings...)
			byKey := map[string][]int{}
			byMatchKey := map[string][]int{}
			for idx, f := range expected {
				key := presimCalKey(presimCalType(f), f.Net)
				byKey[key] = append(byKey[key], idx)
				if mk := strings.TrimSpace(f.MatchKey); mk != "" {
					byMatchKey[mk] = append(byMatchKey[mk], idx)
				}
			}
			used := make([]bool, len(expected))
			if rep.Summary.Total != len(expected) {
				for _, f := range rep.Findings {
					t.Logf("finding %s net=%s confidence=%s evidence=%v", f.Type, f.Net, f.Confidence, f.Evidence)
				}
				t.Fatalf("baseline drifted: got %d findings, fixture expects %d", rep.Summary.Total, len(expected))
			}
			if len(rep.Limitations) != 0 {
				t.Fatalf("calibration fixture should exercise complete geometry without fallback limitations: %v", rep.Limitations)
			}
			obsClass := func(f pcbCheckFinding) string {
				if s, ok := f.Evidence["classification"].(string); ok {
					return s
				}
				return ""
			}
			for _, f := range rep.Findings {
				key := presimCalKey(f.Type, f.Net)
				obsCls := obsClass(f)
				obsMatchKey, _ := f.Evidence["matchKey"].(string)
				chosen := -1
				pick := func(candidates []int) int {
					for _, idx := range candidates {
						if used[idx] {
							continue
						}
						w := expected[idx]
						if wc := strings.TrimSpace(w.Classification); wc != "" && wc != obsCls {
							continue
						}
						return idx
					}
					return -1
				}
				if obsMatchKey != "" {
					chosen = pick(byMatchKey[obsMatchKey])
				}
				if chosen < 0 {
					chosen = pick(byKey[key])
				}
				if chosen < 0 {
					t.Fatalf("unexpected finding type=%s net=%q class=%q (fixture baseline has no matching entry): %+v", f.Type, f.Net, obsCls, f)
				}
				used[chosen] = true
				w := expected[chosen]
				typ := presimCalType(w)
				if w.Confidence != "" && f.Confidence != w.Confidence {
					t.Fatalf("%s %s confidence drifted: got %s want %s", typ, f.Net, f.Confidence, w.Confidence)
				}
				if typ == "return-path-risk" {
					if f.Source != "geometry" || f.Evidence["coverageSource"] != "materialized-fill-polygons+plane-layers" {
						t.Fatalf("finding lost geometry provenance: %+v", f)
					}
					run, _ := f.Evidence["maxUncoveredRunMil"].(float64)
					if f.Evidence["gapLayer"] != w.Layer || run < w.MaxUncoveredRunMil-1 || run > w.MaxUncoveredRunMil+1 {
						t.Fatalf("net %s calibrated gap drifted: layer=%v run=%.2f want layer %d run ~%.2f", f.Net, f.Evidence["gapLayer"], run, w.Layer, w.MaxUncoveredRunMil)
					}
				} else if f.Source == "" {
					t.Fatalf("non-return-path finding %s %s missing source: %+v", typ, f.Net, f)
				}
			}
			for idx, w := range expected {
				if !used[idx] {
					t.Fatalf("baseline finding %s net %s missing from observed findings", presimCalType(w), w.Net)
				}
			}
			if fx.ClearThresholdMil > 0 {
				cal := in
				cfg := in.Config
				cfg.MinReferenceGapMil = fx.ClearThresholdMil
				cal.Config = cfg
				quiet := buildPcbPreSimReport(cal)
				for _, f := range quiet.Findings {
					if f.Type == "return-path-risk" {
						t.Fatalf("minReferenceGapMil=%v should clear return-path baseline, got %+v", fx.ClearThresholdMil, f)
					}
				}
			}
			if fx.NegativeControlRemoveFills {
				broken := in
				broken.GNDFills = []pcbCopperArea{}
				brokenRep := buildPcbPreSimReport(broken)
				baselineNets := map[string]bool{}
				baseRP := 0
				for _, w := range expected {
					if presimCalType(w) == "return-path-risk" {
						baseRP++
						baselineNets[strings.TrimSpace(w.Net)] = true
					}
				}
				brokenRP := 0
				added := false
				for _, f := range brokenRep.Findings {
					if f.Type != "return-path-risk" {
						continue
					}
					brokenRP++
					if !baselineNets[f.Net] {
						added = true
					}
				}
				if brokenRP <= baseRP {
					t.Fatalf("negative control (remove all GND fills) must add return-path findings: baseline=%d broken=%d", baseRP, brokenRP)
				}
				if !added {
					t.Fatal("negative control did not flag any previously clean net")
				}
			}
			if fx.ReviewStatus != "human-confirmed" {
				t.Logf("HUMAN REVIEW PENDING: fixture %s reviewStatus=%s reviewer=%q (verdicts remain pending until a human signs the sidecar)", fixturePath, fx.ReviewStatus, fx.Reviewer)
			}
		})
	}
}

// BenchmarkPresimReferenceModes measures the three reference models on every
// calibration board with copper source dumps checked into the repository. It
// covers both small 2-layer boards and the larger 4-layer AFE/arc boards
// without depending on machine-local D-drive artifacts.
func BenchmarkPresimReferenceModes(b *testing.B) {
	paths, fixtures := loadPresimCalibrationFixtures(b)
	type benchBoard struct {
		name    string
		source  string
		fixture presimCalFixture
		base    bool
	}
	var boards []benchBoard
	indexBySource := map[string]int{}
	for i, fx := range fixtures {
		source := filepath.Clean(presimCalFixtureSourcePath(paths[i], fx))
		name := strings.TrimSuffix(filepath.Base(paths[i]), ".presim.json")
		isBase := fx.ReferenceModel == "" && fx.CoplanarMaxGapMil == 0 && len(fx.ReferenceNets) == 0 && len(fx.NetReferenceDomains) == 0
		if idx, ok := indexBySource[source]; ok {
			if isBase && !boards[idx].base {
				boards[idx].name = name
				boards[idx].fixture = fx
				boards[idx].base = true
			}
			continue
		}
		indexBySource[source] = len(boards)
		boards = append(boards, benchBoard{name: name, source: source, fixture: fx, base: isBase})
	}
	for _, board := range boards {
		base := loadPresimBoardDump(b, board.source)
		applyPresimCalFixtureConfig(&base, board.fixture)
		for _, mode := range []string{"adjacent", "adjacent-coplanar", "nearest-plane"} {
			b.Run(board.name+"/"+mode, func(b *testing.B) {
				config := base.Config
				config.ReferenceModel = mode
				in := base
				in.Config = config
				b.ReportAllocs()
				b.ResetTimer()
				for n := 0; n < b.N; n++ {
					_ = buildPcbPreSimReport(in)
				}
			})
		}
	}
}

func TestPresimReviewSidecarValidation(t *testing.T) {
	validFinding := func() presimCalFinding {
		return presimCalFinding{Net: "SIG", Layer: 1, MaxUncoveredRunMil: 200, Confidence: "high", Verdict: "pending", Note: "review context"}
	}
	validFixture := func() presimCalFixture {
		return presimCalFixture{
			Title: "board", Source: "source.json", Provenance: "test", ReviewStatus: "pending-human",
			Findings: []presimCalFinding{validFinding()},
		}
	}
	if err := validatePresimCalFixture("pending.presim.json", validFixture()); err != nil {
		t.Fatalf("valid pending-human fixture rejected: %v", err)
	}
	signed := validFixture()
	signed.ReviewStatus = "human-confirmed"
	signed.Reviewer = "reviewer-name"
	signed.Findings[0].Verdict = "true-positive"
	if err := validatePresimCalFixture("signed.presim.json", signed); err != nil {
		t.Fatalf("valid signed fixture rejected: %v", err)
	}
	cases := []struct {
		name string
		edit func(*presimCalFixture)
		want string
	}{
		{"missing reviewer", func(f *presimCalFixture) {
			f.ReviewStatus = "human-confirmed"
			f.Reviewer = "  "
			f.Findings[0].Verdict = "true-positive"
		}, "requires reviewer"},
		{"pending verdict", func(f *presimCalFixture) { f.ReviewStatus = "human-confirmed"; f.Reviewer = "r" }, "still has pending verdict"},
		{"missing note", func(f *presimCalFixture) { f.Findings[0].Note = " " }, "requires a review note"},
		{"missing confidence", func(f *presimCalFixture) { f.Findings[0].Confidence = "" }, "confidence"},
		{"bad verdict", func(f *presimCalFixture) { f.Findings[0].Verdict = "maybe" }, "verdict"},
		{"bad status", func(f *presimCalFixture) { f.ReviewStatus = "signed" }, "reviewStatus"},
		{"duplicate net", func(f *presimCalFixture) { f.Findings = append(f.Findings, f.Findings[0]) }, "duplicate finding net"},
		{"empty findings", func(f *presimCalFixture) { f.Findings = nil }, "no findings"},
		{"empty provenance", func(f *presimCalFixture) { f.Provenance = "" }, "title, source and provenance"},
		{"unknown finding type", func(f *presimCalFixture) { f.Findings[0].Type = "mystery-risk" }, "type"},
		{"non-return with geometry", func(f *presimCalFixture) {
			f.Findings = append(f.Findings, presimCalFinding{Type: "critical-net-length", Net: "SIG2", Layer: 1, Confidence: "medium", Verdict: "pending", Note: "n"})
		}, "non-return-path"},
		{"invalid declared pair", func(f *presimCalFixture) { f.DeclaredPairs = []presimCalPair{{PositiveNet: "A", NegativeNet: "A"}} }, "declaredPairs"},
		{"invalid referenceModel", func(f *presimCalFixture) { f.ReferenceModel = "mystery" }, "referenceModel"},
		{"negative coplanar gap", func(f *presimCalFixture) { f.CoplanarMaxGapMil = -1 }, "coplanarMaxGapMil"},
		{"invalid referenceNets", func(f *presimCalFixture) { f.ReferenceNets = []string{"VCC"} }, "GND-like"},
		{"invalid netReferenceDomains", func(f *presimCalFixture) { f.NetReferenceDomains = map[string][]string{"SIG": {}} }, "at least one"},
	}
	// Multiple finding types and multiple findings for the same net are allowed.
	multi := validFixture()
	multi.DeclaredPairs = []presimCalPair{{PositiveNet: "DP", NegativeNet: "DN"}}
	multi.Findings = append(multi.Findings, presimCalFinding{
		Type: "critical-net-length", Classification: "declared-diff-pair", Net: "SIG",
		Confidence: "medium", Verdict: "pending", Note: "same net, different rule type",
	})
	if err := validatePresimCalFixture("multi.presim.json", multi); err != nil {
		t.Fatalf("valid multi-type fixture rejected: %v", err)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx := validFixture()
			tc.edit(&fx)
			err := validatePresimCalFixture("case.presim.json", fx)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want error containing %q, got %v", tc.want, err)
			}
		})
	}
}

// BenchmarkPresimRealBoardCoverage guards runtime on a real 2-layer board with
// materialized pour polygons (exact interval-intersection coverage).
func BenchmarkPresimRealBoardCoverage(b *testing.B) {
	in := loadPresimRealBoardInput(b)
	baselineCount := len(mustReadCalFixtureCount(b, presimRealBoardBaseline))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rep := buildPcbPreSimReport(in)
		if rep.Summary.Total != baselineCount {
			b.Fatalf("calibrated baseline drifted: %d findings", rep.Summary.Total)
		}
	}
}

func mustReadCalFixtureCount(t testing.TB, name string) []presimCalFinding {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(presimCalibrationDir, name))
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	var fx presimCalFixture
	if err := json.Unmarshal(raw, &fx); err != nil {
		t.Fatalf("parse %s: %v", name, err)
	}
	if len(fx.Findings) == 0 {
		t.Fatalf("%s has no findings", name)
	}
	return fx.Findings
}
