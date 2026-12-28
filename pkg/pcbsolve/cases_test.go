package pcbsolve_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbsolve/solvecase"
)

// readCaseJSON strictly decodes one fixture file for scenario tests that need
// more than the shared case contract.
func readCaseJSON(t *testing.T, path string, dst any) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
}

// TestFileCases judges every frozen case with the same solvecase code that
// `easyeda pcb layout eval` uses, including the independent witness verdict.
func TestFileCases(t *testing.T) {
	entries, err := os.ReadDir("testdata")
	if err != nil {
		t.Fatal(err)
	}
	var dirs []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		// testdata/lane holds lane-planning fixtures judged by their own test
		// and does not carry the frozen solvecase expect.json contract.
		if _, err := os.Stat(filepath.Join("testdata", e.Name(), "expect.json")); err != nil {
			continue
		}
		dirs = append(dirs, e.Name())
	}
	sort.Strings(dirs)
	if len(dirs) < 3 {
		t.Fatalf("expected at least three solver cases, got %d", len(dirs))
	}
	for _, id := range dirs {
		id := id
		t.Run(id, func(t *testing.T) {
			result := solvecase.Run(context.Background(), filepath.Join("testdata", id), id)
			if result.Status != solvecase.Pass {
				t.Fatalf("%s: %s", result.Status, result.Reason)
			}
		})
	}
}
