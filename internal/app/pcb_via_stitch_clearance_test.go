package app

import "testing"

func TestViaStitchFiltersArcAndRefusesUnknownGeometry(t *testing.T) {
	_, snap := escapeFixture()
	snap.Rules.Measured = []string{pcbRuleFieldClearance, pcbRuleFieldClearanceTrackTrack, pcbRuleFieldCopperToEdge}
	snap.Copper.Arcs = []any{map[string]any{
		"primitiveId": "arc", "net": "SIG", "layer": 2.0,
		"startX": 100.0, "startY": 100.0, "endX": 200.0, "endY": 100.0,
		"arcAngle": 180.0, "lineWidth": 5.0,
	}}
	points := [][2]float64{{150, 50}, {150, 100}, {150, 150}}
	safe, err := filterViaStitchSites(snap, "GND", points, 50, 8, 16)
	if err != nil || len(safe) != 2 || safe[0] != points[1] || safe[1] != points[2] {
		t.Fatalf("arc clearance = %v, %v", safe, err)
	}
	snap.Copper.ArcsAvailable = nil
	if _, err := filterViaStitchSites(snap, "GND", points, 50, 8, 16); err == nil {
		t.Fatal("unknown arc inventory should stop placement")
	}
}
