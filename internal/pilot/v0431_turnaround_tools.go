package pilot

import (
	"bytes"
	"context"
	"dezirobroso/internal/petmotion"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"dezirobroso/internal/adaptmesh"
	"dezirobroso/internal/corrmesh"
	"dezirobroso/internal/rigdoctor"
	"dezirobroso/internal/rigtransfer"
	"dezirobroso/internal/sideguide"
	"dezirobroso/internal/skeleton"
	"dezirobroso/internal/turnaround"
)

const (
	defaultTurnaroundYawParam = "Turnaround::Yaw"
	turnaroundFrontGroupName  = "FrontRig"
	turnaroundRightGroupName  = "SideRightRig"
	turnaroundLeftGroupName   = "SideLeftRig"
)

// TurnaroundCompileOptions configures CompileTurnaroundRig and WriteTurnaroundINP.
type TurnaroundCompileOptions struct {
	Turnaround    turnaround.TurnaroundOptions `json:"turnaround,omitempty"`
	RoleOverrides map[string]string            `json:"role_overrides,omitempty"`
	YawParamName  string                       `json:"yaw_param_name,omitempty"`
}

// DefaultTurnaroundCompileOptions returns recommended defaults for turnaround rig compilation.
func DefaultTurnaroundCompileOptions() TurnaroundCompileOptions {
	return TurnaroundCompileOptions{
		Turnaround:   turnaround.DefaultTurnaroundOptions(),
		YawParamName: defaultTurnaroundYawParam,
	}
}

func normalizeTurnaroundCompileOptions(opts TurnaroundCompileOptions) TurnaroundCompileOptions {
	if opts.Turnaround.HandoffYawDeg <= 0 {
		opts.Turnaround.HandoffYawDeg = turnaround.DefaultHandoffYawDeg
	}
	if opts.Turnaround.StaggerSpreadDeg <= 0 {
		opts.Turnaround.StaggerSpreadDeg = turnaround.DefaultStaggerSpreadDeg
	}
	if opts.Turnaround.MaxContourJumpPx <= 0 {
		opts.Turnaround.MaxContourJumpPx = 4.0
	}
	if len(opts.Turnaround.SharedParams) == 0 {
		opts.Turnaround.SharedParams = turnaround.DefaultSharedParams()
	}
	if strings.TrimSpace(opts.YawParamName) == "" {
		opts.YawParamName = defaultTurnaroundYawParam
	}
	return opts
}

type turnaroundPartAsset struct {
	view      turnaround.PartView
	origID    string
	name      string
	bounds    image.Rectangle
	drawing   motionDrawing
	rev       *Revision
	grid      InochiGrid
	role      string
	baked     bakedInochiPart
	haveBaked bool
}

// CompileTurnaroundRig compiles frontRev/frontRig and optional sideRev/sideRig
// into a stock Inochi2D v0.8.7 compatible combined InochiRig with Composite
// view groups (FrontRig, SideRightRig, optional mirrored SideLeftRig), crisp
// Stepped opacity handoff channels on Turnaround::Yaw, and a shared parameter
// bus linking expressions/blinks/speech/breath across views.
//
// When sideRev is nil, CompileTurnaroundRig operates in single-project mode on
// frontRev/frontRig, emitting a validated handoff plan and Turnaround::Yaw bus
// while keeping all front artwork visible across [-90°, 90°].
func CompileTurnaroundRig(
	ctx context.Context,
	frontRev, sideRev *Revision,
	frontRig, sideRig *InochiRig,
	opts TurnaroundCompileOptions,
) (*InochiRig, *turnaround.TurnaroundReport, *turnaround.TurnaroundPlan, error) {
	combined, _, report, plan, err := compileTurnaroundInternal(ctx, frontRev, sideRev, frontRig, sideRig, opts, false)
	if err != nil {
		return nil, nil, nil, err
	}
	return combined, report, plan, nil
}

// WriteTurnaroundINP compiles a combined multi-view turnaround rig and writes a
// texture-embedded stock Inochi2D v0.8.7 .inp file to outPath, applying
// scale_x = -1 to the mirrored SideLeftRig Composite node when enabled.
func WriteTurnaroundINP(
	ctx context.Context,
	outPath string,
	frontRev, sideRev *Revision,
	frontRig, sideRig *InochiRig,
	opts TurnaroundCompileOptions,
) (*InochiRig, *turnaround.TurnaroundReport, error) {
	if strings.TrimSpace(outPath) == "" {
		return nil, nil, errors.New("E_SCHEMA: outPath is required")
	}
	combined, buildState, report, _, err := compileTurnaroundInternal(ctx, frontRev, sideRev, frontRig, sideRig, opts, true)
	if err != nil {
		return nil, nil, err
	}
	if ctx == nil {
		ctx = context.Background()
	}

	title := frontRev.Brief.Title
	if strings.TrimSpace(title) == "" {
		title = "Turnaround"
	}
	anCtx := inochiAutoNormalContext{
		hiddenParts: make(map[string]bool),
		partRoles:   buildState.partRoles,
	}
	var out bytes.Buffer
	if _, err := writeInochiFromBaked(
		ctx,
		&out,
		title,
		buildState.canvasW,
		buildState.canvasH,
		buildState.layout,
		buildState.baked,
		*combined,
		InochiWriteOptions{
			Scale:     1,
			StageZoom: 1,
			Profile:   ProfileStockInochi08,
		},
		anCtx,
	); err != nil {
		return nil, nil, err
	}

	inpBytes := out.Bytes()
	if buildState.leftGroupName != "" {
		patched, err := patchCompositeScaleX(inpBytes, buildState.leftGroupName, -1.0)
		if err != nil {
			return nil, nil, err
		}
		inpBytes = patched
	}

	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return nil, nil, err
	}
	if err := os.WriteFile(outPath, inpBytes, 0o644); err != nil {
		return nil, nil, err
	}
	return combined, report, nil
}

type turnaroundBuildState struct {
	canvasW       int
	canvasH       int
	layout        motionLayout
	baked         []bakedInochiPart
	partRoles     map[string]string
	leftGroupName string
}

// gridFitsSkin reports whether a mesh grid can be used for a part that is
// already skinned: the export only bakes a joint when both agree on the
// vertex count.
func gridFitsSkin(rig *InochiRig, partID string, grid InochiGrid) bool {
	if rig.Skeleton == nil || grid.Topology != nil {
		return true
	}
	skin, ok := rig.Skeleton.Skin[partID]
	if !ok {
		return true
	}
	return grid.Columns*grid.Rows == len(skin.Vertices)
}

func compileTurnaroundInternal(
	ctx context.Context,
	frontRev, sideRev *Revision,
	frontRig, sideRig *InochiRig,
	opts TurnaroundCompileOptions,
	bakeTextures bool,
) (*InochiRig, *turnaroundBuildState, *turnaround.TurnaroundReport, *turnaround.TurnaroundPlan, error) {
	if frontRev == nil {
		return nil, nil, nil, nil, errors.New("E_SCHEMA: frontRev is nil")
	}
	if frontRig == nil {
		return nil, nil, nil, nil, errors.New("E_INOCHI_RIG: frontRig is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	opts = normalizeTurnaroundCompileOptions(opts)

	frontAssets, err := collectTurnaroundAssets(ctx, frontRev, frontRig, opts.RoleOverrides, bakeTextures)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	if len(frontAssets) == 0 {
		return nil, nil, nil, nil, motionError("", "turnaround compilation needs enabled front motion parts")
	}

	frontViews := make([]turnaround.PartView, len(frontAssets))
	for i, a := range frontAssets {
		frontViews[i] = a.view
	}

	canvasW := frontRev.Width
	canvasH := frontRev.Height
	if sideRev != nil {
		if sideRev.Width > canvasW {
			canvasW = sideRev.Width
		}
		if sideRev.Height > canvasH {
			canvasH = sideRev.Height
		}
	}
	pivot := []float32{float32(canvasW) * 0.5, float32(canvasH) * 0.5}

	// Single-project mode when sideRev is nil.
	if sideRev == nil {
		tOpts := opts.Turnaround
		tOpts.AlignAtHandoff = false
		tOpts.ARAPRelax = false
		plan, report, err := turnaround.CompileTurnaround(frontViews, frontViews, tOpts)
		if err != nil {
			return nil, nil, nil, nil, err
		}

		combined, err := deepCloneInochiRig(frontRig)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		if combined.Meshes == nil {
			combined.Meshes = make(map[string]InochiGrid, len(frontAssets))
		}

		frontIDs := make([]string, 0, len(frontAssets))
		partRoles := make(map[string]string, len(frontAssets))
		layout := motionLayout{drawings: make([]motionDrawing, 0, len(frontAssets))}
		baked := make([]bakedInochiPart, 0, len(frontAssets))
		for _, a := range frontAssets {
			frontIDs = append(frontIDs, a.origID)
			partRoles[a.origID] = a.role
			if _, hasMesh := combined.Meshes[a.origID]; !hasMesh {
				combined.Meshes[a.origID] = a.grid
			}
			layout.drawings = append(layout.drawings, a.drawing)
			baked = append(baked, a.baked)
		}

		// Re-parent any top-level parts cleanly under FrontRig without breaking nested groups.
		frontGroupID := skeletonDeterministicUUID("dezirobroso/turnaround/group/front")
		grouped := make(map[string]bool)
		for _, g := range combined.Groups {
			for _, pid := range g.Parts {
				grouped[pid] = true
			}
		}
		ungrouped := make([]string, 0, len(frontIDs))
		for _, id := range frontIDs {
			if !grouped[id] {
				ungrouped = append(ungrouped, id)
			}
		}
		for i := range combined.Groups {
			if combined.Groups[i].Parent == "" || combined.Groups[i].Parent == "root" {
				combined.Groups[i].Parent = frontGroupID
			}
		}
		frontGroup := InochiGroup{
			ID:    frontGroupID,
			Name:  turnaroundFrontGroupName,
			Kind:  "Node",
			Pivot: pivot,
			Parts: ungrouped,
		}
		combined.Groups = append([]InochiGroup{frontGroup}, combined.Groups...)

		yawParam := InochiParameter{
			ID:              opts.YawParamName,
			Name:            opts.YawParamName,
			Keys:            []float32{-90, -45, 0, 45, 90},
			Default:         float32Ptr(0),
			InterpolateMode: turnaround.InterpStepped,
			Channels: []InochiChannel{
				{
					PartID:          frontGroupID,
					Property:        "opacity",
					Values:          []float32{1, 1, 1, 1, 1},
					InterpolateMode: turnaround.InterpStepped,
				},
			},
		}
		upsertInochiParameter(combined, yawParam)

		state := &turnaroundBuildState{
			canvasW:   canvasW,
			canvasH:   canvasH,
			layout:    layout,
			baked:     baked,
			partRoles: partRoles,
		}
		return combined, state, report, plan, nil
	}

	// Full multi-view mode: frontRev + sideRev (+ optional mirrored side_left).
	if sideRig == nil {
		// Derive a minimal default rig so side parts can still be compiled cleanly.
		sideRig = &InochiRig{
			Meshes:     make(map[string]InochiGrid),
			Parameters: []InochiParameter{},
		}
	}
	sideAssets, err := collectTurnaroundAssets(ctx, sideRev, sideRig, opts.RoleOverrides, bakeTextures)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	if len(sideAssets) == 0 {
		return nil, nil, nil, nil, motionError("", "turnaround compilation needs enabled side motion parts")
	}
	// A skinned side part has to bend as smoothly as the front part it stands
	// in for, so it takes that part's mesh grid instead of the coarse default.
	// Without it the transferred skin has too few vertices around the joint
	// and the mesh folds when the limb bends.
	if frontRig.Skeleton != nil && len(frontRig.Skeleton.Skin) > 0 {
		gridByName := make(map[string]InochiGrid, len(frontAssets))
		for _, a := range frontAssets {
			if _, skinned := frontRig.Skeleton.Skin[a.origID]; !skinned {
				continue
			}
			if g, ok := frontRig.Meshes[a.origID]; ok {
				gridByName[a.name] = g
			}
		}
		for i := range sideAssets {
			a := &sideAssets[i]
			if _, authored := sideRig.Meshes[a.origID]; authored {
				continue
			}
			g, ok := gridByName[a.name]
			if !ok {
				continue
			}
			a.grid = cloneInochiGrid(g)
			a.view.RestVerts, a.view.Tris = extractMeshVertsTris(a.grid, a.bounds)
		}
	}

	sideViews := make([]turnaround.PartView, len(sideAssets))
	sideAssetByOrigID := make(map[string]turnaroundPartAsset, len(sideAssets))
	for i, a := range sideAssets {
		sideViews[i] = a.view
		sideAssetByOrigID[a.origID] = a
	}

	plan, report, err := turnaround.CompileTurnaround(frontViews, sideViews, opts.Turnaround)
	if err != nil {
		return nil, nil, nil, nil, err
	}

	combined, err := deepCloneInochiRig(frontRig)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	if combined.Meshes == nil {
		combined.Meshes = make(map[string]InochiGrid)
	}
	if combined.Pivots == nil {
		combined.Pivots = make(map[string][]float32)
	}
	// Reset Rest because combined rig contains parts from two revisions.
	combined.Rest = nil

	frontGroupID := skeletonDeterministicUUID("dezirobroso/turnaround/group/front")
	rightGroupID := skeletonDeterministicUUID("dezirobroso/turnaround/group/side_right")
	leftGroupID := skeletonDeterministicUUID("dezirobroso/turnaround/group/side_left")

	layout := motionLayout{}
	baked := make([]bakedInochiPart, 0, len(frontAssets)+len(sideAssets)*2)
	partRoles := make(map[string]string, len(frontAssets)+len(sideAssets)*2)

	frontIDs := make([]string, 0, len(frontAssets))
	frontAssetByID := make(map[string]turnaroundPartAsset, len(frontAssets))
	for _, a := range frontAssets {
		frontIDs = append(frontIDs, a.origID)
		frontAssetByID[a.origID] = a
		partRoles[a.origID] = a.role
		if _, hasMesh := combined.Meshes[a.origID]; !hasMesh && gridFitsSkin(combined, a.origID, a.grid) {
			combined.Meshes[a.origID] = a.grid
		}
		layout.drawings = append(layout.drawings, a.drawing)
		baked = append(baked, a.baked)
	}

	rightIDMap := make(map[string]string, len(sideAssets))
	leftIDMap := make(map[string]string, len(sideAssets))
	rightIDs := make([]string, 0, len(sideAssets))
	leftIDs := make([]string, 0, len(sideAssets))

	alignedByOrigSideID := make(map[string]turnaround.AlignedPart, len(plan.AlignedParts))
	for _, ap := range plan.AlignedParts {
		alignedByOrigSideID[ap.PartID] = ap
	}

	for _, sa := range sideAssets {
		rid := skeletonDeterministicUUID("dezirobroso/turnaround/side_right/" + sa.origID)
		rightIDMap[sa.origID] = rid
		rightIDs = append(rightIDs, rid)
		partRoles[rid] = sa.role

		meshGrid := sa.grid
		if _, ok := sideRig.Meshes[sa.origID]; ok {
			meshGrid = cloneInochiGrid(sideRig.Meshes[sa.origID])
		}
		combined.Meshes[rid] = meshGrid
		if piv, ok := sideRig.Pivots[sa.origID]; ok {
			combined.Pivots[rid] = append([]float32(nil), piv...)
		} else {
			combined.Pivots[rid] = []float32{
				float32(sa.bounds.Min.X+sa.bounds.Max.X) * 0.5,
				float32(sa.bounds.Min.Y+sa.bounds.Max.Y) * 0.5,
			}
		}
		rDraw := motionDrawing{
			part: MotionPart{
				ID:            rid,
				Name:          sa.name + " (SideR)",
				ExportEnabled: true,
			},
			indices: sa.drawing.indices,
		}
		layout.drawings = append(layout.drawings, rDraw)
		baked = append(baked, sa.baked)

		if opts.Turnaround.MirrorRightForLeft {
			lid := skeletonDeterministicUUID("dezirobroso/turnaround/side_left/" + sa.origID)
			leftIDMap[sa.origID] = lid
			leftIDs = append(leftIDs, lid)
			partRoles[lid] = sa.role
			combined.Meshes[lid] = cloneInochiGrid(meshGrid)
			combined.Pivots[lid] = append([]float32(nil), combined.Pivots[rid]...)
			lDraw := motionDrawing{
				part: MotionPart{
					ID:            lid,
					Name:          sa.name + " (SideL)",
					ExportEnabled: true,
				},
				indices: sa.drawing.indices,
			}
			layout.drawings = append(layout.drawings, lDraw)
			baked = append(baked, sa.baked)
		}
	}

	// Build stock Composite groups for FrontRig, SideRightRig, and optional SideLeftRig.
	grouped := make(map[string]bool)
	for _, g := range combined.Groups {
		for _, pid := range g.Parts {
			grouped[pid] = true
		}
	}
	frontUngrouped := make([]string, 0, len(frontIDs))
	for _, id := range frontIDs {
		if !grouped[id] {
			frontUngrouped = append(frontUngrouped, id)
		}
	}
	for i := range combined.Groups {
		if combined.Groups[i].Parent == "" || combined.Groups[i].Parent == "root" {
			combined.Groups[i].Parent = frontGroupID
		}
	}
	newGroups := make([]InochiGroup, 0, len(combined.Groups)+3)
	newGroups = append(newGroups, InochiGroup{
		ID:    frontGroupID,
		Name:  turnaroundFrontGroupName,
		Kind:  "Node",
		Pivot: pivot,
		Parts: frontUngrouped,
	})
	newGroups = append(newGroups, InochiGroup{
		ID:    rightGroupID,
		Name:  turnaroundRightGroupName,
		Kind:  "Node",
		Pivot: pivot,
		Parts: rightIDs,
	})
	leftGroupName := ""
	if opts.Turnaround.MirrorRightForLeft && len(leftIDs) > 0 {
		leftGroupName = turnaroundLeftGroupName
		newGroups = append(newGroups, InochiGroup{
			ID:    leftGroupID,
			Name:  turnaroundLeftGroupName,
			Kind:  "Node",
			Pivot: pivot,
			Parts: leftIDs,
		})
	}
	newGroups = append(newGroups, combined.Groups...)
	combined.Groups = newGroups

	// Build staggered Stepped opacity handoff channels on Turnaround::Yaw.
	yawKeys := collectTurnaroundYawKeys(plan.HandoffEntries, opts.Turnaround.MirrorRightForLeft)
	yawChannels := make([]InochiChannel, 0, len(plan.HandoffEntries)*3)
	seenFront := make(map[string]bool)
	seenRight := make(map[string]bool)
	seenLeft := make(map[string]bool)
	for _, entry := range plan.HandoffEntries {
		ap, ok := alignedByOrigSideID[entry.PartID]
		if !ok {
			continue
		}
		cut := entry.CutoverYawDeg
		if opts.Turnaround.MirrorRightForLeft {
			if !seenFront[ap.FrontPartID] {
				seenFront[ap.FrontPartID] = true
				vals := make([]float32, len(yawKeys))
				for i, y := range yawKeys {
					vals[i] = handoffRamp(float64(y), cut)
				}
				yawChannels = append(yawChannels, InochiChannel{
					PartID:          ap.FrontPartID,
					Property:        "opacity",
					Values:          vals,
					InterpolateMode: turnaround.InterpLinear,
				})
			}
			if rid, ok := rightIDMap[ap.PartID]; ok && !seenRight[rid] {
				seenRight[rid] = true
				vals := make([]float32, len(yawKeys))
				for i, y := range yawKeys {
					if float64(y) > 0 {
						vals[i] = sideHandoffRamp(float64(y), cut)
					}
				}
				yawChannels = append(yawChannels, InochiChannel{
					PartID:          rid,
					Property:        "opacity",
					Values:          vals,
					InterpolateMode: turnaround.InterpLinear,
				})
			}
			if lid, ok := leftIDMap[ap.PartID]; ok && !seenLeft[lid] {
				seenLeft[lid] = true
				vals := make([]float32, len(yawKeys))
				for i, y := range yawKeys {
					if float64(y) < 0 {
						vals[i] = sideHandoffRamp(float64(y), cut)
					}
				}
				yawChannels = append(yawChannels, InochiChannel{
					PartID:          lid,
					Property:        "opacity",
					Values:          vals,
					InterpolateMode: turnaround.InterpLinear,
				})
			}
		} else {
			if !seenFront[ap.FrontPartID] {
				seenFront[ap.FrontPartID] = true
				vals := make([]float32, len(yawKeys))
				for i, y := range yawKeys {
					vals[i] = float32(turnaround.EvalVisibilityKeys(entry.FrontVisibilityKeys, float64(y)))
				}
				yawChannels = append(yawChannels, InochiChannel{
					PartID:          ap.FrontPartID,
					Property:        "opacity",
					Values:          vals,
					InterpolateMode: turnaround.InterpStepped,
				})
			}
			if rid, ok := rightIDMap[ap.PartID]; ok && !seenRight[rid] {
				seenRight[rid] = true
				vals := make([]float32, len(yawKeys))
				for i, y := range yawKeys {
					vals[i] = float32(turnaround.EvalVisibilityKeys(entry.SideVisibilityKeys, float64(y)))
				}
				yawChannels = append(yawChannels, InochiChannel{
					PartID:          rid,
					Property:        "opacity",
					Values:          vals,
					InterpolateMode: turnaround.InterpStepped,
				})
			}
		}
	}


	// A part with no counterpart in the other view never appears in a handoff
	// entry, so nothing would ever hide it and it would stay visible in every
	// view. Give it the plain cutover: a front part shows while the pet faces
	// the camera, a side part only while the pet faces its way.
	cut := opts.Turnaround.HandoffYawDeg
	if cut <= 0 {
		cut = turnaround.DefaultHandoffYawDeg
	}
	appendHandoff := func(id string, ramp func(yaw float64) float32) {
		vals := make([]float32, len(yawKeys))
		for i, y := range yawKeys {
			vals[i] = ramp(float64(y))
		}
		yawChannels = append(yawChannels, InochiChannel{
			PartID:          id,
			Property:        "opacity",
			Values:          vals,
			InterpolateMode: turnaround.InterpLinear,
		})
	}
	for _, id := range frontIDs {
		if !seenFront[id] {
			seenFront[id] = true
			appendHandoff(id, func(y float64) float32 { return handoffRamp(y, cut) })
		}
	}
	for _, id := range rightIDs {
		if !seenRight[id] {
			seenRight[id] = true
			appendHandoff(id, func(y float64) float32 {
				if y <= 0 {
					return 0
				}
				return sideHandoffRamp(y, cut)
			})
		}
	}
	for _, id := range leftIDs {
		if !seenLeft[id] {
			seenLeft[id] = true
			appendHandoff(id, func(y float64) float32 {
				if y >= 0 {
					return 0
				}
				return sideHandoffRamp(y, cut)
			})
		}
	}

	if len(yawChannels) > 0 {
		yawParam := InochiParameter{
			ID:              opts.YawParamName,
			Name:            opts.YawParamName,
			Keys:            yawKeys,
			Default:         float32Ptr(0),
			InterpolateMode: turnaround.InterpStepped,
			Channels:        yawChannels,
		}
		upsertInochiParameter(combined, yawParam)
	}

	// Bind shared parameters from sideRig / transferred params across front + side_right + side_left.
	sideParamByKey := make(map[string]InochiParameter, len(sideRig.Parameters)*2)
	for _, sp := range sideRig.Parameters {
		if sp.ID != "" {
			sideParamByKey[sp.ID] = sp
		}
		sideParamByKey[sp.Name] = sp
	}
	frontToSide := make(map[string]string, len(plan.AlignedParts))
	for _, ap := range plan.AlignedParts {
		frontToSide[ap.FrontPartID] = ap.PartID
	}

	for pi := range combined.Parameters {
		p := &combined.Parameters[pi]
		if p.Name == opts.YawParamName || p.ID == opts.YawParamName {
			continue
		}
		pKey := p.ID
		if pKey == "" {
			pKey = p.Name
		}
		keyCount := len(p.Keys)
		if keyCount == 0 {
			keyCount = 3
		}
		if len(p.KeysY) > 0 {
			keyCount *= len(p.KeysY)
		}

		// Mirror channels targeting front parts onto their matched side_right and side_left parts.
		existingCh := make(map[string]bool, len(p.Channels))
		for _, ch := range p.Channels {
			existingCh[ch.PartID+"::"+ch.Property] = true
		}
		addedCh := make([]InochiChannel, 0)
		for _, ch := range p.Channels {
			origSideID, ok := frontToSide[ch.PartID]
			if !ok {
				continue
			}
			if rid, ok := rightIDMap[origSideID]; ok && !existingCh[rid+"::"+ch.Property] {
				existingCh[rid+"::"+ch.Property] = true
				addedCh = append(addedCh, InochiChannel{
					PartID:          rid,
					Property:        ch.Property,
					Values:          append([]float32(nil), ch.Values...),
					InterpolateMode: ch.InterpolateMode,
				})
			}
			if lid, ok := leftIDMap[origSideID]; ok && !existingCh[lid+"::"+ch.Property] {
				existingCh[lid+"::"+ch.Property] = true
				vals := append([]float32(nil), ch.Values...)
				if strings.Contains(strings.ToLower(p.Name), "gazex") && ch.Property == "translate_x" {
					for vi := range vals {
						vals[vi] = -vals[vi]
					}
				}
				addedCh = append(addedCh, InochiChannel{
					PartID:          lid,
					Property:        ch.Property,
					Values:          vals,
					InterpolateMode: ch.InterpolateMode,
				})
			}
		}
		p.Channels = append(p.Channels, addedCh...)

		// Add deformations for side_right and side_left from sideRig (if compatible) or rigtransfer output.
		existingDef := make(map[string]bool, len(p.Deformations))
		for _, d := range p.Deformations {
			existingDef[d.PartID] = true
		}
		sideParam, hasSideParam := sideParamByKey[pKey]
		if !hasSideParam {
			sideParam, hasSideParam = sideParamByKey[p.Name]
		}
		sideDefByOrig := make(map[string]InochiDeformation)
		if hasSideParam {
			sideKeyCount := len(sideParam.Keys)
			if sideKeyCount == 0 {
				sideKeyCount = 3
			}
			if len(sideParam.KeysY) > 0 {
				sideKeyCount *= len(sideParam.KeysY)
			}
			if sideKeyCount == keyCount {
				for _, sd := range sideParam.Deformations {
					sideDefByOrig[sd.PartID] = sd
				}
			}
		}

		for _, ap := range plan.AlignedParts {
			rid := rightIDMap[ap.PartID]
			if rid == "" || existingDef[rid] {
				continue
			}
			var offsets [][][]float32
			if sd, ok := sideDefByOrig[ap.PartID]; ok {
				offsets = cloneDeformOffsets(sd.Offsets)
			} else if tp, ok := ap.TransferredParams[pKey]; ok && len(tp) == keyCount {
				offsets = float64DeformsToFloat32(tp)
			} else if tp, ok := ap.TransferredParams[p.Name]; ok && len(tp) == keyCount {
				offsets = float64DeformsToFloat32(tp)
			}
			if len(offsets) != keyCount {
				continue
			}
			existingDef[rid] = true
			p.Deformations = append(p.Deformations, InochiDeformation{
				PartID:          rid,
				Offsets:         offsets,
				InterpolateMode: p.InterpolateMode,
			})
			if lid := leftIDMap[ap.PartID]; lid != "" && !existingDef[lid] {
				existingDef[lid] = true
				p.Deformations = append(p.Deformations, InochiDeformation{
					PartID:          lid,
					Offsets:         cloneDeformOffsets(offsets),
					InterpolateMode: p.InterpolateMode,
				})
			}
		}
	}

	// Ensure shared sideRig-only parameters are preserved when they have matching targets.
	existingParams := make(map[string]bool, len(combined.Parameters)*2)
	for _, p := range combined.Parameters {
		if p.ID != "" {
			existingParams[p.ID] = true
		}
		existingParams[p.Name] = true
	}
	for _, sp := range sideRig.Parameters {
		if existingParams[sp.Name] || (sp.ID != "" && existingParams[sp.ID]) {
			continue
		}
		cloned := cloneSingleParamForSideIDs(sp, rightIDMap, leftIDMap)
		if len(cloned.Channels) > 0 || len(cloned.Deformations) > 0 || len(cloned.Translations) > 0 {
			combined.Parameters = append(combined.Parameters, cloned)
		}
	}

	// Remap side skin weights onto the combined rig skeleton if present. The
	// transferred skin references the front bones, whose pivots sit where the
	// front limb is, so a side limb would swing about a joint that is not
	// there. Give the side view its own bones, re-anchored through the front
	// part that owns the joint, and point the transferred weights at them.
	if combined.Skeleton != nil && combined.Skeleton.Skin != nil {
		// A side rig may carry its own skeleton: its joints are where the side
		// art has them, so its bones and skin replace the transferred ones.
		sideBoneName := map[string]string{}
		if sideRig.Skeleton != nil {
			root, hasRoot := combined.Skeleton.BoneByName("root")
			for _, b := range sideRig.Skeleton.Bones {
				nb := b
				nb.Name = b.Name + "~side"
				sideBoneName[b.Name] = nb.Name
				if b.Parent != "" {
					nb.Parent = b.Parent + "~side"
				} else if hasRoot {
					// Keep one root: hang it off the existing one without
					// moving it.
					nb.Parent = root.Name
					nb.X -= root.X
					nb.Y -= root.Y
				}
				combined.Skeleton.Bones = append(combined.Skeleton.Bones, nb)
			}
		}
		bind, err := skeleton.EvalBindPose(combined.Skeleton)
		if err != nil {
			return nil, nil, nil, nil, fmt.Errorf("turnaround: skeleton bind pose: %w", err)
		}
		referenced := map[string]bool{}
		for _, ap := range plan.AlignedParts {
			if ap.TransferredSkin == nil {
				continue
			}
			for _, v := range ap.TransferredSkin.Vertices {
				for _, w := range v.Weights {
					referenced[w.Bone] = true
				}
			}
		}
		sidePivot := make(map[string][2]float64, len(referenced))
		for name := range referenced {
			world, ok := bind.Bones[name]
			if !ok {
				continue
			}
			joint := image.Pt(int(world.Origin[0]), int(world.Origin[1]))
			for _, ap := range plan.AlignedParts {
				fa, okFront := frontAssetByID[ap.FrontPartID]
				sa, okSide := sideAssetByOrigID[ap.PartID]
				if !okFront || !okSide || !joint.In(fa.bounds) {
					continue
				}
				nx := (world.Origin[0] - float64(fa.bounds.Min.X)) / float64(max(1, fa.bounds.Dx()))
				ny := (world.Origin[1] - float64(fa.bounds.Min.Y)) / float64(max(1, fa.bounds.Dy()))
				sidePivot[name] = [2]float64{
					float64(sa.bounds.Min.X) + nx*float64(sa.bounds.Dx()),
					float64(sa.bounds.Min.Y) + ny*float64(sa.bounds.Dy()),
				}
				break
			}
		}
		sideBone := make(map[string]string, len(referenced))
		for _, name := range bind.Order {
			pivot, ok := sidePivot[name]
			if !ok || !referenced[name] {
				continue
			}
			front, ok := combined.Skeleton.BoneByName(name)
			if !ok {
				continue
			}
			side := front
			side.Name = name + "~side"
			parentPivot := [2]float64{}
			if front.Parent != "" {
				if cloned, ok := sideBone[front.Parent]; ok {
					side.Parent = cloned
					parentPivot = sidePivot[front.Parent]
				} else if pw, ok := bind.Bones[front.Parent]; ok {
					parentPivot = pw.Origin
				}
			}
			side.X, side.Y = pivot[0]-parentPivot[0], pivot[1]-parentPivot[1]
			combined.Skeleton.Bones = append(combined.Skeleton.Bones, side)
			sideBone[name] = side.Name
		}
		for _, ap := range plan.AlignedParts {
			if sideRig.Skeleton != nil {
				if authored, ok := sideRig.Skeleton.Skin[ap.PartID]; ok {
					skin := authored
					for vi := range skin.Vertices {
						for wi := range skin.Vertices[vi].Weights {
							if renamed, ok := sideBoneName[skin.Vertices[vi].Weights[wi].Bone]; ok {
								skin.Vertices[vi].Weights[wi].Bone = renamed
							}
						}
					}
					if rid := rightIDMap[ap.PartID]; rid != "" {
						combined.Skeleton.Skin[rid] = skin
					}
					if lid := leftIDMap[ap.PartID]; lid != "" {
						combined.Skeleton.Skin[lid] = skin
					}
					continue
				}
			}
			if ap.TransferredSkin == nil {
				continue
			}
			skin := *ap.TransferredSkin
			for vi := range skin.Vertices {
				for wi := range skin.Vertices[vi].Weights {
					if renamed, ok := sideBone[skin.Vertices[vi].Weights[wi].Bone]; ok {
						skin.Vertices[vi].Weights[wi].Bone = renamed
					}
				}
			}
			// A side limb keeps its whole shape: the transferred blend bends
			// the mesh where the front limb's joint was, which cuts across a
			// side limb drawn from different art and tears it. The side view
			// swings the limb about its top instead.
			if root, ok := skinRootBone(combined.Skeleton, skin); ok {
				for vi := range skin.Vertices {
					skin.Vertices[vi].Weights = []skeleton.BoneWeight{{Bone: root, Weight: 1}}
				}
			}
			if rid := rightIDMap[ap.PartID]; rid != "" {
				combined.Skeleton.Skin[rid] = skin
			}
			if lid := leftIDMap[ap.PartID]; lid != "" {
				combined.Skeleton.Skin[lid] = skin
			}
		}
	}

	// Parts the resting-visibility filter drops never reach the layout, so the
	// grids cloned from the front rig would fail validation against it.
	if len(combined.Meshes) > 0 {
		inLayout := make(map[string]bool, len(layout.drawings))
		for _, d := range layout.drawings {
			inLayout[d.part.ID] = true
		}
		// Channels can also target groups or the root node, which are not
		// layout drawings.
		for _, g := range combined.Groups {
			inLayout[g.ID] = true
		}
		inLayout["root"] = true
		for id := range combined.Meshes {
			if !inLayout[id] {
				delete(combined.Meshes, id)
			}
		}
		// Bindings cloned from the front rig can target dropped parts, and a
		// property can end up bound twice once the side view contributes its
		// own channels; drop the orphans and keep the first binding.
		for pi := range combined.Parameters {
			prm := &combined.Parameters[pi]
			seen := make(map[string]bool, len(prm.Channels))
			kept := make([]InochiChannel, 0, len(prm.Channels))
			for _, ch := range prm.Channels {
				if !inLayout[ch.PartID] {
					continue
				}
				key := ch.PartID + "|" + ch.Property
				if seen[key] {
					continue
				}
				seen[key] = true
				kept = append(kept, ch)
			}
			prm.Channels = kept
			deforms := make([]InochiDeformation, 0, len(prm.Deformations))
			for _, d := range prm.Deformations {
				if inLayout[d.PartID] {
					deforms = append(deforms, d)
				}
			}
			prm.Deformations = deforms
		}
		// A parameter left without any binding cannot be compiled.
		alive := make(map[string]bool, len(combined.Parameters))
		keptParams := make([]InochiParameter, 0, len(combined.Parameters))
		for _, prm := range combined.Parameters {
			if len(prm.Channels) == 0 && len(prm.Deformations) == 0 {
				continue
			}
			alive[prm.Name] = true
			alive[prm.ID] = true
			keptParams = append(keptParams, prm)
		}
		// Skeleton joints and bones are baked into parameters at export, so
		// they are absent from the rig and must not look like dead references.
		for _, key := range []string{"Skel::", "Bone::"} {
			alive[key] = true
		}
		combined.Parameters = keptParams
		for ai := range combined.Actions {
			tracks := make([]petmotion.Track, 0, len(combined.Actions[ai].Tracks))
			for _, tr := range combined.Actions[ai].Tracks {
				if alive[tr.Parameter] || strings.HasPrefix(tr.Parameter, "Skel::") || strings.HasPrefix(tr.Parameter, "Bone::") {
					tracks = append(tracks, tr)
				}
			}
			combined.Actions[ai].Tracks = tracks
			hits := make([]string, 0, len(combined.Actions[ai].HitParts))
			for _, pid := range combined.Actions[ai].HitParts {
				if inLayout[pid] {
					hits = append(hits, pid)
				}
			}
			combined.Actions[ai].HitParts = hits
		}
		correctives := make([]petmotion.Corrective, 0, len(combined.Correctives))
		for _, c := range combined.Correctives {
			if alive[c.Target] && alive[c.X] && alive[c.Y] {
				correctives = append(correctives, c)
			}
		}
		combined.Correctives = correctives
		attachments := make([]Attachment, 0, len(combined.Attachments))
		usedAnchor := make(map[string]bool, len(combined.Attachments))
		channelsByParam := make(map[string]int, len(combined.Parameters))
		for _, prm := range combined.Parameters {
			channelsByParam[prm.ID] = len(prm.Channels)
		}
		for _, a := range combined.Attachments {
			// An anchor binds exactly one destination, which a multi-view model
			// cannot satisfy once every view contributes its own channels.
			if !inLayout[a.Source] || !alive[a.Parameter] || usedAnchor[a.Parameter] || channelsByParam[a.Parameter] != 2 {
				continue
			}
			usedAnchor[a.Parameter] = true
			attachments = append(attachments, a)
		}
		combined.Attachments = attachments
		for id := range combined.Pivots {
			if !inLayout[id] {
				delete(combined.Pivots, id)
			}
		}
		styles := make([]InochiPartStyle, 0, len(combined.PartStyles))
		for _, st := range combined.PartStyles {
			if inLayout[st.PartID] {
				styles = append(styles, st)
			}
		}
		combined.PartStyles = styles
		masks := make(map[string][]InochiMaskSource, len(combined.Masks))
		for id, list := range combined.Masks {
			if !inLayout[id] {
				continue
			}
			kept := make([]InochiMaskSource, 0, len(list))
			for _, src := range list {
				if inLayout[src.Part] {
					kept = append(kept, src)
				}
			}
			masks[id] = kept
		}
		combined.Masks = masks
		shadows := make([]InochiCastShadowRule, 0, len(combined.CastShadows))
		for _, rule := range combined.CastShadows {
			if inLayout[rule.CasterID] && inLayout[rule.ReceiverID] {
				shadows = append(shadows, rule)
			}
		}
		combined.CastShadows = shadows
		// Groups cloned from the front rig can reference dropped parts too.
		// Empty groups stay so the parent chain survives.
		for i, g := range combined.Groups {
			parts := make([]string, 0, len(g.Parts))
			for _, pid := range g.Parts {
				if inLayout[pid] {
					parts = append(parts, pid)
				}
			}
			combined.Groups[i].Parts = parts
		}
	}

	state := &turnaroundBuildState{
		canvasW:       canvasW,
		canvasH:       canvasH,
		layout:        layout,
		baked:         baked,
		partRoles:     partRoles,
		leftGroupName: leftGroupName,
	}
	return combined, state, report, plan, nil
}

func collectTurnaroundAssets(
	ctx context.Context,
	rev *Revision,
	rig *InochiRig,
	roleOverrides map[string]string,
	bakeTextures bool,
) ([]turnaroundPartAsset, error) {
	if err := rev.checkDrawingIndex(); err != nil {
		return nil, fmt.Errorf("E_STALE: %w", err)
	}
	layout, err := rev.resolveMotion()
	if err != nil {
		return nil, err
	}
	if len(layout.drawings) == 0 {
		return nil, nil
	}

	vis := filterRestingMotionDrawings(rev, layout, rig)
	// Fallback to all drawings if every drawing was filtered as hidden.
	useAll := true
	for _, d := range layout.drawings {
		if !vis.hiddenSet[d.part.ID] {
			useAll = false
			break
		}
	}

	paramDeformsByPart := extractAllParamDeforms(rig)
	pass := rasterPass{scale: 1}
	assets := make([]turnaroundPartAsset, 0, len(layout.drawings))

	for _, d := range layout.drawings {
		part := d.part
		if !useAll && vis.hiddenSet[part.ID] {
			continue
		}

		var bounds image.Rectangle
		var baked bakedInochiPart
		haveBaked := false
		if rig.Rest != nil {
			if r, ok := rig.Rest[part.ID]; ok {
				bounds = r.rect(1)
			}
		}
		if bounds.Empty() || bakeTextures {
			rgba, rerr := renderMotionTexture(ctx, *rev, d, &pass, nil)
			if rerr != nil {
				return nil, rerr
			}
			ab := alphaBounds(rgba)
			if ab.Empty() {
				continue
			}
			if bounds.Empty() {
				bounds = ab
			}
			if !ab.In(bounds) {
				bounds = bounds.Union(ab)
			}
			if bakeTextures {
				bp, berr := premultiplyAndEncodePart(ctx, rgba, bounds)
				if berr != nil {
					return nil, berr
				}
				baked = bp
				haveBaked = true
			}
		}
		if bounds.Empty() {
			continue
		}

		grid, hasGrid := rig.Meshes[part.ID]
		if !hasGrid {
			grid = InochiGrid{Columns: 4, Rows: 4}
		}
		verts, tris := extractMeshVertsTris(grid, bounds)

		role := ""
		if roleOverrides != nil {
			role = roleOverrides[part.ID]
		}
		if role == "" {
			role = vis.partRoles[part.ID]
		}
		if role == "" {
			role = classifyRevisionPartRole(part.Name, "", nil)
		}

		var skinPtr *skeleton.PartSkin
		if rig.Skeleton != nil && rig.Skeleton.Skin != nil {
			if sk, ok := rig.Skeleton.Skin[part.ID]; ok {
				copied := sk
				skinPtr = &copied
			}
		}

		assets = append(assets, turnaroundPartAsset{
			view: turnaround.PartView{
				ID:           part.ID,
				Name:         part.Name,
				Role:         role,
				RestVerts:    verts,
				Tris:         tris,
				ParamDeforms: paramDeformsByPart[part.ID],
				Skin:         skinPtr,
			},
			origID:    part.ID,
			name:      part.Name,
			bounds:    bounds,
			drawing:   d,
			rev:       rev,
			grid:      cloneInochiGrid(grid),
			role:      role,
			baked:     baked,
			haveBaked: haveBaked,
		})
	}
	return assets, nil
}

// turnaroundHandoffFade is how many degrees either side of a part's cutover
// the two views cross-fade over, so a turn reads as a turn instead of a cut.
const turnaroundHandoffFade = 18.0

// handoffRamp returns the opacity a view has at a yaw angle when its part
// fades out (or in) across the window around the cutover.
func handoffRamp(yaw, cut float64) float32 {
	v := (cut + turnaroundHandoffFade - math.Abs(yaw)) / (2 * turnaroundHandoffFade)
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return float32(v)
}

func sideHandoffRamp(yaw, cut float64) float32 {
	if yaw == 0 {
		return 0
	}
	v := (math.Abs(yaw) - (cut - turnaroundHandoffFade)) / (2 * turnaroundHandoffFade)
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return float32(v)
}

func collectTurnaroundYawKeys(entries []turnaround.HandoffEntry, mirrorLeft bool) []float32 {
	keySet := map[float64]bool{0: true, 90: true}
	if mirrorLeft {
		keySet[-90] = true
	}
	for _, e := range entries {
		c := e.CutoverYawDeg
		if c > 0 && c < 90 {
			for _, k := range []float64{c - turnaroundHandoffFade, c, c + turnaroundHandoffFade} {
				if k <= 0 || k >= 90 {
					continue
				}
				keySet[k] = true
				if mirrorLeft {
					keySet[-k] = true
				}
			}
		}
	}
	vals := make([]float64, 0, len(keySet))
	for k := range keySet {
		vals = append(vals, k)
	}
	sort.Float64s(vals)
	out := make([]float32, len(vals))
	for i, v := range vals {
		out[i] = float32(v)
	}
	return out
}

// skinRootBone returns the bone a skin hangs from: the one whose parent is
// not itself driven by the same skin.
func skinRootBone(sk *skeleton.Skeleton, skin skeleton.PartSkin) (string, bool) {
	used := map[string]bool{}
	for _, v := range skin.Vertices {
		for _, w := range v.Weights {
			used[w.Bone] = true
		}
	}
	for name := range used {
		bone, ok := sk.BoneByName(name)
		if !ok || bone.Parent == "" || !used[bone.Parent] {
			return name, true
		}
	}
	return "", false
}

func patchCompositeScaleX(inpBytes []byte, nodeName string, scaleX float64) ([]byte, error) {
	const header = "TRNSRTS\x00"
	if len(inpBytes) < len(header)+4 || string(inpBytes[:len(header)]) != header {
		return nil, errors.New("turnaround: invalid INP header for mirror patch")
	}
	jsonLen := int(binary.BigEndian.Uint32(inpBytes[len(header) : len(header)+4]))
	jsonStart := len(header) + 4
	if jsonLen < 0 || jsonLen > len(inpBytes)-jsonStart {
		return nil, errors.New("turnaround: truncated INP JSON payload for mirror patch")
	}
	jsonEnd := jsonStart + jsonLen
	var doc map[string]any
	if err := json.Unmarshal(inpBytes[jsonStart:jsonEnd], &doc); err != nil {
		return nil, fmt.Errorf("turnaround: parse INP JSON for mirror patch: %w", err)
	}
	root, _ := doc["nodes"].(map[string]any)
	found := false
	var walk func(node map[string]any)
	walk = func(node map[string]any) {
		if node == nil || found {
			return
		}
		name, _ := node["name"].(string)
		typ, _ := node["type"].(string)
		if name == nodeName && (typ == "Node" || typ == "Composite") {
			tr, ok := node["transform"].(map[string]any)
			if !ok {
				tr = map[string]any{}
				node["transform"] = tr
			}
			tr["scale"] = []any{scaleX, 1.0}
			found = true
			return
		}
		children, _ := node["children"].([]any)
		for _, ch := range children {
			if cm, ok := ch.(map[string]any); ok {
				walk(cm)
			}
		}
	}
	walk(root)
	if !found {
		return nil, fmt.Errorf("turnaround: view group %q not found in INP", nodeName)
	}
	patchedJSON, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("turnaround: encode patched INP JSON: %w", err)
	}
	var out bytes.Buffer
	out.Grow(len(header) + 4 + len(patchedJSON) + (len(inpBytes) - jsonEnd))
	out.WriteString(header)
	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(patchedJSON)))
	out.Write(lenBuf[:])
	out.Write(patchedJSON)
	out.Write(inpBytes[jsonEnd:])
	return out.Bytes(), nil
}

// ----------------------------------------------------------------------------
// 2. GenerateSideGuideForRevision
// ----------------------------------------------------------------------------

// GenerateSideGuideForRevision extracts resting-visible MotionPart (or Layer)
// bounds, semantic roles, palette tokens, and part colors from frontRev,
// runs sideguide.Generate, and renders the visual scaffold via sideguide.RenderGuidePNG.
func GenerateSideGuideForRevision(
	ctx context.Context,
	frontRev *Revision,
	opts sideguide.GuideInput,
) (*sideguide.GuideResult, *image.NRGBA, error) {
	if frontRev == nil {
		return nil, nil, errors.New("E_SCHEMA: frontRev is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}

	input := sideguide.GuideInput{
		CanvasWidth:  opts.CanvasWidth,
		CanvasHeight: opts.CanvasHeight,
		Facing:       opts.Facing,
		PartBounds:   make(map[string][4]float64),
		PartRoles:    make(map[string]string),
		PartColors:   make(map[string]string),
		Palette:      make(map[string]string),
	}
	if input.CanvasWidth <= 0 {
		input.CanvasWidth = frontRev.Width
	}
	if input.CanvasHeight <= 0 {
		input.CanvasHeight = frontRev.Height
	}
	for k, v := range frontRev.Brief.Palette {
		input.Palette[k] = v
	}
	for k, v := range opts.Palette {
		input.Palette[k] = v
	}

	// Build mark -> color lookup for representative part color inference.
	markColor := make(map[string]string)
	for _, layer := range frontRev.Layers {
		for _, mark := range layer.Marks {
			if strings.TrimSpace(mark.Color) != "" {
				markColor[mark.ID] = mark.Color
			}
		}
	}

	// Prefer resting-visible MotionParts when available; fallback to non-reference Layers.
	extracted := false
	if len(frontRev.MotionParts) > 0 {
		if layout, err := frontRev.resolveMotion(); err == nil && len(layout.drawings) > 0 {
			vis := filterRestingMotionDrawings(frontRev, layout, frontRev.Rig)
			pass := rasterPass{scale: 1}
			for _, d := range layout.drawings {
				part := d.part
				if vis.hiddenSet[part.ID] {
					continue
				}
				var b image.Rectangle
				if frontRev.Rig != nil && frontRev.Rig.Rest != nil {
					if r, ok := frontRev.Rig.Rest[part.ID]; ok {
						b = r.rect(1)
					}
				}
				if b.Empty() {
					rgba, rerr := renderMotionTexture(ctx, *frontRev, d, &pass, nil)
					if rerr != nil {
						return nil, nil, rerr
					}
					b = alphaBounds(rgba)
				}
				if b.Empty() {
					continue
				}
				extracted = true
				input.PartBounds[part.ID] = [4]float64{float64(b.Min.X), float64(b.Min.Y), float64(b.Max.X), float64(b.Max.Y)}
				role := vis.partRoles[part.ID]
				if role == "" {
					role = classifyRevisionPartRole(part.Name, "", nil)
				}
				input.PartRoles[part.ID] = role
				for _, mid := range part.Marks {
					if c := markColor[mid]; c != "" {
						input.PartColors[part.ID] = c
						break
					}
				}
			}
		}
	}

	if !extracted {
		for _, layer := range frontRev.Layers {
			if layer.ReferenceOnly || layer.Hidden {
				continue
			}
			rgba, err := renderLayerIsolatedAtScale(ctx, *frontRev, layer.ID, 1)
			if err != nil {
				return nil, nil, err
			}
			b := alphaBounds(rgba)
			if b.Empty() {
				continue
			}
			input.PartBounds[layer.ID] = [4]float64{float64(b.Min.X), float64(b.Min.Y), float64(b.Max.X), float64(b.Max.Y)}
			input.PartRoles[layer.ID] = classifyRevisionPartRole(layer.Name, "", nil)
			for _, m := range layer.Marks {
				if strings.TrimSpace(m.Color) != "" {
					input.PartColors[layer.ID] = m.Color
					break
				}
			}
		}
	}

	// Honor any explicit caller overrides.
	for k, v := range opts.PartBounds {
		input.PartBounds[k] = v
	}
	for k, v := range opts.PartRoles {
		input.PartRoles[k] = v
	}
	for k, v := range opts.PartColors {
		input.PartColors[k] = v
	}

	result, err := sideguide.Generate(input)
	if err != nil {
		return nil, nil, err
	}
	img, err := sideguide.RenderGuidePNG(result)
	if err != nil {
		return nil, nil, err
	}
	return result, img, nil
}

// ----------------------------------------------------------------------------
// 3. BuildCorrespondentMeshForRevisions
// ----------------------------------------------------------------------------

// BuildCorrespondentMeshForRevisions rasterizes srcPartID from srcRev and
// dstPartID from dstRev (matching MotionPart or Layer by ID or Name), builds an
// isomorphic correspondent mesh via corrmesh.BuildFromImages, and renders a
// view-morph preview at morphT (defaults to 0.5 when negative/out-of-range/NaN).
func BuildCorrespondentMeshForRevisions(
	ctx context.Context,
	srcRev, dstRev *Revision,
	srcPartID, dstPartID string,
	opts corrmesh.Options,
	morphT float64,
	outW, outH int,
) (*corrmesh.CorrespondentMesh, *image.NRGBA, error) {
	if srcRev == nil || dstRev == nil {
		return nil, nil, errors.New("E_SCHEMA: srcRev and dstRev are required")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	srcImg, err := rasterizePartOrLayer(ctx, srcRev, srcPartID)
	if err != nil {
		return nil, nil, fmt.Errorf("corrmesh: source %q: %w", srcPartID, err)
	}
	dstImg, err := rasterizePartOrLayer(ctx, dstRev, dstPartID)
	if err != nil {
		return nil, nil, fmt.Errorf("corrmesh: target %q: %w", dstPartID, err)
	}

	if math.IsNaN(morphT) || math.IsInf(morphT, 0) || morphT < 0 || morphT > 1 {
		morphT = 0.5
	}
	if outW <= 0 {
		outW = max(srcRev.Width, dstRev.Width)
	}
	if outH <= 0 {
		outH = max(srcRev.Height, dstRev.Height)
	}

	pair, err := corrmesh.BuildFromImages(srcImg, dstImg, opts)
	if err != nil {
		return nil, nil, err
	}
	preview, err := corrmesh.RenderViewMorphPreview(srcImg, dstImg, pair, morphT, outW, outH)
	if err != nil {
		return nil, nil, err
	}
	return pair, preview, nil
}

func rasterizePartOrLayer(ctx context.Context, rev *Revision, idOrName string) (*image.NRGBA, error) {
	target := strings.TrimSpace(idOrName)
	if target == "" {
		return nil, errors.New("empty part/layer identifier")
	}
	if len(rev.MotionParts) > 0 {
		if layout, err := rev.resolveMotion(); err == nil {
			pass := rasterPass{scale: 1}
			for _, d := range layout.drawings {
				if d.part.ID == target || strings.EqualFold(d.part.Name, target) {
					return renderMotionTexture(ctx, *rev, d, &pass, nil)
				}
			}
		}
	}
	for _, layer := range rev.Layers {
		if layer.ID == target || strings.EqualFold(layer.Name, target) {
			return renderLayerIsolatedAtScale(ctx, *rev, layer.ID, 1)
		}
	}
	return nil, fmt.Errorf("part or layer %q not found", idOrName)
}

// ----------------------------------------------------------------------------
// 4. AdaptiveRemeshRig
// ----------------------------------------------------------------------------

// AdaptiveRemeshRig runs strain-hotspot adaptive remeshing (internal/adaptmesh)
// on each matching deformable part in rig (or all deformable parts when
// partFilter is empty), writes validated InochiTopology meshes, resampled
// parameter deformations, and transferred skin weights back onto a cloned rig,
// and refreshes rest_v1 bindings when rev and rig.Rest are present.
func AdaptiveRemeshRig(
	ctx context.Context,
	rev *Revision,
	rig *InochiRig,
	opts adaptmesh.Options,
	partFilter []string,
) (*InochiRig, *adaptmesh.BatchReport, error) {
	if rig == nil {
		return nil, nil, errors.New("E_INOCHI_RIG: nil rig")
	}
	if ctx == nil {
		ctx = context.Background()
	}

	out, err := deepCloneInochiRig(rig)
	if err != nil {
		return nil, nil, err
	}
	if len(out.Meshes) == 0 {
		return out, &adaptmesh.BatchReport{}, nil
	}

	filterSet := make(map[string]bool, len(partFilter))
	for _, f := range partFilter {
		if trimmed := strings.TrimSpace(f); trimmed != "" {
			filterSet[trimmed] = true
		}
	}

	partBounds := make(map[string]image.Rectangle)
	partNames := make(map[string]string)
	if rev != nil {
		if layout, err := rev.resolveMotion(); err == nil {
			pass := rasterPass{scale: 1}
			for _, d := range layout.drawings {
				partNames[d.part.ID] = d.part.Name
				if out.Rest != nil {
					if r, ok := out.Rest[d.part.ID]; ok {
						partBounds[d.part.ID] = r.rect(1)
						continue
					}
				}
				if rgba, rerr := renderMotionTexture(ctx, *rev, d, &pass, nil); rerr == nil {
					if b := alphaBounds(rgba); !b.Empty() {
						partBounds[d.part.ID] = b
					}
				}
			}
		}
	}

	partIDs := make([]string, 0, len(out.Meshes))
	for pid := range out.Meshes {
		if len(filterSet) > 0 && !filterSet[pid] && !filterSet[partNames[pid]] {
			continue
		}
		partIDs = append(partIDs, pid)
	}
	sort.Strings(partIDs)

	batch := &adaptmesh.BatchReport{
		Parts: make([]adaptmesh.RemeshPartResult, 0, len(partIDs)),
	}
	paramDeforms := extractAllParamDeforms(out)

	for _, pid := range partIDs {
		grid := out.Meshes[pid]
		bounds := partBounds[pid]
		if bounds.Empty() {
			w, h := 100, 100
			if rev != nil && rev.Width > 0 && rev.Height > 0 {
				w, h = rev.Width, rev.Height
			}
			bounds = image.Rect(0, 0, w, h)
		}

		verts, tris := extractMeshVertsTris(grid, bounds)
		if len(verts) < 3 || len(tris) == 0 {
			continue
		}

		var skinPtr *skeleton.PartSkin
		if out.Skeleton != nil && out.Skeleton.Skin != nil {
			if sk, ok := out.Skeleton.Skin[pid]; ok {
				cp := sk
				skinPtr = &cp
			}
		}

		src := rigtransfer.PartSource{
			Name:         pid,
			RestVerts:    verts,
			Tris:         tris,
			ParamDeforms: paramDeforms[pid],
			Skin:         skinPtr,
		}
		res, err := adaptmesh.AdaptiveRemeshPart(src, opts)
		if err != nil {
			return nil, nil, fmt.Errorf("adaptmesh: part %q: %w", pid, err)
		}

		topo, err := buildInochiTopologyFromMesh(res.RestVerts, res.UVs, res.Tris, bounds)
		if err != nil {
			return nil, nil, fmt.Errorf("adaptmesh: part %q topology: %w", pid, err)
		}
		out.Meshes[pid] = InochiGrid{Topology: topo}

		// Write resampled parameter deformations back onto matching parameters.
		for pi := range out.Parameters {
			p := &out.Parameters[pi]
			pKey := p.ID
			if pKey == "" {
				pKey = p.Name
			}
			transferred, ok := res.ParamDeforms[pKey]
			if !ok {
				transferred, ok = res.ParamDeforms[p.Name]
			}
			if !ok {
				continue
			}
			for di := range p.Deformations {
				if p.Deformations[di].PartID != pid {
					continue
				}
				if len(transferred) == len(p.Deformations[di].Offsets) {
					p.Deformations[di].Offsets = float64DeformsToFloat32(transferred)
				}
			}
		}

		if res.Skin != nil && out.Skeleton != nil {
			if out.Skeleton.Skin == nil {
				out.Skeleton.Skin = make(map[string]skeleton.PartSkin)
			}
			out.Skeleton.Skin[pid] = *res.Skin
		}

		batch.Parts = append(batch.Parts, *res)
		batch.TotalBeforeVerts += res.BeforeVerts
		batch.TotalAfterVerts += res.AfterVerts
		batch.TotalRepairedFolds += res.RepairedFolds
		if res.MaxErrorPx > batch.MaxErrorPx {
			batch.MaxErrorPx = res.MaxErrorPx
		}
	}

	if batch.TotalBeforeVerts > 0 {
		batch.OverallReductionRatio = float64(batch.TotalBeforeVerts-batch.TotalAfterVerts) / float64(batch.TotalBeforeVerts)
	}

	if rev != nil && rig.Rest != nil && len(batch.Parts) > 0 {
		out.Rest = nil
		rebound, err := rev.BindInochiRig(ctx, *out)
		if err != nil {
			return nil, nil, err
		}
		out = rebound
	}
	return out, batch, nil
}

func buildInochiTopologyFromMesh(verts, uvs [][2]float64, tris [][3]int, bounds image.Rectangle) (*InochiTopology, error) {
	n := len(verts)
	if n < 3 || n > adaptmesh.MaxMeshVertices || len(tris) == 0 || len(tris) > adaptmesh.MaxMeshTriangles {
		return nil, fmt.Errorf("invalid mesh counts: verts=%d tris=%d", n, len(tris))
	}
	w := float64(bounds.Dx())
	h := float64(bounds.Dy())
	if w <= 0 {
		w = 1
	}
	if h <= 0 {
		h = 1
	}

	xy := make([]float64, n*2)
	uv := make([]float64, n*2)
	for i := 0; i < n; i++ {
		nx := clamp01((verts[i][0] - float64(bounds.Min.X)) / w)
		ny := clamp01((verts[i][1] - float64(bounds.Min.Y)) / h)
		xy[2*i] = nx
		xy[2*i+1] = ny
		if i < len(uvs) {
			uv[2*i] = clamp01(uvs[i][0])
			uv[2*i+1] = clamp01(uvs[i][1])
		} else {
			uv[2*i] = nx
			uv[2*i+1] = ny
		}
	}

	indices := make([]int, 0, len(tris)*3)
	for _, tri := range tris {
		a, b, c := tri[0], tri[1], tri[2]
		if a < 0 || a >= n || b < 0 || b >= n || c < 0 || c >= n {
			continue
		}
		area := (xy[2*b]-xy[2*a])*(xy[2*c+1]-xy[2*a+1]) - (xy[2*b+1]-xy[2*a+1])*(xy[2*c]-xy[2*a])
		if area > 0 {
			// InochiTopology requires negative signed area in normalized XY (screen-down +Y).
			b, c = c, b
		}
		indices = append(indices, a, b, c)
	}

	topo := &InochiTopology{
		XY:      xy,
		UV:      uv,
		Indices: indices,
	}
	if err := topo.validate(); err != nil {
		return nil, err
	}
	return topo, nil
}

// ----------------------------------------------------------------------------
// 5. RunRigDoctorOnRevision
// ----------------------------------------------------------------------------

// RunRigDoctorOnRevision runs a unified multi-angle rig sweep & auto-repair
// (internal/rigdoctor) across mesh deformations, pendulums, turnaround handoff
// channels, and optional occlusion bleed, applying repaired data back onto a
// cloned InochiRig when opts.Fix is true.
func RunRigDoctorOnRevision(
	ctx context.Context,
	rev *Revision,
	rig *InochiRig,
	opts rigdoctor.DoctorOptions,
) (*InochiRig, *rigdoctor.DoctorReport, error) {
	if rev == nil {
		return nil, nil, errors.New("E_SCHEMA: nil revision")
	}
	if rig == nil {
		return nil, nil, errors.New("E_INOCHI_RIG: nil rig")
	}
	if ctx == nil {
		ctx = context.Background()
	}

	out, err := deepCloneInochiRig(rig)
	if err != nil {
		return nil, nil, err
	}
	if err := rev.checkDrawingIndex(); err != nil {
		return nil, nil, fmt.Errorf("E_STALE: %w", err)
	}
	layout, err := rev.resolveMotion()
	if err != nil {
		return nil, nil, err
	}

	vis := filterRestingMotionDrawings(rev, layout, out)
	deformsByPart := extractAllParamDeforms(out)
	pass := rasterPass{scale: 1}

	input := rigdoctor.DoctorInput{
		Bounds: make(map[string][4]float64, len(layout.drawings)),
		Roles:  make(map[string]string, len(layout.drawings)),
	}

	partNameByID := make(map[string]string, len(layout.drawings))
	for _, d := range layout.drawings {
		part := d.part
		partNameByID[part.ID] = part.Name
		var b image.Rectangle
		var rgba *image.NRGBA
		if out.Rest != nil {
			if r, ok := out.Rest[part.ID]; ok {
				b = r.rect(1)
			}
		}
		if b.Empty() || opts.SynthesizeBleed {
			img, rerr := renderMotionTexture(ctx, *rev, d, &pass, nil)
			if rerr != nil {
				return nil, nil, rerr
			}
			rgba = img
			if b.Empty() {
				b = alphaBounds(img)
			}
		}
		if b.Empty() {
			continue
		}

		bf := [4]float64{float64(b.Min.X), float64(b.Min.Y), float64(b.Max.X), float64(b.Max.Y)}
		role := vis.partRoles[part.ID]
		if role == "" {
			role = classifyRevisionPartRole(part.Name, "", nil)
		}
		input.Bounds[part.ID] = bf
		input.Roles[part.ID] = role

		grid, hasGrid := out.Meshes[part.ID]
		var verts [][2]float64
		var tris [][3]int
		if hasGrid {
			verts, tris = extractMeshVertsTris(grid, b)
		}
		input.Parts = append(input.Parts, rigdoctor.PartInput{
			ID:           part.ID,
			Name:         part.Name,
			Role:         role,
			RestVerts:    verts,
			Tris:         tris,
			ParamDeforms: deformsByPart[part.ID],
			Image:        rgba,
			Bounds:       bf,
		})
	}

	paramByKey := make(map[string]InochiParameter, len(out.Parameters)*2)
	for _, p := range out.Parameters {
		if p.ID != "" {
			paramByKey[p.ID] = p
		}
		paramByKey[p.Name] = p
	}
	requestedAngles := make(map[string]float64, len(out.Pendulums))
	for _, p := range out.Pendulums {
		if len(p.Anchor) != 2 || p.Length <= 0 {
			continue
		}
		pivot := [2]float64{float64(p.Anchor[0]), float64(p.Anchor[1])}
		gravDir := 1.0
		if p.Gravity < 0 {
			gravDir = -1.0
		}
		fractions := []float64{0.35, 0.55, 0.75, 0.9, 1.0}
		samples := make([][2]float64, len(fractions))
		for fi, frac := range fractions {
			samples[fi] = [2]float64{pivot[0], pivot[1] + gravDir*float64(p.Length)*frac}
		}
		reqDeg := estimatePendulumSwingDeg(p, paramByKey, 45.0)
		requestedAngles[p.ID] = reqDeg
		input.Pendulums = append(input.Pendulums, rigdoctor.PendulumInput{
			ID:                   p.ID,
			Name:                 p.Name,
			ParameterID:          p.Parameter,
			Pivot:                pivot,
			SamplePoints:         samples,
			RequestedMaxAngleDeg: reqDeg,
			ParticleRadius:       4.0,
		})
	}

	// Detect turnaround yaw handoff channels if present.
	yawIdx, yawHandoffs := detectTurnaroundHandoffs(out, input.Roles)
	input.TurnaroundHandoffs = yawHandoffs

	report, repaired, err := rigdoctor.RunDoctor(input, opts)
	if err != nil {
		return nil, nil, err
	}

	if opts.Fix && repaired != nil {
		// Write repaired mesh deformations back into out.Parameters.
		if len(repaired.RepairedDeforms) > 0 {
			for pi := range out.Parameters {
				p := &out.Parameters[pi]
				pKey := p.ID
				if pKey == "" {
					pKey = p.Name
				}
				for di := range p.Deformations {
					pid := p.Deformations[di].PartID
					pMap, ok := repaired.RepairedDeforms[pid]
					if !ok {
						continue
					}
					fixed, ok := pMap[pKey]
					if !ok {
						fixed, ok = pMap[p.Name]
					}
					if ok && len(fixed) == len(p.Deformations[di].Offsets) {
						p.Deformations[di].Offsets = float64DeformsToFloat32(fixed)
					}
				}
			}
		}

		// Clamp pendulum gains/output scales to safe angles.
		if opts.ClampCollisions && len(repaired.ClampedPendulums) > 0 {
			for i := range out.Pendulums {
				p := &out.Pendulums[i]
				safeDeg, ok := repaired.ClampedPendulums[p.ID]
				if !ok {
					continue
				}
				reqDeg := requestedAngles[p.ID]
				if reqDeg > 0 && safeDeg < reqDeg {
					ratio := clampSkel(safeDeg/reqDeg, 0, 1)
					p.Gain = float32(float64(p.Gain) * ratio)
					if p.OutputScale != nil {
						p.OutputScale[0] *= ratio
						p.OutputScale[1] *= ratio
					}
				}
			}
		}

		// Apply repaired Stepped turnaround handoff channels back onto Turnaround::Yaw.
		if opts.FixGhosting && yawIdx >= 0 && len(repaired.FixedHandoffs) > 0 {
			applyFixedHandoffsToYawParam(&out.Parameters[yawIdx], repaired.FixedHandoffs)
		}
	}

	return out, report, nil
}

func detectTurnaroundHandoffs(rig *InochiRig, roles map[string]string) (int, []turnaround.HandoffEntry) {
	yawIdx := -1
	for i, p := range rig.Parameters {
		if strings.Contains(strings.ToLower(p.Name), "turnaround") && strings.Contains(strings.ToLower(p.Name), "yaw") {
			yawIdx = i
			break
		}
	}
	if yawIdx < 0 {
		return -1, nil
	}
	p := rig.Parameters[yawIdx]
	keys := p.Keys
	if len(keys) == 0 {
		keys = []float32{-1, 0, 1}
	}
	var entries []turnaround.HandoffEntry
	for _, ch := range p.Channels {
		if ch.Property != "opacity" || len(ch.Values) != len(keys) {
			continue
		}
		// Only inspect non-negative [0, 90] opacity drop curves as front handoff candidates.
		interp := ch.InterpolateMode
		if interp == "" {
			interp = p.InterpolateMode
		}
		if interp == "" {
			interp = turnaround.InterpLinear
		}
		fKeys := make([]turnaround.VisibilityKey, 0, len(keys))
		sKeys := make([]turnaround.VisibilityKey, 0, len(keys))
		for i, k := range keys {
			if k < 0 {
				continue
			}
			v := float64(ch.Values[i])
			fKeys = append(fKeys, turnaround.VisibilityKey{YawDeg: float64(k), Opacity: v, Interp: interp})
			sKeys = append(sKeys, turnaround.VisibilityKey{YawDeg: float64(k), Opacity: 1 - v, Interp: interp})
		}
		if len(fKeys) < 2 {
			continue
		}
		role := roles[ch.PartID]
		if role == "" {
			role = "face"
		}
		entries = append(entries, turnaround.HandoffEntry{
			Role:                role,
			PartID:              ch.PartID,
			CutoverYawDeg:       turnaround.DefaultHandoffYawDeg,
			FrontVisibilityKeys: fKeys,
			SideVisibilityKeys:  sKeys,
		})
	}
	return yawIdx, entries
}

func applyFixedHandoffsToYawParam(p *InochiParameter, fixed []turnaround.HandoffEntry) {
	byPart := make(map[string]turnaround.HandoffEntry, len(fixed))
	for _, e := range fixed {
		byPart[e.PartID] = e
	}
	keys := p.Keys
	if len(keys) == 0 {
		keys = []float32{-1, 0, 1}
	}
	for ci := range p.Channels {
		ch := &p.Channels[ci]
		if ch.Property != "opacity" || len(ch.Values) != len(keys) {
			continue
		}
		e, ok := byPart[ch.PartID]
		if !ok {
			continue
		}
		ch.InterpolateMode = turnaround.InterpStepped
		for i, k := range keys {
			ch.Values[i] = float32(turnaround.EvalVisibilityKeys(e.FrontVisibilityKeys, float64(k)))
		}
	}
}

// ----------------------------------------------------------------------------
// Shared Geometry & Rig Helpers
// ----------------------------------------------------------------------------

func extractMeshVertsTris(grid InochiGrid, bounds image.Rectangle) ([][2]float64, [][3]int) {
	m := grid.mesh(float64(bounds.Min.X), float64(bounds.Min.Y), float64(bounds.Max.X), float64(bounds.Max.Y))
	n := len(m.Vertices) / 2
	verts := make([][2]float64, n)
	for i := 0; i < n; i++ {
		verts[i] = [2]float64{m.Vertices[2*i], m.Vertices[2*i+1]}
	}
	tris := make([][3]int, len(m.Indices)/3)
	for i := 0; i < len(tris); i++ {
		tris[i] = [3]int{m.Indices[3*i], m.Indices[3*i+1], m.Indices[3*i+2]}
	}
	return verts, tris
}

func extractAllParamDeforms(rig *InochiRig) map[string]map[string][][][2]float64 {
	res := make(map[string]map[string][][][2]float64)
	if rig == nil {
		return res
	}
	for _, p := range rig.Parameters {
		pKey := p.ID
		if pKey == "" {
			pKey = p.Name
		}
		for _, d := range p.Deformations {
			keys := make([][][2]float64, len(d.Offsets))
			for ki, frame := range d.Offsets {
				pts := make([][2]float64, len(frame))
				for vi, off := range frame {
					if len(off) >= 2 {
						pts[vi] = [2]float64{float64(off[0]), float64(off[1])}
					}
				}
				keys[ki] = pts
			}
			if res[d.PartID] == nil {
				res[d.PartID] = make(map[string][][][2]float64)
			}
			res[d.PartID][pKey] = keys
		}
	}
	return res
}

func float64DeformsToFloat32(src [][][2]float64) [][][]float32 {
	out := make([][][]float32, len(src))
	for ki, frame := range src {
		f := make([][]float32, len(frame))
		for vi, off := range frame {
			f[vi] = []float32{
				clampFloat32(off[0], -MaxCanvasDimension, MaxCanvasDimension),
				clampFloat32(off[1], -MaxCanvasDimension, MaxCanvasDimension),
			}
		}
		out[ki] = f
	}
	return out
}

func cloneDeformOffsets(src [][][]float32) [][][]float32 {
	out := make([][][]float32, len(src))
	for ki, frame := range src {
		f := make([][]float32, len(frame))
		for vi, off := range frame {
			f[vi] = append([]float32(nil), off...)
		}
		out[ki] = f
	}
	return out
}

func cloneInochiGrid(g InochiGrid) InochiGrid {
	out := InochiGrid{Columns: g.Columns, Rows: g.Rows}
	if g.Topology != nil {
		out.Topology = &InochiTopology{
			XY:      append([]float64(nil), g.Topology.XY...),
			UV:      append([]float64(nil), g.Topology.UV...),
			Indices: append([]int(nil), g.Topology.Indices...),
		}
	}
	return out
}

func cloneSingleParamForSideIDs(p InochiParameter, rightIDMap, leftIDMap map[string]string) InochiParameter {
	out := InochiParameter{
		ID:              p.ID,
		Name:            p.Name,
		MergeMode:       p.MergeMode,
		InterpolateMode: p.InterpolateMode,
		Keys:            append([]float32(nil), p.Keys...),
		KeysY:           append([]float32(nil), p.KeysY...),
	}
	if p.Default != nil {
		d := *p.Default
		out.Default = &d
	}
	if p.DefaultY != nil {
		d := *p.DefaultY
		out.DefaultY = &d
	}
	for _, ch := range p.Channels {
		if rid, ok := rightIDMap[ch.PartID]; ok {
			out.Channels = append(out.Channels, InochiChannel{
				PartID:          rid,
				Property:        ch.Property,
				Values:          append([]float32(nil), ch.Values...),
				InterpolateMode: ch.InterpolateMode,
			})
		}
		if lid, ok := leftIDMap[ch.PartID]; ok {
			vals := append([]float32(nil), ch.Values...)
			if strings.Contains(strings.ToLower(p.Name), "gazex") && ch.Property == "translate_x" {
				for i := range vals {
					vals[i] = -vals[i]
				}
			}
			out.Channels = append(out.Channels, InochiChannel{
				PartID:          lid,
				Property:        ch.Property,
				Values:          vals,
				InterpolateMode: ch.InterpolateMode,
			})
		}
	}
	for _, d := range p.Deformations {
		if rid, ok := rightIDMap[d.PartID]; ok {
			out.Deformations = append(out.Deformations, InochiDeformation{
				PartID:          rid,
				Offsets:         cloneDeformOffsets(d.Offsets),
				InterpolateMode: d.InterpolateMode,
			})
		}
		if lid, ok := leftIDMap[d.PartID]; ok {
			out.Deformations = append(out.Deformations, InochiDeformation{
				PartID:          lid,
				Offsets:         cloneDeformOffsets(d.Offsets),
				InterpolateMode: d.InterpolateMode,
			})
		}
	}
	for _, tr := range p.Translations {
		if rid, ok := rightIDMap[tr.PartID]; ok {
			out.Translations = append(out.Translations, InochiTranslation{
				PartID:   rid,
				Negative: append([]float32(nil), tr.Negative...),
				Positive: append([]float32(nil), tr.Positive...),
			})
		}
		if lid, ok := leftIDMap[tr.PartID]; ok {
			neg := append([]float32(nil), tr.Negative...)
			pos := append([]float32(nil), tr.Positive...)
			if strings.Contains(strings.ToLower(p.Name), "gazex") && len(neg) == 2 && len(pos) == 2 {
				neg[0] = -neg[0]
				pos[0] = -pos[0]
			}
			out.Translations = append(out.Translations, InochiTranslation{
				PartID:   lid,
				Negative: neg,
				Positive: pos,
			})
		}
	}
	return out
}

func clampFloat32(v, lo, hi float64) float32 {
	if math.IsNaN(v) || v < lo {
		return float32(lo)
	}
	if v > hi {
		return float32(hi)
	}
	return float32(v)
}

// Keep unused slice helper reference clean for readability.
var _ = slices.Clone[[]int, int]
