package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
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

// rpAfter is rpRoutedSnap after a first clearing batch removed rf1: the rest of
// the planned path (rfv, rf2) no longer touches the moved U1.
func rpAfter(t *testing.T, lines []any, vias []any) *boardSnapshot {
	t.Helper()
	snap := rpRoutedSnap(t)
	snap.Copper.Lines, snap.Copper.Vias = lines, vias
	simRehash(t, snap)
	return snap
}

func rpIDs(r lsRipup) string {
	ids := append(append(append([]string{}, r.Tracks...), r.Arcs...), r.Vias...)
	sort.Strings(ids)
	return strings.Join(ids, ",")
}

func TestLayoutRipup_PreviousFinishesACutPath(t *testing.T) {
	previous := rpRoutedSnap(t)
	via := map[string]any{"primitiveId": "rfv", "net": "RF_CHIP", "x": 1000.0, "y": 200.0, "holeDiameter": 12.0, "diameter": 24.0, "locked": false}
	now := rpAfter(t, []any{rpLine("rf2", "RF_CHIP", 1000, 200, 2480, 400, false), rpLine("g1", "GND", 1550, 0, -1300, -40, false)}, []any{via})
	alone, err := layoutRipup(now, []string{"p-u1"})
	if err != nil || rpIDs(alone.Ripup) != "" {
		t.Fatalf("a fresh ripup alone no longer sees the cut path: %q %v", rpIDs(alone.Ripup), err)
	}
	rep, err := layoutRipupFrom(now, previous, []string{"p-u1"})
	if err != nil || rpIDs(rep.Ripup) != "rf2,rfv" {
		t.Fatalf("continue: %q %v, want rf2,rfv", rpIDs(rep.Ripup), err)
	}
}

func TestLayoutRipup_PreviousTakesMergesOfPlannedCopperOnly(t *testing.T) {
	previous := rpRoutedSnap(t)
	// rf1+rf2 were merged by the editor under a new id: wholly planned copper.
	merged := rpAfter(t, []any{rpLine("m1", "RF_CHIP", 190, 0, 1000, 200, false), rpLine("m2", "RF_CHIP", 1000, 200, 2480, 400, false),
		rpLine("g1", "GND", 1550, 0, -1300, -40, false)}, []any{})
	rep, err := layoutRipupFrom(merged, previous, []string{"p-u1"})
	if err != nil || !strings.Contains(rpIDs(rep.Ripup), "m2") || strings.Contains(rpIDs(rep.Ripup), "g1") {
		t.Fatalf("merged planned copper: %q %v", rpIDs(rep.Ripup), err)
	}
	// A new segment that also covers copper that stays (rf2 extended past L1.1) is never listed,
	// and neither is locked copper.
	partly := rpAfter(t, []any{rpLine("x1", "RF_CHIP", 1000, 200, 2554, 410, false), rpLine("lk", "RF_CHIP", 1000, 200, 2480, 400, true),
		rpLine("g1", "GND", 1550, 0, -1300, -40, false)}, []any{})
	rep, err = layoutRipupFrom(partly, previous, []string{"p-u1"})
	if err != nil || strings.Contains(rpIDs(rep.Ripup), "x1") || strings.Contains(rpIDs(rep.Ripup), "lk") {
		t.Fatalf("partly planned / locked listed: %q %v", rpIDs(rep.Ripup), err)
	}
}

func TestLayoutRipup_PreviousRefusals(t *testing.T) {
	previous := rpRoutedSnap(t)
	now := rpRoutedSnap(t)
	previous.Components = previous.Components[:0]
	if _, err := layoutRipupFrom(now, previous, []string{"p-u1"}); err == nil || !strings.Contains(err.Error(), "--previous") {
		t.Errorf("moved id missing on previous: %v", err)
	}
	previous = rpRoutedSnap(t)
	previous.Copper.Availability["routing"] = "unknown"
	rep, err := layoutRipupFrom(now, previous, []string{"p-u1"})
	if err != nil || rep.Ripup.Availability != "unknown" {
		t.Errorf("unreadable previous routing: %+v %v", rep.Ripup, err)
	}
}

func TestLayoutRipup_PreviousNeverTakesKeptCopper(t *testing.T) {
	previous := rpRoutedSnap(t)
	// The editor merged the GND track (kept: ANT1.2 → J1.3, no moved pad) with a stub
	// near the moved U1; even if that merged segment now touches a moved pad it stays.
	now := rpAfter(t, []any{rpLine("rf2", "RF_CHIP", 1000, 200, 2480, 400, false), rpLine("gx", "GND", 1550, 0, -1300, -40, false)}, []any{})
	rep, err := layoutRipupFrom(now, previous, []string{"p-u1"})
	if err != nil || strings.Contains(rpIDs(rep.Ripup), "gx") || rpIDs(rep.Ripup) != "rf2" {
		t.Fatalf("continue: %q %v, want rf2 only", rpIDs(rep.Ripup), err)
	}
}
