package app

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/zhoushoujianwork/easyeda-agent/internal/spec"
)

func presimTestRectPad(des, num, net string, layer int, x, y, w, h float64) pcbPadP {
	return pcbPadP{
		ID: des + "." + num, Designator: des, Number: num, Net: net, Layer: layer,
		X: x, Y: y, W: w, H: h, Shape: "RECT", ShapeOK: true, ShapeW: w, ShapeH: h,
	}
}

func TestPresimExtensionConfigParseValidation(t *testing.T) {
	cfg, err := parsePcbPreSimConfig([]byte(`{
		"minGndBulkAreaMil2": 20000,
		"gndAreaSamplingGridMil": 10,
		"extensions": {
			"critical-length-v2": {"enabled": true, "maxStubMil": 40, "maxDelayPs": 900},
			"via-density": {"enabled": false, "windowMil": 400, "maxViasPerWindow": 12},
			"power-noise-zone": {"enabled": true, "noiseCouplingMinMil": 50},
			"thermal-spread": {"enabled": true, "areaSamplingGridMil": 20}
		},
		"netDeclarations": {
			"VBUS": {"type": "high_current", "currentA": 2, "noiseSource": true, "maxExposedRunMil": 120, "minViasPerTransition": 2, "viaCurrentCapacityA": 1.0, "minCopperAreaMil2": 5000},
			"CLK": {"type": "clock", "noiseSource": true, "maxStubMil": 30},
			"SW": {"noiseSource": true},
			"VREF": {"type": "analog_sensitive", "keepoutMil": 60, "maxExposedRunMil": 90}
		},
		"thermalTargets": [
			{"kind": "heat_source", "designator": "U1", "pad": "1", "net": "VBUS", "radiusMil": 150, "minCopperAreaMil2": 6000},
			{"kind": "thermal_pad", "designator": "U2", "pad": "EP", "net": "GND", "minThermalVias": 6}
		],
		"viaDensityExemptRegions": [
			{"kind": "stitching", "net": "GND", "shape": "rect", "rect": [0, 0, 100, 100]},
			{"kind": "thermal_array", "designator": "U2", "pad": "EP"}
		]
	}`))
	if err != nil {
		t.Fatalf("valid extension config rejected: %v", err)
	}
	if cfg.MinGndBulkAreaMil2 != 20000 || cfg.GndAreaSamplingGridMil != 10 {
		t.Fatalf("common thresholds not parsed: %+v", cfg)
	}
	if cfg.Extensions.CriticalLengthV2 == nil || !cfg.Extensions.CriticalLengthV2.Enabled ||
		cfg.Extensions.ViaDensity == nil || cfg.Extensions.ViaDensity.Enabled ||
		cfg.Extensions.PowerNoiseZone == nil || cfg.Extensions.ThermalSpread == nil {
		t.Fatalf("extension switch objects not parsed: %+v", cfg.Extensions)
	}
	vbus := cfg.NetDeclarations["VBUS"]
	if !vbus.NoiseSource || vbus.MaxExposedRunMil != 120 || vbus.MinViasPerTransition != 2 || vbus.ViaCurrentCapacityA != 1 {
		t.Fatalf("multi-role declaration not parsed: %+v", vbus)
	}
	sw := cfg.NetDeclarations["SW"]
	if sw.Type != "" || !sw.NoiseSource {
		t.Fatalf("noiseSource-only declaration not parsed: %+v", sw)
	}
	if len(cfg.ThermalTargets) != 2 || len(cfg.ViaDensityExemptRegions) != 2 {
		t.Fatalf("targets not parsed: %+v %+v", cfg.ThermalTargets, cfg.ViaDensityExemptRegions)
	}

	// Effective values expose provisional provenance and never invent per-layer
	// delay constants when unset.
	eff := defaultPcbPreSimConfig().EffectiveViaDensityExt()
	if eff.WindowMil <= 0 || eff.Sources["windowMil"] != "provisional-default" {
		t.Fatalf("via density provisional defaults wrong: %+v", eff)
	}
	crit := cfg.EffectiveCriticalLengthExt()
	if crit.MaxStubMil != 40 || crit.Sources["maxStubMil"] != "config" ||
		crit.OuterPropagationDelayPsMil != 0 || crit.Sources["outerPropagationDelayPsPerMil"] != "unset" {
		t.Fatalf("critical extension effective values wrong: %+v", crit)
	}

	bad := map[string]string{
		"unknown extension":           `{"extensions":{"mystery":{"enabled":true}}}`,
		"unknown nested field":        `{"extensions":{"via-density":{"enabled":true,"typo":1}}}`,
		"zero threshold disabled":     `{"extensions":{"via-density":{"enabled":false,"windowMil":0}}}`,
		"negative threshold":          `{"extensions":{"thermal-spread":{"enabled":true,"areaSamplingGridMil":-1}}}`,
		"wrong field in extension":    `{"extensions":{"via-density":{"enabled":true,"thermalSpreadRadiusMil":100}}}`,
		"zero common bulk":            `{"minGndBulkAreaMil2":0}`,
		"negative common grid":        `{"gndAreaSamplingGridMil":-10}`,
		"missing type":                `{"netDeclarations":{"N":{"currentA":1}}}`,
		"maxStub on analog":           `{"netDeclarations":{"A":{"type":"analog_sensitive","maxStubMil":10}}}`,
		"keepout on high_current":     `{"netDeclarations":{"P":{"type":"high_current","keepoutMil":10}}}`,
		"keepout on noiseSource":      `{"netDeclarations":{"N":{"noiseSource":true,"keepoutMil":10}}}`,
		"exposed run on high_current": `{"netDeclarations":{"P":{"type":"high_current","maxExposedRunMil":10}}}`,
		"thermal via on clock":        `{"netDeclarations":{"C":{"type":"clock","minThermalVias":2}}}`,
		"negative extension decl":     `{"netDeclarations":{"A":{"type":"analog_sensitive","keepoutMil":-1}}}`,
		"thermal target missing pad":  `{"thermalTargets":[{"kind":"heat_source","designator":"U1","net":"VBUS"}]}`,
		"thermal pad wrong field":     `{"thermalTargets":[{"kind":"thermal_pad","designator":"U1","pad":"EP","net":"GND","radiusMil":20}]}`,
		"heat source min vias":        `{"thermalTargets":[{"kind":"heat_source","designator":"U1","pad":"1","net":"VBUS","minThermalVias":2}]}`,
		"duplicate thermal target":    `{"thermalTargets":[{"kind":"thermal_pad","designator":"U1","pad":"EP","net":"GND"},{"kind":"thermal_pad","designator":"U1","pad":"EP","net":"GND"}]}`,
		"stitching non gnd":           `{"viaDensityExemptRegions":[{"kind":"stitching","net":"VCC","shape":"rect","rect":[0,0,10,10]}]}`,
		"stitching bad rect":          `{"viaDensityExemptRegions":[{"kind":"stitching","net":"GND","shape":"rect","rect":[0,0,0,10]}]}`,
		"thermal array with net":      `{"viaDensityExemptRegions":[{"kind":"thermal_array","designator":"U1","pad":"EP","net":"GND"}]}`,
		"unknown region kind":         `{"viaDensityExemptRegions":[{"kind":"other","designator":"U1","pad":"EP"}]}`,
	}
	for name, raw := range bad {
		if _, err := parsePcbPreSimConfig([]byte(raw)); err == nil {
			t.Errorf("%s must be rejected", name)
		}
	}
}

func TestPresimExtensionStatusesAndBlockers(t *testing.T) {
	in := presimTestInput()
	in.Pads = []pcbPadP{presimTestRectPad("U1", "1", "AVREF", 1, 0, 0, 10, 10)}
	in.Tracks = []pcbTrack{trk("t1", "AVREF", 1, 0, 0, 100, 0)}
	in.Stackup = pcbStackupInfo{Order: []int{1, 2}, OrderKnown: true}

	// No extensions: legacy report shape/scope unchanged.
	rep := buildPcbPreSimReport(in)
	if len(rep.Extensions) != 0 || len(rep.Suppressed) != 0 {
		t.Fatalf("default report must not carry extension fields: %+v %+v", rep.Extensions, rep.Suppressed)
	}
	if !strings.Contains(strings.Join(rep.Scope, " "), "via-density clusters") {
		t.Fatalf("default scope must still mark via-density not judged: %v", rep.Scope)
	}

	mkExtRep := func(cfg pcbPreSimConfig) *pcbPreSimReport {
		inConfig := in
		inConfig.Config = cfg
		return buildPcbPreSimReport(inConfig)
	}
	statusOf := func(rep *pcbPreSimReport, name string) *pcbPreSimExtensionStatus {
		for i := range rep.Extensions {
			if rep.Extensions[i].Name == name {
				return &rep.Extensions[i]
			}
		}
		return nil
	}

	// Disabled requested extension reports disabled without blockers/scope change.
	cfg := defaultPcbPreSimConfig()
	cfg.Extensions.ViaDensity = &pcbPreSimViaDensityExt{Enabled: false}
	rep = mkExtRep(cfg)
	if st := statusOf(rep, "via-density"); st == nil || st.Status != "disabled" || len(st.Blockers) != 0 {
		t.Fatalf("disabled extension status wrong: %+v", st)
	}
	if len(rep.Blockers) != 0 {
		t.Fatalf("disabled extension must not add blockers: %+v", rep.Blockers)
	}

	// Enabled without applicable objects -> not_applicable, no blockers, and
	// scope no longer claims via-density clusters are unjudged.
	cfg.Extensions.ViaDensity = &pcbPreSimViaDensityExt{Enabled: true}
	rep = mkExtRep(cfg)
	if st := statusOf(rep, "via-density"); st == nil || st.Status != "not_applicable" || len(st.Blockers) != 0 {
		t.Fatalf("no-via via-density must be not_applicable: %+v", st)
	}
	if strings.Contains(strings.Join(rep.Scope, " "), "via-density clusters") {
		t.Fatalf("enabled via-density scope must be dynamic: %v", rep.Scope)
	}

	// Enabled with applicable vias -> explicit unsupported blocker until M2.
	inVias := in
	inVias.Config = cfg
	inVias.Vias = []pcbViaP{{ID: "v1", Net: "GND", X: 10, Y: 10, Dia: 24}}
	rep = buildPcbPreSimReport(inVias)
	st := statusOf(rep, "via-density")
	if st == nil || st.Status != "unsupported" || len(st.Blockers) != 1 || st.Blockers[0].Code != riskBlockerPresimExtensionUnsupported {
		t.Fatalf("enabled via-density must report explicit unsupported blocker: %+v", st)
	}
	if !hasRiskBlockerCode(rep.Blockers, riskBlockerPresimExtensionUnsupported) {
		t.Fatalf("extension blocker not aggregated to preSim.blockers: %+v", rep.Blockers)
	}

	// power-noise-zone: noiseSource alone has no sensitive counterpart -> NA;
	// analog_sensitive makes decap-return applicable.
	cfg = defaultPcbPreSimConfig()
	cfg.Extensions.PowerNoiseZone = &pcbPreSimPowerNoiseZoneExt{Enabled: true}
	cfg.NetDeclarations = map[string]pcbPreSimNetDecl{"SW": {NoiseSource: true}}
	inCfg := in
	inCfg.Config = cfg
	rep = buildPcbPreSimReport(inCfg)
	if st := statusOf(rep, "power-noise-zone"); st == nil || st.Status != "not_applicable" {
		t.Fatalf("noiseSource-only zone must be not_applicable: %+v", st)
	}
	cfg.NetDeclarations["AVREF"] = pcbPreSimNetDecl{Type: "analog_sensitive"}
	inCfg.Config = cfg
	rep = buildPcbPreSimReport(inCfg)
	st = statusOf(rep, "power-noise-zone")
	if st == nil || st.Status != "unsupported" || len(st.Subchecks) != 2 {
		t.Fatalf("analog-sensitive zone status wrong: %+v", st)
	}
	if st.Subchecks[0].Name != "noise-coupling" || st.Subchecks[0].Status != "not_applicable" ||
		st.Subchecks[1].Name != "decap-return" || st.Subchecks[1].Status != "unsupported" {
		t.Fatalf("zone subcheck applicability wrong: %+v", st.Subchecks)
	}

	// thermal-spread and critical-length-v2 applicability.
	cfg = defaultPcbPreSimConfig()
	cfg.Extensions.ThermalSpread = &pcbPreSimThermalSpreadExt{Enabled: true}
	cfg.ThermalTargets = []pcbPreSimThermalTarget{{Kind: "thermal_pad", Designator: "U1", Pad: "1", Net: "AVREF", MinThermalVias: 4}}
	inCfg.Config = cfg
	rep = buildPcbPreSimReport(inCfg)
	if st := statusOf(rep, "thermal-spread"); st == nil || st.Status != "unsupported" {
		t.Fatalf("thermal target must make thermal-spread applicable: %+v", st)
	}
	// Target resolution is checked against read pads: net mismatch and missing
	// pad produce limitations, never silent application.
	cfg.ThermalTargets = []pcbPreSimThermalTarget{
		{Kind: "thermal_pad", Designator: "U1", Pad: "1", Net: "OTHER", MinThermalVias: 4},
		{Kind: "heat_source", Designator: "U9", Pad: "1", Net: "AVREF"},
	}
	cfg.ViaDensityExemptRegions = []pcbPreSimViaDensityExemptRegion{
		{Kind: "thermal_array", Designator: "U9", Pad: "1"},
		{Kind: "stitching", Net: "GND", Shape: "rect", Rect: []float64{0, 0, 10, 10}},
	}
	inCfg.Config = cfg
	rep = buildPcbPreSimReport(inCfg)
	lims := strings.Join(rep.Limitations, " | ")
	if !strings.Contains(lims, "declares net \"OTHER\" but pad net is \"AVREF\"") ||
		!strings.Contains(lims, "U9.1) pad not found on board") ||
		!strings.Contains(lims, "net \"GND\" not present on board") {
		t.Fatalf("target resolution limitations missing: %s", lims)
	}
	cfg = defaultPcbPreSimConfig()
	cfg.Extensions.ThermalSpread = &pcbPreSimThermalSpreadExt{Enabled: true}
	inCfg.Config = cfg
	rep = buildPcbPreSimReport(inCfg)
	if st := statusOf(rep, "thermal-spread"); st == nil || st.Status != "not_applicable" {
		t.Fatalf("thermal-spread without declarations must be not_applicable: %+v", st)
	}
	// Net-level minThermalVias without a thermal_pad target has no region and
	// must not make the thermal-via-array subcheck applicable.
	cfg.NetDeclarations = map[string]pcbPreSimNetDecl{"AVREF": {Type: "high_current", MinThermalVias: 4}}
	inCfg.Config = cfg
	rep = buildPcbPreSimReport(inCfg)
	if st := statusOf(rep, "thermal-spread"); st == nil || st.Status != "not_applicable" {
		t.Fatalf("net-level minThermalVias without a thermal_pad target must be not_applicable: %+v", st)
	}
	cfg = defaultPcbPreSimConfig()
	cfg.Extensions.CriticalLengthV2 = &pcbPreSimCriticalLengthExt{Enabled: true}
	cfg.NetDeclarations = map[string]pcbPreSimNetDecl{"AVREF": {Type: "clock", MaxStubMil: 20}}
	inCfg.Config = cfg
	rep = buildPcbPreSimReport(inCfg)
	if st := statusOf(rep, "critical-length-v2"); st == nil || st.Status != "unsupported" {
		t.Fatalf("declared clock must make critical-length-v2 applicable: %+v", st)
	}
}

func TestPresimMultiRoleDeclarationMerge(t *testing.T) {
	derived := map[string]pcbPreSimNetDecl{
		"USB_DP": {Type: "diff_pair", TrackWidthMil: 12, MaxVias: func() *int { v := 2; return &v }()},
	}
	merged := mergePresimDeclarations(derived, map[string]pcbPreSimNetDecl{
		"USB_DP": {NoiseSource: true},
	})
	d := merged["USB_DP"]
	if d.Type != "diff_pair" || d.TrackWidthMil != 12 || d.MaxVias == nil || *d.MaxVias != 2 || !d.NoiseSource {
		t.Fatalf("role-only noiseSource must keep block primary type/fields: %+v", d)
	}
	merged = mergePresimDeclarations(derived, map[string]pcbPreSimNetDecl{
		"USB_DP": {Type: "clock", NoiseSource: true, MaxStubMil: 10},
	})
	d = merged["USB_DP"]
	if d.Type != "clock" || !d.NoiseSource || d.MaxStubMil != 10 {
		t.Fatalf("explicit primary type must override block type: %+v", d)
	}
}

func TestPresimMaterializedCopperParseAllNetsAndStrokes(t *testing.T) {
	outer := pointsPolygonSource([][2]float64{{0, 0}, {100, 0}, {100, 100}, {0, 100}})
	strokePath := []any{0.0, 0.0, "L", 40.0, 0.0}
	raw := []any{
		map[string]any{
			"primitiveId": "p-gnd", "net": "GND", "layer": 2.0,
			"fills": []any{
				map[string]any{"id": "solid", "fill": true, "source": []any{outer}},
				map[string]any{"id": "spoke", "fill": false, "lineWidth": 8.0, "source": strokePath},
			},
		},
		map[string]any{
			"primitiveId": "p-vcc", "net": "VCC", "layer": 1.0,
			"fills": []any{map[string]any{"id": "vcc", "fill": true, "source": []any{outer}}},
		},
	}
	fills, strokes, err := parsePresimMaterializedCopper(raw)
	if err != nil {
		t.Fatalf("parse materialized copper: %v", err)
	}
	if len(fills) != 2 || fills[0].Net != "GND" || fills[1].Net != "VCC" {
		t.Fatalf("all-net fills wrong: %+v", fills)
	}
	if len(strokes) != 1 || strokes[0].Net != "GND" || strokes[0].Width != 8 || strokes[0].X2 != 40 {
		t.Fatalf("thermal stroke segments wrong: %+v", strokes)
	}
	if _, _, err := parsePresimMaterializedCopper([]any{map[string]any{
		"primitiveId": "p", "net": "GND", "layer": 1.0,
		"fills": []any{map[string]any{"id": "s", "fill": false, "source": strokePath}},
	}}); err == nil {
		t.Fatal("stroke without lineWidth must be rejected")
	}
}

func TestPresimTopologyTriStateContacts(t *testing.T) {
	fill := presimRectArea("gnd-fill", "GND", 2, 0, 0, 100, 100)
	baseTrk := trk("tr", "SIG", 1, 0, 0, 100, 0)
	baseTrk.Width = 10
	p := presimTestRectPad("U1", "1", "SIG", 1, 50, 0, 20, 20)

	// track-track: touching vs apart vs different layer.
	other := trk("o", "SIG", 1, 100, 0, 200, 0)
	if got := presimSegmentToSegmentContact(baseTrk, other); got != presimConnected {
		t.Fatalf("touching tracks should connect: %s", got)
	}
	other.X1, other.X2 = 300, 400
	if got := presimSegmentToSegmentContact(baseTrk, other); got != presimDisconnected {
		t.Fatalf("apart tracks should be disconnected: %s", got)
	}
	other.Layer = 2
	if got := presimSegmentToSegmentContact(baseTrk, other); got != presimDisconnected {
		t.Fatalf("different layer tracks must not connect: %s", got)
	}

	// track-pad known and unknown shape.
	if got := presimTrackToPadContact(baseTrk, p); got != presimConnected {
		t.Fatalf("track through RECT pad should connect: %s", got)
	}
	unknownPad := p
	unknownPad.ShapeOK = false
	if got := presimTrackToPadContact(baseTrk, unknownPad); got != presimUnknown {
		t.Fatalf("unknown pad shape must be unknown: %s", got)
	}

	// track-fill by copper band width (centerline outside fill edge but band overlaps).
	edge := trk("edge", "GND", 2, -5, 50, 5, 50)
	edge.Width = 20
	if got := presimTrackToFillContact(edge, fill); got != presimConnected {
		t.Fatalf("wide track band overlapping fill edge should connect: %s", got)
	}
	far := trk("far", "GND", 2, -100, 50, -50, 50)
	far.Width = 10
	if got := presimTrackToFillContact(far, fill); got != presimDisconnected {
		t.Fatalf("far track should disconnect: %s", got)
	}
	empty := fill
	empty.Contours = nil
	if got := presimTrackToFillContact(edge, empty); got != presimUnknown {
		t.Fatalf("missing fill contours must be unknown: %s", got)
	}

	// via to fill includes via pad radius; missing diameter is unknown.
	via := pcbViaP{ID: "v", Net: "GND", X: -5, Y: 50, Dia: 20}
	if got := presimViaToFillContact(via, fill); got != presimConnected {
		t.Fatalf("via pad radius overlapping fill should connect: %s", got)
	}
	via.X = -50
	if got := presimViaToFillContact(via, fill); got != presimDisconnected {
		t.Fatalf("far via should disconnect: %s", got)
	}
	via.Dia = 0
	if got := presimViaToFillContact(via, fill); got != presimUnknown {
		t.Fatalf("unknown via diameter must be unknown: %s", got)
	}
}

func TestPresimPadFillStrokeContactModes(t *testing.T) {
	fill := presimRectArea("gnd-fill", "GND", 1, 0, 0, 100, 100)
	inside := presimTestRectPad("U1", "EP", "GND", 1, 50, 50, 10, 10)
	// Direct fill contact wins even when stroke inventory is unavailable.
	if st, mode := presimPadToFillStrokeContact(inside, []pcbCopperArea{fill}, nil, false); st != presimConnected || mode != "direct-fill" {
		t.Fatalf("direct fill mode wrong: %s/%s", st, mode)
	}
	// Pad outside fill, unknown stroke inventory -> unknown (not disconnected).
	outside := presimTestRectPad("U2", "1", "GND", 1, 150, 150, 10, 10)
	if st, mode := presimPadToFillStrokeContact(outside, []pcbCopperArea{fill}, nil, false); st != presimUnknown || mode != "unavailable" {
		t.Fatalf("unavailable stroke inventory must be unknown: %s/%s", st, mode)
	}
	// Known-empty stroke inventory -> disconnected.
	if st, mode := presimPadToFillStrokeContact(outside, []pcbCopperArea{fill}, nil, true); st != presimDisconnected || mode != "known-empty" {
		t.Fatalf("known-empty strokes must disconnect: %s/%s", st, mode)
	}
	// Stroked path touching the pad -> connected.
	stroke := pcbTrack{ID: "spoke", Net: "GND", Layer: 1, X1: 155, Y1: 155, X2: 155, Y2: 170, Width: 8}
	if st, mode := presimPadToFillStrokeContact(outside, []pcbCopperArea{fill}, []pcbTrack{stroke}, true); st != presimConnected || mode != "stroked-path" {
		t.Fatalf("buffered stroke contact must connect: %s/%s", st, mode)
	}
	unknownPad := outside
	unknownPad.ShapeOK = false
	if st, mode := presimPadToFillStrokeContact(unknownPad, []pcbCopperArea{fill}, []pcbTrack{stroke}, true); st != presimUnknown || mode != "unavailable" {
		t.Fatalf("unknown pad must stay unknown: %s/%s", st, mode)
	}
}

func TestPresimTopologyGNDBulkViaLandingAndPlanes(t *testing.T) {
	base := presimTestInput()
	base.Stackup = pcbStackupInfo{Order: []int{1, 2}, OrderKnown: true}
	base.PoursKnown = true
	base.Config.MinGndBulkAreaMil2 = 5000
	base.Config.GndAreaSamplingGridMil = 25

	fill := presimRectArea("gnd-fill", "GND", 1, 0, 0, 100, 100)
	base.TopologyFills = []pcbCopperArea{fill}
	base.TopologyFillsKnown = true
	base.TopologyStrokesKnown = true
	base.ViaSpanKnown = true
	base.Vias = []pcbViaP{{ID: "vg", Net: "GND", X: 50, Y: 50, Dia: 24, LayerSpanKnown: true, StartLayer: 1, EndLayer: 2}}

	top := buildPresimCopperTopology(&base)
	res, ok := top.GNDViaResults()["vg"]
	if !ok || res.Landing != presimConnected || res.ReachesBulk != presimConnected || res.BulkBy != "fillArea" {
		t.Fatalf("via in large fill must land and reach bulk: %+v", res)
	}

	// Unknown span -> landing/bulk unknown, never inferred as through via.
	noSpan := base
	noSpan.ViaSpanKnown = false
	noSpan.Vias = []pcbViaP{{ID: "vg", Net: "GND", X: 50, Y: 50, Dia: 24}}
	res = buildPresimCopperTopology(&noSpan).GNDViaResults()["vg"]
	if res.Landing != presimUnknown || res.ReachesBulk != presimUnknown {
		t.Fatalf("unknown via span must be unknown: %+v", res)
	}

	// Small isolated fill lands but does not reach bulk.
	cfg := base.Config
	cfg.MinGndBulkAreaMil2 = 50000
	small := base
	small.Config = cfg
	small.TopologyFills = []pcbCopperArea{presimRectArea("tiny", "GND", 1, 0, 0, 25, 25)}
	small.Vias = []pcbViaP{{ID: "vg", Net: "GND", X: 10, Y: 10, Dia: 24, LayerSpanKnown: true, StartLayer: 1, EndLayer: 2}}
	res = buildPresimCopperTopology(&small).GNDViaResults()["vg"]
	if res.Landing != presimConnected || res.ReachesBulk != presimDisconnected {
		t.Fatalf("small isolated fill must land but not reach bulk: %+v", res)
	}

	// GND plane gives bulk even without fills; non-GND plane is presence-only.
	planeIn := base
	planeIn.Stackup = pcbStackupInfo{Order: []int{1, 15, 2}, OrderKnown: true}
	planeIn.TopologyFills = nil
	planeIn.TopologyFillsKnown = false
	planeIn.Planes = []pcbPlaneLayer{{Layer: 15, Nets: []string{"GND"}}}
	planeIn.Vias = []pcbViaP{{ID: "vg", Net: "GND", X: 50, Y: 50, Dia: 24, LayerSpanKnown: true, StartLayer: 1, EndLayer: 2}}
	top = buildPresimCopperTopology(&planeIn)
	res = top.GNDViaResults()["vg"]
	if res.Landing != presimConnected || res.ReachesBulk != presimConnected || res.BulkBy != "plane" {
		t.Fatalf("via spanning GND plane must reach plane bulk: %+v", res)
	}

	powerPlane := planeIn
	powerPlane.Planes = []pcbPlaneLayer{{Layer: 15, Nets: []string{"VCC"}}}
	top = buildPresimCopperTopology(&powerPlane)
	if !top.PlanePresent[15]["VCC"] {
		t.Fatalf("power plane presence missing: %+v", top.PlanePresent)
	}
	if st, present := presimTopologyPlaneContact(top, 15, "VCC", true); st != presimUnknown || !present {
		t.Fatalf("non-GND plane must be presence-only unknown contact: %s/%v", st, present)
	}
	if st, _ := presimTopologyPlaneContact(top, 15, "GND", true); st != presimDisconnected {
		t.Fatalf("absent GND plane contact should be disconnected: %s", st)
	}
}

func TestPresimTopologyPlatedHoleCapability(t *testing.T) {
	stack := pcbStackupInfo{Order: []int{1, 15, 2}, OrderKnown: true}
	plated := true
	pad := presimTestRectPad("J1", "1", "GND", pcbLayerMulti, 0, 0, 20, 20)
	pad.Hole = &pcbHoleGeometry{Status: "available", Kind: "ROUND", Units: "mil", Plated: &plated, DiameterMil: 12}
	if layers, ok := presimPadThroughLayers(pad, stack, false); ok || layers != nil {
		t.Fatalf("platedHoleKnown=false must stay unknown: %v %v", layers, ok)
	}
	layers, ok := presimPadThroughLayers(pad, stack, true)
	if !ok || len(layers) != 3 || layers[0] != 1 || layers[2] != 2 {
		t.Fatalf("verified plated through pad must span stackup: %v %v", layers, ok)
	}
	unplated := false
	pad.Hole.Plated = &unplated
	if _, ok := presimPadThroughLayers(pad, stack, true); ok {
		t.Fatal("unplated hole must not establish cross-layer connection")
	}
	pad.Hole = nil
	if _, ok := presimPadThroughLayers(pad, stack, true); ok {
		t.Fatal("missing hole evidence must not establish cross-layer connection")
	}
}

func TestPresimAreaEstimateGridAndUnion(t *testing.T) {
	grid := 50.0
	areas := []pcbCopperArea{
		presimRectArea("a", "VBUS", 1, 0, 0, 100, 50),
		presimRectArea("b", "VBUS", 1, 50, 0, 150, 50),
		presimRectArea("c", "VBUS", 2, 0, 0, 150, 50), // same cells on another layer still counted once
	}
	est, ok := presimEstimateCopperArea(areas, grid, nil)
	if !ok {
		t.Fatal("area estimate unavailable")
	}
	if est.AreaScope != "sum-layers" || est.GridMil != grid || est.CellCount != 6 || est.CoveredCellCount != 6 || est.EstimatedAreaMil2 != 15000 {
		t.Fatalf("same-layer overlap dedupe / per-layer sum estimate wrong: %+v", est)
	}
	win := &presimAreaWindow{CenterX: 25, CenterY: 25, RadiusMil: 60}
	est, ok = presimEstimateCopperArea(areas, grid, win)
	if !ok || est.WindowRadiusMil != 60 || est.CoveredCellCount != 4 || est.EstimatedAreaMil2 != 10000 {
		t.Fatalf("windowed estimate wrong: %+v", est)
	}
	if _, ok := presimEstimateCopperArea(areas, 0, nil); ok {
		t.Fatal("non-positive grid must report unavailable")
	}
	if _, ok := presimEstimateCopperArea(nil, grid, nil); ok {
		t.Fatal("empty areas must report unavailable")
	}
	// Shapes beyond fills: track, pad and span-known via are all covered.
	shapes, ok := presimEstimateCopperAreaShapes(
		nil,
		[]pcbTrack{{ID: "t", Net: "VBUS", Layer: 1, Width: 10, X1: 0, Y1: 25, X2: 100, Y2: 25}},
		[]pcbPadP{presimTestRectPad("U1", "1", "VBUS", 1, 125, 25, 10, 10)},
		[]pcbViaP{{ID: "v", Net: "VBUS", X: 25, Y: 25, Dia: 10, LayerSpanKnown: true, StartLayer: 1, EndLayer: 2}},
		pcbStackupInfo{Order: []int{1, 2}, OrderKnown: true}, 50, nil,
	)
	if !ok || shapes.CoveredCellCount != 4 || shapes.EstimatedAreaMil2 != 10000 {
		t.Fatalf("shape coverage estimate wrong: %+v", shapes)
	}
	// Tiny grid exceeds cell cap and reports unavailable instead of looping.
	big := []pcbCopperArea{presimRectArea("big", "GND", 1, 0, 0, 100, 100)}
	if _, ok := presimEstimateCopperArea(big, 0.01, nil); ok {
		t.Fatal("cell-cap overflow must report unavailable")
	}
}

func TestPresimFetchPouredCopperInventoryAndViaCapability(t *testing.T) {
	outer := pointsPolygonSource([][2]float64{{0, 0}, {100, 0}, {100, 100}, {0, 100}})
	cfg := captureFixture(t, func(action string, response map[string]any) {
		switch action {
		case "pcb.poured.list":
			response["result"] = map[string]any{"poured": []any{
				map[string]any{
					"primitiveId": "p1", "net": "VBUS", "layer": 1.0,
					"fills": []any{
						map[string]any{"id": "f1", "fill": true, "source": []any{outer}},
						map[string]any{"id": "s1", "fill": false, "lineWidth": 6.0, "source": []any{0.0, 0.0, "L", 20.0, 0.0}},
					},
				},
			}}
		case "pcb.via.list":
			response["result"] = map[string]any{"vias": []any{
				map[string]any{"primitiveId": "v1", "net": "GND", "x": 10.0, "y": 20.0, "holeDiameter": 12.0, "diameter": 24.0,
					"startLayer": 1.0, "endLayer": 2.0, "layerSpanKnown": true},
				map[string]any{"primitiveId": "v2", "net": "GND", "x": 30.0, "y": 20.0, "holeDiameter": 12.0, "diameter": 24.0},
			}}
		}
	})
	fills, strokes, ok, lims := fetchPcbPouredCopperInventory(cfg, "window")
	if !ok || len(lims) != 0 || len(fills) != 1 || fills[0].Net != "VBUS" || len(strokes) != 1 || strokes[0].Width != 6 {
		t.Fatalf("extension copper inventory wrong: ok=%v lims=%v fills=%+v strokes=%+v", ok, lims, fills, strokes)
	}
	bad := captureFixture(t, func(action string, response map[string]any) {
		if action == "pcb.poured.list" {
			response["result"] = map[string]any{}
		}
	})
	if _, _, ok, lims := fetchPcbPouredCopperInventory(bad, "window"); ok || len(lims) == 0 || !strings.Contains(strings.Join(lims, " "), "extension topology copper inventory unavailable") {
		t.Fatalf("missing poured array must report unavailable: ok=%v lims=%v", ok, lims)
	}
	vias, err := fetchPcbVias(cfg, "window")
	if err != nil {
		t.Fatal(err)
	}
	if len(vias) != 2 || !vias[0].LayerSpanKnown || vias[0].StartLayer != 1 || vias[0].EndLayer != 2 || vias[1].LayerSpanKnown {
		t.Fatalf("optional via span parse wrong: %+v", vias)
	}
	if presimViasSpanKnown(vias) {
		t.Fatal("partially known via spans must not mark whole inventory known")
	}
	plated := true
	pads := []pcbPadP{{Hole: &pcbHoleGeometry{Status: "available", Plated: &plated}}}
	if !presimPlatedHoleKnown(pads) {
		t.Fatal("available pad hole geometry must enable plated-hole capability")
	}
	if presimPlatedHoleKnown([]pcbPadP{{}}) {
		t.Fatal("missing pad hole data must keep plated-hole capability false")
	}
}

func TestPresimFindingKeysSuppressedAndTargetResolution(t *testing.T) {
	in := presimTestInput()
	in.Stackup = pcbStackupInfo{Order: []int{1, 2}, OrderKnown: true}
	in.Tracks = []pcbTrack{trk("clk", "CLK0", 1, 0, 0, 2000, 0)}
	cfg := defaultPcbPreSimConfig()
	cfg.NetDeclarations = map[string]pcbPreSimNetDecl{"CLK0": {Type: "clock", MaxLengthMil: 100}}
	in.Config = cfg
	in.ExistingFindings = []pcbPreSimExistingFinding{{Type: "coupling", Nets: []string{"SW", "AVREF"}, Primitives: []string{"t2", "t1"}}}
	in.SuppressedCandidates = []pcbPreSimSuppressedCandidate{
		{Subcheck: "noise-coupling", Type: "coupling", Key: "pair", Nets: []string{"AVREF", "SW"}},
		{Subcheck: "noise-coupling", Type: "coupling", Key: "other", Nets: []string{"AVREF", "OTHER"}},
	}
	rep := buildPcbPreSimReport(in)
	fs := presimFindingsByType(rep.Findings, "critical-net-length")
	if len(fs) != 1 || fs[0].Evidence["matchKey"] != "critical-net-length|net:CLK0" {
		t.Fatalf("critical finding matchKey wrong: %+v", fs)
	}
	if len(rep.Suppressed) != 1 || rep.Suppressed[0].Key != "pair" || rep.Suppressed[0].CoveredBy != "coupling" {
		t.Fatalf("suppressed audit wrong: %+v", rep.Suppressed)
	}

	// Ambiguous and unknown-shape targets are limited, not silently applied.
	amb := presimTestInput()
	amb.Pads = []pcbPadP{
		presimTestRectPad("U1", "1", "AVREF", 1, 0, 0, 10, 10),
		presimTestRectPad("U1", "1", "AVREF", 1, 20, 0, 10, 10),
	}
	ambCfg := defaultPcbPreSimConfig()
	ambCfg.ThermalTargets = []pcbPreSimThermalTarget{{Kind: "thermal_pad", Designator: "U1", Pad: "1", Net: "AVREF", MinThermalVias: 4}}
	amb.Config = ambCfg
	lims := strings.Join(buildPcbPreSimReport(amb).Limitations, " ")
	if !strings.Contains(lims, "matches 2 pads — ambiguous target ignored") {
		t.Fatalf("ambiguous target limitation missing: %s", lims)
	}
	unknown := presimTestInput()
	badPad := presimTestRectPad("U1", "1", "AVREF", 1, 0, 0, 10, 10)
	badPad.ShapeOK = false
	unknown.Pads = []pcbPadP{badPad}
	unknown.Config = ambCfg
	lims = strings.Join(buildPcbPreSimReport(unknown).Limitations, " ")
	if !strings.Contains(lims, "pad geometry unknown") {
		t.Fatalf("unknown target pad geometry limitation missing: %s", lims)
	}
}

func TestPresimLiveExtensionPouredInventoryWiring(t *testing.T) {
	// Enable via-density with a malformed all-net materialized inventory; the
	// extension-specific limitation must flow into preSim while default checks
	// keep working.
	cfg := newClearanceCheckFixture(t, 200, func(results map[string]map[string]any) {
		results["pcb.poured.list"] = map[string]any{"poured": []any{
			map[string]any{
				"primitiveId": "p1", "net": "GND", "layer": 1.0,
				"fills": []any{map[string]any{"id": "bad-stroke", "fill": false, "source": []any{0.0, 0.0, "L", 10.0, 0.0}}},
			},
		}}
	})
	opts := pcbCheckOptions{PreSimConfig: pcbPreSimConfig{
		Extensions: pcbPreSimExtensionConfigs{ViaDensity: &pcbPreSimViaDensityExt{Enabled: true}},
	}}
	var out, stderr bytes.Buffer
	checkSpec := &spec.Spec{Modules: []spec.Module{{Block: "block.no_such_block"}}}
	if err := runPcbCheckWithOptions(cfg, "w1", 3, checkSpec, false, true, opts, &out, &stderr); err != nil {
		t.Fatalf("pcb check with extension config failed: %v", err)
	}
	var report pcbCheckReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.PreSim == nil {
		t.Fatal("preSim report missing")
	}
	if !strings.Contains(strings.Join(report.PreSim.Limitations, " "), "extension topology copper inventory unavailable") {
		t.Fatalf("extension copper inventory failure limitation missing: %v", report.PreSim.Limitations)
	}
	if len(report.PreSim.Extensions) != 1 || report.PreSim.Extensions[0].Name != "via-density" || report.PreSim.Extensions[0].Status != "not_applicable" {
		t.Fatalf("via-density status wrong: %+v", report.PreSim.Extensions)
	}
}

func TestPresimLiveSinglePouredRequestForGNDAndExtension(t *testing.T) {
	outer := pointsPolygonSource([][2]float64{{0, 0}, {100, 0}, {100, 100}, {0, 100}})
	pouredCalls := 0
	cfg := newClearanceCheckFixtureWithHook(t, 200, func(action string, call int, response map[string]any) {
		if action == "pcb.poured.list" {
			pouredCalls++
		}
	}, func(results map[string]map[string]any) {
		results["pcb.layers.list"] = map[string]any{
			"copperLayerCount": 2,
			"layers": []any{
				map[string]any{"id": 1, "name": "TopLayer", "type": "SIGNAL"},
				map[string]any{"id": 2, "name": "BottomLayer", "type": "SIGNAL"},
			},
		}
		results["pcb.pour.list"] = map[string]any{"pours": []any{
			map[string]any{"primitiveId": "pg", "net": "GND", "layer": 1},
		}}
		results["pcb.poured.list"] = map[string]any{"poured": []any{
			map[string]any{
				"primitiveId": "pg", "net": "GND", "layer": 1.0,
				"fills": []any{map[string]any{"id": "gnd-fill", "fill": true, "source": []any{outer}}},
			},
		}}
	})
	opts := pcbCheckOptions{PreSimConfig: pcbPreSimConfig{
		Extensions: pcbPreSimExtensionConfigs{ViaDensity: &pcbPreSimViaDensityExt{Enabled: true}},
	}}
	var out, stderr bytes.Buffer
	checkSpec := &spec.Spec{Modules: []spec.Module{{Block: "block.no_such_block"}}}
	if err := runPcbCheckWithOptions(cfg, "w1", 3, checkSpec, false, true, opts, &out, &stderr); err != nil {
		t.Fatalf("pcb check failed: %v", err)
	}
	// One gather request is shared by GND coverage and the extension topology;
	// the JSON risk capture itself may issue additional snapshot reads. A
	// duplicate gather read would push this above 3.
	if pouredCalls > 3 {
		t.Fatalf("GND coverage + extension issued duplicate pcb.poured.list reads: got %d, want <=3", pouredCalls)
	}
	var report pcbCheckReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.PreSim == nil || !strings.Contains(strings.Join(report.PreSim.Limitations, " "), "block.no_such_block") {
		t.Fatalf("preSim report missing block limitation: %+v", report.PreSim)
	}
}

func TestPresimExtensionRiskGradeL2Incomplete(t *testing.T) {
	target := riskTestTarget()
	ev, err := parseDrcEvidence(riskTestEvidenceJSON(t, target, true, nil))
	if err != nil {
		t.Fatal(err)
	}
	baseIn := presimTestInput()
	baseIn.Stackup = pcbStackupInfo{Order: []int{1, 2}, OrderKnown: true}
	baseIn.Vias = []pcbViaP{{ID: "v1", Net: "SIG", X: 10, Y: 10, Dia: 24}}
	// Extension enabled and applicable -> explicit unsupported blocker -> L2 incomplete.
	cfg := defaultPcbPreSimConfig()
	cfg.Extensions.ViaDensity = &pcbPreSimViaDensityExt{Enabled: true}
	inExt := baseIn
	inExt.Config = cfg
	repExt := buildPcbPreSimReport(inExt)
	if !hasRiskBlockerCode(repExt.Blockers, riskBlockerPresimExtensionUnsupported) {
		t.Fatalf("extension blocker missing: %+v", repExt.Blockers)
	}
	g := evaluateRiskGrade(riskGradeInput{Evidence: ev, Target: &target, PreSim: repExt})
	if g.Levels.L1.Status != "pass" || g.Levels.L2.Status != "incomplete" || g.HighestLevel != "L1" {
		t.Fatalf("enabled extension must make L2 incomplete: %+v", g.Levels.L2)
	}
	if !hasRiskBlockerCode(g.Levels.L2.Blockers, riskBlockerPresimExtensionUnsupported) {
		t.Fatalf("L2 blockers lost extension blocker: %+v", g.Levels.L2.Blockers)
	}
	// No extension -> legacy report has no extension blockers and L2 passes.
	repNoExt := buildPcbPreSimReport(baseIn)
	if len(repNoExt.Extensions) != 0 || hasRiskBlockerCode(repNoExt.Blockers, riskBlockerPresimExtensionUnsupported) {
		t.Fatalf("default report must not carry extension blockers: %+v", repNoExt.Blockers)
	}
	g = evaluateRiskGrade(riskGradeInput{Evidence: ev, Target: &target, PreSim: repNoExt})
	if g.Levels.L2.Status != "pass" {
		t.Fatalf("default pre-sim must keep L2 pass: %+v", g.Levels.L2)
	}
}

func BenchmarkPresimTopologyGND(b *testing.B) {
	fill := presimRectArea("gnd-fill", "GND", 1, 0, 0, 1000, 1000)
	in := presimTestInput()
	in.Stackup = pcbStackupInfo{Order: []int{1, 2}, OrderKnown: true}
	in.PoursKnown = true
	in.TopologyFills = []pcbCopperArea{fill}
	in.TopologyFillsKnown = true
	in.TopologyStrokesKnown = true
	in.ViaSpanKnown = true
	for i := 0; i < 400; i++ {
		x := float64((i * 73) % 900)
		y := float64((i * 37) % 900)
		in.Tracks = append(in.Tracks, pcbTrack{
			ID: "gg", Net: "GND", Layer: 1, Width: 8,
			X1: x, Y1: y, X2: x + 40, Y2: y + 20,
		})
		in.Tracks = append(in.Tracks, pcbTrack{
			ID: "sig", Net: "SIG", Layer: 1, Width: 8,
			X1: x, Y1: y + 5, X2: x + 40, Y2: y + 25,
		})
	}
	for i := 0; i < 100; i++ {
		in.Vias = append(in.Vias, pcbViaP{ID: "vg", Net: "GND", X: float64(50 + i*9), Y: 50, Dia: 24, LayerSpanKnown: true, StartLayer: 1, EndLayer: 2})
	}
	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		top := buildPresimCopperTopology(&in)
		_ = top.GNDViaResults()
	}
}

func TestPresimFindingMatchKeyCoverageAndFixtureSchema(t *testing.T) {
	if got := presimFindingMatchKey("critical-net-length", "pair:D_N|D_P"); got != "critical-net-length|pair:D_N|D_P" {
		t.Fatalf("match key wrong: %s", got)
	}
	if got := presimFindingMatchKey("via-density-risk", "cluster:50,50|8"); got != "via-density-risk|cluster:50,50|8" {
		t.Fatalf("via-density match key wrong: %s", got)
	}
	existing := []pcbPreSimExistingFinding{{Type: "coupling", Nets: []string{"SW", "AVREF"}, Primitives: []string{"t2", "t1"}}}
	if covered, by := presimExistingCoverage(existing, "coupling", []string{"AVREF", "SW"}, nil); !covered || by != "coupling" {
		t.Fatalf("existing pair coverage not matched: %v %q", covered, by)
	}
	if covered, _ := presimExistingCoverage(existing, "coupling", []string{"AVREF", "OTHER"}, nil); covered {
		t.Fatal("different net pair must not match coverage")
	}
	// Real check finding type "parallel-coupling" must alias with the
	// canonical coupling candidate used by suppression.
	if covered, by := presimExistingCoverage([]pcbPreSimExistingFinding{{Type: "parallel-coupling", Nets: []string{"SW", "AVREF"}}}, "coupling", []string{"AVREF", "SW"}, nil); !covered || by != "parallel-coupling" {
		t.Fatalf("parallel-coupling alias not matched: %v %q", covered, by)
	}
	if covered, _ := presimExistingCoverage([]pcbPreSimExistingFinding{{Type: "parallel-coupling", Nets: []string{"SW", "AVREF"}}}, "return-via-far", []string{"SW", "AVREF"}, nil); covered {
		t.Fatal("different rule families must not alias")
	}

	fx := presimCalFixture{
		Title: "ext", Source: "source.json", Provenance: "test", ReviewStatus: "pending-human",
		Extensions:         pcbPreSimExtensionConfigs{ViaDensity: &pcbPreSimViaDensityExt{Enabled: true}},
		ExpectedExtensions: []presimCalExpectedExtension{{Name: "via-density", Status: "unsupported", Blockers: []string{riskBlockerPresimExtensionUnsupported}}},
		Findings: []presimCalFinding{{
			Type: "via-density-risk", MatchKey: "via-density-risk|cluster:50,50|8", Net: "",
			Confidence: "medium", Verdict: "pending", Note: "cluster fixture",
		}},
	}
	if err := validatePresimCalFixture("ext.presim.json", fx); err != nil {
		t.Fatalf("valid extension fixture rejected: %v", err)
	}
	bad := fx
	bad.Findings = []presimCalFinding{{Type: "via-density-risk", Net: "", Confidence: "medium", Verdict: "pending", Note: "missing key"}}
	if err := validatePresimCalFixture("bad.presim.json", bad); err == nil || !strings.Contains(err.Error(), "matchKey") {
		t.Fatalf("via-density finding without matchKey must be rejected: %v", err)
	}
	bad = fx
	bad.ExpectedExtensions = []presimCalExpectedExtension{{Name: "via-density", Status: "maybe"}}
	if err := validatePresimCalFixture("bad2.presim.json", bad); err == nil || !strings.Contains(err.Error(), "status") {
		t.Fatalf("invalid expected status must be rejected: %v", err)
	}
}
