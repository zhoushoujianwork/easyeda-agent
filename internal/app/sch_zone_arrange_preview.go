package app

// sch_zone_arrange_preview.go — what a previewing host (EdaDesk) needs from
// `sch zone-arrange` beyond the plan itself:
//
//   - pageSemanticSha256: a hash of exactly the scene the plan was computed
//     from (zone claims, components, wires, note sizes). A plan, a pins file and
//     an apply request are all bound to it; a page edited in between no longer
//     matches and is refused instead of being planned or written stale.
//   - pins: zones the person dragged in the preview. They are placed first, as
//     obstacles, and the rest is solved around them (zonesArrange).
//   - --plan: apply exactly a previewed plan. The page is read again, the plan
//     is recomputed from that read with the plan's pins, and the write happens
//     only when hash and plan both match the file byte for byte.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"sort"
	"strings"
)

const (
	zoneArrangeSchema      = "easyeda.sch.zone-arrange/v1"
	zoneArrangeSceneSchema = "easyeda.sch.zone-arrange-scene/v1"
	zoneArrangePinsSchema  = "easyeda.sch.zone-arrange-pins/v1"
)

// zoneArrangeSceneHash hashes the planner's inputs in a canonical order, so the
// same page read twice gives the same hash whatever order the host lists
// primitives in. Claim timestamps are left out: re-claiming the same parts does
// not change what is planned.
func zoneArrangeSceneHash(zones map[string]*schZoneClaim, comps []layoutComp, wires []schGroupWire, noteSizes map[string]zoneNoteSize) string {
	claims := map[string][]string{}
	for name, zc := range zones {
		if zc == nil {
			continue
		}
		parts := make([]string, len(zc.Parts))
		for i, p := range zc.Parts {
			parts[i] = strings.ToUpper(p)
		}
		sort.Strings(parts)
		claims[name] = parts
	}
	cs := make([]layoutComp, len(comps))
	copy(cs, comps)
	for i := range cs {
		pins := make([]layoutPin, len(cs[i].Pins))
		copy(pins, cs[i].Pins)
		for j := range pins {
			pins[j].Rotation = nil // like the wire net names below: the hash predates it
		}
		sort.SliceStable(pins, func(a, b int) bool {
			if pins[a].Number != pins[b].Number {
				return pins[a].Number < pins[b].Number
			}
			if pins[a].X != pins[b].X {
				return pins[a].X < pins[b].X
			}
			return pins[a].Y < pins[b].Y
		})
		cs[i].Pins = pins
	}
	sort.SliceStable(cs, func(a, b int) bool {
		if cs[a].ID != cs[b].ID {
			return cs[a].ID < cs[b].ID
		}
		return cs[a].Designator < cs[b].Designator
	})
	ws := make([]schGroupWire, len(wires))
	copy(ws, wires)
	for i := range ws {
		ws[i].Net = "" // the hash predates wire net names; geometry alone versions the page
	}
	sort.SliceStable(ws, func(a, b int) bool { return ws[a].ID < ws[b].ID })
	blob, err := json.Marshal(struct {
		Schema string
		Claims map[string][]string
		Comps  []layoutComp
		Wires  []schGroupWire
		Notes  map[string]zoneNoteSize
	}{zoneArrangeSceneSchema, claims, cs, ws, noteSizes})
	if err != nil {
		// Every field is plain data; a marshal failure is a programming error.
		panic(fmt.Sprintf("zone-arrange scene hash: %v", err))
	}
	sum := sha256.Sum256(blob)
	return hex.EncodeToString(sum[:])
}

// zoneArrangePins is the --pins file: zone name → frame lower-left corner, in
// sheet units, bound to the page version the person dragged on.
type zoneArrangePins struct {
	Schema             string               `json:"schema,omitempty"`
	PageSemanticSha256 string               `json:"pageSemanticSha256"`
	Zones              map[string]zonePinXY `json:"zones"`
}

type zonePinXY struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

func readZoneArrangePins(path string) (*zoneArrangePins, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read --pins: %w", err)
	}
	var p zoneArrangePins
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return nil, fmt.Errorf("parse --pins: %w", err)
	}
	if p.Schema != "" && p.Schema != zoneArrangePinsSchema {
		return nil, fmt.Errorf("--pins schema %q is not %s", p.Schema, zoneArrangePinsSchema)
	}
	if p.PageSemanticSha256 == "" {
		return nil, fmt.Errorf("--pins needs pageSemanticSha256 (from a previous `zone-arrange --json`)")
	}
	for name, xy := range p.Zones {
		if math.IsNaN(xy.X) || math.IsInf(xy.X, 0) || math.IsNaN(xy.Y) || math.IsInf(xy.Y, 0) {
			return nil, fmt.Errorf("--pins zone %q has a non-finite position", name)
		}
	}
	return &p, nil
}

// checkZoneArrangePins refuses pins made on another page version or naming a
// zone the page does not have. It returns the pins as the planner takes them.
func checkZoneArrangePins(p *zoneArrangePins, hash string, zones map[string]*schZoneClaim) (map[string][2]float64, error) {
	if p == nil {
		return nil, nil
	}
	if p.PageSemanticSha256 != hash {
		return nil, fmt.Errorf("页面在固定位置之后被改动过(pageSemanticSha256 %s ≠ 当前 %s)—— 重新规划后再拖动", shortHash(p.PageSemanticSha256), shortHash(hash))
	}
	out := make(map[string][2]float64, len(p.Zones))
	for name, xy := range p.Zones {
		if _, ok := zones[name]; !ok {
			return nil, fmt.Errorf("--pins 里的区 %q 不在本页", name)
		}
		out[name] = [2]float64{xy.X, xy.Y}
	}
	return out, nil
}

func shortHash(h string) string {
	if len(h) > 12 {
		return h[:12]
	}
	return h
}

// readZoneArrangePlan loads a plan written by `zone-arrange --json`.
func readZoneArrangePlan(path string) (*zoneArrangeOut, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read --plan: %w", err)
	}
	var plan zoneArrangeOut
	if err := json.Unmarshal(raw, &plan); err != nil {
		return nil, fmt.Errorf("parse --plan: %w", err)
	}
	if plan.Schema != zoneArrangeSchema {
		return nil, fmt.Errorf("--plan schema %q is not %s", plan.Schema, zoneArrangeSchema)
	}
	if plan.PageSemanticSha256 == "" {
		return nil, fmt.Errorf("--plan has no pageSemanticSha256")
	}
	if plan.Verdict != "pass" {
		return nil, fmt.Errorf("--plan verdict=%s,拒绝落地", plan.Verdict)
	}
	return &plan, nil
}

// pinsOfPlan turns a plan's recorded pins back into a pins request.
func pinsOfPlan(plan *zoneArrangeOut) *zoneArrangePins {
	p := &zoneArrangePins{PageSemanticSha256: plan.PageSemanticSha256, Zones: map[string]zonePinXY{}}
	for name, xy := range plan.Pins {
		p.Zones[name] = zonePinXY{X: xy[0], Y: xy[1]}
	}
	return p
}

// samePlan compares what would be written: the per-zone shapes, the placement,
// and what becomes of each plain wire (kept ones point by point). Both sides go through the same marshal, so equal plans give
// equal bytes.
func samePlan(a, b *zoneArrangeOut) (bool, error) {
	pick := func(o *zoneArrangeOut) ([]byte, error) {
		return json.Marshal(struct {
			Zones     []zoneArrangeZoneOut
			Arrange   zaResult
			Decoupled []zaDecoupledNet
			Kept      []zaKeptWire
			Fallbacks []zaWireFallback
		}{o.Zones, o.Arrange, o.Decoupled, o.KeptWires, o.WireFallbacks})
	}
	x, err := pick(a)
	if err != nil {
		return false, err
	}
	y, err := pick(b)
	if err != nil {
		return false, err
	}
	return bytes.Equal(x, y), nil
}

// zoneArrangeProgress writes --progress-json events, one JSON object per line.
// A nil progress is silent.
type zoneArrangeProgress func(map[string]any)

func newZoneArrangeProgress(w io.Writer) zoneArrangeProgress {
	enc := json.NewEncoder(w)
	return func(ev map[string]any) { _ = enc.Encode(ev) }
}

func (p zoneArrangeProgress) stage(name string) {
	if p != nil {
		p(map[string]any{"event": "stage", "stage": name})
	}
}

func (p zoneArrangeProgress) part(zone, designator string, done, total int) {
	if p != nil {
		p(map[string]any{"event": "part-placed", "zone": zone, "designator": designator, "done": done, "total": total})
	}
}

// zoneArrangeZoneOfPart maps each planned designator (upper case) to its zone.
func zoneArrangeZoneOfPart(out *zoneArrangeOut) map[string]string {
	m := map[string]string{}
	for _, z := range out.Zones {
		for _, g := range z.Groups {
			m[strings.ToUpper(g.Designator)] = z.Name
		}
	}
	return m
}
