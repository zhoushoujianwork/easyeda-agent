package app

import (
	"bytes"
	"strings"
	"testing"
)

func runForStderr(t *testing.T, args ...string) string {
	t.Helper()
	var stdout, stderr bytes.Buffer
	if code := Run(args, &stdout, &stderr); code != 1 {
		t.Fatalf("%v: expected exit 1, got %d; stdout=%q stderr=%q", args, code, stdout.String(), stderr.String())
	}
	return stderr.String()
}

func TestUnknownSubcommandSuggestsSibling(t *testing.T) {
	got := runForStderr(t, "pcb", "rout")
	if !strings.Contains(got, "Did you mean this?\n\teasyeda pcb route\n") {
		t.Fatalf("closest sibling should be listed first: %q", got)
	}
	if !strings.Contains(got, "Run 'easyeda pcb --help'") {
		t.Fatalf("missing help hint: %q", got)
	}
}

func TestUnknownSubcommandSuggestsOtherGroup(t *testing.T) {
	got := runForStderr(t, "sch", "route")
	if !strings.Contains(got, "\teasyeda pcb route") {
		t.Fatalf("command in another group should be suggested: %q", got)
	}
}

func TestUnknownRootCommandSuggestsNestedCommand(t *testing.T) {
	got := runForStderr(t, "datasheet")
	if !strings.Contains(got, `unknown command "datasheet" for "easyeda"`) || !strings.Contains(got, "\teasyeda lib datasheet") {
		t.Fatalf("root miss should suggest the nested command: %q", got)
	}
}

func TestUnknownCommandWithoutMatchStillFails(t *testing.T) {
	got := runForStderr(t, "pcb", "zzzzqqqq")
	if strings.Contains(got, "Did you mean") {
		t.Fatalf("no suggestion expected: %q", got)
	}
}

func TestUnknownFlagSuggestsClosestFlag(t *testing.T) {
	got := runForStderr(t, "lib", "datasheet", "--lcs", "C1")
	if !strings.Contains(got, "unknown flag: --lcs") || !strings.Contains(got, "did you mean --lcsc?") {
		t.Fatalf("closest flag missing: %q", got)
	}
	got = runForStderr(t, "lib", "datasheet", "--json")
	if !strings.Contains(got, "has no --json flag") {
		t.Fatalf("json hint must be kept: %q", got)
	}
}

func TestEditDistance(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{{"", "", 0}, {"rout", "route", 1}, {"kitten", "sitting", 3}, {"pcb", "sch", 2}} {
		if got := editDistance(c.a, c.b); got != c.want {
			t.Fatalf("editDistance(%q,%q)=%d want %d", c.a, c.b, got, c.want)
		}
	}
}
