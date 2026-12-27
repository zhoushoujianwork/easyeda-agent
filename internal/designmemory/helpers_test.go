package designmemory

import (
	"strings"
	"testing"
)

const testFactsJSON = `{
  "schemaVersion": 1,
  "facts": {
    "target.board.copperLayers": 2,
    "target.board.outline.mode": "adjustable",
    "target.board.sizeMm.width": {"value": 40, "unit": "mm"},
    "target.board.sizeMm.height": {"value": 30, "unit": "mm"},
    "target.board.thicknessMm": {"value": 1.6, "unit": "mm"},
    "target.supply.3v3": true,
    "target.supply.3v3.currentMaxMa": {"value": 0.4, "unit": "A"},
    "target.supply.vin.maxVoltage": {"value": 5, "unit": "V"},
    "target.requirements.lowNoiseLdo": false,
    "target.interfaces.usb": true
  }
}`

func mustTestFacts(t *testing.T, raw string) *Facts {
	t.Helper()
	f, err := ParseFactsJSON([]byte(raw))
	if err != nil {
		t.Fatalf("ParseFactsJSON: %v", err)
	}
	return f
}

func mustTestPredicates(t *testing.T, raw string) []*CompiledPredicate {
	t.Helper()
	p, err := ParsePredicates([]byte(raw))
	if err != nil {
		t.Fatalf("ParsePredicates: %v", err)
	}
	return p
}

func hasReason(reasons []string, want string) bool {
	for _, r := range reasons {
		if r == want || strings.Contains(r, want) {
			return true
		}
	}
	return false
}
