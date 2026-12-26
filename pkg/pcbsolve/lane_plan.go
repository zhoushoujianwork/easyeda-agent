package pcbsolve

import (
	"context"
	"fmt"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcblayout"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbmodel"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting"
)

// LanePlanConfig is the opt-in, user-selectable lane layer plan. Layers maps
// demand IDs to a subset of their declared allowed layers; demands absent from
// Layers keep their request layers. NoVias names demands that must stay on one
// layer during sequential assignment (single-layer planned demands are also
// fixed to that layer automatically). ExactFallback enables exact
// routeCandidates to complete nets left over by the lane-guided detail pass.
type LanePlanConfig struct {
	Pitch            float64          `json:"pitch"`
	Width            float64          `json:"width,omitempty"`
	EscapeLimit      int              `json:"escapeLimit,omitempty"`
	Seed             int64            `json:"seed,omitempty"`
	AvoidVias        bool             `json:"avoidVias,omitempty"`
	ReserveCorners   bool             `json:"reserveCorners,omitempty"`
	ReserveViaTracks bool             `json:"reserveViaTracks,omitempty"`
	ExactFallback    bool             `json:"exactFallback,omitempty"`
	Layers           map[string][]int `json:"layers,omitempty"`
	NoVias           []string         `json:"noVias,omitempty"`
	GuideWeight      float64          `json:"guideWeight,omitempty"`
	MaxDetour        float64          `json:"maxDetour,omitempty"`
	MaxStates        int              `json:"maxStates,omitempty"`
	RipUp            int              `json:"ripUp,omitempty"`
	Rounds           int              `json:"rounds,omitempty"`
	MaxBranchStates  int              `json:"maxBranchStates,omitempty"`
	MaxBranchRecords int              `json:"maxBranchRecords,omitempty"`
	MaxRouteSolves   int              `json:"maxRouteSolves,omitempty"`
	MaxSolveStates   int              `json:"maxSolveStates,omitempty"`
	sharedBases      *laneDetailSharedBases
}

// LanePlanDemand describes the planned layers and final status of one demand.
type LanePlanDemand struct {
	ID         string `json:"id"`
	Net        string `json:"net"`
	Layers     []int  `json:"layers"`
	NoVias     bool   `json:"noVias,omitempty"`
	Assigned   bool   `json:"assigned"`
	Routed     bool   `json:"routed"`
	Status     string `json:"status"`
	Reason     string `json:"reason,omitempty"`
	RouteCount int    `json:"routeCount,omitempty"`
	ViaCount   int    `json:"viaCount,omitempty"`
}

// LanePlanResult is the bounded result of RouteLanePlan. Complete is true only
// when every declared demand has an emitted route and the independent Check
// accepted the complete candidate. A partial result is never a pass.
type LanePlanResult struct {
	Phase                float64                     `json:"phase"`
	Assigned             int                         `json:"assigned"`
	Unassigned           []int                       `json:"unassigned,omitempty"`
	Routed               int                         `json:"routed"`
	Complete             bool                        `json:"complete"`
	Checked              bool                        `json:"checked"`
	CheckError           string                      `json:"checkError,omitempty"`
	Incomplete           bool                        `json:"incomplete,omitempty"`
	Reason               string                      `json:"reason,omitempty"`
	Demands              []LanePlanDemand            `json:"demands"`
	Routes               []pcbrouting.JointCandidate `json:"routes,omitempty"`
	Failed               map[int]string              `json:"failed,omitempty"`
	FailureDetails       []LaneDetailFailure         `json:"failureDetails,omitempty"`
	BranchStates         int                         `json:"branchStates,omitempty"`
	BranchesTruncated    bool                        `json:"branchesTruncated,omitempty"`
	RouteSolves          int                         `json:"routeSolves,omitempty"`
	SolveStates          int                         `json:"solveStates,omitempty"`
	SolveBudgetExhausted bool                        `json:"solveBudgetExhausted,omitempty"`
	StateBudgetExhausted bool                        `json:"stateBudgetExhausted,omitempty"`
}

type lanePlanExpanded struct {
	config LanePlanConfig
	nets   []LaneFlowNet
	plans  []LanePlanDemand
}

func expandLanePlan(board pcbmodel.Board, demands []Demand, cfg LanePlanConfig) (lanePlanExpanded, error) {
	out := lanePlanExpanded{config: cfg}
	if cfg.Pitch <= 0 {
		return out, fmt.Errorf("lane plan requires pitch > 0")
	}
	if cfg.EscapeLimit == 0 {
		cfg.EscapeLimit = 4
	}
	if cfg.EscapeLimit < 1 {
		return out, fmt.Errorf("lane plan escapeLimit must be >= 1")
	}
	width := cfg.Width
	if width == 0 {
		for _, d := range demands {
			if d.Width > width {
				width = d.Width
			}
		}
	}
	if width <= 0 {
		return out, fmt.Errorf("lane plan requires a positive width")
	}
	if width < board.Rules.TrackWidthMinimum {
		return out, fmt.Errorf("lane plan width %.3f is below board trackWidthMinimum %.3f", width, board.Rules.TrackWidthMinimum)
	}
	cfg.Width = width
	ids := map[string]Demand{}
	for _, d := range demands {
		ids[d.ID] = d
	}
	for id, layers := range cfg.Layers {
		d, ok := ids[id]
		if !ok {
			return out, fmt.Errorf("lane plan layers names unknown demand %q", id)
		}
		if len(layers) == 0 {
			return out, fmt.Errorf("lane plan layers for demand %q is empty", id)
		}
		allowed := map[int]bool{}
		for _, layer := range d.Layers {
			allowed[layer] = true
		}
		for _, layer := range layers {
			if !allowed[layer] {
				return out, fmt.Errorf("lane plan layer %d for demand %q is not in its request layers %v", layer, id, d.Layers)
			}
		}
	}
	noVias := map[string]bool{}
	for _, id := range cfg.NoVias {
		if _, ok := ids[id]; !ok {
			return out, fmt.Errorf("lane plan noVias names unknown demand %q", id)
		}
		noVias[id] = true
	}
	if cfg.sharedBases == nil {
		cfg.sharedBases = newLaneDetailSharedBases()
	}
	if cap(out.nets) < len(demands) {
		out.nets = make([]LaneFlowNet, 0, len(demands))
	} else {
		out.nets = out.nets[:0]
	}
	if cap(out.plans) < len(demands) {
		out.plans = make([]LanePlanDemand, 0, len(demands))
	} else {
		out.plans = out.plans[:0]
	}
	escapes := make([]DemandEscapes, len(demands))
	startTotal, goalTotal := 0, 0
	for i, demand := range demands {
		layers := demand.Layers
		if planned, ok := cfg.Layers[demand.ID]; ok {
			layers = planned
		}
		copyDemand := demand
		copyDemand.Layers = layers
		escapes[i] = escapePortsForDemandCachedRaw(cfg.sharedBases, board, copyDemand, cfg.Pitch, cfg.EscapeLimit)
		startTotal += len(escapes[i].From)
		goalTotal += len(escapes[i].To)
	}
	var startsAll, goalsAll []LaneCell
	if startTotal > 0 {
		startsAll = make([]LaneCell, startTotal)
	}
	if goalTotal > 0 {
		goalsAll = make([]LaneCell, goalTotal)
	}
	startPos, goalPos := 0, 0
	for i, demand := range demands {
		layers := demand.Layers
		if planned, ok := cfg.Layers[demand.ID]; ok {
			layers = planned
		}
		escape := escapes[i]
		net := LaneFlowNet{NoVias: noVias[demand.ID] || len(layers) == 1}
		if n := len(escape.From); n > 0 {
			net.Starts = startsAll[startPos : startPos+n : startPos+n]
			for j, port := range escape.From {
				net.Starts[j] = LaneCell{Layer: port.Layer, Point: port.End, Run: port.Run}
			}
			startPos += n
		}
		if n := len(escape.To); n > 0 {
			net.Goals = goalsAll[goalPos : goalPos+n : goalPos+n]
			for j, port := range escape.To {
				net.Goals[j] = LaneCell{Layer: port.Layer, Point: port.End, Run: port.Run}
			}
			goalPos += n
		}
		out.nets = append(out.nets, net)
		out.plans = append(out.plans, LanePlanDemand{
			ID: demand.ID, Net: demand.Net, Layers: append([]int(nil), layers...),
			NoVias: net.NoVias,
		})
	}
	out.config = cfg
	return out, nil
}

// BuildLaneFlowNets converts declared demands and an explicit lane layer plan
// into LaneFlowNet inputs. It is the opt-in bridge from request demands to the
// lane solver and applies single-layer NoVias automatically.
func BuildLaneFlowNets(board pcbmodel.Board, demands []Demand, cfg LanePlanConfig) ([]LaneFlowNet, error) {
	expanded, err := expandLanePlan(board, demands, cfg)
	if err != nil {
		return nil, err
	}
	return expanded.nets, nil
}

// RouteLanePlan runs the opt-in lane pipeline: explicit per-demand layer plan
// -> paired lane assignment -> lane-guided exact detail routing with optional
// ExactFallback -> independent Check when every demand was emitted. It never
// moves components; layout.groups must be empty. Bounded failures are returned
// in the result, not hidden as a pass.
func RouteLanePlan(ctx context.Context, board pcbmodel.Board, req Request, cfg LanePlanConfig) (LanePlanResult, error) {
	result := LanePlanResult{}
	if err := req.Validate(board); err != nil {
		return result, err
	}
	if len(req.Layout.Groups) > 0 {
		return result, fmt.Errorf("lane plan requires fixed placement: layout.groups must be empty")
	}
	ownedShared := cfg.sharedBases == nil
	expanded, err := expandLanePlan(board, req.Routing.Demands, cfg)
	if err != nil {
		return result, err
	}
	if ownedShared {
		defer expanded.config.sharedBases.release()
	}
	assignment, assignErr := LaneAssignContext(ctx, board, LaneFlowRequest{
		Pitch: expanded.config.Pitch, Width: expanded.config.Width,
		AvoidVias: expanded.config.AvoidVias, Nets: expanded.nets,
		shared: expanded.config.sharedBases,
	}, LaneAssignOptions{
		Seed: expanded.config.Seed, ReserveCorners: expanded.config.ReserveCorners,
		ReserveViaTracks: expanded.config.ReserveViaTracks,
	})
	if assignErr != nil {
		result.Phase = assignment.Phase
		result.Assigned = assignment.Flow
		result.Unassigned = append([]int(nil), assignment.Unassigned...)
		result.Incomplete = true
		result.Reason = assignErr.Error()
		result.Demands = make([]LanePlanDemand, 0, len(expanded.plans))
		for i, plan := range expanded.plans {
			plan.Assigned = i < len(assignment.Paths) && len(assignment.Paths[i]) > 0
			plan.Status = "incomplete"
			if plan.Assigned {
				plan.Reason = "lane assignment interrupted after partial path"
			} else {
				plan.Reason = "lane assignment interrupted"
			}
			result.Demands = append(result.Demands, plan)
		}
		return result, assignErr
	}
	restrictions := make(map[string]LaneDemandRestriction, len(expanded.plans))
	for _, plan := range expanded.plans {
		restrictions[plan.ID] = LaneDemandRestriction{Layers: append([]int(nil), plan.Layers...), NoVias: plan.NoVias}
	}
	emitted := LaneDetailEmit(ctx, board, req.Routing, assignment, LaneDetailOptions{
		Pitch: expanded.config.Pitch, GuideWeight: expanded.config.GuideWeight,
		MaxDetour: expanded.config.MaxDetour, MaxStates: expanded.config.MaxStates,
		RipUp: expanded.config.RipUp, Rounds: expanded.config.Rounds,
		MaxBranchStates: expanded.config.MaxBranchStates, MaxBranchRecords: expanded.config.MaxBranchRecords,
		MaxRouteSolves: expanded.config.MaxRouteSolves, MaxSolveStates: expanded.config.MaxSolveStates,
		ExactFallback: expanded.config.ExactFallback, Restrictions: restrictions,
		sharedBases: expanded.config.sharedBases,
	})
	result.Phase = assignment.Phase
	result.Assigned = assignment.Flow
	result.Unassigned = append([]int(nil), assignment.Unassigned...)
	result.Routes = emitted.Routes
	result.Failed = emitted.Failed
	result.BranchStates = emitted.BranchStates
	result.BranchesTruncated = emitted.BranchesTruncated
	result.RouteSolves = emitted.RouteSolves
	result.SolveStates = emitted.SolveStates
	result.SolveBudgetExhausted = emitted.SolveBudgetExhausted
	result.StateBudgetExhausted = emitted.StateBudgetExhausted
	if len(emitted.Failed) > 0 {
		result.Failed = map[int]string{}
		for k, v := range emitted.Failed {
			result.Failed[k] = v
		}
	}
	routedByID := map[string]pcbrouting.JointCandidate{}
	for _, route := range emitted.Routes {
		routedByID[route.DemandID] = route
	}
	result.Demands = make([]LanePlanDemand, 0, len(expanded.plans))
	for i, plan := range expanded.plans {
		plan.Assigned = i < len(assignment.Paths) && len(assignment.Paths[i]) > 0
		if route, ok := routedByID[plan.ID]; ok {
			plan.Routed = true
			plan.Status = "routed"
			plan.RouteCount = len(route.Routes)
			plan.ViaCount = len(route.Vias)
			result.Routed++
		} else if reason, ok := emitted.Failed[i]; ok {
			plan.Status = "failed"
			plan.Reason = reason
		} else if !plan.Assigned {
			plan.Status = "unassigned"
			plan.Reason = "no paired lane path"
		} else {
			plan.Status = "failed"
			plan.Reason = "detail routing failed"
		}
		if failure, ok := emitted.FailureDetails[i]; ok {
			result.FailureDetails = append(result.FailureDetails, failure)
			if plan.Status == "failed" {
				plan.Reason = laneFailureSummary(failure)
			}
		}
		result.Demands = append(result.Demands, plan)
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		result.Incomplete = true
		result.Reason = ctxErr.Error()
		return result, ctxErr
	}
	if len(emitted.Routes) != len(req.Routing.Demands) {
		return result, nil
	}
	candidate := Candidate{
		ID:               "lane-plan",
		BaseSemanticHash: board.SemanticHash,
		RequestHash:      hashRequest(req),
		Board:            board,
		Routes:           emitted.Routes,
		Metrics:          candidateMetrics(pcblayout.Candidate{}, emitted.Routes),
	}
	result.Checked = true
	if err := checkWithSharedBases(ctx, board, req, candidate, expanded.config.sharedBases); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			result.Incomplete = true
			result.Reason = ctxErr.Error()
			return result, ctxErr
		}
		result.CheckError = err.Error()
		return result, nil
	}
	result.Complete = true
	return result, nil
}
