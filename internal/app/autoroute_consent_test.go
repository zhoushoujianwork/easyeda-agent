package app

import (
	"strings"
	"testing"
)

func TestGateAutorouteActionRefusesWithoutUserRequest(t *testing.T) {
	for _, action := range []string{"pcb.route.auto", "pcb.route.auto.start", "pcb.import_autoroute"} {
		for _, payload := range []any{nil, map[string]any{"layers": []int{1, 2}}, map[string]any{"userRequested": "  "}} {
			if _, err := gateAutorouteAction(action, payload); err == nil || !strings.Contains(err.Error(), "route solve") {
				t.Fatalf("%s %v: want refusal pointing at AI routing, got %v", action, payload, err)
			}
		}
	}
}

func TestGateAutorouteActionStripsConsentAndPassesOthers(t *testing.T) {
	in := withAutorouteConsent(map[string]any{"layers": []int{1, 2}}, " 用户：可以自动布线 ")
	out, err := gateAutorouteAction("pcb.route.auto.start", in)
	if err != nil {
		t.Fatal(err)
	}
	m := out.(map[string]any)
	if _, ok := m[autorouteConsentKey]; ok {
		t.Fatalf("consent key must not reach the connector: %v", m)
	}
	if _, ok := m["layers"]; !ok {
		t.Fatalf("payload lost: %v", m)
	}
	if _, ok := in[autorouteConsentKey]; !ok {
		t.Fatal("caller payload must not be mutated")
	}
	// status / cancel / other actions are never gated.
	for _, action := range []string{"pcb.route.auto.status", "pcb.route.auto.cancel", "pcb.route.solve", "pcb.line.create"} {
		if _, err := gateAutorouteAction(action, nil); err != nil {
			t.Fatalf("%s gated: %v", action, err)
		}
	}
}

func TestAutorouteCommandsRefuseWithoutUserRequest(t *testing.T) {
	for _, args := range [][]string{
		{"pcb", "autoroute", "--net", "VBUS"},
		{"pcb", "import-autoroute", "route.ses"},
	} {
		var stdout, stderr strings.Builder
		root := newRootCmd(&stdout, &stderr)
		root.SetArgs(args)
		root.SetOut(&stdout)
		root.SetErr(&stderr)
		err := root.Execute()
		if err == nil || !strings.Contains(err.Error(), "--user-requested") {
			t.Fatalf("%v: want consent refusal, got %v (stderr %s)", args, err, stderr.String())
		}
	}
}
