package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting"
)

// PCB identities and units belong to the host adapter, not the search package.
type pcbRouteRequest struct {
	SchemaVersion int     `json:"schemaVersion"`
	Units         string  `json:"units"`
	Net           string  `json:"net"`
	Layer         int     `json:"layer"`
	WidthMil      float64 `json:"widthMil"`
	From          string  `json:"from"`
	To            string  `json:"to"`
	StepMil       float64 `json:"stepMil"`
	MaxDetourMil  float64 `json:"maxDetourMil"`
	MaxStates     int     `json:"maxStates"`
	// IgnorePoured treats materialized poured copper as rebuildable: a pour
	// re-floods around new tracks when rebuilt, so it is not an obstacle here.
	// The caller must rebuild every pour and run native DRC after applying.
	IgnorePoured bool `json:"ignorePoured,omitempty"`
	// MaxVias > 0 lets the route change between TOP and BOTTOM through up to
	// that many new through vias of the measured via rule; Layer is then the
	// layer tried first. 0 keeps the single-layer, zero-via contract.
	MaxVias int `json:"maxVias,omitempty"`
}

// UnmarshalJSON accepts layer as 1/2 or the names agents naturally write
// ("TOP", "BOTTOM", "1", "2"); unknown fields stay an error, as before.
func (r *pcbRouteRequest) UnmarshalJSON(raw []byte) error {
	type plain pcbRouteRequest
	var aux struct {
		plain
		Layer json.RawMessage `json:"layer"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&aux); err != nil {
		return err
	}
	*r = pcbRouteRequest(aux.plain)
	r.Layer = 0
	if len(aux.Layer) == 0 || string(aux.Layer) == "null" {
		return nil
	}
	var n int
	if err := json.Unmarshal(aux.Layer, &n); err == nil {
		r.Layer = n
		return nil
	}
	var name string
	if err := json.Unmarshal(aux.Layer, &name); err != nil {
		return fmt.Errorf("layer must be 1, 2, \"TOP\" or \"BOTTOM\"")
	}
	switch strings.ToUpper(strings.TrimSpace(name)) {
	case "1", "TOP", "TOPLAYER", "TOP_LAYER", "F.CU":
		r.Layer = 1
	case "2", "BOTTOM", "BOTTOMLAYER", "BOTTOM_LAYER", "B.CU":
		r.Layer = 2
	default:
		return fmt.Errorf("layer %q must be 1, 2, \"TOP\" or \"BOTTOM\"", name)
	}
	return nil
}

// pcbRouteIgnorePouredLimitation is reported whenever IgnorePoured is set.
const pcbRouteIgnorePouredLimitation = "poured copper was ignored (ignorePoured): rebuild every pour after applying and confirm with native DRC; the old pour fill would otherwise short the new track"

type pcbRouteCandidate struct {
	Net      string       `json:"net"`
	Layer    int          `json:"layer"`
	WidthMil float64      `json:"widthMil"`
	Points   [][2]float64 `json:"points,omitempty"`
	// Legs and Vias replace Points for a layered (maxVias > 0) request: write
	// each leg as tracks on its layer and each via at its center.
	Legs []pcbrouting.LayerLeg `json:"legs,omitempty"`
	Vias []pcbRouteVia         `json:"vias,omitempty"`
}

type pcbRouteVia struct {
	X           float64 `json:"x"`
	Y           float64 `json:"y"`
	DiameterMil float64 `json:"diameterMil"`
	DrillMil    float64 `json:"drillMil"`
}

type pcbRouteReport struct {
	SchemaVersion int                     `json:"schemaVersion"`
	Status        string                  `json:"status"`
	BoardSHA256   string                  `json:"boardSha256"`
	RequestSHA256 string                  `json:"requestSha256"`
	PlanSHA256    string                  `json:"planSha256,omitempty"`
	Preview       string                  `json:"preview"`
	Candidate     *pcbRouteCandidate      `json:"candidate,omitempty"`
	Search        *pcbrouting.Result      `json:"search,omitempty"`
	LayerSearch   *pcbrouting.LayerResult `json:"layerSearch,omitempty"`
	LengthMil     float64                 `json:"lengthMil"`
	Bends         int                     `json:"bends"`
	NewVias       int                     `json:"newVias"`
	Reasons       []string                `json:"reasons,omitempty"`
	Limitations   []string                `json:"limitations"`
}

func newPCBRouteReport(board, request []byte) pcbRouteReport {
	return pcbRouteReport{SchemaVersion: 1, Status: "incomplete", BoardSHA256: sha256String(board), RequestSHA256: sha256String(request), Limitations: []string{
		"offline single-layer endpoint-pair proof only; no editor writes or saved-state evidence",
		"no global optimality, whole-board routing, differential-pair, impedance or return-path proof",
		"footprint-internal non-pad primitives are unobservable: " + pcbFootprintNonPadReason,
	}}
}

// pcbRouteIssues lists every independent blocker found before solving, so a
// caller sees each unsupported pad or hole instead of only the first (#309).
type pcbRouteIssues []string

func (e pcbRouteIssues) Error() string { return strings.Join(e, "; ") }

func pcbRouteReasons(err error) []string {
	var issues pcbRouteIssues
	if errors.As(err, &issues) {
		return append([]string(nil), issues...)
	}
	return []string{err.Error()}
}

// pcbRouteGeometryIssues names each pad whose copper or drill cannot be
// measured exactly for a route on net. Same-net plated drills are the route's
// own connection and are exempt from the hole rule.
func pcbRouteGeometryIssues(snap *boardSnapshot, net string) (pcbRouteIssues, []pcbHoleGeometry) {
	var issues pcbRouteIssues
	var holes []pcbHoleGeometry
	needHoleRule := false
	for _, c := range snap.Components {
		for _, p := range c.Pads {
			label := c.Designator + "." + p.Number
			parsed := pcbPadP{X: p.X, Y: p.Y}
			if err := parseNetPathPadShape(map[string]any{"shape": p.Shape, "specialPad": p.SpecialPad, "availability": p.Availability, "captureErrors": p.CaptureErrors}, &parsed, label); err != nil {
				issues = append(issues, fmt.Sprintf("pad %s copper geometry unknown: %v", label, err))
			} else if _, gapErr := pcbExactPadSegmentGap(parsed, [2]float64{p.X, p.Y}, [2]float64{p.X, p.Y}); gapErr != nil {
				reason := parsed.ShapeIssue
				if reason == "" {
					reason = gapErr.Error()
				}
				issues = append(issues, fmt.Sprintf("pad %s copper geometry unsupported: %s", label, reason))
			}
			hole := pcbPadHoleGeometry(p)
			if hole == nil || p.Net == net && p.Metallization != nil && *p.Metallization {
				continue
			}
			if hole.Status != "available" {
				issues = append(issues, fmt.Sprintf("pad %s drill geometry unknown: %s", label, hole.Reason))
				continue
			}
			needHoleRule = true
			holes = append(holes, *hole)
		}
	}
	if needHoleRule && (snap.Rules == nil || snap.Rules.HoleToTrackMil <= 0) {
		issues = append(issues, "Hole↔Track spacing rule was not measured; re-dump with live rules")
	}
	return issues, holes
}

// pcbRouteSetup is the measured geometry shared by single-layer and
// layered route requests.
type pcbRouteSetup struct {
	r        pcbrouting.Request
	g        *pcbEscapeContext
	holes    []pcbHoleGeometry
	from, to pcbPadP
}

// pcbRouteMaxVias bounds new vias per request; a short endpoint pair never
// needs more and each via multiplies the search space.
const pcbRouteMaxVias = 4

func preparePCBRouteSetup(in pcbRouteRequest, snap *boardSnapshot) (*pcbRouteSetup, string, error) {
	s := &pcbRouteSetup{r: pcbrouting.Request{Step: in.StepMil, MaxDetour: in.MaxDetourMil, MaxStates: in.MaxStates}}
	fail := func(status, reason string) (*pcbRouteSetup, string, error) {
		return s, status, fmt.Errorf("%s", reason)
	}
	if in.SchemaVersion != 1 || in.Units != "mil" || strings.TrimSpace(in.Net) == "" || in.From == "" || in.To == "" || in.From == in.To || !allFinite(in.WidthMil) || in.WidthMil <= 0 {
		return fail("fail", "route request requires schemaVersion 1, units mil, net, distinct from/to pads and finite positive widthMil")
	}
	if err := s.r.Validate(); err != nil {
		return fail("fail", err.Error())
	}
	if in.Layer != 1 && in.Layer != 2 {
		return fail("incomplete", "route solver currently supports TOP/BOTTOM only")
	}
	if in.MaxVias < 0 || in.MaxVias > pcbRouteMaxVias {
		return fail("fail", fmt.Sprintf("maxVias must be 0..%d", pcbRouteMaxVias))
	}
	layered := in.MaxVias > 0
	if snap == nil || len(snap.Partial) > 0 || snap.Components == nil || snap.CopperLayers < 1 || (in.Layer == 2 || layered) && snap.CopperLayers < 2 {
		return fail("incomplete", "route solver needs a complete measured snapshot and stackup")
	}
	issues, holes := pcbRouteGeometryIssues(snap, in.Net)
	if len(issues) > 0 {
		return s, "incomplete", issues
	}
	s.holes = holes
	// Fill and poured copper come only from pcbBoardCopperExtras below, which
	// keeps stroke widths and unfilled paths (thermal spokes); the polygon-only
	// area parser would reject a 2-point spoke as an invalid polygon.
	g, status, err := preparePCBRouteGeometryAreas(snap, false)
	if err != nil {
		return fail(status, err.Error())
	}
	s.g = g
	if err := validateCrystalFenceContour(snap.Outline.Points); err != nil {
		return fail("incomplete", "invalid board outline: "+err.Error())
	}
	if len(g.arcs) != 0 {
		return fail("incomplete", "exact arc-track clearance is unsupported by route solve/check")
	}
	if in.WidthMil < snap.Rules.TrackWidthMinMil {
		return fail("fail", "requested widthMil is below the measured minimum")
	}
	a, aok := g.pads[in.From]
	z, zok := g.pads[in.To]
	if !aok || !zok || g.ambiguous[in.From] || g.ambiguous[in.To] {
		return fail("incomplete", "route endpoints require unique measured designator.pad identities")
	}
	if a.Net != in.Net || z.Net != in.Net {
		return fail("fail", "route endpoint net differs from the independent request")
	}
	if !layered && (!padLayerMatches(a.Layer, in.Layer) || !padLayerMatches(z.Layer, in.Layer)) {
		return fail("incomplete", "endpoint needs a layer transition; set maxVias to allow new vias")
	}
	if layered && (len(pcbRoutePadLayers(a)) == 0 || len(pcbRoutePadLayers(z)) == 0) {
		return fail("incomplete", "route endpoint copper is on no TOP/BOTTOM layer")
	}
	s.from, s.to = a, z
	s.r.From, s.r.To = [2]float64{a.X, a.Y}, [2]float64{z.X, z.Y}
	if err := s.r.Validate(); err != nil {
		return fail("fail", err.Error())
	}
	// These stricter capability checks are local to the new command. Existing
	// planners retain their own contracts. In particular, never turn arc chords,
	// thermal-spoke strokes or missing cutout geometry into free space. A
	// layered route reads every layer: its vias cross all of them.
	extrasLayer := in.Layer
	if layered {
		extrasLayer = 0
	}
	extras, err := pcbBoardCopperExtras(snap, pcbCopperExtrasParse{contours: pcbRouteExactContours, paths: pcbRouteExactPaths, layer: extrasLayer, flattenStrokedArcs: true, skipPoured: in.IgnorePoured})
	if err != nil {
		return fail("incomplete", err.Error())
	}
	g.slots, g.strokes = extras.slots, extras.strokes
	for _, raw := range snap.Copper.Regions {
		m := raw.(map[string]any)
		for _, rule := range m["ruleType"].([]any) {
			if asFloat(rule) == 5 {
				layer := int(asFloat(m["layer"]))
				if layer != pcbLayerMulti && !netPathCopperLayer(layer) {
					return fail("incomplete", "no-wires region layer is unsupported")
				}
				if _, err := pcbRouteExactContours(m["source"]); err != nil {
					return fail("incomplete", err.Error())
				}
			}
		}
	}
	return s, "", nil
}

// pcbRoutePadLayers lists the routable layers (TOP, BOTTOM) a pad's copper is on.
func pcbRoutePadLayers(p pcbPadP) []int {
	var out []int
	for _, l := range []int{1, 2} {
		if padLayerMatches(p.Layer, l) {
			out = append(out, l)
		}
	}
	return out
}

// segmentClear checks one track segment of the request's net and width on a
// layer: exact copper, pads, no-wires areas, cutouts, stroked copper and
// other-net drills.
func (s *pcbRouteSetup) segmentClear(in pcbRouteRequest, layer int) (pcbrouting.SegmentClear, error) {
	clear, err := s.g.clear(pcbEscapeDemand{Net: in.Net, Layer: layer, WidthMil: in.WidthMil}, nil)
	if err != nil {
		return nil, err
	}
	rules := s.g.snap.Rules
	return func(a, z [2]float64) bool {
		if !clear(a, z) {
			return false
		}
		for _, hole := range s.holes {
			if hole.segmentGap(a, z) < in.WidthMil/2+rules.HoleToTrackMil-netPathGeomEps {
				return false
			}
		}
		return true
	}, nil
}

func preparePCBRouteRequest(in pcbRouteRequest, snap *boardSnapshot) (pcbrouting.Request, pcbrouting.SegmentClear, string, error) {
	s, status, err := preparePCBRouteSetup(in, snap)
	if err != nil {
		return s.r, nil, status, err
	}
	if in.MaxVias > 0 {
		return s.r, nil, "fail", fmt.Errorf("maxVias > 0 needs the layered route solver")
	}
	clear, err := s.segmentClear(in, in.Layer)
	if err != nil {
		return s.r, nil, "incomplete", err
	}
	return s.r, clear, "", nil
}

// preparePCBRouteLayers builds a TOP/BOTTOM request that may add up to
// in.MaxVias through vias of the measured via rule. in.Layer is tried first.
func preparePCBRouteLayers(in pcbRouteRequest, snap *boardSnapshot) (pcbrouting.LayerRequest, pcbrouting.LayerSegmentClear, pcbrouting.ViaSiteClear, string, error) {
	var lr pcbrouting.LayerRequest
	s, status, err := preparePCBRouteSetup(in, snap)
	if err != nil {
		return lr, nil, nil, status, err
	}
	rules := snap.Rules
	if !allFinite(rules.ViaDrillMil, rules.ViaDiameterMil) || rules.ViaDrillMil <= 0 || rules.ViaDiameterMil <= rules.ViaDrillMil {
		return lr, nil, nil, "incomplete", fmt.Errorf("via drill/diameter rule was not measured; re-dump with live rules")
	}
	layers := []int{in.Layer, 3 - in.Layer}
	lr = pcbrouting.LayerRequest{From: s.r.From, To: s.r.To, FromLayers: pcbRoutePadLayers(s.from), ToLayers: pcbRoutePadLayers(s.to), Layers: layers,
		Step: in.StepMil, MaxDetour: in.MaxDetourMil, MaxStates: in.MaxStates, MaxVias: in.MaxVias,
		ViaCost: pcbRouteViaCostMil(rules), ViaSpacing: rules.ViaDiameterMil + rules.ClearanceMil}
	if err := lr.Validate(); err != nil {
		return lr, nil, nil, "fail", err
	}
	clears := map[int]pcbrouting.SegmentClear{}
	for _, l := range layers {
		if clears[l], err = s.segmentClear(in, l); err != nil {
			return lr, nil, nil, "incomplete", err
		}
	}
	site, err := s.g.viaSiteChecker(in.Net, rules.ViaDiameterMil, nil, nil)
	if err != nil {
		return lr, nil, nil, "incomplete", err
	}
	radius := rules.ViaDiameterMil / 2
	return lr, func(layer int, a, z pcbrouting.Point) bool {
			clear := clears[layer]
			return clear != nil && clear(a, z)
		}, func(p pcbrouting.Point) bool {
			if !site(p[0], p[1]) {
				return false
			}
			for _, hole := range s.holes {
				if hole.segmentGap(p, p) < radius+rules.HoleToTrackMil-netPathGeomEps {
					return false
				}
			}
			return true
		}, "", nil
}

// pcbRouteViaCostMil is the detour length one new via is worth: a via costs
// board area on every layer and a drill, so a short same-layer detour wins.
func pcbRouteViaCostMil(r *boardRules) float64 {
	return math.Max(50, 4*r.ViaDiameterMil)
}

// pcbStrokedArea is materialized copper drawn with a stroke: copper extends
// width/2 beyond its geometry. A filled area is its polygon (area.Contours)
// plus the stroke; an unfilled one (e.g. a thermal spoke or a hollow outline)
// is only its stroked paths, open or closed exactly as captured.
type pcbStrokedArea struct {
	area   pcbCopperArea
	paths  []pcbSourcePath // unfilled only
	width  float64
	filled bool
}

func (s pcbStrokedArea) segmentDistance(a, z [2]float64) float64 {
	if s.filled {
		return copperAreaSegmentDistance(s.area, a, z) - s.width/2
	}
	best := math.Inf(1)
	for _, path := range s.paths {
		n := len(path.points)
		edges := n - 1
		if path.closed {
			edges = n
		}
		for i := 0; i < edges; i++ {
			p, q := path.points[i], path.points[(i+1)%n]
			best = math.Min(best, segSegDist(a[0], a[1], z[0], z[1], p[0], p[1], q[0], q[1]))
		}
	}
	return best - s.width/2
}

type pcbBoardExtras struct {
	slots   []pcbCopperArea // MULTI-layer cutouts: no copper on any layer
	strokes []pcbStrokedArea
}

// pcbSlotClearanceMil is copper-to-cutout spacing: the measured Slot
// Region↔Track cell when present (else the board-edge rule), never below the
// copper clearance or the 8 mil milling floor.
func pcbSlotClearanceMil(r *boardRules) float64 {
	slot := r.CopperToEdgeMil
	if r.SlotToTrackMil > 0 {
		slot = r.SlotToTrackMil
	}
	return math.Max(8, math.Max(r.ClearanceMil, slot))
}

// pcbCopperExtrasParse says how pcbBoardCopperExtras reads geometry.
type pcbCopperExtrasParse struct {
	// contours parses filled areas and cutouts.
	contours func(any) ([][][2]float64, error)
	// paths parses unfilled stroked copper such as thermal spokes; nil means
	// unfilled copper is unsupported and refused.
	paths func(any) ([]pcbSourcePath, error)
	// skipPoured leaves materialized poured copper out entirely (the request's
	// ignorePoured): it is neither read nor an obstacle.
	skipPoured bool
	// layer, when non-zero, skips single-layer copper on other layers: a
	// single-layer consumer cannot collide with it, so its geometry need not be
	// readable. MULTI-layer cutouts are always read.
	layer int
	// flattenStrokedArcs, when set, reads ARC edges of stroked copper (static
	// fills on a copper layer and poured copper) as chords instead of refusing
	// them, and widens that copper's stroke by pcbRouteArcMarginMil on each
	// side so it still covers the true arc (#473). Cutouts stay exact.
	flattenStrokedArcs bool
}

// pcbRouteArcMarginMil bounds how far a flattened ARC chord can sit inside the
// true arc: flattenNetPathArc keeps every sagitta <= netPathGeomEps/4. Adding
// it to each side of the stroke makes the chord polygon cover the real copper,
// so clearance against it stays conservative.
const pcbRouteArcMarginMil = netPathGeomEps / 4

// pcbBoardCopperExtras reads the slot cutouts and stroke widths that
// parseCopperAreaObstacles drops. Unknown stroke width, fill semantics or
// cutout geometry is an error (incomplete), never free space.
func pcbBoardCopperExtras(snap *boardSnapshot, parse pcbCopperExtrasParse) (pcbBoardExtras, error) {
	contours := parse.contours
	strokeContours, strokePaths, strokeMargin := parse.contours, parse.paths, 0.0
	if parse.flattenStrokedArcs {
		strokeContours, strokePaths, strokeMargin = polygonSourceContours, polygonSourcePaths, 2*pcbRouteArcMarginMil
	}
	var out pcbBoardExtras
	for i, raw := range snap.Copper.Fills {
		m, ok := raw.(map[string]any)
		if !ok {
			return out, fmt.Errorf("static fills[%d] is not an object", i)
		}
		layerN, ok := asFloatOK(m["layer"])
		if !ok || !allFinite(layerN) || layerN != math.Trunc(layerN) {
			return out, fmt.Errorf("static fill %d layer is unknown", i)
		}
		layer := int(layerN)
		if !netPathCopperLayer(layer) && layer != pcbLayerMulti || parse.layer != 0 && layer != pcbLayerMulti && layer != parse.layer {
			continue
		}
		if m["geometryAvailable"] != true {
			return out, fmt.Errorf("fill/cutout geometry is unknown")
		}
		stroke, ok := asFloatOK(m["lineWidth"])
		if !ok || !allFinite(stroke) || stroke < 0 || m["fillMode"] != "solid" {
			return out, fmt.Errorf("fill/cutout needs known solid fill mode and nonnegative stroke width")
		}
		id := asString(m["primitiveId"])
		if layer == pcbLayerMulti {
			if stroke != 0 {
				return out, fmt.Errorf("stroked cutout boundary is unsupported")
			}
			cs, err := contours(m["source"])
			if err != nil {
				return out, err
			}
			out.slots = append(out.slots, pcbCopperArea{ID: id, Kind: "slot", Layer: layer, Contours: cs})
		} else {
			cs, err := strokeContours(m["source"])
			if err != nil {
				return out, err
			}
			out.strokes = append(out.strokes, pcbStrokedArea{area: pcbCopperArea{ID: id, Kind: "static fill", Net: asString(m["net"]), Layer: layer, Contours: cs}, width: stroke + strokeMargin, filled: true})
		}
	}
	for i, raw := range snap.Copper.Poured {
		if parse.skipPoured {
			break
		}
		m, ok := raw.(map[string]any)
		if !ok {
			return out, fmt.Errorf("materialized poured[%d] is not an object", i)
		}
		pouredID := strings.TrimSpace(asString(m["primitiveId"]))
		if pouredID == "" {
			return out, fmt.Errorf("materialized poured[%d] primitiveId is unknown", i)
		}
		layerN, ok := asFloatOK(m["layer"])
		if !ok || !allFinite(layerN) || layerN != math.Trunc(layerN) || !netPathCopperLayer(int(layerN)) {
			return out, fmt.Errorf("materialized poured %s layer is unknown/unsupported", pouredID)
		}
		if parse.layer != 0 && int(layerN) != parse.layer {
			continue
		}
		if strings.TrimSpace(asString(m["net"])) == "" {
			return out, fmt.Errorf("materialized poured %s net is unknown", pouredID)
		}
		fills, ok := m["fills"].([]any)
		if !ok {
			return out, fmt.Errorf("materialized poured %s fills are unknown", pouredID)
		}
		for j, rawFill := range fills {
			fill, ok := rawFill.(map[string]any)
			if !ok {
				return out, fmt.Errorf("materialized poured fill[%d] is not an object", j)
			}
			filled, known := fill["fill"].(bool)
			if !known || !filled && strokePaths == nil {
				return out, fmt.Errorf("poured fill/stroke semantics unknown or unsupported")
			}
			width, ok := asFloatOK(fill["lineWidth"])
			if !ok || !allFinite(width) || width < 0 {
				return out, fmt.Errorf("poured polygon stroke width unknown or unsupported")
			}
			id := strings.TrimSpace(asString(fill["id"]))
			if id == "" {
				id = fmt.Sprintf("%s:%d", pouredID, j)
			}
			area := pcbCopperArea{ID: id, Kind: "poured copper", Net: asString(m["net"]), Layer: int(layerN)}
			stroke := pcbStrokedArea{area: area, width: width + strokeMargin, filled: filled}
			var err error
			if filled {
				if stroke.area.Contours, err = strokeContours(fill["source"]); err != nil {
					return out, err
				}
			} else {
				if width <= 0 {
					return out, fmt.Errorf("unfilled poured path %s needs a positive stroke width", id)
				}
				if stroke.paths, err = strokePaths(fill["source"]); err != nil {
					return out, fmt.Errorf("unfilled poured path %s: %w", id, err)
				}
			}
			out.strokes = append(out.strokes, stroke)
		}
	}
	return out, nil
}

// No curved contours are approximated for this proof. The broader host parser
// can flatten ARC for other consumers; here only exact polygonal edges qualify.
func pcbRouteExactContours(raw any) ([][][2]float64, error) {
	if err := pcbRouteRequireLineTokens(raw); err != nil {
		return nil, err
	}
	contours, err := polygonSourceContours(raw)
	if err != nil {
		return nil, err
	}
	for _, contour := range contours {
		if err := validateCrystalFenceContour(contour); err != nil {
			return nil, err
		}
	}
	return contours, nil
}

// pcbRouteRequireLineTokens refuses any polygon command other than L.
func pcbRouteRequireLineTokens(v any) error {
	switch x := v.(type) {
	case []any:
		for _, child := range x {
			if err := pcbRouteRequireLineTokens(child); err != nil {
				return err
			}
		}
	case string:
		if x != "L" {
			return fmt.Errorf("route solver requires exact polygonal geometry; %s is unsupported", x)
		}
	}
	return nil
}

// pcbRouteExactPaths reads unfilled stroked copper (thermal spokes, hollow
// outlines) for the route solver: straight segments only, since an ARC would
// have to be approximated by chords that sit inside the real copper.
func pcbRouteExactPaths(raw any) ([]pcbSourcePath, error) {
	if err := pcbRouteRequireLineTokens(raw); err != nil {
		return nil, err
	}
	return polygonSourcePaths(raw)
}

func solvePCBRoute(ctx context.Context, in pcbRouteRequest, snap *boardSnapshot, report *pcbRouteReport) error {
	if in.MaxVias > 0 {
		return solvePCBRouteLayers(ctx, in, snap, report)
	}
	r, clear, status, err := preparePCBRouteRequest(in, snap)
	if err != nil {
		report.Status = status
		report.Reasons = pcbRouteReasons(err)
		return err
	}
	if in.IgnorePoured {
		report.Limitations = append(report.Limitations, pcbRouteIgnorePouredLimitation)
	}
	result, err := pcbrouting.Solve(ctx, r, clear)
	if err == nil && result.Reason == "grid-limit" {
		if step := pcbrouting.FitGridStep(r.From, r.To, r.Step, r.MaxDetour); step > r.Step {
			report.Limitations = append(report.Limitations, pcbRouteStepRaised(r.Step, step))
			r.Step = step
			result, err = pcbrouting.Solve(ctx, r, clear)
		}
	}
	report.Search = &result
	if err != nil {
		report.Reasons = []string{err.Error()}
		return err
	}
	if result.Status != pcbrouting.Found {
		report.Reasons = []string{pcbRouteSearchHint(result.Reason, in, snap)}
		return fmt.Errorf("route search incomplete: %s", result.Reason)
	}
	report.Status = "pass"
	report.Candidate = &pcbRouteCandidate{Net: in.Net, Layer: in.Layer, WidthMil: in.WidthMil, Points: result.Points}
	report.LengthMil, report.Bends = result.Length, result.Bends
	return nil
}

// pcbRouteLayersLimitation is reported for every layered request.
const pcbRouteLayersLimitation = "new vias use the measured via rule and clear copper, pads, drills, cutouts and the board edge on every layer; drill-to-drill spacing and via-in-pad are not modelled (vias never sit in a pad); confirm with native DRC"

func solvePCBRouteLayers(ctx context.Context, in pcbRouteRequest, snap *boardSnapshot, report *pcbRouteReport) error {
	report.Limitations[0] = "offline TOP/BOTTOM endpoint-pair proof with new through vias; no editor writes or saved-state evidence"
	report.Limitations = append(report.Limitations, pcbRouteLayersLimitation)
	r, clear, via, status, err := preparePCBRouteLayers(in, snap)
	if err != nil {
		report.Status = status
		report.Reasons = pcbRouteReasons(err)
		return err
	}
	if in.IgnorePoured {
		report.Limitations = append(report.Limitations, pcbRouteIgnorePouredLimitation)
	}
	result, err := pcbrouting.SolveLayers(ctx, r, clear, via)
	if err == nil && result.Reason == "grid-limit" {
		if step := pcbrouting.FitGridStep(r.From, r.To, r.Step, r.MaxDetour); step > r.Step {
			report.Limitations = append(report.Limitations, pcbRouteStepRaised(r.Step, step))
			r.Step = step
			result, err = pcbrouting.SolveLayers(ctx, r, clear, via)
		}
	}
	report.LayerSearch = &result
	if err != nil {
		report.Reasons = []string{err.Error()}
		return err
	}
	if result.Status != pcbrouting.Found {
		report.Reasons = []string{pcbRouteSearchHint(result.Reason, in, snap)}
		return fmt.Errorf("route search incomplete: %s", result.Reason)
	}
	report.Status = "pass"
	report.Candidate = pcbRouteLayeredCandidate(in, snap, result.Legs, result.Vias)
	report.LengthMil, report.Bends, report.NewVias = result.Length, result.Bends, len(result.Vias)
	return nil
}

func pcbRouteLayeredCandidate(in pcbRouteRequest, snap *boardSnapshot, legs []pcbrouting.LayerLeg, vias []pcbrouting.Point) *pcbRouteCandidate {
	c := &pcbRouteCandidate{Net: in.Net, Layer: in.Layer, WidthMil: in.WidthMil, Legs: legs}
	if len(legs) > 0 {
		c.Layer = legs[0].Layer
	}
	for _, v := range vias {
		c.Vias = append(c.Vias, pcbRouteVia{X: v[0], Y: v[1], DiameterMil: snap.Rules.ViaDiameterMil, DrillMil: snap.Rules.ViaDrillMil})
	}
	return c
}

func checkPCBRoute(ctx context.Context, in pcbRouteRequest, snap *boardSnapshot, plan pcbRouteReport, report *pcbRouteReport) error {
	fail := func(status, reason string) error {
		report.Status = status
		report.Reasons = []string{reason}
		return fmt.Errorf("%s", reason)
	}
	if in.MaxVias > 0 {
		report.Limitations[0] = "offline TOP/BOTTOM endpoint-pair proof with new through vias; no editor writes or saved-state evidence"
		report.Limitations = append(report.Limitations, pcbRouteLayersLimitation)
		r, clear, via, status, err := preparePCBRouteLayers(in, snap)
		if err != nil {
			report.Status, report.Reasons = status, pcbRouteReasons(err)
			return err
		}
		if plan.SchemaVersion != 1 || plan.BoardSHA256 != report.BoardSHA256 || plan.RequestSHA256 != report.RequestSHA256 {
			return fail("fail", "plan provenance differs from board/request inputs")
		}
		c := plan.Candidate
		if c != nil {
			copied := *c
			report.Candidate = &copied
		}
		if plan.Status != "pass" || c == nil || c.Net != in.Net || c.WidthMil != in.WidthMil || len(c.Points) != 0 || len(c.Legs) == 0 {
			return fail("fail", "plan candidate is missing or differs from requested net/width/layered form")
		}
		vias := make([]pcbrouting.Point, len(c.Vias))
		for i, v := range c.Vias {
			if v.DiameterMil != snap.Rules.ViaDiameterMil || v.DrillMil != snap.Rules.ViaDrillMil {
				return fail("fail", fmt.Sprintf("via %d size differs from the measured via rule", i))
			}
			vias[i] = pcbrouting.Point{v.X, v.Y}
		}
		if c.Layer != c.Legs[0].Layer {
			return fail("fail", "candidate layer differs from its first leg")
		}
		if err := pcbrouting.CheckLayers(ctx, r, c.Legs, vias, clear, via); err != nil {
			return fail("fail", err.Error())
		}
		report.Status = "pass"
		report.LengthMil, report.Bends = pcbrouting.LayerMetrics(c.Legs)
		report.NewVias = len(vias)
		return nil
	}
	r, clear, status, err := preparePCBRouteRequest(in, snap)
	if err != nil {
		report.Status, report.Reasons = status, pcbRouteReasons(err)
		return err
	}
	if plan.SchemaVersion != 1 || plan.BoardSHA256 != report.BoardSHA256 || plan.RequestSHA256 != report.RequestSHA256 {
		return fail("fail", "plan provenance differs from board/request inputs")
	}
	c := plan.Candidate
	if c != nil {
		report.Candidate = &pcbRouteCandidate{Net: c.Net, Layer: c.Layer, WidthMil: c.WidthMil, Points: append([][2]float64(nil), c.Points...)}
	}
	if plan.Status != "pass" || c == nil || c.Net != in.Net || c.Layer != in.Layer || c.WidthMil != in.WidthMil || len(c.Legs) != 0 || len(c.Vias) != 0 {
		return fail("fail", "plan candidate is missing or differs from requested net/layer/width")
	}
	if err := pcbrouting.Check(ctx, r, c.Points, clear); err != nil {
		return fail("fail", err.Error())
	}
	report.Status = "pass"
	report.LengthMil, report.Bends = pcbrouting.Metrics(c.Points)
	return nil
}

// pcbRouteStepRaised records an automatic grid coarsening. route check does
// not re-search, so the coarser step needs no matching change there.
func pcbRouteStepRaised(from, to float64) string {
	return fmt.Sprintf("search grid exceeded the cell cap at stepMil %.4g; searched at stepMil %.4g instead (a coarser grid can miss narrow channels: lower maxDetourMil to search finer)", from, to)
}

// pcbRouteSearchHint turns a bare search reason into what to change next.
func pcbRouteSearchHint(reason string, in pcbRouteRequest, snap *boardSnapshot) string {
	switch reason {
	case "grid-limit":
		return fmt.Sprintf("grid-limit: the search box (endpoint span + 2 × maxDetourMil %.0f, at stepMil %.3g) exceeds the solver's cell cap; lower maxDetourMil or raise stepMil", in.MaxDetourMil, in.StepMil)
	case "no-path-within-bounds":
		if !in.IgnorePoured && snap != nil && len(snap.Copper.Poured) > 0 {
			return "no-path-within-bounds: other-net poured copper on this layer is an obstacle; if the pours will be rebuilt after routing, retry with \"ignorePoured\": true"
		}
		if in.MaxVias == 0 && snap != nil && snap.CopperLayers >= 2 {
			return "no-path-within-bounds: this layer has no free channel; retry with \"maxVias\": 2 to let the route change layers through new vias"
		}
	}
	return reason
}
