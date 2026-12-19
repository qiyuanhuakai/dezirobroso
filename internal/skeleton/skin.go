package skeleton

import (
	"errors"
	"fmt"
	"math"
)

// SkinMode selects the skeletal mesh skinning algorithm.
type SkinMode string

const (
	// SkinLBS uses Linear Blend Skinning.
	SkinLBS SkinMode = "lbs"
	// SkinDQS uses volume-preserving 2D Dual-Quaternion (rigid-blend) Skinning.
	SkinDQS SkinMode = "dqs"
)

// dualQuat2D represents a 2D rigid transformation (rotation around Z + XY
// translation) as a planar unit dual quaternion:
//
//	q_r = (rw, 0, 0, rz) = (cos(theta/2), 0, 0, sin(theta/2))
//	q_d = (0, dx, dy, 0) = 0.5 * (0, tx, ty, 0) * q_r
type dualQuat2D struct {
	rw, rz float64
	dx, dy float64
}

func dualQuatFromRigid(rotRad, tx, ty float64) dualQuat2D {
	half := 0.5 * rotRad
	c := math.Cos(half)
	s := math.Sin(half)
	return dualQuat2D{
		rw: c,
		rz: s,
		dx: 0.5 * (tx*c + ty*s),
		dy: 0.5 * (ty*c - tx*s),
	}
}

func (dq dualQuat2D) toRigid() (rotRad, tx, ty float64) {
	norm := math.Hypot(dq.rw, dq.rz)
	if norm < 1e-12 {
		return 0, 0, 0
	}
	inv := 1.0 / norm
	rw := dq.rw * inv
	rz := dq.rz * inv
	dx := dq.dx * inv
	dy := dq.dy * inv

	rotRad = 2.0 * math.Atan2(rz, rw)
	tx = 2.0 * (dx*rw - dy*rz)
	ty = 2.0 * (dy*rw + dx*rz)
	return rotRad, tx, ty
}

type skinBoneData struct {
	mat      Mat2D      // curWorld * bindInv
	dq       dualQuat2D // rigid part around bindOrigin
	bindOrig [2]float64 // bind-space pivot for scale decomposition
	symU     [4]float64 // symmetric 2x2 stretch matrix [u00, u01, u10, u11]
	hasScale bool
}

// polarDecompose2D decomposes a 2x2 linear matrix A = R(phi) * U where R is a
// pure rotation and U is symmetric. For negative determinants (reflection),
// hasScale is set true so U carries the reflection cleanly.
func polarDecompose2D(a, b, c, d float64) (phi float64, symU [4]float64, hasScale bool) {
	det := a*d - b*c
	if det >= 0 {
		phi = math.Atan2(c-b, a+d)
	} else {
		// Reflection: keep pure rigid rotation from X basis and let U hold the flip.
		phi = math.Atan2(c, a)
	}
	cp := math.Cos(phi)
	sp := math.Sin(phi)
	// U = R(-phi) * A
	u00 := cp*a + sp*c
	u01 := cp*b + sp*d
	u10 := -sp*a + cp*c
	u11 := -sp*b + cp*d
	symU = [4]float64{u00, u01, u10, u11}
	hasScale = math.Abs(u00-1) > 1e-6 || math.Abs(u11-1) > 1e-6 || math.Abs(u01) > 1e-6 || math.Abs(u10) > 1e-6
	return phi, symU, hasScale
}

// SkinMesh deforms restVerts according to localDeltas, skin weights, bindPose,
// and curPose using the requested SkinMode (SkinLBS or SkinDQS).
//
// Evaluation order strictly follows Spine / 3D-engine convention: localDeltas
// are applied in rest space BEFORE skeletal skinning so parametric morphs
// rotate and bend naturally with limbs.
func SkinMesh(
	restVerts [][2]float64,
	localDeltas [][2]float64,
	skin PartSkin,
	bindPose, curPose *Pose,
	mode SkinMode,
) [][2]float64 {
	out := make([][2]float64, len(restVerts))
	if len(restVerts) == 0 {
		return out
	}
	if mode == "" {
		mode = SkinLBS
	}

	// If no pose is supplied, only apply rest-space localDeltas.
	if curPose == nil {
		for i, v := range restVerts {
			if i < len(localDeltas) {
				v[0] += localDeltas[i][0]
				v[1] += localDeltas[i][1]
			}
			out[i] = v
		}
		return out
	}

	bindInvMap := curPose.BindInv
	if bindPose != nil && len(bindPose.BindInv) > 0 {
		bindInvMap = bindPose.BindInv
	}

	// Precompute per-bone skinning matrices and DQS components.
	boneData := make(map[string]skinBoneData, len(curPose.Bones))
	for name, curBW := range curPose.Bones {
		inv, ok := bindInvMap[name]
		if !ok {
			continue
		}
		m := curBW.World.Mul(inv)
		bd := skinBoneData{mat: m}
		if mode == SkinDQS {
			var bindOrig [2]float64
			if bindPose != nil {
				if bbw, ok := bindPose.Bones[name]; ok {
					bindOrig = bbw.Origin
				}
			} else {
				// Recover bind origin from BindInv: bindWorld(0,0) = inverse(BindInv)(0,0).
				if bwMat, err := inv.Invert(); err == nil {
					bindOrig = bwMat.TransformPoint([2]float64{0, 0})
				}
			}
			phi, symU, hasScale := polarDecompose2D(m.A, m.B, m.C, m.D)
			// Rigid translation matching M*p = R(phi)*(O + U*(p-O)) + tRigid
			// => tRigid = M(O) - R(phi)*O.
			mo := m.TransformPoint(bindOrig)
			cp, sp := math.Cos(phi), math.Sin(phi)
			roX := cp*bindOrig[0] - sp*bindOrig[1]
			roY := sp*bindOrig[0] + cp*bindOrig[1]
			bd.dq = dualQuatFromRigid(phi, mo[0]-roX, mo[1]-roY)
			bd.bindOrig = bindOrig
			bd.symU = symU
			bd.hasScale = hasScale
		}
		boneData[name] = bd
	}

	for i, v := range restVerts {
		// Step 1: apply rest-space parametric deltas BEFORE skinning.
		p := v
		if i < len(localDeltas) {
			p[0] += localDeltas[i][0]
			p[1] += localDeltas[i][1]
		}

		if i >= len(skin.Vertices) || len(skin.Vertices[i].Weights) == 0 {
			out[i] = p
			continue
		}

		weights := skin.Vertices[i].Weights
		var wSum float64
		for _, bw := range weights {
			if bw.Weight > 0 {
				if _, ok := boneData[bw.Bone]; ok {
					wSum += bw.Weight
				}
			}
		}
		if wSum <= 1e-12 {
			out[i] = p
			continue
		}
		invSum := 1.0 / wSum

		if mode == SkinDQS {
			out[i] = skinVertexDQS(p, weights, invSum, boneData)
		} else {
			var sx, sy float64
			for _, bw := range weights {
				if bw.Weight <= 0 {
					continue
				}
				bd, ok := boneData[bw.Bone]
				if !ok {
					continue
				}
				w := bw.Weight * invSum
				tp := bd.mat.TransformPoint(p)
				sx += w * tp[0]
				sy += w * tp[1]
			}
			out[i] = [2]float64{sx, sy}
		}
	}

	return out
}

func skinVertexDQS(p [2]float64, weights []BoneWeight, invSum float64, boneData map[string]skinBoneData) [2]float64 {
	var acc dualQuat2D
	var refRW, refRZ float64
	hasRef := false
	anyScale := false

	for _, bw := range weights {
		if bw.Weight <= 0 {
			continue
		}
		bd, ok := boneData[bw.Bone]
		if !ok {
			continue
		}
		if bd.hasScale {
			anyScale = true
		}
		w := bw.Weight * invSum
		dq := bd.dq
		if !hasRef {
			refRW, refRZ = dq.rw, dq.rz
			hasRef = true
		} else if dq.rw*refRW+dq.rz*refRZ < 0 {
			// Antipodal hemisphere alignment so rotations blend along shortest arc.
			dq.rw = -dq.rw
			dq.rz = -dq.rz
			dq.dx = -dq.dx
			dq.dy = -dq.dy
		}
		acc.rw += w * dq.rw
		acc.rz += w * dq.rz
		acc.dx += w * dq.dx
		acc.dy += w * dq.dy
	}

	// If any influencing bone carries non-unit scale/shear, blend the symmetric
	// stretch around each bone's bind pivot before applying the rigid dual quat.
	pInput := p
	if anyScale {
		var sx, sy float64
		for _, bw := range weights {
			if bw.Weight <= 0 {
				continue
			}
			bd, ok := boneData[bw.Bone]
			if !ok {
				continue
			}
			w := bw.Weight * invSum
			if bd.hasScale {
				rx := p[0] - bd.bindOrig[0]
				ry := p[1] - bd.bindOrig[1]
				px := bd.bindOrig[0] + bd.symU[0]*rx + bd.symU[1]*ry
				py := bd.bindOrig[1] + bd.symU[2]*rx + bd.symU[3]*ry
				sx += w * px
				sy += w * py
			} else {
				sx += w * p[0]
				sy += w * p[1]
			}
		}
		pInput = [2]float64{sx, sy}
	}

	rotRad, tx, ty := acc.toRigid()
	c, s := math.Cos(rotRad), math.Sin(rotRad)
	return [2]float64{
		c*pInput[0] - s*pInput[1] + tx,
		s*pInput[0] + c*pInput[1] + ty,
	}
}

// ---------------------------------------------------------------------------
// Path Deformer (Catmull-Rom & Cubic Bezier arc-length curve deformation)
// ---------------------------------------------------------------------------

type curveSample struct {
	pos     [2]float64
	tangent [2]float64
	arcLen  float64
}

type arcLengthCurve struct {
	samples []curveSample
	total   float64
}

// BuildPosedPath transforms spec.ControlPoints using spec.ControlBones from
// bindPose into curPose, returning a new PathDeformerSpec ready for
// EvalPathDeformer.
func BuildPosedPath(spec PathDeformerSpec, bindPose, curPose *Pose) PathDeformerSpec {
	out := spec
	out.ControlPoints = append([][2]float64(nil), spec.ControlPoints...)
	if curPose == nil || len(spec.ControlBones) != len(spec.ControlPoints) {
		return out
	}
	bindInvMap := curPose.BindInv
	if bindPose != nil && len(bindPose.BindInv) > 0 {
		bindInvMap = bindPose.BindInv
	}
	for i, bn := range spec.ControlBones {
		if bn == "" {
			continue
		}
		bw, ok1 := curPose.Bones[bn]
		inv, ok2 := bindInvMap[bn]
		if !ok1 || !ok2 {
			continue
		}
		m := bw.World.Mul(inv)
		out.ControlPoints[i] = m.TransformPoint(spec.ControlPoints[i])
	}
	return out
}

// EvalPathDeformer deforms restVerts from restCurve onto posedCurve using
// arc-length parameterized spline frames (Catmull-Rom or cubic Bezier).
func EvalPathDeformer(restVerts [][2]float64, restCurve, posedCurve PathDeformerSpec) ([][2]float64, error) {
	if len(restVerts) == 0 {
		return nil, nil
	}
	samples := restCurve.Samples
	if samples <= 0 {
		samples = posedCurve.Samples
	}
	if samples <= 0 {
		samples = 64
	}
	restLUT, err := buildArcLengthCurve(restCurve, samples)
	if err != nil {
		return nil, fmt.Errorf("rest path: %w", err)
	}
	posedLUT, err := buildArcLengthCurve(posedCurve, samples)
	if err != nil {
		return nil, fmt.Errorf("posed path: %w", err)
	}
	if restLUT.total < 1e-9 || posedLUT.total < 1e-9 {
		return append([][2]float64(nil), restVerts...), nil
	}

	preserveLen := restCurve.PreserveLength || posedCurve.PreserveLength
	infWidth := restCurve.InfluenceWidth
	if posedCurve.InfluenceWidth > 0 {
		infWidth = posedCurve.InfluenceWidth
	}

	out := make([][2]float64, len(restVerts))
	for i, v := range restVerts {
		arcS, along, lateral := restLUT.project(v)

		var targetS float64
		if preserveLen {
			targetS = arcS
		} else {
			u := arcS / restLUT.total
			targetS = u * posedLUT.total
		}

		var pt, tan [2]float64
		extraAlong := along
		if targetS < 0 {
			pt = posedLUT.samples[0].pos
			tan = posedLUT.samples[0].tangent
			extraAlong += targetS
		} else if targetS > posedLUT.total {
			last := posedLUT.samples[len(posedLUT.samples)-1]
			pt = last.pos
			tan = last.tangent
			extraAlong += targetS - posedLUT.total
		} else {
			pt, tan = posedLUT.evalAtArcLength(targetS)
		}

		norm := [2]float64{-tan[1], tan[0]}
		deformed := [2]float64{
			pt[0] + extraAlong*tan[0] + lateral*norm[0],
			pt[1] + extraAlong*tan[1] + lateral*norm[1],
		}

		if infWidth > 0 {
			absLat := math.Abs(lateral)
			if absLat >= infWidth {
				out[i] = v
			} else {
				t := 1.0 - absLat/infWidth
				w := t * t * (3 - 2*t)
				out[i] = [2]float64{
					lerp(v[0], deformed[0], w),
					lerp(v[1], deformed[1], w),
				}
			}
		} else {
			out[i] = deformed
		}
	}
	return out, nil
}

func buildArcLengthCurve(spec PathDeformerSpec, samples int) (*arcLengthCurve, error) {
	pts := spec.ControlPoints
	if len(pts) < 2 {
		return nil, errors.New("path requires at least 2 control points")
	}
	curveKind := spec.Curve
	if curveKind == "" {
		curveKind = PathCurveCatmullRom
	}
	if curveKind == PathCurveBezier && len(pts) < 4 {
		return nil, errors.New("bezier path requires at least 4 control points")
	}
	if samples < 4 {
		samples = 4
	}

	raw := make([][2]float64, samples+1)
	for i := 0; i <= samples; i++ {
		u := float64(i) / float64(samples)
		switch curveKind {
		case PathCurveBezier:
			raw[i] = evalPiecewiseCubicBezier(pts, u)
		default:
			raw[i] = evalCatmullRom(pts, u, spec.Closed)
		}
	}

	lut := make([]curveSample, len(raw))
	var acc float64
	for i := range raw {
		if i > 0 {
			acc += vecDist(raw[i-1], raw[i])
		}
		var tx, ty float64
		if i == 0 {
			tx = raw[1][0] - raw[0][0]
			ty = raw[1][1] - raw[0][1]
		} else if i == len(raw)-1 {
			tx = raw[i][0] - raw[i-1][0]
			ty = raw[i][1] - raw[i-1][1]
		} else {
			tx = raw[i+1][0] - raw[i-1][0]
			ty = raw[i+1][1] - raw[i-1][1]
		}
		tlen := math.Hypot(tx, ty)
		if tlen > 1e-12 {
			tx /= tlen
			ty /= tlen
		} else if i > 0 {
			tx, ty = lut[i-1].tangent[0], lut[i-1].tangent[1]
		} else {
			tx, ty = 1, 0
		}
		lut[i] = curveSample{
			pos:     raw[i],
			tangent: [2]float64{tx, ty},
			arcLen:  acc,
		}
	}

	return &arcLengthCurve{samples: lut, total: acc}, nil
}

func evalCatmullRom(pts [][2]float64, u float64, closed bool) [2]float64 {
	n := len(pts)
	if n == 2 {
		return [2]float64{
			lerp(pts[0][0], pts[1][0], u),
			lerp(pts[0][1], pts[1][1], u),
		}
	}
	segCount := n - 1
	if closed {
		segCount = n
	}
	scaled := clamp(u, 0, 1) * float64(segCount)
	seg := int(math.Floor(scaled))
	if seg >= segCount {
		seg = segCount - 1
	}
	t := scaled - float64(seg)

	getPt := func(idx int) [2]float64 {
		if closed {
			idx = ((idx % n) + n) % n
			return pts[idx]
		}
		if idx < 0 {
			// Reflect endpoint to preserve natural tangent at ends.
			return [2]float64{2*pts[0][0] - pts[1][0], 2*pts[0][1] - pts[1][1]}
		}
		if idx >= n {
			return [2]float64{2*pts[n-1][0] - pts[n-2][0], 2*pts[n-1][1] - pts[n-2][1]}
		}
		return pts[idx]
	}

	p0 := getPt(seg - 1)
	p1 := getPt(seg)
	p2 := getPt(seg + 1)
	p3 := getPt(seg + 2)

	// Centripetal Catmull-Rom (alpha = 0.5) avoids cusps and self-intersections.
	t0 := 0.0
	t1 := t0 + math.Sqrt(math.Max(vecDist(p0, p1), 1e-9))
	t2 := t1 + math.Sqrt(math.Max(vecDist(p1, p2), 1e-9))
	t3 := t2 + math.Sqrt(math.Max(vecDist(p2, p3), 1e-9))

	tt := lerp(t1, t2, t)
	lerpPt := func(a, b [2]float64, ta, tb, tv float64) [2]float64 {
		denom := tb - ta
		if math.Abs(denom) < 1e-12 {
			return a
		}
		w := (tv - ta) / denom
		return [2]float64{lerp(a[0], b[0], w), lerp(a[1], b[1], w)}
	}
	a1 := lerpPt(p0, p1, t0, t1, tt)
	a2 := lerpPt(p1, p2, t1, t2, tt)
	a3 := lerpPt(p2, p3, t2, t3, tt)
	b1 := lerpPt(a1, a2, t0, t2, tt)
	b2 := lerpPt(a2, a3, t1, t3, tt)
	return lerpPt(b1, b2, t1, t2, tt)
}

func evalPiecewiseCubicBezier(pts [][2]float64, u float64) [2]float64 {
	// Segments share endpoints: 4 points -> 1 segment, 7 -> 2 segments, etc.
	segCount := (len(pts) - 1) / 3
	if segCount < 1 {
		segCount = 1
	}
	scaled := clamp(u, 0, 1) * float64(segCount)
	seg := int(math.Floor(scaled))
	if seg >= segCount {
		seg = segCount - 1
	}
	t := scaled - float64(seg)
	base := seg * 3
	p0, p1, p2, p3 := pts[base], pts[base+1], pts[base+2], pts[base+3]
	inv := 1 - t
	b0 := inv * inv * inv
	b1 := 3 * inv * inv * t
	b2 := 3 * inv * t * t
	b3 := t * t * t
	return [2]float64{
		b0*p0[0] + b1*p1[0] + b2*p2[0] + b3*p3[0],
		b0*p0[1] + b1*p1[1] + b2*p2[1] + b3*p3[1],
	}
}

// project finds the closest point on the polyline LUT to v and returns its
// arc length s, longitudinal overshoot along end tangent, and signed lateral
// offset along the curve normal (-tan.y, tan.x).
func (c *arcLengthCurve) project(v [2]float64) (arcS, along, lateral float64) {
	bestDistSq := math.Inf(1)
	bestSeg := 0
	bestT := 0.0
	bestProj := c.samples[0].pos

	for i := 0; i < len(c.samples)-1; i++ {
		a := c.samples[i].pos
		b := c.samples[i+1].pos
		abx := b[0] - a[0]
		aby := b[1] - a[1]
		lenSq := abx*abx + aby*aby
		var t float64
		if lenSq > 1e-12 {
			t = clamp(((v[0]-a[0])*abx+(v[1]-a[1])*aby)/lenSq, 0, 1)
		}
		px := a[0] + t*abx
		py := a[1] + t*aby
		dx := v[0] - px
		dy := v[1] - py
		dSq := dx*dx + dy*dy
		if dSq < bestDistSq {
			bestDistSq = dSq
			bestSeg = i
			bestT = t
			bestProj = [2]float64{px, py}
		}
	}

	s0 := c.samples[bestSeg]
	s1 := c.samples[bestSeg+1]
	arcS = lerp(s0.arcLen, s1.arcLen, bestT)
	_, tan := c.evalAtArcLength(arcS)
	norm := [2]float64{-tan[1], tan[0]}

	dx := v[0] - bestProj[0]
	dy := v[1] - bestProj[1]
	along = dx*tan[0] + dy*tan[1]
	lateral = dx*norm[0] + dy*norm[1]
	return arcS, along, lateral
}

func (c *arcLengthCurve) evalAtArcLength(s float64) (pos, tangent [2]float64) {
	n := len(c.samples)
	if s <= 0 {
		return c.samples[0].pos, c.samples[0].tangent
	}
	if s >= c.total {
		return c.samples[n-1].pos, c.samples[n-1].tangent
	}
	// Binary search for segment containing arc length s.
	lo, hi := 0, n-1
	for lo+1 < hi {
		mid := (lo + hi) / 2
		if c.samples[mid].arcLen <= s {
			lo = mid
		} else {
			hi = mid
		}
	}
	a := c.samples[lo]
	b := c.samples[hi]
	span := b.arcLen - a.arcLen
	var f float64
	if span > 1e-12 {
		f = (s - a.arcLen) / span
	}
	pos = [2]float64{
		lerp(a.pos[0], b.pos[0], f),
		lerp(a.pos[1], b.pos[1], f),
	}
	tx := lerp(a.tangent[0], b.tangent[0], f)
	ty := lerp(a.tangent[1], b.tangent[1], f)
	tlen := math.Hypot(tx, ty)
	if tlen > 1e-12 {
		tangent = [2]float64{tx / tlen, ty / tlen}
	} else {
		tangent = a.tangent
	}
	return pos, tangent
}

// ---------------------------------------------------------------------------
// Seam Welding
// ---------------------------------------------------------------------------

// ApplyWelds pulls welded seam vertex pairs across parts together in-place
// according to each WeldConstraint's Stiffness and Dominance.
func ApplyWelds(parts map[string][][2]float64, welds []WeldConstraint) {
	if len(parts) == 0 || len(welds) == 0 {
		return
	}
	for _, w := range welds {
		stiff := clamp(w.Stiffness, 0, 1)
		if stiff <= 0 {
			continue
		}
		vertsA, okA := parts[w.PartA]
		vertsB, okB := parts[w.PartB]
		if !okA || !okB {
			continue
		}
		alpha := 0.5 * (1.0 + clamp(w.Dominance, -1, 1))
		for _, pair := range w.Pairs {
			if pair.VertA < 0 || pair.VertA >= len(vertsA) ||
				pair.VertB < 0 || pair.VertB >= len(vertsB) {
				continue
			}
			a := vertsA[pair.VertA]
			b := vertsB[pair.VertB]
			targetX := lerp(a[0], b[0], alpha)
			targetY := lerp(a[1], b[1], alpha)
			vertsA[pair.VertA] = [2]float64{
				lerp(a[0], targetX, stiff),
				lerp(a[1], targetY, stiff),
			}
			vertsB[pair.VertB] = [2]float64{
				lerp(b[0], targetX, stiff),
				lerp(b[1], targetY, stiff),
			}
		}
	}
}

// ---------------------------------------------------------------------------
// RBF Pose-Space Morph Bridge (Thin-Plate Spline, Multiquadric, Gaussian)
// ---------------------------------------------------------------------------

// CompiledRBF holds the pre-inverted RBF interpolation operator for a
// RBFBridgeSpec so repeated per-frame queries run in O(M * numVerts) without
// re-factoring the linear system.
type CompiledRBF struct {
	spec    RBFBridgeSpec
	kernel  RBFKernel
	eps     float64
	dim     int
	origin  []float64
	basis   [][]float64 // orthonormal basis of affine span (used by TPS)
	invMat  [][]float64 // inverse of augmented RBF system
	sysSize int
}

// CompileRBF builds a reusable RBF interpolator from spec.
func CompileRBF(spec RBFBridgeSpec) (*CompiledRBF, error) {
	m := len(spec.Poses)
	if m == 0 {
		return nil, errors.New("rbf bridge requires at least 1 control pose")
	}
	dim := len(spec.Poses[0].Coords)
	if dim == 0 {
		return nil, errors.New("rbf pose coords must be non-empty")
	}
	for i, p := range spec.Poses {
		if len(p.Coords) != dim {
			return nil, fmt.Errorf("rbf pose %d coord length %d != %d", i, len(p.Coords), dim)
		}
	}
	kernel := spec.Kernel
	if kernel == "" {
		kernel = RBFThinPlate
	}
	eps := spec.Epsilon
	if eps <= 0 {
		eps = 1.0
	}
	reg := spec.Regularization
	if reg < 0 {
		return nil, fmt.Errorf("rbf regularization must be >= 0, got %g", reg)
	}

	compiled := &CompiledRBF{
		spec:   spec,
		kernel: kernel,
		eps:    eps,
		dim:    dim,
		origin: append([]float64(nil), spec.Poses[0].Coords...),
	}
	if m == 1 {
		return compiled, nil
	}

	// For TPS, compute an orthonormal basis of the affine span of control poses
	// so the augmented polynomial block is always full column rank even when
	// poses lie in a lower-dimensional subspace.
	polyCols := 0
	if kernel == RBFThinPlate {
		compiled.basis = affineSpanBasis(spec.Poses, compiled.origin)
		polyCols = 1 + len(compiled.basis)
	}

	n := m + polyCols
	mat := make([][]float64, n)
	for i := range mat {
		mat[i] = make([]float64, n)
	}
	for i := 0; i < m; i++ {
		for j := 0; j < m; j++ {
			r := euclidDist(spec.Poses[i].Coords, spec.Poses[j].Coords)
			v := evalRBFKernel(kernel, r, eps)
			if i == j {
				v += reg
			}
			mat[i][j] = v
		}
		if polyCols > 0 {
			mat[i][m] = 1.0
			mat[m][i] = 1.0
			for bIdx, e := range compiled.basis {
				proj := dotDiff(spec.Poses[i].Coords, compiled.origin, e)
				mat[i][m+1+bIdx] = proj
				mat[m+1+bIdx][i] = proj
			}
		}
	}

	inv, err := invertMatrix(mat)
	if err != nil {
		return nil, fmt.Errorf("rbf system singular (check for duplicate control poses): %w", err)
	}
	compiled.invMat = inv
	compiled.sysSize = n
	return compiled, nil
}

// Weights returns the blending weight for each control pose at query.
// At any control pose i (with Regularization == 0), weight[i] == 1 and all
// other weights == 0.
func (r *CompiledRBF) Weights(query []float64) ([]float64, error) {
	if len(query) != r.dim {
		return nil, fmt.Errorf("rbf query dim %d != expected %d", len(query), r.dim)
	}
	m := len(r.spec.Poses)
	if m == 1 {
		return []float64{1.0}, nil
	}
	rhs := make([]float64, r.sysSize)
	for i := 0; i < m; i++ {
		dist := euclidDist(query, r.spec.Poses[i].Coords)
		rhs[i] = evalRBFKernel(r.kernel, dist, r.eps)
	}
	if r.sysSize > m {
		rhs[m] = 1.0
		for bIdx, e := range r.basis {
			rhs[m+1+bIdx] = dotDiff(query, r.origin, e)
		}
	}
	weights := make([]float64, m)
	for i := 0; i < m; i++ {
		var sum float64
		row := r.invMat[i]
		for j := 0; j < r.sysSize; j++ {
			sum += row[j] * rhs[j]
		}
		weights[i] = sum
	}
	return weights, nil
}

// Eval interpolates per-part vertex deltas at query.
func (r *CompiledRBF) Eval(query []float64) (map[string][][2]float64, error) {
	weights, err := r.Weights(query)
	if err != nil {
		return nil, err
	}
	out := make(map[string][][2]float64)
	for pi, pose := range r.spec.Poses {
		w := weights[pi]
		if w == 0 {
			continue
		}
		for part, deltas := range pose.Deltas {
			acc, exists := out[part]
			if !exists {
				acc = make([][2]float64, len(deltas))
			} else if len(deltas) > len(acc) {
				grown := make([][2]float64, len(deltas))
				copy(grown, acc)
				acc = grown
			}
			for vi, d := range deltas {
				acc[vi][0] += w * d[0]
				acc[vi][1] += w * d[1]
			}
			out[part] = acc
		}
	}
	// Ensure parts with zero-only weights still appear if present in any pose.
	for _, pose := range r.spec.Poses {
		for part, deltas := range pose.Deltas {
			if _, ok := out[part]; !ok {
				out[part] = make([][2]float64, len(deltas))
			}
		}
	}
	return out, nil
}

// EvalRBF compiles spec and evaluates interpolated per-part vertex deltas at
// query. For repeated per-frame queries, prefer CompileRBF + (*CompiledRBF).Eval.
func EvalRBF(spec RBFBridgeSpec, query []float64) (map[string][][2]float64, error) {
	compiled, err := CompileRBF(spec)
	if err != nil {
		return nil, err
	}
	return compiled.Eval(query)
}

func evalRBFKernel(k RBFKernel, r, eps float64) float64 {
	switch k {
	case RBFMultiquadric:
		return math.Sqrt(r*r + eps*eps)
	case RBFGaussian:
		u := r / eps
		return math.Exp(-u * u)
	default: // RBFThinPlate
		if r < 1e-12 {
			return 0
		}
		return r * r * math.Log(r)
	}
}

func euclidDist(a, b []float64) float64 {
	var sum float64
	for i := range a {
		d := a[i] - b[i]
		sum += d * d
	}
	return math.Sqrt(sum)
}

func dotDiff(a, origin, basis []float64) float64 {
	var sum float64
	for i := range basis {
		sum += (a[i] - origin[i]) * basis[i]
	}
	return sum
}

func affineSpanBasis(poses []RBFControlPose, origin []float64) [][]float64 {
	dim := len(origin)
	var basis [][]float64
	for i := 1; i < len(poses); i++ {
		v := make([]float64, dim)
		for d := 0; d < dim; d++ {
			v[d] = poses[i].Coords[d] - origin[d]
		}
		// Modified Gram-Schmidt orthogonalization.
		for _, e := range basis {
			var dot float64
			for d := 0; d < dim; d++ {
				dot += v[d] * e[d]
			}
			for d := 0; d < dim; d++ {
				v[d] -= dot * e[d]
			}
		}
		var normSq float64
		for d := 0; d < dim; d++ {
			normSq += v[d] * v[d]
		}
		if normSq > 1e-16 {
			inv := 1.0 / math.Sqrt(normSq)
			for d := 0; d < dim; d++ {
				v[d] *= inv
			}
			basis = append(basis, v)
			if len(basis) == dim {
				break
			}
		}
	}
	return basis
}

// invertMatrix inverts an n x n matrix via Gauss-Jordan elimination with
// partial pivoting.
func invertMatrix(a [][]float64) ([][]float64, error) {
	n := len(a)
	aug := make([][]float64, n)
	for i := 0; i < n; i++ {
		row := make([]float64, 2*n)
		copy(row[:n], a[i])
		row[n+i] = 1.0
		aug[i] = row
	}

	for col := 0; col < n; col++ {
		pivot := col
		maxAbs := math.Abs(aug[col][col])
		for row := col + 1; row < n; row++ {
			if v := math.Abs(aug[row][col]); v > maxAbs {
				maxAbs = v
				pivot = row
			}
		}
		if maxAbs < 1e-12 {
			return nil, errors.New("singular matrix")
		}
		if pivot != col {
			aug[col], aug[pivot] = aug[pivot], aug[col]
		}
		invDiag := 1.0 / aug[col][col]
		for j := col; j < 2*n; j++ {
			aug[col][j] *= invDiag
		}
		for row := 0; row < n; row++ {
			if row == col {
				continue
			}
			factor := aug[row][col]
			if factor == 0 {
				continue
			}
			for j := col; j < 2*n; j++ {
				aug[row][j] -= factor * aug[col][j]
			}
		}
	}

	inv := make([][]float64, n)
	for i := 0; i < n; i++ {
		inv[i] = make([]float64, n)
		copy(inv[i], aug[i][n:])
	}
	return inv, nil
}
