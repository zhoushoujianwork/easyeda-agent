package daemon

import (
	"fmt"
	"testing"
	"time"
)

func TestRejectedOriginTrackerCapsAndOrders(t *testing.T) {
	tr := newRejectedOriginTracker()
	base := time.Unix(0, 0)
	for i := 0; i < maxRejectedOrigins+3; i++ {
		tr.record(fmt.Sprintf("https://o%d.example", i), base.Add(time.Duration(i)*time.Second))
	}
	got := tr.all()
	if len(got) != maxRejectedOrigins {
		t.Fatalf("len = %d, want %d", len(got), maxRejectedOrigins)
	}
	if got[0].Origin != fmt.Sprintf("https://o%d.example", maxRejectedOrigins+2) {
		t.Fatalf("most recent first, got %s", got[0].Origin)
	}
	if got[len(got)-1].Origin != "https://o3.example" {
		t.Fatalf("oldest kept should be o3, got %s", got[len(got)-1].Origin)
	}
	if newRejectedOriginTracker().all() != nil {
		t.Fatal("empty tracker should report nil")
	}
}
