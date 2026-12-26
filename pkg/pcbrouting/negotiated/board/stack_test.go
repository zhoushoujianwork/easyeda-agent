package board

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTwoLayerInput(t *testing.T) {
	f := filepath.Join(t.TempDir(), "dump.json")
	load := func(copper string) (*Board, error) {
		raw := `{"copperLayers":2,"rules":{"clearanceTrackTrackMil":6},"outline":{"points":[[0,0],[100,0],[100,100]]},"components":[{"pads":[{"layer":12}]}],"copper":` + copper + "}"
		if err := os.WriteFile(f, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		return LoadEasyEDA(f)
	}
	b, err := load("{}")
	if err != nil || !b.DualLayer || b.TrackClearance != 6 || b.Pads[0].Layers != 3 {
		t.Fatal(b, err)
	}
	if _, err := load(`{"lines":[{"layer":16}]}`); err == nil {
		t.Fatal("accepted inner copper")
	}
}
