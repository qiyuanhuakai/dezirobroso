package pilot

import (
	"math"
)

// BoundsInfo stores tight axis-aligned bounds and centroid in document coordinates.
type BoundsInfo struct {
	MinX     float64    `json:"min_x"`
	MinY     float64    `json:"min_y"`
	MaxX     float64    `json:"max_x"`
	MaxY     float64    `json:"max_y"`
	X        float64    `json:"x"`
	Y        float64    `json:"y"`
	Width    float64    `json:"width"`
	Height   float64    `json:"height"`
	Centroid [2]float64 `json:"centroid"`
	Empty    bool       `json:"empty"`
}

// LayerBoundsInfo reports aggregated bounds for one layer and each of its marks.
type LayerBoundsInfo struct {
	ID     string                `json:"id"`
	Name   string                `json:"name"`
	Bounds BoundsInfo            `json:"bounds"`
	Marks  map[string]BoundsInfo `json:"marks"`
}

// GeometryReport summarizes bounding boxes and centroids for a full revision.
type GeometryReport struct {
	Canvas [2]int                `json:"canvas"`
	Shapes map[string]BoundsInfo `json:"shapes"`
	Layers []LayerBoundsInfo     `json:"layers"`
}

type boundsAcc struct {
	has  bool
	minX float64
	minY float64
	maxX float64
	maxY float64
}

func (b *boundsAcc) add(x, y float64) {
	if !b.has {
		b.has = true
		b.minX, b.maxX = x, x
		b.minY, b.maxY = y, y
		return
	}
	if x < b.minX {
		b.minX = x
	}
	if x > b.maxX {
		b.maxX = x
	}
	if y < b.minY {
		b.minY = y
	}
	if y > b.maxY {
		b.maxY = y
	}
}

func (b boundsAcc) finish(centroid [2]float64) BoundsInfo {
	if !b.has {
		return BoundsInfo{Empty: true}
	}
	return BoundsInfo{
		MinX:     b.minX,
		MinY:     b.minY,
		MaxX:     b.maxX,
		MaxY:     b.maxY,
		X:        b.minX,
		Y:        b.minY,
		Width:    b.maxX - b.minX,
		Height:   b.maxY - b.minY,
		Centroid: centroid,
	}
}

func evalQuad1D(p0, p1, p2, t float64) float64 {
	s := 1 - t
	return s*s*p0 + 2*s*t*p1 + t*t*p2
}

func evalCube1D(p0, p1, p2, p3, t float64) float64 {
	s := 1 - t
	return s*s*s*p0 + 3*s*s*t*p1 + 3*s*t*t*p2 + t*t*t*p3
}

func addQuadExtrema1D(p0, p1, p2 float64, fn func(t float64)) {
	denom := p0 - 2*p1 + p2
	if math.Abs(denom) <= 1e-12 {
		return
	}
	t := (p0 - p1) / denom
	if t > 0 && t < 1 {
		fn(t)
	}
}

func addCubeExtrema1D(p0, p1, p2, p3 float64, fn func(t float64)) {
	a := -p0 + 3*p1 - 3*p2 + p3
	b := 2 * (p0 - 2*p1 + p2)
	c := p1 - p0
	if math.Abs(a) <= 1e-12 {
		if math.Abs(b) <= 1e-12 {
			return
		}
		t := -c / b
		if t > 0 && t < 1 {
			fn(t)
		}
		return
	}
	disc := b*b - 4*a*c
	if disc < 0 {
		return
	}
	sq := math.Sqrt(disc)
	t1 := (-b - sq) / (2 * a)
	t2 := (-b + sq) / (2 * a)
	if t1 > 0 && t1 < 1 {
		fn(t1)
	}
	if t2 > 0 && t2 < 1 && math.Abs(t2-t1) > 1e-12 {
		fn(t2)
	}
}

// adaptiveFlattenQuad appends flattened points (excluding p0, including p2) to dst.
func adaptiveFlattenQuad(dst [][2]float64, p0, p1, p2 [2]float64, tol float64, depth int) [][2]float64 {
	if depth >= 12 || quadFlatness(p0, p1, p2) <= tol {
		return append(dst, p2)
	}
	p01 := midpoint2(p0, p1)
	p12 := midpoint2(p1, p2)
	p012 := midpoint2(p01, p12)
	dst = adaptiveFlattenQuad(dst, p0, p01, p012, tol, depth+1)
	return adaptiveFlattenQuad(dst, p012, p12, p2, tol, depth+1)
}

// adaptiveFlattenCube appends flattened points (excluding p0, including p3) to dst.
func adaptiveFlattenCube(dst [][2]float64, p0, p1, p2, p3 [2]float64, tol float64, depth int) [][2]float64 {
	if depth >= 12 || cubeFlatness(p0, p1, p2, p3) <= tol {
		return append(dst, p3)
	}
	p01 := midpoint2(p0, p1)
	p12 := midpoint2(p1, p2)
	p23 := midpoint2(p2, p3)
	p012 := midpoint2(p01, p12)
	p123 := midpoint2(p12, p23)
	p0123 := midpoint2(p012, p123)
	dst = adaptiveFlattenCube(dst, p0, p01, p012, p0123, tol, depth+1)
	return adaptiveFlattenCube(dst, p0123, p123, p23, p3, tol, depth+1)
}

func midpoint2(a, b [2]float64) [2]float64 {
	return [2]float64{0.5 * (a[0] + b[0]), 0.5 * (a[1] + b[1])}
}

func quadFlatness(p0, p1, p2 [2]float64) float64 {
	// Distance from control point p1 to chord midpoint (p0+p2)/2 scaled.
	mx := 0.5 * (p0[0] + p2[0])
	my := 0.5 * (p0[1] + p2[1])
	return math.Hypot(p1[0]-mx, p1[1]-my)
}

func cubeFlatness(p0, p1, p2, p3 [2]float64) float64 {
	ux := 3*p1[0] - 2*p0[0] - p3[0]
	uy := 3*p1[1] - 2*p0[1] - p3[1]
	vx := 3*p2[0] - 2*p3[0] - p0[0]
	vy := 3*p2[1] - 2*p3[1] - p0[1]
	return math.Sqrt(max(ux*ux, vx*vx)+max(uy*uy, vy*vy)) / 4.0
}

// PathBounds computes the exact tight bounding box and centroid for an SVG-like pilot path.
// Cubic and quadratic Bézier extrema are solved analytically for exact tightness.
func PathBounds(path string) (BoundsInfo, error) {
	segments, err := parseContours(path, true)
	if err != nil {
		return BoundsInfo{Empty: true}, err
	}

	type polyContour struct {
		pts    [][2]float64
		closed bool
	}

	var acc boundsAcc
	var contours []polyContour
	var cur *polyContour
	var start, pen [2]float64
	const flattenTol = 0.25

	for _, seg := range segments {
		switch seg.kind {
		case "M":
			p := [2]float64{float64(seg.points[0].x), float64(seg.points[0].y)}
			acc.add(p[0], p[1])
			contours = append(contours, polyContour{pts: [][2]float64{p}})
			cur = &contours[len(contours)-1]
			start, pen = p, p
		case "L":
			p := [2]float64{float64(seg.points[0].x), float64(seg.points[0].y)}
			acc.add(p[0], p[1])
			if cur != nil {
				cur.pts = append(cur.pts, p)
			}
			pen = p
		case "Q":
			p1 := [2]float64{float64(seg.points[0].x), float64(seg.points[0].y)}
			p2 := [2]float64{float64(seg.points[1].x), float64(seg.points[1].y)}
			acc.add(p2[0], p2[1])
			addQuadExtrema1D(pen[0], p1[0], p2[0], func(t float64) {
				acc.add(evalQuad1D(pen[0], p1[0], p2[0], t), evalQuad1D(pen[1], p1[1], p2[1], t))
			})
			addQuadExtrema1D(pen[1], p1[1], p2[1], func(t float64) {
				acc.add(evalQuad1D(pen[0], p1[0], p2[0], t), evalQuad1D(pen[1], p1[1], p2[1], t))
			})
			if cur != nil {
				cur.pts = adaptiveFlattenQuad(cur.pts, pen, p1, p2, flattenTol, 0)
			}
			pen = p2
		case "C":
			p1 := [2]float64{float64(seg.points[0].x), float64(seg.points[0].y)}
			p2 := [2]float64{float64(seg.points[1].x), float64(seg.points[1].y)}
			p3 := [2]float64{float64(seg.points[2].x), float64(seg.points[2].y)}
			acc.add(p3[0], p3[1])
			addCubeExtrema1D(pen[0], p1[0], p2[0], p3[0], func(t float64) {
				acc.add(evalCube1D(pen[0], p1[0], p2[0], p3[0], t), evalCube1D(pen[1], p1[1], p2[1], p3[1], t))
			})
			addCubeExtrema1D(pen[1], p1[1], p2[1], p3[1], func(t float64) {
				acc.add(evalCube1D(pen[0], p1[0], p2[0], p3[0], t), evalCube1D(pen[1], p1[1], p2[1], p3[1], t))
			})
			if cur != nil {
				cur.pts = adaptiveFlattenCube(cur.pts, pen, p1, p2, p3, flattenTol, 0)
			}
			pen = p3
		case "Z":
			if cur != nil {
				cur.closed = true
			}
			pen = start
		}
	}

	if !acc.has {
		return BoundsInfo{Empty: true}, nil
	}

	// Area-weighted centroid across closed contours (handles holes accurately via signed area).
	var totalArea2, sumCx, sumCy float64
	for _, c := range contours {
		if !c.closed || len(c.pts) < 3 {
			continue
		}
		var a2, cx, cy float64
		for i := range c.pts {
			p0 := c.pts[i]
			p1 := c.pts[(i+1)%len(c.pts)]
			cross := p0[0]*p1[1] - p1[0]*p0[1]
			a2 += cross
			cx += (p0[0] + p1[0]) * cross
			cy += (p0[1] + p1[1]) * cross
		}
		totalArea2 += a2
		sumCx += cx
		sumCy += cy
	}

	var centroid [2]float64
	if math.Abs(totalArea2) > 1e-9 {
		centroid = [2]float64{sumCx / (3 * totalArea2), sumCy / (3 * totalArea2)}
	} else {
		// Fall back to arc-length weighted centroid for open or zero-area paths.
		var totalLen, sumX, sumY float64
		for _, c := range contours {
			for i := 1; i < len(c.pts); i++ {
				p0, p1 := c.pts[i-1], c.pts[i]
				segLen := math.Hypot(p1[0]-p0[0], p1[1]-p0[1])
				totalLen += segLen
				sumX += 0.5 * (p0[0] + p1[0]) * segLen
				sumY += 0.5 * (p0[1] + p1[1]) * segLen
			}
		}
		if totalLen > 1e-9 {
			centroid = [2]float64{sumX / totalLen, sumY / totalLen}
		} else {
			centroid = [2]float64{0.5 * (acc.minX + acc.maxX), 0.5 * (acc.minY + acc.maxY)}
		}
	}

	return acc.finish(centroid), nil
}

// UnionBounds computes the axis-aligned union of all non-empty bounds.
func UnionBounds(list ...BoundsInfo) BoundsInfo {
	var acc boundsAcc
	var totalArea, sumCx, sumCy float64
	var count int
	var avgCx, avgCy float64

	for _, b := range list {
		if b.Empty {
			continue
		}
		acc.add(b.MinX, b.MinY)
		acc.add(b.MaxX, b.MaxY)
		area := b.Width * b.Height
		if area > 0 {
			totalArea += area
			sumCx += b.Centroid[0] * area
			sumCy += b.Centroid[1] * area
		}
		avgCx += b.Centroid[0]
		avgCy += b.Centroid[1]
		count++
	}
	if !acc.has {
		return BoundsInfo{Empty: true}
	}
	var centroid [2]float64
	if totalArea > 1e-9 {
		centroid = [2]float64{sumCx / totalArea, sumCy / totalArea}
	} else if count > 0 {
		centroid = [2]float64{avgCx / float64(count), avgCy / float64(count)}
	} else {
		centroid = [2]float64{0.5 * (acc.minX + acc.maxX), 0.5 * (acc.minY + acc.maxY)}
	}
	return acc.finish(centroid)
}

func dryGrainsBounds(grains []DryGrain) BoundsInfo {
	if len(grains) == 0 {
		return BoundsInfo{Empty: true}
	}
	var acc boundsAcc
	var sumX, sumY float64
	for _, g := range grains {
		cx := float64(g.X) / float64(dryGrid)
		cy := float64(g.Y) / float64(dryGrid)
		rx := float64(max(g.Radius, g.RadiusX)) / float64(dryGrid)
		ry := float64(max(g.Radius, g.RadiusY)) / float64(dryGrid)
		if g.Angle != 0 {
			sin, cos := math.Sincos(float64(g.Angle) * math.Pi / (180 * float64(dryGrid)))
			erx := math.Hypot(rx*cos, ry*sin)
			ery := math.Hypot(rx*sin, ry*cos)
			rx, ry = erx, ery
		}
		acc.add(cx-rx, cy-ry)
		acc.add(cx+rx, cy+ry)
		sumX += cx
		sumY += cy
	}
	n := float64(len(grains))
	return acc.finish([2]float64{sumX / n, sumY / n})
}

func smudgeBounds(s *SmudgeBrush) BoundsInfo {
	if s == nil || s.Path == "" {
		return BoundsInfo{Empty: true}
	}
	b, err := PathBounds(s.Path)
	if err != nil || b.Empty {
		return BoundsInfo{Empty: true}
	}
	pad := s.Radius
	b.MinX -= pad
	b.MinY -= pad
	b.MaxX += pad
	b.MaxY += pad
	b.X = b.MinX
	b.Y = b.MinY
	b.Width = b.MaxX - b.MinX
	b.Height = b.MaxY - b.MinY
	return b
}

func operationBounds(op Operation) BoundsInfo {
	if op.Smudge != nil {
		return smudgeBounds(op.Smudge)
	}
	if op.Image != nil {
		return rasterImageBounds(op.Image)
	}
	if op.Symbol != nil && len(op.SymbolOps) > 0 {
		return symbolInstanceBounds(op)
	}
	if len(op.ArtBrushOps) > 0 {
		items := make([]BoundsInfo, 0, len(op.ArtBrushOps))
		for _, sub := range op.ArtBrushOps {
			if b := operationBounds(sub); !b.Empty {
				items = append(items, b)
			}
		}
		return UnionBounds(items...)
	}
	if len(op.BlendSteps) > 0 {
		items := make([]BoundsInfo, 0, len(op.BlendSteps))
		for _, sub := range op.BlendSteps {
			if b := operationBounds(sub); !b.Empty {
				items = append(items, b)
			}
		}
		return UnionBounds(items...)
	}
	if op.Ribbon != nil && (op.RibbonFillPath != "" || op.RibbonOutlinePath != "") {
		var items []BoundsInfo
		if op.RibbonFillPath != "" {
			if b, err := PathBounds(op.RibbonFillPath); err == nil && !b.Empty {
				items = append(items, b)
			}
		}
		if op.RibbonOutlinePath != "" {
			if b, err := PathBounds(op.RibbonOutlinePath); err == nil && !b.Empty {
				ow := op.Ribbon.OutlineWidth
				if ow <= 0 && op.Ribbon.DoubleLine {
					ow = 2.0
				}
				if ow > 0 {
					pad := ow * 0.5
					b.MinX -= pad
					b.MinY -= pad
					b.MaxX += pad
					b.MaxY += pad
					b.X, b.Y = b.MinX, b.MinY
					b.Width, b.Height = b.MaxX-b.MinX, b.MaxY-b.MinY
				}
				items = append(items, b)
			}
		}
		return UnionBounds(items...)
	}
	if op.Bubble != nil && op.BubblePath != "" {
		var items []BoundsInfo
		if b, err := PathBounds(op.BubblePath); err == nil && !b.Empty {
			ow := float64(op.Bubble.OutlineWidth)
			if ow <= 0 && op.Bubble.OutlineColor != "" {
				ow = 2.0
			}
			if ow > 0 {
				pad := ow * 0.5
				b.MinX -= pad
				b.MinY -= pad
				b.MaxX += pad
				b.MaxY += pad
				b.X, b.Y = b.MinX, b.MinY
				b.Width, b.Height = b.MaxX-b.MinX, b.MaxY-b.MinY
			}
			items = append(items, b)
		}
		if op.Text != nil && op.Path != "" {
			if tb, err := PathBounds(op.Path); err == nil && !tb.Empty {
				items = append(items, tb)
			}
		}
		return UnionBounds(items...)
	}
	if len(op.DryGrains) > 0 {
		return dryGrainsBounds(op.DryGrains)
	}
	if len(op.PressureSpans) > 0 {
		items := make([]BoundsInfo, 0, len(op.PressureSpans))
		for _, span := range op.PressureSpans {
			if span.Path == "" {
				continue
			}
			if b, err := PathBounds(span.Path); err == nil && !b.Empty {
				items = append(items, b)
			}
		}
		return UnionBounds(items...)
	}
	if op.Path == "" {
		return BoundsInfo{Empty: true}
	}
	b, err := PathBounds(op.Path)
	if err != nil {
		return BoundsInfo{Empty: true}
	}
	if op.Stroke > 0 && !b.Empty {
		pad := float64(op.Stroke) * 0.5
		b.MinX -= pad
		b.MinY -= pad
		b.MaxX += pad
		b.MaxY += pad
		b.X = b.MinX
		b.Y = b.MinY
		b.Width = b.MaxX - b.MinX
		b.Height = b.MaxY - b.MinY
	} else if op.Text != nil && !b.Empty && (op.Text.OutlineWidth > 0 || op.Text.OutlineColor != "") {
		ow := float64(op.Text.OutlineWidth)
		if ow <= 0 {
			ow = 2.0
		}
		pad := ow * 0.5
		b.MinX -= pad
		b.MinY -= pad
		b.MaxX += pad
		b.MaxY += pad
		b.X = b.MinX
		b.Y = b.MinY
		b.Width = b.MaxX - b.MinX
		b.Height = b.MaxY - b.MinY
	}
	return b
}

// InspectGeometry computes bounds for every shape, every frozen mark, and every layer in rev.
func InspectGeometry(rev Revision) GeometryReport {
	report := GeometryReport{
		Canvas: [2]int{rev.Width, rev.Height},
		Shapes: make(map[string]BoundsInfo, len(rev.Shapes)),
		Layers: make([]LayerBoundsInfo, 0, len(rev.Layers)),
	}
	for id, shape := range rev.Shapes {
		b, err := PathBounds(shape.Path)
		if err != nil {
			report.Shapes[id] = BoundsInfo{Empty: true}
			continue
		}
		report.Shapes[id] = b
	}

	frozenByID := make(map[string]Operation, len(rev.Frozen))
	for _, op := range rev.Frozen {
		frozenByID[op.ID] = op
	}

	for _, layer := range rev.Layers {
		info := LayerBoundsInfo{
			ID:    layer.ID,
			Name:  layer.Name,
			Marks: make(map[string]BoundsInfo, len(layer.Marks)),
		}
		markBoundsList := make([]BoundsInfo, 0, len(layer.Marks))
		for _, mark := range layer.Marks {
			var b BoundsInfo
			if op, ok := frozenByID[mark.ID]; ok {
				b = operationBounds(op)
			} else {
				if mark.Smudge != nil {
					b = smudgeBounds(mark.Smudge)
				} else if mark.Image != nil {
					b = rasterImageBounds(mark.Image)
				} else {
					path := mark.OverridePath
					if path == "" {
						path = mark.Path
					}
					if path == "" && mark.Speedlines != nil {
						if compiled, err := mark.Speedlines.CompilePath(); err == nil {
							path = compiled
						}
					}
					if path == "" && mark.Text != nil {
						if compiled, err := mark.Text.CompilePath(); err == nil {
							path = compiled
						}
					}
					if path == "" && mark.Ribbon != nil {
						if fillP, outP, err := mark.Ribbon.CompilePaths(); err == nil {
							if fillP != "" {
								path = fillP
							} else {
								path = outP
							}
						}
					}
					if path == "" && mark.Bubble != nil {
						if bp, err := mark.Bubble.CompilePath(nil); err == nil {
							path = bp
						}
					}
					if path == "" && mark.Source != "" {
						if shape, ok := rev.Shapes[mark.Source]; ok {
							path = shape.Path
						}
					}
					if path != "" {
						if pb, err := PathBounds(path); err == nil {
							b = pb
						} else {
							b = BoundsInfo{Empty: true}
						}
					} else {
						b = BoundsInfo{Empty: true}
					}
				}
			}
			info.Marks[mark.ID] = b
			if !b.Empty {
				markBoundsList = append(markBoundsList, b)
			}
		}
		info.Bounds = UnionBounds(markBoundsList...)
		report.Layers = append(report.Layers, info)
	}
	return report
}
