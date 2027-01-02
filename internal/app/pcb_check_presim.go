package app

// pcb_check_presim.go — pre-simulation heuristic review layer (P0/P1/P2).
//
// Default ON for `pcb check` in its high/medium-confidence subset (declared
// constraints + geometry). It is a separate advisory report (`report.preSim` in
// JSON), never part of the DFM findings summary, never affects `passed` and
// never blocks `--strict`. Low-confidence name heuristics require --pre-sim-all
// or config includeNameHeuristics:true; --pre-sim=false disables the layer.
//
// Design constraints:
//   - Reuse existing data/rules: per-net length, diff-pair skew and equal-length
//     spread come from `pcb.report`; return-via distance stays owned by
//     `return-via-far`; decap distance, power-not-poured and width-under-spec
//     already gate under DFM. The optional report request is skipped unless
//     declared constraints or name heuristics actually need it.
//   - Separate declared intent from name guesses: every finding carries source
//     (declared|geometry|name-heuristic), confidence (high|medium|low) and
//     quantified evidence. Declared `netDeclarations` (high_current /
//     analog_sensitive / clock / single_high_speed / diff_pair) upgrade the
//     matching checks from name-heuristic(low) to declared(high/medium) and
//     enter the default subset. `trackWidthMil`/`maxLengthMil` override budgets;
//     `maxVias:0` is an explicit no-transition budget; `diff_pair.pairWith`
//     declares pair membership; `high_current.currentA` without trackWidthMil
//     derives required width via IPC-2221 (config copper thickness/temp rise).
//   - Reference continuity uses exact line/polygon interval intersection for
//     materialized pour fill polygons (`pcb.poured.list`, fetched only when GND
//     pour boundaries exist). Coverage samples 5 copper-width offsets (center,
//     ±width/4, ±width/2); a span is covered when the centerline AND at least
//     3 of the 5 offsets are covered, avoiding boundary-overhang false gaps
//     while not crediting tracks on narrow strips. Straight tracks and
//     connector-flattened arc polylines are covered. Uncovered runs merge
//     through a per-net/per-layer geometric graph with 0.05mil endpoint
//     snapping, T-junction splits and longest-path traversal across branches
//     (tree diameter; small cyclic components bounded). Known GND PLANE layers
//     are assumed continuous (negative-plane voids not sampled). Only
//     immediately adjacent copper layers are used as references (same-layer
//     coplanar GND fill is not a reference); blind PLANE is degraded per layer.
//     A gap is reported when the contiguous uncovered run reaches
//     minReferenceGapMil (default 100mil). When materialized fills are
//     unavailable it falls back to stackup-order + layer-presence with a
//     dynamic limitation. Large fills use an edge-grid + winding index.
//     `coverageStepMil` is accepted only as a deprecated compatibility key and
//     ignored.
//   - Deliberately NOT judged here: via-density clusters, via stitching / layer
//     spans (`pcb.via.list` carries no layer span; `return-via-far` covers
//     via-to-ground-via distance), and power-device copper-area/thermal-via
//     sufficiency (deferred until a trustworthy current/thermal model exists).
//
// Rules in this layer:
//   critical-net-length  declared diff-pair skew/length, equal-length spread,
//                         declared clock/high-speed nets, low-confidence
//                         clock/high-speed name heuristics
//   return-path-risk     materialized GND fill coverage (or layer-presence
//                         fallback) per stackup order
//   power-noise-risk     analog rail decap distance/missing cap/length/width/pour
//   thermal-risk         high-current rail with no pour/plane and narrow copper
//                         (declared current/width upgrades name heuristic)

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"regexp"
	"sort"
	"strings"

	"github.com/zhoushoujianwork/easyeda-agent/internal/blocks"
	"github.com/zhoushoujianwork/easyeda-agent/internal/spec"
)

const (
	pcbPresimClockMaxLengthMilDefault      = 800.0
	pcbPresimHighSpeedMaxLengthMilDefault  = 1500.0
	pcbPresimDiffMaxLengthMilDefault       = 2000.0
	pcbPresimDiffSkewMaxMilDefault         = 50.0
	pcbPresimEqualSpreadMaxMilDefault      = 50.0
	pcbPresimMaxLayerTransitionsDefault    = 2
	pcbPresimAnalogRailMaxLengthMilDefault = 1000.0
	pcbPresimHighCurrentWidthScaleDefault  = 1.5
	pcbPresimThermalNarrowMinLenDefault    = 100.0
	pcbPresimMinReferenceGapMilDefault     = 100.0
	pcbPresimReferenceModelDefault         = "adjacent"
	pcbPresimCoplanarMaxGapMilDefault      = 20.0
	pcbPresimCopperThicknessOzDefault      = 1.0
	pcbPresimMaxTempRiseCDefault           = 10.0
	pcbPresimCopperMilPerOz                = 1.378 // 1 oz copper ≈ 35 µm ≈ 1.378 mil
)

// pcbPreSimNetDecl is a declared net property (from --pre-sim-config
// `netDeclarations` or derived from block signals). Type mirrors the supported
// block signal vocabulary; currentA, trackWidthMil, maxLengthMil, maxVias and
// pairWith are optional declared design inputs. For high_current without an
// explicit trackWidthMil, currentA derives the required width via IPC-2221
// using the config copper thickness and max temperature rise. diff_pair with
// pairWith declares explicit pair membership without needing pcb.constraint.list.
type pcbPreSimNetDecl struct {
	Type          string  `json:"type,omitempty"` // analog_sensitive | high_current | clock | single_high_speed | diff_pair; empty only with noiseSource:true
	CurrentA      float64 `json:"currentA,omitempty"`
	TrackWidthMil float64 `json:"trackWidthMil,omitempty"`
	MaxLengthMil  float64 `json:"maxLengthMil,omitempty"`
	MaxVias       *int    `json:"maxVias,omitempty"`  // nil = unset; pointer to 0 = no layer transitions allowed
	PairWith      string  `json:"pairWith,omitempty"` // explicit diff_pair partner (diff_pair declarations only)
	// Extension fields (M0 schema only; consumed by critical-length-v2,
	// power-noise-zone and thermal-spread in later milestones).
	NoiseSource          bool    `json:"noiseSource,omitempty"`
	MaxStubMil           float64 `json:"maxStubMil,omitempty"`
	MinLengthMil         float64 `json:"minLengthMil,omitempty"`
	MaxDelayPs           float64 `json:"maxDelayPs,omitempty"`
	MaxSkewPs            float64 `json:"maxSkewPs,omitempty"`
	KeepoutMil           float64 `json:"keepoutMil,omitempty"`
	MaxExposedRunMil     float64 `json:"maxExposedRunMil,omitempty"`
	MinCopperAreaMil2    float64 `json:"minCopperAreaMil2,omitempty"`
	MinThermalVias       int     `json:"minThermalVias,omitempty"`
	MinViasPerTransition int     `json:"minViasPerTransition,omitempty"`
	ViaCurrentCapacityA  float64 `json:"viaCurrentCapacityA,omitempty"`
}

var presimAllowedDeclTypes = map[string]bool{
	"analog_sensitive":  true,
	"high_current":      true,
	"clock":             true,
	"single_high_speed": true,
	"diff_pair":         true,
}

// pcbCheckOptions are the optional switches for `pcb check`. The zero value
// runs the pre-simulation layer in its default high/medium-confidence mode.
type pcbCheckOptions struct {
	DisablePreSim       bool
	PreSimAll           bool
	PreSimConfig        pcbPreSimConfig
	DrcEvidencePath     string
	RoutingEvidencePath string
	// capture, when set by runPcbCheckWithOptions, observes every live read so
	// mixed-document responses can be detected before a risk grade is issued.
	capture *pcbCaptureEvidence
}

// pcbPreSimConfig is the overrideable configuration (`--pre-sim-config <json>`).
// Zero-valued fields fall back to defaults; parsed configs must be positive.
type pcbPreSimConfig struct {
	DisabledRules                 []string                    `json:"disabledRules,omitempty"`
	IncludeNameHeuristics         bool                        `json:"includeNameHeuristics,omitempty"`
	NetDeclarations               map[string]pcbPreSimNetDecl `json:"netDeclarations,omitempty"`
	MaxClockLengthMil             float64                     `json:"maxClockLengthMil,omitempty"`
	MaxHighSpeedLengthMil         float64                     `json:"maxHighSpeedLengthMil,omitempty"`
	MaxDiffLengthMil              float64                     `json:"maxDiffLengthMil,omitempty"`
	MaxDiffSkewMil                float64                     `json:"maxDiffSkewMil,omitempty"`
	MaxEqualLengthSpreadMil       float64                     `json:"maxEqualLengthSpreadMil,omitempty"`
	MaxLayerTransitions           int                         `json:"maxLayerTransitions,omitempty"`
	DecapMaxMil                   float64                     `json:"decapMaxMil,omitempty"`
	AnalogRailMaxLengthMil        float64                     `json:"analogRailMaxLengthMil,omitempty"`
	HighCurrentWidthScale         float64                     `json:"highCurrentWidthScale,omitempty"`
	ThermalMinNarrowLengthMil     float64                     `json:"thermalMinNarrowLengthMil,omitempty"`
	CoverageStepMil               float64                     `json:"coverageStepMil,omitempty"` // deprecated compatibility sink: parsed and ignored
	MinReferenceGapMil            float64                     `json:"minReferenceGapMil,omitempty"`
	CurrentCopperThicknessOz      float64                     `json:"currentCopperThicknessOz,omitempty"`      // base copper thickness for both sides
	CurrentOuterCopperThicknessOz float64                     `json:"currentOuterCopperThicknessOz,omitempty"` // 0 = inherit currentCopperThicknessOz
	CurrentInnerCopperThicknessOz float64                     `json:"currentInnerCopperThicknessOz,omitempty"` // 0 = inherit currentCopperThicknessOz
	CurrentMaxTempRiseC           float64                     `json:"currentMaxTempRiseC,omitempty"`
	ReferenceModel                string                      `json:"referenceModel,omitempty"` // adjacent | adjacent-coplanar | nearest-plane (through-void)
	CoplanarMaxGapMil             float64                     `json:"coplanarMaxGapMil,omitempty"`
	ReferenceNets                 []string                    `json:"referenceNets,omitempty"`       // empty = any GND-like net (including VSS aliases)
	NetReferenceDomains           map[string][]string         `json:"netReferenceDomains,omitempty"` // signal net or * wildcard pattern -> allowed GND-like reference nets
	// M0 extension framework: per-extension switches/thresholds, shared
	// GND-bulk thresholds, and concrete pad/region target declarations.
	Extensions              pcbPreSimExtensionConfigs         `json:"extensions,omitempty"`
	MinGndBulkAreaMil2      float64                           `json:"minGndBulkAreaMil2,omitempty"`
	GndAreaSamplingGridMil  float64                           `json:"gndAreaSamplingGridMil,omitempty"`
	ThermalTargets          []pcbPreSimThermalTarget          `json:"thermalTargets,omitempty"`
	ViaDensityExemptRegions []pcbPreSimViaDensityExemptRegion `json:"viaDensityExemptRegions,omitempty"`
}

var presimKnownRules = map[string]bool{
	"critical-net-length": true,
	"return-path-risk":    true,
	"power-noise-risk":    true,
	"thermal-risk":        true,
}

func defaultPcbPreSimConfig() pcbPreSimConfig {
	return pcbPreSimConfig{
		MaxClockLengthMil:         pcbPresimClockMaxLengthMilDefault,
		MaxHighSpeedLengthMil:     pcbPresimHighSpeedMaxLengthMilDefault,
		MaxDiffLengthMil:          pcbPresimDiffMaxLengthMilDefault,
		MaxDiffSkewMil:            pcbPresimDiffSkewMaxMilDefault,
		MaxEqualLengthSpreadMil:   pcbPresimEqualSpreadMaxMilDefault,
		MaxLayerTransitions:       pcbPresimMaxLayerTransitionsDefault,
		DecapMaxMil:               pcbDecapMaxMil,
		AnalogRailMaxLengthMil:    pcbPresimAnalogRailMaxLengthMilDefault,
		HighCurrentWidthScale:     pcbPresimHighCurrentWidthScaleDefault,
		ThermalMinNarrowLengthMil: pcbPresimThermalNarrowMinLenDefault,
		MinReferenceGapMil:        pcbPresimMinReferenceGapMilDefault,
		CurrentCopperThicknessOz:  pcbPresimCopperThicknessOzDefault,
		CurrentMaxTempRiseC:       pcbPresimMaxTempRiseCDefault,
		ReferenceModel:            pcbPresimReferenceModelDefault,
		CoplanarMaxGapMil:         pcbPresimCoplanarMaxGapMilDefault,
		MinGndBulkAreaMil2:        pcbPresimProvisionalMinGndBulkAreaMil2,
		GndAreaSamplingGridMil:    pcbPresimProvisionalGndAreaGridMil,
	}
}

func (c pcbPreSimConfig) withDefaults() pcbPreSimConfig {
	d := defaultPcbPreSimConfig()
	if c.MaxClockLengthMil <= 0 {
		c.MaxClockLengthMil = d.MaxClockLengthMil
	}
	if c.MaxHighSpeedLengthMil <= 0 {
		c.MaxHighSpeedLengthMil = d.MaxHighSpeedLengthMil
	}
	if c.MaxDiffLengthMil <= 0 {
		c.MaxDiffLengthMil = d.MaxDiffLengthMil
	}
	if c.MaxDiffSkewMil <= 0 {
		c.MaxDiffSkewMil = d.MaxDiffSkewMil
	}
	if c.MaxEqualLengthSpreadMil <= 0 {
		c.MaxEqualLengthSpreadMil = d.MaxEqualLengthSpreadMil
	}
	if c.MaxLayerTransitions <= 0 {
		c.MaxLayerTransitions = d.MaxLayerTransitions
	}
	if c.DecapMaxMil <= 0 {
		c.DecapMaxMil = d.DecapMaxMil
	}
	if c.AnalogRailMaxLengthMil <= 0 {
		c.AnalogRailMaxLengthMil = d.AnalogRailMaxLengthMil
	}
	if c.HighCurrentWidthScale <= 0 {
		c.HighCurrentWidthScale = d.HighCurrentWidthScale
	}
	if c.ThermalMinNarrowLengthMil <= 0 {
		c.ThermalMinNarrowLengthMil = d.ThermalMinNarrowLengthMil
	}
	if c.MinReferenceGapMil <= 0 {
		c.MinReferenceGapMil = d.MinReferenceGapMil
	}
	if c.CurrentCopperThicknessOz <= 0 {
		c.CurrentCopperThicknessOz = d.CurrentCopperThicknessOz
	}
	if c.CurrentMaxTempRiseC <= 0 {
		c.CurrentMaxTempRiseC = d.CurrentMaxTempRiseC
	}
	c.ReferenceModel = strings.ToLower(strings.TrimSpace(c.ReferenceModel))
	if c.ReferenceModel == "" {
		c.ReferenceModel = d.ReferenceModel
	}
	if c.CoplanarMaxGapMil <= 0 {
		c.CoplanarMaxGapMil = d.CoplanarMaxGapMil
	}
	if c.MinGndBulkAreaMil2 <= 0 {
		c.MinGndBulkAreaMil2 = d.MinGndBulkAreaMil2
	}
	if c.GndAreaSamplingGridMil <= 0 {
		c.GndAreaSamplingGridMil = d.GndAreaSamplingGridMil
	}
	if len(c.ReferenceNets) > 0 {
		c.ReferenceNets = presimNormalizeReferenceNets(c.ReferenceNets)
	}
	if len(c.NetReferenceDomains) > 0 {
		normalized := make(map[string][]string, len(c.NetReferenceDomains))
		for k, v := range c.NetReferenceDomains {
			k = strings.TrimSpace(k)
			if k == "" {
				continue
			}
			normalized[k] = presimNormalizeReferenceNets(v)
		}
		c.NetReferenceDomains = normalized
	}
	if len(c.NetDeclarations) > 0 {
		normalized := make(map[string]pcbPreSimNetDecl, len(c.NetDeclarations))
		for k, v := range c.NetDeclarations {
			v.PairWith = strings.TrimSpace(v.PairWith)
			normalized[strings.TrimSpace(k)] = v
		}
		c.NetDeclarations = normalized
	}
	return c
}

// VSS 别名仅用于预仿真参考面分析，不能改变布线、铺铜或 DFM 的地网判定。
func presimGroundNet(net string) bool {
	switch strings.ToUpper(strings.TrimSpace(net)) {
	case "VSS", "AVSS", "DVSS", "VSSA", "VSSD":
		return true
	}
	return isGndNetName(net)
}

func presimNormalizeReferenceNets(nets []string) []string {
	out := make([]string, 0, len(nets))
	seen := map[string]bool{}
	for _, n := range nets {
		n = strings.TrimSpace(n)
		if n == "" || seen[strings.ToLower(n)] {
			continue
		}
		seen[strings.ToLower(n)] = true
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

func validatePcbPreSimConfig(c pcbPreSimConfig) error {
	positive := map[string]float64{
		"maxClockLengthMil":         c.MaxClockLengthMil,
		"maxHighSpeedLengthMil":     c.MaxHighSpeedLengthMil,
		"maxDiffLengthMil":          c.MaxDiffLengthMil,
		"maxDiffSkewMil":            c.MaxDiffSkewMil,
		"maxEqualLengthSpreadMil":   c.MaxEqualLengthSpreadMil,
		"decapMaxMil":               c.DecapMaxMil,
		"analogRailMaxLengthMil":    c.AnalogRailMaxLengthMil,
		"highCurrentWidthScale":     c.HighCurrentWidthScale,
		"thermalMinNarrowLengthMil": c.ThermalMinNarrowLengthMil,
		"minReferenceGapMil":        c.MinReferenceGapMil,
		"currentCopperThicknessOz":  c.CurrentCopperThicknessOz,
		"currentMaxTempRiseC":       c.CurrentMaxTempRiseC,
		"coplanarMaxGapMil":         c.CoplanarMaxGapMil,
		"minGndBulkAreaMil2":        c.MinGndBulkAreaMil2,
		"gndAreaSamplingGridMil":    c.GndAreaSamplingGridMil,
	}
	keys := make([]string, 0, len(positive))
	for k := range positive {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if positive[k] <= 0 {
			return fmt.Errorf("%s must be > 0", k)
		}
	}
	if c.MaxLayerTransitions <= 0 {
		return fmt.Errorf("maxLayerTransitions must be > 0")
	}
	if c.CurrentOuterCopperThicknessOz < 0 {
		return fmt.Errorf("currentOuterCopperThicknessOz must be >= 0 (0 inherits currentCopperThicknessOz)")
	}
	if c.CurrentInnerCopperThicknessOz < 0 {
		return fmt.Errorf("currentInnerCopperThicknessOz must be >= 0 (0 inherits currentCopperThicknessOz)")
	}
	switch c.ReferenceModel {
	case "adjacent", "adjacent-coplanar", "nearest-plane":
	default:
		return fmt.Errorf("referenceModel %q is unknown (known: adjacent, adjacent-coplanar, nearest-plane)", c.ReferenceModel)
	}
	for _, n := range c.ReferenceNets {
		n = strings.TrimSpace(n)
		if n == "" {
			return fmt.Errorf("referenceNets contains an empty net name")
		}
		if !presimGroundNet(n) {
			return fmt.Errorf("referenceNets entry %q must be a GND-like net", n)
		}
	}
	for net, refs := range c.NetReferenceDomains {
		if strings.TrimSpace(net) == "" {
			return fmt.Errorf("netReferenceDomains contains an empty net name")
		}
		if len(refs) == 0 {
			return fmt.Errorf("netReferenceDomains[%q] must list at least one GND-like reference net", net)
		}
		for _, r := range refs {
			r = strings.TrimSpace(r)
			if r == "" {
				return fmt.Errorf("netReferenceDomains[%q] contains an empty reference net", net)
			}
			if !presimGroundNet(r) {
				return fmt.Errorf("netReferenceDomains[%q] entry %q must be a GND-like net", net, r)
			}
		}
	}
	for _, r := range c.DisabledRules {
		if !presimKnownRules[strings.TrimSpace(r)] {
			return fmt.Errorf("unknown disabled rule %q (known: critical-net-length, return-path-risk, power-noise-risk, thermal-risk)", r)
		}
	}
	declNets := make([]string, 0, len(c.NetDeclarations))
	for net := range c.NetDeclarations {
		declNets = append(declNets, net)
	}
	sort.Strings(declNets)
	for _, net := range declNets {
		d := c.NetDeclarations[net]
		if strings.TrimSpace(net) == "" {
			return fmt.Errorf("netDeclarations contains an empty net name")
		}
		if d.Type == "" {
			if !d.NoiseSource {
				return fmt.Errorf("netDeclarations[%q].type is required unless noiseSource is true", net)
			}
		} else if !presimAllowedDeclTypes[d.Type] {
			return fmt.Errorf("netDeclarations[%q].type %q is unknown (known: analog_sensitive, high_current, clock, single_high_speed, diff_pair)", net, d.Type)
		}
		if d.CurrentA < 0 || d.TrackWidthMil < 0 || d.MaxLengthMil < 0 || (d.MaxVias != nil && *d.MaxVias < 0) {
			return fmt.Errorf("netDeclarations[%q] numeric values must be >= 0", net)
		}
		if d.MaxStubMil < 0 || d.MinLengthMil < 0 || d.MaxDelayPs < 0 || d.MaxSkewPs < 0 ||
			d.KeepoutMil < 0 || d.MaxExposedRunMil < 0 || d.MinCopperAreaMil2 < 0 ||
			d.MinThermalVias < 0 || d.MinViasPerTransition < 0 || d.ViaCurrentCapacityA < 0 {
			return fmt.Errorf("netDeclarations[%q] extension values must be >= 0", net)
		}
		if err := validatePresimDeclFields(net, d); err != nil {
			return err
		}
		if strings.TrimSpace(d.PairWith) != "" {
			if d.Type != "diff_pair" {
				return fmt.Errorf("netDeclarations[%q].pairWith requires type diff_pair", net)
			}
			if strings.TrimSpace(d.PairWith) == strings.TrimSpace(net) {
				return fmt.Errorf("netDeclarations[%q].pairWith must reference another net", net)
			}
		}
	}
	if err := validatePresimExtensionConfigs(c.Extensions); err != nil {
		return err
	}
	if err := validatePresimThermalTargets(c.ThermalTargets); err != nil {
		return err
	}
	if err := validatePresimViaDensityExemptRegions(c.ViaDensityExemptRegions); err != nil {
		return err
	}
	return nil
}

// parsePcbPreSimConfig parses a JSON config over the defaults; unknown fields are
// rejected so a typo cannot silently fall back to defaults.
func parsePcbPreSimConfig(raw []byte) (pcbPreSimConfig, error) {
	cfg := defaultPcbPreSimConfig()
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		return pcbPreSimConfig{}, err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return pcbPreSimConfig{}, fmt.Errorf("trailing data after JSON config")
	}
	if err := validatePcbPreSimConfig(cfg); err != nil {
		return pcbPreSimConfig{}, err
	}
	return cfg, nil
}

func presimRuleEnabled(cfg pcbPreSimConfig, typ string) bool {
	for _, d := range cfg.DisabledRules {
		if strings.TrimSpace(d) == typ {
			return false
		}
	}
	return true
}

// ── data structures / fetching ──────────────────────────────────────────────

type pcbReportDiffPair struct {
	Name            string
	PositiveNet     string
	NegativeNet     string
	PositiveLength  *float64
	NegativeLength  *float64
	Skew            *float64
	SkewUnavailable string
}

type pcbReportEqualGroup struct {
	Name    string
	Members []string
	Spread  *float64
}

type pcbBoardReport struct {
	Available   bool
	NetLengths  map[string]float64
	DiffPairs   []pcbReportDiffPair
	EqualGroups []pcbReportEqualGroup
	Limitations []string
}

func fetchPcbBoardReport(cfg *appConfig, window string) pcbBoardReport {
	out := pcbBoardReport{NetLengths: map[string]float64{}}
	res, err := requestAction(cfg, "pcb.report", window, nil)
	if err != nil {
		out.Limitations = append(out.Limitations, "pcb.report unavailable: "+err.Error()+" — net lengths / diff-pair skew fall back to summed track lengths")
		return out
	}
	out.Available = true
	ptrFloat := func(m map[string]any, key string) *float64 {
		if v, ok := asFloatOK(m[key]); ok {
			f := v
			return &f
		}
		return nil
	}
	for _, field := range []string{"netsError", "differentialPairsError", "equalLengthNetGroupsError"} {
		if s, _ := res.Result[field].(string); strings.TrimSpace(s) != "" {
			out.Limitations = append(out.Limitations, fmt.Sprintf("pcb.report %s: %s", field, s))
		}
	}
	for _, it := range mnavSlice(res.Result, "nets") {
		m, ok := it.(map[string]any)
		if !ok {
			continue
		}
		net, _ := m["net"].(string)
		net = strings.TrimSpace(net)
		if net == "" {
			continue
		}
		if l, ok := asFloatOK(m["length"]); ok {
			out.NetLengths[net] = l
		}
	}
	for _, it := range mnavSlice(res.Result, "differentialPairs") {
		m, ok := it.(map[string]any)
		if !ok {
			continue
		}
		pos, _ := m["positiveNet"].(string)
		neg, _ := m["negativeNet"].(string)
		pos, neg = strings.TrimSpace(pos), strings.TrimSpace(neg)
		if pos == "" || neg == "" || pos == neg {
			continue
		}
		name, _ := m["name"].(string)
		unavail, _ := m["skewUnavailable"].(string)
		out.DiffPairs = append(out.DiffPairs, pcbReportDiffPair{
			Name:            name,
			PositiveNet:     pos,
			NegativeNet:     neg,
			PositiveLength:  ptrFloat(m, "positiveLength"),
			NegativeLength:  ptrFloat(m, "negativeLength"),
			Skew:            ptrFloat(m, "skew"),
			SkewUnavailable: unavail,
		})
	}
	for _, it := range mnavSlice(res.Result, "equalLengthNetGroups") {
		m, ok := it.(map[string]any)
		if !ok {
			continue
		}
		name, _ := m["name"].(string)
		var members []string
		for _, mi := range mnavSlice(m, "members") {
			mm, ok := mi.(map[string]any)
			if !ok {
				continue
			}
			if n, _ := mm["net"].(string); strings.TrimSpace(n) != "" {
				members = append(members, strings.TrimSpace(n))
			}
		}
		out.EqualGroups = append(out.EqualGroups, pcbReportEqualGroup{
			Name:    name,
			Members: members,
			Spread:  ptrFloat(m, "spread"),
		})
	}
	return out
}

type pcbDeclaredConstraints struct {
	DiffPairs   []pcbDiffPair
	EqualGroups []pcbEqualLengthGroup
}

// fetchPcbDeclaredConstraints reads both declared constraint families in one
// pcb.constraint.list call, so pre-sim can decide whether pcb.report is needed
// without a second constraint read.
func fetchPcbDeclaredConstraints(cfg *appConfig, window string) (pcbDeclaredConstraints, error) {
	res, err := requestAction(cfg, "pcb.constraint.list", window, nil)
	if err != nil {
		return pcbDeclaredConstraints{}, err
	}
	var out pcbDeclaredConstraints
	for _, it := range mnavSlice(res.Result, "differentialPairs") {
		m, ok := it.(map[string]any)
		if !ok {
			continue
		}
		p, _ := m["positiveNet"].(string)
		n, _ := m["negativeNet"].(string)
		p, n = strings.TrimSpace(p), strings.TrimSpace(n)
		if p != "" && n != "" && p != n {
			out.DiffPairs = append(out.DiffPairs, pcbDiffPair{Positive: p, Negative: n})
		}
	}
	for _, it := range mnavSlice(res.Result, "equalLengthGroups") {
		m, ok := it.(map[string]any)
		if !ok {
			continue
		}
		name, _ := m["name"].(string)
		var nets []string
		for _, rn := range mnavSlice(m, "nets") {
			if s, ok := rn.(string); ok && strings.TrimSpace(s) != "" {
				nets = append(nets, strings.TrimSpace(s))
			}
		}
		if strings.TrimSpace(name) != "" || len(nets) > 0 {
			out.EqualGroups = append(out.EqualGroups, pcbEqualLengthGroup{Name: strings.TrimSpace(name), Nets: nets})
		}
	}
	return out, nil
}

// parsePresimGNDFills parses materialized `pcb.poured.list` output into filled
// GND copper areas (filled complex polygons only; stroked thermal spokes are
// not reference plane area). The action also emits attribution fields; missing
// attribution or invalid filled geometry is an error so callers can fall back
// explicitly instead of guessing.
func parsePresimGNDFills(pouredRaw []any) ([]pcbCopperArea, error) {
	var out []pcbCopperArea
	for i, raw := range pouredRaw {
		m, ok := raw.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("materialized poured[%d] is not an object", i)
		}
		id := strings.TrimSpace(asString(m["primitiveId"]))
		if id == "" {
			return nil, fmt.Errorf("materialized poured[%d] primitiveId is unknown", i)
		}
		layerN, ok := asFloatOK(m["layer"])
		if !ok || layerN != math.Trunc(layerN) || !netPathCopperLayer(int(layerN)) {
			return nil, fmt.Errorf("materialized poured %s layer is unknown/unsupported", id)
		}
		net := strings.TrimSpace(asString(m["net"]))
		if net == "" {
			return nil, fmt.Errorf("materialized poured %s net is unknown", id)
		}
		fills, ok := m["fills"].([]any)
		if !ok {
			return nil, fmt.Errorf("materialized poured %s fills are unknown", id)
		}
		if !presimGroundNet(net) {
			continue
		}
		for j, rawFill := range fills {
			fill, ok := rawFill.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("materialized poured %s fill[%d] is not an object", id, j)
			}
			filled, ok := fill["fill"].(bool)
			if !ok {
				return nil, fmt.Errorf("materialized poured %s fill[%d] solid/stroke state is unavailable", id, j)
			}
			if !filled {
				continue // thermal spoke stroke, not a reference plane area
			}
			fillID := strings.TrimSpace(asString(fill["id"]))
			if fillID == "" {
				fillID = fmt.Sprintf("%s:%d", id, j)
			}
			contours, err := polygonSourceContours(fill["source"])
			if err != nil {
				return nil, fmt.Errorf("materialized poured %s fill %s geometry is unknown: %w", id, fillID, err)
			}
			out = append(out, pcbCopperArea{ID: fillID, Kind: "materialized poured copper", Net: net, Layer: int(layerN), Contours: contours})
		}
	}
	return out, nil
}

// fetchPcbPouredGNDFills reads materialized fills for GND reference coverage.
// ok=false means unavailable/invalid geometry (caller falls back + records the
// returned limitation); an empty known list is ok=true.
func fetchPcbPouredGNDFills(cfg *appConfig, window string) (areas []pcbCopperArea, ok bool, limitations []string) {
	res, err := requestAction(cfg, "pcb.poured.list", window, nil)
	if err != nil {
		return nil, false, []string{"pcb.poured.list unavailable: " + err.Error() + " — reference-layer check fell back to layer-presence heuristic"}
	}
	rawPoured, present := res.Result["poured"].([]any)
	if !present {
		return nil, false, []string{"pcb.poured.list returned no poured array — reference-layer check fell back to layer-presence heuristic"}
	}
	areas, err = parsePresimGNDFills(rawPoured)
	if err != nil {
		return nil, false, []string{"materialized GND fill geometry unusable: " + err.Error() + " — reference-layer check fell back to layer-presence heuristic"}
	}
	return areas, true, nil
}

// presimReferenceNetAllowedList applies the optional referenceNets filter:
// omitted filter keeps the legacy GND-like net-name match; configured names are
// matched case-insensitively against exact net names.
func presimReferenceNetAllowedList(net string, allowed []string) bool {
	net = strings.TrimSpace(net)
	if net == "" {
		return false
	}
	if len(allowed) == 0 {
		return presimGroundNet(net)
	}
	for _, r := range allowed {
		if strings.EqualFold(strings.TrimSpace(r), net) {
			return true
		}
	}
	return false
}

// presimNetPatternMatch matches a net name against a case-insensitive '*'
// wildcard pattern (e.g. "EL_CH*"); without '*' it is an exact match.
func presimNetPatternMatch(pattern, net string) bool {
	pattern = strings.ToLower(strings.TrimSpace(pattern))
	net = strings.ToLower(strings.TrimSpace(net))
	if pattern == "" || net == "" {
		return false
	}
	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return pattern == net
	}
	if !strings.HasPrefix(net, parts[0]) {
		return false
	}
	rest := net[len(parts[0]):]
	for i := 1; i < len(parts); i++ {
		part := parts[i]
		if i == len(parts)-1 {
			return strings.HasSuffix(rest, part)
		}
		idx := strings.Index(rest, part)
		if idx < 0 {
			return false
		}
		rest = rest[idx+len(part):]
	}
	return true
}

func presimDomainPatternMoreSpecific(a, b string) bool {
	literal := func(s string) int { return len(strings.ReplaceAll(strings.ToLower(strings.TrimSpace(s)), "*", "")) }
	if la, lb := literal(a), literal(b); la != lb {
		return la > lb
	}
	sa, sb := strings.ToLower(strings.TrimSpace(a)), strings.ToLower(strings.TrimSpace(b))
	if sa != sb {
		return sa < sb
	}
	return a < b
}

// presimEffectiveReferenceNets resolves the reference net domain for one
// signal net: exact netReferenceDomains entries override wildcard patterns;
// among matching wildcard patterns the most-specific (longest literal part)
// wins, then lexicographically. Per-net domains override global referenceNets,
// and omitting both keeps the legacy any-GND-like net match.
func presimEffectiveReferenceNets(signalNet string, cfg pcbPreSimConfig) (allowed []string, scope, domainKey string) {
	signalNet = strings.TrimSpace(signalNet)
	if len(cfg.NetReferenceDomains) > 0 && signalNet != "" {
		if v, ok := cfg.NetReferenceDomains[signalNet]; ok && len(v) > 0 {
			return v, "net-domain", signalNet
		}
		bestKey := ""
		var bestRefs []string
		for k, v := range cfg.NetReferenceDomains {
			if len(v) == 0 {
				continue
			}
			k = strings.TrimSpace(k)
			if k == "" {
				continue
			}
			if strings.Contains(k, "*") {
				if !presimNetPatternMatch(k, signalNet) {
					continue
				}
				if bestKey == "" || presimDomainPatternMoreSpecific(k, bestKey) {
					bestKey, bestRefs = k, v
				}
				continue
			}
			if strings.EqualFold(k, signalNet) {
				return v, "net-domain", k
			}
		}
		if len(bestRefs) > 0 {
			return bestRefs, "net-domain", bestKey
		}
	}
	if len(cfg.ReferenceNets) > 0 {
		return cfg.ReferenceNets, "global-filter", ""
	}
	return nil, "all-gnd-like", ""
}

// 决定是否采集实铺区时，与逐网覆盖率分析使用同一套参考域规则。
// 仅含弧线的信号也需要实铺区。内电层本身无需向宿主请求填充多边形。
func presimNeedsMaterializedGND(in *pcbPreSimInput, cfg pcbPreSimConfig) bool {
	if !in.PoursKnown || !in.Stackup.OrderKnown || len(in.Pours) == 0 {
		return false
	}
	pours := make(map[string]bool)
	for _, p := range in.Pours {
		if presimGroundNet(p.Net) {
			pours[strings.ToLower(strings.TrimSpace(p.Net))] = true
		}
	}
	if len(pours) == 0 {
		return false
	}
	seen := make(map[string]bool)
	needs := func(net string) bool {
		net = strings.TrimSpace(net)
		if seen[net] {
			return false
		}
		seen[net] = true
		if !presimIsSignalNet(net) {
			return false
		}
		refs, _, _ := presimEffectiveReferenceNets(net, cfg)
		if len(refs) == 0 {
			return true
		}
		for _, ref := range refs {
			if pours[strings.ToLower(strings.TrimSpace(ref))] {
				return true
			}
		}
		return false
	}
	for _, t := range in.Tracks {
		if needs(t.Net) {
			return true
		}
	}
	for _, a := range in.Arcs {
		if needs(a.Net) {
			return true
		}
	}
	return false
}

func presimHasKnownReferencePlane(planes []pcbPlaneLayer) bool {
	for _, pl := range planes {
		for _, n := range pl.Nets {
			if presimGroundNet(n) {
				return true
			}
		}
	}
	return false
}

// presimBoardNetSet is the board's known net inventory from placed pads, tracks
// and vias (plus copper arcs, used to validate net declarations and reference
// domains; a typo or arc-only net must not silently no-op or be ignored).
func presimBoardNetSet(pads []pcbPadP, tracks []pcbTrack, arcs []pcbArc, vias []pcbViaP) map[string]bool {
	out := map[string]bool{}
	for _, p := range pads {
		if n := strings.TrimSpace(p.Net); n != "" {
			out[n] = true
		}
	}
	for _, t := range tracks {
		if n := strings.TrimSpace(t.Net); n != "" {
			out[n] = true
		}
	}
	for _, a := range arcs {
		if n := strings.TrimSpace(a.Net); n != "" {
			out[n] = true
		}
	}
	for _, v := range vias {
		if n := strings.TrimSpace(v.Net); n != "" {
			out[n] = true
		}
	}
	return out
}

func presimBoardNetPresent(boardNets map[string]bool, name string) bool {
	name = strings.TrimSpace(name)
	if name == "" {
		return false
	}
	if boardNets[name] {
		return true
	}
	for n := range boardNets {
		if strings.EqualFold(n, name) {
			return true
		}
	}
	return false
}

func presimBoardNetsMatchPattern(boardNets map[string]bool, pattern string) bool {
	for n := range boardNets {
		if presimNetPatternMatch(pattern, n) {
			return true
		}
	}
	return false
}

// presimBlockDeclarations derives net declarations from the spec's block-backed
// modules (block signals map). Only mapped signal types whose net names exist
// on the board are applied; unmatched names and conflicts are reported as
// limitations instead of silently ignored.
func presimBlockDeclarations(s0 *spec.Spec, boardNets map[string]bool) (map[string]pcbPreSimNetDecl, []string) {
	decls, notes, _ := presimBlockDeclarationsDetailed(s0, boardNets)
	return decls, notes
}

func presimBlockDeclarationsDetailed(s0 *spec.Spec, boardNets map[string]bool) (map[string]pcbPreSimNetDecl, []string, []riskBlocker) {
	if s0 == nil || len(s0.Modules) == 0 {
		return nil, nil, nil
	}
	out := map[string]pcbPreSimNetDecl{}
	var notes []string
	var blockers []riskBlocker
	seenBlocks := map[string]bool{}
	for _, m := range s0.Modules {
		blockID := strings.TrimSpace(m.Block)
		if blockID == "" || seenBlocks[blockID] {
			continue
		}
		seenBlocks[blockID] = true
		blk, ok, err := blocks.Get(blockID)
		if err != nil || !ok {
			msg := fmt.Sprintf("spec block %q unavailable — block signal declarations not applied", blockID)
			notes = append(notes, msg)
			blockers = append(blockers, riskBlocker{Code: riskBlockerPresimSpecDeclarationsUnavailable, Message: msg})
			continue
		}
		var doc struct {
			Signals map[string]json.RawMessage `json:"signals"`
		}
		if err := json.Unmarshal(blk.Raw, &doc); err != nil {
			msg := fmt.Sprintf("spec block %s signals unreadable: %v", blockID, err)
			notes = append(notes, msg)
			blockers = append(blockers, riskBlocker{Code: riskBlockerPresimSpecDeclarationsUnavailable, Message: msg})
			continue
		}
		names := make([]string, 0, len(doc.Signals))
		for name := range doc.Signals {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, sigName := range names {
			if sigName == "_doc" {
				continue
			}
			var rec struct {
				Nets          []string `json:"nets"`
				Type          string   `json:"type"`
				TrackWidthMil float64  `json:"track_width_mil"`
				MaxVia        *int     `json:"max_via"`
			}
			if err := json.Unmarshal(doc.Signals[sigName], &rec); err != nil {
				msg := fmt.Sprintf("spec block %s signal %s unreadable: %v", blockID, sigName, err)
				notes = append(notes, msg)
				blockers = append(blockers, riskBlocker{Code: riskBlockerPresimSpecDeclarationsUnavailable, Message: msg})
				continue
			}
			typ := strings.TrimSpace(rec.Type)
			if !presimAllowedDeclTypes[typ] {
				continue // types without a pre-sim consumer (power/rf/analog/...)
			}
			var missing []string
			for _, rawNet := range rec.Nets {
				net := strings.TrimSpace(rawNet)
				if net == "" || strings.ContainsAny(net, " \t()（）") {
					continue // descriptive text, not a net name
				}
				if !boardNets[net] {
					missing = append(missing, net)
					continue
				}
				decl := pcbPreSimNetDecl{Type: typ, TrackWidthMil: rec.TrackWidthMil}
				if rec.MaxVia != nil {
					decl.MaxVias = rec.MaxVia
				}
				if existing, exists := out[net]; exists {
					if existing.Type != decl.Type {
						notes = append(notes, fmt.Sprintf("block declarations conflict for net %s (%s vs %s) — first kept", net, existing.Type, decl.Type))
						continue
					}
					if existing.TrackWidthMil <= 0 && decl.TrackWidthMil > 0 {
						existing.TrackWidthMil = decl.TrackWidthMil
					}
					if existing.MaxVias == nil && decl.MaxVias != nil {
						existing.MaxVias = decl.MaxVias
					}
					out[net] = existing
				} else {
					out[net] = decl
				}
			}
			if len(missing) > 0 {
				notes = append(notes, fmt.Sprintf("block %s signal %s nets not present on board (not applied): %s", blockID, sigName, strings.Join(uniqueStrings(missing), ",")))
			}
		}
	}
	if len(out) == 0 {
		out = nil
	}
	return out, uniqueStrings(notes), normalizeRiskBlockers(blockers)
}

func mergePresimDeclarations(derived, explicit map[string]pcbPreSimNetDecl) map[string]pcbPreSimNetDecl {
	if len(derived) == 0 && len(explicit) == 0 {
		return nil
	}
	out := make(map[string]pcbPreSimNetDecl, len(derived)+len(explicit))
	for net, d := range derived {
		out[net] = d
	}
	for net, d := range explicit {
		if base, ok := derived[net]; ok && strings.TrimSpace(d.Type) == "" && d.NoiseSource {
			// A role-only noiseSource declaration supplements the block-derived
			// primary type instead of erasing it.
			if d.MaxVias == nil {
				d.MaxVias = base.MaxVias
			}
			if d.TrackWidthMil == 0 {
				d.TrackWidthMil = base.TrackWidthMil
			}
			d.Type = base.Type
		}
		out[net] = d // explicit config otherwise overrides a block-derived declaration
	}
	return out
}

func presimDeclarationsNeedReport(cfg pcbPreSimConfig) bool {
	for _, d := range cfg.NetDeclarations {
		switch d.Type {
		case "clock", "single_high_speed", "diff_pair":
			return true
		case "analog_sensitive":
			if d.MaxLengthMil > 0 {
				return true
			}
		}
	}
	return false
}

type pcbStackupInfo struct {
	Order       []int // copper layer ids top → bottom
	OrderKnown  bool
	Planes      []pcbPlaneLayer
	Limitations []string
}

// fetchPcbStackupInfo reads `pcb.layers.list` once for copper stackup order and
// inner PLANE layers. Order is derived from the declared copperLayerCount using
// EasyEDA's documented ids (TOP=1, inner=15.., BOTTOM=2) and verified against the
// layer list; when that proof is missing OrderKnown=false (never guessed).
func fetchPcbStackupInfo(cfg *appConfig, window string) (pcbStackupInfo, error) {
	res, err := requestAction(cfg, "pcb.layers.list", window, nil)
	if err != nil {
		return pcbStackupInfo{}, err
	}
	var info pcbStackupInfo
	layerIDs := map[int]bool{}
	for _, rl := range mnavSlice(res.Result, "layers") {
		lm, ok := rl.(map[string]any)
		if !ok {
			continue
		}
		idf, idOK := asFloatOK(lm["id"])
		typ, _ := lm["type"].(string)
		name, _ := lm["name"].(string)
		if idOK {
			layerIDs[int(idf)] = true
		}
		if typ == "PLANE" {
			info.Planes = append(info.Planes, pcbPlaneLayer{Layer: int(idf), Name: name})
		}
	}
	countF, countOK := asFloatOK(res.Result["copperLayerCount"])
	count := int(countF)
	if !countOK || count < 2 {
		info.Limitations = append(info.Limitations, "copperLayerCount unavailable — reference-layer continuity not judged")
		return info, nil
	}
	order := []int{1}
	for i := 0; i < count-2; i++ {
		order = append(order, 15+i)
	}
	order = append(order, 2)
	if len(layerIDs) == 0 {
		info.Limitations = append(info.Limitations, "pcb.layers.list returned no layer entries — copper stackup order unverified")
		return info, nil
	}
	for _, id := range order {
		if !layerIDs[id] {
			info.Limitations = append(info.Limitations, fmt.Sprintf("copper layer id %d missing from pcb.layers.list — stackup order unverified", id))
			return info, nil
		}
	}
	info.Order = order
	info.OrderKnown = true
	return info, nil
}

// pcbEqualLengthGroup is a declared equal-length net group from
// pcb.constraint.list (measured spread comes from pcb.report).
type pcbEqualLengthGroup struct {
	Name string
	Nets []string
}

// pcbPreSimInput is the pure-core input; live fields are filled by
// gatherPcbCheckReportWithOptions.
type pcbPreSimInput struct {
	Pads                     []pcbPadP
	Tracks                   []pcbTrack
	Arcs                     []pcbArc
	Vias                     []pcbViaP
	Rules                    pcbRules
	DeclaredPairs            []pcbDiffPair
	ExplicitPairs            []pcbDiffPair // diff_pair pairWith declarations resolved from config
	DeclaredEqualGroups      []pcbEqualLengthGroup
	DeclaredConstraintsKnown bool
	Report                   pcbBoardReport
	Stackup                  pcbStackupInfo
	Pours                    []pcbPourP
	Planes                   []pcbPlaneLayer
	PoursKnown               bool
	GNDFills                 []pcbCopperArea
	PouredFillsKnown         bool
	InputLimitations         []string
	InputBlockers            []riskBlocker
	Coverage                 *pcbGeometryCoverage
	ArcsUnavailable          bool
	ArcsError                string
	Config                   pcbPreSimConfig
	// M0 topology/extension inputs. Zero values keep legacy behavior.
	ExistingFindings     []pcbPreSimExistingFinding
	SuppressedCandidates []pcbPreSimSuppressedCandidate
	TopologyFills        []pcbCopperArea
	TopologyStrokes      []pcbTrack
	TopologyFillsKnown   bool
	TopologyStrokesKnown bool
	ViaSpanKnown         bool
	PlatedHoleKnown      bool
}

type pcbPreSimSummary struct {
	Total             int `json:"total"`
	CriticalNetLength int `json:"criticalNetLength"`
	ReturnPathRisk    int `json:"returnPathRisk"`
	PowerNoiseRisk    int `json:"powerNoiseRisk"`
	ThermalRisk       int `json:"thermalRisk"`
	ViaDensityRisk    int `json:"viaDensityRisk,omitempty"`
	HighConfidence    int `json:"highConfidence"`
	MediumConfidence  int `json:"mediumConfidence"`
	LowConfidence     int `json:"lowConfidence"`
}

type pcbPreSimReport struct {
	Enabled               bool                         `json:"enabled"`
	IncludeNameHeuristics bool                         `json:"includeNameHeuristics"`
	Findings              []pcbCheckFinding            `json:"findings"`
	Summary               pcbPreSimSummary             `json:"summary"`
	Extensions            []pcbPreSimExtensionStatus   `json:"extensions,omitempty"`
	Suppressed            []pcbPreSimSuppressedFinding `json:"suppressed,omitempty"`
	Scope                 []string                     `json:"scope,omitempty"`       // static boundaries, JSON-only
	Limitations           []string                     `json:"limitations,omitempty"` // dynamic data/coverage limitations
	Blockers              []riskBlocker                `json:"blockers,omitempty"`    // structured blocking limitations/geometry gaps
	DisabledRules         []string                     `json:"disabledRules,omitempty"`
}

func gatherPcbPreSimReport(cfg *appConfig, window string, in pcbPreSimInput, config pcbPreSimConfig, needReport bool) *pcbPreSimReport {
	in.Config = config.withDefaults()
	if needReport {
		in.Report = fetchPcbBoardReport(cfg, window)
	} else {
		in.Report = pcbBoardReport{NetLengths: map[string]float64{}}
	}
	return buildPcbPreSimReport(in)
}

func buildPcbPreSimReport(in pcbPreSimInput) *pcbPreSimReport {
	cfg := in.Config.withDefaults()
	rep := &pcbPreSimReport{Enabled: true, IncludeNameHeuristics: cfg.IncludeNameHeuristics}
	rep.Scope = presimScopeLines(cfg)
	for _, d := range cfg.DisabledRules {
		if d = strings.TrimSpace(d); d != "" {
			rep.DisabledRules = append(rep.DisabledRules, d)
		}
	}
	sort.Strings(rep.DisabledRules)
	rep.DisabledRules = uniqueStrings(rep.DisabledRules)
	if len(rep.DisabledRules) > 0 {
		rep.Blockers = append(rep.Blockers, riskBlocker{
			Code:    riskBlockerPresimRulesDisabled,
			Message: "disabled pre-sim rule(s): " + strings.Join(rep.DisabledRules, ", ") + " — remove them to obtain L2/L3",
		})
	}
	if len(cfg.NetDeclarations) > 0 {
		boardNets := presimBoardNetSet(in.Pads, in.Tracks, in.Arcs, in.Vias)
		keys := make([]string, 0, len(cfg.NetDeclarations))
		for net := range cfg.NetDeclarations {
			keys = append(keys, net)
		}
		sort.Strings(keys)
		effective := make(map[string]pcbPreSimNetDecl, len(keys))
		var explicitPairs []pcbDiffPair
		for _, net := range keys {
			if !boardNets[net] {
				rep.Limitations = append(rep.Limitations, fmt.Sprintf("netDeclarations[%q] net not present on board — ignored", net))
				continue
			}
			d := cfg.NetDeclarations[net]
			if d.PairWith != "" {
				if !boardNets[d.PairWith] {
					rep.Limitations = append(rep.Limitations, fmt.Sprintf("netDeclarations[%q].pairWith net %q not present on board — pair ignored", net, d.PairWith))
					d.PairWith = ""
				} else {
					explicitPairs = append(explicitPairs, pcbDiffPair{Positive: net, Negative: d.PairWith})
				}
			}
			effective[net] = d
		}
		cfg.NetDeclarations = effective
		in.ExplicitPairs = explicitPairs
	}
	if len(cfg.NetReferenceDomains) > 0 {
		boardNets := presimBoardNetSet(in.Pads, in.Tracks, in.Arcs, in.Vias)
		keys := make([]string, 0, len(cfg.NetReferenceDomains))
		for net := range cfg.NetReferenceDomains {
			keys = append(keys, net)
		}
		sort.Strings(keys)
		effective := make(map[string][]string, len(keys))
		for _, net := range keys {
			if strings.Contains(net, "*") {
				if !presimBoardNetsMatchPattern(boardNets, net) {
					rep.Limitations = append(rep.Limitations, fmt.Sprintf("netReferenceDomains[%q] pattern matches no board net — ignored", net))
					continue
				}
			} else if !presimBoardNetPresent(boardNets, net) {
				rep.Limitations = append(rep.Limitations, fmt.Sprintf("netReferenceDomains[%q] net not present on board — ignored", net))
				continue
			}
			effective[net] = cfg.NetReferenceDomains[net]
		}
		cfg.NetReferenceDomains = effective
	}
	presimResolveTargetDeclarations(&in, cfg, rep)
	// Merge report + constraints availability into one limitation when both
	// optional inventories are unavailable, instead of two near-identical lines.
	reportUnavailable := false
	reportUnavailableMsg := ""
	var reportOther []string
	for _, lim := range in.Report.Limitations {
		if strings.Contains(lim, "pcb.report unavailable") {
			reportUnavailable = true
			if reportUnavailableMsg == "" {
				reportUnavailableMsg = lim
			}
			continue
		}
		reportOther = append(reportOther, lim)
	}
	if !in.DeclaredConstraintsKnown && reportUnavailable {
		rep.Limitations = append(rep.Limitations, "declared constraints and pcb.report unavailable — declared/name length checks skipped")
	} else {
		if !in.DeclaredConstraintsKnown {
			rep.Limitations = append(rep.Limitations, "declared constraint inventory unavailable — declared diff-pair/equal-length checks rely on pcb.report only")
		}
		if reportUnavailable {
			rep.Limitations = append(rep.Limitations, "pcb.report unavailable — length/skew measurements fell back to summed track lengths")
		}
	}
	if !in.DeclaredConstraintsKnown {
		rep.Blockers = append(rep.Blockers, riskBlocker{
			Code:    riskBlockerPresimDeclaredConstraintsUnavailable,
			Message: "declared constraint inventory unavailable",
		})
	}
	if reportUnavailable {
		msg := reportUnavailableMsg
		if msg == "" {
			msg = "pcb.report unavailable"
		}
		rep.Blockers = append(rep.Blockers, riskBlocker{Code: riskBlockerPresimReportUnavailable, Message: msg})
	}
	for _, lim := range reportOther {
		rep.Blockers = append(rep.Blockers, riskBlocker{Code: riskBlockerPresimReportPartial, Message: lim})
	}
	rep.Blockers = append(rep.Blockers, in.InputBlockers...)
	for _, lim := range in.Stackup.Limitations {
		rep.Blockers = append(rep.Blockers, riskBlocker{Code: riskBlockerPresimStackupUnverified, Message: lim})
	}
	imp := append([]string{}, in.InputLimitations...)
	imp = append(imp, reportOther...)
	imp = append(imp, in.Stackup.Limitations...)
	if len(imp) > 0 {
		rep.Limitations = append(rep.Limitations, uniqueStrings(imp)...)
	}
	if !in.PoursKnown {
		rep.Limitations = append(rep.Limitations, "pour/plane inventory unavailable — reference-layer continuity, analog pour checks and thermal no-pour checks skipped")
		rep.Blockers = append(rep.Blockers, riskBlocker{
			Code:    riskBlockerPresimPourPlaneInventoryUnavailable,
			Message: "pour/plane inventory unavailable",
		})
	}
	if blindLayers := presimBlindPlaneLayers(in.Planes); len(blindLayers) > 0 {
		msg := fmt.Sprintf("inner PLANE layer(s) %v net binding unknown (platform may hide PLANE pours after reload #110) — paths adjacent to blind PLANE not judged; other reference layers still checked", blindLayers)
		rep.Limitations = append(rep.Limitations, msg)
		rep.Blockers = append(rep.Blockers, riskBlocker{Code: riskBlockerPresimBlindPlaneUnjudged, Message: msg})
	}
	if !in.Stackup.OrderKnown {
		msg := "copper stackup order unavailable/unverified — reference-layer continuity not judged"
		rep.Limitations = append(rep.Limitations, msg)
		if !hasRiskBlockerCode(rep.Blockers, riskBlockerPresimStackupUnverified) {
			rep.Blockers = append(rep.Blockers, riskBlocker{Code: riskBlockerPresimStackupUnverified, Message: msg})
		}
	}
	// H2: pre-sim consumes pad inventory/identity/position and copper arcs.
	// Copper-shape precision limits (unsupported/unknown pad shape) block the
	// DFM/L3 gate but do not make the pre-sim inputs incomplete by themselves.
	if c := in.Coverage; c != nil {
		var invReasons []string
		if !c.ComponentsInventoryKnown {
			invReasons = append(invReasons, "components inventory unavailable")
		}
		if !c.PadsInventoryKnown {
			invReasons = append(invReasons, "pad inventory incomplete")
		}
		if len(c.MissingPadInventoryComponents) > 0 {
			invReasons = append(invReasons, "missing pad inventory: "+joinCapped(c.MissingPadInventoryComponents, 8))
		}
		if c.PadsInventoryKnown && len(in.Pads) != c.TotalPads {
			invReasons = append(invReasons, fmt.Sprintf("pad count %d differs from inventory %d", len(in.Pads), c.TotalPads))
		}
		if len(invReasons) > 0 {
			rep.Blockers = append(rep.Blockers, riskBlocker{
				Code:    riskBlockerPresimPadInventoryIncomplete,
				Message: strings.Join(invReasons, "; "),
			})
		}
		var captureIssues []string
		for _, up := range c.UnverifiedPads {
			reason := strings.ToLower(up.Reason)
			if up.CaptureFailed || strings.Contains(reason, "pose") || strings.Contains(reason, "layer") {
				label := up.Designator
				if up.PadNumber != "" {
					label += "." + up.PadNumber
				}
				issue := label
				if up.Reason != "" {
					issue += ": " + up.Reason
				}
				captureIssues = append(captureIssues, issue)
			}
		}
		if len(captureIssues) > 0 {
			rep.Blockers = append(rep.Blockers, riskBlocker{
				Code:    riskBlockerPresimPadCaptureIncomplete,
				Message: joinCapped(captureIssues, 8),
			})
		}
	}
	if in.ArcsUnavailable {
		msg := "copper arc inventory unavailable"
		if strings.TrimSpace(in.ArcsError) != "" {
			msg += ": " + in.ArcsError
		}
		rep.Blockers = append(rep.Blockers, riskBlocker{Code: riskBlockerPresimArcsUnavailable, Message: msg})
	}

	var findings []pcbCheckFinding
	findings = append(findings, findPresimCriticalNets(&in, cfg)...)
	findings = append(findings, findPresimReturnPath(&in, cfg)...)
	findings = append(findings, findPresimPowerNoise(&in, cfg)...)
	findings = append(findings, findPresimThermal(&in, cfg)...)
	presimAnnotateFindingKeys(findings)
	sort.SliceStable(findings, func(i, j int) bool {
		a, b := findings[i], findings[j]
		if a.Type != b.Type {
			return a.Type < b.Type
		}
		if a.Net != b.Net {
			return a.Net < b.Net
		}
		if a.Designator != b.Designator {
			return a.Designator < b.Designator
		}
		return a.Message < b.Message
	})
	if findings == nil {
		findings = []pcbCheckFinding{}
	}
	rep.Findings = findings
	rep.Summary.Total = len(findings)
	for _, f := range findings {
		switch f.Type {
		case "critical-net-length":
			rep.Summary.CriticalNetLength++
		case "return-path-risk":
			rep.Summary.ReturnPathRisk++
		case "power-noise-risk":
			rep.Summary.PowerNoiseRisk++
		case "thermal-risk":
			rep.Summary.ThermalRisk++
		case "via-density-risk":
			rep.Summary.ViaDensityRisk++
		}
		switch f.Confidence {
		case "high":
			rep.Summary.HighConfidence++
		case "medium":
			rep.Summary.MediumConfidence++
		default:
			rep.Summary.LowConfidence++
		}
	}
	rep.Extensions = presimExtensionStatuses(&in, cfg)
	for _, ext := range rep.Extensions {
		rep.Blockers = append(rep.Blockers, ext.Blockers...)
	}
	rep.Suppressed = presimBuildSuppressed(&in)
	rep.Limitations = uniqueStrings(rep.Limitations)
	rep.Blockers = normalizeRiskBlockers(rep.Blockers)
	return rep
}

func presimBlindPlaneLayers(planes []pcbPlaneLayer) []int {
	set := map[int]bool{}
	for _, pl := range planes {
		if len(pl.Nets) == 0 {
			set[pl.Layer] = true
		}
	}
	out := make([]int, 0, len(set))
	for l := range set {
		out = append(out, l)
	}
	sort.Ints(out)
	return out
}

func presimBlindPlaneSet(planes []pcbPlaneLayer) map[int]bool {
	out := map[int]bool{}
	for _, l := range presimBlindPlaneLayers(planes) {
		out[l] = true
	}
	return out
}

func presimAdjacentLayers(layer int, order []int) []int {
	pos := -1
	for i, l := range order {
		if l == layer {
			pos = i
			break
		}
	}
	if pos < 0 {
		return nil
	}
	var out []int
	if pos > 0 {
		out = append(out, order[pos-1])
	}
	if pos+1 < len(order) {
		out = append(out, order[pos+1])
	}
	return out
}

func presimAdjacentBlind(adjacent []int, blind map[int]bool) bool {
	for _, l := range adjacent {
		if blind[l] {
			return true
		}
	}
	return false
}

func presimLayerHasAdjacentGND(layer int, order []int, gnd map[int]bool) bool {
	for _, l := range presimAdjacentLayers(layer, order) {
		if gnd[l] {
			return true
		}
	}
	return false
}

// ── shared helpers ──────────────────────────────────────────────────────────

var (
	// Deliberately narrow token lists (no broad DP/DM/TX/RX/SCL substrings:
	// those caused false high-speed classifications in the earlier draft).
	presimClockTokenRe   = regexp.MustCompile(`(?i)(^|[^a-z])(clk|clock|xtal|crystal|osc|mclk|sclk|sck|mcki|mcko|tck)([^a-z]|$)`)
	presimHighSpeedTokRe = regexp.MustCompile(`(?i)(^|[^a-z])(usb|mipi|lvds|hdmi|eth|rgmii|txp|txn|rxp|rxn)([^a-z]|$)`)
	presimAnalogTokenRe  = regexp.MustCompile(`(?i)(^|[^a-z])(avdd|avcc|vdda|vcca|vref|avref|vrefp|vrefn|analog|vdd_ana|vcc_ana|3v3a|5va)([^a-z]|$)`)
	presimAnalogICRefRe  = regexp.MustCompile(`(?i)^(?:U|IC|ADC|DAC)\d`)
)

func presimRules(r pcbRules) pcbRules {
	if r.trackWidthMil <= 0 && r.source == "" {
		return defaultPcbRules()
	}
	return r
}

func presimIsPowerRailLike(net string) bool {
	n := strings.TrimSpace(net)
	if n == "" || presimGroundNet(n) {
		return false
	}
	if isGlobalNet(n) || isPowerNetName(n) {
		return true
	}
	switch netRole(n) {
	case rolePowerBranch, rolePowerTrunk, roleHighCurrent, roleGnd:
		return true
	}
	l := strings.ToLower(n)
	for _, tok := range []string{"vdd", "vcc", "vss", "avdd", "avcc", "vdda", "vcca", "vref", "vbat", "vbus", "vsys"} {
		if strings.Contains(l, tok) {
			return true
		}
	}
	return false
}

func presimIsSignalNet(net string) bool {
	return strings.TrimSpace(net) != "" && !presimGroundNet(net) && !presimIsPowerRailLike(net)
}

func presimIsClockNetName(net string) bool {
	return presimClockTokenRe.MatchString(strings.TrimSpace(net))
}

func presimIsHighSpeedNetName(net string) bool {
	return presimHighSpeedTokRe.MatchString(strings.TrimSpace(net))
}

func presimIsAnalogNet(net string) bool {
	n := strings.TrimSpace(net)
	if n == "" || presimGroundNet(n) || !presimIsPowerRailLike(n) {
		return false
	}
	return presimAnalogTokenRe.MatchString(n)
}

func presimIsHighCurrentInputNet(net string) bool {
	n := strings.TrimSpace(net)
	if n == "" || presimGroundNet(n) {
		return false
	}
	if netRole(n) == roleHighCurrent {
		return true
	}
	l := strings.ToLower(n)
	if strings.Contains(l, "sense") || strings.Contains(l, "det") || strings.Contains(l, "mon") {
		return false
	}
	for _, tok := range []string{"vbus", "vbat", "vsys", "vin"} {
		if strings.HasPrefix(l, tok) {
			return true
		}
	}
	return false
}

type presimNetTracks struct {
	length   float64
	minWidth float64
	maxWidth float64
	layers   map[int]bool
	tracks   []pcbTrack
	firstAt  pcbXY
}

func collectPresimNetTracks(tracks []pcbTrack) map[string]*presimNetTracks {
	out := map[string]*presimNetTracks{}
	for _, t := range tracks {
		net := strings.TrimSpace(t.Net)
		if net == "" {
			continue
		}
		a := out[net]
		if a == nil {
			a = &presimNetTracks{
				minWidth: math.Inf(1),
				layers:   map[int]bool{},
				firstAt:  pcbXY{round2((t.X1 + t.X2) / 2), round2((t.Y1 + t.Y2) / 2)},
			}
			out[net] = a
		}
		a.length += segLen(t)
		a.tracks = append(a.tracks, t)
		if t.Width > 0 {
			if t.Width < a.minWidth {
				a.minWidth = t.Width
			}
			if t.Width > a.maxWidth {
				a.maxWidth = t.Width
			}
		}
		a.layers[t.Layer] = true
	}
	for _, a := range out {
		if math.IsInf(a.minWidth, 1) {
			a.minWidth = 0
		}
	}
	return out
}

// collectPresimNetStats extends track statistics with flattened arc lengths so
// offline/dump checks match the live pcb.report length (tracks + arcs).
func collectPresimNetStats(in *pcbPreSimInput) map[string]*presimNetTracks {
	stats := collectPresimNetTracks(in.Tracks)
	for _, a := range in.Arcs {
		net := strings.TrimSpace(a.Net)
		if net == "" {
			continue
		}
		curve, _, err := flattenNetPathArc(a)
		if err != nil || len(curve) < 2 {
			continue
		}
		arcLen := 0.0
		for i := 1; i < len(curve); i++ {
			arcLen += math.Hypot(curve[i].x-curve[i-1].x, curve[i].y-curve[i-1].y)
		}
		if arcLen <= netPathGeomEps {
			continue
		}
		st := stats[net]
		if st == nil {
			st = &presimNetTracks{
				minWidth: math.Inf(1),
				layers:   map[int]bool{},
				firstAt:  pcbXY{round2(curve[0].x), round2(curve[0].y)},
			}
			stats[net] = st
		}
		st.length += arcLen
		st.layers[a.Layer] = true
		if a.Width > 0 {
			if a.Width < st.minWidth {
				st.minWidth = a.Width
			}
			if a.Width > st.maxWidth {
				st.maxWidth = a.Width
			}
		}
	}
	for _, st := range stats {
		if math.IsInf(st.minWidth, 1) {
			st.minWidth = 0
		}
	}
	return stats
}

func presimLayerList(layers map[int]bool) []int {
	out := make([]int, 0, len(layers))
	for l := range layers {
		out = append(out, l)
	}
	sort.Ints(out)
	return out
}

func presimMeasuredLength(in *pcbPreSimInput, stats map[string]*presimNetTracks, net string) (float64, string, bool) {
	if l, ok := in.Report.NetLengths[net]; ok {
		return l, "pcb.report", true
	}
	if s := stats[net]; s != nil && s.length > 0 {
		return s.length, "track+arc-sum", true
	}
	return 0, "unavailable", false
}

func presimPrimitives(stats *presimNetTracks, vias []pcbViaP, limit int) []string {
	var out []string
	for _, v := range vias {
		if v.ID != "" && len(out) < limit {
			out = append(out, v.ID)
		}
	}
	if stats != nil {
		for _, t := range stats.tracks {
			if t.ID != "" && len(out) < limit {
				out = append(out, t.ID)
			}
		}
	}
	return out
}

// Severity reflects the affected constraint, never the quality of its evidence.
func presimSeverity(typ, source string) string {
	if source == "name-heuristic" {
		return "low"
	}
	switch typ {
	case "return-path-risk", "thermal-risk", "critical-net-length":
		return "high"
	case "power-noise-risk":
		return "medium"
	default:
		return "unknown"
	}
}

func presimFinding(typ, category, net, msg, suggestion, source, confidence string, evidence map[string]any) pcbCheckFinding {
	return pcbCheckFinding{
		Type: typ, Level: "INFO", Category: category, Net: net,
		Message: msg, Suggestion: suggestion,
		Source: source, Severity: presimSeverity(typ, source), Confidence: confidence, Evidence: evidence,
	}
}

func presimPadRef(p pcbPadP) string {
	ref := strings.TrimSpace(p.Designator)
	if n := strings.TrimSpace(p.Number); n != "" {
		ref += "." + n
	}
	return ref
}

func presimHasPourOrPlane(net string, in *pcbPreSimInput) bool {
	net = strings.TrimSpace(net)
	if net == "" || !in.PoursKnown {
		return false
	}
	for _, p := range in.Pours {
		if strings.TrimSpace(p.Net) == net {
			return true
		}
	}
	for _, pl := range in.Planes {
		for _, n := range pl.Nets {
			if strings.TrimSpace(n) == net {
				return true
			}
		}
	}
	return false
}

// ── 1. critical-net-length ──────────────────────────────────────────────────

func findPresimCriticalNets(in *pcbPreSimInput, cfg pcbPreSimConfig) []pcbCheckFinding {
	if !presimRuleEnabled(cfg, "critical-net-length") {
		return nil
	}
	netTracks := collectPresimNetStats(in)
	viasByNet := map[string][]pcbViaP{}
	for _, v := range in.Vias {
		if n := strings.TrimSpace(v.Net); n != "" {
			viasByNet[n] = append(viasByNet[n], v)
		}
	}
	// Declared pair union: explicit netDeclarations.pairWith + pcb.constraint.list
	// + pcb.report. Unordered keys dedupe reverse duplicates; priority is
	// explicit declaration > constraint inventory > report metadata.
	type pairKey struct{ a, b string }
	pairs := map[pairKey]pcbDiffPair{}
	pairSources := map[pairKey]string{}
	addPair := func(p, n, source string) {
		p, n = strings.TrimSpace(p), strings.TrimSpace(n)
		if p == "" || n == "" || p == n {
			return
		}
		a, b := p, n
		if a > b {
			a, b = b, a
		}
		key := pairKey{a, b}
		if _, exists := pairs[key]; exists {
			return
		}
		pairs[key] = pcbDiffPair{Positive: p, Negative: n}
		pairSources[key] = source
	}
	for _, p := range in.ExplicitPairs {
		addPair(p.Positive, p.Negative, "declared-pairWith")
	}
	for _, p := range in.DeclaredPairs {
		addPair(p.Positive, p.Negative, "declared-constraint")
	}
	for _, p := range in.Report.DiffPairs {
		addPair(p.PositiveNet, p.NegativeNet, "pcb.report")
	}
	type pairEntry struct {
		key    pairKey
		p, n   string
		source string
	}
	pairList := make([]pairEntry, 0, len(pairs))
	for k, p := range pairs {
		pairList = append(pairList, pairEntry{key: k, p: p.Positive, n: p.Negative, source: pairSources[k]})
	}
	sort.Slice(pairList, func(i, j int) bool {
		if pairList[i].p != pairList[j].p {
			return pairList[i].p < pairList[j].p
		}
		return pairList[i].n < pairList[j].n
	})

	var out []pcbCheckFinding
	declaredNets := map[string]bool{}
	for _, pair := range pairList {
		p, n := pair.p, pair.n
		pairSource := pair.source
		declaredNets[p], declaredNets[n] = true, true
		pairName := ""
		var rp *pcbReportDiffPair
		for i := range in.Report.DiffPairs {
			rpI := &in.Report.DiffPairs[i]
			if (rpI.PositiveNet == p && rpI.NegativeNet == n) || (rpI.PositiveNet == n && rpI.NegativeNet == p) {
				rp = rpI
				pairName = rpI.Name
				break
			}
		}
		var lp, ln float64
		var lpOK, lnOK bool
		lengthSourceP, lengthSourceN := "", ""
		if rp != nil {
			if rp.PositiveLength != nil && rp.NegativeLength != nil {
				if rp.PositiveNet == p {
					lp, ln = *rp.PositiveLength, *rp.NegativeLength
				} else {
					lp, ln = *rp.NegativeLength, *rp.PositiveLength
				}
				lpOK, lnOK = true, true
				lengthSourceP, lengthSourceN = "pcb.report", "pcb.report"
			}
		}
		if !lpOK {
			if v, src, ok := presimMeasuredLength(in, netTracks, p); ok {
				lp, lpOK, lengthSourceP = v, true, src
			}
		}
		if !lnOK {
			if v, src, ok := presimMeasuredLength(in, netTracks, n); ok {
				ln, lnOK, lengthSourceN = v, true, src
			}
		}
		// Skew: pcb.report is authoritative when present; else computed from lengths.
		skew, skewSource := 0.0, ""
		skewOK := false
		if rp != nil && rp.Skew != nil {
			skew, skewSource, skewOK = *rp.Skew, "pcb.report", true
		} else if lpOK && lnOK {
			skew, skewSource, skewOK = math.Abs(lp-ln), "computed-from-lengths", true
		}
		if skewOK && skew > cfg.MaxDiffSkewMil+pcbRuleEps {
			label := pairName
			if label == "" {
				label = p + "/" + n
			}
			evidence := map[string]any{
				"pair": label, "positiveNet": p, "negativeNet": n,
				"positiveLengthMil": round2(lp), "negativeLengthMil": round2(ln),
				"skewMil": round2(skew), "budgetMil": cfg.MaxDiffSkewMil,
				"skewSource": skewSource, "classification": "declared-diff-pair",
				"pairSource": pairSource,
			}
			if rp != nil && rp.SkewUnavailable != "" {
				evidence["reportNote"] = rp.SkewUnavailable
			}
			conf := "high"
			if skewSource != "pcb.report" {
				conf = "medium"
			}
			f := presimFinding("critical-net-length", "si", p,
				fmt.Sprintf("declared differential pair %s: |lenP−lenN| = %.1fmil (P %.1f, N %.1f) exceeds %.0fmil budget — intra-pair skew converts to common-mode noise/EMI", label, skew, lp, ln, cfg.MaxDiffSkewMil),
				fmt.Sprintf("对差分对 %s/%s 做蛇形等长或调整焊盘出口/过孔，使 |lenP−lenN| ≤ %.0fmil；修改后重跑 pcb.report 与 pcb drc", p, n, cfg.MaxDiffSkewMil),
				"declared", conf, evidence)
			f.Nets = []string{p, n}
			if rp != nil {
				f.Designator = "" // pair has no designator; pair name lives in message/evidence
			}
			out = append(out, f)
		}
		// Per-net length & transition budget for declared pair members.
		for _, net := range []string{p, n} {
			stats := netTracks[net]
			viaList := viasByNet[net]
			length, lengthSource, lengthOK := float64(0), "", false
			if net == p && lpOK {
				length, lengthSource, lengthOK = lp, lengthSourceP, true
			} else if net == n && lnOK {
				length, lengthSource, lengthOK = ln, lengthSourceN, true
			} else {
				length, lengthSource, lengthOK = presimMeasuredLength(in, netTracks, net)
			}
			layerCount := 0
			if stats != nil {
				layerCount = len(stats.layers)
			}
			maxLen, lenSource := cfg.MaxDiffLengthMil, "config-default"
			maxTrans, transSource := cfg.MaxLayerTransitions, "config-default"
			if decl, ok := cfg.NetDeclarations[net]; ok {
				if decl.MaxLengthMil > 0 {
					maxLen, lenSource = decl.MaxLengthMil, "declared-maxLengthMil"
				}
				if decl.MaxVias != nil {
					maxTrans, transSource = *decl.MaxVias, "declared-maxVias"
				}
			}
			var reasons []string
			if lengthOK && length > maxLen+pcbRuleEps {
				reasons = append(reasons, fmt.Sprintf("length %.1fmil > %.0fmil budget", length, maxLen))
			}
			if len(viaList) > maxTrans {
				reasons = append(reasons, fmt.Sprintf("%d via(s) > %d transition budget", len(viaList), maxTrans))
			}
			if len(reasons) == 0 {
				continue
			}
			at := pcbXY{}
			haveAt := false
			if stats != nil {
				at, haveAt = stats.firstAt, true
			} else if len(viaList) > 0 {
				at, haveAt = pcbXY{round2(viaList[0].X), round2(viaList[0].Y)}, true
			}
			evidence := map[string]any{
				"classification": "declared-diff-pair", "lengthSource": lengthSource,
				"viaCount": len(viaList), "layerCount": layerCount,
				"lengthBudgetMil": maxLen, "lengthBudgetSource": lenSource,
				"maxLayerTransitions": maxTrans, "maxLayerTransitionsSource": transSource,
				"pairSource": pairSource,
				"pair":       map[string]string{"positive": p, "negative": n},
			}
			if lengthOK {
				evidence["routedLengthMil"] = round2(length)
			}
			conf := "medium"
			if lenSource == "declared-maxLengthMil" || transSource == "declared-maxVias" {
				conf = "high"
			}
			f := presimFinding("critical-net-length", "si", net,
				fmt.Sprintf("declared differential-pair net %s: %s (declared pair %s/%s) — long/层切换多的差分线增加延迟偏差与阻抗不连续风险", net, strings.Join(reasons, "; "), p, n),
				fmt.Sprintf("缩短 %s 并减少换层（目标 ≤%.0fmil、≤%d 次换层），保持对地参考连续；修改后重跑 pcb.report 与 pcb drc", net, maxLen, maxTrans),
				"declared", conf, evidence)
			if haveAt {
				atCopy := at
				f.At = &atCopy
			}
			if pr := presimPrimitives(stats, viaList, 8); len(pr) > 0 {
				f.Primitives = pr
			}
			out = append(out, f)
		}
	}

	// Declared equal-length groups from pcb.report.
	groups := append([]pcbReportEqualGroup(nil), in.Report.EqualGroups...)
	sort.SliceStable(groups, func(i, j int) bool { return groups[i].Name < groups[j].Name })
	for _, g := range groups {
		if g.Spread == nil || len(g.Members) < 2 {
			continue
		}
		spread := *g.Spread
		if spread <= cfg.MaxEqualLengthSpreadMil+pcbRuleEps {
			continue
		}
		name := g.Name
		if name == "" {
			name = "(unnamed equal-length group)"
		}
		members := append([]string(nil), g.Members...)
		sort.Strings(members)
		f := presimFinding("critical-net-length", "si", "",
			fmt.Sprintf("declared equal-length group %s: length spread %.1fmil exceeds %.0fmil budget (members %s) — bus timing/deskew risk", name, spread, cfg.MaxEqualLengthSpreadMil, strings.Join(members, ",")),
			fmt.Sprintf("对等长组 %s 做蛇形等长或调整扇出/过孔，使 spread ≤ %.0fmil；修改后重跑 pcb.report 与 pcb drc", name, cfg.MaxEqualLengthSpreadMil),
			"declared", "high", map[string]any{
				"group": name, "members": members, "spreadMil": round2(spread),
				"budgetMil": cfg.MaxEqualLengthSpreadMil, "classification": "declared-equal-length-group", "lengthSource": "pcb.report",
			})
		f.Nets = members
		out = append(out, f)
	}

	// Declared net declarations (netDeclarations in pre-sim config): clock /
	// single_high_speed / diff_pair become declared, default-included checks with
	// optional declared maxLengthMil budget override.
	declNames := make([]string, 0, len(cfg.NetDeclarations))
	for n := range cfg.NetDeclarations {
		declNames = append(declNames, n)
	}
	sort.Strings(declNames)
	for _, net := range declNames {
		decl := cfg.NetDeclarations[net]
		var label string
		var defaultBudget float64
		switch decl.Type {
		case "clock":
			label, defaultBudget = "clock", cfg.MaxClockLengthMil
		case "single_high_speed", "diff_pair":
			label, defaultBudget = "high-speed", cfg.MaxHighSpeedLengthMil
		default:
			continue
		}
		if net == "" || presimGroundNet(net) || declaredNets[net] {
			continue
		}
		declaredNets[net] = true
		stats := netTracks[net]
		viaList := viasByNet[net]
		budget, budgetSource := defaultBudget, "config-default"
		if decl.MaxLengthMil > 0 {
			budget, budgetSource = decl.MaxLengthMil, "declared-maxLengthMil"
		}
		maxTrans, transSource := cfg.MaxLayerTransitions, "config-default"
		if decl.MaxVias != nil {
			maxTrans, transSource = *decl.MaxVias, "declared-maxVias"
		}
		length, lengthSource, lengthOK := presimMeasuredLength(in, netTracks, net)
		layerCount := 0
		if stats != nil {
			layerCount = len(stats.layers)
		}
		var reasons []string
		if lengthOK && length > budget+pcbRuleEps {
			reasons = append(reasons, fmt.Sprintf("length %.1fmil > %.0fmil budget", length, budget))
		}
		if len(viaList) > maxTrans {
			reasons = append(reasons, fmt.Sprintf("%d via(s) > %d transition budget", len(viaList), maxTrans))
		}
		if len(reasons) == 0 {
			continue
		}
		at := pcbXY{}
		haveAt := false
		if stats != nil {
			at, haveAt = stats.firstAt, true
		} else if len(viaList) > 0 {
			at, haveAt = pcbXY{round2(viaList[0].X), round2(viaList[0].Y)}, true
		}
		conf := "medium"
		if budgetSource == "declared-maxLengthMil" || transSource == "declared-maxVias" {
			conf = "high"
		}
		evidence := map[string]any{
			"classification": "declared-" + decl.Type, "declarationType": decl.Type,
			"lengthSource": lengthSource, "viaCount": len(viaList), "layerCount": layerCount,
			"lengthBudgetMil": budget, "lengthBudgetSource": budgetSource,
			"maxLayerTransitions": maxTrans, "maxLayerTransitionsSource": transSource,
		}
		if lengthOK {
			evidence["routedLengthMil"] = round2(length)
		}
		f := presimFinding("critical-net-length", "si", net,
			fmt.Sprintf("declared %s net %s (%s class): %s (declared via spec block/pre-sim netDeclarations; length budget %s, transition budget %s) — long/layer-changing critical trace raises delay, reflection and EMI risk", decl.Type, net, label, strings.Join(reasons, "; "), budgetSource, transSource),
			fmt.Sprintf("缩短 %s 并减少换层（目标 ≤%.0fmil、≤%d 次换层），保持参考地连续；修改后重跑 pcb.report 与 pcb drc", net, budget, maxTrans),
			"declared", conf, evidence)
		if haveAt {
			atCopy := at
			f.At = &atCopy
		}
		if pr := presimPrimitives(stats, viaList, 8); len(pr) > 0 {
			f.Primitives = pr
		}
		out = append(out, f)
	}

	if !cfg.IncludeNameHeuristics {
		return out
	}

	// Name-based clock/high-speed heuristics (low confidence; never declared nets).
	netSet := map[string]bool{}
	for n := range netTracks {
		netSet[n] = true
	}
	for n := range viasByNet {
		netSet[n] = true
	}
	nets := make([]string, 0, len(netSet))
	for n := range netSet {
		nets = append(nets, n)
	}
	sort.Strings(nets)
	for _, net := range nets {
		if !presimIsSignalNet(net) || declaredNets[net] {
			continue
		}
		isClock := presimIsClockNetName(net)
		isHS := presimIsHighSpeedNetName(net)
		if !isClock && !isHS {
			continue
		}
		label, budget := "high-speed", cfg.MaxHighSpeedLengthMil
		if isClock && !isHS {
			label, budget = "clock", cfg.MaxClockLengthMil
		}
		stats := netTracks[net]
		viaList := viasByNet[net]
		length, lengthSource, lengthOK := presimMeasuredLength(in, netTracks, net)
		layerCount := 0
		if stats != nil {
			layerCount = len(stats.layers)
		}
		var reasons []string
		if lengthOK && length > budget+pcbRuleEps {
			reasons = append(reasons, fmt.Sprintf("length %.1fmil > %.0fmil budget", length, budget))
		}
		if len(viaList) > cfg.MaxLayerTransitions {
			reasons = append(reasons, fmt.Sprintf("%d via(s) > %d transition budget", len(viaList), cfg.MaxLayerTransitions))
		}
		if len(reasons) == 0 {
			continue
		}
		at := pcbXY{}
		haveAt := false
		if stats != nil {
			at, haveAt = stats.firstAt, true
		} else if len(viaList) > 0 {
			at, haveAt = pcbXY{round2(viaList[0].X), round2(viaList[0].Y)}, true
		}
		evidence := map[string]any{
			"classification": "name-heuristic:" + label, "lengthSource": lengthSource,
			"viaCount": len(viaList), "layerCount": layerCount,
			"lengthBudgetMil": budget, "maxLayerTransitions": cfg.MaxLayerTransitions,
		}
		if lengthOK {
			evidence["routedLengthMil"] = round2(length)
		}
		f := presimFinding("critical-net-length", "si", net,
			fmt.Sprintf("%s net %s (classified by net name only): %s — heuristic hint, not a declaration", label, net, strings.Join(reasons, "; ")),
			fmt.Sprintf("检查 %s 是否确为高速/时钟线；若是，缩短并减少换层（目标 ≤%.0fmil、≤%d 次换层）并保持参考地连续；若否，可用 --pre-sim-config 关闭名称启发式", net, budget, cfg.MaxLayerTransitions),
			"name-heuristic", "low", evidence)
		if haveAt {
			atCopy := at
			f.At = &atCopy
		}
		if pr := presimPrimitives(stats, viaList, 8); len(pr) > 0 {
			f.Primitives = pr
		}
		out = append(out, f)
	}
	return out
}

// ── 2. return-path-risk: materialized GND fill coverage ────────────────────

func findPresimReturnPath(in *pcbPreSimInput, cfg pcbPreSimConfig) []pcbCheckFinding {
	if !presimRuleEnabled(cfg, "return-path-risk") {
		return nil
	}
	// Distance-to-ground-via is owned by `return-via-far`; here we only judge
	// reference-layer continuity, and only when the physical context is proven.
	if !in.PoursKnown || !in.Stackup.OrderKnown {
		return nil
	}
	if in.PouredFillsKnown {
		return findPresimReturnPathCoverage(in, cfg)
	}
	return findPresimReturnPathByLayers(in, cfg)
}

type presimEdge struct{ ax, ay, bx, by float64 }

type presimEdgeGrid struct {
	minX, minY, cellW, cellH float64
	cols, rows               int
	cells                    [][]int32
	seen                     []uint32
	epoch                    uint32
}

// presimLayerGridSide caps per-axis cells so a large fill stays cheap to build.
const (
	presimGridSide     = 64
	presimGridMinEdges = 2048
)

func presimCellIndex(v, min, cellSize float64, n int) int {
	if cellSize <= 0 {
		return 0
	}
	i := int(math.Floor((v - min) / cellSize))
	if i < 0 {
		return 0
	}
	if i >= n {
		return n - 1
	}
	return i
}

func newPresimEdgeGrid(edges []presimEdge, minX, minY, maxX, maxY float64) *presimEdgeGrid {
	w, h := maxX-minX, maxY-minY
	if w <= 0 {
		w = 1
	}
	if h <= 0 {
		h = 1
	}
	g := &presimEdgeGrid{
		minX: minX, minY: minY, cellW: w / presimGridSide, cellH: h / presimGridSide,
		cols: presimGridSide, rows: presimGridSide,
		cells: make([][]int32, presimGridSide*presimGridSide),
		seen:  make([]uint32, len(edges)),
	}
	for idx, e := range edges {
		i0 := presimCellIndex(math.Min(e.ax, e.bx), g.minX, g.cellW, g.cols)
		i1 := presimCellIndex(math.Max(e.ax, e.bx), g.minX, g.cellW, g.cols)
		j0 := presimCellIndex(math.Min(e.ay, e.by), g.minY, g.cellH, g.rows)
		j1 := presimCellIndex(math.Max(e.ay, e.by), g.minY, g.cellH, g.rows)
		for j := j0; j <= j1; j++ {
			base := j * g.cols
			for i := i0; i <= i1; i++ {
				g.cells[base+i] = append(g.cells[base+i], int32(idx))
			}
		}
	}
	return g
}

func (g *presimEdgeGrid) nextEpoch() uint32 {
	g.epoch++
	if g.epoch == 0 {
		for i := range g.seen {
			g.seen[i] = 0
		}
		g.epoch = 1
	}
	return g.epoch
}

func presimEdgeOverlapsBox(e presimEdge, x0, y0, x1, y1 float64) bool {
	return !(math.Max(e.ax, e.bx) < x0 || math.Min(e.ax, e.bx) > x1 ||
		math.Max(e.ay, e.by) < y0 || math.Min(e.ay, e.by) > y1)
}

// queryEdges returns unique edge indices whose bboxes overlap the query box.
func (g *presimEdgeGrid) queryEdges(edges []presimEdge, x0, y0, x1, y1 float64, dst []int32) []int32 {
	epoch := g.nextEpoch()
	i0 := presimCellIndex(x0, g.minX, g.cellW, g.cols)
	i1 := presimCellIndex(x1, g.minX, g.cellW, g.cols)
	j0 := presimCellIndex(y0, g.minY, g.cellH, g.rows)
	j1 := presimCellIndex(y1, g.minY, g.cellH, g.rows)
	dst = dst[:0]
	eps := netPathGeomEps
	for j := j0; j <= j1; j++ {
		base := j * g.cols
		for i := i0; i <= i1; i++ {
			for _, idx := range g.cells[base+i] {
				if g.seen[idx] == epoch {
					continue
				}
				g.seen[idx] = epoch
				if presimEdgeOverlapsBox(edges[idx], x0-eps, y0-eps, x1+eps, y1+eps) {
					dst = append(dst, idx)
				}
			}
		}
	}
	return dst
}

// windingAt computes the compound polygon winding number at a point using
// grid cells covering the horizontal ray to the right of the point.
func (g *presimEdgeGrid) windingAt(edges []presimEdge, px, py float64) int {
	if px < g.minX || px > g.minX+g.cellW*float64(g.cols) ||
		py < g.minY || py > g.minY+g.cellH*float64(g.rows) {
		return 0
	}
	epoch := g.nextEpoch()
	row := presimCellIndex(py, g.minY, g.cellH, g.rows)
	col := presimCellIndex(px, g.minX, g.cellW, g.cols)
	base := row * g.cols
	w := 0
	for i := col; i < g.cols; i++ {
		for _, idx := range g.cells[base+i] {
			if g.seen[idx] == epoch {
				continue
			}
			g.seen[idx] = epoch
			e := edges[idx]
			if e.ay <= py && e.by > py && (e.bx-e.ax)*(py-e.ay)-(px-e.ax)*(e.by-e.ay) > 0 {
				w++
			}
			if e.ay > py && e.by <= py && (e.bx-e.ax)*(py-e.ay)-(px-e.ax)*(e.by-e.ay) < 0 {
				w--
			}
		}
	}
	return w
}

// presimAreaBox is a materialized copper polygon with a cached bbox and flat
// edge list for fast exact line/polygon interval intersection.
type presimAreaBox struct {
	area                   pcbCopperArea
	minX, minY, maxX, maxY float64
	edges                  []presimEdge
	grid                   *presimEdgeGrid
}

func presimBoxesByLayer(areas []pcbCopperArea) map[int][]presimAreaBox {
	out := map[int][]presimAreaBox{}
	for _, a := range areas {
		if strings.TrimSpace(a.Net) == "" || !presimGroundNet(a.Net) || len(a.Contours) == 0 {
			continue
		}
		minX, minY := math.Inf(1), math.Inf(1)
		maxX, maxY := math.Inf(-1), math.Inf(-1)
		edges := make([]presimEdge, 0, 16)
		for _, contour := range a.Contours {
			n := len(contour)
			for i, pt := range contour {
				minX, maxX = math.Min(minX, pt[0]), math.Max(maxX, pt[0])
				minY, maxY = math.Min(minY, pt[1]), math.Max(maxY, pt[1])
				if n < 2 {
					continue
				}
				q := contour[(i+1)%n]
				edges = append(edges, presimEdge{ax: pt[0], ay: pt[1], bx: q[0], by: q[1]})
			}
		}
		if math.IsInf(minX, 1) {
			continue
		}
		box := presimAreaBox{
			area: a, minX: minX, minY: minY, maxX: maxX, maxY: maxY, edges: edges,
		}
		if len(edges) >= presimGridMinEdges {
			box.grid = newPresimEdgeGrid(edges, minX, minY, maxX, maxY)
		}
		out[a.Layer] = append(out[a.Layer], box)
	}
	return out
}

func (b presimAreaBox) contains(x, y float64) bool {
	if x < b.minX || x > b.maxX || y < b.minY || y > b.maxY {
		return false
	}
	return compoundWinding(b.area.Contours, [2]float64{x, y}) != 0
}

type presimInterval struct{ a, b float64 }

func presimMergeIntervals(in []presimInterval) []presimInterval {
	if len(in) == 0 {
		return nil
	}
	out := append([]presimInterval(nil), in...)
	sort.Slice(out, func(i, j int) bool {
		if out[i].a != out[j].a {
			return out[i].a < out[j].a
		}
		return out[i].b < out[j].b
	})
	merged := out[:0]
	for _, iv := range out {
		if iv.b <= iv.a+netPathGeomEps {
			continue
		}
		if len(merged) > 0 && iv.a <= merged[len(merged)-1].b+netPathGeomEps {
			if iv.b > merged[len(merged)-1].b {
				merged[len(merged)-1].b = iv.b
			}
			continue
		}
		merged = append(merged, iv)
	}
	return merged
}

func presimIntersectIntervals(a, b []presimInterval) []presimInterval {
	var out []presimInterval
	for i, j := 0, 0; i < len(a) && j < len(b); {
		lo, hi := math.Max(a[i].a, b[j].a), math.Min(a[i].b, b[j].b)
		if hi > lo+netPathGeomEps {
			out = append(out, presimInterval{a: lo, b: hi})
		}
		if a[i].b < b[j].b {
			i++
		} else {
			j++
		}
	}
	return presimMergeIntervals(out)
}

// presimWidthCoveredIntervals combines coverage intervals sampled at 5
// copper-width offsets (center, ±width/4, ±width/2). A span counts as covered
// only when the centerline is covered AND at least 3 of the 5 offsets are
// covered. This tolerates small boundary overhangs without crediting tracks
// sitting in a gap or on a narrow strip.
func presimWidthCoveredIntervals(covered [][]presimInterval, centerIdx, offsetCount int, segLen float64) []presimInterval {
	if offsetCount <= 1 || len(covered) <= 1 {
		if len(covered) == 0 {
			return nil
		}
		return presimMergeIntervals(covered[0])
	}
	type widthEvent struct {
		s     float64
		idx   int
		delta int
	}
	var events []widthEvent
	for i := 0; i < offsetCount && i < len(covered); i++ {
		for _, iv := range presimMergeIntervals(covered[i]) {
			a, b := math.Max(0, math.Min(segLen, iv.a)), math.Max(0, math.Min(segLen, iv.b))
			if b <= a+netPathGeomEps {
				continue
			}
			events = append(events, widthEvent{s: a, idx: i, delta: 1}, widthEvent{s: b, idx: i, delta: -1})
		}
	}
	if len(events) == 0 {
		return nil
	}
	sort.Slice(events, func(i, j int) bool { return events[i].s < events[j].s })
	counts := make([]int, offsetCount)
	required := offsetCount/2 + 1
	active := 0
	centerActive := false
	prev := 0.0
	var out []presimInterval
	for i := 0; i < len(events); {
		s := events[i].s
		if centerActive && active >= required && s > prev+netPathGeomEps {
			lo, hi := math.Max(prev, 0), math.Min(s, segLen)
			if hi > lo+netPathGeomEps {
				out = append(out, presimInterval{a: lo, b: hi})
			}
		}
		for i < len(events) && events[i].s == s {
			idx := events[i].idx
			before := counts[idx]
			counts[idx] += events[i].delta
			if before == 0 && counts[idx] > 0 {
				active++
			} else if before > 0 && counts[idx] == 0 {
				active--
			}
			i++
		}
		centerActive = counts[centerIdx] > 0
		prev = s
	}
	if centerActive && active >= required && segLen > prev+netPathGeomEps {
		lo := math.Max(prev, 0)
		if segLen > lo+netPathGeomEps {
			out = append(out, presimInterval{a: lo, b: segLen})
		}
	}
	return presimMergeIntervals(out)
}

func presimComplementIntervals(covered []presimInterval, total float64) []presimInterval {
	if total <= netPathGeomEps {
		return nil
	}
	var out []presimInterval
	cursor := 0.0
	for _, iv := range presimMergeIntervals(covered) {
		a, b := math.Max(0, math.Min(total, iv.a)), math.Max(0, math.Min(total, iv.b))
		if b <= a+netPathGeomEps {
			continue
		}
		if a > cursor+netPathGeomEps {
			out = append(out, presimInterval{a: cursor, b: a})
		}
		if b > cursor {
			cursor = b
		}
	}
	if cursor < total-netPathGeomEps {
		out = append(out, presimInterval{a: cursor, b: total})
	}
	return out
}

type presimLocalEdge struct{ ax, ay, bx, by float64 }

func presimAppendTransformedEdge(dst []presimLocalEdge, e presimEdge, q0, u [2]float64) []presimLocalEdge {
	dx, dy := e.ax-q0[0], e.ay-q0[1]
	ax, ay := dx*u[0]+dy*u[1], u[0]*dy-u[1]*dx
	dx, dy = e.bx-q0[0], e.by-q0[1]
	bx, by := dx*u[0]+dy*u[1], u[0]*dy-u[1]*dx
	return append(dst, presimLocalEdge{ax: ax, ay: ay, bx: bx, by: by})
}

func presimTransformEdges(edges []presimEdge, q0, u [2]float64, dst []presimLocalEdge) []presimLocalEdge {
	for _, e := range edges {
		dst = presimAppendTransformedEdge(dst, e, q0, u)
	}
	return dst
}

type presimSweepEvent struct {
	s     float64
	delta int
}

// presimPolygonLineCoverageLocal returns the parameter intervals s in
// [0,length] where the line (s, yOffset) in the segment's local frame lies
// inside or on the boundary of a compound polygon (holes handled by the
// nonzero winding rule). Edges are already transformed into the local frame
// once per segment, so width offsets reuse them.
func presimPolygonLineCoverageLocal(edges []presimLocalEdge, yOffset, length float64) []presimInterval {
	if len(edges) == 0 || length <= netPathGeomEps {
		return nil
	}
	const onLineEps = 1e-7
	eps := netPathGeomEps
	var eventStack [32]presimSweepEvent
	events := eventStack[:0]
	var out []presimInterval
	for _, e := range edges {
		ax, ay := e.ax, e.ay-yOffset
		bx, by := e.bx, e.by-yOffset
		if math.Abs(ay) <= onLineEps {
			ay = 0
		}
		if math.Abs(by) <= onLineEps {
			by = 0
		}
		if ay == 0 && by == 0 {
			lo, hi := math.Max(0, math.Min(ax, bx)), math.Min(length, math.Max(ax, bx))
			if hi > lo+eps {
				out = append(out, presimInterval{a: lo, b: hi})
			}
			continue
		}
		switch {
		case ay <= 0 && by > 0:
			s := ax + (bx-ax)*(-ay)/(by-ay)
			events = append(events, presimSweepEvent{s: s, delta: -1})
		case ay > 0 && by <= 0:
			s := ax + (bx-ax)*(-ay)/(by-ay)
			events = append(events, presimSweepEvent{s: s, delta: 1})
		}
	}
	sort.Slice(events, func(i, j int) bool { return events[i].s < events[j].s })
	winding := 0
	prev := math.Inf(-1)
	for i := 0; i < len(events); {
		s := events[i].s
		if winding != 0 && s > 0 && prev < length {
			lo, hi := math.Max(prev, 0), math.Min(s, length)
			if hi > lo+eps {
				out = append(out, presimInterval{a: lo, b: hi})
			}
		}
		delta := 0
		for i < len(events) && events[i].s-s <= onLineEps {
			delta += events[i].delta
			i++
		}
		winding += delta
		prev = s
	}
	if winding != 0 && prev < length {
		lo := math.Max(prev, 0)
		if length > lo+eps {
			out = append(out, presimInterval{a: lo, b: length})
		}
	}
	return presimMergeIntervals(out)
}

func (b presimAreaBox) overlapsLine(q0, q1 [2]float64) bool {
	minX, maxX := math.Min(q0[0], q1[0]), math.Max(q0[0], q1[0])
	minY, maxY := math.Min(q0[1], q1[1]), math.Max(q0[1], q1[1])
	return !(maxX < b.minX-netPathGeomEps || minX > b.maxX+netPathGeomEps ||
		maxY < b.minY-netPathGeomEps || minY > b.maxY+netPathGeomEps)
}

type presimCoveragePath struct {
	id     string
	kind   string // track | arc
	layer  int
	width  float64
	points []pcbXY
	length float64
}

func (p presimCoveragePath) pointAt(s float64) pcbXY {
	if len(p.points) == 0 {
		return pcbXY{}
	}
	if s <= 0 {
		return p.points[0]
	}
	remaining := s
	for i := 0; i+1 < len(p.points); i++ {
		a, b := p.points[i], p.points[i+1]
		l := math.Hypot(b.X-a.X, b.Y-a.Y)
		if l <= 0 {
			continue
		}
		if remaining <= l || i+2 == len(p.points) {
			f := math.Max(0, math.Min(1, remaining/l))
			return pcbXY{round2(a.X + (b.X-a.X)*f), round2(a.Y + (b.Y-a.Y)*f)}
		}
		remaining -= l
	}
	return p.points[len(p.points)-1]
}

// presimPathUncoveredIntervals computes exact uncovered arc-length intervals
// for one straight-track/arc path against adjacent GND fill polygons. A path
// is covered at s only when centerline and both width edges are over an
// adjacent GND plane or fill polygon; adjacent known GND PLANE layers count as
// continuous reference copper.
// presimPolygonLineCoverageWithStart is the grid-indexed variant: it only
// needs edges crossing the line inside the query window plus the winding
// number already established at startS (from a point-in-polygon query).
func presimPolygonLineCoverageWithStart(edges []presimLocalEdge, yOffset, length, startS float64, initialWinding int) []presimInterval {
	if len(edges) == 0 || length <= netPathGeomEps {
		if initialWinding != 0 {
			return []presimInterval{{a: 0, b: length}}
		}
		return nil
	}
	const onLineEps = 1e-7
	eps := netPathGeomEps
	var eventStack [32]presimSweepEvent
	events := eventStack[:0]
	var out []presimInterval
	for _, e := range edges {
		ax, ay := e.ax, e.ay-yOffset
		bx, by := e.bx, e.by-yOffset
		if math.Abs(ay) <= onLineEps {
			ay = 0
		}
		if math.Abs(by) <= onLineEps {
			by = 0
		}
		if ay == 0 && by == 0 {
			lo, hi := math.Max(0, math.Min(ax, bx)), math.Min(length, math.Max(ax, bx))
			if hi > lo+eps {
				out = append(out, presimInterval{a: lo, b: hi})
			}
			continue
		}
		switch {
		case ay <= 0 && by > 0:
			s := ax + (bx-ax)*(-ay)/(by-ay)
			events = append(events, presimSweepEvent{s: s, delta: -1})
		case ay > 0 && by <= 0:
			s := ax + (bx-ax)*(-ay)/(by-ay)
			events = append(events, presimSweepEvent{s: s, delta: 1})
		}
	}
	sort.Slice(events, func(i, j int) bool { return events[i].s < events[j].s })
	winding := initialWinding
	prev := 0.0
	for i := 0; i < len(events); {
		s := events[i].s
		delta := 0
		for i < len(events) && events[i].s-s <= onLineEps {
			delta += events[i].delta
			i++
		}
		if s <= startS+onLineEps {
			continue // already reflected in initialWinding at startS
		}
		if winding != 0 && s > prev {
			lo, hi := math.Max(prev, 0), math.Min(s, length)
			if hi > lo+eps {
				out = append(out, presimInterval{a: lo, b: hi})
			}
		}
		if s >= length {
			prev = length
			break
		}
		winding += delta
		prev = s
	}
	if winding != 0 && prev < length {
		lo := math.Max(prev, 0)
		if length > lo+eps {
			out = append(out, presimInterval{a: lo, b: length})
		}
	}
	return presimMergeIntervals(out)
}

type presimCoverageOptions struct {
	IncludeCoplanar bool
	CoplanarGapMil  float64
}

func presimPathUncoveredIntervals(path presimCoveragePath, adjacent []int, gndPlanes map[int]bool, boxesByLayer map[int][]presimAreaBox) []presimInterval {
	return presimPathUncoveredIntervalsWithOptions(path, adjacent, gndPlanes, boxesByLayer, presimCoverageOptions{})
}

func presimPathUncoveredIntervalsWithOptions(path presimCoveragePath, referenceLayers []int, gndPlanes map[int]bool, boxesByLayer map[int][]presimAreaBox, opts presimCoverageOptions) []presimInterval {
	for _, ref := range referenceLayers {
		if gndPlanes[ref] {
			return nil
		}
	}
	if len(path.points) < 2 || path.length <= netPathGeomEps {
		return nil
	}
	var refBoxes []presimAreaBox
	for _, layer := range referenceLayers {
		if layer == path.layer {
			continue // same-layer reference is handled only by the coplanar option
		}
		refBoxes = append(refBoxes, boxesByLayer[layer]...)
	}
	sameLayerBoxes := boxesByLayer[path.layer]
	var uncovered []presimInterval
	var localBuf []presimLocalEdge
	var candBuf []int32
	var segA, segB pcbXY
	var segU, segAPt [2]float64
	var segLen float64
	var regularCov, coplanarCov [][]presimInterval
	// coverAt reuses per-offset scratch lists and the shared local/candidate
	// buffers across segments to avoid per-segment slice allocations.
	coverAt := func(out [][]presimInterval, boxes []presimAreaBox, offs []float64, pad float64) [][]presimInterval {
		if cap(out) < len(offs) {
			out = make([][]presimInterval, len(offs))
		} else {
			out = out[:len(offs)]
		}
		for oi := range out {
			out[oi] = out[oi][:0]
		}
		if len(offs) == 0 || len(boxes) == 0 {
			return out
		}
		pad += netPathGeomEps
		minX, maxX := math.Min(segA.X, segB.X)-pad, math.Max(segA.X, segB.X)+pad
		minY, maxY := math.Min(segA.Y, segB.Y)-pad, math.Max(segA.Y, segB.Y)+pad
		for _, box := range boxes {
			if maxX < box.minX || minX > box.maxX || maxY < box.minY || minY > box.maxY {
				continue
			}
			if box.grid != nil {
				candBuf = box.grid.queryEdges(box.edges, minX, minY, maxX, maxY, candBuf)
				localBuf = localBuf[:0]
				for _, idx := range candBuf {
					localBuf = presimAppendTransformedEdge(localBuf, box.edges[idx], segAPt, segU)
				}
				deltaS := math.Min(1e-4, segLen/8)
				for oi, off := range offs {
					qx := segA.X - segU[1]*off + segU[0]*deltaS
					qy := segA.Y + segU[0]*off + segU[1]*deltaS
					w0 := box.grid.windingAt(box.edges, qx, qy)
					if cov := presimPolygonLineCoverageWithStart(localBuf, off, segLen, deltaS, w0); len(cov) > 0 {
						out[oi] = append(out[oi], cov...)
					}
				}
				continue
			}
			localBuf = presimTransformEdges(box.edges, segAPt, segU, localBuf[:0])
			for oi, off := range offs {
				if cov := presimPolygonLineCoverageLocal(localBuf, off, segLen); len(cov) > 0 {
					out[oi] = append(out[oi], cov...)
				}
			}
		}
		return out
	}
	cum := 0.0
	for i := 0; i+1 < len(path.points); i++ {
		segA, segB = path.points[i], path.points[i+1]
		segLen = math.Hypot(segB.X-segA.X, segB.Y-segA.Y)
		if segLen <= netPathGeomEps {
			continue
		}
		segU = [2]float64{(segB.X - segA.X) / segLen, (segB.Y - segA.Y) / segLen}
		segAPt = [2]float64{segA.X, segA.Y}
		var offsets [5]float64
		offsetCount := 1
		half := path.width / 2
		if half > 0 {
			offsets[0], offsets[1], offsets[2], offsets[3], offsets[4] = -half, -half/2, 0, half/2, half
			offsetCount = 5
		}
		regular := coverAt(regularCov, refBoxes, offsets[:offsetCount], half)
		regularCov = regular
		centerIdx := 0
		if offsetCount > 1 {
			centerIdx = 2
		}
		coveredAll := presimWidthCoveredIntervals(regular, centerIdx, offsetCount, segLen)
		if opts.IncludeCoplanar && len(sameLayerBoxes) > 0 {
			gap := opts.CoplanarGapMil
			if gap <= 0 {
				gap = pcbPresimCoplanarMaxGapMilDefault
			}
			base := math.Max(half, 0)
			probes := []float64{-(base + gap/2), -(base + gap), base + gap/2, base + gap}
			cov := coverAt(coplanarCov, sameLayerBoxes, probes, base+gap)
			coplanarCov = cov
			var coplanar []presimInterval
			for _, list := range cov {
				coplanar = append(coplanar, list...)
			}
			if len(coplanar) > 0 {
				coveredAll = presimMergeIntervals(append(coveredAll, coplanar...))
			}
		}
		for _, iv := range presimComplementIntervals(coveredAll, segLen) {
			uncovered = append(uncovered, presimInterval{a: cum + iv.a, b: cum + iv.b})
		}
		cum += segLen
	}
	return presimMergeIntervals(uncovered)
}

// presimUncoveredRun is one uncovered interval on a single track/arc primitive.
type presimUncoveredRun struct {
	pathIdx      int
	pathID       string
	layer        int
	pathLen      float64
	a, b         float64
	length       float64
	startPt      pcbXY
	endPt        pcbXY
	touchesStart bool
	touchesEnd   bool
	hasRef       bool
}

const presimRunConnectTolMil = 0.05

const (
	presimGraphDFSMaxEdges  = 128
	presimGraphDFSOpsBudget = 500000
)

type presimRunCell struct{ x, y int64 }

type presimRunGraph struct {
	nodes []pcbXY
	edges []presimRunEdge
	adj   [][]int
	grid  map[presimRunCell][]int
}

type presimRunEdge struct {
	runIdx       int
	u0, u1       float64
	nodeA, nodeB int
	length       float64
}

type presimRunSplit struct {
	u    float64
	node int
}

type presimChainSeg struct {
	edge     int
	fromNode int
}

type presimRunChain struct {
	length         float64
	layer          int
	startPrimitive string
	startPoint     pcbXY
	midPoint       pcbXY
	hasRef         bool
}

func presimRunNodeFor(g *presimRunGraph, p pcbXY) int {
	if g.grid == nil {
		g.grid = map[presimRunCell][]int{}
	}
	cell := presimRunCell{
		x: int64(math.Floor(p.X / presimRunConnectTolMil)),
		y: int64(math.Floor(p.Y / presimRunConnectTolMil)),
	}
	for dx := int64(-1); dx <= 1; dx++ {
		for dy := int64(-1); dy <= 1; dy++ {
			for _, idx := range g.grid[presimRunCell{x: cell.x + dx, y: cell.y + dy}] {
				if math.Hypot(g.nodes[idx].X-p.X, g.nodes[idx].Y-p.Y) <= presimRunConnectTolMil {
					return idx
				}
			}
		}
	}
	idx := len(g.nodes)
	g.nodes = append(g.nodes, p)
	g.grid[cell] = append(g.grid[cell], idx)
	return idx
}

// presimProjectOnPath projects p onto path and returns the arc-length
// parameter (from path start) and Euclidean distance to the polyline.
func presimProjectOnPath(path presimCoveragePath, p pcbXY) (s, dist float64, ok bool) {
	if len(path.points) < 2 {
		return 0, 0, false
	}
	best := math.Inf(1)
	bestS := 0.0
	cum := 0.0
	for i := 0; i+1 < len(path.points); i++ {
		a, b := path.points[i], path.points[i+1]
		l := math.Hypot(b.X-a.X, b.Y-a.Y)
		if l <= netPathGeomEps {
			continue
		}
		t := ((p.X-a.X)*(b.X-a.X) + (p.Y-a.Y)*(b.Y-a.Y)) / (l * l)
		if t < 0 {
			t = 0
		} else if t > 1 {
			t = 1
		}
		qx, qy := a.X+t*(b.X-a.X), a.Y+t*(b.Y-a.Y)
		d := math.Hypot(p.X-qx, p.Y-qy)
		if d < best {
			best, bestS = d, cum+t*l
		}
		cum += l
	}
	if math.IsInf(best, 1) {
		return 0, 0, false
	}
	return bestS, best, true
}

func presimChainFromSegments(g *presimRunGraph, segs []presimChainSeg, runs []presimUncoveredRun, paths []presimCoveragePath) (presimRunChain, bool) {
	if len(segs) == 0 {
		return presimRunChain{}, false
	}
	total := 0.0
	for _, s := range segs {
		total += g.edges[s.edge].length
	}
	if total <= netPathGeomEps {
		return presimRunChain{}, false
	}
	firstEdge := g.edges[segs[0].edge]
	firstRun := runs[firstEdge.runIdx]
	ch := presimRunChain{
		length: total, layer: firstRun.layer, startPrimitive: firstRun.pathID,
		hasRef: firstRun.hasRef,
	}
	startParam := firstRun.a + firstEdge.u0
	if segs[0].fromNode != firstEdge.nodeA {
		startParam = firstRun.a + firstEdge.u1
	}
	ch.startPoint = paths[firstRun.pathIdx].pointAt(startParam)
	half := total / 2
	acc := 0.0
	for i, s := range segs {
		e := g.edges[s.edge]
		r := runs[e.runIdx]
		if acc+e.length >= half-netPathGeomEps || i == len(segs)-1 {
			d := half - acc
			if d < 0 {
				d = 0
			} else if d > e.length {
				d = e.length
			}
			param := r.a + e.u0 + d
			if s.fromNode != e.nodeA {
				param = r.a + e.u1 - d
			}
			ch.midPoint = paths[r.pathIdx].pointAt(param)
			break
		}
		acc += e.length
	}
	return ch, true
}

func presimLongestGraphChain(g *presimRunGraph, compNodes, compEdges []int, runs []presimUncoveredRun, paths []presimCoveragePath) (presimRunChain, bool) {
	adj := make(map[int][]int, len(compNodes))
	for _, ei := range compEdges {
		e := g.edges[ei]
		adj[e.nodeA] = append(adj[e.nodeA], ei)
		adj[e.nodeB] = append(adj[e.nodeB], ei)
	}
	type parentInfo struct {
		parentNode, parentEdge int
	}
	farthest := func(start int, parents map[int]parentInfo) (int, float64) {
		dist := map[int]float64{start: 0}
		stack := []int{start}
		if parents != nil {
			parents[start] = parentInfo{-1, -1}
		}
		bestNode, bestDist := start, 0.0
		for len(stack) > 0 {
			cur := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			for _, ei := range adj[cur] {
				e := g.edges[ei]
				other := e.nodeA
				if other == cur {
					other = e.nodeB
				}
				if _, seen := dist[other]; seen {
					continue
				}
				dist[other] = dist[cur] + e.length
				if parents != nil {
					parents[other] = parentInfo{cur, ei}
				}
				if dist[other] > bestDist+1e-9 {
					bestDist, bestNode = dist[other], other
				}
				stack = append(stack, other)
			}
		}
		return bestNode, bestDist
	}
	treePath := func() []presimChainSeg {
		a, _ := farthest(compNodes[0], nil)
		parents := map[int]parentInfo{}
		b, _ := farthest(a, parents)
		var rev []presimChainSeg
		for cur := b; cur != a; {
			pi, ok := parents[cur]
			if !ok || pi.parentEdge < 0 {
				break
			}
			rev = append(rev, presimChainSeg{edge: pi.parentEdge, fromNode: pi.parentNode})
			cur = pi.parentNode
		}
		segs := make([]presimChainSeg, len(rev))
		for i := range rev {
			segs[i] = rev[len(rev)-1-i]
		}
		return segs
	}
	if len(compEdges) == len(compNodes)-1 {
		return presimChainFromSegments(g, treePath(), runs, paths)
	}
	pureCycle := len(compEdges) == len(compNodes)
	if pureCycle {
		for _, n := range compNodes {
			if len(adj[n]) != 2 {
				pureCycle = false
				break
			}
		}
	}
	if pureCycle {
		start := compNodes[0]
		cur, prevEdge := start, -1
		var segs []presimChainSeg
		for len(segs) <= len(compEdges) {
			nextEdge := -1
			for _, ei := range adj[cur] {
				if ei != prevEdge {
					nextEdge = ei
					break
				}
			}
			if nextEdge < 0 {
				break
			}
			segs = append(segs, presimChainSeg{edge: nextEdge, fromNode: cur})
			e := g.edges[nextEdge]
			next := e.nodeA
			if next == cur {
				next = e.nodeB
			}
			prevEdge, cur = nextEdge, next
			if cur == start {
				break
			}
		}
		if len(segs) == len(compEdges) {
			if ch, ok := presimChainFromSegments(g, segs, runs, paths); ok {
				return ch, true
			}
		}
	}
	if len(compEdges) <= presimGraphDFSMaxEdges {
		bestLen := -1.0
		var bestSegs []presimChainSeg
		visited := map[int]bool{}
		ops, aborted := 0, false
		var dfs func(cur int, length float64, segs []presimChainSeg)
		dfs = func(cur int, length float64, segs []presimChainSeg) {
			if aborted {
				return
			}
			ops++
			if ops > presimGraphDFSOpsBudget {
				aborted = true
				return
			}
			if length > bestLen+1e-9 {
				bestLen = length
				bestSegs = append(bestSegs[:0], segs...)
			}
			for _, ei := range adj[cur] {
				e := g.edges[ei]
				other := e.nodeA
				if other == cur {
					other = e.nodeB
				}
				if visited[other] {
					continue
				}
				visited[other] = true
				segs = append(segs, presimChainSeg{edge: ei, fromNode: cur})
				dfs(other, length+e.length, segs)
				segs = segs[:len(segs)-1]
				visited[other] = false
				if aborted {
					return
				}
			}
		}
		for _, start := range compNodes {
			visited[start] = true
			dfs(start, 0, nil)
			visited[start] = false
			if aborted {
				break
			}
		}
		if !aborted && len(bestSegs) > 0 {
			if ch, ok := presimChainFromSegments(g, bestSegs, runs, paths); ok {
				return ch, true
			}
		}
	}
	return presimChainFromSegments(g, treePath(), runs, paths)
}

// presimMergedCoverageChains builds a geometric connectivity graph of uncovered
// runs on the same net/layer, snapping endpoints within tolerance and adding
// T-junction split nodes when a run endpoint touches another run's interior.
// Chains follow the longest simple path through the component (tree diameter;
// small cyclic components use bounded traversal), so branches continue along
// their longest continuation instead of forcing a degree-2 stop.
func presimMergedCoverageChains(runs []presimUncoveredRun, paths []presimCoveragePath) []presimRunChain {
	if len(runs) == 0 {
		return nil
	}
	g := &presimRunGraph{}
	splits := make([][]presimRunSplit, len(runs))
	for i, r := range runs {
		p := paths[r.pathIdx]
		if len(p.points) < 2 {
			continue
		}
		s0, s1 := p.pointAt(r.a), p.pointAt(r.b)
		if r.touchesStart {
			s0 = p.points[0]
		}
		if r.touchesEnd {
			s1 = p.points[len(p.points)-1]
		}
		n0, n1 := presimRunNodeFor(g, s0), presimRunNodeFor(g, s1)
		splits[i] = append(splits[i],
			presimRunSplit{u: 0, node: n0},
			presimRunSplit{u: r.length, node: n1},
		)
	}
	// Endpoint-to-interior T junctions (endpoint-to-endpoint is handled by
	// node clustering within tolerance). Index run path bboxes in per-layer
	// grid cells so dense nets only test nearby candidates.
	type runSearchCell struct {
		layer  int
		cx, cy int64
	}
	const runSearchCellMil = 100.0
	runCells := map[runSearchCell][]int{}
	for j, rj := range runs {
		pj := paths[rj.pathIdx]
		if len(pj.points) < 2 {
			continue
		}
		minX, minY := math.Inf(1), math.Inf(1)
		maxX, maxY := math.Inf(-1), math.Inf(-1)
		for _, pt := range pj.points {
			minX, maxX = math.Min(minX, pt.X), math.Max(maxX, pt.X)
			minY, maxY = math.Min(minY, pt.Y), math.Max(maxY, pt.Y)
		}
		minX -= presimRunConnectTolMil
		minY -= presimRunConnectTolMil
		maxX += presimRunConnectTolMil
		maxY += presimRunConnectTolMil
		x0 := int64(math.Floor(minX / runSearchCellMil))
		x1 := int64(math.Floor(maxX / runSearchCellMil))
		y0 := int64(math.Floor(minY / runSearchCellMil))
		y1 := int64(math.Floor(maxY / runSearchCellMil))
		for cy := y0; cy <= y1; cy++ {
			for cx := x0; cx <= x1; cx++ {
				runCells[runSearchCell{layer: rj.layer, cx: cx, cy: cy}] = append(runCells[runSearchCell{layer: rj.layer, cx: cx, cy: cy}], j)
			}
		}
	}
	for i, r := range runs {
		p := paths[r.pathIdx]
		if len(p.points) < 2 {
			continue
		}
		var ports []pcbXY
		if r.touchesStart {
			ports = append(ports, p.points[0])
		}
		if r.touchesEnd {
			ports = append(ports, p.points[len(p.points)-1])
		}
		for _, port := range ports {
			cell := runSearchCell{
				layer: r.layer,
				cx:    int64(math.Floor(port.X / runSearchCellMil)),
				cy:    int64(math.Floor(port.Y / runSearchCellMil)),
			}
			for _, j := range runCells[cell] {
				if j == i {
					continue
				}
				rj := runs[j]
				if rj.layer != r.layer {
					continue
				}
				pj := paths[rj.pathIdx]
				s, dist, ok := presimProjectOnPath(pj, port)
				if !ok || dist > presimRunConnectTolMil {
					continue
				}
				if s < rj.a-presimRunConnectTolMil || s > rj.b+presimRunConnectTolMil {
					continue
				}
				u := s - rj.a
				if u < 0 {
					u = 0
				} else if u > rj.length {
					u = rj.length
				}
				splits[j] = append(splits[j], presimRunSplit{u: u, node: presimRunNodeFor(g, port)})
			}
		}
	}
	for i, r := range runs {
		sp := splits[i]
		if len(sp) < 2 {
			continue
		}
		sort.Slice(sp, func(a, b int) bool {
			if math.Abs(sp[a].u-sp[b].u) <= netPathGeomEps {
				return sp[a].node < sp[b].node
			}
			return sp[a].u < sp[b].u
		})
		uniq := sp[:0]
		for _, s := range sp {
			if len(uniq) > 0 && math.Abs(s.u-uniq[len(uniq)-1].u) <= netPathGeomEps {
				if s.node != uniq[len(uniq)-1].node {
					// Bridge coincident split coordinates that landed in
					// different clusters (zero-length connectivity edge).
					g.edges = append(g.edges, presimRunEdge{
						runIdx: i, u0: s.u, u1: s.u,
						nodeA: uniq[len(uniq)-1].node, nodeB: s.node, length: 0,
					})
				}
				continue
			}
			uniq = append(uniq, s)
		}
		for k := 0; k+1 < len(uniq); k++ {
			u0, u1 := uniq[k].u, uniq[k+1].u
			if u1-u0 <= netPathGeomEps || uniq[k].node == uniq[k+1].node {
				continue
			}
			g.edges = append(g.edges, presimRunEdge{
				runIdx: i, u0: u0, u1: u1,
				nodeA: uniq[k].node, nodeB: uniq[k+1].node, length: u1 - u0,
			})
		}
		_ = r
	}
	g.adj = make([][]int, len(g.nodes))
	for ei, e := range g.edges {
		g.adj[e.nodeA] = append(g.adj[e.nodeA], ei)
		g.adj[e.nodeB] = append(g.adj[e.nodeB], ei)
	}
	visitedNode := make([]bool, len(g.nodes))
	var chains []presimRunChain
	for n := 0; n < len(g.nodes); n++ {
		if visitedNode[n] || len(g.adj[n]) == 0 {
			continue
		}
		var compNodes, compEdges []int
		edgeSeen := map[int]bool{}
		queue := []int{n}
		visitedNode[n] = true
		for len(queue) > 0 {
			u := queue[0]
			queue = queue[1:]
			compNodes = append(compNodes, u)
			for _, ei := range g.adj[u] {
				if !edgeSeen[ei] {
					edgeSeen[ei] = true
					compEdges = append(compEdges, ei)
				}
				e := g.edges[ei]
				v := e.nodeA
				if v == u {
					v = e.nodeB
				}
				if !visitedNode[v] {
					visitedNode[v] = true
					queue = append(queue, v)
				}
			}
		}
		if ch, ok := presimLongestGraphChain(g, compNodes, compEdges, runs, paths); ok {
			chains = append(chains, ch)
		}
	}
	return chains
}

func findPresimReturnPathCoverage(in *pcbPreSimInput, cfg pcbPreSimConfig) []pcbCheckFinding {
	orderPos := map[int]int{}
	for i, l := range in.Stackup.Order {
		orderPos[l] = i
	}
	blindPlanes := presimBlindPlaneSet(in.Planes)
	allBoxesByLayer := presimBoxesByLayer(in.GNDFills)
	for l := range blindPlanes {
		delete(allBoxesByLayer, l)
	}
	referenceModel := cfg.ReferenceModel
	if referenceModel == "" {
		referenceModel = pcbPresimReferenceModelDefault
	}
	includeCoplanar := referenceModel == "adjacent-coplanar" || referenceModel == "nearest-plane"
	coverageOpts := presimCoverageOptions{
		IncludeCoplanar: includeCoplanar,
		CoplanarGapMil:  cfg.CoplanarMaxGapMil,
	}
	type referenceView struct {
		boxesByLayer map[int][]presimAreaBox
		fillLayers   []int
		fillNets     []string
		gndPlanes    map[int]bool
		planeLayers  []int
		planeNets    []string
	}
	buildView := func(allowed []string) referenceView {
		view := referenceView{
			boxesByLayer: map[int][]presimAreaBox{},
			gndPlanes:    map[int]bool{},
		}
		fillNetSet := map[string]bool{}
		for l, boxes := range allBoxesByLayer {
			for _, b := range boxes {
				if !presimReferenceNetAllowedList(b.area.Net, allowed) {
					continue
				}
				view.boxesByLayer[l] = append(view.boxesByLayer[l], b)
				if name := strings.TrimSpace(b.area.Net); name != "" {
					fillNetSet[name] = true
				}
			}
		}
		for l := range view.boxesByLayer {
			view.fillLayers = append(view.fillLayers, l)
		}
		sort.Ints(view.fillLayers)
		for n := range fillNetSet {
			view.fillNets = append(view.fillNets, n)
		}
		sort.Strings(view.fillNets)
		planeNetSet := map[string]bool{}
		for _, pl := range in.Planes {
			for _, n := range pl.Nets {
				if !presimReferenceNetAllowedList(n, allowed) {
					continue
				}
				view.gndPlanes[pl.Layer] = true
				if name := strings.TrimSpace(n); name != "" {
					planeNetSet[name] = true
				}
				break
			}
		}
		for l := range view.gndPlanes {
			view.planeLayers = append(view.planeLayers, l)
		}
		sort.Ints(view.planeLayers)
		for n := range planeNetSet {
			view.planeNets = append(view.planeNets, n)
		}
		sort.Strings(view.planeNets)
		return view
	}
	viewCache := map[string]referenceView{}
	viewFor := func(allowed []string) referenceView {
		key := strings.ToLower(strings.Join(presimNormalizeReferenceNets(allowed), "\x00"))
		if v, ok := viewCache[key]; ok {
			return v
		}
		v := buildView(allowed)
		viewCache[key] = v
		return v
	}
	// Default view (all GND-like nets) reused for all unscoped nets.
	defaultView := viewFor(nil)

	type coverageNet struct {
		paths   []presimCoveragePath
		layers  map[int]bool
		firstAt pcbXY
	}
	netsByNet := map[string]*coverageNet{}
	ensureNet := func(net string) *coverageNet {
		entry := netsByNet[net]
		if entry == nil {
			entry = &coverageNet{layers: map[int]bool{}}
			netsByNet[net] = entry
		}
		return entry
	}
	for _, t := range in.Tracks {
		net := strings.TrimSpace(t.Net)
		if !presimIsSignalNet(net) {
			continue
		}
		if _, ok := orderPos[t.Layer]; !ok {
			continue
		}
		length := segLen(t)
		if length <= netPathGeomEps {
			continue
		}
		entry := ensureNet(net)
		entry.layers[t.Layer] = true
		if entry.firstAt == (pcbXY{}) {
			entry.firstAt = pcbXY{round2((t.X1 + t.X2) / 2), round2((t.Y1 + t.Y2) / 2)}
		}
		entry.paths = append(entry.paths, presimCoveragePath{
			id: t.ID, kind: "track", layer: t.Layer, width: t.Width,
			points: []pcbXY{{X: t.X1, Y: t.Y1}, {X: t.X2, Y: t.Y2}}, length: length,
		})
	}
	for _, a := range in.Arcs {
		net := strings.TrimSpace(a.Net)
		if !presimIsSignalNet(net) {
			continue
		}
		if _, ok := orderPos[a.Layer]; !ok {
			continue
		}
		curve, _, err := flattenNetPathArc(a)
		if err != nil || len(curve) < 2 {
			continue
		}
		points := make([]pcbXY, 0, len(curve))
		pathLen := 0.0
		for i, p := range curve {
			points = append(points, pcbXY{X: p.x, Y: p.y})
			if i > 0 {
				pathLen += math.Hypot(p.x-curve[i-1].x, p.y-curve[i-1].y)
			}
		}
		if pathLen <= netPathGeomEps {
			continue
		}
		entry := ensureNet(net)
		entry.layers[a.Layer] = true
		if entry.firstAt == (pcbXY{}) {
			entry.firstAt = pcbXY{round2(points[0].X), round2(points[0].Y)}
		}
		entry.paths = append(entry.paths, presimCoveragePath{
			id: a.ID, kind: "arc", layer: a.Layer, width: a.Width, points: points, length: pathLen,
		})
	}

	netNames := make([]string, 0, len(netsByNet))
	for n := range netsByNet {
		netNames = append(netNames, n)
	}
	sort.Strings(netNames)
	viasByNet := map[string][]pcbViaP{}
	for _, v := range in.Vias {
		if n := strings.TrimSpace(v.Net); n != "" {
			viasByNet[n] = append(viasByNet[n], v)
		}
	}

	var out []pcbCheckFinding
	for _, net := range netNames {
		entry := netsByNet[net]
		allowedRefs, refScope, refDomainKey := presimEffectiveReferenceNets(net, cfg)
		view := defaultView
		if len(allowedRefs) > 0 {
			view = viewFor(allowedRefs)
		}
		viaList := viasByNet[net]
		totalLength, uncoveredLength := 0.0, 0.0
		maxRunMil := 0.0
		gapLayer := 0
		gapPrimitive := ""
		var gapStart, gapPoint pcbXY
		noAdjacentRef := false
		gapOnKnownRef := false
		judgedLayers := map[int]bool{}
		blindSkippedLayers := map[int]bool{}
		blindSkippedPaths := 0
		var runs []presimUncoveredRun
		for pathIdx, path := range entry.paths {
			if _, ok := orderPos[path.layer]; !ok {
				continue
			}
			adjacent := presimAdjacentLayers(path.layer, in.Stackup.Order)
			if blindPlanes[path.layer] || presimAdjacentBlind(adjacent, blindPlanes) {
				blindSkippedLayers[path.layer] = true
				blindSkippedPaths++
				continue
			}
			refLayers := adjacent
			if referenceModel == "nearest-plane" {
				refLayers = make([]int, 0, len(in.Stackup.Order))
				for _, l := range in.Stackup.Order {
					if l == path.layer || blindPlanes[l] {
						continue
					}
					refLayers = append(refLayers, l)
				}
			}
			judgedLayers[path.layer] = true
			hasRefForLayer := false
			for _, adj := range refLayers {
				if view.gndPlanes[adj] || len(view.boxesByLayer[adj]) > 0 {
					hasRefForLayer = true
					break
				}
			}
			if !hasRefForLayer && includeCoplanar && len(view.boxesByLayer[path.layer]) > 0 {
				hasRefForLayer = true
			}
			if !hasRefForLayer {
				noAdjacentRef = true
			}
			totalLength += path.length
			uncovered := presimPathUncoveredIntervalsWithOptions(path, refLayers, view.gndPlanes, view.boxesByLayer, coverageOpts)
			for _, iv := range uncovered {
				runLen := iv.b - iv.a
				uncoveredLength += runLen
				runs = append(runs, presimUncoveredRun{
					pathIdx: pathIdx, pathID: path.id, layer: path.layer, pathLen: path.length,
					a: iv.a, b: iv.b, length: runLen,
					startPt: path.pointAt(iv.a), endPt: path.pointAt(iv.b),
					touchesStart: iv.a <= netPathGeomEps,
					touchesEnd:   iv.b >= path.length-netPathGeomEps,
					hasRef:       hasRefForLayer,
				})
				if run := iv.b - iv.a; run > maxRunMil+netPathGeomEps {
					maxRunMil = run
					gapLayer, gapPrimitive = path.layer, path.id
					gapStart = path.pointAt(iv.a)
					gapPoint = path.pointAt((iv.a + iv.b) / 2)
					gapOnKnownRef = hasRefForLayer
				}
			}
		}
		// Merge contiguous uncovered runs across end-to-end connected same-net
		// same-layer primitives so a split polyline does not understate the run.
		for _, chain := range presimMergedCoverageChains(runs, entry.paths) {
			if chain.length > maxRunMil+netPathGeomEps {
				maxRunMil = chain.length
				gapLayer = chain.layer
				gapPrimitive = chain.startPrimitive
				gapStart = chain.startPoint
				gapPoint = chain.midPoint
				gapOnKnownRef = chain.hasRef
			}
		}
		if totalLength <= netPathGeomEps {
			continue
		}
		layers := make([]int, 0, len(judgedLayers))
		for l := range judgedLayers {
			layers = append(layers, l)
		}
		sort.Ints(layers)
		layerChange := len(layers) > 1 || len(viaList) > 0
		gapOverBudget := maxRunMil >= cfg.MinReferenceGapMil-pcbRuleEps
		if !gapOverBudget && !(noAdjacentRef && layerChange) {
			continue
		}
		var reasons []string
		if gapOverBudget {
			reasons = append(reasons, fmt.Sprintf("longest contiguous uncovered run %.1fmil >= %.0fmil budget", maxRunMil, cfg.MinReferenceGapMil))
		}
		if noAdjacentRef {
			reasons = append(reasons, "no adjacent GND fill/plane copper under one or more signal layers")
		}
		evidence := map[string]any{
			"classification":          "reference-coverage-materialized",
			"coverageSource":          "materialized-fill-polygons+plane-layers",
			"coverageModel":           "exact-interval-intersection",
			"routedLengthMil":         round2(totalLength),
			"uncoveredLengthMil":      round2(uncoveredLength),
			"maxUncoveredRunMil":      round2(maxRunMil),
			"minGapBudgetMil":         cfg.MinReferenceGapMil,
			"widthAware":              true,
			"widthOffsets":            "center, ±width/4, ±width/2; covered = centerline AND >=3/5 offsets",
			"arcsIncluded":            true,
			"layers":                  layers,
			"viaCount":                len(viaList),
			"stackupOrderTopToBottom": in.Stackup.Order,
			"gndFillLayers":           view.fillLayers,
			"gndFillNets":             view.fillNets,
			"gndPlaneLayers":          view.planeLayers,
			"gndPlaneNets":            view.planeNets,
			"referenceModel":          referenceModel,
			"referenceNetScope":       refScope,
		}
		if len(allowedRefs) > 0 {
			evidence["referenceNets"] = allowedRefs
		}
		if refDomainKey != "" {
			evidence["referenceDomainKey"] = refDomainKey
		}
		if blindSkippedPaths > 0 {
			skipped := make([]int, 0, len(blindSkippedLayers))
			for l := range blindSkippedLayers {
				skipped = append(skipped, l)
			}
			sort.Ints(skipped)
			evidence["blindPlaneSkippedPaths"] = blindSkippedPaths
			evidence["blindPlaneSkippedLayers"] = skipped
		}
		at := entry.firstAt
		if gapPrimitive != "" {
			at = gapPoint
			evidence["gapLayer"] = gapLayer
			evidence["gapPrimitive"] = gapPrimitive
			evidence["gapStart"] = fmt.Sprintf("%.1f,%.1f", gapStart.X, gapStart.Y)
		}
		conf := "medium"
		if gapOnKnownRef {
			conf = "high"
		}
		prims := []string{}
		if gapPrimitive != "" {
			prims = append(prims, gapPrimitive)
		}
		for _, v := range viaList {
			if v.ID != "" && len(prims) < 8 {
				prims = append(prims, v.ID)
			}
		}
		f := presimFinding("return-path-risk", "return-path", net,
			fmt.Sprintf("signal net %s reference coverage risk: %s (exact materialized GND fill polygon interval intersection + GND planes) — return current sees a reference gap/split",
				net, strings.Join(reasons, "; ")),
			fmt.Sprintf("在 %s 参考欠覆盖区（layer %d，约 %.0f,%.0f）补 GND 铺铜/填充并重铺，或改走连续 GND 参考层；换层处加 GND 缝合过孔，修改后重跑 pcb drc 与 pcb check --pre-sim", net, gapLayer, gapPoint.X, gapPoint.Y),
			"geometry", conf, evidence)
		f.At = &at
		if len(prims) > 0 {
			f.Primitives = prims
		}
		out = append(out, f)
	}
	return out
}

// findPresimReturnPathByLayers is the documented fallback when materialized
// pour fills are unavailable: verified stackup order + GND pour/plane layer
// presence only (cannot detect a split inside a poured boundary).
func findPresimReturnPathByLayers(in *pcbPreSimInput, cfg pcbPreSimConfig) []pcbCheckFinding {
	orderPos := map[int]int{}
	for i, l := range in.Stackup.Order {
		orderPos[l] = i
	}
	blindPlanes := presimBlindPlaneSet(in.Planes)
	type fallbackRefSet struct {
		gndByLayer map[int]bool
		refs       []int
		refsIDs    []int
		refNets    []string
	}
	buildRefs := func(allowed []string) fallbackRefSet {
		out := fallbackRefSet{gndByLayer: map[int]bool{}}
		refNetSet := map[string]bool{}
		for _, p := range in.Pours {
			if presimReferenceNetAllowedList(p.Net, allowed) {
				out.gndByLayer[p.Layer] = true
				if n := strings.TrimSpace(p.Net); n != "" {
					refNetSet[n] = true
				}
			}
		}
		for _, pl := range in.Planes {
			for _, n := range pl.Nets {
				if presimReferenceNetAllowedList(n, allowed) {
					out.gndByLayer[pl.Layer] = true
					if name := strings.TrimSpace(n); name != "" {
						refNetSet[name] = true
					}
				}
			}
		}
		for n := range refNetSet {
			out.refNets = append(out.refNets, n)
		}
		sort.Strings(out.refNets)
		for l := range out.gndByLayer {
			if _, ok := orderPos[l]; ok {
				out.refs = append(out.refs, l)
			}
		}
		sort.Slice(out.refs, func(i, j int) bool { return orderPos[out.refs[i]] < orderPos[out.refs[j]] })
		out.refsIDs = append([]int(nil), out.refs...)
		return out
	}
	refCache := map[string]fallbackRefSet{}
	refsFor := func(allowed []string) fallbackRefSet {
		if len(allowed) == 0 {
			return buildRefs(nil)
		}
		key := strings.ToLower(strings.Join(presimNormalizeReferenceNets(allowed), "\x00"))
		if v, ok := refCache[key]; ok {
			return v
		}
		v := buildRefs(allowed)
		refCache[key] = v
		return v
	}
	netTracks := collectPresimNetStats(in)
	viasByNet := map[string][]pcbViaP{}
	for _, v := range in.Vias {
		if n := strings.TrimSpace(v.Net); n != "" {
			viasByNet[n] = append(viasByNet[n], v)
		}
	}
	nets := make([]string, 0, len(netTracks))
	for n := range netTracks {
		if presimIsSignalNet(n) {
			nets = append(nets, n)
		}
	}
	sort.Strings(nets)

	var out []pcbCheckFinding
	for _, net := range nets {
		stats := netTracks[net]
		allowedRefs, refScope, refDomainKey := presimEffectiveReferenceNets(net, cfg)
		refData := refsFor(allowedRefs)
		viaList := viasByNet[net]
		var layers []int
		blindSkippedLayers := map[int]bool{}
		for _, l := range presimLayerList(stats.layers) {
			if _, ok := orderPos[l]; !ok {
				continue
			}
			if len(blindPlanes) > 0 {
				adjacent := presimAdjacentLayers(l, in.Stackup.Order)
				if blindPlanes[l] || presimAdjacentBlind(adjacent, blindPlanes) || !presimLayerHasAdjacentGND(l, in.Stackup.Order, refData.gndByLayer) {
					blindSkippedLayers[l] = true
					continue
				}
			}
			layers = append(layers, l)
		}
		if len(layers) == 0 {
			continue
		}
		layerChange := len(layers) > 1 || len(viaList) > 0
		evidence := map[string]any{
			"classification": "reference-layer-adjacency",
			"coverageSource": "layer-presence-fallback",
			"layers":         layers, "viaCount": len(viaList),
			"stackupOrderTopToBottom": in.Stackup.Order,
			"gndReferenceLayers":      refData.refsIDs,
			"gndReferenceNets":        refData.refNets,
			"referenceNetScope":       refScope,
		}
		if len(allowedRefs) > 0 {
			evidence["referenceNets"] = allowedRefs
		}
		if refDomainKey != "" {
			evidence["referenceDomainKey"] = refDomainKey
		}
		if len(blindSkippedLayers) > 0 {
			skipped := make([]int, 0, len(blindSkippedLayers))
			for l := range blindSkippedLayers {
				skipped = append(skipped, l)
			}
			sort.Ints(skipped)
			evidence["blindPlaneSkippedLayers"] = skipped
		}
		at := stats.firstAt
		if len(viaList) > 0 {
			at = pcbXY{round2(viaList[0].X), round2(viaList[0].Y)}
		}
		prims := presimPrimitives(stats, viaList, 8)

		if len(refData.refs) == 0 {
			if !layerChange {
				continue
			}
			evidence["classification"] = "no-gnd-reference-layer"
			f := presimFinding("return-path-risk", "return-path", net,
				fmt.Sprintf("signal net %s spans layer(s) %v with %d via(s) but no GND pour or GND-bound PLANE is visible on any copper layer — return current has no reference surface", net, layers, len(viaList)),
				fmt.Sprintf("为 %s 铺设连续 GND 参考铺铜/地平面；换层过孔旁增加 GND 缝合过孔，修改后重跑 pcb drc 与 pcb check --pre-sim", net),
				"geometry", "medium", evidence)
			f.At = &at
			if len(prims) > 0 {
				f.Primitives = prims
			}
			out = append(out, f)
			continue
		}

		refsForNet := map[int]bool{}
		maxDist, worstLayer, worstRef := 0, 0, 0
		for _, layer := range layers {
			pos := orderPos[layer]
			bestRef, bestDist := 0, math.MaxInt
			for _, r := range refData.refs {
				d := pos - orderPos[r]
				if d < 0 {
					d = -d
				}
				if d < bestDist {
					bestRef, bestDist = r, d
				}
			}
			refsForNet[bestRef] = true
			if bestDist > maxDist {
				maxDist, worstLayer, worstRef = bestDist, layer, bestRef
			}
		}
		var reasons []string
		if maxDist > 1 {
			reasons = append(reasons, fmt.Sprintf("layer %d is %d layer(s) from nearest GND reference layer %d (adjacent-only heuristic)", worstLayer, maxDist, worstRef))
		}
		if len(layers) > 1 && len(refsForNet) > 1 {
			rs := make([]int, 0, len(refsForNet))
			for r := range refsForNet {
				rs = append(rs, r)
			}
			sort.Slice(rs, func(i, j int) bool { return orderPos[rs[i]] < orderPos[rs[j]] })
			reasons = append(reasons, fmt.Sprintf("nearest GND reference changes across layers %v", rs))
			evidence["nearestGndReferences"] = rs
		}
		if len(reasons) == 0 {
			continue
		}
		evidence["maxReferenceDistanceLayers"] = maxDist
		f := presimFinding("return-path-risk", "return-path", net,
			fmt.Sprintf("signal net %s reference-layer risk: %s — based on verified copper stackup order + GND pour/plane layer presence (materialized fill geometry unavailable; split gaps not sampled)", net, strings.Join(reasons, "; ")),
			fmt.Sprintf("把 %s 换到紧邻连续 GND 平面的层，或在换层过孔 (%.0f, %.0f) 附近 1mm 内增加 GND 缝合孔，并确认没有跨越地平面分割；修改后重跑 pcb drc 与 pcb check --pre-sim", net, at.X, at.Y),
			"geometry", "medium", evidence)
		f.At = &at
		if len(prims) > 0 {
			f.Primitives = prims
		}
		out = append(out, f)
	}
	return out
}

// ── 3. power-noise-risk: analog rail decoupling / routing ───────────────────

func findPresimPowerNoise(in *pcbPreSimInput, cfg pcbPreSimConfig) []pcbCheckFinding {
	if !presimRuleEnabled(cfg, "power-noise-risk") {
		return nil
	}
	netTracks := collectPresimNetStats(in)
	padsByNet := map[string][]pcbPadP{}
	padsByDesig := map[string][]pcbPadP{}
	for _, p := range in.Pads {
		if n := strings.TrimSpace(p.Net); n != "" && !presimGroundNet(n) {
			padsByNet[n] = append(padsByNet[n], p)
		}
		if d := strings.TrimSpace(p.Designator); d != "" {
			padsByDesig[d] = append(padsByDesig[d], p)
		}
	}
	netSet := map[string]bool{}
	for n := range netTracks {
		netSet[n] = true
	}
	for n := range padsByNet {
		netSet[n] = true
	}
	nets := make([]string, 0, len(netSet))
	for n := range netSet {
		nets = append(nets, n)
	}
	sort.Strings(nets)
	widths := netClassWidthTable(presimRules(in.Rules))
	branchSpec := widths[rolePowerBranch]
	var out []pcbCheckFinding

	for _, net := range nets {
		decl, declared := cfg.NetDeclarations[net]
		if declared {
			if decl.Type != "analog_sensitive" {
				continue
			}
		} else if !cfg.IncludeNameHeuristics || !presimIsAnalogNet(net) {
			continue
		}
		source, confidence := "name-heuristic", "low"
		classNote := "name-heuristic classification"
		evidence := map[string]any{
			"analogRail": true, "classification": "analog-rail-name-heuristic",
		}
		if declared {
			source, confidence = "declared", "medium"
			if decl.TrackWidthMil > 0 || decl.MaxLengthMil > 0 {
				confidence = "high"
			}
			classNote = "declared analog_sensitive via pre-sim netDeclarations"
			evidence["classification"] = "declared-analog-sensitive"
			evidence["declarationType"] = "analog_sensitive"
			if decl.CurrentA > 0 {
				evidence["currentA"] = decl.CurrentA
			}
		}
		widthBudget, widthBudgetSource := branchSpec, "branch-class-spec"
		if declared && decl.TrackWidthMil > 0 {
			widthBudget, widthBudgetSource = decl.TrackWidthMil, "declared-trackWidthMil"
		}
		lengthBudget, lengthBudgetSource := cfg.AnalogRailMaxLengthMil, "config-default"
		if declared && decl.MaxLengthMil > 0 {
			lengthBudget, lengthBudgetSource = decl.MaxLengthMil, "declared-maxLengthMil"
		}
		evidence["lengthBudgetMil"] = round2(lengthBudget)
		evidence["lengthBudgetSource"] = lengthBudgetSource
		if widthBudget > 0 {
			evidence["widthBudgetMil"] = round2(widthBudget)
			evidence["widthBudgetSource"] = widthBudgetSource
		}
		var issues, suggestions []string
		var prims []string
		var at *pcbXY
		setAt := func(x, y float64) {
			if at == nil {
				at = &pcbXY{round2(x), round2(y)}
			}
		}
		stats := netTracks[net]
		length, lengthSource, lengthOK := presimMeasuredLength(in, netTracks, net)
		if lengthOK {
			evidence["routedLengthMil"] = round2(length)
			evidence["lengthSource"] = lengthSource
		}
		explicitViolation := false
		if lengthOK && length > lengthBudget+pcbRuleEps {
			explicitViolation = declared && decl.MaxLengthMil > 0
			issues = append(issues, fmt.Sprintf("routed %.1fmil (> %.0fmil analog-rail budget)", length, lengthBudget))
			if stats != nil {
				setAt(stats.firstAt.X, stats.firstAt.Y)
			}
			suggestions = append(suggestions, fmt.Sprintf("缩短 %s 模拟电源走线或改为局部铺铜（≤%.0fmil，线宽 ≥%.1fmil）", net, lengthBudget, widthBudget))
		}
		if stats != nil && stats.minWidth > 0 && widthBudget > 0 && stats.minWidth < widthBudget-pcbWidthTolMil {
			explicitViolation = explicitViolation || (declared && decl.TrackWidthMil > 0)
			issues = append(issues, fmt.Sprintf("narrowest track %.1fmil < %.1fmil width budget", stats.minWidth, widthBudget))
			evidence["minWidthMil"] = round2(stats.minWidth)
			for _, t := range stats.tracks {
				if t.Width > 0 && t.Width <= stats.minWidth+0.01 {
					setAt((t.X1+t.X2)/2, (t.Y1+t.Y2)/2)
					if t.ID != "" {
						prims = append(prims, t.ID)
					}
					break
				}
			}
			suggestions = append(suggestions, fmt.Sprintf("把 %s 细走线加宽到 ≥%.1fmil 或改局部铺铜供电", net, widthBudget))
		}
		if in.PoursKnown && stats != nil && lengthOK && length > 0 && !isGlobalNet(net) && !presimHasPourOrPlane(net, in) {
			issues = append(issues, "no same-net pour/plane visible")
			evidence["pourOrPlaneVisible"] = false
			suggestions = append(suggestions, fmt.Sprintf("为 %s 增加局部电源铺铜并确保负载端有完整地回流", net))
		}

		var icPads []pcbPadP
		for _, p := range padsByNet[net] {
			if presimAnalogICRefRe.MatchString(strings.TrimSpace(p.Designator)) {
				icPads = append(icPads, p)
			}
		}
		sort.SliceStable(icPads, func(i, j int) bool {
			if icPads[i].Designator != icPads[j].Designator {
				return icPads[i].Designator < icPads[j].Designator
			}
			return icPads[i].Number < icPads[j].Number
		})
		if len(icPads) > 0 {
			evidence["analogIcPinCount"] = len(icPads)
			type capCandidate struct {
				desig string
				pad   pcbPadP
				dist  float64
				pin   pcbPadP
			}
			var best *capCandidate
			capCount := 0
			for des, ps := range padsByDesig {
				if !scoreCapRe.MatchString(des) {
					continue
				}
				hasGnd := false
				for _, q := range ps {
					if presimGroundNet(q.Net) {
						hasGnd = true
						break
					}
				}
				if !hasGnd {
					continue
				}
				for _, p := range padsByNet[net] {
					if strings.TrimSpace(p.Designator) != des {
						continue
					}
					capCount++
					for _, ip := range icPads {
						d := math.Hypot(ip.X-p.X, ip.Y-p.Y)
						if best == nil || d < best.dist {
							best = &capCandidate{desig: des, pad: p, dist: d, pin: ip}
						}
					}
				}
			}
			evidence["decouplingCapCount"] = capCount
			if capCount == 0 {
				issues = append(issues, "no C*/GND decoupling capacitor on this analog rail")
				ip := icPads[0]
				setAt(ip.X, ip.Y)
				suggestions = append(suggestions, fmt.Sprintf("在 %s 的 %s 引脚 (%.0f, %.0f) 旁增加 C*/GND 去耦电容（如 100nF+1uF）并把地端就近回到地平面", net, presimPadRef(ip), ip.X, ip.Y))
			} else if best != nil {
				evidence["nearestDecapMil"] = round2(best.dist)
				evidence["nearestDecapCap"] = best.desig
				evidence["nearestDecapPinRef"] = presimPadRef(best.pin)
				evidence["decapBudgetMil"] = cfg.DecapMaxMil
				// Existing decap-too-far WARN owns global-rail U*-pin decaps from
				// measureDecaps; avoid emitting the same heuristic twice.
				coveredByExistingDecap := false
				if isGlobalNet(net) {
					for _, ip := range icPads {
						if scoreICRe.MatchString(strings.TrimSpace(ip.Designator)) {
							coveredByExistingDecap = true
							break
						}
					}
				}
				if best.dist > cfg.DecapMaxMil+pcbRuleEps && !coveredByExistingDecap {
					issues = append(issues, fmt.Sprintf("nearest decoupling cap %s is %.0fmil from nearest analog IC pin %s (> %.0fmil budget)", best.desig, best.dist, presimPadRef(best.pin), cfg.DecapMaxMil))
					setAt(best.pad.X, best.pad.Y)
					suggestions = append(suggestions, fmt.Sprintf("将 %s 移近 %s 的 %s 引脚 (%.0f, %.0f) 至 ≤%.0fmil，两端走短而宽且地端就近打过孔", best.desig, net, presimPadRef(best.pin), best.pin.X, best.pin.Y, cfg.DecapMaxMil))
				}
			}
		}
		if len(issues) == 0 {
			continue
		}
		if len(suggestions) == 0 {
			suggestions = append(suggestions, fmt.Sprintf("检查 %s 的模拟电源去耦与走线/铺铜，修改后重跑 pcb drc 与 pcb check --pre-sim", net))
		}
		f := presimFinding("power-noise-risk", "power-noise", net,
			fmt.Sprintf("analog supply net %s (%s): %s — sensitive analog rails need tight decoupling and low-inductance routing", net, classNote, strings.Join(issues, "; ")),
			strings.Join(suggestions, "；"),
			source, confidence, evidence)
		if explicitViolation {
			f.Severity = "high"
		}
		if at != nil {
			f.At = at
		}
		if len(prims) > 0 {
			f.Primitives = prims
		}
		out = append(out, f)
	}
	return out
}

// ── 4. thermal-risk: explicit high-current input with no pour + narrow copper ─

// presimIPC2221WidthMil derives the required track width (mil) for a declared
// current using the IPC-2221 internal/external curve:
// I = k * ΔT^0.44 * A^0.725 (A in mil²), width = A / copper thickness.
func presimIPC2221WidthMil(currentA, thicknessOz, tempRiseC float64, internal bool) float64 {
	if currentA <= 0 || thicknessOz <= 0 || tempRiseC <= 0 {
		return 0
	}
	k := 0.048
	if internal {
		k = 0.024
	}
	areaMil2 := math.Pow(currentA/(k*math.Pow(tempRiseC, 0.44)), 1/0.725)
	return areaMil2 / (thicknessOz * pcbPresimCopperMilPerOz)
}

func presimTrackIsOuterLayer(layer int, stackup pcbStackupInfo) bool {
	if stackup.OrderKnown && len(stackup.Order) > 0 {
		return layer == stackup.Order[0] || layer == stackup.Order[len(stackup.Order)-1]
	}
	return layer == 1 || layer == 2
}

// presimCopperThicknessOz resolves the outer/inner copper weights used by the
// IPC-2221 currentA width derivation. Explicit per-side values win; 0 inherits
// CurrentCopperThicknessOz (itself defaulting to 1oz).
func presimCopperThicknessOz(cfg pcbPreSimConfig) (outer, inner float64) {
	base := cfg.CurrentCopperThicknessOz
	if base <= 0 {
		base = pcbPresimCopperThicknessOzDefault
	}
	outer, inner = cfg.CurrentOuterCopperThicknessOz, cfg.CurrentInnerCopperThicknessOz
	if outer <= 0 {
		outer = base
	}
	if inner <= 0 {
		inner = base
	}
	return outer, inner
}

func findPresimThermal(in *pcbPreSimInput, cfg pcbPreSimConfig) []pcbCheckFinding {
	if !presimRuleEnabled(cfg, "thermal-risk") {
		return nil
	}
	// Without a known pour inventory we cannot prove "no pour" — stay unknown.
	if !in.PoursKnown {
		return nil
	}
	widths := netClassWidthTable(presimRules(in.Rules))
	highSpec := widths[roleHighCurrent]
	if highSpec <= 0 {
		return nil
	}
	netTracks := collectPresimNetStats(in)
	candidate := map[string]bool{}
	for net, d := range cfg.NetDeclarations {
		if d.Type == "high_current" {
			candidate[net] = true
		}
	}
	if cfg.IncludeNameHeuristics {
		for n := range netTracks {
			if !presimIsHighCurrentInputNet(n) {
				continue
			}
			if d, ok := cfg.NetDeclarations[n]; ok && d.Type != "high_current" {
				continue // explicit declaration for another class wins
			}
			candidate[n] = true
		}
	}
	nets := make([]string, 0, len(candidate))
	for n := range candidate {
		nets = append(nets, n)
	}
	sort.Strings(nets)
	var out []pcbCheckFinding
	for _, net := range nets {
		decl, declared := cfg.NetDeclarations[net]
		if declared && decl.Type != "high_current" {
			continue
		}
		stats := netTracks[net]
		if stats == nil {
			continue
		}
		hasPour := presimHasPourOrPlane(net, in)
		explicitWidth := declared && decl.TrackWidthMil > 0
		derivedCurrent := declared && !explicitWidth && decl.CurrentA > 0
		needWidth := highSpec * cfg.HighCurrentWidthScale
		requiredSource := "heuristic-scale-of-class-spec"
		outerReq, innerReq := 0.0, 0.0
		outerOz, innerOz := presimCopperThicknessOz(cfg)
		if explicitWidth {
			needWidth = decl.TrackWidthMil
			requiredSource = "declared-trackWidthMil"
		} else if derivedCurrent {
			outerReq = presimIPC2221WidthMil(decl.CurrentA, outerOz, cfg.CurrentMaxTempRiseC, false)
			innerReq = presimIPC2221WidthMil(decl.CurrentA, innerOz, cfg.CurrentMaxTempRiseC, true)
			requiredSource = "currentA-ipc2221"
		}
		// A visible pour carries the current; only an explicit declared width
		// requirement is still checked against routed tracks in that case.
		if !explicitWidth && hasPour {
			continue
		}
		var narrowLen, narrowMin float64
		narrowMin = math.Inf(1)
		var narrowAt pcbXY
		narrowID := ""
		narrowLayer := 0
		for _, t := range stats.tracks {
			if t.Width <= 0 {
				continue
			}
			reqWidth := highSpec * cfg.HighCurrentWidthScale
			if explicitWidth {
				reqWidth = decl.TrackWidthMil
			} else if derivedCurrent {
				if presimTrackIsOuterLayer(t.Layer, in.Stackup) {
					reqWidth = outerReq
				} else {
					reqWidth = innerReq
				}
			}
			if t.Width >= reqWidth-pcbWidthTolMil {
				continue
			}
			l := segLen(t)
			narrowLen += l
			if t.Width < narrowMin {
				narrowMin = t.Width
				needWidth = reqWidth
				narrowLayer = t.Layer
				narrowAt = pcbXY{round2((t.X1 + t.X2) / 2), round2((t.Y1 + t.Y2) / 2)}
				narrowID = t.ID
			}
		}
		if narrowLen <= cfg.ThermalMinNarrowLengthMil+pcbRuleEps {
			continue
		}
		prims := []string{}
		if narrowID != "" {
			prims = append(prims, narrowID)
		}
		at := narrowAt
		source, confidence := "name-heuristic", "low"
		classNote := "no declared current data; name-heuristic input-rail classification"
		evidence := map[string]any{
			"assumedCurrentDeclared": false,
			"classification":         "high-current-input-name-heuristic",
			"pourOrPlaneVisible":     hasPour,
			"narrowLengthMil":        round2(narrowLen),
			"thinnestWidthMil":       round2(narrowMin),
			"requiredWidthMil":       round2(needWidth),
			"requiredWidthSource":    requiredSource,
			"highCurrentSpecMil":     round2(highSpec),
			"widthScale":             cfg.HighCurrentWidthScale,
		}
		if derivedCurrent {
			evidence["outerLayerRequiredWidthMil"] = round2(outerReq)
			evidence["innerLayerRequiredWidthMil"] = round2(innerReq)
			evidence["currentCopperThicknessOz"] = cfg.CurrentCopperThicknessOz
			evidence["outerCopperThicknessOz"] = outerOz
			evidence["innerCopperThicknessOz"] = innerOz
			evidence["currentMaxTempRiseC"] = cfg.CurrentMaxTempRiseC
			evidence["narrowLayer"] = narrowLayer
			evidence["currentWidthFormula"] = "IPC-2221 I=k*dT^0.44*A^0.725 (k=0.048 outer, 0.024 inner)"
		}
		if declared {
			source, confidence = "declared", "medium"
			if explicitWidth {
				confidence = "high"
			}
			classNote = "declared high_current via pre-sim netDeclarations"
			evidence["classification"] = "declared-high-current"
			evidence["declarationType"] = "high_current"
			if decl.CurrentA > 0 {
				evidence["currentA"] = decl.CurrentA
				evidence["assumedCurrentDeclared"] = true
				classNote += fmt.Sprintf(" (declared current %.2fA)", decl.CurrentA)
			}
			if explicitWidth {
				evidence["declaredTrackWidthMil"] = decl.TrackWidthMil
			}
		}
		widthNote := fmt.Sprintf("%.1fmil = %.2f× %.2fmil high-current spec", needWidth, cfg.HighCurrentWidthScale, highSpec)
		switch {
		case explicitWidth:
			widthNote = fmt.Sprintf("%.1fmil (declared trackWidthMil)", needWidth)
		case derivedCurrent:
			ozNote := fmt.Sprintf("%.2foz", outerOz)
			if outerOz != innerOz {
				ozNote = fmt.Sprintf("outer %.2foz / inner %.2foz", outerOz, innerOz)
			}
			widthNote = fmt.Sprintf("%.1fmil required on layer %d (IPC-2221: outer %.1fmil / inner %.1fmil at %s, ΔT %.0f°C)", needWidth, narrowLayer, outerReq, innerReq, ozNote, cfg.CurrentMaxTempRiseC)
		}
		f := presimFinding("thermal-risk", "thermal", net,
			fmt.Sprintf("high-current rail %s (%s) has %.1fmil of narrow track copper (thinnest %.1fmil < %s; pour/plane visible=%t) — I²R/IR-drop risk", net, classNote, narrowLen, narrowMin, widthNote, hasPour),
			fmt.Sprintf("将 %s 大电流路径加宽到 ≥%.1fmil 或整段铺铜/内电层供电，缩短窄颈；按声明/实际电流与温升复核后重跑 pcb drc 与 pcb check --pre-sim", net, needWidth),
			source, confidence, evidence)
		f.At = &at
		if len(prims) > 0 {
			f.Primitives = prims
		}
		out = append(out, f)
	}
	return out
}

// ── rendering ───────────────────────────────────────────────────────────────

type presimTextGroup struct {
	typ, conf string
	items     []pcbCheckFinding
}

func renderPcbPreSimCompactFinding(w io.Writer, indent string, f pcbCheckFinding) {
	loc := ""
	if f.At != nil {
		loc = fmt.Sprintf(" @ (%.0f, %.0f)", f.At.X, f.At.Y)
	}
	net := f.Net
	if net == "" && len(f.Nets) > 0 {
		net = fmt.Sprintf("%v", f.Nets)
	}
	fmt.Fprintf(w, "%s%-5s %-17s %s%s  [%s] (%s)\n", indent, f.Level, f.Type, f.Message, loc, net, f.Confidence)
}

func renderPcbPreSimReport(rep *pcbPreSimReport, w io.Writer) {
	if rep == nil {
		return
	}
	mode := "high/medium-confidence only"
	if rep.IncludeNameHeuristics {
		mode = "name heuristics included"
	}
	fmt.Fprintf(w, "\nPre-sim heuristic review (advisory INFO, not a simulation; %s): %d hint(s)\n", mode, len(rep.Findings))
	if len(rep.Findings) == 0 {
		if len(rep.Limitations) > 0 {
			fmt.Fprintf(w, "  (%d dynamic data limitation(s) — see JSON preSim.limitations)\n", len(rep.Limitations))
		}
		fmt.Fprintln(w, "  ✓ no pre-sim heuristic risks found")
		return
	}
	for _, limitation := range rep.Limitations {
		fmt.Fprintf(w, "  LIMIT %s\n", limitation)
	}
	fmt.Fprintf(w, "  hints: criticalNetLength=%d returnPathRisk=%d powerNoiseRisk=%d thermalRisk=%d  |  confidence high=%d medium=%d low=%d\n",
		rep.Summary.CriticalNetLength, rep.Summary.ReturnPathRisk, rep.Summary.PowerNoiseRisk, rep.Summary.ThermalRisk,
		rep.Summary.HighConfidence, rep.Summary.MediumConfidence, rep.Summary.LowConfidence)
	// Group by rule and confidence (high first) so large boards are readable,
	// keeping full details for high confidence and single-finding groups.
	// Repeated medium/low findings are compact one-liners; JSON always carries
	// every complete finding + evidence + suggestion.
	groupOrder := []string{"critical-net-length", "return-path-risk", "power-noise-risk", "thermal-risk"}
	confOrder := []string{"high", "medium", "low"}
	byKey := map[string]*presimTextGroup{}
	var keys []string
	for _, f := range rep.Findings {
		key := f.Type + "\x00" + f.Confidence
		g := byKey[key]
		if g == nil {
			g = &presimTextGroup{typ: f.Type, conf: f.Confidence}
			byKey[key] = g
			keys = append(keys, key)
		}
		g.items = append(g.items, f)
	}
	rankType := func(t string) int {
		for i, o := range groupOrder {
			if o == t {
				return i
			}
		}
		return len(groupOrder)
	}
	rankConf := func(c string) int {
		for i, o := range confOrder {
			if o == c {
				return i
			}
		}
		return len(confOrder)
	}
	sort.SliceStable(keys, func(i, j int) bool {
		a, b := byKey[keys[i]], byKey[keys[j]]
		if ra, rb := rankType(a.typ), rankType(b.typ); ra != rb {
			return ra < rb
		}
		return rankConf(a.conf) < rankConf(b.conf)
	})
	for _, key := range keys {
		g := byKey[key]
		fmt.Fprintf(w, "  %s / %s: %d hint(s)\n", g.typ, g.conf, len(g.items))
		if len(g.items) == 1 || g.conf == "high" {
			for _, f := range g.items {
				renderPcbCheckFinding(w, "  ", f)
			}
			continue
		}
		for _, f := range g.items {
			renderPcbPreSimCompactFinding(w, "    ", f)
		}
		fmt.Fprintf(w, "    (compact text for %d repeated %s hint(s); full evidence + suggestions in JSON preSim.findings)\n", len(g.items), g.conf)
	}
}
