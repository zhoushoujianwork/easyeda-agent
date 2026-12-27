// Package schnetaudit implements cross-page schematic net auditing:
// single-component / dangling net detection, short-symbol net equivalence,
// and power-net identification with pass-through propagation across 2-pin
// inductors, ferrite beads, milliohm/zero-ohm shunt resistors, and short symbols.
//
// Algorithm ideas referenced from open-source extensions
// easyeda/eext-signal-absence-detection (MulanPSL-2.0/Apache-2.0) and
// easyeda/eext-power-net-highlighter (Apache-2.0).
package schnetaudit

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Options configures a schematic net audit run.
type Options struct {
	// MinComponents is the minimum distinct effective (non-short) components
	// required on a named non-power net before it is flagged as single-component.
	// Default: 2 (i.e. <=1 component triggers single-component-net).
	MinComponents int

	// PowerNetPatterns are glob-style (* and ?) case-insensitive patterns
	// identifying power/ground nets. If nil, DefaultPowerNetPatterns is used.
	PowerNetPatterns []string

	// PowerPinPatterns are glob-style patterns matched against "REF.PIN" and
	// "REF.PINNAME" (e.g. "*.lx", "*.sw", "*.vout*"). If nil, DefaultPowerPinPatterns is used.
	PowerPinPatterns []string

	// PropagatePower enables fixed-point power propagation across 2-pin L/FB
	// inductors/beads, low-ohm shunt resistors (< MaxShuntOhm), and short symbols.
	PropagatePower bool

	// MergeShortSymbols merges nets bridged by 2-pin short/net-tie symbols into
	// one electrical group and excludes short symbols from effective component count.
	MergeShortSymbols bool

	// PassThroughPrefixes are exact alphabetical designator prefixes treated as
	// inductors/beads for power propagation (default: ["L", "FB"]).
	// Exact prefix matching prevents LED1 / LS1 from matching "L".
	PassThroughPrefixes []string

	// MaxShuntOhm is the strict upper resistance threshold in Ohms below which a
	// 2-pin resistor (prefix "R") propagates power (default: 1.0 Ohm).
	MaxShuntOhm float64

	// Strict promotes advisory/single-component warnings into failure verdict.
	Strict bool
}

// DefaultOptions returns the recommended schematic audit defaults.
func DefaultOptions() Options {
	return Options{
		MinComponents:       2,
		PowerNetPatterns:    append([]string(nil), DefaultPowerNetPatterns...),
		PowerPinPatterns:    append([]string(nil), DefaultPowerPinPatterns...),
		PropagatePower:      true,
		MergeShortSymbols:   true,
		PassThroughPrefixes: []string{"L", "FB"},
		MaxShuntOhm:         1.0,
	}
}

// DefaultPowerNetPatterns lists standard power/ground net glob patterns.
var DefaultPowerNetPatterns = []string{
	"*gnd*", "*vss*", "*earth*", "*agnd*", "*dgnd*", "*pgnd*",
	"vcc*", "*_vcc*", "*vdd*", "*vee*", "+*", "-*",
	"*vbat*", "*vbus*", "*vsys*", "*vref*", "*avdd*", "*dvdd*",
	"3v3*", "5v*", "12v*", "24v*", "1v8*", "2v5*", "3.3v*",
}

// DefaultPowerPinPatterns lists standard switching/regulator output pin globs.
var DefaultPowerPinPatterns = []string{
	"*.lx", "*.ph", "*.sw", "*.vout*", "*.vbus*",
}

// Document is the layout-independent schematic input consumed by Audit.
type Document struct {
	ProjectID   string       `json:"projectId,omitempty"`
	DocumentID  string       `json:"documentId,omitempty"`
	Components  []Component  `json:"components"`
	Nets        []Net        `json:"nets"`
	Connections []Connection `json:"connections"`
}

// Component represents one schematic part (possibly spanning multiple sub-parts/pages).
type Component struct {
	ID       string `json:"id"`
	Ref      string `json:"ref"`
	Name     string `json:"name,omitempty"`
	Value    string `json:"value,omitempty"`
	Role     string `json:"role,omitempty"`
	PageName string `json:"pageName,omitempty"`
	IsShort  bool   `json:"isShort,omitempty"`
	Pins     []Pin  `json:"pins"`
}

// Pin represents one component pin.
type Pin struct {
	Number      string `json:"number"`
	Name        string `json:"name,omitempty"`
	Type        string `json:"type,omitempty"`
	NoConnected bool   `json:"noConnected,omitempty"`
}

// Net represents one schematic net.
type Net struct {
	ID    string `json:"id"`
	Name  string `json:"name,omitempty"`
	Scope string `json:"scope,omitempty"`
	Role  string `json:"role,omitempty"` // power | ground | signal | ...
}

// Connection binds one component pin to one net.
type Connection struct {
	ComponentID string `json:"componentId"`
	PinNumber   string `json:"pinNumber"`
	NetID       string `json:"netId"`
}

// Finding represents one audit issue discovered across the schematic.
type Finding struct {
	Code       string   `json:"code"`     // single-component-net | unreferenced-power-net | single-pin-net | dangling-pin
	Severity   string   `json:"severity"` // error | warn
	Net        string   `json:"net,omitempty"`
	MergedNets []string `json:"mergedNets,omitempty"`
	Components []string `json:"components,omitempty"`
	Pins       []string `json:"pins,omitempty"`
	Pages      []string `json:"pages,omitempty"`
	Message    string   `json:"message"`
}

// PowerNetInfo describes one recognized power net and its provenance.
type PowerNetInfo struct {
	Net            string   `json:"net"`
	MergedNets     []string `json:"mergedNets,omitempty"`
	Source         string   `json:"source"` // net-role | net-rule | pin-rule | propagated
	MatchedRule    string   `json:"matchedRule,omitempty"`
	ViaComponents  []string `json:"viaComponents,omitempty"` // propagation chain
	OriginNet      string   `json:"originNet,omitempty"`
	ComponentCount int      `json:"componentCount"`
	PinCount       int      `json:"pinCount"`
}

// Summary aggregates audit counts.
type Summary struct {
	Components            int `json:"components"`
	EffectiveComponents   int `json:"effectiveComponents"`
	ShortSymbols          int `json:"shortSymbols"`
	Nets                  int `json:"nets"`
	MergedNetGroups       int `json:"mergedNetGroups"`
	PowerNets             int `json:"powerNets"`
	PropagatedPowerNets   int `json:"propagatedPowerNets"`
	SingleComponentNets   int `json:"singleComponentNets"`
	UnreferencedPowerNets int `json:"unreferencedPowerNets"`
	SinglePinNets         int `json:"singlePinNets"`
	DanglingPins          int `json:"danglingPins"`
	Errors                int `json:"errors"`
	Warnings              int `json:"warnings"`
}

// Report is the full cross-page net audit output.
type Report struct {
	Verdict    string         `json:"verdict"` // pass | warn | fail
	OK         bool           `json:"ok"`
	ProjectID  string         `json:"projectId,omitempty"`
	DocumentID string         `json:"documentId,omitempty"`
	Pages      []string       `json:"pages,omitempty"`
	Summary    Summary        `json:"summary"`
	Findings   []Finding      `json:"findings"`
	PowerNets  []PowerNetInfo `json:"powerNets"`
}

type pinEndpoint struct {
	compID   string
	ref      string
	pinNum   string
	pinName  string
	pageName string
	isShort  bool
}

// Audit executes cross-page single-connection detection and power-net propagation.
func Audit(doc Document, opt Options) Report {
	if opt.MinComponents <= 0 {
		opt.MinComponents = 2
	}
	if opt.PowerNetPatterns == nil {
		opt.PowerNetPatterns = DefaultPowerNetPatterns
	}
	if opt.PowerPinPatterns == nil {
		opt.PowerPinPatterns = DefaultPowerPinPatterns
	}
	if len(opt.PassThroughPrefixes) == 0 {
		opt.PassThroughPrefixes = []string{"L", "FB"}
	}
	if opt.MaxShuntOhm <= 0 {
		opt.MaxShuntOhm = 1.0
	}

	compByID := make(map[string]Component, len(doc.Components))
	shortByID := make(map[string]bool, len(doc.Components))
	pageSet := map[string]bool{}
	shortCount := 0
	for _, c := range doc.Components {
		compByID[c.ID] = c
		isShort := c.IsShort || isShortSymbol(c)
		shortByID[c.ID] = isShort
		if isShort {
			shortCount++
		}
		if strings.TrimSpace(c.PageName) != "" {
			pageSet[strings.TrimSpace(c.PageName)] = true
		}
	}

	netNameByID := make(map[string]string, len(doc.Nets))
	netRoleByName := map[string]string{}
	for _, n := range doc.Nets {
		name := canonicalNetName(n)
		netNameByID[n.ID] = name
		if n.Role != "" && netRoleByName[name] == "" {
			netRoleByName[name] = strings.ToLower(strings.TrimSpace(n.Role))
		}
	}

	// Build pin-connection lookup and group endpoints by canonical net name (cross-page merge).
	pinNet := map[[2]string]string{}
	netEndpoints := map[string][]pinEndpoint{}
	compNets := map[string]map[string]bool{}
	allNetNamesSet := map[string]bool{}
	for _, n := range doc.Nets {
		allNetNamesSet[canonicalNetName(n)] = true
	}

	for _, conn := range doc.Connections {
		comp, ok := compByID[conn.ComponentID]
		if !ok {
			continue
		}
		netName, ok := netNameByID[conn.NetID]
		if !ok {
			netName = strings.TrimSpace(conn.NetID)
		}
		if netName == "" {
			continue
		}
		allNetNamesSet[netName] = true
		pinNet[[2]string{conn.ComponentID, conn.PinNumber}] = netName
		var pinName string
		for _, p := range comp.Pins {
			if p.Number == conn.PinNumber {
				pinName = p.Name
				break
			}
		}
		netEndpoints[netName] = append(netEndpoints[netName], pinEndpoint{
			compID:   comp.ID,
			ref:      comp.Ref,
			pinNum:   conn.PinNumber,
			pinName:  pinName,
			pageName: comp.PageName,
			isShort:  shortByID[comp.ID],
		})
		if compNets[comp.ID] == nil {
			compNets[comp.ID] = map[string]bool{}
		}
		compNets[comp.ID][netName] = true
	}

	allNetNames := sortedKeys(allNetNamesSet)

	// Union-find across nets bridged by 2-pin short symbols.
	parent := make(map[string]string, len(allNetNames))
	for _, n := range allNetNames {
		parent[n] = n
	}
	var find func(string) string
	find = func(x string) string {
		for parent[x] != x {
			parent[x] = parent[parent[x]]
			x = parent[x]
		}
		return x
	}
	union := func(a, b string) {
		ra, rb := find(a), find(b)
		if ra == rb {
			return
		}
		if ra < rb {
			parent[rb] = ra
		} else {
			parent[ra] = rb
		}
	}

	if opt.MergeShortSymbols {
		for _, c := range doc.Components {
			if !shortByID[c.ID] {
				continue
			}
			nets := sortedKeys(compNets[c.ID])
			for i := 1; i < len(nets); i++ {
				union(nets[0], nets[i])
			}
		}
	}

	// Build merged net groups.
	type netGroup struct {
		root       string
		nets       []string
		endpoints  []pinEndpoint
		effComps   []string
		effCompSet map[string]bool
		pages      []string
	}
	groupMap := map[string]*netGroup{}
	for _, n := range allNetNames {
		r := find(n)
		g := groupMap[r]
		if g == nil {
			g = &netGroup{root: r, effCompSet: map[string]bool{}}
			groupMap[r] = g
		}
		g.nets = append(g.nets, n)
		g.endpoints = append(g.endpoints, netEndpoints[n]...)
	}
	groupRoots := make([]string, 0, len(groupMap))
	for r, g := range groupMap {
		sort.Strings(g.nets)
		pages := map[string]bool{}
		for _, ep := range g.endpoints {
			if !ep.isShort {
				g.effCompSet[ep.ref] = true
			}
			if strings.TrimSpace(ep.pageName) != "" {
				pages[strings.TrimSpace(ep.pageName)] = true
			}
		}
		g.effComps = sortedKeys(g.effCompSet)
		g.pages = sortedKeys(pages)
		groupRoots = append(groupRoots, r)
	}
	sort.Strings(groupRoots)

	// ── Power-net identification (channel 1: net role/name + pin rules) ──────
	type powerOrigin struct {
		source        string
		rule          string
		originNet     string
		viaComponents []string
	}
	powerByRoot := map[string]powerOrigin{}

	for _, r := range groupRoots {
		g := groupMap[r]
		// 1a. Explicit net role from Connectivity IR
		for _, n := range g.nets {
			role := netRoleByName[n]
			if role == "power" || role == "ground" || role == "gnd" {
				powerByRoot[r] = powerOrigin{source: "net-role", rule: role, originNet: n}
				break
			}
		}
		if _, ok := powerByRoot[r]; ok {
			continue
		}
		// 1b. Net name glob rules
		matched := false
		for _, n := range g.nets {
			if rule, ok := matchAnyGlob(n, opt.PowerNetPatterns); ok {
				powerByRoot[r] = powerOrigin{source: "net-rule", rule: rule, originNet: n}
				matched = true
				break
			}
		}
		if matched {
			continue
		}
		// 1c. Pin glob rules (REF.PINNUM or REF.PINNAME)
		for _, ep := range g.endpoints {
			candidates := []string{ep.ref + "." + ep.pinNum}
			if ep.pinName != "" {
				candidates = append(candidates, ep.ref+"."+ep.pinName)
			}
			for _, cand := range candidates {
				if rule, ok := matchAnyGlob(cand, opt.PowerPinPatterns); ok {
					powerByRoot[r] = powerOrigin{source: "pin-rule", rule: rule, originNet: g.nets[0]}
					matched = true
					break
				}
			}
			if matched {
				break
			}
		}
	}

	// ── Channel 2: Fixed-point power propagation across 2-pin L/FB & shunt R ─
	if opt.PropagatePower {
		type bridgeEdge struct {
			ref    string
			reason string
			rootA  string
			rootB  string
		}
		var edges []bridgeEdge
		for _, c := range doc.Components {
			if shortByID[c.ID] {
				continue // already unioned if MergeShortSymbols
			}
			if len(c.Pins) != 2 {
				continue
			}
			nets := sortedKeys(compNets[c.ID])
			if len(nets) != 2 {
				continue
			}
			ra, rb := find(nets[0]), find(nets[1])
			if ra == rb {
				continue
			}
			okPass, reason := isPowerPassThrough(c, opt.PassThroughPrefixes, opt.MaxShuntOhm)
			if !okPass {
				continue
			}
			edges = append(edges, bridgeEdge{ref: c.Ref, reason: reason, rootA: ra, rootB: rb})
		}
		sort.Slice(edges, func(i, j int) bool { return edges[i].ref < edges[j].ref })

		for changed := true; changed; {
			changed = false
			for _, e := range edges {
				pa, hasA := powerByRoot[e.rootA]
				pb, hasB := powerByRoot[e.rootB]
				if hasA && !hasB {
					via := append(append([]string(nil), pa.viaComponents...), fmt.Sprintf("%s(%s)", e.ref, e.reason))
					powerByRoot[e.rootB] = powerOrigin{
						source:        "propagated",
						rule:          e.reason,
						originNet:     pa.originNet,
						viaComponents: via,
					}
					changed = true
				} else if hasB && !hasA {
					via := append(append([]string(nil), pb.viaComponents...), fmt.Sprintf("%s(%s)", e.ref, e.reason))
					powerByRoot[e.rootA] = powerOrigin{
						source:        "propagated",
						rule:          e.reason,
						originNet:     pb.originNet,
						viaComponents: via,
					}
					changed = true
				}
			}
		}
	}

	// ── Findings evaluation ──────────────────────────────────────────────────
	rep := Report{
		ProjectID:  doc.ProjectID,
		DocumentID: doc.DocumentID,
		Pages:      sortedKeys(pageSet),
		Findings:   []Finding{},
		PowerNets:  []PowerNetInfo{},
	}
	rep.Summary.Components = len(doc.Components)
	rep.Summary.ShortSymbols = shortCount
	rep.Summary.EffectiveComponents = len(doc.Components) - shortCount
	rep.Summary.Nets = len(allNetNames)
	rep.Summary.MergedNetGroups = len(groupRoots)

	// Record power net inventory
	for _, r := range groupRoots {
		po, ok := powerByRoot[r]
		if !ok {
			continue
		}
		g := groupMap[r]
		info := PowerNetInfo{
			Net:            g.nets[0],
			Source:         po.source,
			MatchedRule:    po.rule,
			ViaComponents:  po.viaComponents,
			OriginNet:      po.originNet,
			ComponentCount: len(g.effComps),
			PinCount:       len(g.endpoints),
		}
		if len(g.nets) > 1 {
			info.MergedNets = g.nets
		}
		rep.PowerNets = append(rep.PowerNets, info)
		rep.Summary.PowerNets++
		if po.source == "propagated" {
			rep.Summary.PropagatedPowerNets++
		}
	}

	// Check each merged net group for single-component / single-pin / unreferenced power name
	for _, r := range groupRoots {
		g := groupMap[r]
		if len(g.endpoints) == 0 {
			continue
		}
		pinLabels := make([]string, 0, len(g.endpoints))
		for _, ep := range g.endpoints {
			if ep.isShort {
				continue
			}
			label := ep.ref + "." + ep.pinNum
			if ep.pinName != "" {
				label += "(" + ep.pinName + ")"
			}
			pinLabels = append(pinLabels, label)
		}
		sort.Strings(pinLabels)
		effPinCount := len(pinLabels)
		effCompCount := len(g.effComps)
		_, isPower := powerByRoot[r]

		var merged []string
		if len(g.nets) > 1 {
			merged = g.nets
		}
		primaryName := g.nets[0]

		// Unreferenced / typo power net: matches a power pattern/role, yet only touches 1 pin (or 0-1 effective component with only 1 endpoint).
		// Classic bug: writing "MCU_3V3123" or "+3.3V" when the rest of the schematic uses "3V3".
		if isPower {
			if effCompCount <= 1 && effPinCount <= 1 {
				rep.Findings = append(rep.Findings, Finding{
					Code:       "unreferenced-power-net",
					Severity:   "error",
					Net:        primaryName,
					MergedNets: merged,
					Components: g.effComps,
					Pins:       pinLabels,
					Pages:      g.pages,
					Message:    fmt.Sprintf("电源网络 %q 跨页仅有 %d 个有效引脚 (%s)，疑似网络名拼写错误或无电源供给端", primaryName, effPinCount, strings.Join(pinLabels, ", ")),
				})
				rep.Summary.UnreferencedPowerNets++
			}
			continue
		}

		// Single-pin non-power net (strictly 1 non-short pin across all pages).
		if effPinCount == 1 {
			rep.Findings = append(rep.Findings, Finding{
				Code:       "single-pin-net",
				Severity:   "warn",
				Net:        primaryName,
				MergedNets: merged,
				Components: g.effComps,
				Pins:       pinLabels,
				Pages:      g.pages,
				Message:    fmt.Sprintf("网络 %q 跨页仅连接单个引脚 %s，无对端连接", primaryName, strings.Join(pinLabels, ", ")),
			})
			rep.Summary.SinglePinNets++
			continue
		}

		// Multi-pin net whose pins all belong to <= MinComponents-1 component(s) (e.g. only self-looped on 1 IC).
		if effCompCount < opt.MinComponents {
			rep.Findings = append(rep.Findings, Finding{
				Code:       "single-component-net",
				Severity:   "warn",
				Net:        primaryName,
				MergedNets: merged,
				Components: g.effComps,
				Pins:       pinLabels,
				Pages:      g.pages,
				Message:    fmt.Sprintf("网络 %q 跨页仅连接 %d 个有效器件 (%s)，低于阈值 %d", primaryName, effCompCount, strings.Join(g.effComps, ", "), opt.MinComponents),
			})
			rep.Summary.SingleComponentNets++
		}
	}

	// Check dangling pins (unconnected and not explicitly marked NC)
	for _, c := range doc.Components {
		if shortByID[c.ID] {
			continue
		}
		for _, p := range c.Pins {
			if p.NoConnected {
				continue
			}
			if _, connected := pinNet[[2]string{c.ID, p.Number}]; connected {
				continue
			}
			pinLabel := c.Ref + "." + p.Number
			if p.Name != "" {
				pinLabel += "(" + p.Name + ")"
			}
			var pages []string
			if strings.TrimSpace(c.PageName) != "" {
				pages = []string{strings.TrimSpace(c.PageName)}
			}
			rep.Findings = append(rep.Findings, Finding{
				Code:       "dangling-pin",
				Severity:   "warn",
				Components: []string{c.Ref},
				Pins:       []string{pinLabel},
				Pages:      pages,
				Message:    fmt.Sprintf("引脚 %s 未连接任何网络且未标注 NC", pinLabel),
			})
			rep.Summary.DanglingPins++
		}
	}

	sort.Slice(rep.Findings, func(i, j int) bool {
		if rep.Findings[i].Severity != rep.Findings[j].Severity {
			return rep.Findings[i].Severity < rep.Findings[j].Severity // "error" before "warn"
		}
		if rep.Findings[i].Code != rep.Findings[j].Code {
			return rep.Findings[i].Code < rep.Findings[j].Code
		}
		if rep.Findings[i].Net != rep.Findings[j].Net {
			return rep.Findings[i].Net < rep.Findings[j].Net
		}
		return strings.Join(rep.Findings[i].Pins, ",") < strings.Join(rep.Findings[j].Pins, ",")
	})

	for _, f := range rep.Findings {
		if f.Severity == "error" {
			rep.Summary.Errors++
		} else {
			rep.Summary.Warnings++
		}
	}

	switch {
	case rep.Summary.Errors > 0:
		rep.Verdict = "fail"
		rep.OK = false
	case opt.Strict && rep.Summary.Warnings > 0:
		rep.Verdict = "fail"
		rep.OK = false
	case rep.Summary.Warnings > 0:
		rep.Verdict = "warn"
		rep.OK = true
	default:
		rep.Verdict = "pass"
		rep.OK = true
	}

	return rep
}

func canonicalNetName(n Net) string {
	if s := strings.TrimSpace(n.Name); s != "" {
		return s
	}
	return strings.TrimSpace(n.ID)
}

func isShortSymbol(c Component) bool {
	if len(c.Pins) != 2 {
		return false
	}
	role := strings.ToLower(strings.TrimSpace(c.Role))
	if role == "short" || role == "short_symbol" || role == "net_tie" || role == "nettie" {
		return true
	}
	name := strings.ToLower(strings.TrimSpace(c.Name + " " + c.Value))
	if strings.Contains(name, "short_symbol") || strings.Contains(name, "net_tie") ||
		strings.Contains(name, "nettie") || strings.Contains(name, "短接") {
		return true
	}
	prefix := refAlphaPrefix(c.Ref)
	return prefix == "NT" || prefix == "SH"
}

func isPowerPassThrough(c Component, prefixes []string, maxShuntOhm float64) (bool, string) {
	prefix := refAlphaPrefix(c.Ref)
	for _, want := range prefixes {
		if strings.EqualFold(prefix, strings.TrimSpace(want)) {
			return true, prefix
		}
	}
	if strings.EqualFold(prefix, "R") {
		ohm, ok := ParseResistanceOhm(c.Value)
		if !ok {
			ohm, ok = ParseResistanceOhm(c.Name)
		}
		if ok && ohm >= 0 && ohm < maxShuntOhm {
			return true, fmt.Sprintf("%.4gΩ", ohm)
		}
	}
	return false, ""
}

// refAlphaPrefix returns the leading ASCII letters of a designator (e.g. "FB12" -> "FB", "LED1" -> "LED").
func refAlphaPrefix(ref string) string {
	s := strings.TrimSpace(strings.ToUpper(ref))
	i := 0
	for i < len(s) && s[i] >= 'A' && s[i] <= 'Z' {
		i++
	}
	return s[:i]
}

var (
	reRCodeMilli = regexp.MustCompile(`(?i)^R(\d+)$`)
	reRInfix     = regexp.MustCompile(`(?i)^(\d+)R(\d+)$`)
	reNumUnit    = regexp.MustCompile(`(?i)^(\d+(?:\.\d+)?)\s*(MΩ|MOHM|MR|M|Ω|OHM|R|KΩ|KOHM|K|MEG|MΩ)?$`)
)

// ParseResistanceOhm parses common schematic resistor value strings into Ohms.
// Examples: "0R"->0, "0Ω"->0, "10mR"->0.01, "10mΩ"->0.01, "0.01R"->0.01,
// "R010"->0.01, "R005"->0.005, "0R05"->0.05, "4.7k"->4700, "10kΩ"->10000.
func ParseResistanceOhm(raw string) (float64, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, false
	}
	// Take first token if value includes tolerance/package like "10mR 1% 1206"
	if fields := strings.Fields(s); len(fields) > 0 {
		s = fields[0]
	}
	s = strings.ReplaceAll(s, "ω", "Ω")
	s = strings.TrimRight(s, ",;")

	// Case 1: "R010" => 0.010 Ohm, "R005" => 0.005 Ohm
	if m := reRCodeMilli.FindStringSubmatch(s); m != nil {
		v, err := strconv.ParseFloat("0."+m[1], 64)
		if err == nil {
			return v, true
		}
	}
	// Case 2: "0R05" => 0.05 Ohm, "4R7" => 4.7 Ohm
	if m := reRInfix.FindStringSubmatch(s); m != nil {
		v, err := strconv.ParseFloat(m[1]+"."+m[2], 64)
		if err == nil {
			return v, true
		}
	}
	// Case 3: explicit milliohm vs Megaohm distinction before lowercasing!
	// Lowercase 'm' in resistor notation means milli-ohm ("10m", "10mR", "10mΩ", "10mohm"),
	// whereas uppercase 'M' alone ("1M", "1MΩ", "1MR") means Mega-ohm.
	if idx := strings.IndexAny(s, "0123456789"); idx == 0 {
		numEnd := 0
		seenDot := false
		for numEnd < len(s) {
			ch := s[numEnd]
			if ch >= '0' && ch <= '9' {
				numEnd++
			} else if ch == '.' && !seenDot {
				seenDot = true
				numEnd++
			} else {
				break
			}
		}
		val, err := strconv.ParseFloat(s[:numEnd], 64)
		if err != nil || math.IsNaN(val) || math.IsInf(val, 0) {
			return 0, false
		}
		unit := strings.TrimSpace(s[numEnd:])
		switch unit {
		case "", "R", "r", "Ω", "ohm", "OHM", "Ohm":
			return val, true
		case "m", "mR", "mr", "mΩ", "mohm", "mOhm", "mOHM":
			return val * 1e-3, true
		case "u", "uR", "uΩ", "µΩ", "μΩ":
			return val * 1e-6, true
		case "k", "K", "kR", "KR", "kΩ", "KΩ", "kohm", "KOHM", "kOhm":
			return val * 1e3, true
		case "M", "MR", "MΩ", "Mohm", "MOHM", "Meg", "MEG", "meg":
			return val * 1e6, true
		}
	}
	return 0, false
}

// matchAnyGlob performs case-insensitive glob matching (* and ?).
func matchAnyGlob(value string, patterns []string) (string, bool) {
	v := strings.ToLower(strings.TrimSpace(value))
	if v == "" {
		return "", false
	}
	for _, pat := range patterns {
		p := strings.ToLower(strings.TrimSpace(pat))
		if p == "" {
			continue
		}
		if globMatch(p, v) {
			return pat, true
		}
	}
	return "", false
}

func globMatch(pattern, s string) bool {
	pi, si := 0, 0
	starIdx, matchIdx := -1, 0
	for si < len(s) {
		if pi < len(pattern) && (pattern[pi] == '?' || pattern[pi] == s[si]) {
			pi++
			si++
		} else if pi < len(pattern) && pattern[pi] == '*' {
			starIdx = pi
			matchIdx = si
			pi++
		} else if starIdx != -1 {
			pi = starIdx + 1
			matchIdx++
			si = matchIdx
		} else {
			return false
		}
	}
	for pi < len(pattern) && pattern[pi] == '*' {
		pi++
	}
	return pi == len(pattern)
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
