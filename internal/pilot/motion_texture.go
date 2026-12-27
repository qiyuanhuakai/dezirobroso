package pilot

import (
	"context"
	"fmt"
	"image"
	"slices"
)

// MotionTextureInfo describes a full-canvas texture in document pixels.
type MotionTextureInfo struct {
	PartID      string      `json:"part_id"`
	Name        string      `json:"name"`
	Canvas      [2]int      `json:"canvas_px"`
	Bounds      [4]int      `json:"texture_bounds_xywh"`
	DynamicClip *MotionClip `json:"dynamic_clip,omitempty"`
}

// RenderMotionPart isolates the same RGBA8 texture used by the motion PSD.
// Its original canvas size preserves registration when an image is shared.
func RenderMotionPart(ctx context.Context, rev Revision, id string) (*image.NRGBA, MotionTextureInfo, error) {
	return RenderMotionPartAtScale(ctx, rev, id, 1)
}

// RenderMotionPartAtScale replays an isolated part at the export raster scale.
func RenderMotionPartAtScale(ctx context.Context, rev Revision, id string, scale int) (*image.NRGBA, MotionTextureInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, MotionTextureInfo{}, err
	}
	if err := checkRasterScale(rev, scale); err != nil {
		return nil, MotionTextureInfo{}, err
	}
	if err := rev.checkDrawingIndex(); err != nil {
		return nil, MotionTextureInfo{}, fmt.Errorf("E_STALE: %w", err)
	}
	layout, err := rev.resolveMotion()
	if err != nil {
		return nil, MotionTextureInfo{}, err
	}
	at := slices.IndexFunc(layout.drawings, func(d motionDrawing) bool { return d.part.ID == id })
	if at < 0 {
		return nil, MotionTextureInfo{}, fmt.Errorf("E_EXPORT_SCOPE: motion part %q is missing or disabled", id)
	}
	drawing := layout.drawings[at]
	marks := make(map[string]bool, len(drawing.indices))
	for _, index := range drawing.indices {
		marks[rev.Frozen[index].ID] = true
	}
	if err := rev.checkDrawing(func(_ Layer, mark Mark) bool { return marks[mark.ID] }); err != nil {
		return nil, MotionTextureInfo{}, fmt.Errorf("E_STALE: %w", err)
	}
	img, err := renderMotionTexture(ctx, rev, drawing, &rasterPass{scale: scale}, nil)
	if err != nil {
		return nil, MotionTextureInfo{}, err
	}
	bounds := alphaBounds(img)
	if err := ctx.Err(); err != nil {
		return nil, MotionTextureInfo{}, err
	}
	info := MotionTextureInfo{PartID: id, Name: drawing.part.Name, Canvas: [2]int{img.Bounds().Dx(), img.Bounds().Dy()},
		Bounds: [4]int{bounds.Min.X, bounds.Min.Y, bounds.Dx(), bounds.Dy()}, DynamicClip: drawing.part.Clip}
	return img, info, nil
}

func motionLayerNeedsOffscreen(layer Layer) bool {
	return motionLayerNeedsOffscreenOpts(layer, motionTextureOptions{})
}

type motionTextureOptions struct {
	skipLayerOpacity bool
	skipLayerBlend   bool
	skipLayerMask    bool
}

func motionLayerNeedsOffscreenOpts(layer Layer, opts motionTextureOptions) bool {
	effMask := layer.Mask
	if opts.skipLayerMask {
		effMask = nil
	}
	effOpacity := layer.opacity()
	if opts.skipLayerOpacity {
		effOpacity = 65535
	}
	effBlend := layer.BlendMode
	if opts.skipLayerBlend {
		effBlend = ""
	}
	return effMask != nil ||
		effOpacity < 65535 ||
		!isNormalBlend(effBlend) ||
		layer.BlurRadius > 0 ||
		!layer.ColorAdjust.IsZero() ||
		len(layer.Effects) > 0 ||
		(layer.Texture != nil && layer.Texture.Strength > 0) ||
		layer.Symmetry != nil ||
		layer.Warp != nil ||
		!layer.LineartTint.IsZero()
}

func renderMotionTexture(ctx context.Context, rev Revision, drawing motionDrawing, pass *rasterPass, neutral *image.RGBA64) (*image.NRGBA, error) {
	return renderMotionTextureWithOptions(ctx, rev, drawing, pass, neutral, motionTextureOptions{})
}

func renderMotionTextureWithOptions(ctx context.Context, rev Revision, drawing motionDrawing, pass *rasterPass, neutral *image.RGBA64, opts motionTextureOptions) (*image.NRGBA, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	scale := max(1, pass.scale)
	bounds := image.Rect(0, 0, rev.Width*scale, rev.Height*scale)
	canvas := image.NewRGBA64(bounds)

	// Map each frozen operation index to its owning Layer index.
	opToLayer := make([]int, 0, len(rev.Frozen))
	for li, layer := range rev.Layers {
		for range layer.Marks {
			opToLayer = append(opToLayer, li)
		}
	}

	flushLayerRun := func(li int, indices []int) error {
		if len(indices) == 0 {
			return nil
		}
		if li < 0 || li >= len(rev.Layers) || !motionLayerNeedsOffscreenOpts(rev.Layers[li], opts) {
			for _, index := range indices {
				op := rev.Frozen[index]
				if neutral != nil {
					if err := pass.drawOperation(ctx, neutral, op); err != nil {
						return err
					}
				}
				if drawing.part.Clip != nil {
					op.ClipPath = ""
				}
				if err := pass.drawOperation(ctx, canvas, op); err != nil {
					return err
				}
			}
			return nil
		}

		layer := rev.Layers[li]
		effMask := layer.Mask
		if opts.skipLayerMask {
			effMask = nil
		}
		effOpacity := layer.opacity()
		if opts.skipLayerOpacity {
			effOpacity = 65535
		}
		effBlend := layer.BlendMode
		if opts.skipLayerBlend {
			effBlend = ""
		}
		layerBuf := image.NewRGBA64(bounds)
		var neutralBuf *image.RGBA64
		if neutral != nil {
			neutralBuf = image.NewRGBA64(bounds)
		}
		for _, index := range indices {
			op := rev.Frozen[index]
			if neutralBuf != nil {
				if err := pass.drawOperation(ctx, neutralBuf, op); err != nil {
					return err
				}
			}
			if drawing.part.Clip != nil {
				op.ClipPath = ""
			}
			if err := pass.drawOperation(ctx, layerBuf, op); err != nil {
				return err
			}
		}

		applyPost := func(buf *image.RGBA64, dst *image.RGBA64) error {
			active := rgba64AlphaBounds(buf)
			if active.Empty() {
				return nil
			}
			outBuf, outActive, pooled, err := applyBufferPostProcessingWithUnderneath(
				ctx, buf, active, false,
				layer.BlurRadius, layer.Texture, layer.ColorAdjust,
				layer.LineartTint, layer.Symmetry, layer.Warp,
				effMask, layer.Effects, nil, rev.Width, rev.Height, scale,
			)
			if err != nil {
				if pooled {
					putRGBA64(outBuf, outBuf.Rect)
				}
				return err
			}
			if !outActive.Empty() {
				compositeOffscreenLayerInSpace(dst, outBuf, outActive, effOpacity, effBlend, layer.ColorSpace, nil)
			}
			if pooled {
				putRGBA64(outBuf, outBuf.Rect)
			}
			return nil
		}

		if neutralBuf != nil {
			if err := applyPost(neutralBuf, neutral); err != nil {
				return err
			}
		}
		return applyPost(layerBuf, canvas)
	}

	curLayer := -1
	var run []int
	for _, index := range drawing.indices {
		li := -1
		if index >= 0 && index < len(opToLayer) {
			li = opToLayer[index]
		}
		if len(run) > 0 && li != curLayer {
			if err := flushLayerRun(curLayer, run); err != nil {
				return nil, err
			}
			run = run[:0]
		}
		curLayer = li
		run = append(run, index)
	}
	if err := flushLayerRun(curLayer, run); err != nil {
		return nil, err
	}
	return toStraightAlpha(ctx, canvas)
}
