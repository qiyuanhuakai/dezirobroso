package pilot

import (
	"context"
	"fmt"
	"image"
	"math"
	"os"
	"sort"
	"strings"

	"dezirobroso/internal/handrig"
	"dezirobroso/internal/jellyeye"
	"dezirobroso/internal/jointcap"
	"dezirobroso/internal/outfitpacker"
	"dezirobroso/internal/skeleton"
	"dezirobroso/internal/tieraudit"
	"dezirobroso/internal/vbridgermouth"
)

// ============================================================================
// 1. Hand Rig Builder (5-Finger FK + HandSocket + Gestures)
// ============================================================================

// HandRigOptions configures BuildHandRigForRevision.
type HandRigOptions struct {
	Side string          `json:"side,omitempty"` // "left", "right", "both" (default "both")
	Hand handrig.Options `json:"hand,omitempty"`
}

// BuildHandRigForRevision classifies hand/finger/prop parts across all enabled
// motion parts (including alternate/gesture variants), compiles handrig plans
// for the requested side(s), merges generated bones into out.Skeleton with
// collision-safe renaming, idempotently writes HandSocket/curl/gesture
// parameters using stock Inochi2D bindings, and refreshes rest_v1.
func BuildHandRigForRevision(ctx context.Context, rev Revision, rig *InochiRig, opts HandRigOptions) (*InochiRig, []*handrig.HandRigPlan, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := rev.checkDrawingIndex(); err != nil {
		return nil, nil, fmt.Errorf("E_STALE: %w", err)
	}
	layout, err := rev.resolveMotion()
	if err != nil {
		return nil, nil, err
	}
	if len(layout.drawings) == 0 {
		return nil, nil, motionError("", "hand rig building needs enabled motion parts")
	}

	out, err := cloneOrInitInochiRig(rig)
	if err != nil {
		return nil, nil, err
	}

	sides, err := parseV0440HandSides(opts.Side)
	if err != nil {
		return nil, nil, err
	}

	pass := rasterPass{scale: 1}
	partInputs := make([]handrig.PartInput, 0, len(layout.drawings))
	boundsByID := make(map[string]image.Rectangle, len(layout.drawings))
	for _, d := range layout.drawings {
		bounds, pivot := v0440PartBoundsAndPivot(ctx, rev, d, out, &pass)
		boundsByID[d.part.ID] = bounds
		partInputs = append(partInputs, handrig.PartInput{
			PartID: d.part.ID,
			Name:   d.part.Name,
			Bounds: [4]float64{float64(bounds.Min.X), float64(bounds.Min.Y), float64(bounds.Max.X), float64(bounds.Max.Y)},
			Pivot:  pivot,
		})
	}

	baseOpts := normalizeV0440HandOpts(opts.Hand)
	plans := make([]*handrig.HandRigPlan, 0, len(sides))
	for _, side := range sides {
		sOpts := baseOpts
		sOpts.Side = side
		plan, err := handrig.BuildHandRigPlan(partInputs, sOpts)
		if err != nil {
			if len(sides) == 1 {
				return nil, nil, fmt.Errorf("E_INOCHI_RIG: hand rig (%s): %w", side, err)
			}
			continue
		}
		if len(plan.DetectedParts) == 0 {
			continue
		}
		plans = append(plans, plan)
	}
	if len(plans) == 0 {
		return nil, nil, motionError("", "no recognizable hand parts found for requested side(s)")
	}

	existingBones := make(map[string]bool)
	if out.Skeleton != nil {
		for _, b := range out.Skeleton.Bones {
			existingBones[b.Name] = true
		}
	}

	for _, plan := range plans {
		// Merge bones into out.Skeleton with deterministic suffixing on collision.
		remap := make(map[string]string, len(plan.Bones))
		if len(plan.Bones) > 0 {
			if out.Skeleton == nil {
				out.Skeleton = &skeleton.Skeleton{}
			}
			suffix := "_R"
			if plan.Side == handrig.SideLeft {
				suffix = "_L"
			}
			toAdd := make([]skeleton.Bone, 0, len(plan.Bones))
			for _, b := range plan.Bones {
				newName := b.Name
				if existingBones[newName] {
					candidate := newName + suffix
					for idx := 2; existingBones[candidate]; idx++ {
						candidate = fmt.Sprintf("%s%s_%d", newName, suffix, idx)
					}
					newName = candidate
				}
				remap[b.Name] = newName
				existingBones[newName] = true
				b.Name = newName
				if b.Parent != "" {
					if mp, ok := remap[b.Parent]; ok {
						b.Parent = mp
					}
				}
				if b.ScaleX == 0 {
					b.ScaleX = 1
				}
				if b.ScaleY == 0 {
					b.ScaleY = 1
				}
				toAdd = append(toAdd, b)
			}
			out.Skeleton.Bones = append(out.Skeleton.Bones, toAdd...)
		}

		// Attach smooth finger skin weights for target finger parts with rest meshes.
		roleByPartID := make(map[string]string, len(plan.DetectedParts))
		for role, partID := range plan.DetectedParts {
			if partID == "" {
				continue
			}
			roleByPartID[partID] = role
			if len(plan.Bones) == 0 || out.Skeleton == nil {
				continue
			}
			verts, _, ok := v0440PartRestVertsAndBounds(out, partID, boundsByID)
			if !ok {
				continue
			}
			skin := handrig.BuildFingerSkinWeights(verts, plan.Bones, role)
			if skin == nil || len(skin.Vertices) == 0 {
				continue
			}
			// Remap bone names if renamed due to collision across hands.
			for vi := range skin.Vertices {
				for wi := range skin.Vertices[vi].Weights {
					bn := skin.Vertices[vi].Weights[wi].Bone
					if mapped, exists := remap[bn]; exists {
						skin.Vertices[vi].Weights[wi].Bone = mapped
					}
				}
			}
			if out.Skeleton.Skin == nil {
				out.Skeleton.Skin = make(map[string]skeleton.PartSkin)
			}
			out.Skeleton.Skin[partID] = *skin
		}

		// Merge parameters idempotently (skip empty-channel or <2-key parameters which BindInochiRig rejects).
		for _, ps := range plan.Parameters {
			param := v0440ConvertHandParam(ps)
			if len(param.Channels) == 0 || len(param.Keys) < 2 {
				continue
			}
			// Synthesize curved finger-curl mesh deformations for target finger parts with rest meshes.
			if strings.Contains(strings.ToLower(param.Name), "curl") {
				seen := make(map[string]bool)
				for _, ch := range param.Channels {
					if seen[ch.PartID] {
						continue
					}
					seen[ch.PartID] = true
					if _, isDetected := roleByPartID[ch.PartID]; !isDetected {
						continue
					}
					verts, b4, ok := v0440PartRestVertsAndBounds(out, ch.PartID, boundsByID)
					if !ok {
						continue
					}
					defs := handrig.SynthesizeFingerCurlDeforms(verts, b4, baseOpts.MaxCurlDeg, param.Keys)
					if len(defs) == len(param.Keys) {
						v0440UpsertDeformation(&param, ch.PartID, v0440DeformsToOffsets(defs))
					}
				}
			}
			upsertV0440Parameter(out, param)
		}
	}

	if out.Skeleton != nil && len(out.Skeleton.Bones) > 0 {
		if err := out.Skeleton.Validate(); err != nil {
			return nil, nil, fmt.Errorf("E_INOCHI_RIG: merged hand skeleton invalid: %w", err)
		}
	}

	refreshed, err := refreshV0435Rest(ctx, rev, out, layout, &pass)
	if err != nil {
		return nil, nil, err
	}
	return refreshed, plans, nil
}

// ============================================================================
// 2. VBridger Mouth Compiler
// ============================================================================

// VBridgerMouthOptions configures CompileVBridgerMouthForRevision.
type VBridgerMouthOptions struct {
	Mouth vbridgermouth.Options `json:"mouth,omitempty"`
}

// CompileVBridgerMouthForRevision classifies enabled mouth parts, compiles a
// VBridger mouth plan, safely merges clipping masks and Multiply shadow styles,
// idempotently adds 2D MouthForm×MouthOpen + 1D VBridger axes with compatible
// tracking bindings, and refreshes rest_v1.
func CompileVBridgerMouthForRevision(ctx context.Context, rev Revision, rig *InochiRig, opts VBridgerMouthOptions) (*InochiRig, *vbridgermouth.MouthPlan, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := rev.checkDrawingIndex(); err != nil {
		return nil, nil, fmt.Errorf("E_STALE: %w", err)
	}
	layout, err := rev.resolveMotion()
	if err != nil {
		return nil, nil, err
	}
	if len(layout.drawings) == 0 {
		return nil, nil, motionError("", "VBridger mouth compilation needs enabled motion parts")
	}

	out, err := cloneOrInitInochiRig(rig)
	if err != nil {
		return nil, nil, err
	}

	pass := rasterPass{scale: 1}
	partInputs := make([]vbridgermouth.PartInput, 0, len(layout.drawings))
	mouthBoundsByID := make(map[string]image.Rectangle, len(layout.drawings))
	for _, d := range layout.drawings {
		bounds, pivot := v0440PartBoundsAndPivot(ctx, rev, d, out, &pass)
		mouthBoundsByID[d.part.ID] = bounds
		partInputs = append(partInputs, vbridgermouth.PartInput{
			PartID: d.part.ID,
			Name:   d.part.Name,
			Bounds: [4]float64{float64(bounds.Min.X), float64(bounds.Min.Y), float64(bounds.Max.X), float64(bounds.Max.Y)},
			Pivot:  pivot,
		})
	}

	mOpts := opts.Mouth
	if mOpts.GridCols == 0 && mOpts.GridRows == 0 && mOpts.MaxOpenPx == 0 && mOpts.MaxWidePx == 0 && mOpts.MaxTongueOutPx == 0 && mOpts.ShadowMaxOpacity == 0 {
		mOpts = vbridgermouth.DefaultOptions()
	}
	plan, err := vbridgermouth.CompileVBridgerMouth(partInputs, mOpts)
	if err != nil {
		return nil, nil, fmt.Errorf("E_INOCHI_RIG: vbridger mouth: %w", err)
	}

	partsByID := make(map[string]MotionPart, len(layout.drawings))
	for _, d := range layout.drawings {
		partsByID[d.part.ID] = d.part
	}

	// Safely merge masks obeying checkMasks independence rules.
	for _, ms := range plan.Masks {
		addV0440MaskSafely(out, partsByID, ms.PartID, ms.SourcePartID, ms.Mode)
	}

	// Merge Multiply shadow styles without duplicating part_style entries.
	for _, st := range plan.Styles {
		op := st.BaseOpacity
		var tint *[3]float64
		if st.Tint != nil {
			t := *st.Tint
			tint = &t
		}
		upsertV0440PartStyle(out, InochiPartStyle{
			PartID:    st.PartID,
			BlendMode: st.BlendMode,
			Opacity:   &op,
			Tint:      tint,
		})
	}

	// Merge mouth parameters idempotently (skip empty-channel parameters).
	// For the 2D Mouth grid parameter, populate real curved X-major lip-arc
	// deformations for target mouth parts that have rest meshes.
	for _, mp := range plan.Parameters {
		param := v0440ConvertMouthParam(mp)
		if len(param.Channels) == 0 {
			continue
		}
		if mp.IsVec2 && len(param.Keys) > 0 && len(param.KeysY) > 0 {
			expectedKeys := len(param.Keys) * len(param.KeysY)
			for role, partID := range plan.DetectedRoles {
				if partID == "" {
					continue
				}
				verts, b4, ok := v0440PartRestVertsAndBounds(out, partID, mouthBoundsByID)
				if !ok {
					continue
				}
				defs := vbridgermouth.SynthesizeLipArcDeforms(role, verts, b4, mOpts)
				if len(defs) == expectedKeys {
					v0440UpsertDeformation(&param, partID, v0440DeformsToOffsets(defs))
				}
			}
		}
		upsertV0440Parameter(out, param)
	}

	refreshed, err := refreshV0435Rest(ctx, rev, out, layout, &pass)
	if err != nil {
		return nil, nil, err
	}
	return refreshed, plan, nil
}

// ============================================================================
// 3. Jelly-Eye Compiler
// ============================================================================

// JellyEyeOptions configures CompileJellyEyeForRevision.
type JellyEyeOptions struct {
	Eye            jellyeye.Options `json:"eye,omitempty"`
	PendulumParent string           `json:"pendulum_parent,omitempty"` // default "root"
}

// CompileJellyEyeForRevision classifies enabled eye layers, compiles a
// commercial jelly-eye plan, safely attaches sclera clipping masks and
// Multiply/Screen/AddGlow styles, wires wave-blink/parallax/emotion parameters,
// creates matching driver parameters and SpringPendulum XY physics nodes for
// asynchronous highlight jelly motion, and refreshes rest_v1.
func CompileJellyEyeForRevision(ctx context.Context, rev Revision, rig *InochiRig, opts JellyEyeOptions) (*InochiRig, *jellyeye.JellyEyePlan, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := rev.checkDrawingIndex(); err != nil {
		return nil, nil, fmt.Errorf("E_STALE: %w", err)
	}
	layout, err := rev.resolveMotion()
	if err != nil {
		return nil, nil, err
	}
	if len(layout.drawings) == 0 {
		return nil, nil, motionError("", "jelly-eye compilation needs enabled motion parts")
	}

	out, err := cloneOrInitInochiRig(rig)
	if err != nil {
		return nil, nil, err
	}

	pass := rasterPass{scale: 1}
	partInputs := make([]jellyeye.PartInput, 0, len(layout.drawings))
	eyeBoundsByID := make(map[string]image.Rectangle, len(layout.drawings))
	for _, d := range layout.drawings {
		bounds, pivot := v0440PartBoundsAndPivot(ctx, rev, d, out, &pass)
		eyeBoundsByID[d.part.ID] = bounds
		partInputs = append(partInputs, jellyeye.PartInput{
			PartID: d.part.ID,
			Name:   d.part.Name,
			Bounds: [4]float64{float64(bounds.Min.X), float64(bounds.Min.Y), float64(bounds.Max.X), float64(bounds.Max.Y)},
			Pivot:  pivot,
		})
	}

	eOpts := opts.Eye
	if eOpts.JellyFrequency == 0 && eOpts.JellyDamping == 0 && eOpts.IrisParallaxPx == 0 && eOpts.BlinkCloseScaleY == 0 {
		eOpts = jellyeye.DefaultOptions()
	}
	plan, err := jellyeye.CompileJellyEye(partInputs, eOpts)
	if err != nil {
		return nil, nil, fmt.Errorf("E_INOCHI_RIG: jelly eye: %w", err)
	}

	partsByID := make(map[string]MotionPart, len(layout.drawings))
	for _, d := range layout.drawings {
		partsByID[d.part.ID] = d.part
	}

	for _, ms := range plan.Masks {
		addV0440MaskSafely(out, partsByID, ms.PartID, ms.SourcePartID, ms.Mode)
	}

	for _, st := range plan.Styles {
		op := st.BaseOpacity
		upsertV0440PartStyle(out, InochiPartStyle{
			PartID:    st.PartID,
			BlendMode: st.BlendMode,
			Opacity:   &op,
		})
	}

	// Map lash/crease/aegyo-sal part IDs to their semantic eye role for curved wave-blink deforms.
	waveLashRoles := make(map[string]jellyeye.EyeRole)
	for _, sp := range plan.Sides {
		if sp == nil {
			continue
		}
		for role, partID := range sp.DetectedRoles {
			if partID == "" {
				continue
			}
			switch role {
			case jellyeye.RoleLashUpper,
				jellyeye.RoleLashUpperInner,
				jellyeye.RoleLashUpperMid,
				jellyeye.RoleLashUpperOuter,
				jellyeye.RoleLashLower,
				jellyeye.RoleEyelidCrease,
				jellyeye.RoleAegyoSal:
				waveLashRoles[partID] = role
			}
		}
	}

	for _, ep := range plan.Parameters {
		param := v0440ConvertEyeParam(ep)
		if len(param.Channels) == 0 {
			continue
		}
		if strings.Contains(strings.ToLower(param.Name), "blink") && len(param.Keys) > 0 {
			seen := make(map[string]bool)
			for _, ch := range param.Channels {
				if seen[ch.PartID] {
					continue
				}
				seen[ch.PartID] = true
				role, isWave := waveLashRoles[ch.PartID]
				if !isWave {
					continue
				}
				verts, b4, ok := v0440PartRestVertsAndBounds(out, ch.PartID, eyeBoundsByID)
				if !ok {
					continue
				}
				defs := jellyeye.SynthesizeWaveLashDeforms(role, verts, b4, param.Keys, eOpts)
				if len(defs) == len(param.Keys) {
					v0440UpsertDeformation(&param, ch.PartID, v0440DeformsToOffsets(defs))
				}
			}
		}
		upsertV0440Parameter(out, param)
	}

	// Resolve valid parent ID for physics nodes (existing group or "root").
	parentID := strings.TrimSpace(opts.PendulumParent)
	if parentID == "" || !v0440HasGroup(out, parentID) {
		parentID = "root"
	}

	// Track which parameter keys are already bound to existing pendulums.
	usedPendParams := make(map[string]bool)
	for _, p := range out.Pendulums {
		usedPendParams[p.Parameter] = true
	}

	// Idempotently replace pendulums with matching IDs.
	newPendIDs := make(map[string]bool, len(plan.Pendulums))
	for _, sp := range plan.Pendulums {
		newPendIDs[sp.ID] = true
	}
	filteredPends := make([]InochiPendulum, 0, len(out.Pendulums))
	for _, p := range out.Pendulums {
		if !newPendIDs[p.ID] {
			filteredPends = append(filteredPends, p)
		} else {
			delete(usedPendParams, p.Parameter)
		}
	}
	out.Pendulums = filteredPends

	for _, sp := range plan.Pendulums {
		paramKey := sp.ParameterName
		if paramKey == "" {
			paramKey = "EyeJelly_" + sp.ID
		}
		if usedPendParams[paramKey] {
			continue
		}
		// Ensure a matching 2D unused driver parameter exists for SpringPendulum XY.
		// Bind subtle translate_x/translate_y channels to the target highlight/glow part
		// so BindInochiRig sees active channels and the pendulum visibly wobbles it.
		var targetPartID string
		if sidePlan := plan.Sides[sp.Side]; sidePlan != nil {
			targetPartID = sidePlan.DetectedRoles[sp.Role]
		}
		if targetPartID == "" {
			continue
		}
		def0 := float32(0)
		ampX := float32(sp.OutputScale[0])
		ampY := float32(sp.OutputScale[1])
		if ampX == 0 {
			ampX = 2.0
		}
		if ampY == 0 {
			ampY = 2.0
		}
		// X-major order (Y varies fastest) for keysX=[-1,0,1], keysY=[-1,0,1].
		txVals := []float32{
			-ampX, -ampX, -ampX,
			0, 0, 0,
			ampX, ampX, ampX,
		}
		tyVals := []float32{
			-ampY, 0, ampY,
			-ampY, 0, ampY,
			-ampY, 0, ampY,
		}
		driverParam := InochiParameter{
			ID:       v0435SanitizeID(paramKey),
			Name:     paramKey,
			Keys:     []float32{-1, 0, 1},
			KeysY:    []float32{-1, 0, 1},
			Default:  &def0,
			DefaultY: &def0,
			Channels: []InochiChannel{
				{
					PartID:          targetPartID,
					Property:        "translate_x",
					Values:          txVals,
					InterpolateMode: "Linear",
				},
				{
					PartID:          targetPartID,
					Property:        "translate_y",
					Values:          tyVals,
					InterpolateMode: "Linear",
				},
			},
		}
		upsertV0440Parameter(out, driverParam)

		anchorX := clampFloat64(sp.Anchor[0], 0, float64(rev.Width))
		anchorY := clampFloat64(sp.Anchor[1], 0, float64(rev.Height))
		length := float32(clampFloat64(sp.LengthPx, 1, MaxCanvasDimension))
		damping := float32(clampFloat64(sp.AngleDamping, 0, 1))
		lenDamp := clampFloat64(sp.LengthDamping, 0, 1)
		freq := clampFloat64(sp.Frequency, 0.1, 100)
		grav := clampFloat64(sp.Gravity, -100, 100)
		outScale := sp.OutputScale

		out.Pendulums = append(out.Pendulums, InochiPendulum{
			ID:            sp.ID,
			Name:          sp.Name,
			Parent:        parentID,
			Parameter:     driverParam.ID,
			Anchor:        []float32{float32(anchorX), float32(anchorY)},
			Length:        length,
			Damping:       damping,
			Gain:          float32(sp.Gain),
			Model:         sp.ModelType,
			MapMode:       sp.MapMode,
			Gravity:       grav,
			Frequency:     freq,
			LengthDamping: lenDamp,
			OutputScale:   &outScale,
		})
		usedPendParams[driverParam.ID] = true
	}

	refreshed, err := refreshV0435Rest(ctx, rev, out, layout, &pass)
	if err != nil {
		return nil, nil, err
	}
	return refreshed, plan, nil
}

// ============================================================================
// 4. Concentric Capsule Joint Splitter
// ============================================================================

// JointCapRigOptions configures SplitJointCapsuleOnRevision.
type JointCapRigOptions struct {
	PartID  string           `json:"part_id"`
	Capsule jointcap.Options `json:"capsule,omitempty"`
}

// SplitJointCapsuleOnRevision resolves opts.PartID (by ID or name among enabled
// motion parts), renders its cropped NRGBA texture, and splits it into
// overlapping proximal/distal capsule halves via jointcap.SplitJointCapsule.
func SplitJointCapsuleOnRevision(ctx context.Context, rev Revision, opts JointCapRigOptions) (*jointcap.SplitResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := rev.checkDrawingIndex(); err != nil {
		return nil, fmt.Errorf("E_STALE: %w", err)
	}
	target := strings.TrimSpace(opts.PartID)
	if target == "" {
		return nil, motionError("", "joint capsule split requires part_id")
	}
	layout, err := rev.resolveMotion()
	if err != nil {
		return nil, err
	}

	var matched *motionDrawing
	for i := range layout.drawings {
		d := &layout.drawings[i]
		if d.part.ID == target {
			matched = d
			break
		}
	}
	if matched == nil {
		for i := range layout.drawings {
			d := &layout.drawings[i]
			if strings.EqualFold(d.part.Name, target) {
				matched = d
				break
			}
		}
	}
	if matched == nil {
		return nil, motionError(target, "enabled part not found for joint capsule split")
	}

	pass := rasterPass{scale: 1}
	crop, cropImg, err := renderV0435PartCrop(ctx, rev, *matched, nil, &pass)
	if err != nil {
		return nil, err
	}
	if crop.Empty() || cropImg == nil {
		return nil, motionError(matched.part.ID, "cannot split empty part texture")
	}

	capOpts := opts.Capsule
	if capOpts.Kind == "" && capOpts.OverlapRatio == 0 && capOpts.FeatherPx == 0 && capOpts.BleedMarginPx == 0 && !capOpts.GenerateCrease && capOpts.CreaseOpacity == 0 {
		capOpts = jointcap.DefaultOptions()
	}
	res, err := jointcap.SplitJointCapsule(cropImg, capOpts)
	if err != nil {
		return nil, fmt.Errorf("E_INOCHI_RIG: joint capsule split for %q: %w", matched.part.ID, err)
	}
	return res, nil
}

// ============================================================================
// 5. Multi-Outfit Deduplicator & Packer
// ============================================================================

// OutfitRevisionInput pairs an outfit name/label with its Revision.
type OutfitRevisionInput struct {
	Name     string   `json:"name"`
	Label    string   `json:"label,omitempty"`
	Revision Revision `json:"-"`
}

// OutfitPackOptions configures PackOutfitsForRevisions.
type OutfitPackOptions struct {
	Pack outfitpacker.Options `json:"pack,omitempty"`
}

// PackOutfitsForRevisions renders each outfit's enabled parts, computes
// deterministic SHA-256 digests with outfitpacker.HashImageNRGBA, and runs
// outfitpacker.AnalyzeAndPackOutfits.
func PackOutfitsForRevisions(ctx context.Context, outfits []OutfitRevisionInput, opts OutfitPackOptions) (*outfitpacker.PackReport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if len(outfits) == 0 {
		return nil, motionError("", "outfit packing requires at least one outfit revision")
	}

	inputs := make([]outfitpacker.OutfitInput, 0, len(outfits))
	for idx, o := range outfits {
		if err := o.Revision.checkDrawingIndex(); err != nil {
			return nil, fmt.Errorf("E_STALE: outfit %q: %w", o.Name, err)
		}
		layout, err := o.Revision.resolveMotion()
		if err != nil {
			return nil, err
		}
		name := strings.TrimSpace(o.Name)
		if name == "" {
			name = fmt.Sprintf("Outfit%d", idx)
		}
		label := strings.TrimSpace(o.Label)
		if label == "" {
			label = name
		}
		pass := rasterPass{scale: 1}
		parts := make([]outfitpacker.OutfitPart, 0, len(layout.drawings))
		for _, d := range layout.drawings {
			crop, cropImg, err := renderV0435PartCrop(ctx, o.Revision, d, nil, &pass)
			if err != nil {
				return nil, err
			}
			hash := ""
			byteLen := 0
			if !crop.Empty() && cropImg != nil {
				hash = outfitpacker.HashImageNRGBA(cropImg)
				byteLen = len(cropImg.Pix)
			}
			parts = append(parts, outfitpacker.OutfitPart{
				PartID:          d.part.ID,
				Name:            d.part.Name,
				OutfitName:      name,
				TextureSHA256:   hash,
				TextureBytesLen: byteLen,
				VertexCount:     4,
				TriangleCount:   2,
			})
		}
		inputs = append(inputs, outfitpacker.OutfitInput{
			Name:  name,
			Label: label,
			Parts: parts,
		})
	}

	pOpts := opts.Pack
	if !pOpts.DeduplicateByHash && !pOpts.DeduplicateSharedRoles && !pOpts.BuildAnatomyHierarchy && pOpts.SwitchParamName == "" && pOpts.SharedRoles == nil {
		pOpts = outfitpacker.DefaultOptions()
	}
	report, err := outfitpacker.AnalyzeAndPackOutfits(inputs, pOpts)
	if err != nil {
		return nil, fmt.Errorf("E_INOCHI_RIG: pack outfits: %w", err)
	}
	return report, nil
}

// PackOutfitsINP reads a combined .inp file and analyzes it via
// outfitpacker.AnalyzeCombinedINPBytes.
func PackOutfitsINP(inpPath string, opts outfitpacker.Options) (*outfitpacker.PackReport, error) {
	data, err := os.ReadFile(inpPath)
	if err != nil {
		return nil, err
	}
	if !opts.DeduplicateByHash && !opts.DeduplicateSharedRoles && !opts.BuildAnatomyHierarchy && opts.SwitchParamName == "" && opts.SharedRoles == nil {
		opts = outfitpacker.DefaultOptions()
	}
	return outfitpacker.AnalyzeCombinedINPBytes(data, opts)
}

// ============================================================================
// 6. Commercial Tier Maturity Auditor
// ============================================================================

// TierAuditOptions configures AuditCommercialTierOnRevision.
type TierAuditOptions struct {
	Title string `json:"title,omitempty"`
}

// AuditCommercialTierOnRevision builds a tieraudit.ModelSnapshot from an
// enabled Revision and optional InochiRig, then evaluates its B/A/S/S+ grade.
func AuditCommercialTierOnRevision(ctx context.Context, rev Revision, rig *InochiRig, opts TierAuditOptions) (*tieraudit.TierReport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := rev.checkDrawingIndex(); err != nil {
		return nil, fmt.Errorf("E_STALE: %w", err)
	}
	layout, err := rev.resolveMotion()
	if err != nil {
		return nil, err
	}

	title := strings.TrimSpace(opts.Title)
	if title == "" {
		title = strings.TrimSpace(rev.Brief.Title)
	}

	snap := tieraudit.ModelSnapshot{
		Title: title,
	}

	styleByPart := make(map[string]string)
	if rig != nil {
		for _, st := range rig.PartStyles {
			styleByPart[st.PartID] = st.BlendMode
		}
		for _, p := range rig.Parameters {
			snap.ParamNames = append(snap.ParamNames, p.Name)
			lower := strings.ToLower(p.Name)
			if strings.Contains(lower, "turnaround::yaw") || strings.Contains(lower, "turnaround_yaw") {
				snap.HasTurnaroundViews = true
			}
		}
		snap.PhysicsCount = len(rig.Pendulums)
		snap.AnimationCount = len(rig.Animations)
		snap.HasSkeleton = rig.Skeleton != nil && len(rig.Skeleton.Bones) > 0
		if len(rig.Groups) > 0 {
			for _, g := range rig.Groups {
				if g.Parent == "" || g.Parent == "root" {
					snap.RootDirectChildren++
				}
			}
		} else {
			snap.RootDirectChildren = len(layout.drawings)
		}
	} else {
		snap.RootDirectChildren = len(layout.drawings)
	}

	parentByPart := make(map[string]string)
	if rig != nil {
		for _, g := range rig.Groups {
			for _, pid := range g.Parts {
				parentByPart[pid] = g.Name
			}
		}
	}

	seenHashes := make(map[string]bool)
	pass := rasterPass{scale: 1}
	for _, d := range layout.drawings {
		verts, tris := 4, 2
		if rig != nil {
			if grid, ok := rig.Meshes[d.part.ID]; ok {
				if grid.Topology != nil && len(grid.Topology.XY) >= 6 {
					verts = len(grid.Topology.XY) / 2
					tris = len(grid.Topology.Indices) / 3
				} else if grid.Columns >= 2 && grid.Rows >= 2 {
					verts = grid.Columns * grid.Rows
					tris = 2 * (grid.Columns - 1) * (grid.Rows - 1)
				}
			}
		}

		texHash := ""
		texBytes := 0
		crop, cropImg, err := renderV0435PartCrop(ctx, rev, d, rig, &pass)
		if err == nil && !crop.Empty() && cropImg != nil {
			texHash = outfitpacker.HashImageNRGBA(cropImg)
			texBytes = len(cropImg.Pix)
			if seenHashes[texHash] {
				snap.DuplicateTextureCount++
			} else {
				seenHashes[texHash] = true
			}
			snap.TotalTextureBytes += texBytes
			snap.EstimatedVRAMMB += float64(texBytes) / (1024.0 * 1024.0)
		}

		maskCount := 0
		if rig != nil {
			maskCount = len(rig.Masks[d.part.ID])
		}
		snap.Parts = append(snap.Parts, tieraudit.PartSummary{
			ID:            d.part.ID,
			Name:          d.part.Name,
			ParentName:    parentByPart[d.part.ID],
			VertexCount:   verts,
			TriangleCount: tris,
			BlendMode:     styleByPart[d.part.ID],
			MaskCount:     maskCount,
			TextureSHA256: texHash,
		})
	}

	return tieraudit.EvaluateModel(snap)
}

// AuditCommercialTierINP reads an exported .inp file, parses its snapshot via
// tieraudit.SnapshotFromINPBytes, and evaluates its commercial maturity tier.
func AuditCommercialTierINP(inpPath string) (*tieraudit.TierReport, error) {
	data, err := os.ReadFile(inpPath)
	if err != nil {
		return nil, err
	}
	snap, err := tieraudit.SnapshotFromINPBytes(data)
	if err != nil {
		return nil, err
	}
	return tieraudit.EvaluateModel(snap)
}

// ============================================================================
// Internal Helpers
// ============================================================================

func parseV0440HandSides(s string) ([]handrig.Side, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "both":
		return []handrig.Side{handrig.SideLeft, handrig.SideRight}, nil
	case "left", "l":
		return []handrig.Side{handrig.SideLeft}, nil
	case "right", "r":
		return []handrig.Side{handrig.SideRight}, nil
	default:
		return nil, fmt.Errorf("E_INOCHI_RIG: unknown hand side %q (expected left, right, or both)", s)
	}
}

func normalizeV0440HandOpts(opts handrig.Options) handrig.Options {
	if opts.SocketZSort == 0 && opts.PalmBackZSort == 0 && opts.FrontGripZSort == 0 && opts.ThumbFrontZSort == 0 && opts.MaxCurlDeg == 0 && opts.MinCapsuleOverlapRatio == 0 {
		return handrig.DefaultOptions()
	}
	return opts
}

func v0440PartBoundsAndPivot(ctx context.Context, rev Revision, d motionDrawing, rig *InochiRig, pass *rasterPass) (image.Rectangle, [2]float64) {
	crop, _, err := renderV0435PartCrop(ctx, rev, d, rig, pass)
	if err != nil || crop.Empty() {
		crop = image.Rect(0, 0, rev.Width, rev.Height)
	}
	pivot := [2]float64{
		float64(crop.Min.X+crop.Max.X) * 0.5,
		float64(crop.Min.Y+crop.Max.Y) * 0.5,
	}
	if rig != nil && rig.Pivots != nil {
		if pv, ok := rig.Pivots[d.part.ID]; ok && len(pv) == 2 {
			pivot = [2]float64{float64(pv[0]), float64(pv[1])}
		}
	}
	return crop, pivot
}

func v0440MapChannelProp(specProp string, vals []float32) (string, []float32, bool) {
	var mapped string
	convertDegToRad := false
	switch specProp {
	case "transform.t.x", "translate_x":
		mapped = "translate_x"
	case "transform.t.y", "translate_y":
		mapped = "translate_y"
	case "transform.t.z", "translate_z":
		mapped = "translate_z"
	case "transform.s.x", "scale_x":
		mapped = "scale_x"
	case "transform.s.y", "scale_y":
		mapped = "scale_y"
	case "transform.r.x", "rotate_x":
		mapped = "rotate_x"
		convertDegToRad = true
	case "transform.r.y", "rotate_y":
		mapped = "rotate_y"
		convertDegToRad = true
	case "transform.r.z", "rotate_z":
		mapped = "rotate_z"
		convertDegToRad = true
	case "zSort", "z_sort":
		mapped = "z_sort"
	case "opacity":
		mapped = "opacity"
	case "tint.r", "tint_r":
		mapped = "tint_r"
	case "tint.g", "tint_g":
		mapped = "tint_g"
	case "tint.b", "tint_b":
		mapped = "tint_b"
	case "screenTint.r", "screen_tint_r":
		mapped = "screen_tint_r"
	case "screenTint.g", "screen_tint_g":
		mapped = "screen_tint_g"
	case "screenTint.b", "screen_tint_b":
		mapped = "screen_tint_b"
	case "emissionStrength", "emission_strength":
		mapped = "emission_strength"
	case "alphaThreshold", "alpha_threshold":
		mapped = "alpha_threshold"
	default:
		return "", nil, false
	}

	_, minV, maxV := inochiChannelProperty(mapped)
	out := make([]float32, len(vals))
	for i, v := range vals {
		if convertDegToRad && (specProp == "transform.r.x" || specProp == "transform.r.y" || specProp == "transform.r.z") {
			v = float32(float64(v) * math.Pi / 180.0)
		}
		if v < minV {
			v = minV
		}
		if v > maxV {
			v = maxV
		}
		out[i] = v
	}
	return mapped, out, true
}

func v0440ConvertHandParam(ps handrig.ParamBindingSpec) InochiParameter {
	def := ps.Default
	channels := make([]InochiChannel, 0, len(ps.Channels))
	for _, ch := range ps.Channels {
		prop, vals, ok := v0440MapChannelProp(ch.Property, ch.Values)
		if !ok || len(vals) != len(ps.Keys) {
			continue
		}
		channels = append(channels, InochiChannel{
			PartID:          ch.PartID,
			Property:        prop,
			Values:          vals,
			InterpolateMode: normalizeInochiBindingInterpolateMode(ch.InterpolateMode),
		})
	}
	return InochiParameter{
		ID:              v0435SanitizeID(ps.Name),
		Name:            ps.Name,
		Keys:            append([]float32(nil), ps.Keys...),
		Default:         &def,
		InterpolateMode: normalizeInochiBindingInterpolateMode(ps.InterpolateMode),
		Channels:        channels,
		Tracking:        v0440TrackingFromRange(ps.TrackingSource, ps.Keys),
	}
}

func v0440ConvertMouthParam(mp vbridgermouth.MouthParamSpec) InochiParameter {
	defX := mp.DefaultX
	expected := len(mp.KeysX)
	if mp.IsVec2 {
		expected = len(mp.KeysX) * len(mp.KeysY)
	}
	channels := make([]InochiChannel, 0, len(mp.Channels))
	for _, ch := range mp.Channels {
		prop, vals, ok := v0440MapChannelProp(ch.Property, ch.Values)
		if !ok || len(vals) != expected {
			continue
		}
		channels = append(channels, InochiChannel{
			PartID:          ch.PartID,
			Property:        prop,
			Values:          vals,
			InterpolateMode: normalizeInochiBindingInterpolateMode(ch.InterpolateMode),
		})
	}
	p := InochiParameter{
		ID:       v0435SanitizeID(mp.Name),
		Name:     mp.Name,
		Keys:     append([]float32(nil), mp.KeysX...),
		Default:  &defX,
		Channels: channels,
	}
	if mp.IsVec2 {
		defY := mp.DefaultY
		p.KeysY = append([]float32(nil), mp.KeysY...)
		p.DefaultY = &defY
	} else {
		p.Tracking = v0440TrackingFromRange(mp.TrackingSource, mp.KeysX)
	}
	return p
}

func v0440ConvertEyeParam(ep jellyeye.EyeParamSpec) InochiParameter {
	def := ep.Default
	channels := make([]InochiChannel, 0, len(ep.Channels))
	for _, ch := range ep.Channels {
		prop, vals, ok := v0440MapChannelProp(ch.Property, ch.Values)
		if !ok || len(vals) != len(ep.Keys) {
			continue
		}
		channels = append(channels, InochiChannel{
			PartID:          ch.PartID,
			Property:        prop,
			Values:          vals,
			InterpolateMode: normalizeInochiBindingInterpolateMode(ch.InterpolateMode),
		})
	}
	return InochiParameter{
		ID:       v0435SanitizeID(ep.Name),
		Name:     ep.Name,
		Keys:     append([]float32(nil), ep.Keys...),
		Default:  &def,
		Channels: channels,
		Tracking: v0440TrackingFromRange(ep.TrackingSource, ep.Keys),
	}
}

func v0440TrackingFromRange(source string, keys []float32) *InochiTracking {
	source = strings.TrimSpace(source)
	if source == "" || strings.Contains(source, ",") || strings.ContainsRune(source, 0) || len(keys) < 2 {
		return nil
	}
	minK, maxK := keys[0], keys[0]
	for _, k := range keys[1:] {
		if k < minK {
			minK = k
		}
		if k > maxK {
			maxK = k
		}
	}
	if !finiteInochi(minK) || !finiteInochi(maxK) || minK >= maxK {
		return nil
	}
	return &InochiTracking{
		Source:     source,
		Kind:       "Blendshape",
		InputRange: []float32{minK, maxK},
	}
}

func upsertV0440Parameter(rig *InochiRig, param InochiParameter) {
	for i := range rig.Parameters {
		if rig.Parameters[i].Name == param.Name || (param.ID != "" && rig.Parameters[i].ID == param.ID) {
			rig.Parameters[i] = param
			return
		}
	}
	rig.Parameters = append(rig.Parameters, param)
}

func upsertV0440PartStyle(rig *InochiRig, style InochiPartStyle) {
	for i := range rig.PartStyles {
		if rig.PartStyles[i].PartID == style.PartID {
			rig.PartStyles[i] = style
			return
		}
	}
	rig.PartStyles = append(rig.PartStyles, style)
}

func addV0440MaskSafely(rig *InochiRig, partsByID map[string]MotionPart, dstID, srcID, mode string) bool {
	if dstID == "" || srcID == "" || dstID == srcID {
		return false
	}
	dst, okD := partsByID[dstID]
	src, okS := partsByID[srcID]
	if !okD || !okS {
		return false
	}
	if mode != "Mask" && mode != "DodgeMask" {
		mode = "Mask"
	}
	// checkMasks independence rules:
	// - src cannot be clipped
	// - src cannot itself be a mask destination
	// - dst cannot already be used as a mask source for another part
	// - dst cannot be clipped to a target that is itself a mask destination
	if src.Clip != nil || len(rig.Masks[srcID]) > 0 {
		return false
	}
	if dst.Clip != nil && (dst.Clip.TargetPartID == srcID || len(rig.Masks[dst.Clip.TargetPartID]) > 0) {
		return false
	}
	for otherDst, list := range rig.Masks {
		if otherDst == dstID {
			continue
		}
		for _, m := range list {
			if m.Part == dstID {
				return false
			}
		}
	}
	if rig.Masks == nil {
		rig.Masks = make(map[string][]InochiMaskSource)
	}
	for _, existing := range rig.Masks[dstID] {
		if existing.Part == srcID {
			return false
		}
	}
	if len(rig.Masks[dstID]) >= 32 {
		return false
	}
	rig.Masks[dstID] = append(rig.Masks[dstID], InochiMaskSource{
		Part: srcID,
		Mode: mode,
	})
	// Keep Mask before DodgeMask if mixed.
	sort.SliceStable(rig.Masks[dstID], func(i, j int) bool {
		return rig.Masks[dstID][i].Mode == "Mask" && rig.Masks[dstID][j].Mode != "Mask"
	})
	return true
}

func v0440HasGroup(rig *InochiRig, id string) bool {
	if rig == nil {
		return false
	}
	for _, g := range rig.Groups {
		if g.ID == id || g.Name == id {
			return true
		}
	}
	return false
}

func clampFloat64(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func v0440PartRestVertsAndBounds(rig *InochiRig, partID string, boundsByID map[string]image.Rectangle) ([][2]float64, [4]float64, bool) {
	if rig == nil || rig.Meshes == nil {
		return nil, [4]float64{}, false
	}
	grid, ok := rig.Meshes[partID]
	if !ok {
		return nil, [4]float64{}, false
	}
	if grid.Topology == nil && (grid.Columns < 2 || grid.Rows < 2) {
		return nil, [4]float64{}, false
	}
	b := boundsByID[partID]
	if b.Empty() {
		return nil, [4]float64{}, false
	}
	verts, _ := extractMeshVertsTris(grid, b)
	if len(verts) == 0 {
		return nil, [4]float64{}, false
	}
	return verts, [4]float64{float64(b.Min.X), float64(b.Min.Y), float64(b.Max.X), float64(b.Max.Y)}, true
}

func v0440DeformsToOffsets(defs [][][2]float32) [][][]float32 {
	out := make([][][]float32, len(defs))
	for ki, frame := range defs {
		row := make([][]float32, len(frame))
		for vi, v := range frame {
			row[vi] = []float32{v[0], v[1]}
		}
		out[ki] = row
	}
	return out
}

func v0440UpsertDeformation(param *InochiParameter, partID string, offsets [][][]float32) {
	def := InochiDeformation{
		PartID:          partID,
		Offsets:         offsets,
		InterpolateMode: "Linear",
	}
	for i := range param.Deformations {
		if param.Deformations[i].PartID == partID {
			param.Deformations[i] = def
			return
		}
	}
	param.Deformations = append(param.Deformations, def)
}
