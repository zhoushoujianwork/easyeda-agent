package app

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/zhoushoujianwork/easyeda-agent/internal/designmemory"
)

type memoryRequirementsQuery struct {
	Raw      []byte
	SHA256   string
	Doc      map[string]any
	Tags     []string
	Facts    *designmemory.Facts
	TextBlob string
}

func loadMemoryRequirements(path, factsPath string) (*memoryRequirementsQuery, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read requirements: %w", err)
	}
	parsed, err := memoryDecodeAny(raw)
	if err != nil {
		return nil, fmt.Errorf("requirements JSON: %w", err)
	}
	doc, ok := parsed.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("requirements: document must be a JSON object")
	}
	for _, issue := range memoryCheckTopKeys(memoryStageRequirements, doc) {
		return nil, fmt.Errorf("requirements: %s", issue)
	}
	if _, ok := doc["constraints"]; !ok {
		return nil, fmt.Errorf("requirements: constraints array is required")
	}
	q := &memoryRequirementsQuery{
		Raw:    raw,
		SHA256: memorySHA256Hex(raw),
		Doc:    doc,
		Tags:   memoryStringSliceField(doc, "tags"),
		Facts:  designmemory.EmptyFacts(),
	}
	if encoded, err := json.Marshal(doc); err == nil {
		q.TextBlob = strings.ToLower(string(encoded))
	}
	if factsPath != "" {
		factsRaw, err := os.ReadFile(factsPath)
		if err != nil {
			return nil, fmt.Errorf("read facts: %w", err)
		}
		facts, err := designmemory.ParseFactsJSON(factsRaw)
		if err != nil {
			return nil, fmt.Errorf("facts: %w", err)
		}
		q.Facts = facts
		return q, nil
	}
	if rawFacts, ok := doc["targetFacts"]; ok {
		m, ok := rawFacts.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("requirements: targetFacts must be an object")
		}
		wrapped, err := json.Marshal(map[string]any{"schemaVersion": 1, "facts": m})
		if err != nil {
			return nil, err
		}
		facts, err := designmemory.ParseFactsJSON(wrapped)
		if err != nil {
			return nil, fmt.Errorf("requirements targetFacts: %w", err)
		}
		q.Facts = facts
	}
	return q, nil
}

func memoryRequirementTagSet(q *memoryRequirementsQuery) map[string]bool {
	out := map[string]bool{}
	for _, t := range q.Tags {
		out[strings.ToLower(strings.TrimSpace(t))] = true
	}
	return out
}

func memoryRecordUnitsDoc(rec *memoryRecord) (*memoryUnitsDoc, error) {
	doc, ok := rec.Docs[memoryAuxUnits]
	if !ok {
		return nil, fmt.Errorf("record has no units document")
	}
	return memoryParseUnitsDoc(doc.Raw)
}

func memoryRecordReuseDoc(rec *memoryRecord) (*memoryReuseDoc, error) {
	doc, ok := rec.Docs[memoryAuxReuse]
	if !ok {
		return nil, fmt.Errorf("record has no reuse document")
	}
	return memoryParseReuseDoc(doc.Raw)
}

func memoryParseBindingsFile(path string, provided bool) (any, string, error) {
	if !provided {
		return nil, "", nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, "", fmt.Errorf("read bindings: %w", err)
	}
	v, err := memoryDecodeAny(raw)
	if err != nil {
		return nil, "", fmt.Errorf("bindings JSON: %w", err)
	}
	if _, ok := v.(map[string]any); !ok {
		return nil, "", fmt.Errorf("bindings must be a JSON object")
	}
	return v, memorySHA256Hex(raw), nil
}

// memoryBindingsForUnit returns the per-unit bindings object if the bindings
// file uses {"units": {unitId: {...}}}; otherwise the top-level object applies
// to the unit. A units map that exists without this unit yields an empty object
// so required slots are reported unbound.
func memoryBindingsForUnit(raw any, unitID string) map[string]any {
	m, ok := raw.(map[string]any)
	if !ok || m == nil {
		return nil
	}
	if unitsRaw, ok := m["units"]; ok {
		unitsMap, ok := unitsRaw.(map[string]any)
		if !ok {
			return nil
		}
		inner, ok := unitsMap[unitID]
		if !ok {
			return map[string]any{}
		}
		out, _ := inner.(map[string]any)
		if out == nil {
			return map[string]any{}
		}
		return out
	}
	return m
}

func memoryBindingStringMap(binding map[string]any, key string) map[string]string {
	out := map[string]string{}
	if binding == nil {
		return out
	}
	raw, ok := binding[key].(map[string]any)
	if !ok {
		return out
	}
	for k, v := range raw {
		if s, ok := v.(string); ok {
			out[k] = s
		}
	}
	return out
}

type memoryUnitEvaluation struct {
	Unit               memoryUnit
	Input              designmemory.UnitAssessmentInput
	Result             designmemory.VerdictResult
	PredicateReport    designmemory.PredicateReport
	ReuseDoc           *memoryReuseDoc
	Components         map[string]string
	Nets               map[string]string
	AppliedAdaptations []memoryAdaptation
}

func memorySortStagesByOrder(stages []string) []string {
	order := designmemory.AllStages()
	rank := map[string]int{}
	for i, s := range order {
		rank[string(s)] = i
	}
	out := append([]string(nil), stages...)
	sort.Slice(out, func(i, j int) bool { return rank[out[i]] < rank[out[j]] })
	return out
}

func memoryEvaluateUnit(rec *memoryRecord, unit memoryUnit, reuseDoc *memoryReuseDoc, facts *designmemory.Facts, requested []designmemory.Stage, bindingsRaw any, bindingsProvided bool) (*memoryUnitEvaluation, error) {
	// Binding state and maps for this unit.
	components := map[string]string{}
	nets := map[string]string{}
	bindingState := designmemory.BindingBound
	if bindingsProvided {
		bind := memoryBindingsForUnit(bindingsRaw, unit.ID)
		components = memoryBindingStringMap(bind, "components")
		nets = memoryBindingStringMap(bind, "nets")
		bindingState = designmemory.BindingBound
		for _, c := range reuseDoc.Slots.Components {
			if c.Required {
				if _, ok := components[c.ID]; !ok {
					bindingState = designmemory.BindingUnbound
					break
				}
			}
		}
		if bindingState == designmemory.BindingBound {
			for _, n := range reuseDoc.Slots.Nets {
				if _, ok := nets[n.ID]; !ok {
					bindingState = designmemory.BindingUnbound
					break
				}
			}
		}
	}

	// Adaptation conditions.
	applied := []memoryAdaptation{}
	for _, a := range reuseDoc.Adaptations {
		if a.Stage != "" {
			if level, ok := unit.ReuseLevels[a.Stage]; !ok || designmemory.ReuseLevel(level) != designmemory.ReuseDeterministic {
				continue
			}
		}
		applies := true
		if a.compiledWhen != nil {
			rep := designmemory.EvaluatePredicates([]*designmemory.CompiledPredicate{a.compiledWhen}, facts)
			if len(rep.Results) > 0 && rep.Results[0].Truth == designmemory.TruthFalse {
				applies = false
			}
		}
		if applies {
			applied = append(applied, a)
		}
	}

	stages := []designmemory.StageState{}
	for _, stage := range memorySortStagesByOrder(mapKeysReuseLevels(unit.ReuseLevels)) {
		level := designmemory.ReuseLevel(unit.ReuseLevels[stage])
		status := rec.StageStatuses[stage]
		available := status != designmemory.StatusMissing && status != designmemory.StatusIncomplete && status != ""
		state := designmemory.StageState{
			Stage:             designmemory.Stage(stage),
			Level:             level,
			Status:            status,
			Available:         available,
			ConsumerSupported: level == designmemory.ReuseDeterministic,
		}
		if level == designmemory.ReuseDeterministic {
			for _, a := range applied {
				if a.Stage == "" || a.Stage == stage {
					state.Adaptations = append(state.Adaptations, a.ID)
				}
			}
		}
		stages = append(stages, state)
	}
	guidance := make([]designmemory.GuidanceItem, 0, len(unit.Preconditions))
	for _, p := range unit.Preconditions {
		guidance = append(guidance, designmemory.GuidanceItem{Text: p})
	}
	bindings := map[designmemory.Stage]designmemory.BindingState{}
	for _, st := range stages {
		if st.Level == designmemory.ReuseDeterministic {
			bindings[st.Stage] = bindingState
		}
	}
	input := designmemory.UnitAssessmentInput{
		UnitID:          unit.ID,
		UnitKind:        designmemory.UnitKind(unit.Kind),
		Stages:          stages,
		RequestedStages: requested,
		Bindings:        bindings,
		Predicates:      reuseDoc.compiledPredicates,
		Facts:           facts,
		Guidance:        guidance,
	}
	res, err := designmemory.AssessUnit(input)
	if err != nil {
		return nil, fmt.Errorf("unit %s: %w", unit.ID, err)
	}
	return &memoryUnitEvaluation{
		Unit:               unit,
		Input:              input,
		Result:             res,
		PredicateReport:    designmemory.EvaluatePredicates(reuseDoc.compiledPredicates, facts),
		ReuseDoc:           reuseDoc,
		Components:         components,
		Nets:               nets,
		AppliedAdaptations: applied,
	}, nil
}

func mapKeysReuseLevels(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func memoryResolveRequestedStages(values []string) ([]designmemory.Stage, error) {
	var out []designmemory.Stage
	seen := map[designmemory.Stage]bool{}
	for _, raw := range memoryParseCSV(values) {
		st := designmemory.Stage(raw)
		if !designmemory.ValidStage(st) {
			return nil, fmt.Errorf("invalid --stage %q (expected requirements|selection|connectivity|layout-plan|routing|readback-diff)", raw)
		}
		if !seen[st] {
			seen[st] = true
			out = append(out, st)
		}
	}
	return out, nil
}

func memoryQueryContextSHA(reqSHA, connectivitySHA, bindingsSHA string) string {
	b, _ := designmemory.CanonicalJSON(map[string]any{
		"requirementsSha256": reqSHA,
		"connectivitySha256": connectivitySHA,
		"bindingsSha256":     bindingsSHA,
	})
	return memorySHA256Hex(b)
}
