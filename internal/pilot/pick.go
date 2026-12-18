package pilot

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"math"
	"slices"
)

const MaxPixelPickHits = 64
const MaxPixelPickPoints = 128
const MaxPixelSampleRadius = 16

type PixelColorSample struct {
	Hex      string   `json:"hex"`
	RGBA     [4]uint8 `json:"rgba"`
	MeanHex  string   `json:"mean_hex"`
	MeanRGBA [4]uint8 `json:"mean_rgba"`
}

type PixelPick struct {
	XY        [2]int            `json:"xy"`
	Hits      []PixelHit        `json:"hits"`
	Truncated bool              `json:"truncated"`
	Color     *PixelColorSample `json:"color,omitempty"`
}

type PixelHit struct {
	Object          ScopedObject `json:"object"`
	LayerName       string       `json:"layer_name"`
	AlphaQ16        uint16       `json:"alpha_q16"`
	CoveredByOpaque bool         `json:"covered_by_opaque"`
}

// PickPixel reads the canonical coverage of saved drawing marks in front-to-back order.
func PickPixel(ctx context.Context, rev Revision, at image.Point, limit int, includeOccluded bool) (PixelPick, error) {
	results, err := PickPixels(ctx, rev, []image.Point{at}, limit, includeOccluded)
	if err != nil {
		return PixelPick{XY: [2]int{at.X, at.Y}, Hits: []PixelHit{}}, err
	}
	return results[0], nil
}

// PickPixels reads multiple document pixels in order using one drawing snapshot.
// A mark is rasterized once for the batch and completed points stop sampling.
func PickPixels(ctx context.Context, rev Revision, points []image.Point, limit int, includeOccluded bool) ([]PixelPick, error) {
	return PickDrawingPixels(ctx, rev, points, PixelPickOptions{
		Mode: "full", Scale: 1, Limit: limit, IncludeOccluded: includeOccluded,
	})
}

type PixelPickOptions struct {
	Mode            string
	Scale           int
	Limit           int
	IncludeOccluded bool
	SampleColor     bool
	SampleRadius    int
}

// PickDrawingPixels samples the same stage and raster grid as RenderAtScale.
// Points are zero-based pixels on that output grid.
func PickDrawingPixels(ctx context.Context, rev Revision, points []image.Point, options PixelPickOptions) ([]PixelPick, error) {
	if options.Mode == "layout" {
		return nil, fmt.Errorf("E_SCHEMA: pick requires a drawing mode")
	}
	if err := checkRasterScale(rev, options.Scale); err != nil {
		return nil, err
	}
	if options.Limit < 1 || options.Limit > MaxPixelPickHits {
		return nil, fmt.Errorf("E_SCHEMA: pick limit must be in [1, %d]", MaxPixelPickHits)
	}
	if len(points) < 1 || len(points) > MaxPixelPickPoints {
		return nil, fmt.Errorf("E_SCHEMA: pick requires between 1 and %d points", MaxPixelPickPoints)
	}
	if options.SampleRadius < 0 || options.SampleRadius > MaxPixelSampleRadius {
		return nil, fmt.Errorf("E_SCHEMA: pick sample_radius must be in [0, %d]", MaxPixelSampleRadius)
	}
	canvas := image.Pt(rev.Width*options.Scale, rev.Height*options.Scale)
	results := make([]PixelPick, len(points))
	for i, at := range points {
		if !at.In(image.Rectangle{Max: canvas}) {
			return nil, fmt.Errorf("E_BOUNDS: pixel (%d,%d) is outside the %d × %d canvas", at.X, at.Y, canvas.X, canvas.Y)
		}
		results[i] = PixelPick{XY: [2]int{at.X, at.Y}, Hits: []PixelHit{}}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := rev.CheckRender(options.Mode, ""); err != nil {
		return nil, err
	}
	if options.SampleColor {
		rendered, err := RenderAtScale(ctx, rev, options.Mode, "", options.Scale)
		if err != nil {
			return nil, fmt.Errorf("E_RENDER: %w", err)
		}
		for i, at := range points {
			sample := sampleRenderedColor(rendered, at, options.SampleRadius)
			results[i].Color = &sample
		}
	}

	sampler := pixelSampler{canvas: canvas, pass: rasterPass{scale: options.Scale},
		points: points, done: make([]bool, len(points)), clips: make(map[string][]uint16)}
	covered := make([]bool, len(points))
	alphas := make([]uint16, len(points))
	remaining := len(points)
	offset := len(rev.Frozen)
	for i := len(rev.Layers) - 1; i >= 0; i-- {
		layer := rev.Layers[i]
		offset -= len(layer.Marks)
		if layer.ReferenceOnly || layer.Alternate || layer.Hidden {
			continue
		}
		for j := len(layer.Marks) - 1; j >= 0; j-- {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			mark, op := layer.Marks[j], rev.Frozen[offset+j]
			if !rev.drawsInMode(mark, options.Mode) {
				continue
			}
			if err := sampler.operationAlpha(op, alphas); err != nil {
				return nil, fmt.Errorf("E_RENDER: operation %q: %w", mark.ID, err)
			}
			var object ScopedObject
			for k, alpha := range alphas {
				if alpha == 0 {
					continue
				}
				result := &results[k]
				if len(result.Hits) == options.Limit {
					result.Truncated = true
					sampler.done[k] = true
					remaining--
					continue
				}
				if object.ID == "" {
					object = ScopedObject{Scope: Scope{Kind: "mark", ID: mark.ID}, LayerID: layer.ID}
					object.describeMark(mark)
				}
				result.Hits = append(result.Hits, PixelHit{
					Object: object, LayerName: layer.Name, AlphaQ16: alpha, CoveredByOpaque: covered[k],
				})
				if alpha == math.MaxUint16 {
					covered[k] = true
					if !options.IncludeOccluded {
						sampler.done[k] = true
						remaining--
					}
				}
			}
			if remaining == 0 {
				return results, ctx.Err()
			}
		}
	}
	return results, ctx.Err()
}

type pixelSampler struct {
	canvas image.Point
	pass   rasterPass
	points []image.Point
	done   []bool
	clips  map[string][]uint16
}

func (s *pixelSampler) operationAlpha(op Operation, alphas []uint16) error {
	clear(alphas)
	opacity := op.opacity()
	if opacity == 0 {
		return nil
	}
	dry := op.isDryStamp()
	if !dry {
		if err := s.pathAlphaStyled(op, alphas); err != nil {
			return err
		}
		if op.ClipPath == "" && len(op.ClipPaths) == 0 && len(op.OcclusionPaths) == 0 {
			if opacity != math.MaxUint16 {
				for i, alpha := range alphas {
					alphas[i] = mul16(alpha, opacity)
				}
			}
			return nil
		}
		if !slices.ContainsFunc(alphas, func(a uint16) bool { return a != 0 }) {
			return nil
		}
	}
	clipped, err := s.clipSamples(op.ClipPath)
	if err != nil {
		return err
	}
	var extraClips [][]uint16
	for _, path := range op.ClipPaths {
		samples, err := s.clipSamples(path)
		if err != nil {
			return err
		}
		extraClips = append(extraClips, samples)
	}
	var hidden [][]uint16
	for _, path := range op.OcclusionPaths {
		samples, err := s.clipSamples(path)
		if err != nil {
			return err
		}
		hidden = append(hidden, samples)
	}
	for i, at := range s.points {
		if s.done[i] {
			continue
		}
		clipAlpha := uint16(math.MaxUint16)
		if clipped != nil {
			clipAlpha = clipped[i]
		}
		for _, samples := range extraClips {
			clipAlpha = mul16(clipAlpha, samples[i])
		}
		for _, samples := range hidden {
			clipAlpha = mul16(clipAlpha, math.MaxUint16-samples[i])
		}
		if dry {
			if clipAlpha != 0 {
				alphas[i] = sampleDryAlpha(op.DryGrains, at, clipAlpha, s.pass.scale)
			}
		} else {
			alphas[i] = mul16(mul16(alphas[i], clipAlpha), opacity)
		}
	}
	return nil
}

func (s *pixelSampler) clipSamples(path string) ([]uint16, error) {
	if path == "" {
		return nil, nil
	}
	if samples := s.clips[path]; samples != nil {
		return samples, nil
	}
	samples := make([]uint16, len(s.points))
	if err := s.pathAlpha(path, 0, samples); err != nil {
		return nil, err
	}
	// A point that was complete when this clip was cached stays complete.
	s.clips[path] = samples
	return samples, nil
}

func sampleDryAlpha(grains []DryGrain, at image.Point, clipAlpha uint16, scale int) uint16 {
	area := image.Rectangle{Min: at, Max: at.Add(image.Pt(1, 1))}
	var clip *image.Alpha16
	if clipAlpha != math.MaxUint16 {
		clip = image.NewAlpha16(area)
		clip.SetAlpha16(at.X, at.Y, color.Alpha16{A: clipAlpha})
	}
	pixel := image.NewRGBA64(area)
	for _, grain := range grains {
		drawDryGrain(pixel, clip, scaledDryGrain(grain, scale), 0, 0, 0)
	}
	return pixel.RGBA64At(at.X, at.Y).A
}

func (s *pixelSampler) pathAlphaStyled(op Operation, alphas []uint16) error {
	segments, err := s.pass.parsePath(op.Path, op.Stroke > 0)
	if err != nil {
		return err
	}
	low, high := segments[0].points[0], segments[0].points[0]
	for _, seg := range segments {
		for _, p := range seg.points[:pathPointCount(seg.kind)] {
			low.x, low.y = min(low.x, p.x), min(low.y, p.y)
			high.x, high.y = max(high.x, p.x), max(high.y, p.y)
		}
	}
	scale := max(1, s.pass.scale)
	stroke := op.Stroke * float32(scale)
	pad := stroke/2 + 1
	if op.BlurRadius > 0 {
		pad += op.BlurRadius * float32(scale) * 3
	}
	scaledDash := scaleStrokeDash(op.StrokeDash, scale)
	var mask []uint32
	for i, at := range s.points {
		x, y := float32(at.X), float32(at.Y)
		if s.done[i] || x < low.x-pad || x > high.x+pad || y < low.y-pad || y > high.y+pad {
			continue
		}
		if mask == nil {
			var err error
			var rowLo, rowHi int
			if len(op.PressureSpans) > 0 {
				mask, rowLo, rowHi, err = s.pass.rasterizeOperationCoverage(s.canvas, op)
				if err != nil {
					return err
				}
			} else {
				mask = rasterizeCoverageOptions(&s.pass.raster, s.canvas, segments, stroke, op.StrokeCap, op.StrokeJoin, scaledDash, op.FillRule)
				rowLo, rowHi = s.pass.raster.CoverageRows()
			}
			if op.BlurRadius > 0 {
				mask, _, _ = blurCoverage16Rows(mask, s.canvas.X, s.canvas.Y, rowLo, rowHi, float64(op.BlurRadius)*float64(scale))
			}
		}
		alphas[i] = uint16(mask[at.Y*s.canvas.X+at.X])
	}
	return nil
}

func (s *pixelSampler) pathAlpha(path string, stroke float32, alphas []uint16) error {
	segments, err := s.pass.parsePath(path, stroke > 0)
	if err != nil {
		return err
	}
	low, high := segments[0].points[0], segments[0].points[0]
	for _, seg := range segments {
		for _, p := range seg.points[:pathPointCount(seg.kind)] {
			low.x, low.y = min(low.x, p.x), min(low.y, p.y)
			high.x, high.y = max(high.x, p.x), max(high.y, p.y)
		}
	}
	// Bézier control points enclose the curve. Include the outline radius and antialiasing band.
	stroke *= float32(max(1, s.pass.scale))
	pad := stroke/2 + 1
	var mask []uint32
	for i, at := range s.points {
		x, y := float32(at.X), float32(at.Y)
		if s.done[i] || x < low.x-pad || x > high.x+pad || y < low.y-pad || y > high.y+pad {
			continue
		}
		if mask == nil {
			mask = rasterizeCoverage(&s.pass.raster, s.canvas, segments, stroke)
		}
		alphas[i] = uint16(mask[at.Y*s.canvas.X+at.X])
	}
	return nil
}

func sampleRenderedColor(img *image.NRGBA, at image.Point, radius int) PixelColorSample {
	c := img.NRGBAAt(at.X, at.Y)
	exact := [4]uint8{c.R, c.G, c.B, c.A}
	hex := fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
	if radius <= 0 {
		return PixelColorSample{
			Hex:      hex,
			RGBA:     exact,
			MeanHex:  hex,
			MeanRGBA: exact,
		}
	}
	bounds := img.Bounds()
	x0 := max(bounds.Min.X, at.X-radius)
	y0 := max(bounds.Min.Y, at.Y-radius)
	x1 := min(bounds.Max.X-1, at.X+radius)
	y1 := min(bounds.Max.Y-1, at.Y+radius)
	var sumR, sumG, sumB, sumA, count uint64
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			p := img.NRGBAAt(x, y)
			a := uint64(p.A)
			sumR += uint64(p.R) * a
			sumG += uint64(p.G) * a
			sumB += uint64(p.B) * a
			sumA += a
			count++
		}
	}
	var mr, mg, mb, ma uint8
	if count > 0 {
		ma = uint8((sumA + count/2) / count)
	}
	if sumA > 0 {
		mr = uint8((sumR + sumA/2) / sumA)
		mg = uint8((sumG + sumA/2) / sumA)
		mb = uint8((sumB + sumA/2) / sumA)
	}
	return PixelColorSample{
		Hex:      hex,
		RGBA:     exact,
		MeanHex:  fmt.Sprintf("#%02x%02x%02x", mr, mg, mb),
		MeanRGBA: [4]uint8{mr, mg, mb, ma},
	}
}
