package app

import (
	"io"
	"sort"

	"github.com/spf13/cobra"
	"github.com/zhoushoujianwork/easyeda-agent/internal/designmemory"
)

type memorySchemaSection struct {
	Name           string                   `json:"name"`
	Description    string                   `json:"description"`
	DocumentSchema map[string]any           `json:"documentSchema,omitempty"`
	Template       any                      `json:"template,omitempty"`
	Fields         []designmemory.FactField `json:"fields,omitempty"`
	AcceptedUnits  map[string][]string      `json:"acceptedUnits,omitempty"`
	Kinds          []string                 `json:"kinds,omitempty"`
	Limits         map[string]int           `json:"limits,omitempty"`
	Notes          []string                 `json:"notes,omitempty"`
}

func memorySimpleObjectSchema(keys ...string) map[string]any {
	props := map[string]any{
		"schemaVersion": map[string]any{"type": "integer", "const": 1},
	}
	for _, k := range keys {
		props[k] = map[string]any{"description": "see deterministic P0 memory design and section notes"}
	}
	return map[string]any{
		"$schema":              "https://json-schema.org/draft/2020-12/schema",
		"type":                 "object",
		"required":             []string{"schemaVersion"},
		"properties":           props,
		"additionalProperties": false,
	}
}

func memorySchemaCatalog() map[string]memorySchemaSection {
	catalog := map[string]memorySchemaSection{}
	add := func(s memorySchemaSection) { catalog[s.Name] = s }

	catalog["target-facts"] = memorySchemaSection{
		Name:        "target-facts",
		Description: "Controlled target facts document consumed by match/reuse-plan predicate evaluation.",
		DocumentSchema: map[string]any{
			"$schema":  "https://json-schema.org/draft/2020-12/schema",
			"type":     "object",
			"required": []string{"schemaVersion", "facts"},
			"properties": map[string]any{
				"schemaVersion": map[string]any{"type": "integer", "const": 1},
				"facts": map[string]any{
					"type":     "object",
					"required": []string{},
					"properties": func() map[string]any {
						p := map[string]any{}
						for _, f := range designmemory.FactVocabulary() {
							prop := map[string]any{"description": f.Description}
							switch f.Kind {
							case designmemory.FactBool:
								prop["type"] = "boolean"
							case designmemory.FactInt:
								prop["type"] = "integer"
							case designmemory.FactEnum:
								prop["type"] = "string"
								prop["enum"] = f.Enum
							case designmemory.FactQuantity:
								prop["type"] = "object"
								prop["required"] = []string{"value", "unit"}
								prop["properties"] = map[string]any{
									"value": map[string]any{"type": []string{"number", "string"}},
									"unit":  map[string]any{"type": "string"},
								}
								prop["additionalProperties"] = false
							}
							p[f.Path] = prop
						}
						return p
					}(),
					"additionalProperties": false,
				},
			},
			"additionalProperties": false,
		},
		Fields: designmemory.FactVocabulary(),
		AcceptedUnits: map[string][]string{
			designmemory.UnitUm:   designmemory.QuantityInputUnits(designmemory.UnitUm),
			designmemory.UnitMdeg: designmemory.QuantityInputUnits(designmemory.UnitMdeg),
			designmemory.UnitMV:   designmemory.QuantityInputUnits(designmemory.UnitMV),
			designmemory.UnitMA:   designmemory.QuantityInputUnits(designmemory.UnitMA),
			designmemory.UnitRaw:  designmemory.QuantityInputUnits(designmemory.UnitRaw),
		},
		Template: map[string]any{
			"schemaVersion": 1,
			"facts": map[string]any{
				"target.board.copperLayers": 2,
				"target.supply.3v3":         true,
				"target.supply.3v3.currentMaxMa": map[string]any{
					"value": 500, "unit": "mA",
				},
			},
		},
		Notes: []string{
			"Canonical paths always use the target.* prefix; unknown fields are rejected, absent fields evaluate to unknown.",
			"Quantity facts require {value, unit}; conversion is exact rational to integer base units (um, mV, mA, mdeg, raw); non-whole values are rejected.",
			"Facts enforce field ranges; predicate thresholds use the same unit conversion without fact range limits.",
		},
	}

	catalog["predicates"] = memorySchemaSection{
		Name:        "predicates",
		Description: "Closed declarative predicate grammar and typed literal rules for reuse preconditions.",
		DocumentSchema: map[string]any{
			"$schema": "https://json-schema.org/draft/2020-12/schema",
			"type":    "array",
			"items": map[string]any{
				"type":     "object",
				"required": []string{"kind"},
				"properties": map[string]any{
					"id":         map[string]any{"type": "string"},
					"kind":       map[string]any{"type": "string", "enum": designmemory.PredicateKinds()},
					"lhs":        map[string]any{"type": "string"},
					"rhs":        map[string]any{"description": "typed literal or array for in"},
					"min":        map[string]any{"description": "typed lower bound for range"},
					"max":        map[string]any{"description": "typed upper bound for range"},
					"predicates": map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
					"predicate":  map[string]any{"type": "object"},
					"required":   map[string]any{"type": "boolean", "default": true},
				},
				"additionalProperties": false,
			},
		},
		Kinds: designmemory.PredicateKinds(),
		Limits: map[string]int{
			"maxDepth": designmemory.PredicateMaxDepth(),
			"maxNodes": designmemory.PredicateMaxNodes(),
		},
		Template: []any{
			map[string]any{"id": "rail-3v3", "kind": "eq", "lhs": "target.supply.3v3", "rhs": true},
			map[string]any{"id": "current-le-500", "kind": "lte", "lhs": "target.supply.3v3.currentMaxMa", "rhs": map[string]any{"value": 500, "unit": "mA"}},
		},
		Notes: []string{
			"required defaults to true; optional predicates are reported but never block.",
			"Quantities use typed {value, unit}; bool/int/enum use their JSON types; in is a non-empty array; range uses min/max inclusive.",
			"allOf/anyOf use non-empty predicates; not uses one predicate; unknown fields, scripts and unregistered lhs are rejected at compile time.",
			"Three-valued logic: missing fact is unknown; false dominates unknown in allOf/required aggregate; unknown dominates true in anyOf.",
		},
	}

	add(memorySchemaSection{
		Name:           "manifest",
		Description:    "Record manifest: identity, six stage entries, auxiliary entries, compatibility, links and provenance.",
		DocumentSchema: memorySimpleObjectSchema("schemaVersion", "kind", "id", "title", "recordStatus", "stages", "auxiliary", "compatibility", "links", "completeness", "provenance"),
		Template: map[string]any{
			"schemaVersion": 1, "kind": "design-memory", "id": "dm_0000000000000000", "title": "",
			"recordStatus": "incomplete", "stages": map[string]any{}, "auxiliary": map[string]any{},
			"compatibility": map[string]any{"recordSchema": 1, "tools": map[string]any{}},
			"links":         map[string]any{"parts": []any{}, "blocks": []any{}, "derivedFrom": []any{}, "supersedes": []any{}},
			"completeness":  map[string]any{"gaps": []any{}},
			"provenance":    map[string]any{"capturedAt": "", "sealedAt": "", "captureId": "", "sanitized": true},
		},
		Notes: []string{"Content ID is derived from canonical semantic content; volatile provenance/status/attestation fields are excluded."},
	})
	add(memorySchemaSection{
		Name: "requirements", Description: "Normalized requirements; optional targetFacts carries the target-facts map used by match/reuse-plan.",
		DocumentSchema: memorySimpleObjectSchema("schemaVersion", "source", "constraints", "interfaces", "mechanical", "manufacturing", "openItems", "tags", "targetFacts"),
		Template: map[string]any{
			"schemaVersion": 1, "source": map[string]any{"kind": "brief", "sha256": "", "origin": ""},
			"constraints": []any{}, "interfaces": []any{}, "mechanical": []any{}, "manufacturing": []any{},
			"openItems": []any{}, "tags": []any{},
		},
		Notes: []string{"Constraint asserts use registered target.* paths and the same typed literal rules as predicates.", "origins are explicit/clarified/assumed; assumed constraints must be rechecked on reuse."},
	})
	add(memorySchemaSection{
		Name: "selection", Description: "Part selection decisions, rationale, preconditions and rejected alternatives.",
		DocumentSchema: memorySimpleObjectSchema("schemaVersion", "components"),
		Template:       map[string]any{"schemaVersion": 1, "components": []any{}},
		Notes:          []string{"rationaleStatus is recorded/partial/unrecorded; never fabricate missing rationale."},
	})
	add(memorySchemaSection{
		Name: "connectivity", Description: "Role/slot normalized Connectivity IR subset without geometry or runtime IDs.",
		DocumentSchema: memorySimpleObjectSchema("schemaVersion", "source", "components", "pins", "nets", "pinNet", "modules"),
		Template:       map[string]any{"schemaVersion": 1, "components": []any{}, "pins": []any{}, "nets": []any{}, "pinNet": []any{}, "modules": []any{}},
		Notes:          []string{"NC and known unconnected states are preserved; role IDs are the reusable keys."},
	})
	add(memorySchemaSection{
		Name: "layout-plan", Description: "Layout plan parameters separated from provenance-only instance geometry.",
		DocumentSchema: memorySimpleObjectSchema("schemaVersion", "schematic", "pcb"),
		Template: map[string]any{
			"schemaVersion": 1,
			"schematic":     map[string]any{"parameters": map[string]any{}, "solver": map[string]any{}, "checks": map[string]any{}},
			"pcb":           map[string]any{"parameters": map[string]any{}, "solver": map[string]any{}, "checks": map[string]any{}},
		},
		Notes: []string{"pcb.instance is provenance only and must never enter reuse plans or deterministic consumers."},
	})
	add(memorySchemaSection{
		Name: "routing", Description: "Routing rule snapshot, deterministic strategy inputs, per-net result summary and evidence refs.",
		DocumentSchema: memorySimpleObjectSchema("schemaVersion", "rules", "strategy", "result"),
		Template:       map[string]any{"schemaVersion": 1, "rules": map[string]any{}, "strategy": map[string]any{}, "result": map[string]any{}},
	})
	add(memorySchemaSection{
		Name: "readback-diff", Description: "Save/reload/fresh-readback checkpoint, independent diff coverage and checks.",
		DocumentSchema: memorySimpleObjectSchema("schemaVersion", "targetSha256", "checkpoint", "diff", "checks"),
		Template:       map[string]any{"schemaVersion": 1, "targetSha256": "", "checkpoint": map[string]any{}, "diff": map[string]any{}, "checks": map[string]any{}},
		Notes:          []string{"saved must be boolean true; reload.completed, freshReadback.sha256 and diff.matched are required for live-verified."},
	})
	add(memorySchemaSection{
		Name: "units", Description: "Reusable module/decision/board units with stage references, reuse levels and preconditions.",
		DocumentSchema: memorySimpleObjectSchema("schemaVersion", "units"),
		Template:       map[string]any{"schemaVersion": 1, "units": []any{}},
		Notes:          []string{"reuseLevels: deterministic (connectivity/layout-plan/routing only), guidance, not-reusable; deterministic requires stageRefs entry."},
	})
	add(memorySchemaSection{
		Name: "reuse", Description: "Unit slots, closed predicates, adaptations and forbidden instance paths.",
		DocumentSchema: memorySimpleObjectSchema("schemaVersion", "slots", "stageReuse", "predicates", "adaptations", "forbidden"),
		Template: map[string]any{
			"schemaVersion": 1,
			"slots":         map[string]any{"components": []any{}, "nets": []any{}},
			"stageReuse":    map[string]any{},
			"predicates":    []any{},
			"adaptations":   []any{},
			"forbidden":     []any{},
		},
		Notes: []string{"Predicates follow the closed predicates section; adaptations may have stage and optional typed when predicate."},
	})
	add(memorySchemaSection{
		Name: "decisions", Description: "Cross-stage trade-offs with chosen option, rationale, preconditions and rejected alternatives.",
		DocumentSchema: memorySimpleObjectSchema("schemaVersion", "decisions"),
		Template:       map[string]any{"schemaVersion": 1, "decisions": []any{}},
	})
	add(memorySchemaSection{
		Name: "pitfalls", Description: "Observed failure symptom, cause, fix, applicability predicates and evidence refs.",
		DocumentSchema: memorySimpleObjectSchema("schemaVersion", "pitfalls"),
		Template:       map[string]any{"schemaVersion": 1, "pitfalls": []any{}},
	})
	add(memorySchemaSection{
		Name: "evidence", Description: "Evidence proofs, tool versions and artifact hashes; artifacts live in the separate evidence store.",
		DocumentSchema: memorySimpleObjectSchema("schemaVersion", "proofs"),
		Template:       map[string]any{"schemaVersion": 1, "proofs": []any{}},
		Notes:          []string{"No local paths or storage markers are stored in evidence.json."},
	})
	add(memorySchemaSection{
		Name: "attestation", Description: "Curator review metadata; accepted only from builtin or trusted-library origins and excluded from content ID.",
		DocumentSchema: memorySimpleObjectSchema("schemaVersion", "curator", "reviewRef", "reviewedAt", "sourceRecordId", "sourceVersion", "reviewedSha256", "notes"),
		Template:       map[string]any{"schemaVersion": 1, "curator": "", "reviewRef": "", "reviewedAt": "", "sourceRecordId": "", "sourceVersion": "", "reviewedSha256": "", "notes": ""},
	})
	return catalog
}

func newMemorySchemaCmd(stdout io.Writer) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "schema [section]",
		Short: "Output JSON Schema, field vocabulary, templates and rules for a memory section",
		Long: `Offline, read-only schema command for the frozen P0 memory interfaces.

Without an argument it lists available section names. With a section it prints
the machine-readable document schema, template and notes. target-facts and
predicates describe the controlled target facts vocabulary and closed typed
predicate grammar directly from internal/designmemory.`,
		Example: `  easyeda memory schema
  easyeda memory schema target-facts
  easyeda memory schema predicates
  easyeda memory schema reuse
  easyeda memory schema requirements`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			catalog := memorySchemaCatalog()
			if len(args) == 0 {
				names := make([]string, 0, len(catalog))
				for n := range catalog {
					names = append(names, n)
				}
				sort.Strings(names)
				overview := map[string]any{"schemaVersion": 1, "sections": names}
				return memoryWriteJSON(stdout, overview)
			}
			name := args[0]
			sec, ok := catalog[name]
			if !ok {
				names := make([]string, 0, len(catalog))
				for n := range catalog {
					names = append(names, n)
				}
				sort.Strings(names)
				return memoryFormatError("unknown schema section %q (available: %v)", name, names)
			}
			return memoryWriteJSON(stdout, map[string]any{
				"schemaVersion": 1,
				"section":       sec,
			})
		},
	}
	return cmd
}
