package app

import (
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/spf13/cobra"
)

var memoryShowSections = []string{
	"manifest", memoryStageRequirements, memoryStageSelection, memoryStageConnectivity,
	memoryStageLayoutPlan, memoryStageRouting, memoryStageReadbackDiff,
	memoryAuxUnits, memoryAuxDecisions, memoryAuxPitfalls, memoryAuxReuse, memoryAuxEvidence, memoryAuxAttestation,
}

func newMemoryShowCmd(stdout io.Writer) *cobra.Command {
	var flags memoryCommonFlags
	var unitID, section string
	cmd := &cobra.Command{
		Use:   "show <id|record-dir>",
		Short: "Show a memory record, one section or one reusable unit",
		Long: `Read-only view of a validated design-memory record. Default output includes
manifest and all normalized sections, omitting layout-plan.pcb.instance geometry.
Use --section for one section (manifest, requirements, selection, connectivity,
layout-plan, routing, readback-diff, units, decisions, pitfalls, reuse, evidence,
attestation) or --unit for one unit from units.json.`,
		Example: `  easyeda memory show dm_0123456789abcdef --json
  easyeda memory show dm_0123456789abcdef --unit ldo-3v3 --json
  easyeda memory show dm_0123456789abcdef --section reuse --json`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			rec, res, err := memoryResolveRecord(args[0], flags.libraries, flags.trustedLibraries, memoryDefaultEvidenceDir())
			if err != nil {
				return err
			}
			if rec == nil {
				return fmt.Errorf("record %q is not available: %v", args[0], res.Issues)
			}
			if !rec.Validation.Valid {
				return fmt.Errorf("record %s is invalid: %v", rec.Manifest.ID, rec.Validation.Issues)
			}
			if unitID != "" {
				doc, ok := rec.Docs[memoryAuxUnits]
				if !ok {
					return fmt.Errorf("record has no units document")
				}
				unitsDoc, err := memoryParseUnitsDoc(doc.Raw)
				if err != nil {
					return err
				}
				for _, u := range unitsDoc.Units {
					if u.ID == unitID {
						memoryRecordUsageAuto("candidate-shown", map[string]any{
							"memoryId": rec.Manifest.ID, "unitId": unitID,
						})
						if flags.json {
							return memoryWriteJSON(stdout, map[string]any{
								"schemaVersion": 1, "id": rec.Manifest.ID, "unit": u,
							})
						}
						fmt.Fprintf(stdout, "%s/%s (%s): %s\n", rec.Manifest.ID, u.ID, u.Kind, u.Title)
						for _, p := range u.Preconditions {
							fmt.Fprintf(stdout, "  precondition: %s\n", p)
						}
						return nil
					}
				}
				return fmt.Errorf("unit %q not found in record %s", unitID, rec.Manifest.ID)
			}
			if section != "" {
				doc, ok := memoryShowSection(rec, section)
				if !ok {
					return fmt.Errorf("section %q not found in record %s (available: %s)", section, rec.Manifest.ID, strings.Join(memoryAvailableSections(rec), ", "))
				}
				if flags.json {
					return memoryWriteJSON(stdout, map[string]any{
						"schemaVersion": 1, "id": rec.Manifest.ID, "section": section, "document": doc,
					})
				}
				return memoryWriteJSON(stdout, doc)
			}
			sections := map[string]any{}
			for _, name := range memoryAvailableSections(rec) {
				if name == "manifest" {
					continue
				}
				if doc, ok := memoryShowSection(rec, name); ok {
					sections[name] = doc
				}
			}
			manifestDoc, _ := memoryShowSection(rec, "manifest")
			if flags.json {
				return memoryWriteJSON(stdout, map[string]any{
					"schemaVersion": 1, "id": rec.Manifest.ID, "manifest": manifestDoc, "sections": sections,
					"validation": rec.Validation,
				})
			}
			fmt.Fprintf(stdout, "%s — %s\n", rec.Manifest.ID, rec.Manifest.Title)
			fmt.Fprintf(stdout, "status: %s (%s), evidence: %s\n", rec.RecordStatus, rec.Validation.RecordStatus, rec.EvidenceBasis)
			names := make([]string, 0, len(sections))
			for n := range sections {
				names = append(names, n)
			}
			sort.Strings(names)
			fmt.Fprintf(stdout, "sections: %s\n", strings.Join(names, ", "))
			return nil
		},
	}
	addMemoryLibraryFlags(cmd, &flags)
	cmd.Flags().StringVar(&unitID, "unit", "", "show one unit from units.json")
	cmd.Flags().StringVar(&section, "section", "", "show one section: "+strings.Join(memoryShowSections, "|"))
	return cmd
}

func memoryAvailableSections(rec *memoryRecord) []string {
	out := []string{"manifest"}
	for _, name := range []string{
		memoryStageRequirements, memoryStageSelection, memoryStageConnectivity,
		memoryStageLayoutPlan, memoryStageRouting, memoryStageReadbackDiff,
		memoryAuxUnits, memoryAuxDecisions, memoryAuxPitfalls, memoryAuxReuse, memoryAuxEvidence, memoryAuxAttestation,
	} {
		if _, ok := rec.Docs[name]; ok {
			out = append(out, name)
		}
	}
	return out
}

func memoryShowSection(rec *memoryRecord, name string) (any, bool) {
	if name == "manifest" {
		v, err := memoryDecodeAny(rec.ManifestRaw)
		if err != nil {
			return rec.Manifest, true
		}
		return v, true
	}
	doc, ok := rec.Docs[name]
	if !ok {
		return nil, false
	}
	v, err := memoryDecodeAny(doc.Raw)
	if err != nil {
		return doc.JSON, true
	}
	if name == memoryStageLayoutPlan {
		if m, ok := v.(map[string]any); ok {
			if pcb, ok := m["pcb"].(map[string]any); ok {
				delete(pcb, "instance")
			}
		}
	}
	return v, true
}
