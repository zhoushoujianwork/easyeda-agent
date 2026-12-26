package designmemory

import (
	"strings"
	"testing"
)

func TestPredicatesEvaluateAllKinds(t *testing.T) {
	facts := mustTestFacts(t, testFactsJSON)
	preds := mustTestPredicates(t, `[
	  {"id":"layers","kind":"eq","lhs":"target.board.copperLayers","rhs":2},
	  {"id":"not-5v","kind":"ne","lhs":"target.supply.5v0","rhs":true,"required":false},
	  {"id":"current","kind":"lte","lhs":"target.supply.3v3.currentMaxMa","rhs":{"value":0.5,"unit":"A"}},
	  {"id":"layers-gte","kind":"gte","lhs":"target.board.copperLayers","rhs":2,"required":false},
	  {"id":"outline","kind":"in","lhs":"target.board.outline.mode","rhs":["fixed","adjustable"]},
	  {"id":"width","kind":"range","lhs":"target.board.sizeMm.width",
	   "min":{"value":30,"unit":"mm"},"max":{"value":50,"unit":"mm"}},
	  {"id":"usb","kind":"exists","lhs":"target.interfaces.usb","required":false},
	  {"id":"low-noise-false","kind":"eq","lhs":"target.requirements.lowNoiseLdo","rhs":true,"required":false},
	  {"id":"all","kind":"allOf","predicates":[
	    {"kind":"eq","lhs":"target.board.copperLayers","rhs":2},
	    {"kind":"anyOf","predicates":[
	      {"kind":"eq","lhs":"target.supply.3v3","rhs":true},
	      {"kind":"eq","lhs":"target.supply.5v0","rhs":true}
	    ]}
	  ]},
	  {"id":"not-fixed","kind":"not","predicate":{"kind":"eq","lhs":"target.board.outline.mode","rhs":"fixed"}}
	]`)
	rep := EvaluatePredicates(preds, facts)
	if rep.RequiredTruth != TruthTrue {
		t.Fatalf("RequiredTruth = %s, want true; results=%+v", rep.RequiredTruth, rep.Results)
	}
	byID := map[string]PredicateResult{}
	for _, r := range rep.Results {
		byID[r.ID] = r
	}
	wantTruth := map[string]Truth{
		"layers": TruthTrue, "not-5v": TruthUnknown, "current": TruthTrue,
		"layers-gte": TruthTrue, "outline": TruthTrue, "width": TruthTrue,
		"usb": TruthTrue, "low-noise-false": TruthFalse, "all": TruthTrue, "not-fixed": TruthTrue,
	}
	for id, want := range wantTruth {
		if got := byID[id].Truth; got != want {
			t.Errorf("predicate %s truth = %s, want %s (reason=%q)", id, got, want, byID[id].Reason)
		}
	}
	if byID["not-5v"].Required {
		t.Fatal("required:false was not preserved")
	}
	if byID["layers"].Required != true {
		t.Fatal("required defaults to true")
	}
}

func TestPredicatesUnknownAndRequiredAggregation(t *testing.T) {
	facts := mustTestFacts(t, testFactsJSON)
	// 3.3V rail is present, 5V rail is absent, current is 400mA.
	preds := mustTestPredicates(t, `[
	  {"id":"optional-missing","kind":"eq","lhs":"target.supply.5v0","rhs":true,"required":false},
	  {"id":"optional-false","kind":"eq","lhs":"target.requirements.lowNoiseLdo","rhs":true,"required":false}
	]`)
	rep := EvaluatePredicates(preds, facts)
	if rep.RequiredTruth != TruthTrue {
		t.Fatalf("optional predicates must not block: %+v", rep)
	}
	if rep.Results[0].Truth != TruthUnknown || !strings.Contains(rep.Results[0].Reason, "missing-fact:target.supply.5v0") {
		t.Fatalf("missing fact must be unknown: %+v", rep.Results[0])
	}
	if rep.Results[1].Truth != TruthFalse {
		t.Fatalf("present false fact must be false: %+v", rep.Results[1])
	}

	preds = mustTestPredicates(t, `[
	  {"id":"need-5v","kind":"eq","lhs":"target.supply.5v0","rhs":true},
	  {"id":"need-hi-current","kind":"gte","lhs":"target.supply.3v3.currentMaxMa","rhs":{"value":1,"unit":"A"}}
	]`)
	rep = EvaluatePredicates(preds, facts)
	if rep.RequiredTruth != TruthFalse {
		t.Fatalf("false + unknown required must aggregate to false, got %s (%+v)", rep.RequiredTruth, rep)
	}
	if len(rep.FailedRequired) != 1 || rep.FailedRequired[0] != "need-hi-current" {
		t.Fatalf("FailedRequired = %v", rep.FailedRequired)
	}
	if len(rep.UnknownRequired) != 1 || rep.UnknownRequired[0] != "need-5v" {
		t.Fatalf("UnknownRequired = %v", rep.UnknownRequired)
	}

	preds = mustTestPredicates(t, `[{"id":"missing-required","kind":"eq","lhs":"target.supply.5v0","rhs":true}]`)
	if rep = EvaluatePredicates(preds, facts); rep.RequiredTruth != TruthUnknown {
		t.Fatalf("missing required fact must be unknown, got %s", rep.RequiredTruth)
	}
	if rep = EvaluatePredicates(nil, facts); rep.RequiredTruth != TruthTrue {
		t.Fatalf("no predicates must be true, got %s", rep.RequiredTruth)
	}
}

func TestPredicatesThreeValuedComposites(t *testing.T) {
	facts := mustTestFacts(t, testFactsJSON)
	// helpers: true predicate layers eq 2; false predicate lowNoiseLdo eq true;
	// unknown predicate 5v0 eq true (fact absent).
	preds := mustTestPredicates(t, `[
	  {"id":"all-false-beats-unknown","kind":"allOf","predicates":[
	    {"kind":"eq","lhs":"target.supply.5v0","rhs":true},
	    {"kind":"eq","lhs":"target.requirements.lowNoiseLdo","rhs":true}
	  ]},
	  {"id":"all-unknown","kind":"allOf","predicates":[
	    {"kind":"eq","lhs":"target.supply.5v0","rhs":true},
	    {"kind":"eq","lhs":"target.board.copperLayers","rhs":2}
	  ]},
	  {"id":"any-true-beats-unknown","kind":"anyOf","predicates":[
	    {"kind":"eq","lhs":"target.board.copperLayers","rhs":2},
	    {"kind":"eq","lhs":"target.supply.5v0","rhs":true}
	  ]},
	  {"id":"any-unknown","kind":"anyOf","predicates":[
	    {"kind":"eq","lhs":"target.supply.5v0","rhs":true},
	    {"kind":"eq","lhs":"target.requirements.lowNoiseLdo","rhs":true}
	  ]},
	  {"id":"not-unknown","kind":"not","predicate":{"kind":"eq","lhs":"target.supply.5v0","rhs":true}},
	  {"id":"exists-missing","kind":"exists","lhs":"target.supply.5v0","required":false}
	]`)
	rep := EvaluatePredicates(preds, facts)
	got := map[string]Truth{}
	for _, r := range rep.Results {
		got[r.ID] = r.Truth
	}
	want := map[string]Truth{
		"all-false-beats-unknown": TruthFalse,
		"all-unknown":             TruthUnknown,
		"any-true-beats-unknown":  TruthTrue,
		"any-unknown":             TruthUnknown,
		"not-unknown":             TruthUnknown,
		"exists-missing":          TruthUnknown,
	}
	for id, w := range want {
		if got[id] != w {
			t.Errorf("%s = %s, want %s", id, got[id], w)
		}
	}
	if rep.RequiredTruth != TruthFalse {
		t.Fatalf("required aggregate = %s, want false", rep.RequiredTruth)
	}
}

func TestPredicateValidationErrors(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{"not array", `{}`},
		{"unknown kind", `[{"kind":"script","lhs":"target.board.copperLayers","rhs":2}]`},
		{"unknown field", `[{"kind":"eq","lhs":"target.wish","rhs":true}]`},
		{"missing lhs", `[{"kind":"eq","rhs":true}]`},
		{"missing rhs", `[{"kind":"eq","lhs":"target.board.copperLayers"}]`},
		{"bool wrong rhs", `[{"kind":"eq","lhs":"target.supply.3v3","rhs":1}]`},
		{"int float rhs", `[{"kind":"eq","lhs":"target.board.copperLayers","rhs":2.5}]`},
		{"int string rhs", `[{"kind":"eq","lhs":"target.board.copperLayers","rhs":"2"}]`},
		{"enum invalid rhs", `[{"kind":"eq","lhs":"target.board.outline.mode","rhs":"round"}]`},
		{"quantity bare rhs", `[{"kind":"lte","lhs":"target.supply.3v3.currentMaxMa","rhs":500}]`},
		{"quantity bad unit", `[{"kind":"lte","lhs":"target.supply.3v3.currentMaxMa","rhs":{"value":1,"unit":"V"}}]`},
		{"quantity non whole", `[{"kind":"lte","lhs":"target.board.sizeMm.width","rhs":{"value":0.0001,"unit":"mm"}}]`},
		{"lte bool", `[{"kind":"lte","lhs":"target.supply.3v3","rhs":true}]`},
		{"range on enum", `[{"kind":"range","lhs":"target.board.outline.mode","min":"fixed"}]`},
		{"range with rhs", `[{"kind":"range","lhs":"target.board.copperLayers","rhs":2}]`},
		{"range missing bounds", `[{"kind":"range","lhs":"target.board.copperLayers"}]`},
		{"range inverted", `[{"kind":"range","lhs":"target.board.copperLayers","min":4,"max":2}]`},
		{"eq with min", `[{"kind":"eq","lhs":"target.board.copperLayers","rhs":2,"min":1}]`},
		{"exists with rhs", `[{"kind":"exists","lhs":"target.supply.3v3","rhs":true}]`},
		{"empty allOf", `[{"kind":"allOf","predicates":[]}]`},
		{"allOf with lhs", `[{"kind":"allOf","lhs":"target.supply.3v3","predicates":[{"kind":"exists","lhs":"target.supply.3v3"}]}]`},
		{"not missing child", `[{"kind":"not"}]`},
		{"not with extra", `[{"kind":"not","rhs":true,"predicate":{"kind":"exists","lhs":"target.supply.3v3"}}]`},
		{"leaf with children", `[{"kind":"eq","lhs":"target.board.copperLayers","rhs":2,"predicates":[{"kind":"exists","lhs":"target.supply.3v3"}]}]`},
		{"in empty", `[{"kind":"in","lhs":"target.board.copperLayers","rhs":[]}]`},
		{"in not array", `[{"kind":"in","lhs":"target.board.copperLayers","rhs":2}]`},
		{"in bad item", `[{"kind":"in","lhs":"target.board.copperLayers","rhs":[2,3.5]}]`},
		{"unknown json field", `[{"kind":"eq","lhs":"target.board.copperLayers","rhs":2,"extra":1}]`},
		{"trailing json", `[] {}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParsePredicates([]byte(tc.raw)); err == nil {
				t.Fatalf("ParsePredicates accepted invalid predicate: %s", tc.raw)
			}
		})
	}
}

func TestPredicateDepthAndNodeLimits(t *testing.T) {
	// Nested not chain deeper than maxPredicateDepth.
	child := &Predicate{Kind: "exists", LHS: "target.supply.3v3"}
	for i := 0; i < maxPredicateDepth+2; i++ {
		child = &Predicate{Kind: "not", Predicate: child}
	}
	if _, err := CompilePredicate(*child); err == nil {
		t.Fatal("excessive nesting was accepted")
	}
	// Flat allOf with more nodes than maxPredicateNodes.
	kids := make([]Predicate, 0, maxPredicateNodes+2)
	for i := 0; i < maxPredicateNodes+2; i++ {
		kids = append(kids, Predicate{Kind: "exists", LHS: "target.supply.3v3"})
	}
	if _, err := CompilePredicate(Predicate{Kind: "allOf", Predicates: kids}); err == nil {
		t.Fatal("excessive node count was accepted")
	}
}

func TestPredicateRequiredFlagAndNilFacts(t *testing.T) {
	p, err := CompilePredicate(Predicate{Kind: "exists", LHS: "target.supply.3v3"})
	if err != nil {
		t.Fatal(err)
	}
	if !p.Required() || p.ID() != "" {
		t.Fatalf("default required/id wrong: required=%v id=%q", p.Required(), p.ID())
	}
	opt := false
	p2, err := CompilePredicate(Predicate{Kind: "exists", LHS: "target.supply.3v3", Required: &opt})
	if err != nil {
		t.Fatal(err)
	}
	if p2.Required() {
		t.Fatal("explicit required:false lost")
	}
	rep := EvaluatePredicates([]*CompiledPredicate{p}, nil)
	if rep.RequiredTruth != TruthUnknown {
		t.Fatalf("nil facts must yield unknown, got %s", rep.RequiredTruth)
	}
}
