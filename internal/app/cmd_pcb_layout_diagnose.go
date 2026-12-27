package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/spf13/cobra"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbsolve"
)

// newPcbLayoutDiagnoseCmd is an offline, read-only diagnosis for one fixed
// placement. It never moves components and cannot dispatch an editor write.
func newPcbLayoutDiagnoseCmd(stdout, stderr io.Writer) *cobra.Command {
	var boardPath, fromPath, outPath, lanePlanPath string
	var laneAuto bool
	var timeout time.Duration
	var laneAutoAttempts int
	cmd := &cobra.Command{
		Use:   "diagnose",
		Short: "Explain fixed-placement routeability demand by demand (offline, read-only)",
		Long: `Evaluate every declared demand at the current fixed placement and write a
structured reason report: pass/incomplete/fail, routed and unrouted demands,
conflicts with aggregated categories and advice, blockers, mechanical findings,
bounded cell-capacity diagnostics, plane-demand counts and budget use.
Layout groups with offsets or translationSearch are rejected because this
command diagnoses the current placement only; use 'pcb layout solve' when a
movable group must be searched.

--lane-plan additionally runs the opt-in lane planner with explicit per-demand
layers, optional no-via restrictions and optional exact fallback. --lane-auto
runs the same planner with bounded conflict-driven re-layer (default pitch 20
mil, ExactFallback enabled unless --lane-plan overrides options). The effective
status is "pass" for a passing default diagnosis or "lane-pass" when the lane
plan is complete and independently checked; the CLI exits zero for either.`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if boardPath == "" || fromPath == "" || outPath == "" {
				return fmt.Errorf("--board, --from and --out are required")
			}
			if laneAutoAttempts < 1 || laneAutoAttempts > 32 {
				return fmt.Errorf("--lane-auto-attempts must be between 1 and 32")
			}
			if err := rejectLayoutOutputAliases([]string{boardPath, fromPath, lanePlanPath}, []string{outPath}); err != nil {
				return err
			}
			ctx := context.Background()
			if timeout > 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, timeout)
				defer cancel()
			}
			requestRaw, err := os.ReadFile(fromPath)
			if err != nil {
				return fmt.Errorf("read diagnose request: %w", err)
			}
			var request pcbsolve.Request
			if err := decodeStrict(requestRaw, &request); err != nil {
				return fmt.Errorf("decode diagnose request: %w", err)
			}
			snap, _, err := readSolveBoard(boardPath)
			if err != nil {
				return err
			}
			board, adapterErr := boardSnapshotToModel(snap)
			if adapterErr != nil {
				report := pcbsolve.FixedLayoutDiagnosis{
					SchemaVersion: 1, Status: pcbsolve.Incomplete, EffectiveStatus: pcbsolve.Incomplete,
					Reason: adapterErr.Error(), Budget: request.MaxStates, FixedLayout: true,
					TotalDemands: len(request.Routing.Demands),
				}
				if writeErr := writeJSONAtomic(outPath, report); writeErr != nil {
					return writeErr
				}
				return fmt.Errorf("layout diagnose incomplete: %w", adapterErr)
			}
			var laneConfig *pcbsolve.LanePlanConfig
			if lanePlanPath != "" {
				raw, err := os.ReadFile(lanePlanPath)
				if err != nil {
					return fmt.Errorf("read lane plan: %w", err)
				}
				var cfg pcbsolve.LanePlanConfig
				if err := decodeStrict(raw, &cfg); err != nil {
					return fmt.Errorf("decode lane plan: %w", err)
				}
				laneConfig = &cfg
			}
			if laneAuto && laneConfig == nil {
				laneConfig = &pcbsolve.LanePlanConfig{Pitch: 20, ExactFallback: true}
			}
			report, diagErr := pcbsolve.DiagnoseFixedLayout(ctx, board, request)
			if diagErr != nil {
				if ctx.Err() != nil || errors.Is(diagErr, context.DeadlineExceeded) {
					report.Status, report.Reason = pcbsolve.Incomplete, "timeout: "+diagErr.Error()
					report.EffectiveStatus = pcbsolve.Incomplete
					report.Limitations = append(report.Limitations, "diagnosis stopped at --timeout; bounded partial result")
					if writeErr := writeJSONAtomic(outPath, report); writeErr != nil {
						return writeErr
					}
				}
				return diagErr
			}
			if laneConfig != nil {
				isTimeout := func(err error) bool {
					return ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded)
				}
				writeLaneError := func(prefix string, err error) error {
					report.LaneAdvice = prefix + ": " + err.Error()
					report.Limitations = append(report.Limitations, report.LaneAdvice)
					if isTimeout(err) {
						report.Status = pcbsolve.Incomplete
						report.EffectiveStatus = pcbsolve.Incomplete
						report.Reason = "timeout: " + err.Error()
						report.Limitations = append(report.Limitations, "lane plan stopped at --timeout; bounded partial result")
					} else {
						report.EffectiveStatus = report.Status
					}
					if writeErr := writeJSONAtomic(outPath, report); writeErr != nil {
						return writeErr
					}
					return fmt.Errorf("%s: %w", prefix, err)
				}
				if laneAuto {
					auto, err := pcbsolve.AutoRouteLanePlan(ctx, board, request, *laneConfig, laneAutoAttempts)
					report.LaneAttempts = auto.Attempts
					report.LaneRelayered = auto.Relayered
					if len(auto.Final.Demands) > 0 || auto.Final.Incomplete || auto.Final.Reason != "" {
						report.Lane = &auto.Final
					}
					if err != nil {
						return writeLaneError("auto lane plan failed", err)
					}
					report.Lane = &auto.Final
					report.LaneAdvice = auto.Advice
				} else {
					lane, err := pcbsolve.RouteLanePlan(ctx, board, request, *laneConfig)
					if len(lane.Demands) > 0 || lane.Incomplete || lane.Reason != "" {
						report.Lane = &lane
					}
					if err != nil {
						return writeLaneError("lane plan failed", err)
					}
					report.Lane = &lane
				}
			}
			report.EffectiveStatus = report.Status
			if report.Status != pcbsolve.Pass && report.Lane != nil && report.Lane.Checked && report.Lane.Complete {
				report.EffectiveStatus = "lane-pass"
			}
			if err := writeJSONAtomic(outPath, report); err != nil {
				return err
			}
			fmt.Fprintf(stderr, "pcb layout diagnose: %s (effective %s); %d/%d demands routed; %d conflict(s); %d/%d states -> %s\n",
				report.Status, report.EffectiveStatus, report.RoutedDemands, report.TotalDemands, len(report.Conflicts), report.States, report.Budget, outPath)
			if report.Status != pcbsolve.Pass && report.EffectiveStatus == "lane-pass" {
				fmt.Fprintln(stderr, "  default fixed-layout diagnosis did not pass, but the lane plan passed independent Check")
			}
			if report.Lane != nil {
				fmt.Fprintf(stderr, "  lane: assigned=%d routed=%d complete=%t checked=%t\n",
					report.Lane.Assigned, report.Lane.Routed, report.Lane.Complete, report.Lane.Checked)
				if report.LaneAdvice != "" {
					fmt.Fprintf(stderr, "  lane advice: %s\n", report.LaneAdvice)
				}
			}
			fmt.Fprintln(stdout, outPath)
			if report.EffectiveStatus != pcbsolve.Pass && report.EffectiveStatus != "lane-pass" {
				return fmt.Errorf("layout diagnose %s: %s", report.Status, report.Reason)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&boardPath, "board", "", "fresh pcb dump --include-copper JSON")
	cmd.Flags().StringVar(&fromPath, "from", "", "strict schemaVersion 1 solve request JSON with layout.groups empty")
	cmd.Flags().StringVar(&outPath, "out", "", "fixed-layout diagnosis report JSON path")
	cmd.Flags().StringVar(&lanePlanPath, "lane-plan", "", "optional opt-in LanePlanConfig JSON for explicit layer planning and ExactFallback")
	cmd.Flags().BoolVar(&laneAuto, "lane-auto", false, "opt-in bounded auto lane layer assignment with conflict-driven re-layer and ExactFallback")
	cmd.Flags().DurationVar(&timeout, "timeout", 0, "optional wall-clock timeout for diagnosis and lane planning (0 = no timeout)")
	cmd.Flags().IntVar(&laneAutoAttempts, "lane-auto-attempts", 8, "maximum bounded re-layer trials for --lane-auto (1..32)")
	return cmd
}
