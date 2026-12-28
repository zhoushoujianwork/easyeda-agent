package designmemory

import "strings"

// SchemaVersion is the frozen P0 schema version for facts and predicate docs.
const SchemaVersion = 1

// Stage is one of the six trajectory stages in a design memory record.
type Stage string

const (
	StageRequirements Stage = "requirements"
	StageSelection    Stage = "selection"
	StageConnectivity Stage = "connectivity"
	StageLayoutPlan   Stage = "layout-plan"
	StageRouting      Stage = "routing"
	StageReadbackDiff Stage = "readback-diff"
)

var stageOrder = []Stage{
	StageRequirements,
	StageSelection,
	StageConnectivity,
	StageLayoutPlan,
	StageRouting,
	StageReadbackDiff,
}

// AllStages returns the six stages in canonical order.
func AllStages() []Stage {
	out := make([]Stage, len(stageOrder))
	copy(out, stageOrder)
	return out
}

// ValidStage reports whether s is one of the six known stages.
func ValidStage(s Stage) bool {
	for _, v := range stageOrder {
		if s == v {
			return true
		}
	}
	return false
}

// ReuseLevel describes what a recorded stage may be used for.
type ReuseLevel string

const (
	ReuseDeterministic ReuseLevel = "deterministic"
	ReuseGuidance      ReuseLevel = "guidance"
	ReuseNotReusable   ReuseLevel = "not-reusable"
)

// ValidReuseLevel reports whether l is a known reuse level.
func ValidReuseLevel(l ReuseLevel) bool {
	switch l {
	case ReuseDeterministic, ReuseGuidance, ReuseNotReusable:
		return true
	}
	return false
}

// StageSupportsDeterministic reports whether a stage has any deterministic
// consumer contract. Even for these stages the caller must still set
// ConsumerSupported explicitly; selection, requirements and readback-diff are
// never deterministic reuse inputs.
func StageSupportsDeterministic(s Stage) bool {
	switch s {
	case StageConnectivity, StageLayoutPlan, StageRouting:
		return true
	}
	return false
}

// StageStatus is the evidence status of one recorded stage.
type StageStatus string

const (
	StatusSourceOnly      StageStatus = "source-only"
	StatusOfflineVerified StageStatus = "offline-verified"
	StatusLiveVerified    StageStatus = "live-verified"
	StatusIncomplete      StageStatus = "incomplete"
	StatusMissing         StageStatus = "missing"
)

// ValidStageStatus reports whether s is a known stage status.
func ValidStageStatus(s StageStatus) bool {
	switch s {
	case StatusSourceOnly, StatusOfflineVerified, StatusLiveVerified, StatusIncomplete, StatusMissing:
		return true
	}
	return false
}

// UnitKind is the role of a reusable unit inside a record.
type UnitKind string

const (
	UnitModule   UnitKind = "module"
	UnitDecision UnitKind = "decision"
	UnitBoard    UnitKind = "board"
)

// ValidUnitKind reports whether k is a known unit kind.
func ValidUnitKind(k UnitKind) bool {
	switch k {
	case UnitModule, UnitDecision, UnitBoard:
		return true
	}
	return false
}

// Verdict is the compatibility result for one deterministic stage or the
// overall deterministic scope of a unit.
type Verdict string

const (
	VerdictCompatible               Verdict = "compatible"
	VerdictCompatibleWithAdaptation Verdict = "compatible-with-adaptations"
	VerdictIncompatible             Verdict = "incompatible"
	VerdictUnknown                  Verdict = "unknown"
)

// EvidenceBasis says how the record's evidence can be checked on this machine.
// It never proves the current board or current host version.
type EvidenceBasis string

const (
	EvidenceLocallyReplayable EvidenceBasis = "locally-replayable"
	EvidenceAttested          EvidenceBasis = "attested"
	EvidenceIncomplete        EvidenceBasis = "incomplete"
)

// LibraryOrigin identifies where a record was loaded from. It is decided by
// the caller from the actual library/embed configuration, never parsed out of
// record JSON. Only builtin and explicitly trusted read-only libraries may
// grant attested status through attestation.json.
type LibraryOrigin string

const (
	OriginBuiltin        LibraryOrigin = "builtin"
	OriginTrustedLibrary LibraryOrigin = "trusted-library"
	OriginLocal          LibraryOrigin = "local"
	OriginImported       LibraryOrigin = "imported"
	OriginUnknown        LibraryOrigin = "unknown"
)

// CanAttest reports whether attestation.json from this origin may be trusted.
func (o LibraryOrigin) CanAttest() bool {
	return o == OriginBuiltin || o == OriginTrustedLibrary
}

// ValidLibraryOrigin reports whether o is a known library origin.
func ValidLibraryOrigin(o LibraryOrigin) bool {
	switch o {
	case OriginBuiltin, OriginTrustedLibrary, OriginLocal, OriginImported, OriginUnknown:
		return true
	}
	return false
}

// Attribution classifies why a reuse attempt succeeded or failed. Only
// AttributionRecordDefect lowers a unit's outcome prior.
type Attribution string

const (
	AttributionRecordDefect   Attribution = "record-defect"
	AttributionToolDefect     Attribution = "tool-defect"
	AttributionTargetMismatch Attribution = "target-mismatch"
	AttributionRequirementGap Attribution = "requirement-gap"
	AttributionEnvironment    Attribution = "environment"
	AttributionUnknown        Attribution = "unknown"
)

// ValidAttribution reports whether a is a known attribution value.
func ValidAttribution(a Attribution) bool {
	switch a {
	case AttributionRecordDefect, AttributionToolDefect, AttributionTargetMismatch,
		AttributionRequirementGap, AttributionEnvironment, AttributionUnknown:
		return true
	}
	return false
}

func isLowerHex(s string, n int) bool {
	if len(s) != n {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func nonEmptyTrimmed(s string) bool { return strings.TrimSpace(s) != "" }
