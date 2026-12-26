package designmemory

import (
	"reflect"
	"testing"
)

func liveState(stage Stage, level ReuseLevel, adaptations ...string) StageState {
	return StageState{
		Stage: stage, Level: level, Status: StatusLiveVerified,
		Available: true, ConsumerSupported: true, Adaptations: adaptations,
	}
}

func baseUnitInput() UnitAssessmentInput {
	return UnitAssessmentInput{
		UnitID:   "ldo-3v3",
		UnitKind: UnitModule,
		Stages: []StageState{
			liveState(StageConnectivity, ReuseDeterministic),
			liveState(StageLayoutPlan, ReuseDeterministic, "board-size"),
			{Stage: StageRouting, Level: ReuseGuidance, Status: StatusLiveVerified, Available: true},
		},
		Guidance: []GuidanceItem{
			{Stage: StageRouting, Text: "GND 回流短直", Ref: "routing.strategy"},
			{Text: "优先 SOT-223"},
		},
	}
}

func TestAssessUnitPerStageVerdictsAndGuidance(t *testing.T) {
	in := baseUnitInput()
	in.Predicates = mustTestPredicates(t, `[
	  {"id":"rail-3v3","kind":"eq","lhs":"target.supply.3v3","rhs":true},
	  {"id":"current-le-500","kind":"lte","lhs":"target.supply.3v3.currentMaxMa","rhs":{"value":500,"unit":"mA"}}
	]`)
	in.Facts = mustTestFacts(t, testFactsJSON)

	res, err := AssessUnit(in)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(res.DeterministicScope, []Stage{StageConnectivity, StageLayoutPlan}) {
		t.Fatalf("DeterministicScope = %v", res.DeterministicScope)
	}
	if got := res.Verdicts[StageConnectivity]; got != VerdictCompatible {
		t.Fatalf("connectivity verdict = %s", got)
	}
	if got := res.Verdicts[StageLayoutPlan]; got != VerdictCompatibleWithAdaptation {
		t.Fatalf("layout-plan verdict = %s", got)
	}
	if _, present := res.Verdicts[StageRouting]; present {
		t.Fatal("guidance stage must not have a deterministic verdict")
	}
	if res.Overall != VerdictCompatibleWithAdaptation {
		t.Fatalf("overall = %s", res.Overall)
	}
	if len(res.Guidance) != 2 || res.Guidance[0].Stage != StageRouting || res.Guidance[1].Text != "优先 SOT-223" {
		t.Fatalf("guidance not reported separately: %+v", res.Guidance)
	}
}

func TestAssessUnitScopeSelection(t *testing.T) {
	in := baseUnitInput()
	in.Predicates = mustTestPredicates(t, `[
	  {"id":"rail-3v3","kind":"eq","lhs":"target.supply.3v3","rhs":true}
	]`)
	in.Facts = mustTestFacts(t, testFactsJSON)

	// Connectivity only: layout adaptation does not leak into scope.
	in.RequestedStages = []Stage{StageConnectivity}
	res, err := AssessUnit(in)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(res.DeterministicScope, []Stage{StageConnectivity}) || res.Overall != VerdictCompatible {
		t.Fatalf("connectivity-only scope = %v overall=%s", res.DeterministicScope, res.Overall)
	}
	if res.Guidance[0].Stage == StageRouting {
		t.Fatal("guidance for unrequested routing stage leaked into connectivity-only result")
	}
	if len(res.Guidance) != 1 || res.Guidance[0].Stage != "" {
		t.Fatalf("unit-level guidance should remain: %+v", res.Guidance)
	}
	// Layout only reflects its own adaptation.
	in.RequestedStages = []Stage{StageLayoutPlan}
	res, err = AssessUnit(in)
	if err != nil {
		t.Fatal(err)
	}
	if res.Verdicts[StageLayoutPlan] != VerdictCompatibleWithAdaptation || res.Overall != VerdictCompatibleWithAdaptation {
		t.Fatalf("layout-only result = %+v", res)
	}
	// Requesting a guidance-only stage does not create a deterministic verdict.
	in.RequestedStages = []Stage{StageRouting}
	res, err = AssessUnit(in)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.DeterministicScope) != 0 || res.Overall != VerdictUnknown {
		t.Fatalf("guidance-only request should have empty deterministic scope: %+v", res)
	}
	if !hasReason(res.OverallReasons, "stage-not-deterministic:routing") || !hasReason(res.OverallReasons, "no-deterministic-stage") {
		t.Fatalf("missing guidance-only reasons: %v", res.OverallReasons)
	}
	// Mixed request: deterministic scope only includes connectivity, overall compatible.
	in.RequestedStages = []Stage{StageConnectivity, StageRouting}
	res, err = AssessUnit(in)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(res.DeterministicScope, []Stage{StageConnectivity}) || res.Overall != VerdictCompatible {
		t.Fatalf("mixed request result = %+v", res)
	}
	// Requesting a deterministic-capable stage absent from the unit is incompatible.
	in.Stages = in.Stages[:1] // only connectivity present
	in.RequestedStages = []Stage{StageLayoutPlan}
	res, err = AssessUnit(in)
	if err != nil {
		t.Fatal(err)
	}
	if res.Verdicts[StageLayoutPlan] != VerdictIncompatible || !hasReason(res.Reasons[StageLayoutPlan], "stage-unavailable") || res.Overall != VerdictIncompatible {
		t.Fatalf("absent requested deterministic stage must be unavailable/incompatible: %+v", res)
	}
}

func TestAssessUnitOneStageCompatibleOneNot(t *testing.T) {
	in := baseUnitInput()
	in.Predicates = mustTestPredicates(t, `[
	  {"id":"rail-3v3","kind":"eq","lhs":"target.supply.3v3","rhs":true}
	]`)
	in.Facts = mustTestFacts(t, testFactsJSON)
	in.Stages[1].Available = false // layout-plan unavailable

	res, err := AssessUnit(in)
	if err != nil {
		t.Fatal(err)
	}
	if res.Verdicts[StageConnectivity] != VerdictCompatible {
		t.Fatalf("connectivity should stay compatible: %+v", res.Verdicts)
	}
	if res.Verdicts[StageLayoutPlan] != VerdictIncompatible || !hasReason(res.Reasons[StageLayoutPlan], "stage-unavailable") {
		t.Fatalf("layout-plan should be incompatible: %+v %+v", res.Verdicts, res.Reasons)
	}
	if res.Overall != VerdictIncompatible {
		t.Fatalf("overall = %s, want incompatible", res.Overall)
	}
	if !hasReason(res.OverallReasons, "layout-plan:stage-unavailable") {
		t.Fatalf("overall reasons missing stage detail: %v", res.OverallReasons)
	}
	// Narrowing scope to connectivity recovers a compatible plan.
	in.RequestedStages = []Stage{StageConnectivity}
	res, err = AssessUnit(in)
	if err != nil {
		t.Fatal(err)
	}
	if res.Overall != VerdictCompatible || len(res.DeterministicScope) != 1 {
		t.Fatalf("scope should avoid incompatible layout stage: %+v", res)
	}
}

func TestAssessUnitBindingsAndPredicates(t *testing.T) {
	in := baseUnitInput()
	in.Predicates = mustTestPredicates(t, `[
	  {"id":"rail-3v3","kind":"eq","lhs":"target.supply.3v3","rhs":true},
	  {"id":"current-le-500","kind":"lte","lhs":"target.supply.3v3.currentMaxMa","rhs":{"value":500,"unit":"mA"}}
	]`)
	in.Facts = mustTestFacts(t, testFactsJSON)

	// Unknown binding on connectivity only: unknown.
	in.Bindings = map[Stage]BindingState{StageConnectivity: BindingUnbound}
	in.RequestedStages = []Stage{StageConnectivity}
	res, err := AssessUnit(in)
	if err != nil {
		t.Fatal(err)
	}
	if res.Verdicts[StageConnectivity] != VerdictUnknown || !hasReason(res.Reasons[StageConnectivity], "binding-unbound") || res.Overall != VerdictUnknown {
		t.Fatalf("unbound binding = %+v", res)
	}
	// Ambiguous also unknown; conflict is incompatible.
	in.Bindings[StageConnectivity] = BindingAmbiguous
	res, _ = AssessUnit(in)
	if res.Verdicts[StageConnectivity] != VerdictUnknown || !hasReason(res.Reasons[StageConnectivity], "binding-ambiguous") {
		t.Fatalf("ambiguous binding = %+v", res)
	}
	in.Bindings[StageConnectivity] = BindingConflict
	res, _ = AssessUnit(in)
	if res.Verdicts[StageConnectivity] != VerdictIncompatible || !hasReason(res.Reasons[StageConnectivity], "binding-conflict") {
		t.Fatalf("conflict binding = %+v", res)
	}

	// Required predicate false beats an unknown binding on another stage.
	in.RequestedStages = []Stage{StageConnectivity, StageLayoutPlan}
	in.Bindings = map[Stage]BindingState{StageConnectivity: BindingUnbound}
	falsePreds := mustTestPredicates(t, `[
	  {"id":"rail-3v3","kind":"eq","lhs":"target.supply.3v3","rhs":true},
	  {"id":"current-le-100","kind":"lte","lhs":"target.supply.3v3.currentMaxMa","rhs":{"value":100,"unit":"mA"}}
	]`)
	in.Predicates = falsePreds
	res, _ = AssessUnit(in)
	if res.Verdicts[StageConnectivity] != VerdictIncompatible || !hasReason(res.Reasons[StageConnectivity], "predicate-failed:current-le-100") {
		t.Fatalf("false predicate must make stage incompatible: %+v", res)
	}
	if res.Verdicts[StageLayoutPlan] != VerdictIncompatible {
		t.Fatalf("unit predicate failure applies to layout stage too: %+v", res.Verdicts)
	}

	// Missing required fact is unknown; unknown predicate on other stage is
	// dominated by incompatible binding on one stage in overall.
	in.Bindings = map[Stage]BindingState{StageLayoutPlan: BindingConflict}
	in.Predicates = mustTestPredicates(t, `[
	  {"id":"need-5v","kind":"eq","lhs":"target.supply.5v0","rhs":true}
	]`)
	res, _ = AssessUnit(in)
	if res.Verdicts[StageConnectivity] != VerdictUnknown || !hasReason(res.Reasons[StageConnectivity], "predicate-unknown:need-5v") {
		t.Fatalf("missing fact predicate should be unknown: %+v", res)
	}
	if res.Verdicts[StageLayoutPlan] != VerdictIncompatible || res.Overall != VerdictIncompatible {
		t.Fatalf("incompatible must dominate unknown: %+v", res)
	}

	// Optional predicate false/unknown never blocks.
	in.Bindings = nil
	in.RequestedStages = []Stage{StageConnectivity}
	in.Predicates = mustTestPredicates(t, `[
	  {"id":"optional","kind":"eq","lhs":"target.supply.5v0","rhs":true,"required":false}
	]`)
	res, _ = AssessUnit(in)
	if res.Verdicts[StageConnectivity] != VerdictCompatible || res.Overall != VerdictCompatible {
		t.Fatalf("optional predicate should not block: %+v", res)
	}
}

func TestAssessUnitStageRequirements(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*StageState)
		reason string
	}{
		{"offline status", func(s *StageState) { s.Status = StatusOfflineVerified }, "stage-not-live-verified"},
		{"incomplete status", func(s *StageState) { s.Status = StatusIncomplete }, "stage-not-live-verified"},
		{"no consumer", func(s *StageState) { s.ConsumerSupported = false }, "unsupported-consumer"},
		{"not available", func(s *StageState) { s.Available = false }, "stage-unavailable"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := baseUnitInput()
			in.Predicates = mustTestPredicates(t, `[{"id":"rail-3v3","kind":"eq","lhs":"target.supply.3v3","rhs":true}]`)
			in.Facts = mustTestFacts(t, testFactsJSON)
			st := liveState(StageConnectivity, ReuseDeterministic)
			tc.mutate(&st)
			in.Stages = []StageState{st}
			in.RequestedStages = []Stage{StageConnectivity}
			res, err := AssessUnit(in)
			if err != nil {
				t.Fatal(err)
			}
			if res.Verdicts[StageConnectivity] != VerdictIncompatible || !hasReason(res.Reasons[StageConnectivity], tc.reason) {
				t.Fatalf("verdict/reasons wrong: %+v %+v", res.Verdicts, res.Reasons)
			}
		})
	}
}

func TestAssessUnitValidationErrors(t *testing.T) {
	base := func() UnitAssessmentInput {
		in := UnitAssessmentInput{UnitID: "u", UnitKind: UnitModule}
		return in
	}
	cases := []struct {
		name   string
		mutate func(*UnitAssessmentInput)
	}{
		{"empty unit id", func(in *UnitAssessmentInput) { in.UnitID = " " }},
		{"bad unit kind", func(in *UnitAssessmentInput) { in.UnitKind = "snippet" }},
		{"bad stage", func(in *UnitAssessmentInput) {
			in.Stages = []StageState{{Stage: "x", Level: ReuseGuidance, Status: StatusSourceOnly}}
		}},
		{"duplicate stage", func(in *UnitAssessmentInput) {
			in.Stages = []StageState{liveState(StageConnectivity, ReuseDeterministic), liveState(StageConnectivity, ReuseDeterministic)}
		}},
		{"bad level", func(in *UnitAssessmentInput) {
			in.Stages = []StageState{{Stage: StageConnectivity, Level: "magic", Status: StatusLiveVerified}}
		}},
		{"bad status", func(in *UnitAssessmentInput) {
			in.Stages = []StageState{{Stage: StageConnectivity, Level: ReuseGuidance, Status: "verified"}}
		}},
		{"deterministic on unsupported stage", func(in *UnitAssessmentInput) {
			in.Stages = []StageState{{Stage: StageSelection, Level: ReuseDeterministic, Status: StatusLiveVerified, Available: true, ConsumerSupported: true}}
		}},
		{"deterministic on readback", func(in *UnitAssessmentInput) {
			in.Stages = []StageState{{Stage: StageReadbackDiff, Level: ReuseDeterministic, Status: StatusLiveVerified, Available: true, ConsumerSupported: true}}
		}},
		{"bad requested stage", func(in *UnitAssessmentInput) { in.RequestedStages = []Stage{"x"} }},
		{"bad binding stage", func(in *UnitAssessmentInput) { in.Bindings = map[Stage]BindingState{"x": BindingBound} }},
		{"bad binding state", func(in *UnitAssessmentInput) { in.Bindings = map[Stage]BindingState{StageConnectivity: "maybe"} }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := base()
			tc.mutate(&in)
			if _, err := AssessUnit(in); err == nil {
				t.Fatal("AssessUnit accepted invalid input")
			}
		})
	}
	// Empty unit with no stages returns no-deterministic-stage unknown.
	in := base()
	res, err := AssessUnit(in)
	if err != nil {
		t.Fatal(err)
	}
	if res.Overall != VerdictUnknown || !hasReason(res.OverallReasons, "no-deterministic-stage") {
		t.Fatalf("empty unit result = %+v", res)
	}
}

func TestStageVerdictHelper(t *testing.T) {
	in := baseUnitInput()
	in.Predicates = mustTestPredicates(t, `[{"id":"rail-3v3","kind":"eq","lhs":"target.supply.3v3","rhs":true}]`)
	in.Facts = mustTestFacts(t, testFactsJSON)
	res, err := AssessUnit(in)
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := StageVerdict(res, StageConnectivity); !ok || v != VerdictCompatible {
		t.Fatalf("StageVerdict connectivity = %s %v", v, ok)
	}
	if _, ok := StageVerdict(res, StageRouting); ok {
		t.Fatal("guidance stage must not have a deterministic verdict entry")
	}
}
