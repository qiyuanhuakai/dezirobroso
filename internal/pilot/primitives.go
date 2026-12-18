package pilot

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

const (
	PrimitiveRect    = "rect"
	PrimitiveCircle  = "circle"
	PrimitiveEllipse = "ellipse"
	PrimitivePolygon = "polygon"
	PrimitiveStar    = "star"

	MinPrimitiveSides = 3
	MaxPrimitiveSides = 64
)

// PrimitiveShape declares a parametric basic geometric shape that compiles
// deterministically to a closed Shape.Path.
type PrimitiveShape struct {
	Kind        string  `json:"kind"` // "rect" | "circle" | "ellipse" | "polygon" | "star"
	X           float64 `json:"x,omitempty"`
	Y           float64 `json:"y,omitempty"`
	Width       float64 `json:"width,omitempty"`
	Height      float64 `json:"height,omitempty"`
	Radius      float64 `json:"radius,omitempty"`
	RX          float64 `json:"rx,omitempty"`
	RY          float64 `json:"ry,omitempty"`
	InnerRadius float64 `json:"inner_radius,omitempty"`
	Sides       int     `json:"sides,omitempty"`
	Angle       float64 `json:"angle_degrees,omitempty"`
}

func (p *PrimitiveShape) Clone() *PrimitiveShape {
	if p == nil {
		return nil
	}
	cp := *p
	return &cp
}

func (p *PrimitiveShape) Equal(other *PrimitiveShape) bool {
	if p == nil && other == nil {
		return true
	}
	if p == nil || other == nil {
		return false
	}
	return *p == *other
}

func validPrimCoord(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && math.Abs(v) <= PathCoordinateLimit
}

func validPrimFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

// Validate checks bounds and required parameters of a PrimitiveShape.
func (p *PrimitiveShape) Validate() error {
	if p == nil {
		return nil
	}
	if !validPrimCoord(p.X) || !validPrimCoord(p.Y) {
		return fmt.Errorf("primitive %q coordinates must be finite and within ±%d px", p.Kind, PathCoordinateLimit)
	}
	if !validPrimFinite(p.Angle) {
		return fmt.Errorf("primitive %q angle_degrees must be finite", p.Kind)
	}
	if !validPrimFinite(p.Width) || !validPrimFinite(p.Height) || !validPrimFinite(p.Radius) ||
		!validPrimFinite(p.RX) || !validPrimFinite(p.RY) || !validPrimFinite(p.InnerRadius) {
		return fmt.Errorf("primitive %q dimensions must be finite", p.Kind)
	}
	switch p.Kind {
	case PrimitiveRect:
		if p.Width <= 0 || p.Height <= 0 || p.Width > PathCoordinateLimit*2 || p.Height > PathCoordinateLimit*2 {
			return errors.New("rect primitive requires positive finite width and height")
		}
		if p.RX < 0 || p.RY < 0 || p.Radius < 0 {
			return errors.New("rect corner radius must be non-negative")
		}
		if p.Sides != 0 || p.InnerRadius != 0 {
			return errors.New("rect primitive does not support sides or inner_radius")
		}
	case PrimitiveCircle:
		if p.Radius <= 0 || p.Radius > PathCoordinateLimit {
			return errors.New("circle primitive requires positive finite radius")
		}
		if p.Width != 0 || p.Height != 0 || p.RX != 0 || p.RY != 0 || p.InnerRadius != 0 || p.Sides != 0 {
			return errors.New("circle primitive only accepts x, y, radius, and optional angle_degrees")
		}
	case PrimitiveEllipse:
		if p.RX <= 0 || p.RY <= 0 || p.RX > PathCoordinateLimit || p.RY > PathCoordinateLimit {
			return errors.New("ellipse primitive requires positive finite rx and ry")
		}
		if p.Width != 0 || p.Height != 0 || p.Radius != 0 || p.InnerRadius != 0 || p.Sides != 0 {
			return errors.New("ellipse primitive only accepts x, y, rx, ry, and optional angle_degrees")
		}
	case PrimitivePolygon:
		if p.Radius <= 0 || p.Radius > PathCoordinateLimit {
			return errors.New("polygon primitive requires positive finite radius")
		}
		if p.Sides < MinPrimitiveSides || p.Sides > MaxPrimitiveSides {
			return fmt.Errorf("polygon primitive requires sides in [%d, %d]", MinPrimitiveSides, MaxPrimitiveSides)
		}
		if p.Width != 0 || p.Height != 0 || p.RX != 0 || p.RY != 0 || p.InnerRadius != 0 {
			return errors.New("polygon primitive only accepts x, y, radius, sides, and optional angle_degrees")
		}
	case PrimitiveStar:
		if p.Radius <= 0 || p.Radius > PathCoordinateLimit {
			return errors.New("star primitive requires positive finite radius")
		}
		if p.InnerRadius <= 0 || p.InnerRadius >= p.Radius {
			return errors.New("star primitive requires inner_radius in (0, radius)")
		}
		if p.Sides < MinPrimitiveSides || p.Sides > MaxPrimitiveSides {
			return fmt.Errorf("star primitive requires sides in [%d, %d]", MinPrimitiveSides, MaxPrimitiveSides)
		}
		if p.Width != 0 || p.Height != 0 || p.RX != 0 || p.RY != 0 {
			return errors.New("star primitive only accepts x, y, radius, inner_radius, sides, and optional angle_degrees")
		}
	default:
		return fmt.Errorf("unsupported primitive kind %q", p.Kind)
	}
	return nil
}

// CompilePath deterministically compiles the primitive shape to a closed vector path.
func (p *PrimitiveShape) CompilePath() (string, error) {
	if p == nil {
		return "", errors.New("nil primitive shape")
	}
	if err := p.Validate(); err != nil {
		return "", err
	}
	const kappa = 0.5522847498307936
	var raw string
	switch p.Kind {
	case PrimitiveRect:
		x0, y0 := p.X, p.Y
		x1, y1 := p.X+p.Width, p.Y+p.Height
		rx, ry := p.RX, p.RY
		if rx == 0 && ry == 0 && p.Radius > 0 {
			rx, ry = p.Radius, p.Radius
		} else if rx > 0 && ry == 0 {
			ry = rx
		} else if ry > 0 && rx == 0 {
			rx = ry
		}
		rx = min(rx, p.Width/2)
		ry = min(ry, p.Height/2)
		if rx == 0 && ry == 0 {
			raw = fmt.Sprintf("M %s %s L %s %s L %s %s L %s %s Z",
				fmtPrim(x0), fmtPrim(y0),
				fmtPrim(x1), fmtPrim(y0),
				fmtPrim(x1), fmtPrim(y1),
				fmtPrim(x0), fmtPrim(y1))
		} else {
			kx, ky := rx*kappa, ry*kappa
			var b strings.Builder
			fmt.Fprintf(&b, "M %s %s", fmtPrim(x0+rx), fmtPrim(y0))
			if x1-rx > x0+rx {
				fmt.Fprintf(&b, " L %s %s", fmtPrim(x1-rx), fmtPrim(y0))
			}
			fmt.Fprintf(&b, " C %s %s %s %s %s %s",
				fmtPrim(x1-rx+kx), fmtPrim(y0),
				fmtPrim(x1), fmtPrim(y0+ry-ky),
				fmtPrim(x1), fmtPrim(y0+ry))
			if y1-ry > y0+ry {
				fmt.Fprintf(&b, " L %s %s", fmtPrim(x1), fmtPrim(y1-ry))
			}
			fmt.Fprintf(&b, " C %s %s %s %s %s %s",
				fmtPrim(x1), fmtPrim(y1-ry+ky),
				fmtPrim(x1-rx+kx), fmtPrim(y1),
				fmtPrim(x1-rx), fmtPrim(y1))
			if x1-rx > x0+rx {
				fmt.Fprintf(&b, " L %s %s", fmtPrim(x0+rx), fmtPrim(y1))
			}
			fmt.Fprintf(&b, " C %s %s %s %s %s %s",
				fmtPrim(x0+rx-kx), fmtPrim(y1),
				fmtPrim(x0), fmtPrim(y1-ry+ky),
				fmtPrim(x0), fmtPrim(y1-ry))
			if y1-ry > y0+ry {
				fmt.Fprintf(&b, " L %s %s", fmtPrim(x0), fmtPrim(y0+ry))
			}
			fmt.Fprintf(&b, " C %s %s %s %s %s %s Z",
				fmtPrim(x0), fmtPrim(y0+ry-ky),
				fmtPrim(x0+rx-kx), fmtPrim(y0),
				fmtPrim(x0+rx), fmtPrim(y0))
			raw = b.String()
		}
		if p.Angle != 0 {
			var err error
			raw, err = RotatePath(raw, PathPoint{X: float32(p.X + p.Width/2), Y: float32(p.Y + p.Height/2)}, p.Angle)
			if err != nil {
				return "", err
			}
		}
	case PrimitiveCircle:
		raw = compileEllipsePath(p.X, p.Y, p.Radius, p.Radius, kappa)
	case PrimitiveEllipse:
		raw = compileEllipsePath(p.X, p.Y, p.RX, p.RY, kappa)
		if p.Angle != 0 {
			var err error
			raw, err = RotatePath(raw, PathPoint{X: float32(p.X), Y: float32(p.Y)}, p.Angle)
			if err != nil {
				return "", err
			}
		}
	case PrimitivePolygon:
		var b strings.Builder
		baseRad := (-90.0 + p.Angle) * math.Pi / 180.0
		step := 2 * math.Pi / float64(p.Sides)
		for i := range p.Sides {
			a := baseRad + float64(i)*step
			vx := p.X + p.Radius*math.Cos(a)
			vy := p.Y + p.Radius*math.Sin(a)
			if i == 0 {
				fmt.Fprintf(&b, "M %s %s", fmtPrim(vx), fmtPrim(vy))
			} else {
				fmt.Fprintf(&b, " L %s %s", fmtPrim(vx), fmtPrim(vy))
			}
		}
		b.WriteString(" Z")
		raw = b.String()
	case PrimitiveStar:
		var b strings.Builder
		baseRad := (-90.0 + p.Angle) * math.Pi / 180.0
		total := p.Sides * 2
		step := math.Pi / float64(p.Sides)
		for i := range total {
			a := baseRad + float64(i)*step
			r := p.Radius
			if i%2 == 1 {
				r = p.InnerRadius
			}
			vx := p.X + r*math.Cos(a)
			vy := p.Y + r*math.Sin(a)
			if i == 0 {
				fmt.Fprintf(&b, "M %s %s", fmtPrim(vx), fmtPrim(vy))
			} else {
				fmt.Fprintf(&b, " L %s %s", fmtPrim(vx), fmtPrim(vy))
			}
		}
		b.WriteString(" Z")
		raw = b.String()
	}
	if _, err := parsePath(raw); err != nil {
		return "", fmt.Errorf("compiled primitive %q: %w", p.Kind, err)
	}
	return raw, nil
}

func compileEllipsePath(cx, cy, rx, ry, kappa float64) string {
	kx, ky := rx*kappa, ry*kappa
	return fmt.Sprintf("M %s %s C %s %s %s %s %s %s C %s %s %s %s %s %s C %s %s %s %s %s %s C %s %s %s %s %s %s Z",
		fmtPrim(cx), fmtPrim(cy-ry),
		fmtPrim(cx+kx), fmtPrim(cy-ry), fmtPrim(cx+rx), fmtPrim(cy-ky), fmtPrim(cx+rx), fmtPrim(cy),
		fmtPrim(cx+rx), fmtPrim(cy+ky), fmtPrim(cx+kx), fmtPrim(cy+ry), fmtPrim(cx), fmtPrim(cy+ry),
		fmtPrim(cx-kx), fmtPrim(cy+ry), fmtPrim(cx-rx), fmtPrim(cy+ky), fmtPrim(cx-rx), fmtPrim(cy),
		fmtPrim(cx-rx), fmtPrim(cy-ky), fmtPrim(cx-kx), fmtPrim(cy-ry), fmtPrim(cx), fmtPrim(cy-ry),
	)
}

func fmtPrim(v float64) string {
	// Round to float32 precision cleanly and strip -0.
	q := math.Round(v*10000) / 10000
	if q == 0 {
		return "0"
	}
	return strconv.FormatFloat(q, 'f', -1, 64)
}

// arcToCubicSegments converts an SVG elliptical arc command
// (A rx ry xAxisRotation largeArc sweep x2 y2) from current pen (x1, y1)
// into deterministic cubic Bézier (or line) segments per W3C SVG F.6.5-F.6.6.
func arcToCubicSegments(x1, y1, rx, ry, xAxisRotDeg float64, largeArc, sweep bool, x2, y2 float64) ([]segment, error) {
	if x1 == x2 && y1 == y2 {
		return nil, nil
	}
	rx = math.Abs(rx)
	ry = math.Abs(ry)
	if rx == 0 || ry == 0 {
		return []segment{{kind: "L", points: [3]point{{float32(x2), float32(y2)}}}}, nil
	}

	phi := xAxisRotDeg * math.Pi / 180.0
	sinPhi, cosPhi := math.Sincos(phi)

	dx2 := (x1 - x2) / 2.0
	dy2 := (y1 - y2) / 2.0
	x1p := cosPhi*dx2 + sinPhi*dy2
	y1p := -sinPhi*dx2 + cosPhi*dy2

	rx2 := rx * rx
	ry2 := ry * ry
	x1p2 := x1p * x1p
	y1p2 := y1p * y1p

	// F.6.6.2-F.6.6.3: Ensure radii are large enough.
	lambda := x1p2/rx2 + y1p2/ry2
	if lambda > 1.0 {
		scale := math.Sqrt(lambda)
		rx *= scale
		ry *= scale
		rx2 = rx * rx
		ry2 = ry * ry
	}

	// F.6.5.2: Compute center in primed coordinates.
	num := rx2*ry2 - rx2*y1p2 - ry2*x1p2
	if num < 0 {
		num = 0
	}
	den := rx2*y1p2 + ry2*x1p2
	var coef float64
	if den > 0 {
		coef = math.Sqrt(num / den)
	}
	if largeArc == sweep {
		coef = -coef
	}
	cxp := coef * (rx * y1p / ry)
	cyp := -coef * (ry * x1p / rx)

	// F.6.5.3: Compute center in original coordinates.
	cx := cosPhi*cxp - sinPhi*cyp + (x1+x2)/2.0
	cy := sinPhi*cxp + cosPhi*cyp + (y1+y2)/2.0

	// F.6.5.4-F.6.5.6: Compute start angle and angular sweep.
	ux := (x1p - cxp) / rx
	uy := (y1p - cyp) / ry
	vx := (-x1p - cxp) / rx
	vy := (-y1p - cyp) / ry

	theta1 := svgVecAngle(1, 0, ux, uy)
	dTheta := svgVecAngle(ux, uy, vx, vy)
	if !sweep && dTheta > 0 {
		dTheta -= 2 * math.Pi
	} else if sweep && dTheta < 0 {
		dTheta += 2 * math.Pi
	}

	nSeg := int(math.Ceil(math.Abs(dTheta) / (math.Pi / 2.0)))
	if nSeg < 1 {
		nSeg = 1
	}
	delta := dTheta / float64(nSeg)
	alpha := (4.0 / 3.0) * math.Tan(delta/4.0)

	mapUnit := func(px, py float64) (float64, float64) {
		wx := cx + cosPhi*(rx*px) - sinPhi*(ry*py)
		wy := cy + sinPhi*(rx*px) + cosPhi*(ry*py)
		return wx, wy
	}

	out := make([]segment, 0, nSeg)
	for i := range nSeg {
		t0 := theta1 + float64(i)*delta
		t1 := t0 + delta
		sin0, cos0 := math.Sincos(t0)
		sin1, cos1 := math.Sincos(t1)

		c1x, c1y := mapUnit(cos0-alpha*sin0, sin0+alpha*cos0)
		c2x, c2y := mapUnit(cos1+alpha*sin1, sin1-alpha*cos1)
		var ex, ey float64
		if i == nSeg-1 {
			ex, ey = x2, y2
		} else {
			ex, ey = mapUnit(cos1, sin1)
		}
		if !validPathPoint(c1x, c1y) || !validPathPoint(c2x, c2y) || !validPathPoint(ex, ey) {
			return nil, fmt.Errorf("arc control points exceed ±%d px", PathCoordinateLimit)
		}
		out = append(out, segment{
			kind: "C",
			points: [3]point{
				{float32(c1x), float32(c1y)},
				{float32(c2x), float32(c2y)},
				{float32(ex), float32(ey)},
			},
		})
	}
	return out, nil
}

func svgVecAngle(ux, uy, vx, vy float64) float64 {
	dot := ux*vx + uy*vy
	lenProd := math.Hypot(ux, uy) * math.Hypot(vx, vy)
	if lenProd == 0 {
		return 0
	}
	cosA := min(1.0, max(-1.0, dot/lenProd))
	ang := math.Acos(cosA)
	if ux*vy-uy*vx < 0 {
		return -ang
	}
	return ang
}
