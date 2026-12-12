package app

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestFilterSchListAttributes(t *testing.T) {
	raw := []byte(`{"ok":true,"result":{"documentUuid":"d1","components":[{"designator":"R4"}],"pagePrimitives":{"wires":[{}],"attributes":[
		{"primitiveId":"a1","Key":"Name","Value":"Board","X":0,"Y":-18,"ParentPrimitiveId":"sheet"},
		{"primitiveId":"a2","Key":"Designator","Value":"R4","X":10,"Y":5,"ParentPrimitiveId":"r4"},
		{"primitiveId":"a3","Key":"Tolerance","Value":"1%","X":10,"Y":5,"ParentPrimitiveId":"r4"},
		{"primitiveId":"a4","Key":"Designator","Value":"C17","X":735,"Y":350,"ParentPrimitiveId":"c17"}]}}}`)
	out, err := filterSchListAttributes(raw, []string{"a1"}, []string{"r4"})
	if err != nil {
		t.Fatal(err)
	}
	var env struct {
		OK     bool `json:"ok"`
		Result struct {
			DocumentUUID   string `json:"documentUuid"`
			AttributeCount int    `json:"attributeCount"`
			PagePrimitives struct {
				Attributes []map[string]any `json:"attributes"`
			} `json:"pagePrimitives"`
			Components []any `json:"components"`
		} `json:"result"`
	}
	if err := json.Unmarshal(out, &env); err != nil {
		t.Fatal(err)
	}
	got := env.Result.PagePrimitives.Attributes
	if !env.OK || env.Result.DocumentUUID != "d1" || env.Result.AttributeCount != 4 || len(got) != 3 || got[0]["Y"] != -18.0 || env.Result.Components != nil {
		t.Fatalf("filtered: %s", out)
	}
	out, err = filterSchListAttributes(raw, []string{"a4", "nope"}, nil)
	if err == nil || !strings.Contains(err.Error(), "attribute:nope") || !strings.Contains(string(out), `"C17"`) {
		t.Fatalf("missing id must fail but still print matches: %v %s", err, out)
	}
	if _, err := filterSchListAttributes([]byte(`{"ok":true,"result":{}}`), []string{"a1"}, nil); err == nil {
		t.Fatal("response without pagePrimitives must fail")
	}
}
