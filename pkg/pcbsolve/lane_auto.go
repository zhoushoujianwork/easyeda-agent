package pcbsolve

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbmodel"
)

// LanePlanAttempt records one bounded conflict-driven re-layer trial.
type LanePlanAttempt struct {
	Step            int      `json:"step"`
	Kind            string   `json:"kind,omitempty"`
	DemandID        string   `json:"demandId"`
	Layer           int      `json:"layer"`
	Peers           []string `json:"peers,omitempty"`
	PeerLayer       int      `json:"peerLayer,omitempty"`
	Assigned        int      `json:"assigned"`
	Routed          int      `json:"routed"`
	Complete        bool     `json:"complete"`
	CheckError      string   `json:"checkError,omitempty"`
	Failure         string   `json:"failure,omitempty"`
	Score           int      `json:"score"`
	RemainingBudget int      `json:"remainingBudget"`
}

// AutoLanePlanResult contains the initial/final lane plan results and every
// bounded re-layer attempt. Conflict-driven re-layer is opt-in and only moves
// failed demands (or swaps them with an allowed peer demand) within the
// request's layer contract.
type AutoLanePlanResult struct {
	Config    LanePlanConfig         `json:"config"`
	Final     LanePlanResult         `json:"final"`
	Attempts  []LanePlanAttempt      `json:"attempts,omitempty"`
	Relayered []string               `json:"relayered,omitempty"`
	CutLayers []int                  `json:"cutLayers,omitempty"`
	Capacity  *LaneCapacityDiagnosis `json:"capacity,omitempty"`
	Advice    string                 `json:"advice,omitempty"`
}

func cloneLanePlanConfig(cfg LanePlanConfig) LanePlanConfig {
	out := cfg
	if cfg.Layers != nil {
		out.Layers = make(map[string][]int, len(cfg.Layers))
		for id, layers := range cfg.Layers {
			out.Layers[id] = append([]int(nil), layers...)
		}
	}
	out.NoVias = append([]string(nil), cfg.NoVias...)
	return out
}

func lanePlanScore(result LanePlanResult) int {
	score := result.Routed*1000 + result.Assigned*10
	if result.Complete {
		score += 1_000_000
	}
	if result.Checked && result.CheckError != "" {
		score -= 500
	}
	return score
}

func sortedLayerUsage(demands []Demand, cfg LanePlanConfig) map[int]int {
	usage := map[int]int{}
	for _, demand := range demands {
		layers := demand.Layers
		if planned, ok := cfg.Layers[demand.ID]; ok {
			layers = planned
		}
		for _, layer := range layers {
			usage[layer]++
		}
	}
	return usage
}

func effectiveDemandLayers(demand Demand, cfg LanePlanConfig) []int {
	if planned, ok := cfg.Layers[demand.ID]; ok {
		return planned
	}
	return demand.Layers
}

// lanePlanConfigKey identifies the capacity-relevant plan shape. It is used to
// cache paired capacity probes and to avoid re-running an already tried trial.
func lanePlanConfigKey(cfg LanePlanConfig, demands []Demand) string {
	var b strings.Builder
	fmt.Fprintf(&b, "p=%.9g;w=%.9g;e=%d;av=%t;", cfg.Pitch, cfg.Width, cfg.EscapeLimit, cfg.AvoidVias)
	noVias := append([]string(nil), cfg.NoVias...)
	sort.Strings(noVias)
	fmt.Fprintf(&b, "nv=%q;", noVias)
	for _, demand := range demands {
		layers := effectiveDemandLayers(demand, cfg)
		fmt.Fprintf(&b, "%q:%v;", demand.ID, layers)
	}
	return b.String()
}

type laneAutoAction struct {
	Kind      string
	DemandID  string
	Layer     int
	Peers     []string
	PeerLayer int
	planKey   string
}

func laneAutoActions(target Demand, all []Demand, cfg LanePlanConfig, usage map[int]int, cutLayers map[int]bool) []laneAutoAction {
	targetLayers := effectiveDemandLayers(target, cfg)
	var actions []laneAutoAction
	for _, layer := range target.Layers {
		if len(targetLayers) == 1 && targetLayers[0] == layer {
			continue
		}
		actions = append(actions, laneAutoAction{
			Kind: "relayer", DemandID: target.ID, Layer: layer,
		})
	}
	// Two-net layer swap: when the target is pinned to one planned layer A,
	// swap it with a peer pinned to layer B (target -> B, peer -> A) if each
	// request allows the other's layer. This can free a corridor when moving
	// only the failed net would overload B or when the peer only fits A.
	if len(targetLayers) == 1 {
		targetFrom := targetLayers[0]
		for _, peer := range all {
			if peer.ID == target.ID {
				continue
			}
			peerLayers := effectiveDemandLayers(peer, cfg)
			if len(peerLayers) != 1 {
				continue
			}
			peerFrom := peerLayers[0]
			if peerFrom == targetFrom {
				continue
			}
			if !containsInt(target.Layers, peerFrom) || !containsInt(peer.Layers, targetFrom) {
				continue
			}
			actions = append(actions, laneAutoAction{
				Kind: "swap", DemandID: target.ID, Layer: peerFrom,
				Peers: []string{peer.ID}, PeerLayer: targetFrom,
			})
		}
	}
	sort.SliceStable(actions, func(i, j int) bool {
		a, b := actions[i], actions[j]
		ca, cb := cutLayers[a.Layer], cutLayers[b.Layer]
		if ca != cb {
			return !ca
		}
		ua, ub := usage[a.Layer], usage[b.Layer]
		if ua != ub {
			return ua < ub
		}
		ka, kb := laneActionKindRank(a.Kind), laneActionKindRank(b.Kind)
		if ka != kb {
			return ka < kb
		}
		if a.Layer != b.Layer {
			return a.Layer < b.Layer
		}
		return strings.Join(a.Peers, ",") < strings.Join(b.Peers, ",")
	})
	return actions
}

func laneActionKindRank(kind string) int {
	if kind == "swap" {
		return 1
	}
	return 0
}

func applyLaneAutoAction(cfg LanePlanConfig, action laneAutoAction) LanePlanConfig {
	out := cloneLanePlanConfig(cfg)
	if out.Layers == nil {
		out.Layers = map[string][]int{}
	}
	out.Layers[action.DemandID] = []int{action.Layer}
	if action.Kind == "swap" {
		for _, peer := range action.Peers {
			out.Layers[peer] = []int{action.PeerLayer}
		}
	}
	return out
}

func lanePlanFailure(result LanePlanResult, demandCount int) string {
	if result.Incomplete {
		return "incomplete"
	}
	if result.Complete {
		return "complete"
	}
	if result.Checked && result.CheckError != "" {
		return "check-failed"
	}
	if result.Assigned >= demandCount && result.Routed < demandCount {
		if len(result.FailureDetails) > 0 && result.FailureDetails[0].Reason != "" {
			return "detail-failed:" + result.FailureDetails[0].Reason
		}
		return "detail-failed"
	}
	if result.Assigned < demandCount {
		return "lane-assignment-short"
	}
	if result.Routed < demandCount {
		if len(result.FailureDetails) > 0 && result.FailureDetails[0].Reason != "" {
			return "detail-failed:" + result.FailureDetails[0].Reason
		}
		return "detail-failed"
	}
	return "unrouted"
}

// laneAutoTargets prioritizes routed blocker demands named by structured
// exact-detail failures (so a same-layer conflict first tries moving the
// blocker), then lists the failed demands. A failure without blockers keeps
// the failed demand as the only target.
func laneAutoTargets(req Request, result LanePlanResult) []int {
	seen := map[int]bool{}
	var out []int
	addID := func(id string) {
		if idx, ok := demandIndex(req.Routing, id); ok && !seen[idx] {
			seen[idx] = true
			out = append(out, idx)
		}
	}
	for _, failure := range result.FailureDetails {
		if failure.Reason != "exact-same-layer-conflict" && len(failure.Blockers) == 0 {
			continue
		}
		for _, blocker := range failure.Blockers {
			addID(blocker.DemandID)
		}
	}
	for i, demand := range result.Demands {
		if demand.Routed {
			continue
		}
		if idx, ok := demandIndex(req.Routing, demand.ID); ok {
			if !seen[idx] {
				seen[idx] = true
				out = append(out, idx)
			}
		} else if i >= 0 && i < len(req.Routing.Demands) && !seen[i] {
			seen[i] = true
			out = append(out, i)
		}
	}
	return out
}

func laneAutoFailureGuidance(result LanePlanResult) string {
	if len(result.FailureDetails) == 0 {
		return ""
	}
	var parts []string
	for i, failure := range result.FailureDetails {
		if i >= 4 || failure.Reason == "" {
			continue
		}
		label := failure.DemandID
		if len(failure.Blockers) > 0 {
			ids := make([]string, 0, len(failure.Blockers))
			for _, blocker := range failure.Blockers {
				if blocker.DemandID != "" && !containsString(ids, blocker.DemandID) {
					ids = append(ids, blocker.DemandID)
				}
			}
			if len(ids) > 0 {
				label += " blocked by " + strings.Join(ids, ",")
			}
		}
		parts = append(parts, label+": "+failure.Reason)
	}
	if len(parts) == 0 {
		return ""
	}
	return "; detail failure " + strings.Join(parts, "; ")
}

// AutoRouteLanePlan starts from cfg (or all declared layers when cfg.Layers is
// empty), and when a bounded result is incomplete it re-layers a failed demand
// to one of its allowed layers or swaps it with an already planned peer demand.
// Candidate trials are allocated round-robin across failed demands so one
// target cannot starve the rest, and are capped by maxAttempts (default 8,
// hard cap 32). Cut guidance comes from the cached union+paired capacity probe;
// only a cell-capacity conflict contributes binding cut layers, while a
// pairing-order conflict reports its own cause. The search is deterministic and
// accepts a move only when its bounded score strictly improves.
func AutoRouteLanePlan(ctx context.Context, board pcbmodel.Board, req Request, cfg LanePlanConfig, maxAttempts int) (AutoLanePlanResult, error) {
	if maxAttempts <= 0 {
		maxAttempts = 8
	}
	if maxAttempts > 32 {
		maxAttempts = 32
	}
	currentCfg := cloneLanePlanConfig(cfg)
	ownedShared := currentCfg.sharedBases == nil
	if ownedShared {
		currentCfg.sharedBases = newLaneDetailSharedBases()
		defer currentCfg.sharedBases.release()
	}
	out := AutoLanePlanResult{Config: currentCfg}
	finish := func(advice string, err error) (AutoLanePlanResult, error) {
		out.Config = currentCfg
		// Keep the internal shared geometry cache out of the comparable result.
		out.Config.sharedBases = nil
		if out.Advice == "" {
			out.Advice = advice
		}
		sort.Ints(out.CutLayers)
		return out, err
	}
	current, err := RouteLanePlan(ctx, board, req, cloneLanePlanConfig(currentCfg))
	if err != nil {
		out.Final = current
		return finish("initial lane plan interrupted: "+err.Error(), err)
	}
	out.Final = current
	if current.Complete {
		return finish("initial lane plan completed without re-layer", nil)
	}
	changed := map[string]bool{}
	cutSeen := map[int]bool{}
	probeCache := map[string]*LaneCapacityDiagnosis{}
	triedPlans := map[string]bool{}
	triedPlans[lanePlanConfigKey(currentCfg, req.Routing.Demands)] = true
	stopAdvice := ""
	var autoErr error
	lastConflict := ""
	for len(out.Attempts) < maxAttempts && !current.Complete {
		if err := ctx.Err(); err != nil {
			stopAdvice = "auto lane plan interrupted: " + err.Error()
			autoErr = err
			break
		}
		targets := laneAutoTargets(req, current)
		if len(targets) == 0 {
			stopAdvice = "all demands routed but independent Check failed; layer re-assignment cannot repair geometry alone"
			break
		}
		cfgKey := lanePlanConfigKey(currentCfg, req.Routing.Demands)
		capacity, cached := probeCache[cfgKey]
		if !cached {
			if err := ctx.Err(); err != nil {
				stopAdvice = "auto capacity probe interrupted: " + err.Error()
				autoErr = err
				break
			}
			probe, _, probeErr := probeLanePlanCapacity(ctx, board, req.Routing.Demands, currentCfg, laneCapacityProbeLimits{
				MaxCells: 60000, MaxPhases: 8, MaxOrders: 4,
			})
			if probeErr != nil {
				stopAdvice = "auto capacity probe interrupted: " + probeErr.Error()
				autoErr = probeErr
				break
			}
			capacity = probe
			probeCache[cfgKey] = capacity
		}
		cutLayerSet := map[int]bool{}
		if capacity != nil {
			out.Capacity = capacity
			lastConflict = capacity.Conflict
			if capacity.Conflict == "cell-capacity" {
				for _, cell := range capacity.Cut {
					cutLayerSet[cell.Layer] = true
					cutSeen[cell.Layer] = true
				}
			}
		} else {
			lastConflict = ""
		}
		guidance := ""
		if capacity != nil {
			switch lastConflict {
			case "cell-capacity":
				guidance = fmt.Sprintf("; paired capacity probe reports cell-capacity conflict (union %d/%d, paired %d/%d) with binding cut layers %v", capacity.UnionMaxFlow, capacity.Demands, capacity.PairedFlow, capacity.Demands, cutGuidanceLayers(cutLayerSet))
			case "pairing-order":
				guidance = fmt.Sprintf("; paired capacity probe reports pairing/order conflict (union %d/%d, paired %d/%d)", capacity.UnionMaxFlow, capacity.Demands, capacity.PairedFlow, capacity.Demands)
			case "sufficient":
				guidance = "; paired capacity probe reports sufficient cell capacity; preferring under-used layers"
			}
		}
		if failureNote := laneAutoFailureGuidance(current); failureNote != "" {
			guidance += failureNote
		}
		usage := sortedLayerUsage(req.Routing.Demands, currentCfg)
		actionsByTarget := make([][]laneAutoAction, len(targets))
		anyAction := false
		for ti, idx := range targets {
			target := req.Routing.Demands[idx]
			candidates := laneAutoActions(target, req.Routing.Demands, currentCfg, usage, cutLayerSet)
			filtered := make([]laneAutoAction, 0, len(candidates))
			for _, action := range candidates {
				trialCfg := applyLaneAutoAction(currentCfg, action)
				action.planKey = lanePlanConfigKey(trialCfg, req.Routing.Demands)
				if action.planKey == cfgKey || triedPlans[action.planKey] {
					continue
				}
				filtered = append(filtered, action)
			}
			actionsByTarget[ti] = filtered
			if len(filtered) > 0 {
				anyAction = true
			}
		}
		if !anyAction {
			stopAdvice = "no untried re-layer or swap candidate remains for failed demands" + guidance
			break
		}
		bestScore := lanePlanScore(current)
		var bestCfg *LanePlanConfig
		var bestResult LanePlanResult
		var bestAction *laneAutoAction
		completeFound := false
		for round := 0; !completeFound && len(out.Attempts) < maxAttempts; round++ {
			active := false
			for ti := range actionsByTarget {
				if len(out.Attempts) >= maxAttempts || completeFound {
					break
				}
				if round >= len(actionsByTarget[ti]) {
					continue
				}
				action := actionsByTarget[ti][round]
				if triedPlans[action.planKey] {
					continue
				}
				active = true
				triedPlans[action.planKey] = true
				trialCfg := applyLaneAutoAction(currentCfg, action)
				trial, trialErr := RouteLanePlan(ctx, board, req, cloneLanePlanConfig(trialCfg))
				if trialErr != nil {
					out.Final = current
					stopAdvice = "auto lane plan trial interrupted: " + trialErr.Error()
					autoErr = trialErr
					break
				}
				score := lanePlanScore(trial)
				out.Attempts = append(out.Attempts, LanePlanAttempt{
					Step: len(out.Attempts) + 1, Kind: action.Kind,
					DemandID: action.DemandID, Layer: action.Layer,
					Peers: append([]string(nil), action.Peers...), PeerLayer: action.PeerLayer,
					Assigned: trial.Assigned, Routed: trial.Routed, Complete: trial.Complete,
					CheckError: trial.CheckError, Failure: lanePlanFailure(trial, len(req.Routing.Demands)),
					Score: score, RemainingBudget: maxAttempts - len(out.Attempts) - 1,
				})
				if score > bestScore {
					bestScore = score
					actionCopy := action
					bestCfg = &trialCfg
					bestResult = trial
					bestAction = &actionCopy
				}
				if trial.Complete {
					completeFound = true
				}
			}
			if autoErr != nil || !active {
				break
			}
		}
		if autoErr != nil {
			out.Final = current
			break
		}
		if bestCfg == nil {
			stopAdvice = "no re-layer or swap trial improved the bounded result for the failed demands" + guidance
			break
		}
		currentCfg = *bestCfg
		current = bestResult
		out.Config = currentCfg
		out.Final = current
		if bestAction != nil {
			for _, id := range append([]string{bestAction.DemandID}, bestAction.Peers...) {
				if !changed[id] {
					changed[id] = true
					out.Relayered = append(out.Relayered, id)
				}
			}
		}
	}
	for layer := range cutSeen {
		out.CutLayers = append(out.CutLayers, layer)
	}
	sort.Ints(out.CutLayers)
	if autoErr != nil {
		return finish(stopAdvice, autoErr)
	}
	if stopAdvice != "" {
		out.Advice = stopAdvice
	}
	if out.Final.Complete && out.Advice == "" {
		out.Advice = fmt.Sprintf("conflict-driven re-layer reached a complete independently checked plan in %d trial(s)%s", len(out.Attempts), cutGuidanceForLayers(out.CutLayers))
	}
	if !out.Final.Complete && out.Advice == "" {
		if len(out.Attempts) >= maxAttempts {
			out.Advice = fmt.Sprintf("bounded re-layer exhausted %d trial(s) without a complete plan; more attempts or a different layer plan may help", len(out.Attempts))
		} else {
			out.Advice = fmt.Sprintf("bounded re-layer stopped after %d trial(s) without a complete plan; more attempts or a different layer plan may help", len(out.Attempts))
		}
	}
	return finish(out.Advice, nil)
}

func cutGuidanceLayers(layers map[int]bool) []int {
	out := make([]int, 0, len(layers))
	for layer := range layers {
		out = append(out, layer)
	}
	sort.Ints(out)
	return out
}

func cutGuidanceForLayers(layers []int) string {
	if len(layers) == 0 {
		return ""
	}
	return fmt.Sprintf(" (binding cut layers %v were deprioritized)", layers)
}
