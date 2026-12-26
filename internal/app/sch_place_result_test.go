package app

import (
	"strings"
	"testing"
)

// #423: a placement whose rotation could not be stored as requested must fail
// the CLI exit even though the connector answered ok (the part is on canvas).
func TestSchPlaceResultErrorOnNotApplied(t *testing.T) {
	if err := schPlaceResultError(map[string]any{"primitiveId": "p1"}); err != nil {
		t.Fatalf("clean placement reported error: %v", err)
	}
	err := schPlaceResultError(map[string]any{"primitiveId": "p1", "notApplied": []any{map[string]any{"field": "rotation", "requested": 90.0, "readBack": 270.0}}})
	if err == nil {
		t.Fatal("uncorrected rotation accepted")
	}
}

func TestSchPageCreateResultError(t *testing.T) {
	if err := schPageCreateResultError(map[string]any{"pageUuid": "p2", "saved": true}); err != nil {
		t.Fatalf("clean create must pass: %v", err)
	}
	err := schPageCreateResultError(map[string]any{"pageUuid": "p2", "notApplied": []any{map[string]any{"field": "save", "reason": "host save returned false"}}})
	if err == nil || !strings.Contains(err.Error(), "sch save --doc p2") {
		t.Fatalf("unsaved page must fail with the save hint, got %v", err)
	}
}
