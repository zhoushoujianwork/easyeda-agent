package app

// pcb power-planes — the 4-layer power-distribution heuristic (#26 increment 2).
//
// The 2-layer pour conflict (two power nets can't both connect on one shared layer —
// ceshi stranded 5 of the 3V3 pads) is solved properly by dedicated inner planes.
// This command, validated on ceshi (DRC 31 → 10 → 3, No-Connection → 0):
//   1. ensures the board has ≥4 copper layers (pcb.stackup.set),
//   2. assigns GND to one inner layer and the power nets to another,
//   3. via-stitches every power/ground pad DOWN to its plane (a through via on that
//      net — the connection point the inner pour needs; without it the inner pour is
//      all isolated islands and deposits nothing),
//   4. pours each net on its inner layer, then rebuilds.
// The pour MUST come after the vias (empty otherwise). Power/ground nets are the
// isGlobalNet set (GND/3V3/VCC/…); everything else stays a routed signal.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"strings"
)

type ppNet struct {
	Net    string       `json:"net"`
	Layer  int          `json:"layer"`
	Pads   [][2]float64 `json:"-"`
	Vias   int          `json:"viasPlaced"`
	Poured bool         `json:"poured"`
	pourID string
}

// runPowerPlanes orchestrates the 4-layer power-plane build. gndLayer/powerLayer are
// inner-layer ids (15=Inner1, 16=Inner2 on a 4-layer board). gndAsPlane flips the GND
// inner layer to 内电层/PLANE after pouring (the verified pour-while-SIGNAL → flip →
// rebuild recipe; DRC stays clean — see the pcb-inner-plane-fill memory).
//
// allowStackupChange gates step 3: without it a board with fewer than 4 copper
// layers is REFUSED rather than re-stacked (T-11). A board that already has 4+
// copper layers never triggers the gate, since nothing needs changing.
func runPowerPlanes(cfg *appConfig, window string, gndLayer, powerLayer int, gndAsPlane, allowSignalFallback, dryRun, allowStackupChange bool, stdout, stderr io.Writer) error {
	// ADR-0004 Decision 4: dry-run 必须纯计算 —— 机械保证,Mutates 派发直接被拒。
	if dryRun {
		defer setDispatchDryRun(true)()
	}
	// Both planning and execution must start from the same reliable stackup.
	liveLayers, layerSource, err := copperLayerCount(cfg, window)
	if err != nil {
		return fmt.Errorf("power-planes stackup preflight: %w", err)
	}
	targetLayers := liveLayers
	if liveLayers < 4 {
		if !allowStackupChange {
			return fmt.Errorf("power-planes needs >=4 copper layers but the board has %d — refusing to re-stack it; use `easyeda pcb power-pour` for a 2-layer board. If the design explicitly requires an upgrade, use `easyeda pcb power-planes --allow-stackup-change` or `easyeda pcb stackup set --layers 4`", liveLayers)
		}
		targetLayers = 4
	}
	stackupPlan := map[string]any{
		"currentCopperLayers": liveLayers, "targetCopperLayers": targetLayers,
		"changeRequired": targetLayers != liveLayers, "source": layerSource,
	}
	// 1. Read the board: pads (grouped by power net), routed tracks, existing vias,
	//    and the live spacing rule — the stitch planner scores against all of them.
	pads, err := fetchPcbPads(cfg, window)
	if err != nil {
		return fmt.Errorf("read pads: %w", err)
	}
	byNet := map[string][][2]float64{}
	for _, p := range pads {
		if isGlobalNet(p.Net) {
			byNet[p.Net] = append(byNet[p.Net], [2]float64{p.X, p.Y})
		}
	}
	if len(byNet) == 0 {
		return fmt.Errorf("no power/ground nets found (nothing matches isGlobalNet: GND/VCC/3V3/…)")
	}
	tracks, terr := fetchPcbTracks(cfg, window)
	if terr != nil {
		tracks = nil // clearance scoring degrades, placement still works
	}
	boardVias, verr := fetchPcbVias(cfg, window)
	if verr != nil {
		boardVias = nil
	}
	rules, ruleErr := fetchPcbRules(cfg, window)
	if ruleErr != nil {
		return ruleErr
	}
	slots, slerr := fetchPcbSlots(cfg, window)
	if slerr != nil {
		slots = nil
	}

	// 2. Assign layers: GND → gndLayer. Of the non-GND power nets, only the LARGEST
	//    (most pads) pours on powerLayer — two nets on one plane layer re-create the
	//    split conflict (the second pour is carved to islands → opens). The rest are
	//    ROUTED as fat tracks on the outer layers instead (they are small, local nets
	//    like a +5V entry).
	nets := make([]string, 0, len(byNet))
	for n := range byNet {
		nets = append(nets, n)
	}
	sort.Slice(nets, func(i, j int) bool { // GND first, then by pad count desc, name tiebreak
		gi, gj := isGndNetName(nets[i]), isGndNetName(nets[j])
		if gi != gj {
			return gi
		}
		if len(byNet[nets[i]]) != len(byNet[nets[j]]) {
			return len(byNet[nets[i]]) > len(byNet[nets[j]])
		}
		return nets[i] < nets[j]
	})
	var plan []ppNet
	var routeAsTracks []string
	var warnings []string
	powerAssigned := 0
	for _, n := range nets {
		switch {
		case isGndNetName(n):
			plan = append(plan, ppNet{Net: n, Layer: gndLayer, Pads: byNet[n]})
		case powerAssigned == 0:
			plan = append(plan, ppNet{Net: n, Layer: powerLayer, Pads: byNet[n]})
			powerAssigned++
		default:
			routeAsTracks = append(routeAsTracks, n)
			warnings = append(warnings, fmt.Sprintf("net %q not poured (plane layer %d already carries a power net) — routed as tracks instead", n, powerLayer))
		}
	}

	// Board outline → the pour rectangle (inset a hair so the plane sits inside).
	rect, rerr := outlineRect(cfg, window, 10)
	if rerr != nil {
		return fmt.Errorf("read board outline (needed for the plane pour): %w", rerr)
	}

	if dryRun {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		gndPlanePlan := "signal-pour"
		if gndAsPlane {
			gndPlanePlan = "attempt-plane"
		}
		return enc.Encode(map[string]any{"dryRun": true, "plan": plan, "routeAsTracks": routeAsTracks, "warnings": warnings, "pourRect": rect, "gndAsPlane": gndAsPlane, "gndPlanePlan": gndPlanePlan, "signalFallbackAllowed": allowSignalFallback, "gndLayer": gndLayer, "stackup": stackupPlan})
	}

	// Only the explicit, preflighted upgrade may change the copper-layer count.
	// Existing 4/6/8/... layer boards keep their stackup.
	if targetLayers != liveLayers {
		if _, err := requestAction(cfg, "pcb.stackup.set", window, map[string]any{"count": targetLayers}); err != nil {
			return fmt.Errorf("set %d copper layers: %w", targetLayers, err)
		}
	}

	// 3a. The pour recipe is pour-while-SIGNAL → flip → rebuild. On a re-run the
	//     GND layer may ALREADY be 内电层/PLANE (a fresh pour directly on a PLANE
	//     layer silently lands netless on L1 — the known bad path), so flip it
	//     back to SIGNAL first.
	//     An explicit upgrade above may have closed the STALE_READ gate. This
	//     read observes that stackup; later track reads opt in independently.
	if planes, perr := fetchPcbPlaneLayers(staleReadOptIn(cfg, "power-planes 写后回读:stackup.set 之后确认 GND 层当前类型"), window); perr == nil {
		for _, pl := range planes {
			if pl.Layer == gndLayer {
				res, err := requestAction(cfg, "pcb.stackup.set", window, map[string]any{
					"layers": []map[string]any{{"id": gndLayer, "type": "signal"}},
				})
				if err != nil {
					return fmt.Errorf("flip layer %d from PLANE back to SIGNAL before pouring: %w", gndLayer, err)
				}
				if !stackupLayerTypeVerified(res, gndLayer, "SIGNAL") {
					return fmt.Errorf("layer %d is already PLANE and the host did not apply the SIGNAL flip before pouring; refusing the known netless-pour path (see easyeda-api-sdk#44)", gndLayer)
				}
				break
			}
		}
	}

	// 4. Per poured net: clearance-aware stitch (offset via + stub, shared among
	//    close pads, TH pads skipped), then pour on the net's inner layer.
	sctx := defaultStitchCtx(rules.clearanceMil, rect)
	sctx.slots = slots
	var priorVias []rtVia
	stitchStats := map[string]map[string]int{}
	for i := range plan {
		p := &plan[i]
		st := planStitchViasForNet(p.Net, pads, tracks, boardVias, priorVias, sctx)
		for _, v := range st.Vias {
			if _, err := requestAction(cfg, "pcb.via.create", window, map[string]any{"x": v.X, "y": v.Y, "net": v.Net, "holeDiameter": 12, "diameter": sctx.viaDia}); err != nil {
				continue // best-effort; a failed via just leaves that pad for DRC
			}
			p.Vias++
		}
		for _, s := range st.Stubs {
			_, _ = requestAction(cfg, "pcb.line.create", window, map[string]any{"startX": s.X1, "startY": s.Y1, "endX": s.X2, "endY": s.Y2, "net": s.Net, "layer": s.Layer, "lineWidth": s.Width})
		}
		priorVias = append(priorVias, st.Vias...)
		stitchStats[p.Net] = map[string]int{"vias": len(st.Vias), "stubs": len(st.Stubs), "shared": st.Shared, "throughHole": st.SkippedTH, "unplaced": st.Unplaced}
		if st.Unplaced > 0 {
			warnings = append(warnings, fmt.Sprintf("net %q: %d pad(s) had no clearance-clean via spot — left unstitched (check DRC)", p.Net, st.Unplaced))
		}
		pres, perr := requestAction(cfg, "pcb.pour.create", window, map[string]any{
			"net": p.Net, "layer": p.Layer, "points": rectCorners(rect[0], rect[1], rect[2], rect[3]),
		})
		if perr != nil {
			out := map[string]any{"ok": false, "partial": true, "planes": plan, "failedNet": p.Net, "error": perr.Error()}
			if pres != nil {
				out["result"] = pres.Result
			}
			if err := json.NewEncoder(stdout).Encode(out); err != nil {
				return err
			}
			return fmt.Errorf("power-planes: stopped before further routing, layer conversion or rebuild: %w", perr)
		}
		if pres != nil {
			p.Poured, _ = pres.Result["poured"].(bool)
			p.pourID, _ = pres.Result["primitiveId"].(string)
		}
	}

	// 4a. Route the leftover small power nets as fat tracks (the multilayer
	//     short-route planner, power width) instead of fighting for the plane layer.
	routedTrackNets := map[string]any{}
	if len(routeAsTracks) > 0 {
		leftover := map[string]bool{}
		for _, n := range routeAsTracks {
			leftover[n] = true
		}
		// Everything NOT leftover is "already handled" for the planner. The
		// leftover nets are force-routed: parseRoutedNets counts ANY track on the
		// net as routed, and a stitch stub / stray segment would mask a net that
		// is not actually connected pad-to-pad.
		already := map[string]bool{}
		// 写后回读放行:上面刚画完缝合过孔/桩线并浇了铜,门是关着的;而这里要的
		// 恰恰是**含刚画那批铜**的线表 —— 拿 reload 前的旧表会把已布的网当成没布,
		// 于是重复布线。pour.rebuild 在本函数末尾,救不了这一读。
		if lr, lerr := requestReadAfterWrite(cfg, "pcb.line.list", window, nil,
			"power-planes 写后回读:统计含本次缝合桩线在内的已布网"); lerr == nil {
			already = parseRoutedNets(lr.Result)
		}
		for _, pp := range plan {
			already[pp.Net] = true
		}
		for n := range leftover {
			delete(already, n)
		}
		comps := padsToComps(pads)
		opt := defaultRtOptions()
		opt.skipPower = false
		opt.clearance = rules.clearanceMil
		opt.powerWidth = rules.clampWidth(rules.powerWidthMil)
		// The board already carries signal routing + the stitch copper drawn above —
		// the fat power tracks must stay clear of all of it.
		for _, t := range tracks {
			opt.existing = append(opt.existing, rtSeg{Net: t.Net, X1: t.X1, Y1: t.Y1, X2: t.X2, Y2: t.Y2, Layer: t.Layer, Width: t.Width})
		}
		for _, v := range boardVias {
			opt.existingVias = append(opt.existingVias, obVia{net: v.Net, x: v.X, y: v.Y, r: v.Dia / 2})
		}
		for _, v := range priorVias {
			opt.existingVias = append(opt.existingVias, obVia{net: v.Net, x: v.X, y: v.Y, r: sctx.viaDia / 2})
		}
		opt.slots = slots
		segs, rvias, _ := planShortRoutes(comps, already, opt)
		drawn, viasDrawn := 0, 0
		for _, s := range segs {
			if !leftover[s.Net] {
				continue
			}
			if _, err := requestAction(cfg, "pcb.line.create", window, map[string]any{"startX": s.X1, "startY": s.Y1, "endX": s.X2, "endY": s.Y2, "net": s.Net, "layer": s.Layer, "lineWidth": s.Width}); err == nil {
				drawn++
			}
		}
		for _, v := range rvias {
			if !leftover[v.Net] {
				continue
			}
			if _, err := requestAction(cfg, "pcb.via.create", window, map[string]any{"x": v.X, "y": v.Y, "net": v.Net}); err == nil {
				viasDrawn++
			}
		}
		routedTrackNets = map[string]any{"nets": routeAsTracks, "tracks": drawn, "vias": viasDrawn}
	}

	// 4b. Flip the GND inner layer to 内电层/PLANE. The supported recipe is pour-while-
	//     SIGNAL (done above) → flip type → rebuild; the net-bound fill survives and
	//     DRC stays clean. The power layer stays SIGNAL so its net pour behaves as an
	//     ordinary positive plane (matches the customer stackup: GND=内电层, VCC=信号层).
	//
	//     Do NOT treat the action envelope's ok:true as a successful flip: the host
	//     can return ok:true with written:false / verified:false (EasyEDA 4.1.100,
	//     easyeda-api-sdk#44). Verify the per-layer readback, otherwise the command
	//     would claim a PLANE that does not exist.
	planeFlipped := false
	gndPlaneStatus := "signal-pour"
	gndPlaneReason := ""
	var gndPlaneResult map[string]any
	if gndAsPlane {
		res, err := requestAction(cfg, "pcb.stackup.set", window, map[string]any{
			"layers": []map[string]any{{"id": gndLayer, "type": "plane"}},
		})
		if res != nil {
			gndPlaneResult = res.Result
		}
		if err != nil {
			gndPlaneStatus = "unsupported"
			gndPlaneReason = "HOST_MODIFY_LAYER_CALL_FAILED"
			if res != nil && res.errorCode != "" {
				gndPlaneReason = res.errorCode
			}
			fmt.Fprintf(stderr, "power-planes: could not set layer %d to 内电层/PLANE: %v\n", gndLayer, err)
		} else if stackupLayerTypeVerified(res, gndLayer, "PLANE") {
			planeFlipped = true
			gndPlaneStatus = "plane"
		} else {
			gndPlaneStatus = "unsupported"
			gndPlaneReason = stackupLayerFailureReason(res)
			if gndPlaneReason == "" {
				gndPlaneReason = "HOST_MODIFY_LAYER_REJECTED"
			}
			fmt.Fprintf(stderr, "power-planes: host did not apply layer %d PLANE (status=%s)\n", gndLayer, gndPlaneReason)
		}
	}

	// 5. Rebuild all pours so they reflow around the vias/obstacles (and settle the
	//    GND layer as a proper inner plane after the type flip).
	rebuildResult, rebuildErr := rebuildPowerPlanePours(cfg, window)

	// 5a. Independent readback after the rebuild. The stackup.set envelope's
	//     per-layer `actual` is the same call's own view; the verdict below rests
	//     on a fresh pcb.layers.list (and, for the signal fallback, pcb.pour.list)
	//     so neither PLANE success nor the degraded result is claimed blind.
	var gndReadback *gndPlaneReadback
	var planeErr error
	degraded := false
	hostVersion := stackupHostVersion(gndPlaneResult)
	if gndAsPlane {
		gndReadback = readGndPlaneEvidence(cfg, window, gndLayer, plan)
		if planeFlipped && gndReadback.LayerType != "PLANE" {
			planeFlipped = false
			gndPlaneStatus = "unsupported"
			gndPlaneReason = "PLANE_READBACK_MISMATCH"
			if gndReadback.LayerType == "" {
				gndPlaneReason = "PLANE_READBACK_UNAVAILABLE"
			}
			fmt.Fprintf(stderr, "power-planes: layer %d readback is %q after the PLANE flip (status=%s)\n", gndLayer, gndReadback.LayerType, gndPlaneReason)
		}
		if !planeFlipped {
			message := fmt.Sprintf("requested GND 内电层/PLANE on layer %s but host %s did not apply it (%s)",
				gndReadback.label(), hostVersion, gndPlaneReason)
			switch {
			case !allowSignalFallback:
				planeErr = fmt.Errorf("power-planes: %s. Use --gnd-plane=false to choose a signal-layer pour up front or --allow-signal-fallback to accept it after verification", message)
			case gndReadback.LayerType != "SIGNAL" || gndReadback.GndPours == 0 || gndReadback.GndPours != gndReadback.ExpectedGndPours:
				planeErr = fmt.Errorf("power-planes: --allow-signal-fallback could not verify the degraded result on layer %s (host %s): readback type=%q, GND pours on layer=%d/%d",
					gndReadback.label(), hostVersion, gndReadback.LayerType, gndReadback.GndPours, gndReadback.ExpectedGndPours)
			case rebuildErr == nil:
				degraded = true
				message += ". Explicit fallback accepted after confirming the signal layer and its GND pours"
			}
			warnings = append(warnings, message)
		}
	}

	// 6. Publish two verdicts to the project's workflow state so the
	//    post_route_checked gate stops treating our own deliberate decisions as
	//    blocking defects. Written LAST: the mutating actions above make the
	//    daemon invalidate downstream stages (which reloads + rewrites this same
	//    file), so an earlier write could be clobbered.
	//      • routeAsTracks — "these nets are tracks, not planes" (issue #114);
	//      • planePoured   — "these nets ARE poured, on a layer now flipped to
	//        内电层/PLANE" — pour.list cannot see PLANE-layer pours after a doc
	//        reload (#110), so without this record power-not-poured re-flags the
	//        net this very command just poured and the gate deadlocks (#117).
	var planePoured []string
	if planeFlipped && rebuildErr == nil {
		for _, p := range plan {
			if p.Layer == gndLayer && p.Poured {
				planePoured = append(planePoured, p.Net)
			}
		}
	}
	recordPowerPlanesVerdicts(cfg, window, routeAsTracks, planePoured, stderr)

	resultErr := errors.Join(planeErr, rebuildErr)
	out := map[string]any{
		"ok": resultErr == nil, "gndLayer": gndLayer, "powerLayer": powerLayer,
		"gndAsPlane": gndAsPlane, "gndPlaneFlipped": planeFlipped,
		"gndPlaneStatus": gndPlaneStatus,
		"planes":         plan, "stitch": stitchStats, "routedAsTracks": routedTrackNets,
		"warnings": warnings,
	}
	if rebuildResult != nil {
		out["pourRebuild"] = rebuildResult
	}
	if rebuildErr != nil {
		out["pourRebuildError"] = rebuildErr.Error()
	}
	if gndPlaneReason != "" {
		out["gndPlaneReason"] = gndPlaneReason
	}
	if gndPlaneResult != nil {
		out["gndPlaneResult"] = gndPlaneResult
	}
	if gndAsPlane {
		out["gndPlaneHostVersion"] = hostVersion
		out["gndReadback"] = gndReadback
	}
	if resultErr != nil || degraded {
		out["partial"] = true
	}
	if degraded {
		out["degraded"] = true
	}
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	return errors.Join(resultErr, enc.Encode(out))
}

func rebuildPowerPlanePours(cfg *appConfig, window string) (map[string]any, error) {
	res, err := requestAction(cfg, "pcb.pour.rebuild", window, nil)
	var result map[string]any
	if res != nil {
		result = res.Result
	}
	if err != nil {
		return result, fmt.Errorf("power-planes: pour rebuild failed: %w", err)
	}
	pours, hasPours := asFloatOK(result["pours"])
	rebuilt, hasRebuilt := asFloatOK(result["rebuilt"])
	if !hasPours || !hasRebuilt || pours < 0 || rebuilt < 0 || rebuilt > pours ||
		math.Trunc(pours) != pours || math.Trunc(rebuilt) != rebuilt {
		return result, fmt.Errorf("power-planes: pour rebuild returned invalid counts (pours=%v, rebuilt=%v)", result["pours"], result["rebuilt"])
	}
	if pours == 0 || rebuilt < pours {
		return result, fmt.Errorf("power-planes: pour rebuild did not complete (rebuilt %g of %g pours reported by the host)", rebuilt, pours)
	}
	return result, nil
}

// stackupLayerTypeVerified reads the per-layer result returned by
// pcb.stackup.set. The action envelope's ok:true only means the handler ran;
// the host may still have rejected the type change (written:false) or accepted
// it without applying anything (true-noop). Both must fail verification.
func stackupLayerTypeVerified(res *actionResult, layer int, wantType string) bool {
	if res == nil || !res.OK {
		return false
	}
	modified, ok := res.Result["modified"].([]any)
	if !ok {
		return false
	}
	for _, raw := range modified {
		item, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		id, ok := asFloatOK(item["layer"])
		if !ok || int(id) != layer {
			continue
		}
		verified, _ := item["verified"].(bool)
		actual, _ := item["actual"].(map[string]any)
		got, _ := actual["type"].(string)
		return verified && strings.EqualFold(got, wantType)
	}
	return false
}

func stackupLayerFailureReason(res *actionResult) string {
	if res == nil || !res.OK {
		return ""
	}
	modified, ok := res.Result["modified"].([]any)
	if !ok {
		return ""
	}
	for _, raw := range modified {
		item, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if reason, ok := item["reason"].(string); ok && reason != "" {
			return reason
		}
		if verified, ok := item["verified"].(bool); ok && verified {
			continue
		}
		if written, ok := item["written"].(bool); ok && !written {
			return "HOST_MODIFY_LAYER_REJECTED"
		}
	}
	return ""
}

// recordPowerPlanesVerdicts persists power-planes' two per-run verdicts into the
// project's workflow state in ONE load/save:
//   - tracksNets → State.PowerTracksNets (issue #114): nets deliberately routed
//     as tracks; the post_route_checked gate exempts their power-not-poured.
//   - planeNets → State.PlanePouredNets (issue #117): nets poured on a layer
//     then flipped to 内电层/PLANE — invisible to pour.list after reload (#110),
//     so the gate must trust this record or it deadlocks on its own output.
//
// EMPTY lists are written too (clears stale exemptions from an earlier run).
//
// Best-effort by design: power-planes is a copper tool, and the copper is
// already on the board by the time this runs — a state file that cannot be
// resolved/read/written is a warning, never a failure of the pour itself.
func recordPowerPlanesVerdicts(cfg *appConfig, window string, tracksNets, planeNets []string, stderr io.Writer) {
	project, err := resolveStageProject(cfg, window)
	if err != nil {
		fmt.Fprintf(stderr, "power-planes: could not resolve the project for the workflow state (%v) — "+
			"the post-route check gate may flag %d track-routed (#114) / %d plane-poured (#117) power net(s) as power-not-poured; "+
			"re-run with --project to record them\n", err, len(tracksNets), len(planeNets))
		return
	}
	st, err := loadPcbStageState(project)
	if err != nil {
		fmt.Fprintf(stderr, "power-planes: workflow state for %q unreadable (%v) — power-planes verdicts not recorded\n", project, err)
		return
	}
	st.SetPowerTracksNets(tracksNets)
	st.SetPlanePouredNets(planeNets)
	if err := savePcbStageState(st); err != nil {
		fmt.Fprintf(stderr, "power-planes: could not persist the power-planes verdicts (%v)\n", err)
		return
	}
	if len(tracksNets) > 0 {
		fmt.Fprintf(stderr, "power-planes: recorded %s as routed-as-tracks in the workflow state — "+
			"the post-route check gate will not block on their power-not-poured findings (issue #114)\n",
			strings.Join(tracksNets, ", "))
	}
	if len(planeNets) > 0 {
		fmt.Fprintf(stderr, "power-planes: recorded %s as poured-into-PLANE in the workflow state — "+
			"pour.list cannot see PLANE-layer pours after a reload (#110), so the post-route check gate "+
			"trusts this record instead of re-flagging them (issue #117)\n",
			strings.Join(planeNets, ", "))
	}
}

// padsToComps groups flat pads back into minimal apComp containers — the shape
// planShortRoutes plans over (only .designator and .pads matter to it).
func padsToComps(pads []pcbPadP) []apComp {
	byDes := map[string][]apPad{}
	var order []string
	for _, p := range pads {
		if _, seen := byDes[p.Designator]; !seen {
			order = append(order, p.Designator)
		}
		byDes[p.Designator] = append(byDes[p.Designator], apPad{num: p.Number, net: p.Net, x: p.X, y: p.Y, layer: p.Layer})
	}
	comps := make([]apComp, 0, len(order))
	for _, d := range order {
		comps = append(comps, apComp{designator: d, pads: byDes[d]})
	}
	return comps
}

// isGndNetName reports whether a net is a ground net (for plane assignment and
// reference matching): GND-like names (containing "gnd") plus common VSS
// aliases such as VSS, VSSA, VSSD, AVSS and DVSS.
func isGndNetName(net string) bool {
	n := strings.ToLower(strings.TrimSpace(net))
	return strings.Contains(n, "gnd") || strings.Contains(n, "vss")
}

// outlineRect returns the board outline bbox inset by `inset` mil as [minX,minY,maxX,maxY].
func outlineRect(cfg *appConfig, window string, inset float64) ([4]float64, error) {
	res, err := requestAction(cfg, "pcb.outline.get", window, nil)
	if err != nil || res == nil {
		return [4]float64{}, fmt.Errorf("outline.get failed: %v", err)
	}
	bb, ok := mnav(res.Result, "bbox").(map[string]any)
	if !ok {
		return [4]float64{}, fmt.Errorf("no board outline set — run `pcb outline-fit` first")
	}
	minX, _ := asFloatOK(bb["minX"])
	minY, _ := asFloatOK(bb["minY"])
	maxX, _ := asFloatOK(bb["maxX"])
	maxY, _ := asFloatOK(bb["maxY"])
	return [4]float64{minX + inset, minY + inset, maxX - inset, maxY - inset}, nil
}

// gndPlaneReadback is the independent post-rebuild evidence for the GND layer.
type gndPlaneReadback struct {
	Layer            int    `json:"layer"`
	Name             string `json:"name,omitempty"`
	LayerType        string `json:"type,omitempty"`
	LayerErr         string `json:"layerError,omitempty"`
	GndPours         int    `json:"gndPours"`
	ExpectedGndPours int    `json:"expectedGndPours"`
	PourErr          string `json:"pourError,omitempty"`
}

func (r *gndPlaneReadback) label() string {
	if r.Name != "" {
		return fmt.Sprintf("%d (%s)", r.Layer, r.Name)
	}
	return fmt.Sprintf("%d", r.Layer)
}

// readGndPlaneEvidence re-reads the stackup and the pours after the rebuild.
// GndPours counts this run's GND primitives still on the requested net and layer.
// A PLANE-layer pour may be invisible to pour.list (#110); callers only rely on
// GndPours for the SIGNAL fallback.
func readGndPlaneEvidence(cfg *appConfig, window string, gndLayer int, plan []ppNet) *gndPlaneReadback {
	rb := &gndPlaneReadback{Layer: gndLayer}
	if res, err := requestReadAfterWrite(cfg, "pcb.layers.list", window, nil,
		"power-planes 写后回读:GND 层类型"); err != nil {
		rb.LayerErr = err.Error()
	} else {
		for _, raw := range mnavSlice(res.Result, "layers") {
			lm, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			if id, ok := asFloatOK(lm["id"]); ok && int(id) == gndLayer {
				rb.Name, _ = lm["name"].(string)
				typ, _ := lm["type"].(string)
				rb.LayerType = strings.ToUpper(typ)
				break
			}
		}
	}
	groundPours := map[string]string{}
	for _, p := range plan {
		if p.Layer == gndLayer && isGndNetName(p.Net) {
			rb.ExpectedGndPours++
			if p.pourID != "" {
				groundPours[p.pourID] = p.Net
			}
		}
	}
	if pours, err := fetchPcbPours(cfg, window); err != nil {
		rb.PourErr = err.Error()
	} else {
		for _, p := range pours {
			if net, expected := groundPours[p.ID]; expected && p.Layer == gndLayer && p.Net == net {
				rb.GndPours++
				delete(groundPours, p.ID)
			}
		}
	}
	return rb
}

// stackupHostVersion pulls the host version out of a pcb.stackup.set result.
func stackupHostVersion(result map[string]any) string {
	if v, ok := result["hostVersion"].(string); ok && v != "" {
		return v
	}
	if v, ok := mnav(result, "layerTypeChangeSupport", "hostVersion").(string); ok && v != "" {
		return v
	}
	return "unknown"
}
