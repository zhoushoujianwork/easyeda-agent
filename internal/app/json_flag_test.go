package app

import (
	"bytes"
	"strings"
	"testing"
)

// Agents add --json by habit. The everyday JSON reads take it; anything else
// fails with the next step instead of a bare "unknown flag".
func TestJSONFlagAcceptedOnJSONReadsAndExplainedElsewhere(t *testing.T) {
	root := newRootCmd(&bytes.Buffer{}, &bytes.Buffer{})
	for _, path := range [][]string{{"pcb", "list"}, {"sch", "list"}} {
		c, _, err := root.Find(path)
		if err != nil {
			t.Fatalf("%v: %v", path, err)
		}
		f := c.Flags().Lookup("json")
		if f == nil || !f.Hidden {
			t.Fatalf("%v should accept a hidden --json", path)
		}
	}
	var out, errb bytes.Buffer
	code, err := runCommand([]string{"version", "--json"}, &out, &errb)
	if code == 0 || err == nil {
		t.Fatalf("version --json should still fail, got code %d", code)
	}
	if !strings.Contains(err.Error(), "unknown flag: --json") || !strings.Contains(err.Error(), "run it without --json") {
		t.Fatalf("missing hint: %v", err)
	}
}
