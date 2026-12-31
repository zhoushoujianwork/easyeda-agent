package app

// pcb_delivery.go — final delivery conclusion layered on top of riskGrade for
// `pcb check`. It adds an evidence-sufficiency confidence and a deduplicated
// residual-risk list; it never changes `passed`, `incomplete`, `--strict` or
// the existing `riskGrade` contract.

import (
	"fmt"
	"io"
	"reflect"
	"sort"
	"strings"
)

const (
	pcbDeliveryVersion = 1

	deliveryConfidenceHigh   = "high"
	deliveryConfidenceMedium = "medium"
	deliveryConfidenceLow    = "low"

	deliverySourceL1       = "L1"
	deliverySourceL2       = "L2"
	deliverySourceL3       = "L3"
	deliverySourcePreSim   = "PRESIM"
	deliverySourceDfm      = "DFM"
	deliverySourceRouting  = "ROUTING"
	deliverySourceBoundary = "BOUNDARY"

	deliveryCategoryBlocker     = "blocker"
	deliveryCategoryFinding     = "finding"
	deliveryCategoryCoverageGap = "coverage_gap"
	deliveryCategoryBoundary    = "boundary"

	deliverySeverityBlocking = "blocking"
	deliverySeverityHigh     = "high"
	deliverySeverityMedium   = "medium"
	deliverySeverityLow      = "low"
	deliverySeverityInfo     = "info"

	deliveryStatusOpen = "open"

	deliveryBoundaryKey      = "BOUNDARY:scope"
	deliveryRoutingGapKey    = "ROUTING:not_provided"
	deliveryRoutingGapDetail = "未验证：未提交布线证据（地铜/跨层/关键路径/回流检查未接入）"

	// Grouped finding items keep up to this many member summaries so distinct
	// findings survive truncation; Count still reports the full group size.
	deliveryMemberLimit = 8
	// Per-member evidence is a compact human-readable excerpt, not a full copy.
	// Numeric measurements are selected before classification metadata so key
	// values (routedLengthMil, skewMil, distanceMil, ...) are not dropped.
	deliveryMemberEvidenceLimit = 6
	deliveryMemberSummaryRunes  = 240
	deliveryMemberEvidenceRunes = 160
)

type deliveryConfidenceReport struct {
	Level  string   `json:"level"` // high | medium | low
	Basis  []string `json:"basis"`
	Reason string   `json:"reason"`
}

// deliveryResidualMember preserves the distinguishing details of one finding
// inside a grouped residual risk. At most deliveryMemberLimit members are kept;
// the parent Count is the authoritative group size.
type deliveryResidualMember struct {
	Summary    string   `json:"summary"`
	Evidence   []string `json:"evidence,omitempty"`
	Suggestion string   `json:"suggestion,omitempty"`
}

type deliveryResidualRisk struct {
	Key        string                   `json:"key"`
	Source     string                   `json:"source"`
	Category   string                   `json:"category"` // blocker | finding | coverage_gap | boundary
	Severity   string                   `json:"severity"` // blocking | high | medium | low | info
	Confidence string                   `json:"confidence,omitempty"`
	Count      int                      `json:"count"`
	Summary    string                   `json:"summary"`
	SourceRefs []string                 `json:"sourceRefs"`
	Members    []deliveryResidualMember `json:"members,omitempty"`
	Suggestion string                   `json:"suggestion,omitempty"`
	Status     string                   `json:"status"`
}

type deliveryReport struct {
	Version       int                      `json:"version"`
	Confidence    deliveryConfidenceReport `json:"confidence"`
	ResidualRisks []deliveryResidualRisk   `json:"residualRisks"`
}

type deliveryInput struct {
	Grade       riskGradeReport
	PreSim      *pcbPreSimReport
	Findings    []pcbCheckFinding
	Limitations []string
}

func deliveryBlockerCodes(in []riskBlocker) string {
	codes := riskBlockerCodeSummary(in, 3)
	if codes == "none" {
		return ""
	}
	return codes
}

// evaluateDeliveryConfidence derives evidence sufficiency for the delivery
// conclusion. It is intentionally conservative: high requires L3 issued and a
// matching passing routing-evidence report; not_provided caps the level at
// medium because topology checks were never attached.
func evaluateDeliveryConfidence(g riskGradeReport) deliveryConfidenceReport {
	l1, l2, l3 := g.Levels.L1.Status, g.Levels.L2.Status, g.Levels.L3.Status
	routing := g.Levels.L2.Routing
	basis := []string{"L1=" + l1, "L2=" + l2, "L3=" + l3, "routing=" + routing}

	if l1 != "pass" || l2 != "pass" || (routing != "pass" && routing != "not_provided") {
		var parts []string
		if l1 != "pass" {
			msg := "L1=" + l1
			if codes := deliveryBlockerCodes(g.Levels.L1.Blockers); codes != "" {
				msg += " (" + codes + ")"
			}
			parts = append(parts, msg)
		}
		if l2 != "pass" {
			msg := "L2=" + l2
			if codes := deliveryBlockerCodes(g.Levels.L2.Blockers); codes != "" {
				msg += " (" + codes + ")"
			}
			parts = append(parts, msg)
		}
		if l1 == "pass" && l2 == "pass" {
			parts = append(parts, "routing="+routing)
		}
		return deliveryConfidenceReport{
			Level:  deliveryConfidenceLow,
			Basis:  basis,
			Reason: strings.Join(parts, "; "),
		}
	}

	if l3 == "issued" && routing == "pass" {
		return deliveryConfidenceReport{
			Level:  deliveryConfidenceHigh,
			Basis:  basis,
			Reason: "L1/L2 pass, L3 issued and routing=pass",
		}
	}

	var parts []string
	if l3 != "issued" {
		switch {
		case g.DfmGate.Errors > 0:
			parts = append(parts, fmt.Sprintf("L3 not issued: dfmGate errors=%d incomplete=%t",
				g.DfmGate.Errors, g.DfmGate.Incomplete))
		case g.DfmGate.Incomplete:
			parts = append(parts, "L3 not issued: dfmGate incomplete (see riskGrade.dfmGate.blockers)")
		default:
			parts = append(parts, "L3 not issued")
		}
	}
	if routing == "not_provided" {
		parts = append(parts, "routing=not_provided (topology checks not submitted)")
	}
	return deliveryConfidenceReport{
		Level:  deliveryConfidenceMedium,
		Basis:  basis,
		Reason: "L1/L2 pass; " + strings.Join(parts, "; "),
	}
}

func deliveryBlockerSource(code string) string {
	switch {
	case code == riskBlockerCheckTargetUnstable || strings.HasPrefix(code, "L1_"):
		return deliverySourceL1
	case strings.HasPrefix(code, "PRESIM_"):
		return deliverySourcePreSim
	case strings.HasPrefix(code, "ROUTING_"):
		return deliverySourceRouting
	case strings.HasPrefix(code, "DFM_"):
		return deliverySourceDfm
	default:
		return deliverySourceL2
	}
}

func deliveryBlockerSuggestion(code string) string {
	switch {
	case code == riskBlockerCheckTargetUnstable || strings.HasPrefix(code, "L1_"):
		return "按同一最终 save → doc reload 顺序重跑 pcb drc --json 与 pcb check --json --drc-evidence，并在 10 分钟内完成"
	case strings.HasPrefix(code, "ROUTING_"):
		return "修复布线检查问题，或重新提交与最终目标一致的 --routing-evidence 后重跑终检"
	case strings.HasPrefix(code, "PRESIM_"):
		return "补齐预仿真输入/启用规则并修复高危项后重跑 pcb check"
	case strings.HasPrefix(code, "DFM_"):
		return "修复 DFM 项或补齐 DFM 覆盖后重新 save → doc reload → 终检"
	default:
		return "修复对应阻断项后重新终检"
	}
}

func deliveryFindingsConfidence(findings []pcbCheckFinding) string {
	rank := map[string]int{deliveryConfidenceHigh: 3, deliveryConfidenceMedium: 2, deliveryConfidenceLow: 1}
	lowest, lowRank := "", 99
	for _, f := range findings {
		c := strings.TrimSpace(f.Confidence)
		r, ok := rank[c]
		if !ok {
			return ""
		}
		if r < lowRank {
			lowest, lowRank = c, r
		}
	}
	return lowest
}

// deliveryAffectedSummary keeps a compact, deterministic list of affected
// nets/designators so grouped residual risks do not hide their scope.
func deliveryAffectedSummary(findings []pcbCheckFinding) string {
	seen := map[string]bool{}
	var labels []string
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			return
		}
		seen[s] = true
		labels = append(labels, s)
	}
	for _, f := range findings {
		if f.Designator != "" {
			add(f.Designator)
		}
		if f.Net != "" {
			add(f.Net)
		}
		for _, n := range f.Nets {
			add(n)
		}
	}
	sort.Strings(labels)
	if len(labels) > 8 {
		return strings.Join(labels[:8], ", ") + fmt.Sprintf(" +%d more", len(labels)-8)
	}
	return strings.Join(labels, ", ")
}

func deliveryFirstSuggestion(findings []pcbCheckFinding) string {
	for _, f := range findings {
		if s := strings.TrimSpace(f.Suggestion); s != "" {
			return s
		}
	}
	return ""
}

func deliveryTruncateRunes(s string, limit int) string {
	if limit <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= limit {
		return s
	}
	return string(r[:limit]) + "…"
}

// deliveryEvidenceRank orders evidence keys so measured numeric values survive
// the excerpt cap ahead of descriptive metadata and nested collections.
func deliveryEvidenceRank(v any) int {
	if v == nil {
		return 4
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Float32, reflect.Float64, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return 0
	case reflect.Slice, reflect.Array:
		return 1
	case reflect.String:
		return 2
	case reflect.Bool:
		return 3
	default:
		return 4
	}
}

// deliveryFindingEvidence renders a compact, deterministic excerpt of one
// finding's quantified evidence. Full evidence remains in the source finding.
func deliveryFindingEvidence(f pcbCheckFinding) []string {
	if len(f.Evidence) == 0 {
		return nil
	}
	type keyRank struct {
		key  string
		rank int
	}
	keys := make([]keyRank, 0, len(f.Evidence))
	for k, v := range f.Evidence {
		keys = append(keys, keyRank{key: k, rank: deliveryEvidenceRank(v)})
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].rank != keys[j].rank {
			return keys[i].rank < keys[j].rank
		}
		return keys[i].key < keys[j].key
	})
	out := make([]string, 0, deliveryMemberEvidenceLimit+1)
	for i, kr := range keys {
		if i >= deliveryMemberEvidenceLimit {
			out = append(out, fmt.Sprintf("…+%d more", len(keys)-deliveryMemberEvidenceLimit))
			break
		}
		out = append(out, deliveryTruncateRunes(fmt.Sprintf("%s=%v", kr.key, f.Evidence[kr.key]), deliveryMemberEvidenceRunes))
	}
	return out
}

func deliveryFindingSummary(f pcbCheckFinding) string {
	msg := strings.TrimSpace(f.Message)
	if msg == "" {
		msg = strings.TrimSpace(f.Type)
	}
	msg = deliveryTruncateRunes(msg, deliveryMemberSummaryRunes)
	if affected := deliveryAffectedSummary([]pcbCheckFinding{f}); affected != "" {
		msg += " [affected: " + affected + "]"
	}
	return msg
}

// deliveryGroupMembers keeps member-level distinctions (summary, evidence and
// suggestion) for up to deliveryMemberLimit findings of a group.
func deliveryGroupMembers(findings []pcbCheckFinding) []deliveryResidualMember {
	if len(findings) == 0 {
		return nil
	}
	limit := len(findings)
	if limit > deliveryMemberLimit {
		limit = deliveryMemberLimit
	}
	members := make([]deliveryResidualMember, 0, limit)
	for _, f := range findings[:limit] {
		members = append(members, deliveryResidualMember{
			Summary:    deliveryFindingSummary(f),
			Evidence:   deliveryFindingEvidence(f),
			Suggestion: strings.TrimSpace(f.Suggestion),
		})
	}
	return members
}

func deliveryHighPresimFindings(findings []pcbCheckFinding) []pcbCheckFinding {
	var out []pcbCheckFinding
	for _, f := range findings {
		if f.Severity == deliverySeverityHigh {
			out = append(out, f)
		}
	}
	return out
}

// deliveryHighPresimBreakdown summarizes high-severity pre-simulation findings
// by type and affected object so PRESIM_HIGH_RISK is self-contained.
func deliveryHighPresimBreakdown(findings []pcbCheckFinding) (int, string) {
	byType := map[string][]pcbCheckFinding{}
	var types []string
	total := 0
	for _, f := range findings {
		if f.Severity != deliverySeverityHigh {
			continue
		}
		typ := strings.TrimSpace(f.Type)
		if typ == "" {
			typ = "unknown"
		}
		if _, ok := byType[typ]; !ok {
			types = append(types, typ)
		}
		byType[typ] = append(byType[typ], f)
		total++
	}
	if total == 0 {
		return 0, ""
	}
	sort.Strings(types)
	parts := make([]string, 0, len(types))
	for _, typ := range types {
		part := fmt.Sprintf("%s ×%d", typ, len(byType[typ]))
		if affected := deliveryAffectedSummary(byType[typ]); affected != "" {
			part += " [" + affected + "]"
		}
		parts = append(parts, part)
	}
	return total, "high findings: " + strings.Join(parts, ", ")
}

func deliveryGroupSummary(prefix string, count int, findings []pcbCheckFinding) string {
	firstMessage := ""
	for _, f := range findings {
		if s := strings.TrimSpace(f.Message); s != "" {
			firstMessage = s
			break
		}
	}
	var summary string
	if count == 1 {
		summary = prefix
		if firstMessage != "" {
			summary += " " + firstMessage
		}
	} else {
		summary = fmt.Sprintf("%s ×%d", prefix, count)
		if firstMessage != "" {
			summary += ": " + firstMessage
		}
	}
	if affected := deliveryAffectedSummary(findings); affected != "" {
		summary += " [affected: " + affected + "]"
	}
	return summary
}

func deliveryLimitationCoveredByBlocker(lim string, blockers []riskBlocker) bool {
	lim = strings.TrimSpace(lim)
	if lim == "" {
		return true
	}
	for _, b := range blockers {
		msg := strings.TrimSpace(b.Message)
		if msg != "" && (msg == lim || strings.Contains(msg, lim)) {
			return true
		}
	}
	return false
}

func deliverySeverityRank(severity string) int {
	switch severity {
	case deliverySeverityBlocking:
		return 5
	case deliverySeverityHigh:
		return 4
	case deliverySeverityMedium:
		return 3
	case deliverySeverityLow:
		return 2
	case deliverySeverityInfo:
		return 1
	default:
		return 0
	}
}

func evaluateDelivery(in deliveryInput) deliveryReport {
	rep := deliveryReport{
		Version:       pcbDeliveryVersion,
		Confidence:    evaluateDeliveryConfidence(in.Grade),
		ResidualRisks: []deliveryResidualRisk{},
	}
	risks := map[string]deliveryResidualRisk{}
	add := func(r deliveryResidualRisk) {
		if r.Status == "" {
			r.Status = deliveryStatusOpen
		}
		if r.Count <= 0 {
			r.Count = 1
		}
		if r.SourceRefs == nil {
			r.SourceRefs = []string{}
		}
		if _, exists := risks[r.Key]; exists {
			return
		}
		risks[r.Key] = r
	}

	// 1. All deduplicated riskGrade blockers, grouped by source/code.
	type blockerGroup struct {
		source   string
		code     string
		messages []string
	}
	blockerGroups := map[string]*blockerGroup{}
	for _, b := range in.Grade.Blockers {
		source := deliveryBlockerSource(b.Code)
		key := source + ":blocker:" + b.Code
		g := blockerGroups[key]
		if g == nil {
			g = &blockerGroup{source: source, code: b.Code}
			blockerGroups[key] = g
		}
		g.messages = append(g.messages, b.Message)
	}
	for key, g := range blockerGroups {
		messages := uniqueStrings(g.messages)
		sort.Strings(messages)
		summary := g.code
		if len(messages) == 1 {
			summary += ": " + messages[0]
		} else if len(messages) > 1 {
			summary = fmt.Sprintf("%s ×%d: %s", g.code, len(messages), strings.Join(messages, "; "))
		}
		sourceRefs := []string{"riskGrade.blockers"}
		switch g.source {
		case deliverySourceL1:
			sourceRefs = append(sourceRefs, "riskGrade.levels.L1.blockers")
		case deliverySourcePreSim, deliverySourceRouting, deliverySourceL2:
			sourceRefs = append(sourceRefs, "riskGrade.levels.L2.blockers")
		case deliverySourceDfm:
			sourceRefs = append(sourceRefs, "riskGrade.levels.L3.blockers", "riskGrade.dfmGate")
		}
		count := len(messages)
		var members []deliveryResidualMember
		if g.code == riskBlockerPresimHighRisk && in.PreSim != nil {
			highFindings := deliveryHighPresimFindings(in.PreSim.Findings)
			if _, detail := deliveryHighPresimBreakdown(highFindings); detail != "" {
				summary += "; " + detail
			}
			if len(highFindings) > 0 {
				count = len(highFindings)
				members = deliveryGroupMembers(highFindings)
				sourceRefs = append(sourceRefs, "preSim.findings")
			}
		}
		add(deliveryResidualRisk{
			Key:        key,
			Source:     g.source,
			Category:   deliveryCategoryBlocker,
			Severity:   deliverySeverityBlocking,
			Count:      count,
			Summary:    summary,
			SourceRefs: sourceRefs,
			Members:    members,
			Suggestion: deliveryBlockerSuggestion(g.code),
			Status:     deliveryStatusOpen,
		})
	}
	if in.Grade.DfmGate.Errors > 0 && !hasRiskBlockerCode(in.Grade.Blockers, riskBlockerDfmErrorFindings) {
		add(deliveryResidualRisk{
			Key:        deliverySourceDfm + ":blocker:" + riskBlockerDfmErrorFindings,
			Source:     deliverySourceDfm,
			Category:   deliveryCategoryBlocker,
			Severity:   deliverySeverityBlocking,
			Count:      in.Grade.DfmGate.Errors,
			Summary:    fmt.Sprintf("%s ×%d: DFM ERROR findings (omitted=%d)", riskBlockerDfmErrorFindings, in.Grade.DfmGate.Errors, in.Grade.DfmGate.Omitted),
			SourceRefs: []string{"riskGrade.dfmGate", "findings"},
			Suggestion: deliveryBlockerSuggestion(riskBlockerDfmErrorFindings),
			Status:     deliveryStatusOpen,
		})
	}
	// Defensive parity for hand-built grades: never let high pre-sim findings
	// disappear just because PRESIM_HIGH_RISK was missing from grade.Blockers.
	highCount := 0
	highDetail := ""
	var highFindings []pcbCheckFinding
	if in.PreSim != nil {
		highFindings = deliveryHighPresimFindings(in.PreSim.Findings)
		highCount, highDetail = deliveryHighPresimBreakdown(highFindings)
	}
	if highCount == 0 && in.Grade.Levels.L2.PreSim.HighRisk > 0 {
		highCount = in.Grade.Levels.L2.PreSim.HighRisk
	}
	if highCount > 0 && !hasRiskBlockerCode(in.Grade.Blockers, riskBlockerPresimHighRisk) {
		summary := fmt.Sprintf("%s: %d high-severity pre-sim finding(s); see preSim.findings", riskBlockerPresimHighRisk, highCount)
		if highDetail != "" {
			summary += "; " + highDetail
		}
		add(deliveryResidualRisk{
			Key:        deliverySourcePreSim + ":blocker:" + riskBlockerPresimHighRisk,
			Source:     deliverySourcePreSim,
			Category:   deliveryCategoryBlocker,
			Severity:   deliverySeverityBlocking,
			Count:      highCount,
			Summary:    summary,
			SourceRefs: []string{"preSim.findings", "riskGrade.levels.L2.preSim"},
			Members:    deliveryGroupMembers(highFindings),
			Suggestion: deliveryBlockerSuggestion(riskBlockerPresimHighRisk),
			Status:     deliveryStatusOpen,
		})
	}

	// 2. Routing evidence gap; routing fail/incomplete is covered by blockers.
	if in.Grade.Levels.L2.Routing == "not_provided" {
		add(deliveryResidualRisk{
			Key:        deliveryRoutingGapKey,
			Source:     deliverySourceRouting,
			Category:   deliveryCategoryCoverageGap,
			Severity:   deliverySeverityMedium,
			Count:      1,
			Summary:    deliveryRoutingGapDetail,
			SourceRefs: []string{"riskGrade.levels.L2.routing"},
			Suggestion: "有独立布线检查结果时，追加同目标 --routing-evidence routing.json 后重新终检",
			Status:     deliveryStatusOpen,
		})
	}

	// 3. Pre-simulation medium/low findings; high is covered by PRESIM_HIGH_RISK.
	if in.PreSim != nil {
		type group struct {
			typ, severity string
			findings      []pcbCheckFinding
		}
		groups := map[string]*group{}
		for _, f := range in.PreSim.Findings {
			if f.Severity != "medium" && f.Severity != "low" {
				continue
			}
			typ := strings.TrimSpace(f.Type)
			if typ == "" {
				typ = "unknown"
			}
			key := deliverySourcePreSim + ":" + typ + ":" + f.Severity
			g := groups[key]
			if g == nil {
				g = &group{typ: typ, severity: f.Severity}
				groups[key] = g
			}
			g.findings = append(g.findings, f)
		}
		for key, g := range groups {
			conf := deliveryFindingsConfidence(g.findings)
			sourceRefs := []string{"preSim.findings", "riskGrade.levels.L2.preSim"}
			if conf != "" {
				sourceRefs = append(sourceRefs, "preSim.summary."+conf+"Confidence")
			}
			add(deliveryResidualRisk{
				Key:        key,
				Source:     deliverySourcePreSim,
				Category:   deliveryCategoryFinding,
				Severity:   g.severity,
				Confidence: conf,
				Count:      len(g.findings),
				Summary:    deliveryGroupSummary(g.typ, len(g.findings), g.findings),
				SourceRefs: sourceRefs,
				Members:    deliveryGroupMembers(g.findings),
				Suggestion: deliveryFirstSuggestion(g.findings),
				Status:     deliveryStatusOpen,
			})
		}
	}

	// 4. DFM WARN/INFO findings; ERROR is covered by DFM_ERROR_FINDINGS.
	{
		type group struct {
			level, typ string
			findings   []pcbCheckFinding
		}
		groups := map[string]*group{}
		for _, f := range in.Findings {
			if f.Level != "WARN" && f.Level != "INFO" {
				continue
			}
			typ := strings.TrimSpace(f.Type)
			if typ == "" {
				typ = "unknown"
			}
			key := deliverySourceDfm + ":" + f.Level + ":" + typ
			g := groups[key]
			if g == nil {
				g = &group{level: f.Level, typ: typ}
				groups[key] = g
			}
			g.findings = append(g.findings, f)
		}
		for key, g := range groups {
			severity := deliverySeverityInfo
			counter := "summary.infos"
			if g.level == "WARN" {
				severity = deliverySeverityMedium
				counter = "summary.warnings"
			}
			add(deliveryResidualRisk{
				Key:        key,
				Source:     deliverySourceDfm,
				Category:   deliveryCategoryFinding,
				Severity:   severity,
				Confidence: deliveryFindingsConfidence(g.findings),
				Count:      len(g.findings),
				Summary:    deliveryGroupSummary(g.level+" "+g.typ, len(g.findings), g.findings),
				SourceRefs: []string{"findings", counter, "riskGrade.dfmGate"},
				Members:    deliveryGroupMembers(g.findings),
				Suggestion: deliveryFirstSuggestion(g.findings),
				Status:     deliveryStatusOpen,
			})
		}
	}

	// 5. Dynamic limitations / coverage gaps that are not already described by
	// a blocker message. Static preSim.scope stays out of the list.
	seenLimitations := map[string]bool{}
	addLimitations := func(source, evidenceField string, lims []string) {
		idx := 0
		for _, raw := range lims {
			lim := strings.TrimSpace(raw)
			if lim == "" || seenLimitations[lim] {
				continue
			}
			seenLimitations[lim] = true
			if deliveryLimitationCoveredByBlocker(lim, in.Grade.Blockers) {
				continue
			}
			idx++
			add(deliveryResidualRisk{
				Key:        fmt.Sprintf("%s:limitation:%03d", source, idx),
				Source:     source,
				Category:   deliveryCategoryCoverageGap,
				Severity:   deliverySeverityLow,
				Count:      1,
				Summary:    lim,
				SourceRefs: []string{evidenceField},
				Suggestion: "复核该限制对本次交付结论的影响；补齐输入后重新终检",
				Status:     deliveryStatusOpen,
			})
		}
	}
	if in.PreSim != nil {
		addLimitations(deliverySourcePreSim, "preSim.limitations", in.PreSim.Limitations)
	}
	addLimitations(deliverySourceDfm, "limitations", in.Limitations)

	// 6. Mandatory boundary item, always present and sorted last.
	add(deliveryResidualRisk{
		Key:        deliveryBoundaryKey,
		Source:     deliverySourceBoundary,
		Category:   deliveryCategoryBoundary,
		Severity:   deliverySeverityInfo,
		Count:      1,
		Summary:    pcbRiskDisclaimer,
		SourceRefs: []string{"riskGrade.levels.L3.disclaimer"},
		Suggestion: "打样前按需补充 SI/PI、热分析与实物验证；本交付结论不替代这些验证",
		Status:     deliveryStatusOpen,
	})

	out := make([]deliveryResidualRisk, 0, len(risks))
	for _, r := range risks {
		out = append(out, r)
	}
	sort.SliceStable(out, func(i, j int) bool {
		bi := out[i].Category == deliveryCategoryBoundary
		bj := out[j].Category == deliveryCategoryBoundary
		if bi != bj {
			return !bi
		}
		ri, rj := deliverySeverityRank(out[i].Severity), deliverySeverityRank(out[j].Severity)
		if ri != rj {
			return ri > rj
		}
		if out[i].Key != out[j].Key {
			return out[i].Key < out[j].Key
		}
		return out[i].Summary < out[j].Summary
	})
	rep.ResidualRisks = out
	return rep
}

func deliveryConfidenceText(c deliveryConfidenceReport) string {
	level := strings.ToUpper(c.Level)
	if c.Reason == "" {
		return level
	}
	return level + " — " + c.Reason
}

func renderDeliveryBlock(d *deliveryReport, w io.Writer) {
	if d == nil {
		return
	}
	fmt.Fprintf(w, "Delivery confidence: %s\n", deliveryConfidenceText(d.Confidence))
	fmt.Fprintf(w, "Residual risks (%d):\n", len(d.ResidualRisks))
	for _, r := range d.ResidualRisks {
		meta := r.Source + "/" + r.Category
		if r.Confidence != "" {
			meta += " confidence=" + r.Confidence
		}
		fmt.Fprintf(w, "  - [%s] %s %s ×%d: %s\n", strings.ToUpper(r.Severity), meta, r.Key, r.Count, r.Summary)
		if len(r.Members) > 1 {
			fmt.Fprintln(w, "    members:")
			for _, m := range r.Members {
				fmt.Fprintf(w, "      - %s\n", m.Summary)
			}
		}
		// Keep text output concise: generic coverage-gap/boundary suggestions
		// stay in JSON; actionable blocker/finding suggestions render here.
		if r.Suggestion != "" && (r.Category == deliveryCategoryBlocker || r.Category == deliveryCategoryFinding) {
			fmt.Fprintf(w, "    suggestion: %s\n", r.Suggestion)
		}
	}
}
