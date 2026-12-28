package app

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"
)

// cmd_memory.go implements the offline `easyeda memory` group for the P0
// interface PoC: schema, validate, search, match, show and reuse-plan. It never
// contacts the daemon, connector, EDA host or network.
func newMemoryCmd(stdout, stderr io.Writer) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "memory",
		Short: "Offline design-memory schema, validation, retrieval and reuse planning",
		Long: `Offline design-memory commands: schema, validate, search, match, show and reuse-plan.

These commands run offline. Capture, seal, reuse-plan and ledger commands write local files.
Match and selected lookups also record local usage events. Records live in
~/.easyeda-agent/design-memory/records (EASYEDA_MEMORY_DIR overrides the root) or
in explicit --library / --trusted-library directories. Only builtin and trusted
library origins can use attestation.json for "attested"; local and imported copies
never can.`,
		Example: `  easyeda memory schema target-facts
  easyeda memory schema reuse
  easyeda memory validate ./fixtures/records/dm_0123456789abcdef --json
  easyeda memory search --library ./fixtures --text ldo --json
  easyeda memory match --library ./fixtures --requirements req.json --top 3 --json
  easyeda memory show dm_0123456789abcdef --unit ldo-3v3 --json
  easyeda memory reuse-plan --library ./fixtures --memory dm_0123456789abcdef --unit ldo-3v3 --requirements req.json --out reuse.json --json`,
	}
	capture := &cobra.Command{
		Use:   "capture",
		Short: "Create a capture workspace and register original tool outputs as evidence",
		Long:  `Offline capture workspace commands: init creates capture.json and notes templates; add copies an original output into raw/ and appends a typed evidence proof.`,
	}
	capture.AddCommand(newMemoryCaptureInitCmd(stdout), newMemoryCaptureAddCmd(stdout))
	cmd.AddCommand(
		newMemorySchemaCmd(stdout),
		newMemoryValidateCmd(stdout),
		newMemorySearchCmd(stdout),
		newMemoryMatchCmd(stdout),
		newMemoryShowCmd(stdout),
		newMemoryReusePlanCmd(stdout),
		capture,
		newMemorySealCmd(stdout),
		newMemoryOutcomeCmd(stdout),
		newMemoryUsageCmd(stdout),
	)
	return cmd
}

type memoryCommonFlags struct {
	libraries        []string
	trustedLibraries []string
	json             bool
}

func addMemoryLibraryFlags(cmd *cobra.Command, flags *memoryCommonFlags) {
	cmd.Flags().StringArrayVar(&flags.libraries, "library", nil, "additional read-only memory library directory (untrusted origin; repeatable)")
	cmd.Flags().StringArrayVar(&flags.trustedLibraries, "trusted-library", nil, "explicitly trusted read-only memory library directory (may grant attested; repeatable)")
	cmd.Flags().BoolVar(&flags.json, "json", false, "emit machine-readable JSON")
}

func memoryWriteJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

func memoryJSONError(stdout io.Writer, jsonOut bool, code int, err error) error {
	if jsonOut {
		if e := memoryWriteJSON(stdout, map[string]any{"ok": false, "code": code, "error": err.Error()}); e != nil {
			return e
		}
		return nil
	}
	return err
}

func memoryParseCSV(values []string) []string {
	var out []string
	for _, v := range values {
		for _, part := range strings.Split(v, ",") {
			if p := strings.TrimSpace(part); p != "" {
				out = append(out, p)
			}
		}
	}
	return out
}

func memoryFormatError(format string, args ...any) error {
	return fmt.Errorf(format, args...)
}
