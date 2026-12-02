package pilot

import (
	"context"
	"crypto/sha256"
	"fmt"
	"image"
	"image/color"

	"golang.org/x/image/draw"
)

const MaxObservationContext = 560

type Occlusion struct {
	CoveragePixels     int             `json:"coverage_pixels"`
	OpaqueOverdraw     int             `json:"opaque_overdraw_pixels"`
	TranslucentOverlay int             `json:"translucent_overlay_pixels"`
	CoveringLayers     []LayerCoverage `json:"covering_layers,omitempty"`
}

type LayerCoverage struct {
	LayerID       string `json:"layer_id"`
	OverlapPixels int    `json:"overlap_pixels"`
}

type ScopedRenders struct {
	Object    ScopedObject
	Full      *image.NRGBA
	Isolated  *image.NRGBA
	Bounds    image.Rectangle
	Occlusion *Occlusion
}

// Observe uses frozen inputs for the composite, isolated object and foreground.
func Observe(ctx context.Context, rev Revision, scope Scope) (ScopedRenders, error) {
	if err := ctx.Err(); err != nil {
		return ScopedRenders{}, err
	}
	object, err := rev.ScopeObject(scope)
	if err != nil {
		return ScopedRenders{}, err
	}
	full, err := RenderContext(ctx, rev, "full", "")
	if err != nil {
		return ScopedRenders{}, err
	}
	result := ScopedRenders{Object: object, Full: full}
	if scope.Kind == "shape" {
		canvas := image.NewRGBA64(full.Bounds())
		op := Operation{Path: rev.Shapes[scope.ID].Path, Color: "#ffffff"}
		var pass rasterPass
		if err := pass.drawOperation(ctx, canvas, op); err != nil {
			return ScopedRenders{}, err
		}
		result.Isolated, err = toStraightAlpha(ctx, canvas)
		if err != nil {
			return ScopedRenders{}, err
		}
		result.Bounds = alphaBounds(result.Isolated)
		if err := ctx.Err(); err != nil {
			return ScopedRenders{}, err
		}
		return result, nil
	}
	if object.ReferenceOnly {
		layerID := object.ID
		if scope.Kind == "mark" {
			layerID = object.LayerID
		}
		if err := rev.checkDrawing(func(layer Layer, mark Mark) bool {
			return layer.ID == layerID && (scope.Kind == "layer" || mark.ID == object.ID)
		}); err != nil {
			return ScopedRenders{}, fmt.Errorf("E_STALE: %w", err)
		}
	}
	result.Isolated, err = renderDrawing(ctx, rev, "full", func(_ Layer, i int) bool {
		return i >= object.start && i < object.end
	})
	if err != nil {
		return ScopedRenders{}, err
	}
	result.Bounds = alphaBounds(result.Isolated)
	if !object.ReferenceOnly && !result.Bounds.Empty() {
		above, err := renderDrawing(ctx, rev, "full", func(layer Layer, i int) bool {
			return !layer.ReferenceOnly && i >= object.end
		})
		if err != nil {
			return ScopedRenders{}, err
		}
		result.Occlusion = measureOcclusion(result.Isolated, above, result.Bounds)
		var end int
		for _, layer := range rev.Layers {
			start := max(end, object.end)
			end += len(layer.Marks)
			if layer.ReferenceOnly || end <= start {
				continue
			}
			if err := ctx.Err(); err != nil {
				return ScopedRenders{}, err
			}
			foreground, err := renderDrawing(ctx, rev, "full", func(_ Layer, i int) bool {
				return i >= start && i < end
			})
			if err != nil {
				return ScopedRenders{}, err
			}
			coverage := measureOcclusion(result.Isolated, foreground, result.Bounds)
			overlap := coverage.OpaqueOverdraw + coverage.TranslucentOverlay
			if overlap != 0 {
				result.Occlusion.CoveringLayers = append(result.Occlusion.CoveringLayers, LayerCoverage{layer.ID, overlap})
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return ScopedRenders{}, err
	}
	return result, nil
}

func measureOcclusion(isolated, above *image.NRGBA, bounds image.Rectangle) *Occlusion {
	var result Occlusion
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			if isolated.NRGBAAt(x, y).A == 0 {
				continue
			}
			result.CoveragePixels++
			switch above.NRGBAAt(x, y).A {
			case 255:
				result.OpaqueOverdraw++
			case 0:
			default:
				result.TranslucentOverlay++
			}
		}
	}
	return &result
}

func alphaBounds(img *image.NRGBA) image.Rectangle {
	bounds := img.Bounds()
	left, top, right, bottom := bounds.Max.X, bounds.Max.Y, bounds.Min.X, bounds.Min.Y
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			if img.NRGBAAt(x, y).A != 0 {
				left, top = min(left, x), min(top, y)
				right, bottom = max(right, x+1), max(bottom, y+1)
			}
		}
	}
	if right <= left || bottom <= top {
		return image.Rectangle{}
	}
	return image.Rect(left, top, right, bottom)
}

func Thumbnail(img image.Image) *image.NRGBA {
	const maxThumbnail = 256
	b := img.Bounds()
	maxSide := max(b.Dx(), b.Dy())
	side := min(maxSide, maxThumbnail)
	thumb := image.NewNRGBA(image.Rect(0, 0, max(1, b.Dx()*side/maxSide), max(1, b.Dy()*side/maxSide)))
	draw.ApproxBiLinear.Scale(thumb, thumb.Bounds(), img, b, draw.Src, nil)
	return thumb
}

type PixelDiff struct {
	Changed int    `json:"changed_pixels"`
	Bounds  [4]int `json:"bounds_xywh"`
}

func CompareImages(before, after *image.NRGBA) (*image.NRGBA, PixelDiff) {
	img, diff, _ := CompareImagesContext(context.Background(), before, after)
	return img, diff
}

// CompareImagesContext discards a partially computed comparison on cancellation.
func CompareImagesContext(ctx context.Context, before, after *image.NRGBA) (*image.NRGBA, PixelDiff, error) {
	if err := ctx.Err(); err != nil {
		return nil, PixelDiff{}, err
	}
	bounds := before.Bounds()
	out := image.NewNRGBA(bounds)
	var area image.Rectangle
	changed := 0
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		if err := ctx.Err(); err != nil {
			return nil, PixelDiff{}, err
		}
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			p, q := before.NRGBAAt(x, y), after.NRGBAAt(x, y)
			if p == q {
				q.A /= 3
				if q.A == 0 {
					q = color.NRGBA{}
				}
				out.SetNRGBA(x, y, q)
				continue
			}
			out.SetNRGBA(x, y, color.NRGBA{R: 230, G: 69, B: 96, A: 255})
			area = area.Union(image.Rect(x, y, x+1, y+1))
			changed++
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, PixelDiff{}, err
	}
	return out, PixelDiff{Changed: changed, Bounds: [4]int{area.Min.X, area.Min.Y, area.Dx(), area.Dy()}}, nil
}

// RenderDigest identifies normalized straight-alpha pixels, not a PNG encoding.
func RenderDigest(profile string, img *image.NRGBA) string {
	b := img.Bounds()
	hash := sha256.New()
	fmt.Fprintf(hash, "dezirobroso-render-v1\n%q\n%d %d\nstraight-alpha RGBA8\n", profile, b.Dx(), b.Dy())
	for y := b.Min.Y; y < b.Max.Y; y++ {
		start := img.PixOffset(b.Min.X, y)
		hash.Write(img.Pix[start : start+b.Dx()*4])
	}
	return fmt.Sprintf("%x", hash.Sum(nil))
}
