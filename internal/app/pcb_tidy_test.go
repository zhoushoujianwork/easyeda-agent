package app

import (
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// tidyComp builds a top-side part whose anchor is the bbox centre; pads sit on
// the left/right ends with the given nets.
func tidyComp(des string, x, y, w, h float64, nets ...string) boardComp {
	c := boardComp{ID: "id-" + des, Designator: des, Layer: 1, X: x, Y: y,
		BBox: &layoutBBox{MinX: x - w/2, MinY: y - h/2, MaxX: x + w/2, MaxY: y + h/2}}
	for i, n := range nets {
		px := x - w/4
		if i%2 == 1 {
			px = x + w/4
		}
		py := y + float64(i/2)*h/4
		c.Pads = append(c.Pads, boardPad{Number: string(rune('1' + i)), Net: n, Layer: 1, X: px, Y: py, W: 10, H: 10})
	}
	return c
}

func tidyBoard(comps ...boardComp) *boardSnapshot {
	return &boardSnapshot{Components: comps,
		Outline: &boardOutline{BBox: layoutBBox{MinX: 0, MinY: 0, MaxX: 2000, MaxY: 2000}, Source: "bbox"}}
}

func tidyMoveOf(p pcbTidyPlan, des string) (refineMove, bool) {
	for _, m := range p.Moves {
		if m.Designator == des {
			return m, true
		}
	}
	return refineMove{}, false
}

func TestPcbTidySeparatesOverlapsWithGap(t *testing.T) {
	snap := tidyBoard(
		tidyComp("U1", 1000, 1000, 300, 300, "A", "B", "C", "D", "E", "F", "G", "H"),
		tidyComp("C1", 1170, 1000, 80, 40, "A", "GND"),
		tidyComp("C2", 1190, 1010, 80, 40, "B", "GND"),
	)
	opts := defaultPcbTidyOpts()
	opts.Compact = false
	plan := planPcbTidy(snap, opts)
	if len(plan.ConflictsBefore) == 0 {
		t.Fatalf("fixture should start with conflicts")
	}
	if len(plan.ConflictsAfter) != 0 {
		t.Fatalf("conflicts remain: %+v", plan.ConflictsAfter)
	}
	if plan.BlockingAfter > plan.BlockingBefore {
		t.Fatalf("blocking rose %d → %d", plan.BlockingBefore, plan.BlockingAfter)
	}
	u, _ := tidyMoveOf(plan, "U1")
	c2, ok := tidyMoveOf(plan, "C2")
	if !ok || u.shift() >= c2.shift() {
		t.Fatalf("the small part should yield more than the chip: U1 %.1f, C2 %.1f", u.shift(), c2.shift())
	}
	for _, m := range plan.Moves {
		if math.Mod(m.ToX, tidyGridMil) != 0 || math.Mod(m.ToY, tidyGridMil) != 0 {
			t.Logf("%s not on grid (%.2f,%.2f) — allowed only when every grid point conflicts", m.Designator, m.ToX, m.ToY)
		}
	}
	// Deterministic: the same input yields the same plan.
	if again := planPcbTidy(snap, opts); !reflect.DeepEqual(plan.Moves, again.Moves) {
		t.Fatalf("plan is not deterministic")
	}
}

func TestPcbTidyKeepsConnectorsAndFixedParts(t *testing.T) {
	snap := tidyBoard(
		tidyComp("J1", 1000, 1000, 200, 100, "VBUS", "GND"),
		tidyComp("R1", 1050, 1000, 80, 40, "VBUS", "X"),
		tidyComp("R2", 1500, 1500, 80, 40, "Y", "Z"),
		tidyComp("R3", 1530, 1500, 80, 40, "Y", "W"),
	)
	opts := defaultPcbTidyOpts()
	opts.Compact = false
	opts.Fixed = map[string]string{"R2": "--fixed"}
	plan := planPcbTidy(snap, opts)
	if _, moved := tidyMoveOf(plan, "J1"); moved {
		t.Fatalf("connector J1 must not move")
	}
	if _, moved := tidyMoveOf(plan, "R2"); moved {
		t.Fatalf("fixed R2 must not move")
	}
	if _, moved := tidyMoveOf(plan, "R1"); !moved {
		t.Fatalf("R1 overlapping the connector should be pushed away")
	}
	if len(plan.ConflictsAfter) != 0 {
		t.Fatalf("conflicts remain: %+v", plan.ConflictsAfter)
	}
}

func TestPcbTidyLeavesIntentionalStacksAlone(t *testing.T) {
	// Two identical resistors on the same nets, stacked: lint's alt-fit stack.
	snap := tidyBoard(
		tidyComp("R1", 1000, 1000, 80, 40, "N1", "N2"),
		tidyComp("R2", 1000, 1000, 80, 40, "N1", "N2"),
	)
	plan := planPcbTidy(snap, defaultPcbTidyOpts())
	if len(plan.Exempt) != 1 || len(plan.Moves) != 0 {
		t.Fatalf("alt-fit stack should be exempt and untouched: exempt=%v moves=%+v", plan.Exempt, plan.Moves)
	}
}

func TestPcbTidyBudgetLeavesPartInPlace(t *testing.T) {
	snap := tidyBoard(
		tidyComp("U1", 1000, 1000, 600, 600, "A", "B", "C", "D", "E", "F", "G", "H"),
		tidyComp("C1", 1000, 1000, 80, 40, "A", "GND"),
	)
	opts := defaultPcbTidyOpts()
	opts.Compact = false
	opts.MaxShiftMil = 50
	opts.Fixed = map[string]string{"U1": "--fixed"}
	plan := planPcbTidy(snap, opts)
	if _, moved := tidyMoveOf(plan, "C1"); moved {
		t.Fatalf("C1 needs ~330 mil, over the 50 mil budget — it must stay put")
	}
	if len(plan.Kept) == 0 || !strings.Contains(plan.Kept[0], "C1") || len(plan.ConflictsAfter) != 1 {
		t.Fatalf("budget refusal should be reported and the conflict left visible: kept=%v after=%v", plan.Kept, plan.ConflictsAfter)
	}
}

func TestPcbTidyStaysInsideOutlineAndCompacts(t *testing.T) {
	snap := tidyBoard(
		tidyComp("U1", 1000, 1000, 300, 300, "A", "B", "C", "D", "E", "F", "G", "H"),
		tidyComp("C1", 1800, 1800, 80, 40, "A", "GND"), // loose, far from its pin
		tidyComp("C2", 40, 1000, 80, 40, "B", "GND"),
		tidyComp("C3", 70, 1000, 80, 40, "C", "GND"), // overlaps C2 at the board edge
	)
	plan := planPcbTidy(snap, defaultPcbTidyOpts())
	if len(plan.ConflictsAfter) != 0 {
		t.Fatalf("conflicts remain: %+v", plan.ConflictsAfter)
	}
	m, ok := tidyMoveOf(plan, "C1")
	if !ok || math.Hypot(m.ToX-1000, m.ToY-1000) >= math.Hypot(1800-1000, 1800-1000) {
		t.Fatalf("loose C1 should move toward U1: %+v", m)
	}
	for _, mv := range plan.Moves {
		var c boardComp
		for _, x := range snap.Components {
			if x.Designator == mv.Designator {
				c = x
			}
		}
		dx, dy := mv.ToX-c.X, mv.ToY-c.Y
		if c.BBox.MinX+dx < 0 || c.BBox.MinY+dy < 0 || c.BBox.MaxX+dx > 2000 || c.BBox.MaxY+dy > 2000 {
			t.Fatalf("%s left the board outline", mv.Designator)
		}
	}
	if plan.SpreadAfter >= plan.SpreadBefore {
		t.Fatalf("compaction should shorten neighbour distance: %.0f → %.0f", plan.SpreadBefore, plan.SpreadAfter)
	}
}

// The real/golden boards in testdata: tidy may leave residue on dense boards,
// but it must never make blocking findings or envelope conflicts worse, and
// every move stays inside the budget.
func TestPcbTidyNeverWorsensGoldenBoards(t *testing.T) {
	files, _ := filepath.Glob("testdata/boards/*.json")
	for _, f := range files {
		if strings.HasSuffix(f, ".expect.json") {
			continue
		}
		fh, err := os.Open(f)
		if err != nil {
			t.Fatal(err)
		}
		snap, err := loadBoardSnapshotFile(fh)
		fh.Close()
		if err != nil || len(snap.Components) == 0 {
			continue
		}
		opts := defaultPcbTidyOpts()
		plan := planPcbTidy(snap, opts)
		if plan.BlockingAfter > plan.BlockingBefore || len(plan.ConflictsAfter) > len(plan.ConflictsBefore) {
			t.Errorf("%s: worsened (blocking %d→%d, conflicts %d→%d)", filepath.Base(f),
				plan.BlockingBefore, plan.BlockingAfter, len(plan.ConflictsBefore), len(plan.ConflictsAfter))
		}
		for _, m := range plan.Moves {
			if m.shift() > opts.MaxShiftMil+1e-6 {
				t.Errorf("%s: %s moved %.0f mil over budget", filepath.Base(f), m.Designator, m.shift())
			}
		}
	}
}
