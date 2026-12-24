// Package pcbsolve coordinates bounded PCB placement and routing. It consumes
// only pcbmodel data and never performs file, network or editor I/O.
package pcbsolve

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"sort"
	"strings"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcblayout"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbmodel"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting"
)

const (
	Pass       = "pass"
	Incomplete = "incomplete"
	Fail       = "fail"
)

type Demand struct {
	ID      string  `json:"id"`
	Net     string  `json:"net"`
	From    string  `json:"from"`
	To      string  `json:"to"`
	Width   float64 `json:"width"`
	Layers  []int   `json:"layers"`
	MaxVias int     `json:"maxVias"`
	// AllowPlaneTermination lets the net be completed through a same-net plane
	// instead of a continuous track: each pad reaches a via on the same plane
	// island, and the plane carries the connection. It is opt-in because it
	// changes what "routed" means for that demand.
	AllowPlaneTermination bool `json:"allowPlaneTermination,omitempty"`
}

// PlaneDemand requires one pad to join a filled copper island of its own plane
// net. MaxVias=0 accepts only a pad that already overlaps the plane (for example
// a plated through-hole passing the inner plane); MaxVias>=1 allows a short
// pad-to-via escape that lands inside the island.
type PlaneDemand struct {
	ID      string `json:"id"`
	Net     string `json:"net"`
	Pad     string `json:"pad"`
	Layers  []int  `json:"layers,omitempty"`
	MaxVias int    `json:"maxVias"`
	// Group requires every member pad to land on the same plane island. An
	// empty group means per-pad acceptance.
	Group string `json:"group,omitempty"`
}

type RoutingRequest struct {
	Demands []Demand `json:"demands"`
	// PlaneDemands declare "this pad must join its same-net plane". They are
	// verified independently of the two-point demands and do not change what a
	// routed two-point demand means.
	PlaneDemands []PlaneDemand `json:"planeDemands,omitempty"`
	Step         float64       `json:"step"`
	MaxDetour    float64       `json:"maxDetour"`
	MaxStates    int           `json:"maxStates"`
	// Negotiate enables the experimental grid-level negotiated-congestion
	// pass. It is opt-in: the default path keeps the frozen behaviour.
	Negotiate bool `json:"negotiate,omitempty"`
}

type Request struct {
	SchemaVersion int               `json:"schemaVersion"`
	Units         string            `json:"units"`
	Layout        pcblayout.Request `json:"layout"`
	Routing       RoutingRequest    `json:"routing"`
	MaxStates     int               `json:"maxStates"`
	MaxCandidates int               `json:"maxCandidates"`
	// PlacementSeed is empty/"movement" (frozen minimum-movement initial
	// ordering) or "congestion" (opt-in estimated routing-demand seed order).
	// It only reorders the finite initial candidate pool; route feedback
	// expansion and final independent Check are unchanged.
	PlacementSeed string `json:"placementSeed,omitempty"`
}

type Metrics struct {
	MovedGroups   int     `json:"movedGroups"`
	TotalDistance float64 `json:"totalDistance"`
	Rotations     int     `json:"rotations"`
	NewVias       int     `json:"newVias"`
	RouteLength   float64 `json:"routeLength"`
	Bends         int     `json:"bends"`
}

type Candidate struct {
	ID               string                      `json:"id"`
	BaseSemanticHash string                      `json:"baseSemanticHash,omitempty"`
	RequestHash      string                      `json:"requestHash"`
	Board            pcbmodel.Board              `json:"board"`
	Moves            []pcblayout.Move            `json:"moves,omitempty"`
	Routes           []pcbrouting.JointCandidate `json:"routes"`
	Reservations     []Reservation               `json:"reservations,omitempty"`
	PlaneStitches    []PlaneStitch               `json:"planeStitches,omitempty"`
	// PlaneTerminations carry the independently verified pad-to-plane witness
	// for every declared plane demand.
	PlaneTerminations []PlaneTermination `json:"planeTerminations,omitempty"`
	Metrics           Metrics            `json:"metrics"`
	MoveReasons       []string           `json:"moveReasons,omitempty"`
}

type Attempt struct {
	LayoutID string `json:"layoutId"`
	Status   string `json:"status"`
	Reason   string `json:"reason,omitempty"`
	// Plane statistics are reported separately from the two-point routed set.
	PlaneDemands    int                         `json:"planeDemands,omitempty"`
	PlaneDemandsMet int                         `json:"planeDemandsMet,omitempty"`
	PlaneStitchVias int                         `json:"planeStitchVias,omitempty"`
	PlaneUnmet      []string                    `json:"planeUnmet,omitempty"`
	Blockers        []string                    `json:"blockers,omitempty"`
	Conflicts       []Conflict                  `json:"conflicts,omitempty"`
	PartialRoutes   []pcbrouting.JointCandidate `json:"partialRoutes,omitempty"`
	States          int                         `json:"states"`
}

// LayoutOutcome is the result of routing one fixed layout projection. A
// non-nil Candidate means the joint routes passed the independent Check; the
// Attempt still records the routing status, conflicts and states. Findings are
// the mechanical facts that stopped the projection before routing.
type LayoutOutcome struct {
	Attempt   Attempt             `json:"attempt"`
	Candidate *Candidate          `json:"candidate,omitempty"`
	Findings  []pcblayout.Finding `json:"findings,omitempty"`
	Exhausted bool                `json:"exhausted,omitempty"`
}

type Report struct {
	SchemaVersion      int                 `json:"schemaVersion"`
	Status             string              `json:"status"`
	Reason             string              `json:"reason,omitempty"`
	RequestHash        string              `json:"requestHash"`
	Layout             pcblayout.Report    `json:"layout"`
	PlacementSeed      string              `json:"placementSeed,omitempty"`
	PlacementEstimates []PlacementEstimate `json:"placementEstimates,omitempty"`
	Attempts           []Attempt           `json:"attempts"`
	Candidates         []Candidate         `json:"candidates,omitempty"`
	States             int                 `json:"states"`
	Budget             int                 `json:"budget"`
	Exhausted          bool                `json:"exhausted,omitempty"`
	SearchComplete     bool                `json:"searchComplete"`
}

func (r Request) Validate(board pcbmodel.Board) error {
	if r.SchemaVersion != 1 || r.Units != "mil" || r.MaxCandidates < 1 || r.MaxCandidates > 3 || r.MaxStates < 1 || r.MaxStates > pcbrouting.MaxSearchStates {
		return fmt.Errorf("solve requires schemaVersion=1, units=mil, 1..3 output candidates and a bounded total maxStates")
	}
	switch normalizePlacementSeed(r.PlacementSeed) {
	case PlacementSeedMovement, PlacementSeedCongestion:
	default:
		return fmt.Errorf("placementSeed must be empty, %q or %q", PlacementSeedMovement, PlacementSeedCongestion)
	}
	if err := r.Layout.Validate(board); err != nil {
		return err
	}
	// The solver models vias as through vias spanning the whole declared
	// stackup. A blind or buried span cannot be represented without guessing
	// which inner layers the barrel connects, so refuse it explicitly.
	topLayer := board.Stackup.Copper[0].ID
	bottomLayer := board.Stackup.Copper[len(board.Stackup.Copper)-1].ID
	for _, v := range board.Vias {
		through := v.From == topLayer && v.To == bottomLayer || v.From == bottomLayer && v.To == topLayer
		if !through {
			return fmt.Errorf("board via %q spans %d->%d; blind/buried via spans are unsupported (only through vias %d->%d are supported)", v.ID, v.From, v.To, topLayer, bottomLayer)
		}
	}
	if r.Routing.Step <= 0 || r.Routing.MaxDetour < 0 || r.Routing.MaxStates < 1 || r.Routing.MaxStates > pcbrouting.MaxSearchStates {
		return fmt.Errorf("routing requires step > 0, maxDetour >= 0 and a bounded maxStates")
	}
	if len(r.Routing.Demands) == 0 {
		return fmt.Errorf("routing requires at least one demand")
	}
	ids := map[string]bool{}
	for _, d := range r.Routing.Demands {
		if d.ID == "" || d.Net == "" || ids[d.ID] || d.Width < board.Rules.TrackWidthMinimum || d.MaxVias < 0 || d.MaxVias > 2 {
			return fmt.Errorf("invalid or duplicate routing demand %q", d.ID)
		}
		ids[d.ID] = true
		from, _, okFrom := board.Pad(d.From)
		to, _, okTo := board.Pad(d.To)
		if !okFrom || !okTo || from.Net != d.Net || to.Net != d.Net {
			return fmt.Errorf("demand %s endpoints are missing, ambiguous or on another net", d.ID)
		}
		if len(d.Layers) == 0 {
			return fmt.Errorf("demand %s requires explicit allowed layers", d.ID)
		}
		seen := map[int]bool{}
		for _, layer := range d.Layers {
			l, ok := board.Stackup.Layer(layer)
			if !ok || l.Role != "signal" || seen[layer] {
				return fmt.Errorf("demand %s uses missing, plane or duplicate layer %d", d.ID, layer)
			}
			seen[layer] = true
		}
		// Vias on a stackup with inner copper are through vias: they span the
		// whole physical stackup. viaClear checks clearance to copper on every
		// layer, and plane layers are modelled as obstacles, so the electrical
		// path only claims the declared two layers while the physical barrel is
		// checked against the rest.
		if d.MaxVias > 2 {
			return fmt.Errorf("demand %s declares more than two vias", d.ID)
		}
		if d.AllowPlaneTermination {
			if d.MaxVias < 2 {
				return fmt.Errorf("demand %s allows plane termination but declares fewer than two vias", d.ID)
			}
			if !hasPlaneLayerForNet(board, d.Net) {
				return fmt.Errorf("demand %s allows plane termination but no plane carries net %q", d.ID, d.Net)
			}
		}
	}
	seenPlane := map[string]bool{}
	groupNets := map[string]string{}
	groupSizes := map[string]int{}
	for _, pd := range r.Routing.PlaneDemands {
		if pd.ID == "" || pd.Net == "" || pd.Pad == "" || ids[pd.ID] || seenPlane[pd.ID] {
			return fmt.Errorf("invalid or duplicate plane demand %q", pd.ID)
		}
		seenPlane[pd.ID] = true
		pad, _, ok := board.Pad(pd.Pad)
		if !ok || pad.Net != pd.Net {
			return fmt.Errorf("plane demand %s pad %s is missing, ambiguous or on another net", pd.ID, pd.Pad)
		}
		if pd.MaxVias < 0 || pd.MaxVias > 2 {
			return fmt.Errorf("plane demand %s declares an unsupported via count", pd.ID)
		}
		if !hasPlaneLayerForNet(board, pd.Net) {
			return fmt.Errorf("plane demand %s refers to net %q with no plane layer", pd.ID, pd.Net)
		}
		for _, layer := range pd.Layers {
			declared, ok := board.Stackup.Layer(layer)
			if !ok || declared.Role != "signal" || !padOnLayer(pad, layer) {
				return fmt.Errorf("plane demand %s uses missing, plane or unreachable layer %d", pd.ID, layer)
			}
		}
		if pd.Group != "" {
			groupNet, seenGroup := groupNets[pd.Group]
			if seenGroup && groupNet != pd.Net {
				return fmt.Errorf("plane group %q mixes nets %q and %q", pd.Group, groupNet, pd.Net)
			}
			groupNets[pd.Group] = pd.Net
			if groupSizes[pd.Group] >= 64 {
				return fmt.Errorf("plane group %q exceeds 64 pads", pd.Group)
			}
			groupSizes[pd.Group]++
		}
	}
	return validateExternalCoverage(board, r)
}

func Solve(ctx context.Context, board pcbmodel.Board, req Request) (Report, error) {
	rep := Report{SchemaVersion: 1, Status: Incomplete, RequestHash: hashRequest(req), Budget: req.MaxStates}
	if err := req.Validate(board); err != nil {
		rep.Status, rep.Reason = Fail, err.Error()
		return rep, err
	}
	// The coordinator needs enough mechanically legal alternatives for routing
	// feedback even though only three final candidates are emitted.
	layoutReq := req.Layout
	if layoutReq.MaxStates > req.MaxStates {
		layoutReq.MaxStates = req.MaxStates
	}
	if layoutReq.MaxCandidates < 32 {
		layoutReq.MaxCandidates = 32
	}
	if layoutReq.MaxCandidates > 100 {
		layoutReq.MaxCandidates = 100
	}
	layout, err := pcblayout.Generate(board, layoutReq)
	rep.Layout = layout
	rep.States = layout.States
	rep.Exhausted = layout.Exhausted
	if err != nil {
		rep.Status, rep.Reason = Fail, err.Error()
		return rep, err
	}
	pending := append([]pcblayout.Candidate(nil), layout.Candidates...)
	rep.PlacementSeed = normalizePlacementSeed(req.PlacementSeed)
	if rep.PlacementSeed == PlacementSeedCongestion {
		estimates, ordered := estimatePlacementSeeds(req, layout.Candidates)
		rep.PlacementEstimates = ordered
		sort.SliceStable(pending, func(i, j int) bool {
			a := estimates[pcblayout.StateKey(pending[i])]
			b := estimates[pcblayout.StateKey(pending[j])]
			if math.Abs(a.Score-b.Score) > 1e-9 {
				return a.Score < b.Score
			}
			if math.Abs(a.EstimatedLength-b.EstimatedLength) > 1e-9 {
				return a.EstimatedLength < b.EstimatedLength
			}
			return pcblayout.Less(pending[i], pending[j])
		})
	}
	visited := map[string]bool{}
	for _, c := range pending {
		visited[pcblayout.StateKey(c)] = true
	}
	nextID := len(pending)
	expand := func(current pcblayout.Candidate, refs []string, reason string) {
		for _, c := range pcblayout.Neighbors(board, req.Layout, current, refs, reason) {
			key := pcblayout.StateKey(c)
			if visited[key] {
				continue
			}
			if rep.Layout.States >= req.Layout.MaxStates || rep.States >= req.MaxStates {
				rep.Layout.Exhausted, rep.Exhausted = true, true
				return
			}
			visited[key] = true
			rep.Layout.States++
			rep.States++
			nextID++
			c.ID = fmt.Sprintf("layout-%02d", nextID)
			pending = append(pending, c)
		}
	}
	feedback := map[string]bool{}
	for len(pending) > 0 && len(rep.Candidates) < req.MaxCandidates {
		remaining := req.MaxStates - rep.States
		if remaining <= 0 {
			rep.Exhausted = true
			break
		}
		if len(feedback) > 0 {
			sort.SliceStable(pending, func(i, j int) bool {
				a, b := movesFeedbackRefs(pending[i].Moves, feedback), movesFeedbackRefs(pending[j].Moves, feedback)
				if a != b {
					return a > b
				}
				return pcblayout.Less(pending[i], pending[j])
			})
		}
		layoutCandidate := pending[0]
		pending = pending[1:]
		if ctx.Err() != nil {
			return rep, ctx.Err()
		}
		if findings := pcblayout.ChangedFindings(board, layoutCandidate.Board, req.Layout); len(findings) > 0 {
			rep.Layout.Rejected = append(rep.Layout.Rejected, findings...)
			expand(layoutCandidate, mechanicalRefs(findings), "make room for a displaced complete group")
			continue
		}
		known := false
		for _, c := range rep.Layout.Candidates {
			known = known || c.ID == layoutCandidate.ID
		}
		if !known {
			rep.Layout.Candidates = append(rep.Layout.Candidates, layoutCandidate)
		}
		routeReq := req.Routing
		if routeReq.MaxStates > remaining {
			routeReq.MaxStates = remaining
		}
		outcome, routeErr := evaluateLayout(ctx, board, req, layoutCandidate.Moves, routeReq)
		rep.States += outcome.Attempt.States
		rep.Exhausted = rep.Exhausted || outcome.Exhausted
		attempt := outcome.Attempt
		attempt.LayoutID = layoutCandidate.ID
		rep.Attempts = append(rep.Attempts, attempt)
		if routeErr != nil {
			if ctx.Err() != nil {
				return rep, routeErr
			}
			continue
		}
		if outcome.Candidate == nil {
			if !outcome.Exhausted {
				for _, ref := range attempt.Blockers {
					feedback[ref] = true
				}
				expand(layoutCandidate, attempt.Blockers, "route feedback: "+attempt.Reason)
			}
			rep.Exhausted = rep.Exhausted || outcome.Exhausted
			continue
		}
		candidate := *outcome.Candidate
		for _, move := range candidate.Moves {
			if move.Reason != "" {
				candidate.MoveReasons = append(candidate.MoveReasons, move.Group+": "+move.Reason)
			} else if feedback[move.Group] || moveTouchesRefs(move, feedback) {
				candidate.MoveReasons = append(candidate.MoveReasons, fmt.Sprintf("%s moved after route feedback", move.Group))
			}
		}
		rep.Candidates = append(rep.Candidates, candidate)
	}
	sort.SliceStable(rep.Candidates, func(i, j int) bool { return candidateLess(rep.Candidates[i], rep.Candidates[j]) })
	for i := range rep.Candidates {
		rep.Candidates[i].ID = fmt.Sprintf("candidate-%02d", i+1)
	}
	if len(rep.Candidates) > 0 {
		rep.Status, rep.Reason = Pass, ""
	} else if rep.Exhausted || rep.Layout.Exhausted {
		rep.Reason = "bounded layout/routing search exhausted; no global impossibility claim"
	} else {
		rep.Reason = "no jointly routable placement in the declared finite search"
	}
	rep.SearchComplete = !rep.Exhausted && !rep.Layout.Exhausted && !rep.Layout.Truncated && len(pending) == 0
	return rep, nil
}

// EvaluateLayout routes one fixed layout projection. The caller supplies only
// the absolute group moves; the projected board, metrics and reservations are
// reconstructed from the base board and the declared bounds, so a caller
// cannot supply a board or metrics that disagree with its moves. It uses the
// routing sub-budget in req.Routing capped by req.MaxStates, never runs the
// layout search, and a non-nil Candidate has passed Check. A finite evaluation
// is not a global impossibility claim.
func EvaluateLayout(ctx context.Context, board pcbmodel.Board, req Request, moves []pcblayout.Move) (LayoutOutcome, error) {
	if err := req.Validate(board); err != nil {
		return LayoutOutcome{}, err
	}
	routeReq := req.Routing
	if routeReq.MaxStates > req.MaxStates {
		routeReq.MaxStates = req.MaxStates
	}
	return evaluateLayout(ctx, board, req, moves, routeReq)
}

func evaluateLayout(ctx context.Context, board pcbmodel.Board, req Request, moves []pcblayout.Move, routeReq RoutingRequest) (LayoutOutcome, error) {
	outcome := LayoutOutcome{Attempt: Attempt{Status: Fail}}
	projected, err := pcblayout.Project(board, req.Layout, moves)
	if err != nil {
		return outcome, err
	}
	if findings := pcblayout.ChangedFindings(board, projected, req.Layout); len(findings) > 0 {
		outcome.Findings = findings
		outcome.Attempt.Reason = "layout finding: " + layoutFindingKey(findings[0])
		return outcome, nil
	}
	if err := checkExistingPadCopper(board, projected); err != nil {
		outcome.Attempt.Reason = err.Error()
		return outcome, nil
	}
	routed, conflicts, routeErr := solveRoutes(ctx, projected, routeReq)
	outcome.Attempt.Status = routed.Status
	outcome.Attempt.Reason = routed.Reason
	outcome.Attempt.States = routed.States
	outcome.Attempt.PartialRoutes = routed.Partial
	outcome.Exhausted = routed.Exhausted
	if routed.Exhausted {
		conflicts = nil
	}
	outcome.Attempt.Conflicts = conflicts
	outcome.Attempt.Blockers = conflictRefs(conflicts, req)
	if routeErr != nil {
		return outcome, routeErr
	}
	if routed.Status != pcbrouting.Found {
		return outcome, nil
	}
	candidate := Candidate{
		BaseSemanticHash: board.SemanticHash,
		RequestHash:      hashRequest(req),
		Board:            projected,
		Moves:            cloneMoves(moves),
		Routes:           routed.Selected,
	}
	candidate.Reservations = reservations(projected, routed.Selected)
	// Plane demands are an independent contract: the two-point candidate stays
	// valid for its own scope, while met/unmet plane pads are reported
	// separately. An unmet plane pad is listed, never silently dropped.
	if len(req.Routing.PlaneDemands) > 0 {
		terminations, unmet, planeVias := buildPlaneTerminations(ctx, projected, req.Routing, routed.Selected)
		outcome.Attempt.PlaneDemands = len(req.Routing.PlaneDemands)
		outcome.Attempt.PlaneDemandsMet = len(terminations)
		outcome.Attempt.PlaneStitchVias = planeVias
		outcome.Attempt.PlaneUnmet = unmet
		candidate.PlaneTerminations = terminations
	}
	stitchRoutes := append([]pcbrouting.JointCandidate(nil), routed.Selected...)
	stitchRoutes = append(stitchRoutes, planeTerminationRoutes(candidate.PlaneTerminations)...)
	candidate.PlaneStitches = planeStitches(projected, stitchRoutes)
	candidate.Metrics = candidateMetrics(pcblayout.Candidate{Moves: moves, Metrics: layoutMetricsFromMoves(moves)}, routed.Selected)
	if err := Check(ctx, board, req, candidate); err != nil {
		outcome.Attempt.Status = Fail
		outcome.Attempt.Reason = "independent check: " + err.Error()
		return outcome, nil
	}
	outcome.Candidate = &candidate
	return outcome, nil
}

func cloneMoves(moves []pcblayout.Move) []pcblayout.Move {
	if moves == nil {
		return nil
	}
	out := make([]pcblayout.Move, len(moves))
	for i, m := range moves {
		m.Refs = append([]string(nil), m.Refs...)
		out[i] = m
	}
	return out
}

func layoutMetricsFromMoves(moves []pcblayout.Move) pcblayout.Metrics {
	var metrics pcblayout.Metrics
	for _, m := range moves {
		if math.Abs(m.DX) < 1e-7 && math.Abs(m.DY) < 1e-7 && math.Abs(m.RotationDelta) < 1e-7 {
			continue
		}
		metrics.MovedGroups++
		metrics.TotalDistance += math.Hypot(m.DX, m.DY)
		if math.Abs(m.RotationDelta) >= 1e-7 {
			metrics.Rotations++
		}
	}
	return metrics
}

func Check(ctx context.Context, board pcbmodel.Board, req Request, candidate Candidate) error {
	return checkWithSharedBases(ctx, board, req, candidate, nil)
}

// checkWithSharedBases runs the same independent candidate verification as
// Check. When sharedBases is non-nil its immutable board/demand geometry
// snapshots seed routeChecker; all route, via, reservation, plane and metric
// checks still recompute from the candidate and projected board.
func checkWithSharedBases(ctx context.Context, board pcbmodel.Board, req Request, candidate Candidate, sharedBases *laneDetailSharedBases) error {
	if err := req.Validate(board); err != nil {
		return err
	}
	if candidate.BaseSemanticHash != board.SemanticHash || candidate.RequestHash != hashRequest(req) {
		return fmt.Errorf("candidate provenance does not match the independent board/request")
	}
	projected, err := pcblayout.Project(board, req.Layout, candidate.Moves)
	if err != nil {
		return err
	}
	if !samePlacement(projected, candidate.Board) {
		return fmt.Errorf("candidate board is not the projection of its declared moves")
	}
	if findings := pcblayout.ChangedFindings(board, projected, req.Layout); len(findings) > 0 {
		return fmt.Errorf("candidate has affected layout finding %s", layoutFindingKey(findings[0]))
	}
	if err := checkExistingPadCopper(board, projected); err != nil {
		return err
	}
	jointReq, demandMap := jointRequest(req.Routing)
	checker := routeCheckerWithSharedBases(projected, req.Routing, demandMap, sharedBases)
	if err := pcbrouting.CheckJoint(ctx, jointReq, candidate.Routes, checker); err != nil {
		return err
	}
	// Old candidates without this optional derived view remain readable.
	if candidate.Reservations != nil && !reflect.DeepEqual(candidate.Reservations, reservations(projected, candidate.Routes)) {
		return fmt.Errorf("candidate reservations differ from independently checked routes/rules")
	}
	// Plane demands are a separate contract: one verified witness per declared
	// demand, no silent skips.
	if err := checkPlaneTerminations(ctx, projected, req, candidate); err != nil {
		return err
	}
	// Same-net plane contact is a board fact, not a candidate claim: any
	// recorded stitches must match an independent recomputation, including the
	// plane-termination vias.
	stitchRoutes := append([]pcbrouting.JointCandidate(nil), candidate.Routes...)
	stitchRoutes = append(stitchRoutes, planeTerminationRoutes(candidate.PlaneTerminations)...)
	if candidate.PlaneStitches != nil && !reflect.DeepEqual(candidate.PlaneStitches, planeStitches(projected, stitchRoutes)) {
		return fmt.Errorf("candidate plane stitches differ from independently checked plane copper")
	}
	expected := candidateMetrics(pcblayout.Candidate{Metrics: layoutMetricsFromMoves(candidate.Moves)}, candidate.Routes)
	if candidate.Metrics != expected {
		return fmt.Errorf("candidate metrics differ from measured moves/routes")
	}
	return nil
}

func solveRoutes(ctx context.Context, board pcbmodel.Board, req RoutingRequest) (pcbrouting.JointResult, []Conflict, error) {
	jointReq, demandMap := jointRequest(req)
	observed := map[string]Conflict{}
	observe := func(c Conflict) {
		key := fmt.Sprintf("%s:%d:%s:%s", c.DemandID, c.Layer, c.Kind, c.Object)
		if _, exists := observed[key]; !exists && len(observed) < 256 {
			observed[key] = c
		}
	}
	factory := func(ctx context.Context, generic pcbrouting.Demand, selected []pcbrouting.JointCandidate, remaining int) ([]pcbrouting.JointCandidate, int, string, error) {
		d := demandMap[generic.ID]
		return routeCandidates(ctx, board, req, d, selected, remaining, observe)
	}
	// Multilayer boards reserve a quarter of the budget for a bounded
	// rip-up-and-reroute pass: the DFS often exhausts its share while a small
	// local repair can finish the last few congested nets.
	jointBudget := req.MaxStates
	if len(board.Stackup.Copper) > 2 && jointBudget >= 4 {
		jointBudget = jointBudget * 3 / 4
	}
	jointReq.MaxStates = jointBudget
	result, err := pcbrouting.SolveJoint(ctx, jointReq, factory, routeChecker(board, req, demandMap))
	if err == nil && result.Status != pcbrouting.Found && len(result.Partial) > 0 {
		remaining := req.MaxStates - result.States
		if remaining > 0 && len(board.Stackup.Copper) > 2 && req.Negotiate {
			negotiated, used, ok, negotiateErr := negotiateRoutes(ctx, board, req, result.Partial, remaining, observe)
			result.States += used
			if negotiateErr != nil {
				err = negotiateErr
			} else if ok {
				result.Status = pcbrouting.Found
				result.Reason = ""
				result.Selected = negotiated
				result.Partial = nil
				result.Exhausted = false
			}
			remaining = req.MaxStates - result.States
		}
		if err == nil && result.Status != pcbrouting.Found && remaining > 0 {
			repaired, used, ok, repairErr := repairRoutes(ctx, board, req, result.Partial, remaining, observe)
			result.States += used
			if repairErr != nil {
				err = repairErr
			} else if ok {
				result.Status = pcbrouting.Found
				result.Reason = ""
				result.Selected = repaired
				result.Partial = nil
				result.Exhausted = false
			}
		}
	}
	keys := make([]string, 0, len(observed))
	for key := range observed {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	conflicts := make([]Conflict, 0, len(keys))
	for _, key := range keys {
		conflicts = append(conflicts, observed[key])
	}
	return result, conflicts, err
}

func jointRequest(req RoutingRequest) (pcbrouting.JointRequest, map[string]Demand) {
	joint := pcbrouting.JointRequest{MaxStates: req.MaxStates}
	byID := map[string]Demand{}
	for _, d := range req.Demands {
		joint.Demands = append(joint.Demands, pcbrouting.Demand{ID: d.ID, Net: d.Net})
		byID[d.ID] = d
	}
	return joint, byID
}

func candidateMetrics(layout pcblayout.Candidate, routes []pcbrouting.JointCandidate) Metrics {
	m := Metrics{MovedGroups: layout.Metrics.MovedGroups, TotalDistance: layout.Metrics.TotalDistance, Rotations: layout.Metrics.Rotations}
	for _, candidate := range routes {
		m.NewVias += len(candidate.Vias)
		for _, route := range candidate.Routes {
			length, bends := pcbrouting.Metrics(route.Points)
			m.RouteLength += length
			m.Bends += bends
		}
	}
	return m
}

func candidateLess(a, b Candidate) bool {
	if a.Metrics.MovedGroups != b.Metrics.MovedGroups {
		return a.Metrics.MovedGroups < b.Metrics.MovedGroups
	}
	if a.Metrics.TotalDistance != b.Metrics.TotalDistance {
		return a.Metrics.TotalDistance < b.Metrics.TotalDistance
	}
	if a.Metrics.Rotations != b.Metrics.Rotations {
		return a.Metrics.Rotations < b.Metrics.Rotations
	}
	if a.Metrics.NewVias != b.Metrics.NewVias {
		return a.Metrics.NewVias < b.Metrics.NewVias
	}
	if a.Metrics.RouteLength != b.Metrics.RouteLength {
		return a.Metrics.RouteLength < b.Metrics.RouteLength
	}
	if a.Metrics.Bends != b.Metrics.Bends {
		return a.Metrics.Bends < b.Metrics.Bends
	}
	return a.ID < b.ID
}

func hashRequest(req Request) string {
	raw, _ := json.Marshal(req)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func movesFeedbackRefs(moves []pcblayout.Move, feedback map[string]bool) int {
	n := 0
	for _, move := range moves {
		if feedback[move.Group] || moveTouchesRefs(move, feedback) {
			n++
		}
	}
	return n
}

func moveTouchesRefs(move pcblayout.Move, feedback map[string]bool) bool {
	for _, ref := range move.Refs {
		if feedback[ref] {
			return true
		}
	}
	return false
}

func samePlacement(a, b pcbmodel.Board) bool {
	return reflect.DeepEqual(a, b)
}

func layoutFindingKey(f pcblayout.Finding) string { return f.Type + ":" + strings.Join(f.Objects, ":") }
func pointDistance(a, b pcbmodel.Point) float64 {
	dx, dy := a[0]-b[0], a[1]-b[1]
	return math.Sqrt(dx*dx + dy*dy)
}
