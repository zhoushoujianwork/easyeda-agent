package app

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/zhoushoujianwork/easyeda-agent/internal/connectivity"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/schnetaudit"
)

// newSchNetAuditCmd registers `easyeda sch net-audit` — cross-page single-connection /
// dangling-net detection and power-net propagation audit.
func newSchNetAuditCmd(cfg *appConfig, window *string, stdout, stderr io.Writer) *cobra.Command {
	var (
		fromPath           string
		allPages           bool
		page               string
		minComponents      int
		maxShuntOhm        float64
		powerNetRules      []string
		powerPinRules      []string
		noPowerPropagation bool
		noShortMerge       bool
		strict             bool
		asJSON             bool
	)

	c := &cobra.Command{
		Use:   "net-audit",
		Short: "Audit cross-page single-component/dangling nets and trace power-net propagation",
		Long: "Inspect schematic connectivity across pages to detect:\n" +
			"  - unreferenced-power-net: typo/orphan power rail with only 1 connected pin (e.g. MCU_3V3123)\n" +
			"  - single-pin-net: named non-power net with only 1 connected pin across all pages\n" +
			"  - single-component-net: named non-power net touching fewer than --min-components parts\n" +
			"  - dangling-pin: unconnected pin without an explicit NC marker\n\n" +
			"Short-Symbol / NetTie 2-pin bridges merge their endpoint nets into one electrical group\n" +
			"without inflating component counts. Power-net discovery combines net roles, glob rules,\n" +
			"and fixed-point pass-through propagation across 2-pin inductors/ferrite beads (L/FB)\n" +
			"and low-ohm shunt resistors (< --max-shunt-ohm, default 1.0 Ohm).\n\n" +
			"Offline mode (--from) reads Connectivity IR v1.4 produced by `sch connectivity --all-pages`.",
		Example: "  # Offline audit from exported connectivity IR\n" +
			"  easyeda sch net-audit --from connectivity.json --json\n\n" +
			"  # Live cross-page audit on the active project\n" +
			"  easyeda sch net-audit --project ceshi --all-pages\n\n" +
			"  # Strict gate mode with custom power net rule\n" +
			"  easyeda sch net-audit --from connectivity.json --power-net-rule 'VBAT_*' --strict",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			var connDoc connectivity.Document
			if strings.TrimSpace(fromPath) != "" {
				blob, err := os.ReadFile(fromPath)
				if err != nil {
					return fmt.Errorf("sch net-audit: read --from %s: %w", fromPath, err)
				}
				if err := json.Unmarshal(blob, &connDoc); err != nil {
					return fmt.Errorf("sch net-audit: parse %s: %w", fromPath, err)
				}
			} else {
				var err error
				if allPages && page == "" {
					connDoc, err = collectSchConnectivityAllPages(cfg, *window)
					if err != nil {
						return err
					}
				} else {
					connDoc, err = fetchSinglePageConnectivity(cfg, window, page)
					if err != nil {
						return err
					}
				}
			}

			auditDoc := connectivityToAuditDoc(connDoc)
			opt := schnetaudit.DefaultOptions()
			opt.MinComponents = minComponents
			opt.MaxShuntOhm = maxShuntOhm
			opt.PropagatePower = !noPowerPropagation
			opt.MergeShortSymbols = !noShortMerge
			opt.Strict = strict
			if len(powerNetRules) > 0 {
				opt.PowerNetPatterns = append(opt.PowerNetPatterns, powerNetRules...)
			}
			if len(powerPinRules) > 0 {
				opt.PowerPinPatterns = append(opt.PowerPinPatterns, powerPinRules...)
			}

			rep := schnetaudit.Audit(auditDoc, opt)
			if asJSON {
				b, err := json.MarshalIndent(rep, "", "  ")
				if err != nil {
					return err
				}
				if _, err := fmt.Fprintln(stdout, string(b)); err != nil {
					return err
				}
			} else {
				renderSchNetAuditReport(rep, stdout)
			}

			if !rep.OK {
				return fmt.Errorf("sch net-audit: verdict=%s (errors=%d warnings=%d)",
					rep.Verdict, rep.Summary.Errors, rep.Summary.Warnings)
			}
			return nil
		},
	}

	c.Flags().StringVar(&fromPath, "from", "", "offline Connectivity IR JSON file (from sch connectivity --all-pages)")
	c.Flags().BoolVar(&allPages, "all-pages", true, "audit across all schematic pages in live mode")
	c.Flags().StringVar(&page, "page", "", "audit only one named/UUID schematic page in live mode")
	c.Flags().IntVar(&minComponents, "min-components", 2, "minimum distinct non-short components expected on a named signal net")
	c.Flags().Float64Var(&maxShuntOhm, "max-shunt-ohm", 1.0, "maximum resistance (Ohm) for 2-pin resistor power pass-through propagation")
	c.Flags().StringSliceVar(&powerNetRules, "power-net-rule", nil, "additional glob pattern(s) for power nets (e.g. 'MOTOR_PWR*')")
	c.Flags().StringSliceVar(&powerPinRules, "power-pin-rule", nil, "additional glob pattern(s) for power pins (e.g. 'U*.SW')")
	c.Flags().BoolVar(&noPowerPropagation, "no-power-propagation", false, "disable power propagation across 2-pin L/FB and shunt resistors")
	c.Flags().BoolVar(&noShortMerge, "no-short-merge", false, "disable net merging across 2-pin short/net-tie symbols")
	c.Flags().BoolVar(&strict, "strict", false, "treat warnings (single-pin / single-component / dangling-pin) as failures")
	c.Flags().BoolVar(&asJSON, "json", false, "output structured JSON report")
	return c
}

func fetchSinglePageConnectivity(cfg *appConfig, window *string, page string) (connectivity.Document, error) {
	if page != "" {
		scope, err := switchToPage(cfg, *window, page)
		if err != nil {
			return connectivity.Document{}, err
		}
		defer func() { _ = scope.restore(cfg) }()
		*window = scope.window
	}
	raw, err := requestAction(cfg, "schematic.read", *window, map[string]any{"includeCheck": false})
	if err != nil {
		return connectivity.Document{}, err
	}
	pinRaw, err := requestAction(cfg, "schematic.components.list", *window, map[string]any{
		"includePins": true, "includeBBox": true, "includeDeviceIdentity": true,
	})
	if err != nil {
		return connectivity.Document{}, err
	}
	readResult := raw.Result
	if parts, ok := pinRaw.Result["components"]; ok {
		readResult["components"] = parts
	}
	doc, err := connectivity.FromRead(readResult)
	if err != nil {
		return connectivity.Document{}, err
	}
	if raw.Context != nil {
		doc.ProjectID = raw.Context.ProjectUUID
		doc.DocumentID = raw.Context.DocumentUUID
	}
	return doc, nil
}

func connectivityToAuditDoc(in connectivity.Document) schnetaudit.Document {
	out := schnetaudit.Document{
		ProjectID:  in.ProjectID,
		DocumentID: in.DocumentID,
	}
	for _, c := range in.Components {
		pageName := c.PageName
		if pageName == "" && len(c.SubParts) > 0 {
			pageName = c.SubParts[0].PageName
		}
		pins := make([]schnetaudit.Pin, 0, len(c.Pins))
		for _, p := range c.Pins {
			pins = append(pins, schnetaudit.Pin{
				Number:      p.Number,
				Name:        p.Name,
				Type:        p.Type,
				NoConnected: p.NoConnected,
			})
		}
		out.Components = append(out.Components, schnetaudit.Component{
			ID:       c.ID,
			Ref:      c.Ref,
			Name:     c.Device.Name,
			Value:    c.Device.Name,
			Role:     c.Role,
			PageName: pageName,
			Pins:     pins,
		})
	}
	for _, n := range in.Nets {
		out.Nets = append(out.Nets, schnetaudit.Net{
			ID:    n.ID,
			Name:  n.Name,
			Scope: n.Scope,
			Role:  n.Role,
		})
	}
	for _, conn := range in.Connections {
		out.Connections = append(out.Connections, schnetaudit.Connection{
			ComponentID: conn.ComponentID,
			PinNumber:   conn.PinNumber,
			NetID:       conn.NetID,
		})
	}
	return out
}

func renderSchNetAuditReport(rep schnetaudit.Report, w io.Writer) {
	icon := "✅"
	if rep.Verdict == "fail" {
		icon = "❌"
	} else if rep.Verdict == "warn" {
		icon = "⚠️"
	}
	fmt.Fprintf(w, "%s Schematic Net Audit — verdict=%s | comps=%d (shorts=%d) nets=%d power=%d (propagated=%d) | errors=%d warnings=%d\n",
		icon, rep.Verdict, rep.Summary.EffectiveComponents, rep.Summary.ShortSymbols,
		rep.Summary.Nets, rep.Summary.PowerNets, rep.Summary.PropagatedPowerNets,
		rep.Summary.Errors, rep.Summary.Warnings)
	if len(rep.PowerNets) > 0 {
		fmt.Fprintln(w, "  Power nets:")
		for _, p := range rep.PowerNets {
			extra := p.Source
			if len(p.ViaComponents) > 0 {
				extra += " via " + strings.Join(p.ViaComponents, " -> ") + " (from " + p.OriginNet + ")"
			} else if p.MatchedRule != "" {
				extra += " (" + p.MatchedRule + ")"
			}
			fmt.Fprintf(w, "    - %-20s [%s] comps=%d pins=%d\n", p.Net, extra, p.ComponentCount, p.PinCount)
		}
	}
	if len(rep.Findings) > 0 {
		fmt.Fprintln(w, "  Findings:")
		for _, f := range rep.Findings {
			fmt.Fprintf(w, "    [%s] %-23s %s\n", strings.ToUpper(f.Severity), f.Code, f.Message)
		}
	}
}
