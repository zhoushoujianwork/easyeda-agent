package pcbrouting

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Demand identifies one independently declared connection. Electrical and
// layer-specific fields stay in the host adapter; ID and Net are sufficient for
// the deterministic joint-search kernel.
type Demand struct {
	ID  string `json:"id"`
	Net string `json:"net"`
}

type LayerRoute struct {
	ID     string  `json:"id"`
	Net    string  `json:"net"`
	Layer  int     `json:"layer"`
	Width  float64 `json:"width"`
	Points []Point `json:"points"`
}

type RouteVia struct {
	ID       string  `json:"id"`
	Net      string  `json:"net"`
	At       Point   `json:"at"`
	Diameter float64 `json:"diameter"`
	Drill    float64 `json:"drill"`
	From     int     `json:"fromLayer"`
	To       int     `json:"toLayer"`
}

type JointCandidate struct {
	DemandID string       `json:"demandId"`
	Routes   []LayerRoute `json:"routes"`
	Vias     []RouteVia   `json:"vias,omitempty"`
}

// CandidateFactory must enumerate candidates against the complete set of
// already selected routes. It reports the number of internal states consumed;
// the joint solver accounts them against the shared budget. A nil candidate
// list means this state cannot satisfy the demand, not that the physical board
// is globally unroutable.
// Reasons "state-budget" and "grid-limit" mark incomplete candidate generation;
// callers must not interpret such a branch as geometric obstruction evidence.
type CandidateFactory func(ctx context.Context, demand Demand, selected []JointCandidate, remainingStates int) (candidates []JointCandidate, states int, reason string, err error)

// CandidateChecker independently validates one candidate against the selected
// routes. It must not trust metrics stored in the candidate.
type CandidateChecker func(ctx context.Context, demand Demand, candidate JointCandidate, selected []JointCandidate) error

type JointRequest struct {
	Demands   []Demand `json:"demands"`
	MaxStates int      `json:"maxStates"`
}

type JointResult struct {
	Status    string           `json:"status"`
	Reason    string           `json:"reason,omitempty"`
	Selected  []JointCandidate `json:"selected,omitempty"`
	Partial   []JointCandidate `json:"partial,omitempty"`
	States    int              `json:"states"`
	Exhausted bool             `json:"exhausted,omitempty"`
	// Limited records that one branch hit its local candidate-search cap, so
	// the overall absence of a solution is not evidence of infeasibility.
	Limited bool `json:"limited,omitempty"`
	// WarmStart records that a single ordered pass found the solution before
	// MRV backtracking was needed.
	WarmStart bool `json:"warmStart,omitempty"`
	// Restarts records how many alternative order passes ran after the
	// declared order failed.
	Restarts int `json:"restarts,omitempty"`
}

func (r JointRequest) Validate() error {
	if len(r.Demands) == 0 || len(r.Demands) > 1024 || r.MaxStates < 1 || r.MaxStates > MaxSearchStates {
		return fmt.Errorf("joint routing requires 1..1024 demands and 1 <= maxStates <= %d", MaxSearchStates)
	}
	seen := map[string]bool{}
	for _, d := range r.Demands {
		if strings.TrimSpace(d.ID) == "" || strings.TrimSpace(d.Net) == "" || seen[d.ID] {
			return fmt.Errorf("joint routing has empty/duplicate demand or net")
		}
		seen[d.ID] = true
	}
	return nil
}

// greedyJointPass routes every demand once in the given order, taking the first
// candidate the checker accepts against the routes already chosen. It returns
// found=false without an error when the pass cannot complete, naming the demand
// that failed, and leaves the consumed states accounted so later passes and MRV
// backtracking continue on what is left. Each demand counts one node state plus
// its factory usage, matching the backtracking kernel's accounting.
func greedyJointPass(ctx context.Context, req JointRequest, order []Demand, factory CandidateFactory, checker CandidateChecker, result *JointResult) ([]JointCandidate, bool, string, error) {
	var selected []JointCandidate
	for _, demand := range order {
		if err := ctx.Err(); err != nil {
			return nil, false, demand.ID, err
		}
		if result.States >= req.MaxStates {
			result.Exhausted = true
			return nil, false, demand.ID, nil
		}
		result.States++
		remaining := req.MaxStates - result.States
		if remaining <= 0 {
			result.Exhausted = true
			return nil, false, demand.ID, nil
		}
		candidates, used, _, err := factory(ctx, demand, cloneJointCandidates(selected), remaining)
		if used < 0 || used > remaining {
			return nil, false, demand.ID, fmt.Errorf("candidate factory reported invalid state usage for %s", demand.ID)
		}
		result.States += used
		if err != nil {
			return nil, false, demand.ID, err
		}
		if err := ctx.Err(); err != nil {
			return nil, false, demand.ID, err
		}
		chosen := false
		for _, candidate := range candidates {
			if candidate.DemandID != demand.ID {
				return nil, false, demand.ID, fmt.Errorf("candidate demand %s does not match %s", candidate.DemandID, demand.ID)
			}
			if checker(ctx, demand, candidate, selected) == nil {
				selected = append(selected, candidate)
				chosen = true
				break
			}
		}
		if err := ctx.Err(); err != nil {
			return nil, false, demand.ID, err
		}
		if !chosen {
			if len(selected) > len(result.Partial) {
				result.Partial = cloneJointCandidates(selected)
			}
			return nil, false, demand.ID, nil
		}
	}
	return selected, true, "", nil
}

// jointOrderRestarts returns the deterministic order restarts tried after the
// declared-order pass fails: the failing demand first (its predecessor is the
// prime suspect for blocking it) and the reversed declaration order. Both are
// cheap to describe and were measured to complete real boards that the declared
// order blocks. Duplicate orders are skipped.
func jointOrderRestarts(demands []Demand, failed string) [][]Demand {
	var out [][]Demand
	same := func(a, b []Demand) bool {
		if len(a) != len(b) {
			return false
		}
		for i := range a {
			if a[i].ID != b[i].ID {
				return false
			}
		}
		return true
	}
	seen := [][]Demand{demands}
	add := func(order []Demand) {
		for _, existing := range seen {
			if same(existing, order) {
				return
			}
		}
		seen = append(seen, order)
		out = append(out, order)
	}
	if failed != "" {
		front := make([]Demand, 0, len(demands))
		for _, demand := range demands {
			if demand.ID == failed {
				front = append(front, demand)
			}
		}
		for _, demand := range demands {
			if demand.ID != failed {
				front = append(front, demand)
			}
		}
		add(front)
	}
	reversed := make([]Demand, len(demands))
	for i, demand := range demands {
		reversed[len(demands)-1-i] = demand
	}
	add(reversed)
	return out
}

// SolveJoint tries a declared-order single pass and two deterministic order
// restarts, then bounded MRV backtracking. A path selected for an earlier
// demand is visible to every later CandidateFactory call, so all returned paths
// coexist in one board state. The single passes are a cheap fast path: real
// boards can be completed by routing the demands in one fixed order, while MRV
// ordering commits the search to a demand that then blocks the rest (measured in
// the PCB corpus). When every pass fails, MRV backtracking continues with the
// remaining budget: it tries the current demand's alternative candidates, then
// other MRV-ordered demands. Earlier routes are thereby recomputed against a
// different selected set, within the same budget. This does not enumerate all
// geometric paths.
func SolveJoint(ctx context.Context, req JointRequest, factory CandidateFactory, checker CandidateChecker) (JointResult, error) {
	result := JointResult{Status: Incomplete}
	if err := req.Validate(); err != nil {
		result.Reason = "invalid-request"
		return result, err
	}
	if ctx == nil || factory == nil || checker == nil {
		result.Reason = "invalid-request"
		return result, fmt.Errorf("joint routing requires context, candidate factory and checker")
	}
	selected, found, failed, err := greedyJointPass(ctx, req, req.Demands, factory, checker, &result)
	if err != nil {
		result.Reason = "canceled-or-error"
		return result, err
	}
	if !found && !result.Exhausted && ctx.Err() == nil {
		for _, order := range jointOrderRestarts(req.Demands, failed) {
			result.Restarts++
			selected, found, failed, err = greedyJointPass(ctx, req, order, factory, checker, &result)
			if err != nil {
				result.Reason = "canceled-or-error"
				return result, err
			}
			if found || result.Exhausted {
				break
			}
		}
	}
	if found {
		result.Status, result.Reason, result.Selected = Found, "", selected
		result.Partial = nil
		result.WarmStart = true
		sort.Slice(result.Selected, func(i, j int) bool { return result.Selected[i].DemandID < result.Selected[j].DemandID })
		return result, nil
	}
	if result.Exhausted {
		if result.Reason != "grid-limit" && result.Reason != "state-budget" {
			result.Reason = "joint-state-budget"
		}
		return result, nil
	}
	visited := map[string]bool{}
	var solution []JointCandidate
	var order []string
	demandByID := make(map[string]Demand, len(req.Demands))
	for _, demand := range req.Demands {
		demandByID[demand.ID] = demand
	}
	var search func([]JointCandidate, map[string]bool) (bool, error)
	search = func(selected []JointCandidate, done map[string]bool) (bool, error) {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if result.States >= req.MaxStates {
			result.Exhausted = true
			return false, nil
		}
		result.States++
		if len(selected) > len(result.Partial) {
			result.Partial = cloneJointCandidates(selected)
		}
		if len(done) == len(req.Demands) {
			solution = cloneJointCandidates(selected)
			return true, nil
		}
		key := jointStateKey(selected)
		if visited[key] {
			return false, nil
		}
		visited[key] = true
		// expand evaluates one demand against this node's selected set. The
		// returned candidates are valid for this node; callers must not reuse
		// them after adding another route.
		expand := func(demand Demand) ([]JointCandidate, bool, error) {
			remaining := req.MaxStates - result.States
			if remaining <= 0 {
				result.Exhausted = true
				return nil, false, nil
			}
			candidates, used, reason, err := factory(ctx, demand, cloneJointCandidates(selected), remaining)
			if used < 0 || used > remaining {
				return nil, false, fmt.Errorf("candidate factory reported invalid state usage for %s", demand.ID)
			}
			// Account the factory's work before propagating cancellation so a
			// timed-out run still reports the states it actually consumed.
			result.States += used
			if err != nil {
				return nil, false, err
			}
			if err := ctx.Err(); err != nil {
				return nil, false, err
			}
			if reason == "grid-limit" {
				// The routing grid itself cannot represent a legal route;
				// this is a resource limit, not failure evidence.
				result.Exhausted = true
				result.Reason = reason
			} else if reason == "state-budget" {
				if result.States >= req.MaxStates {
					result.Exhausted = true
					result.Reason = reason
				} else {
					// The candidate factory stopped one branch at its local
					// cap. Other branches may still produce a solution, but a
					// final "no candidate" answer stays incomplete.
					result.Limited = true
				}
			}
			if result.States >= req.MaxStates && len(candidates) == 0 {
				result.Exhausted = true
				return nil, false, nil
			}
			valid := candidates[:0]
			for _, candidate := range candidates {
				if candidate.DemandID != demand.ID {
					return nil, false, fmt.Errorf("candidate demand %s does not match %s", candidate.DemandID, demand.ID)
				}
				if checker(ctx, demand, candidate, selected) == nil {
					valid = append(valid, candidate)
				}
			}
			candidates = valid
			if err := ctx.Err(); err != nil {
				return nil, false, err
			}
			if len(candidates) == 0 {
				if reason != "state-budget" && reason != "grid-limit" {
					result.Reason = reason
				}
				return nil, false, nil
			}
			return candidates, true, nil
		}
		type nextDemand struct {
			demand     Demand
			candidates []JointCandidate
		}
		if len(order) == 0 {
			// The root evaluates every demand once to establish the MRV order.
			// That order is then fixed for deeper nodes.
			var choices []nextDemand
			for _, demand := range req.Demands {
				if done[demand.ID] {
					continue
				}
				candidates, ok, err := expand(demand)
				if err != nil || !ok {
					return false, err
				}
				choices = append(choices, nextDemand{demand: demand, candidates: cloneJointCandidates(candidates)})
			}
			sort.SliceStable(choices, func(i, j int) bool {
				if len(choices[i].candidates) != len(choices[j].candidates) {
					return len(choices[i].candidates) < len(choices[j].candidates)
				}
				return choices[i].demand.ID < choices[j].demand.ID
			})
			for _, next := range choices {
				order = append(order, next.demand.ID)
			}
			for _, next := range choices {
				for _, candidate := range next.candidates {
					done[next.demand.ID] = true
					ok, err := search(append(selected, candidate), done)
					delete(done, next.demand.ID)
					if err != nil || ok {
						return ok, err
					}
					if result.Exhausted {
						return false, nil
					}
				}
			}
			return false, nil
		}
		// Deeper nodes expand only one demand at a time in the fixed order.
		// A node therefore costs one factory pass in the common case instead
		// of one pass per undecided demand. If a demand's candidates all fail,
		// the next demand in the same order is tried as an alternative branch.
		for _, id := range order {
			if done[id] {
				continue
			}
			candidates, ok, err := expand(demandByID[id])
			if err != nil || !ok {
				return false, err
			}
			for _, candidate := range candidates {
				done[id] = true
				ok, err := search(append(selected, candidate), done)
				delete(done, id)
				if err != nil || ok {
					return ok, err
				}
				if result.Exhausted {
					return false, nil
				}
			}
		}
		return false, nil
	}
	ok, err := search(nil, map[string]bool{})
	if err != nil {
		result.Reason = "canceled-or-error"
		return result, err
	}
	if !ok {
		if result.Exhausted {
			if result.Reason != "grid-limit" && result.Reason != "state-budget" {
				result.Reason = "joint-state-budget"
			}
		} else if result.Reason != "" {
			// Keep the concrete per-demand reason (for example a deterministic
			// zero-candidate "no route for demand ..."). Another branch may have
			// hit its local cap, so Limited stays true, but that must not hide
			// the specific obstruction the factory observed.
		} else if result.Limited {
			result.Reason = "candidate-search-limited"
		} else {
			result.Reason = "no-joint-candidate-within-bounds"
		}
		return result, nil
	}
	result.Status, result.Reason, result.Selected = Found, "", solution
	result.Partial = nil
	sort.Slice(result.Selected, func(i, j int) bool { return result.Selected[i].DemandID < result.Selected[j].DemandID })
	return result, nil
}

// CheckJoint independently replays a complete solution without invoking the
// candidate factory or search. This prevents a solver report from serving as
// its own authority.
func CheckJoint(ctx context.Context, req JointRequest, selected []JointCandidate, checker CandidateChecker) error {
	if err := req.Validate(); err != nil {
		return err
	}
	if ctx == nil || checker == nil {
		return fmt.Errorf("joint check requires context and checker")
	}
	byID := map[string]JointCandidate{}
	if len(selected) != len(req.Demands) {
		return fmt.Errorf("candidate set must exactly match declared demands")
	}
	for _, candidate := range selected {
		if _, duplicate := byID[candidate.DemandID]; duplicate {
			return fmt.Errorf("duplicate candidate for demand %s", candidate.DemandID)
		}
		byID[candidate.DemandID] = candidate
	}
	var accepted []JointCandidate
	for _, demand := range req.Demands {
		candidate, ok := byID[demand.ID]
		if !ok {
			return fmt.Errorf("missing candidate for demand %s", demand.ID)
		}
		if candidate.DemandID != demand.ID {
			return fmt.Errorf("candidate identity mismatch for demand %s", demand.ID)
		}
		if err := checker(ctx, demand, candidate, accepted); err != nil {
			return fmt.Errorf("demand %s: %w", demand.ID, err)
		}
		accepted = append(accepted, candidate)
	}
	return nil
}

func cloneJointCandidates(in []JointCandidate) []JointCandidate {
	out := make([]JointCandidate, len(in))
	for i, candidate := range in {
		out[i] = candidate
		out[i].Routes = append([]LayerRoute(nil), candidate.Routes...)
		for j := range out[i].Routes {
			out[i].Routes[j].Points = append([]Point(nil), candidate.Routes[j].Points...)
		}
		out[i].Vias = append([]RouteVia(nil), candidate.Vias...)
	}
	return out
}

func jointStateKey(selected []JointCandidate) string {
	parts := make([]string, 0, len(selected))
	for _, candidate := range selected {
		raw, _ := json.Marshal(candidate)
		parts = append(parts, string(raw))
	}
	sort.Strings(parts)
	return strings.Join(parts, "|")
}
