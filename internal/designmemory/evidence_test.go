package designmemory

import (
	"strings"
	"testing"
)

const (
	testRecordID = "dm_0123456789abcdef"
	testSha      = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
)

func validAttestationJSON(t *testing.T) string {
	t.Helper()
	return `{
	  "schemaVersion": 1,
	  "curator": "maintainer",
	  "reviewRef": "PR #123",
	  "reviewedAt": "2026-12-26T00:00:00Z",
	  "sourceRecordId": "` + testRecordID + `",
	  "sourceVersion": "1.22.0",
	  "reviewedSha256": "` + testSha + `",
	  "notes": "two independent target boards verified"
	}`
}

func TestDeriveEvidenceBasisLocalPrecedence(t *testing.T) {
	// Local originals complete wins even if origin is local or attestation is junk.
	for _, origin := range []LibraryOrigin{OriginLocal, OriginBuiltin, OriginImported, OriginUnknown} {
		res := DeriveEvidenceBasis(EvidenceBasisInput{
			RecordID: testRecordID, SemanticSha256: testSha, Origin: origin,
			LocalEvidenceComplete: true, MissingEvidence: []string{"ignored-because-complete"},
			Attestation: &Attestation{SchemaVersion: 99},
		})
		if res.Basis != EvidenceLocallyReplayable || !res.LocalEvidenceComplete || res.AttestationAccepted {
			t.Fatalf("origin %s: unexpected locally complete result %+v", origin, res)
		}
		if len(res.Reasons) != 0 {
			t.Fatalf("origin %s: locally replayable should not carry failure reasons: %v", origin, res.Reasons)
		}
	}
}

func TestDeriveEvidenceBasisAttestedTrustBoundary(t *testing.T) {
	att, err := ParseAttestationJSON([]byte(validAttestationJSON(t)))
	if err != nil {
		t.Fatal(err)
	}
	for _, origin := range []LibraryOrigin{OriginBuiltin, OriginTrustedLibrary} {
		res := DeriveEvidenceBasis(EvidenceBasisInput{
			RecordID: testRecordID, SemanticSha256: testSha, Origin: origin,
			LocalEvidenceComplete: false, MissingEvidence: []string{"save", "diff"},
			Attestation: att,
		})
		if res.Basis != EvidenceAttested || !res.AttestationAccepted {
			t.Fatalf("origin %s: want attested, got %+v", origin, res)
		}
		if len(res.Reasons) != 0 {
			t.Fatalf("origin %s: attested should have no failure reasons, got %v", origin, res.Reasons)
		}
	}
	// Same JSON from local/imported/unknown origin must never become attested.
	for _, origin := range []LibraryOrigin{OriginLocal, OriginImported, OriginUnknown, LibraryOrigin("")} {
		res := DeriveEvidenceBasis(EvidenceBasisInput{
			RecordID: testRecordID, SemanticSha256: testSha, Origin: origin,
			MissingEvidence: []string{"save", "diff"}, Attestation: att,
		})
		if res.Basis != EvidenceIncomplete || res.AttestationAccepted {
			t.Fatalf("origin %q: untrusted origin must not grant attested: %+v", origin, res)
		}
		if !hasReason(res.Reasons, "untrusted-attestation-origin:"+string(origin)) {
			t.Fatalf("origin %q: missing untrusted reason: %v", origin, res.Reasons)
		}
		if !hasReason(res.Reasons, "missing-evidence:diff") || !hasReason(res.Reasons, "missing-evidence:save") {
			t.Fatalf("origin %q: missing evidence reasons not reported: %v", origin, res.Reasons)
		}
	}
}

func TestDeriveEvidenceBasisIncompleteWithoutAttestation(t *testing.T) {
	res := DeriveEvidenceBasis(EvidenceBasisInput{
		RecordID: testRecordID, SemanticSha256: testSha, Origin: OriginLocal,
	})
	if res.Basis != EvidenceIncomplete || res.AttestationAccepted {
		t.Fatalf("result = %+v", res)
	}
	if !hasReason(res.Reasons, "local-evidence-incomplete") || !hasReason(res.Reasons, "no-attestation") {
		t.Fatalf("reasons = %v", res.Reasons)
	}
	// Whitespace-only missing evidence falls back to local-evidence-incomplete.
	res = DeriveEvidenceBasis(EvidenceBasisInput{
		RecordID: testRecordID, SemanticSha256: testSha, Origin: OriginBuiltin,
		MissingEvidence: []string{"  ", ""},
	})
	if res.Basis != EvidenceIncomplete || !hasReason(res.Reasons, "local-evidence-incomplete") || !hasReason(res.Reasons, "no-attestation") {
		t.Fatalf("whitespace missing evidence result = %+v", res)
	}
}

func TestAttestationValidateFailures(t *testing.T) {
	base := func() *Attestation {
		return &Attestation{
			SchemaVersion: 1, Curator: "c", ReviewRef: "PR 1", ReviewedAt: "2026-12-26",
			SourceRecordID: testRecordID, SourceVersion: "1.22.0", ReviewedSha256: testSha,
		}
	}
	if reasons := base().Validate(testRecordID, testSha); len(reasons) != 0 {
		t.Fatalf("valid attestation rejected: %v", reasons)
	}
	if reasons := (*Attestation)(nil).Validate(testRecordID, testSha); len(reasons) == 0 || reasons[0] != "no-attestation" {
		t.Fatalf("nil attestation reasons = %v", reasons)
	}
	cases := []struct {
		name   string
		mutate func(*Attestation)
		want   string
	}{
		{"schema", func(a *Attestation) { a.SchemaVersion = 2 }, "attestation-schema-version:2"},
		{"curator", func(a *Attestation) { a.Curator = " " }, "attestation-missing-curator"},
		{"review ref", func(a *Attestation) { a.ReviewRef = "" }, "attestation-missing-review-ref"},
		{"reviewed at", func(a *Attestation) { a.ReviewedAt = "" }, "attestation-missing-reviewed-at"},
		{"source version", func(a *Attestation) { a.SourceVersion = "" }, "attestation-missing-source-version"},
		{"bad source record id", func(a *Attestation) { a.SourceRecordID = "dm_short" }, "attestation-invalid-source-record-id"},
		{"wrong source record id", func(a *Attestation) { a.SourceRecordID = "dm_fedcba9876543210" }, "attestation-record-id-mismatch"},
		{"bad sha format", func(a *Attestation) { a.ReviewedSha256 = strings.Repeat("A", 64) }, "attestation-invalid-reviewed-sha256"},
		{"wrong sha", func(a *Attestation) { a.ReviewedSha256 = strings.Repeat("b", 64) }, "attestation-reviewed-sha256-mismatch"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := base()
			tc.mutate(a)
			reasons := a.Validate(testRecordID, testSha)
			if !hasReason(reasons, tc.want) {
				t.Fatalf("reasons = %v, want reason containing %q", reasons, tc.want)
			}
			// A structurally invalid attestation from a trusted origin still
			// cannot grant attested.
			res := DeriveEvidenceBasis(EvidenceBasisInput{
				RecordID: testRecordID, SemanticSha256: testSha, Origin: OriginBuiltin,
				Attestation: a,
			})
			if res.Basis != EvidenceIncomplete || res.AttestationAccepted || !hasReason(res.Reasons, tc.want) {
				t.Fatalf("invalid attestation result = %+v", res)
			}
		})
	}
	// Caller's expected semantic hash missing/invalid is also a mismatch reason.
	if reasons := base().Validate(testRecordID, "not-a-sha"); !hasReason(reasons, "attestation-expected-sha256-invalid") {
		t.Fatalf("invalid expected sha reasons = %v", reasons)
	}
	if reasons := base().Validate(testRecordID, ""); !hasReason(reasons, "attestation-expected-sha256-invalid") {
		t.Fatalf("empty expected sha reasons = %v", reasons)
	}
}

func TestParseAttestationStrict(t *testing.T) {
	att, err := ParseAttestationJSON([]byte(validAttestationJSON(t)))
	if err != nil {
		t.Fatal(err)
	}
	if att.SchemaVersion != 1 || att.SourceRecordID != testRecordID || att.ReviewedSha256 != testSha {
		t.Fatalf("parsed attestation = %+v", att)
	}
	if _, err := ParseAttestationJSON([]byte(`{"schemaVersion":1,"unknown":1}`)); err == nil {
		t.Fatal("unknown field accepted")
	}
	if _, err := ParseAttestationJSON([]byte(validAttestationJSON(t) + ` {}`)); err == nil {
		t.Fatal("trailing JSON accepted")
	}
	if _, err := ParseAttestationJSON([]byte(`{"schemaVersion":1.5}`)); err == nil {
		t.Fatal("fractional schemaVersion accepted")
	}
}
