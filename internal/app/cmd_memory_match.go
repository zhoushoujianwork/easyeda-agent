package app

import (
	"fmt"
	"io"
	"math"
	"os"
	"sort"
	"strings"

	"github.com/spf13/cobra"
	"github.com/zhoushoujianwork/easyeda-agent/internal/designmemory"
)

type memoryMatchQuery struct {
	RequirementsSha256       string   `json:"requirementsSha256"`
	TargetConnectivitySha256 string   `json:"targetConnectivitySha256,omitempty"`
	UnitKind                 string   `json:"unitKind,omitempty"`
	RequestedStages          []string `json:"requestedStages,omitempty"`
	RequireReplayable        bool     `json:"requireReplayable,omitempty"`
	IncludeGuidance          bool     `json:"includeGuidance,omitempty"`
}

type memoryMatchCard struct {
	MemoryID      string            `json:"memoryId"`
	UnitID        string            `json:"unitId"`
	UnitKind      string            `json:"unitKind"`
	Title         string            `json:"title"`
	RecordStatus  string            `json:"recordStatus"`
	EvidenceBasis string            `json:"evidenceBasis"`
	Verdict       string            `json:"verdict"`
	Scope         []string          `json:"scope"`
	Verdicts      map[string]string `json:"verdicts"`
	Score         float64           `json:"score"`
	Matched       []string          `json:"matched,omitempty"`
	Gaps          []string          `json:"gaps,omitempty"`
	Unknowns      []string          `json:"unknowns,omitempty"`
	Adaptations   []string          `json:"adaptations,omitempty"`
	ReuseLevels   map[string]string `json:"reuseLevels,omitempty"`
	Guidance      []string          `json:"guidance,omitempty"`
	Warnings      []string          `json:"warnings,omitempty"`
	Reasons       []string          `json:"reasons,omitempty"`
	Stages        map[string]string `json:"stages,omitempty"`
	GuidanceOnly  bool              `json:"guidanceOnly,omitempty"`
}

func memoryVerdictBaseScore(v designmemory.Verdict) float64 {
	switch v {
	case designmemory.VerdictCompatible:
		return 1.0
	case designmemory.VerdictCompatibleWithAdaptation:
		return 0.85
	case designmemory.VerdictUnknown:
		return 0.45
	case designmemory.VerdictIncompatible:
		return 0.15
	default:
		return 0.1
	}
}

func memoryRound3(f float64) float64 { return math.Round(f*1000) / 1000 }

func memoryMatchCards(records []*memoryRecord, q *memoryRequirementsQuery, requested []designmemory.Stage, unitKind string, bindingsRaw any, bindingsProvided bool, requireReplayable bool, includeGuidance bool) ([]memoryMatchCard, error) {
	reqTags := memoryRequirementTagSet(q)
	cards := []memoryMatchCard{}
	for _, rec := range records {
		if requireReplayable && rec.EvidenceBasis != designmemory.EvidenceLocallyReplayable {
			continue
		}
		unitsDoc, err := memoryRecordUnitsDoc(rec)
		if err != nil {
			continue
		}
		reuseDoc, err := memoryRecordReuseDoc(rec)
		if err != nil {
			continue
		}
		recTags := map[string]bool{}
		for _, t := range memoryRecordTags(rec) {
			recTags[strings.ToLower(strings.TrimSpace(t))] = true
		}
		stages := map[string]string{}
		for _, s := range memoryStageNames {
			if st, ok := rec.StageStatuses[s]; ok {
				stages[s] = string(st)
			}
		}
		for _, unit := range unitsDoc.Units {
			if unitKind != "" && unit.Kind != unitKind {
				continue
			}
			ev, err := memoryEvaluateUnit(rec, unit, reuseDoc, q.Facts, requested, bindingsRaw, bindingsProvided)
			if err != nil {
				return nil, err
			}
			if len(ev.Result.DeterministicScope) == 0 && !includeGuidance {
				continue
			}
			score := memoryVerdictBaseScore(ev.Result.Overall)
			matched := []string{}
			unknowns := []string{}
			for _, pr := range ev.PredicateReport.Results {
				id := pr.ID
				if id == "" {
					id = "predicate"
				}
				switch pr.Truth {
				case designmemory.TruthTrue:
					matched = append(matched, "predicate:"+id)
				case designmemory.TruthUnknown:
					unknowns = append(unknowns, id)
				}
			}
			unitTitleLower := strings.ToLower(unit.Title + " " + unit.ID)
			tagMatches := 0
			for t := range reqTags {
				if recTags[t] || strings.Contains(unitTitleLower, t) {
					matched = append(matched, "tag:"+t)
					tagMatches++
				}
			}
			add := float64(tagMatches) * 0.05
			if add > 0.15 {
				add = 0.15
			}
			score = memoryRound3(score + add)
			scope := make([]string, 0, len(ev.Result.DeterministicScope))
			scopeSet := map[string]bool{}
			for _, s := range ev.Result.DeterministicScope {
				ss := string(s)
				scope = append(scope, ss)
				scopeSet[ss] = true
			}
			verdicts := map[string]string{}
			for s, v := range ev.Result.Verdicts {
				verdicts[string(s)] = string(v)
			}
			adaptSet := map[string]bool{}
			adaptations := []string{}
			for _, a := range ev.AppliedAdaptations {
				if a.Stage == "" || scopeSet[a.Stage] {
					if !adaptSet[a.ID] {
						adaptSet[a.ID] = true
						adaptations = append(adaptations, a.ID)
					}
				}
			}
			sort.Strings(adaptations)
			gaps := append([]string(nil), ev.Result.OverallReasons...)
			guidance := make([]string, 0, len(unit.Preconditions))
			guidance = append(guidance, unit.Preconditions...)
			warnings := []string{}
			for _, w := range rec.Validation.Warnings {
				warnings = append(warnings, w)
			}
			cards = append(cards, memoryMatchCard{
				MemoryID: rec.Manifest.ID, UnitID: unit.ID, UnitKind: unit.Kind, Title: unit.Title,
				RecordStatus: rec.RecordStatus, EvidenceBasis: string(rec.EvidenceBasis),
				Verdict: string(ev.Result.Overall), Scope: scope, Verdicts: verdicts, Score: score,
				Matched: memoryDedupeStrings(matched), Gaps: memoryDedupeStrings(gaps), Unknowns: memoryDedupeStrings(unknowns),
				Adaptations: adaptations, ReuseLevels: copyStringMap(unit.ReuseLevels),
				Guidance: guidance, Warnings: warnings, Reasons: memoryDedupeStrings(ev.Result.OverallReasons), Stages: stages,
				GuidanceOnly: len(ev.Result.DeterministicScope) == 0,
			})
		}
	}
	sort.Slice(cards, func(i, j int) bool {
		if cards[i].Score != cards[j].Score {
			return cards[i].Score > cards[j].Score
		}
		if cards[i].MemoryID != cards[j].MemoryID {
			return cards[i].MemoryID < cards[j].MemoryID
		}
		return cards[i].UnitID < cards[j].UnitID
	})
	return cards, nil
}

func memoryDedupeStrings(in []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, s := range in {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

func copyStringMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func newMemoryMatchCmd(stdout io.Writer) *cobra.Command {
	var flags memoryCommonFlags
	var requirementsPath, factsPath, connectivityPath, unitKind string
	var stageArgs []string
	var top int
	var requireReplayable, exitCode, includeGuidance bool
	cmd := &cobra.Command{
		Use:   "match",
		Short: "Match reusable units against structured requirements and print explainable cards",
		Long: `Offline unit-level match over validated memory records.

Reads a structured requirements document (schema: memory schema requirements),
optional --facts file (or the requirements document's optional targetFacts map),
and optional target draft connectivity file (hashed only in this PoC). Every
candidate is assessed with the P0 per-stage verdict: deterministic stages only,
guidance listed separately, incompatible > unknown > compatible-with-adaptations
> compatible. Cards show matched predicates/tags, gaps, unknowns, adaptations,
guidance and warnings; noMatch is true unless at least one card's verdict is
compatible or compatible-with-adaptations.

With --exit-code the command exits 2 when noMatch is true.`,
		Example: `  easyeda memory match --library ./fixtures --requirements req.json --top 3 --json
  easyeda memory match --library ./fixtures --requirements req.json --facts facts.json --unit-kind module --stage connectivity --exit-code --json
  easyeda memory match --requirements req.json --facts facts.json --require-replayable --json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if top < 1 {
				return memoryFormatError("--top must be >= 1")
			}
			if unitKind != "" && !designmemory.ValidUnitKind(designmemory.UnitKind(unitKind)) {
				return memoryFormatError("invalid --unit-kind %q (module|decision|board)", unitKind)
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
			records := memoryLoadAllValidRecords(flags.libraries, flags.trustedLibraries, memoryDefaultEvidenceDir())
			cards, err := memoryMatchCards(records, q, requested, unitKind, nil, false, requireReplayable, includeGuidance)
			if err != nil {
				return err
			}
			noMatch := true
			for _, c := range cards {
				if c.Verdict == string(designmemory.VerdictCompatible) || c.Verdict == string(designmemory.VerdictCompatibleWithAdaptation) {
					noMatch = false
					break
				}
			}
			if len(cards) > top {
				cards = cards[:top]
			}
			candidateRefs := make([]string, 0, len(cards))
			for _, c := range cards {
				candidateRefs = append(candidateRefs, c.MemoryID+"#"+c.UnitID)
			}
			matchUsage := map[string]any{
				"querySha256": q.SHA256,
				"noMatch":     noMatch,
				"candidates":  candidateRefs,
				"top":         top,
			}
			if connectivitySHA != "" {
				matchUsage["targetConnectivitySha256"] = connectivitySHA
			}
			memoryRecordUsageAuto("match", matchUsage)
			reqStageStrings := make([]string, 0, len(requested))
			for _, s := range requested {
				reqStageStrings = append(reqStageStrings, string(s))
			}
			if flags.json {
				if err := memoryWriteJSON(stdout, map[string]any{
					"schemaVersion": 1,
					"query": memoryMatchQuery{
						RequirementsSha256: q.SHA256, TargetConnectivitySha256: connectivitySHA,
						UnitKind: unitKind, RequestedStages: reqStageStrings, RequireReplayable: requireReplayable,
						IncludeGuidance: includeGuidance,
					},
					"noMatch": noMatch,
					"cards":   cards,
				}); err != nil {
					return err
				}
			} else {
				if len(cards) == 0 {
					fmt.Fprintln(stdout, "no matching units (no-match)")
				} else {
					fmt.Fprintf(stdout, "match cards (noMatch=%v):\n", noMatch)
					for _, c := range cards {
						fmt.Fprintf(stdout, "  %s/%s [%s] verdict=%s score=%.3f\n", c.MemoryID, c.UnitID, c.Title, c.Verdict, c.Score)
						if len(c.Adaptations) > 0 {
							fmt.Fprintf(stdout, "    adaptations: %s\n", strings.Join(c.Adaptations, ", "))
						}
						if len(c.Unknowns) > 0 {
							fmt.Fprintf(stdout, "    unknowns: %s\n", strings.Join(c.Unknowns, ", "))
						}
						if len(c.Reasons) > 0 {
							fmt.Fprintf(stdout, "    reasons: %s\n", strings.Join(c.Reasons, "; "))
						}
					}
				}
			}
			if exitCode && noMatch {
				return exitCodeError{2}
			}
			return nil
		},
	}
	addMemoryLibraryFlags(cmd, &flags)
	cmd.Flags().StringVar(&requirementsPath, "requirements", "", "structured requirements JSON path (required)")
	cmd.Flags().StringVar(&factsPath, "facts", "", "optional target-facts JSON path (overrides requirements.targetFacts)")
	cmd.Flags().StringVar(&connectivityPath, "connectivity", "", "optional target draft connectivity JSON (hashed in PoC)")
	cmd.Flags().StringVar(&unitKind, "unit-kind", "", "filter units by kind: module|decision|board")
	cmd.Flags().StringArrayVar(&stageArgs, "stage", nil, "requested deterministic stage scope (repeatable/comma-separated)")
	cmd.Flags().IntVar(&top, "top", 3, "maximum number of match cards")
	cmd.Flags().BoolVar(&requireReplayable, "require-replayable", false, "only include records with locally-replayable evidence")
	cmd.Flags().BoolVar(&includeGuidance, "include-guidance", false, "include guidance-only units (no deterministic stage) as cards with guidanceOnly=true")
	cmd.Flags().BoolVar(&exitCode, "exit-code", false, "exit 2 when no compatible or compatible-with-adaptations candidate exists")
	_ = cmd.MarkFlagRequired("requirements")
	return cmd
}
