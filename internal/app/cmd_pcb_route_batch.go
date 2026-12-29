package app

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/board"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/geom"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/plane"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/route"
)

// Deliberately independent of the editor and of the plan-apply write path.
func newPCBRouteBatchCmd(stdout, stderr io.Writer) *cobra.Command {
	var input, out string
	var nets, movable []string
	var opts negotiated.Options
	opts.Rules = route.DefaultRules()
	cmd := &cobra.Command{Use: "batch", Args: cobra.NoArgs, Short: "Offline experimental two-layer negotiated routing with optional local rip-up",
		Long:    "Read a complete pcb dump --include-copper. Route the named nets together. Only movable nets may be additionally rerouted. Prints a JSON summary even for partial search results. Writes a new plan-apply candidate only on complete offline success. Never edits the board. Review widths, vias and pours, then require dry-run, approval and native DRC.",
		Example: "  easyeda pcb route batch --board board.json --net PA2 --net PA3 --movable PA1 --width 6 --out candidate.json",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if input == "" || out == "" || len(nets) == 0 {
				return fmt.Errorf("--board, --net and --out are required")
			}
			if err := pcbRouteOutputSafe(out, []string{input}); err != nil {
				return err
			}
			if _, err := os.Lstat(out); !os.IsNotExist(err) {
				return fmt.Errorf("use a new --out path: %s", out)
			}
			raw, err := os.ReadFile(input)
			if err != nil {
				return err
			}
			opts.Movable = movable
			opts.Log = func(f string, a ...any) { fmt.Fprintf(stderr, f, a...) }
			b, err := batchBoard(raw, append(append([]string{}, nets...), movable...), &opts)
			if err != nil {
				return err
			}
			var req []negotiated.NetSpec
			for _, n := range nets {
				req = append(req, negotiated.NetSpec{Net: n})
			}
			res, err := negotiated.Solve(b, req, opts)
			if err != nil {
				return err
			}
			if err := cmd.Context().Err(); err != nil {
				return err
			}
			complete := len(res.Plans) == len(req)+len(res.Moved) && len(res.Failed) == 0 && len(res.Violations) == 0
			for _, p := range res.Plans {
				if len(p.Lines) == 0 {
					complete = false
				}
			}
			status := "incomplete"
			if complete {
				data, err := json.MarshalIndent(res.Plans, "", "  ")
				if err != nil {
					return err
				}
				f, err := os.OpenFile(out, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
				if err != nil {
					return err
				}
				_, err = f.Write(data)
				closeErr := f.Close()
				if err != nil || closeErr != nil {
					os.Remove(out)
					if err != nil {
						return err
					}
					return closeErr
				}
				status = "candidate"
			}
			summary := map[string]any{"status": status, "boardSha256": sha256String(raw), "requested": len(nets), "routedRequested": res.Gained, "moved": res.Moved, "lost": res.Lost, "rejectedLosses": res.RejectedLosses, "failed": res.Failed, "violations": res.Violations, "timedOut": res.TimedOut, "planWritten": complete, "nativeDRC": "not-run"}
			if err := json.NewEncoder(stdout).Encode(summary); err != nil {
				return err
			}
			if !complete {
				return fmt.Errorf("incomplete or invalid batch; no plan written")
			}
			return nil
		}}
	f := cmd.Flags()
	f.StringVar(&input, "board", "", "complete two-layer board snapshot")
	f.StringVar(&out, "out", "", "new candidate plan file")
	f.StringArrayVar(&nets, "net", nil, "signal to route (repeatable, replaces this net's copper in the candidate)")
	f.StringArrayVar(&movable, "movable", nil, "additional routed signal allowed to move (repeatable)")
	f.Float64Var(&opts.Rules.Width, "width", 0, "signal width in mil (0 uses measured minimum)")
	f.IntVar(&opts.Seeds, "seeds", 1, "parallel orderings (1-8)")
	f.DurationVar(&opts.Budget, "budget", time.Minute, "negotiation budget; final checks may run longer")
	return cmd
}

func batchBoard(raw []byte, nets []string, o *negotiated.Options) (*board.Board, error) {
	var s boardSnapshot
	if err := decodePCBRouteJSON(raw, &s, false); err != nil {
		return nil, err
	}
	c, r := s.Copper, s.Rules
	if s.CopperLayers != 2 || s.Stackup == nil || s.Stackup.CopperLayerCount != 2 || s.Outline == nil || s.Outline.Source != "polygon" || len(s.Partial) > 0 || s.ComponentsAvailability != "available" || c == nil || r == nil || r.Source != "live" {
		return nil, fmt.Errorf("need complete measured two-layer pcb dump --include-copper")
	}
	if err := validateCrystalFenceContour(s.Outline.Points); err != nil {
		return nil, err
	}
	for _, k := range []string{"routing", "vias", "pours", "regions", "fills"} {
		if c.Availability[k] != "available" {
			return nil, fmt.Errorf("missing %s", k)
		}
	}
	if c.ArcsAvailable == nil || !*c.ArcsAvailable || len(c.Arcs) > 0 || len(c.Regions) > 0 || len(c.Fills) > 0 {
		return nil, fmt.Errorf("batch requires straight tracks without fills or rule regions")
	}
	if issues, _ := pcbRouteGeometryIssues(&s, ""); len(issues) > 0 {
		return nil, issues
	}
	if r.TrackWidthMinMil <= 0 || r.ClearanceMil <= 0 || r.ClearanceTrackTrackMil <= 0 || r.CopperToEdgeMil <= 0 || r.ViaDiameterMil <= 0 || r.ViaDrillMil <= 0 {
		return nil, fmt.Errorf("incomplete measured rules")
	}
	rules := &o.Rules
	if rules.Width == 0 {
		rules.Width = r.TrackWidthMinMil
	}
	if !allFinite(rules.Width) || rules.Width < r.TrackWidthMinMil {
		return nil, fmt.Errorf("invalid or undersized track width")
	}
	rules.Clr = math.Max(rules.Clr, r.ClearanceMil)
	rules.ClrTT = math.Max(rules.ClrTT, r.ClearanceTrackTrackMil)
	rules.Edge = math.Max(rules.Edge, r.CopperToEdgeMil)
	rules.ViaD = math.Max(rules.ViaD, r.ViaDiameterMil)
	// 铜皮网格只有一个间距参数。取参与栅格化的铜面规则中最严格者，
	// 不用线到线间距代替铺铜间距，也不把板边规则混入铜间距。
	const zone = "Copper/Plane Zone"
	clearance := plane.DefaultOptions().Clr
	for _, kind := range []string{"Track", "Via", "SMD Pad", "TH Pad"} {
		clearance = max(clearance, r.SpacingMil[zone+"↔"+kind], r.SpacingMil[kind+"↔"+zone])
	}
	if clearance > plane.DefaultOptions().Clr {
		if o.Classes == nil {
			o.Classes = &board.RuleSet{}
		}
		o.Classes.PourClearance = max(o.Classes.PourClearance, clearance)
	}
	b, err := board.ParseEasyEDA(raw)
	if err != nil {
		return nil, err
	}
	wanted := map[string]bool{}
	for _, n := range nets {
		if strings.TrimSpace(n) == "" {
			return nil, fmt.Errorf("empty net")
		}
		wanted[n] = true
	}
	for _, p := range b.Planes {
		if wanted[p.Net] {
			return nil, fmt.Errorf("plane net %s requires separate return-path verification", p.Net)
		}
	}
	for _, xs := range [][]any{c.Lines, c.Vias} {
		for _, x := range xs {
			m, ok := x.(map[string]any)
			n, _ := m["net"].(string)
			if !ok {
				return nil, fmt.Errorf("malformed copper")
			}
			if wanted[n] && m["locked"] != false {
				return nil, fmt.Errorf("locked or unknown lock on %s", n)
			}
		}
	}
	for _, h := range s.FootprintHoles {
		g := h.HoleGeometry
		if h.Status != "available" || g == nil || g.Status != "available" || g.Kind != "ROUND" || g.DiameterMil <= 0 || r.HoleToTrackMil <= 0 {
			return nil, fmt.Errorf("unsupported footprint drill")
		}
		d := g.DiameterMil/2 + math.Max(0, r.HoleToTrackMil-rules.Clr)
		b.Blocks = append(b.Blocks, board.Block{Layers: 3, Kind: "cut", Rect: geom.Rect{X0: g.CenterX - d, Y0: g.CenterY - d, X1: g.CenterX + d, Y1: g.CenterY + d}})
	}
	return b, nil
}
