package pilot

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"math"
	"os"
	"path/filepath"
	"strings"

	"dezirobroso/internal/autorig"
	"dezirobroso/internal/cornersynth"
	"dezirobroso/internal/outfitpacker"
	"dezirobroso/internal/partinpaint"
	"dezirobroso/internal/rigmirror"
)

// ============================================================================
// 1. 4-Corner Auto-Synthesis for 2D Parameter Grids
// ============================================================================

// CornerSynthRigOptions configures SynthesizeRigCorners.
type CornerSynthRigOptions struct {
	Params []string            `json:"params,omitempty"` // Optional filter by parameter ID or Name
	Synth  cornersynth.Options `json:"synth,omitempty"`
}

// SynthesizeRigCorners fills off-axis diagonal corners of every 2D parameter
// (len(Keys) >= 3 && len(KeysY) >= 3) matching opts.Params (or all 2D params
// when empty), running cornersynth.SynthesizeDeformCorners on every deformation
// and cornersynth.SynthesizeChannelCorners on every channel without mutating rig.
func SynthesizeRigCorners(ctx context.Context, rev Revision, rig *InochiRig, opts CornerSynthRigOptions) (*InochiRig, *cornersynth.SynthReport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if rig == nil {
		return nil, nil, errors.New("E_INOCHI_RIG: nil rig")
	}
	if err := rev.checkDrawingIndex(); err != nil {
		return nil, nil, fmt.Errorf("E_STALE: %w", err)
	}
	layout, err := rev.resolveMotion()
	if err != nil {
		return nil, nil, err
	}

	out, err := cloneOrInitInochiRig(rig)
	if err != nil {
		return nil, nil, err
	}

	sOpts := opts.Synth
	if sOpts.CornerDamping == 0 && !sOpts.PreventFolds && !sOpts.PreserveExisting {
		sOpts = cornersynth.DefaultOptions()
	}

	filter := make(map[string]bool, len(opts.Params))
	for _, p := range opts.Params {
		p = strings.TrimSpace(p)
		if p != "" {
			filter[strings.ToLower(p)] = true
		}
	}

	pass := rasterPass{scale: 1}
	boundsByID := make(map[string]image.Rectangle, len(layout.drawings))
	for _, d := range layout.drawings {
		b, err := resolveV0435PartBounds(ctx, rev, d, out, &pass)
		if err == nil && !b.Empty() {
			boundsByID[d.part.ID] = b
		}
	}

	report := &cornersynth.SynthReport{}
	for pi := range out.Parameters {
		param := &out.Parameters[pi]
		if len(param.Keys) < 3 || len(param.KeysY) < 3 {
			continue
		}
		if len(filter) > 0 && !filter[strings.ToLower(param.ID)] && !filter[strings.ToLower(param.Name)] {
			continue
		}

		expected := len(param.Keys) * len(param.KeysY)
		paramChanged := false

		for di := range param.Deformations {
			def := &param.Deformations[di]
			if len(def.Offsets) != expected {
				continue
			}
			grid, ok := out.Meshes[def.PartID]
			if !ok {
				continue
			}
			b := boundsByID[def.PartID]
			if b.Empty() {
				continue
			}
			verts, tris := extractMeshVertsTris(grid, b)
			if len(verts) == 0 {
				continue
			}
			inOffsets, ok := v0445OffsetsToDeforms(def.Offsets, len(verts))
			if !ok {
				continue
			}
			synOffsets, nSynth, nFolds, err := cornersynth.SynthesizeDeformCorners(verts, tris, param.Keys, param.KeysY, inOffsets, sOpts)
			if err != nil {
				continue
			}
			def.Offsets = v0440DeformsToOffsets(synOffsets)
			report.CornersSynthesized += nSynth
			report.FoldsPrevented += nFolds
			for _, frame := range synOffsets {
				for _, v := range frame {
					mag := math.Hypot(float64(v[0]), float64(v[1]))
					if mag > report.MaxCornerDispPx {
						report.MaxCornerDispPx = mag
					}
				}
			}
			paramChanged = true
		}

		for ci := range param.Channels {
			ch := &param.Channels[ci]
			if len(ch.Values) != expected {
				continue
			}
			synVals, nSynth, err := cornersynth.SynthesizeChannelCorners(ch.Property, param.Keys, param.KeysY, ch.Values, sOpts)
			if err != nil {
				continue
			}
			ch.Values = synVals
			report.CornersSynthesized += nSynth
			paramChanged = true
		}

		if paramChanged {
			report.ParamsProcessed++
		}
	}

	refreshed, err := refreshV0435Rest(ctx, rev, out, layout, &pass)
	if err != nil {
		return out, report, nil
	}
	return refreshed, report, nil
}

// ============================================================================
// 2. Symmetric Rig Mirroring (Topology, Pivots, Deforms, Channels, Pendulums)
// ============================================================================

// RigMirrorOptions configures MirrorRigSymmetry.
type RigMirrorOptions struct {
	Direction       rigmirror.Direction `json:"direction,omitempty"`
	DetuneRatio     float64             `json:"detune_ratio,omitempty"`
	ExplicitPairs   map[string]string   `json:"explicit_pairs,omitempty"`
	MirrorDeforms   bool                `json:"mirror_deforms,omitempty"`
	MirrorChannels  bool                `json:"mirror_channels,omitempty"`
	MirrorPendulums bool                `json:"mirror_pendulums,omitempty"`
}

// MirrorRigSymmetry matches symmetric L/R part pairs via
// rigmirror.MatchSymmetricPairs and mirrors mesh topology, pivots, parameter
// deformations, parameter channels, and pendulums (with DetuneRatio frequency
// shift) onto a cloned InochiRig without mutating rig.
func MirrorRigSymmetry(ctx context.Context, rev Revision, rig *InochiRig, opts RigMirrorOptions) (*InochiRig, *rigmirror.MirrorReport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if rig == nil {
		return nil, nil, errors.New("E_INOCHI_RIG: nil rig")
	}
	if err := rev.checkDrawingIndex(); err != nil {
		return nil, nil, fmt.Errorf("E_STALE: %w", err)
	}
	layout, err := rev.resolveMotion()
	if err != nil {
		return nil, nil, err
	}

	out, err := cloneOrInitInochiRig(rig)
	if err != nil {
		return nil, nil, err
	}

	dir := opts.Direction
	if dir == "" {
		dir = rigmirror.DirLeftToRight
	}
	detune := opts.DetuneRatio
	if detune == 0 {
		detune = rigmirror.DefaultOptions().DetuneRatio
	}
	mOpts := rigmirror.Options{
		Direction:     dir,
		CanvasWidth:   float64(rev.Width),
		DetuneRatio:   detune,
		ExplicitPairs: opts.ExplicitPairs,
	}

	pass := rasterPass{scale: 1}
	boundsByID := make(map[string]image.Rectangle, len(layout.drawings))
	metas := make([]rigmirror.PartMeta, 0, len(layout.drawings))
	for _, d := range layout.drawings {
		b, pivot := v0440PartBoundsAndPivot(ctx, rev, d, out, &pass)
		boundsByID[d.part.ID] = b
		metas = append(metas, rigmirror.PartMeta{
			ID:      d.part.ID,
			Name:    d.part.Name,
			CenterX: pivot[0],
		})
	}

	pairs := rigmirror.MatchSymmetricPairs(metas, mOpts)
	report := &rigmirror.MirrorReport{
		Direction: dir,
		Pairs:     pairs,
	}
	if len(pairs) == 0 {
		return out, report, nil
	}

	// Mirror topology and pivots.
	for _, pair := range pairs {
		if out.Pivots != nil {
			if pv, ok := out.Pivots[pair.SourceID]; ok && len(pv) == 2 {
				mp := rigmirror.MirrorPivot([2]float32{pv[0], pv[1]}, float64(rev.Width))
				out.Pivots[pair.TargetID] = []float32{mp[0], mp[1]}
			}
		}
		if out.Meshes != nil {
			if srcGrid, ok := out.Meshes[pair.SourceID]; ok && srcGrid.Topology != nil {
				mXY, mUV, mIdx, err := rigmirror.MirrorTopology(srcGrid.Topology.XY, srcGrid.Topology.UV, srcGrid.Topology.Indices)
				if err == nil {
					out.Meshes[pair.TargetID] = InochiGrid{
						Topology: &InochiTopology{
							XY:      mXY,
							UV:      mUV,
							Indices: mIdx,
						},
					}
					report.TopologiesMirrored++
				} else {
					report.Skipped = append(report.Skipped, fmt.Sprintf("topology %s->%s: %v", pair.SourceID, pair.TargetID, err))
				}
			}
		}
	}

	// Precompute source/target rest vertices for deformation transfer.
	restVerts := func(partID string) [][2]float64 {
		grid, ok := out.Meshes[partID]
		if !ok {
			return nil
		}
		b := boundsByID[partID]
		if b.Empty() {
			return nil
		}
		v, _ := extractMeshVertsTris(grid, b)
		return v
	}

	// Mirror deformations & channels across all parameters.
	if opts.MirrorDeforms || opts.MirrorChannels {
		for pi := range out.Parameters {
			param := &out.Parameters[pi]
			if opts.MirrorDeforms && len(param.Deformations) > 0 {
				defByPart := make(map[string]InochiDeformation, len(param.Deformations))
				for _, d := range param.Deformations {
					defByPart[d.PartID] = d
				}
				for _, pair := range pairs {
					srcDef, ok := defByPart[pair.SourceID]
					if !ok {
						continue
					}
					srcV := restVerts(pair.SourceID)
					dstV := restVerts(pair.TargetID)
					if len(srcV) == 0 || len(dstV) == 0 {
						continue
					}
					srcOff, ok := v0445OffsetsToDeforms(srcDef.Offsets, len(srcV))
					if !ok {
						continue
					}
					mirrored := rigmirror.MirrorDeformations(srcV, dstV, srcOff, true)
					v0440UpsertDeformation(param, pair.TargetID, v0440DeformsToOffsets(mirrored))
					report.DeformsMirrored++
				}
			}
			if opts.MirrorChannels && len(param.Channels) > 0 {
				chByPartProp := make(map[string]InochiChannel, len(param.Channels))
				for _, ch := range param.Channels {
					chByPartProp[ch.PartID+"\x00"+ch.Property] = ch
				}
				for _, pair := range pairs {
					for _, ch := range param.Channels {
						if ch.PartID != pair.SourceID {
							continue
						}
						mirVals := rigmirror.MirrorChannelValues(ch.Property, ch.Values)
						mirCh := InochiChannel{
							PartID:          pair.TargetID,
							Property:        ch.Property,
							Values:          mirVals,
							InterpolateMode: ch.InterpolateMode,
						}
						upsertV0435Channel(param, mirCh)
						chByPartProp[mirCh.PartID+"\x00"+mirCh.Property] = mirCh
						report.ChannelsMirrored++
					}
				}
			}
		}
	}

	// Mirror pendulums whose driver parameter targets a source part.
	if opts.MirrorPendulums && len(out.Pendulums) > 0 {
		pairBySrc := make(map[string]rigmirror.MirrorPair, len(pairs))
		for _, p := range pairs {
			pairBySrc[p.SourceID] = p
		}
		paramByKey := make(map[string]InochiParameter, len(out.Parameters))
		for _, p := range out.Parameters {
			if p.ID != "" {
				paramByKey[p.ID] = p
			}
			paramByKey[p.Name] = p
		}
		existingPendIDs := make(map[string]bool, len(out.Pendulums))
		existingPendParams := make(map[string]bool, len(out.Pendulums))
		for _, p := range out.Pendulums {
			existingPendIDs[p.ID] = true
			existingPendParams[p.Parameter] = true
		}

		origLen := len(out.Pendulums)
		for i := 0; i < origLen; i++ {
			srcPend := out.Pendulums[i]
			driver, ok := paramByKey[srcPend.Parameter]
			if !ok {
				continue
			}
			var matchedPair *rigmirror.MirrorPair
			for _, ch := range driver.Channels {
				if mp, found := pairBySrc[ch.PartID]; found {
					c := mp
					matchedPair = &c
					break
				}
			}
			if matchedPair == nil {
				for _, d := range driver.Deformations {
					if mp, found := pairBySrc[d.PartID]; found {
						c := mp
						matchedPair = &c
						break
					}
				}
			}
			if matchedPair == nil {
				continue
			}

			mirParamID := v0435SanitizeID(driver.Name + "_mir_" + matchedPair.TargetID)
			if existingPendParams[mirParamID] {
				continue
			}
			mirParam := InochiParameter{
				ID:              mirParamID,
				Name:            driver.Name + "_mir_" + matchedPair.TargetName,
				Keys:            append([]float32(nil), driver.Keys...),
				KeysY:           append([]float32(nil), driver.KeysY...),
				InterpolateMode: driver.InterpolateMode,
			}
			if driver.Default != nil {
				d := *driver.Default
				mirParam.Default = &d
			}
			if driver.DefaultY != nil {
				d := *driver.DefaultY
				mirParam.DefaultY = &d
			}
			for _, ch := range driver.Channels {
				targetID := ch.PartID
				if mp, ok := pairBySrc[ch.PartID]; ok {
					targetID = mp.TargetID
				}
				upsertV0435Channel(&mirParam, InochiChannel{
					PartID:          targetID,
					Property:        ch.Property,
					Values:          rigmirror.MirrorChannelValues(ch.Property, ch.Values),
					InterpolateMode: ch.InterpolateMode,
				})
			}
			if len(mirParam.Channels) == 0 && len(mirParam.Deformations) == 0 {
				continue
			}
			upsertV0440Parameter(out, mirParam)

			mirAnchor := append([]float32(nil), srcPend.Anchor...)
			if len(mirAnchor) == 2 {
				mp := rigmirror.MirrorPivot([2]float32{mirAnchor[0], mirAnchor[1]}, float64(rev.Width))
				mirAnchor[0], mirAnchor[1] = mp[0], mp[1]
			}
			mirID := srcPend.ID + "_mir"
			for idx := 2; existingPendIDs[mirID]; idx++ {
				mirID = fmt.Sprintf("%s_mir_%d", srcPend.ID, idx)
			}
			existingPendIDs[mirID] = true
			existingPendParams[mirParamID] = true

			var mirOutScale *[2]float64
			if srcPend.OutputScale != nil {
				s := *srcPend.OutputScale
				mirOutScale = &s
			}
			out.Pendulums = append(out.Pendulums, InochiPendulum{
				ID:            mirID,
				Name:          srcPend.Name + "_mir",
				Parent:        srcPend.Parent,
				Parameter:     mirParamID,
				Anchor:        mirAnchor,
				Length:        srcPend.Length,
				Damping:       srcPend.Damping,
				Gain:          srcPend.Gain,
				Model:         srcPend.Model,
				MapMode:       srcPend.MapMode,
				Gravity:       srcPend.Gravity,
				Frequency:     rigmirror.MirrorPendulumFrequency(srcPend.Frequency, detune, dir),
				LengthDamping: srcPend.LengthDamping,
				OutputScale:   mirOutScale,
			})
			report.PendulumsMirrored++
		}
	}

	refreshed, err := refreshV0435Rest(ctx, rev, out, layout, &pass)
	if err != nil {
		return out, report, nil
	}
	return refreshed, report, nil
}

// ============================================================================
// 3. Occluded-Region Part Inpainting
// ============================================================================

// PartInpaintRigOptions configures InpaintPartOnRevision.
type PartInpaintRigOptions struct {
	PartID         string              `json:"part_id"`
	OccluderPartID string              `json:"occluder_part_id,omitempty"`
	Inpaint        partinpaint.Options `json:"inpaint,omitempty"`
}

// InpaintPartOnRevision renders the base part (and optional occluder part)
// aligned onto a shared union canvas and calls partinpaint.InpaintOccluded.
func InpaintPartOnRevision(ctx context.Context, rev Revision, opts PartInpaintRigOptions) (*partinpaint.InpaintResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := rev.checkDrawingIndex(); err != nil {
		return nil, fmt.Errorf("E_STALE: %w", err)
	}
	baseTarget := strings.TrimSpace(opts.PartID)
	if baseTarget == "" {
		return nil, motionError("", "part inpainting requires part_id")
	}
	layout, err := rev.resolveMotion()
	if err != nil {
		return nil, err
	}

	findDrawing := func(target string) *motionDrawing {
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

	baseDraw := findDrawing(baseTarget)
	if baseDraw == nil {
		return nil, motionError(baseTarget, "enabled part not found for inpainting")
	}

	pass := rasterPass{scale: 1}
	baseCrop, baseImg, err := renderV0435PartCrop(ctx, rev, *baseDraw, nil, &pass)
	if err != nil {
		return nil, err
	}
	if baseCrop.Empty() || baseImg == nil {
		return nil, motionError(baseDraw.part.ID, "cannot inpaint empty base part texture")
	}

	inOpts := opts.Inpaint
	if inOpts.ExpandPx == 0 && inOpts.AlphaThreshold == 0 && !inOpts.ExcludeDarkLineart && inOpts.DarkLumaMax == 0 && inOpts.DiffusionIters == 0 && inOpts.FeatherPx == 0 {
		inOpts = partinpaint.DefaultOptions()
	}

	var occCrop image.Rectangle
	var occImg *image.NRGBA
	occTarget := strings.TrimSpace(opts.OccluderPartID)
	if occTarget != "" {
		occDraw := findDrawing(occTarget)
		if occDraw == nil {
			return nil, motionError(occTarget, "enabled occluder part not found for inpainting")
		}
		occCrop, occImg, err = renderV0435PartCrop(ctx, rev, *occDraw, nil, &pass)
		if err != nil {
			return nil, err
		}
	}

	// Align base (and optional occluder) onto a shared union canvas expanded by ExpandPx.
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

	return partinpaint.InpaintOccluded(alignedBase, alignedOcc, inOpts)
}

// ============================================================================
// 4. Tiered Auto-Rig Pipeline ("standard" / "s" / "s_plus")
// ============================================================================

// TieredAutoRigOptions configures AutoRigTiered.
type TieredAutoRigOptions struct {
	Tier    string             `json:"tier,omitempty"` // "standard", "s", "s_plus"
	AutoRig autorig.RigOptions `json:"auto_rig,omitempty"`
}

// TieredAutoRigReport summarizes which pipeline stages ran or were skipped.
type TieredAutoRigReport struct {
	Tier           string   `json:"tier"`
	StepsRun       []string `json:"steps_run"`
	StepsSkipped   []string `json:"steps_skipped,omitempty"`
	ParameterCount int      `json:"parameter_count"`
	PendulumCount  int      `json:"pendulum_count"`
}

// AutoRigTiered runs AutoRigRevision and then sequentially applies commercial
// upgrades appropriate for opts.Tier ("standard", "s", or "s_plus"), gracefully
// skipping any upgrade whose target part subset is missing so partial characters
// always produce a valid bound InochiRig.
func AutoRigTiered(ctx context.Context, rev Revision, opts TieredAutoRigOptions) (*InochiRig, *TieredAutoRigReport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	tier := strings.ToLower(strings.TrimSpace(opts.Tier))
	if tier == "" {
		tier = "standard"
	}
	if tier != "standard" && tier != "s" && tier != "s_plus" {
		return nil, nil, fmt.Errorf("E_SCHEMA: unsupported auto-rig tier %q (expected standard, s, or s_plus)", opts.Tier)
	}

	revCopy := rev
	out, _, err := AutoRigRevision(&revCopy, opts.AutoRig)
	if err != nil {
		return nil, nil, err
	}
	report := &TieredAutoRigReport{
		Tier:     tier,
		StepsRun: []string{"autorig"},
	}

	runStep := func(name string, fn func() (*InochiRig, error)) {
		next, err := fn()
		if err != nil || next == nil {
			report.StepsSkipped = append(report.StepsSkipped, name)
			return
		}
		out = next
		report.StepsRun = append(report.StepsRun, name)
	}

	if tier == "s" || tier == "s_plus" {
		runStep("head-turn", func() (*InochiRig, error) {
			next, _, err := SynthesizeHeadTurnRig(ctx, &revCopy, out, HeadTurnRigOptions{})
			return next, err
		})
		runStep("ribbon-mesh", func() (*InochiRig, error) {
			next, _, err := GenerateRibbonMeshForRig(ctx, revCopy, out, RibbonMeshRigOptions{})
			return next, err
		})
		runStep("physics-preset", func() (*InochiRig, error) {
			next, _, err := ApplyPhysicsPresetToRig(ctx, revCopy, out, PhysicsPresetRigOptions{})
			return next, err
		})
		runStep("cast-shadow", func() (*InochiRig, error) {
			_, rules, err := PreviewCastShadows(ctx, &revCopy, out, nil, [2]float64{0, 0})
			if err != nil || len(rules) == 0 {
				return nil, fmt.Errorf("no cast shadow rules applied")
			}
			return out, nil
		})
		runStep("fold-shading", func() (*InochiRig, error) {
			next, _, err := CompileFoldShadingIntoRig(ctx, revCopy, out, FoldShadingRigOptions{})
			return next, err
		})
	}

	if tier == "s_plus" {
		runStep("vbridger-mouth", func() (*InochiRig, error) {
			next, _, err := CompileVBridgerMouthForRevision(ctx, revCopy, out, VBridgerMouthOptions{})
			return next, err
		})
		runStep("jelly-eye", func() (*InochiRig, error) {
			next, _, err := CompileJellyEyeForRevision(ctx, revCopy, out, JellyEyeOptions{})
			return next, err
		})
		runStep("hand-rig", func() (*InochiRig, error) {
			next, _, err := BuildHandRigForRevision(ctx, revCopy, out, HandRigOptions{})
			return next, err
		})
	}

	report.ParameterCount = len(out.Parameters)
	report.PendulumCount = len(out.Pendulums)
	return out, report, nil
}

// ============================================================================
// 5. File Wrappers for Multi-Outfit .inp Merge & MaxRects Atlas Compaction
// ============================================================================

// MergeOutfitsINPFiles merges multiple named .inp byte streams into a single
// valid deduplicated .inp file via outfitpacker.MergeINPBytes.
func MergeOutfitsINPFiles(inputs []outfitpacker.NamedINP, outPath string, opts outfitpacker.Options) (*outfitpacker.PackReport, error) {
	if strings.TrimSpace(outPath) == "" {
		return nil, errors.New("E_SCHEMA: outPath is required")
	}
	if !opts.DeduplicateByHash && !opts.DeduplicateSharedRoles && !opts.BuildAnatomyHierarchy && opts.SwitchParamName == "" && opts.SharedRoles == nil {
		opts = outfitpacker.DefaultOptions()
	}
	merged, report, err := outfitpacker.MergeINPBytes(inputs, opts)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(outPath, merged, 0o644); err != nil {
		return nil, err
	}
	return report, nil
}

// CompactINPAtlasesFile reads inPath, packs eligible textures into shared PNG
// atlas pages via outfitpacker.CompactINPAtlasesMaxRects, and writes outPath.
func CompactINPAtlasesFile(inPath, outPath string, opts outfitpacker.AtlasOptions) (*outfitpacker.AtlasReport, error) {
	if strings.TrimSpace(inPath) == "" || strings.TrimSpace(outPath) == "" {
		return nil, errors.New("E_SCHEMA: inPath and outPath are required")
	}
	data, err := os.ReadFile(inPath)
	if err != nil {
		return nil, err
	}
	compacted, report, err := outfitpacker.CompactINPAtlasesMaxRects(data, opts)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(outPath, compacted, 0o644); err != nil {
		return nil, err
	}
	return report, nil
}

// ============================================================================
// Internal Helpers
// ============================================================================

func v0445OffsetsToDeforms(offsets [][][]float32, expectVerts int) ([][][2]float32, bool) {
	out := make([][][2]float32, len(offsets))
	for ki, frame := range offsets {
		if len(frame) != expectVerts {
			return nil, false
		}
		row := make([][2]float32, expectVerts)
		for vi, xy := range frame {
			if len(xy) != 2 {
				return nil, false
			}
			row[vi] = [2]float32{xy[0], xy[1]}
		}
		out[ki] = row
	}
	return out, true
}
