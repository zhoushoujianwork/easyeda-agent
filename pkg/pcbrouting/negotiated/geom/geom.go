// Package geom holds the exact distance primitives used by the checker.
package geom

import "math"

type Pt struct{ X, Y float64 }
type Rect struct{ X0, Y0, X1, Y1 float64 }

// SegPt is the distance from point p to segment ab.
func SegPt(a, b, p Pt) float64 {
	dx, dy := b.X-a.X, b.Y-a.Y
	l := dx*dx + dy*dy
	t := 0.0
	if l > 0 {
		t = math.Max(0, math.Min(1, ((p.X-a.X)*dx+(p.Y-a.Y)*dy)/l))
	}
	return math.Hypot(p.X-a.X-t*dx, p.Y-a.Y-t*dy)
}

func ccw(p, q, r Pt) float64 { return (q.X-p.X)*(r.Y-p.Y) - (q.Y-p.Y)*(r.X-p.X) }

// SegSeg is the distance between segments ab and cd (0 when they cross).
func SegSeg(a, b, c, d Pt) float64 {
	if ccw(a, b, c)*ccw(a, b, d) < 0 && ccw(c, d, a)*ccw(c, d, b) < 0 {
		return 0
	}
	return math.Min(math.Min(SegPt(a, b, c), SegPt(a, b, d)), math.Min(SegPt(c, d, a), SegPt(c, d, b)))
}

// SegRect is the distance between segment ab and an axis-aligned rectangle.
func SegRect(a, b Pt, r Rect) float64 {
	if r.Contains(a) || r.Contains(b) {
		return 0
	}
	cs := [4]Pt{{r.X0, r.Y0}, {r.X1, r.Y0}, {r.X1, r.Y1}, {r.X0, r.Y1}}
	m := math.Inf(1)
	for i := 0; i < 4; i++ {
		m = math.Min(m, SegSeg(a, b, cs[i], cs[(i+1)%4]))
	}
	return m
}

func (r Rect) Contains(p Pt) bool { return r.X0 <= p.X && p.X <= r.X1 && r.Y0 <= p.Y && p.Y <= r.Y1 }

// PtRect is the distance from a point to a rectangle (0 inside).
func PtRect(p Pt, r Rect) float64 {
	dx := math.Max(math.Max(r.X0-p.X, p.X-r.X1), 0)
	dy := math.Max(math.Max(r.Y0-p.Y, p.Y-r.Y1), 0)
	return math.Hypot(dx, dy)
}
