package app

// pcb_risk_grade.go — L1/L2/L3 risk-grade layer for `pcb check` and
// `pcb drc --json`. Every conclusion binds to one saved/reloaded board
// version (`target.snapshotDigest`) and one fresh native DRC evidence file;
// the existing `pcb check.passed` / `--strict` contract is left untouched.

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"
	"unicode/utf16"
)

const (
	pcbRiskGradeVersion = 1

	pcbRiskDisclaimer = "未做完整 SI/PI/热仿真、未做实物验证"

	// L1 blockers.
	riskBlockerL1NotEvaluated      = "L1_NOT_EVALUATED"
	riskBlockerL1TargetMismatch    = "L1_EVIDENCE_TARGET_MISMATCH"
	riskBlockerL1Failed            = "L1_FAILED"
	riskBlockerCheckTargetUnstable = "CHECK_TARGET_UNSTABLE"

	// L2 / pre-sim blockers.
	riskBlockerPresimDisabled                       = "PRESIM_DISABLED"
	riskBlockerPresimHighRisk                       = "PRESIM_HIGH_RISK"
	riskBlockerPresimRulesDisabled                  = "PRESIM_RULES_DISABLED"
	riskBlockerPresimReportUnavailable              = "PRESIM_PCB_REPORT_UNAVAILABLE"
	riskBlockerPresimReportPartial                  = "PRESIM_PCB_REPORT_PARTIAL"
	riskBlockerPresimDeclaredConstraintsUnavailable = "PRESIM_DECLARED_CONSTRAINTS_UNAVAILABLE"
	riskBlockerPresimStackupUnverified              = "PRESIM_STACKUP_UNVERIFIED"
	riskBlockerPresimPourPlaneInventoryUnavailable  = "PRESIM_POUR_PLANE_INVENTORY_UNAVAILABLE"
	riskBlockerPresimMaterializedGNDUnavailable     = "PRESIM_MATERIALIZED_GND_UNAVAILABLE"
	riskBlockerPresimBlindPlaneUnjudged             = "PRESIM_BLIND_PLANE_UNJUDGED"
	riskBlockerPresimSpecDeclarationsUnavailable    = "PRESIM_SPEC_DECLARATIONS_UNAVAILABLE"
	riskBlockerPresimPadInventoryIncomplete         = "PRESIM_PAD_INVENTORY_INCOMPLETE"
	riskBlockerPresimPadCaptureIncomplete           = "PRESIM_PAD_CAPTURE_INCOMPLETE"
	riskBlockerPresimArcsUnavailable                = "PRESIM_ARCS_UNAVAILABLE"

	// L3 / DFM gate blockers.
	riskBlockerDfmErrorFindings           = "DFM_ERROR_FINDINGS"
	riskBlockerDfmIncomplete              = "DFM_INCOMPLETE"
	riskBlockerDfmGeometryCoverage        = "DFM_GEOMETRY_COVERAGE_INCOMPLETE"
	riskBlockerDfmArcsUnavailable         = "DFM_ARCS_UNAVAILABLE"
	riskBlockerDfmSilkUnavailable         = "DFM_SILK_UNAVAILABLE"
	riskBlockerDfmConstraintsUnavailable  = "DFM_CONSTRAINTS_UNAVAILABLE"
	riskBlockerDfmSlotDataUnavailable     = "DFM_SLOT_DATA_UNAVAILABLE"
	riskBlockerDfmOutlineUnavailable      = "DFM_OUTLINE_UNAVAILABLE"
	riskBlockerDfmHoleClearanceIncomplete = "DFM_HOLE_CLEARANCE_INCOMPLETE"
	riskBlockerDfmZoneCheckUnavailable    = "DFM_ZONE_CHECK_UNAVAILABLE"
	riskBlockerDfmConnectorUnavailable    = "DFM_CONNECTOR_CHECK_UNAVAILABLE"
	riskBlockerDfmAntennaIncomplete       = "DFM_ANTENNA_KEEPOUT_INCOMPLETE"
	riskBlockerDfmPourInventory           = "DFM_POUR_PLANE_INVENTORY_UNAVAILABLE"
	riskBlockerDfmStackupUnavailable      = "DFM_STACKUP_UNAVAILABLE"

	drcReportKindPCBDrc = "pcb-drc"

	maxDrcEvidenceBytes = 16 << 20
)

type riskBlocker struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type riskTargetContext struct {
	ProjectUUID  string `json:"projectUuid"`
	DocumentUUID string `json:"documentUuid"`
	DocumentType string `json:"documentType"`
	TabID        string `json:"tabId,omitempty"`
}

type riskTarget struct {
	ReloadID       string            `json:"reloadId"`
	PouredDigest   string            `json:"pouredDigest"`
	WindowID       string            `json:"windowId"`
	Context        riskTargetContext `json:"context"`
	SnapshotDigest string            `json:"snapshotDigest"`
}

type riskL1Evidence struct {
	Source         string `json:"source"`
	Passed         bool   `json:"passed"`
	CreatedAt      string `json:"createdAt"`
	EvidenceSHA256 string `json:"evidenceSha256"`
	SnapshotDigest string `json:"snapshotDigest"`
	TargetMatched  bool   `json:"targetMatched"`
}

type riskL1 struct {
	Status   string          `json:"status"`
	Evidence *riskL1Evidence `json:"evidence,omitempty"`
	Blockers []riskBlocker   `json:"blockers"`
}

type riskL2PreSim struct {
	Run           bool     `json:"run"`
	HighRisk      int      `json:"highRisk"`
	MediumRisk    int      `json:"mediumRisk"`
	LowRisk       int      `json:"lowRisk"`
	DisabledRules []string `json:"disabledRules"`
}

type riskL2 struct {
	Routing  string        `json:"routing"`
	Status   string        `json:"status"`
	PreSim   riskL2PreSim  `json:"preSim"`
	Blockers []riskBlocker `json:"blockers"`
}

type riskL3 struct {
	Status      string        `json:"status"`
	Recommended bool          `json:"recommended"`
	Disclaimer  string        `json:"disclaimer"`
	Blockers    []riskBlocker `json:"blockers"`
}

type riskLevels struct {
	L1 riskL1 `json:"L1"`
	L2 riskL2 `json:"L2"`
	L3 riskL3 `json:"L3"`
}

type riskDfmGate struct {
	Errors      int           `json:"errors"`
	Warnings    int           `json:"warnings"`
	Omitted     int           `json:"omitted"`
	Incomplete  bool          `json:"incomplete"`
	PassedForL3 bool          `json:"passedForL3"`
	Blockers    []riskBlocker `json:"blockers"`
}

type riskGradeReport struct {
	Version      int           `json:"version"`
	HighestLevel string        `json:"highestLevel"`
	Levels       riskLevels    `json:"levels"`
	DfmGate      riskDfmGate   `json:"dfmGate"`
	Blockers     []riskBlocker `json:"blockers"`
}

// drcEvidence is validated `pcb drc --json` evidence. Counts/netCounts/
// violations were verified before the struct is returned.
type drcEvidence struct {
	Passed         bool
	Total          int
	CreatedAt      string
	Target         riskTarget
	EvidenceSHA256 string
}

type riskGradeInput struct {
	Routing              *routingEvidence
	Evidence             *drcEvidence
	Target               *riskTarget
	TargetStabilityError string
	DisablePreSim        bool
	PreSim               *pcbPreSimReport
	DfmBlockers          []riskBlocker
	Summary              pcbCheckSummary
	Incomplete           bool
}

// ── DRC evidence parsing / validation ───────────────────────────────────────

func parseJSONObject(raw []byte, what string) (map[string]json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, fmt.Errorf("%s must be a JSON object", what)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &obj); err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	if obj == nil {
		return nil, fmt.Errorf("%s must be a JSON object", what)
	}
	return obj, nil
}

func fieldJSON(obj map[string]json.RawMessage, key, what string) (json.RawMessage, error) {
	raw, ok := obj[key]
	if !ok {
		return nil, fmt.Errorf("%s: missing required field %q", what, key)
	}
	return raw, nil
}

func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

func fieldString(obj map[string]json.RawMessage, key, what string, required bool) (string, bool, error) {
	raw, ok := obj[key]
	if !ok {
		if required {
			return "", false, fmt.Errorf("%s: missing required field %q", what, key)
		}
		return "", false, nil
	}
	if isJSONNull(raw) {
		if required {
			return "", false, fmt.Errorf("%s: field %q must be a string, got null", what, key)
		}
		return "", false, fmt.Errorf("%s: field %q must be a string, got null", what, key)
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", false, fmt.Errorf("%s: field %q must be a string: %w", what, key, err)
	}
	return s, true, nil
}

func fieldBool(obj map[string]json.RawMessage, key, what string) (bool, error) {
	raw, err := fieldJSON(obj, key, what)
	if err != nil {
		return false, err
	}
	if isJSONNull(raw) {
		return false, fmt.Errorf("%s: field %q must be a boolean, got null", what, key)
	}
	var b bool
	if err := json.Unmarshal(raw, &b); err != nil {
		return false, fmt.Errorf("%s: field %q must be a boolean: %w", what, key, err)
	}
	return b, nil
}

func fieldInt(obj map[string]json.RawMessage, key, what string) (int, error) {
	raw, err := fieldJSON(obj, key, what)
	if err != nil {
		return 0, err
	}
	if isJSONNull(raw) {
		return 0, fmt.Errorf("%s: field %q must be an integer, got null", what, key)
	}
	var n int
	if err := json.Unmarshal(raw, &n); err != nil {
		return 0, fmt.Errorf("%s: field %q must be an integer: %w", what, key, err)
	}
	return n, nil
}

func fieldIntMap(obj map[string]json.RawMessage, key, what string) (map[string]int, error) {
	raw, err := fieldJSON(obj, key, what)
	if err != nil {
		return nil, err
	}
	trimmed := bytes.TrimSpace(raw)
	if isJSONNull(raw) || len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, fmt.Errorf("%s: field %q must be a JSON object", what, key)
	}
	var m map[string]int
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("%s: field %q must map strings to integers: %w", what, key, err)
	}
	if m == nil {
		m = map[string]int{}
	}
	for k, v := range m {
		if k == "" {
			return nil, fmt.Errorf("%s: field %q contains an empty key", what, key)
		}
		if v < 0 {
			return nil, fmt.Errorf("%s: field %q[%q] must be >= 0", what, key, k)
		}
	}
	return m, nil
}

func isHex64Lower(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, c := range s {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func parseRiskTarget(obj map[string]json.RawMessage, what string) (riskTarget, error) {
	var t riskTarget
	raw, err := fieldJSON(obj, "target", what)
	if err != nil {
		return t, err
	}
	tobj, err := parseJSONObject(raw, what+": target")
	if err != nil {
		return t, err
	}
	t.WindowID, _, err = fieldString(tobj, "windowId", what+": target", true)
	if err != nil {
		return t, err
	}
	if strings.TrimSpace(t.WindowID) == "" {
		return t, fmt.Errorf("%s: target.windowId must be non-empty", what)
	}
	craw, err := fieldJSON(tobj, "context", what+": target")
	if err != nil {
		return t, err
	}
	cobj, err := parseJSONObject(craw, what+": target.context")
	if err != nil {
		return t, err
	}
	t.Context.ProjectUUID, _, err = fieldString(cobj, "projectUuid", what+": target.context", true)
	if err != nil {
		return t, err
	}
	t.Context.DocumentUUID, _, err = fieldString(cobj, "documentUuid", what+": target.context", true)
	if err != nil {
		return t, err
	}
	t.Context.DocumentType, _, err = fieldString(cobj, "documentType", what+": target.context", true)
	if err != nil {
		return t, err
	}
	if strings.TrimSpace(t.Context.ProjectUUID) == "" || strings.TrimSpace(t.Context.DocumentUUID) == "" {
		return t, fmt.Errorf("%s: target.context projectUuid/documentUuid must be non-empty", what)
	}
	if t.Context.DocumentType != "pcb" {
		return t, fmt.Errorf("%s: target.context.documentType must be %q, got %q", what, "pcb", t.Context.DocumentType)
	}
	tab, ok, err := fieldString(cobj, "tabId", what+": target.context", false)
	if err != nil {
		return t, err
	}
	if ok {
		t.Context.TabID = tab
	}
	t.ReloadID, _, err = fieldString(tobj, "reloadId", what+": target", false)
	if err != nil {
		return t, err
	}
	t.PouredDigest, _, err = fieldString(tobj, "pouredDigest", what+": target", true)
	if err != nil || !isHex64Lower(t.PouredDigest) {
		return t, fmt.Errorf("%s: invalid target.pouredDigest", what)
	}
	t.SnapshotDigest, _, err = fieldString(tobj, "snapshotDigest", what+": target", true)
	if err != nil {
		return t, err
	}
	if !isHex64Lower(t.SnapshotDigest) {
		return t, fmt.Errorf("%s: target.snapshotDigest must be 64 lowercase hex characters", what)
	}
	return t, nil
}

func normalizeDrcEvidenceBytes(raw []byte) ([]byte, error) {
	// Windows PowerShell 5's `>` writes UTF-16LE with a BOM (and some editors
	// add a UTF-8 BOM); accept both without changing the audited file hash.
	switch {
	case bytes.HasPrefix(raw, []byte{0xEF, 0xBB, 0xBF}):
		return raw[3:], nil
	case bytes.HasPrefix(raw, []byte{0xFF, 0xFE}):
		return decodeUTF16Evidence(raw[2:], binary.LittleEndian)
	case bytes.HasPrefix(raw, []byte{0xFE, 0xFF}):
		return decodeUTF16Evidence(raw[2:], binary.BigEndian)
	default:
		return raw, nil
	}
}

func decodeUTF16Evidence(raw []byte, order binary.ByteOrder) ([]byte, error) {
	if len(raw)%2 != 0 {
		return nil, fmt.Errorf("odd-length UTF-16 data")
	}
	u := make([]uint16, len(raw)/2)
	for i := range u {
		u[i] = order.Uint16(raw[i*2 : i*2+2])
	}
	return []byte(string(utf16.Decode(u))), nil
}

func parseDrcEvidence(raw []byte) (*drcEvidence, error) {
	const what = "drc evidence"
	if len(raw) > maxDrcEvidenceBytes {
		return nil, fmt.Errorf("%s exceeds %d bytes", what, maxDrcEvidenceBytes)
	}
	evidenceSHA := sha256Hex(raw)
	normalized, err := normalizeDrcEvidenceBytes(raw)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	obj, err := parseJSONObject(normalized, what)
	if err != nil {
		return nil, err
	}
	reportKind, _, err := fieldString(obj, "reportKind", what, true)
	if err != nil {
		return nil, err
	}
	if reportKind != drcReportKindPCBDrc {
		return nil, fmt.Errorf("%s: reportKind must be %q, got %q", what, drcReportKindPCBDrc, reportKind)
	}
	schema, err := fieldInt(obj, "schemaVersion", what)
	if err != nil {
		return nil, err
	}
	if schema != 1 {
		return nil, fmt.Errorf("%s: unsupported schemaVersion %d (want 1)", what, schema)
	}
	if terr, ok := obj["targetError"]; ok && !isJSONNull(terr) {
		return nil, fmt.Errorf("%s: contains targetError — not usable as L1 evidence", what)
	}
	passed, err := fieldBool(obj, "passed", what)
	if err != nil {
		return nil, err
	}

	vraw, err := fieldJSON(obj, "violations", what)
	if err != nil {
		return nil, err
	}
	vtrim := bytes.TrimSpace(vraw)
	if isJSONNull(vraw) || len(vtrim) == 0 || vtrim[0] != '[' {
		return nil, fmt.Errorf("%s: field %q must be a JSON array", what, "violations")
	}
	var violations []drcFlatViolation
	if err := json.Unmarshal(vraw, &violations); err != nil {
		return nil, fmt.Errorf("%s: field %q: %w", what, "violations", err)
	}
	if violations == nil {
		violations = []drcFlatViolation{}
	}
	for i, v := range violations {
		if strings.TrimSpace(v.Rule) == "" {
			return nil, fmt.Errorf("%s: violations[%d].rule must be a non-empty string", what, i)
		}
	}

	total, err := fieldInt(obj, "total", what)
	if err != nil {
		return nil, err
	}
	if total != len(violations) {
		return nil, fmt.Errorf("%s: total=%d does not match len(violations)=%d", what, total, len(violations))
	}
	counts, err := fieldIntMap(obj, "counts", what)
	if err != nil {
		return nil, err
	}
	// Recompute counts from violations; exact map equality rejects extra keys.
	wantCounts := map[string]int{}
	for _, v := range violations {
		wantCounts[v.Rule]++
	}
	if len(counts) != len(wantCounts) {
		return nil, fmt.Errorf("%s: counts does not match violations (counts=%d rules, recomputed=%d rules)", what, len(counts), len(wantCounts))
	}
	for rule, n := range wantCounts {
		if counts[rule] != n {
			return nil, fmt.Errorf("%s: counts[%q]=%d does not match violations (%d)", what, rule, counts[rule], n)
		}
	}
	if sumIntMap(counts) != total {
		return nil, fmt.Errorf("%s: sum(counts)=%d does not match total=%d", what, sumIntMap(counts), total)
	}
	netCounts, err := fieldIntMap(obj, "netCounts", what)
	if err != nil {
		return nil, err
	}
	wantNetCounts := map[string]int{}
	netSets := map[string]map[string]bool{}
	for _, v := range violations {
		if v.Net == "" {
			continue
		}
		if netSets[v.Rule] == nil {
			netSets[v.Rule] = map[string]bool{}
		}
		netSets[v.Rule][v.Net] = true
	}
	for rule, set := range netSets {
		wantNetCounts[rule] = len(set)
	}
	if len(netCounts) != len(wantNetCounts) {
		return nil, fmt.Errorf("%s: netCounts does not match violations (netCounts=%d rules, recomputed=%d rules)", what, len(netCounts), len(wantNetCounts))
	}
	for rule, n := range wantNetCounts {
		if netCounts[rule] != n {
			return nil, fmt.Errorf("%s: netCounts[%q]=%d does not match violations (%d)", what, rule, netCounts[rule], n)
		}
	}
	if passed && (total != 0 || len(violations) != 0 || sumIntMap(counts) != 0) {
		return nil, fmt.Errorf("%s: passed=true contradicts total=%d / violations=%d", what, total, len(violations))
	}

	nraw, err := fieldJSON(obj, "nativeResult", what)
	if err != nil {
		return nil, err
	}
	nobj, err := parseJSONObject(nraw, what+": nativeResult")
	if err != nil {
		return nil, err
	}
	nativePassed, err := fieldBool(nobj, "passed", what+": nativeResult")
	if err != nil {
		return nil, err
	}
	if nativePassed != passed {
		return nil, fmt.Errorf("%s: nativeResult.passed=%t contradicts top-level passed=%t", what, nativePassed, passed)
	}

	target, err := parseRiskTarget(obj, what)
	if err != nil {
		return nil, err
	}
	// Top-level legacy identity fields, when present, must agree with target.
	if rawWin, ok := obj["windowId"]; ok {
		if isJSONNull(rawWin) {
			return nil, fmt.Errorf("%s: top-level windowId must be a string, got null", what)
		}
		var win string
		if err := json.Unmarshal(rawWin, &win); err != nil {
			return nil, fmt.Errorf("%s: top-level windowId must be a string: %w", what, err)
		}
		if win != target.WindowID {
			return nil, fmt.Errorf("%s: top-level windowId %q does not match target.windowId %q", what, win, target.WindowID)
		}
	}
	if rawCtx, ok := obj["context"]; ok {
		cobj, err := parseJSONObject(rawCtx, what+": top-level context")
		if err != nil {
			return nil, err
		}
		for _, pair := range []struct {
			key  string
			want string
		}{
			{"projectUuid", target.Context.ProjectUUID},
			{"documentUuid", target.Context.DocumentUUID},
			{"documentType", target.Context.DocumentType},
			{"tabId", target.Context.TabID},
		} {
			got, present, err := fieldString(cobj, pair.key, what+": top-level context", false)
			if err != nil {
				return nil, err
			}
			if !present {
				got = ""
			}
			if got != pair.want {
				return nil, fmt.Errorf("%s: top-level context.%s %q does not match target.context.%s %q", what, pair.key, got, pair.key, pair.want)
			}
		}
	}

	createdRaw, err := fieldJSON(obj, "createdAt", what)
	if err != nil {
		return nil, err
	}
	if isJSONNull(createdRaw) {
		return nil, fmt.Errorf("%s: field %q must be an RFC3339 string, got null", what, "createdAt")
	}
	var createdAt string
	if err := json.Unmarshal(createdRaw, &createdAt); err != nil {
		return nil, fmt.Errorf("%s: field %q must be a string: %w", what, "createdAt", err)
	}
	if strings.TrimSpace(createdAt) == "" {
		return nil, fmt.Errorf("%s: field %q must be non-empty", what, "createdAt")
	}
	if _, err := time.Parse(time.RFC3339, createdAt); err != nil {
		return nil, fmt.Errorf("%s: createdAt %q is not RFC3339: %w", what, createdAt, err)
	}

	return &drcEvidence{
		Passed:         passed,
		Total:          total,
		CreatedAt:      createdAt,
		Target:         target,
		EvidenceSHA256: evidenceSHA,
	}, nil
}

func sumIntMap(m map[string]int) int {
	n := 0
	for _, v := range m {
		n += v
	}
	return n
}

func readDrcEvidenceFile(path string) ([]byte, error) {
	return readRiskFile(path, "drc")
}
func readRiskFile(path, kind string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("read %s evidence: %w", kind, err)
	}
	defer f.Close()
	if info, err := f.Stat(); err == nil && info.IsDir() {
		return nil, fmt.Errorf("read %s evidence: %s is a directory", kind, path)
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxDrcEvidenceBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read %s evidence: %w", kind, err)
	}
	if len(raw) > maxDrcEvidenceBytes {
		return nil, fmt.Errorf("%s evidence exceeds %d bytes", kind, maxDrcEvidenceBytes)
	}
	return raw, nil
}

// ── target construction / matching ──────────────────────────────────────────

// riskTargetSnapshotAvailability lists the snapshot categories that must be
// genuinely observed before its semantic digest can bind L1 evidence.
var riskTargetSnapshotAvailability = []string{
	"components", "outline", "routedLines", "silk", "rules", "layers", "copper", "footprintHoles",
}

func validateRiskTargetSnapshot(snap *boardSnapshot) error {
	if snap == nil {
		return fmt.Errorf("board snapshot unavailable")
	}
	if snap.Capture == nil {
		return fmt.Errorf("board snapshot has no capture identity")
	}
	if snap.Capture.mismatch != nil {
		return fmt.Errorf("board snapshot identity drift: %v", snap.Capture.mismatch)
	}
	if !snap.Capture.IdentityVerified {
		reason := "response identity incomplete"
		if len(snap.Capture.Missing) > 0 {
			reason = joinCapped(snap.Capture.Missing, 4)
		}
		return fmt.Errorf("board snapshot identity not verified (%s)", reason)
	}
	var missing []string
	for _, key := range riskTargetSnapshotAvailability {
		if snap.Availability[key] != "available" {
			state := snap.Availability[key]
			if state == "" {
				state = "unknown"
			}
			missing = append(missing, key+"="+state)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("board snapshot incomplete (%s)", strings.Join(missing, ", "))
	}
	if !isHex64Lower(snap.SemanticSHA256) {
		return fmt.Errorf("board semantic digest unavailable")
	}
	return nil
}

func buildRiskTarget(window string, snap *boardSnapshot) (*riskTarget, error) {
	if err := validateRiskTargetSnapshot(snap); err != nil {
		return nil, err
	}
	cap := snap.Capture
	if strings.TrimSpace(window) != "" && cap.WindowID != window {
		return nil, fmt.Errorf("board snapshot window %q differs from requested window %q", cap.WindowID, window)
	}
	if cap.reloadDrift {
		return nil, fmt.Errorf("reload changed during snapshot")
	}
	digest, err := riskPouredDigest(snap.Copper)
	if err != nil {
		return nil, err
	}
	return &riskTarget{
		ReloadID: cap.reloadID, PouredDigest: digest,
		WindowID: cap.WindowID,
		Context: riskTargetContext{
			ProjectUUID:  cap.ProjectUUID,
			DocumentUUID: cap.DocumentUUID,
			DocumentType: cap.DocumentType,
			TabID:        cap.TabID,
		},
		SnapshotDigest: snap.SemanticSHA256,
	}, nil
}

func riskCaptureMatchesTarget(cap *pcbCaptureEvidence, target *riskTarget) error {
	if cap != nil && target != nil && (cap.reloadDrift || cap.reloadID != target.ReloadID) {
		return fmt.Errorf("reload changed during check")
	}
	if cap == nil || target == nil {
		return fmt.Errorf("capture evidence unavailable")
	}
	if cap.mismatch != nil {
		return cap.mismatch
	}
	if !cap.IdentityVerified {
		reason := "response identity incomplete"
		if len(cap.Missing) > 0 {
			reason = joinCapped(cap.Missing, 4)
		}
		return fmt.Errorf("capture identity not verified (%s)", reason)
	}
	if cap.WindowID != target.WindowID {
		return fmt.Errorf("capture window %q differs from target window %q", cap.WindowID, target.WindowID)
	}
	if cap.ProjectUUID != target.Context.ProjectUUID || cap.DocumentUUID != target.Context.DocumentUUID ||
		cap.DocumentType != target.Context.DocumentType || cap.TabID != target.Context.TabID {
		return fmt.Errorf("capture document identity differs from target context")
	}
	return nil
}

// riskDrcResponseMatchesTarget checks the native DRC response identity against
// the board snapshot that defines the target. A mixed response must not become
// self-describing evidence.
func riskDrcResponseMatchesTarget(windowID string, ctx *actionContext, target *riskTarget) error {
	if target == nil {
		return fmt.Errorf("board target unavailable")
	}
	if ctx == nil {
		return fmt.Errorf("native DRC response has no document context")
	}
	if windowID != target.WindowID {
		return fmt.Errorf("native DRC response windowId %q differs from snapshot target windowId %q", windowID, target.WindowID)
	}
	if ctx.ProjectUUID != target.Context.ProjectUUID || ctx.DocumentUUID != target.Context.DocumentUUID ||
		ctx.DocumentType != target.Context.DocumentType || ctx.TabID != target.Context.TabID {
		return fmt.Errorf("native DRC response document context differs from snapshot target context")
	}
	return nil
}

func riskTargetMismatchFields(ev, cur riskTarget) []string {
	var fields []string
	if ev.WindowID != cur.WindowID {
		fields = append(fields, "windowId")
	}
	if ev.Context.ProjectUUID != cur.Context.ProjectUUID {
		fields = append(fields, "context.projectUuid")
	}
	if ev.Context.DocumentUUID != cur.Context.DocumentUUID {
		fields = append(fields, "context.documentUuid")
	}
	if ev.Context.DocumentType != cur.Context.DocumentType {
		fields = append(fields, "context.documentType")
	}
	if ev.Context.TabID != cur.Context.TabID {
		fields = append(fields, "context.tabId")
	}
	if ev.ReloadID != cur.ReloadID {
		fields = append(fields, "reloadId")
	}
	if ev.PouredDigest != cur.PouredDigest {
		fields = append(fields, "pouredDigest")
	}
	if ev.SnapshotDigest != cur.SnapshotDigest {
		fields = append(fields, "snapshotDigest")
	}
	return fields
}

func shortDigest(s string) string {
	if len(s) <= 12 {
		return s
	}
	return s[:12]
}

func riskTargetMismatchMessage(ev, cur riskTarget, fields []string) string {
	parts := make([]string, 0, len(fields))
	for _, f := range fields {
		switch f {
		case "windowId":
			parts = append(parts, fmt.Sprintf("windowId(evidence=%q,current=%q)", ev.WindowID, cur.WindowID))
		case "context.projectUuid":
			parts = append(parts, fmt.Sprintf("context.projectUuid(evidence=%q,current=%q)", ev.Context.ProjectUUID, cur.Context.ProjectUUID))
		case "context.documentUuid":
			parts = append(parts, fmt.Sprintf("context.documentUuid(evidence=%q,current=%q)", ev.Context.DocumentUUID, cur.Context.DocumentUUID))
		case "context.documentType":
			parts = append(parts, fmt.Sprintf("context.documentType(evidence=%q,current=%q)", ev.Context.DocumentType, cur.Context.DocumentType))
		case "context.tabId":
			parts = append(parts, fmt.Sprintf("context.tabId(evidence=%q,current=%q)", ev.Context.TabID, cur.Context.TabID))
		case "reloadId", "pouredDigest":
			parts = append(parts, f+" changed")
		case "snapshotDigest":
			parts = append(parts, fmt.Sprintf("snapshotDigest(evidence=%s,current=%s)", shortDigest(ev.SnapshotDigest), shortDigest(cur.SnapshotDigest)))
		}
	}
	return "drc evidence target does not match current board: " + strings.Join(parts, ", ")
}

// ── blockers / evaluation ───────────────────────────────────────────────────

func normalizeRiskBlockers(in []riskBlocker) []riskBlocker {
	if len(in) == 0 {
		return []riskBlocker{}
	}
	cp := append([]riskBlocker(nil), in...)
	sort.SliceStable(cp, func(i, j int) bool {
		if cp[i].Code != cp[j].Code {
			return cp[i].Code < cp[j].Code
		}
		return cp[i].Message < cp[j].Message
	})
	out := make([]riskBlocker, 0, len(cp))
	for _, b := range cp {
		if len(out) > 0 && out[len(out)-1] == b {
			continue
		}
		out = append(out, b)
	}
	return out
}

func hasRiskBlockerCode(in []riskBlocker, code string) bool {
	for _, b := range in {
		if b.Code == code {
			return true
		}
	}
	return false
}

func findRiskBlocker(in []riskBlocker, code string) *riskBlocker {
	for i := range in {
		if in[i].Code == code {
			return &in[i]
		}
	}
	return nil
}

func riskBlockerCodeSummary(in []riskBlocker, max int) string {
	if len(in) == 0 {
		return "none"
	}
	seen := map[string]bool{}
	var codes []string
	for _, b := range in {
		if seen[b.Code] {
			continue
		}
		seen[b.Code] = true
		codes = append(codes, b.Code)
	}
	if max > 0 && len(codes) > max {
		return fmt.Sprintf("%s, +%d more", strings.Join(codes[:max], ", "), len(codes)-max)
	}
	return strings.Join(codes, ", ")
}

func l1FailedMessage(ev *drcEvidence) string {
	if ev == nil {
		return "native pcb drc passed:false"
	}
	if ev.Total == 0 {
		return "native pcb drc passed:false (0 flattened violations; inspect nativeResult/counts)"
	}
	return fmt.Sprintf("native pcb drc passed:false (%d violation(s))", ev.Total)
}

func dfmIncompleteMessage(g riskDfmGate) string {
	if len(g.Blockers) > 0 {
		return "dfm coverage incomplete: " + riskBlockerCodeSummary(g.Blockers, 8)
	}
	return "pcb check incomplete"
}

func evaluateRiskGrade(in riskGradeInput) riskGradeReport {
	grade := riskGradeReport{
		Version: pcbRiskGradeVersion,
		Levels: riskLevels{
			L1: riskL1{Status: "not_evaluated", Blockers: []riskBlocker{}},
			L2: riskL2{Status: "not_evaluated", PreSim: riskL2PreSim{DisabledRules: []string{}}, Blockers: []riskBlocker{}},
			L3: riskL3{Status: "not_issued", Disclaimer: pcbRiskDisclaimer, Blockers: []riskBlocker{}},
		},
		Blockers: []riskBlocker{},
	}

	// L3 / DFM gate is computed first because L3 blockers include inherited
	// L1/L2 reasons plus the DFM gate reasons.
	dfmBlockers := normalizeRiskBlockers(in.DfmBlockers)
	gate := riskDfmGate{
		Errors:     in.Summary.Errors,
		Warnings:   in.Summary.Warnings,
		Omitted:    in.Summary.Omitted,
		Incomplete: len(dfmBlockers) > 0 || in.Incomplete,
		Blockers:   dfmBlockers,
	}
	gate.PassedForL3 = gate.Errors == 0 && !gate.Incomplete
	grade.DfmGate = gate

	// L1.
	l1 := riskL1{Status: "not_evaluated", Blockers: []riskBlocker{}}
	if in.Evidence != nil {
		ev := in.Evidence
		l1.Evidence = &riskL1Evidence{
			Source:         "drc-evidence",
			Passed:         ev.Passed,
			CreatedAt:      ev.CreatedAt,
			EvidenceSHA256: ev.EvidenceSHA256,
			SnapshotDigest: ev.Target.SnapshotDigest,
		}
		if in.TargetStabilityError != "" {
			l1.Blockers = append(l1.Blockers, riskBlocker{Code: riskBlockerCheckTargetUnstable, Message: in.TargetStabilityError})
		} else if in.Target == nil {
			l1.Blockers = append(l1.Blockers, riskBlocker{Code: riskBlockerCheckTargetUnstable, Message: "current board target unavailable"})
		} else {
			fields := riskTargetMismatchFields(ev.Target, *in.Target)
			if len(fields) > 0 {
				l1.Blockers = append(l1.Blockers, riskBlocker{Code: riskBlockerL1TargetMismatch, Message: riskTargetMismatchMessage(ev.Target, *in.Target, fields)})
			} else if !freshRiskEvidence(ev, time.Now()) {
				l1.Blockers = append(l1.Blockers, riskBlocker{Code: "L1_RELOAD_UNVERIFIED", Message: "repeat doc reload, pcb drc and pcb check within 10 minutes on the same daemon"})
			} else {
				l1.Evidence.TargetMatched = true
				if ev.Passed {
					l1.Status = "pass"
				} else {
					l1.Status = "fail"
					l1.Blockers = append(l1.Blockers, riskBlocker{Code: riskBlockerL1Failed, Message: l1FailedMessage(ev)})
				}
			}
		}
	} else {
		if in.TargetStabilityError != "" {
			l1.Blockers = append(l1.Blockers, riskBlocker{Code: riskBlockerCheckTargetUnstable, Message: in.TargetStabilityError})
		}
		l1.Blockers = append(l1.Blockers, riskBlocker{
			Code:    riskBlockerL1NotEvaluated,
			Message: "supply fresh `easyeda pcb drc --json` via --drc-evidence (requires passed, violations, target)",
		})
	}
	l1.Blockers = normalizeRiskBlockers(l1.Blockers)
	grade.Levels.L1 = l1

	// L2.
	l2 := riskL2{Status: "not_evaluated", PreSim: riskL2PreSim{DisabledRules: []string{}}, Blockers: []riskBlocker{}}
	var l2Blockers []riskBlocker
	preSimMissing := false
	if in.DisablePreSim {
		l2.PreSim.Run = false
		l2Blockers = append(l2Blockers, riskBlocker{Code: riskBlockerPresimDisabled, Message: "--pre-sim=false; pre-simulation layer did not run"})
	} else if in.PreSim != nil {
		l2.PreSim.Run = true
		for _, f := range in.PreSim.Findings {
			switch f.Severity {
			case "high":
				l2.PreSim.HighRisk++
			case "medium":
				l2.PreSim.MediumRisk++
			case "low":
				l2.PreSim.LowRisk++
			default:
				l2Blockers = append(l2Blockers, riskBlocker{Code: "PRESIM_SEVERITY_UNKNOWN", Message: f.Type + " severity missing or unknown"})
			}
		}
		if len(in.PreSim.DisabledRules) > 0 {
			l2.PreSim.DisabledRules = append([]string(nil), in.PreSim.DisabledRules...)
		}
		l2Blockers = append(l2Blockers, in.PreSim.Blockers...)
		if len(in.PreSim.DisabledRules) > 0 && !hasRiskBlockerCode(l2Blockers, riskBlockerPresimRulesDisabled) {
			l2Blockers = append(l2Blockers, riskBlocker{
				Code:    riskBlockerPresimRulesDisabled,
				Message: "disabled pre-sim rule(s): " + strings.Join(in.PreSim.DisabledRules, ", ") + " — remove them to obtain L2/L3",
			})
		}
		if l2.PreSim.HighRisk > 0 {
			l2Blockers = append(l2Blockers, riskBlocker{
				Code:    riskBlockerPresimHighRisk,
				Message: fmt.Sprintf("%d high-severity pre-sim finding(s); see preSim.findings", l2.PreSim.HighRisk),
			})
		}
	} else {
		preSimMissing = true
	}
	routingStatus, problems := in.Routing.assess(in.Target)
	l2.Routing = routingStatus
	l2.Blockers = normalizeRiskBlockers(append(l2Blockers, problems...))
	switch {
	case l1.Status != "pass":
		l2.Status = "not_evaluated"
	case in.DisablePreSim:
		l2.Status = "not_run"
	case preSimMissing:
		l2.Status = "incomplete"
	case l2.PreSim.HighRisk > 0 || l2.Routing == "fail":
		l2.Status = "fail"
	case len(l2.Blockers) > 0:
		l2.Status = "incomplete"
	default:
		l2.Status = "pass"
	}
	grade.Levels.L2 = l2

	// L3.
	l3 := riskL3{Status: "not_issued", Disclaimer: pcbRiskDisclaimer, Blockers: []riskBlocker{}}
	if l1.Status == "pass" && l2.Status == "pass" && gate.PassedForL3 {
		l3.Status = "issued"
		l3.Recommended = true
	} else {
		var blockers []riskBlocker
		blockers = append(blockers, l1.Blockers...)
		blockers = append(blockers, l2.Blockers...)
		if gate.Errors > 0 {
			msg := fmt.Sprintf("pcb check reported %d ERROR finding(s)", gate.Errors)
			if gate.Omitted > 0 {
				msg += fmt.Sprintf(" (%d omitted from the listing)", gate.Omitted)
			}
			msg += "; see findings"
			blockers = append(blockers, riskBlocker{Code: riskBlockerDfmErrorFindings, Message: msg})
		}
		if gate.Incomplete {
			blockers = append(blockers, riskBlocker{Code: riskBlockerDfmIncomplete, Message: dfmIncompleteMessage(gate)})
			blockers = append(blockers, gate.Blockers...)
		}
		l3.Blockers = normalizeRiskBlockers(blockers)
	}
	grade.Levels.L3 = l3

	switch {
	case l1.Status == "not_evaluated":
		grade.HighestLevel = "unverified"
	case l1.Status == "fail":
		grade.HighestLevel = "none"
	case l2.Status != "pass":
		grade.HighestLevel = "L1"
	case !gate.PassedForL3:
		grade.HighestLevel = "L2"
	default:
		grade.HighestLevel = "L3"
	}
	all := append([]riskBlocker{}, l1.Blockers...)
	all = append(all, l2.Blockers...)
	all = append(all, l3.Blockers...)
	grade.Blockers = normalizeRiskBlockers(all)
	return grade
}

// ── text rendering ──────────────────────────────────────────────────────────

func riskL1Text(l1 riskL1) string {
	switch l1.Status {
	case "pass":
		created := ""
		if l1.Evidence != nil && l1.Evidence.CreatedAt != "" {
			created = " (createdAt=" + l1.Evidence.CreatedAt + ")"
		}
		return "PASS — native pcb drc passed:true" + created
	case "fail":
		if b := findRiskBlocker(l1.Blockers, riskBlockerL1Failed); b != nil {
			return "FAIL — " + b.Message
		}
		return "FAIL — native pcb drc passed:false"
	default:
		if b := findRiskBlocker(l1.Blockers, riskBlockerCheckTargetUnstable); b != nil {
			return "NOT EVALUATED — " + b.Code + ": " + b.Message
		}
		if b := findRiskBlocker(l1.Blockers, riskBlockerL1TargetMismatch); b != nil {
			return "NOT EVALUATED — " + b.Message
		}
		if b := findRiskBlocker(l1.Blockers, "L1_RELOAD_UNVERIFIED"); b != nil {
			return "NOT EVALUATED — " + b.Message
		}
		return "NOT EVALUATED — supply fresh `easyeda pcb drc --json` via --drc-evidence (requires passed, violations, target)"
	}
}

func riskL2Text(l2 riskL2) string {
	diag := fmt.Sprintf("high=%d medium=%d low=%d; blockers=%d; disabledRules=%d; routing=%s",
		l2.PreSim.HighRisk, l2.PreSim.MediumRisk, l2.PreSim.LowRisk, len(l2.Blockers), len(l2.PreSim.DisabledRules), l2.Routing)
	switch l2.Status {
	case "pass":
		return "PASS — " + diag
	case "fail":
		return "FAIL — " + riskBlockerCodeSummary(l2.Blockers, 4) + "; " + diag
	case "incomplete":
		return fmt.Sprintf("INCOMPLETE — %s; %s", riskBlockerCodeSummary(l2.Blockers, 3), diag)
	case "not_run":
		return "NOT RUN — --pre-sim=false"
	default:
		if len(l2.Blockers) > 0 {
			return fmt.Sprintf("NOT EVALUATED — requires L1 pass (pre-sim layer diagnostic: %s; blockers: %s)",
				diag, riskBlockerCodeSummary(l2.Blockers, 3))
		}
		return fmt.Sprintf("NOT EVALUATED — requires L1 pass (pre-sim layer diagnostic: %s)", diag)
	}
}

func riskL3Text(g riskGradeReport) string {
	l3 := g.Levels.L3
	if l3.Status == "issued" {
		return "ISSUED — " + l3.Disclaimer
	}
	reason := "requires L1 and L2 pass"
	if g.Levels.L1.Status == "pass" && g.Levels.L2.Status == "pass" {
		codes := riskBlockerCodeSummary(g.DfmGate.Blockers, 3)
		if codes == "none" {
			codes = riskBlockerDfmIncomplete
		}
		reason = fmt.Sprintf("dfmGate failed: errors=%d incomplete=%t (%s; see riskGrade.dfmGate.blockers)",
			g.DfmGate.Errors, g.DfmGate.Incomplete, codes)
	}
	return "NOT ISSUED — " + reason
}

func renderRiskGradeBlock(g *riskGradeReport, target *riskTarget, w io.Writer) {
	if g == nil {
		return
	}
	level := strings.ToUpper(g.HighestLevel)
	if target != nil && target.SnapshotDigest != "" {
		fmt.Fprintf(w, "Risk grade: %s (snapshot %s)\n", level, shortDigest(target.SnapshotDigest))
	} else {
		fmt.Fprintf(w, "Risk grade: %s\n", level)
	}
	fmt.Fprintf(w, "  L1 DRC pass: %s\n", riskL1Text(g.Levels.L1))
	fmt.Fprintf(w, "  L2 heuristic/pre-sim risk pass (no high-risk): %s\n", riskL2Text(g.Levels.L2))
	fmt.Fprintf(w, "  L3 prototyping advice: %s\n", riskL3Text(*g))
}

func freshRiskEvidence(ev *drcEvidence, now time.Time) bool {
	opened, e1 := time.Parse(time.RFC3339, ev.Target.ReloadID)
	drc, e2 := time.Parse(time.RFC3339, ev.CreatedAt)
	return e1 == nil && e2 == nil && !drc.Before(opened) && !drc.After(now) && now.Sub(opened) <= 10*time.Minute
}

// Keep the shared design hash stable across reloads. Within a reload compare
// actual materialized polygons and strokes too, ignoring regenerated fill IDs.
func riskPouredDigest(c *boardCopperSnapshot) (string, error) {
	if c == nil || c.Availability["poured"] != "available" {
		return "", fmt.Errorf("materialized copper unavailable")
	}
	raw, err := json.Marshal(c.Poured)
	if err != nil {
		return "", err
	}
	var pours []any
	if err = json.Unmarshal(raw, &pours); err != nil {
		return "", err
	}
	for _, v := range pours {
		m, _ := v.(map[string]any)
		fills, ok := m["fills"].([]any)
		if !ok {
			return "", fmt.Errorf("missing poured fills")
		}
		for _, item := range fills {
			f, _ := item.(map[string]any)
			if src, ok := f["source"].([]any); !ok || len(src) == 0 {
				return "", fmt.Errorf("missing poured fill geometry")
			}
			delete(f, "id")
		}
		roundSemanticNumbers(m)
		sortJSONValues(fills)
	}
	sortJSONValues(pours)
	raw, err = json.Marshal(pours)
	if err != nil {
		return "", err
	}
	return sha256Hex(raw), nil
}
