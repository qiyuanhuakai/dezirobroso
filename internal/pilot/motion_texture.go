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

func renderMotionTexture(ctx context.Context, rev Revision, drawing motionDrawing, pass *rasterPass, neutral *image.RGBA64) (*image.NRGBA, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	scale := max(1, pass.scale)
	canvas := image.NewRGBA64(image.Rect(0, 0, rev.Width*scale, rev.Height*scale))
	for _, index := range drawing.indices {
		op := rev.Frozen[index]
		if neutral != nil {
			if err := pass.drawOperation(ctx, neutral, op); err != nil {
				return nil, err
			}
		}
		if drawing.part.Clip != nil {
			op.ClipPath = ""
		}
		if err := pass.drawOperation(ctx, canvas, op); err != nil {
			return nil, err
		}
	}
	return toStraightAlpha(ctx, canvas)
}
