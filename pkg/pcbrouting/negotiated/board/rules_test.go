package board

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadEasyEDARules(t *testing.T) {
	dir := t.TempDir()
	drc := filepath.Join(dir, "drc.json")
	cls := filepath.Join(dir, "cls.json")
	os.WriteFile(drc, []byte(`{"ok":true,"result":{"rules":{"config":{
	 "Physics":{"Track":{
	  "base":{"form":{"data":{"1":{"minValue":0.127}}},"isSetDefault":true},
	  "PWR12":{"form":{"data":{"1":{"minValue":0.1524}}},"isSetDefault":false},
	  "RF":{"form":{"data":{"1":{"minValue":0.2032}}},"isSetDefault":false}}},
	 "Spacing":{"Safe Spacing":{"base":{"isSetDefault":true,"row":["Track","Copper/Plane Zone"],
	  "tables":{"1":{"content":[[0.102],[0.254,0.254]]}}}}}}}}}`), 0o644)
	os.WriteFile(cls, []byte(`{"result":{"classes":[{"name":"P","nets":["OUT_N","VDD"]}],
	 "netRules":[{"name":"P","Track":"PWR12","type":"netClass"},{"name":"SIG","Track":"default","type":"net"},
	  {"name":"VDD","Track":"RF","type":"net"}]}}`), 0o644)
	rs, err := LoadEasyEDARules(drc, cls)
	if err != nil {
		t.Fatal(err)
	}
	if rs.MinWidth != 5 || rs.PourClearance != 10 {
		t.Fatalf("default width %.2f, pour clearance %.2f", rs.MinWidth, rs.PourClearance)
	}
	if rs.WidthFor("OUT_N") != 6 || rs.WidthFor("VDD") != 8 || rs.WidthFor("SIG") != 5 {
		t.Fatalf("widths %.2f %.2f %.2f", rs.WidthFor("OUT_N"), rs.WidthFor("VDD"), rs.WidthFor("SIG"))
	}
}
