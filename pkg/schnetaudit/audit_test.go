package schnetaudit

import (
	"math"
	"testing"
)

func TestAudit_CrossPageMergeAndShortSymbol(t *testing.T) {
	doc := Document{
		ProjectID: "proj-1",
		Components: []Component{
			{
				ID: "c_u1", Ref: "U1", Name: "MCU", PageName: "Page1",
				Pins: []Pin{
					{Number: "1", Name: "VCC"},
					{Number: "2", Name: "TXD"},
					{Number: "3", Name: "NC_PIN", NoConnected: true},
					{Number: "4", Name: "PA9"},
				},
			},
			{
				ID: "c_u2", Ref: "U2", Name: "UART", PageName: "Page2",
				Pins: []Pin{
					{Number: "1", Name: "VCC"},
					{Number: "2", Name: "RXD"},
					{Number: "3", Name: "UART_RXD"},
				},
			},
			{
				// Short symbol bridging PA9 <-> UART_RXD (must not count as effective component)
				ID: "c_sh1", Ref: "NT1", Name: "Short_Symbol", Role: "short_symbol", PageName: "Page1",
				Pins: []Pin{{Number: "1"}, {Number: "2"}},
			},
		},
		Nets: []Net{
			{ID: "n_vcc", Name: "+3V3", Role: "power"},
			{ID: "n_tx", Name: "MCU_TX"},
			{ID: "n_pa9", Name: "PA9"},
			{ID: "n_urx", Name: "UART_RXD"},
		},
		Connections: []Connection{
			{ComponentID: "c_u1", PinNumber: "1", NetID: "n_vcc"},
			{ComponentID: "c_u2", PinNumber: "1", NetID: "n_vcc"},
			{ComponentID: "c_u1", PinNumber: "2", NetID: "n_tx"},
			{ComponentID: "c_u2", PinNumber: "2", NetID: "n_tx"},
			{ComponentID: "c_u1", PinNumber: "4", NetID: "n_pa9"},
			{ComponentID: "c_sh1", PinNumber: "1", NetID: "n_pa9"},
			{ComponentID: "c_sh1", PinNumber: "2", NetID: "n_urx"},
			{ComponentID: "c_u2", PinNumber: "3", NetID: "n_urx"},
		},
	}

	rep := Audit(doc, DefaultOptions())
	if rep.Verdict != "pass" || !rep.OK {
		t.Fatalf("expected pass for clean cross-page + short-symbol schematic, got verdict=%s findings=%+v", rep.Verdict, rep.Findings)
	}
	if rep.Summary.ShortSymbols != 1 || rep.Summary.EffectiveComponents != 2 {
		t.Fatalf("unexpected component summary: %+v", rep.Summary)
	}
	if len(rep.Pages) != 2 {
		t.Fatalf("expected 2 pages, got %v", rep.Pages)
	}
}

func TestAudit_UnreferencedPowerTypoAndSinglePin(t *testing.T) {
	doc := Document{
		Components: []Component{
			{
				ID: "u1", Ref: "U1", PageName: "MCU",
				Pins: []Pin{
					{Number: "1", Name: "VDD"},
					{Number: "2", Name: "GPIO0"},
					{Number: "3", Name: "GPIO1"},
				},
			},
			{
				ID: "r1", Ref: "R1", PageName: "Power",
				Pins: []Pin{{Number: "1"}, {Number: "2"}},
			},
		},
		Nets: []Net{
			{ID: "n_typo", Name: "MCU_3V3123", Role: "power"}, // typo power net, only 1 pin!
			{ID: "n_sig", Name: "EN_ORPHAN"},                  // single-pin signal net
			{ID: "n_vcc", Name: "+3V3", Role: "power"},
		},
		Connections: []Connection{
			{ComponentID: "u1", PinNumber: "1", NetID: "n_typo"},
			{ComponentID: "u1", PinNumber: "2", NetID: "n_sig"},
			// u1 pin 3 unconnected & not NC => dangling-pin
			{ComponentID: "r1", PinNumber: "1", NetID: "n_vcc"},
			{ComponentID: "r1", PinNumber: "2", NetID: "n_vcc"},
		},
	}

	rep := Audit(doc, DefaultOptions())
	if rep.Verdict != "fail" || rep.OK {
		t.Fatalf("expected fail for unreferenced power typo, got %+v", rep)
	}
	if rep.Summary.UnreferencedPowerNets != 1 {
		t.Fatalf("expected 1 unreferenced power net, got %+v", rep.Summary)
	}
	if rep.Summary.SinglePinNets != 1 {
		t.Fatalf("expected 1 single-pin net, got %+v", rep.Summary)
	}
	if rep.Summary.DanglingPins != 1 {
		t.Fatalf("expected 1 dangling pin, got %+v", rep.Summary)
	}
}

func TestAudit_PowerPropagationFixedPointAndNoFalseMatch(t *testing.T) {
	doc := Document{
		Components: []Component{
			{ID: "u_src", Ref: "U1", Pins: []Pin{{Number: "1", Name: "VOUT"}}},
			{ID: "fb1", Ref: "FB1", Value: "600R@100MHz", Pins: []Pin{{Number: "1"}, {Number: "2"}}},
			{ID: "r_shunt", Ref: "R1", Value: "10mR 1%", Pins: []Pin{{Number: "1"}, {Number: "2"}}},
			{ID: "r_pull", Ref: "R2", Value: "10k", Pins: []Pin{{Number: "1"}, {Number: "2"}}},
			{ID: "led1", Ref: "LED1", Value: "Green", Pins: []Pin{{Number: "1"}, {Number: "2"}}},
			{ID: "u_load", Ref: "U2", Pins: []Pin{{Number: "1", Name: "AVDD"}, {Number: "2", Name: "SIG"}, {Number: "3", Name: "LED_K"}}},
		},
		Nets: []Net{
			{ID: "n_in", Name: "+5V"},
			{ID: "n_mid", Name: "FILTERED_RAIL"},
			{ID: "n_load", Name: "SENSE_OUT"},
			{ID: "n_sig", Name: "PULL_SIG"},
			{ID: "n_led", Name: "LED_NODE"},
		},
		Connections: []Connection{
			{ComponentID: "u_src", PinNumber: "1", NetID: "n_in"},
			{ComponentID: "fb1", PinNumber: "1", NetID: "n_in"},
			{ComponentID: "fb1", PinNumber: "2", NetID: "n_mid"},
			{ComponentID: "r_shunt", PinNumber: "1", NetID: "n_mid"},
			{ComponentID: "r_shunt", PinNumber: "2", NetID: "n_load"},
			{ComponentID: "u_load", PinNumber: "1", NetID: "n_load"},
			// 10k resistor must NOT propagate power
			{ComponentID: "r_pull", PinNumber: "1", NetID: "n_in"},
			{ComponentID: "r_pull", PinNumber: "2", NetID: "n_sig"},
			{ComponentID: "u_load", PinNumber: "2", NetID: "n_sig"},
			// LED1 starts with "L" but exact alpha prefix is "LED", must NOT propagate power
			{ComponentID: "led1", PinNumber: "1", NetID: "n_in"},
			{ComponentID: "led1", PinNumber: "2", NetID: "n_led"},
			{ComponentID: "u_load", PinNumber: "3", NetID: "n_led"},
		},
	}

	rep := Audit(doc, DefaultOptions())
	gotPower := map[string]PowerNetInfo{}
	for _, p := range rep.PowerNets {
		gotPower[p.Net] = p
	}
	if _, ok := gotPower["+5V"]; !ok {
		t.Fatalf("expected +5V to be power net")
	}
	if p, ok := gotPower["FILTERED_RAIL"]; !ok || p.Source != "propagated" || len(p.ViaComponents) != 1 {
		t.Fatalf("expected FILTERED_RAIL propagated through FB1, got %+v", p)
	}
	if p, ok := gotPower["SENSE_OUT"]; !ok || p.Source != "propagated" || len(p.ViaComponents) != 2 {
		t.Fatalf("expected SENSE_OUT propagated through FB1->R1(10mR), got %+v", p)
	}
	if _, ok := gotPower["PULL_SIG"]; ok {
		t.Fatalf("10k resistor R2 must not propagate power to PULL_SIG")
	}
	if _, ok := gotPower["LED_NODE"]; ok {
		t.Fatalf("LED1 must not propagate power (exact prefix LED != L)")
	}
}

func TestParseResistanceOhm(t *testing.T) {
	cases := []struct {
		raw  string
		want float64
		ok   bool
	}{
		{"0R", 0, true},
		{"0Ω", 0, true},
		{"10mR", 0.01, true},
		{"10mΩ 1%", 0.01, true},
		{"0.05R", 0.05, true},
		{"R010", 0.01, true},
		{"R005", 0.005, true},
		{"0R02", 0.02, true},
		{"4R7", 4.7, true},
		{"10k", 10000, true},
		{"1M", 1e6, true},
		{"100nF", 0, false},
		{"STM32F4", 0, false},
	}
	for _, tc := range cases {
		got, ok := ParseResistanceOhm(tc.raw)
		if ok != tc.ok {
			t.Errorf("ParseResistanceOhm(%q) ok=%v, want %v (got=%v)", tc.raw, ok, tc.ok, got)
			continue
		}
		if ok && math.Abs(got-tc.want) > 1e-9 {
			t.Errorf("ParseResistanceOhm(%q) = %v, want %v", tc.raw, got, tc.want)
		}
	}
}
