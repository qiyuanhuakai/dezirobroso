// Package cloth simulates a pinned, textured strip on a two-dimensional plane.
package cloth

import (
	"fmt"
	"math"
)

const (
	TimeStep                 = 1.0 / 120
	solverPasses             = 12
	DefaultStretchCompliance = 0.000001
	DefaultShearCompliance   = 0.000035
)

type Point struct {
	X, Y float64
}

func (a Point) Add(b Point) Point   { return Point{a.X + b.X, a.Y + b.Y} }
func (a Point) Sub(b Point) Point   { return Point{a.X - b.X, a.Y - b.Y} }
func (a Point) Mul(s float64) Point { return Point{a.X * s, a.Y * s} }
func (a Point) Length() float64     { return math.Hypot(a.X, a.Y) }

// Capsule is a rounded vertical segment whose centerline follows the body.
type Capsule struct {
	X      float64 `json:"x"`
	Top    float64 `json:"top"`
	Bottom float64 `json:"bottom"`
	Radius float64 `json:"radius"`
}

func (c Capsule) offset(p Point) Point {
	return p.Sub(Point{c.X, math.Max(c.Top, math.Min(c.Bottom, p.Y))})
}

type Controls struct {
	AnchorOffset     Point
	Acceleration     Point
	Body             Capsule
	DampingPerSecond float64 // Additional velocity decay relative to the existing solver drag.
}

type link struct {
	a, b                     int
	rest, compliance, lambda float64
}

type Mesh struct {
	Points    []Point
	UV        []Point
	Triangles [][3]int
	pinned    []bool
	rest      []Point
	previous  []Point
	links     []link
}

// NewStrip creates a rectangular grid. The first row follows the anchor.
func NewStrip(columns, rows int, origin, size Point) (*Mesh, error) {
	return NewStripWithShear(columns, rows, origin, size, DefaultShearCompliance)
}

// NewStripWithShear controls diagonal flexibility while retaining the strip's edge constraints.
func NewStripWithShear(columns, rows int, origin, size Point, shearCompliance float64) (*Mesh, error) {
	return NewStripWithPins(columns, rows, origin, size, DefaultStretchCompliance, shearCompliance, nil)
}

// NewStripWithPins fixes additional vertices to the same anchor as the first row.
func NewStripWithPins(columns, rows int, origin, size Point, stretchCompliance, shearCompliance float64, extraPins []int) (*Mesh, error) {
	if columns < 2 || rows < 2 || columns > 64 || rows > 64 ||
		size.X <= 0 || size.Y <= 0 || math.IsNaN(size.X+size.Y+origin.X+origin.Y) ||
		math.IsInf(size.X+size.Y+origin.X+origin.Y, 0) {
		return nil, fmt.Errorf("cloth grid needs 2–64 rows and columns and finite, positive dimensions")
	}
	if !(shearCompliance >= 0 && shearCompliance <= .01) {
		return nil, fmt.Errorf("cloth shear compliance needs a value from 0 to 0.01")
	}
	if !(stretchCompliance >= 0 && stretchCompliance <= .001) {
		return nil, fmt.Errorf("cloth stretch compliance needs a value from 0 to 0.001")
	}
	m := &Mesh{pinned: make([]bool, columns*rows)}
	for i := range columns {
		m.pinned[i] = true
	}
	for _, i := range extraPins {
		if i < 0 || i >= len(m.pinned) {
			return nil, fmt.Errorf("cloth pin %d is outside the grid", i)
		}
		m.pinned[i] = true
	}
	for row := range rows {
		for column := range columns {
			u := float64(column) / float64(columns-1)
			v := float64(row) / float64(rows-1)
			m.UV = append(m.UV, Point{u, v})
			m.rest = append(m.rest, origin.Add(Point{u * size.X, v * size.Y}))
		}
	}
	m.Points = append([]Point(nil), m.rest...)
	m.previous = append([]Point(nil), m.rest...)
	connect := func(a, b int, compliance float64) {
		m.links = append(m.links, link{a: a, b: b, rest: m.rest[a].Sub(m.rest[b]).Length(), compliance: compliance})
	}
	for row := range rows {
		for column := range columns {
			i := row*columns + column
			if column+1 < columns {
				connect(i, i+1, stretchCompliance)
			}
			if row+1 < rows {
				connect(i, i+columns, stretchCompliance)
			}
			if column+1 < columns && row+1 < rows {
				connect(i, i+columns+1, shearCompliance)
				connect(i+1, i+columns, shearCompliance)
				m.Triangles = append(m.Triangles, [3]int{i, i + 1, i + columns}, [3]int{i + 1, i + columns + 1, i + columns})
			}
			if column+2 < columns {
				connect(i, i+2, 0.00038)
			}
			if row+2 < rows {
				connect(i, i+2*columns, 0.00038)
			}
		}
	}
	return m, nil
}

// Step advances a fixed timestep and returns the number of capsule contact projections.
func (m *Mesh) Step(input Controls) int {
	return m.step(input, nil)
}
func (m *Mesh) step(input Controls, targets []Point) int {
	contacts := 0
	velocityRetention := 0.986 * math.Exp(-input.DampingPerSecond*TimeStep)
	for i, p := range m.Points {
		if m.pinned[i] {
			m.Points[i] = m.rest[i].Add(input.AnchorOffset)
			if targets != nil {
				m.Points[i] = targets[i]
			}
		} else {
			velocity := p.Sub(m.previous[i]).Mul(velocityRetention)
			m.Points[i] = p.Add(velocity).Add(input.Acceleration.Mul(TimeStep * TimeStep))
			if targets != nil {
				m.Points[i] = m.Points[i].Add(targets[i].Sub(p).Mul(180 * TimeStep * TimeStep))
			}
		}
		m.previous[i] = p
	}
	for i := range m.links {
		m.links[i].lambda = 0
	}
	for range solverPasses {
		for i := range m.links {
			m.solveLink(&m.links[i])
		}
		if input.Body.Radius > 0 {
			for i, p := range m.Points {
				if m.pinned[i] {
					continue
				}
				normal := input.Body.offset(p)
				distance := normal.Length()
				if distance < 1e-9 {
					m.Points[i].X += input.Body.Radius
					contacts++
				} else if distance < input.Body.Radius {
					m.Points[i] = m.Points[i].Add(normal.Mul(input.Body.Radius/distance - 1))
					contacts++
				}
			}
		}
	}
	return contacts
}

func (m *Mesh) solveLink(c *link) {
	wa, wb := 1.0, 1.0
	if m.pinned[c.a] {
		wa = 0
	}
	if m.pinned[c.b] {
		wb = 0
	}
	delta := m.Points[c.a].Sub(m.Points[c.b])
	length := delta.Length()
	if wa+wb == 0 || length < 1e-9 {
		return
	}
	alpha := c.compliance / (TimeStep * TimeStep)
	change := (c.rest - length - alpha*c.lambda) / (wa + wb + alpha)
	c.lambda += change
	correction := delta.Mul(change / length)
	m.Points[c.a] = m.Points[c.a].Add(correction.Mul(wa))
	m.Points[c.b] = m.Points[c.b].Sub(correction.Mul(wb))
}

type Measurements struct {
	PinError        float64
	BodyPenetration float64
	EdgePenetration float64
	StretchError    float64
	FlippedFaces    int
}

func (m *Mesh) Measure(input Controls) Measurements {
	var result Measurements
	for i, p := range m.Points {
		if m.pinned[i] {
			result.PinError = max(result.PinError, p.Sub(m.rest[i].Add(input.AnchorOffset)).Length())
		} else if input.Body.Radius > 0 {
			result.BodyPenetration = max(result.BodyPenetration, input.Body.Radius-input.Body.offset(p).Length())
		}
	}
	for _, c := range m.links {
		length := m.Points[c.a].Sub(m.Points[c.b]).Length()
		result.StretchError = max(result.StretchError, math.Abs(length/c.rest-1))
	}
	for _, triangle := range m.Triangles {
		a, b, c := m.Points[triangle[0]], m.Points[triangle[1]], m.Points[triangle[2]]
		left, right := b.Sub(a), c.Sub(a)
		if left.X*right.Y-left.Y*right.X <= 0 {
			result.FlippedFaces++
		}
		if input.Body.Radius > 0 {
			for _, midpoint := range [...]Point{a.Add(b).Mul(.5), b.Add(c).Mul(.5), c.Add(a).Mul(.5)} {
				result.EdgePenetration = max(result.EdgePenetration,
					input.Body.Radius-input.Body.offset(midpoint).Length())
			}
		}
	}
	return result
}
