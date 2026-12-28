package designmemory

import (
	"fmt"
	"strings"
	"testing"
)

func TestFactVocabularyControlled(t *testing.T) {
	vocab := FactVocabulary()
	if len(vocab) < 10 {
		t.Fatalf("expected a useful P0 vocabulary, got %d fields", len(vocab))
	}
	seen := map[string]bool{}
	prev := ""
	for _, f := range vocab {
		if !strings.HasPrefix(f.Path, "target.") {
			t.Errorf("field %q lacks target. prefix", f.Path)
		}
		if seen[f.Path] {
			t.Errorf("duplicate fact field %q", f.Path)
		}
		seen[f.Path] = true
		if f.Path <= prev {
			t.Errorf("vocabulary not sorted: %q after %q", f.Path, prev)
		}
		prev = f.Path
		if f.Description == "" {
			t.Errorf("field %s has no description", f.Path)
		}
		switch f.Kind {
		case FactQuantity:
			units := QuantityInputUnits(f.Unit)
			found := false
			for _, u := range units {
				if u == f.Unit {
					found = true
				}
			}
			if f.Unit == "" || !found {
				t.Errorf("field %s canonical unit %q not in accepted inputs %v", f.Path, f.Unit, units)
			}
		case FactEnum:
			if len(f.Enum) == 0 {
				t.Errorf("enum field %s has no values", f.Path)
			}
		}
	}
	// Returned vocabulary must be a copy.
	vocab[0].Path = "mutated"
	if _, ok := LookupFactField("mutated"); ok {
		t.Fatal("FactVocabulary returned mutable internal storage")
	}
	for _, must := range []string{
		"target.board.copperLayers", "target.board.outline.mode",
		"target.supply.3v3", "target.supply.3v3.currentMaxMa",
		"target.requirements.lowNoiseLdo", "target.parts.hasBga",
	} {
		if _, ok := LookupFactField(must); !ok {
			t.Errorf("missing required P0 fact %s", must)
		}
	}
}

func TestParseFactsUnitsAndValues(t *testing.T) {
	f := mustTestFacts(t, testFactsJSON)
	checks := []struct {
		path string
		kind FactKind
		int  int64
		unit string
		bool bool
		enum string
	}{
		{"target.board.copperLayers", FactInt, 2, "", false, ""},
		{"target.board.outline.mode", FactEnum, 0, "", false, "adjustable"},
		{"target.board.sizeMm.width", FactQuantity, 40000, UnitUm, false, ""},
		{"target.board.sizeMm.height", FactQuantity, 30000, UnitUm, false, ""},
		{"target.board.thicknessMm", FactQuantity, 1600, UnitUm, false, ""},
		{"target.supply.3v3", FactBool, 0, "", true, ""},
		{"target.supply.3v3.currentMaxMa", FactQuantity, 400, UnitMA, false, ""},
		{"target.supply.vin.maxVoltage", FactQuantity, 5000, UnitMV, false, ""},
	}
	for _, tc := range checks {
		v, ok := f.Get(tc.path)
		if !ok {
			t.Fatalf("missing %s", tc.path)
		}
		if v.Kind != tc.kind || v.Int != tc.int || v.Unit != tc.unit || v.Bool != tc.bool || v.Enum != tc.enum {
			t.Errorf("%s = %+v, want kind=%s int=%d unit=%s bool=%v enum=%s",
				tc.path, v, tc.kind, tc.int, tc.unit, tc.bool, tc.enum)
		}
	}
	if _, ok := f.Get("target.supply.5v0"); ok {
		t.Fatal("absent fact must not be reported present")
	}
	var nilFacts *Facts
	if _, ok := nilFacts.Get("target.supply.3v3"); ok || nilFacts.Paths() != nil {
		t.Fatal("nil Facts must be safe and empty")
	}
}

func TestParseFactsExactDecimalConversion(t *testing.T) {
	raw := `{"schemaVersion":1,"facts":{
	  "target.board.sizeMm.width":{"value":"12.345","unit":"mm"},
	  "target.supply.vin.maxVoltage":{"value":3.3,"unit":"V"},
	  "target.supply.3v3.currentMaxMa":{"value":"0.125","unit":"A"}
	}}`
	f := mustTestFacts(t, raw)
	for path, want := range map[string]int64{
		"target.board.sizeMm.width":      12345,
		"target.supply.vin.maxVoltage":   3300,
		"target.supply.3v3.currentMaxMa": 125,
	} {
		v, ok := f.Get(path)
		if !ok || v.Int != want {
			t.Errorf("%s = %+v (ok=%v), want %d", path, v, ok, want)
		}
	}
}

func TestParseFactsErrors(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{"invalid json", `{`},
		{"trailing value", `{"schemaVersion":1,"facts":{}} {}`},
		{"wrong schema", `{"schemaVersion":2,"facts":{}}`},
		{"missing facts", `{"schemaVersion":1}`},
		{"null facts", `{"schemaVersion":1,"facts":null}`},
		{"unknown top field", `{"schemaVersion":1,"facts":{},"extra":1}`},
		{"unknown fact", `{"schemaVersion":1,"facts":{"target.wish":true}}`},
		{"bool wrong type", `{"schemaVersion":1,"facts":{"target.supply.3v3":"yes"}}`},
		{"int non integer", `{"schemaVersion":1,"facts":{"target.board.copperLayers":2.5}}`},
		{"int string", `{"schemaVersion":1,"facts":{"target.board.copperLayers":"2"}}`},
		{"int out of range low", `{"schemaVersion":1,"facts":{"target.board.copperLayers":0}}`},
		{"int out of range high", `{"schemaVersion":1,"facts":{"target.board.copperLayers":65}}`},
		{"enum invalid", `{"schemaVersion":1,"facts":{"target.board.outline.mode":"round"}}`},
		{"enum wrong type", `{"schemaVersion":1,"facts":{"target.board.outline.mode":true}}`},
		{"quantity bare number", `{"schemaVersion":1,"facts":{"target.board.sizeMm.width":40}}`},
		{"quantity missing unit", `{"schemaVersion":1,"facts":{"target.board.sizeMm.width":{"value":40}}}`},
		{"quantity missing value", `{"schemaVersion":1,"facts":{"target.board.sizeMm.width":{"unit":"mm"}}}`},
		{"quantity unknown key", `{"schemaVersion":1,"facts":{"target.board.sizeMm.width":{"value":40,"unit":"mm","x":1}}}`},
		{"quantity bad unit", `{"schemaVersion":1,"facts":{"target.board.sizeMm.width":{"value":40,"unit":"cm"}}}`},
		{"quantity non whole base", `{"schemaVersion":1,"facts":{"target.board.sizeMm.width":{"value":0.0001,"unit":"mm"}}}`},
		{"quantity not number", `{"schemaVersion":1,"facts":{"target.board.sizeMm.width":{"value":true,"unit":"mm"}}}`},
		{"quantity out of range low", `{"schemaVersion":1,"facts":{"target.board.sizeMm.width":{"value":0.5,"unit":"mm"}}}`},
		{"quantity out of range high", `{"schemaVersion":1,"facts":{"target.board.sizeMm.width":{"value":3,"unit":"m"}}}`},
		{"quantity overflow", `{"schemaVersion":1,"facts":{"target.supply.vin.maxVoltage":{"value":"999999999999999999999999","unit":"V"}}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseFactsJSON([]byte(tc.raw)); err == nil {
				t.Fatalf("ParseFactsJSON accepted invalid input: %s", tc.raw)
			}
		})
	}
}

func TestParseQuantityLiteralDoesNotEnforceFactRange(t *testing.T) {
	field, ok := LookupFactField("target.board.sizeMm.width")
	if !ok {
		t.Fatal("missing width field")
	}
	got, err := ParseQuantity(field, []byte(`{"value":0.5,"unit":"mm"}`))
	if err != nil {
		t.Fatalf("predicate literal should not be bound by fact range: %v", err)
	}
	if got != 500 {
		t.Fatalf("quantity = %d, want 500", got)
	}
	if _, err := ParseQuantity(field, []byte(`{"value":15,"unit":"mm"}`)); err != nil {
		t.Fatalf("literal 15mm should convert: %v", err)
	}
	if _, err := ParseQuantity(field, []byte(`15`)); err == nil {
		t.Fatal("bare number must be rejected")
	}
	if units := QuantityInputUnits(UnitUm); fmt.Sprint(units) != "[mm um]" {
		t.Fatalf("unexpected unit list %v", units)
	}
}
