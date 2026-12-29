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

func TestRoundCopperRequiresPlainCircle(t *testing.T) {
	raw := []byte(`{"copperLayers":2,"outline":{"points":[[0,0],[100,0],[100,100]]},"components":[{"pads":[
 {"shape":["ELLIPSE",20,20],"rotation":90,"specialPad":[]},
 {"shape":["ELLIPSE",20,18]},
 {"shape":["ELLIPSE",20,20],"specialPadPresent":true},
 {"shape":["ELLIPSE",20,20],"specialPad":[1]},
 {"shape":["RECT",20,20]},
 {"shape":["ELLIPSE",0,0]}
 ]}]}`)
	b, err := ParseEasyEDA(raw)
	if err != nil || len(b.Pads) != 6 {
		t.Fatal(b, err)
	}
	for i, p := range b.Pads {
		want := 0.
		if i == 0 {
			want = 10
		}
		if p.Radius != want {
			t.Fatalf("pad %d radius %g", i, p.Radius)
		}
	}
}
