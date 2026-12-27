package negotiated

import (
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/route"
	"testing"
)

func TestChangesExcludesReroutedNets(t *testing.T) {
	plans := []route.PlanNet{{Net: "PA2"}, {Net: "PA3", Failed: true}, {Net: "PA0"}, {Net: "PA1", Failed: true}}
	gains, losses := changes(plans, []string{"PA0", "PA1"})
	if len(gains) != 1 || gains[0] != "PA2" || len(losses) != 1 || losses[0] != "PA1" {
		t.Fatal(gains, losses)
	}
}
