package app

import (
	"fmt"
	"io"
	"sort"
	"strings"
	"unicode"

	"github.com/spf13/cobra"
	"github.com/zhoushoujianwork/easyeda-agent/internal/designmemory"
)

type memorySearchUnit struct {
	UnitID   string `json:"unitId"`
	UnitKind string `json:"unitKind"`
	Title    string `json:"title"`
}

type memorySearchResult struct {
	MemoryID      string             `json:"memoryId"`
	Title         string             `json:"title"`
	RecordStatus  string             `json:"recordStatus"`
	EvidenceBasis string             `json:"evidenceBasis"`
	Score         float64            `json:"score"`
	Tags          []string           `json:"tags,omitempty"`
	Units         []memorySearchUnit `json:"units,omitempty"`
}

type memorySearchQuery struct {
	Text   string   `json:"text,omitempty"`
	Tags   []string `json:"tags,omitempty"`
	Stage  string   `json:"stage,omitempty"`
	Status string   `json:"status,omitempty"`
}

func memoryRecordTags(rec *memoryRecord) []string {
	doc, ok := rec.Docs[memoryStageRequirements]
	if !ok {
		return nil
	}
	obj, ok := doc.JSON.(map[string]any)
	if !ok {
		return nil
	}
	return memoryStringSliceField(obj, "tags")
}

func memoryRecordUnits(rec *memoryRecord) []memoryUnit {
	doc, ok := rec.Docs[memoryAuxUnits]
	if !ok {
		return nil
	}
	u, err := memoryParseUnitsDoc(doc.Raw)
	if err != nil {
		return nil
	}
	return u.Units
}

func memorySearchTextForRecord(rec *memoryRecord) string {
	parts := []string{rec.Manifest.Title}
	parts = append(parts, memoryRecordTags(rec)...)
	for _, u := range memoryRecordUnits(rec) {
		parts = append(parts, u.ID, u.Kind, u.Title)
		parts = append(parts, u.Preconditions...)
	}
	for _, name := range []string{memoryStageRequirements, memoryStageSelection, memoryAuxDecisions, memoryAuxPitfalls} {
		if doc, ok := rec.Docs[name]; ok {
			parts = append(parts, string(doc.Raw))
		}
	}
	return strings.ToLower(strings.Join(parts, "\n"))
}

func memorySplitSearchTokens(s string) []string {
	var tokens []string
	var b strings.Builder
	flush := func() {
		if b.Len() > 0 {
			tokens = append(tokens, strings.ToLower(b.String()))
			b.Reset()
		}
	}
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == ':' {
			b.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()
	return tokens
}

func memorySearchRecords(records []*memoryRecord, text string, tags []string, stage, status string) ([]memorySearchResult, error) {
	if stage != "" && !designmemory.ValidStage(designmemory.Stage(stage)) {
		return nil, fmt.Errorf("invalid --stage %q", stage)
	}
	if status != "" && !memoryValidRecordStatus(status) {
		return nil, fmt.Errorf("invalid --status %q", status)
	}
	tokens := memorySplitSearchTokens(text)
	normTags := make([]string, 0, len(tags))
	for _, t := range tags {
		if t = strings.ToLower(strings.TrimSpace(t)); t != "" {
			normTags = append(normTags, t)
		}
	}
	var results []memorySearchResult
	for _, rec := range records {
		if status != "" && rec.RecordStatus != status {
			continue
		}
		if stage != "" {
			st, ok := rec.StageStatuses[stage]
			if !ok || st == designmemory.StatusMissing || st == designmemory.StatusIncomplete {
				continue
			}
		}
		recTags := memoryRecordTags(rec)
		tagSet := map[string]bool{}
		for _, t := range recTags {
			tagSet[strings.ToLower(strings.TrimSpace(t))] = true
		}
		tagsOK := true
		for _, t := range normTags {
			if !tagSet[t] {
				tagsOK = false
				break
			}
		}
		if !tagsOK {
			continue
		}
		docText := memorySearchTextForRecord(rec)
		titleText := strings.ToLower(rec.Manifest.Title + " " + strings.Join(recTags, " "))
		score := 1.0
		allFound := true
		for _, tok := range tokens {
			if strings.Contains(titleText, tok) {
				score += 2
			} else if strings.Contains(docText, tok) {
				score += 1
			} else {
				allFound = false
				break
			}
		}
		if !allFound {
			continue
		}
		if len(tokens) == 0 {
			score = 1
		}
		if len(normTags) > 0 {
			score += float64(len(normTags)) * 0.5
		}
		units := make([]memorySearchUnit, 0)
		for _, u := range memoryRecordUnits(rec) {
			units = append(units, memorySearchUnit{UnitID: u.ID, UnitKind: u.Kind, Title: u.Title})
		}
		results = append(results, memorySearchResult{
			MemoryID: rec.Manifest.ID, Title: rec.Manifest.Title,
			RecordStatus: rec.RecordStatus, EvidenceBasis: string(rec.EvidenceBasis),
			Score: score, Tags: recTags, Units: units,
		})
	}
	sort.Slice(results, func(i, j int) bool {
		if results[i].Score != results[j].Score {
			return results[i].Score > results[j].Score
		}
		return results[i].MemoryID < results[j].MemoryID
	})
	return results, nil
}

func newMemorySearchCmd(stdout io.Writer) *cobra.Command {
	var flags memoryCommonFlags
	var text, stage, status string
	var tagArgs []string
	cmd := &cobra.Command{
		Use:   "search",
		Short: "Search memory records/units by text, tags, stage or status (informational)",
		Long: `Offline deterministic search over validated records in the local library and
--library/--trusted-library directories. It returns informational record/unit
matches only; it does not compute reuse compatibility or verdicts. Use match for
unit-level compatibility cards.`,
		Example: `  easyeda memory search --library ./fixtures --text ldo --json
  easyeda memory search --library ./fixtures --tag ldo --stage connectivity --status live-verified --json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			tags := memoryParseCSV(tagArgs)
			records := memoryLoadAllValidRecords(flags.libraries, flags.trustedLibraries, memoryDefaultEvidenceDir())
			results, err := memorySearchRecords(records, text, tags, stage, status)
			if err != nil {
				return memoryJSONError(stdout, flags.json, 1, err)
			}
			if results == nil {
				results = []memorySearchResult{}
			}
			if flags.json {
				return memoryWriteJSON(stdout, map[string]any{
					"schemaVersion": 1,
					"query":         memorySearchQuery{Text: text, Tags: tags, Stage: stage, Status: status},
					"count":         len(results),
					"results":       results,
				})
			}
			if len(results) == 0 {
				fmt.Fprintln(stdout, "no matching memory records")
				return nil
			}
			for _, r := range results {
				fmt.Fprintf(stdout, "%s  %s  [%s, %s] score=%.2f\n", r.MemoryID, r.Title, r.RecordStatus, r.EvidenceBasis, r.Score)
				for _, u := range r.Units {
					fmt.Fprintf(stdout, "  - %s (%s): %s\n", u.UnitID, u.UnitKind, u.Title)
				}
			}
			return nil
		},
	}
	addMemoryLibraryFlags(cmd, &flags)
	cmd.Flags().StringVar(&text, "text", "", "text terms (all terms must match; case-insensitive)")
	cmd.Flags().StringArrayVar(&tagArgs, "tag", nil, "required record tag (repeatable/comma-separated)")
	cmd.Flags().StringVar(&stage, "stage", "", "only records with an available (not missing/incomplete) stage")
	cmd.Flags().StringVar(&status, "status", "", "only records with this derived record status")
	return cmd
}
