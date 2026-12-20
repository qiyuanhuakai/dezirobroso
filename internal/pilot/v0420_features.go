package pilot

import (
	"bytes"
	"context"
	"dezirobroso/internal/autorig"
	"dezirobroso/internal/meshopt"
	"dezirobroso/internal/normalmap"
	"dezirobroso/internal/pixelcompile"
	"dezirobroso/internal/rigtransfer"
	"dezirobroso/internal/skeleton"
	"dezirobroso/internal/strokevfx"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

// ============================================================================
// Feature #1: Auto 2.5D Normal Map & Cel/Rim Relighting Preview
// ============================================================================

// GenerateRevisionNormalMaps rasterizes every enabled MotionPart (or every
// visible non-reference layer when no MotionParts are defined) and generates
// its 2.5D tangent-space normal map and normalized heightfield.
func GenerateRevisionNormalMaps(ctx context.Context, rev *Revision, opts normalmap.Options) (map[string]*normalmap.Result, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if rev == nil {
		return nil, errors.New("E_SCHEMA: revision is nil")
	}
	if err := rev.checkDrawingIndex(); err != nil {
		return nil, fmt.Errorf("E_STALE: %w", err)
	}

	results := make(map[string]*normalmap.Result)
	if len(rev.MotionParts) > 0 {
		layout, err := rev.resolveMotion()
		if err != nil {
			return nil, err
		}
		pass := rasterPass{scale: 1}
		for _, drawing := range layout.drawings {
			img, err := renderMotionTexture(ctx, *rev, drawing, &pass, nil)
			if err != nil {
				return nil, err
			}
			res, err := normalmap.Generate(img, opts)
			if err != nil {
				return nil, fmt.Errorf("normalmap part %q: %w", drawing.part.ID, err)
			}
			results[drawing.part.ID] = res
		}
		return results, nil
	}

	for _, layer := range rev.Layers {
		if layer.ReferenceOnly || rev.isLayerEffectivelyHidden(layer) {
			continue
		}
		img, err := RenderDrawingAtScale(ctx, *rev, layer.ID, 1)
		if err != nil {
			return nil, err
		}
		res, err := normalmap.Generate(img, opts)
		if err != nil {
			return nil, fmt.Errorf("normalmap layer %q: %w", layer.ID, err)
		}
		results[layer.ID] = res
	}
	return results, nil
}

// RelightRevisionPreview generates 2.5D normal maps per part (or composite
// layer stack when no MotionParts exist), relights each layer deterministically
// with lightCfg, and composites the result back-to-front preserving alpha.
func RelightRevisionPreview(ctx context.Context, rev *Revision, normOpts normalmap.Options, lightCfg normalmap.LightConfig) (*image.NRGBA, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if rev == nil {
		return nil, errors.New("E_SCHEMA: revision is nil")
	}
	if err := rev.checkDrawingIndex(); err != nil {
		return nil, fmt.Errorf("E_STALE: %w", err)
	}

	if len(rev.MotionParts) == 0 {
		comp, err := RenderDrawingAtScale(ctx, *rev, "", 1)
		if err != nil {
			return nil, err
		}
		normRes, err := normalmap.Generate(comp, normOpts)
		if err != nil {
			return nil, err
		}
		return normalmap.Relight(comp, normRes.Normal, lightCfg)
	}

	layout, err := rev.resolveMotion()
	if err != nil {
		return nil, err
	}
	if len(layout.drawings) == 0 {
		return image.NewNRGBA(image.Rect(0, 0, rev.Width, rev.Height)), nil
	}

	out := image.NewNRGBA(image.Rect(0, 0, rev.Width, rev.Height))
	pass := rasterPass{scale: 1}
	partAlphas := make(map[string]*image.NRGBA, len(layout.drawings))
	for _, drawing := range layout.drawings {
		partImg, err := renderMotionTexture(ctx, *rev, drawing, &pass, nil)
		if err != nil {
			return nil, err
		}
		partAlphas[drawing.part.ID] = partImg
		normRes, err := normalmap.Generate(partImg, normOpts)
		if err != nil {
			return nil, fmt.Errorf("normalmap part %q: %w", drawing.part.ID, err)
		}
		lit, err := normalmap.Relight(partImg, normRes.Normal, lightCfg)
		if err != nil {
			return nil, fmt.Errorf("relight part %q: %w", drawing.part.ID, err)
		}
		if drawing.part.Clip != nil {
			if maskImg := partAlphas[drawing.part.Clip.TargetPartID]; maskImg != nil {
				applyAlphaMaskInPlace(lit, maskImg)
			}
		}
		compositeNRGBASrcOver(out, lit)
	}
	return out, nil
}

func applyAlphaMaskInPlace(dst, mask *image.NRGBA) {
	b := dst.Bounds().Intersect(mask.Bounds())
	for y := b.Min.Y; y < b.Max.Y; y++ {
		dRow := dst.PixOffset(b.Min.X, y)
		mRow := mask.PixOffset(b.Min.X, y)
		for x := 0; x < b.Dx(); x++ {
			da := uint32(dst.Pix[dRow+x*4+3])
			ma := uint32(mask.Pix[mRow+x*4+3])
			dst.Pix[dRow+x*4+3] = uint8((da*ma + 127) / 255)
		}
	}
}

func compositeNRGBASrcOver(dst, src *image.NRGBA) {
	b := dst.Bounds().Intersect(src.Bounds())
	for y := b.Min.Y; y < b.Max.Y; y++ {
		dRow := dst.PixOffset(b.Min.X, y)
		sRow := src.PixOffset(b.Min.X, y)
		for x := 0; x < b.Dx(); x++ {
			so := sRow + x*4
			sa := float64(src.Pix[so+3]) / 255.0
			if sa <= 0 {
				continue
			}
			do := dRow + x*4
			if sa >= 1 {
				copy(dst.Pix[do:do+4], src.Pix[so:so+4])
				continue
			}
			da := float64(dst.Pix[do+3]) / 255.0
			outA := sa + da*(1-sa)
			if outA <= 0 {
				continue
			}
			for c := 0; c < 3; c++ {
				sc := float64(src.Pix[so+c]) / 255.0
				dc := float64(dst.Pix[do+c]) / 255.0
				oc := (sc*sa + dc*da*(1-sa)) / outA
				dst.Pix[do+c] = uint8(math.Round(clampUnit(oc) * 255.0))
			}
			dst.Pix[do+3] = uint8(math.Round(clampUnit(outA) * 255.0))
		}
	}
}

func clampUnit(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// ============================================================================
// Feature #2: Lossless Art-to-Rig Transfer
// ============================================================================

// TransferRigToRevision transfers meshes, parameter deformations, skeleton skin
// weights, pivots, and attachment anchors from oldRev + oldRig onto redesigned
// artwork in newRev via internal/rigtransfer, rebuilding valid rest_v1 hashes.
func TransferRigToRevision(
	ctx context.Context,
	oldRev, newRev *Revision,
	oldRig *InochiRig,
	opts rigtransfer.Options,
) (*InochiRig, *rigtransfer.BatchReport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if oldRev == nil || newRev == nil || oldRig == nil {
		return nil, nil, errors.New("E_SCHEMA: oldRev, newRev, and oldRig are required")
	}
	if opts.CageSamples == 0 && opts.Method == "" && opts.MinAreaRatio == 0 && !opts.RepairFolds && !opts.PreserveMagnitude && len(opts.ExplicitLandmarks) == 0 {
		opts = rigtransfer.DefaultOptions()
	}

	newRig, err := cloneInochiRig(oldRig)
	if err != nil {
		return nil, nil, err
	}

	oldLayout, err := oldRev.resolveMotion()
	if err != nil {
		return nil, nil, fmt.Errorf("old revision motion layout: %w", err)
	}
	newLayout, err := newRev.resolveMotion()
	if err != nil {
		return nil, nil, fmt.Errorf("new revision motion layout: %w", err)
	}
	if len(oldLayout.drawings) == 0 || len(newLayout.drawings) == 0 {
		return nil, nil, errors.New("E_INOCHI_RIG: both revisions must have enabled motion parts")
	}

	pass := rasterPass{scale: 1}
	oldCrops := make(map[string]image.Rectangle, len(oldLayout.drawings))
	oldByID := make(map[string]motionDrawing, len(oldLayout.drawings))
	oldByName := make(map[string]string, len(oldLayout.drawings))
	for _, d := range oldLayout.drawings {
		oldByID[d.part.ID] = d
		if _, exists := oldByName[d.part.Name]; !exists && d.part.Name != "" {
			oldByName[d.part.Name] = d.part.ID
		}
		if oldRig.Rest != nil {
			if r, ok := oldRig.Rest[d.part.ID]; ok && !r.rect(1).Empty() {
				oldCrops[d.part.ID] = r.rect(1)
				continue
			}
		}
		img, err := renderMotionTexture(ctx, *oldRev, d, &pass, nil)
		if err != nil {
			return nil, nil, err
		}
		b := alphaBounds(img)
		if b.Empty() {
			return nil, nil, motionError(d.part.ID, "source part texture is empty")
		}
		oldCrops[d.part.ID] = b.Inset(-1).Intersect(img.Bounds())
	}

	newCrops := make(map[string]image.Rectangle, len(newLayout.drawings))
	newImgs := make(map[string]*image.NRGBA, len(newLayout.drawings))
	for _, d := range newLayout.drawings {
		img, err := renderMotionTexture(ctx, *newRev, d, &pass, nil)
		if err != nil {
			return nil, nil, err
		}
		b := alphaBounds(img)
		if b.Empty() {
			return nil, nil, motionError(d.part.ID, "target part texture is empty")
		}
		crop := b.Inset(-1).Intersect(img.Bounds())
		newCrops[d.part.ID] = crop
		newImgs[d.part.ID] = img
	}

	type deformRef struct {
		paramIdx  int
		deformIdx int
	}
	deformKeys := make(map[string]deformRef)

	// Build rigtransfer.PartSource entries for every old part.
	sources := make([]rigtransfer.PartSource, 0, len(oldLayout.drawings))
	for _, d := range oldLayout.drawings {
		pid := d.part.ID
		crop := oldCrops[pid]
		grid := gridOrDefault(oldRig.Meshes, pid)
		verts, tris := gridToVertsAndTris(grid, crop)

		src := rigtransfer.PartSource{
			Name:      pid,
			RestVerts: verts,
			Tris:      tris,
		}

		// Collect parameter deformations targeting pid.
		for pi, p := range oldRig.Parameters {
			for di, def := range p.Deformations {
				if def.PartID != pid {
					continue
				}
				if src.ParamDeforms == nil {
					src.ParamDeforms = make(map[string][][][2]float64)
				}
				key := fmt.Sprintf("p%d_d%d", pi, di)
				deformKeys[key] = deformRef{paramIdx: pi, deformIdx: di}
				frames := make([][][2]float64, len(def.Offsets))
				for ki, frame := range def.Offsets {
					pts := make([][2]float64, len(frame))
					for vi, off := range frame {
						if len(off) >= 2 {
							pts[vi] = [2]float64{float64(off[0]), float64(off[1])}
						}
					}
					frames[ki] = pts
				}
				src.ParamDeforms[key] = frames
			}
		}

		// Collect skeleton skin weights if present.
		if oldRig.Skeleton != nil && len(oldRig.Skeleton.Skin) > 0 {
			if ps, ok := oldRig.Skeleton.Skin[pid]; ok {
				cp := clonePartSkin(ps)
				src.Skin = &cp
			} else if ps, ok := oldRig.Skeleton.Skin[d.part.Name]; ok {
				cp := clonePartSkin(ps)
				src.Skin = &cp
			}
		}

		// Collect attachment anchors & explicit pivot.
		for _, att := range oldRig.Attachments {
			if att.Source != pid {
				continue
			}
			var pos [2]float64
			for i, vi := range att.Vertices {
				if vi >= 0 && vi < len(verts) && i < len(att.Weights) {
					pos[0] += att.Weights[i] * verts[vi][0]
					pos[1] += att.Weights[i] * verts[vi][1]
				}
			}
			if src.Anchors == nil {
				src.Anchors = make(map[string][2]float64)
			}
			src.Anchors["att:"+att.Parameter] = pos
		}
		if piv, ok := oldRig.Pivots[pid]; ok && len(piv) == 2 {
			if src.Anchors == nil {
				src.Anchors = make(map[string][2]float64)
			}
			src.Anchors["__pivot__"] = [2]float64{float64(piv[0]), float64(piv[1])}
		}

		sources = append(sources, src)
	}

	// Build target meshes and rigtransfer.PartTarget entries for newRev.
	partMap := make(map[string]string, len(newLayout.drawings))
	targetGrids := make(map[string]InochiGrid, len(newLayout.drawings))
	targetVerts := make(map[string][][2]float64, len(newLayout.drawings))
	targetTris := make(map[string][][3]int, len(newLayout.drawings))
	targets := make([]rigtransfer.PartTarget, 0, len(newLayout.drawings))

	for _, d := range newLayout.drawings {
		pid := d.part.ID
		srcID := pid
		if _, ok := oldByID[pid]; !ok {
			if mapped, ok := oldByName[d.part.Name]; ok {
				srcID = mapped
			}
		}
		partMap[pid] = srcID

		crop := newCrops[pid]
		srcGrid, hadMesh := oldRig.Meshes[srcID]
		var dstGrid InochiGrid
		if hadMesh && srcGrid.Topology != nil {
			croppedImg := newImgs[pid].SubImage(crop).(*image.NRGBA)
			gm, gerr := autorig.GenerateContourMesh(croppedImg, autorig.MeshOptions{})
			if gerr == nil && gm != nil {
				dstGrid = InochiGrid{
					Topology: &InochiTopology{
						XY:      gm.XY,
						UV:      gm.UV,
						Indices: gm.Indices,
					},
				}
			} else {
				dstGrid = InochiGrid{Columns: 4, Rows: 4}
			}
		} else if hadMesh {
			dstGrid = InochiGrid{Columns: srcGrid.Columns, Rows: srcGrid.Rows}
		} else {
			dstGrid = InochiGrid{Columns: 2, Rows: 2}
		}
		if hadMesh {
			if newRig.Meshes == nil {
				newRig.Meshes = make(map[string]InochiGrid)
			}
			newRig.Meshes[pid] = dstGrid
		}
		targetGrids[pid] = dstGrid

		verts, tris := gridToVertsAndTris(dstGrid, crop)
		targetVerts[pid] = verts
		targetTris[pid] = tris
		targets = append(targets, rigtransfer.PartTarget{
			Name:      pid,
			RestVerts: verts,
			Tris:      tris,
		})
	}

	batch, err := rigtransfer.TransferAll(sources, targets, partMap, opts)
	if err != nil {
		return nil, nil, err
	}

	// Apply transferred deformations, skin weights, anchors, and pivots into newRig.
	for _, tp := range batch.Parts {
		pid := tp.Name
		for key, frames := range tp.ParamDeforms {
			ref, ok := deformKeys[key]
			if !ok {
				continue
			}
			def := &newRig.Parameters[ref.paramIdx].Deformations[ref.deformIdx]
			def.PartID = pid
			outFrames := make([][][]float32, len(frames))
			for ki, pts := range frames {
				frame := make([][]float32, len(pts))
				for vi, dxy := range pts {
					dx := clampFloat32Range(float32(dxy[0]), -float32(MaxCanvasDimension), float32(MaxCanvasDimension))
					dy := clampFloat32Range(float32(dxy[1]), -float32(MaxCanvasDimension), float32(MaxCanvasDimension))
					frame[vi] = []float32{dx, dy}
				}
				outFrames[ki] = frame
			}
			def.Offsets = outFrames
		}

		if tp.Skin != nil && newRig.Skeleton != nil {
			if newRig.Skeleton.Skin == nil {
				newRig.Skeleton.Skin = make(map[string]skeleton.PartSkin)
			}
			newRig.Skeleton.Skin[pid] = *tp.Skin
		}

		if pos, ok := tp.Anchors["__pivot__"]; ok {
			if newRig.Pivots == nil {
				newRig.Pivots = make(map[string][]float32)
			}
			px := clampFloat32Range(float32(pos[0]), 0, float32(newRev.Width))
			py := clampFloat32Range(float32(pos[1]), 0, float32(newRev.Height))
			newRig.Pivots[pid] = []float32{px, py}
		}

		for ai := range newRig.Attachments {
			att := &newRig.Attachments[ai]
			if att.Source != tp.SourceName && att.Source != pid {
				continue
			}
			warped, ok := tp.Anchors["att:"+att.Parameter]
			if !ok {
				continue
			}
			verts := targetVerts[pid]
			tris := targetTris[pid]
			att.Source = pid
			att.Vertices, att.Weights = locateAttachmentBarycentric(warped, verts, tris)
		}
	}

	// Re-bind rest_v1 registration hashes for every enabled part on newRev.
	newRig.Rest = make(map[string]InochiRest, len(newLayout.drawings))
	for _, d := range newLayout.drawings {
		crop := newCrops[d.part.ID]
		newRig.Rest[d.part.ID] = newRev.registration(d, *newRig, [4]int{crop.Min.X, crop.Min.Y, crop.Max.X, crop.Max.Y})
	}

	if err := newRev.checkRest(newLayout, *newRig); err != nil {
		return nil, &batch.Report, err
	}
	if _, err := newRev.compileScene(newLayout, *newRig, 1); err != nil {
		return nil, &batch.Report, err
	}
	return newRig, &batch.Report, nil
}

// ============================================================================
// Feature #3: Semantic Vector/Skeleton -> Clean Pixel Scene & Aseprite Compiler
// ============================================================================

// PixelCompileOptions configures compiling a vector/rigged Revision into a
// crisp dezirobroso-pixel-scene-v1 directory and optional layered .aseprite file.
type PixelCompileOptions struct {
	pixelcompile.Options
	Frames          int
	ActionName      string
	FrameDurationMS int
	WriteAseprite   bool
	UseBriefPalette bool
}

// PixelCompileResult summarizes the generated pixel scene and optional Aseprite export.
type PixelCompileResult struct {
	SceneJSONPath     string                          `json:"scene_json_path"`
	AsepritePath      string                          `json:"aseprite_path,omitempty"`
	Width             int                             `json:"width"`
	Height            int                             `json:"height"`
	FrameCount        int                             `json:"frame_count"`
	LayerNames        []string                        `json:"layer_names"`
	UniqueCelCount    int                             `json:"unique_cel_count"`
	PaletteSize       int                             `json:"palette_size"`
	ContactViolations []pixelcompile.ContactViolation `json:"contact_violations,omitempty"`
	Sequence          *pixelcompile.CompiledSequence  `json:"-"`
}

// CompileRevisionToPixelScene rasterizes semantic MotionParts (or visible
// non-reference vector layers), compiles them via internal/pixelcompile into a
// clean dezirobroso-pixel-scene-v1 directory (scene.json + deduplicated cels),
// and optionally writes a layered .aseprite file.
func CompileRevisionToPixelScene(
	ctx context.Context,
	rev *Revision,
	rig *InochiRig,
	outDir string,
	opts PixelCompileOptions,
) (*PixelCompileResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if rev == nil {
		return nil, errors.New("E_SCHEMA: revision is nil")
	}
	if strings.TrimSpace(outDir) == "" {
		return nil, errors.New("E_SCHEMA: outDir is required")
	}
	if err := rev.checkDrawingIndex(); err != nil {
		return nil, fmt.Errorf("E_STALE: %w", err)
	}

	pcOpts := opts.Options
	if pcOpts.TargetWidth <= 0 && pcOpts.TargetHeight <= 0 {
		if rev.Width >= rev.Height {
			pcOpts.TargetWidth = 64
			pcOpts.TargetHeight = max(1, int(math.Round(64.0*float64(rev.Height)/float64(max(1, rev.Width)))))
		} else {
			pcOpts.TargetHeight = 64
			pcOpts.TargetWidth = max(1, int(math.Round(64.0*float64(rev.Width)/float64(max(1, rev.Height)))))
		}
	} else if pcOpts.TargetWidth <= 0 {
		pcOpts.TargetWidth = max(1, int(math.Round(float64(pcOpts.TargetHeight)*float64(rev.Width)/float64(max(1, rev.Height)))))
	} else if pcOpts.TargetHeight <= 0 {
		pcOpts.TargetHeight = max(1, int(math.Round(float64(pcOpts.TargetWidth)*float64(rev.Height)/float64(max(1, rev.Width)))))
	}

	// Automatically extract brief.palette hex tokens when requested or when Palette is empty.
	if (opts.UseBriefPalette || len(pcOpts.Palette) == 0) && len(rev.Brief.Palette) > 0 {
		keys := make([]string, 0, len(rev.Brief.Palette))
		for k := range rev.Brief.Palette {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var hexTokens []string
		for _, k := range keys {
			v := strings.TrimSpace(rev.Brief.Palette[k])
			if strings.HasPrefix(v, "#") {
				hexTokens = append(hexTokens, v)
			}
		}
		if len(hexTokens) > 0 {
			if pal, err := pixelcompile.ParseHexPalette(hexTokens); err == nil && len(pal) > 0 {
				pcOpts.Palette = pal
			}
		}
	}

	// Rasterize semantic layers (MotionParts preferred, fallback to visible Layers).
	type namedLayer struct {
		id    string
		name  string
		img   *image.NRGBA
		order int
	}
	var baseLayers []namedLayer
	usedNames := make(map[string]int)
	uniqueLayerName := func(raw, fallback string) string {
		name := strings.TrimSpace(raw)
		if name == "" {
			name = fallback
		}
		if name == "" {
			name = "layer"
		}
		if count := usedNames[name]; count > 0 {
			usedNames[name] = count + 1
			name = fmt.Sprintf("%s_%d", name, count+1)
		} else {
			usedNames[name] = 1
		}
		return name
	}

	if len(rev.MotionParts) > 0 {
		layout, err := rev.resolveMotion()
		if err != nil {
			return nil, err
		}
		pass := rasterPass{scale: 1}
		for idx, d := range layout.drawings {
			img, err := renderMotionTexture(ctx, *rev, d, &pass, nil)
			if err != nil {
				return nil, err
			}
			baseLayers = append(baseLayers, namedLayer{
				id:    d.part.ID,
				name:  uniqueLayerName(d.part.Name, d.part.ID),
				img:   img,
				order: idx,
			})
		}
	} else {
		for idx, layer := range rev.Layers {
			if layer.ReferenceOnly || rev.isLayerEffectivelyHidden(layer) {
				continue
			}
			img, err := RenderDrawingAtScale(ctx, *rev, layer.ID, 1)
			if err != nil {
				return nil, err
			}
			baseLayers = append(baseLayers, namedLayer{
				id:    layer.ID,
				name:  uniqueLayerName(layer.Name, layer.ID),
				img:   img,
				order: idx,
			})
		}
	}
	if len(baseLayers) == 0 {
		return nil, errors.New("E_EXPORT_SCOPE: revision has no visible parts or layers to compile")
	}

	framesCount := opts.Frames
	if framesCount <= 0 {
		framesCount = 1
	}
	actionName := strings.TrimSpace(opts.ActionName)
	if actionName == "" {
		actionName = "idle"
	}
	durationMS := opts.FrameDurationMS
	if durationMS <= 0 {
		durationMS = 100
	}

	// Build sequence frames. When rig has translation parameters and Frames > 1,
	// sample cyclic sinusoidal motion so animated frames reflect the rig cleanly.
	seqFrames := make([]pixelcompile.SequenceFrame, 0, framesCount)
	for fi := 0; fi < framesCount; fi++ {
		phase := 0.0
		if framesCount > 1 {
			phase = math.Sin(2.0 * math.Pi * float64(fi) / float64(framesCount))
		}
		frameLayers := make([]pixelcompile.LayerFrame, 0, len(baseLayers))
		for _, bl := range baseLayers {
			img := bl.img
			if rig != nil && framesCount > 1 {
				if dx, dy := sampleRigPartTranslation(rig, bl.id, phase); dx != 0 || dy != 0 {
					img = shiftImageInt(img, int(math.Round(dx)), int(math.Round(dy)))
				}
			}
			frameLayers = append(frameLayers, pixelcompile.LayerFrame{
				Name:   bl.name,
				Image:  img,
				ZOrder: bl.order,
			})
		}
		seqFrames = append(seqFrames, pixelcompile.SequenceFrame{
			Name:       fmt.Sprintf("%s_%02d", actionName, fi),
			DurationMS: durationMS,
			Layers:     frameLayers,
		})
	}

	seq, err := pixelcompile.CompileSequence(seqFrames, pcOpts)
	if err != nil {
		return nil, err
	}
	seq.ActionName = actionName
	seq.Loop = true

	sceneJSONPath, err := pixelcompile.WritePixelScene(seq, outDir)
	if err != nil {
		return nil, err
	}

	res := &PixelCompileResult{
		SceneJSONPath:  sceneJSONPath,
		Width:          seq.Width,
		Height:         seq.Height,
		FrameCount:     len(seq.Frames),
		LayerNames:     slices.Clone(seq.LayerNames),
		UniqueCelCount: len(seq.UniqueCels),
		PaletteSize:    len(seq.Palette),
		Sequence:       seq,
	}
	for _, fr := range seq.Frames {
		res.ContactViolations = append(res.ContactViolations, fr.ContactViolations...)
	}

	if opts.WriteAseprite {
		aseName := sanitizeSceneFileStem(actionName) + ".aseprite"
		asePath := filepath.Join(outDir, aseName)
		anim := buildPixelAnimationFromCompiled(seq)
		var buf bytes.Buffer
		if err := anim.WriteAseprite(ctx, &buf); err != nil {
			return nil, fmt.Errorf("write aseprite: %w", err)
		}
		if err := os.WriteFile(asePath, buf.Bytes(), 0o644); err != nil {
			return nil, fmt.Errorf("save aseprite %q: %w", asePath, err)
		}
		res.AsepritePath = asePath
	}

	return res, nil
}

func buildPixelAnimationFromCompiled(seq *pixelcompile.CompiledSequence) *PixelAnimation {
	layerIndex := make(map[string]int, len(seq.LayerNames))
	for i, name := range seq.LayerNames {
		layerIndex[name] = i
	}
	type placedKey struct {
		hash string
		x, y int
	}
	placedCache := make(map[placedKey]*image.NRGBA)
	frames := make([]PixelFrame, 0, len(seq.Frames))
	for _, fr := range seq.Frames {
		cels := make([]*image.NRGBA, len(seq.LayerNames))
		for _, cl := range fr.Layers {
			li, ok := layerIndex[cl.Name]
			if !ok || cl.Cel == nil || cl.Cel.Bounds().Empty() {
				continue
			}
			key := placedKey{hash: cl.Hash, x: cl.AtX, y: cl.AtY}
			placed, cached := placedCache[key]
			if !cached {
				copied := *cl.Cel
				copied.Rect = image.Rect(cl.AtX, cl.AtY, cl.AtX+cl.Cel.Bounds().Dx(), cl.AtY+cl.Cel.Bounds().Dy())
				placed = &copied
				placedCache[key] = placed
			}
			cels[li] = placed
		}
		dur := fr.DurationMS
		if dur <= 0 {
			dur = 100
		}
		frames = append(frames, PixelFrame{
			Pose:       fr.Name,
			DurationMS: dur,
			cels:       cels,
		})
	}
	actionName := seq.ActionName
	if actionName == "" {
		actionName = "idle"
	}
	return &PixelAnimation{
		Size:   image.Pt(seq.Width, seq.Height),
		Scene:  true,
		Layers: slices.Clone(seq.LayerNames),
		Frames: frames,
		Actions: []PixelAction{{
			Name: actionName,
			From: 0,
			To:   max(0, len(frames)-1),
			Loop: seq.Loop,
		}},
	}
}

func sampleRigPartTranslation(rig *InochiRig, partID string, phase float64) (dx, dy float64) {
	if rig == nil {
		return 0, 0
	}
	for _, p := range rig.Parameters {
		for _, tr := range p.Translations {
			if tr.PartID != partID || len(tr.Negative) != 2 || len(tr.Positive) != 2 {
				continue
			}
			if phase >= 0 {
				dx += phase * float64(tr.Positive[0])
				dy += phase * float64(tr.Positive[1])
			} else {
				dx += (-phase) * float64(tr.Negative[0])
				dy += (-phase) * float64(tr.Negative[1])
			}
		}
		if len(p.KeysY) == 0 {
			for _, ch := range p.Channels {
				if ch.PartID != partID || len(ch.Values) < 2 {
					continue
				}
				lo, hi := float64(ch.Values[0]), float64(ch.Values[len(ch.Values)-1])
				t := 0.5 * (phase + 1.0)
				val := lo + t*(hi-lo)
				switch ch.Property {
				case "translate_x":
					dx += val
				case "translate_y":
					dy += val
				}
			}
		}
	}
	return dx, dy
}

func shiftImageInt(src *image.NRGBA, dx, dy int) *image.NRGBA {
	b := src.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := 0; y < b.Dy(); y++ {
		sy := y - dy
		if sy < 0 || sy >= b.Dy() {
			continue
		}
		for x := 0; x < b.Dx(); x++ {
			sx := x - dx
			if sx < 0 || sx >= b.Dx() {
				continue
			}
			so := src.PixOffset(b.Min.X+sx, b.Min.Y+sy)
			do := dst.PixOffset(x, y)
			copy(dst.Pix[do:do+4], src.Pix[so:so+4])
		}
	}
	return dst
}

func sanitizeSceneFileStem(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" {
		return "scene"
	}
	return out
}

// ============================================================================
// Feature #4: ARAP Mesh Auto-Heal & Occlusion Bleed ("补肉")
// ============================================================================

// ARAPPartReport records before/after fold and stretch metrics for one keyform.
type ARAPPartReport struct {
	PartID           string  `json:"part_id"`
	Parameter        string  `json:"parameter"`
	KeyIndex         int     `json:"key_index"`
	BeforeFolds      int     `json:"before_folds"`
	AfterFolds       int     `json:"after_folds"`
	BeforeMaxStretch float64 `json:"before_max_stretch"`
	AfterMaxStretch  float64 `json:"after_max_stretch"`
	Iterations       int     `json:"iterations"`
	Energy           float64 `json:"energy"`
	Healed           bool    `json:"healed"`
}

// ARAPRigReport aggregates ARAP mesh auto-healing diagnostics across a rig.
type ARAPRigReport struct {
	InspectedKeyforms int              `json:"inspected_keyforms"`
	HealedKeyforms    int              `json:"healed_keyforms"`
	BeforeTotalFolds  int              `json:"before_total_folds"`
	AfterTotalFolds   int              `json:"after_total_folds"`
	MaxStretchBefore  float64          `json:"max_stretch_before"`
	MaxStretchAfter   float64          `json:"max_stretch_after"`
	Entries           []ARAPPartReport `json:"entries,omitempty"`
}

// OptimizeRigARAP runs meshopt.HealMeshDeform across every deformation keyform
// of every deformable part in rig, updating vertex deltas cleanly and reporting
// per-keyform before/after fold and stretch metrics.
func OptimizeRigARAP(rev *Revision, rig *InochiRig, opts meshopt.HealOptions) (*InochiRig, *ARAPRigReport, error) {
	if rig == nil {
		return nil, nil, errors.New("E_SCHEMA: rig is nil")
	}
	outRig, err := cloneInochiRig(rig)
	if err != nil {
		return nil, nil, err
	}

	partCrops := resolveRigPartCrops(context.Background(), rev, outRig)
	report := &ARAPRigReport{}

	for pi := range outRig.Parameters {
		param := &outRig.Parameters[pi]
		for di := range param.Deformations {
			def := &param.Deformations[di]
			grid := gridOrDefault(outRig.Meshes, def.PartID)
			crop := partCrops[def.PartID]
			if crop.Empty() {
				w, h := Width, Height
				if rev != nil && rev.Width > 0 && rev.Height > 0 {
					w, h = rev.Width, rev.Height
				}
				crop = image.Rect(0, 0, w, h)
			}
			restVerts, tris := gridToVertsAndTris(grid, crop)

			for ki, frame := range def.Offsets {
				if len(frame) != len(restVerts) {
					return nil, nil, fmt.Errorf("E_INOCHI_RIG: parameter %q part %q key %d has %d vertices, want %d",
						param.Name, def.PartID, ki, len(frame), len(restVerts))
				}
				deltas := make([][2]float64, len(frame))
				for vi, off := range frame {
					if len(off) >= 2 {
						deltas[vi] = [2]float64{float64(off[0]), float64(off[1])}
					}
				}
				res, err := meshopt.HealMeshDeform(restVerts, deltas, tris, opts)
				if err != nil {
					return nil, nil, fmt.Errorf("arap heal %q/%s[%d]: %w", param.Name, def.PartID, ki, err)
				}
				healed := res.Iterations > 0
				if healed {
					updated := make([][]float32, len(res.Deltas))
					for vi, dxy := range res.Deltas {
						updated[vi] = []float32{
							clampFloat32Range(float32(dxy[0]), -float32(MaxCanvasDimension), float32(MaxCanvasDimension)),
							clampFloat32Range(float32(dxy[1]), -float32(MaxCanvasDimension), float32(MaxCanvasDimension)),
						}
					}
					def.Offsets[ki] = updated
					report.HealedKeyforms++
				}

				report.InspectedKeyforms++
				report.BeforeTotalFolds += res.BeforeFolds
				report.AfterTotalFolds += res.AfterFolds
				if res.BeforeMaxStretch > report.MaxStretchBefore {
					report.MaxStretchBefore = res.BeforeMaxStretch
				}
				if res.AfterMaxStretch > report.MaxStretchAfter {
					report.MaxStretchAfter = res.AfterMaxStretch
				}
				report.Entries = append(report.Entries, ARAPPartReport{
					PartID:           def.PartID,
					Parameter:        param.Name,
					KeyIndex:         ki,
					BeforeFolds:      res.BeforeFolds,
					AfterFolds:       res.AfterFolds,
					BeforeMaxStretch: res.BeforeMaxStretch,
					AfterMaxStretch:  res.AfterMaxStretch,
					Iterations:       res.Iterations,
					Energy:           res.Energy,
					Healed:           healed,
				})
			}
		}
	}

	return outRig, report, nil
}

// SynthesizePartBleed extends hidden art ("补肉") outward from a part image
// while sampling clean interior fill colors instead of smearing dark outlines.
func SynthesizePartBleed(src *image.NRGBA, opts meshopt.BleedOptions) (*meshopt.BleedResult, error) {
	if src == nil || src.Bounds().Empty() {
		return nil, errors.New("E_SCHEMA: source image is nil or empty")
	}
	return meshopt.SynthesizeBleed(src, opts)
}

// SynthesizePartBleedPNG reads inPNGPath, synthesizes occlusion bleed via
// meshopt.SynthesizeBleed, and writes the resulting PNG to outPNGPath.
func SynthesizePartBleedPNG(inPNGPath, outPNGPath string, opts meshopt.BleedOptions) (*meshopt.BleedResult, error) {
	if strings.TrimSpace(inPNGPath) == "" || strings.TrimSpace(outPNGPath) == "" {
		return nil, errors.New("E_SCHEMA: inPNGPath and outPNGPath are required")
	}
	data, err := os.ReadFile(inPNGPath)
	if err != nil {
		return nil, err
	}
	decoded, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("decode PNG %q: %w", inPNGPath, err)
	}
	b := decoded.Bounds()
	src := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(src, src.Bounds(), decoded, b.Min, draw.Src)

	res, err := meshopt.SynthesizeBleed(src, opts)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(outPNGPath), 0o755); err != nil {
		return nil, err
	}
	var outBuf bytes.Buffer
	if err := EncodePNG(&outBuf, res.Image); err != nil {
		return nil, err
	}
	if err := os.WriteFile(outPNGPath, outBuf.Bytes(), 0o644); err != nil {
		return nil, err
	}
	return res, nil
}

// ============================================================================
// Feature #5: Hand-Drawn Line Boil & Stroke-Growth VFX
// ============================================================================

// BoilRigReport summarizes a baked stepped Boil::Phase rig & animation loop.
type BoilRigReport struct {
	ParamName     string   `json:"param_name"`
	AnimationName string   `json:"animation_name"`
	CycleFrames   int      `json:"cycle_frames"`
	HoldFrames    int      `json:"hold_frames"`
	TotalFrames   int      `json:"total_frames"`
	Parts         []string `json:"parts"`
}

// ApplyLineBoilToRevision clones rev and applies deterministic cel-stepped
// hand-drawn line boil to vector Shape.Path and inline Mark paths belonging
// to the filtered layers (or all non-reference layers if layerFilter is empty).
func ApplyLineBoilToRevision(
	rev *Revision,
	frameIdx int,
	opts strokevfx.BoilOptions,
	layerFilter []string,
) (*Revision, int, error) {
	if rev == nil {
		return nil, 0, errors.New("E_SCHEMA: revision is nil")
	}
	outRev, err := cloneRevision(rev)
	if err != nil {
		return nil, 0, err
	}
	filter := toFilterSet(layerFilter)

	boilPath := func(pathID, d string) (string, error) {
		subpaths, closed, err := strokevfx.SampleSVGPathD(d, 4.0)
		if err != nil {
			return "", err
		}
		if len(subpaths) == 0 {
			return d, nil
		}
		boiled := make([][][2]float64, len(subpaths))
		for si, pts := range subpaths {
			subOpts := opts
			if si < len(closed) && closed[si] {
				subOpts.ClosedLoop = true
				subOpts.PreserveEndpoints = false
			}
			boiled[si] = strokevfx.ApplyLineBoilToPolyline(pts, fmt.Sprintf("%s#%d", pathID, si), frameIdx, subOpts)
		}
		return strokevfx.SerializePolylinesToSVGPathD(boiled, closed), nil
	}

	shapeDone := make(map[string]bool)
	affected := 0
	for li := range outRev.Layers {
		layer := &outRev.Layers[li]
		if layer.ReferenceOnly {
			continue
		}
		if len(filter) > 0 && !filter[layer.ID] && !filter[layer.Name] {
			continue
		}
		for mi := range layer.Marks {
			mark := &layer.Marks[mi]
			if mark.Source != "" && !shapeDone[mark.Source] {
				if sh, ok := outRev.Shapes[mark.Source]; ok && sh.Path != "" {
					nextD, err := boilPath("shape:"+mark.Source, sh.Path)
					if err != nil {
						return nil, 0, fmt.Errorf("line boil shape %q: %w", mark.Source, err)
					}
					sh.Path = nextD
					sh.Primitive = nil
					sh.Rule = ""
					outRev.Shapes[mark.Source] = sh
					shapeDone[mark.Source] = true
					affected++
				}
			}
			if mark.Path != "" {
				nextD, err := boilPath("mark:"+mark.ID, mark.Path)
				if err != nil {
					return nil, 0, fmt.Errorf("line boil mark %q: %w", mark.ID, err)
				}
				mark.Path = nextD
				affected++
			}
			if mark.OverridePath != "" {
				nextD, err := boilPath("override:"+mark.ID, mark.OverridePath)
				if err != nil {
					return nil, 0, fmt.Errorf("line boil override %q: %w", mark.ID, err)
				}
				mark.OverridePath = nextD
				affected++
			}
		}
	}

	outRev.Frozen = nil
	if err := outRev.freezeAll(); err != nil {
		return nil, 0, err
	}
	return outRev, affected, nil
}

// ApplyStrokeGrowthToRevision clones rev and trims vector Shape.Path and inline
// Mark paths in filtered layers to progress in [0, 1] using arc-length stroke
// growth choreography via internal/strokevfx.
func ApplyStrokeGrowthToRevision(
	rev *Revision,
	progress float64,
	opts strokevfx.GrowthOptions,
	layerFilter []string,
) (*Revision, int, error) {
	if rev == nil {
		return nil, 0, errors.New("E_SCHEMA: revision is nil")
	}
	outRev, err := cloneRevision(rev)
	if err != nil {
		return nil, 0, err
	}
	filter := toFilterSet(layerFilter)

	type pathTarget struct {
		kind        string // "shape", "mark", "override"
		shapeID     string
		layerIdx    int
		markIdx     int
		origClosed  []bool
		mustClose   bool
		specIndices []int
	}

	var targets []pathTarget
	var specs []strokevfx.StrokeSpec
	shapeSeen := make(map[string]int) // shapeID -> target index

	addPath := func(t pathTarget, d string) error {
		subpaths, closed, err := strokevfx.SampleSVGPathD(d, 4.0)
		if err != nil {
			return err
		}
		if len(subpaths) == 0 {
			return nil
		}
		t.origClosed = closed
		for si, pts := range subpaths {
			idx := len(specs)
			t.specIndices = append(t.specIndices, idx)
			specs = append(specs, strokevfx.StrokeSpec{
				ID:     fmt.Sprintf("%s_%d_%d", t.kind, len(targets), si),
				Points: pts,
				Order:  idx,
				Weight: max(1.0, strokevfx.PolylineArcLength(pts)),
			})
		}
		if t.kind == "shape" {
			shapeSeen[t.shapeID] = len(targets)
		}
		targets = append(targets, t)
		return nil
	}

	for li := range outRev.Layers {
		layer := &outRev.Layers[li]
		if layer.ReferenceOnly {
			continue
		}
		if len(filter) > 0 && !filter[layer.ID] && !filter[layer.Name] {
			continue
		}
		for mi := range layer.Marks {
			mark := &layer.Marks[mi]
			mustClose := mark.Stroke <= 0
			if mark.Source != "" {
				if idx, seen := shapeSeen[mark.Source]; seen {
					if mustClose {
						targets[idx].mustClose = true
					}
				} else if sh, ok := outRev.Shapes[mark.Source]; ok && sh.Path != "" {
					if err := addPath(pathTarget{
						kind:      "shape",
						shapeID:   mark.Source,
						mustClose: mustClose,
					}, sh.Path); err != nil {
						return nil, 0, fmt.Errorf("stroke growth shape %q: %w", mark.Source, err)
					}
				}
			}
			if mark.Path != "" {
				if err := addPath(pathTarget{
					kind:      "mark",
					layerIdx:  li,
					markIdx:   mi,
					mustClose: mustClose,
				}, mark.Path); err != nil {
					return nil, 0, fmt.Errorf("stroke growth mark %q: %w", mark.ID, err)
				}
			}
			if mark.OverridePath != "" {
				if err := addPath(pathTarget{
					kind:      "override",
					layerIdx:  li,
					markIdx:   mi,
					mustClose: mustClose,
				}, mark.OverridePath); err != nil {
					return nil, 0, fmt.Errorf("stroke growth override %q: %w", mark.ID, err)
				}
			}
		}
	}

	if len(specs) == 0 {
		return outRev, 0, nil
	}

	grown := strokevfx.EvaluateStrokeGrowth(specs, progress, opts)
	affected := 0
	for _, tgt := range targets {
		var subpaths [][][2]float64
		var closed []bool
		for si, specIdx := range tgt.specIndices {
			g := grown[specIdx]
			if !g.Visible || len(g.Points) < 2 {
				continue
			}
			isClosed := false
			if tgt.mustClose {
				isClosed = true
			} else if g.Complete && si < len(tgt.origClosed) && tgt.origClosed[si] {
				isClosed = true
			}
			subpaths = append(subpaths, g.Points)
			closed = append(closed, isClosed)
		}
		var nextD string
		if len(subpaths) == 0 {
			nextD = dryEmptyPath
		} else {
			nextD = strokevfx.SerializePolylinesToSVGPathD(subpaths, closed)
		}

		switch tgt.kind {
		case "shape":
			sh := outRev.Shapes[tgt.shapeID]
			sh.Path = nextD
			sh.Primitive = nil
			sh.Rule = ""
			outRev.Shapes[tgt.shapeID] = sh
		case "mark":
			outRev.Layers[tgt.layerIdx].Marks[tgt.markIdx].Path = nextD
		case "override":
			outRev.Layers[tgt.layerIdx].Marks[tgt.markIdx].OverridePath = nextD
		}
		affected++
	}

	outRev.Frozen = nil
	if err := outRev.freezeAll(); err != nil {
		return nil, 0, err
	}
	return outRev, affected, nil
}

// BakeLineBoilIntoRig bakes a stepped Boil::Phase DeformationParameterBinding
// (InterpolateMode: "Stepped") and a stepped native .inp "animations" "line_boil"
// loop directly into a cloned InochiRig via strokevfx.BakeBoilCycle.
func BakeLineBoilIntoRig(
	rev *Revision,
	rig *InochiRig,
	opts strokevfx.BoilOptions,
	partFilter []string,
) (*InochiRig, *BoilRigReport, error) {
	if rev == nil {
		return nil, nil, errors.New("E_SCHEMA: revision is nil")
	}
	if rig == nil {
		rig = &InochiRig{}
	}
	outRig, err := cloneInochiRig(rig)
	if err != nil {
		return nil, nil, err
	}

	layout, err := rev.resolveMotion()
	if err != nil {
		return nil, nil, err
	}
	if len(layout.drawings) == 0 {
		return nil, nil, errors.New("E_INOCHI_RIG: revision has no enabled motion parts")
	}

	filter := toFilterSet(partFilter)
	var selected []motionDrawing
	for _, d := range layout.drawings {
		if len(filter) > 0 && !filter[d.part.ID] && !filter[d.part.Name] {
			continue
		}
		selected = append(selected, d)
	}
	if len(selected) == 0 {
		return nil, nil, errors.New("E_INOCHI_RIG: no motion parts matched partFilter")
	}

	if opts.CycleFrames == 1 {
		// InochiParameter requires at least 2 axis keys.
		opts.CycleFrames = 2
	}

	crops := resolveRigPartCrops(context.Background(), rev, outRig)
	if outRig.Meshes == nil {
		outRig.Meshes = make(map[string]InochiGrid, len(selected))
	}

	var firstCycle *strokevfx.BoilCycle
	deformations := make([]InochiDeformation, 0, len(selected))
	partIDs := make([]string, 0, len(selected))

	for _, d := range selected {
		pid := d.part.ID
		grid, exists := outRig.Meshes[pid]
		if !exists {
			grid = InochiGrid{Columns: 4, Rows: 4}
			outRig.Meshes[pid] = grid
		}
		crop := crops[pid]
		if crop.Empty() {
			crop = image.Rect(0, 0, rev.Width, rev.Height)
		}
		restVerts, _ := gridToVertsAndTris(grid, crop)
		cycle := strokevfx.BakeBoilCycle(restVerts, pid, opts)
		if firstCycle == nil {
			firstCycle = cycle
		}

		offsets := make([][][]float32, len(cycle.Phases))
		for pi, phase := range cycle.Phases {
			frame := make([][]float32, len(phase))
			for vi, dxy := range phase {
				frame[vi] = []float32{
					clampFloat32Range(float32(dxy[0]), -float32(MaxCanvasDimension), float32(MaxCanvasDimension)),
					clampFloat32Range(float32(dxy[1]), -float32(MaxCanvasDimension), float32(MaxCanvasDimension)),
				}
			}
			offsets[pi] = frame
		}
		deformations = append(deformations, InochiDeformation{
			PartID:          pid,
			Offsets:         offsets,
			InterpolateMode: "Stepped",
		})
		partIDs = append(partIDs, pid)
	}

	defaultZero := float32(0)
	boilParam := InochiParameter{
		ID:              strokevfx.BoilParamName,
		Name:            strokevfx.BoilParamName,
		Keys:            firstCycle.AxisPoints,
		Default:         &defaultZero,
		MergeMode:       "Additive",
		InterpolateMode: "Stepped",
		Deformations:    deformations,
	}

	replacedParam := false
	for i := range outRig.Parameters {
		if outRig.Parameters[i].Name == strokevfx.BoilParamName || outRig.Parameters[i].ID == strokevfx.BoilParamName {
			outRig.Parameters[i] = boilParam
			replacedParam = true
			break
		}
	}
	if !replacedParam {
		outRig.Parameters = append(outRig.Parameters, boilParam)
	}

	const boilAnimName = "line_boil"
	animFrames := make([]InochiAnimationFrame, 0, len(firstCycle.Keyframes))
	for _, kf := range firstCycle.Keyframes {
		animFrames = append(animFrames, InochiAnimationFrame{
			Frame: kf.Frame,
			Value: kf.Value,
		})
	}
	boilAnim := InochiAnimation{
		Name:            boilAnimName,
		Timestep:        firstCycle.Timestep,
		Additive:        false,
		AnimationWeight: 1,
		Length:          max(1, firstCycle.TotalFrames),
		Lanes: []InochiAnimationLane{{
			Param:         strokevfx.BoilParamName,
			Axis:          0,
			Interpolation: "Stepped",
			MergeMode:     "Forced",
			Frames:        animFrames,
		}},
	}
	replacedAnim := false
	for i := range outRig.Animations {
		if outRig.Animations[i].Name == boilAnimName {
			outRig.Animations[i] = boilAnim
			replacedAnim = true
			break
		}
	}
	if !replacedAnim {
		outRig.Animations = append(outRig.Animations, boilAnim)
	}

	// Keep rest_v1 consistent if the rig already had rest registration hashes.
	if outRig.Rest != nil {
		for _, d := range layout.drawings {
			if prev, ok := outRig.Rest[d.part.ID]; ok {
				outRig.Rest[d.part.ID] = rev.registration(d, *outRig, prev.Crop)
			}
		}
	}

	report := &BoilRigReport{
		ParamName:     strokevfx.BoilParamName,
		AnimationName: boilAnimName,
		CycleFrames:   firstCycle.CycleFrames,
		HoldFrames:    firstCycle.HoldFrames,
		TotalFrames:   firstCycle.TotalFrames,
		Parts:         partIDs,
	}
	return outRig, report, nil
}

// ============================================================================
// Shared Internal Helpers
// ============================================================================

func cloneInochiRig(rig *InochiRig) (*InochiRig, error) {
	data, err := json.Marshal(rig)
	if err != nil {
		return nil, err
	}
	var out InochiRig
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func cloneRevision(rev *Revision) (*Revision, error) {
	data, err := json.Marshal(rev)
	if err != nil {
		return nil, err
	}
	var out Revision
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func clonePartSkin(ps skeleton.PartSkin) skeleton.PartSkin {
	cp := skeleton.PartSkin{
		Vertices: make([]skeleton.VertexInfluence, len(ps.Vertices)),
	}
	for i, v := range ps.Vertices {
		cp.Vertices[i] = skeleton.VertexInfluence{
			Weights: slices.Clone(v.Weights),
		}
	}
	return cp
}

func gridOrDefault(meshes map[string]InochiGrid, partID string) InochiGrid {
	if g, ok := meshes[partID]; ok && (g.Topology != nil || (g.Columns >= 2 && g.Rows >= 2)) {
		return g
	}
	return InochiGrid{Columns: 2, Rows: 2}
}

func gridToVertsAndTris(grid InochiGrid, crop image.Rectangle) ([][2]float64, [][3]int) {
	m := grid.mesh(float64(crop.Min.X), float64(crop.Min.Y), float64(crop.Max.X), float64(crop.Max.Y))
	nVerts := len(m.Vertices) / 2
	verts := make([][2]float64, nVerts)
	for i := 0; i < nVerts; i++ {
		verts[i] = [2]float64{m.Vertices[2*i], m.Vertices[2*i+1]}
	}
	nTris := len(m.Indices) / 3
	tris := make([][3]int, nTris)
	for t := 0; t < nTris; t++ {
		tris[t] = [3]int{m.Indices[3*t], m.Indices[3*t+1], m.Indices[3*t+2]}
	}
	return verts, tris
}

func resolveRigPartCrops(ctx context.Context, rev *Revision, rig *InochiRig) map[string]image.Rectangle {
	crops := make(map[string]image.Rectangle)
	if rig != nil && rig.Rest != nil {
		for pid, r := range rig.Rest {
			if rect := r.rect(1); !rect.Empty() {
				crops[pid] = rect
			}
		}
	}
	if rev == nil {
		return crops
	}
	layout, err := rev.resolveMotion()
	if err != nil {
		return crops
	}
	pass := rasterPass{scale: 1}
	for _, d := range layout.drawings {
		if _, ok := crops[d.part.ID]; ok {
			continue
		}
		img, err := renderMotionTexture(ctx, *rev, d, &pass, nil)
		if err != nil {
			continue
		}
		if b := alphaBounds(img); !b.Empty() {
			crops[d.part.ID] = b.Inset(-1).Intersect(img.Bounds())
		}
	}
	return crops
}

func locateAttachmentBarycentric(pt [2]float64, verts [][2]float64, tris [][3]int) ([]int, []float64) {
	if len(verts) == 0 {
		return nil, nil
	}
	const eps = 1e-6
	// Try to find an enclosing triangle first.
	for _, tri := range tris {
		a, b, c := verts[tri[0]], verts[tri[1]], verts[tri[2]]
		w0, w1, w2, ok := barycentric2D(pt, a, b, c)
		if ok && w0 >= -eps && w1 >= -eps && w2 >= -eps {
			return normalizePositiveWeights(tri[:], []float64{w0, w1, w2})
		}
	}
	// Fallback: nearest triangle centroid clamped into positive weights.
	bestDist := math.MaxFloat64
	bestIdx := 0
	for i, v := range verts {
		d := math.Hypot(pt[0]-v[0], pt[1]-v[1])
		if d < bestDist {
			bestDist = d
			bestIdx = i
		}
	}
	return []int{bestIdx}, []float64{1.0}
}

func barycentric2D(p, a, b, c [2]float64) (w0, w1, w2 float64, ok bool) {
	v0x, v0y := b[0]-a[0], b[1]-a[1]
	v1x, v1y := c[0]-a[0], c[1]-a[1]
	v2x, v2y := p[0]-a[0], p[1]-a[1]
	denom := v0x*v1y - v1x*v0y
	if math.Abs(denom) < 1e-12 {
		return 0, 0, 0, false
	}
	inv := 1.0 / denom
	w1 = (v2x*v1y - v1x*v2y) * inv
	w2 = (v0x*v2y - v2x*v0y) * inv
	w0 = 1.0 - w1 - w2
	return w0, w1, w2, true
}

func normalizePositiveWeights(verts []int, weights []float64) ([]int, []float64) {
	var outV []int
	var outW []float64
	var sum float64
	for i, w := range weights {
		if w > 1e-6 {
			outV = append(outV, verts[i])
			outW = append(outW, w)
			sum += w
		}
	}
	if len(outV) == 0 || sum <= 0 {
		return []int{verts[0]}, []float64{1.0}
	}
	for i := range outW {
		outW[i] /= sum
	}
	return outV, outW
}

func clampFloat32Range(v, lo, hi float32) float32 {
	if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
		return 0
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func toFilterSet(items []string) map[string]bool {
	if len(items) == 0 {
		return nil
	}
	set := make(map[string]bool, len(items))
	for _, s := range items {
		if trimmed := strings.TrimSpace(s); trimmed != "" {
			set[trimmed] = true
		}
	}
	return set
}
