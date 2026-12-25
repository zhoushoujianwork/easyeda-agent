package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/zhoushoujianwork/easyeda-agent/internal/connectivity"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/schnetaudit"
)

func TestSchNetAuditCmd_OfflineFromConnectivityIR(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "conn.json")

	doc := connectivity.Document{
		SchemaVersion: "1.4",
		ProjectID:     "p1",
		Components: []connectivity.Component{
			{
				ID: "u1", Ref: "U1", PageName: "MCU",
				Device: connectivity.Device{UUID: "d1", Name: "ESP32-S3"},
				Pins: []connectivity.Pin{
					{Number: "1", Name: "3V3"},
					{Number: "2", Name: "TXD"},
					{Number: "3", Name: "UNUSED", NoConnected: true},
				},
			},
			{
				ID: "fb1", Ref: "FB1", PageName: "Power",
				Device: connectivity.Device{UUID: "d2", Name: "600R"},
				Pins:   []connectivity.Pin{{Number: "1"}, {Number: "2"}},
			},
			{
				ID: "u2", Ref: "U2", PageName: "RF",
				Device: connectivity.Device{UUID: "d3", Name: "LNA"},
				Pins: []connectivity.Pin{
					{Number: "1", Name: "VDD_RF"},
					{Number: "2", Name: "RXD"},
				},
			},
		},
		Nets: []connectivity.Net{
			{ID: "n1", Name: "+3V3", Role: "power"},
			{ID: "n2", Name: "RF_RAIL"},
			{ID: "n3", Name: "UART_TX"},
		},
		Connections: []connectivity.Connection{
			{ComponentID: "u1", PinNumber: "1", NetID: "n1"},
			{ComponentID: "fb1", PinNumber: "1", NetID: "n1"},
			{ComponentID: "fb1", PinNumber: "2", NetID: "n2"},
			{ComponentID: "u2", PinNumber: "1", NetID: "n2"},
			{ComponentID: "u1", PinNumber: "2", NetID: "n3"},
			{ComponentID: "u2", PinNumber: "2", NetID: "n3"},
		},
	}
	blob, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal connectivity: %v", err)
	}
	if err := os.WriteFile(path, blob, 0o600); err != nil {
		t.Fatalf("write connectivity: %v", err)
	}

	var stdout, stderr bytes.Buffer
	win := ""
	cmd := newSchNetAuditCmd(&appConfig{}, &win, &stdout, &stderr)
	cmd.SetArgs([]string{"--from", path, "--json"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("expected clean cross-page connectivity to pass, err=%v out=%s", err, stdout.String())
	}
	var rep schnetaudit.Report
	if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
		t.Fatalf("unmarshal audit report: %v", err)
	}
	if rep.Verdict != "pass" || rep.Summary.PropagatedPowerNets != 1 {
		t.Fatalf("expected pass + 1 propagated power net (RF_RAIL via FB1), got %+v", rep)
	}

	// Add a typo power net and verify non-zero exit.
	doc.Components[0].Pins = append(doc.Components[0].Pins, connectivity.Pin{Number: "4", Name: "VDDA"})
	doc.Nets = append(doc.Nets, connectivity.Net{ID: "n_bad", Name: "VCC_TYPO123", Role: "power"})
	doc.Connections = append(doc.Connections, connectivity.Connection{ComponentID: "u1", PinNumber: "4", NetID: "n_bad"})
	badBlob, _ := json.Marshal(doc)
	badPath := filepath.Join(dir, "conn-bad.json")
	_ = os.WriteFile(badPath, badBlob, 0o600)

	stdout.Reset()
	cmd2 := newSchNetAuditCmd(&appConfig{}, &win, &stdout, &stderr)
	cmd2.SetArgs([]string{"--from", badPath, "--json"})
	if err := cmd2.Execute(); err == nil {
		t.Fatalf("expected error for unreferenced power net typo")
	}
	var rep2 schnetaudit.Report
	if err := json.Unmarshal(stdout.Bytes(), &rep2); err != nil {
		t.Fatalf("unmarshal failed audit report: %v", err)
	}
	if rep2.Verdict != "fail" || rep2.Summary.UnreferencedPowerNets != 1 {
		t.Fatalf("expected unreferenced-power-net failure, got %+v", rep2)
	}
}
