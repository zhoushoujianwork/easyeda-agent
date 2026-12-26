package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// zoneArrangeSceneFileSchema names the offline input of `sch zone-arrange --scene`:
// one schematic page described outside the editor. `components` uses the record
// shape of schematic.components.list (bbox and pins included, pins carrying
// `net`), `wires` the shape of schematic.wire.list, both in the connector's
// y-up coordinates. The file is the only source: nothing is read from a daemon.
const zoneArrangeSceneFileSchema = "easyeda.sch.scene/v1"

type zoneArrangeSceneFile struct {
	Schema     string `json:"schema"`
	Project    string `json:"project,omitempty"`
	Components []any  `json:"components"`
	Wires      []any  `json:"wires"`
	// ProjectNets: net names used elsewhere in the project, so a generated net
	// name does not meet one by accident. The scene's own nets are always added.
	ProjectNets []string `json:"projectNets,omitempty"`
}

// readZoneArrangeScene turns a scene file into the planner's input. The two net
// questions decoupling asks are answered from the file itself: every net a pin,
// wire or marker names, plus projectNets.
func readZoneArrangeScene(path string) (zaInput, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return zaInput{}, fmt.Errorf("read --scene: %w", err)
	}
	var f zoneArrangeSceneFile
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return zaInput{}, fmt.Errorf("parse --scene: %w", err)
	}
	if f.Schema != zoneArrangeSceneFileSchema {
		return zaInput{}, fmt.Errorf("--scene schema %q is not %s", f.Schema, zoneArrangeSceneFileSchema)
	}
	if len(f.Components) == 0 {
		return zaInput{}, fmt.Errorf("--scene has no components")
	}
	comps, err := parseLayoutComps(map[string]any{"components": f.Components})
	if err != nil {
		return zaInput{}, fmt.Errorf("--scene components: %w", err)
	}
	for _, c := range comps {
		if len(c.GeometryErrors) > 0 {
			return zaInput{}, fmt.Errorf("--scene component %q: %s", zaSceneLabel(c.Designator, c.ID), strings.Join(c.GeometryErrors, "; "))
		}
	}
	wires := parseSchWirePolylines(f.Wires, "primitiveId")
	if len(wires) != len(f.Wires) {
		return zaInput{}, fmt.Errorf("--scene wires: %d of %d records are not {primitiveId, line:[x0,y0,x1,y1,…]} with finite numbers", len(f.Wires)-len(wires), len(f.Wires))
	}
	names, pinNet := map[string]bool{}, map[string]string{}
	for _, n := range f.ProjectNets {
		if n = strings.TrimSpace(n); n != "" {
			names[n] = true
		}
	}
	for _, w := range wires {
		if w.Net != "" {
			names[w.Net] = true
		}
	}
	for _, item := range f.Components {
		m, _ := item.(map[string]any)
		if n := strings.TrimSpace(asString(m["net"])); n != "" {
			names[n] = true
		}
		des := strings.TrimSpace(asString(m["designator"]))
		pins, _ := m["pins"].([]any)
		for _, p := range pins {
			pm, _ := p.(map[string]any)
			net, num := strings.TrimSpace(asString(pm["net"])), strings.TrimSpace(asString(pm["pinNumber"]))
			if net == "" {
				continue
			}
			names[net] = true
			if des != "" && num != "" {
				pinNet[strings.ToUpper(des+":"+num)] = net
			}
		}
	}
	return zaInput{project: zaSceneLabel(f.Project, "scene"), comps: comps, wires: wires, wireRead: schWireReadScene,
		noteSizes: map[string]zoneNoteSize{},
		nets: zaNetSource{
			project: func() (map[string]bool, bool) { return names, true },
			pinNet:  func() (map[string]string, bool) { return pinNet, true },
		}}, nil
}

func zaSceneLabel(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
