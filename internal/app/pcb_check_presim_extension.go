package app

// pcb_check_presim_extension.go — M0 of the pre-simulation extension:
// extension switches/status, orthogonal role and target declarations,
// threshold default policy, tri-state copper topology and area sampling.
// M1–M4 rule checks consume this framework; M0 deliberately never reports an
// enabled extension as "ran" until its rule implementation exists (it records
// an explicit blocker instead of silently passing).

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

// Provisional defaults pending real-board calibration. They may drive
// geometry and medium/low evidence, but never a high-severity finding.
const (
	pcbPresimProvisionalMaxStubMil          = 50.0
	pcbPresimProvisionalMaxDelayPs          = 1000.0
	pcbPresimProvisionalMaxSkewPs           = 50.0
	pcbPresimProvisionalWindowMil           = 500.0
	pcbPresimProvisionalMaxViasPerWindow    = 16
	pcbPresimProvisionalMaxViaDensityPerCm2 = 25.0
	pcbPresimProvisionalMaxSignalPerReturn  = 2.0
	pcbPresimProvisionalNoiseCouplingMinMil = 60.0
	pcbPresimProvisionalMaxExposedRunMil    = 100.0
	pcbPresimProvisionalDecapReturnMaxMil   = 300.0
	pcbPresimProvisionalThermalRadiusMil    = 200.0
	pcbPresimProvisionalAreaGridMil         = 25.0
	pcbPresimProvisionalViaCurrentCapacityA = 0.5
	pcbPresimProvisionalMinGndBulkAreaMil2  = 10000.0
	pcbPresimProvisionalGndAreaGridMil      = 25.0
)

const (
	riskBlockerPresimExtensionUnsupported  = "PRESIM_EXTENSION_UNSUPPORTED"
	riskBlockerPresimViaSpanUnknown        = "PRESIM_VIA_SPAN_UNKNOWN"
	riskBlockerPresimPlatedHoleUnverified  = "PRESIM_PLATED_HOLE_UNVERIFIED"
	riskBlockerPresimThermalFillUnavail    = "PRESIM_THERMAL_FILL_UNAVAILABLE"
	riskBlockerPresimZoneStackupUnverified = "PRESIM_ZONE_STACKUP_UNVERIFIED"
	riskBlockerPresimTopologyIncomplete    = "PRESIM_TOPOLOGY_INPUT_INCOMPLETE"
)

// pcbPreSimExtensionConfigs is the per-extension config object. Pointer fields
// distinguish "unset" (nil) from an explicit non-positive value, which parse
// validation rejects even when the extension is disabled.
type pcbPreSimExtensionConfigs struct {
	CriticalLengthV2 *pcbPreSimCriticalLengthExt `json:"critical-length-v2,omitempty"`
	ViaDensity       *pcbPreSimViaDensityExt     `json:"via-density,omitempty"`
	PowerNoiseZone   *pcbPreSimPowerNoiseZoneExt `json:"power-noise-zone,omitempty"`
	ThermalSpread    *pcbPreSimThermalSpreadExt  `json:"thermal-spread,omitempty"`
}

type pcbPreSimCriticalLengthExt struct {
	Enabled                    bool     `json:"enabled,omitempty"`
	MaxStubMil                 *float64 `json:"maxStubMil,omitempty"`
	MinLengthMil               *float64 `json:"minLengthMil,omitempty"`
	MaxDelayPs                 *float64 `json:"maxDelayPs,omitempty"`
	MaxSkewPs                  *float64 `json:"maxSkewPs,omitempty"`
	OuterPropagationDelayPsMil *float64 `json:"outerPropagationDelayPsPerMil,omitempty"`
	InnerPropagationDelayPsMil *float64 `json:"innerPropagationDelayPsPerMil,omitempty"`
	ViaDelayPs                 *float64 `json:"viaDelayPs,omitempty"`
}

type pcbPreSimViaDensityExt struct {
	Enabled                   bool     `json:"enabled,omitempty"`
	WindowMil                 *float64 `json:"windowMil,omitempty"`
	MaxViasPerWindow          *int     `json:"maxViasPerWindow,omitempty"`
	MaxViaDensityPerCm2       *float64 `json:"maxViaDensityPerCm2,omitempty"`
	MaxSignalViasPerReturnVia *float64 `json:"maxSignalViasPerReturnVia,omitempty"`
}

type pcbPreSimPowerNoiseZoneExt struct {
	Enabled             bool     `json:"enabled,omitempty"`
	NoiseCouplingMinMil *float64 `json:"noiseCouplingMinMil,omitempty"`
	MaxExposedRunMil    *float64 `json:"maxExposedRunMil,omitempty"`
	DecapReturnMaxMil   *float64 `json:"decapReturnMaxMil,omitempty"`
}

type pcbPreSimThermalSpreadExt struct {
	Enabled                bool     `json:"enabled,omitempty"`
	ThermalSpreadRadiusMil *float64 `json:"thermalSpreadRadiusMil,omitempty"`
	AreaSamplingGridMil    *float64 `json:"areaSamplingGridMil,omitempty"`
	ViaCurrentCapacityA    *float64 `json:"viaCurrentCapacityA,omitempty"`
}

type pcbPreSimThermalTarget struct {
	Kind              string  `json:"kind"` // thermal_pad | heat_source
	Designator        string  `json:"designator"`
	Pad               string  `json:"pad"`
	Net               string  `json:"net"`
	MinThermalVias    int     `json:"minThermalVias,omitempty"`
	RadiusMil         float64 `json:"radiusMil,omitempty"`
	MinCopperAreaMil2 float64 `json:"minCopperAreaMil2,omitempty"`
}

type pcbPreSimViaDensityExemptRegion struct {
	Kind       string    `json:"kind"` // stitching | thermal_array
	Net        string    `json:"net,omitempty"`
	Shape      string    `json:"shape,omitempty"`
	Rect       []float64 `json:"rect,omitempty"`
	Designator string    `json:"designator,omitempty"`
	Pad        string    `json:"pad,omitempty"`
}

type pcbPreSimSubcheckStatus struct {
	Name   string `json:"name"`
	Status string `json:"status"` // ran | not_applicable | incomplete | unsupported
	Reason string `json:"reason,omitempty"`
}

type pcbPreSimExtensionStatus struct {
	Name      string                    `json:"name"`
	Enabled   bool                      `json:"enabled"`
	Status    string                    `json:"status"` // ran|not_applicable|incomplete|unsupported|disabled
	Subchecks []pcbPreSimSubcheckStatus `json:"subchecks,omitempty"`
	Blockers  []riskBlocker             `json:"blockers,omitempty"`
}

type pcbPreSimSuppressedFinding struct {
	Subcheck  string `json:"subcheck"`
	Key       string `json:"key"`
	CoveredBy string `json:"coveredBy"`
}

type pcbPreSimExistingFinding struct {
	Type       string
	Nets       []string
	Primitives []string
	Designator string
}

type pcbPreSimSuppressedCandidate struct {
	Subcheck   string
	Type       string
	Key        string
	Nets       []string
	Primitives []string
}

// Effective threshold values and their provenance. Rules in later milestones
// must use these helpers instead of reading raw pointers or inventing numbers.
type pcbPreSimCriticalLengthEffective struct {
	MaxStubMil                 float64
	MinLengthMil               float64
	MaxDelayPs                 float64
	MaxSkewPs                  float64
	OuterPropagationDelayPsMil float64
	InnerPropagationDelayPsMil float64
	ViaDelayPs                 float64
	Sources                    map[string]string
}

type pcbPreSimViaDensityEffective struct {
	WindowMil                 float64
	MaxViasPerWindow          int
	MaxViaDensityPerCm2       float64
	MaxSignalViasPerReturnVia float64
	Sources                   map[string]string
}

type pcbPreSimPowerNoiseZoneEffective struct {
	NoiseCouplingMinMil float64
	MaxExposedRunMil    float64
	DecapReturnMaxMil   float64
	Sources             map[string]string
}

type pcbPreSimThermalSpreadEffective struct {
	ThermalSpreadRadiusMil float64
	AreaSamplingGridMil    float64
	ViaCurrentCapacityA    float64
	Sources                map[string]string
}

func presimFloatPtrValue(p *float64, def float64) (float64, string) {
	if p != nil {
		return *p, "config"
	}
	if def == 0 {
		return 0, "unset"
	}
	return def, "provisional-default"
}

func presimIntPtrValue(p *int, def int) (int, string) {
	if p != nil {
		return *p, "config"
	}
	if def == 0 {
		return 0, "unset"
	}
	return def, "provisional-default"
}

func (c pcbPreSimConfig) EffectiveCriticalLengthExt() pcbPreSimCriticalLengthEffective {
	out := pcbPreSimCriticalLengthEffective{Sources: map[string]string{}}
	var e pcbPreSimCriticalLengthExt
	if c.Extensions.CriticalLengthV2 != nil {
		e = *c.Extensions.CriticalLengthV2
	}
	out.MaxStubMil, out.Sources["maxStubMil"] = presimFloatPtrValue(e.MaxStubMil, pcbPresimProvisionalMaxStubMil)
	out.MinLengthMil, out.Sources["minLengthMil"] = presimFloatPtrValue(e.MinLengthMil, 0)
	out.MaxDelayPs, out.Sources["maxDelayPs"] = presimFloatPtrValue(e.MaxDelayPs, pcbPresimProvisionalMaxDelayPs)
	out.MaxSkewPs, out.Sources["maxSkewPs"] = presimFloatPtrValue(e.MaxSkewPs, pcbPresimProvisionalMaxSkewPs)
	out.OuterPropagationDelayPsMil, out.Sources["outerPropagationDelayPsPerMil"] = presimFloatPtrValue(e.OuterPropagationDelayPsMil, 0)
	out.InnerPropagationDelayPsMil, out.Sources["innerPropagationDelayPsPerMil"] = presimFloatPtrValue(e.InnerPropagationDelayPsMil, 0)
	out.ViaDelayPs, out.Sources["viaDelayPs"] = presimFloatPtrValue(e.ViaDelayPs, 0)
	return out
}

func (c pcbPreSimConfig) EffectiveViaDensityExt() pcbPreSimViaDensityEffective {
	out := pcbPreSimViaDensityEffective{Sources: map[string]string{}}
	var e pcbPreSimViaDensityExt
	if c.Extensions.ViaDensity != nil {
		e = *c.Extensions.ViaDensity
	}
	out.WindowMil, out.Sources["windowMil"] = presimFloatPtrValue(e.WindowMil, pcbPresimProvisionalWindowMil)
	out.MaxViasPerWindow, out.Sources["maxViasPerWindow"] = presimIntPtrValue(e.MaxViasPerWindow, pcbPresimProvisionalMaxViasPerWindow)
	out.MaxViaDensityPerCm2, out.Sources["maxViaDensityPerCm2"] = presimFloatPtrValue(e.MaxViaDensityPerCm2, pcbPresimProvisionalMaxViaDensityPerCm2)
	out.MaxSignalViasPerReturnVia, out.Sources["maxSignalViasPerReturnVia"] = presimFloatPtrValue(e.MaxSignalViasPerReturnVia, pcbPresimProvisionalMaxSignalPerReturn)
	return out
}

func (c pcbPreSimConfig) EffectivePowerNoiseZoneExt() pcbPreSimPowerNoiseZoneEffective {
	out := pcbPreSimPowerNoiseZoneEffective{Sources: map[string]string{}}
	var e pcbPreSimPowerNoiseZoneExt
	if c.Extensions.PowerNoiseZone != nil {
		e = *c.Extensions.PowerNoiseZone
	}
	out.NoiseCouplingMinMil, out.Sources["noiseCouplingMinMil"] = presimFloatPtrValue(e.NoiseCouplingMinMil, pcbPresimProvisionalNoiseCouplingMinMil)
	out.MaxExposedRunMil, out.Sources["maxExposedRunMil"] = presimFloatPtrValue(e.MaxExposedRunMil, pcbPresimProvisionalMaxExposedRunMil)
	out.DecapReturnMaxMil, out.Sources["decapReturnMaxMil"] = presimFloatPtrValue(e.DecapReturnMaxMil, pcbPresimProvisionalDecapReturnMaxMil)
	return out
}

func (c pcbPreSimConfig) EffectiveThermalSpreadExt() pcbPreSimThermalSpreadEffective {
	out := pcbPreSimThermalSpreadEffective{Sources: map[string]string{}}
	var e pcbPreSimThermalSpreadExt
	if c.Extensions.ThermalSpread != nil {
		e = *c.Extensions.ThermalSpread
	}
	out.ThermalSpreadRadiusMil, out.Sources["thermalSpreadRadiusMil"] = presimFloatPtrValue(e.ThermalSpreadRadiusMil, pcbPresimProvisionalThermalRadiusMil)
	out.AreaSamplingGridMil, out.Sources["areaSamplingGridMil"] = presimFloatPtrValue(e.AreaSamplingGridMil, pcbPresimProvisionalAreaGridMil)
	out.ViaCurrentCapacityA, out.Sources["viaCurrentCapacityA"] = presimFloatPtrValue(e.ViaCurrentCapacityA, pcbPresimProvisionalViaCurrentCapacityA)
	return out
}

func validatePresimPositivePtr(name string, p *float64) error {
	if p != nil && *p <= 0 {
		return fmt.Errorf("%s must be > 0", name)
	}
	return nil
}

func validatePresimPositiveIntPtr(name string, p *int) error {
	if p != nil && *p <= 0 {
		return fmt.Errorf("%s must be > 0", name)
	}
	return nil
}

func validatePresimExtensionConfigs(e pcbPreSimExtensionConfigs) error {
	if x := e.CriticalLengthV2; x != nil {
		for n, p := range map[string]*float64{
			"extensions.critical-length-v2.maxStubMil": x.MaxStubMil, "extensions.critical-length-v2.minLengthMil": x.MinLengthMil,
			"extensions.critical-length-v2.maxDelayPs": x.MaxDelayPs, "extensions.critical-length-v2.maxSkewPs": x.MaxSkewPs,
			"extensions.critical-length-v2.outerPropagationDelayPsPerMil": x.OuterPropagationDelayPsMil,
			"extensions.critical-length-v2.innerPropagationDelayPsPerMil": x.InnerPropagationDelayPsMil,
			"extensions.critical-length-v2.viaDelayPs":                    x.ViaDelayPs,
		} {
			if err := validatePresimPositivePtr(n, p); err != nil {
				return err
			}
		}
	}
	if x := e.ViaDensity; x != nil {
		for n, p := range map[string]*float64{
			"extensions.via-density.windowMil": x.WindowMil, "extensions.via-density.maxViaDensityPerCm2": x.MaxViaDensityPerCm2,
			"extensions.via-density.maxSignalViasPerReturnVia": x.MaxSignalViasPerReturnVia,
		} {
			if err := validatePresimPositivePtr(n, p); err != nil {
				return err
			}
		}
		if err := validatePresimPositiveIntPtr("extensions.via-density.maxViasPerWindow", x.MaxViasPerWindow); err != nil {
			return err
		}
	}
	if x := e.PowerNoiseZone; x != nil {
		for n, p := range map[string]*float64{
			"extensions.power-noise-zone.noiseCouplingMinMil": x.NoiseCouplingMinMil,
			"extensions.power-noise-zone.maxExposedRunMil":    x.MaxExposedRunMil,
			"extensions.power-noise-zone.decapReturnMaxMil":   x.DecapReturnMaxMil,
		} {
			if err := validatePresimPositivePtr(n, p); err != nil {
				return err
			}
		}
	}
	if x := e.ThermalSpread; x != nil {
		for n, p := range map[string]*float64{
			"extensions.thermal-spread.thermalSpreadRadiusMil": x.ThermalSpreadRadiusMil,
			"extensions.thermal-spread.areaSamplingGridMil":    x.AreaSamplingGridMil,
			"extensions.thermal-spread.viaCurrentCapacityA":    x.ViaCurrentCapacityA,
		} {
			if err := validatePresimPositivePtr(n, p); err != nil {
				return err
			}
		}
	}
	return nil
}

func validatePresimDeclFields(net string, d pcbPreSimNetDecl) error {
	fail := func(field, want string) error {
		return fmt.Errorf("netDeclarations[%q].%s is only valid for %s", net, field, want)
	}
	critical := d.Type == "clock" || d.Type == "single_high_speed" || d.Type == "diff_pair"
	for field, value := range map[string]float64{
		"maxStubMil": d.MaxStubMil, "minLengthMil": d.MinLengthMil, "maxDelayPs": d.MaxDelayPs, "maxSkewPs": d.MaxSkewPs,
	} {
		if value > 0 && !critical {
			return fail(field, "clock/single_high_speed/diff_pair")
		}
	}
	if d.KeepoutMil > 0 && d.Type != "analog_sensitive" {
		return fail("keepoutMil", "analog_sensitive")
	}
	if d.MaxExposedRunMil > 0 && d.Type != "analog_sensitive" && !d.NoiseSource {
		return fail("maxExposedRunMil", "analog_sensitive or noiseSource")
	}
	for field, present := range map[string]bool{
		"minCopperAreaMil2": d.MinCopperAreaMil2 > 0, "minThermalVias": d.MinThermalVias > 0,
		"minViasPerTransition": d.MinViasPerTransition > 0, "viaCurrentCapacityA": d.ViaCurrentCapacityA > 0,
	} {
		if present && d.Type != "high_current" {
			return fail(field, "high_current")
		}
	}
	return nil
}

func validatePresimThermalTargets(targets []pcbPreSimThermalTarget) error {
	seen := map[string]bool{}
	for i, t := range targets {
		kind, des, pad, net := strings.TrimSpace(t.Kind), strings.TrimSpace(t.Designator), strings.TrimSpace(t.Pad), strings.TrimSpace(t.Net)
		prefix := fmt.Sprintf("thermalTargets[%d]", i)
		if des == "" || pad == "" || net == "" {
			return fmt.Errorf("%s requires designator, pad and net", prefix)
		}
		if t.MinThermalVias < 0 || t.RadiusMil < 0 || t.MinCopperAreaMil2 < 0 {
			return fmt.Errorf("%s numeric values must be >= 0", prefix)
		}
		switch kind {
		case "thermal_pad":
			if t.RadiusMil > 0 || t.MinCopperAreaMil2 > 0 {
				return fmt.Errorf("%s thermal_pad only accepts minThermalVias", prefix)
			}
		case "heat_source":
			if t.MinThermalVias > 0 {
				return fmt.Errorf("%s heat_source does not accept minThermalVias", prefix)
			}
		default:
			return fmt.Errorf("%s.kind %q is unknown (known: thermal_pad, heat_source)", prefix, t.Kind)
		}
		key := kind + "\x00" + strings.ToUpper(des) + "\x00" + pad + "\x00" + net
		if seen[key] {
			return fmt.Errorf("%s duplicates an existing target for %s.%s on %s", prefix, des, pad, net)
		}
		seen[key] = true
	}
	return nil
}

func validatePresimViaDensityExemptRegions(regions []pcbPreSimViaDensityExemptRegion) error {
	seen := map[string]bool{}
	for i, r := range regions {
		prefix := fmt.Sprintf("viaDensityExemptRegions[%d]", i)
		kind, net := strings.TrimSpace(r.Kind), strings.TrimSpace(r.Net)
		switch kind {
		case "stitching":
			if net == "" || !presimGroundNet(net) {
				return fmt.Errorf("%s.net must be a GND-like net", prefix)
			}
			if strings.TrimSpace(r.Shape) != "rect" || len(r.Rect) != 4 {
				return fmt.Errorf("%s requires shape rect and rect [x1,y1,x2,y2]", prefix)
			}
			if r.Rect[0] >= r.Rect[2] || r.Rect[1] >= r.Rect[3] {
				return fmt.Errorf("%s.rect requires x1<x2 and y1<y2", prefix)
			}
			if strings.TrimSpace(r.Designator) != "" || strings.TrimSpace(r.Pad) != "" {
				return fmt.Errorf("%s stitching does not accept designator/pad", prefix)
			}
			key := fmt.Sprintf("stitching\x00%s\x00%.3f,%.3f,%.3f,%.3f", strings.ToLower(net), r.Rect[0], r.Rect[1], r.Rect[2], r.Rect[3])
			if seen[key] {
				return fmt.Errorf("%s duplicates an existing stitching region", prefix)
			}
			seen[key] = true
		case "thermal_array":
			des, pad := strings.TrimSpace(r.Designator), strings.TrimSpace(r.Pad)
			if des == "" || pad == "" {
				return fmt.Errorf("%s thermal_array requires designator and pad", prefix)
			}
			if net != "" || strings.TrimSpace(r.Shape) != "" || len(r.Rect) != 0 {
				return fmt.Errorf("%s thermal_array only accepts designator and pad", prefix)
			}
			key := "thermal_array\x00" + strings.ToUpper(des) + "\x00" + pad
			if seen[key] {
				return fmt.Errorf("%s duplicates an existing thermal_array region", prefix)
			}
			seen[key] = true
		default:
			return fmt.Errorf("%s.kind %q is unknown (known: stitching, thermal_array)", prefix, r.Kind)
		}
	}
	return nil
}

func presimAnyExtensionEnabled(cfg pcbPreSimConfig) bool {
	e := cfg.Extensions
	return (e.CriticalLengthV2 != nil && e.CriticalLengthV2.Enabled) ||
		(e.ViaDensity != nil && e.ViaDensity.Enabled) ||
		(e.PowerNoiseZone != nil && e.PowerNoiseZone.Enabled) ||
		(e.ThermalSpread != nil && e.ThermalSpread.Enabled)
}

func presimScopeLines(cfg pcbPreSimConfig) []string {
	notJudged := []string{}
	if cfg.Extensions.ViaDensity == nil || !cfg.Extensions.ViaDensity.Enabled {
		notJudged = append(notJudged, "via-density clusters")
	}
	notJudged = append(notJudged, "via stitching/layer spans (pcb.via.list carries no layer span unless the read-only capability probe reports it; return-via-far covers via-to-ground-via distance)")
	notJudged = append(notJudged, "power-device copper-area/thermal-via sufficiency unless the extension framework is enabled")
	lines := []string{
		"pre-simulation heuristic hints only — not a signal/power/thermal simulation; thresholds are configurable defaults",
		"not judged: " + strings.Join(notJudged, "; "),
		"reference coverage uses exact interval intersection for straight track segments and connector-flattened arc polylines against materialized GND fill polygons; referenceModel selects adjacent (default, immediate neighbors), adjacent-coplanar (neighbors + same-layer GND fill within coplanarMaxGapMil), or nearest-plane (all GND layers through voids + coplanar); optional referenceNets filters allowed GND-like reference nets and netReferenceDomains overrides allowed reference nets per signal net; known GND PLANE layers are assumed continuous (negative-plane voids not exposed by the API); evidence reports gndFillNets/gndPlaneNets/referenceModel/referenceNetScope",
		"materialized fill geometry (>=2048 edges) is accelerated with an edge-grid + winding index; blind PLANE layers are skipped per path/layer with evidence and a limitation; T-junction projection uses per-layer run bbox cells and connectivity graph traversal is exact for tree/small cyclic components (<=128 edges) and bounded otherwise",
	}
	if presimAnyExtensionEnabled(cfg) {
		lines = append(lines, "extension framework enabled: see preSim.extensions for per-extension status, subchecks and blockers; non-GND PLANE layers are planePresent-only and never establish cross-layer contact")
	}
	return lines
}

func presimExtensionApplicable(name string, in *pcbPreSimInput, cfg pcbPreSimConfig) (bool, []pcbPreSimSubcheckStatus) {
	hasAnalog := false
	hasNoise := false
	hasRelevantCritical := len(in.DeclaredPairs)+len(in.ExplicitPairs)+len(in.DeclaredEqualGroups) > 0
	hasCriticalExtFields := false
	hasHeatArea := false
	hasThermalPad := false
	hasViaBottleneck := false
	for _, d := range cfg.NetDeclarations {
		if d.Type == "analog_sensitive" {
			hasAnalog = true
		}
		if d.NoiseSource {
			hasNoise = true
		}
		if d.Type == "clock" || d.Type == "single_high_speed" || d.Type == "diff_pair" {
			hasRelevantCritical = true
			if d.MaxStubMil > 0 || d.MinLengthMil > 0 || d.MaxDelayPs > 0 || d.MaxSkewPs > 0 {
				hasCriticalExtFields = true
			}
		}
		if d.Type == "high_current" {
			if d.MinCopperAreaMil2 > 0 {
				hasHeatArea = true
			}
			if d.MinViasPerTransition > 0 || (d.CurrentA > 0 && d.ViaCurrentCapacityA > 0) {
				hasViaBottleneck = true
			}
		}
	}
	for _, t := range cfg.ThermalTargets {
		switch strings.TrimSpace(t.Kind) {
		case "heat_source":
			hasHeatArea = true
		case "thermal_pad":
			hasThermalPad = true
		}
	}
	switch name {
	case "critical-length-v2":
		if hasCriticalExtFields {
			return true, []pcbPreSimSubcheckStatus{{Name: "stub/transition", Status: "unsupported", Reason: "rule check lands in M1"}}
		}
		return hasRelevantCritical, []pcbPreSimSubcheckStatus{{Name: "stub/transition", Status: "not_applicable", Reason: "no declared critical net/group"}}
	case "via-density":
		var subs []pcbPreSimSubcheckStatus
		if len(in.Vias) > 0 {
			subs = append(subs, pcbPreSimSubcheckStatus{Name: "local-density", Status: "unsupported", Reason: "rule check lands in M2"})
		} else {
			subs = append(subs, pcbPreSimSubcheckStatus{Name: "local-density", Status: "not_applicable", Reason: "no vias on board"})
		}
		if len(in.Vias) > 0 {
			subs = append(subs, pcbPreSimSubcheckStatus{Name: "reference-perforation", Status: "unsupported", Reason: "rule check lands in M2"})
		} else {
			subs = append(subs, pcbPreSimSubcheckStatus{Name: "reference-perforation", Status: "not_applicable", Reason: "no vias on board"})
		}
		return len(in.Vias) > 0, subs
	case "power-noise-zone":
		var subs []pcbPreSimSubcheckStatus
		if hasAnalog && hasNoise {
			subs = append(subs, pcbPreSimSubcheckStatus{Name: "noise-coupling", Status: "unsupported", Reason: "rule check lands in M3"})
		} else {
			subs = append(subs, pcbPreSimSubcheckStatus{Name: "noise-coupling", Status: "not_applicable", Reason: "requires analog_sensitive and noiseSource declarations"})
		}
		if hasAnalog {
			subs = append(subs, pcbPreSimSubcheckStatus{Name: "decap-return", Status: "unsupported", Reason: "rule check lands in M3"})
		} else {
			subs = append(subs, pcbPreSimSubcheckStatus{Name: "decap-return", Status: "not_applicable", Reason: "no analog_sensitive declaration"})
		}
		return hasAnalog, subs
	case "thermal-spread":
		var subs []pcbPreSimSubcheckStatus
		add := func(name string, ok bool) {
			if ok {
				subs = append(subs, pcbPreSimSubcheckStatus{Name: name, Status: "unsupported", Reason: "rule check lands in M4"})
			} else {
				subs = append(subs, pcbPreSimSubcheckStatus{Name: name, Status: "not_applicable", Reason: "no matching declaration"})
			}
		}
		add("heat-area", hasHeatArea)
		add("thermal-via-array", hasThermalPad)
		add("via-bottleneck", hasViaBottleneck)
		return hasHeatArea || hasThermalPad || hasViaBottleneck, subs
	}
	return false, nil
}

// presimResolveTargetDeclarations checks concrete pad/region targets against
// the read pads without running the later-milestone rule checks. Unmatched or
// ambiguous targets are reported as limitations instead of silently ignored.
func presimResolveTargetDeclarations(in *pcbPreSimInput, cfg pcbPreSimConfig, rep *pcbPreSimReport) {
	if rep == nil || in == nil {
		return
	}
	matchingPads := func(des, pad string) []pcbPadP {
		var out []pcbPadP
		for _, p := range in.Pads {
			if strings.EqualFold(strings.TrimSpace(p.Designator), strings.TrimSpace(des)) &&
				strings.TrimSpace(p.Number) == strings.TrimSpace(pad) {
				out = append(out, p)
			}
		}
		return out
	}
	for i, t := range cfg.ThermalTargets {
		label := fmt.Sprintf("thermalTargets[%d] (%s %s.%s)", i, t.Kind, t.Designator, t.Pad)
		matches := matchingPads(t.Designator, t.Pad)
		if len(matches) == 0 {
			rep.Limitations = append(rep.Limitations, label+" pad not found on board — target ignored")
			continue
		}
		if len(matches) > 1 {
			rep.Limitations = append(rep.Limitations, fmt.Sprintf("%s matches %d pads — ambiguous target ignored", label, len(matches)))
			continue
		}
		p := matches[0]
		if strings.TrimSpace(p.Net) != strings.TrimSpace(t.Net) {
			rep.Limitations = append(rep.Limitations, fmt.Sprintf("%s declares net %q but pad net is %q — target ignored", label, t.Net, p.Net))
			continue
		}
		if !p.ShapeOK {
			reason := strings.TrimSpace(p.ShapeIssue)
			if reason == "" {
				reason = "pad geometry unknown"
			}
			rep.Limitations = append(rep.Limitations, fmt.Sprintf("%s pad geometry unknown (%s) — target may be incomplete", label, reason))
		}
	}
	boardNets := presimBoardNetSet(in.Pads, in.Tracks, in.Arcs, in.Vias)
	for i, r := range cfg.ViaDensityExemptRegions {
		label := fmt.Sprintf("viaDensityExemptRegions[%d] (%s)", i, r.Kind)
		switch r.Kind {
		case "thermal_array":
			matches := matchingPads(r.Designator, r.Pad)
			if len(matches) == 0 {
				rep.Limitations = append(rep.Limitations, label+" pad not found on board — exemption region ignored")
			} else if len(matches) > 1 {
				rep.Limitations = append(rep.Limitations, fmt.Sprintf("%s matches %d pads — exemption region ignored", label, len(matches)))
			}
		case "stitching":
			if !presimBoardNetPresent(boardNets, r.Net) {
				rep.Limitations = append(rep.Limitations, fmt.Sprintf("%s net %q not present on board — exemption region ignored", label, r.Net))
			}
		}
	}
}

func presimExtensionStatuses(in *pcbPreSimInput, cfg pcbPreSimConfig) []pcbPreSimExtensionStatus {
	e := cfg.Extensions
	// Explicit ordering avoids map iteration nondeterminism.
	type item struct {
		name    string
		present bool
		enabled bool
	}
	items := []item{
		{"critical-length-v2", e.CriticalLengthV2 != nil, e.CriticalLengthV2 != nil && e.CriticalLengthV2.Enabled},
		{"via-density", e.ViaDensity != nil, e.ViaDensity != nil && e.ViaDensity.Enabled},
		{"power-noise-zone", e.PowerNoiseZone != nil, e.PowerNoiseZone != nil && e.PowerNoiseZone.Enabled},
		{"thermal-spread", e.ThermalSpread != nil, e.ThermalSpread != nil && e.ThermalSpread.Enabled},
	}
	var out []pcbPreSimExtensionStatus
	for _, it := range items {
		if !it.present {
			continue
		}
		st := pcbPreSimExtensionStatus{Name: it.name, Enabled: it.enabled}
		if !it.enabled {
			st.Status = "disabled"
			out = append(out, st)
			continue
		}
		applicable, subs := presimExtensionApplicable(it.name, in, cfg)
		st.Subchecks = subs
		if !applicable {
			st.Status = "not_applicable"
			out = append(out, st)
			continue
		}
		st.Status = "unsupported"
		st.Blockers = append(st.Blockers, riskBlocker{
			Code:    riskBlockerPresimExtensionUnsupported,
			Message: fmt.Sprintf("pre-sim extension %q is enabled but its rule check is not implemented in this milestone — disable it or wait for the corresponding milestone", it.name),
		})
		out = append(out, st)
	}
	return out
}

func presimOwnedRuleKey(typ string) string {
	switch strings.TrimSpace(typ) {
	case "critical-net-length":
		return "critical-net-length"
	case "via-density-risk":
		return "via-density-risk"
	case "power-noise-risk":
		return "power-noise-risk"
	case "thermal-risk":
		return "thermal-risk"
	case "coupling", "parallel-coupling":
		return "parallel-coupling"
	case "decap", "decap-too-far":
		return "decap-too-far"
	case "return-via", "return-via-far":
		return "return-via-far"
	}
	return strings.TrimSpace(typ)
}

func presimSortedUniqueStrings(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

// presimFindingMatchKey returns the stable, message-independent key used for
// fixture matching, aggregation and dedupe. Callers provide the rule-specific
// suffix (e.g. "net:D_P", "pair:D_N|D_P", "sensitive:VREF", "cluster:...").
func presimFindingMatchKey(typ, suffix string) string {
	return presimOwnedRuleKey(strings.TrimSpace(typ)) + "|" + strings.TrimSpace(suffix)
}

func presimExistingCoverage(existing []pcbPreSimExistingFinding, typ string, nets []string, primitives []string) (bool, string) {
	wantType := presimOwnedRuleKey(typ)
	wantNets := presimSortedUniqueStrings(nets)
	wantPrims := presimSortedUniqueStrings(primitives)
	for _, ex := range existing {
		if presimOwnedRuleKey(ex.Type) != wantType {
			continue
		}
		exNets := presimSortedUniqueStrings(ex.Nets)
		exPrims := presimSortedUniqueStrings(ex.Primitives)
		if len(wantNets) > 0 && len(exNets) > 0 && strings.Join(wantNets, "\x00") != strings.Join(exNets, "\x00") {
			// Allow singleton containment only for coverage checks: an existing
			// generic coupling finding naming the same pair covers the pair.
			if !(len(wantNets) == 2 && len(exNets) == 2 && strings.Join(wantNets, "\x00") == strings.Join(exNets, "\x00")) {
				continue
			}
		}
		if len(wantPrims) > 0 && len(exPrims) > 0 && strings.Join(wantPrims, "\x00") != strings.Join(exPrims, "\x00") {
			continue
		}
		return true, ex.Type
	}
	return false, ""
}

func presimBuildSuppressed(in *pcbPreSimInput) []pcbPreSimSuppressedFinding {
	if in == nil || len(in.SuppressedCandidates) == 0 {
		return nil
	}
	var out []pcbPreSimSuppressedFinding
	seen := map[string]bool{}
	for _, c := range in.SuppressedCandidates {
		covered, by := presimExistingCoverage(in.ExistingFindings, c.Type, c.Nets, c.Primitives)
		if !covered {
			continue
		}
		key := strings.TrimSpace(c.Key)
		if key == "" {
			key = presimFindingMatchKey(c.Type, strings.Join(presimSortedUniqueStrings(c.Nets), ","))
		}
		dedupe := c.Subcheck + "\x00" + key + "\x00" + by
		if seen[dedupe] {
			continue
		}
		seen[dedupe] = true
		out = append(out, pcbPreSimSuppressedFinding{Subcheck: strings.TrimSpace(c.Subcheck), Key: key, CoveredBy: by})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Key != out[j].Key {
			return out[i].Key < out[j].Key
		}
		return out[i].Subcheck < out[j].Subcheck
	})
	return out
}

// presimAnnotateFindingKeys attaches the stable evidence.matchKey consumed by
// fixtures, aggregation and dedupe. Rule code does not need to remember the
// format, and existing findings keep their message/evidence fields.
func presimAnnotateFindingKeys(findings []pcbCheckFinding) {
	for i := range findings {
		f := &findings[i]
		if f.Evidence == nil {
			f.Evidence = map[string]any{}
		}
		if _, exists := f.Evidence["matchKey"]; exists {
			continue
		}
		suffix := ""
		switch f.Type {
		case "critical-net-length":
			_, hasSkew := f.Evidence["skewMil"]
			pos, _ := f.Evidence["positiveNet"].(string)
			neg, _ := f.Evidence["negativeNet"].(string)
			if group, _ := f.Evidence["group"].(string); strings.TrimSpace(group) != "" {
				suffix = "group:" + strings.TrimSpace(group)
			} else if hasSkew && pos != "" && neg != "" {
				a, b := strings.TrimSpace(pos), strings.TrimSpace(neg)
				if a > b {
					a, b = b, a
				}
				suffix = "pair:" + a + "|" + b
			} else if strings.TrimSpace(f.Net) != "" {
				suffix = "net:" + strings.TrimSpace(f.Net)
			}
		case "via-density-risk":
			if k, _ := f.Evidence["clusterKey"].(string); strings.TrimSpace(k) != "" {
				suffix = strings.TrimSpace(k)
			} else if strings.TrimSpace(f.Net) != "" {
				suffix = "net:" + strings.TrimSpace(f.Net)
			}
		case "power-noise-risk":
			if strings.TrimSpace(f.Net) != "" {
				suffix = "sensitive:" + strings.TrimSpace(f.Net)
			}
		case "thermal-risk":
			if strings.TrimSpace(f.Net) != "" {
				suffix = "net:" + strings.TrimSpace(f.Net)
			}
		}
		if suffix == "" && strings.TrimSpace(f.Net) != "" {
			suffix = "net:" + strings.TrimSpace(f.Net)
		}
		if suffix != "" {
			f.Evidence["matchKey"] = presimFindingMatchKey(f.Type, suffix)
		}
	}
}

// ── materialized copper parse (all nets + stroked thermal spokes) ──────────

func parsePresimMaterializedCopper(pouredRaw []any) (fills []pcbCopperArea, strokes []pcbTrack, err error) {
	for i, raw := range pouredRaw {
		m, ok := raw.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf("materialized poured[%d] is not an object", i)
		}
		id := strings.TrimSpace(asString(m["primitiveId"]))
		if id == "" {
			return nil, nil, fmt.Errorf("materialized poured[%d] primitiveId is unknown", i)
		}
		layerN, ok := asFloatOK(m["layer"])
		if !ok || layerN != math.Trunc(layerN) || !netPathCopperLayer(int(layerN)) {
			return nil, nil, fmt.Errorf("materialized poured %s layer is unknown/unsupported", id)
		}
		net := strings.TrimSpace(asString(m["net"]))
		if net == "" {
			return nil, nil, fmt.Errorf("materialized poured %s net is unknown", id)
		}
		rawFills, ok := m["fills"].([]any)
		if !ok {
			return nil, nil, fmt.Errorf("materialized poured %s fills are unknown", id)
		}
		for j, rawFill := range rawFills {
			fill, ok := rawFill.(map[string]any)
			if !ok {
				return nil, nil, fmt.Errorf("materialized poured %s fill[%d] is not an object", id, j)
			}
			filled, ok := fill["fill"].(bool)
			if !ok {
				return nil, nil, fmt.Errorf("materialized poured %s fill[%d] solid/stroke state is unavailable", id, j)
			}
			fillID := strings.TrimSpace(asString(fill["id"]))
			if fillID == "" {
				fillID = fmt.Sprintf("%s:%d", id, j)
			}
			if filled {
				contours, err := polygonSourceContours(fill["source"])
				if err != nil {
					return nil, nil, fmt.Errorf("materialized poured %s fill %s geometry is unknown: %w", id, fillID, err)
				}
				fills = append(fills, pcbCopperArea{ID: fillID, Kind: "materialized poured copper", Net: net, Layer: int(layerN), Contours: contours})
				continue
			}
			width, ok := asFloatOK(fill["lineWidth"])
			if !ok || width <= 0 {
				return nil, nil, fmt.Errorf("materialized poured %s thermal stroke %s width is unavailable", id, fillID)
			}
			paths, err := materializedPathPolylines(fill["source"])
			if err != nil {
				return nil, nil, fmt.Errorf("materialized poured %s thermal stroke %s geometry is unknown: %w", id, fillID, err)
			}
			for pi, path := range paths {
				for si := 0; si+1 < len(path); si++ {
					a, b := path[si], path[si+1]
					strokes = append(strokes, pcbTrack{
						ID: fmt.Sprintf("%s:%d:%d", fillID, pi, si), Net: net, Layer: int(layerN),
						Width: width, X1: a[0], Y1: a[1], X2: b[0], Y2: b[1],
					})
				}
			}
		}
	}
	return fills, strokes, nil
}

// fetchPcbPouredRawArray is the single read shared by the core GND coverage
// parser and the extension materialized-copper parser.
func fetchPcbPouredRawArray(cfg *appConfig, window string) (raw []any, present bool, err error) {
	res, err := requestAction(cfg, "pcb.poured.list", window, nil)
	if err != nil {
		return nil, false, err
	}
	raw, present = res.Result["poured"].([]any)
	return raw, present, nil
}

// fetchPcbPouredCopperInventory reads all-net materialized copper plus stroke
// segments for the extension topology. Unavailable/invalid inventory returns
// ok=false with limitations so enabled rules can record an explicit blocker.
func fetchPcbPouredCopperInventory(cfg *appConfig, window string) (fills []pcbCopperArea, strokes []pcbTrack, ok bool, limitations []string) {
	rawPoured, present, err := fetchPcbPouredRawArray(cfg, window)
	if err != nil {
		return nil, nil, false, []string{"pcb.poured.list unavailable: " + err.Error() + " — extension topology copper inventory unavailable"}
	}
	if !present {
		return nil, nil, false, []string{"pcb.poured.list returned no poured array — extension topology copper inventory unavailable"}
	}
	fills, strokes, err = parsePresimMaterializedCopper(rawPoured)
	if err != nil {
		return nil, nil, false, []string{"materialized copper geometry unusable: " + err.Error() + " — extension topology copper inventory unavailable"}
	}
	return fills, strokes, true, nil
}

func presimViasSpanKnown(vias []pcbViaP) bool {
	for _, v := range vias {
		if !v.LayerSpanKnown {
			return false
		}
	}
	return len(vias) > 0
}

func presimPlatedHoleKnown(pads []pcbPadP) bool {
	for _, p := range pads {
		if p.Hole != nil && p.Hole.Status == "available" {
			return true
		}
	}
	return false
}

// ── tri-state copper topology ───────────────────────────────────────────────

type presimTriState string

const (
	presimConnected    presimTriState = "connected"
	presimDisconnected presimTriState = "disconnected"
	presimUnknown      presimTriState = "unknown"
)

const pcbPresimAreaSampleCellCap = 2_000_000

type presimAreaEstimate struct {
	GridMil           float64 `json:"gridMil"`
	AreaScope         string  `json:"areaScope,omitempty"`
	CellCount         int     `json:"cellCount"`
	CoveredCellCount  int     `json:"coveredCellCount"`
	EstimatedAreaMil2 float64 `json:"estimatedAreaMil2"`
	WindowRadiusMil   float64 `json:"windowRadiusMil,omitempty"`
}

type presimAreaWindow struct {
	CenterX, CenterY, RadiusMil float64
}

func presimCopperAreaContains(area pcbCopperArea, x, y float64) bool {
	if len(area.Contours) == 0 {
		return false
	}
	return compoundWinding(area.Contours, [2]float64{x, y}) != 0
}

// presimEstimateCopperArea is the fill-only wrapper used by GND bulk checks.
// Area is summed per layer (same-layer overlapping fills count once, copper on
// different layers is distinct copper); it is a deterministic grid estimate,
// not an exact polygon union area.
func presimEstimateCopperArea(areas []pcbCopperArea, gridMil float64, window *presimAreaWindow) (presimAreaEstimate, bool) {
	return presimEstimateCopperAreaShapes(areas, nil, nil, nil, pcbStackupInfo{}, gridMil, window)
}

// presimEstimateCopperAreaShapes samples cell centers inside the optional
// circular window for fills, tracks/arcs, pads and (span-known) vias. Within a
// layer a cell is counted once if any shape covers it; layers are summed
// (areaScope="sum-layers"). The cell budget bounds work on large boards.
func presimEstimateCopperAreaShapes(fills []pcbCopperArea, tracks []pcbTrack, pads []pcbPadP, vias []pcbViaP, stackup pcbStackupInfo, gridMil float64, window *presimAreaWindow) (presimAreaEstimate, bool) {
	out := presimAreaEstimate{GridMil: gridMil, AreaScope: "sum-layers"}
	if gridMil <= 0 {
		return out, false
	}
	if window != nil && window.RadiusMil > 0 {
		out.WindowRadiusMil = window.RadiusMil
	}
	// Pre-group shapes by layer.
	fillsByLayer := map[int][]pcbCopperArea{}
	tracksByLayer := map[int][]pcbTrack{}
	padsByLayer := map[int][]pcbPadP{}
	viasByLayer := map[int][]pcbViaP{}
	layerSet := map[int]bool{}
	for _, a := range fills {
		if len(a.Contours) == 0 {
			continue
		}
		fillsByLayer[a.Layer] = append(fillsByLayer[a.Layer], a)
		layerSet[a.Layer] = true
	}
	for _, t := range tracks {
		if t.Width <= 0 {
			continue
		}
		tracksByLayer[t.Layer] = append(tracksByLayer[t.Layer], t)
		layerSet[t.Layer] = true
	}
	for _, p := range pads {
		if p.Layer == pcbLayerMulti {
			continue
		}
		padsByLayer[p.Layer] = append(padsByLayer[p.Layer], p)
		layerSet[p.Layer] = true
	}
	for _, v := range vias {
		layers, ok := presimViaSpanLayers(v, stackup, false)
		if !ok {
			continue
		}
		for _, l := range layers {
			viasByLayer[l] = append(viasByLayer[l], v)
			layerSet[l] = true
		}
	}
	if len(layerSet) == 0 {
		return out, false
	}
	layers := make([]int, 0, len(layerSet))
	for l := range layerSet {
		layers = append(layers, l)
	}
	sort.Ints(layers)
	// Estimate the worst-case cell count before looping.
	worstCells := 0
	for _, layer := range layers {
		minX, minY := math.Inf(1), math.Inf(1)
		maxX, maxY := math.Inf(-1), math.Inf(-1)
		grow := func(ax, ay, bx, by float64) {
			minX, maxX = math.Min(minX, math.Min(ax, bx)), math.Max(maxX, math.Max(ax, bx))
			minY, maxY = math.Min(minY, math.Min(ay, by)), math.Max(maxY, math.Max(ay, by))
		}
		for _, a := range fillsByLayer[layer] {
			for _, c := range a.Contours {
				for _, p := range c {
					grow(p[0], p[1], p[0], p[1])
				}
			}
		}
		for _, t := range tracksByLayer[layer] {
			r := t.Width / 2
			grow(math.Min(t.X1, t.X2)-r, math.Min(t.Y1, t.Y2)-r, math.Max(t.X1, t.X2)+r, math.Max(t.Y1, t.Y2)+r)
		}
		for _, p := range padsByLayer[layer] {
			r := p.halfExt()
			grow(p.X-r, p.Y-r, p.X+r, p.Y+r)
		}
		for _, v := range viasByLayer[layer] {
			r := v.Dia / 2
			if r <= 0 {
				continue
			}
			grow(v.X-r, v.Y-r, v.X+r, v.Y+r)
		}
		if math.IsInf(minX, 1) {
			continue
		}
		if window != nil && window.RadiusMil > 0 {
			minX = math.Max(minX, window.CenterX-window.RadiusMil)
			maxX = math.Min(maxX, window.CenterX+window.RadiusMil)
			minY = math.Max(minY, window.CenterY-window.RadiusMil)
			maxY = math.Min(maxY, window.CenterY+window.RadiusMil)
			if minX > maxX || minY > maxY {
				continue
			}
		}
		cols := int(math.Floor((maxX-minX)/gridMil)) + 2
		rows := int(math.Floor((maxY-minY)/gridMil)) + 2
		if cols > 0 && rows > 0 {
			worstCells += cols * rows
			if worstCells > pcbPresimAreaSampleCellCap {
				return out, false
			}
		}
	}
	for _, layer := range layers {
		minX, minY := math.Inf(1), math.Inf(1)
		maxX, maxY := math.Inf(-1), math.Inf(-1)
		grow := func(ax, ay, bx, by float64) {
			minX, maxX = math.Min(minX, math.Min(ax, bx)), math.Max(maxX, math.Max(ax, bx))
			minY, maxY = math.Min(minY, math.Min(ay, by)), math.Max(maxY, math.Max(ay, by))
		}
		for _, a := range fillsByLayer[layer] {
			for _, c := range a.Contours {
				for _, p := range c {
					grow(p[0], p[1], p[0], p[1])
				}
			}
		}
		for _, t := range tracksByLayer[layer] {
			r := t.Width / 2
			grow(math.Min(t.X1, t.X2)-r, math.Min(t.Y1, t.Y2)-r, math.Max(t.X1, t.X2)+r, math.Max(t.Y1, t.Y2)+r)
		}
		for _, p := range padsByLayer[layer] {
			r := p.halfExt()
			grow(p.X-r, p.Y-r, p.X+r, p.Y+r)
		}
		for _, v := range viasByLayer[layer] {
			r := v.Dia / 2
			if r > 0 {
				grow(v.X-r, v.Y-r, v.X+r, v.Y+r)
			}
		}
		if math.IsInf(minX, 1) {
			continue
		}
		if window != nil && window.RadiusMil > 0 {
			minX = math.Max(minX, window.CenterX-window.RadiusMil)
			maxX = math.Min(maxX, window.CenterX+window.RadiusMil)
			minY = math.Max(minY, window.CenterY-window.RadiusMil)
			maxY = math.Min(maxY, window.CenterY+window.RadiusMil)
			if minX > maxX || minY > maxY {
				continue
			}
		}
		x0 := math.Floor(minX/gridMil) * gridMil
		y0 := math.Floor(minY/gridMil) * gridMil
		for y := y0; y <= maxY; y += gridMil {
			for x := x0; x <= maxX; x += gridMil {
				cx, cy := x+gridMil/2, y+gridMil/2
				if cx < minX || cx > maxX || cy < minY || cy > maxY {
					continue
				}
				if window != nil && window.RadiusMil > 0 && math.Hypot(cx-window.CenterX, cy-window.CenterY) > window.RadiusMil {
					continue
				}
				out.CellCount++
				covered := false
				for _, a := range fillsByLayer[layer] {
					if presimCopperAreaContains(a, cx, cy) {
						covered = true
						break
					}
				}
				if !covered {
					for _, t := range tracksByLayer[layer] {
						if segPtDist(cx, cy, t.X1, t.Y1, t.X2, t.Y2) <= t.Width/2+netPathGeomEps {
							covered = true
							break
						}
					}
				}
				if !covered {
					for _, p := range padsByLayer[layer] {
						if touched, known := pcbPadCopperTouches(p, cx, cy, 0); known && touched {
							covered = true
							break
						}
					}
				}
				if !covered {
					for _, v := range viasByLayer[layer] {
						if v.Dia > 0 && math.Hypot(cx-v.X, cy-v.Y) <= v.Dia/2+netPathGeomEps {
							covered = true
							break
						}
					}
				}
				if covered {
					out.CoveredCellCount++
				}
			}
		}
	}
	out.EstimatedAreaMil2 = float64(out.CoveredCellCount) * gridMil * gridMil
	return out, true
}

func presimSegmentToSegmentContact(a pcbTrack, b pcbTrack) presimTriState {
	if a.Layer != b.Layer || a.Net != b.Net {
		return presimDisconnected
	}
	d := segSegDist(a.X1, a.Y1, a.X2, a.Y2, b.X1, b.Y1, b.X2, b.Y2)
	if d <= a.Width/2+b.Width/2+netPathGeomEps {
		return presimConnected
	}
	return presimDisconnected
}

func presimTrackToFillContact(t pcbTrack, area pcbCopperArea) presimTriState {
	if t.Layer != area.Layer || t.Net != area.Net {
		return presimDisconnected
	}
	if len(area.Contours) == 0 {
		return presimUnknown
	}
	d := copperAreaSegmentDistance(area, [2]float64{t.X1, t.Y1}, [2]float64{t.X2, t.Y2})
	if d <= t.Width/2+netPathGeomEps {
		return presimConnected
	}
	return presimDisconnected
}

func presimTrackToPadContact(t pcbTrack, p pcbPadP) presimTriState {
	if p.Net != t.Net || !padLayerMatches(p.Layer, t.Layer) {
		return presimDisconnected
	}
	gap, err := pcbExactPadSegmentGap(p, [2]float64{t.X1, t.Y1}, [2]float64{t.X2, t.Y2})
	if err != nil {
		return presimUnknown
	}
	if gap <= t.Width/2+netPathGeomEps {
		return presimConnected
	}
	return presimDisconnected
}

func presimViaToTrackContact(v pcbViaP, t pcbTrack) presimTriState {
	if v.Net != t.Net || t.Layer <= 0 {
		return presimDisconnected
	}
	r := v.Dia / 2
	if r <= 0 {
		return presimUnknown
	}
	d := segPtDist(v.X, v.Y, t.X1, t.Y1, t.X2, t.Y2)
	if d <= r+t.Width/2+netPathGeomEps {
		return presimConnected
	}
	return presimDisconnected
}

func presimViaToFillContact(v pcbViaP, area pcbCopperArea) presimTriState {
	if v.Net != area.Net || len(area.Contours) == 0 {
		if len(area.Contours) == 0 {
			return presimUnknown
		}
		return presimDisconnected
	}
	if v.Dia <= 0 {
		return presimUnknown
	}
	if copperAreaPointDistance(area, [2]float64{v.X, v.Y}) <= v.Dia/2+netPathGeomEps {
		return presimConnected
	}
	return presimDisconnected
}

func presimPointToPadContact(p pcbPadP, x, y, radius float64) presimTriState {
	gap, err := pcbExactPadSegmentGap(p, [2]float64{x, y}, [2]float64{x, y})
	if err != nil {
		return presimUnknown
	}
	if gap <= radius+netPathGeomEps {
		return presimConnected
	}
	return presimDisconnected
}

func presimPadToFillContact(p pcbPadP, area pcbCopperArea) presimTriState {
	if p.Net != area.Net || !padLayerMatches(p.Layer, area.Layer) {
		return presimDisconnected
	}
	if len(area.Contours) == 0 {
		return presimUnknown
	}
	if gap, err := pcbExactPadSegmentGap(p, [2]float64{p.X, p.Y}, [2]float64{p.X, p.Y}); err != nil {
		return presimUnknown
	} else if gap <= netPathGeomEps && presimCopperAreaContains(area, p.X, p.Y) {
		return presimConnected
	}
	// Fill edge crosses/touches the pad copper.
	for _, contour := range area.Contours {
		n := len(contour)
		for i := 0; i < n; i++ {
			a, b := contour[i], contour[(i+1)%n]
			gap, err := pcbExactPadSegmentGap(p, a, b)
			if err != nil {
				return presimUnknown
			}
			if gap <= netPathGeomEps {
				return presimConnected
			}
			if touched, known := pcbPadCopperTouches(p, a[0], a[1], 0); known {
				if touched {
					return presimConnected
				}
			} else {
				return presimUnknown
			}
		}
	}
	return presimDisconnected
}

// presimPadToFillStrokeContact distinguishes direct solid-fill contact, a
// stroked thermal-spoke connection, a known-empty stroke inventory and an
// unavailable stroke inventory.
func presimPadToFillStrokeContact(p pcbPadP, fills []pcbCopperArea, strokes []pcbTrack, strokesKnown bool) (presimTriState, string) {
	padKnown := p.exactClearanceKnown()
	if !padKnown {
		return presimUnknown, "unavailable"
	}
	directUnknown := false
	for _, a := range fills {
		st := presimPadToFillContact(p, a)
		if st == presimConnected {
			return presimConnected, "direct-fill"
		}
		if st == presimUnknown {
			directUnknown = true
		}
	}
	if directUnknown {
		return presimUnknown, "unavailable"
	}
	if !strokesKnown {
		return presimUnknown, "unavailable"
	}
	strokeUnknown := false
	for _, s := range strokes {
		st := presimTrackToPadContact(s, p)
		if st == presimConnected {
			return presimConnected, "stroked-path"
		}
		if st == presimUnknown {
			strokeUnknown = true
		}
	}
	if strokeUnknown {
		return presimUnknown, "unavailable"
	}
	return presimDisconnected, "known-empty"
}

// Via/plated-hole capability and plane presence.
func presimViaSpanLayers(v pcbViaP, stackup pcbStackupInfo, spanKnown bool) ([]int, bool) {
	if !v.LayerSpanKnown && !(spanKnown && v.StartLayer > 0 && v.EndLayer > 0) {
		return nil, false
	}
	if !stackup.OrderKnown || len(stackup.Order) == 0 || v.StartLayer <= 0 || v.EndLayer <= 0 {
		return nil, false
	}
	i, j := -1, -1
	for k, l := range stackup.Order {
		if l == v.StartLayer {
			i = k
		}
		if l == v.EndLayer {
			j = k
		}
	}
	if i < 0 || j < 0 {
		return nil, false
	}
	if i > j {
		i, j = j, i
	}
	return append([]int(nil), stackup.Order[i:j+1]...), true
}

func presimPadThroughLayers(p pcbPadP, stackup pcbStackupInfo, platedHoleKnown bool) ([]int, bool) {
	if !platedHoleKnown || p.Layer != pcbLayerMulti || p.Hole == nil || p.Hole.Status != "available" || p.Hole.Plated == nil || !*p.Hole.Plated {
		return nil, false
	}
	if !stackup.OrderKnown || len(stackup.Order) == 0 {
		return nil, false
	}
	return append([]int(nil), stackup.Order...), true
}

type pcbPreSimTopology struct {
	Input            *pcbPreSimInput
	SpanKnown        bool
	PlatedHoleKnown  bool
	FillsKnown       bool
	StrokesKnown     bool
	PlanePresent     map[int]map[string]bool // layer -> net -> present
	AreaEstimateGrid float64

	gndResults     map[string]presimGNDViaResult
	gndResultsOnce bool
}

// GNDViaResults lazily builds and caches the GND via landing/bulk result only
// for callers that need GND connectivity.
func (t *pcbPreSimTopology) GNDViaResults() map[string]presimGNDViaResult {
	if t == nil {
		return map[string]presimGNDViaResult{}
	}
	if !t.gndResultsOnce {
		t.gndResults = t.buildGNDViaResults()
		t.gndResultsOnce = true
	}
	return t.gndResults
}

type presimGNDViaResult struct {
	ViaID       string         `json:"viaId"`
	Landing     presimTriState `json:"landing"`
	ReachesBulk presimTriState `json:"reachesBulk"`
	BulkBy      string         `json:"bulkBy,omitempty"`
	ComponentID int            `json:"componentId,omitempty"`
}

func presimTopologyPlaneContact(t *pcbPreSimTopology, layer int, net string, viaReaches bool) (presimTriState, bool) {
	if t == nil || strings.TrimSpace(net) == "" {
		return presimUnknown, false
	}
	if presimGroundNet(net) {
		for _, pl := range t.Input.Planes {
			if pl.Layer != layer {
				continue
			}
			for _, n := range pl.Nets {
				if strings.EqualFold(strings.TrimSpace(n), strings.TrimSpace(net)) {
					if viaReaches {
						return presimConnected, true
					}
					return presimDisconnected, true
				}
			}
		}
		return presimDisconnected, false
	}
	if t.PlanePresent != nil && t.PlanePresent[layer][net] {
		return presimUnknown, true // planePresent only; never contact/connect
	}
	return presimUnknown, false
}

// buildPresimCopperTopology builds the read-only topology. Unknown geometry is
// preserved as unknown; nothing is assumed connected from missing data.
func buildPresimCopperTopology(in *pcbPreSimInput) *pcbPreSimTopology {
	if in == nil {
		return nil
	}
	cfg := in.Config.withDefaults()
	top := &pcbPreSimTopology{
		Input:            in,
		SpanKnown:        in.ViaSpanKnown,
		PlatedHoleKnown:  in.PlatedHoleKnown,
		FillsKnown:       in.TopologyFillsKnown || in.PouredFillsKnown,
		StrokesKnown:     in.TopologyStrokesKnown,
		PlanePresent:     map[int]map[string]bool{},
		AreaEstimateGrid: cfg.GndAreaSamplingGridMil,
	}
	fills := append([]pcbCopperArea(nil), in.TopologyFills...)
	if len(fills) == 0 && len(in.GNDFills) > 0 {
		fills = append(fills, in.GNDFills...)
	}
	top.Input = in
	// Work on a local shallow copy of input augmented with resolved copper.
	buf := *in
	buf.TopologyFills = fills
	buf.TopologyStrokes = in.TopologyStrokes
	top.Input = &buf
	for _, pl := range in.Planes {
		if top.PlanePresent[pl.Layer] == nil {
			top.PlanePresent[pl.Layer] = map[string]bool{}
		}
		for _, n := range pl.Nets {
			n = strings.TrimSpace(n)
			if n != "" {
				top.PlanePresent[pl.Layer][n] = true
			}
		}
	}
	return top
}

type presimGndNode struct {
	id        int
	kind      string // fill|stroke|track|pad|via|plane
	layer     int
	net       string
	fillIdx   int
	strokeIdx int
	trackIdx  int
	padIdx    int
	viaIdx    int
	planeNet  string
}

type presimGndGraph struct {
	parent []int
	nodes  []presimGndNode
}

func (g *presimGndGraph) add(n presimGndNode) int {
	n.id = len(g.nodes)
	g.nodes = append(g.nodes, n)
	g.parent = append(g.parent, n.id)
	return n.id
}
func (g *presimGndGraph) find(i int) int {
	for g.parent[i] != i {
		g.parent[i] = g.parent[g.parent[i]]
		i = g.parent[i]
	}
	return i
}
func (g *presimGndGraph) union(a, b int) {
	ra, rb := g.find(a), g.find(b)
	if ra != rb {
		if ra < rb {
			g.parent[rb] = ra
		} else {
			g.parent[ra] = rb
		}
	}
}

func (t *pcbPreSimTopology) buildGNDViaResults() map[string]presimGNDViaResult {
	out := map[string]presimGNDViaResult{}
	in := t.Input
	if in == nil || len(in.Vias) == 0 {
		return out
	}
	cfg := in.Config.withDefaults()
	g := &presimGndGraph{}
	var tracks []pcbTrack
	for _, tr := range in.Tracks {
		if presimGroundNet(tr.Net) {
			tracks = append(tracks, tr)
		}
	}
	for _, a := range in.Arcs {
		if !presimGroundNet(a.Net) {
			continue
		}
		curve, _, err := flattenNetPathArc(a)
		if err != nil {
			continue
		}
		for i := 0; i+1 < len(curve); i++ {
			tracks = append(tracks, pcbTrack{ID: a.ID, Net: a.Net, Layer: a.Layer, Width: a.Width, X1: curve[i].x, Y1: curve[i].y, X2: curve[i+1].x, Y2: curve[i+1].y})
		}
	}
	var fills []pcbCopperArea
	for _, a := range in.TopologyFills {
		if presimGroundNet(a.Net) {
			fills = append(fills, a)
		}
	}
	if len(fills) == 0 {
		for _, a := range in.GNDFills {
			if presimGroundNet(a.Net) {
				fills = append(fills, a)
			}
		}
	}
	var fillIDs []int
	for i, a := range fills {
		fillIDs = append(fillIDs, g.add(presimGndNode{kind: "fill", layer: a.Layer, net: a.Net, fillIdx: i}))
	}
	var strokeIDs []int
	for i, s := range in.TopologyStrokes {
		if presimGroundNet(s.Net) {
			strokeIDs = append(strokeIDs, g.add(presimGndNode{kind: "stroke", layer: s.Layer, net: s.Net, strokeIdx: i}))
		}
	}
	var trackIDs []int
	for i, tr := range tracks {
		trackIDs = append(trackIDs, g.add(presimGndNode{kind: "track", layer: tr.Layer, net: tr.Net, trackIdx: i}))
	}
	var padIDs []int
	for i, p := range in.Pads {
		if presimGroundNet(p.Net) {
			padIDs = append(padIDs, g.add(presimGndNode{kind: "pad", layer: p.Layer, net: p.Net, padIdx: i}))
		}
	}
	var viaIDs []int
	for i, v := range in.Vias {
		if presimGroundNet(v.Net) {
			viaIDs = append(viaIDs, g.add(presimGndNode{kind: "via", layer: 0, net: v.Net, viaIdx: i}))
		}
	}
	var planeIDs []int
	for pidx, pl := range in.Planes {
		for _, n := range pl.Nets {
			if !presimGroundNet(n) {
				continue
			}
			id := g.add(presimGndNode{kind: "plane", layer: pl.Layer, net: n, planeNet: strings.ToUpper(strings.TrimSpace(n))})
			planeIDs = append(planeIDs, id)
			_ = pidx
		}
	}
	// Group nodes by (layer, net) so same-layer contacts only compare objects
	// that can physically touch.
	type lnKey struct {
		layer int
		net   string
	}
	allSegIDs := append(append([]int{}, trackIDs...), strokeIDs...)
	segFor := func(nodeID int) pcbTrack {
		n := g.nodes[nodeID]
		if n.kind == "track" {
			return tracks[n.trackIdx]
		}
		return in.TopologyStrokes[n.strokeIdx]
	}
	segByLN := map[lnKey][]int{}
	for _, sid := range allSegIDs {
		seg := segFor(sid)
		k := lnKey{seg.Layer, seg.Net}
		segByLN[k] = append(segByLN[k], sid)
	}
	fillByLN := map[lnKey][]int{}
	for _, fid := range fillIDs {
		n := g.nodes[fid]
		k := lnKey{n.layer, n.net}
		fillByLN[k] = append(fillByLN[k], fid)
	}
	padByLN := map[lnKey][]int{}
	padLayers := append([]int(nil), in.Stackup.Order...)
	if len(padLayers) == 0 {
		padLayers = []int{1, 2}
	}
	for _, pid := range padIDs {
		n := g.nodes[pid]
		layers := []int{n.layer}
		if n.layer == pcbLayerMulti {
			layers = padLayers
		}
		for _, l := range layers {
			k := lnKey{l, n.net}
			padByLN[k] = append(padByLN[k], pid)
		}
	}
	planeByLN := map[lnKey][]int{}
	for _, plid := range planeIDs {
		n := g.nodes[plid]
		k := lnKey{n.layer, n.net}
		planeByLN[k] = append(planeByLN[k], plid)
	}
	for k, segs := range segByLN {
		for i := 0; i < len(segs); i++ {
			a := segFor(segs[i])
			for j := i + 1; j < len(segs); j++ {
				b := segFor(segs[j])
				if presimSegmentToSegmentContact(a, b) == presimConnected {
					g.union(segs[i], segs[j])
				}
			}
			for _, fid := range fillByLN[k] {
				if presimTrackToFillContact(a, fills[g.nodes[fid].fillIdx]) == presimConnected {
					g.union(segs[i], fid)
				}
			}
			for _, pid := range padByLN[k] {
				if presimTrackToPadContact(a, in.Pads[g.nodes[pid].padIdx]) == presimConnected {
					g.union(segs[i], pid)
				}
			}
		}
	}
	// Pad <-> solid fill contacts (even when no track exists on that layer/net).
	for k, pids := range padByLN {
		for _, pid := range pids {
			p := in.Pads[g.nodes[pid].padIdx]
			for _, fid := range fillByLN[k] {
				if presimPadToFillContact(p, fills[g.nodes[fid].fillIdx]) == presimConnected {
					g.union(pid, fid)
				}
			}
		}
	}
	// Via contacts and plane contacts (lookup by the via's actual layer span).
	viaVerified := map[int]bool{}
	for _, vid := range viaIDs {
		v := in.Vias[g.nodes[vid].viaIdx]
		layers, ok := presimViaSpanLayers(v, in.Stackup, in.ViaSpanKnown)
		if !ok {
			continue
		}
		viaVerified[vid] = true
		for _, l := range layers {
			k := lnKey{l, v.Net}
			for _, fid := range fillByLN[k] {
				if presimViaToFillContact(v, fills[g.nodes[fid].fillIdx]) == presimConnected {
					g.union(vid, fid)
				}
			}
			for _, sid := range segByLN[k] {
				if presimViaToTrackContact(v, segFor(sid)) == presimConnected {
					g.union(vid, sid)
				}
			}
			for _, pid := range padByLN[k] {
				if presimPointToPadContact(in.Pads[g.nodes[pid].padIdx], v.X, v.Y, v.Dia/2) == presimConnected {
					g.union(vid, pid)
				}
			}
			for _, plid := range planeByLN[k] {
				g.union(vid, plid)
			}
		}
	}
	// Plated through-hole pads reaching planes (only with verified evidence).
	for _, pid := range padIDs {
		p := in.Pads[g.nodes[pid].padIdx]
		layers, ok := presimPadThroughLayers(p, in.Stackup, in.PlatedHoleKnown)
		if !ok {
			continue
		}
		for _, l := range layers {
			for _, plid := range planeByLN[lnKey{l, p.Net}] {
				g.union(pid, plid)
			}
		}
	}
	// Component bulk status.
	rootHasPlane := map[int]bool{}
	rootFillIndices := map[int][]int{}
	for _, plid := range planeIDs {
		rootHasPlane[g.find(plid)] = true
	}
	for fi, fid := range fillIDs {
		r := g.find(fid)
		rootFillIndices[r] = append(rootFillIndices[r], fi)
	}
	// Recompute roots after all unions for fill ownership.
	rootHasPlane = map[int]bool{}
	for _, plid := range planeIDs {
		rootHasPlane[g.find(plid)] = true
	}
	rootFillIndices = map[int][]int{}
	for _, fid := range fillIDs {
		r := g.find(fid)
		rootFillIndices[r] = append(rootFillIndices[r], g.nodes[fid].fillIdx)
	}
	bulkByRoot := map[int]string{}
	for r := range rootHasPlane {
		bulkByRoot[r] = "plane"
	}
	for r, idxs := range rootFillIndices {
		if bulkByRoot[r] != "" {
			continue
		}
		if !t.FillsKnown || len(idxs) == 0 {
			continue
		}
		var areas []pcbCopperArea
		for _, fi := range idxs {
			areas = append(areas, fills[fi])
		}
		est, ok := presimEstimateCopperArea(areas, cfg.GndAreaSamplingGridMil, nil)
		if ok && est.EstimatedAreaMil2 >= cfg.MinGndBulkAreaMil2 {
			bulkByRoot[r] = "fillArea"
		}
	}
	// For each GND via report landing and bulk.
	for _, vid := range viaIDs {
		v := in.Vias[g.nodes[vid].viaIdx]
		res := presimGNDViaResult{ViaID: v.ID}
		if !viaVerified[vid] {
			res.Landing, res.ReachesBulk = presimUnknown, presimUnknown
			out[v.ID] = res
			continue
		}
		root := g.find(vid)
		res.ComponentID = root
		landed := false
		for i := range g.nodes {
			if i == vid || g.find(i) != root {
				continue
			}
			kind := g.nodes[i].kind
			if kind == "fill" || kind == "stroke" || kind == "track" || kind == "pad" || kind == "plane" {
				// A component of only a single plane still means contact if the via
				// spans that plane layer; plane union already required span match.
				landed = true
				break
			}
		}
		if landed {
			res.Landing = presimConnected
		} else {
			res.Landing = presimDisconnected
		}
		if bulkByRoot[root] != "" {
			res.ReachesBulk = presimConnected
			res.BulkBy = bulkByRoot[root]
		} else if len(fillIDs) > 0 && t.FillsKnown {
			res.ReachesBulk = presimDisconnected
		} else if len(planeIDs) == 0 && !t.FillsKnown {
			res.ReachesBulk = presimUnknown
		} else {
			res.ReachesBulk = presimDisconnected
		}
		out[v.ID] = res
	}
	return out
}
