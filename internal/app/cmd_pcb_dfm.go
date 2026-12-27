package app

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strings"

	"github.com/spf13/cobra"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/jlcdfm"
)

// newPcbDfmCmd registers `easyeda pcb dfm` — JLCPCB PCB/SMT pre-order DFM audit
// over either a fresh live PCB readback or an offline `pcb dump --include-copper` snapshot.
func newPcbDfmCmd(cfg *appConfig, window *string, stdout, stderr io.Writer) *cobra.Command {
	var (
		fromPath        string
		material        string
		thicknessMM     float64
		outerCopperOz   float64
		innerCopperOz   float64
		smtProfile      string
		sameNetPadSpace float64
		strict          bool
		asJSON          bool
	)
	c := &cobra.Command{
		Use:   "dfm",
		Short: "Run JLCPCB PCB/SMT manufacturing DFM checks (offline snapshot or live board)",
		Long: "Check the PCB against JLCPCB published fabrication and optional SMT assembly\n" +
			"capability tiers (material, layer count, board size, thickness, copper weight,\n" +
			"via/PTH drill and annular ring, trace width/spacing, rotated pad-to-trace spacing,\n" +
			"silkscreen legibility, optional same-net pad spacing, and economy/standard SMT).\n\n" +
			"Offline mode (--from) reads a `pcb dump --include-copper` JSON file with zero\n" +
			"editor round-trips. Live mode fetches a fresh snapshot including silk, layers,\n" +
			"rules and routed copper. Missing inventories are reported as `unknown` (verdict\n" +
			"`incomplete`), never silently promoted to pass.\n\n" +
			"Thresholds follow JLCPCB published capability tables (referenced via Apache-2.0\n" +
			"easyeda/eext-jlc-order-dfm-checker). Always verify final manufacturability with\n" +
			"native DRC and the JLCPCB order preview.",
		Example: "  # Offline check on a saved copper dump\n" +
			"  easyeda pcb dfm --from board.json --material FR4 --thickness 1.6 --smt economy\n\n" +
			"  # Live board check with JSON output\n" +
			"  easyeda pcb dfm --project ceshi --material FR4 --outer-copper 1 --json\n\n" +
			"  # Also check same-net pad spacing >= 0.2mm\n" +
			"  easyeda pcb dfm --from board.json --same-net-pad-spacing 0.2",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			var snap *boardSnapshot
			var err error
			if strings.TrimSpace(fromPath) != "" {
				snap, err = loadBoardSnapshotPath(fromPath)
				if err != nil {
					return fmt.Errorf("pcb dfm: load --from %s: %w", fromPath, err)
				}
			} else {
				snap, err = fetchBoardSnapshot(cfg, *window, boardSnapshotOpts{
					withSilk:   true,
					withRules:  true,
					withLayers: true,
					withCopper: true,
				})
				if err != nil {
					return err
				}
			}

			input, err := boardSnapshotToJlcDfmInput(snap)
			if err != nil {
				return fmt.Errorf("pcb dfm: convert board snapshot: %w", err)
			}
			rep, err := jlcdfm.Check(input, jlcdfm.Options{
				Material:          material,
				ThicknessMM:       thicknessMM,
				OuterCopperOz:     outerCopperOz,
				InnerCopperOz:     innerCopperOz,
				SMT:               smtProfile,
				SameNetPadSpaceMM: sameNetPadSpace,
				Strict:            strict,
			})
			if err != nil {
				return err
			}

			if asJSON {
				b, err := json.MarshalIndent(rep, "", "  ")
				if err != nil {
					return err
				}
				_, err = fmt.Fprintln(stdout, string(b))
				if err != nil {
					return err
				}
			} else {
				renderJlcDfmReport(rep, stdout)
			}

			if !rep.OK {
				return fmt.Errorf("pcb dfm: verdict=%s (fail=%d warn=%d unknown=%d)",
					rep.Verdict, rep.Summary.Fail, rep.Summary.Warn, rep.Summary.Unknown)
			}
			return nil
		},
	}

	c.Flags().StringVar(&fromPath, "from", "", "offline board snapshot file from pcb dump --include-copper")
	c.Flags().StringVar(&material, "material", "FR4", "substrate material: FR4, HDI, RF, Aluminum, Copper")
	c.Flags().Float64Var(&thicknessMM, "thickness", 1.6, "board thickness in mm")
	c.Flags().Float64Var(&outerCopperOz, "outer-copper", 1.0, "outer copper weight in oz")
	c.Flags().Float64Var(&innerCopperOz, "inner-copper", 0.5, "inner copper weight in oz (checked for >=3 copper layers)")
	c.Flags().StringVar(&smtProfile, "smt", "none", "optional SMT assembly profile: none, economy, standard")
	c.Flags().Float64Var(&sameNetPadSpace, "same-net-pad-spacing", 0, "optional minimum same-net pad spacing in mm (0 = disabled)")
	c.Flags().BoolVar(&strict, "strict", false, "treat warnings and unknown checks as failures")
	c.Flags().BoolVar(&asJSON, "json", false, "output structured JSON report")
	return c
}

func boardSnapshotToJlcDfmInput(snap *boardSnapshot) (jlcdfm.BoardInput, error) {
	if snap == nil {
		return jlcdfm.BoardInput{}, fmt.Errorf("nil board snapshot")
	}
	in := jlcdfm.BoardInput{
		Project:        snap.Project,
		SemanticSHA256: snap.SemanticSHA256,
		CopperLayers:   snap.CopperLayers,
		Unsupported:    snap.Unsupported,
	}
	if in.CopperLayers <= 0 && snap.Stackup != nil && snap.Stackup.CopperLayerCount > 0 {
		in.CopperLayers = snap.Stackup.CopperLayerCount
	}
	if snap.Outline != nil {
		w := snap.Outline.width() * mmPerMil
		h := snap.Outline.height() * mmPerMil
		if w > 0 && h > 0 {
			in.OutlineKnown = true
			in.BoardWidthMM = w
			in.BoardLengthMM = h
			in.OutlineSource = snap.Outline.Source
		}
	}

	coverage := snap.geometryCoverage(false)
	in.PadsKnown = coverage.ComponentsInventoryKnown && coverage.PadsInventoryKnown && len(coverage.UnverifiedPads) == 0

	// Components and pads
	for _, c := range snap.Components {
		fpName := boardCompFootprintName(c.Footprint)
		isBGA := strings.Contains(strings.ToUpper(fpName), "BGA")
		hasSMD := false
		for _, p := range c.Pads {
			if !p.isThroughHole() && (p.Layer == 1 || p.Layer == 2) {
				hasSMD = true
			}
			shape, state, _ := pcbMeasuredPad(p, c.Designator)
			if state != "available" || shape.ShapeW <= 0 || shape.ShapeH <= 0 {
				in.PadsKnown = false
				continue
			}
			hole := pcbPadHoleGeometry(p)
			drillMM := 0.0
			drillKnown := false
			// 焊环模型以短边减孔径，只适用于规则焊盘上的居中圆钻。槽孔不能忽略长轴。
			regularLand := shape.Shape == "RECT" || shape.Shape == "ELLIPSE" || shape.Shape == "OVAL"
			if regularLand && hole != nil && hole.Status == "available" && hole.Kind == "ROUND" && hole.DiameterMil > 0 {
				drillMM = hole.DiameterMil * mmPerMil
				drillKnown = true
			}
			in.Pads = append(in.Pads, jlcdfm.Pad{
				ID:          p.ID,
				Designator:  c.Designator,
				Number:      p.Number,
				Net:         strings.TrimSpace(p.Net),
				Layer:       p.Layer,
				X:           p.X * mmPerMil,
				Y:           p.Y * mmPerMil,
				W:           shape.ShapeW * mmPerMil,
				H:           shape.ShapeH * mmPerMil,
				RotationDeg: p.Rotation,
				ShapeKind:   shape.Shape,
				ThroughHole: p.isThroughHole(),
				DrillMM:     drillMM,
				DrillKnown:  drillKnown,
				IsBGA:       isBGA,
			})
		}
		in.Components = append(in.Components, jlcdfm.Component{
			ID:         c.ID,
			Designator: c.Designator,
			Footprint:  fpName,
			Layer:      c.Layer,
			PadCount:   len(c.Pads),
			IsSMD:      hasSMD,
			IsBGA:      isBGA,
		})
	}

	// Copper tracks/arcs and vias
	if snap.Copper != nil {
		if snap.Copper.Availability["routing"] == "available" && snap.Copper.Lines != nil &&
			snap.Copper.ArcsAvailable != nil && *snap.Copper.ArcsAvailable && snap.Copper.Arcs != nil {
			in.LinesKnown = true
			tracks, arcs, err := parseNetPathLines(map[string]any{
				"lines":         snap.Copper.Lines,
				"arcs":          snap.Copper.Arcs,
				"arcsAvailable": true,
			})
			if err != nil {
				return jlcdfm.BoardInput{}, fmt.Errorf("parse copper routing: %w", err)
			}
			for _, tr := range tracks {
				if !netPathCopperLayer(tr.Layer) {
					continue
				}
				in.Tracks = append(in.Tracks, jlcdfm.Track{
					ID:      tr.ID,
					Net:     strings.TrimSpace(tr.Net),
					Layer:   tr.Layer,
					X1:      tr.X1 * mmPerMil,
					Y1:      tr.Y1 * mmPerMil,
					X2:      tr.X2 * mmPerMil,
					Y2:      tr.Y2 * mmPerMil,
					WidthMM: tr.Width * mmPerMil,
				})
			}
			for _, ar := range arcs {
				if !netPathCopperLayer(ar.Layer) {
					continue
				}
				curve, _, ferr := flattenNetPathArc(ar)
				if ferr != nil || len(curve) < 2 {
					// 弦线无法证明弧线净距。
					in.LinesKnown = false
					continue
				}
				for i := 0; i+1 < len(curve); i++ {
					in.Tracks = append(in.Tracks, jlcdfm.Track{
						ID:      ar.ID,
						Net:     strings.TrimSpace(ar.Net),
						Layer:   ar.Layer,
						X1:      curve[i].x * mmPerMil,
						Y1:      curve[i].y * mmPerMil,
						X2:      curve[i+1].x * mmPerMil,
						Y2:      curve[i+1].y * mmPerMil,
						WidthMM: ar.Width * mmPerMil,
					})
				}
			}
		}
		if snap.Copper.Availability["vias"] == "available" && snap.Copper.Vias != nil {
			in.ViasKnown = true
			vias, err := parseNetPathVias(map[string]any{"vias": snap.Copper.Vias})
			if err != nil {
				return jlcdfm.BoardInput{}, fmt.Errorf("parse copper vias: %w", err)
			}
			for _, v := range vias {
				if !allFinite(v.X, v.Y, v.Hole, v.Dia) {
					in.ViasKnown = false
					continue
				}
				in.Vias = append(in.Vias, jlcdfm.Via{
					ID:         v.ID,
					Net:        strings.TrimSpace(v.Net),
					X:          v.X * mmPerMil,
					Y:          v.Y * mmPerMil,
					DrillMM:    v.Hole * mmPerMil,
					DiameterMM: v.Dia * mmPerMil,
				})
			}
		}
	}

	// Silkscreen
	silkAvail := ""
	if snap.Availability != nil {
		silkAvail = snap.Availability["silk"]
	}
	if silkAvail == "available" || (silkAvail == "" && len(snap.Silk) > 0) {
		in.SilkKnown = true
		for _, s := range snap.Silk {
			visible := s.Visible == nil || *s.Visible
			strokeMM := 0.0
			if s.LineWidth != nil && math.IsInf(*s.LineWidth, 0) == false && *s.LineWidth > 0 {
				strokeMM = *s.LineWidth * mmPerMil
			}
			in.Silk = append(in.Silk, jlcdfm.SilkText{
				ID:       s.ID,
				Text:     s.Text,
				Layer:    s.Layer,
				X:        s.X * mmPerMil,
				Y:        s.Y * mmPerMil,
				HeightMM: s.FontSize * mmPerMil,
				StrokeMM: strokeMM,
				Visible:  visible,
			})
		}
	}

	return in, nil
}

func boardCompFootprintName(raw any) string {
	switch v := raw.(type) {
	case string:
		return strings.TrimSpace(v)
	case map[string]any:
		for _, k := range []string{"name", "footprintName", "title"} {
			if s, ok := v[k].(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}

func renderJlcDfmReport(rep jlcdfm.Report, w io.Writer) {
	icon := "✅"
	if rep.Verdict == "fail" {
		icon = "❌"
	} else if rep.Verdict == "incomplete" {
		icon = "⚠️"
	}
	header := fmt.Sprintf("%s JLCPCB DFM (%s", icon, rep.Material)
	if rep.SMTProfile != "" {
		header += " + SMT:" + rep.SMTProfile
	}
	header += fmt.Sprintf(") — verdict=%s | pass=%d warn=%d fail=%d unknown=%d",
		rep.Verdict, rep.Summary.Pass, rep.Summary.Warn, rep.Summary.Fail, rep.Summary.Unknown)
	fmt.Fprintln(w, header)
	for _, it := range rep.Items {
		tag := "PASS"
		switch it.Status {
		case "fail":
			tag = "FAIL"
		case "warn":
			tag = "WARN"
		case "unknown":
			tag = "UNKN"
		}
		fmt.Fprintf(w, "  [%s] %-24s  actual=%-28s  std=%s\n", tag, it.ID, it.Actual, it.Standard)
		if it.Reason != "" {
			fmt.Fprintf(w, "         reason: %s\n", it.Reason)
		}
		for i, v := range it.Violations {
			if i >= 5 {
				fmt.Fprintf(w, "         ... and %d more violation(s)\n", it.ViolationCount-i)
				break
			}
			fmt.Fprintf(w, "         - %s\n", v.Message)
		}
	}
	for _, lim := range rep.Limitations {
		fmt.Fprintf(w, "  note: %s\n", lim)
	}
}
