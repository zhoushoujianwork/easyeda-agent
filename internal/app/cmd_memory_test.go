package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/zhoushoujianwork/easyeda-agent/internal/designmemory"
)

const (
	memFixtureA         = "dm_a227e638de118b36"
	memFixtureB         = "dm_10857f6ca3b98e24"
	memFixtureSemanticA = "a227e638de118b36108f2a3740eac480f55869b2dc65a74c603b5255b5940d01"
	memFixtureSemanticB = "10857f6ca3b98e24c859aa79d137a5e660afc78cccd9c7a9ab317790ced74003"
)

func memFixtureRoot() string { return filepath.Join("testdata", "design-memory") }
func memFixtureHome() string { return filepath.Join(memFixtureRoot(), "home") }
func memFixtureQueries() string {
	return filepath.Join(memFixtureRoot(), "queries")
}

func runMemoryCLI(t *testing.T, envRoot string, args ...string) (int, []byte, string) {
	t.Helper()
	if envRoot == "" {
		// Isolate each invocation: commands may append usage events, and tests
		// must never pollute the checked-in fixture home.
		envRoot = t.TempDir()
		copyDirForTest(t, filepath.Join(memFixtureHome(), "evidence"), filepath.Join(envRoot, "evidence"))
		copyDirForTest(t, filepath.Join(memFixtureHome(), "records"), filepath.Join(envRoot, "records"))
	}
	t.Setenv("EASYEDA_MEMORY_DIR", envRoot)
	var out, errOut bytes.Buffer
	code, _ := runCommand(append([]string{"memory"}, args...), &out, &errOut)
	return code, out.Bytes(), errOut.String()
}

func decodeTestMap(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("invalid JSON output: %v\n%s", err, raw)
	}
	return m
}

func mapAt(t *testing.T, m map[string]any, key string) map[string]any {
	t.Helper()
	v, ok := m[key].(map[string]any)
	if !ok {
		t.Fatalf("field %q is not an object in %v", key, m)
	}
	return v
}

func sliceAt(t *testing.T, m map[string]any, key string) []any {
	t.Helper()
	v, ok := m[key].([]any)
	if !ok {
		t.Fatalf("field %q is not an array in %v", key, m)
	}
	return v
}

func memTestStr(t *testing.T, m map[string]any, key string) string {
	t.Helper()
	v, ok := m[key].(string)
	if !ok {
		t.Fatalf("field %q is not a string in %v", key, m)
	}
	return v
}

func memTestBool(t *testing.T, m map[string]any, key string) bool {
	t.Helper()
	v, ok := m[key].(bool)
	if !ok {
		t.Fatalf("field %q is not a bool in %v", key, m)
	}
	return v
}

func copyDirForTest(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, 0o644)
	})
	if err != nil {
		t.Fatalf("copyDir %s -> %s: %v", src, dst, err)
	}
}

func TestMemorySchemaOutputs(t *testing.T) {
	code, out, _ := runMemoryCLI(t, "", "schema")
	if code != 0 {
		t.Fatalf("schema code=%d out=%s", code, out)
	}
	overview := decodeTestMap(t, out)
	sections := sliceAt(t, overview, "sections")
	want := map[string]bool{"target-facts": false, "predicates": false, "requirements": false, "units": false, "reuse": false, "layout-plan": false}
	for _, s := range sections {
		if name, ok := s.(string); ok {
			if _, tracked := want[name]; tracked {
				want[name] = true
			}
		}
	}
	for name, found := range want {
		if !found {
			t.Errorf("schema overview missing section %q", name)
		}
	}

	code, out, _ = runMemoryCLI(t, "", "schema", "target-facts")
	if code != 0 {
		t.Fatalf("schema target-facts code=%d out=%s", code, out)
	}
	tf := decodeTestMap(t, out)
	sec := mapAt(t, tf, "section")
	fields := sliceAt(t, sec, "fields")
	foundCopper := false
	for _, f := range fields {
		fm, _ := f.(map[string]any)
		if fm != nil && fm["path"] == "target.board.copperLayers" {
			foundCopper = true
		}
	}
	if !foundCopper {
		t.Fatalf("target-facts fields missing target.board.copperLayers: %s", out)
	}
	units := mapAt(t, sec, "acceptedUnits")
	if _, ok := units["um"]; !ok {
		t.Fatalf("target-facts acceptedUnits missing um: %s", out)
	}

	code, out, _ = runMemoryCLI(t, "", "schema", "predicates")
	if code != 0 {
		t.Fatalf("schema predicates code=%d out=%s", code, out)
	}
	psec := mapAt(t, decodeTestMap(t, out), "section")
	if got := len(sliceAt(t, psec, "kinds")); got != 10 {
		t.Fatalf("predicate kinds count=%d want 10", got)
	}
	limits := mapAt(t, psec, "limits")
	if limits["maxDepth"].(float64) != 32 || limits["maxNodes"].(float64) != 256 {
		t.Fatalf("limits=%v", limits)
	}

	code, out, _ = runMemoryCLI(t, "", "schema", "reuse")
	if code != 0 {
		t.Fatalf("schema reuse code=%d out=%s", code, out)
	}
	reuseSec := mapAt(t, decodeTestMap(t, out), "section")
	if _, ok := mapAt(t, reuseSec, "template")["slots"]; !ok {
		t.Fatalf("reuse template missing slots: %s", out)
	}

	code, _, errOut := runMemoryCLI(t, "", "schema", "nope")
	if code == 0 || !strings.Contains(errOut, "unknown schema section") {
		t.Fatalf("unknown schema section code=%d stderr=%q", code, errOut)
	}
}

func TestMemoryValidateFixtureRecords(t *testing.T) {
	for _, tc := range []struct{ id, sha string }{
		{memFixtureA, memFixtureSemanticA},
		{memFixtureB, memFixtureSemanticB},
	} {
		t.Run(tc.id, func(t *testing.T) {
			code, out, _ := runMemoryCLI(t, "", "validate", tc.id, "--json")
			if code != 0 {
				t.Fatalf("validate code=%d out=%s", code, out)
			}
			m := decodeTestMap(t, out)
			if !memTestBool(t, m, "valid") {
				t.Fatalf("valid=false: %v", m)
			}
			if m["id"] != tc.id || m["computedId"] != tc.id {
				t.Fatalf("id/computedId mismatch: %v", m)
			}
			if m["recordStatus"] != "live-verified" || m["declaredStatus"] != "live-verified" {
				t.Fatalf("status fields wrong: %v", m)
			}
			if m["evidenceBasis"] != "locally-replayable" || m["origin"] != "local" {
				t.Fatalf("basis/origin wrong: %v", m)
			}
			if m["semanticSha256"] != tc.sha {
				t.Fatalf("semanticSha256=%v want %s", m["semanticSha256"], tc.sha)
			}
			if v, ok := m["issues"]; ok && len(v.([]any)) != 0 {
				t.Fatalf("unexpected issues: %v", v)
			}
		})
	}

	// String checks that the canonical fixture generator and Go encoder agree.
	code, out, _ := runMemoryCLI(t, "", "validate", memFixtureA, "--json")
	if code != 0 || !strings.Contains(string(out), `"evidenceBasis": "locally-replayable"`) {
		t.Fatalf("validate text check failed: code=%d out=%s", code, out)
	}
}

func TestMemoryValidateTamperTraversalAndMissingEvidence(t *testing.T) {
	t.Run("file sha tamper", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), memFixtureA)
		copyDirForTest(t, filepath.Join(memFixtureHome(), "records", memFixtureA), dir)
		p := filepath.Join(dir, "requirements.json")
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, append(raw, ' '), 0o644); err != nil {
			t.Fatal(err)
		}
		code, out, _ := runMemoryCLI(t, "", "validate", dir, "--json")
		if code != 3 {
			t.Fatalf("tampered record code=%d want 3; out=%s", code, out)
		}
		m := decodeTestMap(t, out)
		if memTestBool(t, m, "valid") {
			t.Fatalf("tampered record valid=true: %v", m)
		}
		issues := fmt.Sprint(m["issues"])
		if !strings.Contains(issues, "requirements: file-sha256-mismatch") {
			t.Fatalf("missing sha mismatch issue: %v", m["issues"])
		}
	})

	t.Run("path traversal", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), memFixtureA)
		copyDirForTest(t, filepath.Join(memFixtureHome(), "records", memFixtureA), dir)
		mp := filepath.Join(dir, "manifest.json")
		var manifest map[string]any
		raw, _ := os.ReadFile(mp)
		if err := json.Unmarshal(raw, &manifest); err != nil {
			t.Fatal(err)
		}
		stages := manifest["stages"].(map[string]any)
		req := stages["requirements"].(map[string]any)
		req["file"] = "../requirements.json"
		patched, _ := json.MarshalIndent(manifest, "", "  ")
		if err := os.WriteFile(mp, append(patched, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		code, out, _ := runMemoryCLI(t, "", "validate", dir, "--json")
		if code != 3 {
			t.Fatalf("traversal record code=%d want 3; out=%s", code, out)
		}
		m := decodeTestMap(t, out)
		if !strings.Contains(fmt.Sprint(m["issues"]), "path escapes record directory") {
			t.Fatalf("missing traversal issue: %v", m["issues"])
		}
	})

	t.Run("missing local evidence", func(t *testing.T) {
		emptyHome := t.TempDir()
		code, out, _ := runMemoryCLI(t, emptyHome, "validate", filepath.Join(memFixtureHome(), "records", memFixtureA), "--json")
		if code != 3 {
			t.Fatalf("missing evidence code=%d want 3; out=%s", code, out)
		}
		m := decodeTestMap(t, out)
		if memTestBool(t, m, "valid") {
			t.Fatalf("missing evidence record valid=true: %v", m)
		}
		if m["evidenceBasis"] != "incomplete" {
			t.Fatalf("evidenceBasis=%v want incomplete", m["evidenceBasis"])
		}
		if !strings.Contains(fmt.Sprint(m["evidenceReasons"]), "missing-evidence:") {
			t.Fatalf("missing evidence reasons: %v", m["evidenceReasons"])
		}
	})
}

func TestMemoryValidateAttestationTrustBoundary(t *testing.T) {
	// Build a temp record with a valid-looking attestation but no local blobs.
	emptyHome := t.TempDir()
	lib := t.TempDir()
	recDir := filepath.Join(lib, memFixtureA)
	copyDirForTest(t, filepath.Join(memFixtureHome(), "records", memFixtureA), recDir)
	att := map[string]any{
		"schemaVersion":  1,
		"curator":        "fixture-reviewer",
		"reviewRef":      "fixture-pr",
		"reviewedAt":     "2026-12-26T00:00:00Z",
		"sourceRecordId": memFixtureA,
		"sourceVersion":  "1.22.0-fixture",
		"reviewedSha256": memFixtureSemanticA,
		"notes":          "synthetic review metadata",
	}
	attRaw, _ := json.MarshalIndent(att, "", "  ")
	attRaw = append(attRaw, '\n')
	if err := os.WriteFile(filepath.Join(recDir, "attestation.json"), attRaw, 0o644); err != nil {
		t.Fatal(err)
	}
	mp := filepath.Join(recDir, "manifest.json")
	raw, _ := os.ReadFile(mp)
	var manifest map[string]any
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	manifest["auxiliary"].(map[string]any)["attestation"] = map[string]any{
		"file": "attestation.json", "sha256": memorySHA256Hex(attRaw),
	}
	patched, _ := json.MarshalIndent(manifest, "", "  ")
	if err := os.WriteFile(mp, append(patched, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}

	// Trusted library origin accepts a structurally valid attestation.
	code, out, _ := runMemoryCLI(t, emptyHome, "validate", memFixtureA, "--trusted-library", lib, "--json")
	if code != 0 {
		t.Fatalf("trusted attestation validate code=%d out=%s", code, out)
	}
	m := decodeTestMap(t, out)
	if !memTestBool(t, m, "valid") || m["evidenceBasis"] != "attested" || m["origin"] != "trusted-library" {
		t.Fatalf("trusted attestation result wrong: %v", m)
	}

	// The same bundle as an untrusted --library never becomes attested.
	code, out, _ = runMemoryCLI(t, emptyHome, "validate", memFixtureA, "--library", lib, "--json")
	if code != 3 {
		t.Fatalf("untrusted attestation validate code=%d want 3; out=%s", code, out)
	}
	m = decodeTestMap(t, out)
	if memTestBool(t, m, "valid") || m["evidenceBasis"] != "incomplete" {
		t.Fatalf("untrusted attestation result wrong: %v", m)
	}
	if !strings.Contains(fmt.Sprint(m["evidenceReasons"]), "untrusted-attestation-origin:imported") {
		t.Fatalf("missing untrusted origin reason: %v", m["evidenceReasons"])
	}

	// Wrong semantic hash in attestation is rejected even for trusted origin.
	att["reviewedSha256"] = strings.Repeat("b", 64)
	attRaw, _ = json.MarshalIndent(att, "", "  ")
	attRaw = append(attRaw, '\n')
	if err := os.WriteFile(filepath.Join(recDir, "attestation.json"), attRaw, 0o644); err != nil {
		t.Fatal(err)
	}
	manifest["auxiliary"].(map[string]any)["attestation"] = map[string]any{"file": "attestation.json", "sha256": memorySHA256Hex(attRaw)}
	patched, _ = json.MarshalIndent(manifest, "", "  ")
	if err := os.WriteFile(mp, append(patched, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, _ = runMemoryCLI(t, emptyHome, "validate", memFixtureA, "--trusted-library", lib, "--json")
	if code != 3 {
		t.Fatalf("wrong reviewedSha validate code=%d want 3; out=%s", code, out)
	}
	m = decodeTestMap(t, out)
	if m["evidenceBasis"] != "incomplete" || !strings.Contains(fmt.Sprint(m["evidenceReasons"]), "attestation-reviewed-sha256-mismatch") {
		t.Fatalf("wrong reviewedSha result wrong: %v", m)
	}
}

func TestMemorySearchAndShow(t *testing.T) {
	code, out, _ := runMemoryCLI(t, "", "search", "--text", "ldo", "--json")
	if code != 0 {
		t.Fatalf("search code=%d out=%s", code, out)
	}
	m := decodeTestMap(t, out)
	if m["count"].(float64) != 2 {
		t.Fatalf("search count=%v want 2", m["count"])
	}
	results := sliceAt(t, m, "results")
	if results[0].(map[string]any)["recordStatus"] != "live-verified" || results[0].(map[string]any)["evidenceBasis"] != "locally-replayable" {
		t.Fatalf("search result fields wrong: %v", results[0])
	}

	code, out, _ = runMemoryCLI(t, "", "search", "--tag", "low-noise", "--json")
	if code != 0 {
		t.Fatalf("search tag code=%d out=%s", code, out)
	}
	m = decodeTestMap(t, out)
	if m["count"].(float64) != 1 || sliceAt(t, m, "results")[0].(map[string]any)["memoryId"] != memFixtureB {
		t.Fatalf("tag search result wrong: %s", out)
	}

	code, out, _ = runMemoryCLI(t, "", "search", "--text", "no-such-token", "--json")
	if code != 0 {
		t.Fatalf("no-match search code=%d out=%s", code, out)
	}
	if decodeTestMap(t, out)["count"].(float64) != 0 {
		t.Fatalf("unexpected search result: %s", out)
	}

	code, out, _ = runMemoryCLI(t, "", "search", "--stage", "connectivity", "--status", "live-verified", "--json")
	if code != 0 || decodeTestMap(t, out)["count"].(float64) != 2 {
		t.Fatalf("stage/status search failed: code=%d out=%s", code, out)
	}
	code, _, errOut := runMemoryCLI(t, "", "search", "--stage", "bogus")
	if code == 0 || !strings.Contains(errOut, "invalid --stage") {
		t.Fatalf("invalid stage search code=%d stderr=%q", code, errOut)
	}

	// show unit
	code, out, _ = runMemoryCLI(t, "", "show", memFixtureA, "--unit", "ldo-3v3", "--json")
	if code != 0 {
		t.Fatalf("show unit code=%d out=%s", code, out)
	}
	m = decodeTestMap(t, out)
	if u := mapAt(t, m, "unit"); u["id"] != "ldo-3v3" || u["kind"] != "module" {
		t.Fatalf("show unit wrong: %v", u)
	}
	// show layout-plan hides instance geometry
	code, out, _ = runMemoryCLI(t, "", "show", memFixtureA, "--section", "layout-plan", "--json")
	if code != 0 {
		t.Fatalf("show layout-plan code=%d out=%s", code, out)
	}
	if strings.Contains(string(out), "xUm") || strings.Contains(string(out), `"instance"`) {
		t.Fatalf("show layout-plan leaked instance geometry: %s", out)
	}
	if !strings.Contains(string(out), "con-ldo-adjacent") {
		t.Fatalf("show layout-plan missing constraints: %s", out)
	}
	// whole record default also omits instance
	code, out, _ = runMemoryCLI(t, "", "show", memFixtureA, "--json")
	if code != 0 {
		t.Fatalf("show record code=%d out=%s", code, out)
	}
	if strings.Contains(string(out), "xUm") {
		t.Fatalf("show record leaked instance geometry: %s", out)
	}
	code, _, _ = runMemoryCLI(t, "", "show", memFixtureA, "--unit", "missing")
	if code == 0 {
		t.Fatal("show missing unit should fail")
	}
}

func TestMemoryMatchPositiveAndNegativeCases(t *testing.T) {
	// Labeled cases fixture drives the positive/negative pair checks.
	rawCases, err := os.ReadFile(filepath.Join(memFixtureRoot(), "cases.json"))
	if err != nil {
		t.Fatal(err)
	}
	var caseDoc struct {
		Cases []struct {
			ID           string `json:"id"`
			Requirements string `json:"requirements"`
			Expected     struct {
				NoMatch    bool   `json:"noMatch"`
				TopMemory  string `json:"topMemoryId"`
				TopUnit    string `json:"topUnitId"`
				TopVerdict string `json:"topVerdict"`
			} `json:"expected"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(rawCases, &caseDoc); err != nil {
		t.Fatal(err)
	}
	for _, tc := range caseDoc.Cases {
		t.Run(tc.ID, func(t *testing.T) {
			req := filepath.Join(memFixtureRoot(), tc.Requirements)
			code, out, _ := runMemoryCLI(t, "", "match", "--requirements", req, "--top", "3", "--json")
			if code != 0 {
				t.Fatalf("match code=%d out=%s", code, out)
			}
			m := decodeTestMap(t, out)
			if memTestBool(t, m, "noMatch") != tc.Expected.NoMatch {
				t.Fatalf("noMatch=%v want %v; out=%s", m["noMatch"], tc.Expected.NoMatch, out)
			}
			cards := sliceAt(t, m, "cards")
			if len(cards) == 0 {
				t.Fatalf("expected nearest cards, got none; out=%s", out)
			}
			top := cards[0].(map[string]any)
			if tc.Expected.TopMemory != "" && top["memoryId"] != tc.Expected.TopMemory {
				t.Errorf("top memory=%v want %s", top["memoryId"], tc.Expected.TopMemory)
			}
			if tc.Expected.TopUnit != "" && top["unitId"] != tc.Expected.TopUnit {
				t.Errorf("top unit=%v want %s", top["unitId"], tc.Expected.TopUnit)
			}
			if top["verdict"] != tc.Expected.TopVerdict {
				t.Errorf("top verdict=%v want %s (out=%s)", top["verdict"], tc.Expected.TopVerdict, out)
			}
		})
	}

	// Positive A card: per-stage verdicts and adaptation.
	req := filepath.Join(memFixtureQueries(), "req_ldo_3v3.json")
	code, out, _ := runMemoryCLI(t, "", "match", "--requirements", req, "--top", "3", "--json")
	if code != 0 {
		t.Fatalf("match A code=%d out=%s", code, out)
	}
	m := decodeTestMap(t, out)
	if memTestBool(t, m, "noMatch") {
		t.Fatal("req_ldo_3v3 should match")
	}
	top := sliceAt(t, m, "cards")[0].(map[string]any)
	if top["memoryId"] != memFixtureA || top["unitId"] != "ldo-3v3" || top["verdict"] != "compatible-with-adaptations" {
		t.Fatalf("top card wrong: %v", top)
	}
	verdicts := mapAt(t, top, "verdicts")
	if verdicts["connectivity"] != "compatible" || verdicts["layout-plan"] != "compatible-with-adaptations" {
		t.Fatalf("per-stage verdicts wrong: %v", verdicts)
	}
	if fmt.Sprint(top["adaptations"]) != "[board-size]" {
		t.Fatalf("adaptations=%v", top["adaptations"])
	}
	// B is present as incompatible (not hidden).
	foundIncompatibleB := false
	for _, c := range sliceAt(t, m, "cards") {
		cm := c.(map[string]any)
		if cm["memoryId"] == memFixtureB && cm["verdict"] == "incompatible" {
			foundIncompatibleB = true
		}
	}
	if !foundIncompatibleB {
		t.Fatalf("expected incompatible B candidate: %s", out)
	}

	// Scoped connectivity-only request removes layout adaptation and is compatible.
	code, out, _ = runMemoryCLI(t, "", "match", "--requirements", req, "--stage", "connectivity", "--json")
	if code != 0 {
		t.Fatalf("match scoped code=%d out=%s", code, out)
	}
	top = sliceAt(t, decodeTestMap(t, out), "cards")[0].(map[string]any)
	if top["verdict"] != "compatible" || fmt.Sprint(top["scope"]) != "[connectivity]" {
		t.Fatalf("scoped card wrong: %v", top)
	}
	if _, has := top["adaptations"]; has {
		t.Fatalf("layout adaptation leaked into connectivity-only scope: %v", top["adaptations"])
	}

	// Unknown cases: missing facts and unrelated 5V must not match.
	for _, name := range []string{"req_unrelated_5v.json", "req_missing_facts.json"} {
		reqPath := filepath.Join(memFixtureQueries(), name)
		code, out, _ = runMemoryCLI(t, "", "match", "--requirements", reqPath, "--exit-code", "--json")
		if code != 2 {
			t.Fatalf("%s --exit-code=%d want 2; out=%s", name, code, out)
		}
		if !memTestBool(t, decodeTestMap(t, out), "noMatch") {
			t.Fatalf("%s noMatch=false", name)
		}
	}

	// --facts override for a requirements document without targetFacts.
	code, out, _ = runMemoryCLI(t, "", "match",
		"--requirements", filepath.Join(memFixtureQueries(), "req_ldo_3v3_no_facts.json"),
		"--facts", filepath.Join(memFixtureQueries(), "facts_ldo_3v3.json"),
		"--unit-kind", "module", "--json")
	if code != 0 {
		t.Fatalf("match facts override code=%d out=%s", code, out)
	}
	m = decodeTestMap(t, out)
	if memTestBool(t, m, "noMatch") || sliceAt(t, m, "cards")[0].(map[string]any)["memoryId"] != memFixtureA {
		t.Fatalf("facts override result wrong: %s", out)
	}

	// --require-replayable with an empty evidence store skips both records.
	emptyHome := t.TempDir()
	code, out, _ = runMemoryCLI(t, emptyHome, "match", "--requirements", req, "--require-replayable", "--json")
	if code != 0 {
		t.Fatalf("require replayable code=%d out=%s", code, out)
	}
	m = decodeTestMap(t, out)
	if !memTestBool(t, m, "noMatch") || len(sliceAt(t, m, "cards")) != 0 {
		t.Fatalf("empty evidence store should yield no cards: %s", out)
	}

	// --unit-kind decision returns no cards in this module-only fixture.
	code, out, _ = runMemoryCLI(t, "", "match", "--requirements", req, "--unit-kind", "decision", "--json")
	if code != 0 || !memTestBool(t, decodeTestMap(t, out), "noMatch") {
		t.Fatalf("decision kind match failed: code=%d out=%s", code, out)
	}
	// Invalid unit kind.
	code, _, errOut := runMemoryCLI(t, "", "match", "--requirements", req, "--unit-kind", "bad")
	if code == 0 || !strings.Contains(errOut, "invalid --unit-kind") {
		t.Fatalf("invalid unit kind code=%d stderr=%q", code, errOut)
	}
}

func TestMemoryReusePlan(t *testing.T) {
	outFile := filepath.Join(t.TempDir(), "reuse.json")
	req := filepath.Join(memFixtureQueries(), "req_ldo_3v3.json")
	bindings := filepath.Join(memFixtureQueries(), "bindings_ldo.json")
	code, out, _ := runMemoryCLI(t, "", "reuse-plan",
		"--memory", memFixtureA, "--unit", "ldo-3v3", "--requirements", req,
		"--bindings", bindings, "--out", outFile, "--json")
	if code != 0 {
		t.Fatalf("reuse-plan code=%d out=%s", code, out)
	}
	fileRaw, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(fileRaw, []byte("xUm")) || bytes.Contains(fileRaw, []byte("yUm")) || bytes.Contains(fileRaw, []byte("placements")) {
		t.Fatalf("reuse plan leaked instance geometry: %s", fileRaw)
	}
	plan := decodeTestMap(t, fileRaw)
	if plan["memoryId"] != memFixtureA || plan["memoryContentSha256"] != memFixtureSemanticA {
		t.Fatalf("plan identity wrong: %v", plan)
	}
	if plan["recordStatus"] != "live-verified" || plan["evidenceBasis"] != "locally-replayable" {
		t.Fatalf("plan evidence fields wrong: %v", plan)
	}
	if len(memTestStr(t, plan, "targetContextSha256")) != 64 {
		t.Fatalf("targetContextSha256 invalid: %v", plan["targetContextSha256"])
	}
	units := sliceAt(t, plan, "units")
	if len(units) != 1 {
		t.Fatalf("units len=%d", len(units))
	}
	up := units[0].(map[string]any)
	if up["unitId"] != "ldo-3v3" || up["overall"] != "compatible-with-adaptations" {
		t.Fatalf("unit plan wrong: %v", up)
	}
	if fmt.Sprint(up["scope"]) != "[connectivity layout-plan]" {
		t.Fatalf("scope=%v", up["scope"])
	}
	verdicts := mapAt(t, up, "verdicts")
	if verdicts["connectivity"] != "compatible" || verdicts["layout-plan"] != "compatible-with-adaptations" {
		t.Fatalf("verdicts=%v", verdicts)
	}
	bind := mapAt(t, up, "bindings")
	if mapAt(t, bind, "components")["ldo"] != "u-ldo" || mapAt(t, bind, "nets")["pwr:3v3"] != "3V3" {
		t.Fatalf("bindings=%v", bind)
	}
	stageInputs := mapAt(t, up, "stageInputs")
	if mapAt(t, stageInputs, "connectivity")["mode"] != "instantiate-then-diff" ||
		mapAt(t, stageInputs, "layout-plan")["mode"] != "constraints-only" ||
		mapAt(t, stageInputs, "routing")["mode"] != "guidance-only" ||
		mapAt(t, stageInputs, "readback-diff")["mode"] != "not-reused" {
		t.Fatalf("stageInputs=%v", stageInputs)
	}
	if !strings.Contains(fmt.Sprint(up["requiredChecks"]), "sch design-diff") || !strings.Contains(fmt.Sprint(up["ignoredInstancePaths"]), "layout-plan.pcb.instance") {
		t.Fatalf("plan checks/ignored paths wrong: %v", up)
	}
	if !strings.Contains(fmt.Sprint(up["adaptations"]), "board-size") || !strings.Contains(fmt.Sprint(up["guidance"]), "目标 3.3V 电流需求") {
		t.Fatalf("plan adaptations/guidance wrong: %v", up)
	}

	// Connectivity-only scope removes layout adaptation and is overall compatible.
	out2 := filepath.Join(t.TempDir(), "reuse2.json")
	code, _, _ = runMemoryCLI(t, "", "reuse-plan",
		"--memory", memFixtureA, "--unit", "ldo-3v3", "--requirements", req,
		"--bindings", bindings, "--stage", "connectivity", "--out", out2, "--json")
	if code != 0 {
		t.Fatalf("scoped reuse-plan code=%d", code)
	}
	raw2, _ := os.ReadFile(out2)
	plan2 := decodeTestMap(t, raw2)
	up2 := sliceAt(t, plan2, "units")[0].(map[string]any)
	if up2["overall"] != "compatible" || fmt.Sprint(up2["scope"]) != "[connectivity]" {
		t.Fatalf("scoped plan wrong: %v", up2)
	}
	if _, has := mapAt(t, up2, "verdicts")["layout-plan"]; has {
		t.Fatalf("layout-plan leaked into scoped verdicts: %v", up2["verdicts"])
	}

	// Missing bindings produce unknown and fail-closed, not compatible.
	out3 := filepath.Join(t.TempDir(), "reuse3.json")
	code, _, _ = runMemoryCLI(t, "", "reuse-plan",
		"--memory", memFixtureA, "--unit", "ldo-3v3", "--requirements", req,
		"--bindings", filepath.Join(memFixtureQueries(), "bindings_ldo_missing.json"),
		"--out", out3, "--json")
	if code != 0 {
		t.Fatalf("missing bindings plan should still write file, code=%d", code)
	}
	raw3, _ := os.ReadFile(out3)
	up3 := sliceAt(t, decodeTestMap(t, raw3), "units")[0].(map[string]any)
	if up3["overall"] != "unknown" {
		t.Fatalf("missing bindings overall=%v want unknown", up3["overall"])
	}
	if !strings.Contains(fmt.Sprint(up3["verdictReasons"]), "binding-unbound") {
		t.Fatalf("missing bindings reasons: %v", up3["verdictReasons"])
	}

	// Wrong-target requirements yield incompatible plan.
	out4 := filepath.Join(t.TempDir(), "reuse4.json")
	code, _, _ = runMemoryCLI(t, "", "reuse-plan",
		"--memory", memFixtureA, "--unit", "ldo-3v3",
		"--requirements", filepath.Join(memFixtureQueries(), "req_unrelated_5v.json"),
		"--out", out4, "--json")
	if code != 0 {
		t.Fatalf("incompatible plan code=%d", code)
	}
	raw4, _ := os.ReadFile(out4)
	up4 := sliceAt(t, decodeTestMap(t, raw4), "units")[0].(map[string]any)
	if up4["overall"] != "incompatible" {
		t.Fatalf("unrelated target overall=%v want incompatible", up4["overall"])
	}

	// Record with exactly one unit can omit --unit.
	out5 := filepath.Join(t.TempDir(), "reuse5.json")
	code, _, _ = runMemoryCLI(t, "", "reuse-plan",
		"--memory", memFixtureA, "--requirements", filepath.Join(memFixtureQueries(), "req_lownoise.json"),
		"--out", out5)
	if code != 0 {
		t.Fatalf("single-unit implicit selection code=%d", code)
	}
	// Unknown unit and missing --out are usage errors.
	code, _, _ = runMemoryCLI(t, "", "reuse-plan", "--memory", memFixtureA, "--unit", "nope", "--requirements", req, "--out", out5)
	if code == 0 {
		t.Fatal("unknown unit should fail")
	}
	code, _, _ = runMemoryCLI(t, "", "reuse-plan", "--memory", memFixtureA, "--requirements", req)
	if code == 0 {
		t.Fatal("missing --out should fail")
	}
}

func copyFileForTest(t *testing.T, src, dst string) {
	t.Helper()
	raw, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestMemoryCaptureSealClosedLoop(t *testing.T) {
	home := t.TempDir()
	capDir := filepath.Join(t.TempDir(), "capture")
	code, out, errOut := runMemoryCLI(t, home, "capture", "init", "--out", capDir, "--title", "PoC sealed LDO", "--json")
	if code != 0 {
		t.Fatalf("capture init code=%d out=%s err=%s", code, out, errOut)
	}
	// Fill notes from the synthetic fixture record.
	fixtureRec := filepath.Join(memFixtureHome(), "records", memFixtureA)
	for _, name := range memoryCaptureNotesOrder {
		copyFileForTest(t, filepath.Join(fixtureRec, name+".json"), filepath.Join(capDir, "notes", name+".json"))
	}
	// Register realistic tool outputs for every fixture proof id. This also
	// exercises summary extraction and role-map normalization for connectivity.
	evRaw, err := os.ReadFile(filepath.Join(fixtureRec, "evidence.json"))
	if err != nil {
		t.Fatal(err)
	}
	var evDoc struct {
		Proofs []struct {
			ID   string `json:"id"`
			Kind string `json:"kind"`
		} `json:"proofs"`
	}
	if err := json.Unmarshal(evRaw, &evDoc); err != nil {
		t.Fatal(err)
	}
	connRaw, err := os.ReadFile(filepath.Join(fixtureRec, "connectivity.json"))
	if err != nil {
		t.Fatal(err)
	}
	roleMapPath := filepath.Join(t.TempDir(), "role-map.json")
	if err := os.WriteFile(roleMapPath, []byte(`{
	  "schemaVersion": 1,
	  "components": {"ldo": "ldo", "cin": "cin", "cout": "cout"},
	  "nets": {"pwr:3v3": "pwr:3v3", "pwr:gnd": "pwr:gnd", "sig:vin": "sig:vin"}
	}`), 0o644); err != nil {
		t.Fatal(err)
	}
	rawByKind := map[string][]byte{
		"save":                  []byte(`{"saved":true}`),
		"reload":                []byte(`{"completed":true}`),
		"readback":              []byte(`{"identity":"fixture","sha256":"2222222222222222222222222222222222222222222222222222222222222222"}`),
		"diff":                  []byte(`{"matched":true,"coverage":{"identity":true,"pinNet":true},"mismatches":[]}`),
		"drc":                   []byte(`{"passed":true,"findings":0}`),
		"connectivity-check":    []byte(`{"passed":true}`),
		"layout-check":          []byte(`{"status":"pass","findings":[]}`),
		"route-readback":        []byte(`{"matched":true,"perNet":[{"slot":"pwr:3v3","connected":true}]}`),
		"write-reconcile":       []byte(`{"matched":true}`),
		"visual-check":          []byte(`{"status":"pass"}`),
		"plan":                  []byte(`{"components":3}`),
		"brief":                 []byte(`{"brief":"synthetic"}`),
		"lib-readback":          []byte(`{"part":"AMS1117-3.3","libraryUuid":"fixture-lib","deviceUuid":"fixture-dev","lcsc":"C6186","package":"SOT-223","pins":[{"number":"1"},{"number":"2"},{"number":"3"}]}`),
		"connectivity-readback": connRaw,
	}
	rawDir := t.TempDir()
	for _, p := range evDoc.Proofs {
		raw := rawByKind[p.Kind]
		if len(raw) == 0 {
			raw = []byte(`{"status":"pass"}`)
		}
		rawPath := filepath.Join(rawDir, strings.ReplaceAll(p.ID, ":", "_")+".json")
		if err := os.WriteFile(rawPath, raw, 0o644); err != nil {
			t.Fatal(err)
		}
		addArgs := []string{"capture", "add", "--capture", capDir, "--kind", p.Kind, "--file", rawPath,
			"--id", p.ID, "--result", "pass", "--tool-version", "easyedaCli=fixture-poc", "--json"}
		if p.Kind == "connectivity-readback" {
			addArgs = append(addArgs, "--role-map", roleMapPath)
		}
		code, out, _ = runMemoryCLI(t, home, addArgs...)
		if code != 0 {
			t.Fatalf("capture add %s code=%d out=%s", p.ID, code, out)
		}
		src := mapAt(t, decodeTestMap(t, out), "source")
		if src["summaryFile"] == "" || src["roleMapSha256"] == "" && p.Kind == "connectivity-readback" {
			t.Fatalf("capture add %s missing summary/role-map metadata: %v", p.ID, src)
		}
		sum := mapAt(t, src, "summary")
		switch p.Kind {
		case "save":
			if sum["saved"] != true {
				t.Fatalf("save summary wrong: %v", sum)
			}
		case "diff":
			if sum["matched"] != true {
				t.Fatalf("diff summary wrong: %v", sum)
			}
		case "drc":
			if sum["passed"] != true {
				t.Fatalf("drc summary wrong: %v", sum)
			}
		case "connectivity-readback":
			if sum["mapped"] != true || sum["componentCount"].(float64) != 3 || sum["netCount"].(float64) != 3 {
				t.Fatalf("connectivity mapping summary wrong: %v", sum)
			}
			machineRaw, err := os.ReadFile(filepath.Join(capDir, "machine", strings.ReplaceAll(p.ID, ":", "_")+".json"))
			if err != nil {
				t.Fatalf("connectivity machine file missing: %v", err)
			}
			if !strings.Contains(string(machineRaw), `"normalized"`) || strings.Contains(string(machineRaw), "xUm") {
				t.Fatalf("connectivity machine file missing normalized role view or leaked geometry: %s", machineRaw)
			}
		}
	}
	code, out, errOut = runMemoryCLI(t, home, "seal", "--from", capDir, "--json")
	if code != 0 {
		t.Fatalf("seal code=%d out=%s err=%s", code, out, errOut)
	}
	sealed := decodeTestMap(t, out)
	newID := memTestStr(t, sealed, "id")
	if !strings.HasPrefix(newID, "dm_") || sealed["recordStatus"] != "live-verified" || sealed["evidenceBasis"] != "locally-replayable" {
		t.Fatalf("seal result wrong: %v", sealed)
	}
	// New record validates and is locally replayable in the temp home.
	code, out, _ = runMemoryCLI(t, home, "validate", newID, "--json")
	if code != 0 {
		t.Fatalf("validate sealed code=%d out=%s", code, out)
	}
	vm := decodeTestMap(t, out)
	if !memTestBool(t, vm, "valid") || vm["evidenceBasis"] != "locally-replayable" || vm["recordStatus"] != "live-verified" {
		t.Fatalf("validated sealed record wrong: %v", vm)
	}
	// Sealed record works with match and reuse-plan without --library.
	code, out, _ = runMemoryCLI(t, home, "match", "--requirements", filepath.Join(memFixtureQueries(), "req_ldo_3v3.json"), "--json")
	if code != 0 {
		t.Fatalf("match sealed code=%d out=%s", code, out)
	}
	mm := decodeTestMap(t, out)
	if memTestBool(t, mm, "noMatch") {
		t.Fatalf("sealed record should match: %s", out)
	}
	top := sliceAt(t, mm, "cards")[0].(map[string]any)
	if top["memoryId"] != newID || top["unitId"] != "ldo-3v3" || top["verdict"] != "compatible-with-adaptations" {
		t.Fatalf("sealed match card wrong: %v", top)
	}
	planPath := filepath.Join(t.TempDir(), "reuse.json")
	code, _, errOut = runMemoryCLI(t, home, "reuse-plan", "--memory", newID, "--unit", "ldo-3v3",
		"--requirements", filepath.Join(memFixtureQueries(), "req_ldo_3v3.json"),
		"--bindings", filepath.Join(memFixtureQueries(), "bindings_ldo.json"),
		"--out", planPath, "--json")
	if code != 0 {
		t.Fatalf("reuse-plan sealed code=%d err=%s", code, errOut)
	}
	plan := decodeTestMap(t, readTestFile(t, planPath))
	up := sliceAt(t, plan, "units")[0].(map[string]any)
	if up["overall"] != "compatible-with-adaptations" {
		t.Fatalf("sealed plan overall=%v", up["overall"])
	}
	// Idempotent seal to the same target returns existing record.
	code, out, _ = runMemoryCLI(t, home, "seal", "--from", capDir, "--json")
	if code != 0 || decodeTestMap(t, out)["idempotent"] != true {
		t.Fatalf("idempotent seal code=%d out=%s", code, out)
	}
	// Sealing again with an explicit different existing target conflicts.
	otherDir := t.TempDir()
	// not a record -> conflict target check
	code, _, _ = runMemoryCLI(t, home, "seal", "--from", capDir, "--out", otherDir)
	if code == 0 {
		t.Fatal("seal into an existing non-empty target directory should fail")
	}
}

func readTestFile(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestMemoryCaptureInitAddErrorsAndPartialSeal(t *testing.T) {
	home := t.TempDir()
	nonEmpty := t.TempDir()
	if err := os.WriteFile(filepath.Join(nonEmpty, "x.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := runMemoryCLI(t, home, "capture", "init", "--out", nonEmpty); code == 0 {
		t.Fatal("capture init accepted non-empty directory")
	}
	capDir := filepath.Join(t.TempDir(), "cap")
	if code, out, _ := runMemoryCLI(t, home, "capture", "init", "--out", capDir); code != 0 {
		t.Fatalf("capture init failed: %s", out)
	}
	rawFile := filepath.Join(t.TempDir(), "brief.json")
	if err := os.WriteFile(rawFile, []byte(`{"brief":"synthetic"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := runMemoryCLI(t, home, "capture", "add", "--capture", capDir, "--kind", "nope", "--file", rawFile); code == 0 {
		t.Fatal("invalid kind accepted")
	}
	code, out, _ := runMemoryCLI(t, home, "capture", "add", "--capture", capDir, "--kind", "brief", "--file", rawFile, "--json")
	if code != 0 {
		t.Fatalf("capture add failed: code=%d out=%s", code, out)
	}
	addRes := decodeTestMap(t, out)
	src := mapAt(t, addRes, "source")
	if src["id"] != "ev:brief-001" || src["kind"] != "brief" {
		t.Fatalf("auto proof id/kind wrong: %v", src)
	}
	if code, _, _ := runMemoryCLI(t, home, "capture", "add", "--capture", capDir, "--kind", "brief", "--file", rawFile, "--id", "ev:brief-001"); code == 0 {
		t.Fatal("duplicate proof id accepted")
	}
	// Copy only valid units/reuse; stages and other aux stay templates so the
	// record is incomplete and remove connectivity note so its stage is missing.
	for _, name := range []string{"units", "reuse"} {
		copyFileForTest(t, filepath.Join(memFixtureHome(), "records", memFixtureA, name+".json"), filepath.Join(capDir, "notes", name+".json"))
	}
	if err := os.Remove(filepath.Join(capDir, "notes", "connectivity.json")); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := runMemoryCLI(t, home, "seal", "--from", capDir); code == 0 {
		t.Fatal("seal without --allow-partial accepted incomplete stages")
	}
	code, out, errOut := runMemoryCLI(t, home, "seal", "--from", capDir, "--allow-partial", "--json")
	if code != 0 {
		t.Fatalf("partial seal failed: code=%d out=%s err=%s", code, out, errOut)
	}
	res := decodeTestMap(t, out)
	if res["recordStatus"] != "incomplete" || res["evidenceBasis"] != "locally-replayable" {
		t.Fatalf("partial seal result wrong: %v", res)
	}
	pid := memTestStr(t, res, "id")
	code, out, _ = runMemoryCLI(t, home, "validate", pid, "--json")
	if code != 0 {
		t.Fatalf("partial record validate code=%d out=%s", code, out)
	}
	vm := decodeTestMap(t, out)
	if vm["recordStatus"] != "incomplete" || !memTestBool(t, vm, "valid") {
		t.Fatalf("partial validate wrong: %v", vm)
	}
}

func TestMemoryOutcomeAuditAndUsageLedgers(t *testing.T) {
	home := t.TempDir()
	// Evidence is needed for --library fixture records to validate.
	copyDirForTest(t, filepath.Join(memFixtureHome(), "evidence"), filepath.Join(home, "evidence"))
	lib := filepath.Join(memFixtureHome(), "records")
	// Build an incompatible plan for attribution suggestions.
	planBad := filepath.Join(t.TempDir(), "plan-bad.json")
	code, _, errOut := runMemoryCLI(t, home, "reuse-plan", "--library", lib,
		"--memory", memFixtureA, "--unit", "ldo-3v3",
		"--requirements", filepath.Join(memFixtureQueries(), "req_unrelated_5v.json"),
		"--out", planBad, "--json")
	if code != 0 {
		t.Fatalf("build bad plan code=%d err=%s", code, errOut)
	}
	// Failed outcome without --attribution: suggestion from incompatible plan.
	evidenceFile := filepath.Join(t.TempDir(), "note.txt")
	if err := os.WriteFile(evidenceFile, []byte("synthetic evidence"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, _ := runMemoryCLI(t, home, "outcome", "record", "--reuse", planBad, "--result", "failed",
		"--stage", "connectivity", "--failure-class", "compatibility", "--evidence", evidenceFile, "--json")
	if code != 0 {
		t.Fatalf("outcome record code=%d out=%s", code, out)
	}
	first := decodeTestMap(t, out)
	if first["kind"] != "outcome" || first["result"] != "failed" || first["recordId"] != memFixtureA {
		t.Fatalf("outcome line wrong: %v", first)
	}
	if first["suggestedAttribution"] != "target-mismatch" || first["attribution"] != "target-mismatch" || first["attributionSource"] != "auto-confirmed" {
		t.Fatalf("auto attribution wrong: %v", first)
	}
	if !strings.HasPrefix(fmt.Sprint(first["evidenceRefs"]), "[sha256:") {
		t.Fatalf("evidence hash reference missing: %v", first["evidenceRefs"])
	}
	firstID := memTestStr(t, first, "id")

	// Explicit confirmed/overridden attribution.
	code, out, _ = runMemoryCLI(t, home, "outcome", "record", "--reuse", planBad, "--result", "failed",
		"--stage", "layout-plan", "--attribution", "record-defect", "--json")
	if code != 0 {
		t.Fatalf("outcome override code=%d out=%s", code, out)
	}
	over := decodeTestMap(t, out)
	if over["attribution"] != "record-defect" || over["attributionSource"] != "overridden" || over["suggestedAttribution"] != "target-mismatch" {
		t.Fatalf("override attribution wrong: %v", over)
	}

	// Build a compatible plan for a success outcome.
	planGood := filepath.Join(t.TempDir(), "plan-good.json")
	code, _, _ = runMemoryCLI(t, home, "reuse-plan", "--library", lib,
		"--memory", memFixtureA, "--unit", "ldo-3v3",
		"--requirements", filepath.Join(memFixtureQueries(), "req_ldo_3v3.json"),
		"--bindings", filepath.Join(memFixtureQueries(), "bindings_ldo.json"),
		"--out", planGood, "--json")
	if code != 0 {
		t.Fatalf("build good plan code=%d", code)
	}
	code, out, _ = runMemoryCLI(t, home, "outcome", "record", "--reuse", planGood, "--result", "success",
		"--stage", "readback-diff", "--json")
	if code != 0 {
		t.Fatalf("success outcome code=%d out=%s", code, out)
	}
	succ := decodeTestMap(t, out)
	if succ["result"] != "success" || succ["attributionSource"] != nil && succ["attributionSource"] != "" {
		t.Fatalf("success outcome wrong: %v", succ)
	}
	if _, has := succ["suggestedAttribution"]; has {
		t.Fatalf("success outcome should not carry suggestedAttribution: %v", succ)
	}

	// Audit correction appends a line, preserving the original.
	code, out, _ = runMemoryCLI(t, home, "outcome", "audit", "--outcome", firstID,
		"--attribution", "record-defect", "--note", "independent review", "--json")
	if code != 0 {
		t.Fatalf("outcome audit code=%d out=%s", code, out)
	}
	corr := decodeTestMap(t, out)
	if corr["kind"] != "correction" || corr["corrects"] != firstID || corr["attribution"] != "record-defect" {
		t.Fatalf("correction line wrong: %v", corr)
	}
	rawLedger, err := os.ReadFile(filepath.Join(home, "ledger", "outcomes.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(rawLedger)), "\n")
	if len(lines) != 4 {
		t.Fatalf("outcome ledger lines=%d want 4:\n%s", len(lines), rawLedger)
	}
	// The original line is still present and unchanged.
	if !strings.Contains(lines[0], firstID) || !strings.Contains(lines[0], `"attribution":"target-mismatch"`) {
		t.Fatalf("original outcome line changed: %s", lines[0])
	}
	if !strings.Contains(lines[3], `"kind":"correction"`) || !strings.Contains(lines[3], firstID) {
		t.Fatalf("last line is not correction: %s", lines[3])
	}
	// Audit of unknown outcome fails.
	if code, _, _ := runMemoryCLI(t, home, "outcome", "audit", "--outcome", "out_missing", "--attribution", "record-defect"); code == 0 {
		t.Fatal("audit unknown outcome should fail")
	}
	// Invalid attribution/result/stage are rejected.
	if code, _, _ := runMemoryCLI(t, home, "outcome", "record", "--reuse", planBad, "--result", "failed", "--stage", "routing", "--attribution", "magic"); code == 0 {
		t.Fatal("invalid attribution accepted")
	}
	if code, _, _ := runMemoryCLI(t, home, "outcome", "record", "--reuse", planBad, "--result", "weird", "--stage", "routing"); code == 0 {
		t.Fatal("invalid result accepted")
	}

	// Usage ledger explicit events.
	code, out, _ = runMemoryCLI(t, home, "usage", "record", "--event", "ignored",
		"--memory", memFixtureA, "--unit", "ldo-3v3", "--note", "needs low noise", "--json")
	if code != 0 {
		t.Fatalf("usage ignored code=%d out=%s", code, out)
	}
	use := decodeTestMap(t, out)
	if use["kind"] != "usage" || use["event"] != "ignored" || use["memoryId"] != memFixtureA || use["unitId"] != "ldo-3v3" {
		t.Fatalf("usage line wrong: %v", use)
	}
	code, out, _ = runMemoryCLI(t, home, "usage", "record", "--event", "guidance-used",
		"--memory", memFixtureA, "--unit", "ldo-3v3", "--reuse", planGood, "--json")
	if code != 0 {
		t.Fatalf("usage guidance code=%d out=%s", code, out)
	}
	use2 := decodeTestMap(t, out)
	if use2["event"] != "guidance-used" || use2["reusePlanSha256"] == "" {
		t.Fatalf("usage guidance line wrong: %v", use2)
	}
	usageRaw, err := os.ReadFile(filepath.Join(home, "ledger", "usage.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	usageLines := strings.Split(strings.TrimSpace(string(usageRaw)), "\n")
	eventCounts := map[string]int{}
	for _, line := range usageLines {
		var ev map[string]any
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("usage ledger line invalid: %v: %s", err, line)
		}
		eventCounts[fmt.Sprint(ev["event"])]++
	}
	if len(usageLines) != 7 || eventCounts["candidate-adopted"] != 2 || eventCounts["outcome-recorded"] != 3 ||
		eventCounts["ignored"] != 1 || eventCounts["guidance-used"] != 1 {
		t.Fatalf("usage ledger events wrong: count=%d events=%v\n%s", len(usageLines), eventCounts, usageRaw)
	}
	if code, _, _ := runMemoryCLI(t, home, "usage", "record", "--event", "bogus", "--memory", memFixtureA, "--unit", "ldo-3v3"); code == 0 {
		t.Fatal("invalid usage event accepted")
	}
}

func TestMemoryCaptureSummaryExtractionAndRoleMap(t *testing.T) {
	home := t.TempDir()
	capDir := filepath.Join(t.TempDir(), "cap")
	if code, out, _ := runMemoryCLI(t, home, "capture", "init", "--out", capDir, "--title", "summary test", "--json"); code != 0 {
		t.Fatalf("init failed: %s", out)
	}
	writeRaw := func(name, body string) string {
		p := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	add := func(kind, body string, extra ...string) (int, map[string]any, []byte, string) {
		raw := writeRaw(kind+".json", body)
		args := append([]string{"capture", "add", "--capture", capDir, "--kind", kind, "--file", raw, "--json"}, extra...)
		code, out, errOut := runMemoryCLI(t, home, args...)
		if code != 0 {
			return code, nil, out, errOut
		}
		m := decodeTestMap(t, out)
		return code, mapAt(t, m, "source"), out, errOut
	}

	// Fail-closed key gates and summaries.
	code, src, _, _ := add("save", `{"saved":false}`)
	if code != 0 || src["result"] != "incomplete" {
		t.Fatalf("save saved:false should be incomplete: %v", src)
	}
	if src["summary"].(map[string]any)["saved"] != false {
		t.Fatalf("save summary saved=false missing: %v", src["summary"])
	}
	code, src, _, _ = add("save", `{"saved":"yes"}`)
	if code != 0 || src["result"] != "incomplete" || src["summary"].(map[string]any)["savedValid"] != false {
		t.Fatalf("save non-bool should be incomplete/invalid: %v", src)
	}
	code, src, _, _ = add("save", `{"saved":true}`)
	if code != 0 || src["result"] != "pass" || src["summary"].(map[string]any)["saved"] != true {
		t.Fatalf("save true wrong: %v", src)
	}
	code, src, _, _ = add("reload", `{"completed":false}`, "--id", "ev:reload-bad")
	if code != 0 || src["result"] != "incomplete" {
		t.Fatalf("reload false should be incomplete: %v", src)
	}
	code, src, _, _ = add("diff", `{"matched":false,"mismatches":["a"],"coverage":{"identity":true}}`, "--id", "ev:diff-bad")
	if code != 0 || src["result"] != "fail" || src["summary"].(map[string]any)["mismatchCount"].(float64) != 1 {
		t.Fatalf("diff false should be fail with summary: %v", src)
	}
	code, src, _, _ = add("drc", `{"status":"failed","findings":3}`, "--id", "ev:drc-bad")
	if code != 0 || src["result"] != "fail" || src["summary"].(map[string]any)["findingCount"].(float64) != 3 {
		t.Fatalf("drc failed should be fail with count: %v", src)
	}
	code, src, _, _ = add("lib-readback", `{"part":"AMS1117-3.3","libraryUuid":"lib-1","deviceUuid":"dev-1","lcsc":"C6186","package":"SOT-223","pins":[{"number":"1"},{"number":"2"},{"number":"3"}]}`, "--id", "ev:lib-ok")
	if code != 0 {
		t.Fatalf("lib-readback add failed: %v", src)
	}
	sum := src["summary"].(map[string]any)
	if sum["part"] != "AMS1117-3.3" || sum["package"] != "SOT-223" || sum["pinCount"].(float64) != 3 {
		t.Fatalf("lib-readback summary wrong: %v", sum)
	}
	// Non-JSON output keeps the original and marks json=false.
	rawText := writeRaw("brief.txt", "plain text brief")
	code, out, _ := runMemoryCLI(t, home, "capture", "add", "--capture", capDir, "--kind", "brief", "--file", rawText, "--id", "ev:brief-text", "--json")
	if code != 0 {
		t.Fatalf("text brief add failed: %s", out)
	}
	textSrc := mapAt(t, decodeTestMap(t, out), "source")
	if textSrc["summary"].(map[string]any)["json"] != false {
		t.Fatalf("non-JSON summary should mark json=false: %v", textSrc["summary"])
	}

	// Connectivity mapping fails closed without a role map or with unmapped ids.
	connRaw := filepath.Join(memFixtureHome(), "records", memFixtureA, "connectivity.json")
	code, _, _, _ = add("connectivity-readback", readTestFileString(t, connRaw), "--id", "ev:conn-nomap")
	if code == 0 {
		t.Fatal("connectivity-readback without role-map should fail")
	}
	badMap := writeRaw("role-bad.json", `{"schemaVersion":1,"components":{"ldo":"ldo"},"nets":{"pwr:3v3":"pwr:3v3","pwr:gnd":"pwr:gnd","sig:vin":"sig:vin"}}`)
	code, _, _, _ = add("connectivity-readback", readTestFileString(t, connRaw), "--id", "ev:conn-badmap", "--role-map", badMap)
	if code == 0 {
		t.Fatal("unmapped connectivity components should fail")
	}
	badMapJSON := writeRaw("role-bad.json", `{not json`)
	if code, _, _, _ := add("drc", `{"passed":true}`, "--id", "ev:drc-rolemap", "--role-map", badMapJSON); code == 0 {
		t.Fatal("invalid role-map JSON should fail")
	}
	goodMap := writeRaw("role-good.json", `{
	  "schemaVersion": 1,
	  "components": {"ldo": "ldo", "cin": "cin", "cout": "cout"},
	  "nets": {"pwr:3v3": "pwr:3v3", "pwr:gnd": "pwr:gnd", "sig:vin": "sig:vin"}
	}`)
	code, src, _, _ = add("connectivity-readback", readTestFileString(t, connRaw), "--id", "ev:conn-ok", "--role-map", goodMap)
	if code != 0 {
		t.Fatalf("valid connectivity mapping failed: %v", src)
	}
	if src["result"] != "pass" || src["roleMapSha256"] == "" {
		t.Fatalf("connectivity source missing pass/roleMapSha256: %v", src)
	}
	csum := src["summary"].(map[string]any)
	if csum["mapped"] != true || csum["componentCount"].(float64) != 3 || csum["netCount"].(float64) != 3 || csum["pinNetCount"].(float64) != 7 {
		t.Fatalf("connectivity summary wrong: %v", csum)
	}
	if fmt.Sprint(csum["componentRoles"]) != "[cin cout ldo]" {
		t.Fatalf("mapped component roles wrong: %v", csum["componentRoles"])
	}
	// Captured connectivity machine file contains normalized role/slot view and
	// no geometry fields.
	machinePath := filepath.Join(capDir, filepath.FromSlash(src["summaryFile"].(string)))
	machineRaw, err := os.ReadFile(machinePath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(machineRaw), `"normalized"`) || strings.Contains(string(machineRaw), "primitiveId") {
		t.Fatalf("machine summary missing normalized role view: %s", machineRaw)
	}
	// Failed mapping did not append sources.
	capDoc, err := memoryReadCapture(capDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range capDoc.Sources {
		if s.ID == "ev:conn-nomap" || s.ID == "ev:conn-badmap" || s.ID == "ev:drc-rolemap" {
			t.Fatalf("failed capture add still appended source %s", s.ID)
		}
	}
}

func readTestFileString(t *testing.T, path string) string {
	t.Helper()
	return string(readTestFile(t, path))
}

func TestMemoryAutoUsageEvents(t *testing.T) {
	home := t.TempDir()
	copyDirForTest(t, filepath.Join(memFixtureHome(), "evidence"), filepath.Join(home, "evidence"))
	copyDirForTest(t, filepath.Join(memFixtureHome(), "records"), filepath.Join(home, "records"))
	reqGood := filepath.Join(memFixtureQueries(), "req_ldo_3v3.json")
	reqBad := filepath.Join(memFixtureQueries(), "req_unrelated_5v.json")
	if code, out, _ := runMemoryCLI(t, home, "match", "--requirements", reqGood, "--json"); code != 0 {
		t.Fatalf("match good failed: %s", out)
	}
	if code, out, _ := runMemoryCLI(t, home, "match", "--requirements", reqBad, "--json"); code != 0 {
		t.Fatalf("match bad failed: %s", out)
	}
	outPlan := filepath.Join(t.TempDir(), "plan.json")
	if code, out, _ := runMemoryCLI(t, home, "reuse-plan", "--memory", memFixtureA, "--unit", "ldo-3v3",
		"--requirements", reqGood, "--bindings", filepath.Join(memFixtureQueries(), "bindings_ldo.json"),
		"--out", outPlan, "--json"); code != 0 {
		t.Fatalf("reuse-plan failed: %s", out)
	}
	if code, out, _ := runMemoryCLI(t, home, "show", memFixtureA, "--unit", "ldo-3v3", "--json"); code != 0 {
		t.Fatalf("show unit failed: %s", out)
	}
	raw, err := os.ReadFile(filepath.Join(home, "ledger", "usage.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 4 {
		t.Fatalf("auto usage lines=%d want 4:\n%s", len(lines), raw)
	}
	events := []map[string]any{}
	for _, line := range lines {
		var ev map[string]any
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("invalid usage line: %v: %s", err, line)
		}
		if ev["kind"] != "usage" || ev["schemaVersion"].(float64) != 1 || ev["id"] == "" || ev["at"] == "" {
			t.Fatalf("usage envelope wrong: %v", ev)
		}
		events = append(events, ev)
	}
	if events[0]["event"] != "match" || events[0]["noMatch"] != false || len(string(events[0]["querySha256"].(string))) != 64 {
		t.Fatalf("first match event wrong: %v", events[0])
	}
	if fmt.Sprint(events[0]["candidates"]) != "["+memFixtureA+"#ldo-3v3 "+memFixtureB+"#ldo-3v3-lownoise]" {
		t.Fatalf("match candidates wrong: %v", events[0]["candidates"])
	}
	if events[1]["event"] != "match" || events[1]["noMatch"] != true {
		t.Fatalf("negative match event wrong: %v", events[1])
	}
	if events[2]["event"] != "candidate-adopted" || events[2]["memoryId"] != memFixtureA || events[2]["unitId"] != "ldo-3v3" ||
		events[2]["verdict"] != "compatible-with-adaptations" || len(events[2]["reusePlanSha256"].(string)) != 64 {
		t.Fatalf("adopted event wrong: %v", events[2])
	}
	if events[3]["event"] != "candidate-shown" || events[3]["memoryId"] != memFixtureA || events[3]["unitId"] != "ldo-3v3" {
		t.Fatalf("shown event wrong: %v", events[3])
	}
	// Auto events never copy raw requirement text, paths or private identities.
	if strings.Contains(string(raw), "需要 3.3V") || strings.Contains(string(raw), "constraints") || strings.Contains(string(raw), home) {
		t.Fatalf("usage ledger leaked requirement/path data:\n%s", raw)
	}
	// The checked-in fixture home must never receive ledger output.
	if _, err := os.Stat(filepath.Join(memFixtureHome(), "ledger")); !os.IsNotExist(err) {
		t.Fatalf("tests polluted checked-in fixture home ledger: %v", err)
	}
}

func TestMemoryBuiltinCuratedLibraryLoading(t *testing.T) {
	recSrc := filepath.Join(memFixtureHome(), "records", memFixtureA)
	buildFS := func(withAttestation bool) fstest.MapFS {
		mfs := fstest.MapFS{}
		err := filepath.WalkDir(recSrc, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			rel, err := filepath.Rel(recSrc, path)
			if err != nil {
				return err
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			mfs[memFixtureA+"/"+filepath.ToSlash(rel)] = &fstest.MapFile{Data: raw}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if !withAttestation {
			return mfs
		}
		att := map[string]any{
			"schemaVersion": 1, "curator": "maintainer", "reviewRef": "fixture-review",
			"reviewedAt": "2026-12-26T00:00:00Z", "sourceRecordId": memFixtureA,
			"sourceVersion": "1.22.0-fixture", "reviewedSha256": memFixtureSemanticA,
			"notes": "synthetic test attestation",
		}
		attRaw, _ := json.MarshalIndent(att, "", "  ")
		attRaw = append(attRaw, '\n')
		mfs[memFixtureA+"/attestation.json"] = &fstest.MapFile{Data: attRaw}
		var manifest map[string]any
		if err := json.Unmarshal(mfs[memFixtureA+"/manifest.json"].Data, &manifest); err != nil {
			t.Fatal(err)
		}
		manifest["auxiliary"].(map[string]any)["attestation"] = map[string]any{
			"file": "attestation.json", "sha256": memorySHA256Hex(attRaw),
		}
		patched, _ := json.MarshalIndent(manifest, "", "  ")
		mfs[memFixtureA+"/manifest.json"] = &fstest.MapFile{Data: append(patched, '\n')}
		return mfs
	}

	// Without local blobs, only builtin origin + valid attestation grants attested.
	emptyEvidence := t.TempDir()
	recs := memoryLoadBuiltinRecordsFromFS(buildFS(true), emptyEvidence)
	if len(recs) != 1 {
		t.Fatalf("builtin curated records loaded=%d want 1", len(recs))
	}
	rec := recs[0]
	if rec.Manifest.ID != memFixtureA || rec.Origin != designmemory.OriginBuiltin ||
		rec.EvidenceBasis != designmemory.EvidenceAttested || !rec.Validation.Valid ||
		rec.Validation.Path != "embedded://"+memFixtureA {
		t.Fatalf("builtin curated record wrong: origin=%s basis=%s valid=%v dir=%s",
			rec.Origin, rec.EvidenceBasis, rec.Validation.Valid, rec.Dir)
	}
	// Without attestation an embedded record cannot satisfy evidence in a trusted
	// origin with missing local blobs, so it is skipped by the loader.
	if got := memoryLoadBuiltinRecordsFromFS(buildFS(false), emptyEvidence); len(got) != 0 {
		t.Fatalf("unattested builtin record loaded: %d", len(got))
	}
	// The real embedded library currently contains only README/restricted
	// entries and must not be polluted with synthetic fixtures.
	if got := memoryLoadBuiltinRecords(emptyEvidence); len(got) != 0 {
		t.Fatalf("embedded curated library unexpectedly contains records: %d", len(got))
	}
}

func TestMemoryCaptureSummaryEnvelopeAndRealShapes(t *testing.T) {
	home := t.TempDir()
	capDir := filepath.Join(t.TempDir(), "cap")
	if code, out, _ := runMemoryCLI(t, home, "capture", "init", "--out", capDir, "--json"); code != 0 {
		t.Fatalf("init failed: %s", out)
	}
	add := func(kind, body string, extra ...string) (map[string]any, []byte) {
		p := filepath.Join(t.TempDir(), kind+".json")
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		args := append([]string{"capture", "add", "--capture", capDir, "--kind", kind, "--file", p, "--json"}, extra...)
		code, out, errOut := runMemoryCLI(t, home, args...)
		if code != 0 {
			t.Fatalf("%s add failed code=%d out=%s err=%s", kind, code, out, errOut)
		}
		return mapAt(t, decodeTestMap(t, out), "source"), out
	}
	// Standard CLI envelope with result.saved.
	src, _ := add("save", `{"ok":true,"result":{"saved":true}}`)
	if src["result"] != "pass" || src["summary"].(map[string]any)["saved"] != true || src["summary"].(map[string]any)["envelopeOk"] != true {
		t.Fatalf("envelope save true wrong: %v", src)
	}
	src, _ = add("save", `{"ok":true,"result":{"saved":false}}`)
	if src["result"] != "incomplete" {
		t.Fatalf("envelope save false should be incomplete: %v", src)
	}
	// Reload uses status passed rather than a completed boolean.
	src, _ = add("reload", `{"schemaVersion":1,"status":"passed","saved":true}`)
	if src["result"] != "pass" || src["summary"].(map[string]any)["completed"] != true || src["summary"].(map[string]any)["status"] != "passed" {
		t.Fatalf("reload status passed wrong: %v", src)
	}
	src, _ = add("reload", `{"schemaVersion":1,"status":"failed"}`)
	if src["result"] != "incomplete" || src["summary"].(map[string]any)["completed"] != false {
		t.Fatalf("reload status failed should be incomplete: %v", src)
	}
	// lib search envelope exposes components[0] fields.
	src, _ = add("lib-readback", `{"ok":true,"result":{"components":[{"name":"DC005-T20","libraryUuid":"lib-uuid","lcsc":"C111567","footprintName":"DC-IN-TH_DC005-T20","symbolName":"DC005-2.0MM","uuid":"dev-uuid"}],"count":1}}`)
	ls := src["summary"].(map[string]any)
	if src["result"] != "pass" || ls["part"] != "DC005-T20" || ls["deviceUuid"] != "dev-uuid" || ls["package"] != "DC-IN-TH_DC005-T20" || ls["componentCount"].(float64) != 1 {
		t.Fatalf("lib-readback envelope summary wrong: %v", ls)
	}
	// DRC failure updates result and counts.
	src, _ = add("drc", `{"passed":false,"total":1,"violations":[{"rule":"x"}]}`)
	ds := src["summary"].(map[string]any)
	if src["result"] != "fail" || ds["passed"] != false || ds["violationCount"].(float64) != 1 || ds["totalCount"].(float64) != 1 {
		t.Fatalf("drc failure summary wrong: %v", src)
	}
	// connectivity IR connections array (real host shape) is mapped to pinNet.
	roleMap := filepath.Join(t.TempDir(), "role-map.json")
	if err := os.WriteFile(roleMap, []byte(`{"schemaVersion":1,"components":{"cmp-C1":"role_c1","C1":"role_c1"},"nets":{"net-gnd":"net_gnd","GND":"net_gnd"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	conn := `{"schemaVersion":"1.4","components":[{"id":"cmp-C1","ref":"C1"}],"nets":[{"id":"net-gnd","name":"GND","scope":"global","role":"ground"}],"connections":[{"componentId":"cmp-C1","pinNumber":"1","netId":"net-gnd","kind":"netlist"}]}`
	src, _ = add("connectivity-readback", conn, "--role-map", roleMap)
	cs := src["summary"].(map[string]any)
	if src["result"] != "pass" || cs["pinNetCount"].(float64) != 1 || cs["componentCount"].(float64) != 1 || fmt.Sprint(cs["componentRoles"]) != "[role_c1]" {
		t.Fatalf("connectivity connections mapping summary wrong: %v", cs)
	}
	machineRaw, err := os.ReadFile(filepath.Join(capDir, filepath.FromSlash(src["summaryFile"].(string))))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(machineRaw), `"normalized"`) || !strings.Contains(string(machineRaw), `"pinNet"`) || !strings.Contains(string(machineRaw), `"netId": "net_gnd"`) {
		t.Fatalf("normalized connectivity missing mapped connections: %s", machineRaw)
	}
}

func TestMemoryLibraryFlagOfflinePoC(t *testing.T) {
	// Library records without local evidence are invalid; copying evidence into
	// an isolated memory home makes the same --library records locally replayable.
	home := t.TempDir()
	copyDirForTest(t, filepath.Join(memFixtureHome(), "evidence"), filepath.Join(home, "evidence"))
	code, out, _ := runMemoryCLI(t, home, "validate", memFixtureA, "--library", filepath.Join(memFixtureHome(), "records"), "--json")
	if code != 0 {
		t.Fatalf("library validate code=%d out=%s", code, out)
	}
	m := decodeTestMap(t, out)
	if m["valid"] != true || m["origin"] != "imported" || m["evidenceBasis"] != "locally-replayable" {
		t.Fatalf("library validate result wrong: %v", m)
	}
	code, out, _ = runMemoryCLI(t, home, "match", "--library", filepath.Join(memFixtureHome(), "records"),
		"--requirements", filepath.Join(memFixtureQueries(), "req_lownoise.json"), "--json")
	if code != 0 {
		t.Fatalf("library match code=%d out=%s", code, out)
	}
	if memTestBool(t, decodeTestMap(t, out), "noMatch") {
		t.Fatalf("library match should hit: %s", out)
	}
}

func TestMemoryMatchIncludeGuidanceExposesGuidanceOnlyUnits(t *testing.T) {
	records := memoryLoadAllValidRecords([]string{memFixtureHome()}, nil, filepath.Join(memFixtureHome(), "evidence"))
	if len(records) == 0 {
		t.Fatal("fixture records not loaded")
	}
	rec := records[0]
	units, err := memoryRecordUnitsDoc(rec)
	if err != nil {
		t.Fatal(err)
	}
	units.Units = append(units.Units, memoryUnit{
		ID: "rule-guidance-test", Kind: "decision", Title: "Rule guidance test",
		ReuseLevels:   map[string]string{"routing": "guidance"},
		Preconditions: []string{"apply test rule"},
	})
	raw, err := json.Marshal(units)
	if err != nil {
		t.Fatal(err)
	}
	rec.Docs[memoryAuxUnits] = memoryDoc{File: "units.json", Raw: raw, JSON: units}
	q, err := loadMemoryRequirements(filepath.Join(memFixtureQueries(), "req_ldo_3v3.json"), "")
	if err != nil {
		t.Fatal(err)
	}
	without, err := memoryMatchCards([]*memoryRecord{rec}, q, nil, "", nil, false, false, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range without {
		if c.UnitID == "rule-guidance-test" {
			t.Fatalf("guidance-only unit must be hidden by default: %+v", c)
		}
	}
	with, err := memoryMatchCards([]*memoryRecord{rec}, q, nil, "", nil, false, false, true)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range with {
		if c.UnitID != "rule-guidance-test" {
			continue
		}
		found = true
		if !c.GuidanceOnly {
			t.Fatal("guidance-only unit card must set guidanceOnly")
		}
		if len(c.Guidance) == 0 || c.Guidance[0] != "apply test rule" {
			t.Fatalf("guidance missing: %+v", c.Guidance)
		}
	}
	if !found {
		t.Fatal("--include-guidance did not expose guidance-only unit")
	}
}

func TestMemorySafeRecordPathRejectsIntermediateSymlink(t *testing.T) {
	record, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(record, "raw")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := memorySafeRecordPath(record, filepath.Join("raw", "capture.json")); err == nil {
		t.Fatal("accepted a path through an intermediate symlink")
	}
}
