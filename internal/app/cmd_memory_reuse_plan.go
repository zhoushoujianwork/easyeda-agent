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

	"github.com/spf13/cobra"
	"github.com/zhoushoujianwork/easyeda-agent/internal/designmemory"
)

type memoryReusePlan struct {
	SchemaVersion       int                   `json:"schemaVersion"`
	MemoryID            string                `json:"memoryId"`
	MemoryContentSha256 string                `json:"memoryContentSha256"`
	RecordStatus        string                `json:"recordStatus"`
	EvidenceBasis       string                `json:"evidenceBasis"`
	TargetContextSha256 string                `json:"targetContextSha256"`
	Units               []memoryReuseUnitPlan `json:"units"`
}

type memoryReuseUnitPlan struct {
	UnitID               string                       `json:"unitId"`
	Scope                []string                     `json:"scope"`
	Verdicts             map[string]string            `json:"verdicts"`
	Overall              string                       `json:"overall"`
	Bindings             map[string]map[string]string `json:"bindings"`
	ReuseLevels          map[string]string            `json:"reuseLevels"`
	Adaptations          []memoryReuseAdaptationPlan  `json:"adaptations,omitempty"`
	StageInputs          map[string]any               `json:"stageInputs"`
	Guidance             []memoryReuseGuidance        `json:"guidance,omitempty"`
	RequiredChecks       []string                     `json:"requiredChecks"`
	IgnoredInstancePaths []string                     `json:"ignoredInstancePaths"`
	VerdictReasons       map[string][]string          `json:"verdictReasons,omitempty"`
	OverallReasons       []string                     `json:"overallReasons,omitempty"`
}

type memoryReuseAdaptationPlan struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Slot   string `json:"slot,omitempty"`
	Stage  string `json:"stage,omitempty"`
	Effect string `json:"effect,omitempty"`
}

type memoryReuseGuidance struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

var memoryReuseRequiredChecks = []string{
	"sch design-diff",
	"layout two-round self-check",
	"pcb save/reload/readback",
	"pcb DRC",
	"pcb check",
	"connectivity readback",
}

var memoryReuseIgnoredInstancePaths = []string{
	"layout-plan.pcb.instance",
	"routing.result.copper",
}

func memoryBuildStageInputs(rec *memoryRecord, unit memoryUnit) map[string]any {
	out := map[string]any{}
	stages := mapKeysReuseLevels(unit.ReuseLevels)
	for _, stage := range memorySortStagesByOrder(stages) {
		level := designmemory.ReuseLevel(unit.ReuseLevels[stage])
		switch level {
		case designmemory.ReuseGuidance:
			out[stage] = map[string]any{"mode": "guidance-only"}
		case designmemory.ReuseNotReusable:
			out[stage] = map[string]any{"mode": "not-reused"}
		case designmemory.ReuseDeterministic:
			entry := map[string]any{"unitRef": unit.ID}
			switch stage {
			case memoryStageConnectivity:
				entry["mode"] = "instantiate-then-diff"
			case memoryStageLayoutPlan:
				entry["mode"] = "constraints-only"
			case memoryStageRouting:
				entry["mode"] = "rules-policy"
			default:
				entry["mode"] = "deterministic"
			}
			if doc, ok := rec.Docs[stage]; ok {
				entry["documentSha256"] = doc.CanonicalSHA256
			}
			out[stage] = entry
		}
	}
	if _, ok := out[memoryStageReadbackDiff]; !ok {
		out[memoryStageReadbackDiff] = map[string]any{"mode": "not-reused"}
	}
	return out
}

func memoryBuildReusePlanUnit(rec *memoryRecord, ev *memoryUnitEvaluation) memoryReuseUnitPlan {
	scopeSet := map[string]bool{}
	scope := make([]string, 0, len(ev.Result.DeterministicScope))
	for _, s := range ev.Result.DeterministicScope {
		ss := string(s)
		scope = append(scope, ss)
		scopeSet[ss] = true
	}
	verdicts := map[string]string{}
	reasons := map[string][]string{}
	for s, v := range ev.Result.Verdicts {
		verdicts[string(s)] = string(v)
	}
	for s, rs := range ev.Result.Reasons {
		if len(rs) > 0 {
			reasons[string(s)] = append([]string(nil), rs...)
		}
	}
	bindings := map[string]map[string]string{
		"components": ev.Components,
		"nets":       ev.Nets,
	}
	if bindings["components"] == nil {
		bindings["components"] = map[string]string{}
	}
	if bindings["nets"] == nil {
		bindings["nets"] = map[string]string{}
	}
	adapts := []memoryReuseAdaptationPlan{}
	seenAdapt := map[string]bool{}
	for _, a := range ev.AppliedAdaptations {
		if a.Stage != "" && !scopeSet[a.Stage] {
			continue
		}
		if seenAdapt[a.ID] {
			continue
		}
		seenAdapt[a.ID] = true
		adapts = append(adapts, memoryReuseAdaptationPlan{
			ID: a.ID, Kind: a.Kind, Slot: a.Slot, Stage: a.Stage, Effect: a.Effect,
		})
	}
	sort.Slice(adapts, func(i, j int) bool { return adapts[i].ID < adapts[j].ID })
	guidance := []memoryReuseGuidance{}
	for _, p := range ev.Unit.Preconditions {
		guidance = append(guidance, memoryReuseGuidance{Kind: "precondition", Text: p})
	}
	return memoryReuseUnitPlan{
		UnitID:               ev.Unit.ID,
		Scope:                scope,
		Verdicts:             verdicts,
		Overall:              string(ev.Result.Overall),
		Bindings:             bindings,
		ReuseLevels:          copyStringMap(ev.Unit.ReuseLevels),
		Adaptations:          adapts,
		StageInputs:          memoryBuildStageInputs(rec, ev.Unit),
		Guidance:             guidance,
		RequiredChecks:       append([]string(nil), memoryReuseRequiredChecks...),
		IgnoredInstancePaths: append([]string(nil), memoryReuseIgnoredInstancePaths...),
		VerdictReasons:       reasons,
		OverallReasons:       append([]string(nil), ev.Result.OverallReasons...),
	}
}

func newMemoryReusePlanCmd(stdout io.Writer) *cobra.Command {
	var flags memoryCommonFlags
	var memoryID, requirementsPath, factsPath, connectivityPath, bindingsPath, outPath string
	var unitArgs, stageArgs []string
	cmd := &cobra.Command{
		Use:   "reuse-plan",
		Short: "Build an offline reuse plan for selected memory units and a target requirement",
		Long: `Read one validated memory record and selected units, bind slots with optional
bindings, evaluate the P0 typed predicates/per-stage verdicts and write an offline
reuse plan JSON. It never edits a project, never copies instance coordinates or
copper geometry and never contacts EDA. If --unit is omitted and the record has
exactly one unit, that unit is used. --stage narrows the requested deterministic
scope. Relative guidance/preconditions are listed separately and never affect
the verdict.`,
		Example: `  easyeda memory reuse-plan --library ./fixtures --memory dm_0123456789abcdef --unit ldo-3v3 --requirements req.json --out reuse.json --json
  easyeda memory reuse-plan --memory dm_0123456789abcdef --unit ldo-3v3 --requirements req.json --facts facts.json --bindings bindings.json --stage connectivity --out reuse.json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(memoryID) == "" {
				return memoryFormatError("--memory is required")
			}
			rec, res, err := memoryResolveRecord(memoryID, flags.libraries, flags.trustedLibraries, memoryDefaultEvidenceDir())
			if err != nil {
				return err
			}
			if rec == nil {
				return memoryFormatError("record %q not found: %v", memoryID, res.Issues)
			}
			if !rec.Validation.Valid {
				return memoryFormatError("record %s is invalid: %v", rec.Manifest.ID, rec.Validation.Issues)
			}
			requested, err := memoryResolveRequestedStages(stageArgs)
			if err != nil {
				return err
			}
			q, err := loadMemoryRequirements(requirementsPath, factsPath)
			if err != nil {
				return err
			}
			connectivitySHA := ""
			if connectivityPath != "" {
				raw, err := os.ReadFile(connectivityPath)
				if err != nil {
					return fmt.Errorf("read connectivity: %w", err)
				}
				connectivitySHA = memorySHA256Hex(raw)
			}
			bindingsRaw, bindingsSHA, err := memoryParseBindingsFile(bindingsPath, bindingsPath != "")
			if err != nil {
				return err
			}
			unitsDoc, err := memoryRecordUnitsDoc(rec)
			if err != nil {
				return err
			}
			reuseDoc, err := memoryRecordReuseDoc(rec)
			if err != nil {
				return err
			}
			unitByID := map[string]memoryUnit{}
			for _, u := range unitsDoc.Units {
				unitByID[u.ID] = u
			}
			selected := []string{}
			seen := map[string]bool{}
			for _, raw := range unitArgs {
				for _, id := range strings.Split(raw, ",") {
					id = strings.TrimSpace(id)
					if id == "" || seen[id] {
						continue
					}
					if _, ok := unitByID[id]; !ok {
						return memoryFormatError("unit %q not found in record %s", id, rec.Manifest.ID)
					}
					seen[id] = true
					selected = append(selected, id)
				}
			}
			if len(selected) == 0 {
				if len(unitsDoc.Units) == 1 {
					selected = []string{unitsDoc.Units[0].ID}
				} else {
					return memoryFormatError("--unit is required when the record has %d units", len(unitsDoc.Units))
				}
			}
			plan := memoryReusePlan{
				SchemaVersion:       1,
				MemoryID:            rec.Manifest.ID,
				MemoryContentSha256: rec.SemanticSHA256,
				RecordStatus:        rec.RecordStatus,
				EvidenceBasis:       string(rec.EvidenceBasis),
				TargetContextSha256: memoryQueryContextSHA(q.SHA256, connectivitySHA, bindingsSHA),
			}
			for _, id := range selected {
				u := unitByID[id]
				ev, err := memoryEvaluateUnit(rec, u, reuseDoc, q.Facts, requested, bindingsRaw, bindingsPath != "")
				if err != nil {
					return err
				}
				plan.Units = append(plan.Units, memoryBuildReusePlanUnit(rec, ev))
			}
			if outPath == "" {
				return memoryFormatError("--out is required")
			}
			if dir := filepath.Dir(outPath); dir != "" && dir != "." {
				if err := os.MkdirAll(dir, 0o755); err != nil {
					return fmt.Errorf("create output directory: %w", err)
				}
			}
			if err := writeMemoryPlanFile(outPath, plan); err != nil {
				return err
			}
			planSHA := memorySHA256Hex(jsonMarshalIndentNoEscape(plan))
			for _, u := range plan.Units {
				memoryRecordUsageAuto("candidate-adopted", map[string]any{
					"memoryId":            plan.MemoryID,
					"unitId":              u.UnitID,
					"targetContextSha256": plan.TargetContextSha256,
					"reusePlanSha256":     planSHA,
					"verdict":             u.Overall,
				})
			}
			if flags.json {
				if err := memoryWriteJSON(stdout, plan); err != nil {
					return err
				}
			} else {
				for _, u := range plan.Units {
					fmt.Fprintf(stdout, "reuse-plan %s/%s: overall=%s scope=%s -> %s\n", plan.MemoryID, u.UnitID, u.Overall, strings.Join(u.Scope, ","), outPath)
				}
			}
			return nil
		},
	}
	addMemoryLibraryFlags(cmd, &flags)
	cmd.Flags().StringVar(&memoryID, "memory", "", "memory record id (required)")
	cmd.Flags().StringArrayVar(&unitArgs, "unit", nil, "reusable unit id from units.json (repeatable/comma-separated)")
	cmd.Flags().StringVar(&requirementsPath, "requirements", "", "structured requirements JSON path (required)")
	cmd.Flags().StringVar(&factsPath, "facts", "", "optional target-facts JSON path (overrides requirements.targetFacts)")
	cmd.Flags().StringVar(&connectivityPath, "connectivity", "", "optional target draft connectivity JSON (hashed in PoC)")
	cmd.Flags().StringVar(&bindingsPath, "bindings", "", "optional bindings JSON path")
	cmd.Flags().StringArrayVar(&stageArgs, "stage", nil, "requested deterministic stage scope (repeatable/comma-separated)")
	cmd.Flags().StringVar(&outPath, "out", "", "output reuse plan JSON path (required)")
	_ = cmd.MarkFlagRequired("memory")
	_ = cmd.MarkFlagRequired("requirements")
	_ = cmd.MarkFlagRequired("out")
	return cmd
}

func writeMemoryPlanFile(path string, plan memoryReusePlan) error {
	enc := jsonMarshalIndentNoEscape(plan)
	if err := os.WriteFile(path, enc, 0o644); err != nil {
		return fmt.Errorf("write reuse plan: %w", err)
	}
	return nil
}

func jsonMarshalIndentNoEscape(v any) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return buf.Bytes()
}
