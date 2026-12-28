package route_test

import (
	"math/rand"
	"testing"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/board"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/check"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/route"
)

// 左侧两条固定扇出，右侧 3×4 阵列中选出两个终点和第三条网的两个焊盘。
func pairedBoard(sites []int) (*board.Board, *route.Problem) {
	b := newBoard(150, 115)
	b.DualLayer = true
	nets := []string{"A", "B", "C"}
	var fans []route.Fanout
	for j, y := range []float64{35, 80} {
		name := nets[j]
		pad(b, name+"1", name, 0, 25, y, 10, 10)
		fans = append(fans, route.Fanout{Net: name, Pad: name + "1", Layer: 0, Via: [2]float64{55, y}, Pts: [][2]float64{{55, y}, {25, y}}})
	}
	for j, k := range sites {
		pad(b, string(rune('a'+j)), nets[min(j, 2)], 0, float64(85+22*(k%3)), float64(25+22*(k/3)), 10, 10)
	}
	return b, route.Build(b, nets, fans, route.DefaultRules())
}

func solvePaired(sites []int) (route.Stats, bool) {
	b, p := pairedBoard(sites)
	out, st := route.Solve(p, route.Options{Iters: 4, RipRounds: 2, LayerCost: [3]float64{3, 3, 1.5}, RetryCorridor: true})
	return st, st.Unrouted == 0 && len(check.Plan(b, route.ToPlan(p, out), lim)) == 0
}

func TestPriorityLanes(t *testing.T) {
	for _, tc := range []struct {
		sites        []int
		retry, valid bool
	}{
		{[]int{2, 1, 10, 0}, true, true},
		{[]int{11, 4, 0, 10}, false, true},
		{[]int{1, 3, 11, 0}, true, false},
	} {
		st, valid := solvePaired(tc.sites)
		if st.PriorityTried != tc.retry || valid != tc.valid {
			t.Errorf("sites %v: %+v valid=%v", tc.sites, st, valid)
		}
	}
}

func BenchmarkPairedLanes(b *testing.B) {
	var passed, retried, recovered int
	for i := 0; i < b.N; i++ {
		rng := rand.New(rand.NewSource(2))
		for sample := 0; sample < 120; sample++ {
			st, valid := solvePaired(rng.Perm(12)[:4])
			if valid {
				passed++
			}
			if st.PriorityTried {
				retried++
				if valid {
					recovered++
				}
			}
		}
	}
	b.ReportMetric(float64(passed)/float64(b.N), "passed/op")
	b.ReportMetric(float64(retried)/float64(b.N), "retried/op")
	b.ReportMetric(float64(recovered)/float64(b.N), "recovered/op")
}
