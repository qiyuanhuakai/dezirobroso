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
const MaxStrokeWidth = 24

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
	for len(tokens) > 0 {
		kind := tokens[0]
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
	z.Reset(size.X, size.Y)
	if stroke > 0 {
		strokeContours(z, segments, stroke/2)
	} else {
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
	}
	return z.Coverage16()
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
			const steps = 32
			for i := 1; i <= steps; i++ {
				t := float32(i) / steps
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
	return renderDrawingAtScale(ctx, rev, mode, scale, func(layer Layer, _ int) bool {
		return selectsLayer(layer, layerID) && (layerID != "" || !layer.Alternate)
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

// renderDrawing takes an already checked revision and preserves its operation order.
func renderDrawing(ctx context.Context, rev Revision, mode string, selectMark func(Layer, int) bool) (*image.NRGBA, error) {
	return renderDrawingAtScale(ctx, rev, mode, 1, selectMark)
}

func renderDrawingAtScale(ctx context.Context, rev Revision, mode string, scale int, selectMark func(Layer, int) bool) (*image.NRGBA, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := checkRasterScale(rev, scale); err != nil {
		return nil, err
	}
	canvas := image.NewRGBA64(image.Rect(0, 0, rev.Width*scale, rev.Height*scale))
	pass := rasterPass{scale: scale}
	index := 0
	for _, layer := range rev.Layers {
		for _, mark := range layer.Marks {
			op := rev.Frozen[index]
			selected := selectMark(layer, index)
			index++
			if !selected || !rev.drawsInMode(mark, mode) {
				continue
			}
			if mode == "lineart" && mark.Stage != Lineart {
				// Occluding shapes must still hide guide lines beneath them.
				op.Color = "#fffcf3"
			}
			if err := pass.drawOperation(ctx, canvas, op); err != nil {
				return nil, fmt.Errorf("operation %q: %w", op.ID, err)
			}
		}
	}
	return toStraightAlpha(ctx, canvas)
}

func toStraightAlpha(ctx context.Context, canvas *image.RGBA64) (*image.NRGBA, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dst := image.NewNRGBA(canvas.Bounds())
	for y := canvas.Rect.Min.Y; y < canvas.Rect.Max.Y; y++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for x := canvas.Rect.Min.X; x < canvas.Rect.Max.X; x++ {
			p := canvas.RGBA64At(x, y)
			a := uint32(p.A)
			if a < 129 {
				continue
			}
			dst.SetNRGBA(x, y, color.NRGBA{
				R: uint8((uint32(p.R)*255 + a/2) / a),
				G: uint8((uint32(p.G)*255 + a/2) / a),
				B: uint8((uint32(p.B)*255 + a/2) / a),
				A: uint8((a*255 + 32767) / 65535),
			})
		}
	}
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
	raster    vector.Rasterizer
	scale     int
	clips     map[string]*image.Alpha16
	clipSize  image.Point
	clipBytes int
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
	size := dst.Bounds().Size()
	clip, err := pass.operationClip(ctx, size, op)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	r, g, b := uint16(rgb>>16)*257, uint16(rgb>>8&255)*257, uint16(rgb&255)*257
	if op.isDryStamp() {
		for _, grain := range op.DryGrains {
			if err := ctx.Err(); err != nil {
				return err
			}
			drawDryGrain(dst, clip, scaledDryGrain(grain, pass.scale), r, g, b)
		}
		return ctx.Err()
	}
	segments, err := pass.parsePath(op.Path, op.Stroke > 0)
	if err != nil {
		return err
	}
	stroke := op.Stroke * float32(max(1, pass.scale))
	samples := rasterizeCoverage(&pass.raster, size, segments, stroke)
	area := image.Rectangle{Max: size}
	if clip != nil {
		area = area.Intersect(clip.Rect)
	}
	for y := area.Min.Y; y < area.Max.Y; y++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		start := y * size.X
		row := samples[start+area.Min.X : start+area.Max.X]
		var clipRow []byte
		if clip != nil {
			clipStart := clip.PixOffset(area.Min.X, y)
			clipRow = clip.Pix[clipStart : clipStart+2*len(row)]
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
			if a != 0 {
				blendPixel(dst, area.Min.X+i, y, r, g, b, a)
			}
		}
	}
	return ctx.Err()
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
				blendPixel(dst, x, y, r, g, b, a)
			}
		}
	}
}

func paintRGB(op Operation) (uint64, error) {
	if !(op.Stroke >= 0 && op.Stroke <= MaxStrokeWidth) {
		return 0, fmt.Errorf("expected stroke width in [0, %d]", MaxStrokeWidth)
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
