package app

import "testing"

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
