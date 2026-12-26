package app

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestRouterShellCommandNeverSplicesPaths(t *testing.T) {
	cases := []struct{ tmpl, goos, want string }{
		{"fr -de {in} -do {out}", "linux", `fr -de "$EASYEDA_ROUTER_IN" -do "$EASYEDA_ROUTER_OUT"`},
		{"fr -de '{in}' -do \"{out}\"", "darwin", `fr -de "$EASYEDA_ROUTER_IN" -do "$EASYEDA_ROUTER_OUT"`},
		{"fr -de {in} -do {out}", "windows", `fr -de "%EASYEDA_ROUTER_IN%" -do "%EASYEDA_ROUTER_OUT%"`},
	}
	for _, c := range cases {
		if got := routerShellCommand(c.tmpl, c.goos); got != c.want {
			t.Errorf("routerShellCommand(%q, %s) = %q, want %q", c.tmpl, c.goos, got, c.want)
		}
	}
}

// A DSN path with spaces and shell metacharacters must reach the router as one
// literal argument and must not execute anything (easyeda-agent#510).
func TestRunExternalRouterTreatsPathsLiterally(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh-based check")
	}
	dir := t.TempDir()
	evil := filepath.Join(dir, "a b; echo INJECTED; $(echo INJECTED) `echo INJECTED` & echo INJECTED.dsn")
	out := strings.TrimSuffix(evil, ".dsn") + ".ses"
	// The "router" copies its {in} argument to {out} and reports argc.
	tmpl := `sh -c 'echo "argc=$#"; cp "$1" "$2"' router {in} {out}`
	if err := os.WriteFile(evil, []byte("dsn"), 0o644); err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	if err := runExternalRouter(context.Background(), tmpl, evil, out, &log); err != nil {
		t.Fatalf("router failed: %v (%s)", err, log.String())
	}
	if !strings.Contains(log.String(), "argc=2") {
		t.Fatalf("paths were split into extra arguments: %s", log.String())
	}
	if strings.Contains(log.String(), "INJECTED") {
		t.Fatalf("shell metacharacters in the DSN path were executed: %s", log.String())
	}
	if b, err := os.ReadFile(out); err != nil || string(b) != "dsn" {
		t.Fatalf("SES not written to the literal path: %v %q", err, b)
	}
}
