package jlcdfm

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

const (
	// geomEps avoids false positives from mil->mm floating-point rounding (0.001 mm = 1 um).
	geomEps = 1e-3

	maxViolationsPerCheck = 50
)

// Options configures a JLCPCB DFM check run.
type Options struct {
	Material          string  // FR4 | HDI | RF | Aluminum | Copper
	ThicknessMM       float64 // default 1.6
	OuterCopperOz     float64 // default 1.0
	InnerCopperOz     float64 // default 0.5 (only checked when copperLayers >= 3)
	SMT               string  // none | economy | standard
	SameNetPadSpaceMM float64 // optional > 0 enables same-net pad spacing check
	Strict            bool    // promote warn/unknown to failure verdict
}

// BoardInput is the normalized millimeter geometry fed into Check.
// Every optional inventory tracks its own availability so missing observations
// surface as "unknown" instead of false passes.
type BoardInput struct {
	Project        string            `json:"project,omitempty"`
	SemanticSHA256 string            `json:"semanticSha256,omitempty"`
	CopperLayers   int               `json:"copperLayers"` // 0 = unknown
	BoardWidthMM   float64           `json:"boardWidthMm"`
	BoardLengthMM  float64           `json:"boardLengthMm"`
	OutlineKnown   bool              `json:"outlineKnown"`
	OutlineSource  string            `json:"outlineSource,omitempty"`
	PadsKnown      bool              `json:"padsKnown"` // complete component and pad inventory with measurable geometry
	LinesKnown     bool              `json:"linesKnown"`
	ViasKnown      bool              `json:"viasKnown"`
	SilkKnown      bool              `json:"silkKnown"`
	Components     []Component       `json:"components"`
	Pads           []Pad             `json:"pads"`
	Tracks         []Track           `json:"tracks"`
	Vias           []Via             `json:"vias"`
	Silk           []SilkText        `json:"silk"`
	Unsupported    map[string]string `json:"unsupported,omitempty"`
}

// Component is one placed PCB component needed for SMT/BGA checks.
type Component struct {
	ID         string `json:"id"`
	Designator string `json:"designator"`
	Footprint  string `json:"footprint,omitempty"`
	Layer      int    `json:"layer"` // 1=top, 2=bottom, 0=unknown
	PadCount   int    `json:"padCount"`
	IsSMD      bool   `json:"isSmd"`
	IsBGA      bool   `json:"isBga"`
}

// Pad is one copper pad in board mm (y-UP).
type Pad struct {
	ID          string  `json:"id"`
	Designator  string  `json:"designator"`
	Number      string  `json:"number"`
	Net         string  `json:"net"`
	Layer       int     `json:"layer"` // 1=top, 2=bottom, 12=multi
	X           float64 `json:"x"`
	Y           float64 `json:"y"`
	W           float64 `json:"w"` // mm; 0 = unknown
	H           float64 `json:"h"` // mm; 0 = unknown
	RotationDeg float64 `json:"rotationDeg"`
	ShapeKind   string  `json:"shapeKind"` // ELLIPSE | RECT | OVAL | POLYGON | UNKNOWN
	ThroughHole bool    `json:"throughHole"`
	DrillMM     float64 `json:"drillMm"` // 0 = no drill / unknown
	DrillKnown  bool    `json:"drillKnown"`
	IsBGA       bool    `json:"isBga"`
}

// Track is one routed copper segment (flattened arcs also become segments) in mm.
type Track struct {
	ID      string  `json:"id"`
	Net     string  `json:"net"`
	Layer   int     `json:"layer"`
	X1, Y1  float64 `json:"x1"`
	X2, Y2  float64 `json:"x2"`
	WidthMM float64 `json:"widthMm"`
}

// Via is one drilled via in mm.
type Via struct {
	ID         string  `json:"id"`
	Net        string  `json:"net"`
	X, Y       float64 `json:"x"`
	DrillMM    float64 `json:"drillMm"`
	DiameterMM float64 `json:"diameterMm"`
}

// SilkText is one visible silkscreen text primitive in mm.
type SilkText struct {
	ID       string  `json:"id"`
	Text     string  `json:"text"`
	Layer    int     `json:"layer"`
	X, Y     float64 `json:"x"`
	HeightMM float64 `json:"heightMm"`
	StrokeMM float64 `json:"strokeMm"` // 0 = unknown
	Visible  bool    `json:"visible"`
}

// Violation identifies one concrete failing or warning geometry instance.
type Violation struct {
	ID       string   `json:"id,omitempty"`
	PeerID   string   `json:"peerId,omitempty"`
	Ref      string   `json:"ref,omitempty"`
	Net      string   `json:"net,omitempty"`
	PeerNet  string   `json:"peerNet,omitempty"`
	Layer    int      `json:"layer,omitempty"`
	XMM      *float64 `json:"xMm,omitempty"`
	YMM      *float64 `json:"yMm,omitempty"`
	Actual   string   `json:"actual"`
	Expected string   `json:"expected"`
	Message  string   `json:"message"`
}

// CheckItem is one row in the JLCPCB DFM report.
type CheckItem struct {
	ID             string      `json:"id"`
	Category       string      `json:"category"` // pcb | smt
	Name           string      `json:"name"`
	Status         string      `json:"status"` // pass | warn | fail | unknown
	Standard       string      `json:"standard"`
	Actual         string      `json:"actual"`
	Reason         string      `json:"reason,omitempty"`
	ViolationCount int         `json:"violationCount"`
	Violations     []Violation `json:"violations,omitempty"`
}

// Summary aggregates item statuses.
type Summary struct {
	Total   int `json:"total"`
	Pass    int `json:"pass"`
	Warn    int `json:"warn"`
	Fail    int `json:"fail"`
	Unknown int `json:"unknown"`
}

// Report is the full JLCPCB DFM evaluation output.
type Report struct {
	Verdict        string            `json:"verdict"` // pass | fail | incomplete
	OK             bool              `json:"ok"`
	Material       string            `json:"material"`
	SMTProfile     string            `json:"smtProfile,omitempty"`
	Project        string            `json:"project,omitempty"`
	SemanticSHA256 string            `json:"semanticSha256,omitempty"`
	Parameters     map[string]any    `json:"parameters"`
	Summary        Summary           `json:"summary"`
	Items          []CheckItem       `json:"items"`
	Limitations    []string          `json:"limitations,omitempty"`
	Unsupported    map[string]string `json:"unsupported,omitempty"`
}

// Check evaluates JLCPCB PCB (and optional SMT) DFM rules against normalized board geometry.
func Check(board BoardInput, opt Options) (Report, error) {
	mat, err := LookupMaterial(opt.Material)
	if err != nil {
		return Report{}, err
	}
	smt, err := LookupSMT(opt.SMT)
	if err != nil {
		return Report{}, err
	}
	if opt.ThicknessMM <= 0 {
		opt.ThicknessMM = 1.6
	}
	if opt.OuterCopperOz <= 0 {
		opt.OuterCopperOz = 1.0
	}
	if opt.InnerCopperOz <= 0 {
		opt.InnerCopperOz = 0.5
	}

	rep := Report{
		Material:       mat.Code,
		Project:        board.Project,
		SemanticSHA256: board.SemanticSHA256,
		Parameters: map[string]any{
			"material":      mat.Code,
			"materialName":  mat.Name,
			"thicknessMm":   opt.ThicknessMM,
			"outerCopperOz": opt.OuterCopperOz,
			"innerCopperOz": opt.InnerCopperOz,
		},
		Unsupported: board.Unsupported,
	}
	if smt != nil {
		rep.SMTProfile = smt.Code
		rep.Parameters["smt"] = smt.Code
	}
	if opt.SameNetPadSpaceMM > 0 {
		rep.Parameters["sameNetPadSpacingMm"] = opt.SameNetPadSpaceMM
	}

	layers := board.CopperLayers
	effectiveLayers := layers
	if effectiveLayers <= 0 {
		effectiveLayers = 2 // used only to show reference threshold when actual layer count is unknown
	}

	// 1. Copper layer count
	rep.Items = append(rep.Items, checkLayerCount(mat, layers))
	// 2. Board size
	rep.Items = append(rep.Items, checkBoardSize(mat, board, effectiveLayers))
	// 3. Thickness
	rep.Items = append(rep.Items, checkThickness(mat, opt.ThicknessMM))
	// 4. Outer copper
	rep.Items = append(rep.Items, checkOuterCopper(mat, opt.OuterCopperOz, effectiveLayers, layers > 0))
	// 5. Inner copper (when >= 3 layers)
	if layers >= 3 {
		rep.Items = append(rep.Items, checkInnerCopper(mat, opt.InnerCopperOz))
	}
	// 6. Via drill, outer diameter, annular ring
	viaSpec := mat.ResolveViaSpec(effectiveLayers)
	rep.Items = append(rep.Items, checkViaDrill(viaSpec, board))
	rep.Items = append(rep.Items, checkViaOuterAndRing(viaSpec, board))
	// 7. PTH pad drill & annular ring
	rep.Items = append(rep.Items, checkPthPads(mat, board))
	// 8. Minimum trace width
	minTraceW, minTraceSp := mat.ResolveMinTrace(opt.OuterCopperOz, effectiveLayers)
	rep.Items = append(rep.Items, checkTraceWidth(minTraceW, board))
	// 9. Minimum trace-to-trace spacing (same layer, different net)
	rep.Items = append(rep.Items, checkTraceSpacing(minTraceSp, board))
	// 10. Pad-to-trace spacing (same layer, different net; BGA vs standard)
	rep.Items = append(rep.Items, checkPadToTraceSpacing(mat, board))
	// 11. Silkscreen legibility (height & stroke width)
	rep.Items = append(rep.Items, checkSilkscreen(mat, board))
	// 12. Optional same-net pad spacing
	if opt.SameNetPadSpaceMM > 0 {
		rep.Items = append(rep.Items, checkSameNetPadSpacing(opt.SameNetPadSpaceMM, board))
	}

	// Optional SMT checks
	if smt != nil {
		rep.Items = append(rep.Items, checkSmtSides(*smt, board))
		rep.Items = append(rep.Items, checkSmtLayers(*smt, layers))
		rep.Items = append(rep.Items, checkSmtThickness(*smt, opt.ThicknessMM))
		rep.Items = append(rep.Items, checkSmtBoardSize(*smt, board))
		rep.Items = append(rep.Items, checkSmtMinPackage(*smt, board))
		rep.Items = append(rep.Items, checkSmtICPinPitch(*smt, board))
		rep.Items = append(rep.Items, checkSmtBGAPitch(*smt, board))
	}

	rep.Limitations = append(rep.Limitations,
		"plated/unplated slot width, blind/buried via stackup rules, and footprint-internal non-pad copper are not fully observable from pcb dump alone — confirm with native DRC and JLCPCB order preview",
	)

	for i := range rep.Items {
		it := &rep.Items[i]
		// 保留已证实的违规，但缺测数据不能证明相关检查通过。
		if !board.PadsKnown && it.Status != "fail" {
			switch it.ID {
			case "pcb.pth_pad_ring", "pcb.pad_to_trace_spacing", "pcb.same_net_pad_spacing",
				"smt.sides", "smt.min_package", "smt.ic_pin_pitch", "smt.bga_pitch":
				it.Status, it.Actual, it.Reason = "unknown", "未知", "component or pad inventory/geometry incomplete"
			}
		}
		rep.Summary.Total++
		switch it.Status {
		case "pass":
			rep.Summary.Pass++
		case "warn":
			rep.Summary.Warn++
		case "fail":
			rep.Summary.Fail++
		default:
			rep.Summary.Unknown++
		}
	}

	switch {
	case rep.Summary.Fail > 0:
		rep.Verdict = "fail"
		rep.OK = false
	case opt.Strict && (rep.Summary.Warn > 0 || rep.Summary.Unknown > 0):
		rep.Verdict = "fail"
		rep.OK = false
	case rep.Summary.Unknown > 0:
		rep.Verdict = "incomplete"
		rep.OK = false
	default:
		rep.Verdict = "pass"
		rep.OK = true
	}

	return rep, nil
}

func checkLayerCount(mat MaterialStandard, layers int) CheckItem {
	item := CheckItem{
		ID:       "pcb.layers",
		Category: "pcb",
		Name:     "铜层数",
		Standard: fmt.Sprintf("%.0f–%.0f 层", mat.LayerCount.Min, mat.LayerCount.Max),
	}
	if layers <= 0 {
		item.Status = "unknown"
		item.Actual = "未知"
		item.Reason = "board snapshot did not capture copper layer count"
		return item
	}
	item.Actual = fmt.Sprintf("%d 层", layers)
	if float64(layers) < mat.LayerCount.Min || float64(layers) > mat.LayerCount.Max {
		item.Status = "fail"
		item.ViolationCount = 1
		item.Violations = []Violation{{
			Actual:   item.Actual,
			Expected: item.Standard,
			Message:  fmt.Sprintf("%s 仅支持 %s，当前为 %d 层", mat.Name, item.Standard, layers),
		}}
		return item
	}
	item.Status = "pass"
	return item
}

func checkBoardSize(mat MaterialStandard, board BoardInput, effectiveLayers int) CheckItem {
	maxLim := mat.ResolveMaxSize(effectiveLayers)
	maxShort, maxLong := orderedPair(maxLim.Width, maxLim.Length)
	minShort, minLong := orderedPair(mat.MinSize.Width, mat.MinSize.Length)
	item := CheckItem{
		ID:       "pcb.board_size",
		Category: "pcb",
		Name:     "板框尺寸",
		Standard: fmt.Sprintf("%.1f×%.1f mm – %.1f×%.1f mm", minShort, minLong, maxShort, maxLong),
	}
	if !board.OutlineKnown || board.BoardWidthMM <= 0 || board.BoardLengthMM <= 0 {
		item.Status = "unknown"
		item.Actual = "未知"
		item.Reason = "board outline unavailable in snapshot"
		return item
	}
	shortSide, longSide := orderedPair(board.BoardWidthMM, board.BoardLengthMM)
	item.Actual = fmt.Sprintf("%.2f×%.2f mm", shortSide, longSide)
	if shortSide+geomEps < minShort || longSide+geomEps < minLong || shortSide-geomEps > maxShort || longSide-geomEps > maxLong {
		item.Status = "fail"
		item.ViolationCount = 1
		item.Violations = []Violation{{
			Actual:   item.Actual,
			Expected: item.Standard,
			Message:  fmt.Sprintf("板框尺寸 %s 超出 %s (%d层) 允许范围 %s", item.Actual, mat.Name, effectiveLayers, item.Standard),
		}}
		return item
	}
	item.Status = "pass"
	return item
}

func checkThickness(mat MaterialStandard, thicknessMM float64) CheckItem {
	item := CheckItem{
		ID:       "pcb.thickness",
		Category: "pcb",
		Name:     "板厚",
		Actual:   fmt.Sprintf("%.2f mm", thicknessMM),
	}
	if len(mat.ThicknessValues) > 0 {
		item.Standard = formatFloatList(mat.ThicknessValues, "mm")
		if containsFloat(mat.ThicknessValues, thicknessMM, 0.015) {
			item.Status = "pass"
			return item
		}
		item.Status = "fail"
		item.ViolationCount = 1
		item.Violations = []Violation{{
			Actual:   item.Actual,
			Expected: item.Standard,
			Message:  fmt.Sprintf("%s 仅支持离散板厚 %s，当前声明 %.2f mm", mat.Name, item.Standard, thicknessMM),
		}}
		return item
	}
	item.Standard = fmt.Sprintf("%.2f–%.2f mm", mat.ThicknessRange.Min, mat.ThicknessRange.Max)
	if thicknessMM+geomEps < mat.ThicknessRange.Min || thicknessMM-geomEps > mat.ThicknessRange.Max {
		item.Status = "fail"
		item.ViolationCount = 1
		item.Violations = []Violation{{
			Actual:   item.Actual,
			Expected: item.Standard,
			Message:  fmt.Sprintf("%s 板厚范围 %s，当前声明 %.2f mm", mat.Name, item.Standard, thicknessMM),
		}}
		return item
	}
	item.Status = "pass"
	return item
}

func checkOuterCopper(mat MaterialStandard, oz float64, effectiveLayers int, layersKnown bool) CheckItem {
	allowed := mat.ResolveOuterCopper(effectiveLayers)
	item := CheckItem{
		ID:       "pcb.outer_copper",
		Category: "pcb",
		Name:     "外层铜厚",
		Standard: formatFloatList(allowed, "oz"),
		Actual:   fmt.Sprintf("%g oz", oz),
	}
	if !layersKnown && len(mat.OuterCopperByLayers) > 0 {
		item.Status = "unknown"
		item.Reason = "copper layer count unknown; outer copper tier depends on layer count"
		return item
	}
	if !containsFloat(allowed, oz, 1e-3) {
		item.Status = "fail"
		item.ViolationCount = 1
		item.Violations = []Violation{{
			Actual:   item.Actual,
			Expected: item.Standard,
			Message:  fmt.Sprintf("%s (%d层) 支持外层铜厚 %s，当前声明 %g oz", mat.Name, effectiveLayers, item.Standard, oz),
		}}
		return item
	}
	item.Status = "pass"
	return item
}

func checkInnerCopper(mat MaterialStandard, oz float64) CheckItem {
	item := CheckItem{
		ID:       "pcb.inner_copper",
		Category: "pcb",
		Name:     "内层铜厚",
		Standard: formatFloatList(mat.InnerCopperOz, "oz"),
		Actual:   fmt.Sprintf("%g oz", oz),
	}
	if len(mat.InnerCopperOz) == 0 {
		item.Status = "unknown"
		item.Reason = "material standard has no inner-layer copper definition"
		return item
	}
	if !containsFloat(mat.InnerCopperOz, oz, 1e-3) {
		item.Status = "fail"
		item.ViolationCount = 1
		item.Violations = []Violation{{
			Actual:   item.Actual,
			Expected: item.Standard,
			Message:  fmt.Sprintf("%s 支持内层铜厚 %s，当前声明 %g oz", mat.Name, item.Standard, oz),
		}}
		return item
	}
	item.Status = "pass"
	return item
}

func checkViaDrill(spec ViaSpec, board BoardInput) CheckItem {
	item := CheckItem{
		ID:       "pcb.via_drill",
		Category: "pcb",
		Name:     "过孔钻孔直径",
		Standard: fmt.Sprintf("%.2f–%.2f mm", spec.ThroughHole.Min, spec.ThroughHole.Max),
	}
	if !board.ViasKnown {
		item.Status = "unknown"
		item.Actual = "未知"
		item.Reason = "vias inventory unavailable (dump without --include-copper?)"
		return item
	}
	if len(board.Vias) == 0 {
		item.Status = "pass"
		item.Actual = "0 个过孔"
		return item
	}
	minD, maxD := math.Inf(1), 0.0
	for _, v := range board.Vias {
		if v.DrillMM <= 0 {
			continue
		}
		if v.DrillMM < minD {
			minD = v.DrillMM
		}
		if v.DrillMM > maxD {
			maxD = v.DrillMM
		}
		if v.DrillMM+geomEps < spec.ThroughHole.Min || v.DrillMM-geomEps > spec.ThroughHole.Max {
			item.ViolationCount++
			if len(item.Violations) < maxViolationsPerCheck {
				x, y := v.X, v.Y
				item.Violations = append(item.Violations, Violation{
					ID:       v.ID,
					Net:      v.Net,
					XMM:      &x,
					YMM:      &y,
					Actual:   fmt.Sprintf("%.3f mm", v.DrillMM),
					Expected: item.Standard,
					Message:  fmt.Sprintf("过孔 %s (网 %s) 钻孔 %.3f mm 超出 %s", v.ID, v.Net, v.DrillMM, item.Standard),
				})
			}
		}
	}
	if math.IsInf(minD, 1) {
		item.Status = "unknown"
		item.Actual = "无有效钻孔尺寸"
		item.Reason = "vias had zero/missing drill diameter"
		return item
	}
	item.Actual = fmt.Sprintf("%.3f–%.3f mm (%d 个)", minD, maxD, len(board.Vias))
	if item.ViolationCount > 0 {
		item.Status = "fail"
	} else {
		item.Status = "pass"
	}
	return item
}

func checkViaOuterAndRing(spec ViaSpec, board BoardInput) CheckItem {
	item := CheckItem{
		ID:       "pcb.via_outer_ring",
		Category: "pcb",
		Name:     "过孔外径与焊环",
		Standard: fmt.Sprintf("外径 ≥ %.2f mm，单边焊环 ≥ %.2f mm", spec.MinPadOuter, spec.MinAnnular),
	}
	if !board.ViasKnown {
		item.Status = "unknown"
		item.Actual = "未知"
		item.Reason = "vias inventory unavailable"
		return item
	}
	if len(board.Vias) == 0 {
		item.Status = "pass"
		item.Actual = "0 个过孔"
		return item
	}
	minOuter, minRing := math.Inf(1), math.Inf(1)
	for _, v := range board.Vias {
		if v.DiameterMM <= 0 {
			continue
		}
		ring := (v.DiameterMM - v.DrillMM) / 2
		if v.DiameterMM < minOuter {
			minOuter = v.DiameterMM
		}
		if ring < minRing {
			minRing = ring
		}
		if v.DiameterMM+geomEps < spec.MinPadOuter || ring+geomEps < spec.MinAnnular {
			item.ViolationCount++
			if len(item.Violations) < maxViolationsPerCheck {
				x, y := v.X, v.Y
				item.Violations = append(item.Violations, Violation{
					ID:       v.ID,
					Net:      v.Net,
					XMM:      &x,
					YMM:      &y,
					Actual:   fmt.Sprintf("外径 %.3f mm / 焊环 %.3f mm", v.DiameterMM, ring),
					Expected: item.Standard,
					Message:  fmt.Sprintf("过孔 %s (网 %s) 外径 %.3f mm、焊环 %.3f mm 不满足 %s", v.ID, v.Net, v.DiameterMM, ring, item.Standard),
				})
			}
		}
	}
	if math.IsInf(minOuter, 1) {
		item.Status = "unknown"
		item.Actual = "无有效过孔外径"
		item.Reason = "vias had zero/missing outer diameter"
		return item
	}
	item.Actual = fmt.Sprintf("最小外径 %.3f mm / 最小焊环 %.3f mm", minOuter, minRing)
	if item.ViolationCount > 0 {
		item.Status = "fail"
	} else {
		item.Status = "pass"
	}
	return item
}

func checkPthPads(mat MaterialStandard, board BoardInput) CheckItem {
	item := CheckItem{
		ID:       "pcb.pth_pad_ring",
		Category: "pcb",
		Name:     "插件焊盘钻孔与焊环",
		Standard: fmt.Sprintf("钻孔 ≥ %.2f mm，单边焊环 ≥ %.2f mm", mat.MinPthPadDrill, mat.MinPthPadAnnularRing),
	}
	checked := 0
	unknownDrills := 0
	minDrill, minRing := math.Inf(1), math.Inf(1)
	for _, p := range board.Pads {
		if !p.ThroughHole {
			continue
		}
		if !p.DrillKnown || p.DrillMM <= 0 {
			unknownDrills++
			continue
		}
		checked++
		if p.DrillMM < minDrill {
			minDrill = p.DrillMM
		}
		copperMin := math.Min(p.W, p.H)
		var ring float64
		hasRing := copperMin > 0
		if hasRing {
			ring = (copperMin - p.DrillMM) / 2
			if ring < minRing {
				minRing = ring
			}
		}
		drillBad := p.DrillMM+geomEps < mat.MinPthPadDrill
		ringBad := hasRing && ring+geomEps < mat.MinPthPadAnnularRing
		if drillBad || ringBad {
			item.ViolationCount++
			if len(item.Violations) < maxViolationsPerCheck {
				x, y := p.X, p.Y
				actual := fmt.Sprintf("钻孔 %.3f mm", p.DrillMM)
				if hasRing {
					actual += fmt.Sprintf(" / 焊环 %.3f mm", ring)
				}
				item.Violations = append(item.Violations, Violation{
					ID:       p.ID,
					Ref:      fmt.Sprintf("%s.%s", p.Designator, p.Number),
					Net:      p.Net,
					Layer:    p.Layer,
					XMM:      &x,
					YMM:      &y,
					Actual:   actual,
					Expected: item.Standard,
					Message:  fmt.Sprintf("插件焊盘 %s.%s (%s) 不满足 %s", p.Designator, p.Number, actual, item.Standard),
				})
			}
		}
	}
	if checked == 0 {
		if unknownDrills > 0 {
			item.Status = "unknown"
			item.Actual = fmt.Sprintf("%d 个通孔焊盘缺少钻孔数据", unknownDrills)
			item.Reason = "through-hole pads lack measurable drill geometry"
			return item
		}
		item.Status = "pass"
		item.Actual = "0 个插件焊盘"
		return item
	}
	if math.IsInf(minRing, 1) {
		item.Actual = fmt.Sprintf("最小钻孔 %.3f mm (%d 个)", minDrill, checked)
	} else {
		item.Actual = fmt.Sprintf("最小钻孔 %.3f mm / 最小焊环 %.3f mm (%d 个)", minDrill, minRing, checked)
	}
	if item.ViolationCount > 0 {
		item.Status = "fail"
	} else if unknownDrills > 0 {
		item.Status = "unknown"
		item.Reason = fmt.Sprintf("%d through-hole pad(s) had unknown drill geometry", unknownDrills)
	} else {
		item.Status = "pass"
	}
	return item
}

func checkTraceWidth(minWidthMM float64, board BoardInput) CheckItem {
	item := CheckItem{
		ID:       "pcb.trace_width",
		Category: "pcb",
		Name:     "最小线宽",
		Standard: fmt.Sprintf("≥ %.3f mm (%.2f mil)", minWidthMM, minWidthMM/0.0254),
	}
	if !board.LinesKnown {
		item.Status = "unknown"
		item.Actual = "未知"
		item.Reason = "routed copper lines unavailable (dump without --include-copper?)"
		return item
	}
	if len(board.Tracks) == 0 {
		item.Status = "pass"
		item.Actual = "0 条走线"
		return item
	}
	minW := math.Inf(1)
	for _, tr := range board.Tracks {
		if tr.WidthMM <= 0 {
			continue
		}
		if tr.WidthMM < minW {
			minW = tr.WidthMM
		}
		if tr.WidthMM+geomEps < minWidthMM {
			item.ViolationCount++
			if len(item.Violations) < maxViolationsPerCheck {
				x, y := (tr.X1+tr.X2)/2, (tr.Y1+tr.Y2)/2
				item.Violations = append(item.Violations, Violation{
					ID:       tr.ID,
					Net:      tr.Net,
					Layer:    tr.Layer,
					XMM:      &x,
					YMM:      &y,
					Actual:   fmt.Sprintf("%.3f mm", tr.WidthMM),
					Expected: item.Standard,
					Message:  fmt.Sprintf("走线 %s (层 %d, 网 %s) 线宽 %.3f mm 小于 %.3f mm", tr.ID, tr.Layer, tr.Net, tr.WidthMM, minWidthMM),
				})
			}
		}
	}
	if math.IsInf(minW, 1) {
		item.Status = "unknown"
		item.Actual = "无有效线宽"
		item.Reason = "tracks have zero/missing width"
		return item
	}
	item.Actual = fmt.Sprintf("最小 %.3f mm (共 %d 段)", minW, len(board.Tracks))
	if item.ViolationCount > 0 {
		item.Status = "fail"
	} else {
		item.Status = "pass"
	}
	return item
}

func checkTraceSpacing(minSpacingMM float64, board BoardInput) CheckItem {
	item := CheckItem{
		ID:       "pcb.trace_spacing",
		Category: "pcb",
		Name:     "最小线距",
		Standard: fmt.Sprintf("≥ %.3f mm (%.2f mil)", minSpacingMM, minSpacingMM/0.0254),
	}
	if !board.LinesKnown {
		item.Status = "unknown"
		item.Actual = "未知"
		item.Reason = "routed copper lines unavailable"
		return item
	}
	if len(board.Tracks) < 2 {
		item.Status = "pass"
		item.Actual = fmt.Sprintf("%d 段走线", len(board.Tracks))
		return item
	}
	byLayer := map[int][]Track{}
	for _, tr := range board.Tracks {
		byLayer[tr.Layer] = append(byLayer[tr.Layer], tr)
	}
	layers := sortedMapKeys(byLayer)
	minGap := math.Inf(1)
	checkedPairs := 0
	for _, layer := range layers {
		trs := byLayer[layer]
		// Precompute expanded AABBs for fast spatial pruning.
		type box struct{ minX, minY, maxX, maxY float64 }
		boxes := make([]box, len(trs))
		for i, t := range trs {
			r := t.WidthMM / 2
			boxes[i] = box{
				minX: math.Min(t.X1, t.X2) - r,
				minY: math.Min(t.Y1, t.Y2) - r,
				maxX: math.Max(t.X1, t.X2) + r,
				maxY: math.Max(t.Y1, t.Y2) + r,
			}
		}
		for i := 0; i < len(trs); i++ {
			a := trs[i]
			ba := boxes[i]
			for j := i + 1; j < len(trs); j++ {
				b := trs[j]
				if sameNamedNet(a.Net, b.Net) {
					continue
				}
				bb := boxes[j]
				// Quick AABB gap lower bound: skip pairs clearly farther than both minGap and threshold.
				dx := axisGap(ba.minX, ba.maxX, bb.minX, bb.maxX)
				dy := axisGap(ba.minY, ba.maxY, bb.minY, bb.maxY)
				lower := math.Hypot(dx, dy)
				if lower > minSpacingMM+geomEps && lower >= minGap {
					continue
				}
				checkedPairs++
				centerDist := segmentSegmentDist(a.X1, a.Y1, a.X2, a.Y2, b.X1, b.Y1, b.X2, b.Y2)
				gap := centerDist - (a.WidthMM+b.WidthMM)/2
				if gap < minGap {
					minGap = gap
				}
				if gap+geomEps < minSpacingMM {
					item.ViolationCount++
					if len(item.Violations) < maxViolationsPerCheck {
						x, y := (a.X1+a.X2+b.X1+b.X2)/4, (a.Y1+a.Y2+b.Y1+b.Y2)/4
						item.Violations = append(item.Violations, Violation{
							ID:       a.ID,
							PeerID:   b.ID,
							Net:      a.Net,
							PeerNet:  b.Net,
							Layer:    layer,
							XMM:      &x,
							YMM:      &y,
							Actual:   fmt.Sprintf("%.3f mm", gap),
							Expected: item.Standard,
							Message:  fmt.Sprintf("层 %d 异网走线 %s(%s) 与 %s(%s) 间距 %.3f mm 小于 %.3f mm", layer, a.ID, a.Net, b.ID, b.Net, gap, minSpacingMM),
						})
					}
				}
			}
		}
	}
	if math.IsInf(minGap, 1) {
		item.Status = "pass"
		item.Actual = "无同层异网相邻走线"
		return item
	}
	item.Actual = fmt.Sprintf("最小 %.3f mm (%d 对异网)", minGap, checkedPairs)
	if item.ViolationCount > 0 {
		item.Status = "fail"
	} else {
		item.Status = "pass"
	}
	return item
}

func checkPadToTraceSpacing(mat MaterialStandard, board BoardInput) CheckItem {
	item := CheckItem{
		ID:       "pcb.pad_to_trace_spacing",
		Category: "pcb",
		Name:     "焊盘到线间距",
		Standard: fmt.Sprintf("普通 ≥ %.3f mm / BGA ≥ %.3f mm", mat.MinPadToLineSpacing, mat.MinBgaPadToLineSpacing),
	}
	if !board.LinesKnown {
		item.Status = "unknown"
		item.Actual = "未知"
		item.Reason = "routed copper lines unavailable"
		return item
	}
	if len(board.Tracks) == 0 || len(board.Pads) == 0 {
		item.Status = "pass"
		item.Actual = "无焊盘-走线配对"
		return item
	}
	minGap := math.Inf(1)
	for _, p := range board.Pads {
		if p.W <= 0 || p.H <= 0 {
			continue
		}
		thresh := mat.MinPadToLineSpacing
		if p.IsBGA && mat.MinBgaPadToLineSpacing > 0 {
			thresh = mat.MinBgaPadToLineSpacing
		}
		padRadius := math.Hypot(p.W, p.H) / 2
		for _, tr := range board.Tracks {
			if !layersInteract(p.Layer, tr.Layer) {
				continue
			}
			if sameNamedNet(p.Net, tr.Net) {
				continue
			}
			// Fast circle bound skip
			trR := tr.WidthMM / 2
			centerDist := pointSegmentDist(p.X, p.Y, tr.X1, tr.Y1, tr.X2, tr.Y2)
			if centerDist-padRadius-trR > thresh+geomEps && centerDist-padRadius-trR >= minGap {
				continue
			}
			gap := padToSegmentGap(p, tr)
			if gap < minGap {
				minGap = gap
			}
			if gap+geomEps < thresh {
				item.ViolationCount++
				if len(item.Violations) < maxViolationsPerCheck {
					x, y := p.X, p.Y
					item.Violations = append(item.Violations, Violation{
						ID:       p.ID,
						PeerID:   tr.ID,
						Ref:      fmt.Sprintf("%s.%s", p.Designator, p.Number),
						Net:      p.Net,
						PeerNet:  tr.Net,
						Layer:    tr.Layer,
						XMM:      &x,
						YMM:      &y,
						Actual:   fmt.Sprintf("%.3f mm", gap),
						Expected: fmt.Sprintf("≥ %.3f mm", thresh),
						Message:  fmt.Sprintf("层 %d 焊盘 %s.%s(%s) 到走线 %s(%s) 间距 %.3f mm 小于 %.3f mm", tr.Layer, p.Designator, p.Number, p.Net, tr.ID, tr.Net, gap, thresh),
					})
				}
			}
		}
	}
	if math.IsInf(minGap, 1) {
		item.Status = "pass"
		item.Actual = "无同层异网焊盘-走线冲突"
		return item
	}
	item.Actual = fmt.Sprintf("最小 %.3f mm", minGap)
	if item.ViolationCount > 0 {
		item.Status = "fail"
	} else {
		item.Status = "pass"
	}
	return item
}

func checkSilkscreen(mat MaterialStandard, board BoardInput) CheckItem {
	item := CheckItem{
		ID:       "pcb.silkscreen",
		Category: "pcb",
		Name:     "丝印字符清晰度",
		Standard: fmt.Sprintf("字高 ≥ %.2f mm，线宽 ≥ %.2f mm", mat.MinSilkHeight, mat.MinSilkStroke),
	}
	if !board.SilkKnown {
		item.Status = "unknown"
		item.Actual = "未知"
		item.Reason = "silkscreen inventory unavailable"
		return item
	}
	visible := 0
	missingDimensions := false
	minH, minS := math.Inf(1), math.Inf(1)
	for _, s := range board.Silk {
		if !s.Visible {
			continue
		}
		visible++
		missingDimensions = missingDimensions || s.HeightMM <= 0 || s.StrokeMM <= 0
		if s.HeightMM > 0 && s.HeightMM < minH {
			minH = s.HeightMM
		}
		if s.StrokeMM > 0 && s.StrokeMM < minS {
			minS = s.StrokeMM
		}
		hBad := s.HeightMM > 0 && s.HeightMM+geomEps < mat.MinSilkHeight
		sBad := s.StrokeMM > 0 && s.StrokeMM+geomEps < mat.MinSilkStroke
		if hBad || sBad {
			item.ViolationCount++
			if len(item.Violations) < maxViolationsPerCheck {
				x, y := s.X, s.Y
				actual := fmt.Sprintf("字高 %.2f mm", s.HeightMM)
				if s.StrokeMM > 0 {
					actual += fmt.Sprintf(" / 线宽 %.2f mm", s.StrokeMM)
				}
				item.Violations = append(item.Violations, Violation{
					ID:       s.ID,
					Ref:      s.Text,
					Layer:    s.Layer,
					XMM:      &x,
					YMM:      &y,
					Actual:   actual,
					Expected: item.Standard,
					Message:  fmt.Sprintf("丝印 %q (%s) 低于推荐印刷清晰度 %s", s.Text, actual, item.Standard),
				})
			}
		}
	}
	if visible == 0 {
		item.Status = "pass"
		item.Actual = "0 条可见丝印"
		return item
	}
	parts := []string{}
	if !math.IsInf(minH, 1) {
		parts = append(parts, fmt.Sprintf("最小字高 %.2f mm", minH))
	}
	if !math.IsInf(minS, 1) {
		parts = append(parts, fmt.Sprintf("最小线宽 %.2f mm", minS))
	}
	if missingDimensions {
		item.Status = "unknown"
		item.Actual = fmt.Sprintf("%d 条可见丝印中有尺寸缺失", visible)
		item.Reason = "visible silkscreen primitives lack height/stroke data"
		return item
	}
	item.Actual = fmt.Sprintf("%s (%d 条可见)", strings.Join(parts, " / "), visible)
	// Sub-minimum silkscreen is typically a manufacturing legibility warning rather than hard fabrication block.
	if item.ViolationCount > 0 {
		item.Status = "warn"
	} else {
		item.Status = "pass"
	}
	return item
}

func checkSameNetPadSpacing(minGapMM float64, board BoardInput) CheckItem {
	item := CheckItem{
		ID:       "pcb.same_net_pad_spacing",
		Category: "pcb",
		Name:     "同网络焊盘间距",
		Standard: fmt.Sprintf("≥ %.3f mm", minGapMM),
	}
	byNet := map[string][]Pad{}
	for _, p := range board.Pads {
		if strings.TrimSpace(p.Net) == "" || p.W <= 0 || p.H <= 0 {
			continue
		}
		byNet[p.Net] = append(byNet[p.Net], p)
	}
	nets := sortedMapKeys(byNet)
	minGap := math.Inf(1)
	for _, net := range nets {
		pads := byNet[net]
		for i := 0; i < len(pads); i++ {
			for j := i + 1; j < len(pads); j++ {
				a, b := pads[i], pads[j]
				if !layersInteract(a.Layer, b.Layer) {
					continue
				}
				gap := padToPadGap(a, b)
				if gap < minGap {
					minGap = gap
				}
				if gap+geomEps < minGapMM {
					item.ViolationCount++
					if len(item.Violations) < maxViolationsPerCheck {
						x, y := (a.X+b.X)/2, (a.Y+b.Y)/2
						item.Violations = append(item.Violations, Violation{
							ID:       a.ID,
							PeerID:   b.ID,
							Ref:      fmt.Sprintf("%s.%s ↔ %s.%s", a.Designator, a.Number, b.Designator, b.Number),
							Net:      net,
							Layer:    a.Layer,
							XMM:      &x,
							YMM:      &y,
							Actual:   fmt.Sprintf("%.3f mm", gap),
							Expected: item.Standard,
							Message:  fmt.Sprintf("同网 %s 焊盘 %s.%s 与 %s.%s 间距 %.3f mm 小于 %.3f mm", net, a.Designator, a.Number, b.Designator, b.Number, gap, minGapMM),
						})
					}
				}
			}
		}
	}
	if math.IsInf(minGap, 1) {
		item.Status = "pass"
		item.Actual = "无同网焊盘对"
		return item
	}
	item.Actual = fmt.Sprintf("最小 %.3f mm", minGap)
	if item.ViolationCount > 0 {
		item.Status = "fail"
	} else {
		item.Status = "pass"
	}
	return item
}

// ── SMT Checks ───────────────────────────────────────────────────────────────

func checkSmtSides(smt SmtStandard, board BoardInput) CheckItem {
	item := CheckItem{
		ID:       "smt.sides",
		Category: "smt",
		Name:     "SMT 贴片焊接面",
		Standard: "双面均可",
	}
	if !smt.AllowBothSides {
		item.Standard = "仅单面（顶面或底面）"
	}
	var topSMD, botSMD int
	for _, c := range board.Components {
		if !c.IsSMD {
			continue
		}
		if c.Layer == 1 {
			topSMD++
		} else if c.Layer == 2 {
			botSMD++
		}
	}
	switch {
	case topSMD > 0 && botSMD > 0:
		item.Actual = fmt.Sprintf("双面（顶面 %d 件 / 底面 %d 件）", topSMD, botSMD)
		if !smt.AllowBothSides {
			item.Status = "fail"
			item.ViolationCount = 1
			item.Violations = []Violation{{
				Actual:   item.Actual,
				Expected: item.Standard,
				Message:  fmt.Sprintf("%s 仅支持单面贴片，当前顶底面均有 SMD 器件", smt.Name),
			}}
			return item
		}
	case topSMD > 0:
		item.Actual = fmt.Sprintf("单面顶面（%d 件）", topSMD)
	case botSMD > 0:
		item.Actual = fmt.Sprintf("单面底面（%d 件）", botSMD)
	default:
		item.Actual = "0 个 SMD 器件"
	}
	item.Status = "pass"
	return item
}

func checkSmtLayers(smt SmtStandard, layers int) CheckItem {
	item := CheckItem{
		ID:       "smt.layers",
		Category: "smt",
		Name:     "SMT 板层数",
		Standard: "不限",
	}
	if len(smt.LayerCounts) > 0 {
		parts := make([]string, len(smt.LayerCounts))
		for i, l := range smt.LayerCounts {
			parts[i] = fmt.Sprintf("%d", l)
		}
		item.Standard = strings.Join(parts, " / ") + " 层"
	}
	if layers <= 0 {
		item.Status = "unknown"
		item.Actual = "未知"
		item.Reason = "copper layer count unavailable"
		return item
	}
	item.Actual = fmt.Sprintf("%d 层", layers)
	if len(smt.LayerCounts) > 0 {
		ok := false
		for _, allowed := range smt.LayerCounts {
			if allowed == layers {
				ok = true
				break
			}
		}
		if !ok {
			item.Status = "fail"
			item.ViolationCount = 1
			item.Violations = []Violation{{
				Actual:   item.Actual,
				Expected: item.Standard,
				Message:  fmt.Sprintf("%s 仅支持 %s，当前为 %d 层", smt.Name, item.Standard, layers),
			}}
			return item
		}
	}
	item.Status = "pass"
	return item
}

func checkSmtThickness(smt SmtStandard, thicknessMM float64) CheckItem {
	item := CheckItem{
		ID:       "smt.thickness",
		Category: "smt",
		Name:     "SMT 板厚",
		Standard: fmt.Sprintf("%.1f–%.1f mm", smt.ThicknessRange.Min, smt.ThicknessRange.Max),
		Actual:   fmt.Sprintf("%.2f mm", thicknessMM),
	}
	if thicknessMM+geomEps < smt.ThicknessRange.Min || thicknessMM-geomEps > smt.ThicknessRange.Max {
		item.Status = "fail"
		item.ViolationCount = 1
		item.Violations = []Violation{{
			Actual:   item.Actual,
			Expected: item.Standard,
			Message:  fmt.Sprintf("%s 支持板厚 %s，当前声明 %.2f mm", smt.Name, item.Standard, thicknessMM),
		}}
		return item
	}
	item.Status = "pass"
	return item
}

func checkSmtBoardSize(smt SmtStandard, board BoardInput) CheckItem {
	item := CheckItem{
		ID:       "smt.board_size",
		Category: "smt",
		Name:     "SMT 纵横尺寸",
		Standard: fmt.Sprintf("%.0f×%.0f mm – %.0f×%.0f mm", smt.MinWidth, smt.MinLength, smt.MaxWidth, smt.MaxLength),
	}
	if !board.OutlineKnown || board.BoardWidthMM <= 0 || board.BoardLengthMM <= 0 {
		item.Status = "unknown"
		item.Actual = "未知"
		item.Reason = "board outline unavailable"
		return item
	}
	shortSide, longSide := orderedPair(board.BoardWidthMM, board.BoardLengthMM)
	item.Actual = fmt.Sprintf("%.2f×%.2f mm", shortSide, longSide)
	if shortSide+geomEps < smt.MinWidth || longSide+geomEps < smt.MinLength || shortSide-geomEps > smt.MaxWidth || longSide-geomEps > smt.MaxLength {
		item.Status = "fail"
		item.ViolationCount = 1
		item.Violations = []Violation{{
			Actual:   item.Actual,
			Expected: item.Standard,
			Message:  fmt.Sprintf("板框尺寸 %s 超出 %s 范围 %s（小板可拼板后下单）", item.Actual, smt.Name, item.Standard),
		}}
		return item
	}
	item.Status = "pass"
	return item
}

func checkSmtMinPackage(smt SmtStandard, board BoardInput) CheckItem {
	item := CheckItem{
		ID:       "smt.min_package",
		Category: "smt",
		Name:     "SMT 最小阻容封装",
		Standard: fmt.Sprintf("≥ %s", smt.MinPackage),
	}
	smallest := ""
	for _, c := range board.Components {
		eia := NormalizeEIAPackage(c.Footprint)
		if eia == "" {
			continue
		}
		if smallest == "" || IsEIAPackageSmaller(eia, smallest) {
			smallest = eia
		}
		if IsEIAPackageSmaller(eia, smt.MinPackage) {
			item.ViolationCount++
			if len(item.Violations) < maxViolationsPerCheck {
				item.Violations = append(item.Violations, Violation{
					ID:       c.ID,
					Ref:      c.Designator,
					Actual:   fmt.Sprintf("%s (%s)", eia, c.Footprint),
					Expected: item.Standard,
					Message:  fmt.Sprintf("器件 %s 封装 %s (%s) 小于 %s 最小封装 %s", c.Designator, eia, c.Footprint, smt.Name, smt.MinPackage),
				})
			}
		}
	}
	if smallest == "" {
		item.Status = "pass"
		item.Actual = "无识别到的 EIA 阻容封装"
		return item
	}
	item.Actual = fmt.Sprintf("最小 %s", smallest)
	if item.ViolationCount > 0 {
		item.Status = "fail"
	} else {
		item.Status = "pass"
	}
	return item
}

func checkSmtICPinPitch(smt SmtStandard, board BoardInput) CheckItem {
	item := CheckItem{
		ID:       "smt.ic_pin_pitch",
		Category: "smt",
		Name:     "SMT 最小 IC 引脚间距",
		Standard: fmt.Sprintf("≥ %.2f mm", smt.MinICPinPitch),
	}
	padsByRef := groupPadsByDesignator(board.Pads)
	minPitch := math.Inf(1)
	for _, c := range board.Components {
		if c.IsBGA || !c.IsSMD || c.PadCount < 4 {
			continue
		}
		pitch, pair := minPadCenterPitch(padsByRef[c.Designator])
		if math.IsInf(pitch, 1) {
			continue
		}
		if pitch < minPitch {
			minPitch = pitch
		}
		if pitch+geomEps < smt.MinICPinPitch {
			item.ViolationCount++
			if len(item.Violations) < maxViolationsPerCheck {
				item.Violations = append(item.Violations, Violation{
					ID:       c.ID,
					Ref:      c.Designator,
					Actual:   fmt.Sprintf("%.3f mm (%s)", pitch, pair),
					Expected: item.Standard,
					Message:  fmt.Sprintf("IC %s 相邻引脚间距 %.3f mm (%s) 小于 %.2f mm", c.Designator, pitch, pair, smt.MinICPinPitch),
				})
			}
		}
	}
	if math.IsInf(minPitch, 1) {
		item.Status = "pass"
		item.Actual = "无 ≥4 脚 SMD IC"
		return item
	}
	item.Actual = fmt.Sprintf("最小 %.3f mm", minPitch)
	if item.ViolationCount > 0 {
		item.Status = "fail"
	} else {
		item.Status = "pass"
	}
	return item
}

func checkSmtBGAPitch(smt SmtStandard, board BoardInput) CheckItem {
	item := CheckItem{
		ID:       "smt.bga_pitch",
		Category: "smt",
		Name:     "SMT BGA 球间距",
		Standard: fmt.Sprintf("≥ %.2f mm", smt.MinBGAPitch),
	}
	padsByRef := groupPadsByDesignator(board.Pads)
	minPitch := math.Inf(1)
	bgaCount := 0
	for _, c := range board.Components {
		if !c.IsBGA {
			continue
		}
		bgaCount++
		pitch, pair := minPadCenterPitch(padsByRef[c.Designator])
		if math.IsInf(pitch, 1) {
			continue
		}
		if pitch < minPitch {
			minPitch = pitch
		}
		if pitch+geomEps < smt.MinBGAPitch {
			item.ViolationCount++
			if len(item.Violations) < maxViolationsPerCheck {
				item.Violations = append(item.Violations, Violation{
					ID:       c.ID,
					Ref:      c.Designator,
					Actual:   fmt.Sprintf("%.3f mm (%s)", pitch, pair),
					Expected: item.Standard,
					Message:  fmt.Sprintf("BGA %s 球间距 %.3f mm (%s) 小于 %.2f mm", c.Designator, pitch, pair, smt.MinBGAPitch),
				})
			}
		}
	}
	if bgaCount == 0 || math.IsInf(minPitch, 1) {
		item.Status = "pass"
		item.Actual = "0 个 BGA 器件"
		return item
	}
	item.Actual = fmt.Sprintf("最小 %.3f mm (%d 个 BGA)", minPitch, bgaCount)
	if item.ViolationCount > 0 {
		item.Status = "fail"
	} else {
		item.Status = "pass"
	}
	return item
}

// ── Geometry & Helpers ───────────────────────────────────────────────────────

func orderedPair(a, b float64) (shortSide, longSide float64) {
	if a <= b {
		return a, b
	}
	return b, a
}

func formatFloatList(vals []float64, unit string) string {
	parts := make([]string, len(vals))
	for i, v := range vals {
		parts[i] = fmt.Sprintf("%g", v)
	}
	return strings.Join(parts, " / ") + " " + unit
}

func containsFloat(vals []float64, target, eps float64) bool {
	for _, v := range vals {
		if math.Abs(v-target) <= eps {
			return true
		}
	}
	return false
}

func sameNamedNet(a, b string) bool {
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	return a != "" && a == b
}

func layersInteract(padLayer, otherLayer int) bool {
	if padLayer == 12 || otherLayer == 12 {
		return true
	}
	return padLayer == otherLayer
}

func axisGap(aMin, aMax, bMin, bMax float64) float64 {
	if aMax < bMin {
		return bMin - aMax
	}
	if bMax < aMin {
		return aMin - bMax
	}
	return 0
}

func pointSegmentDist(px, py, x1, y1, x2, y2 float64) float64 {
	dx, dy := x2-x1, y2-y1
	l2 := dx*dx + dy*dy
	if l2 <= 1e-12 {
		return math.Hypot(px-x1, py-y1)
	}
	t := ((px-x1)*dx + (py-y1)*dy) / l2
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	return math.Hypot(px-(x1+t*dx), py-(y1+t*dy))
}

func segmentSegmentDist(ax1, ay1, ax2, ay2, bx1, by1, bx2, by2 float64) float64 {
	if segmentsIntersect(ax1, ay1, ax2, ay2, bx1, by1, bx2, by2) {
		return 0
	}
	d1 := pointSegmentDist(ax1, ay1, bx1, by1, bx2, by2)
	d2 := pointSegmentDist(ax2, ay2, bx1, by1, bx2, by2)
	d3 := pointSegmentDist(bx1, by1, ax1, ay1, ax2, ay2)
	d4 := pointSegmentDist(bx2, by2, ax1, ay1, ax2, ay2)
	return math.Min(math.Min(d1, d2), math.Min(d3, d4))
}

func segmentsIntersect(ax1, ay1, ax2, ay2, bx1, by1, bx2, by2 float64) bool {
	cross := func(ox, oy, px, py, qx, qy float64) float64 {
		return (px-ox)*(qy-oy) - (py-oy)*(qx-ox)
	}
	onSeg := func(px, py, qx, qy, rx, ry float64) bool {
		return rx >= math.Min(px, qx)-1e-9 && rx <= math.Max(px, qx)+1e-9 &&
			ry >= math.Min(py, qy)-1e-9 && ry <= math.Max(py, qy)+1e-9
	}
	d1 := cross(ax1, ay1, ax2, ay2, bx1, by1)
	d2 := cross(ax1, ay1, ax2, ay2, bx2, by2)
	d3 := cross(bx1, by1, bx2, by2, ax1, ay1)
	d4 := cross(bx1, by1, bx2, by2, ax2, ay2)
	if ((d1 > 0 && d2 < 0) || (d1 < 0 && d2 > 0)) && ((d3 > 0 && d4 < 0) || (d3 < 0 && d4 > 0)) {
		return true
	}
	if math.Abs(d1) <= 1e-9 && onSeg(ax1, ay1, ax2, ay2, bx1, by1) {
		return true
	}
	if math.Abs(d2) <= 1e-9 && onSeg(ax1, ay1, ax2, ay2, bx2, by2) {
		return true
	}
	if math.Abs(d3) <= 1e-9 && onSeg(bx1, by1, bx2, by2, ax1, ay1) {
		return true
	}
	if math.Abs(d4) <= 1e-9 && onSeg(bx1, by1, bx2, by2, ax2, ay2) {
		return true
	}
	return false
}

// padToSegmentGap computes the exact copper edge-to-edge gap between a pad
// (circle, oval/stadium, or rotated rectangle) and a copper track segment.
func padToSegmentGap(p Pad, tr Track) float64 {
	// Transform segment into pad-local coordinates (pad centered at 0,0, unrotated).
	rad := -p.RotationDeg * math.Pi / 180
	c, s := math.Cos(rad), math.Sin(rad)
	rot := func(x, y float64) (float64, float64) {
		dx, dy := x-p.X, y-p.Y
		return dx*c - dy*s, dx*s + dy*c
	}
	x1, y1 := rot(tr.X1, tr.Y1)
	x2, y2 := rot(tr.X2, tr.Y2)
	hw, hh := p.W/2, p.H/2
	trHalf := tr.WidthMM / 2

	switch strings.ToUpper(p.ShapeKind) {
	case "ELLIPSE":
		if math.Abs(hw-hh) <= 1e-4 {
			return pointSegmentDist(0, 0, x1, y1, x2, y2) - hw - trHalf
		}
		// Non-circular ellipse/oval: approximate with stadium (capsule) along major axis.
		return stadiumSegmentDist(hw, hh, x1, y1, x2, y2) - trHalf
	case "OVAL":
		return stadiumSegmentDist(hw, hh, x1, y1, x2, y2) - trHalf
	default:
		// Rotated rectangle (RECT / POLYGON bbox fallback)
		return rectSegmentDist(hw, hh, x1, y1, x2, y2) - trHalf
	}
}

func stadiumSegmentDist(hw, hh, x1, y1, x2, y2 float64) float64 {
	if hw >= hh {
		r := hh
		spine := hw - r
		return segmentSegmentDist(-spine, 0, spine, 0, x1, y1, x2, y2) - r
	}
	r := hw
	spine := hh - r
	return segmentSegmentDist(0, -spine, 0, spine, x1, y1, x2, y2) - r
}

func rectSegmentDist(hw, hh, x1, y1, x2, y2 float64) float64 {
	// If either endpoint lies inside the rectangle, distance is 0.
	if (math.Abs(x1) <= hw && math.Abs(y1) <= hh) || (math.Abs(x2) <= hw && math.Abs(y2) <= hh) {
		return 0
	}
	edges := [4][4]float64{
		{-hw, -hh, hw, -hh},
		{hw, -hh, hw, hh},
		{hw, hh, -hw, hh},
		{-hw, hh, -hw, -hh},
	}
	best := math.Inf(1)
	for _, e := range edges {
		d := segmentSegmentDist(x1, y1, x2, y2, e[0], e[1], e[2], e[3])
		if d < best {
			best = d
		}
	}
	return best
}

// padToPadGap computes the minimum copper gap between two pads in mm.
func padToPadGap(a, b Pad) float64 {
	// Circular fast path
	if strings.EqualFold(a.ShapeKind, "ELLIPSE") && strings.EqualFold(b.ShapeKind, "ELLIPSE") &&
		math.Abs(a.W-a.H) <= 1e-4 && math.Abs(b.W-b.H) <= 1e-4 {
		return math.Hypot(a.X-b.X, a.Y-b.Y) - (a.W+b.W)/2
	}
	pa := padCorners(a)
	pb := padCorners(b)
	return convexPolyDist(pa, pb)
}

func padCorners(p Pad) [4][2]float64 {
	hw, hh := p.W/2, p.H/2
	rad := p.RotationDeg * math.Pi / 180
	c, s := math.Cos(rad), math.Sin(rad)
	local := [4][2]float64{{-hw, -hh}, {hw, -hh}, {hw, hh}, {-hw, hh}}
	var out [4][2]float64
	for i, pt := range local {
		out[i] = [2]float64{p.X + pt[0]*c - pt[1]*s, p.Y + pt[0]*s + pt[1]*c}
	}
	return out
}

func convexPolyDist(a, b [4][2]float64) float64 {
	for i := 0; i < 4; i++ {
		if pointInQuad(a[i][0], a[i][1], b) || pointInQuad(b[i][0], b[i][1], a) {
			return 0
		}
	}
	best := math.Inf(1)
	for i := 0; i < 4; i++ {
		ni := (i + 1) % 4
		for j := 0; j < 4; j++ {
			nj := (j + 1) % 4
			d := segmentSegmentDist(a[i][0], a[i][1], a[ni][0], a[ni][1], b[j][0], b[j][1], b[nj][0], b[nj][1])
			if d < best {
				best = d
			}
		}
	}
	return best
}

func pointInQuad(px, py float64, q [4][2]float64) bool {
	pos, neg := false, false
	for i := 0; i < 4; i++ {
		ni := (i + 1) % 4
		c := (q[ni][0]-q[i][0])*(py-q[i][1]) - (q[ni][1]-q[i][1])*(px-q[i][0])
		if c > 1e-9 {
			pos = true
		} else if c < -1e-9 {
			neg = true
		}
		if pos && neg {
			return false
		}
	}
	return true
}

func groupPadsByDesignator(pads []Pad) map[string][]Pad {
	out := map[string][]Pad{}
	for _, p := range pads {
		if p.Designator != "" {
			out[p.Designator] = append(out[p.Designator], p)
		}
	}
	return out
}

func minPadCenterPitch(pads []Pad) (float64, string) {
	if len(pads) < 2 {
		return math.Inf(1), ""
	}
	best := math.Inf(1)
	bestPair := ""
	for i := 0; i < len(pads); i++ {
		for j := i + 1; j < len(pads); j++ {
			d := math.Hypot(pads[i].X-pads[j].X, pads[i].Y-pads[j].Y)
			if d <= 1e-4 {
				continue // skip coincident stacked pads
			}
			if d < best {
				best = d
				bestPair = fmt.Sprintf("pad %s↔%s", pads[i].Number, pads[j].Number)
			}
		}
	}
	return best, bestPair
}

func sortedMapKeys[K ~int | ~string, V any](m map[K]V) []K {
	keys := make([]K, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	return keys
}
