package skeleton

import (
	"errors"
	"fmt"
	"math"
	"sort"
)

const (
	degToRad = math.Pi / 180.0
	radToDeg = 180.0 / math.Pi
)

// Mat2D is a 2x3 2D affine transformation matrix:
//
//	| A  B  TX |   | x |   | A*x + B*y + TX |
//	| C  D  TY | * | y | = | C*x + D*y + TY |
//	| 0  0   1 |   | 1 |   |       1        |
type Mat2D struct {
	A, B, C, D, TX, TY float64
}

// Mat2DIdentity returns the 2D identity matrix.
func Mat2DIdentity() Mat2D {
	return Mat2D{A: 1, D: 1}
}

// Mat2DFromTRS builds a 2D affine matrix T(tx, ty) * R(rotRad) * S(sx, sy).
func Mat2DFromTRS(tx, ty, rotRad, sx, sy float64) Mat2D {
	c := math.Cos(rotRad)
	s := math.Sin(rotRad)
	return Mat2D{
		A:  c * sx,
		B:  -s * sy,
		C:  s * sx,
		D:  c * sy,
		TX: tx,
		TY: ty,
	}
}

// Mul returns m * other.
func (m Mat2D) Mul(o Mat2D) Mat2D {
	return Mat2D{
		A:  m.A*o.A + m.B*o.C,
		B:  m.A*o.B + m.B*o.D,
		C:  m.C*o.A + m.D*o.C,
		D:  m.C*o.B + m.D*o.D,
		TX: m.A*o.TX + m.B*o.TY + m.TX,
		TY: m.C*o.TX + m.D*o.TY + m.TY,
	}
}

// TransformPoint applies the full affine transform to point p.
func (m Mat2D) TransformPoint(p [2]float64) [2]float64 {
	return [2]float64{
		m.A*p[0] + m.B*p[1] + m.TX,
		m.C*p[0] + m.D*p[1] + m.TY,
	}
}

// TransformVector applies only the linear (rotation/scale/shear) part to v.
func (m Mat2D) TransformVector(v [2]float64) [2]float64 {
	return [2]float64{
		m.A*v[0] + m.B*v[1],
		m.C*v[0] + m.D*v[1],
	}
}

// Determinant returns the determinant of the 2x2 linear part.
func (m Mat2D) Determinant() float64 {
	return m.A*m.D - m.B*m.C
}

// Invert returns the inverse affine matrix, or an error if singular.
func (m Mat2D) Invert() (Mat2D, error) {
	det := m.Determinant()
	if math.Abs(det) < 1e-12 {
		return Mat2D{}, errors.New("singular Mat2D matrix")
	}
	inv := 1.0 / det
	ia := m.D * inv
	ib := -m.B * inv
	ic := -m.C * inv
	id := m.A * inv
	return Mat2D{
		A:  ia,
		B:  ib,
		C:  ic,
		D:  id,
		TX: -(ia*m.TX + ib*m.TY),
		TY: -(ic*m.TX + id*m.TY),
	}, nil
}

// Decompose extracts translation, rotation (radians), and scale from m.
func (m Mat2D) Decompose() (tx, ty, rotRad, sx, sy float64) {
	tx, ty = m.TX, m.TY
	sx = math.Hypot(m.A, m.C)
	sy = math.Hypot(m.B, m.D)
	if m.Determinant() < 0 {
		sy = -sy
	}
	if sx > 1e-12 {
		rotRad = math.Atan2(m.C, m.A)
	}
	return tx, ty, rotRad, sx, sy
}

// BoneWorld holds the evaluated world-space transform and endpoints of a bone.
type BoneWorld struct {
	Local      BoneTransform // effective absolute local TRS
	World      Mat2D
	WorldRot   float64    // radians
	WorldScale [2]float64 // effective world scale
	Origin     [2]float64
	Tip        [2]float64
}

// Pose holds evaluated world transforms for all bones in a Skeleton along with
// inverse bind-pose transforms for skinning.
type Pose struct {
	Skeleton *Skeleton
	Order    []string
	Bones    map[string]BoneWorld
	BindInv  map[string]Mat2D

	boneByName map[string]Bone
	locals     map[string]BoneTransform
}

// EvalBindPose evaluates the skeleton's rest (bind) pose with no overrides.
func EvalBindPose(s *Skeleton) (*Pose, error) {
	return EvalFK(s, nil)
}

// EvalFK evaluates forward kinematics for skeleton s with optional per-bone
// local overrides. The returned Pose also carries BindInv (the inverse world
// matrices of the rest pose) so it can be passed directly to SkinMesh.
func EvalFK(s *Skeleton, overrides map[string]BoneTransform) (*Pose, error) {
	if s == nil {
		return nil, errors.New("skeleton is nil")
	}
	order, err := s.TopologicalOrder()
	if err != nil {
		return nil, err
	}
	boneByName := make(map[string]Bone, len(s.Bones))
	for _, b := range s.Bones {
		boneByName[b.Name] = b
	}

	// Compute bind-pose world matrices and their inverses first.
	bindWorld := make(map[string]BoneWorld, len(s.Bones))
	bindInv := make(map[string]Mat2D, len(s.Bones))
	for _, name := range order {
		b := boneByName[name]
		local := BoneTransform{
			X:           b.X,
			Y:           b.Y,
			RotationDeg: b.RotationDeg,
			ScaleX:      b.EffectiveScaleX(),
			ScaleY:      b.EffectiveScaleY(),
			Absolute:    true,
		}
		bw := evalOneBone(b, local, bindWorld)
		bindWorld[name] = bw
		inv, invErr := bw.World.Invert()
		if invErr != nil {
			return nil, fmt.Errorf("bone %q has singular bind transform: %w", name, invErr)
		}
		bindInv[name] = inv
	}

	pose := &Pose{
		Skeleton:   s,
		Order:      order,
		Bones:      make(map[string]BoneWorld, len(s.Bones)),
		BindInv:    bindInv,
		boneByName: boneByName,
		locals:     make(map[string]BoneTransform, len(s.Bones)),
	}

	for _, name := range order {
		b := boneByName[name]
		local := resolveLocalTransform(b, overrides)
		pose.locals[name] = local
	}
	pose.recomputeAll()
	return pose, nil
}

func resolveLocalTransform(b Bone, overrides map[string]BoneTransform) BoneTransform {
	local := BoneTransform{
		X:           b.X,
		Y:           b.Y,
		RotationDeg: b.RotationDeg,
		ScaleX:      b.EffectiveScaleX(),
		ScaleY:      b.EffectiveScaleY(),
		Absolute:    true,
	}
	if ov, ok := overrides[b.Name]; ok {
		if ov.Absolute {
			local.X = ov.X
			local.Y = ov.Y
			local.RotationDeg = ov.RotationDeg
			local.ScaleX = ov.EffectiveScaleX()
			local.ScaleY = ov.EffectiveScaleY()
		} else {
			local.X += ov.X
			local.Y += ov.Y
			local.RotationDeg += ov.RotationDeg
			local.ScaleX *= ov.EffectiveScaleX()
			local.ScaleY *= ov.EffectiveScaleY()
		}
	}
	return local
}

func evalOneBone(b Bone, local BoneTransform, parents map[string]BoneWorld) BoneWorld {
	localRot := local.RotationDeg * degToRad
	localSX := local.EffectiveScaleX()
	localSY := local.EffectiveScaleY()

	var world Mat2D
	var worldRot float64
	var worldScale [2]float64

	if b.Parent == "" {
		world = Mat2DFromTRS(local.X, local.Y, localRot, localSX, localSY)
		worldRot = localRot
		worldScale = [2]float64{localSX, localSY}
	} else {
		pw := parents[b.Parent]
		inhRot := b.InheritsRotation()
		inhScale := b.InheritsScale()
		if inhRot && inhScale {
			localMat := Mat2DFromTRS(local.X, local.Y, localRot, localSX, localSY)
			world = pw.World.Mul(localMat)
			worldRot = pw.WorldRot + localRot
			worldScale = [2]float64{pw.WorldScale[0] * localSX, pw.WorldScale[1] * localSY}
		} else {
			origin := pw.World.TransformPoint([2]float64{local.X, local.Y})
			if inhRot {
				worldRot = pw.WorldRot + localRot
			} else {
				worldRot = localRot
			}
			if inhScale {
				worldScale = [2]float64{pw.WorldScale[0] * localSX, pw.WorldScale[1] * localSY}
			} else {
				worldScale = [2]float64{localSX, localSY}
			}
			world = Mat2DFromTRS(origin[0], origin[1], worldRot, worldScale[0], worldScale[1])
		}
	}

	origin := world.TransformPoint([2]float64{0, 0})
	tip := world.TransformPoint([2]float64{b.Length, 0})
	return BoneWorld{
		Local:      local,
		World:      world,
		WorldRot:   worldRot,
		WorldScale: worldScale,
		Origin:     origin,
		Tip:        tip,
	}
}

func (p *Pose) recomputeAll() {
	for _, name := range p.Order {
		b := p.boneByName[name]
		p.Bones[name] = evalOneBone(b, p.locals[name], p.Bones)
	}
}

// SetLocalTransform updates a single bone's absolute local transform and
// recomputes the pose hierarchy.
func (p *Pose) SetLocalTransform(boneName string, local BoneTransform) error {
	if p == nil {
		return errors.New("pose is nil")
	}
	if _, ok := p.boneByName[boneName]; !ok {
		return fmt.Errorf("unknown bone %q", boneName)
	}
	local.Absolute = true
	p.locals[boneName] = local
	p.recomputeAll()
	return nil
}

// EvalFKClamped evaluates FK and clamps every bone's local rotation to its
// optional [MinRotDeg, MaxRotDeg] ROM limits.
func EvalFKClamped(s *Skeleton, overrides map[string]BoneTransform) (*Pose, error) {
	pose, err := EvalFK(s, overrides)
	if err != nil {
		return nil, err
	}
	changed := false
	for _, name := range pose.Order {
		b := pose.boneByName[name]
		loc := pose.locals[name]
		clamped := clampBoneRotDeg(b, loc.RotationDeg)
		if clamped != loc.RotationDeg {
			loc.RotationDeg = clamped
			pose.locals[name] = loc
			changed = true
		}
	}
	if changed {
		pose.recomputeAll()
	}
	return pose, nil
}

func clampBoneRotDeg(b Bone, deg float64) float64 {
	if b.MinRotDeg != nil && deg < *b.MinRotDeg {
		deg = *b.MinRotDeg
	}
	if b.MaxRotDeg != nil && deg > *b.MaxRotDeg {
		deg = *b.MaxRotDeg
	}
	return deg
}

func applySoftIKDist(dist, maxReach, softness float64) float64 {
	if softness <= 0 || maxReach <= 0 {
		return dist
	}
	if softness > maxReach*0.95 {
		softness = maxReach * 0.95
	}
	dSoft := maxReach - softness
	if dist <= dSoft {
		return dist
	}
	return dSoft + softness*(1.0-math.Exp(-(dist-dSoft)/softness))
}

func computeIKStretchFactor(ik IKConstraint, dist, maxReach float64) float64 {
	if maxReach <= 1e-9 || dist <= 1e-9 {
		return 1.0
	}
	scale := 1.0
	if ik.Stretch && dist > maxReach {
		maxS := ik.MaxStretch
		if maxS <= 0 {
			maxS = 1.35
		}
		scale = math.Min(dist/maxReach, maxS)
	} else if ik.Compress && dist < maxReach {
		minC := ik.MinCompress
		if minC <= 0 {
			minC = 0.70
		}
		scale = math.Max(dist/maxReach, minC)
	}
	return scale
}

// EvaluateBoneSwitches evaluates all parameter-driven bone chain switches and
// returns the sets of bones and IK constraints disabled under params.
func EvaluateBoneSwitches(s *Skeleton, params map[string]float64) BoneSwitchState {
	st := BoneSwitchState{
		DisabledBones: make(map[string]bool),
		DisabledIK:    make(map[string]bool),
	}
	if s == nil || len(s.BoneSwitches) == 0 {
		return st
	}
	for _, sw := range s.BoneSwitches {
		allBones := make(map[string]bool)
		allIK := make(map[string]bool)
		for _, opt := range sw.Options {
			for _, bn := range opt.ActiveBones {
				allBones[bn] = true
			}
			for _, ikn := range opt.ActiveIK {
				allIK[ikn] = true
			}
		}
		val := 0.0
		if params != nil {
			val = params[sw.Param]
		}
		matchedIdx := -1
		for i, opt := range sw.Options {
			if val >= opt.MinVal && val <= opt.MaxVal {
				matchedIdx = i
				break
			}
		}
		activeBones := make(map[string]bool)
		activeIK := make(map[string]bool)
		if matchedIdx >= 0 {
			for _, bn := range sw.Options[matchedIdx].ActiveBones {
				activeBones[bn] = true
			}
			for _, ikn := range sw.Options[matchedIdx].ActiveIK {
				activeIK[ikn] = true
			}
		}
		for bn := range allBones {
			if !activeBones[bn] {
				st.DisabledBones[bn] = true
			}
		}
		for ikn := range allIK {
			if !activeIK[ikn] {
				st.DisabledIK[ikn] = true
			}
		}
	}
	return st
}

// SolveIK evaluates all IK constraints defined on s against pose in-place,
// sorted stably by IKConstraint.Priority. Optional target overrides in targets
// (keyed by IKConstraint.Name) override the constraint's Target bone or static
// TargetX/TargetY coordinates.
func SolveIK(s *Skeleton, pose *Pose, targets map[string][2]float64) error {
	return SolveIKWithParams(s, pose, targets, nil)
}

// SolveIKWithParams evaluates all active IK constraints sorted stably by
// Priority, respecting BoneSwitches derived from params, Soft IK, Stretch/
// Compress, and per-bone [MinRotDeg, MaxRotDeg] ROM limits.
func SolveIKWithParams(s *Skeleton, pose *Pose, targets map[string][2]float64, params map[string]float64) error {
	if s == nil {
		return errors.New("skeleton is nil")
	}
	if pose == nil {
		return errors.New("pose is nil")
	}
	if len(s.IK) == 0 {
		return nil
	}
	swState := EvaluateBoneSwitches(s, params)

	order := make([]int, len(s.IK))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(i, j int) bool {
		return s.IK[order[i]].Priority < s.IK[order[j]].Priority
	})

	for _, idx := range order {
		ik := s.IK[idx]
		if swState.DisabledIK[ik.Name] {
			continue
		}
		mix := clamp(ik.Mix, 0, 1)
		if mix <= 0 {
			continue
		}
		target := [2]float64{ik.TargetX, ik.TargetY}
		if targets != nil {
			if override, ok := targets[ik.Name]; ok {
				target = override
			} else if ik.Target != "" {
				if tb, ok := pose.Bones[ik.Target]; ok {
					target = tb.Origin
				}
			}
		} else if ik.Target != "" {
			if tb, ok := pose.Bones[ik.Target]; ok {
				target = tb.Origin
			}
		}

		solver := ik.EffectiveSolver()
		switch solver {
		case IKSolverOneBone:
			if err := solveOneBoneIK(ik, pose, target, mix); err != nil {
				return err
			}
		case IKSolverTwoBone:
			if err := solveTwoBoneIK(ik, pose, target, mix); err != nil {
				return err
			}
		case IKSolverFABRIK:
			if err := solveFABRIK(ik, pose, target, mix); err != nil {
				return err
			}
		default:
			return fmt.Errorf("ik constraint %q: unsupported solver %q", ik.Name, solver)
		}
	}
	return nil
}

// solveOneBoneIK aims a single bone toward target (+ AimOffsetDeg), clamping to
// ROM limits and optionally stretching/compressing ScaleX along the bone axis.
func solveOneBoneIK(ik IKConstraint, pose *Pose, target [2]float64, mix float64) error {
	if len(ik.Bones) != 1 {
		return fmt.Errorf("ik %q: one_bone solver requires 1 bone, got %d", ik.Name, len(ik.Bones))
	}
	bName := ik.Bones[0]
	bw, ok := pose.Bones[bName]
	if !ok {
		return fmt.Errorf("ik %q: bone %q not found in pose", ik.Name, bName)
	}
	bone := pose.boneByName[bName]
	dx := target[0] - bw.Origin[0]
	dy := target[1] - bw.Origin[1]
	dist := math.Hypot(dx, dy)
	if dist < 1e-9 {
		return nil
	}
	aimWorld := math.Atan2(dy, dx) + ik.AimOffsetDeg*degToRad
	desiredWorldRot := lerpAngleRad(bw.WorldRot, aimWorld, mix)
	var parentWorldRot float64
	if bone.Parent != "" && bone.InheritsRotation() {
		parentWorldRot = pose.Bones[bone.Parent].WorldRot
	}
	loc := pose.locals[bName]
	loc.RotationDeg = clampBoneRotDeg(bone, wrapAngleRad(desiredWorldRot-parentWorldRot)*radToDeg)

	if (ik.Stretch || ik.Compress) && bone.Length > 1e-9 {
		restLen := bone.Length * bone.EffectiveScaleX()
		if bone.Parent != "" && bone.InheritsScale() {
			restLen *= pose.Bones[bone.Parent].WorldScale[0]
		}
		if restLen > 1e-9 {
			effDist := applySoftIKDist(dist, restLen, ik.Softness)
			factor := computeIKStretchFactor(ik, effDist, restLen)
			baseSX := bone.EffectiveScaleX()
			loc.ScaleX = lerp(baseSX, baseSX*factor, mix)
		}
	}
	pose.locals[bName] = loc
	pose.recomputeAll()
	return nil
}

func wrapAngleRad(a float64) float64 {
	for a > math.Pi {
		a -= 2 * math.Pi
	}
	for a < -math.Pi {
		a += 2 * math.Pi
	}
	return a
}

func lerpAngleRad(a, b, t float64) float64 {
	diff := wrapAngleRad(b - a)
	return a + diff*t
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func vecDist(a, b [2]float64) float64 {
	return math.Hypot(b[0]-a[0], b[1]-a[1])
}

// solveTwoBoneIK solves an exact analytical 2-bone IK chain via the Law of Cosines.
func solveTwoBoneIK(ik IKConstraint, pose *Pose, target [2]float64, mix float64) error {
	if len(ik.Bones) != 2 {
		return fmt.Errorf("ik %q: two_bone solver requires 2 bones, got %d", ik.Name, len(ik.Bones))
	}
	b1Name, b2Name := ik.Bones[0], ik.Bones[1]
	bw1, ok1 := pose.Bones[b1Name]
	bw2, ok2 := pose.Bones[b2Name]
	if !ok1 || !ok2 {
		return fmt.Errorf("ik %q: bone not found in pose", ik.Name)
	}
	bone1 := pose.boneByName[b1Name]
	bone2 := pose.boneByName[b2Name]

	p0 := bw1.Origin
	p1 := bw2.Origin
	p2 := bw2.Tip

	l1 := vecDist(p0, p1)
	l2 := vecDist(p1, p2)
	if l1 < 1e-9 || l2 < 1e-9 {
		return nil
	}

	// Current FK segment angles and angular offsets from bone local +X axis.
	fkSeg1 := math.Atan2(p1[1]-p0[1], p1[0]-p0[0])
	fkSeg2 := math.Atan2(p2[1]-p1[1], p2[0]-p1[0])
	off1 := wrapAngleRad(fkSeg1 - bw1.WorldRot)
	off2 := wrapAngleRad(fkSeg2 - bw2.WorldRot)

	dx := target[0] - p0[0]
	dy := target[1] - p0[1]
	rawDist := math.Hypot(dx, dy)
	maxReach := l1 + l2
	dist := applySoftIKDist(rawDist, maxReach, ik.Softness)
	stretchFactor := computeIKStretchFactor(ik, rawDist, maxReach)
	l1Eff := l1 * stretchFactor
	l2Eff := l2 * stretchFactor

	var baseAngle, angleA, beta float64
	if rawDist < 1e-9 {
		baseAngle = fkSeg1
		angleA = 0
		beta = math.Pi
	} else {
		baseAngle = math.Atan2(dy, dx)
		cosA := clamp((l1Eff*l1Eff+dist*dist-l2Eff*l2Eff)/(2*l1Eff*dist), -1, 1)
		angleA = math.Acos(cosA)
		cosB := clamp((l1Eff*l1Eff+l2Eff*l2Eff-dist*dist)/(2*l1Eff*l2Eff), -1, 1)
		interiorB := math.Acos(cosB)
		beta = math.Pi - interiorB
	}

	var ikSeg1, ikSeg2 float64
	if ik.BendPositive {
		ikSeg1 = baseAngle - angleA
		ikSeg2 = ikSeg1 + beta
	} else {
		ikSeg1 = baseAngle + angleA
		ikSeg2 = ikSeg1 - beta
	}

	desiredWorldRot1 := lerpAngleRad(bw1.WorldRot, ikSeg1-off1, mix)
	desiredWorldRot2 := lerpAngleRad(bw2.WorldRot, ikSeg2-off2, mix)

	// Convert world rotations back to local rotations respecting InheritRotation & ROM.
	var parent1WorldRot float64
	if bone1.Parent != "" && bone1.InheritsRotation() {
		parent1WorldRot = pose.Bones[bone1.Parent].WorldRot
	}
	loc1 := pose.locals[b1Name]
	loc1Deg := clampBoneRotDeg(bone1, wrapAngleRad(desiredWorldRot1-parent1WorldRot)*radToDeg)
	loc1.RotationDeg = loc1Deg
	if ik.Stretch || ik.Compress {
		loc1.ScaleX = lerp(loc1.EffectiveScaleX(), bone1.EffectiveScaleX()*stretchFactor, mix)
	}
	pose.locals[b1Name] = loc1
	effWorldRot1 := parent1WorldRot + loc1Deg*degToRad

	loc2 := pose.locals[b2Name]
	if bone2.InheritsRotation() {
		loc2.RotationDeg = clampBoneRotDeg(bone2, wrapAngleRad(desiredWorldRot2-effWorldRot1)*radToDeg)
	} else {
		loc2.RotationDeg = clampBoneRotDeg(bone2, wrapAngleRad(desiredWorldRot2)*radToDeg)
	}
	if ik.Stretch || ik.Compress {
		loc2.ScaleX = lerp(loc2.EffectiveScaleX(), bone2.EffectiveScaleX()*stretchFactor, mix)
	}
	pose.locals[b2Name] = loc2

	pose.recomputeAll()
	return nil
}

// solveFABRIK solves an N-bone IK chain iteratively using FABRIK (Forward And
// Backward Reaching Inverse Kinematics).
func solveFABRIK(ik IKConstraint, pose *Pose, target [2]float64, mix float64) error {
	n := len(ik.Bones)
	if n < 2 {
		return fmt.Errorf("ik %q: fabrik solver requires at least 2 bones, got %d", ik.Name, n)
	}

	pts := make([][2]float64, n+1)
	fkWorldRots := make([]float64, n)
	segOffsets := make([]float64, n)
	lengths := make([]float64, n)
	var totalLen float64

	for i, name := range ik.Bones {
		bw, ok := pose.Bones[name]
		if !ok {
			return fmt.Errorf("ik %q: bone %q not found in pose", ik.Name, name)
		}
		pts[i] = bw.Origin
		fkWorldRots[i] = bw.WorldRot
	}
	lastBW := pose.Bones[ik.Bones[n-1]]
	pts[n] = lastBW.Tip

	for i := 0; i < n; i++ {
		lengths[i] = vecDist(pts[i], pts[i+1])
		totalLen += lengths[i]
		if lengths[i] > 1e-9 {
			segAngle := math.Atan2(pts[i+1][1]-pts[i][1], pts[i+1][0]-pts[i][0])
			segOffsets[i] = wrapAngleRad(segAngle - fkWorldRots[i])
		}
	}
	if totalLen < 1e-9 {
		return nil
	}

	rootPos := pts[0]
	rawDist := vecDist(rootPos, target)
	effDist := applySoftIKDist(rawDist, totalLen, ik.Softness)
	stretchFactor := computeIKStretchFactor(ik, rawDist, totalLen)
	effTarget := target
	if rawDist > 1e-9 && math.Abs(effDist-rawDist) > 1e-9 {
		r := effDist / rawDist
		effTarget = [2]float64{rootPos[0] + (target[0]-rootPos[0])*r, rootPos[1] + (target[1]-rootPos[1])*r}
	}
	distToTarget := effDist
	if math.Abs(stretchFactor-1.0) > 1e-9 {
		for i := range lengths {
			lengths[i] *= stretchFactor
		}
		totalLen *= stretchFactor
		effTarget = target
		distToTarget = rawDist
	}

	if distToTarget >= totalLen-1e-9 {
		// Unreachable: stretch chain straight toward target.
		dir := [2]float64{1, 0}
		if rawDist > 1e-9 {
			dir = [2]float64{(target[0] - rootPos[0]) / rawDist, (target[1] - rootPos[1]) / rawDist}
		}
		for i := 0; i < n; i++ {
			pts[i+1] = [2]float64{
				pts[i][0] + dir[0]*lengths[i],
				pts[i][1] + dir[1]*lengths[i],
			}
		}
	} else {
		// Break exact collinear singularity if all joints and target lie on one line.
		if isCollinearChain(pts, effTarget) {
			axis := [2]float64{pts[n][0] - rootPos[0], pts[n][1] - rootPos[1]}
			alen := math.Hypot(axis[0], axis[1])
			if alen < 1e-9 {
				axis = [2]float64{1, 0}
			} else {
				axis[0] /= alen
				axis[1] /= alen
			}
			// Perpendicular nudge according to BendPositive.
			perp := [2]float64{-axis[1], axis[0]}
			if ik.BendPositive {
				perp = [2]float64{axis[1], -axis[0]}
			}
			nudge := totalLen * 1e-3
			for i := 1; i < n; i++ {
				pts[i][0] += perp[0] * nudge
				pts[i][1] += perp[1] * nudge
			}
		}

		maxIter := ik.MaxIterations
		if maxIter <= 0 {
			maxIter = 32
		}
		tol := ik.Tolerance
		if tol <= 0 {
			tol = 1e-4
		}

		for iter := 0; iter < maxIter; iter++ {
			if vecDist(pts[n], effTarget) <= tol {
				break
			}
			// Backward pass: anchor effector at target.
			pts[n] = effTarget
			for i := n - 1; i >= 0; i-- {
				d := vecDist(pts[i], pts[i+1])
				if d < 1e-12 {
					pts[i] = [2]float64{pts[i+1][0] - lengths[i], pts[i+1][1]}
				} else {
					r := lengths[i] / d
					pts[i] = [2]float64{
						pts[i+1][0] + (pts[i][0]-pts[i+1][0])*r,
						pts[i+1][1] + (pts[i][1]-pts[i+1][1])*r,
					}
				}
			}
			// Forward pass: re-anchor root at rootPos.
			pts[0] = rootPos
			for i := 0; i < n; i++ {
				d := vecDist(pts[i], pts[i+1])
				if d < 1e-12 {
					pts[i+1] = [2]float64{pts[i][0] + lengths[i], pts[i][1]}
				} else {
					r := lengths[i] / d
					pts[i+1] = [2]float64{
						pts[i][0] + (pts[i+1][0]-pts[i][0])*r,
						pts[i][1] + (pts[i+1][1]-pts[i][1])*r,
					}
				}
			}
		}
	}

	// Convert solved joint positions back into local rotations, blending by mix.
	var prevWorldRot float64
	for i, name := range ik.Bones {
		bone := pose.boneByName[name]
		if i == 0 && bone.Parent != "" && bone.InheritsRotation() {
			prevWorldRot = pose.Bones[bone.Parent].WorldRot
		}
		var ikWorldRot float64
		if lengths[i] > 1e-9 {
			segAngle := math.Atan2(pts[i+1][1]-pts[i][1], pts[i+1][0]-pts[i][0])
			ikWorldRot = segAngle - segOffsets[i]
		} else {
			ikWorldRot = fkWorldRots[i]
		}
		desiredWorldRot := lerpAngleRad(fkWorldRots[i], ikWorldRot, mix)
		loc := pose.locals[name]
		if bone.InheritsRotation() {
			locDeg := clampBoneRotDeg(bone, wrapAngleRad(desiredWorldRot-prevWorldRot)*radToDeg)
			loc.RotationDeg = locDeg
			prevWorldRot = prevWorldRot + locDeg*degToRad
		} else {
			locDeg := clampBoneRotDeg(bone, wrapAngleRad(desiredWorldRot)*radToDeg)
			loc.RotationDeg = locDeg
			prevWorldRot = locDeg * degToRad
		}
		if ik.Stretch || ik.Compress {
			loc.ScaleX = lerp(loc.EffectiveScaleX(), bone.EffectiveScaleX()*stretchFactor, mix)
		}
		pose.locals[name] = loc
	}

	pose.recomputeAll()
	return nil
}

func isCollinearChain(pts [][2]float64, target [2]float64) bool {
	if len(pts) < 2 {
		return false
	}
	p0 := pts[0]
	dx := target[0] - p0[0]
	dy := target[1] - p0[1]
	refLen := math.Hypot(dx, dy)
	if refLen < 1e-9 {
		dx = pts[len(pts)-1][0] - p0[0]
		dy = pts[len(pts)-1][1] - p0[1]
		refLen = math.Hypot(dx, dy)
		if refLen < 1e-9 {
			return true
		}
	}
	for i := 1; i < len(pts); i++ {
		vx := pts[i][0] - p0[0]
		vy := pts[i][1] - p0[1]
		cross := math.Abs(dx*vy-dy*vx) / refLen
		if cross > 1e-5 {
			return false
		}
	}
	return true
}

// ClipEvalResult contains the full blended result of evaluating one or more
// animation tracks.
type ClipEvalResult struct {
	BoneOverrides map[string]BoneTransform
	IKTargets     map[string][2]float64
	IKMix         map[string]float64
	IKBend        map[string]bool
	Params        map[string]float64
}

// EvaluateClips evaluates and blends multiple clip tracks, returning the
// combined bone local overrides and IK target positions.
func EvaluateClips(s *Skeleton, tracks []TrackState) (map[string]BoneTransform, map[string][2]float64) {
	res := EvaluateClipsFull(s, tracks)
	return res.BoneOverrides, res.IKTargets
}

// EvaluateClipsFull evaluates and blends multiple clip tracks, returning bone
// overrides, IK targets, IK mix/bend overrides, and parametric curve values.
func EvaluateClipsFull(s *Skeleton, tracks []TrackState) ClipEvalResult {
	res := ClipEvalResult{
		BoneOverrides: make(map[string]BoneTransform),
		IKTargets:     make(map[string][2]float64),
		IKMix:         make(map[string]float64),
		IKBend:        make(map[string]bool),
		Params:        make(map[string]float64),
	}
	if s == nil || len(tracks) == 0 {
		return res
	}

	clipMap := make(map[string]Clip, len(s.Clips))
	for _, c := range s.Clips {
		clipMap[c.Name] = c
	}

	for _, tr := range tracks {
		w := clamp(tr.Weight, 0, 1)
		if w <= 0 {
			continue
		}
		clip, ok := clipMap[tr.ClipName]
		if !ok {
			continue
		}
		loop := clip.Loop
		if tr.Loop != nil {
			loop = *tr.Loop
		}
		t := resolveClipTime(tr.Time, clip.Duration, loop)
		mode := tr.Blend
		if mode == "" {
			mode = BlendOverride
		}

		// Bones.
		for boneName, keys := range clip.BoneTracks {
			if len(keys) == 0 {
				continue
			}
			sampled := sampleBoneTrack(keys, t)
			cur, hasCur := res.BoneOverrides[boneName]
			if !hasCur {
				cur = BoneTransform{ScaleX: 1, ScaleY: 1}
			}
			if mode == BlendAdditive {
				cur.X += sampled.X * w
				cur.Y += sampled.Y * w
				cur.RotationDeg += sampled.RotationDeg * w
				cur.ScaleX = cur.EffectiveScaleX() * (1 + (sampled.EffectiveScaleX()-1)*w)
				cur.ScaleY = cur.EffectiveScaleY() * (1 + (sampled.EffectiveScaleY()-1)*w)
			} else {
				cur.X = lerp(cur.X, sampled.X, w)
				cur.Y = lerp(cur.Y, sampled.Y, w)
				cur.RotationDeg = lerp(cur.RotationDeg, sampled.RotationDeg, w)
				cur.ScaleX = lerp(cur.EffectiveScaleX(), sampled.EffectiveScaleX(), w)
				cur.ScaleY = lerp(cur.EffectiveScaleY(), sampled.EffectiveScaleY(), w)
			}
			res.BoneOverrides[boneName] = cur
		}

		// IK tracks.
		for ikName, keys := range clip.IKTracks {
			if len(keys) == 0 {
				continue
			}
			tx, ty, mixVal, hasMix, bendVal, hasBend := sampleIKTrack(keys, t)
			cur, hasCur := res.IKTargets[ikName]
			if mode == BlendAdditive {
				cur[0] += tx * w
				cur[1] += ty * w
			} else if !hasCur {
				cur = [2]float64{tx, ty}
			} else {
				cur[0] = lerp(cur[0], tx, w)
				cur[1] = lerp(cur[1], ty, w)
			}
			res.IKTargets[ikName] = cur
			if hasMix {
				if prevMix, ok := res.IKMix[ikName]; ok {
					res.IKMix[ikName] = clamp(lerp(prevMix, mixVal, w), 0, 1)
				} else {
					res.IKMix[ikName] = clamp(mixVal, 0, 1)
				}
			}
			if hasBend && w >= 0.5 {
				res.IKBend[ikName] = bendVal
			}
		}

		// Parametric tracks.
		for paramName, keys := range clip.ParamTracks {
			if len(keys) == 0 {
				continue
			}
			val := sampleParamTrack(keys, t)
			cur := res.Params[paramName]
			if mode == BlendAdditive {
				res.Params[paramName] = cur + val*w
			} else {
				res.Params[paramName] = lerp(cur, val, w)
			}
		}
	}

	return res
}

func resolveClipTime(t, duration float64, loop bool) float64 {
	if duration <= 0 {
		return 0
	}
	if loop {
		t = math.Mod(t, duration)
		if t < 0 {
			t += duration
		}
		return t
	}
	return clamp(t, 0, duration)
}

func lerp(a, b, t float64) float64 {
	return a + (b-a)*t
}

func evalInterpFactor(u float64, mode InterpMode, curve *CubicCurve) float64 {
	u = clamp(u, 0, 1)
	switch mode {
	case InterpStepped:
		if u >= 1 {
			return 1
		}
		return 0
	case InterpCubic:
		if curve == nil {
			// Smoothstep Hermite fallback when explicit Bezier handles are omitted.
			return u * u * (3 - 2*u)
		}
		return evalCubicBezierTiming(u, curve.CX1, curve.CY1, curve.CX2, curve.CY2)
	default:
		return u
	}
}

// evalCubicBezierTiming evaluates y(s) where x(s) == u for a 1D cubic Bezier
// curve from (0,0) -> (cx1,cy1) -> (cx2,cy2) -> (1,1).
func evalCubicBezierTiming(u, cx1, cy1, cx2, cy2 float64) float64 {
	if u <= 0 {
		return 0
	}
	if u >= 1 {
		return 1
	}
	bezier := func(s, p1, p2 float64) float64 {
		inv := 1 - s
		return 3*inv*inv*s*p1 + 3*inv*s*s*p2 + s*s*s
	}
	bezierDeriv := func(s, p1, p2 float64) float64 {
		inv := 1 - s
		return 3*inv*inv*p1 + 6*inv*s*(p2-p1) + 3*s*s*(1-p2)
	}

	// Solve bezier(s, cx1, cx2) = u via Newton-Raphson with bisection fallback.
	lo, hi := 0.0, 1.0
	s := u
	for i := 0; i < 12; i++ {
		x := bezier(s, cx1, cx2)
		diff := x - u
		if math.Abs(diff) < 1e-7 {
			break
		}
		if diff < 0 {
			lo = s
		} else {
			hi = s
		}
		dx := bezierDeriv(s, cx1, cx2)
		if math.Abs(dx) > 1e-6 {
			next := s - diff/dx
			if next > lo && next < hi {
				s = next
				continue
			}
		}
		s = 0.5 * (lo + hi)
	}
	return bezier(s, cy1, cy2)
}

func sampleBoneTrack(keys []BoneKeyframe, t float64) BoneTransform {
	sorted := keys
	if !sort.SliceIsSorted(keys, func(i, j int) bool { return keys[i].Time < keys[j].Time }) {
		sorted = append([]BoneKeyframe(nil), keys...)
		sort.Slice(sorted, func(i, j int) bool { return sorted[i].Time < sorted[j].Time })
	}
	if t <= sorted[0].Time {
		return normalizeBoneTransform(sorted[0].Transform)
	}
	last := sorted[len(sorted)-1]
	if t >= last.Time {
		return normalizeBoneTransform(last.Transform)
	}
	idx := sort.Search(len(sorted), func(i int) bool { return sorted[i].Time > t }) - 1
	k0, k1 := sorted[idx], sorted[idx+1]
	span := k1.Time - k0.Time
	var f float64
	if span > 1e-12 {
		f = evalInterpFactor((t-k0.Time)/span, k0.Interp, k0.Curve)
	}
	t0 := normalizeBoneTransform(k0.Transform)
	t1 := normalizeBoneTransform(k1.Transform)
	return BoneTransform{
		X:           lerp(t0.X, t1.X, f),
		Y:           lerp(t0.Y, t1.Y, f),
		RotationDeg: lerp(t0.RotationDeg, t1.RotationDeg, f),
		ScaleX:      lerp(t0.ScaleX, t1.ScaleX, f),
		ScaleY:      lerp(t0.ScaleY, t1.ScaleY, f),
	}
}

func normalizeBoneTransform(bt BoneTransform) BoneTransform {
	bt.ScaleX = bt.EffectiveScaleX()
	bt.ScaleY = bt.EffectiveScaleY()
	return bt
}

func sampleIKTrack(keys []IKKeyframe, t float64) (tx, ty, mix float64, hasMix bool, bend bool, hasBend bool) {
	sorted := keys
	if !sort.SliceIsSorted(keys, func(i, j int) bool { return keys[i].Time < keys[j].Time }) {
		sorted = append([]IKKeyframe(nil), keys...)
		sort.Slice(sorted, func(i, j int) bool { return sorted[i].Time < sorted[j].Time })
	}
	if t <= sorted[0].Time {
		k := sorted[0]
		if k.Mix != nil {
			mix, hasMix = *k.Mix, true
		}
		if k.BendPositive != nil {
			bend, hasBend = *k.BendPositive, true
		}
		return k.TargetX, k.TargetY, mix, hasMix, bend, hasBend
	}
	last := sorted[len(sorted)-1]
	if t >= last.Time {
		if last.Mix != nil {
			mix, hasMix = *last.Mix, true
		}
		if last.BendPositive != nil {
			bend, hasBend = *last.BendPositive, true
		}
		return last.TargetX, last.TargetY, mix, hasMix, bend, hasBend
	}
	idx := sort.Search(len(sorted), func(i int) bool { return sorted[i].Time > t }) - 1
	k0, k1 := sorted[idx], sorted[idx+1]
	span := k1.Time - k0.Time
	var f float64
	if span > 1e-12 {
		f = evalInterpFactor((t-k0.Time)/span, k0.Interp, k0.Curve)
	}
	tx = lerp(k0.TargetX, k1.TargetX, f)
	ty = lerp(k0.TargetY, k1.TargetY, f)
	if k0.Mix != nil && k1.Mix != nil {
		mix, hasMix = lerp(*k0.Mix, *k1.Mix, f), true
	} else if k0.Mix != nil {
		mix, hasMix = *k0.Mix, true
	}
	if k0.BendPositive != nil {
		bend, hasBend = *k0.BendPositive, true
	}
	return tx, ty, mix, hasMix, bend, hasBend
}

func sampleParamTrack(keys []ParamKeyframe, t float64) float64 {
	sorted := keys
	if !sort.SliceIsSorted(keys, func(i, j int) bool { return keys[i].Time < keys[j].Time }) {
		sorted = append([]ParamKeyframe(nil), keys...)
		sort.Slice(sorted, func(i, j int) bool { return sorted[i].Time < sorted[j].Time })
	}
	if t <= sorted[0].Time {
		return sorted[0].Value
	}
	last := sorted[len(sorted)-1]
	if t >= last.Time {
		return last.Value
	}
	idx := sort.Search(len(sorted), func(i int) bool { return sorted[i].Time > t }) - 1
	k0, k1 := sorted[idx], sorted[idx+1]
	span := k1.Time - k0.Time
	var f float64
	if span > 1e-12 {
		f = evalInterpFactor((t-k0.Time)/span, k0.Interp, k0.Curve)
	}
	return lerp(k0.Value, k1.Value, f)
}
