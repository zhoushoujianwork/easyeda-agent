package app

import (
	"fmt"
	"io"

	"github.com/spf13/cobra"
)

func newPcbLayoutEvalCmd(stdout, stderr io.Writer) *cobra.Command {
	var casesDir, onlyCase, outPath string
	cmd := &cobra.Command{
		Use:   "eval",
		Short: "Run offline PCB solver cases with an independent witness verdict",
		Long: `Evaluate solver cases under the same input, request, expectation and budget.

Each case directory contains board.json, request.json, expect.json and optionally
witness.json. The report records solve status, candidate metrics, the production
pcbsolve.Check result and an independent witness verdict that never calls the
production solver. Offline only: no editor, daemon, files outside --cases/--out
or GUI state is used. A witness verdict of "unsupported" is a failure, not a pass.
Correctness here is not global optimality and does not replace live EDA checks.`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if casesDir == "" || outPath == "" {
				return fmt.Errorf("--cases and --out are required")
			}
			report, err := runPCBLayoutEval(casesDir, onlyCase)
			if err != nil {
				return err
			}
			if err := writeJSONAtomic(outPath, report); err != nil {
				return err
			}
			fmt.Fprintf(stderr, "pcb layout eval: %s; %d/%d case(s) passed → %s\n",
				report.Status, report.Summary.Passed, report.Summary.Cases, outPath)
			fmt.Fprintln(stdout, outPath)
			if report.Status != "pass" {
				return fmt.Errorf("eval %s: %d of %d case(s) failed", report.Status, report.Summary.Failed, report.Summary.Cases)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&casesDir, "cases", "", "directory of case subdirectories")
	cmd.Flags().StringVar(&outPath, "out", "", "evaluation report JSON")
	cmd.Flags().StringVar(&onlyCase, "case", "", "run only one named case directory")
	return cmd
}
