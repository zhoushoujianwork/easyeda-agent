package board

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
)

// RuleSet is the part of a project's design rules the solver needs, in mil.
type RuleSet struct {
	MinWidth      float64            // minimum track width of the default track rule
	NetMinWidth   map[string]float64 // nets whose class or own rule asks for more
	PourClearance float64            // copper-to-pour clearance (0 = not given)
}

// WidthFor is the narrowest legal track for a net.
func (r *RuleSet) WidthFor(net string) float64 {
	if r == nil {
		return 0
	}
	if w, ok := r.NetMinWidth[net]; ok {
		return w
	}
	return r.MinWidth
}

const mmPerMil = 0.0254

// mil converts mm to mil, rounded up to 0.01 mil so a converted minimum never undershoots.
func mil(mm float64) float64 { return math.Ceil(mm/mmPerMil*100-1e-6) / 100 }

func unwrap(path string) (json.RawMessage, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var env struct {
		Result json.RawMessage `json:"result"`
	}
	if json.Unmarshal(raw, &env) == nil && len(env.Result) > 0 {
		return env.Result, nil
	}
	return raw, nil
}

// LoadEasyEDARules reads the output of `easyeda pcb drc-rules` and, optionally, of
// `easyeda pcb net-class list`.
func LoadEasyEDARules(drcPath, classPath string) (*RuleSet, error) {
	raw, err := unwrap(drcPath)
	if err != nil {
		return nil, err
	}
	type trackRule struct {
		Form struct {
			Data map[string]struct {
				MinValue float64 `json:"minValue"`
			} `json:"data"`
		} `json:"form"`
		IsSetDefault bool `json:"isSetDefault"`
	}
	var d struct {
		Rules struct {
			Config struct {
				Physics struct {
					Track map[string]trackRule `json:"Track"`
				} `json:"Physics"`
				Spacing struct {
					Safe map[string]struct {
						Row          []string `json:"row"`
						IsSetDefault bool     `json:"isSetDefault"`
						Tables       map[string]struct {
							Content [][]float64 `json:"content"`
						} `json:"tables"`
					} `json:"Safe Spacing"`
				} `json:"Spacing"`
			} `json:"config"`
		} `json:"rules"`
	}
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil, fmt.Errorf("parse %s: %w", drcPath, err)
	}
	rs := &RuleSet{NetMinWidth: map[string]float64{}}
	minOf := func(t trackRule) float64 {
		w := 0.0
		for _, v := range t.Form.Data { // per layer; take the strictest
			w = math.Max(w, v.MinValue)
		}
		return mil(w)
	}
	tracks := d.Rules.Config.Physics.Track
	if len(tracks) == 0 {
		return nil, fmt.Errorf("%s: no track rules found", drcPath)
	}
	for _, t := range tracks {
		if t.IsSetDefault {
			rs.MinWidth = minOf(t)
		}
	}
	for _, s := range d.Rules.Config.Spacing.Safe {
		if !s.IsSetDefault {
			continue
		}
		for i, name := range s.Row {
			if name != "Copper/Plane Zone" {
				continue
			}
			for _, tb := range s.Tables {
				if i < len(tb.Content) {
					for _, v := range tb.Content[i] {
						rs.PourClearance = math.Max(rs.PourClearance, mil(v))
					}
				}
			}
		}
	}
	if classPath == "" {
		return rs, nil
	}
	raw, err = unwrap(classPath)
	if err != nil {
		return nil, err
	}
	var c struct {
		Classes []struct {
			Name string   `json:"name"`
			Nets []string `json:"nets"`
		} `json:"classes"`
		NetRules []struct {
			Name  string `json:"name"`
			Track string `json:"Track"`
			Type  string `json:"type"`
		} `json:"netRules"`
	}
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, fmt.Errorf("parse %s: %w", classPath, err)
	}
	members := map[string][]string{}
	for _, cl := range c.Classes {
		members[cl.Name] = cl.Nets
	}
	for pass := 0; pass < 2; pass++ { // classes first, then a net's own rule overrides its class
		for _, nr := range c.NetRules {
			t, ok := tracks[nr.Track]
			if !ok || (nr.Type == "netClass") != (pass == 0) {
				continue
			}
			nets := []string{nr.Name}
			if nr.Type == "netClass" {
				nets = members[nr.Name]
			}
			for _, n := range nets {
				rs.NetMinWidth[n] = minOf(t)
			}
		}
	}
	return rs, nil
}
