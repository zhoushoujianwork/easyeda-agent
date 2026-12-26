package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/zhoushoujianwork/easyeda-agent/internal/designmemory"
	"github.com/zhoushoujianwork/easyeda-agent/internal/version"
)

var memoryFailureClasses = map[string]bool{
	"compatibility": true, "binding": true, "pin-mismatch": true, "layout-conflict": true,
	"routing-failed": true, "readback-mismatch": true, "tool-defect": true,
	"requirement-gap": true, "other": true,
}

func memoryLedgerPath(name string) string {
	return filepath.Join(memoryDefaultHome(), "ledger", name)
}

func memoryAppendLedger(name string, line any) error {
	path := memoryLedgerPath(name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := jsonMarshalCompactNoEscape(line)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Write(append(b, '\n')); err != nil {
		return err
	}
	return nil
}

func jsonMarshalCompactNoEscape(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// memoryRecordUsageAuto appends a best-effort local observation event. It is
// intentionally non-fatal for read-only planning/search commands and never
// stores project identities, paths or raw requirement text.
func memoryRecordUsageAuto(event string, fields map[string]any) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	idParts := []any{now, event}
	line := map[string]any{
		"schemaVersion": 1,
		"kind":          "usage",
		"at":            now,
		"event":         event,
	}
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if k == "schemaVersion" || k == "kind" || k == "id" || k == "at" || k == "event" {
			continue
		}
		line[k] = fields[k]
		idParts = append(idParts, fields[k])
	}
	line["id"] = memoryNewLedgerID("use_", idParts...)
	_ = memoryAppendLedger("usage.jsonl", line)
}

func memoryNewLedgerID(prefix string, parts ...any) string {
	b, _ := designmemory.CanonicalJSON(map[string]any{"parts": parts, "ns": time.Now().UnixNano()})
	return prefix + memorySHA256Hex(b)[:16]
}

type memoryOutcomeLine struct {
	SchemaVersion        int      `json:"schemaVersion"`
	Kind                 string   `json:"kind"`
	ID                   string   `json:"id"`
	RecordedAt           string   `json:"recordedAt"`
	RecordID             string   `json:"recordId"`
	UnitIDs              []string `json:"unitIds"`
	MemoryContentSha256  string   `json:"memoryContentSha256,omitempty"`
	ReusePlanSha256      string   `json:"reusePlanSha256,omitempty"`
	TargetContextSha256  string   `json:"targetContextSha256,omitempty"`
	Result               string   `json:"result"`
	Stage                string   `json:"stage"`
	SuggestedAttribution string   `json:"suggestedAttribution,omitempty"`
	Attribution          string   `json:"attribution,omitempty"`
	AttributionSource    string   `json:"attributionSource,omitempty"`
	FailureClass         string   `json:"failureClass,omitempty"`
	Note                 string   `json:"note,omitempty"`
	EvidenceRefs         []string `json:"evidenceRefs,omitempty"`
	CLIVersion           string   `json:"cliVersion,omitempty"`
}

func memorySuggestAttribution(overalls []string, stage, failureClass string) designmemory.Attribution {
	switch failureClass {
	case "tool-defect":
		return designmemory.AttributionToolDefect
	case "requirement-gap":
		return designmemory.AttributionRequirementGap
	}
	hasCompat, hasUnknown, hasIncompat := false, false, false
	for _, o := range overalls {
		switch o {
		case string(designmemory.VerdictCompatible), string(designmemory.VerdictCompatibleWithAdaptation):
			hasCompat = true
		case string(designmemory.VerdictUnknown):
			hasUnknown = true
		case string(designmemory.VerdictIncompatible):
			hasIncompat = true
		}
	}
	if failureClass == "routing-failed" || failureClass == "layout-conflict" || failureClass == "readback-mismatch" {
		if hasCompat {
			return designmemory.AttributionRecordDefect
		}
		if hasIncompat {
			return designmemory.AttributionTargetMismatch
		}
		if hasUnknown {
			return designmemory.AttributionRequirementGap
		}
	}
	if hasIncompat && !hasCompat {
		return designmemory.AttributionTargetMismatch
	}
	if hasUnknown && !hasCompat {
		return designmemory.AttributionRequirementGap
	}
	switch stage {
	case memoryStageLayoutPlan, memoryStageRouting, memoryStageReadbackDiff:
		if hasCompat {
			return designmemory.AttributionRecordDefect
		}
	}
	return designmemory.AttributionUnknown
}

func memoryParseReusePlanForLedger(path string) (map[string]any, string, []string, []string, string, string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, "", nil, nil, "", "", fmt.Errorf("read reuse plan: %w", err)
	}
	parsed, err := memoryDecodeAny(raw)
	if err != nil {
		return nil, "", nil, nil, "", "", fmt.Errorf("reuse plan JSON: %w", err)
	}
	plan, ok := parsed.(map[string]any)
	if !ok {
		return nil, "", nil, nil, "", "", fmt.Errorf("reuse plan must be a JSON object")
	}
	memID, _ := plan["memoryId"].(string)
	if !designmemory.ValidRecordID(memID) {
		return nil, "", nil, nil, "", "", fmt.Errorf("reuse plan memoryId is invalid: %q", memID)
	}
	unitsRaw, ok := plan["units"].([]any)
	if !ok || len(unitsRaw) == 0 {
		return nil, "", nil, nil, "", "", fmt.Errorf("reuse plan has no units")
	}
	unitIDs := []string{}
	overalls := []string{}
	for i, u := range unitsRaw {
		um, ok := u.(map[string]any)
		if !ok {
			return nil, "", nil, nil, "", "", fmt.Errorf("reuse plan units[%d] must be an object", i)
		}
		uid, _ := um["unitId"].(string)
		if strings.TrimSpace(uid) == "" {
			return nil, "", nil, nil, "", "", fmt.Errorf("reuse plan units[%d] missing unitId", i)
		}
		unitIDs = append(unitIDs, uid)
		overall, _ := um["overall"].(string)
		overalls = append(overalls, overall)
	}
	contentSHA, _ := plan["memoryContentSha256"].(string)
	targetSHA, _ := plan["targetContextSha256"].(string)
	return plan, memID, unitIDs, overalls, contentSHA, targetSHA, nil
}

func newMemoryOutcomeCmd(stdout io.Writer) *cobra.Command {
	group := &cobra.Command{
		Use:   "outcome",
		Short: "Append reuse outcome/inspection records to the local outcome ledger",
		Long:  `Offline append-only outcome ledger commands. outcome record writes one result line; outcome audit appends a correction line without rewriting history.`,
	}
	group.AddCommand(newMemoryOutcomeRecordCmd(stdout), newMemoryOutcomeAuditCmd(stdout))
	return group
}

func newMemoryOutcomeRecordCmd(stdout io.Writer) *cobra.Command {
	var reusePath, result, stage, attribution, failureClass, note string
	var evidencePaths []string
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "record --reuse <reuse.json> --result success|failed|aborted --stage <stage> [--attribution <attr>] ...",
		Short: "Append one reuse outcome line with tool-suggested and confirmed attribution",
		Long: `Append one outcome line to <memory root>/ledger/outcomes.jsonl. The tool derives
suggestedAttribution from the reuse plan verdicts, stage and failure class; an
explicit --attribution confirms or overrides it. For failed outcomes attribution
defaults to a confident suggestion (auto-confirmed), otherwise stays unknown so
unconfirmed failures never penalize a record silently. Evidence files are
stored only as sha256 references; no project UUID or raw text is written.`,
		Example: `  easyeda memory outcome record --reuse reuse.json --result success --stage readback-diff --json
  easyeda memory outcome record --reuse reuse.json --result failed --stage routing --failure-class routing-failed --note "GND fanout conflict" --json
  easyeda memory outcome record --reuse reuse.json --result failed --stage layout-plan --attribution record-defect --json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !designmemory.ValidStage(designmemory.Stage(stage)) {
				return memoryFormatError("invalid --stage %q", stage)
			}
			if result != "success" && result != "failed" && result != "aborted" {
				return memoryFormatError("invalid --result %q (success|failed|aborted)", result)
			}
			if failureClass != "" && !memoryFailureClasses[failureClass] {
				return memoryFormatError("invalid --failure-class %q", failureClass)
			}
			if attribution != "" && !designmemory.ValidAttribution(designmemory.Attribution(attribution)) {
				return memoryFormatError("invalid --attribution %q", attribution)
			}
			plan, memID, unitIDs, overalls, contentSHA, targetSHA, err := memoryParseReusePlanForLedger(reusePath)
			_ = plan
			if err != nil {
				return err
			}
			planRaw, _ := os.ReadFile(reusePath)
			line := memoryOutcomeLine{
				SchemaVersion: 1, Kind: "outcome", RecordedAt: time.Now().UTC().Format(time.RFC3339Nano),
				RecordID: memID, UnitIDs: unitIDs, MemoryContentSha256: contentSHA,
				ReusePlanSha256: memorySHA256Hex(planRaw), TargetContextSha256: targetSHA,
				Result: result, Stage: stage, FailureClass: failureClass, Note: note,
				CLIVersion: version.Version,
			}
			// Deterministic id derived after timestamp/result fields are set.
			line.ID = memoryNewLedgerID("out_", line.RecordedAt, memID, unitIDs, result, stage, failureClass, note)
			if result == "failed" {
				suggested := memorySuggestAttribution(overalls, stage, failureClass)
				line.SuggestedAttribution = string(suggested)
				if attribution != "" {
					line.Attribution = attribution
					if attribution == string(suggested) {
						line.AttributionSource = "confirmed"
					} else {
						line.AttributionSource = "overridden"
					}
				} else if suggested != designmemory.AttributionUnknown {
					line.Attribution = string(suggested)
					line.AttributionSource = "auto-confirmed"
				} else {
					line.Attribution = string(designmemory.AttributionUnknown)
					line.AttributionSource = "unknown"
				}
			} else if attribution != "" {
				line.Attribution = attribution
				line.AttributionSource = "confirmed"
			}
			for _, p := range evidencePaths {
				raw, err := os.ReadFile(p)
				if err != nil {
					return fmt.Errorf("read evidence file: %w", err)
				}
				line.EvidenceRefs = append(line.EvidenceRefs, "sha256:"+memorySHA256Hex(raw))
			}
			if err := memoryAppendLedger("outcomes.jsonl", line); err != nil {
				return err
			}
			memoryRecordUsageAuto("outcome-recorded", map[string]any{
				"outcomeId": line.ID,
				"memoryId":  line.RecordID,
				"unitIds":   line.UnitIDs,
				"result":    line.Result,
				"stage":     line.Stage,
			})
			if jsonOut {
				return memoryWriteJSON(stdout, line)
			}
			fmt.Fprintf(stdout, "outcome %s recorded: %s/%s attribution=%s (%s)\n", line.ID, line.RecordID, stage, line.Attribution, line.AttributionSource)
			return nil
		},
	}
	cmd.Flags().StringVar(&reusePath, "reuse", "", "reuse plan JSON path (required)")
	cmd.Flags().StringVar(&result, "result", "", "success|failed|aborted (required)")
	cmd.Flags().StringVar(&stage, "stage", "", "trajectory stage (required)")
	cmd.Flags().StringVar(&attribution, "attribution", "", "confirmed/overridden attribution")
	cmd.Flags().StringVar(&failureClass, "failure-class", "", "failure classification")
	cmd.Flags().StringVar(&note, "note", "", "short note (no private paths or identities)")
	cmd.Flags().StringArrayVar(&evidencePaths, "evidence", nil, "evidence file to hash as sha256 reference (repeatable)")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "emit JSON outcome line")
	_ = cmd.MarkFlagRequired("reuse")
	_ = cmd.MarkFlagRequired("result")
	_ = cmd.MarkFlagRequired("stage")
	return cmd
}

func newMemoryOutcomeAuditCmd(stdout io.Writer) *cobra.Command {
	var outcomeID, attribution, note string
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "audit --outcome <outcome-id> --attribution <attr> [--note <text>]",
		Short: "Append a correction line for an existing outcome without rewriting history",
		Long: `Read <memory root>/ledger/outcomes.jsonl, locate the outcome id, and append a
correction event carrying the corrected attribution. Original lines are never
modified; statistics use the latest valid correction.`,
		Example: `  easyeda memory outcome audit --outcome out_0123456789abcdef --attribution record-defect --note "independent review" --json`,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(outcomeID) == "" {
				return memoryFormatError("--outcome is required")
			}
			if !designmemory.ValidAttribution(designmemory.Attribution(attribution)) {
				return memoryFormatError("invalid --attribution %q", attribution)
			}
			raw, err := os.ReadFile(memoryLedgerPath("outcomes.jsonl"))
			if err != nil {
				return fmt.Errorf("read outcome ledger: %w", err)
			}
			var original *memoryOutcomeLine
			for _, lineText := range strings.Split(string(raw), "\n") {
				lineText = strings.TrimSpace(lineText)
				if lineText == "" {
					continue
				}
				var line map[string]any
				if err := json.Unmarshal([]byte(lineText), &line); err != nil {
					return fmt.Errorf("outcome ledger malformed line: %w", err)
				}
				if line["kind"] == "outcome" && line["id"] == outcomeID {
					var ol memoryOutcomeLine
					if err := json.Unmarshal([]byte(lineText), &ol); err != nil {
						return err
					}
					original = &ol
					break
				}
			}
			if original == nil {
				return fmt.Errorf("outcome %q not found in %s", outcomeID, memoryLedgerPath("outcomes.jsonl"))
			}
			now := time.Now().UTC().Format(time.RFC3339Nano)
			corr := map[string]any{
				"schemaVersion": 1,
				"kind":          "correction",
				"id":            memoryNewLedgerID("outc_", now, outcomeID, attribution, note),
				"recordedAt":    now,
				"corrects":      outcomeID,
				"attribution":   attribution,
				"recordId":      original.RecordID,
				"unitIds":       original.UnitIDs,
			}
			if note != "" {
				corr["note"] = note
			}
			if err := memoryAppendLedger("outcomes.jsonl", corr); err != nil {
				return err
			}
			if jsonOut {
				return memoryWriteJSON(stdout, corr)
			}
			fmt.Fprintf(stdout, "correction %s appended for %s -> %s\n", corr["id"], outcomeID, attribution)
			return nil
		},
	}
	cmd.Flags().StringVar(&outcomeID, "outcome", "", "outcome id to correct (required)")
	cmd.Flags().StringVar(&attribution, "attribution", "", "corrected attribution (required)")
	cmd.Flags().StringVar(&note, "note", "", "audit note")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "emit JSON correction line")
	_ = cmd.MarkFlagRequired("outcome")
	_ = cmd.MarkFlagRequired("attribution")
	return cmd
}

func newMemoryUsageCmd(stdout io.Writer) *cobra.Command {
	group := &cobra.Command{
		Use:   "usage",
		Short: "Append local usage observation events (ignored / guidance-used)",
		Long:  `Append-only local usage ledger for value experiments. Events carry only hashes, ids and enums; no project identity or raw requirements.`,
	}
	var event, memoryID, unitID, reusePath, note string
	var jsonOut bool
	record := &cobra.Command{
		Use:   "record --event ignored|guidance-used --memory <id> --unit <unit-id> [--reuse <reuse.json>]",
		Short: "Record that a candidate unit was ignored or that guidance was used",
		Long:  `Append one event to <memory root>/ledger/usage.jsonl. Usage events never affect verdicts or ranking; they only support value observation.`,
		Example: `  easyeda memory usage record --event ignored --memory dm_a227e638de118b36 --unit ldo-3v3 --note "target needs low noise" --json
  easyeda memory usage record --event guidance-used --memory dm_a227e638de118b36 --unit ldo-3v3 --reuse reuse.json --json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if event != "ignored" && event != "guidance-used" {
				return memoryFormatError("invalid --event %q (ignored|guidance-used)", event)
			}
			if !designmemory.ValidRecordID(memoryID) || strings.TrimSpace(unitID) == "" {
				return memoryFormatError("--memory must be a dm_<16 hex> id and --unit is required")
			}
			now := time.Now().UTC().Format(time.RFC3339Nano)
			line := map[string]any{
				"schemaVersion": 1,
				"kind":          "usage",
				"id":            memoryNewLedgerID("use_", now, event, memoryID, unitID, note),
				"at":            now,
				"event":         event,
				"memoryId":      memoryID,
				"unitId":        unitID,
			}
			if reusePath != "" {
				raw, err := os.ReadFile(reusePath)
				if err != nil {
					return fmt.Errorf("read reuse plan: %w", err)
				}
				line["reusePlanSha256"] = memorySHA256Hex(raw)
			}
			if note != "" {
				line["note"] = note
			}
			if err := memoryAppendLedger("usage.jsonl", line); err != nil {
				return err
			}
			if jsonOut {
				return memoryWriteJSON(stdout, line)
			}
			fmt.Fprintf(stdout, "usage %s recorded: %s %s/%s\n", line["id"], event, memoryID, unitID)
			return nil
		},
	}
	record.Flags().StringVar(&event, "event", "", "ignored|guidance-used (required)")
	record.Flags().StringVar(&memoryID, "memory", "", "memory record id (required)")
	record.Flags().StringVar(&unitID, "unit", "", "unit id (required)")
	record.Flags().StringVar(&reusePath, "reuse", "", "optional reuse plan JSON to hash")
	record.Flags().StringVar(&note, "note", "", "short note")
	record.Flags().BoolVar(&jsonOut, "json", false, "emit JSON event line")
	_ = record.MarkFlagRequired("event")
	_ = record.MarkFlagRequired("memory")
	_ = record.MarkFlagRequired("unit")
	group.AddCommand(record)
	return group
}
