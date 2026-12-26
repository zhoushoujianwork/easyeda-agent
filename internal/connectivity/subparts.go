package connectivity

import (
	"fmt"
	"sort"
	"strings"
)

// SubPart is one placed unit of a multi-unit device (EasyEDA Pro places each
// unit as its own schematic primitive; all units share one designator and one
// uniqueId and become a single footprint on the PCB). A component carries
// SubParts only when more than one unit was read back.
type SubPart struct {
	Name        string     `json:"name"`
	PrimitiveID string     `json:"primitiveId,omitempty"`
	PageID      string     `json:"pageId,omitempty"`
	PageName    string     `json:"pageName,omitempty"`
	Placement   *Placement `json:"placement,omitempty"`
}

// CheckMultiUnitParts decides whether raw part records that share a designator
// are the sub-parts of ONE physical device. It accepts only read-back evidence:
// every record must carry the same nonempty uniqueId, a distinct nonempty unit
// name, agreeing agent component bindings and, where hydrated, the same
// 32-character device uuid. Anything missing or conflicting is rejected so
// distinct parts are never merged.
//
// Two unit-name forms prove the grouping:
//   - "<device>.<unit>" (one common base, e.g. "BRIDGE.1"/"BRIDGE.2");
//   - a bare unit token (no dot/whitespace, e.g. "1"/"2"/"3"). EasyEDA Pro
//     stores this form for library parts whose sub-part names are "A"/"B"/"C"
//     even when placed with --sub-part A; for this form the records must also
//     share one nonempty device name (device.name or the record name).
func CheckMultiUnitParts(ref string, records []map[string]any) error {
	if len(records) < 2 {
		return nil
	}
	uniqueID := stringField(records[0], "uniqueId")
	if uniqueID == "" {
		return fmt.Errorf("%s: instances carry no uniqueId; cannot prove they are sub-parts of one device", ref)
	}
	base, binding, device, deviceName := "", "", "", ""
	names := map[string]bool{}
	dotted := false
	for i, r := range records {
		if id := stringField(r, "uniqueId"); id != uniqueID {
			return fmt.Errorf("%s: instances have different uniqueId (%q vs %q); distinct devices share the designator", ref, uniqueID, id)
		}
		name := strings.TrimSpace(stringField(r, "subPartName"))
		b, isDotted := subPartBase(name)
		if i == 0 {
			dotted = isDotted
		} else if isDotted != dotted {
			return fmt.Errorf("%s: subPartName values mix %q with %q; cannot prove a multi-unit device", ref, records[0]["subPartName"], name)
		}
		if !isDotted && !bareUnitToken(name) {
			if name == "" {
				return fmt.Errorf("%s: instance subPartName is empty; cannot prove a multi-unit device", ref)
			}
			return fmt.Errorf("%s: instance subPartName %q is neither a <device>.<unit> name nor a bare unit token; cannot prove a multi-unit device", ref, name)
		}
		if names[name] {
			return fmt.Errorf("%s: sub-part %q is placed more than once", ref, name)
		}
		names[name] = true
		var bound string
		if properties, ok := r["otherProperty"].(map[string]any); ok {
			value, _, err := componentBinding(properties, ComponentIDProperty)
			if err != nil {
				return fmt.Errorf("%s: %w", ref, err)
			}
			bound = value
		}
		dev := ""
		if d, ok := r["device"].(map[string]any); ok {
			if uuid := stringField(d, "uuid"); len(uuid) == 32 {
				dev = uuid
			}
		}
		devName := recordDeviceName(r)
		if i == 0 {
			base, binding, device, deviceName = b, bound, dev, devName
			continue
		}
		if b != base {
			return fmt.Errorf("%s: sub-parts belong to different devices (%q vs %q)", ref, base, b)
		}
		if bound != binding {
			return fmt.Errorf("%s: sub-parts carry conflicting %s bindings", ref, ComponentIDProperty)
		}
		if dev != "" && device != "" && dev != device {
			return fmt.Errorf("%s: sub-parts resolve to different devices (%s vs %s)", ref, device, dev)
		}
		if device == "" {
			device = dev
		}
		if !dotted && devName != deviceName {
			return fmt.Errorf("%s: bare unit names belong to different devices (%q vs %q)", ref, deviceName, devName)
		}
	}
	if !dotted && deviceName == "" {
		return fmt.Errorf("%s: bare unit subPartNames carry no common device name; cannot prove a multi-unit device", ref)
	}
	return nil
}

// bareUnitToken reports whether name is a bare unit token: nonempty, no dot
// and no whitespace. EasyEDA Pro writes such values ("1","2","3") for the
// units of a library part whose subPartNames are letters ("A","B","C").
func bareUnitToken(name string) bool {
	if name == "" || strings.Contains(name, ".") {
		return false
	}
	return !strings.ContainsAny(name, " \t\r\n")
}

// recordDeviceName is the measured device name a bare-unit group shares:
// device.name (hydrated identity) or the component record's own name.
func recordDeviceName(r map[string]any) string {
	if d, ok := r["device"].(map[string]any); ok {
		if name := strings.TrimSpace(stringField(d, "name")); name != "" {
			return name
		}
	}
	return strings.TrimSpace(stringField(r, "name"))
}

func subPartBase(name string) (string, bool) {
	i := strings.LastIndex(name, ".")
	if i <= 0 || i == len(name)-1 {
		return "", false
	}
	return name[:i], true
}

// GroupPartsByDesignator returns part records keyed by designator, in input
// order. A designator held by several records is accepted only when
// CheckMultiUnitParts proves they are units of one device.
func GroupPartsByDesignator(records []map[string]any) (map[string][]map[string]any, []string, error) {
	groups := map[string][]map[string]any{}
	order := []string{}
	for _, r := range records {
		ref, _ := r["designator"].(string)
		if _, ok := groups[ref]; !ok {
			order = append(order, ref)
		}
		groups[ref] = append(groups[ref], r)
	}
	for _, ref := range order {
		if err := CheckMultiUnitParts(ref, groups[ref]); err != nil {
			return nil, nil, err
		}
		sort.SliceStable(groups[ref], func(i, j int) bool {
			return stringField(groups[ref][i], "subPartName") < stringField(groups[ref][j], "subPartName")
		})
	}
	return groups, order, nil
}
