package pilot

import (
	"context"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	vector "dezirobroso/internal/pilot/rastervector"
)

type point struct{ x, y float32 }

func (p point) add(q point) point   { return point{p.x + q.x, p.y + q.y} }
func (p point) sub(q point) point   { return point{p.x - q.x, p.y - q.y} }
func (p point) mul(f float32) point { return point{p.x * f, p.y * f} }

type segment struct {
	kind   string
	points [3]point
}

const BrushCoordinateLimit = MaxCanvasDimension

// Generated paths include the brush footprint beyond its input points.
const PathCoordinateLimit = BrushCoordinateLimit + max(maxPressureWidth/2, (maxHatchLineLength+maxHatchLineWidth)/2)
const MaxStrokeWidth = 128
const MaxStrokeDashEntries = 16

const (
	StrokeCapRound  = "round"
	StrokeCapButt   = "butt"
	StrokeCapSquare = "square"

	StrokeJoinRound = "round"
	StrokeJoinMiter = "miter"
	StrokeJoinBevel = "bevel"

	FillRuleNonZero = "nonzero"
	FillRuleEvenOdd = "evenodd"
)

// ValidateStrokeStyle validates stroke cap, join, and dash pattern fields.
func ValidateStrokeStyle(capStyle, joinStyle string, dash []float32) error {
	switch capStyle {
	case "", StrokeCapRound, StrokeCapButt, StrokeCapSquare:
	default:
		return fmt.Errorf("unsupported stroke_cap %q", capStyle)
	}
	switch joinStyle {
	case "", StrokeJoinRound, StrokeJoinMiter, StrokeJoinBevel:
	default:
		return fmt.Errorf("unsupported stroke_join %q", joinStyle)
	}
	if len(dash) > MaxStrokeDashEntries {
		return fmt.Errorf("stroke_dash has more than %d entries", MaxStrokeDashEntries)
	}
	for i, d := range dash {
		if math.IsNaN(float64(d)) || math.IsInf(float64(d), 0) || d <= 0 || float64(d) > PathCoordinateLimit {
			return fmt.Errorf("stroke_dash[%d] must be > 0 and finite", i)
		}
	}
	return nil
}

// ValidateFillRule validates fill_rule ("", "nonzero", "evenodd").
func ValidateFillRule(rule string) error {
	switch rule {
	case "", FillRuleNonZero, FillRuleEvenOdd:
		return nil
	default:
		return fmt.Errorf("unsupported fill_rule %q", rule)
	}
}

func pathPointCount(kind string) int {
	switch kind {
	case "M", "L":
		return 1
	case "Q":
		return 2
	case "C":
		return 3
	case "Z":
		return 0
	default:
		return -1
	}
}

func parsePath(path string) ([]segment, error) {
	return parseContours(path, false)
}

func parseContours(path string, allowOpen bool) ([]segment, error) {
	tokens := strings.Fields(path)
	var segments []segment
	open := false
	var start, pen point
	for len(tokens) > 0 {
		kind := tokens[0]
		if kind == "A" {
			if !open || len(tokens) < 8 {
				return nil, fmt.Errorf("unexpected path command %q", kind)
			}
			var vals [7]float64
			for i := range 7 {
				v, err := strconv.ParseFloat(tokens[1+i], 64)
				if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
					return nil, fmt.Errorf("invalid arc parameter near %q", tokens[1+i])
				}
				vals[i] = v
			}
			rx, ry, rot, largeFlag, sweepFlag, x2, y2 := vals[0], vals[1], vals[2], vals[3], vals[4], vals[5], vals[6]
			if math.Abs(rx) > PathCoordinateLimit || math.Abs(ry) > PathCoordinateLimit ||
				!validPathPoint(x2, y2) {
				return nil, fmt.Errorf("invalid arc coordinates near %q", tokens[1])
			}
			if (largeFlag != 0 && largeFlag != 1) || (sweepFlag != 0 && sweepFlag != 1) {
				return nil, fmt.Errorf("arc flags must be 0 or 1")
			}
			arcSegs, err := arcToCubicSegments(float64(pen.x), float64(pen.y), rx, ry, rot, largeFlag == 1, sweepFlag == 1, x2, y2)
			if err != nil {
				return nil, err
			}
			segments = append(segments, arcSegs...)
			pen = point{float32(x2), float32(y2)}
			open = true
			tokens = tokens[8:]
			continue
		}
		size := pathPointCount(kind)
		if size < 0 {
			return nil, fmt.Errorf("unsupported path command %q", kind)
		}
		if (kind == "M" && open && !allowOpen) || (kind != "M" && !open) || len(tokens) < 1+size*2 {
			return nil, fmt.Errorf("unexpected path command %q", kind)
		}
		seg := segment{kind: kind}
		for i := range size {
			x, xErr := strconv.ParseFloat(tokens[1+2*i], 32)
			y, yErr := strconv.ParseFloat(tokens[2+2*i], 32)
			if xErr != nil || yErr != nil || !(math.Abs(x) <= PathCoordinateLimit && math.Abs(y) <= PathCoordinateLimit) {
				return nil, fmt.Errorf("invalid path coordinates near %q", tokens[1+2*i])
			}
			seg.points[i] = point{float32(x), float32(y)}
		}
		switch kind {
		case "M":
			start, pen = seg.points[0], seg.points[0]
		case "L":
			pen = seg.points[0]
		case "Q":
			pen = seg.points[1]
		case "C":
			pen = seg.points[2]
		case "Z":
			pen = start
		}
		segments = append(segments, seg)
		open = kind != "Z"
		tokens = tokens[1+size*2:]
	}
	if (open && !allowOpen) || len(segments) == 0 {
		return nil, fmt.Errorf("path must contain closed contours")
	}
	return segments, nil
}

func pathMask(path string, stroke float32, width, height int) (*image.Alpha16, error) {
	segments, err := parseContours(path, stroke > 0)
	if err != nil {
		return nil, err
	}
	return rasterizeSegments(segments, stroke, width, height), nil
}

func rasterizeSegments(segments []segment, stroke float32, width, height int) *image.Alpha16 {
	var raster vector.Rasterizer
	mask := image.NewAlpha16(image.Rect(0, 0, width, height))
	samples := rasterizeCoverage(&raster, mask.Rect.Size(), segments, stroke)
	writeAlpha16(mask.Pix, samples)
	return mask
}

func writeAlpha16(pix []byte, samples []uint32) {
	for i, sample := range samples {
		binary.BigEndian.PutUint16(pix[2*i:2*i+2], uint16(sample))
	}
}

func rasterizeCoverage(z *vector.Rasterizer, size image.Point, segments []segment, stroke float32) []uint32 {
	return rasterizeCoverageOptions(z, size, segments, stroke, "", "", nil, "")
}

func rasterizeCoverageOptions(z *vector.Rasterizer, size image.Point, segments []segment, stroke float32, capStyle, joinStyle string, dash []float32, fillRule string) []uint32 {
	z.Reset(size.X, size.Y)
	if stroke > 0 {
		strokeContoursStyled(z, segments, stroke/2, capStyle, joinStyle, dash)
		return z.Coverage16()
	}
	for _, seg := range segments {
		a, b, c := seg.points[0], seg.points[1], seg.points[2]
		switch seg.kind {
		case "M":
			z.MoveTo(a.x, a.y)
		case "L":
			z.LineTo(a.x, a.y)
		case "Q":
			z.QuadTo(a.x, a.y, b.x, b.y)
		case "C":
			z.CubeTo(a.x, a.y, b.x, b.y, c.x, c.y)
		case "Z":
			z.ClosePath()
		}
	}
	if fillRule == FillRuleEvenOdd {
		return z.Coverage16EvenOdd()
	}
	return z.Coverage16()
}

func scaleStrokeDash(dash []float32, scale int) []float32 {
	if len(dash) == 0 || scale <= 1 {
		return dash
	}
	f := float32(scale)
	out := make([]float32, len(dash))
	for i, d := range dash {
		out[i] = d * f
	}
	return out
}

// RasterizeShapeMask returns the same fill coverage used for drawing clips.
func (rev Revision) RasterizeShapeMask(id string) (*image.Alpha16, error) {
	if !supportedCanvas(rev.Width, rev.Height) {
		return nil, fmt.Errorf("E_RENDER: unsupported pixel guard canvas")
	}
	shape, ok := rev.Shapes[id]
	if !ok {
		return nil, fmt.Errorf("E_ID: pixel guard mask shape %q is absent from the baseline", id)
	}
	mask, err := pathMask(shape.Path, 0, rev.Width, rev.Height)
	if err != nil {
		return nil, fmt.Errorf("E_RENDER: pixel guard mask %q: %w", id, err)
	}
	return mask, nil
}

type contourSink interface {
	MoveTo(float32, float32)
	LineTo(float32, float32)
	ClosePath()
}

// curveFlattenSteps computes an adaptive subdivision count (minimum 32)
// proportional to the scaled curve control-polygon length.
func curveFlattenSteps(seg segment, from point) int {
	a, b, c := seg.points[0], seg.points[1], seg.points[2]
	var ctrlLen float64
	if seg.kind == "Q" {
		ctrlLen = math.Hypot(float64(a.x-from.x), float64(a.y-from.y)) +
			math.Hypot(float64(b.x-a.x), float64(b.y-a.y))
	} else {
		ctrlLen = math.Hypot(float64(a.x-from.x), float64(a.y-from.y)) +
			math.Hypot(float64(b.x-a.x), float64(b.y-a.y)) +
			math.Hypot(float64(c.x-b.x), float64(c.y-b.y))
	}
	steps := int(math.Ceil(ctrlLen / 4.0))
	if steps < 32 {
		return 32
	}
	if steps > 1024 {
		return 1024
	}
	return steps
}

// Polygonal strips and round joins share one winding so overlaps cover once.
func strokeContours(z contourSink, segments []segment, radius float32) {
	var start, pen point
	for _, seg := range segments {
		a, b, c := seg.points[0], seg.points[1], seg.points[2]
		switch seg.kind {
		case "M":
			start, pen = a, a
			disc(z, pen, radius)
		case "L":
			strokeEdge(z, pen, a, radius)
			pen = a
		case "Q", "C":
			from := pen
			steps := curveFlattenSteps(seg, from)
			for i := 1; i <= steps; i++ {
				t := float32(i) / float32(steps)
				s := 1 - t
				p := from.mul(s * s).add(a.mul(2 * s * t)).add(b.mul(t * t))
				if seg.kind == "C" {
					p = from.mul(s * s * s).add(a.mul(3 * s * s * t)).add(b.mul(3 * s * t * t)).add(c.mul(t * t * t))
				}
				strokeEdge(z, pen, p, radius)
				pen = p
			}
		case "Z":
			strokeEdge(z, pen, start, radius)
		}
	}
}

type strokeSubpath struct {
	pts    []point
	closed bool
}

func flattenStrokeSubpaths(segments []segment) []strokeSubpath {
	var subpaths []strokeSubpath
	var cur *strokeSubpath
	var start, pen point

	pushPt := func(p point) {
		if cur == nil {
			return
		}
		if len(cur.pts) == 0 || cur.pts[len(cur.pts)-1] != p {
			cur.pts = append(cur.pts, p)
		}
	}

	for _, seg := range segments {
		a, b, c := seg.points[0], seg.points[1], seg.points[2]
		switch seg.kind {
		case "M":
			subpaths = append(subpaths, strokeSubpath{pts: []point{a}})
			cur = &subpaths[len(subpaths)-1]
			start, pen = a, a
		case "L":
			pushPt(a)
			pen = a
		case "Q", "C":
			from := pen
			steps := curveFlattenSteps(seg, from)
			for i := 1; i <= steps; i++ {
				t := float32(i) / float32(steps)
				s := 1 - t
				p := from.mul(s * s).add(a.mul(2 * s * t)).add(b.mul(t * t))
				if seg.kind == "C" {
					p = from.mul(s * s * s).add(a.mul(3 * s * s * t)).add(b.mul(3 * s * t * t)).add(c.mul(t * t * t))
				}
				pushPt(p)
				pen = p
			}
		case "Z":
			if cur != nil {
				cur.closed = true
				if len(cur.pts) > 1 && cur.pts[len(cur.pts)-1] == cur.pts[0] {
					cur.pts = cur.pts[:len(cur.pts)-1]
				}
			}
			pen = start
		}
	}
	return subpaths
}

func dashSubpaths(subpaths []strokeSubpath, dash []float32) []strokeSubpath {
	pattern := dash
	if len(pattern)%2 == 1 {
		pattern = append(slices.Clone(dash), dash...)
	}
	var out []strokeSubpath
	for _, sp := range subpaths {
		if len(sp.pts) == 0 {
			continue
		}
		if len(sp.pts) == 1 {
			out = append(out, strokeSubpath{pts: []point{sp.pts[0]}, closed: false})
			continue
		}
		pts := sp.pts
		if sp.closed {
			pts = append(slices.Clone(sp.pts), sp.pts[0])
		}
		patIdx := 0
		patRem := float64(pattern[0])
		drawing := true
		var cur []point
		if drawing {
			cur = []point{pts[0]}
		}
		for i := 1; i < len(pts); i++ {
			a, b := pts[i-1], pts[i]
			segLen := math.Hypot(float64(b.x-a.x), float64(b.y-a.y))
			if segLen == 0 {
				continue
			}
			pos := 0.0
			for pos < segLen {
				step := min(patRem, segLen-pos)
				pos += step
				patRem -= step
				t := float32(pos / segLen)
				p := point{a.x + t*(b.x-a.x), a.y + t*(b.y-a.y)}
				if drawing {
					if len(cur) == 0 {
						cur = append(cur, p)
					} else if cur[len(cur)-1] != p {
						cur = append(cur, p)
					}
				}
				if patRem <= 1e-6 {
					if drawing && len(cur) > 0 {
						out = append(out, strokeSubpath{pts: cur, closed: false})
						cur = nil
					}
					patIdx = (patIdx + 1) % len(pattern)
					patRem = float64(pattern[patIdx])
					drawing = !drawing
					if drawing && pos < segLen {
						cur = []point{p}
					}
				}
			}
		}
		if drawing && len(cur) > 0 {
			out = append(out, strokeSubpath{pts: cur, closed: false})
		}
	}
	return out
}

func strokeContoursStyled(z contourSink, segments []segment, radius float32, capStyle, joinStyle string, dash []float32) {
	if (capStyle == "" || capStyle == StrokeCapRound) &&
		(joinStyle == "" || joinStyle == StrokeJoinRound) &&
		len(dash) == 0 {
		strokeContours(z, segments, radius)
		return
	}
	if capStyle == "" {
		capStyle = StrokeCapRound
	}
	if joinStyle == "" {
		joinStyle = StrokeJoinRound
	}
	subpaths := flattenStrokeSubpaths(segments)
	if len(dash) > 0 {
		subpaths = dashSubpaths(subpaths, dash)
	}
	for _, sp := range subpaths {
		strokeOneSubpath(z, sp, radius, capStyle, joinStyle)
	}
}

func strokeOneSubpath(z contourSink, sp strokeSubpath, radius float32, capStyle, joinStyle string) {
	n := len(sp.pts)
	if n == 0 {
		return
	}
	if n == 1 {
		p := sp.pts[0]
		switch capStyle {
		case StrokeCapRound:
			disc(z, p, radius)
		case StrokeCapSquare:
			positivePolygon(z,
				point{p.x - radius, p.y - radius},
				point{p.x + radius, p.y - radius},
				point{p.x + radius, p.y + radius},
				point{p.x - radius, p.y + radius},
			)
		}
		return
	}

	edgeCount := n - 1
	if sp.closed {
		edgeCount = n
	}
	type edgeInfo struct {
		from, to point
		dir      point // unit direction from->to
		normal   point // left normal * radius
	}
	edges := make([]edgeInfo, 0, edgeCount)
	for i := range edgeCount {
		a := sp.pts[i]
		b := sp.pts[(i+1)%n]
		d := b.sub(a)
		length := float32(math.Hypot(float64(d.x), float64(d.y)))
		if length == 0 {
			continue
		}
		dir := d.mul(1 / length)
		norm := point{dir.y, -dir.x}.mul(radius)
		edges = append(edges, edgeInfo{from: a, to: b, dir: dir, normal: norm})
	}
	if len(edges) == 0 {
		strokeOneSubpath(z, strokeSubpath{pts: []point{sp.pts[0]}}, radius, capStyle, joinStyle)
		return
	}

	// Emit segment quads.
	for _, e := range edges {
		positivePolygon(z, e.from.add(e.normal), e.to.add(e.normal), e.to.sub(e.normal), e.from.sub(e.normal))
	}

	// Emit end caps for open subpaths.
	if !sp.closed {
		first := edges[0]
		last := edges[len(edges)-1]
		switch capStyle {
		case StrokeCapRound:
			disc(z, first.from, radius)
			disc(z, last.to, radius)
		case StrokeCapSquare:
			extStart := first.dir.mul(-radius)
			positivePolygon(z,
				first.from.add(extStart).add(first.normal),
				first.from.add(first.normal),
				first.from.sub(first.normal),
				first.from.add(extStart).sub(first.normal),
			)
			extEnd := last.dir.mul(radius)
			positivePolygon(z,
				last.to.add(last.normal),
				last.to.add(extEnd).add(last.normal),
				last.to.add(extEnd).sub(last.normal),
				last.to.sub(last.normal),
			)
		}
	}

	// Emit joins between adjacent edges.
	joinCount := len(edges) - 1
	if sp.closed {
		joinCount = len(edges)
	}
	const miterLimit = 4.0
	for i := range joinCount {
		e1 := edges[i]
		e2 := edges[(i+1)%len(edges)]
		v := e1.to
		switch joinStyle {
		case StrokeJoinRound:
			disc(z, v, radius)
		case StrokeJoinBevel, StrokeJoinMiter:
			// Cross product determines which side is the outer bend.
			cross := float64(e1.dir.x)*float64(e2.dir.y) - float64(e1.dir.y)*float64(e2.dir.x)
			if math.Abs(cross) <= 1e-6 {
				continue
			}
			var n1, n2 point
			if cross > 0 {
				// Outer side is the +normal side.
				n1, n2 = e1.normal, e2.normal
			} else {
				// Outer side is the -normal side.
				n1, n2 = e1.normal.mul(-1), e2.normal.mul(-1)
			}
			p1, p2 := v.add(n1), v.add(n2)
			if joinStyle == StrokeJoinMiter {
				// Compute intersection of line(p1, e1.dir) and line(p2, e2.dir).
				denom := float64(e1.dir.x)*float64(e2.dir.y) - float64(e1.dir.y)*float64(e2.dir.x)
				if math.Abs(denom) > 1e-6 {
					dp := p2.sub(p1)
					t := (float64(dp.x)*float64(e2.dir.y) - float64(dp.y)*float64(e2.dir.x)) / denom
					miter := point{p1.x + float32(t)*e1.dir.x, p1.y + float32(t)*e1.dir.y}
					miterDist := math.Hypot(float64(miter.x-v.x), float64(miter.y-v.y))
					if miterDist <= miterLimit*float64(radius) {
						positivePolygon(z, v, p1, miter, p2)
						continue
					}
				}
			}
			positivePolygon(z, v, p1, p2)
		}
	}
}

func positivePolygon(z contourSink, points ...point) {
	if len(points) < 3 {
		return
	}
	var area float64
	for i := range points {
		j := (i + 1) % len(points)
		area += float64(points[i].x)*float64(points[j].y) - float64(points[j].x)*float64(points[i].y)
	}
	if area == 0 {
		return
	}
	if area < 0 {
		z.MoveTo(points[len(points)-1].x, points[len(points)-1].y)
		for i := len(points) - 2; i >= 0; i-- {
			z.LineTo(points[i].x, points[i].y)
		}
		z.ClosePath()
		return
	}
	polygon(z, points...)
}

func strokeEdge(z contourSink, from, to point, radius float32) {
	d := to.sub(from)
	length := float32(math.Hypot(float64(d.x), float64(d.y)))
	if length == 0 {
		return
	}
	n := point{d.y, -d.x}.mul(radius / length)
	polygon(z, from.add(n), to.add(n), to.sub(n), from.sub(n))
	disc(z, to, radius)
}

func disc(z contourSink, center point, radius float32) {
	var pts [12]point
	for i := range pts {
		a := 2 * math.Pi * float64(i) / float64(len(pts))
		pts[i] = center.add(point{float32(math.Cos(a)), float32(math.Sin(a))}.mul(radius))
	}
	polygon(z, pts[:]...)
}

func polygon(z contourSink, points ...point) {
	z.MoveTo(points[0].x, points[0].y)
	for _, p := range points[1:] {
		z.LineTo(p.x, p.y)
	}
	z.ClosePath()
}

// Render replays one snapshot. An optional layer ID isolates one drawing layer.
func Render(rev Revision, mode, layerID string) (*image.NRGBA, error) {
	return RenderContext(context.Background(), rev, mode, layerID)
}

// RenderContext replays a snapshot and discards unfinished pixels on cancellation.
func RenderContext(ctx context.Context, rev Revision, mode, layerID string) (*image.NRGBA, error) {
	return RenderAtScale(ctx, rev, mode, layerID, 1)
}

// RenderAtScale rerasterizes a drawing mode on a denser output grid.
func RenderAtScale(ctx context.Context, rev Revision, mode, layerID string, scale int) (*image.NRGBA, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := rev.CheckRender(mode, layerID); err != nil {
		return nil, err
	}
	if mode == "layout" && layerID == "" {
		if scale != 1 {
			return nil, fmt.Errorf("layout requires raster scale 1")
		}
		return renderLayout(ctx, rev)
	}
	if layerID != "" {
		return renderDrawingWithOptions(ctx, rev, mode, scale, func(layer Layer, _ int) bool {
			return selectsLayer(layer, layerID)
		}, layerRenderOptions{applyLayerEffects: true, applyLayerOpacity: true, applyClipToBelow: false})
	}
	return renderDrawingAtScale(ctx, rev, mode, scale, func(layer Layer, _ int) bool {
		return selectsLayer(layer, layerID) && !rev.isLayerEffectivelyHidden(layer)
	})
}

const MaxRasterExportScale = 4

func checkRasterScale(rev Revision, scale int) error {
	if scale < 1 || scale > MaxRasterExportScale || !supportedCanvas(rev.Width*scale, rev.Height*scale) {
		return fmt.Errorf("E_RESOURCE_LIMIT: raster scale must be 1 to %d and output dimensions at most %d pixels",
			MaxRasterExportScale, MaxCanvasDimension)
	}
	return nil
}

// RenderDrawingAtScale replays the full drawing into a denser output grid.
func RenderDrawingAtScale(ctx context.Context, rev Revision, layerID string, scale int) (*image.NRGBA, error) {
	return RenderAtScale(ctx, rev, "full", layerID, scale)
}

// CheckRender validates the frozen bindings needed for the requested output.
func (rev Revision) CheckRender(mode, layerID string) error {
	if mode == "layout" && layerID == "" {
		if !supportedCanvas(rev.Width, rev.Height) || rev.Profile != RenderProfile {
			return fmt.Errorf("E_STALE: unsupported canvas or rendering profile")
		}
		return rev.validateBrief()
	}
	if mode != "full" && mode != "lineart" && mode != "base" {
		return fmt.Errorf("unsupported render mode %q", mode)
	}
	if err := rev.validatePaintStudy(); err != nil {
		return fmt.Errorf("E_STALE: %w", err)
	}
	if layerID != "" && !slices.ContainsFunc(rev.Layers, func(layer Layer) bool { return layer.ID == layerID }) {
		return fmt.Errorf("drawing layer %q not found", layerID)
	}
	err := rev.checkDrawing(func(layer Layer, mark Mark) bool {
		return selectsLayer(layer, layerID) && rev.drawsInMode(mark, mode)
	})
	if err != nil {
		return fmt.Errorf("E_STALE: %w", err)
	}
	return nil
}

func selectsLayer(layer Layer, id string) bool {
	return (id == "" && !layer.ReferenceOnly) || layer.ID == id
}

func (rev Revision) drawsInMode(mark Mark, mode string) bool {
	switch mode {
	case "lineart":
		return mark.Stage == Lineart || (rev.Brief.PaintStudy == nil && mark.Stage == Base && mark.Source != "")
	case "base":
		return mark.Stage != Shade
	default:
		return true
	}
}

type layerRenderOptions struct {
	applyLayerEffects bool
	applyLayerOpacity bool
	applyClipToBelow  bool
}

// renderDrawing takes an already checked revision and preserves its operation order.
func renderDrawing(ctx context.Context, rev Revision, mode string, selectMark func(Layer, int) bool) (*image.NRGBA, error) {
	return renderDrawingAtScale(ctx, rev, mode, 1, selectMark)
}

func renderDrawingAtScale(ctx context.Context, rev Revision, mode string, scale int, selectMark func(Layer, int) bool) (*image.NRGBA, error) {
	return renderDrawingWithOptions(ctx, rev, mode, scale, selectMark, layerRenderOptions{
		applyLayerEffects: true,
		applyLayerOpacity: true,
		applyClipToBelow:  true,
	})
}

// renderLayerIsolatedAtScale renders one layer's marks with its own blur/texture
// but without applying layer opacity or clip_to_below, for ORA/PSD export where
// those attributes live in layer metadata.
func renderLayerIsolatedAtScale(ctx context.Context, rev Revision, layerID string, scale int) (*image.NRGBA, error) {
	return renderDrawingWithOptions(ctx, rev, "full", scale, func(item Layer, _ int) bool {
		return item.ID == layerID
	}, layerRenderOptions{
		applyLayerEffects: true,
		applyLayerOpacity: false,
		applyClipToBelow:  false,
	})
}

func renderDrawingWithOptions(ctx context.Context, rev Revision, mode string, scale int, selectMark func(Layer, int) bool, opts layerRenderOptions) (*image.NRGBA, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := checkRasterScale(rev, scale); err != nil {
		return nil, err
	}
	canvas := image.NewRGBA64(image.Rect(0, 0, rev.Width*scale, rev.Height*scale))
	pass := rasterPass{scale: scale}
	groupsByID := indexLayerGroups(rev.Groups)
	useGroups := len(rev.Groups) > 0 && opts.applyLayerOpacity && mode != "lineart"

	lastClipIdx := -1
	if opts.applyClipToBelow {
		for i, layer := range rev.Layers {
			if layer.ClipToBelow {
				lastClipIdx = i
			}
		}
	}

	// Plan every layer first: its first frozen operation index and whether it
	// composites through an offscreen buffer.
	type layerPlan struct {
		start           int
		offscreen       bool
		syncOffscreen   bool
		needClipCapture bool
	}
	plans := make([]layerPlan, len(rev.Layers))
	var offscreen []int
	index := 0
	for layerIdx, layer := range rev.Layers {
		needClipCapture := opts.applyClipToBelow && layerIdx < lastClipIdx && !layer.ClipToBelow
		layerNeedsOffscreen := false
		if opts.applyLayerEffects && (layer.BlurRadius > 0 || (layer.Texture != nil && layer.Texture.Strength > 0) ||
			!layer.ColorAdjust.IsZero() || len(layer.Effects) > 0 || layer.Mask != nil ||
			!layer.LineartTint.IsZero() || layer.Symmetry != nil || layer.Warp != nil) {
			layerNeedsOffscreen = true
		}
		if opts.applyLayerOpacity && layer.opacity() < 65535 {
			layerNeedsOffscreen = true
		}
		if !isNormalBlend(layer.BlendMode) && opts.applyLayerOpacity {
			layerNeedsOffscreen = true
		}
		if layer.ClipToBelow && opts.applyClipToBelow {
			layerNeedsOffscreen = true
		}
		if needClipCapture {
			layerNeedsOffscreen = true
		}
		if layer.hasEraseMark() && mode != "lineart" {
			layerNeedsOffscreen = true
		}
		markLightWrap := false
		for _, m := range layer.Marks {
			if effectsNeedUnderneath(m.Effects) {
				markLightWrap = true
				break
			}
		}
		syncOffscreen := layerNeedsOffscreen && markLightWrap && mode != "lineart"
		plans[layerIdx] = layerPlan{
			start:           index,
			offscreen:       layerNeedsOffscreen,
			syncOffscreen:   syncOffscreen,
			needClipCapture: needClipCapture,
		}
		if layerNeedsOffscreen && !syncOffscreen {
			offscreen = append(offscreen, layerIdx)
		}
		index += len(layer.Marks)
	}

	// Offscreen layers do not read the canvas, so their marks and layer
	// effects render concurrently into pooled buffers. The canvas is still
	// composited strictly bottom-to-top below, so the output is bit-identical
	// to the sequential renderer.
	pipe := startOffscreenLayers(ctx, rev, mode, scale, selectMark, opts, canvas.Bounds(), offscreen, func(layerIdx int) int {
		return plans[layerIdx].start
	})
	defer pipe.stop()

	type groupFrame struct {
		group      LayerGroup
		buf        *image.RGBA64
		clipBase   *image.RGBA64
		clipBounds image.Rectangle
	}
	var groupStack []groupFrame
	var topClipBase *image.RGBA64
	var topClipBounds image.Rectangle
	defer func() {
		if topClipBase != nil {
			putRGBA64(topClipBase, topClipBounds)
		}
		for i := range groupStack {
			if groupStack[i].clipBase != nil {
				putRGBA64(groupStack[i].clipBase, groupStack[i].clipBounds)
			}
			if groupStack[i].buf != nil {
				putRGBA64(groupStack[i].buf, groupStack[i].buf.Rect)
			}
		}
	}()

	ensureTarget := func() *image.RGBA64 {
		if len(groupStack) == 0 {
			return canvas
		}
		top := &groupStack[len(groupStack)-1]
		if top.buf == nil {
			top.buf = getRGBA64(canvas.Bounds())
		}
		return top.buf
	}
	getClipBase := func() *image.RGBA64 {
		if len(groupStack) == 0 {
			return topClipBase
		}
		return groupStack[len(groupStack)-1].clipBase
	}
	setClipBase := func(buf *image.RGBA64, b image.Rectangle) {
		if len(groupStack) == 0 {
			if topClipBase != nil {
				putRGBA64(topClipBase, topClipBounds)
			}
			topClipBase, topClipBounds = buf, b
			return
		}
		top := &groupStack[len(groupStack)-1]
		if top.clipBase != nil {
			putRGBA64(top.clipBase, top.clipBounds)
		}
		top.clipBase, top.clipBounds = buf, b
	}
	snapshotUnderneath := func(stackDepth int) (*image.RGBA64, bool) {
		if stackDepth <= 0 {
			return canvas, false
		}
		hasNonNil := false
		for i := range stackDepth {
			if groupStack[i].buf != nil {
				hasNonNil = true
				break
			}
		}
		if !hasNonNil {
			return canvas, false
		}
		snap := getRGBA64(canvas.Bounds())
		copy(snap.Pix, canvas.Pix)
		for i := range stackDepth {
			if groupStack[i].buf == nil {
				continue
			}
			active := rgba64AlphaBounds(groupStack[i].buf)
			if !active.Empty() {
				g := groupStack[i].group
				groupCS := effectiveColorSpaceForGroup(g.ID, groupsByID, rev.Brief.ColorSpace)
				compositeOffscreenLayerInSpace(snap, groupStack[i].buf, active, g.opacity(), g.BlendMode, groupCS, nil)
			}
		}
		return snap, true
	}
	closeGroupsTo := func(targetLen int) error {
		for len(groupStack) > targetLen {
			frame := groupStack[len(groupStack)-1]
			groupStack = groupStack[:len(groupStack)-1]
			if frame.clipBase != nil {
				putRGBA64(frame.clipBase, frame.clipBounds)
			}
			if frame.buf == nil {
				continue
			}
			g := frame.group
			active := rgba64AlphaBounds(frame.buf)
			buf := frame.buf
			pooled := true
			if !active.Empty() && g.hasPostProcess() {
				var under *image.RGBA64
				var ownedUnder bool
				if g.needsUnderneath() {
					under, ownedUnder = snapshotUnderneath(len(groupStack))
				}
				var err error
				buf, active, pooled, err = applyBufferPostProcessingWithUnderneath(
					ctx, buf, active, pooled,
					g.BlurRadius, nil, g.ColorAdjust,
					g.LineartTint, g.Symmetry, g.Warp,
					g.Mask, g.Effects, under, rev.Width, rev.Height, scale,
				)
				if ownedUnder {
					putRGBA64(under, under.Rect)
				}
				if err != nil {
					if pooled {
						putRGBA64(buf, buf.Rect)
					}
					return fmt.Errorf("group %q: %w", g.ID, err)
				}
			}
			if !active.Empty() {
				groupCS := effectiveColorSpaceForGroup(g.ID, groupsByID, rev.Brief.ColorSpace)
				parentTarget := ensureTarget()
				compositeOffscreenLayerInSpace(parentTarget, buf, active, g.opacity(), g.BlendMode, groupCS, nil)
			}
			if pooled {
				putRGBA64(buf, active)
			}
		}
		return nil
	}

	transitionGroups := func(groupID string) error {
		if !useGroups {
			return nil
		}
		chain := groupChain(groupID, groupsByID)
		lcp := 0
		for lcp < len(groupStack) && lcp < len(chain) && groupStack[lcp].group.ID == chain[lcp] {
			lcp++
		}
		if err := closeGroupsTo(lcp); err != nil {
			return err
		}
		for _, gid := range chain[lcp:] {
			groupStack = append(groupStack, groupFrame{group: groupsByID[gid]})
		}
		return nil
	}

	for layerIdx, layer := range rev.Layers {
		plan := plans[layerIdx]

		effCS := ""
		if mode != "lineart" {
			effCS = effectiveColorSpaceForLayer(layer, groupsByID, rev.Brief.ColorSpace)
		}

		// Fast path directly onto target when all layer compositing properties are default.
		if !plan.offscreen {
			var target *image.RGBA64
			pass.colorSpace = effCS
			index := plan.start
			for _, mark := range layer.Marks {
				op := rev.Frozen[index]
				selected := selectMark(layer, index)
				index++
				if !selected || !rev.drawsInMode(mark, mode) {
					continue
				}
				if target == nil {
					if err := transitionGroups(layer.Group); err != nil {
						pass.colorSpace = ""
						return nil, err
					}
					target = ensureTarget()
				}
				if mode == "lineart" && mark.Stage != Lineart {
					// Occluding shapes must still hide guide lines beneath them.
					op.Color = "#fffcf3"
					op.Gradient = nil
					op.Pattern = nil
					op.BlendMode = ""
					op.BlurRadius = 0
					op.Texture = nil
					op.Mask = nil
					op.ColorAdjust = nil
					op.Effects = nil
				}
				var ownedUnder bool
				if mode != "lineart" && effectsNeedUnderneath(op.Effects) {
					pass.underneath, ownedUnder = snapshotUnderneath(len(groupStack))
				}
				err := pass.drawOperation(ctx, target, op)
				if ownedUnder {
					putRGBA64(pass.underneath, pass.underneath.Rect)
				}
				pass.underneath = nil
				if err != nil {
					pass.colorSpace = ""
					return nil, fmt.Errorf("operation %q: %w", op.ID, err)
				}
			}
			pass.colorSpace = ""
			continue
		}

		// Offscreen layer compositing path.
		var layerBuf *image.RGBA64
		var active image.Rectangle
		var err error
		if plan.syncOffscreen {
			if err := transitionGroups(layer.Group); err != nil {
				return nil, err
			}
			under, ownedUnder := snapshotUnderneath(len(groupStack))
			pass.underneath = under
			layerBuf, active, err = renderOffscreenLayer(ctx, &pass, rev, layer, plan.start, mode, scale, selectMark, opts, canvas.Bounds())
			pass.underneath = nil
			if ownedUnder {
				putRGBA64(under, under.Rect)
			}
			if err != nil {
				return nil, err
			}
		} else {
			layerBuf, active, err = pipe.wait(layerIdx)
			if err != nil {
				return nil, err
			}
		}
		if layerBuf == nil {
			if !plan.syncOffscreen {
				pipe.release()
			}
			continue
		}
		if !plan.syncOffscreen {
			if err := transitionGroups(layer.Group); err != nil {
				putRGBA64(layerBuf, active)
				pipe.release()
				return nil, err
			}
		}
		pooled := true
		if opts.applyLayerEffects && mode != "lineart" && !active.Empty() && layer.needsUnderneath() {
			under, ownedUnder := snapshotUnderneath(len(groupStack))
			layerBuf, active, pooled, err = applyBufferPostProcessingWithUnderneath(
				ctx, layerBuf, active, pooled,
				layer.BlurRadius, layer.Texture, layer.ColorAdjust,
				layer.LineartTint, layer.Symmetry, layer.Warp,
				layer.Mask, layer.Effects, under, rev.Width, rev.Height, scale,
			)
			if ownedUnder {
				putRGBA64(under, under.Rect)
			}
			if err != nil {
				if pooled {
					putRGBA64(layerBuf, layerBuf.Rect)
				}
				if !plan.syncOffscreen {
					pipe.release()
				}
				return nil, err
			}
			if active.Empty() {
				if pooled {
					putRGBA64(layerBuf, layerBuf.Rect)
				}
				if !plan.syncOffscreen {
					pipe.release()
				}
				continue
			}
		}
		layerOpacity := uint16(65535)
		layerBlend := ""
		if opts.applyLayerOpacity && mode != "lineart" {
			layerOpacity = layer.opacity()
			layerBlend = layer.BlendMode
		}
		target := ensureTarget()
		keep := false
		if layer.ClipToBelow && opts.applyClipToBelow {
			if cb := getClipBase(); cb != nil {
				compositeOffscreenLayerInSpace(target, layerBuf, active, layerOpacity, layerBlend, effCS, cb)
			}
		} else {
			compositeOffscreenLayerInSpace(target, layerBuf, active, layerOpacity, layerBlend, effCS, nil)
			if plan.needClipCapture && layerOpacity > 0 {
				if layerOpacity < 65535 {
					applyLayerOpacityRGBA64In(layerBuf, active, layerOpacity)
				}
				setClipBase(layerBuf, active)
				keep = true
			}
		}
		if !keep && pooled {
			putRGBA64(layerBuf, active)
		}
		if !plan.syncOffscreen {
			pipe.release()
		}
	}
	if err := closeGroupsTo(0); err != nil {
		return nil, err
	}
	return toStraightAlpha(ctx, canvas)
}

func toStraightAlpha(ctx context.Context, canvas *image.RGBA64) (*image.NRGBA, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dst := image.NewNRGBA(canvas.Bounds())
	parallelRows(canvas.Rect.Min.Y, canvas.Rect.Max.Y, canvas.Rect.Dx(), func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			if ctx.Err() != nil {
				return
			}
			src := canvas.Pix[canvas.PixOffset(canvas.Rect.Min.X, y):]
			out := dst.Pix[dst.PixOffset(canvas.Rect.Min.X, y):]
			for i := range canvas.Rect.Dx() {
				p := src[8*i : 8*i+8 : 8*i+8]
				a := uint32(p[6])<<8 | uint32(p[7])
				if a < 129 {
					continue
				}
				q := out[4*i : 4*i+4 : 4*i+4]
				q[0] = uint8(((uint32(p[0])<<8|uint32(p[1]))*255 + a/2) / a)
				q[1] = uint8(((uint32(p[2])<<8|uint32(p[3]))*255 + a/2) / a)
				q[2] = uint8(((uint32(p[4])<<8|uint32(p[5]))*255 + a/2) / a)
				q[3] = uint8((a*255 + 32767) / 65535)
			}
		}
	})
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return dst, nil
}

func renderLayout(ctx context.Context, rev Revision) (*image.NRGBA, error) {
	brief := rev.Brief
	canvas := image.NewRGBA64(image.Rect(0, 0, rev.Width, rev.Height))
	var pass rasterPass
	for _, guide := range brief.Guides {
		op := Operation{Path: guide.Path, Color: "#91a99e", Stroke: guide.Stroke}
		if err := pass.drawOperation(ctx, canvas, op); err != nil {
			return nil, err
		}
	}
	for _, id := range slices.Sorted(maps.Keys(brief.Anchors)) {
		anchor := brief.Anchors[id]
		op := Operation{Color: "#aa634a", Path: ellipse(float64(anchor[0]), float64(anchor[1]), 4, 4)}
		if err := pass.drawOperation(ctx, canvas, op); err != nil {
			return nil, err
		}
	}
	return toStraightAlpha(ctx, canvas)
}

// rasterPass owns the scratch memory of one sequential render. Retained clip
// masks have their own pixel buffers since later operations still read them.
type rasterPass struct {
	raster     vector.Rasterizer
	scale      int
	colorSpace string
	underneath *image.RGBA64
	clips      map[string]*image.Alpha16
	clipSize   image.Point
	clipBytes  int
	// spanBuf combines pressure spans; rows [spanLo, spanHi) may be non-zero.
	spanBuf        []uint32
	spanLo, spanHi int
}

const maxCachedClipBytes = 64 << 20

func (pass *rasterPass) parsePath(path string, allowOpen bool) ([]segment, error) {
	segments, err := parseContours(path, allowOpen)
	if err != nil || pass.scale <= 1 {
		return segments, err
	}
	for i := range segments {
		segment := &segments[i]
		for j := range pathPointCount(segment.kind) {
			segment.points[j] = segment.points[j].mul(float32(pass.scale))
		}
	}
	return segments, nil
}

func (pass *rasterPass) clipMask(size image.Point, path string) (*image.Alpha16, error) {
	if pass.clipSize != size {
		pass.clipSize = size
		clear(pass.clips)
		pass.clipBytes = 0
	}
	if path == "" {
		return nil, nil
	}
	if clip := pass.clips[path]; clip != nil {
		return clip, nil
	}
	segments, err := pass.parsePath(path, false)
	if err != nil {
		return nil, err
	}
	samples := rasterizeCoverage(&pass.raster, size, segments, 0)
	clip := compactClip(samples, size)
	pass.cacheClip(path, clip)
	return clip, nil
}

func (pass *rasterPass) cacheClip(key string, clip *image.Alpha16) {
	if pass.clipBytes+len(clip.Pix) > maxCachedClipBytes {
		clear(pass.clips)
		pass.clipBytes = 0
	}
	if pass.clips == nil {
		pass.clips = make(map[string]*image.Alpha16)
	}
	pass.clips[key] = clip
	pass.clipBytes += len(clip.Pix)
}

// compactClip retains an independent copy of exactly the rows and columns with
// coverage. Finding the bounds after rasterization preserves faint edge pixels
// and the rasterizer's full-canvas coordinate and precision behavior.
func compactClip(samples []uint32, size image.Point) *image.Alpha16 {
	left, top, right, bottom := size.X, size.Y, 0, 0
	for y := range size.Y {
		row := samples[y*size.X : (y+1)*size.X]
		first := 0
		for first < len(row) && row[first] == 0 {
			first++
		}
		if first == len(row) {
			continue
		}
		last := len(row)
		for last > first+1 && row[last-1] == 0 {
			last--
		}
		left, right = min(left, first), max(right, last)
		top, bottom = min(top, y), y+1
	}
	if left == size.X {
		return image.NewAlpha16(image.Rectangle{})
	}
	clip := image.NewAlpha16(image.Rect(left, top, right, bottom))
	for y := top; y < bottom; y++ {
		from, to := y*size.X, clip.PixOffset(left, y)
		writeAlpha16(clip.Pix[to:to+clip.Stride], samples[from+left:from+right])
	}
	return clip
}

func (pass *rasterPass) drawOperation(ctx context.Context, dst *image.RGBA64, op Operation) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	opacity := op.opacity()
	if opacity == 0 {
		return nil
	}
	rgb, err := paintRGB(op)
	if err != nil {
		return err
	}
	pg, err := prepareGradient(op.Gradient, pass.scale)
	if err != nil {
		return err
	}
	if err := ValidateBlendMode(op.BlendMode); err != nil {
		return err
	}
	if err := ValidateBlurRadius(op.BlurRadius); err != nil {
		return err
	}
	if err := op.Texture.Validate(); err != nil {
		return err
	}
	if err := ValidateStrokeStyle(op.StrokeCap, op.StrokeJoin, op.StrokeDash); err != nil {
		return err
	}
	if err := ValidateFillRule(op.FillRule); err != nil {
		return err
	}
	if err := op.Mask.Validate(); err != nil {
		return err
	}
	if err := op.ColorAdjust.Validate(); err != nil {
		return err
	}
	if err := validateLayerEffects(op.Effects); err != nil {
		return err
	}
	if err := op.Smudge.Validate(); err != nil {
		return err
	}
	if err := op.Pattern.Validate(); err != nil {
		return err
	}
	if err := op.Symmetry.Validate(); err != nil {
		return err
	}
	if err := op.Warp.Validate(); err != nil {
		return err
	}
	if err := op.BrushTexture.Validate(); err != nil {
		return err
	}
	if err := op.Ribbon.Validate(); err != nil {
		return err
	}
	if err := op.ArtBrush.Validate(); err != nil {
		return err
	}
	if err := op.PathBlend.Validate(); err != nil {
		return err
	}
	if err := op.Bubble.Validate(); err != nil {
		return err
	}
	size := dst.Bounds().Size()
	clip, err := pass.operationClip(ctx, size, op)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	scale := max(1, pass.scale)
	canvasW := max(1, size.X/scale)
	canvasH := max(1, size.Y/scale)
	needsMarkPost := op.Mask != nil || !op.ColorAdjust.IsZero() || len(op.Effects) > 0 || op.Symmetry != nil || op.Warp != nil

	// Smudge brush operation.
	if op.Smudge != nil {
		return pass.drawSmudgeOperation(ctx, dst, clip, op, opacity, 1.0, scale)
	}

	// Embedded raster image operation.
	if op.Image != nil {
		if !needsMarkPost && op.BlurRadius == 0 && (op.Texture == nil || op.Texture.Strength == 0) {
			return op.Image.RenderInto(ctx, dst, clip, opacity, op.BlendMode, pass.colorSpace, scale)
		}
		tmp := getRGBA64(dst.Bounds())
		if err := op.Image.RenderInto(ctx, tmp, nil, 65535, BlendNormal, ColorSpaceSRGB, scale); err != nil {
			putRGBA64(tmp, tmp.Rect)
			return err
		}
		active := rgba64AlphaBounds(tmp)
		var pooled bool
		tmp, active, pooled, err = applyBufferPostProcessingWithUnderneath(
			ctx, tmp, active, true,
			op.BlurRadius, op.Texture, op.ColorAdjust,
			nil, op.Symmetry, op.Warp,
			op.Mask, op.Effects, pass.underneath, canvasW, canvasH, scale,
		)
		if err != nil {
			if pooled {
				putRGBA64(tmp, tmp.Rect)
			}
			return err
		}
		if !active.Empty() {
			compositeOffscreenLayerMaskedInSpace(dst, tmp, active, opacity, op.BlendMode, pass.colorSpace, clip)
		}
		if pooled {
			putRGBA64(tmp, active)
		}
		return ctx.Err()
	}

	// Symbol stamp operation.
	if op.Symbol != nil {
		return pass.drawSymbolOperation(ctx, dst, clip, op, opacity, scale)
	}

	// Mark-level post-processing (Symmetry, Warp, Mask, ColorAdjust, Effects) renders the mark into an
	// isolated buffer, runs standardized post-processing, then composites.
	if needsMarkPost {
		tmp := getRGBA64(dst.Bounds())
		baseOp := op
		baseOp.Opacity = nil
		baseOp.BlendMode = ""
		baseOp.ClipPath = ""
		baseOp.ClipPaths = nil
		baseOp.OcclusionPaths = nil
		baseOp.BlurRadius = 0
		baseOp.Mask = nil
		baseOp.ColorAdjust = nil
		baseOp.Effects = nil
		baseOp.Symmetry = nil
		baseOp.Warp = nil
		prevCS := pass.colorSpace
		pass.colorSpace = ""
		drawErr := pass.drawOperation(ctx, tmp, baseOp)
		pass.colorSpace = prevCS
		if drawErr != nil {
			putRGBA64(tmp, tmp.Rect)
			return drawErr
		}
		active := rgba64AlphaBounds(tmp)
		var pooled bool
		tmp, active, pooled, err = applyBufferPostProcessingWithUnderneath(
			ctx, tmp, active, true,
			op.BlurRadius, nil, op.ColorAdjust,
			nil, op.Symmetry, op.Warp,
			op.Mask, op.Effects, pass.underneath, canvasW, canvasH, scale,
		)
		if err != nil {
			if pooled {
				putRGBA64(tmp, tmp.Rect)
			}
			return err
		}
		if !active.Empty() {
			compositeOffscreenLayerMaskedInSpace(dst, tmp, active, opacity, op.BlendMode, pass.colorSpace, clip)
		}
		if pooled {
			putRGBA64(tmp, active)
		}
		return ctx.Err()
	}

	// Composite vector marks (Ribbon, ArtBrush, PathBlend, SpeechBubble, Rich Text).
	if op.isCompositeVector() {
		return pass.drawCompositeVectorOperation(ctx, dst, clip, op, opacity, scale)
	}

	var pp *PreparedPattern
	if op.Pattern != nil {
		pp, err = prepareOperationPattern(ctx, op, scale)
		if err != nil {
			return err
		}
	}

	useSpace := pass.colorSpace != "" && pass.colorSpace != ColorSpaceSRGB && op.BlendMode != BlendErase
	r, g, b := uint16(rgb>>16)*257, uint16(rgb>>8&255)*257, uint16(rgb&255)*257
	if op.isDryStamp() {
		sprite, err := prepareDryStampSprite(ctx, op, scale)
		if err != nil {
			return err
		}
		if op.BlurRadius == 0 && pg == nil && pp == nil && (op.Texture == nil || op.Texture.Strength == 0) && isNormalBlend(op.BlendMode) {
			for _, grain := range op.DryGrains {
				if err := ctx.Err(); err != nil {
					return err
				}
				if sprite != nil {
					drawDryStampGrainInSpace(dst, clip, sprite, scaledDryGrain(grain, pass.scale), pass.colorSpace)
				} else {
					drawDryGrainInSpace(dst, clip, scaledDryGrain(grain, pass.scale), r, g, b, pass.colorSpace)
				}
			}
			return ctx.Err()
		}
		// Render unclipped dry grains to an offscreen alpha/color buffer, blur before clip, then shade and blend.
		hasJitter := sprite != nil
		if !hasJitter && pg == nil && pp == nil {
			for _, grain := range op.DryGrains {
				if grain.HueShift != 0 || grain.ValShift != 0 {
					hasJitter = true
					break
				}
			}
		}
		dryBuf := image.NewRGBA64(image.Rectangle{Max: size})
		for _, grain := range op.DryGrains {
			if err := ctx.Err(); err != nil {
				return err
			}
			if sprite != nil {
				drawDryStampGrainInSpace(dryBuf, nil, sprite, scaledDryGrain(grain, pass.scale), "")
			} else if hasJitter {
				drawDryGrain(dryBuf, nil, scaledDryGrain(grain, pass.scale), r, g, b)
			} else {
				gr := scaledDryGrain(grain, pass.scale)
				gr.HueShift, gr.ValShift = 0, 0
				drawDryGrain(dryBuf, nil, gr, 65535, 65535, 65535)
			}
		}
		if op.BlurRadius > 0 {
			blurRGBA64(dryBuf, float64(op.BlurRadius)*float64(scale))
		}
		area := image.Rectangle{Max: size}
		if clip != nil {
			area = area.Intersect(clip.Rect)
		}
		hasTex := op.Texture != nil && op.Texture.Strength > 0
		for y := area.Min.Y; y < area.Max.Y; y++ {
			if err := ctx.Err(); err != nil {
				return err
			}
			var clipRow []byte
			if clip != nil {
				clipStart := clip.PixOffset(area.Min.X, y)
				clipRow = clip.Pix[clipStart : clipStart+2*area.Dx()]
			}
			for i := range area.Dx() {
				x := area.Min.X + i
				dp := dryBuf.RGBA64At(x, y)
				a := dp.A
				if a == 0 {
					continue
				}
				if clipRow != nil {
					a = mul16(a, binary.BigEndian.Uint16(clipRow[2*i:2*i+2]))
				}
				if a == 0 {
					continue
				}
				pr, pgCol, pb := r, g, b
				if hasJitter {
					a32 := uint32(dp.A)
					pr = uint16(min(65535, (uint32(dp.R)*65535+a32/2)/a32))
					pgCol = uint16(min(65535, (uint32(dp.G)*65535+a32/2)/a32))
					pb = uint16(min(65535, (uint32(dp.B)*65535+a32/2)/a32))
				}
				if pp != nil {
					sp := pp.Sample(x, y)
					if sp.A == 0 {
						continue
					}
					sa32 := uint32(sp.A)
					pr = uint16(min(65535, (uint32(sp.R)*65535+sa32/2)/sa32))
					pgCol = uint16(min(65535, (uint32(sp.G)*65535+sa32/2)/sa32))
					pb = uint16(min(65535, (uint32(sp.B)*65535+sa32/2)/sa32))
					if sp.A != 65535 {
						a = mul16(a, sp.A)
					}
				} else if pg != nil {
					gr, gg, gb, ga := pg.sampleAt(x, y)
					pr, pgCol, pb = gr, gg, gb
					if ga != 65535 {
						a = mul16(a, ga)
					}
				}
				if hasTex && a != 0 {
					pr, pgCol, pb, a = op.Texture.modulate(x, y, pass.scale, pr, pgCol, pb, a)
				}
				if a != 0 {
					if useSpace {
						BlendPixelInSpace(dst, x, y, pr, pgCol, pb, a, op.BlendMode, pass.colorSpace)
					} else {
						blendPixelMode(dst, x, y, pr, pgCol, pb, a, op.BlendMode)
					}
				}
			}
		}
		return ctx.Err()
	}

	var samples []uint32
	var spanT []float64
	var centerline *strokeCenterline
	var rowLo, rowHi int
	alongStroke := pg != nil && op.Gradient != nil && op.Gradient.AlongStroke
	if alongStroke && len(op.PressureSpans) > 0 {
		samples, spanT, rowLo, rowHi, err = pass.rasterizeOperationCoverageAlongStroke(size, op)
	} else {
		samples, rowLo, rowHi, err = pass.rasterizeOperationCoverage(size, op)
		if err == nil && alongStroke && op.Stroke > 0 {
			centerline, err = pass.buildStrokeCenterline(op.Path)
		}
	}
	if err != nil {
		return err
	}
	if op.BlurRadius > 0 {
		samples, rowLo, rowHi = blurCoverage16Rows(samples, size.X, size.Y, rowLo, rowHi, float64(op.BlurRadius)*float64(scale))
	}
	area := image.Rectangle{Max: size}
	if clip != nil {
		area = area.Intersect(clip.Rect)
	}
	// Rows outside [rowLo, rowHi) carry zero coverage and draw nothing.
	area = area.Intersect(image.Rect(0, rowLo, size.X, rowHi))
	if area.Empty() {
		return ctx.Err()
	}
	hasTex := op.Texture != nil && op.Texture.Strength > 0
	simpleBlend := pg == nil && pp == nil && !hasTex && isNormalBlend(op.BlendMode) && !useSpace
	rowCost := area.Dx()
	if !simpleBlend {
		rowCost *= 8
	}
	cs := pass.colorSpace
	// Every pixel blends independently onto dst, so row bands run in parallel.
	parallelRows(area.Min.Y, area.Max.Y, rowCost, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			if ctx.Err() != nil {
				return
			}
			drawCoverageRow(dst, samples, spanT, centerline, size, area, y, clip, opacity, r, g, b, pg, pp, op, scale, hasTex, simpleBlend, useSpace, cs)
		}
	})
	return ctx.Err()
}

func (pass *rasterPass) drawSymbolOperation(ctx context.Context, dst *image.RGBA64, clip *image.Alpha16, op Operation, opacity uint16, scale int) error {
	if op.Symbol == nil || len(op.Symbol.Instances) == 0 || len(op.SymbolOps) == 0 {
		return nil
	}
	symBuf := getRGBA64(dst.Bounds())
	prevCS := pass.colorSpace
	pass.colorSpace = ""
	defer func() { pass.colorSpace = prevCS }()

	for _, inst := range op.Symbol.Instances {
		if err := ctx.Err(); err != nil {
			putRGBA64(symBuf, symBuf.Rect)
			return err
		}
		instOp := inst.opacity()
		if instOp == 0 {
			continue
		}
		needInstBuf := instOp < 65535 || inst.Tint != ""
		target := symBuf
		var instBuf *image.RGBA64
		if needInstBuf {
			instBuf = getRGBA64(dst.Bounds())
			target = instBuf
		}
		for _, subOp := range op.SymbolOps {
			tOp, err := transformOperationForInstance(subOp, inst)
			if err != nil {
				if instBuf != nil {
					putRGBA64(instBuf, instBuf.Rect)
				}
				putRGBA64(symBuf, symBuf.Rect)
				return err
			}
			if err := pass.drawOperation(ctx, target, tOp); err != nil {
				if instBuf != nil {
					putRGBA64(instBuf, instBuf.Rect)
				}
				putRGBA64(symBuf, symBuf.Rect)
				return err
			}
		}
		if instBuf != nil {
			active := rgba64AlphaBounds(instBuf)
			if !active.Empty() {
				if inst.Tint != "" {
					if err := applyTintRGBA64In(instBuf, active, inst.Tint); err != nil {
						putRGBA64(instBuf, active)
						putRGBA64(symBuf, symBuf.Rect)
						return err
					}
				}
				compositeOffscreenLayerInSpace(symBuf, instBuf, active, instOp, BlendNormal, ColorSpaceSRGB, nil)
			}
			putRGBA64(instBuf, active)
		}
	}

	active := rgba64AlphaBounds(symBuf)
	pooled := true
	if !active.Empty() {
		var err error
		canvasW := max(1, dst.Bounds().Dx()/scale)
		canvasH := max(1, dst.Bounds().Dy()/scale)
		symBuf, active, pooled, err = applyBufferPostProcessingWithUnderneath(
			ctx, symBuf, active, pooled,
			op.BlurRadius, op.Texture, op.ColorAdjust,
			nil, op.Symmetry, op.Warp,
			op.Mask, op.Effects, pass.underneath, canvasW, canvasH, scale,
		)
		if err != nil {
			if pooled {
				putRGBA64(symBuf, symBuf.Rect)
			}
			return err
		}
		if !active.Empty() {
			compositeOffscreenLayerMaskedInSpace(dst, symBuf, active, opacity, op.BlendMode, prevCS, clip)
		}
	}
	if pooled {
		putRGBA64(symBuf, active)
	}
	return ctx.Err()
}

func (op Operation) hasRichText() bool {
	return op.Text != nil && (len(op.TextSpans) > 0 || op.Text.OutlineWidth > 0 || op.Text.OutlineColor != "")
}

func (op Operation) isCompositeVector() bool {
	return op.Ribbon != nil || op.ArtBrush != nil || op.PathBlend != nil || op.Bubble != nil || op.hasRichText()
}

func (op Operation) appendRichTextSubOps(out []Operation) []Operation {
	if op.Text == nil {
		return out
	}
	ow := op.Text.OutlineWidth
	if ow <= 0 && op.Text.OutlineColor != "" {
		ow = 2.0
	}
	if ow > 0 && op.Path != "" {
		oc := op.Text.OutlineColor
		if oc == "" {
			oc = "#000000"
		}
		out = append(out, Operation{
			ID:         op.ID + "#text-outline",
			Stage:      op.Stage,
			Path:       op.Path,
			Color:      oc,
			Stroke:     ow,
			StrokeCap:  StrokeCapRound,
			StrokeJoin: StrokeJoinRound,
		})
	}
	if len(op.TextSpans) > 0 {
		for i, sp := range op.TextSpans {
			if sp.Path == "" {
				continue
			}
			col := sp.Color
			inheritPaint := col == ""
			if inheritPaint {
				col = op.Color
			}
			sub := Operation{
				ID:       fmt.Sprintf("%s#span-%d", op.ID, i),
				Stage:    op.Stage,
				Path:     sp.Path,
				Color:    col,
				FillRule: op.FillRule,
			}
			if inheritPaint {
				sub.Gradient = op.Gradient
				sub.Pattern = op.Pattern
				sub.PatternOps = op.PatternOps
			}
			out = append(out, sub)
		}
		return out
	}
	if op.Path != "" {
		out = append(out, Operation{
			ID:         op.ID + "#text-fill",
			Stage:      op.Stage,
			Path:       op.Path,
			Color:      op.Color,
			Gradient:   op.Gradient,
			Pattern:    op.Pattern,
			PatternOps: op.PatternOps,
			FillRule:   op.FillRule,
		})
	}
	return out
}

func (op Operation) compositeVectorSubOps() []Operation {
	if op.Ribbon != nil {
		var out []Operation
		if !op.Ribbon.DoubleLine && op.RibbonFillPath != "" {
			out = append(out, Operation{
				ID:         op.ID + "#ribbon-fill",
				Stage:      op.Stage,
				Path:       op.RibbonFillPath,
				Color:      op.Color,
				Gradient:   op.Gradient,
				Pattern:    op.Pattern,
				PatternOps: op.PatternOps,
				FillRule:   op.FillRule,
			})
		}
		if op.RibbonOutlinePath != "" {
			ow := float32(op.Ribbon.OutlineWidth)
			if ow <= 0 && op.Ribbon.DoubleLine {
				ow = 2.0
			}
			if ow > 0 {
				oc := op.Ribbon.OutlineColor
				if oc == "" {
					oc = op.Color
				}
				if oc == "" {
					oc = "#000000"
				}
				out = append(out, Operation{
					ID:         op.ID + "#ribbon-outline",
					Stage:      op.Stage,
					Path:       op.RibbonOutlinePath,
					Color:      oc,
					Stroke:     ow,
					StrokeCap:  op.Ribbon.OutlineCap,
					StrokeJoin: op.Ribbon.OutlineJoin,
				})
			}
		}
		return out
	}
	if op.ArtBrush != nil {
		return op.ArtBrushOps
	}
	if op.PathBlend != nil {
		return op.BlendSteps
	}
	if op.Bubble != nil {
		var out []Operation
		if op.BubblePath != "" {
			fc := op.Bubble.FillColor
			if fc == "" {
				if op.Text == nil && op.Color != "" {
					fc = op.Color
				} else {
					fc = "#ffffff"
				}
			}
			fillOp := Operation{
				ID:       op.ID + "#bubble-fill",
				Stage:    op.Stage,
				Path:     op.BubblePath,
				Color:    fc,
				FillRule: op.FillRule,
			}
			if op.Text == nil {
				fillOp.Gradient = op.Gradient
				fillOp.Pattern = op.Pattern
				fillOp.PatternOps = op.PatternOps
			}
			out = append(out, fillOp)
			ow := op.Bubble.OutlineWidth
			if ow <= 0 && op.Bubble.OutlineColor != "" {
				ow = 2.0
			}
			if ow > 0 {
				oc := op.Bubble.OutlineColor
				if oc == "" {
					oc = "#000000"
				}
				out = append(out, Operation{
					ID:         op.ID + "#bubble-outline",
					Stage:      op.Stage,
					Path:       op.BubblePath,
					Color:      oc,
					Stroke:     ow,
					StrokeCap:  StrokeCapRound,
					StrokeJoin: StrokeJoinRound,
				})
			}
		}
		if op.Text != nil {
			out = op.appendRichTextSubOps(out)
		}
		return out
	}
	if op.hasRichText() {
		return op.appendRichTextSubOps(nil)
	}
	return nil
}

func (pass *rasterPass) drawCompositeVectorOperation(ctx context.Context, dst *image.RGBA64, clip *image.Alpha16, op Operation, opacity uint16, scale int) error {
	subOps := op.compositeVectorSubOps()
	if len(subOps) == 0 {
		return nil
	}
	useSpace := pass.colorSpace != "" && pass.colorSpace != ColorSpaceSRGB && op.BlendMode != BlendErase
	needsIsolated := opacity < 65535 || !isNormalBlend(op.BlendMode) || op.BlurRadius > 0 ||
		(op.Texture != nil && op.Texture.Strength > 0) || clip != nil || useSpace
	if !needsIsolated {
		for _, sub := range subOps {
			if err := pass.drawOperation(ctx, dst, sub); err != nil {
				return err
			}
		}
		return ctx.Err()
	}
	tmp := getRGBA64(dst.Bounds())
	prevCS := pass.colorSpace
	pass.colorSpace = ""
	for _, sub := range subOps {
		if err := pass.drawOperation(ctx, tmp, sub); err != nil {
			pass.colorSpace = prevCS
			putRGBA64(tmp, tmp.Rect)
			return err
		}
	}
	pass.colorSpace = prevCS
	active := rgba64AlphaBounds(tmp)
	if !active.Empty() {
		if op.BlurRadius > 0 {
			active = blurRGBA64In(tmp, active, float64(op.BlurRadius)*float64(scale))
		}
		if op.Texture != nil && op.Texture.Strength > 0 {
			applyTextureRGBA64In(tmp, active, op.Texture, scale)
		}
		compositeOffscreenLayerMaskedInSpace(dst, tmp, active, opacity, op.BlendMode, prevCS, clip)
	}
	putRGBA64(tmp, active)
	return ctx.Err()
}

func drawCoverageRow(dst *image.RGBA64, samples []uint32, spanT []float64, centerline *strokeCenterline, size image.Point, area image.Rectangle, y int, clip *image.Alpha16,
	opacity, r, g, b uint16, pg *preparedGradient, pp *PreparedPattern, op Operation, scale int, hasTex, simpleBlend, useSpace bool, colorSpace string) {
	{
		start := y * size.X
		row := samples[start+area.Min.X : start+area.Max.X]
		var clipRow []byte
		if clip != nil {
			clipStart := clip.PixOffset(area.Min.X, y)
			clipRow = clip.Pix[clipStart : clipStart+2*len(row)]
		}
		if simpleBlend {
			for i, sample := range row {
				a := uint16(sample)
				if a == 0 {
					continue
				}
				if clipRow != nil {
					a = mul16(a, binary.BigEndian.Uint16(clipRow[2*i:2*i+2]))
				}
				if opacity != 65535 {
					a = mul16(a, opacity)
				}
				if a != 0 {
					blendPixel(dst, area.Min.X+i, y, r, g, b, a)
				}
			}
			return
		}
		for i, sample := range row {
			a := uint16(sample)
			if a == 0 {
				continue
			}
			if clipRow != nil {
				a = mul16(a, binary.BigEndian.Uint16(clipRow[2*i:2*i+2]))
			}
			if opacity != 65535 {
				a = mul16(a, opacity)
			}
			if a == 0 {
				continue
			}
			x := area.Min.X + i
			pr, pgCol, pb := r, g, b
			if pp != nil {
				sp := pp.Sample(x, y)
				if sp.A == 0 {
					continue
				}
				sa32 := uint32(sp.A)
				pr = uint16(min(65535, (uint32(sp.R)*65535+sa32/2)/sa32))
				pgCol = uint16(min(65535, (uint32(sp.G)*65535+sa32/2)/sa32))
				pb = uint16(min(65535, (uint32(sp.B)*65535+sa32/2)/sa32))
				if sp.A != 65535 {
					a = mul16(a, sp.A)
				}
			} else if pg != nil {
				var gr, gg, gb, ga uint16
				if spanT != nil {
					gr, gg, gb, ga = pg.sampleAtT(spanT[start+x])
				} else if centerline != nil {
					gr, gg, gb, ga = pg.sampleAtT(centerline.nearestT(float64(x)+0.5, float64(y)+0.5))
				} else {
					gr, gg, gb, ga = pg.sampleAt(x, y)
				}
				pr, pgCol, pb = gr, gg, gb
				if ga != 65535 {
					a = mul16(a, ga)
				}
			}
			if hasTex && a != 0 {
				pr, pgCol, pb, a = op.Texture.modulate(x, y, scale, pr, pgCol, pb, a)
			}
			if a != 0 {
				if useSpace {
					BlendPixelInSpace(dst, x, y, pr, pgCol, pb, a, op.BlendMode, colorSpace)
				} else {
					blendPixelMode(dst, x, y, pr, pgCol, pb, a, op.BlendMode)
				}
			}
		}
	}
}

func scaledDryGrain(grain DryGrain, scale int) DryGrain {
	factor := int32(max(1, scale))
	grain.X *= factor
	grain.Y *= factor
	grain.Radius *= factor
	grain.RadiusX *= factor
	grain.RadiusY *= factor
	return grain
}

func blendPixel(dst *image.RGBA64, x, y int, r, g, b, a uint16) {
	p := dst.RGBA64At(x, y)
	inv := 65535 - a
	dst.SetRGBA64(x, y, color.RGBA64{
		R: mul16(r, a) + mul16(p.R, inv),
		G: mul16(g, a) + mul16(p.G, inv),
		B: mul16(b, a) + mul16(p.B, inv),
		A: a + mul16(p.A, inv),
	})
}

// Sample each pixel at the centers of sixteen equal subcells. Blend the
// frozen opacity, the resulting coverage and the mask once, in that order.
func drawDryGrain(dst *image.RGBA64, clip *image.Alpha16, grain DryGrain, r, g, b uint16) {
	drawDryGrainInSpace(dst, clip, grain, r, g, b, "")
}

func drawDryGrainInSpace(dst *image.RGBA64, clip *image.Alpha16, grain DryGrain, r, g, b uint16, colorSpace string) {
	r, g, b = ApplyDryGrainJitter(r, g, b, grain)
	rx, ry := max(grain.Radius, grain.RadiusX), max(grain.Radius, grain.RadiusY)
	radiusX, radiusY := rx, ry
	rx2, ry2 := int64(rx)*int64(rx), int64(ry)*int64(ry)
	boundary := rx2 * ry2
	covered := func(dx, dy int64) bool {
		return dx*dx*ry2+dy*dy*rx2 <= boundary
	}
	if grain.Angle != 0 {
		sin, cos := math.Sincos(float64(grain.Angle) * math.Pi / (180 * dryGrid))
		radiusX = int32(math.Ceil(math.Hypot(float64(rx)*cos, float64(ry)*sin)))
		radiusY = int32(math.Ceil(math.Hypot(float64(rx)*sin, float64(ry)*cos)))
		covered = func(dx, dy int64) bool {
			x, y := float64(dx), float64(dy)
			u, v := x*cos+y*sin, y*cos-x*sin
			return u*u*float64(ry2)+v*v*float64(rx2) <= float64(boundary)
		}
	}
	area := image.Rect(
		int((grain.X-radiusX)/dryGrid), int((grain.Y-radiusY)/dryGrid),
		int((grain.X+radiusX+dryGrid-1)/dryGrid), int((grain.Y+radiusY+dryGrid-1)/dryGrid),
	).Intersect(dst.Bounds())
	if clip != nil {
		area = area.Intersect(clip.Rect)
	}
	useSpace := colorSpace != "" && colorSpace != ColorSpaceSRGB
	for y := area.Min.Y; y < area.Max.Y; y++ {
		for x := area.Min.X; x < area.Max.X; x++ {
			var n uint32
			for sy := range 4 {
				dy := int64(y*dryGrid + sy*64 + 32 - int(grain.Y))
				for sx := range 4 {
					dx := int64(x*dryGrid + sx*64 + 32 - int(grain.X))
					if covered(dx, dy) {
						n++
					}
				}
			}
			a := mul16(grain.Opacity, uint16((n*65535+8)/16))
			if clip != nil {
				a = mul16(a, clip.Alpha16At(x, y).A)
			}
			if a != 0 {
				if useSpace {
					BlendPixelInSpace(dst, x, y, r, g, b, a, BlendNormal, colorSpace)
				} else {
					blendPixel(dst, x, y, r, g, b, a)
				}
			}
		}
	}
}

func (pass *rasterPass) rasterizeOperationCoverage(size image.Point, op Operation) ([]uint32, int, int, error) {
	if len(op.PressureSpans) > 0 {
		// Reuse one combined buffer per pass; only the rows touched by the
		// previous pressure operation need clearing.
		n := size.X * size.Y
		if len(pass.spanBuf) != n {
			pass.spanBuf = make([]uint32, n)
			pass.spanLo, pass.spanHi = 0, 0
		} else if pass.spanHi > pass.spanLo {
			clear(pass.spanBuf[pass.spanLo*size.X : pass.spanHi*size.X])
		}
		combined := pass.spanBuf
		lo, hi := size.Y, 0
		invScale := 1.0 / float64(max(1, pass.scale))
		for _, span := range op.PressureSpans {
			if span.Opacity == 0 {
				continue
			}
			segs, err := pass.parsePath(span.Path, false)
			if err != nil {
				pass.spanLo, pass.spanHi = 0, size.Y
				return nil, 0, 0, err
			}
			cov := rasterizeCoverageOptions(&pass.raster, size, segs, 0, "", "", nil, op.FillRule)
			cLo, cHi := pass.raster.CoverageRows()
			if cHi <= cLo {
				continue
			}
			lo, hi = min(lo, cLo), max(hi, cHi)
			if op.BrushTexture != nil {
				for y := cLo; y < cHi; y++ {
					docY := (float64(y) + 0.5) * invScale
					rowBase := y * size.X
					for x := range size.X {
						c := cov[rowBase+x]
						if c == 0 {
							continue
						}
						v := mul16(uint16(c), span.Opacity)
						if v == 0 {
							continue
						}
						docX := (float64(x) + 0.5) * invScale
						uPx, vNorm := span.LocalUV(docX, docY)
						texCov := op.BrushTexture.EvaluateCoverage(docX, docY, uPx, vNorm, span.Pressure, span.T)
						v = mul16(v, clampU16Float(texCov*65535.0))
						if uint32(v) > combined[rowBase+x] {
							combined[rowBase+x] = uint32(v)
						}
					}
				}
			} else {
				for i, c := range cov[cLo*size.X : cHi*size.X] {
					if c != 0 {
						v := uint32(mul16(uint16(c), span.Opacity))
						if v > combined[cLo*size.X+i] {
							combined[cLo*size.X+i] = v
						}
					}
				}
			}
		}
		if hi <= lo {
			lo, hi = 0, 0
		}
		pass.spanLo, pass.spanHi = lo, hi
		return combined, lo, hi, nil
	}
	segments, err := pass.parsePath(op.Path, op.Stroke > 0)
	if err != nil {
		return nil, 0, 0, err
	}
	scale := max(1, pass.scale)
	stroke := op.Stroke * float32(scale)
	scaledDash := scaleStrokeDash(op.StrokeDash, scale)
	samples := rasterizeCoverageOptions(&pass.raster, size, segments, stroke, op.StrokeCap, op.StrokeJoin, scaledDash, op.FillRule)
	lo, hi := pass.raster.CoverageRows()
	return samples, lo, hi, nil
}

func paintRGB(op Operation) (uint64, error) {
	if !(op.Stroke >= 0 && op.Stroke <= MaxStrokeWidth) {
		return 0, fmt.Errorf("expected stroke width in [0, %d]", MaxStrokeWidth)
	}
	if op.Color == "" {
		if op.Gradient != nil || op.Pattern != nil || op.Smudge != nil || op.BlendMode == BlendErase ||
			op.Symbol != nil || op.Image != nil || op.ArtBrush != nil || op.PathBlend != nil ||
			(op.Bubble != nil && op.Text == nil) ||
			(op.Ribbon != nil && op.Ribbon.DoubleLine && op.Ribbon.OutlineColor != "") {
			return 0, nil
		}
		if op.Text != nil && len(op.TextSpans) > 0 {
			allColored := true
			for _, sp := range op.TextSpans {
				if sp.Color == "" {
					allColored = false
					break
				}
			}
			if allColored {
				return 0, nil
			}
		}
	}
	return parseColor(op.Color)
}

func parseColor(value string) (uint64, error) {
	if len(value) != 7 || value[0] != '#' {
		return 0, fmt.Errorf("expected #rrggbb color, got %q", value)
	}
	rgb, err := strconv.ParseUint(value[1:], 16, 24)
	if err != nil {
		return 0, fmt.Errorf("invalid color %q", value)
	}
	return rgb, nil
}

func mul16(a, b uint16) uint16 {
	return uint16((uint32(a)*uint32(b) + 32767) / 65535)
}

func (pass *rasterPass) drawSmudgeOperation(ctx context.Context, dst *image.RGBA64, clip *image.Alpha16, op Operation, opacity uint16, progress float64, scale int) error {
	if op.Smudge == nil || opacity == 0 || progress <= 0 {
		return nil
	}
	var charge color.RGBA64
	if op.Color != "" {
		rgb, err := parseColor(op.Color)
		if err != nil {
			return err
		}
		charge = color.RGBA64{
			R: uint16(rgb>>16) * 257,
			G: uint16(rgb>>8&255) * 257,
			B: uint16(rgb&255) * 257,
			A: 65535,
		}
	}
	needsIsolated := op.Mask != nil || !op.ColorAdjust.IsZero() || len(op.Effects) > 0 ||
		op.Symmetry != nil || op.Warp != nil || op.BlurRadius > 0 ||
		(op.Texture != nil && op.Texture.Strength > 0) || opacity < 65535
	if !needsIsolated {
		return op.Smudge.ApplySmudge(ctx, dst, clip, charge, progress, scale)
	}
	tmp := getRGBA64(dst.Bounds())
	copy(tmp.Pix, dst.Pix)
	if err := op.Smudge.ApplySmudge(ctx, tmp, clip, charge, progress, scale); err != nil {
		putRGBA64(tmp, tmp.Rect)
		return err
	}
	active := rgba64AlphaBounds(tmp)
	pooled := true
	if !active.Empty() {
		var err error
		canvasW := max(1, dst.Bounds().Dx()/scale)
		canvasH := max(1, dst.Bounds().Dy()/scale)
		tmp, active, pooled, err = applyBufferPostProcessingWithUnderneath(
			ctx, tmp, active, pooled,
			op.BlurRadius, op.Texture, op.ColorAdjust,
			nil, op.Symmetry, op.Warp,
			op.Mask, op.Effects, pass.underneath, canvasW, canvasH, scale,
		)
		if err != nil {
			if pooled {
				putRGBA64(tmp, tmp.Rect)
			}
			return err
		}
	}
	if opacity == 65535 {
		copy(dst.Pix, tmp.Pix)
	} else {
		inv := 65535 - opacity
		for i := 0; i < len(dst.Pix); i += 8 {
			dr := uint16(dst.Pix[i])<<8 | uint16(dst.Pix[i+1])
			dg := uint16(dst.Pix[i+2])<<8 | uint16(dst.Pix[i+3])
			db := uint16(dst.Pix[i+4])<<8 | uint16(dst.Pix[i+5])
			da := uint16(dst.Pix[i+6])<<8 | uint16(dst.Pix[i+7])
			sr := uint16(tmp.Pix[i])<<8 | uint16(tmp.Pix[i+1])
			sg := uint16(tmp.Pix[i+2])<<8 | uint16(tmp.Pix[i+3])
			sb := uint16(tmp.Pix[i+4])<<8 | uint16(tmp.Pix[i+5])
			sa := uint16(tmp.Pix[i+6])<<8 | uint16(tmp.Pix[i+7])
			oa := mul16(sa, opacity) + mul16(da, inv)
			or := min(oa, mul16(sr, opacity)+mul16(dr, inv))
			og := min(oa, mul16(sg, opacity)+mul16(dg, inv))
			ob := min(oa, mul16(sb, opacity)+mul16(db, inv))
			dst.Pix[i], dst.Pix[i+1] = uint8(or>>8), uint8(or)
			dst.Pix[i+2], dst.Pix[i+3] = uint8(og>>8), uint8(og)
			dst.Pix[i+4], dst.Pix[i+5] = uint8(ob>>8), uint8(ob)
			dst.Pix[i+6], dst.Pix[i+7] = uint8(oa>>8), uint8(oa)
		}
	}
	if pooled {
		putRGBA64(tmp, tmp.Rect)
	}
	return ctx.Err()
}

func prepareOperationPattern(ctx context.Context, op Operation, scale int) (*PreparedPattern, error) {
	if op.Pattern == nil {
		return nil, nil
	}
	sc := max(1, scale)
	if op.Pattern.Kind != PatternSymbol {
		return op.Pattern.PreparePattern(nil, sc)
	}
	tw := max(1, int(math.Round(op.Pattern.TileWidth*float64(sc))))
	th := max(1, int(math.Round(op.Pattern.TileHeight*float64(sc))))
	tileImg := image.NewRGBA64(image.Rect(0, 0, tw, th))
	tilePass := rasterPass{scale: sc}
	for _, subOp := range op.PatternOps {
		if err := tilePass.drawOperation(ctx, tileImg, subOp); err != nil {
			return nil, fmt.Errorf("pattern symbol op %q: %w", subOp.ID, err)
		}
	}
	return op.Pattern.PreparePattern(tileImg, sc)
}

func prepareDryStampSprite(ctx context.Context, op Operation, scale int) (*image.RGBA64, error) {
	if op.StampImage != nil {
		nrgba, err := op.StampImage.Decode()
		if err != nil {
			return nil, fmt.Errorf("decode stamp_image: %w", err)
		}
		b := nrgba.Bounds()
		w, h := b.Dx(), b.Dy()
		sprite := image.NewRGBA64(image.Rect(0, 0, w, h))
		for y := range h {
			sRow := nrgba.Pix[(b.Min.Y+y)*nrgba.Stride:]
			dOff := sprite.PixOffset(0, y)
			dRow := sprite.Pix[dOff : dOff+8*w]
			for x := range w {
				so := (b.Min.X + x) * 4
				a8 := sRow[so+3]
				if a8 == 0 {
					continue
				}
				a16 := uint16(a8) * 257
				r16 := mul16(uint16(sRow[so+0])*257, a16)
				g16 := mul16(uint16(sRow[so+1])*257, a16)
				b16 := mul16(uint16(sRow[so+2])*257, a16)
				dp := dRow[8*x : 8*x+8 : 8*x+8]
				dp[0], dp[1] = uint8(r16>>8), uint8(r16)
				dp[2], dp[3] = uint8(g16>>8), uint8(g16)
				dp[4], dp[5] = uint8(b16>>8), uint8(b16)
				dp[6], dp[7] = uint8(a16>>8), uint8(a16)
			}
		}
		return sprite, nil
	}
	if len(op.StampOps) == 0 {
		return nil, nil
	}
	items := make([]BoundsInfo, 0, len(op.StampOps))
	for _, sub := range op.StampOps {
		if b := operationBounds(sub); !b.Empty {
			items = append(items, b)
		}
	}
	bounds := UnionBounds(items...)
	if bounds.Empty || bounds.Width <= 0 || bounds.Height <= 0 {
		return nil, nil
	}
	sc := max(1, scale)
	maxDim := max(bounds.Width, bounds.Height)
	spriteScale := max(float64(sc), 64.0/maxDim)
	if maxDim*spriteScale > 256 {
		spriteScale = 256.0 / maxDim
	}
	sw := max(2, int(math.Ceil(bounds.Width*spriteScale))+2)
	sh := max(2, int(math.Ceil(bounds.Height*spriteScale))+2)
	sprite := image.NewRGBA64(image.Rect(0, 0, sw, sh))
	inst := SymbolInstance{
		X:      -bounds.MinX*spriteScale + 1,
		Y:      -bounds.MinY*spriteScale + 1,
		ScaleX: spriteScale,
		ScaleY: spriteScale,
	}
	stampPass := rasterPass{scale: 1}
	for _, subOp := range op.StampOps {
		tOp, err := transformOperationForInstance(subOp, inst)
		if err != nil {
			return nil, fmt.Errorf("stamp symbol op %q: %w", subOp.ID, err)
		}
		if err := stampPass.drawOperation(ctx, sprite, tOp); err != nil {
			return nil, fmt.Errorf("stamp symbol op %q: %w", subOp.ID, err)
		}
	}
	return sprite, nil
}

func drawDryStampGrainInSpace(dst *image.RGBA64, clip *image.Alpha16, sprite *image.RGBA64, grain DryGrain, colorSpace string) {
	if sprite == nil || grain.Opacity == 0 {
		return
	}
	sb := sprite.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	if sw <= 0 || sh <= 0 {
		return
	}
	cx := float64(grain.X) / float64(dryGrid)
	cy := float64(grain.Y) / float64(dryGrid)
	rx := float64(max(grain.Radius, grain.RadiusX)) / float64(dryGrid)
	ry := float64(max(grain.Radius, grain.RadiusY)) / float64(dryGrid)
	if rx <= 0 || ry <= 0 {
		return
	}
	sin, cos := math.Sincos(float64(grain.Angle) * math.Pi / (180.0 * float64(dryGrid)))
	extX := math.Abs(rx*cos) + math.Abs(ry*sin)
	extY := math.Abs(rx*sin) + math.Abs(ry*cos)
	area := image.Rect(
		int(math.Floor(cx-extX))-1,
		int(math.Floor(cy-extY))-1,
		int(math.Ceil(cx+extX))+1,
		int(math.Ceil(cy+extY))+1,
	).Intersect(dst.Bounds())
	if clip != nil {
		area = area.Intersect(clip.Rect)
	}
	if area.Empty() {
		return
	}
	useSpace := colorSpace != "" && colorSpace != ColorSpaceSRGB
	hasJitter := grain.HueShift != 0 || grain.ValShift != 0
	invRx := 1.0 / rx
	invRy := 1.0 / ry
	scaleU := 0.5 * float64(sw-1)
	scaleV := 0.5 * float64(sh-1)
	for y := area.Min.Y; y < area.Max.Y; y++ {
		dy := float64(y) + 0.5 - cy
		for x := area.Min.X; x < area.Max.X; x++ {
			dx := float64(x) + 0.5 - cx
			u := (dx*cos + dy*sin) * invRx
			v := (-dx*sin + dy*cos) * invRy
			if u < -1 || u > 1 || v < -1 || v > 1 {
				continue
			}
			sx := float64(sb.Min.X) + (u+1)*scaleU
			sy := float64(sb.Min.Y) + (v+1)*scaleV
			sr, sg, sbl, sa := sampleBilinearRGBA64(sprite, sx, sy)
			if sa < 0.5 {
				continue
			}
			a := mul16(clampU16Float(sa), grain.Opacity)
			if clip != nil {
				a = mul16(a, clip.Alpha16At(x, y).A)
			}
			if a == 0 {
				continue
			}
			invSA := 65535.0 / sa
			r16 := clampU16Float(sr * invSA)
			g16 := clampU16Float(sg * invSA)
			b16 := clampU16Float(sbl * invSA)
			if hasJitter {
				r16, g16, b16 = ApplyDryGrainJitter(r16, g16, b16, grain)
			}
			if useSpace {
				BlendPixelInSpace(dst, x, y, r16, g16, b16, a, BlendNormal, colorSpace)
			} else {
				blendPixel(dst, x, y, r16, g16, b16, a)
			}
		}
	}
}

func (pass *rasterPass) rasterizeOperationCoverageAlongStroke(size image.Point, op Operation) ([]uint32, []float64, int, int, error) {
	n := size.X * size.Y
	combined := make([]uint32, n)
	tSum := make([]float64, n)
	wSum := make([]float64, n)
	lo, hi := size.Y, 0
	invScale := 1.0 / float64(max(1, pass.scale))
	for _, span := range op.PressureSpans {
		if span.Opacity == 0 {
			continue
		}
		segs, err := pass.parsePath(span.Path, false)
		if err != nil {
			return nil, nil, 0, 0, err
		}
		cov := rasterizeCoverageOptions(&pass.raster, size, segs, 0, "", "", nil, op.FillRule)
		cLo, cHi := pass.raster.CoverageRows()
		if cHi <= cLo {
			continue
		}
		lo, hi = min(lo, cLo), max(hi, cHi)
		if op.BrushTexture != nil {
			for y := cLo; y < cHi; y++ {
				docY := (float64(y) + 0.5) * invScale
				rowBase := y * size.X
				for x := range size.X {
					c := cov[rowBase+x]
					if c == 0 {
						continue
					}
					v16 := mul16(uint16(c), span.Opacity)
					if v16 == 0 {
						continue
					}
					docX := (float64(x) + 0.5) * invScale
					uPx, vNorm := span.LocalUV(docX, docY)
					texCov := op.BrushTexture.EvaluateCoverage(docX, docY, uPx, vNorm, span.Pressure, span.T)
					v := uint32(mul16(v16, clampU16Float(texCov*65535.0)))
					if v == 0 {
						continue
					}
					idx := rowBase + x
					if v > combined[idx] {
						combined[idx] = v
					}
					wf := float64(v)
					tSum[idx] += wf * span.T
					wSum[idx] += wf
				}
			}
		} else {
			base := cLo * size.X
			for i, c := range cov[base : cHi*size.X] {
				if c == 0 {
					continue
				}
				v := uint32(mul16(uint16(c), span.Opacity))
				idx := base + i
				if v > combined[idx] {
					combined[idx] = v
				}
				wf := float64(v)
				tSum[idx] += wf * span.T
				wSum[idx] += wf
			}
		}
	}
	if hi <= lo {
		return combined, nil, 0, 0, nil
	}
	spanT := make([]float64, n)
	for idx := lo * size.X; idx < hi*size.X; idx++ {
		if wSum[idx] > 0 {
			spanT[idx] = clamp01(tSum[idx] / wSum[idx])
		}
	}
	return combined, spanT, lo, hi, nil
}

type strokeCenterlineSeg struct {
	x0, y0, x1, y1 float64
	dx, dy, len2   float64
	t0, t1         float64
}

type strokeCenterline struct {
	segs []strokeCenterlineSeg
}

func (pass *rasterPass) buildStrokeCenterline(pathData string) (*strokeCenterline, error) {
	segments, err := pass.parsePath(pathData, true)
	if err != nil {
		return nil, err
	}
	var pts [][2]float64
	var start, pen [2]float64
	const flattenTol = 0.5
	for _, seg := range segments {
		switch seg.kind {
		case "M":
			p := [2]float64{float64(seg.points[0].x), float64(seg.points[0].y)}
			pts = append(pts, p)
			start, pen = p, p
		case "L":
			p := [2]float64{float64(seg.points[0].x), float64(seg.points[0].y)}
			pts = append(pts, p)
			pen = p
		case "Q":
			p1 := [2]float64{float64(seg.points[0].x), float64(seg.points[0].y)}
			p2 := [2]float64{float64(seg.points[1].x), float64(seg.points[1].y)}
			pts = adaptiveFlattenQuad(pts, pen, p1, p2, flattenTol, 0)
			pen = p2
		case "C":
			p1 := [2]float64{float64(seg.points[0].x), float64(seg.points[0].y)}
			p2 := [2]float64{float64(seg.points[1].x), float64(seg.points[1].y)}
			p3 := [2]float64{float64(seg.points[2].x), float64(seg.points[2].y)}
			pts = adaptiveFlattenCube(pts, pen, p1, p2, p3, flattenTol, 0)
			pen = p3
		case "Z":
			if pen != start {
				pts = append(pts, start)
				pen = start
			}
		}
	}
	if len(pts) < 2 {
		return nil, nil
	}
	cum := make([]float64, len(pts))
	for i := 1; i < len(pts); i++ {
		cum[i] = cum[i-1] + math.Hypot(pts[i][0]-pts[i-1][0], pts[i][1]-pts[i-1][1])
	}
	total := cum[len(pts)-1]
	if total <= 1e-9 {
		return nil, nil
	}
	invTotal := 1.0 / total
	cl := &strokeCenterline{segs: make([]strokeCenterlineSeg, 0, len(pts)-1)}
	for i := 1; i < len(pts); i++ {
		dx := pts[i][0] - pts[i-1][0]
		dy := pts[i][1] - pts[i-1][1]
		l2 := dx*dx + dy*dy
		if l2 <= 1e-12 {
			continue
		}
		cl.segs = append(cl.segs, strokeCenterlineSeg{
			x0: pts[i-1][0], y0: pts[i-1][1],
			x1: pts[i][0], y1: pts[i][1],
			dx: dx, dy: dy, len2: l2,
			t0: cum[i-1] * invTotal, t1: cum[i] * invTotal,
		})
	}
	if len(cl.segs) == 0 {
		return nil, nil
	}
	return cl, nil
}

func (cl *strokeCenterline) nearestT(px, py float64) float64 {
	bestDist2 := math.MaxFloat64
	bestT := 0.0
	for _, s := range cl.segs {
		u := ((px-s.x0)*s.dx + (py-s.y0)*s.dy) / s.len2
		if u < 0 {
			u = 0
		} else if u > 1 {
			u = 1
		}
		qx := s.x0 + u*s.dx
		qy := s.y0 + u*s.dy
		d2 := (px-qx)*(px-qx) + (py-qy)*(py-qy)
		if d2 < bestDist2 {
			bestDist2 = d2
			bestT = s.t0 + u*(s.t1-s.t0)
		}
	}
	return clamp01(bestT)
}
