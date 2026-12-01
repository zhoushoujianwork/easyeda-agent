package app

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"sort"
	"strings"

	"github.com/spf13/cobra"
)

// lsRipupReport is what `pcb layout ripup` prints: the routing a given set of
// moved parts must clear on one board snapshot, with the same rule a simulate
// result's "ripup" uses.
type lsRipupReport struct {
	Schema              string  `json:"schema"`
	BoardSemanticSHA256 string  `json:"boardSemanticSha256"`
	Moved               int     `json:"moved"`
	Ripup               lsRipup `json:"ripup"`
}

const lsRipupSchema = "easyeda.pcb.layout-ripup/v1"

// layoutRipup computes the ripup for moved component ids on snap. Unknown ids
// are refused: a part that is not on the board cannot say which copper it leaves.
// With previous (the dump the clearing was first planned on), it re-plans a
// clearing that is already under way; see layoutRipupContinue.
func layoutRipup(snap *boardSnapshot, moved []string) (lsRipupReport, error) {
	return layoutRipupFrom(snap, nil, moved)
}

func layoutRipupFrom(snap, previous *boardSnapshot, moved []string) (lsRipupReport, error) {
	if snap == nil || strings.TrimSpace(snap.SemanticSHA256) == "" {
		return lsRipupReport{}, fmt.Errorf("board snapshot has no semanticSha256; take a fresh `easyeda pcb dump --include-copper`")
	}
	known := map[string]bool{}
	for _, c := range snap.Components {
		known[c.ID] = true
	}
	set := map[string]bool{}
	var unknown []string
	for _, id := range moved {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if !known[id] {
			unknown = append(unknown, id)
			continue
		}
		set[id] = true
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return lsRipupReport{}, fmt.Errorf("moved ids not on the board: %s", strings.Join(unknown, ", "))
	}
	if len(set) == 0 {
		return lsRipupReport{}, fmt.Errorf("--moved names no part")
	}
	routing, _ := simRoutingFacts(snap)
	rep := lsRipupReport{Schema: lsRipupSchema, BoardSemanticSHA256: snap.SemanticSHA256, Moved: len(set),
		Ripup: simRipup(snap, routing.Availability == "available", set)}
	if previous == nil || rep.Ripup.Availability != "available" {
		return rep, nil
	}
	prevRouting, _ := simRoutingFacts(previous)
	if prevRouting.Availability != "available" {
		rep.Ripup = newLsRipup("unknown")
		return rep, nil
	}
	for id := range set {
		if !layoutHasComponent(previous, id) {
			return lsRipupReport{}, fmt.Errorf("moved id %s is not on the --previous board", id)
		}
	}
	rep.Ripup = layoutRipupContinue(previous, snap, set, rep.Ripup)
	return rep, nil
}

func layoutHasComponent(snap *boardSnapshot, id string) bool {
	for _, c := range snap.Components {
		if c.ID == id {
			return true
		}
	}
	return false
}

// layoutRipupContinue re-plans a clearing that is under way. Deleting copper
// cuts paths from the moved pads, so a fresh ripup alone would leave the rest of
// a half-cleared path behind as floating copper; and the editor merges or splits
// neighbouring segments under new ids. What is still to clear on now:
//   - every element of the plan on previous that is still on now (same id),
//   - every element of now's own ripup (copper still hanging on a moved pad),
//   - every element with an id previous did not have that lies wholly inside
//     the planned copper of previous (a merge of planned segments): a track or
//     arc whose centre line is within the tolerance of planned tracks/arcs of
//     the same net and layer, a via on a planned via of the same net.
//
// A new element that is only partly planned copper (merged with copper that
// stays) is never listed. Locked copper is never listed.
func layoutRipupContinue(previous, now *boardSnapshot, moved map[string]bool, fresh lsRipup) lsRipup {
	prevElems, prevPads, err := ripupInputs(previous)
	if err != nil {
		return newLsRipup("unknown")
	}
	nowElems, _, err := ripupInputs(now)
	if err != nil {
		return newLsRipup("unknown")
	}
	planned := ripupClear(prevElems, prevPads, moved)
	plannedIDs, prevIDs := map[string]bool{}, map[string]bool{}
	for _, e := range planned {
		plannedIDs[e.Kind+":"+e.ID] = true
	}
	for _, e := range prevElems {
		prevIDs[e.Kind+":"+e.ID] = true
	}
	freshIDs := map[string]bool{}
	for _, ids := range [][2]any{{"track", fresh.Tracks}, {"arc", fresh.Arcs}, {"via", fresh.Vias}} {
		for _, id := range ids[1].([]string) {
			freshIDs[ids[0].(string)+":"+id] = true
		}
	}
	var keep []ripupElem
	for _, e := range nowElems {
		key := e.Kind + ":" + e.ID
		if e.Locked || e.Owner != "" {
			continue
		}
		if plannedIDs[key] || freshIDs[key] || !prevIDs[key] && ripupInsidePlanned(e, planned) {
			keep = append(keep, e)
		}
	}
	return ripupReport(keep, ripupPourNets(now))
}

const ripupCoverTol = 0.5 // mil: a merged segment's centre line lies on the planned centre lines

// ripupInsidePlanned reports whether e lies wholly on planned copper of its net.
func ripupInsidePlanned(e ripupElem, planned []ripupElem) bool {
	if e.Kind == "via" {
		for _, p := range planned {
			if p.Kind == "via" && p.Net == e.Net && math.Hypot(p.P[0][0]-e.P[0][0], p.P[0][1]-e.P[0][1]) <= ripupCoverTol {
				return true
			}
		}
		return false
	}
	var same []ripupElem
	for _, p := range planned {
		if p.Kind != "via" && p.Net == e.Net && p.Layer == e.Layer {
			same = append(same, p)
		}
	}
	if len(same) == 0 || len(e.Curve) == 0 {
		return false
	}
	for i := 0; i+1 < len(e.Curve) || i == 0; i++ {
		a := e.Curve[i]
		b := a
		if i+1 < len(e.Curve) {
			b = e.Curve[i+1]
		}
		for k := 0; k <= 20; k++ {
			t := float64(k) / 20
			x, y := a.x+(b.x-a.x)*t, a.y+(b.y-a.y)*t
			on := false
			for _, p := range same {
				if ripupDistToCurve(x, y, p.Curve) <= ripupCoverTol {
					on = true
					break
				}
			}
			if !on {
				return false
			}
		}
		if i+1 >= len(e.Curve) {
			break
		}
	}
	return true
}

func ripupDistToCurve(x, y float64, curve []netPathPoint) float64 {
	best := math.Inf(1)
	if len(curve) == 1 {
		return math.Hypot(curve[0].x-x, curve[0].y-y)
	}
	for i := 0; i+1 < len(curve); i++ {
		a, b := curve[i], curve[i+1]
		dx, dy := b.x-a.x, b.y-a.y
		l2 := dx*dx + dy*dy
		t := 0.0
		if l2 > 0 {
			t = math.Max(0, math.Min(1, ((x-a.x)*dx+(y-a.y)*dy)/l2))
		}
		if d := math.Hypot(a.x+t*dx-x, a.y+t*dy-y); d < best {
			best = d
		}
	}
	return best
}

func newPcbLayoutRipupCmd(stdout, stderr io.Writer) *cobra.Command {
	var boardPath, movedCSV, previousPath string
	cmd := &cobra.Command{
		Use:   "ripup",
		Short: "List the routing that moving the given parts must clear (offline)",
		Long: `Compute, on a fresh board dump, the routing (tracks, arcs, vias) that moving
the given parts leaves behind: the same rule as the "ripup" of a
'pcb layout simulate' result, for an explicit set of moved component ids.

Use it with --previous to re-plan a clearing that is under way: deleting
tracks cuts paths away from the moved pads and can make the editor merge or
split the neighbouring segments under new ids. Take a fresh
'easyeda pcb dump --include-copper', pass the dump the clearing was first planned
on as --previous and the same moved ids, and delete the ids it lists now. With
--previous the list is: what is left of the first plan (same ids), what still
hangs on a moved pad now, and new ids lying wholly on planned copper of the same
net and layer (merges of planned segments). A new segment that merged planned
copper with copper that stays is never listed. Locked copper is never listed.

--moved is a comma-separated list of component primitive ids; ids not on the
board are refused. Output (stdout, JSON, easyeda.pcb.layout-ripup/v1):
  boardSemanticSha256   the board the list belongs to
  moved                 number of distinct moved parts
  ripup                 availability (available|unknown), tracks, arcs, vias,
                        nets (per-net counts), pourNets`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if boardPath == "" || strings.TrimSpace(movedCSV) == "" {
				return fmt.Errorf("--board and --moved are required")
			}
			snap, _, err := readSolveBoard(boardPath)
			if err != nil {
				return err
			}
			var previous *boardSnapshot
			if previousPath != "" {
				if previous, _, err = readSolveBoard(previousPath); err != nil {
					return fmt.Errorf("read --previous: %w", err)
				}
			}
			rep, err := layoutRipupFrom(snap, previous, strings.Split(movedCSV, ","))
			if err != nil {
				return err
			}
			enc := json.NewEncoder(stdout)
			enc.SetIndent("", "  ")
			if err := enc.Encode(rep); err != nil {
				return err
			}
			fmt.Fprintf(stderr, "pcb layout ripup: %d moved parts, %d tracks, %d arcs, %d vias to clear (%s)\n",
				rep.Moved, len(rep.Ripup.Tracks), len(rep.Ripup.Arcs), len(rep.Ripup.Vias), rep.Ripup.Availability)
			return nil
		},
	}
	cmd.Flags().StringVar(&boardPath, "board", "", "fresh pcb dump --include-copper JSON (must carry semanticSha256)")
	cmd.Flags().StringVar(&movedCSV, "moved", "", "comma-separated primitive ids of the parts that move")
	cmd.Flags().StringVar(&previousPath, "previous", "", "the dump the clearing was first planned on: re-plan a clearing already under way (see help)")
	return cmd
}
