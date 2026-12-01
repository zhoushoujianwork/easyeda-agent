package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLayoutRipup_MatchesSimulateRipup(t *testing.T) {
	snap := rpRoutedSnap(t)
	r := simRun(t, snap, lsPose{PrimitiveID: "p-u1", X: fp(0), Y: fp(-600), Rotation: fp(0)})
	var moved []string
	for _, m := range r.Moves {
		moved = append(moved, m.PrimitiveID)
	}
	rep, err := layoutRipup(snap, moved)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := json.Marshal(rep.Ripup)
	b, _ := json.Marshal(r.Ripup)
	if string(a) != string(b) || rep.Schema != lsRipupSchema || rep.BoardSemanticSHA256 != snap.SemanticSHA256 || rep.Moved != len(moved) {
		t.Fatalf("ripup report %s / %+v, want simulate's %s", a, rep, b)
	}
}

func TestLayoutRipup_AfterTracksAreGone(t *testing.T) {
	// The editor merged rf1+rf2 into one new segment after a delete: re-planning on the
	// fresh board names the new id, and once it is gone nothing is left to clear.
	snap := rpRoutedSnap(t)
	snap.Copper.Lines = []any{rpLine("merged", "RF_CHIP", 190, 0, 2480, 400, false), rpLine("g1", "GND", 1550, 0, -1300, -40, false)}
	snap.Copper.Vias = []any{}
	simRehash(t, snap)
	rep, err := layoutRipup(snap, []string{"p-u1"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(rep.Ripup.Tracks, ",") != "merged" || len(rep.Ripup.Vias) != 0 {
		t.Fatalf("after merge: %+v", rep.Ripup)
	}
	snap.Copper.Lines = []any{rpLine("g1", "GND", 1550, 0, -1300, -40, false)}
	simRehash(t, snap)
	rep, err = layoutRipup(snap, []string{"p-u1"})
	if err != nil || rep.Ripup.Availability != "available" || len(rep.Ripup.Tracks)+len(rep.Ripup.Arcs)+len(rep.Ripup.Vias) != 0 {
		t.Fatalf("cleared board: %+v %v", rep.Ripup, err)
	}
}

func TestLayoutRipup_Refusals(t *testing.T) {
	snap := rpRoutedSnap(t)
	if _, err := layoutRipup(snap, []string{"p-u1", "nope"}); err == nil || !strings.Contains(err.Error(), "nope") {
		t.Errorf("unknown id: %v", err)
	}
	if _, err := layoutRipup(snap, []string{" ", ""}); err == nil {
		t.Error("empty moved accepted")
	}
	snap.SemanticSHA256 = ""
	if _, err := layoutRipup(snap, []string{"p-u1"}); err == nil {
		t.Error("board without semanticSha256 accepted")
	}
}

func TestLayoutRipupCommand(t *testing.T) {
	snap := rpRoutedSnap(t)
	dir := t.TempDir()
	board := filepath.Join(dir, "board.json")
	raw, _ := json.Marshal(snap)
	if err := os.WriteFile(board, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	cmd := newPcbLayoutRipupCmd(&out, &errb)
	cmd.SetArgs([]string{"--board", board, "--moved", "p-u1"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err, errb.String())
	}
	var rep lsRipupReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil || rep.Schema != lsRipupSchema || rep.Ripup.Availability != "available" {
		t.Fatalf("output %s: %v", out.String(), err)
	}
	cmd = newPcbLayoutRipupCmd(&out, &errb)
	cmd.SetArgs([]string{"--board", board})
	if err := cmd.Execute(); err == nil {
		t.Error("missing --moved accepted")
	}
}
