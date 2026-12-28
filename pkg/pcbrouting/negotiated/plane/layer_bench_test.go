package plane_test

import (
	"testing"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/board"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/check"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/geom"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/plane"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/route"
)

// 30 个信号列位置，分别令两层、单层或无铜皮层承载跨线两端的 GND 过孔。
// 比较全层禁走与逐层限制。两者都要通过独立几何和铜皮复核。
func BenchmarkPlaneLayers(b *testing.B) {
	rules := route.DefaultRules()
	po := plane.DefaultOptions()
	limits := check.Limits{Clr: rules.Clr, ClrTT: rules.ClrTT, Edge: rules.Edge, ViaD: rules.ViaD, Plane: &po}
	var old, added, lost int
	for i := 0; i < b.N; i++ {
		for mask := 0; mask < 4; mask++ {
			for col := 0; col < 30; col++ {
				x := 82.5 + float64(col)*2.5
				boardCase := &board.Board{DualLayer: true, MaxX: 240, MaxY: 200,
					Outline: []geom.Pt{{X: 0, Y: 0}, {X: 240, Y: 0}, {X: 240, Y: 200}, {X: 0, Y: 200}},
					Vias:    []board.Via{{Net: "GND", X: 40, Y: 100, D: 24}, {Net: "GND", X: 200, Y: 100, D: 24}}}
				for l := 0; l < 2; l++ {
					name := "VCC"
					if mask&(1<<l) != 0 {
						name = "GND"
					}
					boardCase.Planes = append(boardCase.Planes, board.Plane{Net: name, Layer: l})
				}
				for j, y := range []float64{28, 172} {
					boardCase.Pads = append(boardCase.Pads, board.Pad{Key: []string{"A", "B"}[j], Net: "S", Layers: 3, X: x, Y: y, Rect: geom.Rect{X0: x - 5, Y0: y - 5, X1: x + 5, Y1: y + 5}})
				}
				p := route.Build(boardCase, []string{"S"}, nil, rules)
				valid := func(layered bool) bool {
					so := route.Options{Iters: 5, BanLayers: 3, LayerCost: [route.NL]float64{1, 2, 2}}
					if layered {
						so.AuditLayers = func(out []route.NetOut) map[string]uint8 {
							return plane.CulpritLayers(boardCase, route.ToPlan(p, out), po, nil)
						}
					} else {
						so.Audit = func(out []route.NetOut) []string { return plane.Culprits(boardCase, route.ToPlan(p, out), po) }
					}
					out, st := route.Solve(p, so)
					return st.Unrouted == 0 && len(check.Plan(boardCase, route.ToPlan(p, out), limits)) == 0
				}
				before, after := valid(false), valid(true)
				if before {
					old++
				}
				if after && !before {
					added++
				}
				if before && !after {
					lost++
				}
			}
		}
	}
	b.ReportMetric(float64(old)/float64(b.N), "baseline/op")
	b.ReportMetric(float64(added)/float64(b.N), "recovered/op")
	b.ReportMetric(float64(lost)/float64(b.N), "lost/op")
}
