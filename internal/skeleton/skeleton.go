// Package skeleton provides a pure-Go 2D skeletal rigging engine with FK/IK
// solvers, LBS/DQS skinning, path deformers, seam welding, RBF pose bridges,
// multi-clip animation mixing, stock Inochi2D baking helpers, and Spine 4.x /
// Godot 4.x exporters.
package skeleton

import (
	"errors"
	"fmt"
	"math"
)

// Bool returns a pointer to v, useful for optional boolean schema fields such
// as Bone.InheritRotation, Bone.InheritScale, IKKeyframe.BendPositive, and
// TrackState.Loop.
func Bool(v bool) *bool { return &v }

// Float64 returns a pointer to v, useful for optional float64 keyframe fields.
func Float64(v float64) *float64 { return &v }

// Bone describes a single 2D bone in rest (bind) pose.
type Bone struct {
	Name            string  `json:"name"`
	Parent          string  `json:"parent,omitempty"`
	X               float64 `json:"x,omitempty"`
	Y               float64 `json:"y,omitempty"`
	RotationDeg     float64 `json:"rotation_deg,omitempty"`
	ScaleX          float64 `json:"scale_x,omitempty"`
	ScaleY          float64  `json:"scale_y,omitempty"`
	Length          float64  `json:"length,omitempty"`
	InheritRotation *bool    `json:"inherit_rotation,omitempty"`
	InheritScale    *bool    `json:"inherit_scale,omitempty"`
	MinRotDeg       *float64 `json:"min_rot_deg,omitempty"`
	MaxRotDeg       *float64 `json:"max_rot_deg,omitempty"`
	IsPin           bool     `json:"is_pin,omitempty"`
}

// EffectiveScaleX returns ScaleX, defaulting to 1.0 when zero.
func (b Bone) EffectiveScaleX() float64 {
	if b.ScaleX == 0 {
		return 1
	}
	return b.ScaleX
}

// EffectiveScaleY returns ScaleY, defaulting to 1.0 when zero.
func (b Bone) EffectiveScaleY() float64 {
	if b.ScaleY == 0 {
		return 1
	}
	return b.ScaleY
}

// InheritsRotation reports whether the bone inherits its parent's rotation.
// Defaults to true when InheritRotation is nil.
func (b Bone) InheritsRotation() bool {
	if b.InheritRotation == nil {
		return true
	}
	return *b.InheritRotation
}

// InheritsScale reports whether the bone inherits its parent's scale.
// Defaults to true when InheritScale is nil.
func (b Bone) InheritsScale() bool {
	if b.InheritScale == nil {
		return true
	}
	return *b.InheritScale
}

// BoneTransform describes a local bone transform override or animation delta.
//
// When Absolute is false (the default, matching Spine/Inochi2D setup-relative
// animation semantics):
//   - X, Y, RotationDeg are added to the bone's rest-pose local transform.
//   - ScaleX, ScaleY multiply the bone's rest-pose scale (0 is treated as 1.0).
//
// When Absolute is true, all fields replace the bone's local transform directly
// (ScaleX/ScaleY of 0 still default to 1.0).
type BoneTransform struct {
	X           float64 `json:"x,omitempty"`
	Y           float64 `json:"y,omitempty"`
	RotationDeg float64 `json:"rotation_deg,omitempty"`
	ScaleX      float64 `json:"scale_x,omitempty"`
	ScaleY      float64 `json:"scale_y,omitempty"`
	Absolute    bool    `json:"absolute,omitempty"`
}

// EffectiveScaleX returns ScaleX, defaulting to 1.0 when zero.
func (t BoneTransform) EffectiveScaleX() float64 {
	if t.ScaleX == 0 {
		return 1
	}
	return t.ScaleX
}

// EffectiveScaleY returns ScaleY, defaulting to 1.0 when zero.
func (t BoneTransform) EffectiveScaleY() float64 {
	if t.ScaleY == 0 {
		return 1
	}
	return t.ScaleY
}

// BoneWeight binds a vertex to a named bone with a non-negative influence weight.
type BoneWeight struct {
	Bone   string  `json:"bone"`
	Weight float64 `json:"weight"`
}

// VertexInfluence holds the list of bone influences for a single mesh vertex.
type VertexInfluence struct {
	Weights []BoneWeight `json:"weights"`
}

// PartSkin holds per-vertex bone weights for a single mesh part.
type PartSkin struct {
	Vertices []VertexInfluence `json:"vertices"`
}

// NormalizeWeights normalizes every weighted vertex in-place so its weights
// sum to 1.0. Zero-weight vertices are left untouched.
func (ps *PartSkin) NormalizeWeights() {
	if ps == nil {
		return
	}
	for vi := range ps.Vertices {
		ws := ps.Vertices[vi].Weights
		var sum float64
		for _, w := range ws {
			if w.Weight > 0 && !math.IsNaN(w.Weight) && !math.IsInf(w.Weight, 0) {
				sum += w.Weight
			}
		}
		if sum <= 0 {
			continue
		}
		inv := 1.0 / sum
		for wi := range ws {
			ws[wi].Weight *= inv
		}
	}
}

// IKSolverKind identifies the inverse-kinematics solver algorithm.
type IKSolverKind string

const (
	IKSolverOneBone IKSolverKind = "one_bone"
	IKSolverTwoBone IKSolverKind = "two_bone"
	IKSolverFABRIK  IKSolverKind = "fabrik"
)

// IKConstraint defines an inverse-kinematics constraint over an ordered chain
// of bones (from root of chain to leaf of chain).
type IKConstraint struct {
	Name          string       `json:"name"`
	Bones         []string     `json:"bones"`
	Target        string       `json:"target,omitempty"`
	TargetX       float64      `json:"target_x,omitempty"`
	TargetY       float64      `json:"target_y,omitempty"`
	BendPositive  bool         `json:"bend_positive,omitempty"`
	Mix           float64      `json:"mix"`
	Solver        IKSolverKind `json:"solver,omitempty"`
	MaxIterations int          `json:"max_iterations,omitempty"`
	Tolerance     float64      `json:"tolerance,omitempty"`
	Priority      int          `json:"priority,omitempty"`
	Softness      float64      `json:"softness,omitempty"`
	Stretch       bool         `json:"stretch,omitempty"`
	MaxStretch    float64      `json:"max_stretch,omitempty"`
	Compress      bool         `json:"compress,omitempty"`
	MinCompress   float64      `json:"min_compress,omitempty"`
	AimOffsetDeg  float64      `json:"aim_offset_deg,omitempty"`
	BakeParam2D   bool         `json:"bake_param_2d,omitempty"`
	BakeMin       [2]float64   `json:"bake_min,omitempty"`
	BakeMax       [2]float64   `json:"bake_max,omitempty"`
	BakeGrid      [2]int       `json:"bake_grid,omitempty"`
	BakeMaxErrPx  float64      `json:"bake_max_err_px,omitempty"`
}

// EffectiveSolver returns the resolved solver kind, defaulting to "one_bone"
// for 1-bone chains, "two_bone" for 2-bone chains, and "fabrik" for longer chains.
func (ik IKConstraint) EffectiveSolver() IKSolverKind {
	if ik.Solver != "" {
		return ik.Solver
	}
	if len(ik.Bones) == 1 {
		return IKSolverOneBone
	}
	if len(ik.Bones) == 2 {
		return IKSolverTwoBone
	}
	return IKSolverFABRIK
}

// BoneSwitchOption activates a specific subset of bones/IK constraints when a
// driving parameter falls within [MinVal, MaxVal].
type BoneSwitchOption struct {
	MinVal      float64  `json:"min_val"`
	MaxVal      float64  `json:"max_val"`
	ActiveBones []string `json:"active_bones,omitempty"`
	ActiveIK    []string `json:"active_ik,omitempty"`
}

// BoneSwitchSpec defines a parameter-driven switch between alternate bone chains
// (e.g. front-view vs side-view arm rigging).
type BoneSwitchSpec struct {
	Name    string             `json:"name"`
	Param   string             `json:"param"`
	Options []BoneSwitchOption `json:"options"`
}

// BoneSwitchState records the disabled bones and IK constraints produced by
// evaluating all BoneSwitches for a parameter snapshot.
type BoneSwitchState struct {
	DisabledBones map[string]bool `json:"disabled_bones,omitempty"`
	DisabledIK    map[string]bool `json:"disabled_ik,omitempty"`
}

// PathCurveKind selects the spline interpolation type for PathDeformerSpec.
type PathCurveKind string

const (
	PathCurveCatmullRom PathCurveKind = "catmull_rom"
	PathCurveBezier     PathCurveKind = "bezier"
)

// PathDeformerSpec defines a curve-based mesh deformer for hair strands,
// ribbons, tails, or flexible sleeves.
type PathDeformerSpec struct {
	Name           string        `json:"name"`
	Part           string        `json:"part"`
	Curve          PathCurveKind `json:"curve,omitempty"`
	ControlPoints  [][2]float64  `json:"control_points"`
	Closed         bool          `json:"closed,omitempty"`
	Samples        int           `json:"samples,omitempty"`
	InfluenceWidth float64       `json:"influence_width,omitempty"`
	PreserveLength bool          `json:"preserve_length,omitempty"`
	ControlBones   []string      `json:"control_bones,omitempty"`
}

// WeldPair links vertex VertA of PartA to vertex VertB of PartB.
type WeldPair struct {
	VertA int `json:"vert_a"`
	VertB int `json:"vert_b"`
}

// WeldConstraint snaps or blends seam vertices across two parts.
//
// Stiffness in [0, 1] controls how strongly vertices move toward the seam
// target (1.0 eliminates the seam gap). Dominance in [-1, 1] shifts the target:
// 0.0 averages equally (midpoint), -1.0 anchors to PartA, +1.0 anchors to PartB.
type WeldConstraint struct {
	Name      string     `json:"name,omitempty"`
	PartA     string     `json:"part_a"`
	PartB     string     `json:"part_b"`
	Pairs     []WeldPair `json:"pairs"`
	Stiffness float64    `json:"stiffness"`
	Dominance float64    `json:"dominance,omitempty"`
}

// RBFKernel selects the radial basis function kernel for RBFBridgeSpec.
type RBFKernel string

const (
	RBFThinPlate    RBFKernel = "tps"
	RBFMultiquadric RBFKernel = "multiquadric"
	RBFGaussian     RBFKernel = "gaussian"
)

// RBFControlPose is one authored control point in an RBF pose-space deformer.
type RBFControlPose struct {
	Name   string                  `json:"name,omitempty"`
	Coords []float64               `json:"coords"`
	Deltas map[string][][2]float64 `json:"deltas"`
}

// RBFBridgeSpec defines a radial-basis-function morph bridge interpolating
// vertex deltas smoothly across authored control poses.
type RBFBridgeSpec struct {
	Name           string           `json:"name"`
	Drivers        []string         `json:"drivers,omitempty"`
	Kernel         RBFKernel        `json:"kernel,omitempty"`
	Epsilon        float64          `json:"epsilon,omitempty"`
	Regularization float64          `json:"regularization,omitempty"`
	Poses          []RBFControlPose `json:"poses"`
}

// InterpMode controls interpolation between consecutive keyframes.
type InterpMode string

const (
	InterpLinear  InterpMode = "linear"
	InterpCubic   InterpMode = "cubic"
	InterpStepped InterpMode = "stepped"
)

// BlendMode controls how a TrackState combines with earlier tracks.
type BlendMode string

const (
	BlendOverride BlendMode = "override"
	BlendAdditive BlendMode = "additive"
)

// CubicCurve defines cubic Bezier easing control points in normalized [0, 1]
// time/value space.
type CubicCurve struct {
	CX1 float64 `json:"cx1"`
	CY1 float64 `json:"cy1"`
	CX2 float64 `json:"cx2"`
	CY2 float64 `json:"cy2"`
}

// BoneKeyframe stores a bone transform at Time (seconds).
type BoneKeyframe struct {
	Time      float64       `json:"time"`
	Transform BoneTransform `json:"transform"`
	Interp    InterpMode    `json:"interp,omitempty"`
	Curve     *CubicCurve   `json:"curve,omitempty"`
}

// IKKeyframe stores an IK constraint target (and optional mix/bend overrides)
// at Time (seconds).
type IKKeyframe struct {
	Time         float64     `json:"time"`
	TargetX      float64     `json:"target_x"`
	TargetY      float64     `json:"target_y"`
	Mix          *float64    `json:"mix,omitempty"`
	BendPositive *bool       `json:"bend_positive,omitempty"`
	Interp       InterpMode  `json:"interp,omitempty"`
	Curve        *CubicCurve `json:"curve,omitempty"`
}

// ParamKeyframe stores a scalar parametric curve value at Time (seconds).
type ParamKeyframe struct {
	Time   float64     `json:"time"`
	Value  float64     `json:"value"`
	Interp InterpMode  `json:"interp,omitempty"`
	Curve  *CubicCurve `json:"curve,omitempty"`
}

// Clip is a named skeletal keyframe animation.
type Clip struct {
	Name        string                     `json:"name"`
	Duration    float64                    `json:"duration"`
	Loop        bool                       `json:"loop,omitempty"`
	BoneTracks  map[string][]BoneKeyframe  `json:"bone_tracks,omitempty"`
	IKTracks    map[string][]IKKeyframe    `json:"ik_tracks,omitempty"`
	ParamTracks map[string][]ParamKeyframe `json:"param_tracks,omitempty"`
}

// TrackState describes an active animation clip layer for EvaluateClips.
type TrackState struct {
	ClipName string    `json:"clip_name"`
	Time     float64   `json:"time"`
	Weight   float64   `json:"weight"`
	Loop     *bool     `json:"loop,omitempty"`
	Blend    BlendMode `json:"blend,omitempty"`
}

// Skeleton is the top-level declarative 2D skeletal rig schema.
type Skeleton struct {
	Name       string              `json:"name,omitempty"`
	Bones      []Bone              `json:"bones"`
	Skin       map[string]PartSkin `json:"skin,omitempty"`
	IK         []IKConstraint      `json:"ik,omitempty"`
	Paths      []PathDeformerSpec  `json:"paths,omitempty"`
	Welds      []WeldConstraint    `json:"welds,omitempty"`
	RBFBridges   []RBFBridgeSpec  `json:"rbf_bridges,omitempty"`
	BoneSwitches []BoneSwitchSpec `json:"bone_switches,omitempty"`
	Clips        []Clip           `json:"clips,omitempty"`
	// JointStepDeg is the spacing of the baked joint-angle grid in degrees.
	// Baked joints interpolate linearly between grid keys, so a coarse grid
	// turns a rotation into a chord. Zero selects the default of 15 degrees.
	JointStepDeg float64 `json:"joint_step_deg,omitempty"`
}

// BoneByName looks up a bone by name.
func (s *Skeleton) BoneByName(name string) (Bone, bool) {
	if s == nil {
		return Bone{}, false
	}
	for _, b := range s.Bones {
		if b.Name == name {
			return b, true
		}
	}
	return Bone{}, false
}

// ClipByName looks up an animation clip by name.
func (s *Skeleton) ClipByName(name string) (Clip, bool) {
	if s == nil {
		return Clip{}, false
	}
	for _, c := range s.Clips {
		if c.Name == name {
			return c, true
		}
	}
	return Clip{}, false
}

// NormalizeWeights normalizes all vertex weights across every part skin.
func (s *Skeleton) NormalizeWeights() {
	if s == nil {
		return
	}
	for name, ps := range s.Skin {
		ps.NormalizeWeights()
		s.Skin[name] = ps
	}
}

// TopologicalOrder returns bone names ordered so every parent appears before
// its children. Returns an error if duplicate names, missing parents, or cycles
// exist.
func (s *Skeleton) TopologicalOrder() ([]string, error) {
	if s == nil {
		return nil, errors.New("skeleton is nil")
	}
	boneIdx := make(map[string]int, len(s.Bones))
	for i, b := range s.Bones {
		if b.Name == "" {
			return nil, fmt.Errorf("bone at index %d has empty name", i)
		}
		if _, dup := boneIdx[b.Name]; dup {
			return nil, fmt.Errorf("duplicate bone name %q", b.Name)
		}
		boneIdx[b.Name] = i
	}
	for _, b := range s.Bones {
		if b.Parent != "" {
			if _, ok := boneIdx[b.Parent]; !ok {
				return nil, fmt.Errorf("bone %q references missing parent %q", b.Name, b.Parent)
			}
			if b.Parent == b.Name {
				return nil, fmt.Errorf("bone %q cannot be its own parent", b.Name)
			}
		}
	}

	// 0 = unvisited, 1 = visiting, 2 = visited
	state := make([]uint8, len(s.Bones))
	order := make([]string, 0, len(s.Bones))

	var visit func(idx int) error
	visit = func(idx int) error {
		if state[idx] == 2 {
			return nil
		}
		if state[idx] == 1 {
			return fmt.Errorf("cycle detected in bone hierarchy involving %q", s.Bones[idx].Name)
		}
		state[idx] = 1
		if p := s.Bones[idx].Parent; p != "" {
			if err := visit(boneIdx[p]); err != nil {
				return err
			}
		}
		state[idx] = 2
		order = append(order, s.Bones[idx].Name)
		return nil
	}

	for i := range s.Bones {
		if err := visit(i); err != nil {
			return nil, err
		}
	}
	return order, nil
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

const weightNormTolerance = 1e-3

// Validate checks structural integrity of the skeleton: unique bone names,
// acyclic parent graph, finite transforms, normalized skin weights, valid IK
// chains, and well-formed path/weld/RBF/clip definitions.
func (s *Skeleton) Validate() error {
	if s == nil {
		return errors.New("skeleton is nil")
	}
	if _, err := s.TopologicalOrder(); err != nil {
		return err
	}

	boneByName := make(map[string]Bone, len(s.Bones))
	for _, b := range s.Bones {
		if !isFinite(b.X) || !isFinite(b.Y) || !isFinite(b.RotationDeg) ||
			!isFinite(b.ScaleX) || !isFinite(b.ScaleY) || !isFinite(b.Length) {
			return fmt.Errorf("bone %q contains non-finite numeric value", b.Name)
		}
		if b.Length < 0 {
			return fmt.Errorf("bone %q has negative length %g", b.Name, b.Length)
		}
		if b.MinRotDeg != nil && !isFinite(*b.MinRotDeg) {
			return fmt.Errorf("bone %q min_rot_deg is non-finite", b.Name)
		}
		if b.MaxRotDeg != nil && !isFinite(*b.MaxRotDeg) {
			return fmt.Errorf("bone %q max_rot_deg is non-finite", b.Name)
		}
		if b.MinRotDeg != nil && b.MaxRotDeg != nil && *b.MinRotDeg > *b.MaxRotDeg {
			return fmt.Errorf("bone %q min_rot_deg %g > max_rot_deg %g", b.Name, *b.MinRotDeg, *b.MaxRotDeg)
		}
		boneByName[b.Name] = b
	}

	// Validate skin weights.
	for part, ps := range s.Skin {
		for vi, inf := range ps.Vertices {
			if len(inf.Weights) == 0 {
				continue
			}
			var sum float64
			for _, bw := range inf.Weights {
				if _, ok := boneByName[bw.Bone]; !ok {
					return fmt.Errorf("skin part %q vertex %d references unknown bone %q", part, vi, bw.Bone)
				}
				if !isFinite(bw.Weight) || bw.Weight < 0 {
					return fmt.Errorf("skin part %q vertex %d has invalid weight %g for bone %q", part, vi, bw.Weight, bw.Bone)
				}
				sum += bw.Weight
			}
			if math.Abs(sum-1.0) > weightNormTolerance {
				return fmt.Errorf("skin part %q vertex %d weights sum to %g (expected 1.0 ± %g)", part, vi, sum, weightNormTolerance)
			}
		}
	}

	// Validate IK constraints.
	ikNames := make(map[string]struct{}, len(s.IK))
	for i, ik := range s.IK {
		if ik.Name == "" {
			return fmt.Errorf("ik constraint at index %d has empty name", i)
		}
		if _, dup := ikNames[ik.Name]; dup {
			return fmt.Errorf("duplicate ik constraint name %q", ik.Name)
		}
		ikNames[ik.Name] = struct{}{}

		if !isFinite(ik.TargetX) || !isFinite(ik.TargetY) || !isFinite(ik.Mix) {
			return fmt.Errorf("ik constraint %q contains non-finite numeric value", ik.Name)
		}
		if ik.Mix < 0 || ik.Mix > 1 {
			return fmt.Errorf("ik constraint %q mix %g outside [0, 1]", ik.Name, ik.Mix)
		}
		if !isFinite(ik.Softness) || ik.Softness < 0 {
			return fmt.Errorf("ik constraint %q softness %g must be finite and >= 0", ik.Name, ik.Softness)
		}
		if !isFinite(ik.AimOffsetDeg) || !isFinite(ik.MaxStretch) || !isFinite(ik.MinCompress) {
			return fmt.Errorf("ik constraint %q contains non-finite stretch/compress/aim value", ik.Name)
		}
		if ik.MaxStretch < 0 || (ik.MaxStretch > 0 && ik.MaxStretch < 1.0) {
			return fmt.Errorf("ik constraint %q max_stretch %g must be 0 or >= 1.0", ik.Name, ik.MaxStretch)
		}
		if ik.MinCompress < 0 || ik.MinCompress > 1.0 {
			return fmt.Errorf("ik constraint %q min_compress %g must be in [0, 1.0]", ik.Name, ik.MinCompress)
		}
		solver := ik.EffectiveSolver()
		if solver != IKSolverOneBone && solver != IKSolverTwoBone && solver != IKSolverFABRIK {
			return fmt.Errorf("ik constraint %q has unknown solver %q", ik.Name, ik.Solver)
		}
		if solver == IKSolverOneBone && len(ik.Bones) != 1 {
			return fmt.Errorf("ik constraint %q (one_bone) requires exactly 1 bone, got %d", ik.Name, len(ik.Bones))
		}
		if solver == IKSolverTwoBone && len(ik.Bones) != 2 {
			return fmt.Errorf("ik constraint %q (two_bone) requires exactly 2 bones, got %d", ik.Name, len(ik.Bones))
		}
		if solver == IKSolverFABRIK && len(ik.Bones) < 2 {
			return fmt.Errorf("ik constraint %q (fabrik) requires at least 2 bones, got %d", ik.Name, len(ik.Bones))
		}
		chainSet := make(map[string]struct{}, len(ik.Bones))
		for bi, bn := range ik.Bones {
			b, ok := boneByName[bn]
			if !ok {
				return fmt.Errorf("ik constraint %q references unknown bone %q", ik.Name, bn)
			}
			if _, dup := chainSet[bn]; dup {
				return fmt.Errorf("ik constraint %q repeats bone %q", ik.Name, bn)
			}
			chainSet[bn] = struct{}{}
			if bi > 0 && b.Parent != ik.Bones[bi-1] {
				return fmt.Errorf("ik constraint %q chain broken: bone %q parent is %q, expected %q",
					ik.Name, bn, b.Parent, ik.Bones[bi-1])
			}
		}
		if ik.Target != "" {
			if _, ok := boneByName[ik.Target]; !ok {
				return fmt.Errorf("ik constraint %q references unknown target bone %q", ik.Name, ik.Target)
			}
			if _, inChain := chainSet[ik.Target]; inChain {
				return fmt.Errorf("ik constraint %q target bone %q cannot be part of its own chain", ik.Name, ik.Target)
			}
		}
	}

	// Validate Path deformers.
	pathNames := make(map[string]struct{}, len(s.Paths))
	for i, p := range s.Paths {
		if p.Name == "" {
			return fmt.Errorf("path deformer at index %d has empty name", i)
		}
		if _, dup := pathNames[p.Name]; dup {
			return fmt.Errorf("duplicate path deformer name %q", p.Name)
		}
		pathNames[p.Name] = struct{}{}
		if p.Part == "" {
			return fmt.Errorf("path deformer %q has empty target part", p.Name)
		}
		curve := p.Curve
		if curve == "" {
			curve = PathCurveCatmullRom
		}
		if curve != PathCurveCatmullRom && curve != PathCurveBezier {
			return fmt.Errorf("path deformer %q has unknown curve type %q", p.Name, p.Curve)
		}
		if len(p.ControlPoints) < 2 {
			return fmt.Errorf("path deformer %q requires at least 2 control points", p.Name)
		}
		if curve == PathCurveBezier && len(p.ControlPoints) < 4 {
			return fmt.Errorf("path deformer %q (bezier) requires at least 4 control points", p.Name)
		}
		for _, pt := range p.ControlPoints {
			if !isFinite(pt[0]) || !isFinite(pt[1]) {
				return fmt.Errorf("path deformer %q has non-finite control point", p.Name)
			}
		}
		if len(p.ControlBones) > 0 && len(p.ControlBones) != len(p.ControlPoints) {
			return fmt.Errorf("path deformer %q control_bones length %d must match control_points length %d",
				p.Name, len(p.ControlBones), len(p.ControlPoints))
		}
		for _, bn := range p.ControlBones {
			if bn != "" {
				if _, ok := boneByName[bn]; !ok {
					return fmt.Errorf("path deformer %q references unknown control bone %q", p.Name, bn)
				}
			}
		}
	}

	// Validate Welds.
	for i, w := range s.Welds {
		if w.PartA == "" || w.PartB == "" {
			return fmt.Errorf("weld constraint %d requires non-empty part_a and part_b", i)
		}
		if !isFinite(w.Stiffness) || w.Stiffness < 0 || w.Stiffness > 1 {
			return fmt.Errorf("weld constraint %d stiffness %g outside [0, 1]", i, w.Stiffness)
		}
		if !isFinite(w.Dominance) || w.Dominance < -1 || w.Dominance > 1 {
			return fmt.Errorf("weld constraint %d dominance %g outside [-1, 1]", i, w.Dominance)
		}
		for pi, pair := range w.Pairs {
			if pair.VertA < 0 || pair.VertB < 0 {
				return fmt.Errorf("weld constraint %d pair %d has negative vertex index", i, pi)
			}
		}
	}

	// Validate RBF bridges.
	rbfNames := make(map[string]struct{}, len(s.RBFBridges))
	for i, r := range s.RBFBridges {
		if r.Name == "" {
			return fmt.Errorf("rbf bridge at index %d has empty name", i)
		}
		if _, dup := rbfNames[r.Name]; dup {
			return fmt.Errorf("duplicate rbf bridge name %q", r.Name)
		}
		rbfNames[r.Name] = struct{}{}
		k := r.Kernel
		if k == "" {
			k = RBFThinPlate
		}
		if k != RBFThinPlate && k != RBFMultiquadric && k != RBFGaussian {
			return fmt.Errorf("rbf bridge %q has unknown kernel %q", r.Name, r.Kernel)
		}
		if !isFinite(r.Regularization) || r.Regularization < 0 {
			return fmt.Errorf("rbf bridge %q has invalid regularization %g", r.Name, r.Regularization)
		}
		if len(r.Poses) == 0 {
			return fmt.Errorf("rbf bridge %q requires at least 1 control pose", r.Name)
		}
		dim := len(r.Poses[0].Coords)
		if dim == 0 {
			return fmt.Errorf("rbf bridge %q pose 0 has empty coords", r.Name)
		}
		for pi, pose := range r.Poses {
			if len(pose.Coords) != dim {
				return fmt.Errorf("rbf bridge %q pose %d coord dim %d != %d", r.Name, pi, len(pose.Coords), dim)
			}
			for _, c := range pose.Coords {
				if !isFinite(c) {
					return fmt.Errorf("rbf bridge %q pose %d has non-finite coord", r.Name, pi)
				}
			}
		}
	}

	// Validate BoneSwitches.
	switchNames := make(map[string]struct{}, len(s.BoneSwitches))
	for i, sw := range s.BoneSwitches {
		if sw.Name == "" {
			return fmt.Errorf("bone switch at index %d has empty name", i)
		}
		if _, dup := switchNames[sw.Name]; dup {
			return fmt.Errorf("duplicate bone switch name %q", sw.Name)
		}
		switchNames[sw.Name] = struct{}{}
		if sw.Param == "" {
			return fmt.Errorf("bone switch %q has empty param", sw.Name)
		}
		for oi, opt := range sw.Options {
			if !isFinite(opt.MinVal) || !isFinite(opt.MaxVal) || opt.MinVal > opt.MaxVal {
				return fmt.Errorf("bone switch %q option %d has invalid range [%g, %g]", sw.Name, oi, opt.MinVal, opt.MaxVal)
			}
			for _, bn := range opt.ActiveBones {
				if _, ok := boneByName[bn]; !ok {
					return fmt.Errorf("bone switch %q option %d references unknown bone %q", sw.Name, oi, bn)
				}
			}
			for _, ikn := range opt.ActiveIK {
				if _, ok := ikNames[ikn]; !ok {
					return fmt.Errorf("bone switch %q option %d references unknown ik constraint %q", sw.Name, oi, ikn)
				}
			}
		}
	}

	// Validate Clips.
	clipNames := make(map[string]struct{}, len(s.Clips))
	for i, c := range s.Clips {
		if c.Name == "" {
			return fmt.Errorf("clip at index %d has empty name", i)
		}
		if _, dup := clipNames[c.Name]; dup {
			return fmt.Errorf("duplicate clip name %q", c.Name)
		}
		clipNames[c.Name] = struct{}{}
		if !isFinite(c.Duration) || c.Duration < 0 {
			return fmt.Errorf("clip %q has invalid duration %g", c.Name, c.Duration)
		}
		for bn, keys := range c.BoneTracks {
			if _, ok := boneByName[bn]; !ok {
				return fmt.Errorf("clip %q bone track references unknown bone %q", c.Name, bn)
			}
			for ki, k := range keys {
				if !isFinite(k.Time) || k.Time < 0 {
					return fmt.Errorf("clip %q bone %q keyframe %d has invalid time %g", c.Name, bn, ki, k.Time)
				}
			}
		}
		for ikn, keys := range c.IKTracks {
			if _, ok := ikNames[ikn]; !ok {
				return fmt.Errorf("clip %q ik track references unknown ik constraint %q", c.Name, ikn)
			}
			for ki, k := range keys {
				if !isFinite(k.Time) || k.Time < 0 {
					return fmt.Errorf("clip %q ik %q keyframe %d has invalid time %g", c.Name, ikn, ki, k.Time)
				}
			}
		}
		for pn, keys := range c.ParamTracks {
			for ki, k := range keys {
				if !isFinite(k.Time) || k.Time < 0 || !isFinite(k.Value) {
					return fmt.Errorf("clip %q param %q keyframe %d has invalid time/value", c.Name, pn, ki)
				}
			}
		}
	}

	return nil
}
