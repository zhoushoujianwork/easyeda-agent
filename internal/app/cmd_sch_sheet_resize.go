package app

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

// Landscape sheets in page units. A4 and A3 are what the editor itself wrote on
// a real page (a page switched to A3 by hand kept its frame symbol and its
// Size/"Page Size" texts and got Width 1655, Height 1170); the larger ones
// follow the same doubling and were not read from a page.
var sheetSizes = []struct {
	Name          string
	Width, Height int
}{{"A4", 1170, 825}, {"A3", 1655, 1170}, {"A2", 2340, 1655}, {"A1", 3310, 2340}, {"A0", 4680, 3310}}

func sheetSizeName(width, height int) string {
	for _, s := range sheetSizes {
		if s.Width == width && s.Height == height {
			return s.Name
		}
	}
	return fmt.Sprintf("%d×%d", width, height)
}

type sheetResizePlan struct {
	Sheet  string `json:"sheet"` // primitive id of the frame component
	From   [2]int `json:"from"`
	To     [2]int `json:"to"`
	DeltaX int    `json:"deltaX"`
	// Moved are the attributes the frame symbol places (they carry symbolPos):
	// they move right with the title block. Left are placed attributes the
	// symbol does not place: written with a new place they are moved a second
	// time when the editor loads the page, so they are not touched here.
	Moved []string `json:"moved"`
	Left  []string `json:"left"`

	expectedAttributeX map[string]float64
}

type sheetSourceRow struct {
	line     int
	kind, id string
	body     map[string]any
	raw      string // the body text between "||" and the row's trailing "|"
}

func parseSheetSourceRows(lines []string) ([]sheetSourceRow, error) {
	rows := make([]sheetSourceRow, 0, len(lines))
	for i, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		cut := strings.Index(line, "||")
		if cut < 0 {
			return nil, fmt.Errorf("source row %d is not {head}||{body}", i+1)
		}
		var head struct {
			Type string `json:"type"`
			ID   string `json:"id"`
		}
		if err := json.Unmarshal([]byte(line[:cut]), &head); err != nil {
			return nil, fmt.Errorf("source row %d head: %w", i+1, err)
		}
		raw := strings.TrimSuffix(strings.TrimRight(line[cut+2:], "\r"), "|")
		row := sheetSourceRow{line: i, kind: head.Type, id: head.ID, raw: raw}
		if raw != "" {
			if err := json.Unmarshal([]byte(raw), &row.body); err != nil {
				// A row this command does not understand is never one it changes.
				row.body = nil
			}
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// sheetFrame finds the one frame of a page: the component that carries its own
// "Page Size", Width and Height attributes, and returns its attribute rows by key.
func sheetFrame(rows []sheetSourceRow) (frame sheetSourceRow, attrs map[string]sheetSourceRow, width, height int, err error) {
	byParent := map[string]map[string]sheetSourceRow{}
	for _, row := range rows {
		if row.kind != "ATTR" || row.body == nil {
			continue
		}
		parent, _ := row.body["parentId"].(string)
		key, _ := row.body["key"].(string)
		if parent == "" || key == "" {
			continue
		}
		if byParent[parent] == nil {
			byParent[parent] = map[string]sheetSourceRow{}
		}
		byParent[parent][key] = row
	}
	var ids []string
	for parent, keys := range byParent {
		if _, ok := keys["Page Size"]; ok {
			ids = append(ids, parent)
		}
	}
	if len(ids) != 1 {
		return frame, nil, 0, 0, fmt.Errorf("the page has %d sheet frames; resizing needs exactly one", len(ids))
	}
	attrs = byParent[ids[0]]
	found := false
	for _, row := range rows {
		if row.kind == "COMPONENT" && row.id == ids[0] && row.body != nil {
			frame, found = row, true
		}
	}
	if !found {
		return frame, nil, 0, 0, fmt.Errorf("the sheet frame's component row is missing")
	}
	if rotation, _ := frame.body["rotation"].(float64); rotation != 0 || frame.body["isMirror"] == true {
		return frame, nil, 0, 0, fmt.Errorf("the sheet frame is rotated or mirrored; it is not resized")
	}
	size := func(key string) (int, error) {
		value, _ := attrs[key].body["value"].(string)
		n, convErr := strconv.Atoi(value)
		if convErr != nil || n <= 0 {
			return 0, fmt.Errorf("the sheet frame carries no usable %s (%q); only a frame with its own Width and Height is resized", key, value)
		}
		return n, nil
	}
	if width, err = size("Width"); err != nil {
		return frame, nil, 0, 0, err
	}
	if height, err = size("Height"); err != nil {
		return frame, nil, 0, 0, err
	}
	return frame, attrs, width, height, nil
}

// resizeSheetSource returns the page source with its frame made width×height:
// the frame's Width and Height values, and the x of every attribute the frame
// symbol places. Nothing else changes, byte for byte. It only grows a sheet: a
// frame made smaller keeps the attributes its symbol does not place where they
// were (seen on a real page), so that direction is refused.
func resizeSheetSource(source string, width, height int) (string, sheetResizePlan, error) {
	var plan sheetResizePlan
	lines := strings.Split(source, "\n")
	rows, err := parseSheetSourceRows(lines)
	if err != nil {
		return "", plan, err
	}
	frame, attrs, oldWidth, oldHeight, err := sheetFrame(rows)
	if err != nil {
		return "", plan, err
	}
	plan.Sheet, plan.From, plan.To, plan.DeltaX = frame.id, [2]int{oldWidth, oldHeight}, [2]int{width, height}, width-oldWidth
	plan.expectedAttributeX = make(map[string]float64)
	if width < oldWidth || height < oldHeight || (width == oldWidth && height == oldHeight) {
		return "", plan, fmt.Errorf("the sheet is %d×%d; this command only makes a sheet larger (asked for %d×%d)", oldWidth, oldHeight, width, height)
	}
	if position, ok := attrs["Title Block Position"]; ok {
		if value, _ := position.body["value"].(string); value != "3" {
			return "", plan, fmt.Errorf("the title block is not bottom-right (Title Block Position %q); this frame is not resized", value)
		}
	}
	replace := func(row sheetSourceRow, old, new string) error {
		if strings.Count(row.raw, old) != 1 {
			return fmt.Errorf("sheet attribute %v is not written the way this command knows; nothing was changed", row.body["key"])
		}
		line := lines[row.line]
		cut := strings.Index(line, "||") + 2
		lines[row.line] = line[:cut] + strings.Replace(line[cut:], old, new, 1)
		return nil
	}
	for key, value := range map[string][2]int{"Width": {oldWidth, width}, "Height": {oldHeight, height}} {
		if value[0] == value[1] {
			continue
		}
		if err = replace(attrs[key], fmt.Sprintf(`"value":"%d"`, value[0]), fmt.Sprintf(`"value":"%d"`, value[1])); err != nil {
			return "", plan, err
		}
	}
	for _, row := range rows {
		if row.kind != "ATTR" || row.body == nil || row.body["parentId"] != frame.id {
			continue
		}
		x, placed := row.body["x"].(float64)
		if _, isNumber := row.body["y"].(float64); !placed || !isNumber {
			continue
		}
		key, _ := row.body["key"].(string)
		if _, ok := row.body["symbolPos"].(map[string]any); !ok {
			plan.Left = append(plan.Left, key)
			continue
		}
		targetX := x + float64(plan.DeltaX)
		if plan.DeltaX != 0 {
			// The editor writes x first; a row that does not start that way is refused.
			old := `{"x":` + strconv.FormatFloat(x, 'f', -1, 64) + ","
			if !strings.HasPrefix(row.raw, old) {
				return "", plan, fmt.Errorf("sheet attribute %s is not written the way this command knows; nothing was changed", key)
			}
			// Only this leading x: the same text may stand again inside symbolPos.
			line := lines[row.line]
			cut := strings.Index(line, "||") + 2
			lines[row.line] = line[:cut] + `{"x":` + strconv.FormatFloat(targetX, 'f', -1, 64) + "," + line[cut+len(old):]
		}
		plan.Moved = append(plan.Moved, key)
		plan.expectedAttributeX[row.id] = targetX
	}
	out := strings.Join(lines, "\n")
	// What was produced must read back as exactly the frame that was asked for.
	if err = sheetMatchesPlan(out, plan); err != nil {
		return "", plan, fmt.Errorf("the resized source did not check out (%w); nothing was changed", err)
	}
	return out, plan, nil
}

// sheetMatchesPlan re-derives the frame from a source and compares it with a plan.
func sheetMatchesPlan(source string, plan sheetResizePlan) error {
	rows, err := parseSheetSourceRows(strings.Split(source, "\n"))
	if err != nil {
		return err
	}
	frame, _, width, height, err := sheetFrame(rows)
	if err != nil {
		return err
	}
	if frame.id != plan.Sheet || width != plan.To[0] || height != plan.To[1] {
		return fmt.Errorf("the sheet reads back as %d×%d, not %d×%d", width, height, plan.To[0], plan.To[1])
	}
	confirmed := make(map[string]bool, len(plan.expectedAttributeX))
	// Every attribute the frame symbol places stands its native x plus one
	// shift, the same for all of them.
	shift, seen := 0.0, false
	for _, row := range rows {
		if row.kind != "ATTR" || row.body == nil || row.body["parentId"] != frame.id {
			continue
		}
		key, _ := row.body["key"].(string)
		native, ok := row.body["symbolPos"].(map[string]any)
		x, placed := row.body["x"].(float64)
		if !ok || !placed {
			continue
		}
		if expectedX, planned := plan.expectedAttributeX[row.id]; planned {
			if x != expectedX {
				return fmt.Errorf("sheet attribute %s has x=%g, expected %g", key, x, expectedX)
			}
			confirmed[row.id] = true
		}
		nativeX, _ := native["x"].(float64)
		if !seen {
			shift, seen = x-nativeX, true
		} else if x-nativeX != shift {
			return fmt.Errorf("sheet attribute %s did not move with the title block", key)
		}
	}
	if missing := len(plan.expectedAttributeX) - len(confirmed); missing > 0 {
		return fmt.Errorf("%d sheet attributes that were to move are no longer placed by the frame symbol", missing)
	}
	return nil
}

func newSchSheetResizeCommand(cfg *appConfig, window *string, stdout io.Writer) *cobra.Command {
	var size string
	var width, height int
	var dryRun bool
	c := &cobra.Command{
		Use:   "resize",
		Short: "Make the active schematic page's sheet larger (A3…A0 or explicit width/height); writes the page source once",
		Long: "Give the active schematic page a larger sheet.\n\n" +
			"EasyEDA Pro has no set-paper-size call, and the sheet's Size/Width/Height are not title-block items\n" +
			"(`sch titleblock` refuses them). In the page's native source the frame is a placed component whose paper is\n" +
			"its own Width and Height attributes; switching paper in the editor changes exactly those two values and moves\n" +
			"the attributes the frame symbol places to the right with the title block. This command writes that, through\n" +
			"the same one-shot source write as `sch checkpoint restore`:\n" +
			"  - the page as it is now is recorded first (undoCheckpoint);\n" +
			"  - only the frame's Width/Height values and those attributes' x change — every other byte is kept;\n" +
			"  - the fresh source is read back and the frame re-derived from it.\n\n" +
			"Only growing: a frame made smaller keeps the attributes its symbol does not place where they were, so a smaller\n" +
			"or equal size is refused. Refused too: a page without exactly one frame, a frame without its own Width and\n" +
			"Height, a rotated frame, a title block that is not bottom-right. Placed attributes the frame symbol does not\n" +
			"place are listed under `left`; the editor moves them itself when the page is next loaded.\n\n" +
			"A4 and A3 measures were read from real pages; A2, A1 and A0 follow the same doubling and were not.\n" +
			"Nothing is saved: run `easyeda doc reload` and read the page back to prove persistence. Use --doc to name the page.",
		Example: "  easyeda sch sheet resize --size A3 --doc <pageUuid> --dry-run\n  easyeda sch sheet resize --size A3 --doc <pageUuid>\n  easyeda sch sheet resize --width 2000 --height 1200 --doc <pageUuid>",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if size != "" {
				if width != 0 || height != 0 {
					return fmt.Errorf("give --size or --width/--height, not both")
				}
				for _, s := range sheetSizes {
					if strings.EqualFold(s.Name, size) {
						width, height = s.Width, s.Height
					}
				}
				if width == 0 {
					return fmt.Errorf("unknown --size %q; use A4, A3, A2, A1 or A0, or --width/--height", size)
				}
			}
			if width <= 0 || height <= 0 {
				return fmt.Errorf("--size, or both --width and --height, is required")
			}
			w, err := resolveTargetWindow(cfg, *window)
			if err != nil {
				return err
			}
			project, document, err := activeSchematicPage(cfg, w)
			if err != nil {
				return err
			}
			current, err := readSourceSnapshot(cfg, w, project, document)
			if err != nil {
				return err
			}
			target, plan, err := resizeSheetSource(current.Source, width, height)
			if err != nil {
				return err
			}
			report := map[string]any{"project": project, "document": document, "dryRun": dryRun, "plan": plan,
				"fromName": sheetSizeName(plan.From[0], plan.From[1]), "toName": sheetSizeName(width, height),
				"writeAttempted": false, "written": false, "persistenceVerified": false}
			if dryRun {
				report["verified"] = true
				return writeJSON(stdout, report)
			}
			store, err := openCheckpointStore(defaultCheckpointDir(), project, document)
			if err != nil {
				return err
			}
			// The way back must exist before the page is overwritten.
			undo, err := store.add(checkpointEntry{Project: project, Document: document, Command: cfg.command,
				Action: "document.source.restore", Label: os.Getenv(envCheckpointLabel)}, current.Source)
			if err != nil {
				return fmt.Errorf("could not record the current page, so nothing was resized: %w", err)
			}
			checkpointProcess.mu.Lock()
			checkpointProcess.covered[w+"\x00"+document] = true
			checkpointProcess.mu.Unlock()
			report["undoCheckpoint"] = undo.ID
			wire := func(source string) map[string]any {
				return map[string]any{"schemaVersion": 1, "projectUuid": project, "documentUuid": document, "documentType": "schematic", "source": source}
			}
			// One dispatch, no retries: a late setter must never run twice.
			res, callErr := requestActionOnce(cfg, "document.source.restore", w, map[string]any{"projectUuid": project, "documentUuid": document,
				"snapshot": wire(target), "expected": wire(current.Source)}, 60*time.Second)
			report["writeAttempted"] = true
			if callErr != nil {
				report["error"], report["verified"] = callErr.Error(), false
				_ = writeJSON(stdout, report)
				return fmt.Errorf("resize did not complete (%w); the page before it is checkpoint %s — read the page before any further write", callErr, undo.ID)
			}
			after, _ := res.Result["afterSource"].(string)
			report["written"] = res.Result["written"] == true
			checkErr := sheetMatchesPlan(after, plan)
			// Apart from the frame, the page read back must be the page that was sent.
			difference, diffErr := compareSources(target, after)
			report["difference"] = difference
			verified := res.Result["written"] == true && checkErr == nil && diffErr == nil && difference.equivalent()
			report["verified"] = verified
			for _, problem := range []error{checkErr, diffErr} {
				if problem != nil {
					report["error"] = problem.Error()
				}
			}
			report["next"] = "easyeda doc reload --doc " + document + "  # save, reload, then read the page back"
			if err = writeJSON(stdout, report); err != nil {
				return err
			}
			if !verified {
				return fmt.Errorf("the page does not read back as the resized sheet; the page before it is checkpoint %s — read the page before any further write", undo.ID)
			}
			return nil
		}}
	c.Flags().StringVar(&size, "size", "", "target sheet: A4, A3, A2, A1 or A0 (landscape)")
	c.Flags().IntVar(&width, "width", 0, "target sheet width in page units (with --height)")
	c.Flags().IntVar(&height, "height", 0, "target sheet height in page units (with --width)")
	c.Flags().BoolVar(&dryRun, "dry-run", false, "report what would change; write nothing and record nothing")
	return c
}
