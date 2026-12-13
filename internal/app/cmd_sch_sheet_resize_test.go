package app

import (
	"strings"
	"testing"
)

// A page as the editor writes one (Web 4.1.x), cut down to its frame and one
// part: the frame carries its own Width and Height, three attributes the frame
// symbol places (symbolPos), one placed attribute it does not, and one without
// a place. Every row ends with "|" except the last.
func sheetPage(width, height string, shift int) string {
	x := func(native int) string { return itoa(native + shift) }
	return strings.Join([]string{
		`{"type":"DOCHEAD"}||{"docType":"SCH_PAGE","client":"9a7cdc8590b74bdc","uuid":"6abf3fbf13dc52f0","updateTime":1796828343195,"version":"1796828343195","editVersion":"4.1.128"}|`,
		`{"type":"CANVAS","ticket":1,"id":"CANVAS"}||{"originX":0,"originY":0}|`,
		`{"type":"COMPONENT","ticket":2,"id":"sheet1"}||{"partId":"pid8a0e77bacb214e","x":0,"y":0,"rotation":0,"isMirror":false,"zIndex":1}|`,
		`{"type":"ATTR","ticket":3,"id":"a1"}||{"x":` + x(2547) + `,"y":159,"rotation":0,"value":"ea363b413ebeccb7","key":"Symbol","parentId":"sheet1","symbolPos":{"x":2547,"y":159,"rotation":0},"zIndex":2}|`,
		`{"type":"ATTR","ticket":4,"id":"a2"}||{"x":` + x(1039) + `,"y":13,"rotation":0,"value":"x","key":"Company","parentId":"sheet1","symbolPos":{"x":1039,"y":13,"rotation":0},"zIndex":3}|`,
		`{"type":"ATTR","ticket":5,"id":"a3"}||{"x":` + x(841) + `,"y":13,"rotation":0,"value":"A4","key":"Page Size","parentId":"sheet1","symbolPos":{"x":841,"y":13,"rotation":0},"zIndex":4}|`,
		`{"type":"ATTR","ticket":6,"id":"a4"}||{"x":0,"y":18,"rotation":0,"value":"title","key":"Name","parentId":"sheet1","zIndex":5}|`,
		`{"type":"ATTR","ticket":7,"id":"a5"}||{"x":null,"y":null,"rotation":null,"value":"3","key":"Title Block Position","parentId":"sheet1","zIndex":6}|`,
		`{"type":"ATTR","ticket":8,"id":"a6"}||{"x":null,"y":null,"rotation":null,"value":"A4","key":"Size","parentId":"sheet1","zIndex":7}|`,
		`{"type":"ATTR","ticket":9,"id":"a7"}||{"x":null,"y":null,"rotation":null,"value":"` + width + `","key":"Width","parentId":"sheet1","zIndex":8}|`,
		`{"type":"ATTR","ticket":10,"id":"a8"}||{"x":null,"y":null,"rotation":null,"value":"` + height + `","key":"Height","parentId":"sheet1","zIndex":9}|`,
		`{"type":"COMPONENT","ticket":11,"id":"c1"}||{"partId":"p","x":1039,"y":-300,"rotation":0,"isMirror":false,"zIndex":10}|`,
		`{"type":"ATTR","ticket":12,"id":"c1d"}||{"x":1039,"y":-310,"rotation":0,"value":"1170","key":"Designator","parentId":"c1","zIndex":11}`,
	}, "\n")
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	digits := ""
	for ; n > 0; n /= 10 {
		digits = string(rune('0'+n%10)) + digits
	}
	return digits
}

func TestResizeSheetSourceWritesWhatTheEditorWrites(t *testing.T) {
	out, plan, err := resizeSheetSource(sheetPage("1170", "825", 0), 1655, 1170)
	if err != nil {
		t.Fatal(err)
	}
	// Exactly the page the editor makes of it: Width, Height and the three
	// symbol-placed attributes; nothing else, byte for byte.
	if out != sheetPage("1655", "1170", 485) {
		t.Fatalf("resized source differs from the editor's own A3 page:\n%s", out)
	}
	if plan.Sheet != "sheet1" || plan.From != [2]int{1170, 825} || plan.To != [2]int{1655, 1170} || plan.DeltaX != 485 ||
		strings.Join(plan.Moved, ",") != "Symbol,Company,Page Size" || strings.Join(plan.Left, ",") != "Name" {
		t.Fatalf("plan=%+v", plan)
	}
	if err = sheetMatchesPlan(out, plan); err != nil {
		t.Fatal(err)
	}
	// A page read back with the old size, or with one attribute left behind, does not match.
	if sheetMatchesPlan(sheetPage("1170", "825", 0), plan) == nil {
		t.Fatal("accepted the unchanged page as resized")
	}
	if sheetMatchesPlan(strings.Replace(out, `{"x":1524,"y":13`, `{"x":1039,"y":13`, 1), plan) == nil {
		t.Fatal("accepted a frame attribute that did not move")
	}
	if err := sheetMatchesPlan(sheetPage("1655", "1170", 0), plan); err == nil {
		t.Fatal("accepted the new dimensions with all title-block attributes at their old coordinates")
	}
	// Taller only: nothing moves sideways.
	out, plan, err = resizeSheetSource(sheetPage("1170", "825", 0), 1170, 1000)
	if err != nil || out != sheetPage("1170", "1000", 0) || plan.DeltaX != 0 {
		t.Fatalf("plan=%+v err=%v", plan, err)
	}
}

func TestResizeSheetSourceRefusesWhatItCannotDoSafely(t *testing.T) {
	page := sheetPage("1655", "1170", 485)
	cases := map[string]struct {
		source        string
		width, height int
		want          string
	}{
		"smaller":                {page, 1170, 825, "only makes a sheet larger"},
		"same":                   {page, 1655, 1170, "only makes a sheet larger"},
		"narrower but taller":    {page, 1170, 2000, "only makes a sheet larger"},
		"no frame":               {strings.Replace(page, `"key":"Page Size"`, `"key":"Other"`, 1), 2340, 1655, "0 sheet frames"},
		"no own size":            {strings.Replace(page, `"value":"1655","key":"Width"`, `"value":"","key":"Width"`, 1), 2340, 1655, "no usable Width"},
		"rotated":                {strings.Replace(page, `"x":0,"y":0,"rotation":0`, `"x":0,"y":0,"rotation":90`, 1), 2340, 1655, "rotated or mirrored"},
		"title block elsewhere":  {strings.Replace(page, `"value":"3","key":"Title Block Position"`, `"value":"1","key":"Title Block Position"`, 1), 2340, 1655, "not bottom-right"},
		"unknown attribute form": {strings.Replace(page, `{"x":1524,"y":13,"rotation":0,"value":"x"`, `{"y":13,"x":1524,"rotation":0,"value":"x"`, 1), 2340, 1655, "not written the way"},
		"not a page":             {"plain text", 2340, 1655, "not {head}||{body}"},
	}
	for name, c := range cases {
		out, _, err := resizeSheetSource(c.source, c.width, c.height)
		if err == nil || out != "" || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: out=%d bytes err=%v, want %q", name, len(out), err, c.want)
		}
	}
}

func TestSheetSizeNames(t *testing.T) {
	if sheetSizeName(1655, 1170) != "A3" || sheetSizeName(900, 700) != "900×700" {
		t.Fatal("sheet size names")
	}
}
