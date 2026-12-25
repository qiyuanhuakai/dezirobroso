// Package hand3d implements a pure-Go 3D parametric SDF anime hand and prop
// projection synthesizer driven by strict fixed-bone-length 3D Forward
// Kinematics (FK), producing anatomically foreshortened, Z-buffer sliced
// sandwich layers (back / ulnar / index / thumb) with cel-shading and ink lines.
package hand3d

import (
	"image"
	"image/color"
	"math"
	"sort"

	"dezirobroso/internal/gripkit"
)

// Vec3 is a 3D point or vector in hand-synth space:
// +X = screen right, +Y = screen down, +Z = away from camera (smaller Z = closer).
type Vec3 struct {
	X, Y, Z float64
}

func V3(x, y, z float64) Vec3 { return Vec3{x, y, z} }

func (a Vec3) Add(b Vec3) Vec3 { return Vec3{a.X + b.X, a.Y + b.Y, a.Z + b.Z} }
func (a Vec3) Sub(b Vec3) Vec3 { return Vec3{a.X - b.X, a.Y - b.Y, a.Z - b.Z} }
func (a Vec3) Mul(s float64) Vec3 {
	return Vec3{a.X * s, a.Y * s, a.Z * s}
}
func (a Vec3) Dot(b Vec3) float64 { return a.X*b.X + a.Y*b.Y + a.Z*b.Z }
func (a Vec3) Cross(b Vec3) Vec3 {
	return Vec3{
		a.Y*b.Z - a.Z*b.Y,
		a.Z*b.X - a.X*b.Z,
		a.X*b.Y - a.Y*b.X,
	}
}
func (a Vec3) Len() float64 { return math.Sqrt(a.Dot(a)) }
func (a Vec3) Norm() Vec3 {
	l := a.Len()
	if l < 1e-12 {
		return Vec3{}
	}
	return a.Mul(1.0 / l)
}

func (a Vec3) RotZ(rad float64) Vec3 {
	c, s := math.Cos(rad), math.Sin(rad)
	return Vec3{a.X*c - a.Y*s, a.X*s + a.Y*c, a.Z}
}

// rotAroundAxis applies Rodrigues' rotation formula to rotate v around unit axis by rad.
func rotAroundAxis(v, axis Vec3, rad float64) Vec3 {
	k := axis.Norm()
	c, s := math.Cos(rad), math.Sin(rad)
	return v.Mul(c).Add(k.Cross(v).Mul(s)).Add(k.Mul(k.Dot(v) * (1 - c)))
}

func deg(d float64) float64 { return d * math.Pi / 180.0 }

// Part identifiers used for crisp internal ink creases and sandwich slicing.
const (
	partNone   uint8 = 0
	partPalm   uint8 = 1
	partThumb  uint8 = 2
	partIndex  uint8 = 3
	partMiddle uint8 = 4
	partRing   uint8 = 5
	partPinky  uint8 = 6
	partProp   uint8 = 7
)

// PosePreset selects a canonical 3D prop-holding hand pose.
type PosePreset string

const (
	PoseGamepadPlay PosePreset = "gamepad_play"
	PoseMicHold     PosePreset = "mic_hold"
	PoseSwordHold   PosePreset = "sword_hold"
)

// Palette stores anime skin cel-shading and ink outline colors.
type Palette struct {
	Base       color.NRGBA `json:"base"`
	Shadow     color.NRGBA `json:"shadow"`
	DeepShadow color.NRGBA `json:"deep_shadow"`
	Highlight  color.NRGBA `json:"highlight"`
	Line       color.NRGBA `json:"line"`
	Blush      color.NRGBA `json:"blush"`
}

// DefaultPalette returns warm peach anime skin colors calibrated to Shen Hongxue's rest hand.
func DefaultPalette() Palette {
	return Palette{
		Base:       color.NRGBA{253, 226, 213, 255},
		Shadow:     color.NRGBA{242, 198, 187, 255},
		DeepShadow: color.NRGBA{224, 171, 162, 255},
		Highlight:  color.NRGBA{255, 241, 233, 255},
		Line:       color.NRGBA{149, 112, 107, 255},
		Blush:      color.NRGBA{248, 196, 190, 255},
	}
}

func lerpByte(a, b uint8, t float64) uint8 {
	v := float64(a)*(1-t) + float64(b)*t
	if v < 0 {
		v = 0
	}
	if v > 255 {
		v = 255
	}
	return uint8(math.Round(v))
}

func lerpCol(a, b color.NRGBA, t float64) color.NRGBA {
	return color.NRGBA{
		R: lerpByte(a.R, b.R, t),
		G: lerpByte(a.G, b.G, t),
		B: lerpByte(a.B, b.B, t),
		A: 255,
	}
}

// ExtractPaletteFromPNG samples skin base, shadow, highlight, and ink outline
// colors from a character's rest hand PNG (alpha > 200).
func ExtractPaletteFromPNG(img image.Image) Palette {
	def := DefaultPalette()
	if img == nil {
		return def
	}
	b := img.Bounds()
	type lumaCol struct {
		luma float64
		c    color.NRGBA
	}
	var samples []lumaCol
	step := 1
	if b.Dx()*b.Dy() > 80000 {
		step = 2
	}
	for y := b.Min.Y; y < b.Max.Y; y += step {
		for x := b.Min.X; x < b.Max.X; x += step {
			c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			if c.A < 200 {
				continue
			}
			l := 0.299*float64(c.R) + 0.587*float64(c.G) + 0.114*float64(c.B)
			samples = append(samples, lumaCol{l, c})
		}
	}
	if len(samples) < 20 {
		return def
	}
	sort.Slice(samples, func(i, j int) bool { return samples[i].luma < samples[j].luma })
	pick := func(q float64) color.NRGBA {
		idx := int(float64(len(samples)-1) * q)
		return samples[idx].c
	}
	line := pick(0.025)
	shad := pick(0.18)
	base := pick(0.58)
	hi := lerpCol(pick(0.90), color.NRGBA{255, 248, 242, 255}, 0.35)
	deep := lerpCol(shad, line, 0.32)
	blush := lerpCol(base, color.NRGBA{246, 172, 168, 255}, 0.36)
	return Palette{
		Base:       base,
		Shadow:     shad,
		DeepShadow: deep,
		Highlight:  hi,
		Line:       line,
		Blush:      blush,
	}
}

// Canonical fixed anthropometric bone lengths (scaled uniformly by handScale).
// Guarantee: Pinky (0.69) < Index (0.83) < Ring (0.86) < Middle (0.92).
var (
	lenThumb  = [3]float64{0.34, 0.26, 0.18} // total 0.78 (CMC->MCP->IP->Tip)
	lenIndex  = [3]float64{0.41, 0.24, 0.18} // total 0.83
	lenMiddle = [3]float64{0.46, 0.27, 0.19} // total 0.92
	lenRing   = [3]float64{0.43, 0.25, 0.18} // total 0.86
	lenPinky  = [3]float64{0.34, 0.20, 0.15} // total 0.69
)

type fingerSpecFK struct {
	BasePos    Vec3
	BaseDir    Vec3
	AbductAxis Vec3
	FlexAxis   Vec3
	Lengths    [3]float64
	BaseRadius float64
	TipRadius  float64
	AbductDeg  float64
	FlexMCPDeg float64
	FlexPIPDeg float64
	FlexDIPDeg float64
	Part       uint8
}

// solveFingerFK constructs a 3-phalanx finger chain using strict fixed bone lengths
// and Rodrigues axis-angle rotations so stretched rubber-noodle fingers are impossible.
func solveFingerFK(spec fingerSpecFK, scale float64) []capsule {
	abAxis := spec.AbductAxis
	if abAxis.Len() < 1e-6 {
		abAxis = V3(0, 0, 1)
	}
	dir := rotAroundAxis(spec.BaseDir.Norm(), abAxis, deg(spec.AbductDeg)).Norm()
	flexAxis := rotAroundAxis(spec.FlexAxis.Norm(), abAxis, deg(spec.AbductDeg)).Norm()

	angles := [3]float64{spec.FlexMCPDeg, spec.FlexPIPDeg, spec.FlexDIPDeg}
	pts := make([]Vec3, 4)
	pts[0] = spec.BasePos
	for i := 0; i < 3; i++ {
		dir = rotAroundAxis(dir, flexAxis, deg(angles[i])).Norm()
		pts[i+1] = pts[i].Add(dir.Mul(spec.Lengths[i] * scale))
	}

	r0 := spec.BaseRadius * scale
	r3 := spec.TipRadius * scale
	r1 := r0*0.68 + r3*0.32
	r2 := r0*0.35 + r3*0.65
	radii := [4]float64{r0, r1, r2, r3}
	return buildFingerChain(pts, radii[:], spec.Part)
}

// BoneLength returns the total Euclidean bone length along a capsule finger chain.
func BoneLength(segs []capsule) float64 {
	sum := 0.0
	for _, s := range segs {
		sum += s.b.Sub(s.a).Len()
	}
	return sum
}

type capsule struct {
	a, b   Vec3
	ra, rb float64
	part   uint8
}

type ellipsoid struct {
	center Vec3
	radii  Vec3
	part   uint8
}

type propCylinder struct {
	a, b   Vec3
	radius float64
}

type handPrimitiveSet struct {
	side      gripkit.Side
	palmCaps  []capsule
	palmBlobs []ellipsoid
	fingers   [5][]capsule // thumb, index, middle, ring, pinky
	partIDs   [5]uint8
	minB      Vec3
	maxB      Vec3
}

type scene3D struct {
	preset    PosePreset
	hands     []*handPrimitiveSet
	propCyls  []propCylinder
	propBlobs []ellipsoid
	minB      Vec3
	maxB      Vec3
}

func sdRoundCone(p, a, b Vec3, r1, r2 float64) float64 {
	ba := b.Sub(a)
	l2 := ba.Dot(ba)
	if l2 < 1e-12 {
		return p.Sub(a).Len() - math.Max(r1, r2)
	}
	rr := r1 - r2
	a2 := l2 - rr*rr
	if a2 < 1e-8 {
		pa := p.Sub(a)
		h := clamp(pa.Dot(ba)/l2, 0, 1)
		return pa.Sub(ba.Mul(h)).Len() - (r1*(1-h) + r2*h)
	}
	il2 := 1.0 / l2
	pa := p.Sub(a)
	y := pa.Dot(ba)
	z := y - l2
	x2 := pa.Mul(l2).Sub(ba.Mul(y))
	x2Len := x2.Dot(x2)
	y2 := y * y * l2
	z2 := z * z * l2

	k := sign(rr) * rr * rr * x2Len
	if sign(z)*a2*z2 > k {
		return math.Sqrt(x2Len+z2)*il2 - r2
	}
	if sign(y)*a2*y2 < k {
		return math.Sqrt(x2Len+y2)*il2 - r1
	}
	return (math.Sqrt(x2Len*a2*il2)+y*rr)*il2 - r1
}

func sdCapsule(p, a, b Vec3, r float64) float64 {
	pa := p.Sub(a)
	ba := b.Sub(a)
	denom := ba.Dot(ba)
	if denom < 1e-12 {
		return pa.Len() - r
	}
	h := clamp(pa.Dot(ba)/denom, 0, 1)
	return pa.Sub(ba.Mul(h)).Len() - r
}

func sdEllipsoid(p, c, r Vec3) float64 {
	q := p.Sub(c)
	k0 := V3(q.X/r.X, q.Y/r.Y, q.Z/r.Z).Len()
	if k0 < 1e-9 {
		return -math.Min(r.X, math.Min(r.Y, r.Z))
	}
	k1 := V3(q.X/(r.X*r.X), q.Y/(r.Y*r.Y), q.Z/(r.Z*r.Z)).Len()
	return k0 * (k0 - 1.0) / k1
}

func smin(a, b, k float64) float64 {
	if k <= 0 {
		return math.Min(a, b)
	}
	h := clamp(0.5+0.5*(b-a)/k, 0.0, 1.0)
	return b*(1-h) + a*h - k*h*(1-h)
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

func sign(v float64) float64 {
	if v < 0 {
		return -1
	}
	if v > 0 {
		return 1
	}
	return 0
}

func expandBounds(minB, maxB *Vec3, p Vec3, r float64) {
	if p.X-r < minB.X {
		minB.X = p.X - r
	}
	if p.Y-r < minB.Y {
		minB.Y = p.Y - r
	}
	if p.Z-r < minB.Z {
		minB.Z = p.Z - r
	}
	if p.X+r > maxB.X {
		maxB.X = p.X + r
	}
	if p.Y+r > maxB.Y {
		maxB.Y = p.Y + r
	}
	if p.Z+r > maxB.Z {
		maxB.Z = p.Z + r
	}
}

func buildFingerChain(pts []Vec3, radii []float64, part uint8) []capsule {
	var segs []capsule
	for i := 0; i+1 < len(pts); i++ {
		segs = append(segs, capsule{
			a:    pts[i],
			b:    pts[i+1],
			ra:   radii[i],
			rb:   radii[i+1],
			part: part,
		})
	}
	return segs
}

func mirrorHandX(h *handPrimitiveSet) *handPrimitiveSet {
	m := &handPrimitiveSet{
		side:    gripkit.SideLeft,
		partIDs: h.partIDs,
	}
	if h.side == gripkit.SideLeft {
		m.side = gripkit.SideRight
	}
	mx := func(v Vec3) Vec3 { return V3(-v.X, v.Y, v.Z) }
	for _, c := range h.palmCaps {
		m.palmCaps = append(m.palmCaps, capsule{a: mx(c.a), b: mx(c.b), ra: c.ra, rb: c.rb, part: c.part})
	}
	for _, e := range h.palmBlobs {
		m.palmBlobs = append(m.palmBlobs, ellipsoid{center: mx(e.center), radii: e.radii, part: e.part})
	}
	for i := 0; i < 5; i++ {
		for _, c := range h.fingers[i] {
			m.fingers[i] = append(m.fingers[i], capsule{a: mx(c.a), b: mx(c.b), ra: c.ra, rb: c.rb, part: c.part})
		}
	}
	finalizeHandBounds(m)
	return m
}

func transformHand(h *handPrimitiveSet, rot func(Vec3) Vec3, offset Vec3) *handPrimitiveSet {
	out := &handPrimitiveSet{
		side:    h.side,
		partIDs: h.partIDs,
	}
	tf := func(v Vec3) Vec3 { return rot(v).Add(offset) }
	for _, c := range h.palmCaps {
		out.palmCaps = append(out.palmCaps, capsule{a: tf(c.a), b: tf(c.b), ra: c.ra, rb: c.rb, part: c.part})
	}
	for _, e := range h.palmBlobs {
		out.palmBlobs = append(out.palmBlobs, ellipsoid{center: tf(e.center), radii: e.radii, part: e.part})
	}
	for i := 0; i < 5; i++ {
		for _, c := range h.fingers[i] {
			out.fingers[i] = append(out.fingers[i], capsule{a: tf(c.a), b: tf(c.b), ra: c.ra, rb: c.rb, part: c.part})
		}
	}
	finalizeHandBounds(out)
	return out
}

func finalizeHandBounds(h *handPrimitiveSet) {
	h.minB = V3(1e9, 1e9, 1e9)
	h.maxB = V3(-1e9, -1e9, -1e9)
	for _, c := range h.palmCaps {
		expandBounds(&h.minB, &h.maxB, c.a, c.ra+0.20)
		expandBounds(&h.minB, &h.maxB, c.b, c.rb+0.20)
	}
	for _, e := range h.palmBlobs {
		r := math.Max(e.radii.X, math.Max(e.radii.Y, e.radii.Z))
		expandBounds(&h.minB, &h.maxB, e.center, r+0.20)
	}
	for i := 0; i < 5; i++ {
		for _, c := range h.fingers[i] {
			expandBounds(&h.minB, &h.maxB, c.a, c.ra+0.12)
			expandBounds(&h.minB, &h.maxB, c.b, c.rb+0.12)
		}
	}
}

// buildRightMicHoldFK builds a RIGHT hand holding a microphone IN FRONT of the body:
//   - Forearm enters from screen-left (-X), wrist & palm sit BEHIND the shaft (+Z).
//   - ALL FOUR FINGERS (Index, Middle, Ring, Pinky) wrap cleanly across the FRONT (-Z)
//     via strict fixed-bone FK with true 3D foreshortening.
//   - THUMB wraps strictly BEHIND the shaft (+Z > propR) on the inner body side,
//     never obscuring the 4 front fingers!
func buildRightMicHoldFK(propR float64) *handPrimitiveSet {
	const s = 1.00
	h := &handPrimitiveSet{
		side:    gripkit.SideRight,
		partIDs: [5]uint8{partThumb, partIndex, partMiddle, partRing, partPinky},
	}

	wrist := V3(-0.76, 0.22, 0.28)
	forearmEnd := wrist.Add(V3(-1.62, 0.28, 0.14))

	h.palmCaps = []capsule{
		{a: forearmEnd, b: wrist, ra: 0.25, rb: 0.21, part: partPalm},
		{a: wrist, b: V3(-0.08, 0.06, propR+0.20), ra: 0.22, rb: 0.28, part: partPalm},
		// Knuckle ridge hugging right side (+X) of shaft behind center.
		{a: V3(propR+0.11, -0.38, 0.16), b: V3(propR+0.09, 0.38, 0.16), ra: 0.17, rb: 0.16, part: partPalm},
		// Thenar pad supporting thumb behind shaft.
		{a: V3(-0.36, 0.22, 0.22), b: V3(-0.32, -0.06, 0.24), ra: 0.19, rb: 0.17, part: partPalm},
		{a: V3(-0.42, 0.40, 0.24), b: V3(0.06, 0.44, 0.18), ra: 0.18, rb: 0.16, part: partPalm},
	}
	h.palmBlobs = []ellipsoid{
		{center: V3(-0.06, 0.02, propR+0.22), radii: V3(0.42, 0.50, 0.20), part: partPalm},
	}

	// Thumb stays strictly BEHIND shaft (+Z > propR = 0.22) on the inner/body side.
	h.fingers[0] = solveFingerFK(fingerSpecFK{
		BasePos:    V3(-0.32, 0.06, propR+0.18),
		BaseDir:    V3(0.28, -0.45, 0.85),
		AbductAxis: V3(0, 0, 1),
		FlexAxis:   V3(0, 1, 0),
		Lengths:    lenThumb,
		BaseRadius: 0.155,
		TipRadius:  0.112,
		FlexMCPDeg: 14, FlexPIPDeg: 22, FlexDIPDeg: 16,
		Part: partThumb,
	}, s)

	// Four fingers wrap ALL the way across the FRONT (-Z < -propR) of the mic shaft!
	h.fingers[1] = solveFingerFK(fingerSpecFK{
		BasePos:    V3(propR+0.04, -0.35, -0.02),
		BaseDir:    V3(-0.74, 0.02, -0.67),
		AbductAxis: V3(0, 0, 1),
		FlexAxis:   V3(0, -1, 0),
		Lengths:    lenIndex,
		BaseRadius: 0.136, TipRadius: 0.104,
		FlexMCPDeg: 18, FlexPIPDeg: 36, FlexDIPDeg: 28,
		Part: partIndex,
	}, s)
	h.fingers[2] = solveFingerFK(fingerSpecFK{
		BasePos:    V3(propR+0.05, -0.11, -0.02),
		BaseDir:    V3(-0.74, 0.01, -0.67),
		AbductAxis: V3(0, 0, 1),
		FlexAxis:   V3(0, -1, 0),
		Lengths:    lenMiddle,
		BaseRadius: 0.142, TipRadius: 0.108,
		FlexMCPDeg: 16, FlexPIPDeg: 34, FlexDIPDeg: 28,
		Part: partMiddle,
	}, s)
	h.fingers[3] = solveFingerFK(fingerSpecFK{
		BasePos:    V3(propR+0.04, 0.13, -0.02),
		BaseDir:    V3(-0.74, -0.01, -0.67),
		AbductAxis: V3(0, 0, 1),
		FlexAxis:   V3(0, -1, 0),
		Lengths:    lenRing,
		BaseRadius: 0.134, TipRadius: 0.102,
		FlexMCPDeg: 18, FlexPIPDeg: 36, FlexDIPDeg: 26,
		Part: partRing,
	}, s)
	h.fingers[4] = solveFingerFK(fingerSpecFK{
		BasePos:    V3(propR+0.02, 0.35, -0.02),
		BaseDir:    V3(-0.76, -0.02, -0.65),
		AbductAxis: V3(0, 0, 1),
		FlexAxis:   V3(0, -1, 0),
		Lengths:    lenPinky,
		BaseRadius: 0.118, TipRadius: 0.090,
		FlexMCPDeg: 20, FlexPIPDeg: 34, FlexDIPDeg: 24,
		Part: partPinky,
	}, s)

	finalizeHandBounds(h)
	return h
}

// buildLeftSwordHoldFK builds a LEFT hand holding a sword OUTSIDE the body (viewer's right):
//   - Forearm enters from screen-right (+X); palm cups the outer-right / back side of hilt.
//   - THUMB crosses prominently across the FRONT (-Z) of the hilt below the crossguard!
//   - ALL FOUR FINGERS curl from +X around the BACK (+Z) of the hilt, with their rounded
//     fingertips peeking cleanly around the opposite (-X) edge of the hilt!
func buildLeftSwordHoldFK(propR float64) *handPrimitiveSet {
	const s = 1.00
	h := &handPrimitiveSet{
		side:    gripkit.SideLeft,
		partIDs: [5]uint8{partThumb, partIndex, partMiddle, partRing, partPinky},
	}

	wrist := V3(0.76, 0.24, 0.16)
	forearmEnd := wrist.Add(V3(1.62, -0.40, 0.20))

	h.palmCaps = []capsule{
		{a: forearmEnd, b: wrist, ra: 0.25, rb: 0.21, part: partPalm},
		// Inner palm curving along the right (+X) and slightly back side of the hilt.
		{a: wrist, b: V3(0.32, 0.06, 0.14), ra: 0.22, rb: 0.25, part: partPalm},
		// Knuckle ridge on right-back side of hilt.
		{a: V3(propR+0.12, -0.34, 0.10), b: V3(propR+0.11, 0.36, 0.12), ra: 0.17, rb: 0.16, part: partPalm},
		// Prominent thenar pad leading thumb forward across front of hilt.
		{a: V3(0.46, 0.08, -0.02), b: V3(0.28, -0.14, -0.18), ra: 0.21, rb: 0.17, part: partPalm},
		{a: V3(0.44, 0.38, 0.14), b: V3(0.08, 0.42, 0.18), ra: 0.17, rb: 0.16, part: partPalm},
	}
	h.palmBlobs = []ellipsoid{
		{center: V3(0.28, 0.04, 0.16), radii: V3(0.32, 0.48, 0.22), part: partPalm},
	}

	// THUMB IN FRONT (-Z): stretches cleanly across the full width of the hilt below the crossguard!
	h.fingers[0] = solveFingerFK(fingerSpecFK{
		BasePos:    V3(0.32, -0.08, -0.22),
		BaseDir:    V3(-0.92, -0.18, -0.35),
		AbductAxis: V3(0, 0, 1),
		FlexAxis:   V3(0, 1, 0),
		Lengths:    lenThumb,
		BaseRadius: 0.158,
		TipRadius:  0.114,
		FlexMCPDeg: -6, FlexPIPDeg: -12, FlexDIPDeg: -10,
		Part: partThumb,
	}, s)

	// ALL FOUR FINGERS curl around the BACK (+Z) of the hilt toward the LEFT (-X) edge:
	// cross((0,0,1), (0,-1,0)) = (-1,0,0) -> k=(0,-1,0) curls +Z cleanly into -X!
	// Their rounded fingertips peek cleanly around the left (-X) side of the hilt.
	h.fingers[1] = solveFingerFK(fingerSpecFK{
		BasePos:    V3(propR+0.10, -0.34, 0.10),
		BaseDir:    V3(-0.34, 0.02, 0.94),
		AbductAxis: V3(0, 0, 1),
		FlexAxis:   V3(0, -1, 0),
		Lengths:    lenIndex,
		BaseRadius: 0.136, TipRadius: 0.104,
		FlexMCPDeg: 34, FlexPIPDeg: 52, FlexDIPDeg: 36,
		Part: partIndex,
	}, s)
	h.fingers[2] = solveFingerFK(fingerSpecFK{
		BasePos:    V3(propR+0.11, -0.10, 0.10),
		BaseDir:    V3(-0.34, 0.01, 0.94),
		AbductAxis: V3(0, 0, 1),
		FlexAxis:   V3(0, -1, 0),
		Lengths:    lenMiddle,
		BaseRadius: 0.142, TipRadius: 0.108,
		FlexMCPDeg: 32, FlexPIPDeg: 50, FlexDIPDeg: 36,
		Part: partMiddle,
	}, s)
	h.fingers[3] = solveFingerFK(fingerSpecFK{
		BasePos:    V3(propR+0.10, 0.14, 0.10),
		BaseDir:    V3(-0.34, -0.01, 0.94),
		AbductAxis: V3(0, 0, 1),
		FlexAxis:   V3(0, -1, 0),
		Lengths:    lenRing,
		BaseRadius: 0.134, TipRadius: 0.102,
		FlexMCPDeg: 34, FlexPIPDeg: 52, FlexDIPDeg: 34,
		Part: partRing,
	}, s)
	h.fingers[4] = solveFingerFK(fingerSpecFK{
		BasePos:    V3(propR+0.08, 0.36, 0.10),
		BaseDir:    V3(-0.36, -0.02, 0.93),
		AbductAxis: V3(0, 0, 1),
		FlexAxis:   V3(0, -1, 0),
		Lengths:    lenPinky,
		BaseRadius: 0.118, TipRadius: 0.090,
		FlexMCPDeg: 36, FlexPIPDeg: 50, FlexDIPDeg: 32,
		Part: partPinky,
	}, s)

	finalizeHandBounds(h)
	return h
}

// buildRightGamepadGripFK constructs an anatomically scaled RIGHT hand gripping
// the screen-left angled pink handle of a gamepad viewed from behind (screen_facing_user).
// Strict fixed-bone FK guarantees:
//   - Index (0.83) < Middle (0.92) — NO stretched rubber-noodle arch!
//   - Exact 4 visible front digits (Index on outer peach L1 bumper; Middle/Ring/Pinky
//     wrapping the angled pink handle pad without entering the white center shell).
//   - 1 thumb strictly tucked BEHIND the controller (+Z > 0.35).
func buildRightGamepadGripFK() *handPrimitiveSet {
	const s = 1.05
	h := &handPrimitiveSet{
		side:    gripkit.SideRight,
		partIDs: [5]uint8{partThumb, partIndex, partMiddle, partRing, partPinky},
	}

	// Hand local origin sits near the upper-mid outer edge of the left pink grip handle.
	// Wrist enters naturally from outer-left & slightly below/mid.
	wrist := V3(-0.60, 0.18, 0.24)
	forearmEnd := wrist.Add(V3(-1.45, 0.56, 0.22))

	h.palmCaps = []capsule{
		{a: forearmEnd, b: wrist, ra: 0.25, rb: 0.20, part: partPalm},
		{a: wrist, b: V3(-0.34, 0.36, 0.22), ra: 0.21, rb: 0.20, part: partPalm},
		// Palm flat behind handle (+Z).
		{a: V3(-0.34, -0.22, 0.34), b: V3(0.20, 0.38, 0.42), ra: 0.22, rb: 0.22, part: partPalm},
		// Outer knuckle ridge along the pink handle slope from index MCP down to pinky MCP.
		{a: V3(-0.36, -0.44, 0.08), b: V3(-0.46, 0.44, 0.10), ra: 0.17, rb: 0.15, part: partPalm},
	}
	h.palmBlobs = []ellipsoid{
		{center: V3(-0.24, 0.12, 0.34), radii: V3(0.38, 0.50, 0.20), part: partPalm},
	}

	// THUMB strictly behind the gamepad (+Z > 0.34), resting on invisible front stick face.
	h.fingers[0] = solveFingerFK(fingerSpecFK{
		BasePos:    V3(0.02, -0.10, 0.44),
		BaseDir:    V3(0.92, -0.28, 0.28),
		AbductAxis: V3(0, 0, 1),
		FlexAxis:   V3(0, 1, 0),
		Lengths:    lenThumb,
		BaseRadius: 0.155, TipRadius: 0.112,
		FlexMCPDeg: 10, FlexPIPDeg: 14, FlexDIPDeg: 8,
		Part: partThumb,
	}, s)

	// INDEX (strict fixed length 0.83 < Middle 0.92!):
	// Connects cleanly at upper-outer corner of grip and rests compactly on outer peach L1 bumper.
	h.fingers[1] = solveFingerFK(fingerSpecFK{
		BasePos:    V3(-0.34, -0.40, -0.04),
		BaseDir:    V3(0.50, -0.76, -0.42),
		AbductAxis: V3(0, 0, 1),
		FlexAxis:   V3(0, -1, 0),
		Lengths:    lenIndex,
		BaseRadius: 0.136, TipRadius: 0.102,
		FlexMCPDeg: 18, FlexPIPDeg: 28, FlexDIPDeg: 22,
		Part: partIndex,
	}, s)

	// MIDDLE, RING, PINKY wrap cleanly from outer-left edge across the pink handle back.
	h.fingers[2] = solveFingerFK(fingerSpecFK{
		BasePos:    V3(-0.42, -0.08, 0.04),
		BaseDir:    V3(0.26, 0.02, -0.96),
		AbductAxis: V3(0, 0, 1),
		FlexAxis:   V3(0, 1, 0),
		Lengths:    lenMiddle,
		BaseRadius: 0.138, TipRadius: 0.104,
		FlexMCPDeg: 38, FlexPIPDeg: 44, FlexDIPDeg: 24,
		Part: partMiddle,
	}, s)
	h.fingers[3] = solveFingerFK(fingerSpecFK{
		BasePos:    V3(-0.44, 0.18, 0.05),
		BaseDir:    V3(0.24, 0.02, -0.97),
		AbductAxis: V3(0, 0, 1),
		FlexAxis:   V3(0, 1, 0),
		Lengths:    lenRing,
		BaseRadius: 0.130, TipRadius: 0.098,
		FlexMCPDeg: 40, FlexPIPDeg: 46, FlexDIPDeg: 24,
		Part: partRing,
	}, s)
	h.fingers[4] = solveFingerFK(fingerSpecFK{
		BasePos:    V3(-0.46, 0.42, 0.06),
		BaseDir:    V3(0.22, 0.02, -0.97),
		AbductAxis: V3(0, 0, 1),
		FlexAxis:   V3(0, 1, 0),
		Lengths:    lenPinky,
		BaseRadius: 0.116, TipRadius: 0.088,
		FlexMCPDeg: 42, FlexPIPDeg: 44, FlexDIPDeg: 22,
		Part: partPinky,
	}, s)

	finalizeHandBounds(h)
	return h
}

// buildScene builds the aligned 3D hand(s) + 3D prop proxy for the requested preset.
func buildScene(preset PosePreset, side gripkit.Side) *scene3D {
	sc := &scene3D{
		preset: preset,
		minB:   V3(1e9, 1e9, 1e9),
		maxB:   V3(-1e9, -1e9, -1e9),
	}

	switch preset {
	case PoseGamepadPlay:
		// Gamepad spans X in [-2.44, 2.44], Y in [-1.36, 1.42].
		// White sakura shell ~ X in [-1.35, 1.35]; pink angled grips ~ X in [-2.35,-1.25] & [1.25,2.35];
		// peach L1/R1 triggers ~ X in [-1.85,-0.82], Y in [-1.38,-0.92] (mirrored).
		sc.propBlobs = []ellipsoid{
			{center: V3(0, -0.16, 0.04), radii: V3(1.56, 0.88, 0.30), part: partProp},
		}
		sc.propCyls = []propCylinder{
			{a: V3(-1.42, -0.32, 0.02), b: V3(-1.96, 1.02, 0.02), radius: 0.42},
			{a: V3(1.42, -0.32, 0.02), b: V3(1.96, 1.02, 0.02), radius: 0.42},
			// Shoulder L1/R1 proxy
			{a: V3(-1.66, -1.04, 0.02), b: V3(-0.98, -1.08, 0.02), radius: 0.22},
			{a: V3(1.66, -1.04, 0.02), b: V3(0.98, -1.08, 0.02), radius: 0.22},
		}
		rLocal := buildRightGamepadGripFK()
		// Hug tightly onto the pink angled handles & peach L1/R1 triggers.
		rHand := transformHand(rLocal, func(v Vec3) Vec3 { return v.RotZ(deg(14)) }, V3(-1.54, -0.18, 0.0))
		lLocal := mirrorHandX(rLocal)
		lHand := transformHand(lLocal, func(v Vec3) Vec3 { return v.RotZ(deg(-14)) }, V3(1.54, -0.18, 0.0))
		if side == gripkit.SideRight {
			sc.hands = append(sc.hands, rHand)
		} else if side == gripkit.SideLeft {
			sc.hands = append(sc.hands, lHand)
		} else {
			sc.hands = append(sc.hands, rHand, lHand)
		}

	case PoseMicHold:
		// Diagonal mic shaft matching prop_mic_only.png (head bottom-left, tail top-right at ~42°).
		propR := 0.22
		tilt := deg(42)
		dir := V3(math.Sin(tilt), -math.Cos(tilt), 0)
		sc.propCyls = []propCylinder{
			{a: dir.Mul(-2.5), b: dir.Mul(2.6), radius: propR},
		}
		rLocal := buildRightMicHoldFK(propR)
		rHand := transformHand(rLocal, func(v Vec3) Vec3 { return v.RotZ(tilt) }, V3(0, 0, 0))
		if side == gripkit.SideLeft {
			lLocal := mirrorHandX(rLocal)
			sc.hands = append(sc.hands, transformHand(lLocal, func(v Vec3) Vec3 { return v.RotZ(tilt) }, V3(0, 0, 0)))
		} else {
			sc.hands = append(sc.hands, rHand)
		}

	case PoseSwordHold:
		// Sword hilt tilted ~-28° (blade up-left, pommel down-right) matching prop_sword_only.png.
		propR := 0.21
		tilt := deg(-28)
		dir := V3(math.Sin(tilt), -math.Cos(tilt), 0)
		sc.propCyls = []propCylinder{
			{a: dir.Mul(-2.4), b: dir.Mul(2.4), radius: propR},
		}
		lLocal := buildLeftSwordHoldFK(propR)
		lHand := transformHand(lLocal, func(v Vec3) Vec3 { return v.RotZ(tilt) }, V3(0, 0, 0))
		if side == gripkit.SideRight {
			rLocal := mirrorHandX(lLocal)
			sc.hands = append(sc.hands, transformHand(rLocal, func(v Vec3) Vec3 { return v.RotZ(tilt) }, V3(0, 0, 0)))
		} else {
			sc.hands = append(sc.hands, lHand)
		}
	}

	for _, h := range sc.hands {
		expandBounds(&sc.minB, &sc.maxB, h.minB, 0)
		expandBounds(&sc.minB, &sc.maxB, h.maxB, 0)
	}
	return sc
}

func evalHandSDF(p Vec3, h *handPrimitiveSet) (float64, uint8) {
	dx := math.Max(0, math.Max(h.minB.X-p.X, p.X-h.maxB.X))
	dy := math.Max(0, math.Max(h.minB.Y-p.Y, p.Y-h.maxB.Y))
	dz := math.Max(0, math.Max(h.minB.Z-p.Z, p.Z-h.maxB.Z))
	if dx > 0 || dy > 0 || dz > 0 {
		return math.Sqrt(dx*dx+dy*dy+dz*dz) + 0.02, partNone
	}

	dPalm := 1e9
	for _, c := range h.palmCaps {
		d := sdRoundCone(p, c.a, c.b, c.ra, c.rb)
		dPalm = smin(dPalm, d, 0.14)
	}
	for _, e := range h.palmBlobs {
		d := sdEllipsoid(p, e.center, e.radii)
		dPalm = smin(dPalm, d, 0.16)
	}

	bestD := dPalm
	bestPart := partPalm

	for fi := 0; fi < 5; fi++ {
		dF := 1e9
		for _, c := range h.fingers[fi] {
			d := sdRoundCone(p, c.a, c.b, c.ra, c.rb)
			dF = smin(dF, d, 0.065)
		}
		if dF < bestD {
			bestD = dF
			bestPart = h.partIDs[fi]
		}
	}
	return bestD, bestPart
}

func (s *scene3D) evalHands(p Vec3) (float64, uint8) {
	bestD := 1e9
	bestPart := partNone
	for _, h := range s.hands {
		d, part := evalHandSDF(p, h)
		if d < bestD {
			bestD = d
			bestPart = part
		}
	}
	return bestD, bestPart
}

// evalHandBackSDF evaluates ONLY the palm/wrist plus behind-prop fingers for each pose:
//   - gamepad_play: palm + thumb (occluded behind controller)
//   - mic_hold:     palm + thumb (occluded behind mic shaft)
//   - sword_hold:   palm + all 4 fingers (wrapping behind sword hilt!)
func evalHandBackSDF(p Vec3, h *handPrimitiveSet, preset PosePreset) (float64, uint8) {
	dx := math.Max(0, math.Max(h.minB.X-p.X, p.X-h.maxB.X))
	dy := math.Max(0, math.Max(h.minB.Y-p.Y, p.Y-h.maxB.Y))
	dz := math.Max(0, math.Max(h.minB.Z-p.Z, p.Z-h.maxB.Z))
	if dx > 0 || dy > 0 || dz > 0 {
		return math.Sqrt(dx*dx+dy*dy+dz*dz) + 0.02, partNone
	}
	dPalm := 1e9
	for _, c := range h.palmCaps {
		d := sdRoundCone(p, c.a, c.b, c.ra, c.rb)
		dPalm = smin(dPalm, d, 0.16)
	}
	for _, e := range h.palmBlobs {
		d := sdEllipsoid(p, e.center, e.radii)
		dPalm = smin(dPalm, d, 0.18)
	}
	bestD := dPalm
	bestPart := partPalm

	backIndices := []int{0} // thumb behind for gamepad_play and mic_hold
	if preset == PoseSwordHold {
		backIndices = []int{1, 2, 3, 4} // 4 fingers wrap behind for sword_hold
	}
	for _, fi := range backIndices {
		dF := 1e9
		for _, c := range h.fingers[fi] {
			d := sdRoundCone(p, c.a, c.b, c.ra, c.rb)
			dF = smin(dF, d, 0.065)
		}
		if dF < bestD {
			bestD = dF
			bestPart = h.partIDs[fi]
		}
	}
	return bestD, bestPart
}

func (s *scene3D) evalHandsBack(p Vec3) (float64, uint8) {
	bestD := 1e9
	bestPart := partNone
	for _, h := range s.hands {
		d, part := evalHandBackSDF(p, h, s.preset)
		if d < bestD {
			bestD = d
			bestPart = part
		}
	}
	return bestD, bestPart
}

func (s *scene3D) evalProp(p Vec3) float64 {
	bestD := 1e9
	for _, c := range s.propCyls {
		if d := sdCapsule(p, c.a, c.b, c.radius); d < bestD {
			bestD = d
		}
	}
	for _, e := range s.propBlobs {
		if d := sdEllipsoid(p, e.center, e.radii); d < bestD {
			bestD = d
		}
	}
	return bestD
}

func (s *scene3D) normalAt(p Vec3) Vec3 {
	const eps = 0.004
	d1, _ := s.evalHands(V3(p.X+eps, p.Y, p.Z))
	d2, _ := s.evalHands(V3(p.X-eps, p.Y, p.Z))
	d3, _ := s.evalHands(V3(p.X, p.Y+eps, p.Z))
	d4, _ := s.evalHands(V3(p.X, p.Y-eps, p.Z))
	d5, _ := s.evalHands(V3(p.X, p.Y, p.Z+eps))
	d6, _ := s.evalHands(V3(p.X, p.Y, p.Z-eps))
	return V3(d1-d2, d3-d4, d5-d6).Norm()
}

func (s *scene3D) aoAt(p, n Vec3) float64 {
	occ := 0.0
	sca := 1.0
	for i := 1; i <= 4; i++ {
		h := 0.04 * float64(i)
		d, _ := s.evalHands(p.Add(n.Mul(h)))
		occ += (h - d) * sca
		sca *= 0.65
	}
	return clamp(1.0-1.6*occ, 0.25, 1.0)
}
