package pcbsolve_test

// This file is a deliberately small, independent exact reference for the
// production joint layout/routing solver. It must not call pcbsolve.Solve,
// pcbsolve.Check, pcblayout.Generate/Check/Project or pcbrouting.Solve/Check.
// The finite model declares a handful of legal group poses and hand-authored
// paths. Only complete enumeration may be reported as optimal or infeasible;
// exhausting the declared leaf budget is reported as unknown.
//
// Declared boundaries: two signal copper layers, no regions or plane layers,
// no group-owned tracks/vias/regions (a group only moves components), and vias
// only as a top<->bottom through span. Anything else is rejected instead of
// guessed.

import (
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcblayout"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbmodel"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbsolve"
)

const (
	oracleOptimal    = "optimal"
	oracleInfeasible = "infeasible"
	oracleUnknown    = "unknown"
)

type oraclePose struct {
	Group    string
	DX       float64
	DY       float64
	Rotation float64
}

type oracleGroup struct {
	ID        string
	Refs      []string
	AnchorRef string
	Poses     []oraclePose
}

type oracleSegment struct {
	Layer  int
	Points []pcbmodel.Point
}

type oracleVia struct {
	At       pcbmodel.Point
	From     int
	To       int
	Diameter float64
	Drill    float64
}

type oraclePath struct {
	ID       string
	Segments []oracleSegment
	Vias     []oracleVia
}

type oracleDemand struct {
	ID      string
	Net     string
	From    string
	To      string
	Width   float64
	Layers  []int
	MaxVias int
	Paths   []oraclePath
}

type oracleModel struct {
	Board   pcbmodel.Board
	Groups  []oracleGroup
	Demands []oracleDemand
	MinGap  float64
	// Budget bounds complete pose/path combinations. Zero uses a small default.
	Budget int
}

type oracleMetrics struct {
	MovedGroups   int
	TotalDistance float64
	Rotations     int
	NewVias       int
	RouteLength   float64
	Bends         int
}

type oracleAssignment struct {
	Poses   map[string]oraclePose
	Paths   map[string]oraclePath
	Metrics oracleMetrics
}

type oracleResult struct {
	Status  string
	Best    *oracleAssignment
	Leaves  int
	Visited int
	Budget  int
	Stopped bool
}

type oracleSelectedPath struct {
	Demand oracleDemand
	Path   oraclePath
}

func oracleDefaultBudget() int { return 20000 }

// oracleEnumerate exhaustively enumerates the declared finite model. It never
// calls the production solver or its geometry helpers.
func oracleEnumerate(model oracleModel) (oracleResult, error) {
	budget := model.Budget
	if budget <= 0 {
		budget = oracleDefaultBudget()
	}
	result := oracleResult{Status: oracleUnknown, Budget: budget}
	if len(model.Groups) < 2 || len(model.Groups) > 4 {
		return result, fmt.Errorf("finite oracle case must declare 2..4 move groups")
	}
	if len(model.Demands) == 0 {
		return result, fmt.Errorf("finite oracle case requires at least one demand")
	}
	for _, group := range model.Groups {
		if len(group.Poses) == 0 {
			return result, fmt.Errorf("group %s has no finite poses", group.ID)
		}
		hasBase := false
		for _, pose := range group.Poses {
			if pose.Group != group.ID {
				return result, fmt.Errorf("pose group %q does not match %s", pose.Group, group.ID)
			}
			if !oracleQuarterTurn(pose.Rotation) {
				return result, fmt.Errorf("group %s pose rotation %.3f is not a quarter turn", group.ID, pose.Rotation)
			}
			hasBase = hasBase || (math.Abs(pose.DX) < 1e-9 && math.Abs(pose.DY) < 1e-9 && math.Abs(pose.Rotation) < 1e-9)
		}
		if !hasBase {
			return result, fmt.Errorf("group %s poses must include the original placement", group.ID)
		}
		for _, ref := range group.Refs {
			if _, ok := model.Board.Component(ref); !ok {
				return result, fmt.Errorf("group %s member %s is missing from the board", group.ID, ref)
			}
		}
	}
	for _, demand := range model.Demands {
		if len(demand.Paths) == 0 {
			return result, fmt.Errorf("demand %s has no finite path set", demand.ID)
		}
		if len(demand.Layers) == 0 {
			return result, fmt.Errorf("demand %s declares no copper layers", demand.ID)
		}
		allowed := map[int]bool{}
		for _, layer := range demand.Layers {
			if stackLayer, ok := model.Board.Stackup.Layer(layer); !ok || stackLayer.Role != "signal" {
				return result, fmt.Errorf("demand %s allows missing or non-signal layer %d", demand.ID, layer)
			}
			allowed[layer] = true
		}
		for _, path := range demand.Paths {
			for _, segment := range path.Segments {
				if !allowed[segment.Layer] {
					return result, fmt.Errorf("demand %s path %s uses undeclared layer %d", demand.ID, path.ID, segment.Layer)
				}
			}
			for _, via := range path.Vias {
				if !allowed[via.From] || !allowed[via.To] {
					return result, fmt.Errorf("demand %s path %s vias outside declared layers", demand.ID, path.ID)
				}
			}
		}
	}
	if len(model.Board.Stackup.Copper) != 2 {
		return result, fmt.Errorf("finite oracle model supports exactly two copper layers")
	}
	for _, layer := range model.Board.Stackup.Copper {
		if layer.Role != "signal" {
			return result, fmt.Errorf("finite oracle model does not support non-signal layer %d", layer.ID)
		}
	}
	if len(model.Board.Regions) > 0 {
		return result, fmt.Errorf("finite oracle model does not support copper or rule regions")
	}

	poseChoices := make([][]oraclePose, len(model.Groups))
	for i, group := range model.Groups {
		poseChoices[i] = group.Poses
	}

	var best *oracleAssignment
	var visitPoses func(int, map[string]oraclePose)
	var visitPaths func(pcbmodel.Board, map[string]oraclePose, int, []oracleSelectedPath)
	visitPoses = func(index int, poses map[string]oraclePose) {
		if result.Stopped {
			return
		}
		if index == len(model.Groups) {
			projected, err := oracleProject(model.Board, model.Groups, poses)
			if err != nil {
				return
			}
			if err := oracleMechanicalCheck(model.Board, projected, model.MinGap); err != nil {
				return
			}
			visitPaths(projected, poses, 0, nil)
			return
		}
		group := model.Groups[index]
		for _, pose := range poseChoices[index] {
			poses[group.ID] = pose
			visitPoses(index+1, poses)
			delete(poses, group.ID)
			if result.Stopped {
				return
			}
		}
	}
	visitPaths = func(projected pcbmodel.Board, poses map[string]oraclePose, demandIndex int, selected []oracleSelectedPath) {
		if result.Stopped {
			return
		}
		result.Visited++
		if result.Visited > budget {
			result.Stopped = true
			return
		}
		if demandIndex == len(model.Demands) {
			result.Leaves++
			assignment := &oracleAssignment{Poses: cloneOraclePoses(poses), Paths: map[string]oraclePath{}}
			for _, selectedPath := range selected {
				assignment.Paths[selectedPath.Demand.ID] = selectedPath.Path
			}
			assignment.Metrics = oracleMeasure(assignment, model.Demands)
			if best == nil || oracleMetricsLess(assignment.Metrics, best.Metrics) {
				best = assignment
			}
			return
		}
		demand := model.Demands[demandIndex]
		for _, path := range demand.Paths {
			if err := oracleCheckPath(projected, demand, path, selected); err != nil {
				continue
			}
			next := append(append([]oracleSelectedPath(nil), selected...), oracleSelectedPath{Demand: demand, Path: path})
			visitPaths(projected, poses, demandIndex+1, next)
			if result.Stopped {
				return
			}
		}
	}
	visitPoses(0, map[string]oraclePose{})
	if result.Stopped {
		result.Status = oracleUnknown
		result.Best = nil
		return result, nil
	}
	if best == nil {
		result.Status = oracleInfeasible
		return result, nil
	}
	result.Status = oracleOptimal
	result.Best = best
	return result, nil
}

func cloneOraclePoses(in map[string]oraclePose) map[string]oraclePose {
	out := make(map[string]oraclePose, len(in))
	for key, value := range in {
		out[key] = value
	}
	return out
}

func oracleQuarterTurn(angle float64) bool {
	normalized := math.Mod(angle, 360)
	if normalized < 0 {
		normalized += 360
	}
	for _, allowed := range []float64{0, 90, 180, 270, 360} {
		if math.Abs(normalized-allowed) < 1e-7 {
			return true
		}
	}
	return false
}

func oracleProject(base pcbmodel.Board, groups []oracleGroup, poses map[string]oraclePose) (pcbmodel.Board, error) {
	out := base
	out.Components = append([]pcbmodel.Component(nil), base.Components...)
	owned := map[string]bool{}
	for _, group := range groups {
		pose, ok := poses[group.ID]
		if !ok {
			return pcbmodel.Board{}, fmt.Errorf("missing pose for group %s", group.ID)
		}
		anchor, ok := base.Component(group.AnchorRef)
		if !ok {
			return pcbmodel.Board{}, fmt.Errorf("group %s anchor %s is missing", group.ID, group.AnchorRef)
		}
		for _, ref := range group.Refs {
			if owned[ref] {
				return pcbmodel.Board{}, fmt.Errorf("component %s belongs to more than one group", ref)
			}
			owned[ref] = true
			for i := range out.Components {
				if out.Components[i].Ref != ref {
					continue
				}
				out.Components[i] = oracleTransformComponent(out.Components[i], anchor.Anchor, pose)
			}
		}
	}
	return out, nil
}

func oracleTransformComponent(c pcbmodel.Component, pivot pcbmodel.Point, pose oraclePose) pcbmodel.Component {
	out := c
	out.Anchor = oracleTransformPoint(c.Anchor, pivot, pose)
	out.Rotation = oracleNormalizeAngle(c.Rotation + pose.Rotation)
	out.BBox = oracleTransformBBox(c.BBox, pivot, pose)
	out.Pads = append([]pcbmodel.Pad(nil), c.Pads...)
	for i := range out.Pads {
		out.Pads[i].Center = oracleTransformPoint(c.Pads[i].Center, pivot, pose)
		out.Pads[i].Rotation = oracleNormalizeAngle(c.Pads[i].Rotation + pose.Rotation)
	}
	return out
}

func oracleTransformPoint(p, pivot pcbmodel.Point, pose oraclePose) pcbmodel.Point {
	angle := pose.Rotation * math.Pi / 180
	cos, sin := math.Cos(angle), math.Sin(angle)
	x, y := p[0]-pivot[0], p[1]-pivot[1]
	return pcbmodel.Point{
		pivot[0] + pose.DX + x*cos - y*sin,
		pivot[1] + pose.DY + x*sin + y*cos,
	}
}

func oracleTransformBBox(b pcbmodel.BBox, pivot pcbmodel.Point, pose oraclePose) pcbmodel.BBox {
	corners := []pcbmodel.Point{{b.MinX, b.MinY}, {b.MinX, b.MaxY}, {b.MaxX, b.MinY}, {b.MaxX, b.MaxY}}
	out := pcbmodel.BBox{MinX: math.Inf(1), MinY: math.Inf(1), MaxX: math.Inf(-1), MaxY: math.Inf(-1)}
	for _, corner := range corners {
		p := oracleTransformPoint(corner, pivot, pose)
		out.MinX = math.Min(out.MinX, p[0])
		out.MaxX = math.Max(out.MaxX, p[0])
		out.MinY = math.Min(out.MinY, p[1])
		out.MaxY = math.Max(out.MaxY, p[1])
	}
	return out
}

func oracleNormalizeAngle(angle float64) float64 {
	angle = math.Mod(angle, 360)
	if angle < 0 {
		angle += 360
	}
	if math.Abs(angle-360) < 1e-7 {
		return 0
	}
	return angle
}

func oracleMechanicalCheck(base, board pcbmodel.Board, minGap float64) error {
	for _, component := range board.Components {
		if !oracleOutlineContainsBBox(board.Outline, component.BBox) {
			return fmt.Errorf("component %s is off-board", component.Ref)
		}
	}
	for i, a := range board.Components {
		for _, b := range board.Components[i+1:] {
			if a.Side != b.Side {
				continue
			}
			if oracleBBoxOverlap(a.BBox, b.BBox) {
				return fmt.Errorf("components %s and %s overlap", a.Ref, b.Ref)
			}
			if oracleBBoxGap(a.BBox, b.BBox) < minGap-1e-7 {
				return fmt.Errorf("components %s and %s violate minGap", a.Ref, b.Ref)
			}
		}
	}
	for _, component := range board.Components {
		original, ok := base.Component(component.Ref)
		if !ok {
			return fmt.Errorf("component %s is missing from the base board", component.Ref)
		}
		if len(original.Pads) != len(component.Pads) {
			return fmt.Errorf("component %s pad count changed", component.Ref)
		}
		for index, pad := range component.Pads {
			// Pads that did not move are pre-existing copper; the solver only
			// owns clearance changes caused by a move.
			if reflect.DeepEqual(original.Pads[index], pad) {
				continue
			}
			if err := oraclePadCopperCheck(board, component.Ref, pad); err != nil {
				return err
			}
		}
	}
	return nil
}

// oraclePadCopperCheck rejects a pad that is too close to fixed copper on
// another net. Same-net contact is allowed because it is intentional copper.
func oraclePadCopperCheck(board pcbmodel.Board, ref string, pad pcbmodel.Pad) error {
	for _, track := range board.Tracks {
		if track.Net == pad.Net || !oraclePadOnLayer(pad, track.Layer) {
			continue
		}
		required := track.Width/2 + board.Rules.Clearance
		for i := 1; i < len(track.Points); i++ {
			if oraclePadSegmentDistance(pad, track.Points[i-1], track.Points[i]) < required-1e-7 {
				return fmt.Errorf("moved pad/copper clearance fails %s.%s -> track %s", ref, pad.Number, track.ID)
			}
		}
	}
	for _, via := range board.Vias {
		if via.Net == pad.Net {
			continue
		}
		layers, err := oracleBoardViaLayers(board, via.From, via.To)
		if err != nil {
			return err
		}
		if pad.Layer != pcbmodel.LayerMulti && !slices.Contains(layers, pad.Layer) {
			continue
		}
		if oraclePadPointDistance(pad, via.At) < via.Diameter/2+board.Rules.Clearance-1e-7 {
			return fmt.Errorf("moved pad/copper clearance fails %s.%s -> via %s", ref, pad.Number, via.ID)
		}
	}
	return nil
}

func oracleBBoxOverlap(a, b pcbmodel.BBox) bool {
	return a.MinX < b.MaxX && b.MinX < a.MaxX && a.MinY < b.MaxY && b.MinY < a.MaxY
}

func oracleBBoxGap(a, b pcbmodel.BBox) float64 {
	dx := math.Max(math.Max(a.MinX-b.MaxX, b.MinX-a.MaxX), 0)
	dy := math.Max(math.Max(a.MinY-b.MaxY, b.MinY-a.MaxY), 0)
	return math.Hypot(dx, dy)
}

func oracleMeasure(assignment *oracleAssignment, demands []oracleDemand) oracleMetrics {
	var metrics oracleMetrics
	for _, pose := range assignment.Poses {
		if math.Abs(pose.DX) < 1e-7 && math.Abs(pose.DY) < 1e-7 && math.Abs(pose.Rotation) < 1e-7 {
			continue
		}
		metrics.MovedGroups++
		metrics.TotalDistance += math.Hypot(pose.DX, pose.DY)
		if math.Abs(pose.Rotation) > 1e-7 {
			metrics.Rotations++
		}
	}
	for _, demand := range demands {
		path, ok := assignment.Paths[demand.ID]
		if !ok {
			continue
		}
		metrics.NewVias += len(path.Vias)
		for _, segment := range path.Segments {
			length, bends := oraclePathMetrics(segment.Points)
			metrics.RouteLength += length
			metrics.Bends += bends
		}
	}
	return metrics
}

func oracleMetricsLess(a, b oracleMetrics) bool {
	if a.MovedGroups != b.MovedGroups {
		return a.MovedGroups < b.MovedGroups
	}
	if math.Abs(a.TotalDistance-b.TotalDistance) > 1e-7 {
		return a.TotalDistance < b.TotalDistance
	}
	if a.Rotations != b.Rotations {
		return a.Rotations < b.Rotations
	}
	if a.NewVias != b.NewVias {
		return a.NewVias < b.NewVias
	}
	if math.Abs(a.RouteLength-b.RouteLength) > 1e-7 {
		return a.RouteLength < b.RouteLength
	}
	return a.Bends < b.Bends
}

func oracleMetricsCompare(a, b oracleMetrics) int {
	if oracleMetricsLess(a, b) {
		return -1
	}
	if oracleMetricsLess(b, a) {
		return 1
	}
	return 0
}

func oracleMetricsEqual(a, b oracleMetrics) bool {
	return a.MovedGroups == b.MovedGroups &&
		math.Abs(a.TotalDistance-b.TotalDistance) <= 1e-6 &&
		a.Rotations == b.Rotations &&
		a.NewVias == b.NewVias &&
		math.Abs(a.RouteLength-b.RouteLength) <= 1e-6 &&
		a.Bends == b.Bends
}

func oraclePathMetrics(points []pcbmodel.Point) (float64, int) {
	compressed := oracleCompress(points)
	var length float64
	for i := 1; i < len(compressed); i++ {
		length += oraclePointDistance(compressed[i-1], compressed[i])
	}
	return length, max(0, len(compressed)-2)
}

func oracleCompress(points []pcbmodel.Point) []pcbmodel.Point {
	var out []pcbmodel.Point
	for _, point := range points {
		if len(out) > 0 && oraclePointDistance(point, out[len(out)-1]) < 1e-9 {
			continue
		}
		for len(out) >= 2 {
			a, b := out[len(out)-2], out[len(out)-1]
			ux, uy := b[0]-a[0], b[1]-a[1]
			vx, vy := point[0]-b[0], point[1]-b[1]
			if math.Abs(ux*vy-uy*vx) > 1e-9 || ux*vx+uy*vy <= 0 {
				break
			}
			out = out[:len(out)-1]
		}
		out = append(out, point)
	}
	return out
}

func oracleCheckPath(board pcbmodel.Board, demand oracleDemand, path oraclePath, selected []oracleSelectedPath) error {
	if len(path.Segments) == 0 {
		return fmt.Errorf("path %s has no segments", path.ID)
	}
	if len(path.Vias) > demand.MaxVias {
		return fmt.Errorf("path %s uses %d vias above maxVias=%d", path.ID, len(path.Vias), demand.MaxVias)
	}
	from, _, okFrom := board.Pad(demand.From)
	to, _, okTo := board.Pad(demand.To)
	if !okFrom || !okTo || from.Net != demand.Net || to.Net != demand.Net {
		return fmt.Errorf("demand %s endpoints are missing or on another net", demand.ID)
	}
	allowed := map[int]bool{}
	for _, layer := range demand.Layers {
		stackLayer, ok := board.Stackup.Layer(layer)
		if !ok || stackLayer.Role != "signal" {
			return fmt.Errorf("demand %s allows missing or non-signal layer %d", demand.ID, layer)
		}
		allowed[layer] = true
	}
	first := path.Segments[0]
	last := path.Segments[len(path.Segments)-1]
	if len(first.Points) < 2 || len(last.Points) < 2 {
		return fmt.Errorf("path %s has a degenerate endpoint segment", path.ID)
	}
	if oraclePointDistance(first.Points[0], from.Center) > 1e-7 || oraclePointDistance(last.Points[len(last.Points)-1], to.Center) > 1e-7 {
		return fmt.Errorf("path %s endpoints differ from measured pads", path.ID)
	}
	if !oraclePadOnLayer(from, first.Layer) || !oraclePadOnLayer(to, last.Layer) {
		return fmt.Errorf("path %s endpoint layer does not meet its pad", path.ID)
	}
	usedVias := map[int]bool{}
	transitions := 0
	for i, segment := range path.Segments {
		if !allowed[segment.Layer] {
			return fmt.Errorf("path %s uses disallowed layer %d", path.ID, segment.Layer)
		}
		if len(segment.Points) < 2 {
			return fmt.Errorf("path %s has an empty segment", path.ID)
		}
		for _, point := range segment.Points {
			if !oracleFinitePoint(point) {
				return fmt.Errorf("path %s has a non-finite point", path.ID)
			}
		}
		if err := oracleCheckSegmentGeometry(segment); err != nil {
			return fmt.Errorf("path %s: %w", path.ID, err)
		}
		if err := oracleCheckSegment(board, demand, segment, selected); err != nil {
			return err
		}
		if i == 0 {
			continue
		}
		previous := path.Segments[i-1]
		join := segment.Points[0]
		if oraclePointDistance(previous.Points[len(previous.Points)-1], join) > 1e-7 {
			return fmt.Errorf("path %s segments %d and %d do not meet", path.ID, i-1, i)
		}
		if previous.Layer == segment.Layer {
			return fmt.Errorf("path %s repeats layer %d without a layer transition", path.ID, segment.Layer)
		}
		found := -1
		for index, via := range path.Vias {
			if usedVias[index] {
				continue
			}
			if oraclePointDistance(via.At, join) <= 1e-7 &&
				(via.From == previous.Layer && via.To == segment.Layer || via.From == segment.Layer && via.To == previous.Layer) {
				found = index
				break
			}
		}
		if found < 0 {
			return fmt.Errorf("path %s layer transition at %v lacks an exact via witness", path.ID, join)
		}
		usedVias[found] = true
		transitions++
	}
	if transitions != len(path.Vias) {
		return fmt.Errorf("path %s declares %d vias for %d transitions", path.ID, len(path.Vias), transitions)
	}
	for index, via := range path.Vias {
		if !usedVias[index] {
			return fmt.Errorf("path %s has unused via %d", path.ID, index)
		}
		if !allowed[via.From] || !allowed[via.To] {
			return fmt.Errorf("path %s via span %d->%d is outside the demand layers", path.ID, via.From, via.To)
		}
		if err := oracleCheckVia(board, demand, path, via, selected); err != nil {
			return err
		}
	}
	return nil
}

// oracleCheckSegmentGeometry enforces the declared routing geometry: every
// segment is straight or 45 degrees and consecutive directions turn by at
// most 45 degrees. It does not reuse pcbrouting.Check.
func oracleCheckSegmentGeometry(segment oracleSegment) error {
	for i := 1; i < len(segment.Points); i++ {
		a, b := segment.Points[i-1], segment.Points[i]
		dx, dy := math.Abs(b[0]-a[0]), math.Abs(b[1]-a[1])
		length := oraclePointDistance(a, b)
		if length <= 1e-9 {
			return fmt.Errorf("segment has a degenerate step at point %d", i)
		}
		if dx > 1e-9 && dy > 1e-9 && math.Abs(dx-dy) > 1e-9 {
			return fmt.Errorf("step %d is not straight or 45 degrees", i-1)
		}
		if i > 1 {
			prior := segment.Points[i-2]
			ux, uy := (a[0]-prior[0])/oraclePointDistance(prior, a), (a[1]-prior[1])/oraclePointDistance(prior, a)
			vx, vy := (b[0]-a[0])/length, (b[1]-a[1])/length
			if ux*vx+uy*vy < math.Sqrt(0.5)-1e-9 {
				return fmt.Errorf("turn %d exceeds 45 degrees", i-1)
			}
		}
	}
	return nil
}

func oraclePadOnLayer(pad pcbmodel.Pad, layer int) bool {
	return pad.Layer == pcbmodel.LayerMulti || pad.Layer == layer
}

func oracleFinitePoint(p pcbmodel.Point) bool {
	return !math.IsNaN(p[0]) && !math.IsInf(p[0], 0) && !math.IsNaN(p[1]) && !math.IsInf(p[1], 0)
}

func oracleCheckSegment(board pcbmodel.Board, demand oracleDemand, segment oracleSegment, selected []oracleSelectedPath) error {
	margin := demand.Width/2 + board.Rules.CopperToEdge
	if !oracleSegmentInsideOutline(board.Outline, segment.Points, margin) {
		return fmt.Errorf("demand %s segment on layer %d crosses the board outline", demand.ID, segment.Layer)
	}
	clearance := demand.Width/2 + board.Rules.Clearance
	for _, component := range board.Components {
		for _, pad := range component.Pads {
			if pad.Net == demand.Net || !oraclePadOnLayer(pad, segment.Layer) {
				continue
			}
			for i := 1; i < len(segment.Points); i++ {
				if oraclePadSegmentDistance(pad, segment.Points[i-1], segment.Points[i]) < clearance-1e-7 {
					return fmt.Errorf("demand %s segment violates pad clearance at %s.%s", demand.ID, component.Ref, pad.Number)
				}
			}
		}
	}
	for _, track := range board.Tracks {
		if track.Net == demand.Net || track.Layer != segment.Layer {
			continue
		}
		for i := 1; i < len(segment.Points); i++ {
			for j := 1; j < len(track.Points); j++ {
				required := demand.Width/2 + track.Width/2 + math.Max(board.Rules.Clearance, board.Rules.TrackTrack)
				if oracleSegmentDistance(segment.Points[i-1], segment.Points[i], track.Points[j-1], track.Points[j]) < required-1e-7 {
					return fmt.Errorf("demand %s segment violates track clearance at %s", demand.ID, track.ID)
				}
			}
		}
	}
	for _, via := range board.Vias {
		if via.Net == demand.Net {
			continue
		}
		layers, err := oracleBoardViaLayers(board, via.From, via.To)
		if err != nil {
			return err
		}
		if !slices.Contains(layers, segment.Layer) {
			continue
		}
		for i := 1; i < len(segment.Points); i++ {
			required := demand.Width/2 + via.Diameter/2 + board.Rules.Clearance
			if oraclePointSegmentDistance(via.At, segment.Points[i-1], segment.Points[i]) < required-1e-7 {
				return fmt.Errorf("demand %s segment violates board via clearance at %s", demand.ID, via.ID)
			}
		}
	}
	for _, other := range selected {
		if other.Demand.Net == demand.Net {
			continue
		}
		for _, otherSegment := range other.Path.Segments {
			if otherSegment.Layer != segment.Layer {
				continue
			}
			for i := 1; i < len(segment.Points); i++ {
				for j := 1; j < len(otherSegment.Points); j++ {
					required := demand.Width/2 + other.Demand.Width/2 + math.Max(board.Rules.Clearance, board.Rules.TrackTrack)
					if oracleSegmentDistance(segment.Points[i-1], segment.Points[i], otherSegment.Points[j-1], otherSegment.Points[j]) < required-1e-7 {
						return fmt.Errorf("demand %s segment conflicts with demand %s", demand.ID, other.Demand.ID)
					}
				}
			}
		}
		for _, otherVia := range other.Path.Vias {
			layers, err := oracleViaSpanLayers(board, otherVia)
			if err != nil {
				return err
			}
			if !slices.Contains(layers, segment.Layer) {
				continue
			}
			for i := 1; i < len(segment.Points); i++ {
				required := demand.Width/2 + otherVia.Diameter/2 + board.Rules.Clearance
				if oraclePointSegmentDistance(otherVia.At, segment.Points[i-1], segment.Points[i]) < required-1e-7 {
					return fmt.Errorf("demand %s segment conflicts with demand %s via", demand.ID, other.Demand.ID)
				}
			}
		}
	}
	return nil
}

func oracleCheckVia(board pcbmodel.Board, demand oracleDemand, path oraclePath, via oracleVia, selected []oracleSelectedPath) error {
	if math.Abs(via.Diameter-board.Rules.ViaDiameter) > 1e-7 || math.Abs(via.Drill-board.Rules.ViaDrill) > 1e-7 {
		return fmt.Errorf("path %s via size does not match the measured rules", path.ID)
	}
	if board.Rules.ViaDrill <= 0 || board.Rules.ViaDiameter <= board.Rules.ViaDrill {
		return fmt.Errorf("path %s via rules are not manufacturable", path.ID)
	}
	layers, err := oracleViaSpanLayers(board, via)
	if err != nil {
		return err
	}
	radius := via.Diameter / 2
	if !oracleOutlineContains(board.Outline, via.At) || oracleDistanceToOutline(board.Outline, via.At) < radius+board.Rules.CopperToEdge-1e-7 {
		return fmt.Errorf("path %s via is outside or too close to the board edge", path.ID)
	}
	for _, layer := range layers {
		for _, component := range board.Components {
			for _, pad := range component.Pads {
				if pad.Net == demand.Net || !oraclePadOnLayer(pad, layer) {
					continue
				}
				if oraclePadPointDistance(pad, via.At) < radius+board.Rules.Clearance-1e-7 {
					return fmt.Errorf("path %s via violates pad clearance at %s.%s", path.ID, component.Ref, pad.Number)
				}
			}
		}
		for _, track := range board.Tracks {
			if track.Net == demand.Net || track.Layer != layer {
				continue
			}
			for i := 1; i < len(track.Points); i++ {
				if oraclePointSegmentDistance(via.At, track.Points[i-1], track.Points[i]) < radius+track.Width/2+board.Rules.Clearance-1e-7 {
					return fmt.Errorf("path %s via violates track clearance at %s", path.ID, track.ID)
				}
			}
		}
		for _, boardVia := range board.Vias {
			if boardVia.Net == demand.Net {
				continue
			}
			boardLayers, err := oracleBoardViaLayers(board, boardVia.From, boardVia.To)
			if err != nil {
				return err
			}
			if !slices.Contains(boardLayers, layer) {
				continue
			}
			if oraclePointDistance(via.At, boardVia.At) < radius+boardVia.Diameter/2+board.Rules.Clearance-1e-7 {
				return fmt.Errorf("path %s via violates board via clearance at %s", path.ID, boardVia.ID)
			}
		}
	}
	for _, own := range path.Vias {
		if own.At == via.At {
			continue
		}
		if oraclePointDistance(via.At, own.At) < via.Diameter+board.Rules.Clearance-1e-7 {
			return fmt.Errorf("path %s vias are closer than the measured via pitch", path.ID)
		}
	}
	for _, other := range selected {
		if other.Demand.Net == demand.Net {
			continue
		}
		for _, otherVia := range other.Path.Vias {
			otherLayers, err := oracleViaSpanLayers(board, otherVia)
			if err != nil {
				return err
			}
			if !oracleLayersOverlap(layers, otherLayers) {
				continue
			}
			if oraclePointDistance(via.At, otherVia.At) < radius+otherVia.Diameter/2+board.Rules.Clearance-1e-7 {
				return fmt.Errorf("demand %s via conflicts with demand %s via", demand.ID, other.Demand.ID)
			}
		}
		for _, otherSegment := range other.Path.Segments {
			if !slices.Contains(layers, otherSegment.Layer) {
				continue
			}
			for i := 1; i < len(otherSegment.Points); i++ {
				if oraclePointSegmentDistance(via.At, otherSegment.Points[i-1], otherSegment.Points[i]) < radius+other.Demand.Width/2+board.Rules.Clearance-1e-7 {
					return fmt.Errorf("demand %s via conflicts with demand %s segment", demand.ID, other.Demand.ID)
				}
			}
		}
	}
	return nil
}

func oracleLayersOverlap(a, b []int) bool {
	for _, layer := range a {
		if slices.Contains(b, layer) {
			return true
		}
	}
	return false
}

func oracleBoardViaLayers(board pcbmodel.Board, from, to int) ([]int, error) {
	return oracleViaSpanLayers(board, oracleVia{From: from, To: to})
}

// oracleViaSpanLayers enforces the declared physical stackup. A via occupies
// every copper layer between its endpoints. The finite model only supports a
// through via when the stackup has more than two copper layers; blind/buried
// spans stay unsupported instead of being guessed.
func oracleViaSpanLayers(board pcbmodel.Board, via oracleVia) ([]int, error) {
	fromIndex, okFrom := oracleLayerIndex(board, via.From)
	toIndex, okTo := oracleLayerIndex(board, via.To)
	if !okFrom || !okTo {
		return nil, fmt.Errorf("via span %d->%d uses a missing copper layer", via.From, via.To)
	}
	if fromIndex == toIndex {
		return nil, fmt.Errorf("via span %d->%d has no layer change", via.From, via.To)
	}
	low, high := fromIndex, toIndex
	if low > high {
		low, high = high, low
	}
	if len(board.Stackup.Copper) > 2 && (low != 0 || high != len(board.Stackup.Copper)-1) {
		return nil, fmt.Errorf("via span %d->%d is blind/buried and outside the finite model", via.From, via.To)
	}
	var layers []int
	for index := low; index <= high; index++ {
		layers = append(layers, board.Stackup.Copper[index].ID)
	}
	return layers, nil
}

func oracleLayerIndex(board pcbmodel.Board, layer int) (int, bool) {
	for index, candidate := range board.Stackup.Copper {
		if candidate.ID == layer {
			return index, true
		}
	}
	return 0, false
}

func oracleOutlineContainsBBox(outline pcbmodel.Outline, box pcbmodel.BBox) bool {
	if !oracleBBoxValid(box) {
		return false
	}
	for _, point := range []pcbmodel.Point{{box.MinX, box.MinY}, {box.MinX, box.MaxY}, {box.MaxX, box.MinY}, {box.MaxX, box.MaxY}, box.Center()} {
		if !oracleOutlineContains(outline, point) {
			return false
		}
	}
	if outline.Source == "polygon" && len(outline.Points) >= 3 {
		for _, point := range outline.Points {
			if point[0] > box.MinX && point[0] < box.MaxX && point[1] > box.MinY && point[1] < box.MaxY {
				return false
			}
		}
	}
	return true
}

func oracleBBoxValid(box pcbmodel.BBox) bool {
	return oracleFinitePoint(pcbmodel.Point{box.MinX, box.MinY}) &&
		oracleFinitePoint(pcbmodel.Point{box.MaxX, box.MaxY}) &&
		box.MaxX >= box.MinX && box.MaxY >= box.MinY
}

func oracleOutlineContains(outline pcbmodel.Outline, point pcbmodel.Point) bool {
	if outline.Source != "polygon" || len(outline.Points) < 3 {
		return point[0] >= outline.BBox.MinX && point[0] <= outline.BBox.MaxX && point[1] >= outline.BBox.MinY && point[1] <= outline.BBox.MaxY
	}
	inside := false
	for i, a := range outline.Points {
		b := outline.Points[(i+1)%len(outline.Points)]
		if oraclePointSegmentDistance(point, a, b) <= 1e-7 {
			return true
		}
		if (a[1] > point[1]) != (b[1] > point[1]) && point[0] < (b[0]-a[0])*(point[1]-a[1])/(b[1]-a[1])+a[0] {
			inside = !inside
		}
	}
	return inside
}

func oracleSegmentInsideOutline(outline pcbmodel.Outline, points []pcbmodel.Point, margin float64) bool {
	for _, point := range points {
		if !oracleOutlineContains(outline, point) {
			return false
		}
	}
	for i := 1; i < len(points); i++ {
		if oracleDistanceToOutline(outline, points[i-1], points[i]) < margin-1e-7 {
			return false
		}
	}
	return true
}

func oracleDistanceToOutline(outline pcbmodel.Outline, points ...pcbmodel.Point) float64 {
	if len(outline.Points) < 3 {
		best := math.Inf(1)
		for _, point := range points {
			best = math.Min(best, math.Min(math.Min(point[0]-outline.BBox.MinX, outline.BBox.MaxX-point[0]), math.Min(point[1]-outline.BBox.MinY, outline.BBox.MaxY-point[1])))
		}
		return best
	}
	best := math.Inf(1)
	for i, a := range outline.Points {
		b := outline.Points[(i+1)%len(outline.Points)]
		for j, point := range points {
			if j == 0 {
				best = math.Min(best, oraclePointSegmentDistance(point, a, b))
				continue
			}
			best = math.Min(best, oracleSegmentDistance(points[j-1], point, a, b))
		}
	}
	return best
}

func oraclePadSegmentDistance(pad pcbmodel.Pad, a, b pcbmodel.Point) float64 {
	angle := -pad.Rotation * math.Pi / 180
	local := func(point pcbmodel.Point) pcbmodel.Point {
		x, y := point[0]-pad.Center[0], point[1]-pad.Center[1]
		return pcbmodel.Point{x*math.Cos(angle) - y*math.Sin(angle), x*math.Sin(angle) + y*math.Cos(angle)}
	}
	a, b = local(a), local(b)
	switch strings.ToLower(pad.Shape) {
	case "circle":
		return math.Max(0, oraclePointSegmentDistance(pcbmodel.Point{}, a, b)-pad.Width/2)
	case "oval":
		if pad.Width >= pad.Height {
			half := (pad.Width - pad.Height) / 2
			return math.Max(0, oracleSegmentDistance(a, b, pcbmodel.Point{-half, 0}, pcbmodel.Point{half, 0})-pad.Height/2)
		}
		half := (pad.Height - pad.Width) / 2
		return math.Max(0, oracleSegmentDistance(a, b, pcbmodel.Point{0, -half}, pcbmodel.Point{0, half})-pad.Width/2)
	case "roundrect":
		radius := math.Max(0, math.Min(pad.CornerRadius, math.Min(pad.Width, pad.Height)/2))
		return math.Max(0, oracleSegmentRectDistance(a, b, -pad.Width/2+radius, -pad.Height/2+radius, pad.Width/2-radius, pad.Height/2-radius)-radius)
	default:
		return oracleSegmentRectDistance(a, b, -pad.Width/2, -pad.Height/2, pad.Width/2, pad.Height/2)
	}
}

func oraclePadPointDistance(pad pcbmodel.Pad, point pcbmodel.Point) float64 {
	return oraclePadSegmentDistance(pad, point, point)
}

func oracleSegmentRectDistance(a, b pcbmodel.Point, x0, y0, x1, y1 float64) float64 {
	if oraclePointInRect(a, x0, y0, x1, y1) || oraclePointInRect(b, x0, y0, x1, y1) {
		return 0
	}
	edges := [][2]pcbmodel.Point{{{x0, y0}, {x1, y0}}, {{x1, y0}, {x1, y1}}, {{x1, y1}, {x0, y1}}, {{x0, y1}, {x0, y0}}}
	best := math.Inf(1)
	for _, edge := range edges {
		best = math.Min(best, oracleSegmentDistance(a, b, edge[0], edge[1]))
	}
	return best
}

func oraclePointInRect(point pcbmodel.Point, x0, y0, x1, y1 float64) bool {
	return point[0] >= x0 && point[0] <= x1 && point[1] >= y0 && point[1] <= y1
}

func oraclePointDistance(a, b pcbmodel.Point) float64 {
	return math.Hypot(b[0]-a[0], b[1]-a[1])
}

func oraclePointSegmentDistance(point, a, b pcbmodel.Point) float64 {
	dx, dy := b[0]-a[0], b[1]-a[1]
	if dx == 0 && dy == 0 {
		return oraclePointDistance(point, a)
	}
	t := ((point[0]-a[0])*dx + (point[1]-a[1])*dy) / (dx*dx + dy*dy)
	t = math.Max(0, math.Min(1, t))
	return math.Hypot(point[0]-(a[0]+t*dx), point[1]-(a[1]+t*dy))
}

func oracleSegmentDistance(a, b, c, d pcbmodel.Point) float64 {
	if oracleSegmentsIntersect(a, b, c, d) {
		return 0
	}
	return math.Min(
		math.Min(oraclePointSegmentDistance(a, c, d), oraclePointSegmentDistance(b, c, d)),
		math.Min(oraclePointSegmentDistance(c, a, b), oraclePointSegmentDistance(d, a, b)),
	)
}

func oracleSegmentsIntersect(a, b, c, d pcbmodel.Point) bool {
	orient := func(p, q, r pcbmodel.Point) float64 {
		return (q[0]-p[0])*(r[1]-p[1]) - (q[1]-p[1])*(r[0]-p[0])
	}
	o1, o2, o3, o4 := orient(a, b, c), orient(a, b, d), orient(c, d, a), orient(c, d, b)
	return o1*o2 <= 1e-12 && o3*o4 <= 1e-12 &&
		math.Max(math.Min(a[0], b[0]), math.Min(c[0], d[0])) <= math.Min(math.Max(a[0], b[0]), math.Max(c[0], d[0]))+1e-7 &&
		math.Max(math.Min(a[1], b[1]), math.Min(c[1], d[1])) <= math.Min(math.Max(a[1], b[1]), math.Max(c[1], d[1]))+1e-7
}

// oracleCandidateAssignment rebuilds a production candidate from measured
// component positions and independently checks every route and via.
func oracleCandidateAssignment(model oracleModel, candidate pcbsolve.Candidate) (*oracleAssignment, error) {
	if candidate.BaseSemanticHash != model.Board.SemanticHash {
		return nil, fmt.Errorf("candidate base hash differs from the oracle board")
	}
	assignment := &oracleAssignment{Poses: map[string]oraclePose{}, Paths: map[string]oraclePath{}}
	for _, group := range model.Groups {
		pose, err := oracleObservedPose(model.Board, candidate.Board, group)
		if err != nil {
			return nil, err
		}
		assignment.Poses[group.ID] = pose
	}
	projected, err := oracleProject(model.Board, model.Groups, assignment.Poses)
	if err != nil {
		return nil, err
	}
	if err := oracleSameBoard(projected, candidate.Board); err != nil {
		return nil, err
	}
	if err := oracleMechanicalCheck(model.Board, projected, model.MinGap); err != nil {
		return nil, err
	}
	byID := map[string]pcbrouting.JointCandidate{}
	for _, route := range candidate.Routes {
		if _, duplicate := byID[route.DemandID]; duplicate {
			return nil, fmt.Errorf("candidate has duplicate demand %s", route.DemandID)
		}
		byID[route.DemandID] = route
	}
	for id := range byID {
		known := false
		for _, demand := range model.Demands {
			known = known || demand.ID == id
		}
		if !known {
			return nil, fmt.Errorf("candidate routes undeclared demand %s", id)
		}
	}
	var selected []oracleSelectedPath
	for _, demand := range model.Demands {
		route, ok := byID[demand.ID]
		if !ok {
			return nil, fmt.Errorf("candidate is missing demand %s", demand.ID)
		}
		if len(route.Routes) == 0 {
			return nil, fmt.Errorf("candidate demand %s has no route", demand.ID)
		}
		path := oraclePath{ID: demand.ID}
		for _, layerRoute := range route.Routes {
			if layerRoute.Net != demand.Net || math.Abs(layerRoute.Width-demand.Width) > 1e-9 {
				return nil, fmt.Errorf("candidate demand %s route net/width differ from the declared demand", demand.ID)
			}
			path.Segments = append(path.Segments, oracleSegment{Layer: layerRoute.Layer, Points: append([]pcbmodel.Point(nil), layerRoute.Points...)})
		}
		for _, via := range route.Vias {
			if via.Net != demand.Net {
				return nil, fmt.Errorf("candidate demand %s via is on net %s", demand.ID, via.Net)
			}
			path.Vias = append(path.Vias, oracleVia{At: via.At, From: via.From, To: via.To, Diameter: via.Diameter, Drill: via.Drill})
		}
		if err := oracleCheckPath(projected, demand, path, selected); err != nil {
			return nil, fmt.Errorf("demand %s: %w", demand.ID, err)
		}
		assignment.Paths[demand.ID] = path
		selected = append(selected, oracleSelectedPath{Demand: demand, Path: path})
	}
	assignment.Metrics = oracleMeasure(assignment, model.Demands)
	if !oracleMetricsEqual(assignment.Metrics, oracleMetricsFromProduction(candidate.Metrics)) {
		return nil, fmt.Errorf("candidate metrics %+v differ from independently measured %+v", candidate.Metrics, assignment.Metrics)
	}
	return assignment, nil
}

func oracleMetricsFromProduction(metrics pcbsolve.Metrics) oracleMetrics {
	return oracleMetrics{
		MovedGroups:   metrics.MovedGroups,
		TotalDistance: metrics.TotalDistance,
		Rotations:     metrics.Rotations,
		NewVias:       metrics.NewVias,
		RouteLength:   metrics.RouteLength,
		Bends:         metrics.Bends,
	}
}

func oracleObservedPose(base, candidate pcbmodel.Board, group oracleGroup) (oraclePose, error) {
	baseAnchor, ok := base.Component(group.AnchorRef)
	if !ok {
		return oraclePose{}, fmt.Errorf("group %s anchor is missing from the base board", group.ID)
	}
	candidateAnchor, ok := candidate.Component(group.AnchorRef)
	if !ok {
		return oraclePose{}, fmt.Errorf("group %s anchor is missing from the candidate board", group.ID)
	}
	dx, dy := candidateAnchor.Anchor[0]-baseAnchor.Anchor[0], candidateAnchor.Anchor[1]-baseAnchor.Anchor[1]
	rotation := oracleNormalizeAngle(candidateAnchor.Rotation - baseAnchor.Rotation)
	for _, ref := range group.Refs {
		before, okBefore := base.Component(ref)
		after, okAfter := candidate.Component(ref)
		if !okBefore || !okAfter {
			return oraclePose{}, fmt.Errorf("group %s member %s is missing", group.ID, ref)
		}
		wantAnchor := oracleTransformPoint(before.Anchor, baseAnchor.Anchor, oraclePose{DX: dx, DY: dy, Rotation: rotation})
		if oraclePointDistance(wantAnchor, after.Anchor) > 1e-7 || math.Abs(oracleNormalizeAngle(before.Rotation+rotation)-after.Rotation) > 1e-7 {
			return oraclePose{}, fmt.Errorf("group %s member %s did not move rigidly", group.ID, ref)
		}
	}
	observed := oraclePose{Group: group.ID, DX: dx, DY: dy, Rotation: rotation}
	for _, allowed := range group.Poses {
		if math.Abs(observed.DX-allowed.DX) <= 1e-6 && math.Abs(observed.DY-allowed.DY) <= 1e-6 && math.Abs(observed.Rotation-allowed.Rotation) <= 1e-6 {
			return allowed, nil
		}
	}
	return oraclePose{}, fmt.Errorf("group %s observed pose (%g,%g,%g) is not in the finite pose set", group.ID, dx, dy, rotation)
}

func oracleSameBoard(want, got pcbmodel.Board) error {
	if want.SemanticHash != got.SemanticHash || want.SchemaVersion != got.SchemaVersion || want.Units != got.Units {
		return fmt.Errorf("candidate board identity changed")
	}
	if !reflect.DeepEqual(want.Outline, got.Outline) || !reflect.DeepEqual(want.Stackup, got.Stackup) || !reflect.DeepEqual(want.Rules, got.Rules) {
		return fmt.Errorf("candidate board outline, stackup or rules changed")
	}
	if !reflect.DeepEqual(want.Tracks, got.Tracks) || !reflect.DeepEqual(want.Vias, got.Vias) || !reflect.DeepEqual(want.Regions, got.Regions) {
		return fmt.Errorf("candidate board fixed copper changed")
	}
	if len(want.Components) != len(got.Components) {
		return fmt.Errorf("candidate board component count changed")
	}
	byRef := map[string]pcbmodel.Component{}
	for _, component := range got.Components {
		byRef[component.Ref] = component
	}
	for _, expected := range want.Components {
		actual, ok := byRef[expected.Ref]
		if !ok {
			return fmt.Errorf("candidate board lost component %s", expected.Ref)
		}
		if !oracleSameComponent(expected, actual) {
			return fmt.Errorf("candidate board component %s is not the rigid projection", expected.Ref)
		}
	}
	return nil
}

func oracleSameComponent(a, b pcbmodel.Component) bool {
	if a.Ref != b.Ref || a.Side != b.Side || a.Locked != b.Locked ||
		oraclePointDistance(a.Anchor, b.Anchor) > 1e-7 ||
		math.Abs(oracleNormalizeAngle(a.Rotation)-oracleNormalizeAngle(b.Rotation)) > 1e-7 ||
		math.Abs(a.BBox.MinX-b.BBox.MinX) > 1e-7 || math.Abs(a.BBox.MinY-b.BBox.MinY) > 1e-7 ||
		math.Abs(a.BBox.MaxX-b.BBox.MaxX) > 1e-7 || math.Abs(a.BBox.MaxY-b.BBox.MaxY) > 1e-7 ||
		len(a.Pads) != len(b.Pads) {
		return false
	}
	for i := range a.Pads {
		if a.Pads[i].Number != b.Pads[i].Number || a.Pads[i].Net != b.Pads[i].Net || a.Pads[i].Layer != b.Pads[i].Layer ||
			oraclePointDistance(a.Pads[i].Center, b.Pads[i].Center) > 1e-7 ||
			math.Abs(a.Pads[i].Rotation-b.Pads[i].Rotation) > 1e-7 ||
			math.Abs(a.Pads[i].Width-b.Pads[i].Width) > 1e-7 || math.Abs(a.Pads[i].Height-b.Pads[i].Height) > 1e-7 ||
			a.Pads[i].Shape != b.Pads[i].Shape {
			return false
		}
	}
	return true
}

func oracleProductionRequest(model oracleModel, layout pcblayout.Request) pcbsolve.Request {
	request := pcbsolve.Request{
		SchemaVersion: 1,
		Units:         "mil",
		Layout:        layout,
		Routing:       pcbsolve.RoutingRequest{Step: 10, MaxDetour: 60, MaxStates: 200000},
		MaxStates:     400000,
		MaxCandidates: 3,
	}
	for _, demand := range model.Demands {
		request.Routing.Demands = append(request.Routing.Demands, pcbsolve.Demand{
			ID: demand.ID, Net: demand.Net, From: demand.From, To: demand.To,
			Width: demand.Width, Layers: append([]int(nil), demand.Layers...), MaxVias: demand.MaxVias,
		})
	}
	return request
}

func oracleAssertProductionOptimal(t *testing.T, model oracleModel, result oracleResult, report pcbsolve.Report) {
	t.Helper()
	if result.Status != oracleOptimal || result.Best == nil {
		t.Fatalf("oracle did not return a finite-model optimum: %+v", result)
	}
	if len(report.Candidates) == 0 {
		t.Errorf("production missed a finite-model feasible case: status=%s reason=%s oracle=%+v", report.Status, report.Reason, result.Best.Metrics)
		return
	}
	var best *oracleAssignment
	for index, candidate := range report.Candidates {
		assignment, err := oracleCandidateAssignment(model, candidate)
		if err != nil {
			t.Errorf("production candidate %d is not independently legal: %v", index, err)
			continue
		}
		if best == nil || oracleMetricsLess(assignment.Metrics, best.Metrics) {
			best = assignment
		}
	}
	if best == nil {
		return
	}
	switch oracleMetricsCompare(best.Metrics, result.Best.Metrics) {
	case 0:
		t.Logf("production matches finite-model optimum: %+v", best.Metrics)
	case -1:
		t.Errorf("production candidate is better than the declared finite path set; oracle model is incomplete: production=%+v oracle=%+v", best.Metrics, result.Best.Metrics)
	default:
		t.Errorf("production missed finite-model optimum: production=%+v oracle=%+v gap=%s", best.Metrics, result.Best.Metrics, oracleGap(best.Metrics, result.Best.Metrics))
	}
}

func oracleRecordChallenge(t *testing.T, model oracleModel, result oracleResult, report pcbsolve.Report) {
	t.Helper()
	if result.Status != oracleOptimal || result.Best == nil {
		t.Fatalf("challenge oracle must be feasible within its finite model: %+v", result)
	}
	if len(report.Candidates) == 0 {
		t.Logf("CHALLENGE: production reports no candidate; oracle finite-model optimum is %+v", result.Best.Metrics)
		return
	}
	var best *oracleAssignment
	for index, candidate := range report.Candidates {
		assignment, err := oracleCandidateAssignment(model, candidate)
		if err != nil {
			t.Errorf("challenge production candidate %d is not independently legal: %v", index, err)
			continue
		}
		if best == nil || oracleMetricsLess(assignment.Metrics, best.Metrics) {
			best = assignment
		}
	}
	if best == nil {
		t.Logf("CHALLENGE: production returned only independently illegal candidates")
		return
	}
	switch oracleMetricsCompare(best.Metrics, result.Best.Metrics) {
	case 0:
		t.Logf("CHALLENGE resolved: production now matches the oracle optimum %+v", best.Metrics)
	case -1:
		t.Errorf("challenge production candidate is better than the declared finite path set; oracle model is incomplete: production=%+v oracle=%+v", best.Metrics, result.Best.Metrics)
	default:
		t.Logf("CHALLENGE: production candidate %+v is worse than oracle %+v; gap=%s", best.Metrics, result.Best.Metrics, oracleGap(best.Metrics, result.Best.Metrics))
	}
}

func oracleGap(production, optimum oracleMetrics) string {
	if production.MovedGroups != optimum.MovedGroups {
		return fmt.Sprintf("movedGroups %d > %d", production.MovedGroups, optimum.MovedGroups)
	}
	if math.Abs(production.TotalDistance-optimum.TotalDistance) > 1e-6 {
		return fmt.Sprintf("totalDistance %g > %g", production.TotalDistance, optimum.TotalDistance)
	}
	if production.Rotations != optimum.Rotations {
		return fmt.Sprintf("rotations %d > %d", production.Rotations, optimum.Rotations)
	}
	if production.NewVias != optimum.NewVias {
		return fmt.Sprintf("newVias %d > %d", production.NewVias, optimum.NewVias)
	}
	if math.Abs(production.RouteLength-optimum.RouteLength) > 1e-6 {
		return fmt.Sprintf("routeLength %g > %g", production.RouteLength, optimum.RouteLength)
	}
	return fmt.Sprintf("bends %d > %d", production.Bends, optimum.Bends)
}
