package pcbrouting

import "testing"

func TestJointOrderRestartsMoveFailingDemandFirstThenReverse(t *testing.T) {
	demands := []Demand{{ID: "A", Net: "A"}, {ID: "B", Net: "B"}, {ID: "C", Net: "C"}}
	orders := jointOrderRestarts(demands, "B")
	if len(orders) != 2 {
		t.Fatalf("restarts = %d, want 2: %+v", len(orders), orders)
	}
	if orders[0][0].ID != "B" || orders[0][1].ID != "A" || orders[0][2].ID != "C" {
		t.Fatalf("failing-first order wrong: %+v", orders[0])
	}
	if orders[1][0].ID != "C" || orders[1][1].ID != "B" || orders[1][2].ID != "A" {
		t.Fatalf("reversed order wrong: %+v", orders[1])
	}
	// When the failing demand already leads, the restart would repeat the
	// declared order; only the reversal remains.
	leading := jointOrderRestarts(demands, "A")
	if len(leading) != 1 || leading[0][0].ID != "C" {
		t.Fatalf("duplicate restart not removed: %+v", leading)
	}
	if got := jointOrderRestarts(demands, ""); len(got) != 1 || got[0][0].ID != "C" {
		t.Fatalf("unknown failing demand should only reverse: %+v", got)
	}
}
