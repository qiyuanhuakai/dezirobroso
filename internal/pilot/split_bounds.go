package pilot

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"math"
	"slices"
	"strings"

	"dezirobroso/internal/jointcap"
	"dezirobroso/internal/partinpaint"
)

func resolveSourceLayerIDsForPart(rev Revision, part MotionPart) []string {
	markSet := make(map[string]bool, len(part.Marks))
	for _, mid := range part.Marks {
		markSet[mid] = true
	}
	var layerIDs []string
	for _, layer := range rev.Layers {
		for _, m := range layer.Marks {
			if markSet[m.ID] {
				if !slices.Contains(layerIDs, layer.ID) {
					layerIDs = append(layerIDs, layer.ID)
				}
				break
			}
		}
	}
	return layerIDs
}

func findMotionDrawingByIDOrName(layout motionLayout, target string) *motionDrawing {
	for i := range layout.drawings {
		if layout.drawings[i].part.ID == target {
			return &layout.drawings[i]
		}
	}
	for i := range layout.drawings {
		if strings.EqualFold(layout.drawings[i].part.Name, target) {
			return &layout.drawings[i]
		}
	}
	return nil
}

// SplitJointCapsuleOnRevisionWithBounds splits the target enabled motion part into
// overlapping proximal/distal capsule halves and also returns the exact canvas
// rectangle, resolved part ID, and owning source layer IDs.
func SplitJointCapsuleOnRevisionWithBounds(ctx context.Context, rev Revision, opts JointCapRigOptions) (res *jointcap.SplitResult, canvasRect image.Rectangle, partID string, sourceLayerIDs []string, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err = rev.checkDrawingIndex(); err != nil {
		return nil, image.Rectangle{}, "", nil, fmt.Errorf("E_STALE: %w", err)
	}
	target := strings.TrimSpace(opts.PartID)
	if target == "" {
		return nil, image.Rectangle{}, "", nil, motionError("", "joint capsule split requires part_id")
	}
	layout, err := rev.resolveMotion()
	if err != nil {
		return nil, image.Rectangle{}, "", nil, err
	}
	var crop image.Rectangle
	var cropImg *image.NRGBA
	var resolvedPartID string

	if matched := findMotionDrawingByIDOrName(layout, target); matched != nil {
		pass := rasterPass{scale: 1}
		crop, cropImg, err = renderV0435PartCrop(ctx, rev, *matched, nil, &pass)
		if err != nil {
			return nil, image.Rectangle{}, "", nil, err
		}
		resolvedPartID = matched.part.ID
		sourceLayerIDs = resolveSourceLayerIDsForPart(rev, matched.part)
	} else {
		_, layer, mpID, rerr := ResolveLayerOrMotionPart(rev, target)
		if rerr != nil {
			return nil, image.Rectangle{}, "", nil, motionError(target, "enabled part or layer not found for joint capsule split")
		}
		fullImg, renderErr := RenderDrawingAtScale(ctx, rev, layer.ID, 1)
		if renderErr != nil {
			return nil, image.Rectangle{}, "", nil, renderErr
		}
		crop, cropImg = cropToAlphaBounds(fullImg)
		resolvedPartID = mpID
		sourceLayerIDs = []string{layer.ID}
	}
	if crop.Empty() || cropImg == nil {
		return nil, image.Rectangle{}, "", nil, motionError(target, "cannot split empty part texture")
	}

	capOpts := opts.Capsule
	if capOpts.Kind == "" && capOpts.OverlapRatio == 0 && capOpts.FeatherPx == 0 && capOpts.BleedMarginPx == 0 && !capOpts.GenerateCrease && capOpts.CreaseOpacity == 0 {
		capOpts = jointcap.DefaultOptions()
	}
	res, err = jointcap.SplitJointCapsule(cropImg, capOpts)
	if err != nil {
		return nil, image.Rectangle{}, "", nil, fmt.Errorf("E_INOCHI_RIG: joint capsule split for %q: %w", target, err)
	}
	return res, crop, resolvedPartID, sourceLayerIDs, nil
}

// InpaintPartOnRevisionWithBounds inpaints occluded backing pixels for opts.PartID
// aligned onto a shared union canvas rectangle, returning that rectangle, the
// resolved part ID, and owning source layer IDs.
func InpaintPartOnRevisionWithBounds(ctx context.Context, rev Revision, opts PartInpaintRigOptions) (res *partinpaint.InpaintResult, canvasRect image.Rectangle, partID string, sourceLayerIDs []string, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err = rev.checkDrawingIndex(); err != nil {
		return nil, image.Rectangle{}, "", nil, fmt.Errorf("E_STALE: %w", err)
	}
	baseTarget := strings.TrimSpace(opts.PartID)
	if baseTarget == "" {
		return nil, image.Rectangle{}, "", nil, motionError("", "part inpainting requires part_id")
	}
	layout, err := rev.resolveMotion()
	if err != nil {
		return nil, image.Rectangle{}, "", nil, err
	}

	pass := rasterPass{scale: 1}
	var baseCrop image.Rectangle
	var baseImg *image.NRGBA
	var resolvedPartID string

	if baseDraw := findMotionDrawingByIDOrName(layout, baseTarget); baseDraw != nil {
		baseCrop, baseImg, err = renderV0435PartCrop(ctx, rev, *baseDraw, nil, &pass)
		if err != nil {
			return nil, image.Rectangle{}, "", nil, err
		}
		resolvedPartID = baseDraw.part.ID
		sourceLayerIDs = resolveSourceLayerIDsForPart(rev, baseDraw.part)
	} else {
		_, layer, mpID, rerr := ResolveLayerOrMotionPart(rev, baseTarget)
		if rerr != nil {
			return nil, image.Rectangle{}, "", nil, motionError(baseTarget, "enabled part or layer not found for inpainting")
		}
		fullImg, renderErr := RenderDrawingAtScale(ctx, rev, layer.ID, 1)
		if renderErr != nil {
			return nil, image.Rectangle{}, "", nil, renderErr
		}
		baseCrop, baseImg = cropToAlphaBounds(fullImg)
		resolvedPartID = mpID
		sourceLayerIDs = []string{layer.ID}
	}
	if baseCrop.Empty() || baseImg == nil {
		return nil, image.Rectangle{}, "", nil, motionError(baseTarget, "cannot inpaint empty base part texture")
	}

	inOpts := opts.Inpaint
	if inOpts.ExpandPx == 0 && inOpts.AlphaThreshold == 0 && !inOpts.ExcludeDarkLineart && inOpts.DarkLumaMax == 0 && inOpts.DiffusionIters == 0 && inOpts.FeatherPx == 0 {
		inOpts = partinpaint.DefaultOptions()
	}

	var occCrop image.Rectangle
	var occImg *image.NRGBA
	occTarget := strings.TrimSpace(opts.OccluderPartID)
	if occTarget != "" {
		if occDraw := findMotionDrawingByIDOrName(layout, occTarget); occDraw != nil {
			occCrop, occImg, err = renderV0435PartCrop(ctx, rev, *occDraw, nil, &pass)
			if err != nil {
				return nil, image.Rectangle{}, "", nil, err
			}
		} else {
			_, occLayer, _, rerr := ResolveLayerOrMotionPart(rev, occTarget)
			if rerr != nil {
				return nil, image.Rectangle{}, "", nil, motionError(occTarget, "enabled occluder part or layer not found for inpainting")
			}
			fullOcc, renderErr := RenderDrawingAtScale(ctx, rev, occLayer.ID, 1)
			if renderErr != nil {
				return nil, image.Rectangle{}, "", nil, renderErr
			}
			occCrop, occImg = cropToAlphaBounds(fullOcc)
		}
	}

	expand := inOpts.ExpandPx
	if expand <= 0 {
		expand = partinpaint.DefaultOptions().ExpandPx
	}
	union := baseCrop
	if occImg != nil && !occCrop.Empty() {
		union = union.Union(occCrop)
	}
	union = image.Rect(
		union.Min.X-expand,
		union.Min.Y-expand,
		union.Max.X+expand,
		union.Max.Y+expand,
	).Intersect(image.Rect(0, 0, rev.Width, rev.Height))
	if union.Empty() {
		union = baseCrop
	}

	alignedBase := image.NewNRGBA(union)
	draw.Draw(alignedBase, baseCrop.Intersect(union), baseImg, baseImg.Bounds().Min, draw.Src)

	var alignedOcc *image.NRGBA
	if occImg != nil && !occCrop.Empty() {
		alignedOcc = image.NewNRGBA(union)
		draw.Draw(alignedOcc, occCrop.Intersect(union), occImg, occImg.Bounds().Min, draw.Src)
	}

	res, err = partinpaint.InpaintOccluded(alignedBase, alignedOcc, inOpts)
	if err != nil {
		return nil, image.Rectangle{}, "", nil, err
	}
	return res, union, resolvedPartID, sourceLayerIDs, nil
}

// ResolveLayerOrPartBounds returns the canvas bounding box and canonical ID of
// an existing MotionPart or Layer matching idOrName (exact ID or case-insensitive name).
func ResolveLayerOrPartBounds(ctx context.Context, rev Revision, idOrName string) (image.Rectangle, string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	target := strings.TrimSpace(idOrName)
	if target == "" {
		return image.Rectangle{}, "", fmt.Errorf("E_SCHEMA: empty anchor part/layer id")
	}

	// 1. Try motion parts first (if any).
	if len(rev.MotionParts) > 0 {
		if layout, err := rev.resolveMotion(); err == nil {
			if md := findMotionDrawingByIDOrName(layout, target); md != nil {
				pass := rasterPass{scale: 1}
				crop, _, rerr := renderV0435PartCrop(ctx, rev, *md, nil, &pass)
				if rerr == nil && !crop.Empty() {
					return crop, md.part.ID, nil
				}
			}
		}
	}

	// 2. Fall back to Revision.Layers geometry / rendered alpha bounds.
	var matchedLayer *Layer
	for i := range rev.Layers {
		if rev.Layers[i].ID == target {
			matchedLayer = &rev.Layers[i]
			break
		}
	}
	if matchedLayer == nil {
		for i := range rev.Layers {
			if strings.EqualFold(rev.Layers[i].Name, target) {
				matchedLayer = &rev.Layers[i]
				break
			}
		}
	}
	if matchedLayer == nil {
		return image.Rectangle{}, "", fmt.Errorf("E_SCHEMA: anchor part or layer %q not found", target)
	}

	// Fast path: check single raster image mark bounds.
	if len(matchedLayer.Marks) > 0 {
		minX, minY := math.Inf(1), math.Inf(1)
		maxX, maxY := math.Inf(-1), math.Inf(-1)
		allImg := true
		for _, m := range matchedLayer.Marks {
			if m.Image == nil {
				allImg = false
				break
			}
			x0, y0 := m.Image.X, m.Image.Y
			x1, y1 := x0+m.Image.Width, y0+m.Image.Height
			if x0 < minX {
				minX = x0
			}
			if y0 < minY {
				minY = y0
			}
			if x1 > maxX {
				maxX = x1
			}
			if y1 > maxY {
				maxY = y1
			}
		}
		if allImg && maxX > minX && maxY > minY {
			r := image.Rect(int(math.Floor(minX)), int(math.Floor(minY)), int(math.Ceil(maxX)), int(math.Ceil(maxY))).
				Intersect(image.Rect(0, 0, rev.Width, rev.Height))
			if !r.Empty() {
				return r, matchedLayer.ID, nil
			}
		}
	}

	// General path: render isolated layer at 1x and measure alpha bounds.
	img, err := RenderDrawingAtScale(ctx, rev, matchedLayer.ID, 1)
	if err != nil {
		return image.Rectangle{}, "", err
	}
	b := alphaBounds(img)
	if b.Empty() {
		return image.Rectangle{}, "", fmt.Errorf("E_SCHEMA: anchor layer %q has empty pixels", matchedLayer.ID)
	}
	return b, matchedLayer.ID, nil
}

// FreezePreserving recompiles rev.Frozen while reusing unchanged prior frozen
// operations (preserving exact pressure/hatch/dry/override state).
func (rev *Revision) FreezePreserving(prior []Operation) error {
	prev := make(map[string]Operation, len(prior))
	for _, op := range prior {
		if op.ID != "" {
			prev[op.ID] = op
		}
	}
	rev.Frozen = nil
	return rev.freezeFrom(prev)
}

// LayerImage decodes one ORA layer by 1-based ID into straight NRGBA along with
// its canvas rectangle and layer name.
func (d *RasterDocument) LayerImage(id int) (*image.NRGBA, image.Rectangle, string, error) {
	item, err := d.layer(id)
	if err != nil {
		return nil, image.Rectangle{}, "", err
	}
	raw, ok := d.pngs[item.Source]
	if !ok {
		return nil, image.Rectangle{}, "", fmt.Errorf("missing PNG payload for ORA layer %d", id)
	}
	src, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, image.Rectangle{}, "", fmt.Errorf("decode ORA layer %q: %w", item.Name, err)
	}
	b := src.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	rect := image.Rect(item.X, item.Y, item.X+b.Dx(), item.Y+b.Dy())
	return dst, rect, item.Name, nil
}
