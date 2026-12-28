package app

import (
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
)

var memoryCaptureProofKinds = map[string]bool{
	"brief": true, "lib-readback": true, "connectivity-readback": true, "plan": true,
	"layout-check": true, "save": true, "reload": true, "readback": true, "diff": true,
	"drc": true, "connectivity-check": true, "route-readback": true, "write-reconcile": true,
	"visual-check": true, "command-journal": true, "selection-check": true,
}

type memoryCaptureArtifact struct {
	SHA256    string `json:"sha256"`
	Bytes     int64  `json:"bytes"`
	MediaType string `json:"mediaType"`
}

type memoryCaptureSource struct {
	ID            string                `json:"id"`
	Kind          string                `json:"kind"`
	Result        string                `json:"result"`
	CapturedAt    string                `json:"capturedAt"`
	ToolVersions  map[string]string     `json:"toolVersions,omitempty"`
	Artifact      memoryCaptureArtifact `json:"artifact"`
	RawFile       string                `json:"rawFile"`
	SummaryFile   string                `json:"summaryFile,omitempty"`
	Summary       map[string]any        `json:"summary,omitempty"`
	RoleMapSha256 string                `json:"roleMapSha256,omitempty"`
}

type memoryCaptureDoc struct {
	SchemaVersion int                   `json:"schemaVersion"`
	Title         string                `json:"title"`
	Compatibility json.RawMessage       `json:"compatibility"`
	Links         json.RawMessage       `json:"links"`
	Notes         map[string]string     `json:"notes"`
	Sources       []memoryCaptureSource `json:"sources"`
}

var memoryCaptureNotesOrder = []string{
	memoryStageRequirements, memoryStageSelection, memoryStageConnectivity,
	memoryStageLayoutPlan, memoryStageRouting, memoryStageReadbackDiff,
	memoryAuxUnits, memoryAuxDecisions, memoryAuxPitfalls, memoryAuxReuse,
}

func memoryReadCapture(dir string) (*memoryCaptureDoc, error) {
	if _, err := memorySafeRecordPath(dir, "capture.json"); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	raw, err := root.ReadFile("capture.json")
	if err != nil {
		return nil, err
	}
	var doc memoryCaptureDoc
	if err := memoryDecodeStrict(raw, &doc); err != nil {
		return nil, fmt.Errorf("capture.json: %w", err)
	}
	if doc.SchemaVersion != 1 {
		return nil, fmt.Errorf("capture.json: unsupported schemaVersion %d", doc.SchemaVersion)
	}
	if strings.TrimSpace(doc.Title) == "" {
		return nil, fmt.Errorf("capture.json: title is required")
	}
	for name := range doc.Notes {
		allowed := false
		for _, n := range memoryCaptureNotesOrder {
			if n == name {
				allowed = true
				break
			}
		}
		if !allowed {
			return nil, fmt.Errorf("capture.json: unknown notes key %q", name)
		}
	}
	return &doc, nil
}

func memoryWriteCapture(dir string, doc *memoryCaptureDoc) error {
	target, err := memorySafeRecordPath(dir, "capture.json")
	if err != nil {
		return err
	}
	temp, err := os.CreateTemp(dir, ".capture-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	_, writeErr := temp.Write(jsonMarshalIndentNoEscape(doc))
	closeErr := temp.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(temp.Name(), target)
}

func newMemoryCaptureInitCmd(stdout io.Writer) *cobra.Command {
	var outDir, title string
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "init --out <capture-dir> [--title <title>]",
		Short: "Create an offline capture directory with capture.json and notes templates",
		Long: `Create a new offline capture workspace. The directory must not exist or must be
empty. It contains capture.json, raw/ for original tool outputs, machine/ for
machine summaries, and notes/ JSON templates for the six stages plus units,
decisions, pitfalls and reuse. Evidence entries are added by capture add and
assembled by seal. No daemon, EDA or network access is involved.`,
		Example: `  easyeda memory capture init --out ./capture-ldo3v3 --title "3.3V LDO module"
  easyeda memory capture init --out ./capture --json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(outDir) == "" {
				return memoryFormatError("--out is required")
			}
			if title == "" {
				title = "untitled design memory"
			}
			if entries, err := os.ReadDir(outDir); err == nil {
				if len(entries) != 0 {
					return memoryFormatError("capture directory %s is not empty", outDir)
				}
			} else if !os.IsNotExist(err) {
				return err
			}
			for _, sub := range []string{"raw", "machine", "notes"} {
				if err := os.MkdirAll(filepath.Join(outDir, sub), 0o755); err != nil {
					return err
				}
			}
			notes := map[string]string{}
			catalog := memorySchemaCatalog()
			for _, name := range memoryCaptureNotesOrder {
				sec, ok := catalog[name]
				if !ok {
					return fmt.Errorf("internal: missing schema template for %s", name)
				}
				tpl, _ := json.MarshalIndent(sec.Template, "", "  ")
				rel := "notes/" + name + ".json"
				if err := os.WriteFile(filepath.Join(outDir, rel), append(tpl, '\n'), 0o644); err != nil {
					return err
				}
				notes[name] = rel
			}
			capDoc := &memoryCaptureDoc{
				SchemaVersion: 1,
				Title:         title,
				Compatibility: json.RawMessage(`{"recordSchema":1,"tools":{}}`),
				Links:         json.RawMessage(`{"parts":[],"blocks":[],"derivedFrom":[],"supersedes":[]}`),
				Notes:         notes,
				Sources:       []memoryCaptureSource{},
			}
			if err := memoryWriteCapture(outDir, capDoc); err != nil {
				return err
			}
			if jsonOut {
				return memoryWriteJSON(stdout, map[string]any{
					"schemaVersion": 1, "captureDir": outDir, "title": title, "notes": notes,
				})
			}
			fmt.Fprintf(stdout, "capture initialized: %s (%s)\n", outDir, title)
			return nil
		},
	}
	cmd.Flags().StringVar(&outDir, "out", "", "new capture directory (required)")
	cmd.Flags().StringVar(&title, "title", "untitled design memory", "record title")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "emit JSON summary")
	_ = cmd.MarkFlagRequired("out")
	return cmd
}

func newMemoryCaptureAddCmd(stdout io.Writer) *cobra.Command {
	var captureDir, kind, filePath, roleMap, proofID, result string
	var toolVersionArgs []string
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "add --capture <dir> --kind <kind> --file <output> [--role-map <file>] [--tool-version k=v...]",
		Short: "Register an original tool output and create an evidence proof in the capture",
		Long: `Copy an original output file into <capture>/raw, hash it, and append one
evidence proof with kind, result and optional tool versions to capture.json.
The proof id is --id if given, otherwise ev:<kind>-NNN. This command only records
bytes and metadata; it does not parse live design fields, talk to EDA, or
invent role mappings. --role-map is validated as readable JSON when supplied
and otherwise reserved for later capture adapters.`,
		Example: `  easyeda memory capture add --capture ./capture --kind brief --file brief.txt
  easyeda memory capture add --capture ./capture --kind save --file raw/save.json --id ev:save-001
  easyeda memory capture add --capture ./capture --kind lib-readback --file lib.json --tool-version easyedaCli=1.22.0 --json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(captureDir) == "" || strings.TrimSpace(kind) == "" || strings.TrimSpace(filePath) == "" {
				return memoryFormatError("--capture, --kind and --file are required")
			}
			if !memoryCaptureProofKinds[kind] {
				return memoryFormatError("invalid --kind %q", kind)
			}
			if result == "" {
				result = "pass"
			}
			if result != "pass" && result != "fail" && result != "incomplete" {
				return memoryFormatError("invalid --result %q (pass|fail|incomplete)", result)
			}
			doc, err := memoryReadCapture(captureDir)
			if err != nil {
				return err
			}
			var rm *memoryRoleMap
			roleMapSHA := ""
			if roleMap != "" {
				raw, err := os.ReadFile(roleMap)
				if err != nil {
					return fmt.Errorf("read role map: %w", err)
				}
				rm, err = memoryParseRoleMap(raw)
				if err != nil {
					return err
				}
				roleMapSHA = memorySHA256Hex(raw)
			}
			if kind == "connectivity-readback" && rm == nil {
				return memoryFormatError("connectivity-readback requires --role-map")
			}
			used := map[string]bool{}
			for _, s := range doc.Sources {
				used[s.ID] = true
			}
			if proofID == "" {
				for i := 1; i < 100000; i++ {
					candidate := fmt.Sprintf("ev:%s-%03d", kind, i)
					if !used[candidate] {
						proofID = candidate
						break
					}
				}
				if proofID == "" {
					return fmt.Errorf("cannot allocate proof id")
				}
			} else if used[proofID] {
				return memoryFormatError("duplicate proof id %q", proofID)
			}
			raw, err := os.ReadFile(filePath)
			if err != nil {
				return fmt.Errorf("read input file: %w", err)
			}
			sha := memorySHA256Hex(raw)
			summary, normalized, resultOverride, err := memoryBuildCaptureSummary(kind, proofID, raw, rm, roleMapSHA)
			if err != nil {
				return err
			}
			if resultOverride != "" && result == "pass" {
				result = resultOverride
			}
			safeBase := strings.Map(func(r rune) rune {
				if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_' {
					return r
				}
				return '_'
			}, filepath.Base(filePath))
			if safeBase == "" || safeBase == "." {
				safeBase = "evidence.bin"
			}
			rawRel := filepath.ToSlash(filepath.Join("raw", strings.ReplaceAll(proofID, ":", "_")+"-"+safeBase))
			rawFull, err := memorySafeRecordPath(captureDir, filepath.FromSlash(rawRel))
			if err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Dir(rawFull), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(rawFull, raw, 0o644); err != nil {
				return err
			}
			tv := map[string]string{}
			for _, kv := range memoryParseCSV(toolVersionArgs) {
				k, v, ok := strings.Cut(kv, "=")
				if !ok || strings.TrimSpace(k) == "" {
					return memoryFormatError("invalid --tool-version %q (want key=value)", kv)
				}
				tv[strings.TrimSpace(k)] = strings.TrimSpace(v)
			}
			media := "application/octet-stream"
			if json.Valid(raw) {
				media = "application/json"
			}
			safeProof := strings.ReplaceAll(proofID, ":", "_")
			machineRel := filepath.ToSlash(filepath.Join("machine", safeProof+".json"))
			machineFull, err := memorySafeRecordPath(captureDir, filepath.FromSlash(machineRel))
			if err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Dir(machineFull), 0o755); err != nil {
				return err
			}
			machineDoc := map[string]any{
				"schemaVersion": 1,
				"sourceId":      proofID,
				"kind":          kind,
				"result":        result,
				"summary":       summary,
			}
			if normalized != nil {
				machineDoc["normalized"] = normalized
			}
			if err := os.WriteFile(machineFull, jsonMarshalIndentNoEscape(machineDoc), 0o644); err != nil {
				return err
			}
			src := memoryCaptureSource{
				ID: proofID, Kind: kind, Result: result,
				CapturedAt:    time.Now().UTC().Format(time.RFC3339),
				Artifact:      memoryCaptureArtifact{SHA256: sha, Bytes: int64(len(raw)), MediaType: media},
				RawFile:       rawRel,
				SummaryFile:   machineRel,
				Summary:       summary,
				RoleMapSha256: roleMapSHA,
			}
			if len(tv) > 0 {
				src.ToolVersions = tv
			}
			doc.Sources = append(doc.Sources, src)
			if err := memoryWriteCapture(captureDir, doc); err != nil {
				return err
			}
			if jsonOut {
				return memoryWriteJSON(stdout, map[string]any{
					"schemaVersion": 1, "captureDir": captureDir, "source": src,
				})
			}
			fmt.Fprintf(stdout, "%s %s %s sha256=%s\n", proofID, kind, result, sha)
			return nil
		},
	}
	cmd.Flags().StringVar(&captureDir, "capture", "", "capture directory (required)")
	cmd.Flags().StringVar(&kind, "kind", "", "proof kind (required)")
	cmd.Flags().StringVar(&filePath, "file", "", "original output file path (required)")
	cmd.Flags().StringVar(&roleMap, "role-map", "", "optional readable JSON role map (reserved for adapters)")
	cmd.Flags().StringVar(&proofID, "id", "", "optional explicit proof id (default ev:<kind>-NNN)")
	cmd.Flags().StringVar(&result, "result", "pass", "proof result: pass|fail|incomplete")
	cmd.Flags().StringArrayVar(&toolVersionArgs, "tool-version", nil, "tool version key=value (repeatable)")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "emit JSON summary")
	_ = cmd.MarkFlagRequired("capture")
	_ = cmd.MarkFlagRequired("kind")
	_ = cmd.MarkFlagRequired("file")
	return cmd
}

func memoryCaptureStages(statuses map[string]designmemory.StageStatus) []string {
	gaps := []string{}
	for _, s := range memoryStageNames {
		st := statuses[s]
		if st == designmemory.StatusIncomplete || st == designmemory.StatusMissing {
			gaps = append(gaps, "stage-incomplete:"+s)
		}
	}
	return gaps
}

func memoryLayoutPlanLive(doc any) bool {
	m, ok := doc.(map[string]any)
	if !ok {
		return false
	}
	pcb, ok := m["pcb"].(map[string]any)
	if !ok {
		return false
	}
	checks, ok := pcb["checks"].(map[string]any)
	if !ok {
		return false
	}
	r1, _ := checks["round1"].(map[string]any)
	r2, _ := checks["round2"].(map[string]any)
	return memoryStringAt(r1, "status") == "pass" &&
		memoryStringAt(r2, "status") == "pass" &&
		memoryBoolAt(r2, "save") && memoryBoolAt(r2, "reload") &&
		memoryBoolAt(r2, "freshReadback") && memoryBoolAt(r2, "freshRender")
}

func newMemorySealCmd(stdout io.Writer) *cobra.Command {
	var captureDir, outDir string
	var allowPartial, jsonOut bool
	cmd := &cobra.Command{
		Use:   "seal --from <capture-dir> [--out <record-dir>] [--allow-partial]",
		Short: "Validate and seal a captured workspace into an immutable memory record",
		Long: `Offline seal: load capture.json and notes, copy captured evidence originals
into the local evidence store (<memory root>/evidence/<sha256>), derive per-stage
status and evidence basis from the proofs (never from self-declared status),
compute the canonical content ID, and write the immutable record. Without
--allow-partial any missing or incomplete stage is an error. Default output is
<memory root>/records/<id>. The resulting record is re-validated before the
atomic rename; seal never contacts daemon/connector/EDA.`,
		Example: `  easyeda memory seal --from ./capture-ldo3v3 --json
  easyeda memory seal --from ./capture --out ./records/dm_0123456789abcdef --allow-partial`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(captureDir) == "" {
				return memoryFormatError("--from is required")
			}
			capDoc, err := memoryReadCapture(captureDir)
			if err != nil {
				return err
			}
			// Read note documents.
			docs := map[string]memoryDoc{}
			stageStatuses := map[string]designmemory.StageStatus{}
			notesJSON := map[string]any{}
			for _, name := range memoryCaptureNotesOrder {
				rel, ok := capDoc.Notes[name]
				if !ok || strings.TrimSpace(rel) == "" {
					if isStageName(name) {
						stageStatuses[name] = designmemory.StatusMissing
						continue
					}
					return fmt.Errorf("capture.json: notes entry for required %s is missing", name)
				}
				full, err := memorySafeRecordPath(captureDir, filepath.FromSlash(rel))
				if err != nil {
					return fmt.Errorf("notes %s: %w", name, err)
				}
				raw, err := os.ReadFile(full)
				if err != nil {
					if isStageName(name) {
						stageStatuses[name] = designmemory.StatusMissing
						continue
					}
					return fmt.Errorf("notes %s: %w", name, err)
				}
				parsed, err := memoryDecodeAny(raw)
				if err != nil {
					return fmt.Errorf("notes %s: invalid JSON: %w", name, err)
				}
				for _, issue := range memoryCheckTopKeys(name, parsed) {
					return fmt.Errorf("notes %s: %s", name, issue)
				}
				canon, err := designmemory.SemanticHash(parsed)
				if err != nil {
					return fmt.Errorf("notes %s: normalization/canonicalization failed (no floating values allowed): %w", name, err)
				}
				docs[name] = memoryDoc{File: name + ".json", Raw: raw, JSON: parsed, CanonicalSHA256: canon}
				notesJSON[name] = parsed
			}
			// Build evidence from captured sources and copy blobs into the local store.
			proofs := make([]map[string]any, 0, len(capDoc.Sources))
			proofKinds := map[string]bool{}
			seenProof := map[string]bool{}
			evidenceDir := memoryDefaultEvidenceDir()
			if err := os.MkdirAll(evidenceDir, 0o755); err != nil {
				return err
			}
			sources := append([]memoryCaptureSource(nil), capDoc.Sources...)
			sort.Slice(sources, func(i, j int) bool { return sources[i].ID < sources[j].ID })
			for _, s := range sources {
				if !memoryCaptureProofKinds[s.Kind] {
					return fmt.Errorf("capture source %s: invalid kind %q", s.ID, s.Kind)
				}
				if s.ID == "" || seenProof[s.ID] {
					return fmt.Errorf("capture source id invalid or duplicate %q", s.ID)
				}
				seenProof[s.ID] = true
				full, err := memorySafeRecordPath(captureDir, filepath.FromSlash(s.RawFile))
				if err != nil {
					return fmt.Errorf("capture source %s: %w", s.ID, err)
				}
				raw, err := os.ReadFile(full)
				if err != nil {
					return fmt.Errorf("capture source %s: %w", s.ID, err)
				}
				if got := memorySHA256Hex(raw); got != s.Artifact.SHA256 {
					return fmt.Errorf("capture source %s: raw sha256 mismatch (got %s want %s)", s.ID, got, s.Artifact.SHA256)
				}
				if int64(len(raw)) != s.Artifact.Bytes {
					return fmt.Errorf("capture source %s: byte size mismatch", s.ID)
				}
				if s.SummaryFile != "" {
					sumFull, err := memorySafeRecordPath(captureDir, filepath.FromSlash(s.SummaryFile))
					if err != nil {
						return fmt.Errorf("capture source %s: summary file: %w", s.ID, err)
					}
					sumRaw, err := os.ReadFile(sumFull)
					if err != nil {
						return fmt.Errorf("capture source %s: summary file unreadable: %w", s.ID, err)
					}
					sumParsed, err := memoryDecodeAny(sumRaw)
					if err != nil {
						return fmt.Errorf("capture source %s: summary file invalid JSON: %w", s.ID, err)
					}
					sumObj, ok := sumParsed.(map[string]any)
					if !ok || sumObj["sourceId"] != s.ID || sumObj["kind"] != s.Kind {
						return fmt.Errorf("capture source %s: summary file identity mismatch", s.ID)
					}
				}
				dest := filepath.Join(evidenceDir, s.Artifact.SHA256)
				if existing, err := os.ReadFile(dest); err == nil {
					if memorySHA256Hex(existing) != s.Artifact.SHA256 {
						return fmt.Errorf("local evidence blob %s is corrupt", s.Artifact.SHA256)
					}
				} else if os.IsNotExist(err) {
					if err := os.WriteFile(dest, raw, 0o644); err != nil {
						return err
					}
				} else {
					return err
				}
				if s.Result == "pass" {
					proofKinds[s.Kind] = true
				}
				proof := map[string]any{
					"id": s.ID, "kind": s.Kind, "result": s.Result, "capturedAt": s.CapturedAt,
					"artifact": map[string]any{
						"sha256": s.Artifact.SHA256, "bytes": s.Artifact.Bytes, "mediaType": s.Artifact.MediaType,
					},
				}
				if len(s.ToolVersions) > 0 {
					proof["toolVersions"] = s.ToolVersions
				}
				if len(s.Summary) > 0 {
					proof["summary"] = s.Summary
				}
				proofs = append(proofs, proof)
			}
			evidenceDoc := map[string]any{"schemaVersion": 1, "proofs": proofs}
			evidenceRaw := jsonMarshalIndentNoEscape(evidenceDoc)
			if !json.Valid(evidenceRaw) {
				return fmt.Errorf("internal: invalid generated evidence JSON")
			}
			evidenceParsed, err := memoryDecodeAny(evidenceRaw)
			if err != nil {
				return err
			}
			evCanon, err := designmemory.SemanticHash(evidenceParsed)
			if err != nil {
				return err
			}
			docs[memoryAuxEvidence] = memoryDoc{File: "evidence.json", Raw: evidenceRaw, JSON: evidenceParsed, CanonicalSHA256: evCanon}

			// Derive statuses from proofs and readback checkpoint evidence.
			readbackObj, _ := notesJSON[memoryStageReadbackDiff].(map[string]any)
			readbackConfirmed := proofKinds["save"] && proofKinds["reload"] && proofKinds["readback"] && proofKinds["diff"] &&
				memoryBoolAt(readbackObj, "checkpoint", "save", "saved") &&
				memoryBoolAt(readbackObj, "checkpoint", "reload", "completed") &&
				memoryStringAt(readbackObj, "checkpoint", "freshReadback", "sha256") != "" &&
				memoryBoolAt(readbackObj, "diff", "matched")
			statusOf := func(stage string) designmemory.StageStatus {
				if _, ok := docs[stage]; !ok {
					return designmemory.StatusMissing
				}
				obj, _ := notesJSON[stage].(map[string]any)
				switch stage {
				case memoryStageRequirements:
					return designmemory.StatusSourceOnly
				case memoryStageSelection:
					if comps, ok := obj["components"].([]any); ok && len(comps) > 0 {
						if proofKinds["lib-readback"] {
							return designmemory.StatusOfflineVerified
						}
						return designmemory.StatusSourceOnly
					}
					return designmemory.StatusIncomplete
				case memoryStageConnectivity:
					if proofKinds["connectivity-readback"] && readbackConfirmed {
						return designmemory.StatusLiveVerified
					}
					if comps, ok := obj["components"].([]any); ok && len(comps) > 0 {
						return designmemory.StatusOfflineVerified
					}
					return designmemory.StatusIncomplete
				case memoryStageLayoutPlan:
					if proofKinds["layout-check"] && readbackConfirmed && memoryLayoutPlanLive(obj) {
						return designmemory.StatusLiveVerified
					}
					if _, ok := obj["pcb"].(map[string]any); ok {
						return designmemory.StatusOfflineVerified
					}
					return designmemory.StatusIncomplete
				case memoryStageRouting:
					if proofKinds["route-readback"] && readbackConfirmed {
						return designmemory.StatusLiveVerified
					}
					if _, ok := obj["strategy"].(map[string]any); ok {
						return designmemory.StatusOfflineVerified
					}
					return designmemory.StatusIncomplete
				case memoryStageReadbackDiff:
					if readbackConfirmed {
						return designmemory.StatusLiveVerified
					}
					if _, ok := obj["diff"].(map[string]any); ok {
						return designmemory.StatusOfflineVerified
					}
					return designmemory.StatusSourceOnly
				}
				return designmemory.StatusIncomplete
			}
			for _, stage := range memoryStageNames {
				stageStatuses[stage] = statusOf(stage)
			}
			if !allowPartial {
				for _, stage := range memoryStageNames {
					if stageStatuses[stage] == designmemory.StatusMissing || stageStatuses[stage] == designmemory.StatusIncomplete {
						return fmt.Errorf("stage %s is %s; fill the capture or re-run with --allow-partial", stage, stageStatuses[stage])
					}
				}
			}

			// Manifest and semantic identity.
			manifest := memoryManifest{
				SchemaVersion: 1,
				Kind:          "design-memory",
				Title:         capDoc.Title,
				Stages:        map[string]memoryFileRef{},
				Auxiliary:     map[string]memoryFileRef{},
				Compatibility: capDoc.Compatibility,
				Links:         capDoc.Links,
				Completeness:  &memoryCompleteness{Gaps: memoryCaptureStages(stageStatuses)},
			}
			for _, stage := range memoryStageNames {
				doc, ok := docs[stage]
				if !ok {
					manifest.Stages[stage] = memoryFileRef{Status: string(designmemory.StatusMissing)}
					continue
				}
				manifest.Stages[stage] = memoryFileRef{
					File: doc.File, SHA256: memorySHA256Hex(doc.Raw), Status: string(stageStatuses[stage]),
				}
			}
			for _, aux := range memoryRequiredAuxNames {
				doc := docs[aux]
				manifest.Auxiliary[aux] = memoryFileRef{File: doc.File, SHA256: memorySHA256Hex(doc.Raw)}
			}
			derivedStatus := memoryDerivedRecordStatus(stageStatuses)
			manifest.RecordStatus = derivedStatus
			envelope, err := memoryRecordEnvelope(manifest, docs)
			if err != nil {
				return err
			}
			contentID, err := designmemory.ContentID(envelope)
			if err != nil {
				return err
			}
			manifest.ID = contentID
			_, semSHA, err := memoryComputeSemanticSHA(envelope)
			if err != nil {
				return err
			}
			_ = semSHA
			now := time.Now().UTC().Format(time.RFC3339)
			manifest.Provenance = json.RawMessage(fmt.Sprintf(`{"capturedAt":%q,"sealedAt":%q,"sanitized":true}`, now, now))
			manifestRaw := jsonMarshalIndentNoEscape(manifest)

			// Write into a temp directory next to the target and validate it.
			target := outDir
			if target == "" {
				target = filepath.Join(memoryDefaultRecordsDir(), contentID)
			}
			parent := filepath.Dir(target)
			if err := os.MkdirAll(parent, 0o755); err != nil {
				return err
			}
			if _, err := os.Stat(target); err == nil {
				existing, res := auditMemoryRecord(target, designmemory.OriginLocal, evidenceDir)
				if existing != nil && res.Valid && existing.SemanticSHA256 == semSHA && existing.Manifest.ID == contentID {
					if jsonOut {
						return memoryWriteJSON(stdout, map[string]any{
							"schemaVersion": 1, "id": contentID, "path": target, "recordStatus": derivedStatus,
							"evidenceBasis": string(existing.EvidenceBasis), "idempotent": true,
						})
					}
					fmt.Fprintf(stdout, "record already sealed: %s\n", target)
					return nil
				}
				return memoryFormatError("target %s already exists with different content", target)
			}
			tmp, err := os.MkdirTemp(parent, ".seal-*")
			if err != nil {
				return err
			}
			cleanup := true
			defer func() {
				if cleanup {
					_ = os.RemoveAll(tmp)
				}
			}()
			if err := os.WriteFile(filepath.Join(tmp, "manifest.json"), manifestRaw, 0o644); err != nil {
				return err
			}
			for name, doc := range docs {
				if err := os.WriteFile(filepath.Join(tmp, doc.File), doc.Raw, 0o644); err != nil {
					return err
				}
				_ = name
			}
			sealedRec, sealedRes := auditMemoryRecord(tmp, designmemory.OriginLocal, evidenceDir)
			if sealedRec == nil || !sealedRes.Valid {
				return fmt.Errorf("sealed record failed self-validation: %v", sealedRes.Issues)
			}
			if err := os.Rename(tmp, target); err != nil {
				return err
			}
			cleanup = false
			if jsonOut {
				return memoryWriteJSON(stdout, map[string]any{
					"schemaVersion": 1, "id": contentID, "path": target,
					"recordStatus": derivedStatus, "evidenceBasis": string(sealedRec.EvidenceBasis),
					"computedId": sealedRes.ComputedID,
				})
			}
			fmt.Fprintf(stdout, "sealed %s -> %s (%s, %s)\n", contentID, target, derivedStatus, sealedRec.EvidenceBasis)
			return nil
		},
	}
	cmd.Flags().StringVar(&captureDir, "from", "", "capture directory (required)")
	cmd.Flags().StringVar(&outDir, "out", "", "output record directory (default <memory root>/records/<id>)")
	cmd.Flags().BoolVar(&allowPartial, "allow-partial", false, "allow sealing missing/incomplete stages")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "emit JSON summary")
	_ = cmd.MarkFlagRequired("from")
	return cmd
}

func isStageName(name string) bool {
	for _, s := range memoryStageNames {
		if s == name {
			return true
		}
	}
	return false
}

func memoryComputeSemanticSHA(envelope map[string]any) (string, string, error) {
	id, err := designmemory.ContentID(envelope)
	if err != nil {
		return "", "", err
	}
	sem, err := designmemory.SemanticHash(envelope)
	if err != nil {
		return "", "", err
	}
	return id, sem, nil
}
