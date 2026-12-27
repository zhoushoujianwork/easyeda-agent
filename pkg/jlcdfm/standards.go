// Package jlcdfm provides offline JLCPCB PCB and SMT manufacturing rule checks
// over normalized millimeter board geometry. Thresholds follow JLCPCB published
// fabrication/assembly capability tiers (referenced via Apache-2.0
// easyeda/eext-jlc-order-dfm-checker and https://www.jlc.com/portal/vtechnology.html).
package jlcdfm

import (
	"fmt"
	"sort"
	"strings"
)

// Range represents an inclusive [Min, Max] numeric range in mm (or count).
type Range struct {
	Min float64 `json:"min"`
	Max float64 `json:"max"`
}

// SizeLimit represents board width/length limits in mm (short side vs long side).
type SizeLimit struct {
	Width  float64 `json:"width"`
	Length float64 `json:"length"`
}

// LayerSizeTier maps a minimum copper layer count to maximum board dimensions.
type LayerSizeTier struct {
	MinLayers int       `json:"minLayers"`
	Max       SizeLimit `json:"max"`
}

// ViaSpec defines drill and outer diameter rules in mm.
type ViaSpec struct {
	ThroughHole Range   `json:"throughHole"`
	MinPadOuter float64 `json:"minPadOuter"`
	MinAnnular  float64 `json:"minAnnular"`
	BlindHole   *Range  `json:"blindHole,omitempty"`
	BuriedHole  *Range  `json:"buriedHole,omitempty"`
}

// LayerViaTier maps a minimum copper layer count to via specs.
type LayerViaTier struct {
	MinLayers int     `json:"minLayers"`
	Spec      ViaSpec `json:"spec"`
}

// LayerCopperTier maps a minimum copper layer count to allowed outer copper oz values.
type LayerCopperTier struct {
	MinLayers int       `json:"minLayers"`
	Values    []float64 `json:"values"`
}

// TraceCopperTier defines minimum trace width/spacing (mm) for an outer copper weight (oz).
type TraceCopperTier struct {
	CopperOz             float64 `json:"copperOz"`
	MinWidth             float64 `json:"minWidth"`
	MinSpacing           float64 `json:"minSpacing"`
	MultiLayerMinWidth   float64 `json:"multiLayerMinWidth,omitempty"`
	MultiLayerMinSpacing float64 `json:"multiLayerMinSpacing,omitempty"`
}

// MaterialStandard defines JLCPCB fabrication capability thresholds for one substrate.
type MaterialStandard struct {
	Code                      string            `json:"code"`
	Name                      string            `json:"name"`
	LayerCount                Range             `json:"layerCount"`
	MinSize                   SizeLimit         `json:"minSize"`
	MaxSize                   SizeLimit         `json:"maxSize"`
	MaxSizeByLayers           []LayerSizeTier   `json:"maxSizeByLayers,omitempty"`
	ThicknessRange            Range             `json:"thicknessRange"`
	ThicknessValues           []float64         `json:"thicknessValues,omitempty"`
	OuterCopperOz             []float64         `json:"outerCopperOz"`
	OuterCopperByLayers       []LayerCopperTier `json:"outerCopperByLayers,omitempty"`
	InnerCopperOz             []float64         `json:"innerCopperOz,omitempty"`
	ViaSpec                   ViaSpec           `json:"viaSpec"`
	ViaSpecsByLayers          []LayerViaTier    `json:"viaSpecsByLayers,omitempty"`
	TraceSpecsByCopper        []TraceCopperTier `json:"traceSpecsByCopper,omitempty"`
	MinTraceWidth             float64           `json:"minTraceWidth"`
	MinTraceSpacing           float64           `json:"minTraceSpacing"`
	MinPadToLineSpacing       float64           `json:"minPadToLineSpacing"`
	MinBgaPadToLineSpacing    float64           `json:"minBgaPadToLineSpacing"`
	MinSilkHeight             float64           `json:"minSilkHeight"`
	MinSilkStroke             float64           `json:"minSilkStroke"`
	MinPthPadDrill            float64           `json:"minPthPadDrill"`
	MinPthPadAnnularRing      float64           `json:"minPthPadAnnularRing"`
	MinSlotWithoutCopperWidth float64           `json:"minSlotWithoutCopperWidth"`
}

// SmtStandard defines JLCPCB SMT assembly capability thresholds.
type SmtStandard struct {
	Code           string  `json:"code"`
	Name           string  `json:"name"`
	AllowBothSides bool    `json:"allowBothSides"`
	LayerCounts    []int   `json:"layerCounts,omitempty"` // empty = unrestricted
	ThicknessRange Range   `json:"thicknessRange"`
	MinWidth       float64 `json:"minWidth"`
	MaxWidth       float64 `json:"maxWidth"`
	MinLength      float64 `json:"minLength"`
	MaxLength      float64 `json:"maxLength"`
	MinPackage     string  `json:"minPackage"`
	MinICPinPitch  float64 `json:"minICPinPitch"`
	MinBGAPitch    float64 `json:"minBGAPitch"`
}

var materialStandards = map[string]MaterialStandard{
	"FR4": {
		Code:       "FR4",
		Name:       "FR4",
		LayerCount: Range{Min: 1, Max: 64},
		MinSize:    SizeLimit{Width: 3, Length: 3},
		MaxSize:    SizeLimit{Width: 586, Length: 656},
		MaxSizeByLayers: []LayerSizeTier{
			{MinLayers: 6, Max: SizeLimit{Width: 586, Length: 656}},
			{MinLayers: 4, Max: SizeLimit{Width: 593, Length: 663}},
			{MinLayers: 2, Max: SizeLimit{Width: 600, Length: 670}},
			{MinLayers: 1, Max: SizeLimit{Width: 510, Length: 606}},
		},
		ThicknessRange: Range{Min: 0.4, Max: 4.8},
		OuterCopperOz:  []float64{1, 2, 2.5, 3.5, 4.5, 5, 6},
		OuterCopperByLayers: []LayerCopperTier{
			{MinLayers: 3, Values: []float64{1, 2}},
		},
		InnerCopperOz: []float64{0.5, 1, 2},
		ViaSpec:       ViaSpec{ThroughHole: Range{Min: 0.15, Max: 6.3}, MinPadOuter: 0.25, MinAnnular: 0.05},
		ViaSpecsByLayers: []LayerViaTier{
			{MinLayers: 3, Spec: ViaSpec{ThroughHole: Range{Min: 0.15, Max: 6.3}, MinPadOuter: 0.25, MinAnnular: 0.05}},
			{MinLayers: 2, Spec: ViaSpec{ThroughHole: Range{Min: 0.15, Max: 6.3}, MinPadOuter: 0.25, MinAnnular: 0.05}},
			{MinLayers: 1, Spec: ViaSpec{ThroughHole: Range{Min: 0.30, Max: 6.3}, MinPadOuter: 0.50, MinAnnular: 0.10}},
		},
		TraceSpecsByCopper: []TraceCopperTier{
			{CopperOz: 1, MinWidth: 0.10, MinSpacing: 0.10, MultiLayerMinWidth: 0.09, MultiLayerMinSpacing: 0.09},
			{CopperOz: 2, MinWidth: 0.16, MinSpacing: 0.16, MultiLayerMinWidth: 0.15, MultiLayerMinSpacing: 0.15},
			{CopperOz: 2.5, MinWidth: 0.20, MinSpacing: 0.20},
			{CopperOz: 3.5, MinWidth: 0.25, MinSpacing: 0.25},
			{CopperOz: 4.5, MinWidth: 0.30, MinSpacing: 0.30},
			{CopperOz: 5, MinWidth: 0.35, MinSpacing: 0.35},
			{CopperOz: 6, MinWidth: 0.45, MinSpacing: 0.45},
		},
		MinTraceWidth:             0.10,
		MinTraceSpacing:           0.10,
		MinPadToLineSpacing:       0.10,
		MinBgaPadToLineSpacing:    0.09,
		MinSilkHeight:             0.80,
		MinSilkStroke:             0.15,
		MinPthPadDrill:            0.20,
		MinPthPadAnnularRing:      0.13,
		MinSlotWithoutCopperWidth: 1.0,
	},
	"HDI": {
		Code:           "HDI",
		Name:           "HDI板",
		LayerCount:     Range{Min: 4, Max: 32},
		MinSize:        SizeLimit{Width: 5, Length: 5},
		MaxSize:        SizeLimit{Width: 469, Length: 576},
		ThicknessRange: Range{Min: 0.5, Max: 2.4},
		OuterCopperOz:  []float64{1},
		InnerCopperOz:  []float64{1},
		ViaSpec: ViaSpec{
			ThroughHole: Range{Min: 0.15, Max: 6.3},
			BlindHole:   &Range{Min: 0.075, Max: 0.15},
			BuriedHole:  &Range{Min: 0.15, Max: 0.55},
			MinPadOuter: 0.25,
			MinAnnular:  0.05,
		},
		MinTraceWidth:             0.075,
		MinTraceSpacing:           0.075,
		MinPadToLineSpacing:       0.15,
		MinBgaPadToLineSpacing:    0.15,
		MinSilkHeight:             0.80,
		MinSilkStroke:             0.15,
		MinPthPadDrill:            0.20,
		MinPthPadAnnularRing:      0.13,
		MinSlotWithoutCopperWidth: 1.0,
	},
	"RF": {
		Code:                      "RF",
		Name:                      "高频板",
		LayerCount:                Range{Min: 2, Max: 2},
		MinSize:                   SizeLimit{Width: 3, Length: 3},
		MaxSize:                   SizeLimit{Width: 438, Length: 590},
		ThicknessRange:            Range{Min: 0.51, Max: 1.52},
		ThicknessValues:           []float64{0.51, 0.76, 1.52},
		OuterCopperOz:             []float64{1},
		ViaSpec:                   ViaSpec{ThroughHole: Range{Min: 0.15, Max: 6.3}, MinPadOuter: 0.25, MinAnnular: 0.05},
		MinTraceWidth:             0.10,
		MinTraceSpacing:           0.10,
		MinPadToLineSpacing:       0.15,
		MinBgaPadToLineSpacing:    0.15,
		MinSilkHeight:             0.80,
		MinSilkStroke:             0.15,
		MinPthPadDrill:            0.20,
		MinPthPadAnnularRing:      0.13,
		MinSlotWithoutCopperWidth: 1.0,
	},
	"ALUMINUM": {
		Code:                      "ALUMINUM",
		Name:                      "铝基板",
		LayerCount:                Range{Min: 1, Max: 1},
		MinSize:                   SizeLimit{Width: 5, Length: 5},
		MaxSize:                   SizeLimit{Width: 506, Length: 602},
		ThicknessRange:            Range{Min: 0.8, Max: 1.6},
		ThicknessValues:           []float64{0.8, 1.0, 1.2, 1.6},
		OuterCopperOz:             []float64{1},
		ViaSpec:                   ViaSpec{ThroughHole: Range{Min: 0.65, Max: 6.3}, MinPadOuter: 1.05, MinAnnular: 0.20},
		MinTraceWidth:             0.10,
		MinTraceSpacing:           0.10,
		MinPadToLineSpacing:       0.15,
		MinBgaPadToLineSpacing:    0.15,
		MinSilkHeight:             0.80,
		MinSilkStroke:             0.15,
		MinPthPadDrill:            0.65,
		MinPthPadAnnularRing:      0.20,
		MinSlotWithoutCopperWidth: 1.0,
	},
	"COPPER": {
		Code:            "COPPER",
		Name:            "铜基板",
		LayerCount:      Range{Min: 1, Max: 2},
		MinSize:         SizeLimit{Width: 5, Length: 5},
		MaxSize:         SizeLimit{Width: 286, Length: 480},
		ThicknessRange:  Range{Min: 1.0, Max: 1.6},
		ThicknessValues: []float64{1.0, 1.2, 1.6},
		OuterCopperOz:   []float64{1},
		ViaSpec:         ViaSpec{ThroughHole: Range{Min: 0.30, Max: 6.3}, MinPadOuter: 0.70, MinAnnular: 0.20},
		ViaSpecsByLayers: []LayerViaTier{
			{MinLayers: 2, Spec: ViaSpec{ThroughHole: Range{Min: 0.30, Max: 6.3}, MinPadOuter: 0.70, MinAnnular: 0.20}},
			{MinLayers: 1, Spec: ViaSpec{ThroughHole: Range{Min: 1.00, Max: 6.3}, MinPadOuter: 1.40, MinAnnular: 0.20}},
		},
		MinTraceWidth:             0.10,
		MinTraceSpacing:           0.10,
		MinPadToLineSpacing:       0.15,
		MinBgaPadToLineSpacing:    0.15,
		MinSilkHeight:             0.80,
		MinSilkStroke:             0.15,
		MinPthPadDrill:            0.30,
		MinPthPadAnnularRing:      0.20,
		MinSlotWithoutCopperWidth: 1.0,
	},
}

var smtStandards = map[string]SmtStandard{
	"economy": {
		Code:           "economy",
		Name:           "经济型 SMT",
		AllowBothSides: false,
		LayerCounts:    []int{2, 4, 6},
		ThicknessRange: Range{Min: 0.8, Max: 1.6},
		MinWidth:       10,
		MaxWidth:       470,
		MinLength:      10,
		MaxLength:      570,
		MinPackage:     "0402",
		MinICPinPitch:  0.40,
		MinBGAPitch:    0.50,
	},
	"standard": {
		Code:           "standard",
		Name:           "标准型 SMT",
		AllowBothSides: true,
		ThicknessRange: Range{Min: 0.4, Max: 6.0},
		MinWidth:       70,
		MaxWidth:       460,
		MinLength:      70,
		MaxLength:      510,
		MinPackage:     "0201",
		MinICPinPitch:  0.35,
		MinBGAPitch:    0.30,
	},
}

// LookupMaterial resolves an English or Chinese material alias to its MaterialStandard.
func LookupMaterial(raw string) (MaterialStandard, error) {
	key := strings.TrimSpace(raw)
	if key == "" {
		return materialStandards["FR4"], nil
	}
	switch strings.ToUpper(key) {
	case "FR4", "FR-4":
		return materialStandards["FR4"], nil
	case "HDI", "HDI板":
		return materialStandards["HDI"], nil
	case "RF", "ROGERS", "PTFE", "高频", "高频板":
		return materialStandards["RF"], nil
	case "AL", "ALUMINUM", "ALUMINIUM", "铝基", "铝基板":
		return materialStandards["ALUMINUM"], nil
	case "CU", "COPPER", "铜基", "铜基板":
		return materialStandards["COPPER"], nil
	default:
		return MaterialStandard{}, fmt.Errorf("unknown --material %q (supported: FR4, HDI, RF, Aluminum, Copper)", raw)
	}
}

// LookupSMT resolves an SMT profile ("none", "economy", "standard", or Chinese aliases).
func LookupSMT(raw string) (*SmtStandard, error) {
	key := strings.TrimSpace(strings.ToLower(raw))
	switch key {
	case "", "none", "off", "false":
		return nil, nil
	case "economy", "eco", "经济", "经济型":
		s := smtStandards["economy"]
		return &s, nil
	case "standard", "std", "标准", "标准型":
		s := smtStandards["standard"]
		return &s, nil
	default:
		return nil, fmt.Errorf("unknown --smt %q (supported: none, economy, standard)", raw)
	}
}

// ResolveMaxSize returns the applicable maximum board dimensions (short, long) in mm for layerCount.
func (m MaterialStandard) ResolveMaxSize(layerCount int) SizeLimit {
	if len(m.MaxSizeByLayers) == 0 {
		return m.MaxSize
	}
	tiers := append([]LayerSizeTier(nil), m.MaxSizeByLayers...)
	sort.Slice(tiers, func(i, j int) bool { return tiers[i].MinLayers > tiers[j].MinLayers })
	for _, t := range tiers {
		if layerCount >= t.MinLayers {
			return t.Max
		}
	}
	return tiers[len(tiers)-1].Max
}

// ResolveViaSpec returns the applicable via rule for layerCount.
func (m MaterialStandard) ResolveViaSpec(layerCount int) ViaSpec {
	if len(m.ViaSpecsByLayers) == 0 {
		return m.ViaSpec
	}
	tiers := append([]LayerViaTier(nil), m.ViaSpecsByLayers...)
	sort.Slice(tiers, func(i, j int) bool { return tiers[i].MinLayers > tiers[j].MinLayers })
	for _, t := range tiers {
		if layerCount >= t.MinLayers {
			return t.Spec
		}
	}
	return tiers[len(tiers)-1].Spec
}

// ResolveOuterCopper returns allowed outer copper weights (oz) for layerCount.
func (m MaterialStandard) ResolveOuterCopper(layerCount int) []float64 {
	if len(m.OuterCopperByLayers) > 0 {
		tiers := append([]LayerCopperTier(nil), m.OuterCopperByLayers...)
		sort.Slice(tiers, func(i, j int) bool { return tiers[i].MinLayers > tiers[j].MinLayers })
		for _, t := range tiers {
			if layerCount >= t.MinLayers {
				return t.Values
			}
		}
	}
	return m.OuterCopperOz
}

// ResolveMinTrace returns the minimum trace width and spacing (mm) for outerCopperOz and layerCount.
func (m MaterialStandard) ResolveMinTrace(outerCopperOz float64, layerCount int) (minWidth, minSpacing float64) {
	if len(m.TraceSpecsByCopper) == 0 {
		return m.MinTraceWidth, m.MinTraceSpacing
	}
	tiers := append([]TraceCopperTier(nil), m.TraceSpecsByCopper...)
	sort.Slice(tiers, func(i, j int) bool { return tiers[i].CopperOz < tiers[j].CopperOz })
	chosen := tiers[len(tiers)-1]
	for _, t := range tiers {
		if t.CopperOz+1e-6 >= outerCopperOz {
			chosen = t
			break
		}
	}
	w, sp := chosen.MinWidth, chosen.MinSpacing
	if layerCount >= 3 {
		if chosen.MultiLayerMinWidth > 0 {
			w = chosen.MultiLayerMinWidth
		}
		if chosen.MultiLayerMinSpacing > 0 {
			sp = chosen.MultiLayerMinSpacing
		}
	}
	return w, sp
}

var eiaSizesOrdered = []string{"01005", "0201", "0402", "0603", "0805", "1206"}

// NormalizeEIAPackage extracts a passive EIA size code ("01005".."1206") from a footprint name.
func NormalizeEIAPackage(footprint string) string {
	if footprint == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range strings.ToUpper(footprint) {
		if (r >= '0' && r <= '9') || (r >= 'A' && r <= 'Z') {
			b.WriteRune(r)
		}
	}
	s := b.String()
	// Check longer codes first ("01005" before "0201" etc.).
	for _, code := range []string{"01005", "0201", "0402", "0603", "0805", "1206"} {
		if strings.Contains(s, code) {
			return code
		}
	}
	return ""
}

// IsEIAPackageSmaller reports whether pkgA is strictly smaller than pkgB.
func IsEIAPackageSmaller(pkgA, pkgB string) bool {
	ia, ib := -1, -1
	for i, p := range eiaSizesOrdered {
		if p == pkgA {
			ia = i
		}
		if p == pkgB {
			ib = i
		}
	}
	return ia >= 0 && ib >= 0 && ia < ib
}
