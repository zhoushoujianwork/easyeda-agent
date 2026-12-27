package pcbsolve

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcblayout"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbmodel"
)

// DemandDiagnosis is the fixed-layout status of one declared routing demand.
// Routed means present in a complete candidate or in the bounded partial set;
// Partial distinguishes the latter. Unrouted means the bounded search did not
// produce a route for this demand.
type DemandDiagnosis struct {
	ID            string `json:"id"`
	Net           string `json:"net"`
	From          string `json:"from"`
	To            string `json:"to"`
	Layers        []int  `json:"layers,omitempty"`
	MaxVias       int    `json:"maxVias"`
	Status        string `json:"status"`
	Partial       bool   `json:"partial,omitempty"`
	ConflictCount int    `json:"conflictCount,omitempty"`
	RouteCount    int    `json:"routeCount,omitempty"`
	ViaCount      int    `json:"viaCount,omitempty"`
	Reason        string `json:"reason,omitempty"`
}

// ConflictAggregate collapses repeated local conflict observations by demand,
// category, layer and blocker identity. It is a summary of bounded search
// observations, not an infeasibility proof.
type ConflictAggregate struct {
	DemandID         string `json:"demandId"`
	Net              string `json:"net,omitempty"`
	Category         string `json:"category"`
	Kind             string `json:"kind"`
	Layer            int    `json:"layer,omitempty"`
	Object           string `json:"object,omitempty"`
	Ref              string `json:"ref,omitempty"`
	ConflictNet      string `json:"conflictNet,omitempty"`
	ConflictDemandID string `json:"conflictDemandId,omitempty"`
	Count            int    `json:"count"`
}

// DiagnosisCause groups aggregated conflict evidence into an actionable
// category with one short recommendation.
type DiagnosisCause struct {
	Category string   `json:"category"`
	Count    int      `json:"count"`
	Demands  []string `json:"demands,omitempty"`
	Advice   string   `json:"advice"`
}

// LaneCutCell is one cell of the binding min-cut with its copper layer.
type LaneCutCell struct {
	Layer int            `json:"layer"`
	Point pcbmodel.Point `json:"point"`
}

// LaneCapacityDiagnosis is a bounded cell-level capacity check using the same
// lane graph as LaneMaxFlow. It reports the best phase's union max-flow and
// paired sequential flow across signal layers, the paired unassigned demands,
// and the layer-aware union binding cut when raw cell capacity is below the
// demand count. Cell capacity is diagnostic advice, not an exact geometry proof.
type LaneCapacityDiagnosis struct {
	Pitch        float64       `json:"pitch"`
	Width        float64       `json:"width"`
	SignalLayers []int         `json:"signalLayers,omitempty"`
	Demands      int           `json:"demands"`
	MaxFlow      int           `json:"maxFlow"` // paired sequential flow (feasible bound)
	UnionMaxFlow int           `json:"unionMaxFlow"`
	PairedFlow   int           `json:"pairedFlow"`
	BestPhase    float64       `json:"bestPhase"`
	Cut          []LaneCutCell `json:"cut,omitempty"`
	Unreachable  []int         `json:"unreachable,omitempty"`
	// Unassigned lists demand indices left unassigned by the best paired
	// sequential order at the reported phase.
	Unassigned []int `json:"unassigned,omitempty"`
	// Conflict classifies the best phase: "cell-capacity" (union flow below
	// demand count), "pairing-order" (union sufficient but paired flow short),
	// or "sufficient" (paired flow sufficient).
	Conflict    string   `json:"conflict,omitempty"`
	Incomplete  bool     `json:"incomplete,omitempty"`
	Reason      string   `json:"reason,omitempty"`
	Advice      string   `json:"advice"`
	Limitations []string `json:"limitations,omitempty"`
}

// FixedLayoutDiagnosis is the user-facing offline diagnosis for a fixed
// placement. It evaluates the declared demands at the current placement
// without moving any component, then reports per-demand status, observed
// conflicts, blockers and the pass/incomplete/fail verdict from the same
// bounded search used by the solver.
type FixedLayoutDiagnosis struct {
	SchemaVersion     int                    `json:"schemaVersion"`
	Status            string                 `json:"status"`
	EffectiveStatus   string                 `json:"effectiveStatus,omitempty"`
	Reason            string                 `json:"reason,omitempty"`
	BoardSemanticHash string                 `json:"boardSemanticHash,omitempty"`
	RequestHash       string                 `json:"requestHash"`
	Budget            int                    `json:"budget"`
	States            int                    `json:"states"`
	Exhausted         bool                   `json:"exhausted,omitempty"`
	FixedLayout       bool                   `json:"fixedLayout"`
	TotalDemands      int                    `json:"totalDemands"`
	RoutedDemands     int                    `json:"routedDemands"`
	Unrouted          []string               `json:"unrouted,omitempty"`
	Demands           []DemandDiagnosis      `json:"demands"`
	Conflicts         []Conflict             `json:"conflicts,omitempty"`
	ConflictSummary   []ConflictAggregate    `json:"conflictSummary,omitempty"`
	Causes            []DiagnosisCause       `json:"causes,omitempty"`
	Capacity          *LaneCapacityDiagnosis `json:"capacity,omitempty"`
	Blockers          []string               `json:"blockers,omitempty"`
	Findings          []pcblayout.Finding    `json:"findings,omitempty"`
	PlaneDemands      int                    `json:"planeDemands,omitempty"`
	PlaneDemandsMet   int                    `json:"planeDemandsMet,omitempty"`
	PlaneStitchVias   int                    `json:"planeStitchVias,omitempty"`
	PlaneUnmet        []string               `json:"planeUnmet,omitempty"`
	Limitations       []string               `json:"limitations,omitempty"`
	Lane              *LanePlanResult        `json:"lane,omitempty"`
	LaneAttempts      []LanePlanAttempt      `json:"laneAttempts,omitempty"`
	LaneRelayered     []string               `json:"laneRelayered,omitempty"`
	LaneAdvice        string                 `json:"laneAdvice,omitempty"`
}

// DiagnoseFixedLayout evaluates one fixed placement and returns a structured
// reason report. Movable layout groups are rejected because this diagnosis
// only describes the current placement; use pcb layout solve for movable
// groups. A fail/incomplete verdict is a bounded-search result and is not a
// global impossibility proof.
func DiagnoseFixedLayout(ctx context.Context, board pcbmodel.Board, req Request) (FixedLayoutDiagnosis, error) {
	report := FixedLayoutDiagnosis{
		SchemaVersion:     1,
		Status:            Incomplete,
		BoardSemanticHash: board.SemanticHash,
		RequestHash:       hashRequest(req),
		Budget:            req.MaxStates,
		FixedLayout:       true,
		TotalDemands:      len(req.Routing.Demands),
	}
	if err := req.Validate(board); err != nil {
		return report, err
	}
	if len(req.Layout.Groups) > 0 {
		return report, fmt.Errorf("fixed-layout diagnosis requires layout.groups to be empty; use pcb layout solve for movable groups")
	}
	outcome, err := EvaluateLayout(ctx, board, req, nil)
	if err != nil {
		return report, err
	}
	report.States = outcome.Attempt.States
	report.Exhausted = outcome.Exhausted
	report.Blockers = outcome.Attempt.Blockers
	report.Conflicts = outcome.Attempt.Conflicts
	report.Findings = outcome.Findings
	report.PlaneDemands = outcome.Attempt.PlaneDemands
	report.PlaneDemandsMet = outcome.Attempt.PlaneDemandsMet
	report.PlaneStitchVias = outcome.Attempt.PlaneStitchVias
	report.PlaneUnmet = outcome.Attempt.PlaneUnmet

	routedByID := map[string]bool{}
	if outcome.Candidate != nil {
		report.Status = Pass
		for _, route := range outcome.Candidate.Routes {
			routedByID[route.DemandID] = true
		}
	} else {
		for _, route := range outcome.Attempt.PartialRoutes {
			routedByID[route.DemandID] = true
		}
		if outcome.Attempt.Status == Fail {
			report.Status = Fail
		} else {
			report.Status = Incomplete
		}
		report.Reason = outcome.Attempt.Reason
		if report.Reason == "" {
			report.Reason = "fixed-layout routing did not produce a complete candidate"
		}
	}
	conflictCounts := map[string]int{}
	for _, conflict := range outcome.Attempt.Conflicts {
		conflictCounts[conflict.DemandID]++
	}
	routesByID := map[string]int{}
	viasByID := map[string]int{}
	if outcome.Candidate != nil {
		for _, route := range outcome.Candidate.Routes {
			routesByID[route.DemandID] = len(route.Routes)
			viasByID[route.DemandID] = len(route.Vias)
		}
	} else {
		for _, route := range outcome.Attempt.PartialRoutes {
			routesByID[route.DemandID] = len(route.Routes)
			viasByID[route.DemandID] = len(route.Vias)
		}
	}
	for _, demand := range req.Routing.Demands {
		item := DemandDiagnosis{
			ID:            demand.ID,
			Net:           demand.Net,
			From:          demand.From,
			To:            demand.To,
			Layers:        append([]int(nil), demand.Layers...),
			MaxVias:       demand.MaxVias,
			ConflictCount: conflictCounts[demand.ID],
			RouteCount:    routesByID[demand.ID],
			ViaCount:      viasByID[demand.ID],
			Status:        "unrouted",
		}
		if routedByID[demand.ID] {
			item.Status = "routed"
			item.Partial = outcome.Candidate == nil
			report.RoutedDemands++
		} else {
			report.Unrouted = append(report.Unrouted, demand.ID)
			if outcome.Exhausted {
				item.Reason = "state-budget"
			} else if outcome.Attempt.Reason != "" {
				item.Reason = outcome.Attempt.Reason
			}
		}
		report.Demands = append(report.Demands, item)
	}
	if report.Status != Pass {
		report.Limitations = append(report.Limitations, "bounded fixed-placement search: fail/incomplete is not a global infeasibility proof")
		if outcome.Candidate == nil && len(outcome.Attempt.PartialRoutes) > 0 {
			report.Limitations = append(report.Limitations, "partial routes are not a complete independently checked candidate")
		}
		report.ConflictSummary = aggregateConflicts(outcome.Attempt.Conflicts)
		report.Causes = diagnosisCauses(report.Reason, report.Exhausted, outcome.Attempt.Conflicts, report.Unrouted)
		capacity, notes, capErr := diagnoseLaneCapacity(ctx, board, req)
		if capacity != nil || len(notes) > 0 {
			report.Capacity = capacity
			report.Limitations = append(report.Limitations, notes...)
		}
		if capErr != nil {
			return report, capErr
		}
	}
	return report, nil
}

func conflictCategory(kind string) string {
	switch kind {
	case "outline":
		return "board-edge"
	case "pad", "hole":
		return "pad-clearance"
	case "track", "via":
		return "existing-copper"
	case "region":
		return "rule-region"
	case "reservation", "reservation-via", "reservation-hole":
		return "route-conflict"
	default:
		return "other"
	}
}

func aggregateConflicts(conflicts []Conflict) []ConflictAggregate {
	if len(conflicts) == 0 {
		return nil
	}
	type key struct {
		demand, net, kind, layer, object, ref, conflictNet, conflictDemand string
	}
	counts := map[key]int{}
	for _, conflict := range conflicts {
		k := key{
			demand: conflict.DemandID, net: conflict.Net, kind: conflict.Kind,
			layer: fmt.Sprintf("%d", conflict.Layer), object: conflict.Object, ref: conflict.Ref,
			conflictNet: conflict.ConflictNet, conflictDemand: conflict.ConflictDemandID,
		}
		counts[k]++
	}
	summary := make([]ConflictAggregate, 0, len(counts))
	for k, count := range counts {
		layer := 0
		fmt.Sscanf(k.layer, "%d", &layer)
		summary = append(summary, ConflictAggregate{
			DemandID: k.demand, Net: k.net, Category: conflictCategory(k.kind), Kind: k.kind,
			Layer: layer, Object: k.object, Ref: k.ref, ConflictNet: k.conflictNet,
			ConflictDemandID: k.conflictDemand, Count: count,
		})
	}
	sort.Slice(summary, func(i, j int) bool {
		a, b := summary[i], summary[j]
		if a.Count != b.Count {
			return a.Count > b.Count
		}
		if a.DemandID != b.DemandID {
			return a.DemandID < b.DemandID
		}
		if a.Category != b.Category {
			return a.Category < b.Category
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if a.Layer != b.Layer {
			return a.Layer < b.Layer
		}
		if a.Object != b.Object {
			return a.Object < b.Object
		}
		return a.ConflictDemandID < b.ConflictDemandID
	})
	return summary
}

func diagnosisCauses(reason string, exhausted bool, conflicts []Conflict, unrouted []string) []DiagnosisCause {
	advice := map[string]string{
		"route-conflict":           "competing routes or reservations block the channel; try a lane layer plan, re-layer, or bounded rip-up/reorder",
		"pad-clearance":            "pads or drilled holes block the corridor; widen the channel, change layers, or move the blocking component",
		"existing-copper":          "existing tracks or vias block the path; reroute/remove existing copper or choose another declared layer",
		"rule-region":              "a keepout/rule region blocks the path; inspect the keepout or route around/through another allowed layer",
		"board-edge":               "the board outline clearance blocks the path; move inward or reduce the required edge margin",
		"state-budget":             "the bounded search exhausted its state budget; increase budget or reduce the search space",
		"candidate-search-limited": "a single-demand candidate search hit its local cap; increase budget/local search or change layers/layout",
		"unrouted":                 "no route was emitted for at least one demand; inspect blockers and try another layer plan or budget",
	}
	counts := map[string]int{}
	demandSets := map[string]map[string]bool{}
	add := func(category, demand string) {
		counts[category]++
		if demandSets[category] == nil {
			demandSets[category] = map[string]bool{}
		}
		if demand != "" {
			demandSets[category][demand] = true
		}
	}
	for _, conflict := range conflicts {
		add(conflictCategory(conflict.Kind), conflict.DemandID)
	}
	normalized := strings.ToLower(strings.TrimSpace(reason))
	if exhausted || strings.Contains(normalized, "state-budget") || strings.Contains(normalized, "budget") {
		add("state-budget", "")
	}
	if strings.Contains(normalized, "search-limited") || strings.Contains(normalized, "grid-limit") {
		add("candidate-search-limited", "")
	}
	if len(unrouted) > 0 && len(counts) == 0 {
		for _, id := range unrouted {
			add("unrouted", id)
		}
	}
	if len(counts) == 0 {
		return nil
	}
	causes := make([]DiagnosisCause, 0, len(counts))
	for category, count := range counts {
		var ids []string
		for id := range demandSets[category] {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		causes = append(causes, DiagnosisCause{Category: category, Count: count, Demands: ids, Advice: advice[category]})
	}
	sort.Slice(causes, func(i, j int) bool {
		if causes[i].Count != causes[j].Count {
			return causes[i].Count > causes[j].Count
		}
		return causes[i].Category < causes[j].Category
	})
	return causes
}

// laneCapacityProbeLimits bounds one cell-level capacity probe. MaxCells is
// the grid size cap (default 60000); MaxPhases samples up to 8 x-axis grid
// phases (default 8).
type laneCapacityProbeLimits struct {
	MaxCells  int
	MaxPhases int
	MaxOrders int
}

// probeLanePlanCapacity runs the bounded union + paired sequential capacity
// probe for one lane plan. Context cancellation stops between grid phases and
// returns the best phase already collected together with ctx.Err().
func probeLanePlanCapacity(ctx context.Context, board pcbmodel.Board, demands []Demand, cfg LanePlanConfig, limits laneCapacityProbeLimits) (*LaneCapacityDiagnosis, []string, error) {
	if limits.MaxCells <= 0 {
		limits.MaxCells = 60000
	}
	maxPhases := limits.MaxPhases
	if maxPhases <= 0 || maxPhases > 8 {
		maxPhases = 8
	}
	if len(demands) > 64 {
		return nil, []string{"lane capacity diagnosis skipped: more than 64 demands"}, nil
	}
	expanded, err := expandLanePlan(board, demands, cfg)
	if err != nil {
		return nil, []string{"lane capacity diagnosis skipped: " + err.Error()}, nil
	}
	pitch := expanded.config.Pitch
	width := expanded.config.Width
	var signalLayers []int
	for _, layer := range board.Stackup.Copper {
		if layer.Role == "signal" {
			signalLayers = append(signalLayers, layer.ID)
		}
	}
	if len(signalLayers) == 0 {
		return nil, []string{"lane capacity diagnosis skipped: no signal layers declared"}, nil
	}
	nx := int((board.Outline.BBox.MaxX-board.Outline.BBox.MinX)/pitch) + 1
	ny := int((board.Outline.BBox.MaxY-board.Outline.BBox.MinY)/pitch) + 1
	if nx*ny*len(signalLayers) > limits.MaxCells {
		return nil, []string{fmt.Sprintf("lane capacity diagnosis skipped: grid estimate %d cells exceeds %d", nx*ny*len(signalLayers), limits.MaxCells)}, nil
	}
	best := LaneCapacityDiagnosis{
		Pitch: pitch, Width: width, SignalLayers: signalLayers,
		Demands: len(demands), MaxFlow: -1, UnionMaxFlow: -1, PairedFlow: -1,
	}
	best.Limitations = append(best.Limitations, laneClearanceLimitations(board, pitch, width)...)
	if maxPhases < 8 {
		best.Limitations = append(best.Limitations, fmt.Sprintf("capacity probe sampled %d/8 grid phases", maxPhases))
	}
	avoidVias := laneFlowAvoidsVias(expanded.config.AvoidVias, expanded.nets)
	if avoidVias {
		best.Limitations = append(best.Limitations, "all declared demands are single-layer/NoVias; capacity probe disabled via edges across layers")
	}
	flowReq := LaneFlowRequest{Pitch: pitch, Width: width, AvoidVias: avoidVias, Nets: expanded.nets, shared: expanded.config.sharedBases}
	orders := laneOrders(len(expanded.nets))
	if limits.MaxOrders > 0 && len(orders) > limits.MaxOrders {
		best.Limitations = append(best.Limitations, fmt.Sprintf("capacity probe sampled %d/%d net order(s)", limits.MaxOrders, len(orders)))
		orders = orders[:limits.MaxOrders]
	}
	var probeErr error
	for phaseStep := 0; phaseStep < maxPhases; phaseStep++ {
		if err := ctx.Err(); err != nil {
			probeErr = err
			best.Incomplete = true
			best.Reason = err.Error()
			break
		}
		phase := float64(phaseStep) * pitch / 8
		flowReq.Shift = pcbmodel.Point{phase, 0}
		outcome, phaseErr := laneAssignPhaseContext(ctx, board, flowReq, LaneAssignOptions{}, signalLayers, phase, orders, len(expanded.nets))
		if outcome.bestAssigned >= 0 || outcome.complete != nil {
			result := outcome.union
			paired := outcome.bestAssigned
			unassigned := outcome.best.Unassigned
			if outcome.complete != nil {
				paired = outcome.complete.Flow
				unassigned = nil
			}
			cut := result.CutCells
			if len(cut) == 0 && len(result.Cut) > 0 {
				for _, point := range result.Cut {
					cut = append(cut, LaneCell{Layer: signalLayers[0], Point: point})
				}
			}
			better := paired > best.PairedFlow
			if paired == best.PairedFlow {
				if result.MaxFlow > best.UnionMaxFlow {
					better = true
				} else if result.MaxFlow == best.UnionMaxFlow && len(cut) < len(best.Cut) {
					better = true
				}
			}
			if better {
				best.MaxFlow = paired
				best.PairedFlow = paired
				best.UnionMaxFlow = result.MaxFlow
				best.BestPhase = phase
				best.Cut = best.Cut[:0]
				for _, cell := range cut {
					best.Cut = append(best.Cut, LaneCutCell{Layer: cell.Layer, Point: cell.Point})
				}
				best.Unreachable = append([]int(nil), result.Unreachable...)
				best.Unassigned = append([]int(nil), unassigned...)
			}
		}
		if phaseErr != nil {
			probeErr = phaseErr
			best.Incomplete = true
			best.Reason = phaseErr.Error()
			break
		}
	}
	if best.PairedFlow < 0 {
		best.Conflict = "incomplete"
		best.Advice = "capacity probe did not complete a grid phase"
	} else if best.PairedFlow < len(demands) {
		if best.UnionMaxFlow < len(demands) {
			best.Conflict = "cell-capacity"
			best.Advice = fmt.Sprintf("cell-level lane capacity is short (union %d/%d, paired %d/%d) at %.2f mil pitch; increase signal layers, widen/rearrange the blocking channel, or inspect the cut", best.UnionMaxFlow, best.Demands, best.PairedFlow, best.Demands, pitch)
			if len(best.Cut) > 0 {
				layers := cutCellLayers(best.Cut)
				best.Advice += fmt.Sprintf("; binding cut cells on layer(s) %v", layers)
				best.Limitations = append(best.Limitations, fmt.Sprintf("binding cut has %d cell(s) on layer(s) %v; cut location is a cell-grid certificate, not exact geometry", len(best.Cut), layers))
			}
		} else {
			best.Conflict = "pairing-order"
			best.Advice = fmt.Sprintf("union cell capacity is sufficient (%d/%d) but paired sequential flow is short (%d/%d); the failure is pairing/order/port/crossing conflict rather than raw cell capacity — try a lane layer plan, re-layer, or different net order", best.UnionMaxFlow, best.Demands, best.PairedFlow, best.Demands)
			if len(best.Unassigned) > 0 {
				ids := make([]string, 0, len(best.Unassigned))
				for _, index := range best.Unassigned {
					if index >= 0 && index < len(demands) {
						ids = append(ids, demands[index].ID)
					}
				}
				if len(ids) > 0 {
					best.Advice += fmt.Sprintf("; unassigned in paired probe: %v", ids)
				}
			}
		}
	} else {
		best.Conflict = "sufficient"
		best.Advice = fmt.Sprintf("paired cell capacity is sufficient (%d/%d; union %d/%d); the fixed failure is more likely exact clearance, ordering, or budget — try a lane layer plan/ExactFallback or increase budget", best.PairedFlow, best.Demands, best.UnionMaxFlow, best.Demands)
	}
	best.Limitations = append(best.Limitations, "cell-level union capacity ignores net pairing; paired flow is a sequential feasible lower bound; both ignore exact track/via spacing and are diagnostic advice, not a feasibility proof")
	if best.Incomplete {
		best.Limitations = append(best.Limitations, "capacity probe stopped before all grid phases completed; values are a bounded partial result")
	}
	return &best, nil, probeErr
}

// diagnoseLaneCapacity runs a bounded cell-capacity check only for small
// boards. It is deliberately capped so diagnosis never turns into an
// unbounded grid search; skipped cases explain why in limitations.
func diagnoseLaneCapacity(ctx context.Context, board pcbmodel.Board, req Request) (*LaneCapacityDiagnosis, []string, error) {
	width := 0.0
	for _, demand := range req.Routing.Demands {
		if demand.Width > width {
			width = demand.Width
		}
	}
	if width <= 0 {
		return nil, []string{"lane capacity diagnosis skipped: no positive demand width"}, nil
	}
	cfg := LanePlanConfig{Pitch: 20, Width: width, EscapeLimit: 4}
	return probeLanePlanCapacity(ctx, board, req.Routing.Demands, cfg, laneCapacityProbeLimits{MaxCells: 60000, MaxPhases: 8})
}

func cutCellLayers(cells []LaneCutCell) []int {
	seen := map[int]bool{}
	var layers []int
	for _, cell := range cells {
		if !seen[cell.Layer] {
			seen[cell.Layer] = true
			layers = append(layers, cell.Layer)
		}
	}
	sort.Ints(layers)
	return layers
}

func laneCellCutLayers(cells []LaneCell) []int {
	seen := map[int]bool{}
	var layers []int
	for _, cell := range cells {
		if !seen[cell.Layer] {
			seen[cell.Layer] = true
			layers = append(layers, cell.Layer)
		}
	}
	sort.Ints(layers)
	return layers
}

// laneFlowAvoidsVias reports whether every net is constrained to stay on one
// layer (single-layer demand or explicit NoVias). LaneMaxFlow has one global
// AvoidVias switch, so the capacity probe can honor per-net NoVias exactly only
// when all nets share that restriction.
func laneFlowAvoidsVias(global bool, nets []LaneFlowNet) bool {
	if global {
		return true
	}
	if len(nets) == 0 {
		return false
	}
	for _, net := range nets {
		if !net.NoVias {
			return false
		}
	}
	return true
}

// lanePlanCutCells runs the bounded union+paired capacity probe for an explicit
// lane plan and returns the best phase's layer-aware cut cells. It is kept as a
// context-aware helper for callers that only need the binding cut.
func lanePlanCutCells(ctx context.Context, board pcbmodel.Board, req Request, cfg LanePlanConfig) []LaneCell {
	capacity, _, err := probeLanePlanCapacity(ctx, board, req.Routing.Demands, cfg, laneCapacityProbeLimits{MaxCells: 60000, MaxPhases: 8})
	if err != nil || capacity == nil || capacity.Conflict != "cell-capacity" {
		return nil
	}
	cells := make([]LaneCell, 0, len(capacity.Cut))
	for _, cell := range capacity.Cut {
		cells = append(cells, LaneCell{Layer: cell.Layer, Point: cell.Point})
	}
	return cells
}
