package connectivity

import (
	"strings"
	"testing"
)

func multiUnitRecord(subPart string, pins ...[2]string) map[string]any {
	list := []any{}
	for _, p := range pins {
		list = append(list, map[string]any{"number": p[0], "net": p[1], "noConnected": false})
	}
	return map[string]any{
		"componentType": "part", "designator": "U18", "primitiveId": "p-" + subPart, "uniqueId": "gge1_3", "subPartName": subPart,
		"x": 100.0, "y": 200.0, "device": map[string]any{"libraryUuid": strings.Repeat("a", 32), "uuid": strings.Repeat("b", 32)}, "pins": list,
	}
}

func TestFromReadFoldsSamePageMultiUnitDevice(t *testing.T) {
	d, err := FromRead(map[string]any{"components": []any{
		multiUnitRecord("BRIDGE.3", [2]string{"C1", "GND"}),
		multiUnitRecord("BRIDGE.1", [2]string{"A1", "PCIE_TXP"}),
		multiUnitRecord("BRIDGE.2", [2]string{"B1", "PCIE_TXP"}, [2]string{"B2", ""}),
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Components) != 1 {
		t.Fatalf("want one component, got %+v", d.Components)
	}
	c := d.Components[0]
	if c.ID != "cmp-U18" || c.Placement != nil || len(c.SubParts) != 3 || c.SubParts[0].Name != "BRIDGE.1" || c.SubParts[2].Placement == nil {
		t.Fatalf("units not folded: %+v", c)
	}
	if len(c.Pins) != 4 || c.Pins[0].Number != "A1" || c.Pins[0].SubPart != "BRIDGE.1" || c.Pins[3].SubPart != "BRIDGE.3" {
		t.Fatalf("pin attribution: %+v", c.Pins)
	}
	if len(d.Connections) != 3 || len(d.Nets) != 2 {
		t.Fatalf("connections/nets: %+v %+v", d.Connections, d.Nets)
	}
	if err := ValidatePlacementDesignators(d); err == nil || !strings.Contains(err.Error(), "multi-unit") {
		t.Fatalf("placement must refuse a folded multi-unit device: %v", err)
	}
}

func TestFromReadRejectsUnprovenMultiUnitIdentity(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(a, b map[string]any)
		want string
	}{
		{"distinct-uniqueId", func(_, b map[string]any) { b["uniqueId"] = "gge2" }, "different uniqueId"},
		{"missing-uniqueId", func(a, b map[string]any) { delete(a, "uniqueId"); delete(b, "uniqueId") }, "no uniqueId"},
		{"missing-subPartName", func(_, b map[string]any) { b["subPartName"] = "" }, "subPartName"},
		{"same-unit", func(_, b map[string]any) { b["subPartName"] = "BRIDGE.1" }, "more than once"},
		{"other-device", func(_, b map[string]any) { b["device"] = map[string]any{"uuid": strings.Repeat("c", 32)} }, "different devices"},
		{"binding-conflict", func(a, _ map[string]any) {
			a["otherProperty"] = map[string]any{ComponentIDProperty: "bridge"}
		}, "conflicting"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, b := multiUnitRecord("BRIDGE.1", [2]string{"A1", "GND"}), multiUnitRecord("BRIDGE.2", [2]string{"B1", "GND"})
			tc.edit(a, b)
			if _, err := FromRead(map[string]any{"components": []any{a, b}}); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

func TestFromReadSingleUnitPartUnchanged(t *testing.T) {
	d, err := FromRead(map[string]any{"components": []any{multiUnitRecord("BRIDGE.1", [2]string{"A1", "GND"})}})
	if err != nil {
		t.Fatal(err)
	}
	c := d.Components[0]
	if c.SubParts != nil || c.Placement == nil || c.Pins[0].SubPart != "" {
		t.Fatalf("single-unit part changed shape: %+v", c)
	}
}

// Renumbering keeps existing instances, so a folded multi-unit device passes
// the designator check that placement refuses (#365).
func TestValidateDesignatorsAcceptsMultiUnitDevice(t *testing.T) {
	d, err := FromRead(map[string]any{"components": []any{
		multiUnitRecord("BRIDGE.1", [2]string{"A1", "PCIE_TXP"}),
		multiUnitRecord("BRIDGE.2", [2]string{"B1", "PCIE_TXP"}),
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateDesignators(d); err != nil {
		t.Fatalf("designator check must accept a multi-unit device: %v", err)
	}
}

// EasyEDA Pro stores bare unit tokens ("1","2","3") for the units of a
// library part whose subPartNames are "A"/"B"/"C", even when placed with
// --sub-part A. A shared uniqueId plus one common device name must still fold
// the units instead of rejecting the provider's own placement output.
func bareUnitRecord(subPart, deviceName, deviceUUID string, pins ...[2]string) map[string]any {
	r := multiUnitRecord(subPart, pins...)
	r["designator"] = "U201"
	r["uniqueId"] = "a7665eu201shared01"
	r["name"] = deviceName
	d := map[string]any{"libraryUuid": "EELIB"}
	if deviceName != "" {
		d["name"] = deviceName
	}
	if deviceUUID != "" {
		d["uuid"] = deviceUUID
	}
	r["device"] = d
	return r
}

func TestFromReadFoldsBareUnitSubPartNames(t *testing.T) {
	const dev = "MOD_A7665E/SA_85(260326)"
	d, err := FromRead(map[string]any{"components": []any{
		bareUnitRecord("3", dev, "4b176a12e2b7b9e2", [2]string{"69", "GND"}),
		bareUnitRecord("1", dev, "4b176a12e2b7b9e2", [2]string{"1", "UART1_TX"}),
		bareUnitRecord("2", dev, "4b176a12e2b7b9e2", [2]string{"44", "MODEM_PON"}),
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Components) != 1 {
		t.Fatalf("want one component, got %+v", d.Components)
	}
	c := d.Components[0]
	if c.ID != "cmp-U201" || c.Placement != nil || len(c.SubParts) != 3 {
		t.Fatalf("bare units not folded: %+v", c)
	}
	for i, want := range []string{"1", "2", "3"} {
		if c.SubParts[i].Name != want {
			t.Fatalf("sub-part order/name[%d]=%q want %q", i, c.SubParts[i].Name, want)
		}
	}
	if len(c.Pins) != 3 || c.Pins[0].Number != "1" || c.Pins[0].SubPart != "1" || c.Pins[2].SubPart != "3" {
		t.Fatalf("pin attribution: %+v", c.Pins)
	}
	if len(d.Connections) != 3 || len(d.Nets) != 3 {
		t.Fatalf("connections/nets: %+v %+v", d.Connections, d.Nets)
	}
}

func TestFromReadRejectsUnprovenBareUnitNames(t *testing.T) {
	const dev = "MOD_A7665E/SA_85(260326)"
	for _, tc := range []struct {
		name string
		edit func(a, b map[string]any)
		want string
	}{
		{"same-unit", func(_, b map[string]any) { b["subPartName"] = "1" }, "more than once"},
		{"other-device-name", func(_, b map[string]any) { b["name"] = "OTHER"; b["device"].(map[string]any)["name"] = "OTHER" }, "different devices"},
		{"missing-device-name", func(a, b map[string]any) {
			a["name"], a["device"].(map[string]any)["name"] = "", ""
			b["name"], b["device"].(map[string]any)["name"] = "", ""
		}, "no common device name"},
		{"mixed-name-forms", func(_, b map[string]any) { b["subPartName"] = "BRIDGE.2" }, "mix"},
		{"whitespace-token", func(_, b map[string]any) { b["subPartName"] = "2 3" }, "bare unit token"},
		{"different-device-uuid", func(_, b map[string]any) { b["device"].(map[string]any)["uuid"] = strings.Repeat("c", 32) }, "different devices"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := bareUnitRecord("1", dev, "4b176a12e2b7b9e2", [2]string{"1", "GND"})
			b := bareUnitRecord("2", dev, "4b176a12e2b7b9e2", [2]string{"2", "GND"})
			a["device"].(map[string]any)["uuid"] = strings.Repeat("b", 32)
			b["device"].(map[string]any)["uuid"] = strings.Repeat("b", 32)
			tc.edit(a, b)
			if _, err := FromRead(map[string]any{"components": []any{a, b}}); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}
