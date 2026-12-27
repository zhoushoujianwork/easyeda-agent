package route_test

import (
	"testing"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/route"
)

func TestBlockedPairsNeedsViaBetweenLayers(t *testing.T) {
	b := newBoard(200, 150)
	b.DualLayer = true
	pad(b, "A.1", "A", 0, 40, 50, 10, 10)
	pad(b, "J.1", "A", 1, 160, 50, 10, 10)
	pad(b, "A.2", "B", 0, 40, 100, 10, 10)
	pad(b, "J.2", "B", 0, 160, 100, 10, 10)
	p := route.Build(b, []string{"A", "B"}, nil, route.DefaultRules())
	if blocked := route.BlockedPairs(p); blocked[0] || blocked[1] {
		t.Fatal(blocked)
	}
	for i := range p.Sv {
		p.Sv[i] = -1
	}
	if blocked := route.BlockedPairs(p); !blocked[0] || blocked[1] {
		t.Fatal(blocked)
	}

	outs, st := route.Solve(p, route.Options{Blocked: route.BlockedPairs(p), RipRounds: 10})
	if !outs[0].Failed || outs[1].Failed || st.Iterations != 1 || st.Unrouted != 1 || len(outs[0].Paths) != 0 || len(outs[1].Paths) == 0 {
		t.Fatalf("mixed reach: %+v %+v", outs, st)
	}
}
