package app

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/zhoushoujianwork/easyeda-agent/internal/designmemory"
)

type memoryUnit struct {
	ID              string            `json:"id"`
	Kind            string            `json:"kind"`
	Title           string            `json:"title"`
	BlockRef        json.RawMessage   `json:"blockRef,omitempty"`
	RequirementRefs []string          `json:"requirementRefs,omitempty"`
	StageRefs       map[string]any    `json:"stageRefs,omitempty"`
	ReuseLevels     map[string]string `json:"reuseLevels,omitempty"`
	Preconditions   []string          `json:"preconditions,omitempty"`
}

type memoryUnitsDoc struct {
	SchemaVersion int          `json:"schemaVersion"`
	Units         []memoryUnit `json:"units"`
}

func memoryParseUnitsDoc(raw []byte) (*memoryUnitsDoc, error) {
	var doc memoryUnitsDoc
	if err := memoryDecodeStrict(raw, &doc); err != nil {
		return nil, err
	}
	if doc.SchemaVersion != 1 {
		return nil, fmt.Errorf("unsupported schemaVersion %d", doc.SchemaVersion)
	}
	if len(doc.Units) == 0 {
		return nil, fmt.Errorf("units must not be empty")
	}
	seen := map[string]bool{}
	for i := range doc.Units {
		u := &doc.Units[i]
		if strings.TrimSpace(u.ID) == "" {
			return nil, fmt.Errorf("unit[%d]: id is required", i)
		}
		if seen[u.ID] {
			return nil, fmt.Errorf("duplicate unit id %q", u.ID)
		}
		seen[u.ID] = true
		if !designmemory.ValidUnitKind(designmemory.UnitKind(u.Kind)) {
			return nil, fmt.Errorf("unit %s: invalid kind %q", u.ID, u.Kind)
		}
		if strings.TrimSpace(u.Title) == "" {
			return nil, fmt.Errorf("unit %s: title is required", u.ID)
		}
		if len(u.ReuseLevels) == 0 {
			return nil, fmt.Errorf("unit %s: reuseLevels is required", u.ID)
		}
		for stage, level := range u.ReuseLevels {
			if !designmemory.ValidStage(designmemory.Stage(stage)) {
				return nil, fmt.Errorf("unit %s: invalid stage %q in reuseLevels", u.ID, stage)
			}
			if !designmemory.ValidReuseLevel(designmemory.ReuseLevel(level)) {
				return nil, fmt.Errorf("unit %s: invalid reuseLevel %q for stage %s", u.ID, level, stage)
			}
			if designmemory.ReuseLevel(level) == designmemory.ReuseDeterministic && !designmemory.StageSupportsDeterministic(designmemory.Stage(stage)) {
				return nil, fmt.Errorf("unit %s: stage %s cannot declare deterministic reuse level", u.ID, stage)
			}
			if designmemory.ReuseLevel(level) == designmemory.ReuseDeterministic {
				if _, ok := u.StageRefs[stage]; !ok {
					return nil, fmt.Errorf("unit %s: deterministic stage %s has no stageRefs entry", u.ID, stage)
				}
			}
		}
		for stage := range u.StageRefs {
			if !designmemory.ValidStage(designmemory.Stage(stage)) {
				return nil, fmt.Errorf("unit %s: invalid stage %q in stageRefs", u.ID, stage)
			}
		}
	}
	return &doc, nil
}

type memoryAdaptation struct {
	ID     string                  `json:"id"`
	Kind   string                  `json:"kind"`
	Slot   string                  `json:"slot,omitempty"`
	Stage  string                  `json:"stage,omitempty"`
	Effect string                  `json:"effect,omitempty"`
	When   *designmemory.Predicate `json:"when,omitempty"`

	compiledWhen *designmemory.CompiledPredicate
}

type memoryReuseComponentSlot struct {
	ID        string              `json:"id"`
	Required  bool                `json:"required,omitempty"`
	PartClass string              `json:"partClass,omitempty"`
	PinRoles  map[string][]string `json:"pinRoles,omitempty"`
}

type memoryReuseNetSlot struct {
	ID    string `json:"id"`
	Role  string `json:"role,omitempty"`
	Scope string `json:"scope,omitempty"`
}

type memoryReuseDoc struct {
	SchemaVersion int `json:"schemaVersion"`
	Slots         struct {
		Components []memoryReuseComponentSlot `json:"components,omitempty"`
		Nets       []memoryReuseNetSlot       `json:"nets,omitempty"`
	} `json:"slots"`
	StageReuse  map[string]string        `json:"stageReuse,omitempty"`
	Predicates  []designmemory.Predicate `json:"predicates"`
	Adaptations []memoryAdaptation       `json:"adaptations,omitempty"`
	Forbidden   []string                 `json:"forbidden,omitempty"`

	compiledPredicates []*designmemory.CompiledPredicate
}

func memoryParseReuseDoc(raw []byte) (*memoryReuseDoc, error) {
	var doc memoryReuseDoc
	if err := memoryDecodeStrict(raw, &doc); err != nil {
		return nil, err
	}
	if doc.SchemaVersion != 1 {
		return nil, fmt.Errorf("unsupported schemaVersion %d", doc.SchemaVersion)
	}
	compSeen := map[string]bool{}
	for i, c := range doc.Slots.Components {
		if strings.TrimSpace(c.ID) == "" {
			return nil, fmt.Errorf("slots.components[%d]: id is required", i)
		}
		if compSeen[c.ID] {
			return nil, fmt.Errorf("duplicate component slot %q", c.ID)
		}
		compSeen[c.ID] = true
	}
	netSeen := map[string]bool{}
	for i, n := range doc.Slots.Nets {
		if strings.TrimSpace(n.ID) == "" {
			return nil, fmt.Errorf("slots.nets[%d]: id is required", i)
		}
		if netSeen[n.ID] {
			return nil, fmt.Errorf("duplicate net slot %q", n.ID)
		}
		netSeen[n.ID] = true
	}
	for stage, level := range doc.StageReuse {
		if !designmemory.ValidStage(designmemory.Stage(stage)) {
			return nil, fmt.Errorf("stageReuse: invalid stage %q", stage)
		}
		if !designmemory.ValidReuseLevel(designmemory.ReuseLevel(level)) {
			return nil, fmt.Errorf("stageReuse: invalid level %q for %s", level, stage)
		}
		if designmemory.ReuseLevel(level) == designmemory.ReuseDeterministic && !designmemory.StageSupportsDeterministic(designmemory.Stage(stage)) {
			return nil, fmt.Errorf("stageReuse: stage %s cannot be deterministic", stage)
		}
	}
	compiled := make([]*designmemory.CompiledPredicate, 0, len(doc.Predicates))
	for i, p := range doc.Predicates {
		cp, err := designmemory.CompilePredicate(p)
		if err != nil {
			id := p.ID
			if id == "" {
				id = fmt.Sprintf("#%d", i)
			}
			return nil, fmt.Errorf("predicates[%s]: %w", id, err)
		}
		compiled = append(compiled, cp)
	}
	doc.compiledPredicates = compiled
	adaptSeen := map[string]bool{}
	for i := range doc.Adaptations {
		a := &doc.Adaptations[i]
		if strings.TrimSpace(a.ID) == "" {
			return nil, fmt.Errorf("adaptations[%d]: id is required", i)
		}
		if adaptSeen[a.ID] {
			return nil, fmt.Errorf("duplicate adaptation id %q", a.ID)
		}
		adaptSeen[a.ID] = true
		if strings.TrimSpace(a.Kind) == "" {
			return nil, fmt.Errorf("adaptation %s: kind is required", a.ID)
		}
		if a.Stage != "" && !designmemory.ValidStage(designmemory.Stage(a.Stage)) {
			return nil, fmt.Errorf("adaptation %s: invalid stage %q", a.ID, a.Stage)
		}
		if a.When != nil {
			cp, err := designmemory.CompilePredicate(*a.When)
			if err != nil {
				return nil, fmt.Errorf("adaptation %s when: %w", a.ID, err)
			}
			a.compiledWhen = cp
		}
	}
	// Stable order for deterministic output.
	sort.Slice(doc.Adaptations, func(i, j int) bool { return doc.Adaptations[i].ID < doc.Adaptations[j].ID })
	return &doc, nil
}

func memoryStringField(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	s, _ := m[key].(string)
	return s
}

func memoryStringSliceField(m map[string]any, key string) []string {
	if m == nil {
		return nil
	}
	arr, ok := m[key].([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, v := range arr {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
}
