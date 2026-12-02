package pilot

import (
	"context"
	"fmt"
	"image"
	"io"
	"slices"
)

type PSDMotionClip struct {
	MotionClip
	TargetLYID         uint32 `json:"target_lyid"`
	PixelsOutsideShape int    `json:"unmasked_pixels_outside_shape"`
}

type PSDAlphaSupport struct {
	Pixels         int `json:"nonzero_pixels"`
	LowAlphaPixels int `json:"alpha_1_to_16_pixels"`
	Islands        int `json:"foreground_4_connected_islands"`
	Holes          int `json:"background_8_connected_holes"`
}

type PSDMotionReport struct {
	DrawingLayers  int                      `json:"drawing_layer_count"`
	PartCount      int                      `json:"exported_motion_part_count"`
	DisabledParts  []string                 `json:"disabled_part_ids,omitempty"`
	Unassigned     []string                 `json:"unassigned_mark_ids,omitempty"`
	Preview        string                   `json:"merged_preview"`
	Comparison     *PSDMotionDiff           `json:"comparison,omitempty"`
	MeshCoverage   *CubismMeshCoverage      `json:"cubism_mesh_coverage,omitempty"`
	ReimportChecks []PSDCubismReimportCheck `json:"cubism_reimport_checks,omitempty"`
}

type PSDCubismReimportCheck struct {
	Kind    string   `json:"kind"`
	PartIDs []string `json:"part_ids,omitempty"`
}

const (
	CubismCheckAddedDrawOrder  = "verify_new_artmesh_draw_order"
	CubismCheckRemovedArtMesh  = "look_for_retained_artmesh"
	CubismCheckRenamedBinding  = "verify_renamed_artmesh_binding"
	CubismCheckCommonDrawOrder = "verify_existing_artmesh_draw_order"
)

type PSDMotionDiff struct {
	FromRevision string         `json:"from_revision_id"`
	Added        []string       `json:"parts_added,omitempty"`
	Removed      []string       `json:"parts_removed,omitempty"`
	OrderChanged bool           `json:"common_part_order_changed"`
	Parts        []PSDPartDelta `json:"changed_parts,omitempty"`
}

type PSDPartDelta struct {
	PartID        string              `json:"part_id"`
	ColorOnly     bool                `json:"color_only"`
	AlphaChanged  bool                `json:"alpha_changed"`
	BoundsChanged bool                `json:"bounds_changed"`
	Topology      bool                `json:"topology_changed"`
	NamingChanged bool                `json:"naming_changed"`
	ClipChanged   bool                `json:"dynamic_clip_changed"`
	AlphaSupport  PSDPartSupportDelta `json:"alpha_support_delta,omitzero"`
}

// PSDPartSupportDelta measures changes in texture coverage in document pixels.
// The baseline texture rectangle is independent of the ArtMesh in Cubism.
type PSDPartSupportDelta struct {
	Added                      PixelDiff `json:"added"`
	Removed                    PixelDiff `json:"removed"`
	AddedOutsideBaselineBounds PixelDiff `json:"added_outside_baseline_bounds"`
}

// WriteMotionPSD exports independently composited parts. The merged preview
// includes the original masks at neutral pose, while exported textures release
// the designated cross-part masks for rigging in the target editor.
func WriteMotionPSD(ctx context.Context, w io.Writer, rev Revision, baseline *Revision) (PSDReport, error) {
	return WriteMotionPSDWithMeshCoverage(ctx, w, rev, baseline, nil)
}

// WriteMotionPSDWithMeshCoverage adds a report against explicitly mapped neutral ArtMeshes.
func WriteMotionPSDWithMeshCoverage(ctx context.Context, w io.Writer, rev Revision, baseline *Revision, mesh *CubismMeshBaseline) (PSDReport, error) {
	if mesh != nil && baseline == nil {
		return PSDReport{}, fmt.Errorf("E_MESH_BASELINE: mesh coverage requires a comparison revision")
	}
	doc, merged, err := assembleMotion(ctx, rev)
	if err != nil {
		return PSDReport{}, err
	}
	if len(doc.layers) == 0 {
		return PSDReport{}, fmt.Errorf("%w: motion PSD needs enabled motion parts", ErrMotionMapping)
	}
	if baseline != nil {
		old, _, err := assembleMotion(ctx, *baseline)
		if err != nil {
			return PSDReport{}, err
		}
		diff := compareMotion(*baseline, old, rev, doc)
		doc.report.Motion.Comparison = diff
		doc.report.Motion.ReimportChecks = cubismReimportChecks(diff)
		if mesh != nil {
			coverage, err := mesh.compare(ctx, *baseline, rev, old, doc)
			if err != nil {
				return PSDReport{}, err
			}
			doc.report.Motion.MeshCoverage = coverage
		}
	}
	return doc.report, doc.write(ctx, w, merged)
}

type MotionPreview struct {
	Before, After *image.NRGBA
	Comparison    *PSDMotionDiff
}

func PreviewMotionChange(ctx context.Context, before, after Revision) (MotionPreview, error) {
	old, oldImage, err := assembleMotion(ctx, before)
	if err != nil {
		return MotionPreview{}, err
	}
	next, nextImage, err := assembleMotion(ctx, after)
	if err != nil {
		return MotionPreview{}, err
	}
	return MotionPreview{oldImage, nextImage, compareMotion(before, old, after, next)}, nil
}

func assembleMotion(ctx context.Context, rev Revision) (*psdDocument, *image.NRGBA, error) {
	if err := rev.checkDrawingIndex(); err != nil {
		return nil, nil, motionError("", "%v", err)
	}
	layout, err := rev.resolveMotion()
	if err != nil {
		return nil, nil, err
	}
	selected := make(map[string]bool)
	for _, drawing := range layout.drawings {
		for _, index := range drawing.indices {
			selected[rev.Frozen[index].ID] = true
		}
	}
	if err := rev.checkDrawing(func(_ Layer, mark Mark) bool { return selected[mark.ID] }); err != nil {
		return nil, nil, fmt.Errorf("E_STALE: %w", err)
	}
	doc := newPSDDocument(image.Pt(rev.Width, rev.Height), "motion-part-sha256-31-v1")
	doc.report.Motion = &PSDMotionReport{
		DrawingLayers: layout.layerCount, PartCount: len(layout.drawings), DisabledParts: layout.disabled,
		Unassigned: layout.unassigned, Preview: "neutral pose with source clipping; dynamic clipping remains a rigging hint",
	}
	rect := image.Rect(0, 0, rev.Width, rev.Height)
	neutral := image.NewRGBA64(rect)
	var pass rasterPass
	for _, drawing := range layout.drawings {
		part := drawing.part
		info := PSDLayerInfo{PartID: part.ID, Name: part.Name, FileID: psdFileID("motion-part", part.ID)}
		for _, index := range drawing.indices {
			info.MarkIDs = append(info.MarkIDs, rev.Frozen[index].ID)
		}
		rgba, err := renderMotionTexture(ctx, rev, drawing, &pass, neutral)
		if err != nil {
			return nil, nil, err
		}
		bounds := alphaBounds(rgba)
		support := measureAlphaSupport(rgba, bounds)
		info.Alpha = &support
		if part.Clip != nil {
			clip := PSDMotionClip{MotionClip: *part.Clip, TargetLYID: psdFileID("motion-part", part.Clip.TargetPartID)}
			mask, err := pass.clipMask(rect.Size(), rev.Shapes[clip.ShapeID].Path)
			if err != nil {
				return nil, nil, err
			}
			for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
				for x := bounds.Min.X; x < bounds.Max.X; x++ {
					if rgba.NRGBAAt(x, y).A != 0 && mask.Alpha16At(x, y).A == 0 {
						clip.PixelsOutsideShape++
					}
				}
			}
			info.DynamicClip = &clip
		}
		if err := doc.add(ctx, part.ID, info, rgba, bounds); err != nil {
			return nil, nil, err
		}
	}
	merged, err := toStraightAlpha(ctx, neutral)
	if err != nil {
		return nil, nil, err
	}
	return doc, merged, nil
}

func compareMotion(before Revision, old *psdDocument, after Revision, current *psdDocument) *PSDMotionDiff {
	result := &PSDMotionDiff{FromRevision: before.ID}
	oldIndex, newIndex := make(map[string]int), make(map[string]int)
	for i, layer := range old.report.Layers {
		oldIndex[layer.PartID] = i
	}
	for i, layer := range current.report.Layers {
		newIndex[layer.PartID] = i
	}
	var oldOrder, newOrder []string
	for _, layer := range old.report.Layers {
		if _, found := newIndex[layer.PartID]; found {
			oldOrder = append(oldOrder, layer.PartID)
		} else {
			result.Removed = append(result.Removed, layer.PartID)
		}
	}
	for i, layer := range current.report.Layers {
		at, found := oldIndex[layer.PartID]
		if !found {
			result.Added = append(result.Added, layer.PartID)
			continue
		}
		newOrder = append(newOrder, layer.PartID)
		prior := old.report.Layers[at]
		alpha, rgb, support := diffPartPixels(old.layers[at].pixels, current.layers[i].pixels, prior.Transparent)
		delta := PSDPartDelta{
			PartID: layer.PartID, ColorOnly: rgb && !alpha, AlphaChanged: alpha,
			BoundsChanged: prior.Bounds != layer.Bounds || prior.Transparent != layer.Transparent,
			Topology:      prior.Alpha.Islands != layer.Alpha.Islands || prior.Alpha.Holes != layer.Alpha.Holes,
			NamingChanged: prior.Name != layer.Name,
			ClipChanged:   motionClipChanged(before, prior.DynamicClip, after, layer.DynamicClip),
			AlphaSupport:  support,
		}
		if delta.ColorOnly || delta.AlphaChanged || delta.BoundsChanged || delta.Topology || delta.NamingChanged || delta.ClipChanged {
			result.Parts = append(result.Parts, delta)
		}
	}
	result.OrderChanged = !slices.Equal(oldOrder, newOrder)
	return result
}

func cubismReimportChecks(diff *PSDMotionDiff) []PSDCubismReimportCheck {
	var checks []PSDCubismReimportCheck
	if len(diff.Added) > 0 {
		checks = append(checks, PSDCubismReimportCheck{Kind: CubismCheckAddedDrawOrder, PartIDs: diff.Added})
	}
	if len(diff.Removed) > 0 {
		checks = append(checks, PSDCubismReimportCheck{Kind: CubismCheckRemovedArtMesh, PartIDs: diff.Removed})
	}
	var renamed []string
	for _, part := range diff.Parts {
		if part.NamingChanged {
			renamed = append(renamed, part.PartID)
		}
	}
	if len(renamed) > 0 {
		checks = append(checks, PSDCubismReimportCheck{Kind: CubismCheckRenamedBinding, PartIDs: renamed})
	}
	if diff.OrderChanged {
		checks = append(checks, PSDCubismReimportCheck{Kind: CubismCheckCommonDrawOrder})
	}
	return checks
}

func motionClipChanged(before Revision, a *PSDMotionClip, after Revision, b *PSDMotionClip) bool {
	if a == nil || b == nil {
		return a != b
	}
	return a.MotionClip != b.MotionClip || before.Shapes[a.ShapeID].Path != after.Shapes[b.ShapeID].Path
}

func diffPartPixels(before, after *image.NRGBA, baselineTransparent bool) (alpha, rgb bool, support PSDPartSupportDelta) {
	bounds := before.Bounds().Union(after.Bounds())
	baseline := before.Bounds()
	if baselineTransparent {
		// PSD stores a 1×1 placeholder for an entirely transparent layer.
		baseline = image.Rectangle{}
	}
	var added, removed, outside regionChanges
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			p, q := before.NRGBAAt(x, y), after.NRGBAAt(x, y)
			alpha = alpha || p.A != q.A
			rgb = rgb || p.R != q.R || p.G != q.G || p.B != q.B
			switch {
			case p.A == 0 && q.A != 0:
				added.include(x, y)
				if !image.Pt(x, y).In(baseline) {
					outside.include(x, y)
				}
			case p.A != 0 && q.A == 0:
				removed.include(x, y)
			}
		}
	}
	return alpha, rgb, PSDPartSupportDelta{Added: added.diff(), Removed: removed.diff(), AddedOutsideBaselineBounds: outside.diff()}
}

type regionChanges struct {
	count int
	area  image.Rectangle
}

func (r *regionChanges) include(x, y int) {
	r.count++
	r.area = r.area.Union(image.Rect(x, y, x+1, y+1))
}

func (r regionChanges) diff() PixelDiff {
	return PixelDiff{Changed: r.count, Bounds: [4]int{r.area.Min.X, r.area.Min.Y, r.area.Dx(), r.area.Dy()}}
}

func measureAlphaSupport(img *image.NRGBA, area image.Rectangle) PSDAlphaSupport {
	var support PSDAlphaSupport
	width, height := area.Dx(), area.Dy()
	coverage := make([]bool, width*height)
	for y := range height {
		for x := range width {
			alpha := img.NRGBAAt(area.Min.X+x, area.Min.Y+y).A
			if alpha > 0 {
				coverage[y*width+x] = true
				support.Pixels++
				if alpha <= 16 {
					support.LowAlphaPixels++
				}
			}
		}
	}
	support.Islands = countAlphaRegions(coverage, width, height, true)
	support.Holes = countAlphaRegions(coverage, width, height, false)
	return support
}

func countAlphaRegions(coverage []bool, width, height int, foreground bool) int {
	visited := make([]bool, len(coverage))
	var stack []int
	var regions int
	for start, filled := range coverage {
		if visited[start] || filled != foreground {
			continue
		}
		visited[start] = true
		stack = append(stack, start)
		edge := false
		for len(stack) != 0 {
			at := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			x, y := at%width, at/width
			edge = edge || x == 0 || y == 0 || x == width-1 || y == height-1
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					if foreground && dx != 0 && dy != 0 {
						continue
					}
					nx, ny := x+dx, y+dy
					if nx < 0 || ny < 0 || nx >= width || ny >= height {
						continue
					}
					next := ny*width + nx
					if !visited[next] && coverage[next] == foreground {
						visited[next] = true
						stack = append(stack, next)
					}
				}
			}
		}
		if foreground || !edge {
			regions++
		}
	}
	return regions
}
