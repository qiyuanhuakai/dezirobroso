package autorig

import (
	"crypto/sha1"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"math"
	"slices"
)

// MeshMode selects between alpha-contour CDT meshing and regular grid meshing.
type MeshMode string

const (
	// MeshModeContour uses GenerateContourMesh (with automatic grid fallback).
	MeshModeContour MeshMode = ""
	// MeshModeGrid uses GenerateGridMesh for all parts.
	MeshModeGrid MeshMode = "grid"
)

// RigOptions configures deterministic auto-rig generation in BuildRigPlan.
type RigOptions struct {
	MeshMode       MeshMode        `json:"mesh_mode,omitempty"`       // Default: MeshModeContour (alpha-contour CDT).
	DisablePhysics bool            `json:"disable_physics,omitempty"` // Disable hair/accessory SimplePhysics pendulums.
	EnableARKit52  bool            `json:"enable_arkit52,omitempty"`  // Add ARKit-52 micro-expression additive parameters & tracking.
	EnableVBridger bool            `json:"enable_vbridger,omitempty"` // Emit VBridger/ARKit-52 enhanced tracking presets.
	EnableSkeleton bool            `json:"enable_skeleton,omitempty"` // Emit optional 2D skeleton bone hierarchy (root->torso->neck->head, arms).
	MeshOptions    MeshOptions     `json:"mesh_options,omitempty"`    // Base options passed to GenerateContourMesh (Role is set per part).
	RoleOverrides  map[string]Role `json:"role_overrides,omitempty"`  // Explicit layer ID/Name -> Role overrides for auto-rig pipelines.
}

// MaskSource defines one Inochi2D stencil mask source (matches pilot.InochiMaskSource).
type MaskSource struct {
	Part string `json:"part_id"`
	Mode string `json:"mode"` // "Mask" or "DodgeMask"
}

// GroupPlan defines a hierarchical pivot transform group (matches pilot.InochiGroup).
type GroupPlan struct {
	Parent string    `json:"parent_id,omitempty"`
	ID     string    `json:"id"`
	Key    string    `json:"key,omitempty"` // Stable semantic key (e.g. "body", "head", "eye_L_group").
	Name   string    `json:"name"`
	Pivot  []float32 `json:"pivot_xy_px"`
	Parts  []string  `json:"part_ids"`
}

// PartPlan captures one rigged drawable part, its mesh, pivot, group, and masks.
type PartPlan struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Role        Role            `json:"role"`
	ZOrder      int             `json:"z_order"`
	GroupID     string          `json:"group_id,omitempty"`
	Pivot       [2]float32      `json:"pivot_xy_px"`
	TightBBox   image.Rectangle `json:"tight_bbox"`
	Mesh        *GeneratedMesh  `json:"mesh"`
	MaskSources []MaskSource    `json:"mask_sources,omitempty"`
}

// ChannelPlan binds a scalar transform or opacity curve to a part or group.
type ChannelPlan struct {
	PartID   string    `json:"part_id"`
	Property string    `json:"property"` // translate_x, translate_y, scale_x, scale_y, rotate_z, opacity
	Values   []float32 `json:"values"`
}

// DeformationPlan binds per-key vertex XY offsets (in pixels) to a meshed part.
type DeformationPlan struct {
	PartID  string        `json:"part_id"`
	Offsets [][][]float32 `json:"offsets_xy_px"` // [keyIndex][vertexIndex][2]
}

// TrackingPlan maps an external tracking input to a scalar parameter (matches pilot.InochiTracking).
type TrackingPlan struct {
	Source     string    `json:"source"`
	Kind       string    `json:"kind,omitempty"` // "", "blendshape", "bone_yaw", "bone_pitch", "bone_roll"
	InputRange []float32 `json:"input_range"`
	Inverse    bool      `json:"inverse,omitempty"`
}

// ParameterPlan defines an Inochi2D parameter with channels, deformations, and tracking.
type ParameterPlan struct {
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	Live2DAlias  string            `json:"live2d_alias,omitempty"`
	Keys         []float32         `json:"keys"`
	Default      *float32          `json:"default,omitempty"`
	Channels     []ChannelPlan     `json:"channels,omitempty"`
	Deformations []DeformationPlan `json:"deformations,omitempty"`
	Tracking     *TrackingPlan     `json:"tracking,omitempty"`
}

// PendulumPlan defines an Inochi2D SimplePhysics pendulum driving a dedicated parameter.
type PendulumPlan struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Parent    string    `json:"parent_id"`
	Parameter string    `json:"parameter_id"`
	ModelType string    `json:"model_type"` // "Pendulum" or "SpringPendulum"
	Anchor    []float32 `json:"anchor_xy_px"`
	Length    float32   `json:"length_px"`
	Damping   float32   `json:"damping"`
	Frequency float32   `json:"frequency"`
	Gain      float32   `json:"gain"`
}

// SessionBindingPlan matches the com.inochi2d.inochi-session.bindings extension item schema.
type SessionBindingPlan struct {
	Name        string     `json:"name"`
	SourceName  string     `json:"sourceName"`
	SourceType  string     `json:"sourceType"`  // "Blendshape", "BoneRotYaw", "BoneRotPitch", "BoneRotRoll"
	BindingType string     `json:"bindingType"` // "RatioBinding"
	ParameterID string     `json:"param_id"`
	InputRange  [2]float32 `json:"inRange"`
	OutputRange [2]float32 `json:"outRange"`
	Inverse     bool       `json:"inverse"`
	Preset      string     `json:"preset,omitempty"` // "standard", "arkit52", "vbridger"
}

// SkeletonBone describes one 2D skeletal bone for hybrid skeletal+parametric output.
type SkeletonBone struct {
	ID           string     `json:"id"`
	Name         string     `json:"name"`
	ParentID     string     `json:"parent_id,omitempty"`
	HeadXY       [2]float32 `json:"head_xy_px"`
	TailXY       [2]float32 `json:"tail_xy_px"`
	Length       float32    `json:"length_px"`
	AngleRad     float32    `json:"angle_rad"`
	BoundPartIDs []string   `json:"bound_part_ids,omitempty"`
}

// RigPlan is the complete deterministic Inochi2D-ready auto-rig output of BuildRigPlan.
type RigPlan struct {
	CanvasWidth     int                     `json:"canvas_width"`
	CanvasHeight    int                     `json:"canvas_height"`
	Groups          []GroupPlan             `json:"groups"`
	Parts           []PartPlan              `json:"parts"`
	Masks           map[string][]MaskSource `json:"masks,omitempty"`
	Parameters      []ParameterPlan         `json:"parameters"`
	Pendulums       []PendulumPlan          `json:"pendulums,omitempty"`
	SessionBindings []SessionBindingPlan    `json:"session_bindings,omitempty"`
	Skeleton        []SkeletonBone          `json:"skeleton,omitempty"`
	Warnings        []HealthWarning         `json:"warnings,omitempty"`
}

// BuildRigPlan deterministically synthesizes an Inochi2D-ready rig plan from
// a MeasureReport: hierarchical pivot groups, per-part CDT or grid meshes,
// iris-to-eye stencil masks, standard (+ optional ARKit-52) parameters and
// deformations, hair/accessory pendulums, Inochi Session tracking bindings, and
// an optional 2D skeleton hierarchy.
func BuildRigPlan(report *MeasureReport, opts RigOptions) (*RigPlan, error) {
	if report == nil {
		return nil, errors.New("autorig: BuildRigPlan requires a non-nil MeasureReport")
	}
	if report.CanvasWidth <= 0 || report.CanvasHeight <= 0 {
		return nil, errors.New("autorig: MeasureReport has invalid canvas dimensions")
	}

	// Collect non-empty measured layers.
	var active []LayerMetrics
	for _, l := range report.Layers {
		if !l.Empty {
			active = append(active, l)
		}
	}
	if len(active) == 0 {
		return nil, errors.New("autorig: MeasureReport contains no non-empty layers")
	}

	plan := &RigPlan{
		CanvasWidth:  report.CanvasWidth,
		CanvasHeight: report.CanvasHeight,
		Masks:        make(map[string][]MaskSource),
		Warnings:     append([]HealthWarning(nil), report.Warnings...),
	}

	// 1. Build per-part meshes and lookup indexes.
	partByID := make(map[string]*PartPlan, len(active))
	partsByRole := make(map[Role][]*PartPlan)
	metricsByID := make(map[string]LayerMetrics, len(active))

	plan.Parts = make([]PartPlan, len(active))
	for i, m := range active {
		mesh, err := buildPartMesh(m, opts)
		if err != nil {
			return nil, fmt.Errorf("autorig: mesh for part %q (%s): %w", m.Name, m.ID, err)
		}
		plan.Parts[i] = PartPlan{
			ID:        m.ID,
			Name:      m.Name,
			Role:      m.Role,
			ZOrder:    m.ZOrder,
			Pivot:     [2]float32{float32(m.SuggestedPivot[0]), float32(m.SuggestedPivot[1])},
			TightBBox: m.TightBBox,
			Mesh:      mesh,
		}
		metricsByID[m.ID] = m
	}
	for i := range plan.Parts {
		pp := &plan.Parts[i]
		partByID[pp.ID] = pp
		partsByRole[pp.Role] = append(partsByRole[pp.Role], pp)
	}

	firstPart := func(role Role) *PartPlan {
		list := partsByRole[role]
		if len(list) == 0 {
			return nil
		}
		return list[0]
	}

	// 2. Stencil masks: iris_L masked by eye_L, iris_R masked by eye_R.
	if eyeL := firstPart(RoleEyeL); eyeL != nil {
		for _, irisL := range partsByRole[RoleIrisL] {
			if irisL.ID != eyeL.ID {
				src := []MaskSource{{Part: eyeL.ID, Mode: "Mask"}}
				plan.Masks[irisL.ID] = src
				irisL.MaskSources = src
			}
		}
	}
	if eyeR := firstPart(RoleEyeR); eyeR != nil {
		for _, irisR := range partsByRole[RoleIrisR] {
			if irisR.ID != eyeR.ID {
				src := []MaskSource{{Part: eyeR.ID, Mode: "Mask"}}
				plan.Masks[irisR.ID] = src
				irisR.MaskSources = src
			}
		}
	}
	if len(plan.Masks) == 0 {
		plan.Masks = nil
	}

	// 3. Build hierarchical pivot groups (omitting empty groups).
	groupByKey := buildHierarchyGroups(plan, partsByRole, metricsByID)

	// Reference dimensions for proportional animation ranges.
	facePart := firstPart(RoleFace)
	faceW, faceH := float64(report.CanvasWidth)*0.30, float64(report.CanvasHeight)*0.30
	if facePart != nil {
		faceW = math.Max(float64(facePart.TightBBox.Dx()), 16)
		faceH = math.Max(float64(facePart.TightBBox.Dy()), 16)
	}
	bodyH := float64(report.CanvasHeight) * 0.45
	if torso := firstPart(RoleTorso); torso != nil {
		bodyH = math.Max(float64(torso.TightBBox.Dy()), 24)
	}

	// Helper to append a parameter only if it has >= 1 active channel or deformation.
	addParam := func(p ParameterPlan) *ParameterPlan {
		if len(p.Channels) == 0 && len(p.Deformations) == 0 {
			return nil
		}
		if p.ID == "" {
			p.ID = deterministicUUID("dezirobroso/autorig/param/" + p.Name)
		}
		plan.Parameters = append(plan.Parameters, p)
		return &plan.Parameters[len(plan.Parameters)-1]
	}

	groupID := func(key string) string {
		if g, ok := groupByKey[key]; ok {
			return g.ID
		}
		return ""
	}

	// 4. Standard Parameters
	// 4a. Head::Yaw (ParamAngleX)
	{
		yaw := ParameterPlan{
			Name:        "Head::Yaw",
			Live2DAlias: "ParamAngleX",
			Keys:        []float32{-1, 0, 1},
			Default:     f32Ptr(0),
			Tracking: &TrackingPlan{
				Source:     "HeadYaw",
				Kind:       "bone_yaw",
				InputRange: []float32{-30, 30},
			},
		}
		addParallaxX := func(key string, factor float64) {
			if gid := groupID(key); gid != "" {
				dx := float32(faceW * factor)
				yaw.Channels = append(yaw.Channels, ChannelPlan{
					PartID: gid, Property: "translate_x", Values: []float32{-dx, 0, dx},
				})
			}
		}
		addParallaxX("face_group", 0.04)
		addParallaxX("eye_L_group", 0.08)
		addParallaxX("eye_R_group", 0.08)
		addParallaxX("brow_L_group", 0.08)
		addParallaxX("brow_R_group", 0.08)
		addParallaxX("mouth_group", 0.09)
		addParallaxX("hair_front_group", 0.10)
		addParallaxX("hair_side_L_group", 0.05)
		addParallaxX("hair_side_R_group", 0.05)
		addParallaxX("hair_back_group", -0.07)
		if gid := groupID("eye_L_group"); gid != "" {
			yaw.Channels = append(yaw.Channels, ChannelPlan{
				PartID: gid, Property: "scale_x", Values: []float32{0.88, 1.0, 1.05},
			})
		}
		if gid := groupID("eye_R_group"); gid != "" {
			yaw.Channels = append(yaw.Channels, ChannelPlan{
				PartID: gid, Property: "scale_x", Values: []float32{1.05, 1.0, 0.88},
			})
		}
		if facePart != nil {
			yaw.Deformations = append(yaw.Deformations, makeHeadYawDeform(facePart, faceW))
		}
		if hf := firstPart(RoleHairFront); hf != nil {
			yaw.Deformations = append(yaw.Deformations, makeHeadYawDeform(hf, faceW*0.75))
		}
		addParam(yaw)
	}

	// 4b. Head::Pitch (ParamAngleY)
	{
		pitch := ParameterPlan{
			Name:        "Head::Pitch",
			Live2DAlias: "ParamAngleY",
			Keys:        []float32{-1, 0, 1},
			Default:     f32Ptr(0),
			Tracking: &TrackingPlan{
				Source:     "HeadPitch",
				Kind:       "bone_pitch",
				InputRange: []float32{-30, 30},
			},
		}
		addParallaxY := func(key string, factor float64) {
			if gid := groupID(key); gid != "" {
				dy := float32(faceH * factor)
				pitch.Channels = append(pitch.Channels, ChannelPlan{
					PartID: gid, Property: "translate_y", Values: []float32{-dy, 0, dy},
				})
			}
		}
		addParallaxY("face_group", 0.035)
		addParallaxY("eye_L_group", 0.07)
		addParallaxY("eye_R_group", 0.07)
		addParallaxY("brow_L_group", 0.075)
		addParallaxY("brow_R_group", 0.075)
		addParallaxY("mouth_group", 0.08)
		addParallaxY("hair_front_group", 0.06)
		addParallaxY("hair_back_group", -0.06)
		if facePart != nil {
			pitch.Deformations = append(pitch.Deformations, makeHeadPitchDeform(facePart, faceH))
		}
		addParam(pitch)
	}

	// 4c. Head::Roll (ParamAngleZ)
	if headGID := groupID("head"); headGID != "" {
		addParam(ParameterPlan{
			Name:        "Head::Roll",
			Live2DAlias: "ParamAngleZ",
			Keys:        []float32{-1, 0, 1},
			Default:     f32Ptr(0),
			Channels: []ChannelPlan{{
				PartID:   headGID,
				Property: "rotate_z",
				Values:   []float32{-0.35, 0, 0.35},
			}},
			Tracking: &TrackingPlan{
				Source:     "HeadRoll",
				Kind:       "bone_roll",
				InputRange: []float32{-30, 30},
			},
		})
	}

	// 4d. Eye::BlinkL & Eye::BlinkR
	addEyeBlink := func(paramName, alias, source string, eyeRole, lashRole Role) {
		eye := firstPart(eyeRole)
		lash := firstPart(lashRole)
		if eye == nil && lash == nil {
			return
		}
		p := ParameterPlan{
			Name:        paramName,
			Live2DAlias: alias,
			Keys:        []float32{0, 1},
			Default:     f32Ptr(0),
			Tracking: &TrackingPlan{
				Source:     source,
				Kind:       "blendshape",
				InputRange: []float32{0, 1},
			},
		}
		if eye != nil {
			p.Deformations = append(p.Deformations, makeEyeBlinkDeform(eye))
		}
		if lash != nil {
			dropY := float32(float64(lash.TightBBox.Dy()) * 0.65)
			if eye != nil {
				dropY = float32(float64(eye.TightBBox.Dy()) * 0.45)
			}
			p.Channels = append(p.Channels, ChannelPlan{
				PartID: lash.ID, Property: "translate_y", Values: []float32{0, dropY},
			})
		}
		addParam(p)
	}
	addEyeBlink("Eye::BlinkL", "ParamEyeLOpen", "eyeBlinkLeft", RoleEyeL, RoleLashL)
	addEyeBlink("Eye::BlinkR", "ParamEyeROpen", "eyeBlinkRight", RoleEyeR, RoleLashR)

	// 4e. Eye::GazeX & Eye::GazeY
	{
		gazeX := ParameterPlan{
			Name:        "Eye::GazeX",
			Live2DAlias: "ParamEyeBallX",
			Keys:        []float32{-1, 0, 1},
			Default:     f32Ptr(0),
			Tracking: &TrackingPlan{
				Source:     "eyeLookOutLeft",
				Kind:       "blendshape",
				InputRange: []float32{-1, 1},
			},
		}
		gazeY := ParameterPlan{
			Name:        "Eye::GazeY",
			Live2DAlias: "ParamEyeBallY",
			Keys:        []float32{-1, 0, 1},
			Default:     f32Ptr(0),
			Tracking: &TrackingPlan{
				Source:     "eyeLookUpLeft",
				Kind:       "blendshape",
				InputRange: []float32{-1, 1},
			},
		}
		addIrisGaze := func(irisRole, eyeRole Role) {
			eye := firstPart(eyeRole)
			for _, iris := range partsByRole[irisRole] {
				travelX := float64(iris.TightBBox.Dx()) * 0.25
				travelY := float64(iris.TightBBox.Dy()) * 0.20
				if eye != nil {
					if slackX := float64(eye.TightBBox.Dx()-iris.TightBBox.Dx()) * 0.45; slackX > travelX {
						travelX = slackX
					}
					if slackY := float64(eye.TightBBox.Dy()-iris.TightBBox.Dy()) * 0.40; slackY > travelY {
						travelY = slackY
					}
				}
				tx := float32(clampFloat(travelX, 2, faceW*0.12))
				ty := float32(clampFloat(travelY, 2, faceH*0.10))
				gazeX.Channels = append(gazeX.Channels, ChannelPlan{
					PartID: iris.ID, Property: "translate_x", Values: []float32{-tx, 0, tx},
				})
				gazeY.Channels = append(gazeY.Channels, ChannelPlan{
					PartID: iris.ID, Property: "translate_y", Values: []float32{-ty, 0, ty},
				})
			}
		}
		addIrisGaze(RoleIrisL, RoleEyeL)
		addIrisGaze(RoleIrisR, RoleEyeR)
		addParam(gazeX)
		addParam(gazeY)
	}

	// 4f. Mouth::Open & Mouth::Form
	if mouth := firstPart(RoleMouth); mouth != nil {
		addParam(ParameterPlan{
			Name:         "Mouth::Open",
			Live2DAlias:  "ParamMouthOpenY",
			Keys:         []float32{0, 1},
			Default:      f32Ptr(0),
			Deformations: []DeformationPlan{makeMouthOpenDeform(mouth, faceH)},
			Tracking: &TrackingPlan{
				Source:     "jawOpen",
				Kind:       "blendshape",
				InputRange: []float32{0, 1},
			},
		})
		addParam(ParameterPlan{
			Name:         "Mouth::Form",
			Live2DAlias:  "ParamMouthForm",
			Keys:         []float32{-1, 0, 1},
			Default:      f32Ptr(0),
			Deformations: []DeformationPlan{makeMouthFormDeform(mouth)},
			Tracking: &TrackingPlan{
				Source:     "mouthSmileLeft",
				Kind:       "blendshape",
				InputRange: []float32{-1, 1},
			},
		})
	}

	// 4g. Brow::YL & Brow::YR
	addBrowY := func(paramName, alias, source, groupKey string, browRole Role) {
		targetID := groupID(groupKey)
		brow := firstPart(browRole)
		if targetID == "" && brow != nil {
			targetID = brow.ID
		}
		if targetID == "" {
			return
		}
		travel := faceH * 0.045
		if brow != nil {
			travel = math.Max(travel, float64(brow.TightBBox.Dy())*0.6)
		}
		dy := float32(clampFloat(travel, 2, faceH*0.12))
		addParam(ParameterPlan{
			Name:        paramName,
			Live2DAlias: alias,
			Keys:        []float32{-1, 0, 1},
			Default:     f32Ptr(0),
			Channels: []ChannelPlan{{
				PartID:   targetID,
				Property: "translate_y",
				Values:   []float32{dy, 0, -dy}, // +1 raises brow (negative Y in screen coords)
			}},
			Tracking: &TrackingPlan{
				Source:     source,
				Kind:       "blendshape",
				InputRange: []float32{-1, 1},
			},
		})
	}
	addBrowY("Brow::YL", "ParamBrowLY", "browOuterUpLeft", "brow_L_group", RoleBrowL)
	addBrowY("Brow::YR", "ParamBrowRY", "browOuterUpRight", "brow_R_group", RoleBrowR)

	// 4h. Body::Breath
	if bodyGID := groupID("body"); bodyGID != "" {
		lift := float32(clampFloat(bodyH*0.012, 1.5, 12.0))
		breath := ParameterPlan{
			Name:        "Body::Breath",
			Live2DAlias: "ParamBreath",
			Keys:        []float32{0, 1},
			Default:     f32Ptr(0),
			Channels: []ChannelPlan{
				{PartID: bodyGID, Property: "translate_y", Values: []float32{0, -lift}},
				{PartID: bodyGID, Property: "scale_y", Values: []float32{1.0, 1.015}},
				{PartID: bodyGID, Property: "scale_x", Values: []float32{1.0, 1.008}},
			},
		}
		if armLG := groupID("arm_L_group"); armLG != "" {
			breath.Channels = append(breath.Channels, ChannelPlan{
				PartID: armLG, Property: "rotate_z", Values: []float32{0, -0.025},
			})
		}
		if armRG := groupID("arm_R_group"); armRG != "" {
			breath.Channels = append(breath.Channels, ChannelPlan{
				PartID: armRG, Property: "rotate_z", Values: []float32{0, 0.025},
			})
		}
		addParam(breath)
	}

	// 5. Optional ARKit-52 Micro-Expression Additive Parameters
	if opts.EnableARKit52 {
		addARKit52MicroParams(addParam, firstPart, faceW, faceH)
	}

	// 6. Secondary Physics Pendulums (hair_front, hair_side_L/R, hair_back, accessory)
	if !opts.DisablePhysics {
		addPhysicsPendulums(plan, addParam, partsByRole, groupByKey)
	}

	// 7. Inochi Session Tracking Bindings (com.inochi2d.inochi-session.bindings)
	plan.SessionBindings = buildSessionBindings(plan.Parameters, opts)

	// 8. Optional Basic 2D Skeleton Plan
	if opts.EnableSkeleton {
		plan.Skeleton = buildSkeletonPlan(plan, partsByRole, report.CanvasWidth, report.CanvasHeight)
	}

	return plan, nil
}

func buildPartMesh(m LayerMetrics, opts RigOptions) (*GeneratedMesh, error) {
	if opts.MeshMode == MeshModeGrid {
		cols, rows := gridDimsForRole(m.Role)
		return GenerateGridMesh(cols, rows)
	}
	mo := opts.MeshOptions
	mo.Role = m.Role
	return GenerateContourMesh(m.CroppedImage, mo)
}

func gridDimsForRole(role Role) (int, int) {
	switch role {
	case RoleFace, RoleHairFront, RoleHairBack, RoleHairSideL, RoleHairSideR:
		return 7, 7
	case RoleEyeL, RoleEyeR, RoleMouth:
		return 5, 4
	case RoleBrowL, RoleBrowR, RoleLashL, RoleLashR, RoleTorso, RoleArmL, RoleArmR:
		return 4, 4
	default:
		return 3, 3
	}
}

func buildHierarchyGroups(plan *RigPlan, partsByRole map[Role][]*PartPlan, metricsByID map[string]LayerMetrics) map[string]*GroupPlan {
	canvasCX := float32(plan.CanvasWidth) * 0.5
	canvasCY := float32(plan.CanvasHeight) * 0.5

	type groupSpec struct {
		key       string
		name      string
		parentKey string
		roles     []Role
	}

	specs := []groupSpec{
		{key: "body", name: "Body", parentKey: "root", roles: []Role{RoleTorso, RoleNeck, RoleUnknown}},
		{key: "arm_L_group", name: "Arm_L", parentKey: "body", roles: []Role{RoleArmL}},
		{key: "arm_R_group", name: "Arm_R", parentKey: "body", roles: []Role{RoleArmR}},
		{key: "head", name: "Head", parentKey: "body"},
		{key: "hair_back_group", name: "Hair_Back", parentKey: "head", roles: []Role{RoleHairBack}},
		{key: "face_group", name: "Face", parentKey: "head", roles: []Role{RoleFace, RoleNose, RoleBlush}},
		{key: "eye_L_group", name: "Eye_L", parentKey: "head", roles: []Role{RoleEyeL, RoleIrisL, RoleLashL}},
		{key: "eye_R_group", name: "Eye_R", parentKey: "head", roles: []Role{RoleEyeR, RoleIrisR, RoleLashR}},
		{key: "brow_L_group", name: "Brow_L", parentKey: "head", roles: []Role{RoleBrowL}},
		{key: "brow_R_group", name: "Brow_R", parentKey: "head", roles: []Role{RoleBrowR}},
		{key: "mouth_group", name: "Mouth", parentKey: "head", roles: []Role{RoleMouth}},
		{key: "hair_front_group", name: "Hair_Front", parentKey: "head", roles: []Role{RoleHairFront}},
		{key: "hair_side_L_group", name: "Hair_Side_L", parentKey: "head", roles: []Role{RoleHairSideL}},
		{key: "hair_side_R_group", name: "Hair_Side_R", parentKey: "head", roles: []Role{RoleHairSideR}},
		{key: "accessory_group", name: "Accessory", parentKey: "head", roles: []Role{RoleAccessory}},
	}

	directParts := make(map[string][]*PartPlan, len(specs))
	for _, s := range specs {
		for _, r := range s.roles {
			directParts[s.key] = append(directParts[s.key], partsByRole[r]...)
		}
	}

	// Determine which groups are non-empty (own parts directly or transitively).
	hasContent := make(map[string]bool, len(specs))
	for _, s := range specs {
		if len(directParts[s.key]) > 0 {
			hasContent[s.key] = true
		}
	}
	// Propagate bottom-up through parent chain.
	parentOf := make(map[string]string, len(specs))
	for _, s := range specs {
		parentOf[s.key] = s.parentKey
	}
	for _, s := range specs {
		if hasContent[s.key] {
			for p := s.parentKey; p != "" && p != "root"; p = parentOf[p] {
				hasContent[p] = true
			}
		}
	}

	idOf := make(map[string]string, len(specs))
	for _, s := range specs {
		if hasContent[s.key] {
			idOf[s.key] = deterministicUUID("dezirobroso/autorig/group/" + s.key)
		}
	}

	pivotForGroup := func(s groupSpec) []float32 {
		switch s.key {
		case "body":
			if list := partsByRole[RoleTorso]; len(list) > 0 {
				return []float32{list[0].Pivot[0], list[0].Pivot[1]}
			}
			if list := partsByRole[RoleNeck]; len(list) > 0 {
				return []float32{list[0].Pivot[0], list[0].Pivot[1]}
			}
			if list := partsByRole[RoleFace]; len(list) > 0 {
				return []float32{list[0].Pivot[0], float32(clampFloat(float64(list[0].TightBBox.Max.Y), 0, float64(plan.CanvasHeight)))}
			}
			return []float32{canvasCX, float32(plan.CanvasHeight) * 0.85}
		case "head":
			if list := partsByRole[RoleFace]; len(list) > 0 {
				return []float32{list[0].Pivot[0], list[0].Pivot[1]}
			}
			if list := partsByRole[RoleNeck]; len(list) > 0 {
				m := metricsByID[list[0].ID]
				return []float32{float32(m.Centroid[0]), float32(m.TightBBox.Min.Y)}
			}
			return []float32{canvasCX, canvasCY}
		default:
			if list := directParts[s.key]; len(list) > 0 {
				return []float32{list[0].Pivot[0], list[0].Pivot[1]}
			}
			return []float32{canvasCX, canvasCY}
		}
	}

	plan.Groups = make([]GroupPlan, 0, len(idOf))
	for _, s := range specs {
		if !hasContent[s.key] {
			continue
		}
		parentID := "root"
		if s.parentKey != "root" && idOf[s.parentKey] != "" {
			parentID = idOf[s.parentKey]
		}
		partIDs := make([]string, 0, len(directParts[s.key]))
		for _, p := range directParts[s.key] {
			partIDs = append(partIDs, p.ID)
			p.GroupID = idOf[s.key]
		}
		pivot := pivotForGroup(s)
		pivot[0] = float32(clampFloat(float64(pivot[0]), 0, float64(plan.CanvasWidth)))
		pivot[1] = float32(clampFloat(float64(pivot[1]), 0, float64(plan.CanvasHeight)))
		plan.Groups = append(plan.Groups, GroupPlan{
			Parent: parentID,
			ID:     idOf[s.key],
			Key:    s.key,
			Name:   s.name,
			Pivot:  pivot,
			Parts:  partIDs,
		})
	}

	out := make(map[string]*GroupPlan, len(plan.Groups))
	for i := range plan.Groups {
		out[plan.Groups[i].Key] = &plan.Groups[i]
	}
	return out
}

func makeHeadYawDeform(part *PartPlan, faceW float64) DeformationPlan {
	n := part.Mesh.VertexCount
	ampX := faceW * 0.06
	ampY := faceW * 0.015
	neg := make([][]float32, n)
	neu := make([][]float32, n)
	pos := make([][]float32, n)
	for i := 0; i < n; i++ {
		u := part.Mesh.XY[2*i]
		v := part.Mesh.XY[2*i+1]
		// Center of face shifts more than silhouette edge -> 2.5D spherical turn feel.
		centerWeight := 1.0 - 0.55*math.Pow(2.0*u-1.0, 2)
		dx := ampX * centerWeight
		// Subtle perspective height tilt on far/near cheek.
		dy := ampY * (u - 0.5) * (2.0*v - 1.0)
		neg[i] = []float32{float32(-dx), float32(-dy)}
		neu[i] = []float32{0, 0}
		pos[i] = []float32{float32(dx), float32(dy)}
	}
	return DeformationPlan{
		PartID:  part.ID,
		Offsets: [][][]float32{neg, neu, pos},
	}
}

func makeHeadPitchDeform(part *PartPlan, faceH float64) DeformationPlan {
	n := part.Mesh.VertexCount
	ampY := faceH * 0.055
	ampX := faceH * 0.015
	neg := make([][]float32, n)
	neu := make([][]float32, n)
	pos := make([][]float32, n)
	for i := 0; i < n; i++ {
		u := part.Mesh.XY[2*i]
		v := part.Mesh.XY[2*i+1]
		centerWeight := 1.0 - 0.50*math.Pow(2.0*v-1.0, 2)
		dy := ampY * centerWeight
		dx := ampX * (2.0*u - 1.0) * (v - 0.5)
		neg[i] = []float32{float32(-dx), float32(-dy)}
		neu[i] = []float32{0, 0}
		pos[i] = []float32{float32(dx), float32(dy)}
	}
	return DeformationPlan{
		PartID:  part.ID,
		Offsets: [][][]float32{neg, neu, pos},
	}
}

func makeEyeBlinkDeform(eye *PartPlan) DeformationPlan {
	n := eye.Mesh.VertexCount
	h := float64(max(eye.TightBBox.Dy(), 4))
	closeLine := 0.62 // Eyelids meet slightly below geometric center.
	openFrame := make([][]float32, n)
	closedFrame := make([][]float32, n)
	for i := 0; i < n; i++ {
		u := eye.Mesh.XY[2*i]
		v := eye.Mesh.XY[2*i+1]
		// Slight downward arch at corners for natural anime/Live2D blink curve.
		arch := 0.06 * math.Pow(2.0*u-1.0, 2)
		targetV := clampFloat(closeLine+arch, 0.2, 0.9)
		// Pull vertices ~92% of the way to the eyelid closure line without collapsing to 0 area.
		dy := (targetV - v) * h * 0.90
		openFrame[i] = []float32{0, 0}
		closedFrame[i] = []float32{0, float32(dy)}
	}
	return DeformationPlan{
		PartID:  eye.ID,
		Offsets: [][][]float32{openFrame, closedFrame},
	}
}

func makeMouthOpenDeform(mouth *PartPlan, faceH float64) DeformationPlan {
	n := mouth.Mesh.VertexCount
	h := math.Max(float64(mouth.TightBBox.Dy()), faceH*0.06)
	openAmp := h * 0.55
	closed := make([][]float32, n)
	opened := make([][]float32, n)
	for i := 0; i < n; i++ {
		u := mouth.Mesh.XY[2*i]
		v := mouth.Mesh.XY[2*i+1]
		// Center opens wider than corners.
		arch := 1.0 - 0.65*math.Pow(2.0*u-1.0, 2)
		dy := 0.0
		if v < 0.45 {
			dy = -(0.45 - v) * openAmp * 0.45 * arch
		} else {
			dy = (v - 0.45) * openAmp * 1.15 * arch
		}
		closed[i] = []float32{0, 0}
		opened[i] = []float32{0, float32(dy)}
	}
	return DeformationPlan{
		PartID:  mouth.ID,
		Offsets: [][][]float32{closed, opened},
	}
}

func makeMouthFormDeform(mouth *PartPlan) DeformationPlan {
	n := mouth.Mesh.VertexCount
	w := float64(max(mouth.TightBBox.Dx(), 8))
	h := float64(max(mouth.TightBBox.Dy(), 4))
	frown := make([][]float32, n)
	neutral := make([][]float32, n)
	smile := make([][]float32, n)
	for i := 0; i < n; i++ {
		u := mouth.Mesh.XY[2*i]
		dxNorm := 2.0*u - 1.0 // -1 left corner, +1 right corner
		corner := math.Abs(dxNorm)
		cornerSq := corner * corner
		// Smile: corners widen (+X outward) and lift (-Y upward).
		smileX := dxNorm * w * 0.14 * corner
		smileY := -h * 0.35 * cornerSq
		// Frown: corners narrow inward and droop (+Y downward).
		frownX := -dxNorm * w * 0.12 * corner
		frownY := h * 0.30 * cornerSq
		frown[i] = []float32{float32(frownX), float32(frownY)}
		neutral[i] = []float32{0, 0}
		smile[i] = []float32{float32(smileX), float32(smileY)}
	}
	return DeformationPlan{
		PartID:  mouth.ID,
		Offsets: [][][]float32{frown, neutral, smile},
	}
}

func addARKit52MicroParams(
	addParam func(ParameterPlan) *ParameterPlan,
	firstPart func(Role) *PartPlan,
	faceW, faceH float64,
) {
	// 1. CheekPuff
	if face := firstPart(RoleFace); face != nil {
		n := face.Mesh.VertexCount
		zero := make([][]float32, n)
		puff := make([][]float32, n)
		for i := 0; i < n; i++ {
			u := face.Mesh.XY[2*i]
			v := face.Mesh.XY[2*i+1]
			// Cheek region is lower-mid face (v in ~0.45..0.85), outward from center.
			vy := math.Exp(-math.Pow((v-0.65)/0.18, 2))
			dxNorm := 2.0*u - 1.0
			dx := dxNorm * faceW * 0.065 * vy
			dy := (v - 0.65) * faceH * 0.02 * vy
			zero[i] = []float32{0, 0}
			puff[i] = []float32{float32(dx), float32(dy)}
		}
		p := ParameterPlan{
			Name:         "ARKit::CheekPuff",
			Live2DAlias:  "CheekPuff",
			Keys:         []float32{0, 1},
			Default:      f32Ptr(0),
			Deformations: []DeformationPlan{{PartID: face.ID, Offsets: [][][]float32{zero, puff}}},
			Tracking:     &TrackingPlan{Source: "cheekPuff", Kind: "blendshape", InputRange: []float32{0, 1}},
		}
		if blush := firstPart(RoleBlush); blush != nil {
			p.Channels = append(p.Channels, ChannelPlan{PartID: blush.ID, Property: "scale_x", Values: []float32{1.0, 1.08}})
		}
		addParam(p)
	}

	// 2. MouthFunnel & MouthPucker & MouthSmileL & MouthSmileR
	if mouth := firstPart(RoleMouth); mouth != nil {
		n := mouth.Mesh.VertexCount
		w := float64(max(mouth.TightBBox.Dx(), 8))
		h := float64(max(mouth.TightBBox.Dy(), 4))

		// MouthFunnel: pinch horizontally, expand vertically into an "O".
		{
			zero, act := make([][]float32, n), make([][]float32, n)
			for i := 0; i < n; i++ {
				u, v := mouth.Mesh.XY[2*i], mouth.Mesh.XY[2*i+1]
				zero[i] = []float32{0, 0}
				act[i] = []float32{
					float32(-(2.0*u - 1.0) * w * 0.18),
					float32((2.0*v - 1.0) * h * 0.25),
				}
			}
			addParam(ParameterPlan{
				Name:         "ARKit::MouthFunnel",
				Live2DAlias:  "MouthFunnel",
				Keys:         []float32{0, 1},
				Default:      f32Ptr(0),
				Deformations: []DeformationPlan{{PartID: mouth.ID, Offsets: [][][]float32{zero, act}}},
				Tracking:     &TrackingPlan{Source: "mouthFunnel", Kind: "blendshape", InputRange: []float32{0, 1}},
			})
		}

		// MouthPucker: stronger inward horizontal purse.
		{
			zero, act := make([][]float32, n), make([][]float32, n)
			for i := 0; i < n; i++ {
				u, v := mouth.Mesh.XY[2*i], mouth.Mesh.XY[2*i+1]
				zero[i] = []float32{0, 0}
				act[i] = []float32{
					float32(-(2.0*u - 1.0) * w * 0.28),
					float32((2.0*v - 1.0) * h * 0.12),
				}
			}
			addParam(ParameterPlan{
				Name:         "ARKit::MouthPucker",
				Live2DAlias:  "MouthPucker",
				Keys:         []float32{0, 1},
				Default:      f32Ptr(0),
				Deformations: []DeformationPlan{{PartID: mouth.ID, Offsets: [][][]float32{zero, act}}},
				Tracking:     &TrackingPlan{Source: "mouthPucker", Kind: "blendshape", InputRange: []float32{0, 1}},
			})
		}

		// MouthSmileL & MouthSmileR: asymmetric corner lift.
		addSideSmile := func(name, alias, src string, rightSide bool) {
			zero, act := make([][]float32, n), make([][]float32, n)
			for i := 0; i < n; i++ {
				u := mouth.Mesh.XY[2*i]
				weight := 0.0
				dir := -1.0
				if rightSide {
					if u > 0.5 {
						weight = (u - 0.5) * 2.0
					}
					dir = 1.0
				} else {
					if u < 0.5 {
						weight = (0.5 - u) * 2.0
					}
					dir = -1.0
				}
				zero[i] = []float32{0, 0}
				act[i] = []float32{
					float32(dir * w * 0.12 * weight),
					float32(-h * 0.35 * weight * weight),
				}
			}
			addParam(ParameterPlan{
				Name:         name,
				Live2DAlias:  alias,
				Keys:         []float32{0, 1},
				Default:      f32Ptr(0),
				Deformations: []DeformationPlan{{PartID: mouth.ID, Offsets: [][][]float32{zero, act}}},
				Tracking:     &TrackingPlan{Source: src, Kind: "blendshape", InputRange: []float32{0, 1}},
			})
		}
		addSideSmile("ARKit::MouthSmileL", "MouthSmileL", "mouthSmileLeft", false)
		addSideSmile("ARKit::MouthSmileR", "MouthSmileR", "mouthSmileRight", true)
	}

	// 3. EyeSquintL & EyeSquintR
	addSquint := func(name, alias, src string, role Role) {
		eye := firstPart(role)
		if eye == nil {
			return
		}
		n := eye.Mesh.VertexCount
		h := float64(max(eye.TightBBox.Dy(), 4))
		zero, act := make([][]float32, n), make([][]float32, n)
		for i := 0; i < n; i++ {
			v := eye.Mesh.XY[2*i+1]
			dy := 0.0
			if v > 0.5 {
				dy = -(v - 0.5) * h * 0.55
			}
			zero[i] = []float32{0, 0}
			act[i] = []float32{0, float32(dy)}
		}
		addParam(ParameterPlan{
			Name:         name,
			Live2DAlias:  alias,
			Keys:         []float32{0, 1},
			Default:      f32Ptr(0),
			Deformations: []DeformationPlan{{PartID: eye.ID, Offsets: [][][]float32{zero, act}}},
			Tracking:     &TrackingPlan{Source: src, Kind: "blendshape", InputRange: []float32{0, 1}},
		})
	}
	addSquint("ARKit::EyeSquintL", "EyeSquintL", "eyeSquintLeft", RoleEyeL)
	addSquint("ARKit::EyeSquintR", "EyeSquintR", "eyeSquintRight", RoleEyeR)
}

func addPhysicsPendulums(
	plan *RigPlan,
	addParam func(ParameterPlan) *ParameterPlan,
	partsByRole map[Role][]*PartPlan,
	groupByKey map[string]*GroupPlan,
) {
	type physicsSpec struct {
		role      Role
		label     string
		modelType string
		damping   float32
		freq      float32
		gain      float32
		swayRatio float64
	}

	specs := []physicsSpec{
		{role: RoleHairFront, label: "HairFront", modelType: "Pendulum", damping: 0.45, freq: 1.4, gain: 0.9, swayRatio: 0.14},
		{role: RoleHairSideL, label: "HairSideL", modelType: "SpringPendulum", damping: 0.38, freq: 1.2, gain: 1.1, swayRatio: 0.22},
		{role: RoleHairSideR, label: "HairSideR", modelType: "SpringPendulum", damping: 0.38, freq: 1.2, gain: 1.1, swayRatio: 0.22},
		{role: RoleHairBack, label: "HairBack", modelType: "SpringPendulum", damping: 0.35, freq: 1.0, gain: 1.2, swayRatio: 0.20},
		{role: RoleAccessory, label: "Accessory", modelType: "Pendulum", damping: 0.40, freq: 1.6, gain: 1.0, swayRatio: 0.18},
	}

	parentID := "root"
	if head, ok := groupByKey["head"]; ok {
		parentID = head.ID
	} else if body, ok := groupByKey["body"]; ok {
		parentID = body.ID
	}

	for _, sp := range specs {
		parts := partsByRole[sp.role]
		for idx, part := range parts {
			suffix := sp.label
			if len(parts) > 1 {
				suffix = fmt.Sprintf("%s_%d", sp.label, idx+1)
			}
			paramName := "Physics::" + suffix
			swayPx := clampFloat(float64(part.TightBBox.Dy())*sp.swayRatio, 6, 80)

			// Root-pinned sway deformation: v=0 pinned at top, tips swing cleanly.
			n := part.Mesh.VertexCount
			neg := make([][]float32, n)
			neu := make([][]float32, n)
			pos := make([][]float32, n)
			for i := 0; i < n; i++ {
				v := part.Mesh.XY[2*i+1]
				w := math.Pow(v, 1.5)
				dx := swayPx * w
				dy := -swayPx * 0.12 * w * w
				neg[i] = []float32{float32(-dx), float32(dy)}
				neu[i] = []float32{0, 0}
				pos[i] = []float32{float32(dx), float32(dy)}
			}

			param := addParam(ParameterPlan{
				Name:    paramName,
				Keys:    []float32{-1, 0, 1},
				Default: f32Ptr(0),
				Deformations: []DeformationPlan{{
					PartID:  part.ID,
					Offsets: [][][]float32{neg, neu, pos},
				}},
			})
			if param == nil {
				continue
			}

			length := float32(clampFloat(float64(part.TightBBox.Dy())*0.75, 20, float64(plan.CanvasHeight)*0.5))
			plan.Pendulums = append(plan.Pendulums, PendulumPlan{
				ID:        deterministicUUID("dezirobroso/autorig/pendulum/" + suffix + "/" + part.ID),
				Name:      "Pendulum::" + suffix,
				Parent:    parentID,
				Parameter: param.ID,
				ModelType: sp.modelType,
				Anchor:    []float32{part.Pivot[0], part.Pivot[1]},
				Length:    length,
				Damping:   sp.damping,
				Frequency: sp.freq,
				Gain:      sp.gain,
			})
		}
	}
}

func buildSessionBindings(params []ParameterPlan, opts RigOptions) []SessionBindingPlan {
	var out []SessionBindingPlan
	for _, p := range params {
		if p.Tracking == nil || len(p.Tracking.InputRange) != 2 || len(p.Keys) < 2 {
			continue
		}
		srcType := "Blendshape"
		switch p.Tracking.Kind {
		case "bone_yaw":
			srcType = "BoneRotYaw"
		case "bone_pitch":
			srcType = "BoneRotPitch"
		case "bone_roll":
			srcType = "BoneRotRoll"
		}
		preset := "standard"
		if len(p.Name) >= 7 && p.Name[:7] == "ARKit::" {
			preset = "arkit52"
			if opts.EnableVBridger {
				preset = "vbridger"
			}
		} else if opts.EnableVBridger {
			preset = "vbridger"
		}

		out = append(out, SessionBindingPlan{
			Name:        p.Name,
			SourceName:  p.Tracking.Source,
			SourceType:  srcType,
			BindingType: "RatioBinding",
			ParameterID: p.ID,
			InputRange:  [2]float32{p.Tracking.InputRange[0], p.Tracking.InputRange[1]},
			OutputRange: [2]float32{p.Keys[0], p.Keys[len(p.Keys)-1]},
			Inverse:     p.Tracking.Inverse,
			Preset:      preset,
		})
	}
	return out
}

// SessionBindingsJSON encodes the com.inochi2d.inochi-session.bindings JSON payload.
func (p *RigPlan) SessionBindingsJSON() ([]byte, error) {
	if p == nil {
		return nil, errors.New("autorig: nil RigPlan")
	}
	return json.MarshalIndent(p.SessionBindings, "", "  ")
}

func buildSkeletonPlan(plan *RigPlan, partsByRole map[Role][]*PartPlan, canvasW, canvasH int) []SkeletonBone {
	first := func(r Role) *PartPlan {
		if list := partsByRole[r]; len(list) > 0 {
			return list[0]
		}
		return nil
	}
	partIDsFor := func(roles ...Role) []string {
		var ids []string
		for _, r := range roles {
			for _, p := range partsByRole[r] {
				ids = append(ids, p.ID)
			}
		}
		return ids
	}

	cx := float32(canvasW) * 0.5
	rootPos := [2]float32{cx, float32(canvasH) * 0.90}
	torsoTail := [2]float32{cx, float32(canvasH) * 0.58}
	if torso := first(RoleTorso); torso != nil {
		rootPos = torso.Pivot
		torsoTail = [2]float32{torso.Pivot[0], float32(torso.TightBBox.Min.Y)}
	}
	neckHead := torsoTail
	neckTail := [2]float32{torsoTail[0], torsoTail[1] - float32(canvasH)*0.06}
	if neck := first(RoleNeck); neck != nil {
		neckHead = [2]float32{neck.Pivot[0], float32(neck.TightBBox.Max.Y)}
		neckTail = [2]float32{neck.Pivot[0], float32(neck.TightBBox.Min.Y)}
	}
	headHead := neckTail
	headTail := [2]float32{headHead[0], float32(math.Max(0, float64(headHead[1])-float64(canvasH)*0.28))}
	if face := first(RoleFace); face != nil {
		headHead = face.Pivot
		headTail = [2]float32{face.Pivot[0], float32(face.TightBBox.Min.Y)}
	}

	makeBone := func(key, name, parentID string, head, tail [2]float32, bound []string) SkeletonBone {
		dx := float64(tail[0] - head[0])
		dy := float64(tail[1] - head[1])
		return SkeletonBone{
			ID:           deterministicUUID("dezirobroso/autorig/bone/" + key),
			Name:         name,
			ParentID:     parentID,
			HeadXY:       head,
			TailXY:       tail,
			Length:       float32(math.Hypot(dx, dy)),
			AngleRad:     float32(math.Atan2(dy, dx)),
			BoundPartIDs: bound,
		}
	}

	rootBone := makeBone("root", "root", "", rootPos, rootPos, nil)
	torsoBone := makeBone("torso", "torso", rootBone.ID, rootPos, torsoTail, partIDsFor(RoleTorso))
	neckBone := makeBone("neck", "neck", torsoBone.ID, neckHead, neckTail, partIDsFor(RoleNeck))
	headBone := makeBone("head", "head", neckBone.ID, headHead, headTail, partIDsFor(
		RoleFace, RoleEyeL, RoleEyeR, RoleIrisL, RoleIrisR, RoleLashL, RoleLashR,
		RoleBrowL, RoleBrowR, RoleMouth, RoleNose, RoleBlush,
		RoleHairFront, RoleHairSideL, RoleHairSideR, RoleHairBack, RoleAccessory,
	))

	bones := []SkeletonBone{rootBone, torsoBone, neckBone, headBone}

	if armL := first(RoleArmL); armL != nil {
		tail := [2]float32{float32(armL.TightBBox.Min.X), float32(armL.TightBBox.Max.Y)}
		bones = append(bones, makeBone("arm_L", "arm_L", torsoBone.ID, armL.Pivot, tail, partIDsFor(RoleArmL)))
	}
	if armR := first(RoleArmR); armR != nil {
		tail := [2]float32{float32(armR.TightBBox.Max.X), float32(armR.TightBBox.Max.Y)}
		bones = append(bones, makeBone("arm_R", "arm_R", torsoBone.ID, armR.Pivot, tail, partIDsFor(RoleArmR)))
	}
	return bones
}

// ToInochiRigJSON marshals the RigPlan into the exact JSON schema consumed by
// pilot.ReadInochiRig (masks, pendulums, parameters, pivots_xy_px, groups, meshes).
func (p *RigPlan) ToInochiRigJSON() ([]byte, error) {
	if p == nil {
		return nil, errors.New("autorig: nil RigPlan")
	}

	type wireTopo struct {
		XY      []float64 `json:"xy"`
		UV      []float64 `json:"uv"`
		Indices []int     `json:"indices"`
	}
	type wireGrid struct {
		Topology *wireTopo `json:"topology,omitempty"`
		Columns  int       `json:"columns"`
		Rows     int       `json:"rows"`
	}
	type wireGroup struct {
		Parent string    `json:"parent_id,omitempty"`
		ID     string    `json:"id"`
		Name   string    `json:"name"`
		Pivot  []float32 `json:"pivot_xy_px"`
		Parts  []string  `json:"part_ids"`
	}
	type wirePendulum struct {
		ID        string    `json:"id"`
		Name      string    `json:"name"`
		Parent    string    `json:"parent_id"`
		Parameter string    `json:"parameter_id"`
		Anchor    []float32 `json:"anchor_xy_px"`
		Length    float32   `json:"length_px"`
		Damping   float32   `json:"damping"`
		Gain      float32   `json:"gain"`
	}
	type wireParam struct {
		ID           string            `json:"id,omitempty"`
		Name         string            `json:"name"`
		Keys         []float32         `json:"keys,omitempty"`
		Default      *float32          `json:"default,omitempty"`
		Channels     []ChannelPlan     `json:"channels,omitempty"`
		Deformations []DeformationPlan `json:"deformations,omitempty"`
		Tracking     *TrackingPlan     `json:"tracking,omitempty"`
	}
	type wireRig struct {
		Masks      map[string][]MaskSource `json:"masks,omitempty"`
		Pendulums  []wirePendulum          `json:"pendulums,omitempty"`
		Parameters []wireParam             `json:"parameters"`
		Pivots     map[string][]float32    `json:"pivots_xy_px,omitempty"`
		Groups     []wireGroup             `json:"groups,omitempty"`
		Meshes     map[string]wireGrid     `json:"meshes,omitempty"`
	}

	out := wireRig{
		Masks:  p.Masks,
		Pivots: make(map[string][]float32, len(p.Parts)),
		Meshes: make(map[string]wireGrid, len(p.Parts)),
	}

	for _, part := range p.Parts {
		out.Pivots[part.ID] = []float32{part.Pivot[0], part.Pivot[1]}
		if part.Mesh != nil {
			out.Meshes[part.ID] = wireGrid{
				Topology: &wireTopo{
					XY:      part.Mesh.XY,
					UV:      part.Mesh.UV,
					Indices: part.Mesh.Indices,
				},
			}
		}
	}
	for _, g := range p.Groups {
		out.Groups = append(out.Groups, wireGroup{
			Parent: g.Parent,
			ID:     g.ID,
			Name:   g.Name,
			Pivot:  g.Pivot,
			Parts:  g.Parts,
		})
	}
	for _, pend := range p.Pendulums {
		out.Pendulums = append(out.Pendulums, wirePendulum{
			ID:        pend.ID,
			Name:      pend.Name,
			Parent:    pend.Parent,
			Parameter: pend.Parameter,
			Anchor:    pend.Anchor,
			Length:    pend.Length,
			Damping:   pend.Damping,
			Gain:      pend.Gain,
		})
	}
	for _, param := range p.Parameters {
		out.Parameters = append(out.Parameters, wireParam{
			ID:           param.ID,
			Name:         param.Name,
			Keys:         param.Keys,
			Default:      param.Default,
			Channels:     param.Channels,
			Deformations: param.Deformations,
			Tracking:     param.Tracking,
		})
	}

	// Deterministic slice order check (already deterministic by construction).
	_ = slices.Sort[[]string]
	return json.MarshalIndent(out, "", "  ")
}

// deterministicUUID generates a lowercase RFC 4122 UUIDv5 from name, matching
// pilot.validMotionID's strict lowercase 36-char UUID validation.
func deterministicUUID(name string) string {
	// Fixed UUIDv5 namespace (RFC 4122 URL namespace)
	ns := [16]byte{0x6b, 0xa7, 0xb8, 0x11, 0x9d, 0xad, 0x11, 0xd1, 0x80, 0xb4, 0x00, 0xc0, 0x4f, 0xd4, 0x30, 0xc8}
	h := sha1.New()
	_, _ = h.Write(ns[:])
	_, _ = h.Write([]byte(name))
	var sum [20]byte
	h.Sum(sum[:0])
	sum[6] = (sum[6] & 0x0f) | 0x50 // version 5
	sum[8] = (sum[8] & 0x3f) | 0x80 // RFC 4122 variant
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		sum[0:4], sum[4:6], sum[6:8], sum[8:10], sum[10:16])
}

func f32Ptr(v float32) *float32 { return &v }
