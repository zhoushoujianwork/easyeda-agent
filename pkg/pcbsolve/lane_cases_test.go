package pcbsolve

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcblayout"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbmodel"
)

type laneCaseExpectation struct {
	Pitch            float64 `json:"pitch"`
	Width            float64 `json:"width"`
	Seed             int64   `json:"seed"`
	AvoidVias        bool    `json:"avoidVias"`
	ReserveCorners   bool    `json:"reserveCorners"`
	ReserveViaTracks bool    `json:"reserveViaTracks"`
	ExactFallback    bool    `json:"exactFallback"`
	AssignFlow       int     `json:"assignFlow"`
	ExactRoutes      int     `json:"exactRoutes"`
	RequireCheck     bool    `json:"requireCheck"`
}

func readLaneJSON(t *testing.T, path string, dst any) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
}

func TestLaneFileCases(t *testing.T) {
	specs, err := filepath.Glob("testdata/lane/*/lane.json")
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(specs)
	if len(specs) < 8 {
		t.Fatalf("expected at least eight lane cases, got %d", len(specs))
	}
	for _, specPath := range specs {
		specPath := specPath
		dir := filepath.Dir(specPath)
		name := filepath.Base(dir)
		t.Run(name, func(t *testing.T) {
			var board pcbmodel.Board
			var request Request
			var expect laneCaseExpectation
			readLaneJSON(t, filepath.Join(dir, "board.json"), &board)
			readLaneJSON(t, filepath.Join(dir, "request.json"), &request)
			readLaneJSON(t, specPath, &expect)
			if expect.Pitch <= 0 {
				expect.Pitch = 20
			}
			if expect.Width <= 0 {
				expect.Width = 9.84
			}
			var nets []LaneFlowNet
			for _, demand := range request.Routing.Demands {
				escapes := EscapePortsForDemand(board, demand, expect.Pitch, 4)
				net := LaneFlowNet{}
				for _, port := range escapes.From {
					net.Starts = append(net.Starts, LaneCell{Layer: port.Layer, Point: port.End, Run: append([]pcbmodel.Point(nil), port.Run...)})
				}
				for _, port := range escapes.To {
					net.Goals = append(net.Goals, LaneCell{Layer: port.Layer, Point: port.End, Run: append([]pcbmodel.Point(nil), port.Run...)})
				}
				nets = append(nets, net)
			}
			assignment := LaneAssign(board, LaneFlowRequest{
				Pitch: expect.Pitch, Width: expect.Width, AvoidVias: expect.AvoidVias, Nets: nets,
			}, LaneAssignOptions{
				Seed: expect.Seed, ReserveCorners: expect.ReserveCorners, ReserveViaTracks: expect.ReserveViaTracks,
			})
			if assignment.Flow != expect.AssignFlow {
				t.Fatalf("assignment flow = %d, want %d (phase %.2f, unassigned %v)", assignment.Flow, expect.AssignFlow, assignment.Phase, assignment.Unassigned)
			}
			emitted := LaneDetailEmit(context.Background(), board, request.Routing, assignment, LaneDetailOptions{
				Pitch: expect.Pitch, ExactFallback: expect.ExactFallback,
			})
			if len(emitted.Routes) != expect.ExactRoutes {
				t.Fatalf("exact routes = %d, want %d (failed %v)", len(emitted.Routes), expect.ExactRoutes, emitted.Failed)
			}
			if !expect.RequireCheck {
				return
			}
			candidate := Candidate{
				ID:               "lane-case-" + name,
				BaseSemanticHash: board.SemanticHash,
				RequestHash:      hashRequest(request),
				Board:            board,
				Routes:           emitted.Routes,
				Metrics:          candidateMetrics(pcblayout.Candidate{}, emitted.Routes),
			}
			if err := Check(context.Background(), board, request, candidate); err != nil {
				t.Fatalf("independent check: %v", err)
			}
		})
	}
}
