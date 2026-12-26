package app

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"
)

func newMemoryValidateCmd(stdout io.Writer) *cobra.Command {
	var flags memoryCommonFlags
	cmd := &cobra.Command{
		Use:   "validate <record-dir|id>",
		Short: "Validate a design-memory record offline (schema, hashes, status, evidence basis)",
		Long: `Validate one record directory, or resolve a dm_<16 hex> id from the local library
or --library/--trusted-library directories. Checks manifest shape, file SHA-256,
canonical content ID, derived record status, unit/reuse schema, evidence references,
live-verification gates and locally-replayable vs attested evidence basis.

The original evidence store is ~/.easyeda-agent/design-memory/evidence (root
overridable with EASYEDA_MEMORY_DIR). No network, daemon or EDA call is made.

Exit codes: 0 valid (locally-replayable or attested), 3 invalid/incomplete evidence
basis, 1 usage or IO error.`,
		Example: `  easyeda memory validate /path/to/records/dm_0123456789abcdef --json
  easyeda memory validate dm_0123456789abcdef --library /path/to/fixtures --json`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			rec, res, err := memoryResolveRecord(args[0], flags.libraries, flags.trustedLibraries, memoryDefaultEvidenceDir())
			if err != nil {
				return err
			}
			if rec == nil && len(res.Issues) > 0 && strings.HasPrefix(res.Issues[0], "record-not-found:") {
				return fmt.Errorf("%s", res.Issues[0])
			}
			if flags.json {
				if err := memoryWriteJSON(stdout, res); err != nil {
					return err
				}
			} else {
				valid := "invalid"
				if res.Valid {
					valid = "valid"
				}
				fmt.Fprintf(stdout, "memory validate: %s (%s)\n", res.ID, valid)
				fmt.Fprintf(stdout, "  path: %s\n  origin: %s\n  declaredStatus: %s\n  derivedStatus: %s\n  evidenceBasis: %s\n",
					res.Path, res.Origin, res.DeclaredStatus, res.RecordStatus, res.EvidenceBasis)
				for _, r := range res.EvidenceReasons {
					fmt.Fprintf(stdout, "  evidence: %s\n", r)
				}
				for _, w := range res.Warnings {
					fmt.Fprintf(stdout, "  warning: %s\n", w)
				}
				for _, issue := range res.Issues {
					fmt.Fprintf(stdout, "  issue: %s\n", issue)
				}
			}
			if !res.Valid {
				return exitCodeError{3}
			}
			return nil
		},
	}
	addMemoryLibraryFlags(cmd, &flags)
	return cmd
}
