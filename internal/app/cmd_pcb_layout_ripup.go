package app

import (
	"encoding/json"
	"fmt"
	"io"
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
func layoutRipup(snap *boardSnapshot, moved []string) (lsRipupReport, error) {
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
	return lsRipupReport{Schema: lsRipupSchema, BoardSemanticSHA256: snap.SemanticSHA256, Moved: len(set),
		Ripup: simRipup(snap, routing.Availability == "available", set)}, nil
}

func newPcbLayoutRipupCmd(stdout, stderr io.Writer) *cobra.Command {
	var boardPath, movedCSV string
	cmd := &cobra.Command{
		Use:   "ripup",
		Short: "List the routing that moving the given parts must clear (offline)",
		Long: `Compute, on a fresh board dump, the routing (tracks, arcs, vias) that moving
the given parts leaves behind: the same rule as the "ripup" of a
'pcb layout simulate' result, for an explicit set of moved component ids.

Use it to re-plan a clearing after the board changed: deleting tracks can make
the editor merge or split the neighbouring segments, which gives them new ids.
Take a fresh 'easyeda pcb dump --include-copper', run this with the same moved
ids, and delete the ids it lists now.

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
			rep, err := layoutRipup(snap, strings.Split(movedCSV, ","))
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
	return cmd
}
