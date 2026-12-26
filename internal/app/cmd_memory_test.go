package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
		envRoot = memFixtureHome()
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
	// Register every fixture proof original as a captured source.
	evRaw, err := os.ReadFile(filepath.Join(fixtureRec, "evidence.json"))
	if err != nil {
		t.Fatal(err)
	}
	var evDoc struct {
		Proofs []struct {
			ID       string `json:"id"`
			Kind     string `json:"kind"`
			Artifact struct {
				SHA256 string `json:"sha256"`
			} `json:"artifact"`
		} `json:"proofs"`
	}
	if err := json.Unmarshal(evRaw, &evDoc); err != nil {
		t.Fatal(err)
	}
	for _, p := range evDoc.Proofs {
		code, out, _ = runMemoryCLI(t, home, "capture", "add", "--capture", capDir,
			"--kind", p.Kind, "--file", filepath.Join(memFixtureHome(), "evidence", p.Artifact.SHA256),
			"--id", p.ID, "--result", "pass", "--tool-version", "easyedaCli=fixture-poc", "--json")
		if code != 0 {
			t.Fatalf("capture add %s code=%d out=%s", p.ID, code, out)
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
	if len(strings.Split(strings.TrimSpace(string(usageRaw)), "\n")) != 2 {
		t.Fatalf("usage ledger lines wrong:\n%s", usageRaw)
	}
	if code, _, _ := runMemoryCLI(t, home, "usage", "record", "--event", "bogus", "--memory", memFixtureA, "--unit", "ldo-3v3"); code == 0 {
		t.Fatal("invalid usage event accepted")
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
