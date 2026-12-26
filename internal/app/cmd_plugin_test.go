package app

import (
	"fmt"
	"io"
	"testing"
)

func TestPluginReads(t *testing.T) {
	c, err := readCatalog()
	if err != nil || len(c.Tools) != 11 {
		t.Fatal(c, err)
	}
	calls := 0
	read := func(action string, p pluginObject) (pluginObject, error) {
		calls++
		switch action {
		case "schematic.library.search":
			if p["query"] == "USB-C" {
				return nil, fmt.Errorf("timeout")
			}
			return pluginObject{"components": []any{pluginObject{"name": p["query"]}, pluginObject{"name": "other"}}}, nil
		case "project.current":
			return pluginObject{"uuid": "project"}, nil
		case "document.current":
			return pluginObject{"uuid": "doc", "parentProjectUuid": "other"}, nil
		case "library.device.get":
			return pluginObject{"device": pluginObject{"uuid": "a", "libraryUuid": "b", "footprintUuid": "f"}}, nil
		default:
			t.Fatal(action)
			return nil, nil
		}
	}
	for _, s := range []string{`{}`, `null`, `{"window":"x","items":[]}`, `{"items":[{"key":"a","query":"q"},{"key":"a","query":"b"}]}`, `{"items":[{"key":"a","query":"q","limit":6}]}`, `{"items":[{"key":"a","query":"q","host":"x"}]}`} {
		if _, err := runReadTool(c.Tools[1], s, read); err == nil || calls != 0 {
			t.Fatal(s)
		}
	}
	r, err := runReadTool(c.Tools[1], `{"items":[{"key":"mcu","query":"ATmega328P-AU","limit":1},{"key":"usb","query":"USB-C"},{"key":"uart","query":"CH340C"}]}`, read)
	if err != nil || r["status"] != "partial" || calls != 3 {
		t.Fatal(r, err)
	}
	rows := r["items"].([]pluginObject)
	if rows[0]["truncated"] != true || rows[1]["status"] != "error" || rows[2]["key"] != "uart" {
		t.Fatal(rows)
	}
	r, err = runReadTool(c.Tools[0], "{}", read)
	if err != nil || r["document"] != nil || r["status"] != "partial" {
		t.Fatal(r, err)
	}
	r, err = runReadTool(c.Tools[2], `{"items":[{"key":"a","uuid":"a","libraryUuid":"b"},{"key":"b","uuid":"x","libraryUuid":"b"}]}`, read)
	if err != nil {
		t.Fatal(err)
	}
	rows = r["items"].([]pluginObject)
	if rows[0]["pinStatus"] != "unknown" || rows[0]["footprintStatus"] != "reported" || rows[1]["status"] != "identity_mismatch" {
		t.Fatal(rows)
	}
}

func TestPluginCommandGuide(t *testing.T) {
	root := newRootCmd(io.Discard, io.Discard)
	r, err := commandGuide(root, `{"commands":["pcb","pcb dump","sch check","health","pcb made-up"]}`)
	if err != nil || r["status"] != "partial" {
		t.Fatal(r, err)
	}
	rows := r["items"].([]pluginObject)
	if rows[1]["flags"].(map[string]string)["--out"] == "" || rows[2]["flags"].(map[string]string)["--json"] == "" || rows[3]["flags"].(map[string]string)["--json"] != "" || rows[4]["matched"] != false {
		t.Fatal(rows)
	}
	for _, in := range []string{`{"commands":["daemon start"]}`, `{"commands":["pcb"],"x":[]}`, `{"commands":[]}`, `{"commands":["pcb","pcb","pcb","pcb","pcb","pcb","pcb","pcb","pcb"]}`} {
		if _, err := commandGuide(root, in); err == nil {
			t.Fatal(in)
		}
	}
}

func TestPluginBoardSetupGuide(t *testing.T) {
	root := newRootCmd(io.Discard, io.Discard)
	for _, tc := range []struct {
		commands string
		want     bool
	}{
		{`["apply","pcb modify","pcb outline-set","pcb drc-rules"]`, true},
		{`["pcb outline","pcb outline-round","pcb origin get"]`, true},
		{`["pcb"]`, true}, {`["pcb import-changes"]`, true},
		{`["pcb silk-set","pcb track","sch check","doc ls"]`, false},
		{`["pcb typo","sch outline-set"]`, false},
	} {
		result, err := commandGuide(root, `{"commands":`+tc.commands+`}`)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := result["guidance"]; ok != tc.want || (ok && result["guidance"] != boardSetupGuide) {
			t.Fatal(tc.commands, result["guidance"])
		}
	}
	for _, stage := range []string{"schematic", "pcb-init", "pcb-layout", "pcb-routing", "check"} {
		idx := skillStageIndex(&skillStageRead{Stage: stage, Chapters: []skillChapterRead{{Path: "SKILL.md"}}})
		want := skillIndexUsage
		if stage == "pcb-routing" || stage == "check" {
			want = routingReview + "\n" + want
		}
		if stage == "pcb-layout" || stage == "check" {
			want = layoutReview + "\n" + want
		}
		if stage == "pcb-init" || stage == "pcb-layout" {
			want = boardSetupGuide + "\n" + want
		}
		if idx.Usage != want {
			t.Fatal(stage, idx.Usage)
		}
	}
}

func TestPluginPcbReviewScope(t *testing.T) {
	root := newRootCmd(io.Discard, io.Discard)
	for _, tc := range []struct {
		cmd             string
		layout, routing bool
	}{
		{"pcb move", true, false}, {"pcb drc", false, true}, {"pcb check", true, true}, {"sch check", false, false}, {"pcb silk-list", false, false},
	} {
		r, err := commandGuide(root, `{"commands":["`+tc.cmd+`"]}`)
		if err != nil || (r["layoutReview"] == layoutReview) != tc.layout || (r["routingReview"] == routingReview) != tc.routing || r["guidance"] != nil {
			t.Fatal(tc, r, err)
		}
	}
}
