package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/zhoushoujianwork/easyeda-agent/internal/designmemory"
)

const (
	memoryRecordStatusLive           = "live-verified"
	memoryRecordStatusPartialLive    = "partial-live-verified"
	memoryRecordStatusOffline        = "offline-verified"
	memoryRecordStatusIncomplete     = "incomplete"
	memoryStageRequirements          = "requirements"
	memoryStageSelection             = "selection"
	memoryStageConnectivity          = "connectivity"
	memoryStageLayoutPlan            = "layout-plan"
	memoryStageRouting               = "routing"
	memoryStageReadbackDiff          = "readback-diff"
	memoryAuxUnits                   = "units"
	memoryAuxDecisions               = "decisions"
	memoryAuxPitfalls                = "pitfalls"
	memoryAuxReuse                   = "reuse"
	memoryAuxEvidence                = "evidence"
	memoryAuxAttestation             = "attestation"
	memoryEnvDir                     = "EASYEDA_MEMORY_DIR"
	memoryDefaultDirName             = ".easyeda-agent"
	memoryDefaultDesignMemoryDirName = "design-memory"
)

var memoryStageNames = []string{
	memoryStageRequirements,
	memoryStageSelection,
	memoryStageConnectivity,
	memoryStageLayoutPlan,
	memoryStageRouting,
	memoryStageReadbackDiff,
}

var memoryRequiredAuxNames = []string{
	memoryAuxUnits, memoryAuxDecisions, memoryAuxPitfalls, memoryAuxReuse, memoryAuxEvidence,
}

var memoryAllowedTopKeys = map[string]map[string]bool{
	memoryStageRequirements: keysSet("schemaVersion", "source", "constraints", "interfaces", "mechanical", "manufacturing", "openItems", "tags", "targetFacts"),
	memoryStageSelection:    keysSet("schemaVersion", "components"),
	memoryStageConnectivity: keysSet("schemaVersion", "source", "components", "pins", "nets", "pinNet", "modules"),
	memoryStageLayoutPlan:   keysSet("schemaVersion", "schematic", "pcb"),
	memoryStageRouting:      keysSet("schemaVersion", "rules", "strategy", "result"),
	memoryStageReadbackDiff: keysSet("schemaVersion", "targetSha256", "checkpoint", "diff", "checks"),
	memoryAuxUnits:          keysSet("schemaVersion", "units"),
	memoryAuxDecisions:      keysSet("schemaVersion", "decisions"),
	memoryAuxPitfalls:       keysSet("schemaVersion", "pitfalls"),
	memoryAuxReuse:          keysSet("schemaVersion", "slots", "stageReuse", "predicates", "adaptations", "forbidden"),
	memoryAuxEvidence:       keysSet("schemaVersion", "proofs"),
	memoryAuxAttestation:    keysSet("schemaVersion", "curator", "reviewRef", "reviewedAt", "sourceRecordId", "sourceVersion", "reviewedSha256", "notes"),
}

func keysSet(keys ...string) map[string]bool {
	out := make(map[string]bool, len(keys))
	for _, k := range keys {
		out[k] = true
	}
	return out
}

// memoryFileRef is one stage/auxiliary file entry in manifest.json.
type memoryFileRef struct {
	File   string `json:"file,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
	Status string `json:"status,omitempty"`
}

type memoryCompleteness struct {
	Gaps []string `json:"gaps,omitempty"`
}

type memoryManifest struct {
	SchemaVersion int                      `json:"schemaVersion"`
	Kind          string                   `json:"kind"`
	ID            string                   `json:"id"`
	Title         string                   `json:"title"`
	RecordStatus  string                   `json:"recordStatus"`
	Stages        map[string]memoryFileRef `json:"stages"`
	Auxiliary     map[string]memoryFileRef `json:"auxiliary"`
	Compatibility json.RawMessage          `json:"compatibility"`
	Links         json.RawMessage          `json:"links"`
	Completeness  *memoryCompleteness      `json:"completeness,omitempty"`
	Provenance    json.RawMessage          `json:"provenance,omitempty"`
}

type memoryDoc struct {
	File            string
	Raw             []byte
	JSON            any
	CanonicalSHA256 string
}

type memoryRecord struct {
	Dir             string
	Origin          designmemory.LibraryOrigin
	Manifest        memoryManifest
	ManifestRaw     []byte
	Docs            map[string]memoryDoc
	SemanticSHA256  string
	RecordStatus    string
	StageStatuses   map[string]designmemory.StageStatus
	EvidenceBasis   designmemory.EvidenceBasis
	EvidenceReasons []string
	Validation      memoryValidationResult
}

type memoryValidationResult struct {
	SchemaVersion   int      `json:"schemaVersion"`
	Path            string   `json:"path,omitempty"`
	ID              string   `json:"id,omitempty"`
	Valid           bool     `json:"valid"`
	DeclaredStatus  string   `json:"declaredStatus,omitempty"`
	RecordStatus    string   `json:"recordStatus,omitempty"`
	EvidenceBasis   string   `json:"evidenceBasis,omitempty"`
	EvidenceReasons []string `json:"evidenceReasons,omitempty"`
	Origin          string   `json:"origin,omitempty"`
	ComputedID      string   `json:"computedId,omitempty"`
	SemanticSHA256  string   `json:"semanticSha256,omitempty"`
	Issues          []string `json:"issues,omitempty"`
	Warnings        []string `json:"warnings,omitempty"`
}

func memorySHA256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func memoryDefaultHome() string {
	if dir := strings.TrimSpace(os.Getenv(memoryEnvDir)); dir != "" {
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		home = os.Getenv("HOME")
	}
	return filepath.Join(home, memoryDefaultDirName, memoryDefaultDesignMemoryDirName)
}

func memoryDefaultRecordsDir() string  { return filepath.Join(memoryDefaultHome(), "records") }
func memoryDefaultEvidenceDir() string { return filepath.Join(memoryDefaultHome(), "evidence") }

type memoryLibrary struct {
	Dir    string
	Origin designmemory.LibraryOrigin
	Local  bool // true: directory contains records directly, false: records may be under records/
}

func memoryReadOnlyLibraries(libraryDirs, trustedDirs []string) []memoryLibrary {
	var out []memoryLibrary
	for _, d := range libraryDirs {
		if d = strings.TrimSpace(d); d != "" {
			out = append(out, memoryLibrary{Dir: d, Origin: designmemory.OriginImported})
		}
	}
	for _, d := range trustedDirs {
		if d = strings.TrimSpace(d); d != "" {
			out = append(out, memoryLibrary{Dir: d, Origin: designmemory.OriginTrustedLibrary})
		}
	}
	return out
}

func memoryAllLibraries(libraryDirs, trustedDirs []string, includeLocal bool) []memoryLibrary {
	var out []memoryLibrary
	if includeLocal {
		out = append(out, memoryLibrary{Dir: memoryDefaultRecordsDir(), Origin: designmemory.OriginLocal, Local: true})
	}
	out = append(out, memoryReadOnlyLibraries(libraryDirs, trustedDirs)...)
	return out
}

func memoryEnsureEOF(dec *json.Decoder) error {
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return fmt.Errorf("unexpected trailing JSON value")
		}
		return err
	}
	return nil
}

func memoryDecodeAny(raw []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	if err := memoryEnsureEOF(dec); err != nil {
		return nil, err
	}
	return v, nil
}

func memoryDecodeStrict(raw []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	return memoryEnsureEOF(dec)
}

func memorySafeRecordPath(dir, rel string) (string, error) {
	if strings.TrimSpace(rel) == "" {
		return "", fmt.Errorf("empty file path")
	}
	if filepath.IsAbs(rel) {
		return "", fmt.Errorf("absolute path is not allowed: %q", rel)
	}
	clean := filepath.Clean(rel)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path escapes record directory: %q", rel)
	}
	full := filepath.Join(dir, clean)
	back, err := filepath.Rel(dir, full)
	if err != nil || back == ".." || strings.HasPrefix(back, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path escapes record directory: %q", rel)
	}
	current := dir
	for _, part := range strings.Split(clean, string(filepath.Separator)) {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if os.IsNotExist(err) {
			break
		}
		if err != nil {
			return "", err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("symlink is not allowed: %q", rel)
		}
	}
	return full, nil
}

func memoryValidRecordStatus(s string) bool {
	switch s {
	case memoryRecordStatusLive, memoryRecordStatusPartialLive, memoryRecordStatusOffline, memoryRecordStatusIncomplete:
		return true
	}
	return false
}

func memoryDerivedRecordStatus(statuses map[string]designmemory.StageStatus) string {
	for _, stage := range memoryStageNames {
		st, ok := statuses[stage]
		if !ok || st == designmemory.StatusMissing || st == designmemory.StatusIncomplete {
			return memoryRecordStatusIncomplete
		}
	}
	reqOK := statuses[memoryStageRequirements] == designmemory.StatusSourceOnly ||
		statuses[memoryStageRequirements] == designmemory.StatusOfflineVerified ||
		statuses[memoryStageRequirements] == designmemory.StatusLiveVerified
	selOK := statuses[memoryStageSelection] == designmemory.StatusOfflineVerified ||
		statuses[memoryStageSelection] == designmemory.StatusLiveVerified
	execLive := statuses[memoryStageConnectivity] == designmemory.StatusLiveVerified &&
		statuses[memoryStageLayoutPlan] == designmemory.StatusLiveVerified &&
		statuses[memoryStageRouting] == designmemory.StatusLiveVerified &&
		statuses[memoryStageReadbackDiff] == designmemory.StatusLiveVerified
	if reqOK && selOK && execLive {
		return memoryRecordStatusLive
	}
	for _, stage := range memoryStageNames {
		if statuses[stage] == designmemory.StatusLiveVerified {
			return memoryRecordStatusPartialLive
		}
	}
	return memoryRecordStatusOffline
}

func memoryCheckTopKeys(name string, v any) []string {
	obj, ok := v.(map[string]any)
	if !ok {
		return []string{fmt.Sprintf("%s: document must be a JSON object", name)}
	}
	allowed, ok := memoryAllowedTopKeys[name]
	if !ok {
		return nil
	}
	var issues []string
	for k := range obj {
		if !allowed[k] {
			issues = append(issues, fmt.Sprintf("%s: unknown top-level field %q", name, k))
		}
	}
	sv, ok := obj["schemaVersion"]
	if !ok {
		issues = append(issues, fmt.Sprintf("%s: schemaVersion is required", name))
	} else if num, ok := sv.(json.Number); !ok || string(num) != "1" {
		issues = append(issues, fmt.Sprintf("%s: schemaVersion must be 1", name))
	}
	return issues
}

// auditMemoryRecord loads and validates one record directory. It returns a
// record when manifest parsing succeeded and a validation result always.
func auditMemoryRecord(dir string, origin designmemory.LibraryOrigin, evidenceDir string) (*memoryRecord, memoryValidationResult) {
	res := memoryValidationResult{SchemaVersion: 1, Path: dir, Origin: string(origin)}
	addIssue := func(format string, args ...any) {
		res.Issues = append(res.Issues, fmt.Sprintf(format, args...))
	}
	recordRoot, err := os.OpenRoot(dir)
	if err != nil {
		addIssue("manifest-unreadable: %v", err)
		return nil, res
	}
	defer recordRoot.Close()
	rawManifest, err := recordRoot.ReadFile("manifest.json")
	if err != nil {
		addIssue("manifest-unreadable: %v", err)
		return nil, res
	}
	var manifest memoryManifest
	if err := memoryDecodeStrict(rawManifest, &manifest); err != nil {
		addIssue("manifest-invalid: %v", err)
		return nil, res
	}
	res.DeclaredStatus = manifest.RecordStatus
	res.ID = manifest.ID
	if manifest.SchemaVersion != 1 {
		addIssue("manifest-schema-version: %d", manifest.SchemaVersion)
	}
	if manifest.Kind != "design-memory" {
		addIssue("manifest-kind: got %q", manifest.Kind)
	}
	if !designmemory.ValidRecordID(manifest.ID) {
		addIssue("manifest-invalid-id: %q", manifest.ID)
	}
	if strings.TrimSpace(manifest.Title) == "" {
		addIssue("manifest-title-missing")
	}
	if !memoryValidRecordStatus(manifest.RecordStatus) {
		addIssue("manifest-invalid-record-status: %q", manifest.RecordStatus)
	}
	if len(manifest.Compatibility) == 0 {
		addIssue("manifest-missing-compatibility")
	}
	if len(manifest.Links) == 0 {
		addIssue("manifest-missing-links")
	}
	if manifest.Completeness != nil {
		for _, g := range manifest.Completeness.Gaps {
			res.Warnings = append(res.Warnings, "gap:"+g)
		}
	}

	rec := &memoryRecord{
		Dir:           dir,
		Origin:        origin,
		Manifest:      manifest,
		ManifestRaw:   rawManifest,
		Docs:          map[string]memoryDoc{},
		StageStatuses: map[string]designmemory.StageStatus{},
	}
	loadDoc := func(name string, ref memoryFileRef, requireFile bool) (memoryDoc, bool) {
		if strings.TrimSpace(ref.File) == "" {
			if requireFile {
				addIssue("%s: file entry is missing", name)
			}
			return memoryDoc{}, false
		}
		_, err := memorySafeRecordPath(dir, ref.File)
		if err != nil {
			addIssue("%s: %v", name, err)
			return memoryDoc{}, false
		}
		raw, err := recordRoot.ReadFile(ref.File)
		if err != nil {
			addIssue("%s: file-unreadable: %v", name, err)
			return memoryDoc{}, false
		}
		if !designmemory.IsLowerHex64(ref.SHA256) {
			addIssue("%s: invalid sha256 field", name)
		} else if got := memorySHA256Hex(raw); got != ref.SHA256 {
			addIssue("%s: file-sha256-mismatch: got %s want %s", name, got, ref.SHA256)
		}
		parsed, err := memoryDecodeAny(raw)
		if err != nil {
			addIssue("%s: invalid JSON: %v", name, err)
			return memoryDoc{}, false
		}
		for _, issue := range memoryCheckTopKeys(name, parsed) {
			addIssue("%s", issue)
		}
		canon, err := designmemory.SemanticHash(parsed)
		if err != nil {
			addIssue("%s: canonicalization failed: %v", name, err)
			return memoryDoc{}, false
		}
		doc := memoryDoc{File: ref.File, Raw: raw, JSON: parsed, CanonicalSHA256: canon}
		rec.Docs[name] = doc
		return doc, true
	}

	stageStatusOK := true
	for _, stage := range memoryStageNames {
		ref, ok := manifest.Stages[stage]
		if !ok {
			addIssue("stage-missing:%s", stage)
			stageStatusOK = false
			continue
		}
		status := designmemory.StageStatus(ref.Status)
		if !designmemory.ValidStageStatus(status) {
			addIssue("%s: invalid stage status %q", stage, ref.Status)
			stageStatusOK = false
			continue
		}
		rec.StageStatuses[stage] = status
		if status == designmemory.StatusMissing || status == designmemory.StatusIncomplete {
			loadDoc(stage, ref, false)
			continue
		}
		loadDoc(stage, ref, true)
	}
	// Reject unexpected stage keys.
	for stage := range manifest.Stages {
		if !designmemory.ValidStage(designmemory.Stage(stage)) {
			addIssue("manifest: unknown stage %q", stage)
		}
	}
	for _, aux := range memoryRequiredAuxNames {
		ref, ok := manifest.Auxiliary[aux]
		if !ok {
			addIssue("auxiliary-missing:%s", aux)
			continue
		}
		loadDoc(aux, ref, true)
	}
	if ref, ok := manifest.Auxiliary[memoryAuxAttestation]; ok {
		loadDoc(memoryAuxAttestation, ref, true)
	}
	for aux := range manifest.Auxiliary {
		isAux := false
		for _, known := range append(append([]string(nil), memoryRequiredAuxNames...), memoryAuxAttestation) {
			if aux == known {
				isAux = true
				break
			}
		}
		if !isAux {
			addIssue("manifest: unknown auxiliary %q", aux)
		}
	}

	// Content ID envelope: semantic hashes of stage/aux documents (excluding
	// attestation) plus compatibility and links. Volatile provenance/status
	// fields are excluded by designmemory.ContentID.
	if stageStatusOK && len(res.Issues) == 0 {
		compat, err1 := memoryDecodeAny(manifest.Compatibility)
		links, err2 := memoryDecodeAny(manifest.Links)
		if err1 != nil || err2 != nil {
			addIssue("manifest-semantic-fields-invalid")
		} else {
			stages := map[string]any{}
			for _, s := range memoryStageNames {
				if d, ok := rec.Docs[s]; ok {
					stages[s] = d.CanonicalSHA256
				}
			}
			aux := map[string]any{}
			for _, a := range memoryRequiredAuxNames {
				if d, ok := rec.Docs[a]; ok {
					aux[a] = d.CanonicalSHA256
				}
			}
			envelope := map[string]any{
				"schemaVersion": manifest.SchemaVersion,
				"kind":          manifest.Kind,
				"title":         manifest.Title,
				"stages":        stages,
				"auxiliary":     aux,
				"compatibility": compat,
				"links":         links,
			}
			semSha, err := designmemory.SemanticHash(envelope)
			if err != nil {
				addIssue("content-id-compute-failed: %v", err)
			} else {
				rec.SemanticSHA256 = semSha
				res.SemanticSHA256 = semSha
				computedID, err := designmemory.ContentID(envelope)
				if err != nil {
					addIssue("content-id-compute-failed: %v", err)
				} else {
					res.ComputedID = computedID
					rec.Docs["__envelope"] = memoryDoc{}
					if manifest.ID != computedID {
						addIssue("content-id-mismatch: declared %s computed %s", manifest.ID, computedID)
					}
				}
			}
		}
	}

	// Derived record status.
	if len(rec.StageStatuses) == len(memoryStageNames) {
		derived := memoryDerivedRecordStatus(rec.StageStatuses)
		res.RecordStatus = derived
		rec.RecordStatus = derived
		if manifest.RecordStatus != derived {
			addIssue("record-status-mismatch: declared %s derived %s", manifest.RecordStatus, derived)
		}
	}

	// Evidence proofs and references.
	proofKinds := map[string]bool{}
	proofsValid := true
	if evDoc, ok := rec.Docs[memoryAuxEvidence]; ok {
		var ev struct {
			Proofs []struct {
				ID       string `json:"id"`
				Kind     string `json:"kind"`
				Result   string `json:"result"`
				Artifact struct {
					SHA256 string `json:"sha256"`
					Bytes  int64  `json:"bytes"`
				} `json:"artifact"`
			} `json:"proofs"`
		}
		dec := json.NewDecoder(bytes.NewReader(evDoc.Raw))
		dec.UseNumber()
		if err := dec.Decode(&ev); err != nil {
			addIssue("evidence-invalid: %v", err)
			proofsValid = false
		} else {
			seen := map[string]bool{}
			missing := []string{}
			for _, p := range ev.Proofs {
				if strings.TrimSpace(p.ID) == "" {
					addIssue("evidence-proof-missing-id")
					proofsValid = false
					continue
				}
				if seen[p.ID] {
					addIssue("evidence-proof-duplicate:%s", p.ID)
					proofsValid = false
				}
				seen[p.ID] = true
				if p.Result == "pass" {
					proofKinds[p.Kind] = true
				}
				if !designmemory.IsLowerHex64(p.Artifact.SHA256) {
					addIssue("evidence-proof-invalid-artifact-sha256:%s", p.ID)
					proofsValid = false
					continue
				}
				full := filepath.Join(evidenceDir, p.Artifact.SHA256)
				raw, err := os.ReadFile(full)
				if err != nil {
					missing = append(missing, p.ID)
					continue
				}
				if got := memorySHA256Hex(raw); got != p.Artifact.SHA256 {
					addIssue("evidence-blob-hash-mismatch:%s", p.ID)
					missing = append(missing, p.ID)
					proofsValid = false
				}
			}
			// Evidence references in stage/aux docs must exist.
			refs := map[string]bool{}
			for name, doc := range rec.Docs {
				if name == "__envelope" || name == memoryAuxEvidence || name == memoryAuxAttestation {
					continue
				}
				memoryCollectEvidenceRefs(doc.JSON, refs)
			}
			refNames := make([]string, 0, len(refs))
			for r := range refs {
				refNames = append(refNames, r)
			}
			sort.Strings(refNames)
			for _, r := range refNames {
				if !seen[r] {
					addIssue("evidence-ref-missing:%s", r)
				}
			}
			// Stage-specific live evidence gates.
			checkStageProofs := func(stage string, required ...string) {
				if rec.StageStatuses[stage] != designmemory.StatusLiveVerified {
					return
				}
				for _, kind := range required {
					if !proofKinds[kind] {
						addIssue("live-evidence-missing:%s:%s", stage, kind)
					}
				}
			}
			if rec.StageStatuses[memoryStageSelection] == designmemory.StatusOfflineVerified ||
				rec.StageStatuses[memoryStageSelection] == designmemory.StatusLiveVerified {
				if !proofKinds["lib-readback"] {
					addIssue("live-evidence-missing:%s:lib-readback", memoryStageSelection)
				}
			}
			checkStageProofs(memoryStageConnectivity, "connectivity-readback")
			checkStageProofs(memoryStageLayoutPlan, "layout-check")
			checkStageProofs(memoryStageRouting, "route-readback")
			checkStageProofs(memoryStageReadbackDiff, "save", "reload", "readback", "diff")
			if rec.StageStatuses[memoryStageReadbackDiff] == designmemory.StatusLiveVerified {
				if doc, ok := rec.Docs[memoryStageReadbackDiff]; ok {
					obj, _ := doc.JSON.(map[string]any)
					if !memoryBoolAt(obj, "checkpoint", "save", "saved") {
						addIssue("readback-save-not-confirmed")
					}
					if !memoryBoolAt(obj, "checkpoint", "reload", "completed") {
						addIssue("readback-reload-not-confirmed")
					}
					if memoryStringAt(obj, "checkpoint", "freshReadback", "sha256") == "" {
						addIssue("readback-fresh-readback-missing")
					}
					if !memoryBoolAt(obj, "diff", "matched") {
						addIssue("readback-diff-not-matched")
					}
				}
			}
			// Evidence basis. If the evidence document itself failed to parse we
			// cannot claim locally-replayable; mark incomplete with reason.
			att, attReasons := memoryRecordAttestation(rec, manifest.ID, rec.SemanticSHA256)
			if len(attReasons) > 0 {
				for _, r := range attReasons {
					addIssue("attestation-invalid:%s", r)
				}
			}
			if !proofsValid {
				rec.EvidenceBasis = designmemory.EvidenceIncomplete
				rec.EvidenceReasons = []string{"evidence-invalid"}
			} else {
				basis := designmemory.DeriveEvidenceBasis(designmemory.EvidenceBasisInput{
					RecordID:              manifest.ID,
					SemanticSha256:        rec.SemanticSHA256,
					Origin:                origin,
					LocalEvidenceComplete: len(missing) == 0 && len(ev.Proofs) > 0,
					MissingEvidence:       missing,
					Attestation:           att,
				})
				rec.EvidenceBasis = basis.Basis
				rec.EvidenceReasons = basis.Reasons
			}
		}
	} else {
		rec.EvidenceBasis = designmemory.EvidenceIncomplete
		rec.EvidenceReasons = []string{"evidence-file-unavailable"}
	}
	res.EvidenceBasis = string(rec.EvidenceBasis)
	res.EvidenceReasons = append([]string(nil), rec.EvidenceReasons...)

	// Validate unit/reuse docs as part of the record schema; this is also the
	// schema used by match/reuse-plan.
	if rec.Docs != nil {
		if doc, ok := rec.Docs[memoryAuxUnits]; ok {
			if _, err := memoryParseUnitsDoc(doc.Raw); err != nil {
				addIssue("units-invalid: %v", err)
			}
		}
		if doc, ok := rec.Docs[memoryAuxReuse]; ok {
			if _, err := memoryParseReuseDoc(doc.Raw); err != nil {
				addIssue("reuse-invalid: %v", err)
			}
		}
	}
	if rec.EvidenceBasis == designmemory.EvidenceIncomplete {
		addIssue("evidence-basis-incomplete")
	}
	res.Valid = len(res.Issues) == 0
	rec.Validation = res
	return rec, res
}

func memoryRecordAttestation(rec *memoryRecord, recordID, semanticSHA string) (*designmemory.Attestation, []string) {
	doc, ok := rec.Docs[memoryAuxAttestation]
	if !ok {
		return nil, nil
	}
	att, err := designmemory.ParseAttestationJSON(doc.Raw)
	if err != nil {
		return nil, []string{err.Error()}
	}
	// Return it; DeriveEvidenceBasis performs trust and semantic checks. A
	// structurally invalid attestation from a trusted origin must not silently
	// pass, so pre-check shape here and report reasons as issues only when the
	// record claims an attestation? The basis derivation itself will leave the
	// record incomplete when reasons exist; keep att as-is and let Derive do it.
	return att, nil
}

func memoryCollectEvidenceRefs(v any, out map[string]bool) {
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			if k == "evidenceRef" || k == "evidenceRefs" || strings.HasSuffix(k, "EvidenceRef") || strings.HasSuffix(k, "EvidenceRefs") {
				collectRefStrings(val, out)
			}
			memoryCollectEvidenceRefs(val, out)
		}
	case []any:
		for _, e := range x {
			memoryCollectEvidenceRefs(e, out)
		}
	}
}

func collectRefStrings(v any, out map[string]bool) {
	switch x := v.(type) {
	case string:
		if strings.TrimSpace(x) != "" {
			out[x] = true
		}
	case []any:
		for _, e := range x {
			collectRefStrings(e, out)
		}
	}
}

func memoryMapAt(m map[string]any, keys ...string) (map[string]any, bool) {
	cur := m
	for _, k := range keys {
		next, ok := cur[k].(map[string]any)
		if !ok {
			return nil, false
		}
		cur = next
	}
	return cur, true
}

func memoryBoolAt(m map[string]any, keys ...string) bool {
	if len(keys) == 0 {
		return false
	}
	parent, ok := memoryMapAt(m, keys[:len(keys)-1]...)
	if !ok {
		return false
	}
	b, ok := parent[keys[len(keys)-1]].(bool)
	return ok && b
}

func memoryStringAt(m map[string]any, keys ...string) string {
	if len(keys) == 0 {
		return ""
	}
	parent, ok := memoryMapAt(m, keys[:len(keys)-1]...)
	if !ok {
		return ""
	}
	s, _ := parent[keys[len(keys)-1]].(string)
	return s
}

// memoryRecordEnvelope builds the canonical semantic envelope used for content
// ID and full semantic hash. It mirrors auditMemoryRecord's ID calculation.
func memoryRecordEnvelope(manifest memoryManifest, docs map[string]memoryDoc) (map[string]any, error) {
	compat, err := memoryDecodeAny(manifest.Compatibility)
	if err != nil {
		return nil, fmt.Errorf("compatibility: %w", err)
	}
	links, err := memoryDecodeAny(manifest.Links)
	if err != nil {
		return nil, fmt.Errorf("links: %w", err)
	}
	stages := map[string]any{}
	for _, s := range memoryStageNames {
		if d, ok := docs[s]; ok {
			stages[s] = d.CanonicalSHA256
		}
	}
	aux := map[string]any{}
	for _, a := range memoryRequiredAuxNames {
		if d, ok := docs[a]; ok {
			aux[a] = d.CanonicalSHA256
		}
	}
	return map[string]any{
		"schemaVersion": manifest.SchemaVersion,
		"kind":          manifest.Kind,
		"title":         manifest.Title,
		"stages":        stages,
		"auxiliary":     aux,
		"compatibility": compat,
		"links":         links,
	}, nil
}

// memoryLibrariesFromRecords lists record directories from a library.
func memoryLoadLibrary(lib memoryLibrary, evidenceDir string) []*memoryRecord {
	var records []*memoryRecord
	base := lib.Dir
	if !lib.Local {
		// Accept a library root containing dm_* directories directly or a
		// memory-home style root containing records/dm_*.
		if entries, err := os.ReadDir(base); err == nil {
			hasRecord := false
			for _, e := range entries {
				if e.IsDir() && strings.HasPrefix(e.Name(), "dm_") {
					hasRecord = true
					break
				}
			}
			if !hasRecord {
				if st, err := os.Stat(filepath.Join(base, "records")); err == nil && st.IsDir() {
					base = filepath.Join(base, "records")
				}
			}
		}
	}
	entries, err := os.ReadDir(base)
	if err != nil {
		return nil
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), "dm_") {
			continue
		}
		rec, _ := auditMemoryRecord(filepath.Join(base, e.Name()), lib.Origin, evidenceDir)
		if rec != nil && rec.Validation.Valid {
			records = append(records, rec)
		}
	}
	return records
}

func memoryLoadAllValidRecords(libraryDirs, trustedDirs []string, evidenceDir string) []*memoryRecord {
	var out []*memoryRecord
	seen := map[string]*memoryRecord{}
	for _, rec := range memoryLoadBuiltinRecords(evidenceDir) {
		if _, ok := seen[rec.Manifest.ID]; ok {
			continue
		}
		seen[rec.Manifest.ID] = rec
		out = append(out, rec)
	}
	for _, lib := range memoryAllLibraries(libraryDirs, trustedDirs, true) {
		for _, rec := range memoryLoadLibrary(lib, evidenceDir) {
			if prev, ok := seen[rec.Manifest.ID]; ok {
				// Duplicate id from different origins: keep local/trusted first
				// only when identical content; otherwise skip ambiguous later copy.
				if prev.SemanticSHA256 != rec.SemanticSHA256 {
					continue
				}
				continue
			}
			seen[rec.Manifest.ID] = rec
			out = append(out, rec)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Manifest.ID < out[j].Manifest.ID })
	return out
}

func memoryResolveRecord(arg string, libraryDirs, trustedDirs []string, evidenceDir string) (*memoryRecord, memoryValidationResult, error) {
	arg = strings.TrimSpace(arg)
	if arg == "" {
		return nil, memoryValidationResult{}, fmt.Errorf("record directory or id is required")
	}
	if st, err := os.Stat(arg); err == nil && st.IsDir() {
		rec, res := auditMemoryRecord(arg, designmemory.OriginLocal, evidenceDir)
		return rec, res, nil
	}
	if !designmemory.ValidRecordID(arg) {
		return nil, memoryValidationResult{}, fmt.Errorf("record %q is neither an existing directory nor a dm_<16 hex> id", arg)
	}
	for _, rec := range memoryLoadBuiltinRecords(evidenceDir) {
		if rec.Manifest.ID == arg {
			return rec, rec.Validation, nil
		}
	}
	for _, lib := range memoryAllLibraries(libraryDirs, trustedDirs, true) {
		records := memoryLoadLibrary(lib, evidenceDir)
		for _, rec := range records {
			if rec.Manifest.ID == arg {
				return rec, rec.Validation, nil
			}
		}
		// Also inspect an invalid matching directory so validate can explain why
		// a requested id is not searchable.
		base := lib.Dir
		if !lib.Local {
			if entries, err := os.ReadDir(base); err == nil {
				hasRecord := false
				for _, e := range entries {
					if e.IsDir() && strings.HasPrefix(e.Name(), "dm_") {
						hasRecord = true
						break
					}
				}
				if !hasRecord {
					if st, err := os.Stat(filepath.Join(base, "records")); err == nil && st.IsDir() {
						base = filepath.Join(base, "records")
					}
				}
			}
		}
		candidate := filepath.Join(base, arg)
		if st, err := os.Stat(candidate); err == nil && st.IsDir() {
			rec, res := auditMemoryRecord(candidate, lib.Origin, evidenceDir)
			return rec, res, nil
		}
	}
	return nil, memoryValidationResult{SchemaVersion: 1, ID: arg, Issues: []string{"record-not-found:" + arg}}, nil
}
