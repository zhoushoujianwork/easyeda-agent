package designmemory

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
)

func TestCanonicalJSONDeterministic(t *testing.T) {
	v := map[string]any{
		"b": []any{"x", true},
		"a": 1,
		"z": map[string]any{"k": 2},
	}
	got, err := CanonicalJSON(v)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"a":1,"b":["x",true],"z":{"k":2}}`
	if string(got) != want {
		t.Fatalf("CanonicalJSON = %s, want %s", got, want)
	}
	got2, err := CanonicalJSON(v)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(got2) {
		t.Fatalf("canonical JSON not deterministic: %s vs %s", got, got2)
	}
}

func TestCanonicalJSONNoHTMLEscape(t *testing.T) {
	got, err := CanonicalJSON(map[string]string{"x": "a<b&c"})
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != `{"x":"a<b&c"}` {
		t.Fatalf("CanonicalJSON = %s", got)
	}
}

func TestCanonicalJSONRejectsFloats(t *testing.T) {
	cases := []struct {
		name string
		v    any
	}{
		{"float64", map[string]any{"x": 1.5}},
		{"float32", struct{ X float32 }{X: 1.0}},
		{"nested", map[string]any{"a": []any{1, 2.5}}},
		{"json number float", map[string]any{"x": json.Number("1.50")}},
		{"raw float", json.RawMessage(`{"x":3.14}`)},
		{"raw exponent", json.RawMessage(`1e3`)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := CanonicalJSON(tc.v); err == nil {
				t.Fatalf("CanonicalJSON accepted floating value %#v", tc.v)
			}
		})
	}
	if _, err := CanonicalJSON(map[string]any{"x": json.Number("12")}); err != nil {
		t.Fatalf("integer json.Number should be accepted: %v", err)
	}
	if _, err := CanonicalJSON(json.RawMessage(`{"x":12}`)); err != nil {
		t.Fatalf("integer raw JSON should be accepted: %v", err)
	}
}

func TestSemanticHashAndContentID(t *testing.T) {
	envelope := map[string]any{"schemaVersion": 1, "title": "ldo", "units": []any{"ldo-3v3"}}
	got, err := CanonicalJSON(envelope)
	if err != nil {
		t.Fatal(err)
	}
	wantBytes := sha256.Sum256(got)
	wantHash := hex.EncodeToString(wantBytes[:])
	hash, err := SemanticHash(envelope)
	if err != nil {
		t.Fatal(err)
	}
	if hash != wantHash {
		t.Fatalf("SemanticHash = %s, want %s", hash, wantHash)
	}
	id, err := ContentID(envelope)
	if err != nil {
		t.Fatal(err)
	}
	if id != "dm_"+wantHash[:16] {
		t.Fatalf("ContentID = %s, want dm_%s", id, wantHash[:16])
	}
	if !ValidRecordID(id) || len(id) != 19 {
		t.Fatalf("invalid content ID shape: %q", id)
	}
	// Different insertion order must yield the same ID.
	envelope2 := map[string]any{"units": []any{"ldo-3v3"}, "title": "ldo", "schemaVersion": 1}
	id2, err := ContentID(envelope2)
	if err != nil {
		t.Fatal(err)
	}
	if id != id2 {
		t.Fatalf("map order changed content ID: %s vs %s", id, id2)
	}
	if _, err := ContentID(map[string]any{"f": 0.5}); err == nil {
		t.Fatal("ContentID must reject floats")
	}
	if !ValidRecordID("dm_0123456789abcdef") || ValidRecordID("dm_0123456789ABCDEF") || ValidRecordID("dm_short") {
		t.Fatal("ValidRecordID shape check failed")
	}
	if IsLowerHex64(strings.Repeat("a", 64)) != true || IsLowerHex64(strings.Repeat("A", 64)) != false {
		t.Fatal("IsLowerHex64 check failed")
	}
}
