package connectivity

import (
	"encoding/json"
	"testing"
)

func TestSnapshot(t *testing.T) {
	var m map[string]any
	json.Unmarshal([]byte(`{"components":[{"componentType":"sheet"},{"componentType":"part","designator":"U1","pins":[{"number":"1","net":"Z"},{"number":"2","net":"A"}]}]}`), &m)
	d, e := FromRead(m)
	if e != nil {
		t.Fatal(e)
	}
	p, e := d.NamedPins()
	if e != nil {
		t.Fatal(e)
	}
	if *p[`"U1"/"1"`] != "Z" || *p[`"U1"/"2"`] != "A" {
		t.Fatal(p)
	}
	b := d
	b.Connections = b.Connections[:1]
	diff := Compare(d, b)
	if len(diff.ChangedConnections) != 1 {
		t.Fatal(diff)
	}
	d.Connections[0].PinNumber = "404"
	if d.Validate() == nil {
		t.Fatal("unknown pin accepted")
	}
}
func TestRejectShallowRead(t *testing.T) {
	_, e := FromRead(map[string]any{"components": []any{map[string]any{"componentType": "part", "designator": "U1", "pins": []any{}}}})
	if e == nil {
		t.Fatal("shallow read accepted")
	}
}

func TestSnapshotPreservesPlacementOrientation(t *testing.T) {
	var m map[string]any
	if err := json.Unmarshal([]byte(`{"components":[{"componentType":"part","designator":"C1","x":100,"y":200,"rotation":90,"mirror":true,"pins":[{"number":"1","net":"VCC"}]}]}`), &m); err != nil {
		t.Fatal(err)
	}
	d, err := FromRead(m)
	if err != nil {
		t.Fatal(err)
	}
	if d.Components[0].Placement == nil || d.Components[0].Placement.Rotation != 90 || !d.Components[0].Placement.Mirror {
		t.Fatalf("orientation was not preserved: %#v", d.Components[0].Placement)
	}
}

func TestNetClassificationForMaterialization(t *testing.T) {
	tests := []struct {
		name, scope, role string
	}{
		{"+3V3", "global", "power"},
		{"VCC_USB", "global", "power"},
		{"GND", "global", "ground"},
		{"PGND", "global", "ground"},
		{"UART_TX", "local", "signal"},
	}
	for _, tc := range tests {
		scope, role := classifyNet(tc.name)
		if scope != tc.scope || role != tc.role {
			t.Errorf("classifyNet(%q) = (%q,%q), want (%q,%q)", tc.name, scope, role, tc.scope, tc.role)
		}
	}
}

// #424: a placed Power-*/Ground-* netflag decides the rail role even when the
// net name is outside classifyNet's patterns. Record shape as read from
// schematic.components.list on EasyEDA Pro 4.1.117.
func TestNetflagSymbolDecidesRailRole(t *testing.T) {
	flag := func(net, symbol string) string {
		return `{"componentType":"netflag","name":"` + net + `","net":"` + net + `","symbol":{"name":"` + symbol + `"},"component":{"name":"` + symbol + `"}}`
	}
	var m map[string]any
	raw := `{"components":[` +
		flag("V3V3", "Power-5V") + `,` + flag("VDDA", "Power-5V") + `,` + flag("DC_PROTECTED", "Power-5V") + `,` +
		flag("SGND", "Ground-GND") + `,` + flag("AG", "AnalogGround-AGND") + `,` +
		flag("ODD", "Power-5V") + `,` + flag("ODD", "Ground-GND") + `,` +
		`{"componentType":"netport","name":"SDA","net":"SDA","symbol":{"name":"NetPort-BI"}},` +
		`{"componentType":"part","designator":"U1","pins":[{"number":"1","net":"V3V3"},{"number":"2","net":"VDDA"},{"number":"3","net":"DC_PROTECTED"},{"number":"4","net":"SGND"},{"number":"5","net":"AG"},{"number":"6","net":"ODD"},{"number":"7","net":"SDA"},{"number":"8","net":"+5V"}]}]}`
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatal(err)
	}
	d, err := FromRead(m)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][2]string{
		"V3V3": {"global", "power"}, "VDDA": {"global", "power"}, "DC_PROTECTED": {"global", "power"},
		"SGND": {"global", "ground"}, "AG": {"global", "ground"},
		"ODD": {"local", "signal"}, // conflicting rail symbols: keep the name-based role
		"SDA": {"local", "signal"}, "+5V": {"global", "power"},
	}
	for _, n := range d.Nets {
		w, ok := want[n.Name]
		if !ok {
			t.Fatalf("unexpected net %q", n.Name)
		}
		if n.Scope != w[0] || n.Role != w[1] {
			t.Errorf("%s: got %s/%s, want %s/%s", n.Name, n.Scope, n.Role, w[0], w[1])
		}
	}
	if len(d.Nets) != len(want) {
		t.Fatalf("got %d nets, want %d", len(d.Nets), len(want))
	}
}
