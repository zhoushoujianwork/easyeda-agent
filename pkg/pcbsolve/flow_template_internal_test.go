package pcbsolve

import (
	"context"
	"reflect"
	"testing"
)

func laneGridTemplateGroups(grid *laneBaseGrid) []flowTemplateGroup {
	nodeCount := len(grid.layers) * grid.nx * grid.ny
	var passPairs, centerPairs, edgePairs []flowPair
	var passMeta, centerMeta, edgeMeta []flowTemplateMeta
	for baseIdx, ok := range grid.passable {
		if ok {
			passPairs = append(passPairs, flowPair{from: 2 * baseIdx, to: 2*baseIdx + 1, cap: 1})
			passMeta = append(passMeta, flowTemplateMeta{baseA: baseIdx, baseB: baseIdx})
		}
	}
	for ci, used := range grid.centerUsed {
		if used {
			entity := nodeCount + ci
			centerPairs = append(centerPairs, flowPair{from: 2 * entity, to: 2*entity + 1, cap: 1})
			centerMeta = append(centerMeta, flowTemplateMeta{baseA: -1, baseB: -1})
		}
	}
	for i := range grid.edges {
		e := &grid.edges[i]
		from, to := e.fromCell(), int(e.to)
		edgePairs = append(edgePairs, flowPair{from: 2*from + 1, to: 2 * to, cap: 1})
		edgeMeta = append(edgeMeta, flowTemplateMeta{baseA: from, baseB: to, via: e.viaEdge()})
	}
	return []flowTemplateGroup{
		{pairs: passPairs, meta: passMeta},
		{pairs: centerPairs, meta: centerMeta},
		{pairs: edgePairs, meta: edgeMeta},
	}
}

// buildLaneFlowStaticTemplate must be byte-for-byte equivalent to the generic
// group builder while avoiding temporary pair/meta slices on the hot grid path.
func templateOrigCaps(tpl *flowStaticTemplate) []int8 {
	if !tpl.forwardCaps {
		return tpl.origCaps
	}
	caps := make([]int8, len(tpl.edgeTo))
	for i := range caps {
		caps[i] = tpl.origCap(i)
	}
	return caps
}

func TestLaneFlowStaticTemplateMatchesGroupBuilder(t *testing.T) {
	board := escapeBoard()
	for _, req := range []LaneFlowRequest{
		{Pitch: 20, Width: 9.84},
		{Pitch: 40, Width: 9.84},
		{Pitch: 20, Width: 9.84, AvoidVias: true},
	} {
		grid, ok := buildLaneBaseGridUncachedKeepEdges(context.Background(), board, req)
		if !ok {
			t.Fatalf("grid build failed for %+v", req)
		}
		groups := laneGridTemplateGroups(&grid)
		old := buildFlowStaticTemplateGroups(groups, 2*(len(grid.passable)+len(grid.centerUsed)))
		cur := grid.staticTemplate
		if cur == nil {
			t.Fatalf("specialized template nil for %+v", req)
		}
		if old.nodes != cur.nodes || !reflect.DeepEqual(old.offsets, cur.offsets) ||
			!reflect.DeepEqual(old.fwdEnd, cur.fwdEnd) {
			t.Fatalf("header mismatch for %+v", req)
		}
		if !reflect.DeepEqual(old.edgeTo, cur.edgeTo) || len(old.edgeRev) != len(cur.edgeRev) {
			t.Fatalf("edges mismatch for %+v", req)
		}
		for i := range old.edgeRev {
			if old.edgeRevIndex(i) != cur.edgeRevIndex(i) {
				t.Fatalf("edgeRev mismatch at %d for %+v: %d vs %d", i, req, old.edgeRevIndex(i), cur.edgeRevIndex(i))
			}
		}
		if !reflect.DeepEqual(templateOrigCaps(old), templateOrigCaps(cur)) ||
			!reflect.DeepEqual(old.viaPairs, cur.viaPairs) || len(old.viaPairs) != len(cur.viaPairs) {
			t.Fatalf("template indexes mismatch for %+v", req)
		}
		for i := range old.viaPairs {
			if old.viaBaseB(i) != cur.viaBaseB(i) {
				t.Fatalf("via baseB mismatch at %d for %+v: %d vs %d", i, req, old.viaBaseB(i), cur.viaBaseB(i))
			}
		}
	}
}
