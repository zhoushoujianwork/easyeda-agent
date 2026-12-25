package designmemory

import (
	"fmt"
	"sort"
	"strings"
)

// BindingState is the result of trying to bind a unit's component/net slots to
// the current target. Missing entries default to BindingBound; callers must set
// the state explicitly whenever slots are absent, ambiguous or conflicting.
type BindingState string

const (
	BindingBound     BindingState = "bound"
	BindingAmbiguous BindingState = "ambiguous"
	BindingUnbound   BindingState = "unbound"
	BindingConflict  BindingState = "conflict"
)

// ValidBindingState reports whether s is a known binding state.
func ValidBindingState(s BindingState) bool {
	switch s {
	case BindingBound, BindingAmbiguous, BindingUnbound, BindingConflict:
		return true
	}
	return false
}

// StageState describes one stage of a reusable unit for verdict evaluation.
// ConsumerSupported must be true only when the existing planner/config/checker
// schema actually accepts the deterministic fields being reused.
type StageState struct {
	Stage             Stage       `json:"stage"`
	Level             ReuseLevel  `json:"level"`
	Status            StageStatus `json:"status"`
	Available         bool        `json:"available"`
	ConsumerSupported bool        `json:"consumerSupported"`
	Adaptations       []string    `json:"adaptations,omitempty"`
}

// GuidanceItem is a non-deterministic hint that is listed separately and never
// participates in a stage verdict or overall verdict.
type GuidanceItem struct {
	Stage Stage  `json:"stage,omitempty"`
	Text  string `json:"text"`
	Ref   string `json:"ref,omitempty"`
}

// UnitAssessmentInput is the pure input to AssessUnit. RequestedStages limits
// the deterministic scope; empty means every deterministic stage present on the
// unit. Explicitly requesting a deterministic-capable stage that is absent from
// Stages yields an incompatible stage-unavailable verdict.
type UnitAssessmentInput struct {
	UnitID          string
	UnitKind        UnitKind
	Stages          []StageState
	RequestedStages []Stage
	Bindings        map[Stage]BindingState
	Predicates      []*CompiledPredicate
	Facts           *Facts
	Guidance        []GuidanceItem
}

// VerdictResult contains per-stage deterministic verdicts, separate guidance
// and the overall verdict of the requested deterministic scope. Verdicts has an
// entry only for DeterministicScope; guidance and non-reusable stages never
// appear there.
type VerdictResult struct {
	UnitID             string             `json:"unitId"`
	DeterministicScope []Stage            `json:"deterministicScope"`
	Verdicts           map[Stage]Verdict  `json:"verdicts"`
	Reasons            map[Stage][]string `json:"reasons,omitempty"`
	Guidance           []GuidanceItem     `json:"guidance,omitempty"`
	Overall            Verdict            `json:"overall"`
	OverallReasons     []string           `json:"overallReasons,omitempty"`
}

// AssessUnit evaluates a unit's deterministic stages within the requested
// scope. Precedence is fail-closed: a known hard violation (incompatible) beats
// unknown, unknown beats compatible/adaptations, and guidance never counts as
// a compatibility proof. Unit-level required predicates apply to every
// deterministic stage in scope.
func AssessUnit(in UnitAssessmentInput) (VerdictResult, error) {
	if strings.TrimSpace(in.UnitID) == "" {
		return VerdictResult{}, fmt.Errorf("unitId is required")
	}
	if !ValidUnitKind(in.UnitKind) {
		return VerdictResult{}, fmt.Errorf("invalid unit kind %q", in.UnitKind)
	}
	byStage := make(map[Stage]StageState, len(in.Stages))
	for _, st := range in.Stages {
		if !ValidStage(st.Stage) {
			return VerdictResult{}, fmt.Errorf("invalid stage %q", st.Stage)
		}
		if _, dup := byStage[st.Stage]; dup {
			return VerdictResult{}, fmt.Errorf("duplicate stage %q", st.Stage)
		}
		if !ValidReuseLevel(st.Level) {
			return VerdictResult{}, fmt.Errorf("stage %s: invalid reuse level %q", st.Stage, st.Level)
		}
		if !ValidStageStatus(st.Status) {
			return VerdictResult{}, fmt.Errorf("stage %s: invalid status %q", st.Stage, st.Status)
		}
		if st.Level == ReuseDeterministic && !StageSupportsDeterministic(st.Stage) {
			return VerdictResult{}, fmt.Errorf("stage %s cannot declare deterministic reuse level", st.Stage)
		}
		byStage[st.Stage] = st
	}
	reqSet := make(map[Stage]bool, len(in.RequestedStages))
	reqSpecified := len(in.RequestedStages) > 0
	for _, s := range in.RequestedStages {
		if !ValidStage(s) {
			return VerdictResult{}, fmt.Errorf("invalid requested stage %q", s)
		}
		reqSet[s] = true
	}
	for s, b := range in.Bindings {
		if !ValidStage(s) {
			return VerdictResult{}, fmt.Errorf("binding for invalid stage %q", s)
		}
		if !ValidBindingState(b) {
			return VerdictResult{}, fmt.Errorf("stage %s: invalid binding state %q", s, b)
		}
	}

	rep := EvaluatePredicates(in.Predicates, in.Facts)
	out := VerdictResult{
		UnitID:   in.UnitID,
		Verdicts: make(map[Stage]Verdict),
		Reasons:  make(map[Stage][]string),
	}
	// Guidance is always reported separately; when a stage scope is requested,
	// keep unit-level hints (empty Stage) plus hints for requested stages.
	for _, g := range in.Guidance {
		if reqSpecified && g.Stage != "" && !reqSet[g.Stage] {
			continue
		}
		out.Guidance = append(out.Guidance, g)
	}

	for _, stage := range stageOrder {
		st, present := byStage[stage]
		requested := !reqSpecified || reqSet[stage]
		if present {
			if st.Level == ReuseGuidance || st.Level == ReuseNotReusable {
				if requested && reqSpecified {
					if st.Level == ReuseGuidance {
						out.OverallReasons = append(out.OverallReasons, "stage-not-deterministic:"+string(stage))
					} else {
						out.OverallReasons = append(out.OverallReasons, "stage-not-reusable:"+string(stage))
					}
				}
				continue
			}
			if !requested {
				continue
			}
		} else {
			// Explicitly requesting a deterministic-capable stage that the unit
			// does not provide is a hard stage-unavailable result. Requesting a
			// non-deterministic stage never puts it into the deterministic scope.
			if !reqSpecified || !reqSet[stage] || !StageSupportsDeterministic(stage) {
				continue
			}
		}

		out.DeterministicScope = append(out.DeterministicScope, stage)
		var reasons []string
		hard := false
		unknown := false

		if !present {
			hard = true
			reasons = append(reasons, "stage-unavailable")
		} else {
			if !st.Available {
				hard = true
				reasons = append(reasons, "stage-unavailable")
			}
			if !StageSupportsDeterministic(stage) {
				hard = true
				reasons = append(reasons, "unsupported-reuse-level")
			}
			if !st.ConsumerSupported {
				hard = true
				reasons = append(reasons, "unsupported-consumer")
			}
			if st.Status != StatusLiveVerified {
				hard = true
				reasons = append(reasons, "stage-not-live-verified")
			}
			b := in.Bindings[stage]
			if b == "" {
				b = BindingBound
			}
			switch b {
			case BindingConflict:
				hard = true
				reasons = append(reasons, "binding-conflict")
			case BindingAmbiguous:
				unknown = true
				reasons = append(reasons, "binding-ambiguous")
			case BindingUnbound:
				unknown = true
				reasons = append(reasons, "binding-unbound")
			}
		}

		switch rep.RequiredTruth {
		case TruthFalse:
			hard = true
			if len(rep.FailedRequired) > 0 {
				for _, id := range rep.FailedRequired {
					reasons = append(reasons, "predicate-failed:"+id)
				}
			} else {
				reasons = append(reasons, "predicate-failed")
			}
			for _, id := range rep.UnknownRequired {
				reasons = append(reasons, "predicate-unknown:"+id)
			}
		case TruthUnknown:
			unknown = true
			if len(rep.UnknownRequired) > 0 {
				for _, id := range rep.UnknownRequired {
					reasons = append(reasons, "predicate-unknown:"+id)
				}
			} else {
				reasons = append(reasons, "predicate-unknown")
			}
		}

		var verdict Verdict
		switch {
		case hard:
			verdict = VerdictIncompatible
		case unknown:
			verdict = VerdictUnknown
		case present && len(st.Adaptations) > 0:
			verdict = VerdictCompatibleWithAdaptation
		default:
			verdict = VerdictCompatible
		}
		out.Verdicts[stage] = verdict
		if len(reasons) > 0 {
			out.Reasons[stage] = dedupeStrings(reasons)
			for _, r := range out.Reasons[stage] {
				out.OverallReasons = append(out.OverallReasons, string(stage)+":"+r)
			}
		}
	}

	if len(out.DeterministicScope) == 0 {
		out.Overall = VerdictUnknown
		out.OverallReasons = append(out.OverallReasons, "no-deterministic-stage")
		return out, nil
	}
	overall := VerdictCompatible
	for _, s := range out.DeterministicScope {
		switch out.Verdicts[s] {
		case VerdictIncompatible:
			overall = VerdictIncompatible
		case VerdictUnknown:
			if overall != VerdictIncompatible {
				overall = VerdictUnknown
			}
		case VerdictCompatibleWithAdaptation:
			if overall == VerdictCompatible {
				overall = VerdictCompatibleWithAdaptation
			}
		}
	}
	out.Overall = overall
	return out, nil
}

// StageVerdict looks up one stage in a result.
func StageVerdict(r VerdictResult, s Stage) (Verdict, bool) {
	v, ok := r.Verdicts[s]
	return v, ok
}

func dedupeStrings(in []string) []string {
	if len(in) < 2 {
		return in
	}
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}
