package app

import (
	"io"
	"strings"
	"testing"
)

// 来自 DEV 中的最小上拉电路，已删除库与工程身份。坐标为原理图 raw，y 向上。
// 去掉 T 形分支的端口后，普通直连仍应能保留。这里只测试离线规划和写前检查。
func zaMarkedBranchInput(t *testing.T) zaInput {
	t.Helper()
	in, err := readZoneArrangeScene("testdata/zone_arrange_marked_branch.json")
	if err != nil {
		t.Fatal(err)
	}
	return in
}

func TestZoneArrangeMarkedBranch(t *testing.T) {
	for _, kind := range []string{"netport", "netflag", "netlabel"} {
		t.Run(kind, func(t *testing.T) {
			in := zaMarkedBranchInput(t)
			in.comps[3].ComponentType = kind
			in.zones = map[string]*schZoneClaim{"control": {Zone: "control", Parts: []string{"U1", "R2"}}}
			out, scene := zaPlanMode(t, in, zaDecoupleCrossZone)
			want := "IO0 [R2:1 U1:27]"
			if kind == "netlabel" {
				want = "netlabel" // 原有覆盖检查先拒绝这种标记。
			}
			if out.Verdict != "pass" || !strings.Contains(out.ApplyRefusal, want) || schCompactWaiveRefusal(out, nil) != "" {
				t.Fatalf("verdict=%s refusal=%q", out.Verdict, out.ApplyRefusal)
			}
			out.ApplyRefusal = ""
			if err := runZoneArrangeApply(nil, "", "", out, scene, defaultPartitionOpts(), io.Discard, io.Discard, nil); err == nil || !strings.Contains(err.Error(), "区内直连") {
				t.Fatalf("落地没有独立拒绝拆线: %v", err)
			}
		})
	}
}

func TestZoneArrangeSeparateMarkersOnSameNet(t *testing.T) {
	in := zaMarkedBranchInput(t)
	out, scene := zaPlanMode(t, in, zaDecoupleCrossZone)
	if !strings.Contains(out.ApplyRefusal, "IO0 [R2:1 U1:27]") {
		t.Fatalf("原始 T 形直连未被拒绝: %q", out.ApplyRefusal)
	}
	peer := in.comps[3]
	peer.ID, peer.X, peer.Y = "peer", 520, 525
	scene.source.comps = append(in.comps, peer)
	scene.source.wires = []schGroupWire{{Points: []float64{500, 525, 520, 525}}, {Points: []float64{545, 535, 545, 525, 565, 525}}}
	if err := zaaGateMarkedTrees(out, scene); err != nil {
		t.Fatalf("分离的同名端子被当作直连: %v", err)
	}
}

func zaUnmarkedBranchInput(t *testing.T) zaInput {
	t.Helper()
	in := zaMarkedBranchInput(t)
	in.comps = append(in.comps[:3], in.comps[4:]...)
	in.wires[1] = schGroupWire{ID: "joined", Points: []float64{500, 525, 545, 525, 545, 535}}
	return in
}

func TestZoneArrangeUnmarkedBranch(t *testing.T) {
	out, _ := zaPlanMode(t, zaUnmarkedBranchInput(t), zaDecoupleCrossZone)
	if out.Verdict != "pass" || out.ApplyRefusal != "" || len(out.KeptWires) != 1 || zaWireTreeKey(out.KeptWires[0].Pins) != "R2:1 U1:27" {
		t.Fatalf("无标记直连应保留: refusal=%q wires=%v", out.ApplyRefusal, out.KeptWires)
	}
}
