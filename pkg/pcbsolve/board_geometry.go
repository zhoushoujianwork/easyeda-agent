package pcbsolve

import (
	"math"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbmodel"
)

// compiledOutlineEdge is one immutable outline edge with a conservative bbox
// used to reject distance checks before calling exact segment math.
type compiledOutlineEdge struct {
	a, b       pcbmodel.Point
	minX, minY float64
	maxX, maxY float64
}

// compiledOutline precompiles board outline containment and boundary distance.
// Axis-aligned rectangles (the common snapshot and polygon case) use O(1)
// coordinate checks; general polygons keep exact pcbmodel.Outline semantics
// with precomputed edge boxes.
type compiledOutline struct {
	raw       pcbmodel.Outline
	exact     bool
	hasPoints bool
	bbox      pcbmodel.BBox
	rect      bool
	minX      float64
	minY      float64
	maxX      float64
	maxY      float64
	edges     []compiledOutlineEdge
}

// compiledBoardGeometry is the immutable board-level geometry snapshot shared
// by lane detail, escapes, lane base grids and Auto trials.
type compiledBoardPad struct {
	geom      compiledPadGeometry
	net       string
	number    string
	component string
	layer     int
	drill     float64
}

type compiledBoardGeometry struct {
	hash    string
	outline compiledOutline
	pads    []compiledBoardPad
}

func compileBoardPads(board pcbmodel.Board) []compiledBoardPad {
	total := 0
	for _, c := range board.Components {
		total += len(c.Pads)
	}
	if total == 0 {
		return nil
	}
	pads := make([]compiledBoardPad, 0, total)
	for _, c := range board.Components {
		for _, pad := range c.Pads {
			pads = append(pads, compiledBoardPad{
				geom: compilePadGeometry(pad), net: pad.Net,
				number: pad.Number, component: c.Ref,
				layer: pad.Layer, drill: pad.Drill,
			})
		}
	}
	return pads
}

func newCompiledBoardGeometry(board pcbmodel.Board) *compiledBoardGeometry {
	return &compiledBoardGeometry{
		hash:    board.SemanticHash,
		outline: compileOutline(board.Outline),
		pads:    compileBoardPads(board),
	}
}

func nearFloat(a, b float64) bool {
	return math.Abs(a-b) <= 1e-6
}

func detectAxisAlignedRect(points []pcbmodel.Point) (minX, minY, maxX, maxY float64, ok bool) {
	if len(points) != 4 {
		return 0, 0, 0, 0, false
	}
	minX, minY = points[0][0], points[0][1]
	maxX, maxY = minX, minY
	for _, p := range points[1:] {
		if p[0] < minX {
			minX = p[0]
		}
		if p[0] > maxX {
			maxX = p[0]
		}
		if p[1] < minY {
			minY = p[1]
		}
		if p[1] > maxY {
			maxY = p[1]
		}
	}
	if !(minX < maxX && minY < maxY) {
		return 0, 0, 0, 0, false
	}
	var mask uint8
	for i, p := range points {
		onX := nearFloat(p[0], minX) || nearFloat(p[0], maxX)
		onY := nearFloat(p[1], minY) || nearFloat(p[1], maxY)
		if !onX || !onY {
			return 0, 0, 0, 0, false
		}
		var bit uint8
		if nearFloat(p[0], minX) && nearFloat(p[1], minY) {
			bit = 1
		} else if nearFloat(p[0], maxX) && nearFloat(p[1], minY) {
			bit = 2
		} else if nearFloat(p[0], maxX) && nearFloat(p[1], maxY) {
			bit = 4
		} else {
			bit = 8
		}
		if mask&bit != 0 {
			return 0, 0, 0, 0, false
		}
		mask |= bit
		q := points[(i+1)%len(points)]
		horizontal := nearFloat(p[1], q[1]) && !nearFloat(p[0], q[0])
		vertical := nearFloat(p[0], q[0]) && !nearFloat(p[1], q[1])
		if !horizontal && !vertical {
			return 0, 0, 0, 0, false
		}
	}
	if mask != 15 {
		return 0, 0, 0, 0, false
	}
	return minX, minY, maxX, maxY, true
}

func compileOutline(o pcbmodel.Outline) compiledOutline {
	c := compiledOutline{
		raw:       o,
		exact:     o.Source == "polygon" && len(o.Points) >= 3,
		hasPoints: len(o.Points) > 0,
		bbox:      o.BBox,
	}
	if len(o.Points) > 0 {
		c.edges = make([]compiledOutlineEdge, 0, len(o.Points))
		for i, p := range o.Points {
			q := o.Points[(i+1)%len(o.Points)]
			c.edges = append(c.edges, compiledOutlineEdge{
				a: p, b: q,
				minX: math.Min(p[0], q[0]), maxX: math.Max(p[0], q[0]),
				minY: math.Min(p[1], q[1]), maxY: math.Max(p[1], q[1]),
			})
		}
	}
	if len(o.Points) == 4 {
		if minX, minY, maxX, maxY, ok := detectAxisAlignedRect(o.Points); ok {
			matchBBox := nearFloat(minX, o.BBox.MinX) && nearFloat(minY, o.BBox.MinY) &&
				nearFloat(maxX, o.BBox.MaxX) && nearFloat(maxY, o.BBox.MaxY)
			if c.exact || matchBBox {
				c.rect = true
				c.minX, c.minY, c.maxX, c.maxY = minX, minY, maxX, maxY
			}
		}
	}
	return c
}

func (c *compiledOutline) containsPoint(p pcbmodel.Point) bool {
	if c.rect {
		return p[0] >= c.minX && p[0] <= c.maxX && p[1] >= c.minY && p[1] <= c.maxY
	}
	if !c.exact {
		return p[0] >= c.bbox.MinX && p[0] <= c.bbox.MaxX && p[1] >= c.bbox.MinY && p[1] <= c.bbox.MaxY
	}
	return c.raw.Contains(p)
}

func (c *compiledOutline) distanceToBoundary(p pcbmodel.Point) float64 {
	if !c.hasPoints {
		return math.Inf(1)
	}
	if c.rect {
		dx := 0.0
		if p[0] < c.minX {
			dx = c.minX - p[0]
		} else if p[0] > c.maxX {
			dx = p[0] - c.maxX
		}
		dy := 0.0
		if p[1] < c.minY {
			dy = c.minY - p[1]
		} else if p[1] > c.maxY {
			dy = p[1] - c.maxY
		}
		if dx > 0 || dy > 0 {
			return math.Sqrt(dx*dx + dy*dy)
		}
		return math.Min(math.Min(p[0]-c.minX, c.maxX-p[0]), math.Min(p[1]-c.minY, c.maxY-p[1]))
	}
	best := math.Inf(1)
	for i := range c.edges {
		e := &c.edges[i]
		if d := pointSegmentDistance(p, e.a, e.b); d < best {
			best = d
		}
	}
	return best
}

func (c *compiledOutline) segmentInside(a, b pcbmodel.Point, margin float64) bool {
	seg := newSegmentClearSegment(a, b)
	return c.segmentInsideSegment(&seg, margin)
}

func (c *compiledOutline) segmentInsideSegment(seg *segmentClearSegment, margin float64) bool {
	if c.rect {
		limit := margin - 1e-7
		if limit < 0 {
			limit = 0
		}
		return seg.minX-c.minX >= limit &&
			c.maxX-seg.maxX >= limit &&
			seg.minY-c.minY >= limit &&
			c.maxY-seg.maxY >= limit
	}
	return c.segmentInsideSegmentPolygon(seg, margin)
}

func (c *compiledOutline) segmentInsideSegmentPolygon(seg *segmentClearSegment, margin float64) bool {
	a, b := seg.a, seg.z
	if !c.hasPoints {
		// Bbox-only outline: old loop had no edges and convex bbox sampling.
		return c.containsPoint(a) && c.containsPoint(b)
	}
	if !c.containsPoint(a) || !c.containsPoint(b) {
		return false
	}
	limit := margin - 1e-7
	if limit > 0 {
		slack := limit + 1e-6
		for i := range c.edges {
			e := &c.edges[i]
			if seg.maxX+slack < e.minX || seg.minX-slack > e.maxX ||
				seg.maxY+slack < e.minY || seg.minY-slack > e.maxY {
				continue
			}
			if segmentDistanceBelow(a, b, e.a, e.b, limit) {
				return false
			}
		}
	}
	for i := 1; i < 16; i++ {
		t := float64(i) / 16
		if !c.containsPoint(pcbmodel.Point{a[0] + (b[0]-a[0])*t, a[1] + (b[1]-a[1])*t}) {
			return false
		}
	}
	return true
}
