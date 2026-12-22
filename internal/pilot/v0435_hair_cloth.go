package pilot

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"sort"
	"strings"
	"unicode"

	"dezirobroso/internal/collision2d"
	"dezirobroso/internal/foldshading"
	"dezirobroso/internal/physicspreset"
	"dezirobroso/internal/ribbonmesh"
	"dezirobroso/internal/rigtransfer"
	"dezirobroso/internal/skeleton"
	"dezirobroso/internal/windtunnel"
)

const (
	v0435PhysicsPrefix = "PhysicsPreset::"
)

// ============================================================================
// 1. Flow-Aligned Ribbon Mesh Generation
// ============================================================================

// RibbonMeshRigOptions configures GenerateRibbonMeshForRig.
type RibbonMeshRigOptions struct {
	PartIDs        []string            `json:"part_ids,omitempty"`
	RoleOverrides  map[string]string   `json:"role_overrides,omitempty"`
	Mesh           ribbonmesh.Options  `json:"mesh,omitempty"`
	AttachSkeleton bool                `json:"attach_skeleton,omitempty"`
	Transfer       rigtransfer.Options `json:"transfer,omitempty"`
}

// RibbonMeshPartReport summarizes ribbon mesh generation for a single part.
type RibbonMeshPartReport struct {
	PartID            string  `json:"part_id"`
	Name              string  `json:"name"`
	Role              string  `json:"role,omitempty"`
	VertexCount       int     `json:"vertex_count"`
	TriangleCount     int     `json:"triangle_count"`
	Rows              int     `json:"rows"`
	Cols              int     `json:"cols"`
	SpineLengthPx     float64 `json:"spine_length_px"`
	AspectRatio       float64 `json:"aspect_ratio"`
	TransferredParams int     `json:"transferred_params"`
	BonesAdded        int     `json:"bones_added"`
}

// RibbonMeshRigReport aggregates ribbon mesh generation stats across all processed parts.
type RibbonMeshRigReport struct {
	Parts           []RibbonMeshPartReport `json:"parts"`
	TotalVerts      int                    `json:"total_verts"`
	TotalTriangles  int                    `json:"total_triangles"`
	TotalBonesAdded int                    `json:"total_bones_added"`
	ParamsResampled int                    `json:"params_resampled"`
}

// GenerateRibbonMeshForRig generates flow-aligned quad-strip ribbon meshes for
// elongated hair, ribbon, cloth, skirt, sleeve, or tail parts, validates each
// InochiTopology, resamples any existing parameter deformations onto the new
// mesh via rigtransfer.TransferPart, optionally merges spine bones and skin
// weights into outRig.Skeleton, and refreshes rest_v1.
func GenerateRibbonMeshForRig(ctx context.Context, rev Revision, rig *InochiRig, opts RibbonMeshRigOptions) (*InochiRig, *RibbonMeshRigReport, error) {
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
		return nil, nil, motionError("", "ribbon mesh generation needs enabled motion parts")
	}

	out, err := cloneOrInitInochiRig(rig)
	if err != nil {
		return nil, nil, err
	}
	if out.Meshes == nil {
		out.Meshes = make(map[string]InochiGrid)
	}

	vis := filterRestingMotionDrawings(&rev, layout, out)
	selected, err := selectV0435TargetDrawings(layout, vis, opts.PartIDs, opts.RoleOverrides)
	if err != nil {
		return nil, nil, err
	}

	baseMeshOpts := normalizeRibbonMeshOpts(opts.Mesh)
	transferOpts := opts.Transfer
	if transferOpts.CageSamples == 0 && transferOpts.Method == "" {
		transferOpts = rigtransfer.DefaultOptions()
	}

	deformsByPart := extractAllParamDeforms(out)
	pass := rasterPass{scale: 1}
	report := &RibbonMeshRigReport{
		Parts: make([]RibbonMeshPartReport, 0, len(selected)),
	}

	existingBones := make(map[string]bool)
	if out.Skeleton != nil {
		for _, b := range out.Skeleton.Bones {
			existingBones[b.Name] = true
		}
	}

	for _, sel := range selected {
		d := sel.drawing
		partID := d.part.ID

		crop, cropImg, err := renderV0435PartCrop(ctx, rev, d, out, &pass)
		if err != nil {
			return nil, nil, err
		}
		if crop.Empty() || cropImg == nil {
			if sel.explicit {
				return nil, nil, motionError(partID, "cannot generate ribbon mesh for empty part texture")
			}
			continue
		}

		rmOpts := baseMeshOpts
		if !opts.AttachSkeleton {
			rmOpts.BoneCount = 0
		} else {
			if rmOpts.BoneCount <= 0 {
				rmOpts.BoneCount = ribbonmesh.DefaultOptions().BoneCount
			}
			if rmOpts.BonePrefix == "" || rmOpts.BonePrefix == "ribbon" {
				rmOpts.BonePrefix = "ribbon_" + v0435SanitizeID(partID)
			}
		}

		res, err := ribbonmesh.GenerateRibbonMesh(cropImg, rmOpts)
		if err != nil {
			if sel.explicit {
				return nil, nil, fmt.Errorf("E_INOCHI_RIG: ribbon mesh for %q: %w", partID, err)
			}
			continue
		}

		topo := &InochiTopology{
			XY:      append([]float64(nil), res.XY...),
			UV:      append([]float64(nil), res.UV...),
			Indices: append([]int(nil), res.Indices...),
		}
		if err := topo.validate(); err != nil {
			return nil, nil, fmt.Errorf("E_INOCHI_RIG: invalid ribbon topology for %q: %w", partID, err)
		}

		partReport := RibbonMeshPartReport{
			PartID:        partID,
			Name:          d.part.Name,
			Role:          sel.role,
			VertexCount:   len(res.RestVerts),
			TriangleCount: len(res.Tris),
			Rows:          res.Rows,
			Cols:          res.Cols,
			SpineLengthPx: res.Axis.TotalLengthPx,
			AspectRatio:   res.Axis.AspectRatio,
		}

		// Resample any existing parameter deformations onto the new ribbon mesh.
		if partDeforms := deformsByPart[partID]; len(partDeforms) > 0 {
			oldCrop := crop
			if out.Rest != nil {
				if r, ok := out.Rest[partID]; ok {
					rect := r.rect(1)
					if !rect.Empty() && rect.In(image.Rect(0, 0, rev.Width, rev.Height)) {
						oldCrop = rect
					}
				}
			}
			oldGrid, hasOldGrid := out.Meshes[partID]
			if !hasOldGrid {
				oldGrid = InochiGrid{Columns: 2, Rows: 2}
			}
			srcVerts, srcTris := extractMeshVertsTris(oldGrid, oldCrop)
			if len(srcVerts) >= 3 && len(srcTris) > 0 {
				filteredDeforms := make(map[string][][][2]float64, len(partDeforms))
				for pk, frames := range partDeforms {
					valid := len(frames) > 0
					for _, fr := range frames {
						if len(fr) != len(srcVerts) {
							valid = false
							break
						}
					}
					if valid {
						filteredDeforms[pk] = frames
					}
				}
				if len(filteredDeforms) > 0 {
					dstVerts := make([][2]float64, len(res.RestVerts))
					for i, v := range res.RestVerts {
						dstVerts[i] = [2]float64{
							float64(crop.Min.X) + v[0],
							float64(crop.Min.Y) + v[1],
						}
					}
					src := rigtransfer.PartSource{
						Name:         partID,
						RestVerts:    srcVerts,
						Tris:         ensureCCWTris(srcVerts, srcTris),
						ParamDeforms: filteredDeforms,
					}
					dst := rigtransfer.PartTarget{
						Name:      partID,
						RestVerts: dstVerts,
						Tris:      res.Tris,
					}
					tp, _, err := rigtransfer.TransferPart(src, dst, transferOpts)
					if err != nil {
						return nil, nil, fmt.Errorf("E_INOCHI_RIG: transfer deformations for %q: %w", partID, err)
					}
					resampled := applyTransferredDeformsToRig(out, partID, tp.ParamDeforms)
					partReport.TransferredParams = resampled
					report.ParamsResampled += resampled
				}
			}
		}

		// Replace mesh with custom ribbon topology (Columns and Rows must remain 0).
		out.Meshes[partID] = InochiGrid{Topology: topo}

		// Optionally merge generated spine bones & skin weights into out.Skeleton.
		if opts.AttachSkeleton && len(res.Bones) > 0 && res.Skin != nil {
			if out.Skeleton == nil {
				out.Skeleton = &skeleton.Skeleton{}
			}
			if out.Skeleton.Skin == nil {
				out.Skeleton.Skin = make(map[string]skeleton.PartSkin)
			}
			bones, skin := remapUniqueRibbonBones(res.Bones, *res.Skin, crop, existingBones)
			out.Skeleton.Bones = append(out.Skeleton.Bones, bones...)
			out.Skeleton.Skin[partID] = skin
			partReport.BonesAdded = len(bones)
			report.TotalBonesAdded += len(bones)
		}

		report.TotalVerts += partReport.VertexCount
		report.TotalTriangles += partReport.TriangleCount
		report.Parts = append(report.Parts, partReport)
	}

	if len(report.Parts) > 0 {
		refreshed, err := refreshV0435Rest(ctx, rev, out, layout, &pass)
		if err != nil {
			return nil, nil, err
		}
		out = refreshed
	}
	return out, report, nil
}

// ============================================================================
// 2. Semantic Material Physics Presets
// ============================================================================

// PhysicsPresetRigOptions configures ApplyPhysicsPresetToRig.
type PhysicsPresetRigOptions struct {
	PartIDs       []string                  `json:"part_ids,omitempty"`
	RoleOverrides map[string]string         `json:"role_overrides,omitempty"`
	Preset        string                    `json:"preset,omitempty"`
	Plan          physicspreset.PlanOptions `json:"plan,omitempty"`
	ParentID      string                    `json:"parent_id,omitempty"`
}

// ApplyPhysicsPresetToRig plans multi-stage S-curve pendulums with automatic
// bilateral L/R frequency detuning via physicspreset.BuildMultiStagePlan,
// idempotently replaces prior preset pendulums/parameters for the selected
// parts, emits stock Inochi2D Linear-interpolated sway deformations with
// strictly pinned root rows, and refreshes rest_v1.
func ApplyPhysicsPresetToRig(ctx context.Context, rev Revision, rig *InochiRig, opts PhysicsPresetRigOptions) (*InochiRig, *physicspreset.PhysicsPlan, error) {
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
		return nil, nil, motionError("", "physics preset application needs enabled motion parts")
	}

	out, err := cloneOrInitInochiRig(rig)
	if err != nil {
		return nil, nil, err
	}
	if out.Meshes == nil {
		out.Meshes = make(map[string]InochiGrid)
	}

	vis := filterRestingMotionDrawings(&rev, layout, out)
	selected, err := selectV0435TargetDrawings(layout, vis, opts.PartIDs, opts.RoleOverrides)
	if err != nil {
		return nil, nil, err
	}
	if len(selected) == 0 {
		return nil, nil, motionError("", "no eligible hair/cloth parts found for physics preset")
	}

	validGroups := make(map[string]bool, len(out.Groups)*2)
	partGroup := make(map[string]string)
	for _, g := range out.Groups {
		validGroups[g.ID] = true
		if g.Name != "" {
			validGroups[g.Name] = true
		}
		for _, pid := range g.Parts {
			if partGroup[pid] == "" {
				partGroup[pid] = g.ID
			}
		}
	}

	resolveParent := func(partID string) string {
		if opts.ParentID != "" {
			if opts.ParentID == "root" || validGroups[opts.ParentID] {
				return opts.ParentID
			}
		}
		if gid := partGroup[partID]; gid != "" {
			return gid
		}
		return "root"
	}

	pass := rasterPass{scale: 1}
	centerX := float64(rev.Width) * 0.5
	canvasW := float64(rev.Width)
	canvasH := float64(rev.Height)

	descs := make([]physicspreset.PartDescriptor, 0, len(selected))
	partBounds := make(map[string]image.Rectangle, len(selected))
	selectedIDs := make(map[string]bool, len(selected))
	presetVotes := make(map[physicspreset.PresetID]int)

	for _, sel := range selected {
		d := sel.drawing
		partID := d.part.ID
		bounds, err := resolveV0435PartBounds(ctx, rev, d, out, &pass)
		if err != nil {
			return nil, nil, err
		}
		if bounds.Empty() {
			if sel.explicit {
				return nil, nil, motionError(partID, "cannot apply physics preset to empty part texture")
			}
			continue
		}
		partBounds[partID] = bounds
		selectedIDs[partID] = true

		anchor := [2]float64{
			float64(bounds.Min.X+bounds.Max.X) * 0.5,
			float64(bounds.Min.Y),
		}
		if piv, ok := out.Pivots[partID]; ok && inochiPivotInCanvas(piv, [2]float64{canvasW * 0.5, canvasH * 0.5}) {
			anchor = [2]float64{float64(piv[0]), float64(piv[1])}
		}
		tip := [2]float64{
			float64(bounds.Min.X+bounds.Max.X) * 0.5,
			float64(bounds.Max.Y),
		}
		lengthPx := math.Hypot(tip[0]-anchor[0], tip[1]-anchor[1])
		if lengthPx < 1 {
			lengthPx = float64(max(1, bounds.Dy()))
		}
		if lengthPx > float64(MaxCanvasDimension) {
			lengthPx = float64(MaxCanvasDimension)
		}

		descs = append(descs, physicspreset.PartDescriptor{
			PartID:        partID,
			Name:          d.part.Name,
			Anchor:        anchor,
			Tip:           tip,
			LengthPx:      lengthPx,
			ParentID:      resolveParent(partID),
			CanvasCenterX: centerX,
		})
		presetVotes[physicspreset.InferPresetForPart(d.part.Name, sel.role)]++
	}
	if len(descs) == 0 {
		return nil, nil, motionError("", "no non-empty hair/cloth parts found for physics preset")
	}

	presetName := strings.TrimSpace(opts.Preset)
	if presetName == "" {
		presetName = string(pickMajorityPreset(presetVotes))
	}

	plan, err := physicspreset.BuildMultiStagePlan(descs, presetName, opts.Plan)
	if err != nil {
		return nil, nil, fmt.Errorf("E_INOCHI_RIG: %w", err)
	}

	// Build replacement ID sets for idempotent updates targeting the same parts.
	newPendIDs := make(map[string]bool, len(plan.Pendulums))
	newParamIDs := make(map[string]bool, len(plan.Pendulums))
	newParamNames := make(map[string]bool, len(plan.Pendulums))
	targetSanitized := make([]string, 0, len(selectedIDs))
	for pid := range selectedIDs {
		targetSanitized = append(targetSanitized, v0435SanitizeID(pid))
	}
	for _, pp := range plan.Pendulums {
		newPendIDs[v0435PhysicsPrefix+pp.ID] = true
		newParamIDs[v0435PhysicsPrefix+pp.ParameterID] = true
		newParamNames[v0435PhysicsPrefix+pp.ParameterName] = true
	}

	matchesPresetTarget := func(prefixedID string) bool {
		if !strings.HasPrefix(prefixedID, v0435PhysicsPrefix) {
			return false
		}
		trimmed := strings.TrimPrefix(prefixedID, v0435PhysicsPrefix)
		trimmed = strings.TrimPrefix(trimmed, "phys_")
		for _, san := range targetSanitized {
			if san != "" && (trimmed == san || strings.HasPrefix(trimmed, san+"_")) {
				return true
			}
		}
		return false
	}

	// Remove prior preset pendulums & their parameters targeting selected parts.
	removedParamKeys := make(map[string]bool)
	keptPendulums := make([]InochiPendulum, 0, len(out.Pendulums))
	for _, p := range out.Pendulums {
		if newPendIDs[p.ID] || matchesPresetTarget(p.ID) {
			if strings.HasPrefix(p.Parameter, v0435PhysicsPrefix) {
				removedParamKeys[p.Parameter] = true
			}
			continue
		}
		keptPendulums = append(keptPendulums, p)
	}
	out.Pendulums = keptPendulums

	keptParams := make([]InochiParameter, 0, len(out.Parameters))
	for _, p := range out.Parameters {
		if removedParamKeys[p.ID] || removedParamKeys[p.Name] ||
			newParamIDs[p.ID] || newParamNames[p.Name] ||
			matchesPresetTarget(p.ID) {
			continue
		}
		keptParams = append(keptParams, p)
	}
	out.Parameters = keptParams

	existingParamNames := make(map[string]bool, len(out.Parameters))
	for _, p := range out.Parameters {
		existingParamNames[p.Name] = true
	}

	// Emit one stock InochiParameter (with pinned-root sway deformation) and one
	// stock InochiPendulum per planned stage.
	for _, pp := range plan.Pendulums {
		grid, hasGrid := out.Meshes[pp.PartID]
		if !hasGrid {
			grid = InochiGrid{Columns: 3, Rows: 5}
			out.Meshes[pp.PartID] = grid
		}

		paramID := v0435PhysicsPrefix + pp.ParameterID
		paramName := v0435PhysicsPrefix + pp.ParameterName
		if existingParamNames[paramName] {
			for n := 2; ; n++ {
				cand := fmt.Sprintf("%s_%d", paramName, n)
				if !existingParamNames[cand] {
					paramName = cand
					break
				}
			}
		}
		existingParamNames[paramName] = true

		bounds := partBounds[pp.PartID]
		ampPx := clampSkel(pp.LengthPx*0.28*pp.Gain, 2.0, 48.0)
		ampPx = math.Min(ampPx, float64(MaxCanvasDimension)*0.5)

		model := pp.ModelType
		if model != "SpringPendulum" {
			model = "Pendulum"
		}
		mapMode := pp.MapMode
		switch mapMode {
		case "AngleLength", "LengthAngle", "XY", "YX":
		default:
			mapMode = "AngleLength"
		}

		def0 := float32(0)
		keys := []float32{-1, 0, 1}
		param := InochiParameter{
			ID:              paramID,
			Name:            paramName,
			Keys:            keys,
			Default:         &def0,
			InterpolateMode: normalizeInochiBindingInterpolateMode("Linear"),
		}

		if mapMode == "XY" || mapMode == "YX" {
			defY := float32(0)
			param.KeysY = []float32{-1, 0, 1}
			param.DefaultY = &defY
			offsets := buildPinnedStageSway2D(grid, bounds, pp.WeightRange, ampPx, ampPx*0.45)
			param.Deformations = []InochiDeformation{{
				PartID:          pp.PartID,
				Offsets:         offsets,
				InterpolateMode: normalizeInochiBindingInterpolateMode("Linear"),
			}}
		} else {
			offsets := buildPinnedStageSway1D(grid, bounds, pp.WeightRange, ampPx, ampPx*0.22)
			param.Deformations = []InochiDeformation{{
				PartID:          pp.PartID,
				Offsets:         offsets,
				InterpolateMode: normalizeInochiBindingInterpolateMode("Linear"),
			}}
		}
		out.Parameters = append(out.Parameters, param)

		anchorX := clampFloat32(pp.Anchor[0], 0, float64(rev.Width))
		anchorY := clampFloat32(pp.Anchor[1], 0, float64(rev.Height))
		lengthPx := float32(clampSkel(pp.LengthPx, 1.0, float64(MaxCanvasDimension)))
		angDamp := float32(clampSkel(pp.AngleDamping, 0.0, 1.0))
		lenDamp := clampSkel(pp.LengthDamping, 0.0, 1.0)
		freq := clampSkel(pp.Frequency, 0.05, 100.0)
		grav := clampSkel(pp.Gravity, -100.0, 100.0)
		if grav == 0 {
			grav = 1.0
		}
		gain := float32(clampSkel(pp.Gain, -100.0, 100.0))
		outScale := [2]float64{
			clampSkel(pp.OutputScale[0], -100.0, 100.0),
			clampSkel(pp.OutputScale[1], -100.0, 100.0),
		}

		// InochiPendulum.Parent MUST be a group ID or "root" (never another pendulum ID).
		pendParent := resolveParent(pp.PartID)
		out.Pendulums = append(out.Pendulums, InochiPendulum{
			ID:            v0435PhysicsPrefix + pp.ID,
			Name:          pp.Name,
			Parent:        pendParent,
			Parameter:     paramID,
			Anchor:        []float32{anchorX, anchorY},
			Length:        lengthPx,
			Damping:       angDamp,
			Gain:          gain,
			Model:         model,
			MapMode:       mapMode,
			Gravity:       grav,
			Frequency:     freq,
			LengthDamping: lenDamp,
			OutputScale:   &outScale,
		})
	}

	refreshed, err := refreshV0435Rest(ctx, rev, out, layout, &pass)
	if err != nil {
		return nil, nil, err
	}
	return refreshed, plan, nil
}

// ============================================================================
// 3. Virtual Wind-Tunnel & Diagnostic Contact Sheet
// ============================================================================

// WindTunnelRigOptions configures RunWindTunnelOnRevision.
type WindTunnelRigOptions struct {
	Impulse       windtunnel.ImpulseKind  `json:"impulse,omitempty"`
	DurationSec   float64                 `json:"duration_sec,omitempty"`
	FPS           float64                 `json:"fps,omitempty"`
	Amplitude     float64                 `json:"amplitude,omitempty"`
	Preset        string                  `json:"preset,omitempty"`
	PartIDs       []string                `json:"part_ids,omitempty"`
	RoleOverrides map[string]string       `json:"role_overrides,omitempty"`
	Colliders     *collision2d.Field      `json:"colliders,omitempty"`
	Strip         windtunnel.StripOptions `json:"strip,omitempty"`
}

// RunWindTunnelOnRevision extracts pendulum and XPBD chain inputs from a
// revision/rig, synthesizes body/head/shoulder colliders if none are provided,
// executes windtunnel.Simulate, and renders a dark-studio contact sheet PNG.
func RunWindTunnelOnRevision(ctx context.Context, rev Revision, rig *InochiRig, opts WindTunnelRigOptions) (*windtunnel.Report, *image.NRGBA, error) {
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
		return nil, nil, motionError("", "wind-tunnel simulation needs enabled motion parts")
	}

	vis := filterRestingMotionDrawings(&rev, layout, rig)
	pass := rasterPass{scale: 1}

	partBounds := make(map[string][4]float64, len(layout.drawings))
	partBoundsRect := make(map[string]image.Rectangle, len(layout.drawings))
	partRoles := make(map[string]string, len(layout.drawings))

	for _, d := range layout.drawings {
		part := d.part
		if vis.hiddenSet[part.ID] {
			continue
		}
		b, err := resolveV0435PartBounds(ctx, rev, d, rig, &pass)
		if err != nil {
			return nil, nil, err
		}
		if b.Empty() {
			continue
		}
		partBoundsRect[part.ID] = b
		partBounds[part.ID] = [4]float64{
			float64(b.Min.X),
			float64(b.Min.Y),
			float64(b.Max.X),
			float64(b.Max.Y),
		}
		role := resolveV0435Role(part.ID, part.Name, vis, opts.RoleOverrides)
		if role != "" {
			partRoles[part.ID] = role
		}
	}

	field := opts.Colliders
	if field == nil {
		field = collision2d.AutoBodyColliders(partBounds, partRoles)
	}

	// Map parameter keys -> first deformed/channeled part ID for pendulum attribution.
	paramToPart := make(map[string]string)
	if rig != nil {
		for _, p := range rig.Parameters {
			partID := ""
			if len(p.Deformations) > 0 {
				partID = p.Deformations[0].PartID
			} else if len(p.Channels) > 0 {
				partID = p.Channels[0].PartID
			}
			if partID == "" {
				continue
			}
			if p.ID != "" {
				paramToPart[p.ID] = partID
			}
			if p.Name != "" {
				paramToPart[p.Name] = partID
			}
		}
	}

	var pendInputs []windtunnel.PendulumInput
	if rig != nil && len(rig.Pendulums) > 0 {
		pendInputs = make([]windtunnel.PendulumInput, 0, len(rig.Pendulums))
		for _, p := range rig.Pendulums {
			if len(p.Anchor) != 2 {
				continue
			}
			partID := paramToPart[p.Parameter]
			if partID == "" {
				partID = p.ID
			}
			freq := p.Frequency
			if freq <= 0 {
				freq = 1.0
			}
			grav := p.Gravity
			if grav == 0 {
				grav = 1.0
			}
			lenDamp := p.LengthDamping
			if lenDamp == 0 {
				lenDamp = 0.7
			}
			model := p.Model
			if model == "" {
				model = "Pendulum"
			}
			pendInputs = append(pendInputs, windtunnel.PendulumInput{
				ID:            p.ID,
				PartID:        partID,
				Anchor:        [2]float64{float64(p.Anchor[0]), float64(p.Anchor[1])},
				LengthPx:      float64(p.Length),
				Frequency:     freq,
				AngleDamping:  float64(p.Damping),
				LengthDamping: lenDamp,
				Gravity:       grav,
				Gain:          float64(p.Gain),
				ModelType:     model,
				StageIndex:    inferV0435StageIndex(p.ID),
			})
		}
	}

	// Build calibrated XPBD chains for selected hair/cloth parts.
	selected, err := selectV0435TargetDrawings(layout, vis, opts.PartIDs, opts.RoleOverrides)
	if err != nil {
		return nil, nil, err
	}
	chainInputs := make([]windtunnel.ChainInput, 0, len(selected))
	centerX := float64(rev.Width) * 0.5
	canvasW := float64(rev.Width)
	canvasH := float64(rev.Height)

	for _, sel := range selected {
		d := sel.drawing
		partID := d.part.ID
		b := partBoundsRect[partID]
		if b.Empty() {
			var berr error
			b, berr = resolveV0435PartBounds(ctx, rev, d, rig, &pass)
			if berr != nil {
				return nil, nil, berr
			}
			if b.Empty() {
				continue
			}
		}
		anchor := [2]float64{float64(b.Min.X+b.Max.X) * 0.5, float64(b.Min.Y)}
		if rig != nil {
			if piv, ok := rig.Pivots[partID]; ok && inochiPivotInCanvas(piv, [2]float64{canvasW * 0.5, canvasH * 0.5}) {
				anchor = [2]float64{float64(piv[0]), float64(piv[1])}
			}
		}
		tip := [2]float64{float64(b.Min.X+b.Max.X) * 0.5, float64(b.Max.Y)}
		lengthPx := math.Hypot(tip[0]-anchor[0], tip[1]-anchor[1])
		if lengthPx < 1 {
			lengthPx = float64(max(1, b.Dy()))
		}

		presetName := strings.TrimSpace(opts.Preset)
		if presetName == "" {
			presetName = string(physicspreset.InferPresetForPart(d.part.Name, sel.role))
		}
		plan, err := physicspreset.BuildMultiStagePlan([]physicspreset.PartDescriptor{{
			PartID:        partID,
			Name:          d.part.Name,
			Anchor:        anchor,
			Tip:           tip,
			LengthPx:      lengthPx,
			CanvasCenterX: centerX,
		}}, presetName, physicspreset.PlanOptions{})
		if err != nil {
			return nil, nil, fmt.Errorf("E_INOCHI_RIG: windtunnel chain preset for %q: %w", partID, err)
		}
		for _, ch := range plan.Chains {
			chainInputs = append(chainInputs, windtunnel.ChainInput{
				PartID: ch.PartID,
				Config: ch.Chain,
			})
		}
	}

	impulse := opts.Impulse
	if impulse == "" {
		impulse = windtunnel.ImpulseGustPulse
	}

	report, err := windtunnel.Simulate(windtunnel.SimulationRequest{
		Impulse:      impulse,
		DurationSec:  opts.DurationSec,
		FPS:          opts.FPS,
		Amplitude:    opts.Amplitude,
		Pendulums:    pendInputs,
		Chains:       chainInputs,
		Colliders:    field,
		CanvasWidth:  rev.Width,
		CanvasHeight: rev.Height,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("E_INOCHI_RIG: %w", err)
	}

	strip, err := windtunnel.RenderDiagnosticStrip(report, field, opts.Strip)
	if err != nil {
		return nil, nil, fmt.Errorf("E_INOCHI_RIG: %w", err)
	}
	return report, strip, nil
}

// ============================================================================
// 4. Dynamic Fold Shading & Highlight Slide Compilation
// ============================================================================

// FoldShadingRigOptions configures CompileFoldShadingIntoRig.
type FoldShadingRigOptions struct {
	PartIDs       []string            `json:"part_ids,omitempty"`
	ShadowMap     map[string]string   `json:"shadow_map,omitempty"`
	HighlightMap  map[string]string   `json:"highlight_map,omitempty"`
	RoleOverrides map[string]string   `json:"role_overrides,omitempty"`
	Shading       foldshading.Options `json:"shading,omitempty"`
}

// CompileFoldShadingIntoRig analyzes mesh keyform curvature for hair/cloth
// parts, auto-pairs companion shadow and highlight layers, compiles stock
// Inochi2D v0.8.7 Multiply/Screen/AddGlow styles, independence-safe Mask links,
// and Linear opacity/slide parameter channels onto a cloned InochiRig.
func CompileFoldShadingIntoRig(ctx context.Context, rev Revision, rig *InochiRig, opts FoldShadingRigOptions) (*InochiRig, *foldshading.FoldShadingPlan, error) {
	if rig == nil {
		return nil, nil, errors.New("E_INOCHI_RIG: nil rig")
	}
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

	out, err := deepCloneInochiRig(rig)
	if err != nil {
		return nil, nil, err
	}

	vis := filterRestingMotionDrawings(&rev, layout, out)
	enabledParts := make(map[string]MotionPart, len(layout.drawings))
	clipTargets := make(map[string]bool)
	for _, d := range layout.drawings {
		enabledParts[d.part.ID] = d.part
		if d.part.Clip != nil {
			clipTargets[d.part.Clip.TargetPartID] = true
		}
	}

	// Build candidate list of parts that have parameter deformations.
	hasDeform := make(map[string]bool)
	for _, p := range out.Parameters {
		for _, def := range p.Deformations {
			hasDeform[def.PartID] = true
		}
	}

	var selected []v0435TargetDrawing
	if len(opts.PartIDs) > 0 {
		selected, err = selectV0435TargetDrawings(layout, vis, opts.PartIDs, opts.RoleOverrides)
		if err != nil {
			return nil, nil, err
		}
	} else {
		allHairCloth, err := selectV0435TargetDrawings(layout, vis, nil, opts.RoleOverrides)
		if err != nil {
			return nil, nil, err
		}
		for _, sel := range allHairCloth {
			if hasDeform[sel.drawing.part.ID] {
				selected = append(selected, sel)
			}
		}
	}

	// Auto-pair shadow and highlight companion layers among enabled parts.
	shadowPairs, highlightPairs := pairV0435ShadingLayers(layout.drawings, selected, opts.ShadowMap, opts.HighlightMap)

	shadingOpts := opts.Shading
	if isZeroFoldShadingOptions(shadingOpts) {
		shadingOpts = foldshading.DefaultOptions()
	} else if shadingOpts.HighlightBlendMode == "" {
		shadingOpts.HighlightBlendMode = "Screen"
	}

	pass := rasterPass{scale: 1}
	inputs := make([]foldshading.PartInput, 0, len(selected))

	for _, sel := range selected {
		d := sel.drawing
		partID := d.part.ID
		grid, hasGrid := out.Meshes[partID]
		if !hasGrid {
			continue
		}
		bounds, err := resolveV0435PartBounds(ctx, rev, d, out, &pass)
		if err != nil {
			return nil, nil, err
		}
		if bounds.Empty() {
			continue
		}
		restVerts, tris := extractMeshVertsTris(grid, bounds)
		if len(restVerts) < 3 || len(tris) == 0 {
			continue
		}

		// Collect every keyform deformation across all parameters driving this part.
		var keyforms []foldshading.KeyformState
		for _, p := range out.Parameters {
			paramKey := p.ID
			if paramKey == "" {
				paramKey = p.Name
			}
			keysX, keysY := paramAxisKeys(p)
			ny := max(1, len(keysY))
			for _, def := range p.Deformations {
				if def.PartID != partID {
					continue
				}
				for ki, frame := range def.Offsets {
					if len(frame) != len(restVerts) {
						continue
					}
					deformed := make([][2]float64, len(restVerts))
					for vi, off := range frame {
						dx, dy := 0.0, 0.0
						if len(off) >= 2 {
							dx, dy = float64(off[0]), float64(off[1])
						}
						deformed[vi] = [2]float64{restVerts[vi][0] + dx, restVerts[vi][1] + dy}
					}
					keyVal := 0.0
					if ix := ki / ny; ix < len(keysX) {
						keyVal = float64(keysX[ix])
					}
					keyforms = append(keyforms, foldshading.KeyformState{
						ParamName:     paramKey,
						KeyIndex:      ki,
						KeyValue:      keyVal,
						DeformedVerts: deformed,
					})
				}
			}
		}

		inputs = append(inputs, foldshading.PartInput{
			PartID:          partID,
			Name:            d.part.Name,
			Role:            sel.role,
			RestVerts:       restVerts,
			Tris:            tris,
			ShadowPartID:    shadowPairs[partID],
			HighlightPartID: highlightPairs[partID],
			Keyforms:        keyforms,
		})
	}

	plan, err := foldshading.CompileFoldShadingPlan(inputs, shadingOpts)
	if err != nil {
		return nil, nil, fmt.Errorf("E_INOCHI_RIG: %w", err)
	}

	// Wire PartStyles and independence-safe Mask links.
	for _, st := range plan.Styles {
		if _, ok := enabledParts[st.PartID]; !ok {
			continue
		}
		op := st.BaseOpacity
		var tintPtr *[3]float64
		if st.Tint != nil {
			t := *st.Tint
			tintPtr = &t
		}
		upsertV0435PartStyle(out, InochiPartStyle{
			PartID:    st.PartID,
			BlendMode: st.BlendMode,
			Opacity:   &op,
			Tint:      tintPtr,
		})

		if st.MaskTargetPartID != "" {
			wireV0435SafeMask(out, st.PartID, st.MaskTargetPartID, enabledParts, clipTargets)
		}
	}

	// Index parameters by both ID and Name for channel wiring.
	paramIdxByKey := make(map[string]int, len(out.Parameters)*2)
	for i, p := range out.Parameters {
		if p.ID != "" {
			paramIdxByKey[p.ID] = i
		}
		if p.Name != "" {
			paramIdxByKey[p.Name] = i
		}
	}

	for _, oc := range plan.OpacityChannels {
		pi, ok := paramIdxByKey[oc.ParamName]
		if !ok {
			continue
		}
		p := &out.Parameters[pi]
		if len(oc.Values) != paramKeyCount(*p) {
			continue
		}
		vals := make([]float32, len(oc.Values))
		for i, v := range oc.Values {
			vals[i] = clampFloat32(float64(v), 0, 1)
		}
		upsertV0435Channel(p, InochiChannel{
			PartID:          oc.TargetPartID,
			Property:        "opacity",
			Values:          vals,
			InterpolateMode: normalizeInochiBindingInterpolateMode(oc.InterpolateMode),
		})
	}

	for _, sc := range plan.SlideChannels {
		pi, ok := paramIdxByKey[sc.ParamName]
		if !ok {
			continue
		}
		p := &out.Parameters[pi]
		if len(sc.Values) != paramKeyCount(*p) {
			continue
		}
		vals := make([]float32, len(sc.Values))
		for i, v := range sc.Values {
			vals[i] = clampFloat32(float64(v), -MaxCanvasDimension, MaxCanvasDimension)
		}
		upsertV0435Channel(p, InochiChannel{
			PartID:          sc.TargetPartID,
			Property:        sc.Property,
			Values:          vals,
			InterpolateMode: normalizeInochiBindingInterpolateMode(sc.InterpolateMode),
		})
	}

	return out, plan, nil
}

// ============================================================================
// Internal Helpers
// ============================================================================

type v0435TargetDrawing struct {
	drawing  motionDrawing
	role     string
	explicit bool
}

func cloneOrInitInochiRig(rig *InochiRig) (*InochiRig, error) {
	if rig == nil {
		return &InochiRig{
			Meshes:     make(map[string]InochiGrid),
			Parameters: []InochiParameter{},
		}, nil
	}
	return deepCloneInochiRig(rig)
}

func resolveV0435Role(partID, partName string, vis restingMotionFilterResult, overrides map[string]string) string {
	if overrides != nil {
		if r := strings.TrimSpace(overrides[partID]); r != "" {
			return r
		}
	}
	if r := strings.TrimSpace(vis.partRoles[partID]); r != "" {
		return r
	}
	return classifyRevisionPartRole(partName, "", nil)
}

func selectV0435TargetDrawings(layout motionLayout, vis restingMotionFilterResult, explicitIDs []string, roleOverrides map[string]string) ([]v0435TargetDrawing, error) {
	if len(explicitIDs) > 0 {
		byID := make(map[string]motionDrawing, len(layout.drawings))
		for _, d := range layout.drawings {
			byID[d.part.ID] = d
		}
		seen := make(map[string]bool, len(explicitIDs))
		out := make([]v0435TargetDrawing, 0, len(explicitIDs))
		for _, id := range explicitIDs {
			id = strings.TrimSpace(id)
			if id == "" || seen[id] {
				continue
			}
			d, ok := byID[id]
			if !ok {
				return nil, fmt.Errorf("E_INOCHI_RIG: requested part %q is not an enabled motion part", id)
			}
			seen[id] = true
			out = append(out, v0435TargetDrawing{
				drawing:  d,
				role:     resolveV0435Role(id, d.part.Name, vis, roleOverrides),
				explicit: true,
			})
		}
		return out, nil
	}

	out := make([]v0435TargetDrawing, 0)
	for _, d := range layout.drawings {
		part := d.part
		if vis.hiddenSet[part.ID] {
			continue
		}
		if isV0435ShadowName(part.Name) || isV0435HighlightName(part.Name) {
			continue
		}
		role := resolveV0435Role(part.ID, part.Name, vis, roleOverrides)
		if isV0435HairClothPart(part.Name, role) {
			out = append(out, v0435TargetDrawing{
				drawing: d,
				role:    role,
			})
		}
	}
	return out, nil
}

func isV0435HairClothPart(name, role string) bool {
	combined := strings.ToLower(strings.TrimSpace(name + " " + role))
	if combined == "" {
		return false
	}
	keywords := []string{
		"hair", "bang", "fringe", "ahoge", "braid", "plait", "twintail", "twin_tail",
		"ponytail", "pony_tail", "sidelock", "side_lock", "strand", "wisp",
		"ribbon", "bow", "scarf", "sash", "strap", "tassel", "streamer",
		"cloth", "skirt", "pleat", "frill", "dress", "cape", "cloak", "mantle",
		"coat", "robe", "shawl", "sleeve", "tail", "drape", "hem",
		"发", "刘海", "呆毛", "辫", "马尾", "丝带", "缎带", "飘带", "围巾",
		"裙", "披风", "斗篷", "袖", "尾", "布料", "衣摆",
	}
	for _, kw := range keywords {
		if strings.Contains(combined, kw) {
			return true
		}
	}
	return false
}

func isV0435ShadowName(name string) bool {
	low := strings.ToLower(strings.TrimSpace(name))
	if low == "" {
		return false
	}
	if strings.Contains(low, "阴影") || strings.Contains(low, "褶皱") {
		return true
	}
	for _, suf := range []string{"_shadow", "-shadow", " shadow", "_fold", "-fold", " fold", "_folds", "-folds", " folds"} {
		if strings.HasSuffix(low, suf) {
			return true
		}
	}
	return strings.Contains(low, "_fold_") || strings.Contains(low, "_shadow_")
}

func isV0435HighlightName(name string) bool {
	low := strings.ToLower(strings.TrimSpace(name))
	if low == "" {
		return false
	}
	if strings.Contains(low, "高光") || strings.Contains(low, "天使环") || strings.Contains(low, "光环") {
		return true
	}
	for _, suf := range []string{
		"_highlight", "-highlight", " highlight",
		"_halo", "-halo", " halo",
		"_angel", "-angel", " angel",
		"_angel_ring", "_angelring",
	} {
		if strings.HasSuffix(low, suf) {
			return true
		}
	}
	return strings.Contains(low, "_highlight_") || strings.Contains(low, "_halo_") || strings.Contains(low, "_angel_")
}

func normalizeV0435BaseKey(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	s = strings.ReplaceAll(s, "-", "_")
	s = strings.ReplaceAll(s, " ", "_")
	return s
}

func stripV0435OverlaySuffix(name string, shadow bool) (string, bool) {
	norm := normalizeV0435BaseKey(name)
	var suffixes []string
	if shadow {
		suffixes = []string{"_fold_shadow", "_folds_shadow", "_shadow", "_folds", "_fold", "阴影", "褶皱"}
	} else {
		suffixes = []string{"_angel_ring", "_angel_highlight", "_highlight", "_angelring", "_angel", "_halo", "高光", "天使环", "光环"}
	}
	for _, suf := range suffixes {
		if strings.HasSuffix(norm, suf) {
			base := strings.TrimRight(strings.TrimSuffix(norm, suf), "_- ")
			if base != "" {
				return base, true
			}
		}
	}
	return "", false
}

func pairV0435ShadingLayers(
	drawings []motionDrawing,
	selected []v0435TargetDrawing,
	explicitShadow map[string]string,
	explicitHighlight map[string]string,
) (shadowPairs, highlightPairs map[string]string) {
	shadowPairs = make(map[string]string)
	highlightPairs = make(map[string]string)

	enabled := make(map[string]bool, len(drawings))
	usedShadow := make(map[string]bool)
	usedHighlight := make(map[string]bool)
	for _, d := range drawings {
		enabled[d.part.ID] = true
	}

	// Explicit overrides always take priority.
	baseByNormName := make(map[string]string, len(selected)*2)
	for _, sel := range selected {
		bid := sel.drawing.part.ID
		baseByNormName[normalizeV0435BaseKey(sel.drawing.part.Name)] = bid
		baseByNormName[normalizeV0435BaseKey(bid)] = bid

		if explicitShadow != nil {
			if sid := strings.TrimSpace(explicitShadow[bid]); sid != "" && sid != bid && enabled[sid] {
				shadowPairs[bid] = sid
				usedShadow[sid] = true
			}
		}
		if explicitHighlight != nil {
			if hid := strings.TrimSpace(explicitHighlight[bid]); hid != "" && hid != bid && enabled[hid] {
				highlightPairs[bid] = hid
				usedHighlight[hid] = true
			}
		}
	}

	// Deterministic auto-pairing by stripped suffix matching base name/ID.
	for _, d := range drawings {
		candID := d.part.ID
		if !usedShadow[candID] {
			if baseKey, ok := stripV0435OverlaySuffix(d.part.Name, true); ok {
				if bid := baseByNormName[baseKey]; bid != "" && bid != candID && shadowPairs[bid] == "" {
					shadowPairs[bid] = candID
					usedShadow[candID] = true
				}
			}
		}
		if !usedHighlight[candID] {
			if baseKey, ok := stripV0435OverlaySuffix(d.part.Name, false); ok {
				if bid := baseByNormName[baseKey]; bid != "" && bid != candID && highlightPairs[bid] == "" {
					highlightPairs[bid] = candID
					usedHighlight[candID] = true
				}
			}
		}
	}
	return shadowPairs, highlightPairs
}

func wireV0435SafeMask(rig *InochiRig, targetID, sourceID string, enabledParts map[string]MotionPart, clipTargets map[string]bool) {
	dst, okDst := enabledParts[targetID]
	src, okSrc := enabledParts[sourceID]
	if !okDst || !okSrc || targetID == sourceID {
		return
	}
	// Respect InochiRig.checkMasks independence rules:
	// 1. A mask destination cannot be another part's clip target.
	// 2. A mask destination cannot mask against its own clip target.
	// 3. A mask source must be independent (no Clip, no Masks of its own).
	if clipTargets[targetID] {
		return
	}
	if dst.Clip != nil && dst.Clip.TargetPartID == sourceID {
		return
	}
	if src.Clip != nil || len(rig.Masks[sourceID]) > 0 {
		return
	}
	// Ensure target is not already acting as a mask source for another part.
	for _, list := range rig.Masks {
		for _, m := range list {
			if m.Part == targetID {
				return
			}
		}
	}
	if rig.Masks == nil {
		rig.Masks = make(map[string][]InochiMaskSource)
	}
	cur := rig.Masks[targetID]
	for _, m := range cur {
		if m.Part == sourceID {
			return
		}
	}
	if len(cur) >= 32 {
		return
	}
	// Insert "Mask" before any existing "DodgeMask" entry.
	newEntry := InochiMaskSource{Part: sourceID, Mode: "Mask"}
	insertAt := len(cur)
	for i, m := range cur {
		if m.Mode == "DodgeMask" {
			insertAt = i
			break
		}
	}
	updated := make([]InochiMaskSource, 0, len(cur)+1)
	updated = append(updated, cur[:insertAt]...)
	updated = append(updated, newEntry)
	updated = append(updated, cur[insertAt:]...)
	rig.Masks[targetID] = updated
}

func resolveV0435PartBounds(ctx context.Context, rev Revision, d motionDrawing, rig *InochiRig, pass *rasterPass) (image.Rectangle, error) {
	canvas := image.Rect(0, 0, rev.Width, rev.Height)
	if rig != nil && rig.Rest != nil {
		if r, ok := rig.Rest[d.part.ID]; ok {
			rect := r.rect(1)
			if !rect.Empty() && rect.In(canvas) {
				return rect, nil
			}
		}
	}
	rgba, err := renderMotionTexture(ctx, rev, d, pass, nil)
	if err != nil {
		return image.Rectangle{}, err
	}
	b := alphaBounds(rgba)
	if b.Empty() {
		return image.Rectangle{}, nil
	}
	return b.Inset(-1).Intersect(canvas), nil
}

func renderV0435PartCrop(ctx context.Context, rev Revision, d motionDrawing, rig *InochiRig, pass *rasterPass) (image.Rectangle, *image.NRGBA, error) {
	rgba, err := renderMotionTexture(ctx, rev, d, pass, nil)
	if err != nil {
		return image.Rectangle{}, nil, err
	}
	canvas := rgba.Bounds()
	var crop image.Rectangle
	if rig != nil && rig.Rest != nil {
		if r, ok := rig.Rest[d.part.ID]; ok {
			rect := r.rect(1)
			if !rect.Empty() && rect.In(canvas) {
				crop = rect
			}
		}
	}
	if crop.Empty() {
		b := alphaBounds(rgba)
		if b.Empty() {
			return image.Rectangle{}, nil, nil
		}
		crop = b.Inset(-1).Intersect(canvas)
	}
	sub, ok := rgba.SubImage(crop).(*image.NRGBA)
	if !ok {
		return image.Rectangle{}, nil, motionError(d.part.ID, "unexpected texture format for ribbon mesh")
	}
	return crop, cloneNRGBAZeroOrigin(sub), nil
}

func refreshV0435Rest(ctx context.Context, rev Revision, rig *InochiRig, layout motionLayout, pass *rasterPass) (*InochiRig, error) {
	if len(rig.Parameters) > 0 || (rig.Skeleton != nil && len(rig.Skeleton.Bones) > 0) {
		rig.Rest = nil
		rebound, err := rev.BindInochiRig(ctx, *rig)
		if err != nil {
			return nil, err
		}
		return rebound, nil
	}
	rig.Rest = make(map[string]InochiRest, len(layout.drawings))
	for _, d := range layout.drawings {
		rgba, err := renderMotionTexture(ctx, rev, d, pass, nil)
		if err != nil {
			return nil, err
		}
		b := alphaBounds(rgba)
		if b.Empty() {
			return nil, motionError(d.part.ID, "cannot register empty texture")
		}
		b = b.Inset(-1).Intersect(rgba.Bounds())
		rig.Rest[d.part.ID] = rev.registration(d, *rig, [4]int{b.Min.X, b.Min.Y, b.Max.X, b.Max.Y})
	}
	return rig, nil
}

func normalizeRibbonMeshOpts(opts ribbonmesh.Options) ribbonmesh.Options {
	if opts.SpineSegments == 0 &&
		opts.CrossCols == 0 &&
		opts.TipDensityBias == 0 &&
		opts.MarginPx == 0 &&
		opts.AlphaThreshold == 0 &&
		opts.WeightPower == 0 &&
		opts.RootMode == "" &&
		opts.RootAnchor == nil &&
		opts.BoneCount == 0 &&
		opts.BonePrefix == "" {
		return ribbonmesh.DefaultOptions()
	}
	return opts
}

func ensureCCWTris(verts [][2]float64, tris [][3]int) [][3]int {
	out := make([][3]int, len(tris))
	for i, tri := range tris {
		a, b, c := verts[tri[0]], verts[tri[1]], verts[tri[2]]
		area := (b[0]-a[0])*(c[1]-a[1]) - (b[1]-a[1])*(c[0]-a[0])
		if area < 0 {
			out[i] = [3]int{tri[0], tri[2], tri[1]}
		} else {
			out[i] = tri
		}
	}
	return out
}

func applyTransferredDeformsToRig(rig *InochiRig, partID string, transferred map[string][][][2]float64) int {
	count := 0
	for pi := range rig.Parameters {
		p := &rig.Parameters[pi]
		pKey := p.ID
		if pKey == "" {
			pKey = p.Name
		}
		frames, ok := transferred[pKey]
		if !ok {
			frames, ok = transferred[p.Name]
		}
		if !ok {
			continue
		}
		for di := range p.Deformations {
			if p.Deformations[di].PartID != partID {
				continue
			}
			if len(frames) == len(p.Deformations[di].Offsets) {
				p.Deformations[di].Offsets = float64DeformsToFloat32(frames)
				count++
			}
		}
	}
	return count
}

func remapUniqueRibbonBones(srcBones []skeleton.Bone, srcSkin skeleton.PartSkin, crop image.Rectangle, existing map[string]bool) ([]skeleton.Bone, skeleton.PartSkin) {
	rename := make(map[string]string, len(srcBones))
	bones := make([]skeleton.Bone, len(srcBones))
	for i, b := range srcBones {
		name := b.Name
		if existing[name] {
			for n := 2; ; n++ {
				cand := fmt.Sprintf("%s_%d", b.Name, n)
				if !existing[cand] {
					name = cand
					break
				}
			}
		}
		existing[name] = true
		rename[b.Name] = name

		cp := b
		cp.Name = name
		if cp.Parent != "" {
			if mapped := rename[cp.Parent]; mapped != "" {
				cp.Parent = mapped
			}
		}
		if cp.ScaleX == 0 {
			cp.ScaleX = 1
		}
		if cp.ScaleY == 0 {
			cp.ScaleY = 1
		}
		if i == 0 {
			cp.X += float64(crop.Min.X)
			cp.Y += float64(crop.Min.Y)
		}
		bones[i] = cp
	}

	skin := skeleton.PartSkin{
		Vertices: make([]skeleton.VertexInfluence, len(srcSkin.Vertices)),
	}
	for vi, v := range srcSkin.Vertices {
		ws := make([]skeleton.BoneWeight, len(v.Weights))
		for wi, bw := range v.Weights {
			bname := bw.Bone
			if mapped := rename[bname]; mapped != "" {
				bname = mapped
			}
			ws[wi] = skeleton.BoneWeight{Bone: bname, Weight: bw.Weight}
		}
		skin.Vertices[vi] = skeleton.VertexInfluence{Weights: ws}
	}
	return bones, skin
}

func pickMajorityPreset(votes map[physicspreset.PresetID]int) physicspreset.PresetID {
	if len(votes) == 0 {
		return physicspreset.PresetLongHair
	}
	best := physicspreset.PresetLongHair
	bestCount := -1
	keys := make([]physicspreset.PresetID, 0, len(votes))
	for k := range votes {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	for _, k := range keys {
		if votes[k] > bestCount {
			best = k
			bestCount = votes[k]
		}
	}
	return best
}

func stageFlowWeight(arcT float64, weightRange [2]float64) float64 {
	if arcT <= 1e-6 {
		// Strictly pin the root row.
		return 0
	}
	w0, w1 := weightRange[0], weightRange[1]
	if w1 <= w0 {
		return ribbonmesh.EvaluateFlowWeight(arcT, 1.35)
	}
	if arcT <= w0 {
		return 0
	}
	if arcT >= w1 {
		return 1
	}
	localT := (arcT - w0) / (w1 - w0)
	return ribbonmesh.EvaluateFlowWeight(localT, 1.35)
}

func meshVertexArcTs(grid InochiGrid, bounds image.Rectangle) []float64 {
	if t := grid.Topology; t != nil {
		n := len(t.XY) / 2
		arcTs := make([]float64, n)
		minY, maxY := math.Inf(1), math.Inf(-1)
		for i := 0; i < n; i++ {
			y := t.XY[2*i+1]
			if y < minY {
				minY = y
			}
			if y > maxY {
				maxY = y
			}
		}
		span := maxY - minY
		if span < 1e-9 {
			return arcTs
		}
		for i := 0; i < n; i++ {
			arcTs[i] = clamp01((t.XY[2*i+1] - minY) / span)
		}
		return arcTs
	}
	rows, cols := grid.Rows, grid.Columns
	arcTs := make([]float64, rows*cols)
	denom := float64(max(1, rows-1))
	for r := 0; r < rows; r++ {
		t := float64(r) / denom
		for c := 0; c < cols; c++ {
			arcTs[r*cols+c] = t
		}
	}
	_ = bounds
	return arcTs
}

func buildPinnedStageSway1D(grid InochiGrid, bounds image.Rectangle, weightRange [2]float64, swayX, liftY float64) [][][]float32 {
	arcTs := meshVertexArcTs(grid, bounds)
	n := len(arcTs)
	frames := make([][][]float32, 3)
	for ki, sign := range []float64{-1, 0, 1} {
		frame := make([][]float32, n)
		for vi, t := range arcTs {
			if sign == 0 || t <= 1e-6 {
				frame[vi] = []float32{0, 0}
				continue
			}
			w := stageFlowWeight(t, weightRange)
			if w == 0 {
				frame[vi] = []float32{0, 0}
				continue
			}
			frame[vi] = []float32{
				clampFloat32(sign*swayX*w, -MaxCanvasDimension, MaxCanvasDimension),
				clampFloat32(-liftY*w*math.Abs(sign), -MaxCanvasDimension, MaxCanvasDimension),
			}
		}
		frames[ki] = frame
	}
	return frames
}

func buildPinnedStageSway2D(grid InochiGrid, bounds image.Rectangle, weightRange [2]float64, swayX, swayY float64) [][][]float32 {
	arcTs := meshVertexArcTs(grid, bounds)
	n := len(arcTs)
	// X-major order (Y varies fastest) for keysX=[-1,0,1], keysY=[-1,0,1].
	frames := make([][][]float32, 9)
	idx := 0
	for _, kx := range []float64{-1, 0, 1} {
		for _, ky := range []float64{-1, 0, 1} {
			frame := make([][]float32, n)
			for vi, t := range arcTs {
				if (kx == 0 && ky == 0) || t <= 1e-6 {
					frame[vi] = []float32{0, 0}
					continue
				}
				w := stageFlowWeight(t, weightRange)
				if w == 0 {
					frame[vi] = []float32{0, 0}
					continue
				}
				frame[vi] = []float32{
					clampFloat32(kx*swayX*w, -MaxCanvasDimension, MaxCanvasDimension),
					clampFloat32(ky*swayY*w, -MaxCanvasDimension, MaxCanvasDimension),
				}
			}
			frames[idx] = frame
			idx++
		}
	}
	return frames
}

func inferV0435StageIndex(id string) int {
	low := strings.ToLower(id)
	switch {
	case strings.HasSuffix(low, "_tip"):
		return 2
	case strings.HasSuffix(low, "_mid"):
		return 1
	default:
		return 0
	}
}

func paramAxisKeys(p InochiParameter) (keysX, keysY []float32) {
	keysX = p.Keys
	if len(keysX) == 0 {
		keysX = []float32{-1, 0, 1}
	}
	keysY = p.KeysY
	return keysX, keysY
}

func paramKeyCount(p InochiParameter) int {
	kx, ky := paramAxisKeys(p)
	ny := len(ky)
	if ny == 0 {
		ny = 1
	}
	return len(kx) * ny
}

func isZeroFoldShadingOptions(opts foldshading.Options) bool {
	return opts.ShadowBaseOpacity == 0 &&
		opts.ShadowMaxOpacity == 0 &&
		opts.ShadowGain == 0 &&
		opts.ShadowTint == [3]float64{} &&
		opts.HighlightBlendMode == "" &&
		opts.HighlightSlideGain == 0 &&
		opts.MaxSlidePx == 0 &&
		opts.CurvatureSensitivity == 0
}

func upsertV0435PartStyle(rig *InochiRig, style InochiPartStyle) {
	for i := range rig.PartStyles {
		if rig.PartStyles[i].PartID == style.PartID {
			rig.PartStyles[i] = style
			return
		}
	}
	rig.PartStyles = append(rig.PartStyles, style)
}

func upsertV0435Channel(p *InochiParameter, ch InochiChannel) {
	for i := range p.Channels {
		if p.Channels[i].PartID == ch.PartID && p.Channels[i].Property == ch.Property {
			p.Channels[i] = ch
			return
		}
	}
	p.Channels = append(p.Channels, ch)
}

func v0435SanitizeID(s string) string {
	var b strings.Builder
	prevUnderscore := false
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			prevUnderscore = false
		} else if !prevUnderscore && b.Len() > 0 {
			b.WriteByte('_')
			prevUnderscore = true
		}
	}
	out := strings.TrimRight(b.String(), "_")
	if out == "" {
		return "part"
	}
	return out
}
