package app

import (
	"strings"
	"testing"
)

func TestCheckPcbStackupResponse(t *testing.T) {
	for _, tc := range []struct {
		name, response string
		ok             bool
	}{
		{"verified", `{"ok":true,"result":{"verified":true,"partial":false}}`, true},
		{"partial", `{"ok":true,"result":{"verified":false,"partial":true}}`, false},
		{"rejected", `{"ok":true,"result":{"verified":false,"partial":false}}`, false},
		{"host-rejected", `{"ok":true,"result":{"verified":false,"partial":false,"hostVersion":"4.1.100","reason":"HOST_MODIFY_LAYER_REJECTED","modified":[{"layer":15,"outcome":"host-rejected","reason":"HOST_MODIFY_LAYER_REJECTED","actual":{"type":"SIGNAL"}}]}}`, false},
		{"bad envelope", `{"ok":false}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := checkPcbStackupResponse([]byte(tc.response)); (got == nil) != tc.ok {
				t.Fatalf("got error %v, want success=%v", got, tc.ok)
			}
		})
	}
}

func TestCheckPcbStackupResponseExplainsHostRejection(t *testing.T) {
	err := checkPcbStackupResponse([]byte(`{"ok":true,"result":{"verified":false,"partial":false,"hostVersion":"4.1.100","reason":"HOST_MODIFY_LAYER_REJECTED","modified":[{"layer":15,"outcome":"host-rejected","reason":"HOST_MODIFY_LAYER_REJECTED","actual":{"type":"SIGNAL"}}]}}`))
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, want := range []string{"HOST_MODIFY_LAYER_REJECTED", "layer 15", "4.1.100", "easyeda-api-sdk#44", "actual.type=SIGNAL"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q does not contain %q", err, want)
		}
	}
}
