// Package board is the neutral board model the solver and checker work on.
// Units are mil, y up. Layers are indexed 0=top, 1=bottom, 2=inner signal.
package board

import (
	"encoding/json"
	"fmt"
	"math"
	"os"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/geom"
)

const NL = 3

type Pad struct {
	Key    string
	Comp   string // component designator
	Net    string
	Layers uint8 // bit per layer index
	X, Y   float64
	Rect   geom.Rect
	Radius float64 `json:",omitempty"` // 仅普通圆形铜面非零，Rect 保留外接框
}

func (p Pad) PointDistance(q geom.Pt) float64 {
	if p.Radius > 0 {
		return math.Max(0, math.Hypot(q.X-p.X, q.Y-p.Y)-p.Radius)
	}
	return geom.PtRect(q, p.Rect)
}

func (p Pad) SegmentDistance(a, b geom.Pt) float64 {
	if p.Radius > 0 {
		return math.Max(0, geom.SegPt(a, b, geom.Pt{X: p.X, Y: p.Y})-p.Radius)
	}
	return geom.SegRect(a, b, p.Rect)
}

type Seg struct {
	Layer          int
	Net            string
	X1, Y1, X2, Y2 float64
	W              float64
}

type Via struct {
	Net  string
	X, Y float64
	D    float64
}

// Block is copper-free or foreign area: board cut-outs, keep-outs, solid fills.
type Block struct {
	Layers uint8
	Net    string // "" = nobody may enter
	Rect   geom.Rect
	Kind   string // cut | keepout | fill
}

// Plane is a poured copper area on a routing layer. It refills around other copper,
// so tracks of other nets on its layer cut it.
type Plane struct {
	Layer   int
	Net     string
	Outline []geom.Pt
}

type Board struct {
	DualLayer              bool // explicit two-layer stack, no inner signal layer
	TrackClearance         float64
	MinX, MinY, MaxX, MaxY float64
	Outline                []geom.Pt
	Pads                   []Pad
	Segs                   []Seg
	Vias                   []Via
	Blocks                 []Block
	Planes                 []Plane
}

// Strip removes all tracks and vias of the given nets (they are about to be rerouted).
func (b *Board) Strip(nets map[string]bool) {
	s := b.Segs[:0]
	for _, x := range b.Segs {
		if !nets[x.Net] {
			s = append(s, x)
		}
	}
	b.Segs = s
	v := b.Vias[:0]
	for _, x := range b.Vias {
		if !nets[x.Net] {
			v = append(v, x)
		}
	}
	b.Vias = v
}

func (b *Board) PadsOf(net string) []Pad {
	var out []Pad
	for _, p := range b.Pads {
		if p.Net == net {
			out = append(out, p)
		}
	}
	return out
}

// ---- EasyEDA `pcb dump --include-copper` adapter ----

var easyLayer = map[int]int{1: 0, 2: 1, 16: 2}

type easyPad struct {
	PadNumber         any             `json:"padNumber"`
	Net               string          `json:"net"`
	Layer             int             `json:"layer"`
	X, Y              float64         `json:"-"`
	RawX              float64         `json:"x"`
	RawY              float64         `json:"y"`
	Rotation          float64         `json:"rotation"`
	SpecialPadPresent bool            `json:"specialPadPresent"`
	SpecialPad        json.RawMessage `json:"specialPad"`
	Shape             []any           `json:"shape"`
	Hole              []any           `json:"hole"`
	Width             *float64        `json:"width"`
	Height            *float64        `json:"height"`
}

type bbox struct{ MinX, MinY, MaxX, MaxY float64 }

type easyDump struct {
	CopperLayers int
	Rules        struct{ ClearanceTrackTrackMil float64 }
	Components   []struct {
		Designator string    `json:"designator"`
		Pads       []easyPad `json:"pads"`
	} `json:"components"`
	Outline struct {
		BBox   bbox              `json:"bbox"`
		Points []json.RawMessage `json:"points"`
	} `json:"outline"`
	Copper struct {
		Lines []struct {
			Layer     int     `json:"layer"`
			Net       string  `json:"net"`
			StartX    float64 `json:"startX"`
			StartY    float64 `json:"startY"`
			EndX      float64 `json:"endX"`
			EndY      float64 `json:"endY"`
			LineWidth float64 `json:"lineWidth"`
		} `json:"lines"`
		Vias []struct {
			Net      string  `json:"net"`
			X        float64 `json:"x"`
			Y        float64 `json:"y"`
			Diameter float64 `json:"diameter"`
		} `json:"vias"`
		Pours []struct {
			Layer  int    `json:"layer"`
			Net    string `json:"net"`
			Source []any  `json:"source"`
		} `json:"pours"`
		Fills []struct {
			Layer int    `json:"layer"`
			Net   string `json:"net"`
			BBox  bbox   `json:"bbox"`
		} `json:"fills"`
		Regions []struct {
			RuleType []int `json:"ruleType"`
			BBox     bbox  `json:"bbox"`
		} `json:"regions"`
	} `json:"copper"`
}

func num(v any) (float64, bool) { f, ok := v.(float64); return f, ok }

// 只收窄有明确圆形证据的焊盘。特殊焊盘可能在不同层使用不同铜面。
func circleRadius(p easyPad) float64 {
	if p.SpecialPadPresent || len(p.Shape) != 3 || p.Shape[0] != "ELLIPSE" {
		return 0
	}
	switch string(p.SpecialPad) {
	case "", "null", "[]":
	default:
		return 0
	}
	w, ok := num(p.Shape[1])
	h, ok2 := num(p.Shape[2])
	if !ok || !ok2 || w <= 0 || w != h {
		return 0
	}
	return w / 2
}

// padRect is the axis-aligned bounding box of the pad copper (conservative for
// rotated, round and polygon pads).
func padRect(p easyPad) geom.Rect {
	if len(p.Shape) >= 3 {
		if kind, _ := p.Shape[0].(string); kind == "RECT" || kind == "ELLIPSE" || kind == "OVAL" {
			w, ok1 := num(p.Shape[1])
			h, ok2 := num(p.Shape[2])
			if ok1 && ok2 {
				r := p.Rotation * math.Pi / 180
				c, s := math.Abs(math.Cos(r)), math.Abs(math.Sin(r))
				W, H := w*c+h*s, w*s+h*c
				return geom.Rect{X0: p.RawX - W/2, Y0: p.RawY - H/2, X1: p.RawX + W/2, Y1: p.RawY + H/2}
			}
		}
	}
	if len(p.Shape) >= 2 {
		if kind, _ := p.Shape[0].(string); kind == "POLYGON" {
			if arr, ok := p.Shape[1].([]any); ok {
				var xs, ys []float64
				i := 0
				for _, v := range arr {
					if f, ok := num(v); ok {
						if i%2 == 0 {
							xs = append(xs, f)
						} else {
							ys = append(ys, f)
						}
						i++
					}
				}
				if len(xs) > 0 && len(ys) > 0 {
					r := geom.Rect{X0: xs[0], Y0: ys[0], X1: xs[0], Y1: ys[0]}
					for _, x := range xs {
						r.X0, r.X1 = math.Min(r.X0, x), math.Max(r.X1, x)
					}
					for _, y := range ys {
						r.Y0, r.Y1 = math.Min(r.Y0, y), math.Max(r.Y1, y)
					}
					return r
				}
			}
		}
	}
	W, H := 30.0, 30.0
	if p.Width != nil {
		W = *p.Width
	}
	if p.Height != nil {
		H = *p.Height
	}
	return geom.Rect{X0: p.RawX - W/2, Y0: p.RawY - H/2, X1: p.RawX + W/2, Y1: p.RawY + H/2}
}

// pourOutline reads a straight-line pour boundary: x, y, "L", x, y, ... It returns nil
// for boundaries with arcs or other primitives.
func pourOutline(src []any) []geom.Pt {
	var nums []float64
	for _, v := range src {
		switch t := v.(type) {
		case float64:
			nums = append(nums, t)
		case string:
			if t != "L" {
				return nil
			}
		default:
			return nil
		}
	}
	var out []geom.Pt
	for i := 0; i+1 < len(nums); i += 2 {
		p := geom.Pt{X: nums[i], Y: nums[i+1]}
		if n := len(out); n > 0 && out[n-1] == p {
			continue
		}
		out = append(out, p)
	}
	if n := len(out); n > 1 && out[0] == out[n-1] {
		out = out[:n-1]
	}
	return out
}

// LoadEasyEDA reads an `easyeda pcb dump --include-copper` snapshot.
func LoadEasyEDA(path string) (*Board, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseEasyEDA(raw)
}

// ParseEasyEDA reads the same bytes that the host checked.
func ParseEasyEDA(raw []byte) (*Board, error) {
	var d easyDump
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil, fmt.Errorf("parse board: %w", err)
	}
	b := &Board{
		DualLayer: d.CopperLayers == 2, TrackClearance: d.Rules.ClearanceTrackTrackMil,
		MinX: d.Outline.BBox.MinX, MinY: d.Outline.BBox.MinY,
		MaxX: d.Outline.BBox.MaxX, MaxY: d.Outline.BBox.MaxY,
	}
	for _, rp := range d.Outline.Points {
		var arr []float64
		if json.Unmarshal(rp, &arr) == nil && len(arr) >= 2 {
			b.Outline = append(b.Outline, geom.Pt{X: arr[0], Y: arr[1]})
			continue
		}
		var o struct{ X, Y float64 }
		if json.Unmarshal(rp, &o) == nil {
			b.Outline = append(b.Outline, geom.Pt{X: o.X, Y: o.Y})
		}
	}
	if len(b.Outline) < 3 {
		return nil, fmt.Errorf("board outline missing")
	}
	all := uint8(1<<NL - 1)
	if b.DualLayer {
		all = 3
	}
	for _, c := range d.Components {
		for _, p := range c.Pads {
			big := false
			for _, h := range p.Hole {
				if f, ok := num(h); ok && f > 5 {
					big = true
				}
			}
			ls := all
			if li, ok := easyLayer[p.Layer]; ok && !big && p.Layer != 16 {
				ls = 1 << li
			}
			b.Pads = append(b.Pads, Pad{Key: fmt.Sprintf("%s.%v", c.Designator, p.PadNumber), Comp: c.Designator, Net: p.Net, Layers: ls, X: p.RawX, Y: p.RawY, Rect: padRect(p), Radius: circleRadius(p)})
		}
	}
	for _, l := range d.Copper.Lines {
		if b.DualLayer && l.Layer != 1 && l.Layer != 2 {
			return nil, fmt.Errorf("invalid track layer %d for two-layer board", l.Layer)
		}
		if li, ok := easyLayer[l.Layer]; ok {
			b.Segs = append(b.Segs, Seg{Layer: li, Net: l.Net, X1: l.StartX, Y1: l.StartY, X2: l.EndX, Y2: l.EndY, W: l.LineWidth})
		}
	}
	for _, v := range d.Copper.Vias {
		b.Vias = append(b.Vias, Via{Net: v.Net, X: v.X, Y: v.Y, D: v.Diameter})
	}
	for _, f := range d.Copper.Fills {
		r := geom.Rect{X0: f.BBox.MinX, Y0: f.BBox.MinY, X1: f.BBox.MaxX, Y1: f.BBox.MaxY}
		if f.Layer == 12 { // slot / cut-out through the board
			b.Blocks = append(b.Blocks, Block{Layers: all, Rect: geom.Rect{X0: r.X0 - 4, Y0: r.Y0 - 4, X1: r.X1 + 4, Y1: r.Y1 + 4}, Kind: "cut"})
		} else if li, ok := easyLayer[f.Layer]; ok {
			b.Blocks = append(b.Blocks, Block{Layers: 1 << li, Net: f.Net, Rect: r, Kind: "fill"})
		}
	}
	for _, p := range d.Copper.Pours {
		li, ok := easyLayer[p.Layer]
		if !ok || p.Net == "" {
			continue
		}
		pl := Plane{Layer: li, Net: p.Net, Outline: pourOutline(p.Source)}
		if len(pl.Outline) < 3 { // shape we cannot read: assume the whole board
			pl.Outline = b.Outline
		}
		b.Planes = append(b.Planes, pl)
	}
	for _, r := range d.Copper.Regions {
		for _, t := range r.RuleType {
			if t == 5 {
				b.Blocks = append(b.Blocks, Block{Layers: all, Rect: geom.Rect{X0: r.BBox.MinX, Y0: r.BBox.MinY, X1: r.BBox.MaxX, Y1: r.BBox.MaxY}, Kind: "keepout"})
			}
		}
	}
	return b, nil
}

// Clone returns a deep copy.
func (b *Board) Clone() *Board {
	c := *b
	c.Outline = append([]geom.Pt(nil), b.Outline...)
	c.Pads = append([]Pad(nil), b.Pads...)
	c.Segs = append([]Seg(nil), b.Segs...)
	c.Vias = append([]Via(nil), b.Vias...)
	c.Blocks = append([]Block(nil), b.Blocks...)
	c.Planes = append([]Plane(nil), b.Planes...)
	return &c
}

// MoveComp shifts every pad of a component. Copper already attached to it is not moved.
func (b *Board) MoveComp(comp string, dx, dy float64) {
	for i := range b.Pads {
		if b.Pads[i].Comp == comp {
			p := &b.Pads[i]
			p.X, p.Y = p.X+dx, p.Y+dy
			p.Rect = geom.Rect{X0: p.Rect.X0 + dx, Y0: p.Rect.Y0 + dy, X1: p.Rect.X1 + dx, Y1: p.Rect.Y1 + dy}
		}
	}
}
