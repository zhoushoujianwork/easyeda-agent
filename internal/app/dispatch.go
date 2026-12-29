package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/zhoushoujianwork/easyeda-agent/internal/failureguide"
	"github.com/zhoushoujianwork/easyeda-agent/internal/protocol"
	"github.com/zhoushoujianwork/easyeda-agent/internal/version"
)

const (
	defaultHost = "127.0.0.1"
	// 0xEDA0-0xEDA9 — "EDA" spelled in hex. Deliberately NOT 49620-49629: that
	// range is what the OFFICIAL eext-run-api-gateway ecosystem scans (we had
	// copied its convention), so both sides raced to bind the same port.
	defaultPortStart = 0xeda0 // 60832
	defaultPortEnd   = 0xeda9 // 60841
)

// defaultActionTimeout bounds how long the CLI waits for a single /action
// round-trip before giving up. Most actions return well under a second; a
// hang here means the connector's underlying eda.* call never settled.
const defaultActionTimeout = 20 * time.Second

// Complete snapshots include native attributes, pins, geometry and wiring.
// HTTP JSON has its own bounded budget (the daemon also indents its envelope);
// do not silently truncate it at the smaller health-discovery budget.
const (
	actionResponseBodyLimit = 32 << 20
	healthResponseBodyLimit = 1 << 20
)

func readBoundedResponse(body io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("response exceeds %d-byte limit; complete response unavailable", limit)
	}
	return data, nil
}

// errActionFailed is returned by dispatch when the daemon responds with
// ok=false. The response body has already been written to stdout so the
// caller must NOT print an additional error message.
var errActionFailed = errors.New("action returned ok=false")

// appConfig holds the shared host/ports settings threaded through all
// action subcommands. The fields are bound directly to Cobra persistent
// flags so they are populated before any RunE executes.
type appConfig struct {
	// docCache is the --doc guard's per-process memory (doc_pin.go). A pointer so
	// the `local := *cfg` copies commands make share it; nil until first use.
	docCache *docGuardCache
	// command is the invoking CLI command path (e.g. "easyeda sch connect"),
	// sent with every action so the audit log can attribute calls to the
	// subcommand that issued them — the evidence for pruning unused commands.
	command string
	host    string
	ports   string // "60832-60841"
	project string // optional stable routing hint (project name/uuid) → windowId
	// forceReason/forceUnsafe are retained for wire compatibility with older
	// clients. Routing and stale reads no longer consult them as permission
	// tokens, so current commands do not set them.
	forceReason string
	forceUnsafe bool
	// skipVersionCheck is a deprecated compatibility flag. Runtime version
	// differences are diagnostic only and never authorize or refuse actions.
	skipVersionCheck bool
	// forceStaleRead is a deprecated, no-op compatibility option. Stale reads
	// now return with staleRisk evidence and never require an unlock token.
	forceStaleRead string
	// doc, when set (--doc <uuid|name>), PINS every action — mutating AND read —
	// to that document: the daemon-choke-point guard (ensureActiveDoc) switches
	// to it and confirms via LIVE document.current BEFORE the action dispatches,
	// and refuses rather than run it on whatever page happens to be foreground
	// (a read that silently returned the foreground page's data was page drift
	// in read form). This
	// is the mechanism that removes the doc-switch race — a long op (autoLayout)
	// can no longer scatter the wrong page because the foreground drifted.
	doc string
	// capture, when non-nil, observes every action response issued through
	// requestAction with the shared identity/ordering evidence checks (used by
	// `pcb check` to reject mixed-board reads). Nil for ordinary commands.
	capture *pcbCaptureEvidence
}

// portRange parses the ports string and returns (start, end, err).
func (c *appConfig) portRange() (int, int, error) {
	return parsePortRange(c.ports)
}

// dispatch finds a live daemon, POSTs the typed action, writes the raw
// response body to stdout, and returns errActionFailed when ok=false (the
// caller must return that error without printing again). Any other error
// (daemon not found, network, etc.) is a fresh error the caller may print.
func dispatch(cfg *appConfig, action, window string, payload any, stdout, stderr io.Writer) error {
	return dispatchTimed(cfg, action, window, payload, defaultActionTimeout, stdout, stderr)
}

// dispatchTimed is dispatch with a caller-chosen round-trip timeout. Use it for
// actions that should fail fast instead of hanging the full default window when
// the connector's eda.* call never settles (e.g. `sch place` with a bad uuid).
func dispatchTimed(cfg *appConfig, action, window string, payload any, timeout time.Duration, stdout, stderr io.Writer) error {
	respBody, err := postAction(cfg, action, window, payload, timeout)
	if err != nil {
		return withLocalActionDiagnosis(cfg, action, libraryWriteFailureError(action, respBody, err))
	}

	_, _ = stdout.Write(respBody)
	if len(respBody) > 0 && respBody[len(respBody)-1] != '\n' {
		fmt.Fprintln(stdout)
	}
	printArtifactPaths(respBody, stderr)

	var parsed struct {
		OK        bool                `json:"ok"`
		Diagnosis *protocol.Diagnosis `json:"diagnosis"`
		Result    struct {
			PrimitiveID any    `json:"primitiveId"`
			Saved       any    `json:"saved"`
			Imported    bool   `json:"imported"`
			Confirm     string `json:"confirm"`
			NoChanges   bool   `json:"noChanges"`
			OK          *bool  `json:"ok"`
			Verified    *bool  `json:"verified"`
			Partial     bool   `json:"partial"`
		} `json:"result"`
		Error *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Detail  string `json:"detail"`
		} `json:"error"`
	}
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		decodeErr := fmt.Errorf("decode %s response: %w", action, err)
		diag := decodeDiagnosis(cfg, action, decodeErr)
		if isVerifiedLibraryWrite(action) {
			return withDiagnosis(libraryWriteFailureError(action, respBody, errors.Join(errActionFailed, decodeErr)), diag)
		}
		return withDiagnosis(errors.Join(errActionFailed, decodeErr), diag)
	}
	wrapPost := func(err error) error {
		return withPostconditionDiagnosis(cfg, action, parsed.Diagnosis, err)
	}
	if !parsed.OK {
		code, message, detail := "", "ok=false", ""
		if parsed.Error != nil {
			code, message, detail = parsed.Error.Code, parsed.Error.Message, parsed.Error.Detail
		}
		diag := actionDiagnosis(cfg, action, code, message, detail, parsed.Diagnosis)
		if parsed.Error == nil {
			return withDiagnosis(libraryWriteFailureError(action, respBody, errActionFailed), diag)
		}
		return withDiagnosis(libraryWriteFailureError(action, respBody, errors.Join(errActionFailed, &actionError{Action: action, Code: parsed.Error.Code,
			Message: parsed.Error.Message, Detail: parsed.Error.Detail})), diag)
	}
	if action == "pcb.silk.align" || action == "pcb.silk.set" || action == "pcb.silk.delete" || action == "schematic.attribute.move" {
		var envelope struct {
			Result map[string]any `json:"result"`
		}
		if err := json.Unmarshal(respBody, &envelope); err != nil {
			return wrapPost(errActionFailed)
		}
		if err := schAttributeMoveResultError(action, envelope.Result); err != nil {
			return wrapPost(err)
		}
		if err := silkSetResultError(action, envelope.Result, respBody); err != nil {
			return wrapPost(err)
		}
		if err := silkDeleteResultError(action, envelope.Result, respBody); err != nil {
			return wrapPost(err)
		}
		return wrapPost(silkAlignmentError(action, envelope.Result))
	}
	if action == "schematic.component.place" {
		var envelope struct {
			Result map[string]any `json:"result"`
		}
		if err := json.Unmarshal(respBody, &envelope); err != nil {
			return wrapPost(errActionFailed)
		}
		if err := schPlaceResultError(envelope.Result); err != nil {
			return wrapPost(err)
		}
	}
	if action == "schematic.page.create" {
		var envelope struct {
			Result map[string]any `json:"result"`
		}
		if err := json.Unmarshal(respBody, &envelope); err != nil {
			return wrapPost(errActionFailed)
		}
		if err := schPageCreateResultError(envelope.Result); err != nil {
			return wrapPost(err)
		}
	}
	if isVerifiedLibraryWrite(action) {
		var envelope struct {
			Result map[string]any `json:"result"`
		}
		if err := json.Unmarshal(respBody, &envelope); err != nil {
			return wrapPost(libraryWriteFailureError(action, respBody, errors.Join(errActionFailed, err)))
		}
		return wrapPost(libraryWriteResultError(action, envelope.Result, respBody))
	}
	if action == "pcb.route.delete" {
		var envelope struct {
			Result map[string]any `json:"result"`
		}
		if err := json.Unmarshal(respBody, &envelope); err != nil {
			return wrapPost(errActionFailed)
		}
		return wrapPost(routeDeleteResultError(action, envelope.Result))
	}
	if action == "pcb.track.lock" {
		var envelope struct {
			Result map[string]any `json:"result"`
		}
		if err := json.Unmarshal(respBody, &envelope); err != nil {
			return wrapPost(errActionFailed)
		}
		return wrapPost(trackLockResultError(action, envelope.Result))
	}
	switch action {
	case "schematic.save", "pcb.save":
		if parsed.Result.Saved != true || parsed.Result.Partial {
			return wrapPost(fmt.Errorf("%s: save was not confirmed (boolean saved:true required; saved=%#v, partial=%t); preserve the returned response and current document state before retrying", action, parsed.Result.Saved, parsed.Result.Partial))
		}
	case "pcb.import_changes":
		return wrapPost(pcbImportResultError(action, map[string]any{"imported": parsed.Result.Imported,
			"confirm": parsed.Result.Confirm, "noChanges": parsed.Result.NoChanges, "verified": parsed.Result.Verified != nil && *parsed.Result.Verified,
			"partial": parsed.Result.Partial}))
	case "pcb.pour.create", "pcb.fill.create":
		return wrapPost(pourBoundaryError(action, map[string]any{"primitiveId": parsed.Result.PrimitiveID,
			"verified": parsed.Result.Verified != nil && *parsed.Result.Verified, "partial": parsed.Result.Partial}))
	case "board.rename":
		if parsed.Result.OK == nil || !*parsed.Result.OK {
			return wrapPost(fmt.Errorf("%s: the host did not rename the Board (ok=false); read board list before retrying", action))
		}
	case "schematic.page.rename":
		if parsed.Result.Partial || parsed.Result.OK == nil || !*parsed.Result.OK ||
			parsed.Result.Verified == nil || !*parsed.Result.Verified {
			return wrapPost(fmt.Errorf("%s: page rename not verified; preserve this response and read the current page name before any retry", action))
		}
	case "schematic.netflag.create", "schematic.power.connect_pin", "pcb.region.create", "pcb.add_component",
		"pcb.via.modify",
		"schematic.primitives.delete", "schematic.component.delete", "schematic.pin.disconnect",
		"board.delete", "pcb.document.delete", "board.new", "pcb.model3d.set_transform", "pcb.model3d.bind":
		if parsed.Result.Partial || (parsed.Result.Verified != nil && !*parsed.Result.Verified) {
			return wrapPost(fmt.Errorf("%s: write not fully verified; inspect returned IDs and fresh state before retrying", action))
		}
	}
	return nil
}

type unverifiedPCBImportError struct{ confirm string }

func (e *unverifiedPCBImportError) Error() string {
	return fmt.Sprintf("pcb.import_changes: import not verified (confirm=%q); preserve returned identities and fresh state before recomputing; do not repeat import", e.confirm)
}

func pcbImportResultError(action string, result map[string]any) error {
	if action != "pcb.import_changes" {
		return nil
	}
	// An already-synced board raises no dialog: the connector verifies that no-op
	// (unchanged inventory) as noChanges, and it is a success, not a partial import.
	applied := result["confirm"] == "applied" || (result["confirm"] == "no-dialog" && result["noChanges"] == true)
	if result["imported"] != true || !applied || result["verified"] != true || result["partial"] == true {
		return &unverifiedPCBImportError{confirm: asString(result["confirm"])}
	}
	return nil
}

// A pour create echo is not evidence of a persisted boundary. Keep the created
// ID in the error so callers can account for a partial write without replaying it.
type unverifiedPourBoundaryError struct{ primitiveID, action string }

func (e *unverifiedPourBoundaryError) Error() string {
	action := e.action
	if action == "" {
		action = "pcb.pour.create"
	}
	return fmt.Sprintf("%s: boundary %q not verified; inspect returned IDs and fresh state before retrying", action, e.primitiveID)
}

func pourBoundaryError(action string, result map[string]any) error {
	if action != "pcb.pour.create" && action != "pcb.fill.create" {
		return nil
	}
	verified, _ := result["verified"].(bool)
	partial, _ := result["partial"].(bool)
	if !verified || partial || asString(result["primitiveId"]) == "" {
		return &unverifiedPourBoundaryError{primitiveID: asString(result["primitiveId"]), action: action}
	}
	return nil
}

// unwritten lists the labels the connector refused to move when it provably
// wrote nothing; empty means some write may have landed.
type unverifiedSilkAlignmentError struct{ unwritten []string }

func (e *unverifiedSilkAlignmentError) Error() string {
	if len(e.unwritten) > 0 {
		return "pcb.silk.align: nothing was written; unresolved: " + strings.Join(e.unwritten, "; ")
	}
	return "pcb.silk.align: placement not verified; preserve appliedIds, normalization and fresh geometry before recomputing; do not blindly retry"
}

func silkAlignmentError(action string, result map[string]any) error {
	if action != "pcb.silk.align" {
		return nil
	}
	if result["verified"] != true || result["partial"] == true {
		return &unverifiedSilkAlignmentError{unwritten: silkAlignNothingWritten(result)}
	}
	// Counters are mandatory: old connectors could report success without a geometry verification.
	for _, key := range []string{"unresolved", "skipped"} {
		count, ok := result[key].(float64)
		if !ok || count != 0 {
			return &unverifiedSilkAlignmentError{}
		}
	}
	return nil
}

// silkAlignNothingWritten returns "C1 (reason)" entries only when the receipt
// proves no label moved: not partial, nothing aligned, an explicitly empty
// appliedIds, and every requested label accounted for as unresolved.
func silkAlignNothingWritten(result map[string]any) []string {
	ids, ok := result["appliedIds"].([]any)
	aligned, alignedOK := result["aligned"].(float64)
	if result["partial"] != false || !ok || len(ids) != 0 || !alignedOK || aligned != 0 {
		return nil
	}
	details, _ := result["unresolvedDetails"].([]any)
	var out []string
	for _, d := range details {
		m, _ := d.(map[string]any)
		ref := asString(m["designator"])
		if ref == "" {
			continue
		}
		if reason := asString(m["reason"]); reason != "" {
			ref += " (" + reason + ")"
		}
		out = append(out, ref)
	}
	return out
}

type unverifiedSilkSetError struct{ rawResponse string }

func (*unverifiedSilkSetError) Error() string {
	return "pcb.silk.set: write not verified; preserve the raw response, appliedIds and fresh field values before recomputing; do not blindly retry"
}

// unverifiedSilkDeleteError keeps the raw response so apply can journal it and
// refuse to hide or replay the delete through a generic verify/retry.
type unverifiedSilkDeleteError struct{ rawResponse, primitiveID, detail string }

func (e *unverifiedSilkDeleteError) Error() string {
	return fmt.Sprintf("pcb.silk.delete: deletion not verified (primitiveId=%s, %s); read pcb.silk.list for the fresh state before retrying", e.primitiveID, e.detail)
}

// silkDeleteResultError accepts a pcb.silk.delete only when the connector
// reports the delete acknowledged AND a fresh inventory shows the id gone.
func silkDeleteResultError(action string, result map[string]any, raw []byte) error {
	if action != "pcb.silk.delete" {
		return nil
	}
	id := asString(result["primitiveId"])
	if id == "" || result["deleted"] != true || result["verified"] != true || result["partial"] == true {
		return &unverifiedSilkDeleteError{rawResponse: string(raw), primitiveID: id,
			detail: fmt.Sprintf("deleted=%v verified=%v partial=%v", result["deleted"], result["verified"], result["partial"])}
	}
	return nil
}

func silkSetResultError(action string, result map[string]any, raw []byte) error {
	if action != "pcb.silk.set" {
		return nil
	}
	failure := &unverifiedSilkSetError{rawResponse: string(raw)}
	if result["verified"] != true || result["partial"] != false {
		return failure
	}
	ids, idsOK := result["requestedIds"].([]any)
	applied, appliedOK := result["appliedIds"].([]any)
	rows, rowsOK := result["results"].([]any)
	count, countOK := result["count"].(float64)
	if !idsOK || !appliedOK || !rowsOK || !countOK || len(ids) == 0 || count != float64(len(ids)) || len(rows) != len(ids) || len(applied) != len(ids) {
		return failure
	}
	seen := map[string]bool{}
	for i, v := range ids {
		id, ok := v.(string)
		if !ok || strings.TrimSpace(id) == "" || seen[id] || applied[i] != id {
			return failure
		}
		seen[id] = true
		row, ok := rows[i].(map[string]any)
		if !ok || row["primitiveId"] != id || row["ok"] != true || row["verified"] != true || row["attempted"] != true {
			return failure
		}
		requested, reqOK := row["requested"].(map[string]any)
		actual, actualOK := row["actual"].(map[string]any)
		if !reqOK || !actualOK || len(requested) == 0 || actual["primitiveId"] != id {
			return failure
		}
		for key, want := range requested {
			got := actual[key]
			switch key {
			case "x", "y", "rotation", "fontSize", "lineWidth":
				w, wOK := want.(float64)
				g, gOK := got.(float64)
				if !wOK || !gOK || math.IsNaN(w) || math.IsInf(w, 0) || math.IsNaN(g) || math.IsInf(g, 0) || math.Abs(w-g) > 1e-6 || ((key == "fontSize" || key == "lineWidth") && w <= 0) {
					return failure
				}
			case "mirror", "reverse":
				w, wOK := want.(bool)
				g, gOK := got.(bool)
				if !wOK || !gOK || w != g {
					return failure
				}
			case "text", "fontFamily":
				w, wOK := want.(string)
				g, gOK := got.(string)
				if !wOK || !gOK || (key == "text" && w != g) || (key == "fontFamily" && (strings.TrimSpace(w) == "" || !strings.EqualFold(w, g))) {
					return failure
				}
			default:
				return failure
			}
		}
	}
	return nil
}

// printArtifactPaths surfaces each persisted artifact's ABSOLUTE path as one
// unmissable stderr line. The JSON already carries artifacts[].path (and the
// daemon mirrors it into result.artifactPath), but agents scanning the result
// block have repeatedly failed to locate the file — an explicit line removes
// the treasure hunt without touching the machine-readable stdout stream.
func printArtifactPaths(respBody []byte, stderr io.Writer) {
	if stderr == nil {
		return
	}
	var parsed struct {
		Artifacts []artifactRef `json:"artifacts"`
	}
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return
	}
	for _, a := range parsed.Artifacts {
		if a.Path != "" {
			fmt.Fprintf(stderr, "📎 artifact saved: %s\n", a.Path)
		}
	}
}

// actionContext mirrors the live project/document context the connector attaches
// to every response (see protocol.Context). Used by the aggregating `doc`
// commands.
type actionContext struct {
	ProjectUUID  string `json:"projectUuid,omitempty"`
	ProjectName  string `json:"projectName,omitempty"`
	DocumentUUID string `json:"documentUuid,omitempty"`
	DocumentType string `json:"documentType,omitempty"`
	TabID        string `json:"tabId,omitempty"`
}

// artifactRef is the subset of a response artifact a CLI caller needs to locate
// the persisted file (the daemon fills Path after decoding the connector's
// inlineBase64). Mirrors protocol.Artifact without importing it here.
type artifactRef struct {
	ID       string `json:"id,omitempty"`
	Path     string `json:"path,omitempty"`
	FileName string `json:"fileName,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
	Size     int64  `json:"size,omitempty"`
	SHA256   string `json:"sha256,omitempty"`
}

// saveFirstArtifact copies the response's first persisted artifact to `out`.
// The daemon already decoded the connector's inlineBase64 into its artifact
// directory and filled Path; this just puts it where the caller asked, so
// `--out` behaves like any other tool's output flag instead of making the user
// hunt through the artifact dir.
func saveFirstArtifact(res *actionResult, out string, stderr io.Writer) error {
	if res == nil || len(res.Artifacts) == 0 {
		return fmt.Errorf("the action returned no artifact to write to %s", out)
	}
	src := res.Artifacts[0].Path
	if src == "" {
		return fmt.Errorf("artifact %q has no persisted path (daemon did not decode it)", res.Artifacts[0].FileName)
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return fmt.Errorf("read artifact %s: %w", src, err)
	}
	if dir := filepath.Dir(out); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("create output dir %s: %w", dir, err)
		}
	}
	if err := os.WriteFile(out, data, 0o644); err != nil {
		return fmt.Errorf("write %s: %w", out, err)
	}
	abs, aerr := filepath.Abs(out)
	if aerr != nil {
		abs = out
	}
	fmt.Fprintf(stderr, "✓ wrote %s (%d bytes)\n", abs, len(data))
	return nil
}

// actionResult is the parsed form of an /action response, for callers that need
// to read the result programmatically instead of streaming it to stdout. The
// envelope fields (ID/Type/Version) are preserved so reconstruct-then-render
// commands (sch check/drc/sheet) can re-wrap their typed report in the same
// {id,type,version,ok,result} envelope the transparent commands stream (#66).
type actionResult struct {
	WindowID    string              `json:"windowId,omitempty"`
	PCBReloadID string              `json:"pcbReloadId,omitempty"`
	CreatedAt   time.Time           `json:"createdAt,omitempty"`
	ID          string              `json:"id"`
	Type        string              `json:"type"`
	Version     string              `json:"version"`
	OK          bool                `json:"ok"`
	Result      map[string]any      `json:"result"`
	Artifacts   []artifactRef       `json:"artifacts"`
	Context     *actionContext      `json:"context"`
	Diagnosis   *protocol.Diagnosis `json:"diagnosis,omitempty"`
	// Seq is the connector's FIFO ordering evidence carried on this response
	// (connector ≥ 1.0.3). Known=false means the connector is older and sent no
	// such fields — callers MUST then fall back to a weaker judgement rather
	// than assume anything. See conn_seq.go / sch_place_adopt.go.
	Seq      schSeqCounters
	errorMsg string
	// errorCode is the daemon/connector error.code that came with ok=false
	// ("STALE_READ", …). Callers that must branch on WHY a
	// call failed read this instead of matching on the message text.
	errorCode string
}

// requestAction POSTs a typed action and returns the parsed response without
// touching stdout. A non-nil error means the daemon was unreachable or the
// action returned ok=false (with the connector's error message attached), or
// a created pour boundary was not verified. Partial results remain available.
func requestAction(cfg *appConfig, action, window string, payload any) (*actionResult, error) {
	return requestActionTimed(cfg, action, window, payload, defaultActionTimeout)
}

// requestActionTimed is requestAction with a caller-chosen round-trip timeout,
// for heavy actions (DRC on a real board routinely exceeds the default).
func requestActionTimed(cfg *appConfig, action, window string, payload any, timeout time.Duration) (*actionResult, error) {
	if isVerifiedLibraryWrite(action) || action == "schematic.attribute.move" {
		// Even a known precondition refusal is retained for explicit inspection;
		// do not let an unwrapped actionError re-enable queue-blocked retries.
		return requestActionOnce(cfg, action, window, payload, timeout)
	}
	// 连接器队列被上一条 handler 堵住 → daemon 拒绝派发并明说「动作未发出、
	// 等它排空就行」。这里统一等(见 queue_blocked_retry.go):这是所有动作的
	// 唯一底层出口,--doc guard 的 pages.list 也从这里走 —— 而恢复段正是被
	// 那道 guard 挡在门外的(2026-08-26 U2 七条连接因此丢失)。
	started := time.Now()
	var res *actionResult
	err := retryWhileQueueBlocked(action, func() error {
		var e error
		res, e = requestActionOnce(cfg, action, window, payload, timeout)
		return e
	}, queueBlockRetryPolicy{Stderr: queueWaitProgress})
	if cfg != nil && cfg.capture != nil {
		// Record identity drift on the shared evidence; callers inspect
		// capture.IdentityVerified/mismatch after the read phase instead of
		// aborting mid-collection.
		_ = cfg.capture.observe(action, started, res, err)
	}
	return res, err
}

// queueWaitProgress 是「正在等队列排空」的进度出口。默认 stderr:静默地等
// 90 秒比直接失败更让人困惑,用户得看得见工具在等什么、还要等多久。
var queueWaitProgress io.Writer = os.Stderr

// requestActionOnce 是单次往返(不含队列阻塞等待)。
func requestActionOnce(cfg *appConfig, action, window string, payload any, timeout time.Duration) (*actionResult, error) {
	respBody, err := postAction(cfg, action, window, payload, timeout)
	if err != nil {
		return nil, withLocalActionDiagnosis(cfg, action, libraryWriteFailureError(action, respBody, err))
	}

	var parsed struct {
		ID          string              `json:"id"`
		WindowID    string              `json:"windowId,omitempty"`
		PCBReloadID string              `json:"pcbReloadId,omitempty"`
		CreatedAt   time.Time           `json:"createdAt,omitempty"`
		Type        string              `json:"type"`
		Version     string              `json:"version"`
		OK          bool                `json:"ok"`
		Result      map[string]any      `json:"result"`
		Artifacts   []artifactRef       `json:"artifacts"`
		Context     *actionContext      `json:"context"`
		Diagnosis   *protocol.Diagnosis `json:"diagnosis"`
		Error       *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Detail  string `json:"detail"`
		} `json:"error"`
	}
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		decodeErr := fmt.Errorf("decode %s response: %w", action, err)
		return nil, withDiagnosis(libraryWriteFailureError(action, respBody, decodeErr), decodeDiagnosis(cfg, action, decodeErr))
	}
	res := &actionResult{ID: parsed.ID, WindowID: parsed.WindowID, PCBReloadID: parsed.PCBReloadID, CreatedAt: parsed.CreatedAt, Type: parsed.Type, Version: parsed.Version, OK: parsed.OK, Result: parsed.Result, Artifacts: parsed.Artifacts, Context: parsed.Context, Diagnosis: parsed.Diagnosis, Seq: parseSeqCounters(respBody)}
	wrapPost := func(err error) error {
		return withPostconditionDiagnosis(cfg, action, parsed.Diagnosis, err)
	}
	if !parsed.OK {
		msg := "ok=false"
		code, message, detail := "", "", ""
		if parsed.Error != nil {
			code = parsed.Error.Code
			message = parsed.Error.Message
			detail = parsed.Error.Detail
			if parsed.Error.Message != "" {
				msg = parsed.Error.Message
			}
			// error.detail carries the *reason*; message is the category. A caller
			// that only renders the error line (one row per pin in `sch autoconnect`)
			// otherwise shows "schematic geometry guard failed (preflight)" with no
			// way to tell which rule rejected the write.
			if d := strings.TrimSpace(parsed.Error.Detail); d != "" && !strings.Contains(msg, d) {
				msg += " — " + d
			}
		}
		res.errorMsg = msg
		res.errorCode = code
		diag := actionDiagnosis(cfg, action, code, message, detail, parsed.Diagnosis)
		// 结构化错误(actionError):文本与旧版逐字一致,额外带上 error.code,
		// 于是调用方能把「机械门拦下的」(STALE_READ)和「真的读失败了」分开处理
		// —— 两者的下一步完全不同。见 stale_read_optin.go。
		return res, withDiagnosis(libraryWriteFailureError(action, respBody, &actionError{Action: action, Code: code, Message: msg}), diag)
	}
	if err := libraryWriteResultError(action, res.Result, respBody); err != nil {
		return res, wrapPost(err)
	}
	if err := pourBoundaryError(action, res.Result); err != nil {
		return res, wrapPost(err)
	}
	if err := silkAlignmentError(action, res.Result); err != nil {
		return res, wrapPost(err)
	}
	if err := schAttributeMoveResultError(action, res.Result); err != nil {
		return res, wrapPost(err)
	}
	if err := silkSetResultError(action, res.Result, respBody); err != nil {
		return res, wrapPost(err)
	}
	if err := silkDeleteResultError(action, res.Result, respBody); err != nil {
		return res, wrapPost(err)
	}
	return res, wrapPost(pcbImportResultError(action, res.Result))
}

// encodeResultEnvelope writes a reconstructed typed report wrapped in the same
// {id,type,version,ok,result} envelope the transparent (stdout-streaming)
// commands emit, so `sch check/drc/sheet --json` are consistent with `sch
// list/read/place` and a uniform-envelope parser reading result.* works across
// all of them (#66). The envelope metadata is taken from the daemon's response
// (res); ok mirrors res.OK.
func encodeResultEnvelope(res *actionResult, report any, stdout io.Writer) error {
	env := map[string]any{
		"ok":     res.OK,
		"result": report,
	}
	if res.ID != "" {
		env["id"] = res.ID
	}
	if res.Type != "" {
		env["type"] = res.Type
	}
	if res.Version != "" {
		env["version"] = res.Version
	}
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(env)
}

// dispatchCapture runs an action like dispatch (streaming the raw response to
// stdout, preserving the exact output shape) but also returns the parsed result
// so the caller can post-process artifacts. The streamed bytes are unchanged;
// callers read res.Artifacts for the persisted file path.
func dispatchCapture(cfg *appConfig, action, window string, payload any, stdout io.Writer) (*actionResult, error) {
	return dispatchCaptureTimed(cfg, action, window, payload, stdout, defaultActionTimeout)
}

// dispatchCaptureTimed is dispatchCapture with a caller-chosen round-trip budget
// for actions whose cost grows with the page (clear, export) and that a hidden,
// throttled tab plus a concurrent autosave pushed past the default (v1.13.0
// acceptance: export 18s DISPATCH_FAILED, clear landed after its deadline).
func dispatchCaptureTimed(cfg *appConfig, action, window string, payload any, stdout io.Writer, timeout time.Duration) (*actionResult, error) {
	respBody, err := postAction(cfg, action, window, payload, timeout)
	if err != nil {
		return nil, withLocalActionDiagnosis(cfg, action, libraryWriteFailureError(action, respBody, err))
	}

	_, _ = stdout.Write(respBody)
	if len(respBody) > 0 && respBody[len(respBody)-1] != '\n' {
		fmt.Fprintln(stdout)
	}
	printArtifactPaths(respBody, os.Stderr)

	var parsed struct {
		OK          bool                `json:"ok"`
		WindowID    string              `json:"windowId,omitempty"`
		PCBReloadID string              `json:"pcbReloadId,omitempty"`
		CreatedAt   time.Time           `json:"createdAt,omitempty"`
		Result      map[string]any      `json:"result"`
		Artifacts   []artifactRef       `json:"artifacts"`
		Context     *actionContext      `json:"context"`
		Diagnosis   *protocol.Diagnosis `json:"diagnosis"`
		Error       *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Detail  string `json:"detail"`
		} `json:"error"`
	}
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		decodeErr := fmt.Errorf("decode %s response: %w", action, err)
		diag := decodeDiagnosis(cfg, action, decodeErr)
		if isVerifiedLibraryWrite(action) {
			return nil, withDiagnosis(libraryWriteFailureError(action, respBody, errors.Join(errActionFailed, decodeErr)), diag)
		}
		return nil, withDiagnosis(errors.Join(errActionFailed, decodeErr), diag)
	}
	wrapPost := func(err error) error {
		return withPostconditionDiagnosis(cfg, action, parsed.Diagnosis, err)
	}
	if !parsed.OK {
		code, message, detail := "", "ok=false", ""
		if parsed.Error != nil {
			code, message, detail = parsed.Error.Code, parsed.Error.Message, parsed.Error.Detail
		}
		diag := actionDiagnosis(cfg, action, code, message, detail, parsed.Diagnosis)
		if parsed.Error == nil {
			return nil, withDiagnosis(libraryWriteFailureError(action, respBody, errActionFailed), diag)
		}
		if isVerifiedLibraryWrite(action) {
			return nil, withDiagnosis(libraryWriteFailureError(action, respBody, errors.Join(errActionFailed, &actionError{Action: action, Code: parsed.Error.Code, Message: parsed.Error.Message, Detail: parsed.Error.Detail})), diag)
		}
		return nil, withDiagnosis(libraryWriteFailureError(action, respBody, errors.Join(errActionFailed, &actionError{Action: action, Code: code, Message: message, Detail: detail})), diag)
	}
	res := &actionResult{OK: parsed.OK, WindowID: parsed.WindowID, PCBReloadID: parsed.PCBReloadID, CreatedAt: parsed.CreatedAt, Result: parsed.Result, Artifacts: parsed.Artifacts, Context: parsed.Context, Diagnosis: parsed.Diagnosis}
	if err := libraryWriteResultError(action, res.Result, respBody); err != nil {
		return res, wrapPost(err)
	}
	if err := silkAlignmentError(action, res.Result); err != nil {
		return res, wrapPost(err)
	}
	if err := schAttributeMoveResultError(action, res.Result); err != nil {
		return res, wrapPost(err)
	}
	if err := silkSetResultError(action, res.Result, respBody); err != nil {
		return res, wrapPost(err)
	}
	if err := silkDeleteResultError(action, res.Result, respBody); err != nil {
		return res, wrapPost(err)
	}
	return res, wrapPost(pcbImportResultError(action, res.Result))
}

// healthWindow is the subset of a /health window entry the doc commands need to
// resolve a routing target.
type healthWindow struct {
	WindowID         string    `json:"windowId"`
	ConnectorVersion string    `json:"connectorVersion"`
	EasyEDAVersion   string    `json:"easyedaVersion"`
	ConnectedAt      time.Time `json:"connectedAt"`
	Host             struct {
		Kind      string `json:"kind"`
		UserAgent string `json:"userAgent"`
	} `json:"host"`
	Context struct {
		ProjectUUID  string `json:"projectUuid"`
		ProjectName  string `json:"projectName"`
		DocumentUUID string `json:"documentUuid"`
		DocumentType string `json:"documentType"`
		TabID        string `json:"tabId"`
	} `json:"context"`
}

// listWindows scans for the live daemon and returns its connected windows.
func listWindows(cfg *appConfig) ([]healthWindow, error) {
	portStart, portEnd, err := cfg.portRange()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	scan := scanHealth(ctx, hostPortOptions{host: cfg.host, portStart: portStart, portEnd: portEnd})
	if scan.Found == nil && autoStartAllowed() {
		if _, err := startDaemonBackground(cfg, os.Stderr); err == nil {
			scan = scanHealth(ctx, hostPortOptions{host: cfg.host, portStart: portStart, portEnd: portEnd})
		} else {
			fmt.Fprintf(os.Stderr, "auto-start failed: %v\n", err)
		}
	}
	if scan.Found == nil {
		return nil, fmt.Errorf("no easyeda-agent daemon found on %s:%s (start it with `easyeda daemon start --background`)", cfg.host, scan.Ports)
	}
	// Only release CLIs may implicitly replace a proven legacy daemon.
	// Missing-daemon startup has a separate, intentionally broader policy.
	if dv := healthVersion(scan.Found.Raw); autoStartAllowed() && automaticDaemonReplacementAllowed(scan.Found.Raw, version.Version) {
		fmt.Fprintf(os.Stderr, "↻ daemon %s 落后于 CLI %s，正在后台重启…\n", dv, version.Version)
		stale := func(v string) bool { return staleInstalledDaemon(v, version.Version) }
		if err := restartInstalledDaemon(cfg, scan.Found.Port, "", stale, os.Stderr, func(raw []byte) bool {
			return automaticDaemonReplacementAllowed(raw, version.Version)
		}); err != nil {
			fmt.Fprintf(os.Stderr, "daemon restart failed, continuing with %s: %v\n", dv, err)
		}
		scan = scanHealth(ctx, hostPortOptions{host: cfg.host, portStart: portStart, portEnd: portEnd})
		if scan.Found == nil {
			return nil, fmt.Errorf("no easyeda-agent daemon found on %s:%s after restarting it (see %s)", cfg.host, scan.Ports, daemonLogPath())
		}
	}
	var parsed struct {
		Windows []healthWindow `json:"windows"`
	}
	if err := json.Unmarshal(scan.Found.Raw, &parsed); err != nil {
		return nil, fmt.Errorf("parse health windows: %w", err)
	}
	return parsed.Windows, nil
}

// resolveTargetWindow picks the single window a multi-call command (e.g. `doc
// ls`/`doc switch`) should act on and returns its concrete windowId, so every
// sub-call pins to that id — immune to a second window appearing or the
// single-window auto-target racing mid-command. An explicit --window wins; then
// --project; else the sole connected window. Ambiguity is a hard error naming
// the fix.
func resolveTargetWindow(cfg *appConfig, window string) (string, error) {
	if window != "" {
		return window, nil
	}
	windows, err := listWindows(cfg)
	if err != nil {
		return "", err
	}
	return selectWindow(windows, cfg.project, window)
}

// selectWindow is the pure routing rule resolveTargetWindow applies once a window
// list is in hand: explicit --window wins; then --project (exactly one match);
// else the sole connected window. Ambiguity / no-match is a hard error naming the
// fix. Kept separate from the HTTP scan so it is unit-testable.
func selectWindow(windows []healthWindow, project, window string) (string, error) {
	if window != "" {
		return window, nil
	}
	if project != "" {
		var matches []healthWindow
		for _, w := range windows {
			if w.Context.ProjectName == project || w.Context.ProjectUUID == project {
				matches = append(matches, w)
			}
		}
		switch len(matches) {
		case 1:
			return matches[0].WindowID, nil
		case 0:
			return "", fmt.Errorf("no connected window for project %q (run `easyeda daemon health`)", project)
		default:
			// Extension reloads can leave several registrations for the exact same
			// project/document tab. They are transport duplicates; route to the
			// newest registration and let daemon TTL cleanup retire the rest.
			if id, ok := newestDuplicateWindow(matches); ok {
				return id, nil
			}
			return "", fmt.Errorf("project %q maps to %d windows — pass --window <id>: %s", project, len(matches), describeWindows(matches))
		}
	}
	switch len(windows) {
	case 1:
		return windows[0].WindowID, nil
	case 0:
		return "", fmt.Errorf("no EasyEDA connector is available")
	default:
		return "", fmt.Errorf("%d windows connected — pass --project <name> or --window <id>", len(windows))
	}
}

func newestDuplicateWindow(matches []healthWindow) (string, bool) {
	if len(matches) < 2 {
		return "", false
	}
	first := matches[0]
	if first.Context.ProjectUUID == "" || first.Context.DocumentUUID == "" || first.Context.DocumentType == "" || first.Context.TabID == "" {
		return "", false
	}
	newest := first
	for _, w := range matches[1:] {
		if w.Context.ProjectUUID != first.Context.ProjectUUID || w.Context.DocumentUUID != first.Context.DocumentUUID || w.Context.DocumentType != first.Context.DocumentType || w.Context.TabID != first.Context.TabID {
			return "", false
		}
		// The tab id is "<doc>@<project>", identical in every host. A browser tab
		// and the edadesk shell on the same document are two live editors, not a
		// reload leftover, so only same-host registrations count as duplicates.
		if w.Host.UserAgent != first.Host.UserAgent {
			return "", false
		}
		if w.ConnectedAt.After(newest.ConnectedAt) {
			newest = w
		}
	}
	return newest.WindowID, true
}

// describeWindows lists candidate windows with host and document for an
// ambiguity error, so the caller can pick --window without another health call.
func describeWindows(ws []healthWindow) string {
	parts := make([]string, 0, len(ws))
	for _, w := range ws {
		host := w.Host.Kind
		if host == "" {
			host = "unknown"
		}
		parts = append(parts, fmt.Sprintf("%s [host=%s doc=%s]", w.WindowID, host, w.Context.DocumentType))
	}
	return strings.Join(parts, ", ")
}

// cliClientID identifies this CLI process to the daemon, computed once per
// process: "<hostname>:<pid>", plus an optional session label from
// EASYEDA_CLIENT_LABEL (e.g. "mikas-mbp:12345:e2e-regression"). The daemon
// stamps it into every audit entry (pid = precise per-process attribution) and
// uses it to detect a different client writing to the same window
// (concurrentWriter advisory, issue #108). NOTE: the advisory compares SESSION
// identity — hostname+label, or hostname alone when unlabeled — because the
// pid churns on every one-shot CLI invocation; set EASYEDA_CLIENT_LABEL per
// agent/session to make same-host concurrent writers detectable.
var cliClientID = sync.OnceValue(func() string {
	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "unknown-host"
	}
	id := fmt.Sprintf("%s:%d", host, os.Getpid())
	if label := os.Getenv("EASYEDA_CLIENT_LABEL"); label != "" {
		id += ":" + label
	}
	return id
})

// staleRiskSeen deduplicates stale-read warnings within one CLI invocation:
// composite commands (pcb check, report …) fire many read actions and would
// otherwise repeat the identical advisory for each. Daemon messages are
// timestamp-free precisely so identical risks collapse here.
var (
	staleRiskMu   sync.Mutex
	staleRiskSeen = map[string]bool{}
)

// warnStaleRisk surfaces a daemon-attached staleRisk advisory (PCB read after
// an un-reloaded PCB mutation — SKILL iron rule 5) on STDERR, so JSON/table
// output on stdout stays machine-parseable. Best-effort and non-blocking.
func warnStaleRisk(respBody []byte, stderr io.Writer) {
	var parsed struct {
		StaleRisk string `json:"staleRisk"`
	}
	if json.Unmarshal(respBody, &parsed) != nil || parsed.StaleRisk == "" {
		return
	}
	staleRiskMu.Lock()
	seen := staleRiskSeen[parsed.StaleRisk]
	staleRiskSeen[parsed.StaleRisk] = true
	staleRiskMu.Unlock()
	if seen {
		return
	}
	fmt.Fprintf(stderr, "⚠ staleRisk: %s\n", parsed.StaleRisk)
}

// concurrentWriterSeen deduplicates concurrent-writer warnings within one CLI
// invocation, keyed by the last writer's identity+action (the "N seconds ago"
// part churns per action, so the raw message would never collapse). Same
// rationale as staleRiskSeen: composite commands fire many actions.
var (
	concurrentWriterMu   sync.Mutex
	concurrentWriterSeen = map[string]bool{}
)

// warnConcurrentWriter surfaces a daemon-attached concurrentWriter advisory
// (another client mutated this window recently — issue #108) on STDERR, so
// JSON/table output on stdout stays machine-parseable. Best-effort and
// non-blocking, aligned with warnStaleRisk.
func warnConcurrentWriter(respBody []byte, stderr io.Writer) {
	var parsed struct {
		ConcurrentWriter string `json:"concurrentWriter"`
	}
	if json.Unmarshal(respBody, &parsed) != nil || parsed.ConcurrentWriter == "" {
		return
	}
	// Dedup on the stable tail ("… last writer <id> ran <action>"); fall back
	// to the whole message when the marker is absent.
	key := parsed.ConcurrentWriter
	if i := strings.Index(key, "last writer "); i >= 0 {
		key = key[i:]
	}
	concurrentWriterMu.Lock()
	seen := concurrentWriterSeen[key]
	concurrentWriterSeen[key] = true
	concurrentWriterMu.Unlock()
	if seen {
		return
	}
	fmt.Fprintf(stderr, "⚠ concurrentWriter: %s\n", parsed.ConcurrentWriter)
}

// responseWarningsSeen deduplicates connector-attached response warnings within
// one CLI invocation, aligned with staleRiskSeen (composite commands fire many
// actions and would repeat identical advisories).
var (
	responseWarningsMu   sync.Mutex
	responseWarningsSeen = map[string]bool{}
)

// warnResponseWarnings surfaces connector-attached top-level response warnings
// (e.g. a partial property application on schematic.component.modify, issue
// #151, or the rebind "new primitiveId" advisory) on STDERR, so JSON/table
// output on stdout stays machine-parseable. Best-effort and non-blocking,
// aligned with warnStaleRisk.
func warnResponseWarnings(respBody []byte, stderr io.Writer) {
	var parsed struct {
		Warnings []string `json:"warnings"`
	}
	if json.Unmarshal(respBody, &parsed) != nil || len(parsed.Warnings) == 0 {
		return
	}
	for _, w := range parsed.Warnings {
		if w == "" {
			continue
		}
		responseWarningsMu.Lock()
		seen := responseWarningsSeen[w]
		responseWarningsSeen[w] = true
		responseWarningsMu.Unlock()
		if seen {
			continue
		}
		fmt.Fprintf(stderr, "⚠ %s\n", w)
	}
}

// ── --doc guard: pin mutating actions to a chosen document ───────────────────
//
// Every action that MOVES/creates/deletes primitives operates on whatever
// document is foreground. doc switch is async, so a long op (autoLayout, ~2min)
// or a follow-up command could land its edit on the WRONG page after the
// foreground drifted — the real cause of the 2026-07-20 P1/P2 thrash. `--doc`
// removes that class of bug MECHANICALLY: before a mutating action dispatches,
// ensureActiveDoc switches to the requested page and confirms it via LIVE
// document.current, refusing rather than editing the wrong page.

// docGuardCatalog caches the typed-action catalog for the mutating-action lookup.
var docGuardCatalog = sync.OnceValue(actionCatalog)

// actionMutates reports whether an action edits the document (drives the guard).
func actionMutates(action string) bool {
	spec, ok := docGuardCatalog()[action]
	return ok && spec.Mutates
}

// docGuardExempt are actions the guard must NEVER gate: its own navigation/read
// tools. They are non-mutating today (so the guard skips them anyway), but the
// explicit set keeps a future Mutates flip from causing infinite recursion.
var docGuardExempt = map[string]bool{
	"document.current": true, "document.open": true, "schematic.page.open": true,
	"schematic.pages.list": true, "pcb.documents.list": true,
	// Daemon-local; touches no document, so pinning a page for it is meaningless.
	"system.health": true,
}

// docGuardApplies reports whether the --doc guard must run before dispatching
// action. It gates EVERY action when --doc is set — mutations so the edit can
// never land on a drifted foreground page, and reads because accepting --doc
// while silently returning the FOREGROUND page's data is the same page-drift
// bug in read form (reads used to skip the guard entirely). Only the guard's
// own navigation/read tools (docGuardExempt) are excluded, or ensureActiveDoc
// would recurse through itself.
func docGuardApplies(doc, action string) bool {
	return doc != "" && !docGuardExempt[action]
}

// ensureActiveDoc makes cfg.doc the active document before a mutating action.
// No-op when --doc is unset. Verifies via LIVE document.current (never the
// cached /health snapshot, which is what fooled the hand-rolled checks), and
// returns an error rather than proceed on the wrong page.
func ensureActiveDoc(cfg *appConfig, window string) error {
	_, err := ensureActiveDocUUID(cfg, window)
	return err
}

// ensureActiveDocUUID is ensureActiveDoc returning the UUID it confirmed active
// (cfg.doc may be a page name), so later reads can be checked against it.
func ensureActiveDocUUID(cfg *appConfig, window string) (string, error) {
	if cfg.doc == "" {
		return "", nil
	}
	// A live, exact UUID match needs no name enumeration. The host can render
	// an active PCB while every DMT metadata lookup is empty (#190/#200).
	// Require both reads inside document.current to agree; response context is
	// collected after the handler and can reveal a tab switch during that read.
	// --doc may be a page NAME; once resolved, the fast path compares against
	// its UUID so a name costs one probe instead of a full document listing.
	want := cfg.doc
	if u, ok := cfg.docGuard().names.Load(window + "\x00" + cfg.doc); ok {
		want = u.(string)
	}
	cur, currentErr := requestAction(cfg, "document.current", window, nil)
	if currentErr == nil && cur.Context != nil &&
		strField(cur.Result, "uuid") == want && cur.Context.DocumentUUID == want &&
		cur.Context.ProjectUUID != "" &&
		(strField(cur.Result, "documentType") == "pcb" || strField(cur.Result, "documentType") == "schematic") &&
		strField(cur.Result, "documentType") == cur.Context.DocumentType &&
		strField(cur.Result, "parentProjectUuid") == cur.Context.ProjectUUID {
		return want, nil
	}
	docs, activeUUID, rw, err := discoverDocs(cfg, window)
	if err != nil {
		return "", fmt.Errorf("--doc guard: %w", err)
	}
	target, err := resolveDoc(docs, cfg.doc)
	if err != nil {
		return "", fmt.Errorf("--doc %q: %w", cfg.doc, err)
	}
	cfg.docGuard().names.Store(window+"\x00"+cfg.doc, target.UUID)
	if activeUUID == target.UUID {
		return target.UUID, nil
	}
	for i := 0; i < 6; i++ {
		_, openErr := requestAction(cfg, "document.open", rw, map[string]any{"uuid": target.UUID})
		time.Sleep(1200 * time.Millisecond)
		cur, cerr := requestAction(cfg, "document.current", rw, nil)
		if cerr == nil && cur.Context != nil && cur.Context.DocumentUUID == target.UUID {
			return target.UUID, nil
		}
		if openErr != nil {
			return "", fmt.Errorf("--doc guard: open %s: %w; target UUID not confirmed by readback (read error: %v)", target.Name, openErr, cerr)
		}
	}
	return "", fmt.Errorf("--doc %q: could not confirm it is the active page after retries — refusing to run a mutating action on the wrong page", cfg.doc)
}

// printCascadeCleanup surfaces a delete response's cascaded cleanup (ADR-0004
// Decision 5: component delete removes its exclusive stub trees + riding flags)
// as one human-readable stderr line. No-op when the response has no cascaded
// block — safe to wire into any delete renderer.
func printCascadeCleanup(res *actionResult, stderr io.Writer) {
	if res == nil || res.Result == nil || stderr == nil {
		return
	}
	c, ok := res.Result["cascaded"].(map[string]any)
	if !ok {
		return
	}
	count := func(key string) int {
		arr, ok := c[key].([]any)
		if !ok {
			return 0
		}
		return len(arr)
	}
	wires, flags := count("wires"), count("flags")
	if wires == 0 && flags == 0 {
		return
	}
	fmt.Fprintf(stderr, "级联清理 %d 桩线 %d 旗\n", wires, flags)
}

// ── dry-run 纯计算铁律 (ADR-0004 Decision 4) ─────────────────────────────────
//
// `--dry-run`(或默认 dry-run)的路径必须是纯计算:可以读,但绝不允许发出任何
// Mutates=true 的 action。#181 实证「靠自觉」不成立(有 dry-run 真落件的路径),
// 所以在 CLI 派发层机械保证:标志开启期间,postAction 对 mutating action 直接
// 拒绝——想在 dry-run 里偷偷落件的新代码第一次跑就炸,而不是让用户在画布上
// 发现幽灵件。

var (
	dispatchDryRunMu sync.Mutex
	dispatchDryRunOn bool
)

// setDispatchDryRun switches the process-wide dry-run purity guard and returns
// the restore func. Idiomatic wiring at the top of a dry-run branch:
//
//	if dryRun {
//		defer setDispatchDryRun(true)()
//	}
//
// Restore semantics (save previous value) make nested wiring safe — e.g.
// route-critical --dry-run calling runPowerPlanes(dryRun=true).
func setDispatchDryRun(on bool) (restore func()) {
	dispatchDryRunMu.Lock()
	prev := dispatchDryRunOn
	dispatchDryRunOn = on
	dispatchDryRunMu.Unlock()
	return func() {
		dispatchDryRunMu.Lock()
		dispatchDryRunOn = prev
		dispatchDryRunMu.Unlock()
	}
}

// dispatchDryRunActive reports whether the dry-run purity guard is set.
func dispatchDryRunActive() bool {
	dispatchDryRunMu.Lock()
	defer dispatchDryRunMu.Unlock()
	return dispatchDryRunOn
}

// dryRunGuard rejects a Mutates=true action while the dry-run purity flag is
// set. Reads pass through untouched. NOTE: debug.exec_js is catalogued
// Mutates=true, so an exec_js READ inside a guarded dry-run branch is rejected
// too — best-effort probes (e.g. warnSchGroupsPresent) degrade gracefully;
// hard-required exec_js reads mean that dry-run path cannot be wired until the
// read is a typed action (runOfficialAutolayout is the known case).
func dryRunGuard(action string) error {
	if !dispatchDryRunActive() || !actionMutates(action) {
		return nil
	}
	return fmt.Errorf("dry-run 模式禁止 mutating action %q —— dry-run 必须纯计算不落画布;这是 bug,请报 issue (ADR-0004 Decision 4)", action)
}

// artifactOutputDir resolves the outputDir sent with every action request (the
// directory the daemon roots its .easyeda/artifacts tree under). Thin os.Getwd
// wrapper around the pure, unit-tested resolveOutputDir.
func artifactOutputDir() (string, bool) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", false
	}
	return resolveOutputDir(cwd, dirHasProjectMarker), true
}

// resolveOutputDir is the pure core: strip any .easyeda/artifacts nesting from
// cwd (a cwd INSIDE the artifact tree must not seed another level), then anchor
// to the nearest enclosing project root (isRoot marker walk-up); when no marker
// is found, fall back to the stripped cwd.
func resolveOutputDir(cwd string, isRoot func(string) bool) string {
	dir := stripArtifactNesting(cwd)
	for d := dir; ; {
		if isRoot(d) {
			return d
		}
		parent := filepath.Dir(d)
		if parent == d {
			break
		}
		d = parent
	}
	return dir
}

// dirHasProjectMarker reports whether dir looks like a project root (.git or
// go.mod present) — the anchor for artifactOutputDir.
func dirHasProjectMarker(dir string) bool {
	for _, marker := range []string{".git", "go.mod"} {
		if _, err := os.Stat(filepath.Join(dir, marker)); err == nil {
			return true
		}
	}
	return false
}

// stripArtifactNesting truncates a path to just BEFORE its first
// ".easyeda/artifacts" segment pair, so that Join(dir, ".easyeda", "artifacts")
// is idempotent however deeply the input had already nested. A path without the
// pair is returned cleaned but otherwise unchanged. The daemon applies the same
// normalization defensively (internal/daemon dispatch.go) — keep both in sync.
func stripArtifactNesting(p string) string {
	clean := filepath.Clean(p)
	sep := string(filepath.Separator)
	segs := strings.Split(clean, sep)
	for i := 0; i+1 < len(segs); i++ {
		if segs[i] == ".easyeda" && segs[i+1] == "artifacts" {
			trimmed := strings.Join(segs[:i], sep)
			if trimmed == "" {
				if filepath.IsAbs(clean) {
					return sep
				}
				return "."
			}
			if trimmed == filepath.VolumeName(clean) {
				// "C:" alone is the current directory of drive C, not its root.
				return trimmed + sep
			}
			return trimmed
		}
	}
	return clean
}

// postAction is the shared HTTP core: find a live daemon, POST the typed action,
// and return the raw response body.
func postAction(cfg *appConfig, action, window string, payload any, timeout time.Duration) ([]byte, error) {
	// dry-run 纯计算铁律 (ADR-0004 Decision 4): while the process-wide dry-run
	// flag is set, a Mutates=true action is refused HERE — before any network
	// traffic — so no dry-run path can ever write the canvas.
	if err := dryRunGuard(action); err != nil {
		return nil, failureguide.WrapLocal(failureguide.LocalGuard, err)
	}
	// 官方自动布线默认关闭（autoroute_consent.go）：启动/导入须带用户原话。
	payload, err := gateAutorouteAction(action, payload)
	if err != nil {
		return nil, failureguide.WrapLocal(failureguide.LocalGuard, err)
	}

	// --doc guard: pin the action (mutating OR read — see docGuardApplies) to
	// the requested page first. Skipped for the guard's own navigation actions
	// (docGuardExempt) so it never recurses. Once this process has confirmed the
	// page, plain reads skip the pre-probe and are checked against the response's
	// own document context instead (verifyPinnedRead below).
	var pinnedDoc string
	if docGuardApplies(cfg.doc, action) {
		if uuid, ok := docPinFor(cfg, window, action); ok {
			pinnedDoc = uuid
		} else {
			uuid, err := ensureActiveDocUUID(cfg, window)
			if err != nil {
				return nil, failureguide.WrapLocal(failureguide.LocalGuard, err)
			}
			rememberDocPin(cfg, window, uuid)
		}
	}

	// After the page is pinned and before anything is sent: record the page as
	// it is now, once per page per process, so this command can be rolled back.
	autoCheckpoint(cfg, action, window, payload)

	portStart, portEnd, err := cfg.portRange()
	if err != nil {
		return nil, failureguide.WrapLocal(failureguide.LocalInput, err)
	}

	if timeout <= 0 {
		timeout = defaultActionTimeout
	}
	timeout = effectiveReadTimeout(action, payload, timeout)
	actionTimeout := timeout
	// Schematic mutation guards take fresh geometry before AND after the write.
	// Keep the previous action budget plus bounded read budgets; do not steal the
	// write's last seconds and misreport a landed mutation as a timeout.
	timeout += protocol.SchematicGeometryOverhead(action, actionTimeout)
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	scan := scanHealth(ctx, hostPortOptions{host: cfg.host, portStart: portStart, portEnd: portEnd})
	if scan.Found == nil {
		return nil, failureguide.WrapLocal(failureguide.LocalDaemonUnavailable,
			fmt.Errorf("no easyeda-agent daemon found on %s:%s (start it with `easyeda daemon start`)", cfg.host, scan.Ports))
	}

	body := map[string]any{"action": action}
	// Identify this client process for audit attribution and the daemon's
	// concurrent-writer advisory (issue #108).
	body["clientId"] = cliClientID()
	if cfg.command != "" {
		body["command"] = cfg.command
	}
	// Send the round-trip budget: the daemon shortens its connector wait to
	// (budget - grace) so it answers with a structured DISPATCH_FAILED *before*
	// this HTTP client times out — instead of both sides hanging to their own
	// independent deadlines.
	body["timeoutMs"] = int(actionTimeout / time.Millisecond)
	if window != "" {
		body["windowId"] = window
	}
	if cfg.project != "" {
		body["project"] = cfg.project
	}
	if cfg.forceReason != "" {
		body["forceReason"] = cfg.forceReason
		if cfg.forceUnsafe {
			body["forceUnsafe"] = true
		}
	}
	// Tell the daemon where to drop artifacts. Anchored to the project root
	// (nearest .git/go.mod ancestor), falling back to cwd — and NEVER a path
	// inside an existing .easyeda/artifacts tree: sending a raw cwd that had
	// drifted into the artifact dir made the daemon Join another
	// .easyeda/artifacts under it, recursively nesting the tree. Best-effort.
	if dir, ok := artifactOutputDir(); ok {
		body["outputDir"] = dir
	}
	if payload != nil {
		body["payload"] = payload
	}

	buf, err := json.Marshal(body)
	if err != nil {
		return nil, failureguide.WrapLocal(failureguide.LocalInput, fmt.Errorf("encode request: %w", err))
	}

	url := fmt.Sprintf("http://%s:%d/action", cfg.host, scan.Found.Port)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(buf))
	if err != nil {
		return nil, failureguide.WrapLocal(failureguide.LocalInput, fmt.Errorf("build request: %w", err))
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, wrapTransportError(err)
	}
	respBody, readErr := readBoundedResponse(resp.Body, actionResponseBodyLimit)
	closeErr := resp.Body.Close()
	if readErr != nil {
		return nil, wrapTransportError(fmt.Errorf("read response: %w", readErr))
	}
	if closeErr != nil {
		if isVerifiedLibraryWrite(action) {
			return respBody, wrapTransportError(fmt.Errorf("close response: %w", closeErr))
		}
		return nil, wrapTransportError(fmt.Errorf("close response: %w", closeErr))
	}
	// A read sent on a remembered pin must prove it ran on that page; if the
	// foreground drifted, re-pin (live probe) and send it once more.
	if pinnedDoc != "" && responseDocumentUUID(respBody) != pinnedDoc {
		forgetDocPin(cfg, window)
		return postAction(cfg, action, window, payload, timeout)
	}
	// Surface a daemon stale-read advisory here — the one choke point all
	// dispatch paths (dispatch/dispatchCapture/requestAction) share — so every
	// command warns without per-command wiring. stderr keeps stdout clean.
	warnStaleRisk(respBody, os.Stderr)
	// Same choke point for the concurrent-writer advisory (issue #108).
	warnConcurrentWriter(respBody, os.Stderr)
	// And for connector-attached warnings (partial property application #151,
	// rebind re-place advisory, …) — visible without per-command wiring.
	warnResponseWarnings(respBody, os.Stderr)
	// Record the connector's FIFO ordering counters at the SAME choke point, so
	// any later judgement has a baseline without every command threading one
	// through by hand (conn_seq.go). Read-only bookkeeping; never fails a call.
	connSeqObserve(window, cfg.project, respBody)
	// Validate the typed identity contract without an implicit second request.
	// Unsupported old connector evidence remains explicit for every consumer.
	return validateSchematicIdentityRead(cfg, action, payload, respBody)
}

// wrapTransportError marks a CLI-side transport failure as a timeout or a
// generic connection/read error so rules do not have to parse prose later.
func wrapTransportError(err error) error {
	if err == nil {
		return nil
	}
	if isTimeoutError(err) {
		return failureguide.WrapLocal(failureguide.LocalTransportTimeout, err)
	}
	return failureguide.WrapLocal(failureguide.LocalTransportError, err)
}

func isTimeoutError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	text := strings.ToLower(err.Error())
	return strings.Contains(text, "timeout") || strings.Contains(text, "timed out") || strings.Contains(text, "deadline exceeded")
}

// parsePortRange parses "start-end" into two ints.
func parsePortRange(raw string) (int, int, error) {
	parts := strings.Split(raw, "-")
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("invalid port range %q, expected start-end", raw)
	}
	start, err := strconv.Atoi(parts[0])
	if err != nil {
		return 0, 0, fmt.Errorf("invalid start port %q", parts[0])
	}
	end, err := strconv.Atoi(parts[1])
	if err != nil {
		return 0, 0, fmt.Errorf("invalid end port %q", parts[1])
	}
	if start <= 0 || end <= 0 || start > end {
		return 0, 0, fmt.Errorf("invalid port range %q", raw)
	}
	return start, end, nil
}

// ── health scan types ──────────────────────────────────────────────────────

type hostPortOptions struct {
	host      string
	portStart int
	portEnd   int
}

type healthResult struct {
	Status string        `json:"status"`
	Host   string        `json:"host"`
	Ports  string        `json:"ports"`
	Found  *daemonHealth `json:"found,omitempty"`
	// VersionGate is the CLI↔daemon↔connector consistency diagnostic filled
	// in by `health`. It never authorizes or refuses action dispatch.
	VersionGate *versionGateReport `json:"versionGate,omitempty"`
	// HostCompatibility is the EasyEDA PRODUCT-version verdict. It is distinct
	// from VersionGate (our CLI/daemon/connector releases) and from engines.eda
	// (the extension API engine). It guides the Skill preflight but does not
	// authorize or refuse ordinary action dispatch.
	HostCompatibility *hostCompatibilityReport `json:"hostCompatibility,omitempty"`
	// Checks is the onboarding checklist derived from the fields above
	// (healthChecks): status + exact next step per setup stage.
	Checks  []healthCheck   `json:"checks,omitempty"`
	Checked []checkedHealth `json:"checked"`
}

type checkedHealth struct {
	Port   int    `json:"port"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

type daemonHealth struct {
	Port    int             `json:"port"`
	Service string          `json:"service,omitempty"`
	Raw     json.RawMessage `json:"raw,omitempty"`
}

// scanHealth probes each port in [portStart, portEnd] and returns the first
// port that responds with service=="easyeda-agent".
func scanHealth(ctx context.Context, opts hostPortOptions) healthResult {
	result := healthResult{
		Status: "not_found",
		Host:   opts.host,
		Ports:  fmt.Sprintf("%d-%d", opts.portStart, opts.portEnd),
	}

	client := http.Client{Timeout: 700 * time.Millisecond}
	for port := opts.portStart; port <= opts.portEnd; port++ {
		checked := checkedHealth{Port: port, Status: "unreachable"}
		url := fmt.Sprintf("http://%s:%d/health", opts.host, port)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			checked.Error = err.Error()
			result.Checked = append(result.Checked, checked)
			continue
		}

		resp, err := client.Do(req)
		if err != nil {
			checked.Error = err.Error()
			result.Checked = append(result.Checked, checked)
			continue
		}

		body, readErr := readBoundedResponse(resp.Body, healthResponseBodyLimit)
		closeErr := resp.Body.Close()
		if readErr != nil {
			checked.Status = "read_error"
			checked.Error = readErr.Error()
			result.Checked = append(result.Checked, checked)
			continue
		}
		if closeErr != nil {
			checked.Status = "close_error"
			checked.Error = closeErr.Error()
			result.Checked = append(result.Checked, checked)
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			checked.Status = fmt.Sprintf("http_%d", resp.StatusCode)
			result.Checked = append(result.Checked, checked)
			continue
		}

		svc := serviceName(body)
		checked.Status = "ok"
		result.Checked = append(result.Checked, checked)
		if svc == "easyeda-agent" {
			raw := append(json.RawMessage(nil), body...)
			result.Status = "found"
			result.Found = &daemonHealth{Port: port, Service: svc, Raw: raw}
			return result
		}
	}

	return result
}

func serviceName(body []byte) string {
	var payload struct {
		Service string `json:"service"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return ""
	}
	return payload.Service
}

// schPageCreateResultError fails a page that was created but not saved or not
// switched back (#421). The page exists (#151); the result names what is left.
func schPageCreateResultError(result map[string]any) error {
	na, _ := result["notApplied"].([]any)
	if len(na) == 0 {
		return nil
	}
	return fmt.Errorf("partial apply: created page %v but not all follow-up steps applied (notApplied: %v); the page exists — save it with `sch save --doc %v` or switch back as needed", result["pageUuid"], na, result["pageUuid"])
}

// schPlaceResultError turns a placement whose stored state differs from the
// request (#423: rotation stored mirrored and not correctable) into a failing
// exit. The part stays on the canvas (#151); the result names what to fix.
func schPlaceResultError(result map[string]any) error {
	na, _ := result["notApplied"].([]any)
	if len(na) == 0 {
		return nil
	}
	return fmt.Errorf("partial apply: placed %v but not as requested (notApplied: %v); the part is on the canvas — fix it with `sch modify` and re-read", result["primitiveId"], na)
}
