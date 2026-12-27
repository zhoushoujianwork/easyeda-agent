package designmemory

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Attestation is the curator review record attached to curated records. It is
// metadata excluded from the semantic content ID. Possessing this JSON is NOT
// proof: only the caller-resolved trusted library origin may accept it.
type Attestation struct {
	SchemaVersion  int    `json:"schemaVersion"`
	Curator        string `json:"curator"`
	ReviewRef      string `json:"reviewRef"`
	ReviewedAt     string `json:"reviewedAt"`
	SourceRecordID string `json:"sourceRecordId"`
	SourceVersion  string `json:"sourceVersion"`
	ReviewedSha256 string `json:"reviewedSha256"`
	Notes          string `json:"notes,omitempty"`
}

// ParseAttestationJSON parses attestation.json strictly (unknown fields and
// trailing values are rejected). Structural semantics are checked by Validate.
func ParseAttestationJSON(raw []byte) (*Attestation, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var a Attestation
	if err := dec.Decode(&a); err != nil {
		return nil, fmt.Errorf("attestation JSON: %w", err)
	}
	if err := ensureEOF(dec); err != nil {
		return nil, fmt.Errorf("attestation JSON: %w", err)
	}
	return &a, nil
}

// Validate checks the attestation shape and that it names this exact record ID
// and full semantic SHA-256. It returns deterministic reason codes; an empty
// result means structurally valid, not trusted. Trust is decided separately by
// LibraryOrigin.CanAttest.
func (a *Attestation) Validate(recordID, semanticSha256 string) []string {
	if a == nil {
		return []string{"no-attestation"}
	}
	var reasons []string
	if a.SchemaVersion != SchemaVersion {
		reasons = append(reasons, fmt.Sprintf("attestation-schema-version:%d", a.SchemaVersion))
	}
	if !nonEmptyTrimmed(a.Curator) {
		reasons = append(reasons, "attestation-missing-curator")
	}
	if !nonEmptyTrimmed(a.ReviewRef) {
		reasons = append(reasons, "attestation-missing-review-ref")
	}
	if !nonEmptyTrimmed(a.ReviewedAt) {
		reasons = append(reasons, "attestation-missing-reviewed-at")
	}
	if !nonEmptyTrimmed(a.SourceVersion) {
		reasons = append(reasons, "attestation-missing-source-version")
	}
	if !ValidRecordID(a.SourceRecordID) {
		reasons = append(reasons, "attestation-invalid-source-record-id")
	} else if a.SourceRecordID != recordID {
		reasons = append(reasons, "attestation-record-id-mismatch")
	}
	if !IsLowerHex64(a.ReviewedSha256) {
		reasons = append(reasons, "attestation-invalid-reviewed-sha256")
	} else if semanticSha256 == "" || !IsLowerHex64(semanticSha256) {
		reasons = append(reasons, "attestation-expected-sha256-invalid")
	} else if a.ReviewedSha256 != semanticSha256 {
		reasons = append(reasons, "attestation-reviewed-sha256-mismatch")
	}
	return reasons
}

// EvidenceBasisInput is everything needed to decide locally-replayable vs
// attested vs incomplete. Origin must come from the library/embed configuration,
// never from record JSON. LocalEvidenceComplete means every required evidence
// artifact was found in the local evidence store with a matching byte hash.
type EvidenceBasisInput struct {
	RecordID              string
	SemanticSha256        string
	Origin                LibraryOrigin
	LocalEvidenceComplete bool
	MissingEvidence       []string
	Attestation           *Attestation
}

// EvidenceBasisResult is the derived evidence basis plus explicit reasons.
type EvidenceBasisResult struct {
	Basis                 EvidenceBasis `json:"basis"`
	LocalEvidenceComplete bool          `json:"localEvidenceComplete"`
	AttestationAccepted   bool          `json:"attestationAccepted"`
	Reasons               []string      `json:"reasons,omitempty"`
}

// DeriveEvidenceBasis implements the frozen trust boundary:
//  1. local originals complete and hash-verified -> locally-replayable;
//  2. otherwise a structurally valid attestation naming this record/hash from a
//     builtin or explicitly trusted read-only library -> attested;
//  3. otherwise incomplete. Local/imported/unknown origins can never grant
//     attested, even when they carry a perfect-looking attestation.json.
func DeriveEvidenceBasis(in EvidenceBasisInput) EvidenceBasisResult {
	res := EvidenceBasisResult{LocalEvidenceComplete: in.LocalEvidenceComplete}
	if in.LocalEvidenceComplete {
		res.Basis = EvidenceLocallyReplayable
		return res
	}
	var reasons []string
	if len(in.MissingEvidence) > 0 {
		missing := append([]string(nil), in.MissingEvidence...)
		sort.Strings(missing)
		for _, m := range missing {
			m = strings.TrimSpace(m)
			if m != "" {
				reasons = append(reasons, "missing-evidence:"+m)
			}
		}
		if len(reasons) == 0 {
			reasons = append(reasons, "local-evidence-incomplete")
		}
	} else {
		reasons = append(reasons, "local-evidence-incomplete")
	}
	if in.Attestation == nil {
		reasons = append(reasons, "no-attestation")
	} else if !ValidLibraryOrigin(in.Origin) || !in.Origin.CanAttest() {
		reasons = append(reasons, "untrusted-attestation-origin:"+string(in.Origin))
	} else {
		vr := in.Attestation.Validate(in.RecordID, in.SemanticSha256)
		if len(vr) == 0 {
			res.Basis = EvidenceAttested
			res.AttestationAccepted = true
			return res
		}
		reasons = append(reasons, vr...)
	}
	res.Basis = EvidenceIncomplete
	res.Reasons = dedupeStrings(reasons)
	return res
}
