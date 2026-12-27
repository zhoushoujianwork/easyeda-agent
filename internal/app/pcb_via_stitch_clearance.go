package app

import (
	"fmt"
	"strings"
)

// The first version uses only two-layer boards, where the connector can
// enumerate both copper surfaces without silently skipping negative planes.
func filterViaStitchSites(snap *boardSnapshot, net string, points [][2]float64, pitch, hole, diameter float64) ([][2]float64, error) {
	if snap == nil || snap.CopperLayers != 2 {
		return nil, fmt.Errorf("--avoid-copper requires a measured two-layer board")
	}
	if !allFinite(pitch, hole, diameter) || hole <= 0 || diameter <= hole {
		return nil, fmt.Errorf("--avoid-copper requires a positive drill and larger via outer diameter")
	}
	if ok, limitations := snap.geometryCoverage(false).clearanceComplete(); !ok {
		return nil, fmt.Errorf("--avoid-copper: %s", strings.Join(limitations, "; "))
	}
	ctx, _, err := preparePCBRouteGeometryAreas(snap, false)
	if err != nil {
		return nil, fmt.Errorf("--avoid-copper: %w", err)
	}
	for _, field := range []string{pcbRuleFieldClearance, pcbRuleFieldClearanceTrackTrack, pcbRuleFieldCopperToEdge} {
		if !containsString(snap.Rules.Measured, field) {
			return nil, fmt.Errorf("--avoid-copper requires measured rule %s", field)
		}
	}
	extras, err := pcbBoardCopperExtras(snap, pcbCopperExtrasParse{contours: polygonSourceContours, paths: polygonSourcePaths})
	if err != nil {
		return nil, fmt.Errorf("--avoid-copper: %w", err)
	}
	ctx.slots, ctx.strokes = extras.slots, extras.strokes
	if pitch < diameter+snap.Rules.ClearanceMil {
		return nil, fmt.Errorf("--pitch must cover via diameter plus %.3g mil clearance", snap.Rules.ClearanceMil)
	}

	// Treat every measured rule region as a through-board obstacle for this
	// opt-in operation. This also covers restrictions specific to via placement.
	for _, raw := range snap.Copper.Regions {
		region, ok := raw.(map[string]any)
		if !ok || region["geometryAvailable"] != true {
			return nil, fmt.Errorf("--avoid-copper: region geometry unavailable")
		}
		contours, err := polygonSourceContours(region["source"])
		if err != nil {
			return nil, fmt.Errorf("--avoid-copper: region geometry unavailable: %w", err)
		}
		ctx.bans = append(ctx.bans, pcbCopperArea{Layer: pcbLayerMulti, Contours: contours})
	}

	clear, err := ctx.viaSiteChecker(net, diameter, nil, nil)
	if err != nil {
		return nil, fmt.Errorf("--avoid-copper: %w", err)
	}
	sites := make([][2]float64, 0, len(points))
	for _, point := range points {
		if clear(point[0], point[1]) {
			sites = append(sites, point)
		}
	}
	return sites, nil
}
