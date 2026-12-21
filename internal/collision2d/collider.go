// Package collision2d provides a pure-Go 2D capsule/circle collision field,
// XPBD hair/ribbon chain solver with Coulomb friction, and static pendulum
// collision auditing for anti-clipping character rigs.
package collision2d

import (
	"math"
	"slices"
	"strings"
)

// ColliderKind identifies the geometric primitive of a 2D collider.
type ColliderKind string

const (
	ColliderCapsule ColliderKind = "capsule"
	ColliderCircle  ColliderKind = "circle"
)

// Collider represents a 2D capsule or circle solid used for anti-clipping projection.
type Collider struct {
	ID       string       `json:"id"`
	Kind     ColliderKind `json:"kind"`
	Role     string       `json:"role"` // "head", "neck", "shoulder_L", "shoulder_R", "torso", "arm_L", "arm_R"
	A        [2]float64   `json:"a"`
	B        [2]float64   `json:"b"`
	Radius   float64      `json:"radius"`
	Margin   float64      `json:"margin,omitempty"`
	BoneName string       `json:"bone_name,omitempty"`
}

// EffectiveRadius returns the total collision radius including margin (clamped >= 0).
func (c Collider) EffectiveRadius() float64 {
	r := c.Radius + c.Margin
	if r < 0 || math.IsNaN(r) {
		return 0
	}
	return r
}

// SignedDistance computes the exact 2D signed distance from pt to the collider surface.
//
// dist is negative inside the collider, zero on the surface, and positive outside.
// normal is the outward unit normal from the surface (using a deterministic unit
// perpendicular fallback when pt lies directly on the segment centerline or circle center).
// closest is the closest point on the collider surface (segPt + normal*effectiveRadius).
func (c Collider) SignedDistance(pt [2]float64) (dist float64, normal [2]float64, closest [2]float64) {
	r := c.EffectiveRadius()

	// Circle collider (or capsule with degenerate zero-length segment).
	if c.Kind == ColliderCircle {
		return circleSDF(c.A, r, pt)
	}

	abx := c.B[0] - c.A[0]
	aby := c.B[1] - c.A[1]
	segLenSq := abx*abx + aby*aby
	if segLenSq <= 1e-18 {
		return circleSDF(c.A, r, pt)
	}

	apx := pt[0] - c.A[0]
	apy := pt[1] - c.A[1]
	t := (apx*abx + apy*aby) / segLenSq
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}

	segPt := [2]float64{
		c.A[0] + t*abx,
		c.A[1] + t*aby,
	}
	dx := pt[0] - segPt[0]
	dy := pt[1] - segPt[1]
	d := math.Hypot(dx, dy)

	if d >= 1e-12 {
		normal = [2]float64{dx / d, dy / d}
	} else {
		// Deterministic unit perpendicular fallback when pt lies on the centerline.
		// Prefer upward (-Y in screen coords) so horizontal shoulder capsules push hair up/out;
		// for vertical segments, prefer +X.
		segLen := math.Sqrt(segLenSq)
		nx := -aby / segLen
		ny := abx / segLen
		if ny > 1e-12 || (math.Abs(ny) <= 1e-12 && nx < 0) {
			nx = -nx
			ny = -ny
		}
		normal = [2]float64{nx, ny}
		d = 0
	}

	dist = d - r
	closest = [2]float64{
		segPt[0] + normal[0]*r,
		segPt[1] + normal[1]*r,
	}
	return dist, normal, closest
}

func circleSDF(center [2]float64, r float64, pt [2]float64) (dist float64, normal [2]float64, closest [2]float64) {
	dx := pt[0] - center[0]
	dy := pt[1] - center[1]
	d := math.Hypot(dx, dy)
	if d >= 1e-12 {
		normal = [2]float64{dx / d, dy / d}
	} else {
		normal = [2]float64{0, -1}
		d = 0
	}
	dist = d - r
	closest = [2]float64{
		center[0] + normal[0]*r,
		center[1] + normal[1]*r,
	}
	return dist, normal, closest
}

// Field holds a collection of 2D colliders representing a character's anti-clipping body volume.
type Field struct {
	Colliders []Collider `json:"colliders"`
}

// ResolvePoint projects pt outside all colliders in the field (expanded by particleRadius)
// using multi-collider iterative projection.
//
// It returns the resolved collision-free position, the ID of the collider with the deepest
// initial penetration (empty if no collision), and that maximum penetration depth in pixels.
func (f *Field) ResolvePoint(pt [2]float64, particleRadius float64) (resolved [2]float64, hitID string, penetration float64) {
	if f == nil || len(f.Colliders) == 0 {
		return pt, "", 0
	}
	pr := particleRadius
	if pr < 0 || math.IsNaN(pr) {
		pr = 0
	}

	// First pass: detect order-independent initial deepest penetration.
	for _, c := range f.Colliders {
		dist, _, _ := c.SignedDistance(pt)
		pen := pr - dist
		if pen > penetration {
			penetration = pen
			hitID = c.ID
		}
	}
	if penetration <= 1e-12 {
		return pt, "", 0
	}

	cur := pt
	const maxIters = 24
	for iter := 0; iter < maxIters; iter++ {
		moved := false
		for _, c := range f.Colliders {
			dist, normal, _ := c.SignedDistance(cur)
			pen := pr - dist
			if pen > 1e-12 {
				cur[0] += normal[0] * pen
				cur[1] += normal[1] * pen
				moved = true
			}
		}
		if !moved {
			break
		}
	}

	return cur, hitID, penetration
}

// MaxPenetration evaluates pt against all colliders in the field without modifying pt.
// It returns the maximum penetration depth (> 0 if colliding) and sorted unique colliding IDs.
func (f *Field) MaxPenetration(pt [2]float64, particleRadius float64) (maxPen float64, hitIDs []string) {
	if f == nil || len(f.Colliders) == 0 {
		return 0, nil
	}
	pr := particleRadius
	if pr < 0 || math.IsNaN(pr) {
		pr = 0
	}
	seen := make(map[string]struct{})
	for _, c := range f.Colliders {
		dist, _, _ := c.SignedDistance(pt)
		pen := pr - dist
		if pen > 1e-9 {
			if pen > maxPen {
				maxPen = pen
			}
			if _, ok := seen[c.ID]; !ok {
				seen[c.ID] = struct{}{}
				hitIDs = append(hitIDs, c.ID)
			}
		}
	}
	slices.Sort(hitIDs)
	return maxPen, hitIDs
}

type bbox struct {
	minX, minY, maxX, maxY float64
	valid                  bool
}

func (b *bbox) include(raw [4]float64) {
	for _, v := range raw {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return
		}
	}
	x0, y0, x1, y1 := raw[0], raw[1], raw[2], raw[3]
	if x0 > x1 {
		x0, x1 = x1, x0
	}
	if y0 > y1 {
		y0, y1 = y1, y0
	}
	if x1-x0 <= 0 || y1-y0 <= 0 {
		return
	}
	if !b.valid {
		*b = bbox{minX: x0, minY: y0, maxX: x1, maxY: y1, valid: true}
		return
	}
	b.minX = math.Min(b.minX, x0)
	b.minY = math.Min(b.minY, y0)
	b.maxX = math.Max(b.maxX, x1)
	b.maxY = math.Max(b.maxY, y1)
}

func (b bbox) width() float64  { return b.maxX - b.minX }
func (b bbox) height() float64 { return b.maxY - b.minY }
func (b bbox) cx() float64     { return 0.5 * (b.minX + b.maxX) }
func (b bbox) cy() float64     { return 0.5 * (b.minY + b.maxY) }

// AutoBodyColliders synthesizes head circle, neck capsule, left/right shoulder capsules,
// torso capsule (and optional arm capsules) from character part bounding boxes
// [minX, minY, maxX, maxY] keyed by part ID and semantic role.
func AutoBodyColliders(partBounds map[string][4]float64, partRoles map[string]string) *Field {
	field := &Field{}
	if len(partBounds) == 0 || len(partRoles) == 0 {
		return field
	}

	var headBox, neckBox, torsoBox bbox
	var shoulderLBox, shoulderRBox bbox
	var armLBox, armRBox bbox

	// Iterate deterministically over sorted part IDs.
	partIDs := make([]string, 0, len(partBounds))
	for id := range partBounds {
		partIDs = append(partIDs, id)
	}
	slices.Sort(partIDs)

	for _, id := range partIDs {
		role := normalizeRole(partRoles[id])
		bounds := partBounds[id]
		switch role {
		case "head":
			headBox.include(bounds)
		case "neck":
			neckBox.include(bounds)
		case "torso":
			torsoBox.include(bounds)
		case "shoulder_L":
			shoulderLBox.include(bounds)
		case "shoulder_R":
			shoulderRBox.include(bounds)
		case "arm_L":
			armLBox.include(bounds)
		case "arm_R":
			armRBox.include(bounds)
		}
	}

	// 1. Head circle.
	if headBox.valid {
		r := 0.46 * math.Min(headBox.width(), headBox.height())
		center := [2]float64{headBox.cx(), headBox.cy()}
		field.Colliders = append(field.Colliders, Collider{
			ID:       "head",
			Kind:     ColliderCircle,
			Role:     "head",
			A:        center,
			B:        center,
			Radius:   r,
			BoneName: "head",
		})
	}

	// 2. Neck capsule (from explicit neck box, or synthesized between head and torso).
	if neckBox.valid {
		field.Colliders = append(field.Colliders, verticalCapsuleFromBox("neck", "neck", "neck", neckBox, 0.45))
	} else if headBox.valid && torsoBox.valid {
		cx := 0.5 * (headBox.cx() + torsoBox.cx())
		r := 0.18 * math.Min(headBox.width(), torsoBox.width())
		topY := headBox.maxY - 0.10*headBox.height()
		botY := torsoBox.minY + 0.10*torsoBox.height()
		if topY > botY {
			topY, botY = botY, topY
		}
		field.Colliders = append(field.Colliders, Collider{
			ID:       "neck",
			Kind:     ColliderCapsule,
			Role:     "neck",
			A:        [2]float64{cx, topY},
			B:        [2]float64{cx, botY},
			Radius:   r,
			BoneName: "neck",
		})
	}

	// 3. Left & Right shoulder capsules (explicit boxes or synthesized along top of torso).
	leftSign, rightSign := -1.0, 1.0
	if torsoBox.valid && armLBox.valid && armRBox.valid {
		if armLBox.cx() > torsoBox.cx() && armRBox.cx() < torsoBox.cx() {
			// Anatomical L/R orientation where L is viewer-right (+X).
			leftSign, rightSign = 1.0, -1.0
		}
	}

	if shoulderLBox.valid {
		field.Colliders = append(field.Colliders, shoulderCapsuleFromBox("shoulder_L", "shoulder_L", "shoulder_L", shoulderLBox, leftSign))
	} else if torsoBox.valid {
		field.Colliders = append(field.Colliders, synthesizeShoulder("shoulder_L", "shoulder_L", "shoulder_L", torsoBox, neckBox, armLBox, leftSign))
	}

	if shoulderRBox.valid {
		field.Colliders = append(field.Colliders, shoulderCapsuleFromBox("shoulder_R", "shoulder_R", "shoulder_R", shoulderRBox, rightSign))
	} else if torsoBox.valid {
		field.Colliders = append(field.Colliders, synthesizeShoulder("shoulder_R", "shoulder_R", "shoulder_R", torsoBox, neckBox, armRBox, rightSign))
	}

	// 4. Torso capsule.
	if torsoBox.valid {
		field.Colliders = append(field.Colliders, torsoCapsuleFromBox("torso", "torso", "torso", torsoBox))
	}

	// 5. Optional arm capsules when arm bounds are supplied.
	if armLBox.valid {
		field.Colliders = append(field.Colliders, majorAxisCapsuleFromBox("arm_L", "arm_L", "arm_L", armLBox, 0.38))
	}
	if armRBox.valid {
		field.Colliders = append(field.Colliders, majorAxisCapsuleFromBox("arm_R", "arm_R", "arm_R", armRBox, 0.38))
	}

	return field
}

func normalizeRole(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	switch s {
	case "head", "face":
		return "head"
	case "neck":
		return "neck"
	case "torso", "body", "chest":
		return "torso"
	case "shoulder_l", "shoulderl", "left_shoulder":
		return "shoulder_L"
	case "shoulder_r", "shoulderr", "right_shoulder":
		return "shoulder_R"
	case "arm_l", "arml", "left_arm":
		return "arm_L"
	case "arm_r", "armr", "right_arm":
		return "arm_R"
	default:
		return ""
	}
}

func verticalCapsuleFromBox(id, role, bone string, b bbox, radiusRatio float64) Collider {
	w, h := b.width(), b.height()
	r := math.Min(radiusRatio*w, 0.45*h)
	cx := b.cx()
	ay := b.minY + r
	by := b.maxY - r
	if ay > by {
		mid := b.cy()
		ay, by = mid, mid
	}
	return Collider{
		ID:       id,
		Kind:     ColliderCapsule,
		Role:     role,
		A:        [2]float64{cx, ay},
		B:        [2]float64{cx, by},
		Radius:   r,
		BoneName: bone,
	}
}

func torsoCapsuleFromBox(id, role, bone string, b bbox) Collider {
	w, h := b.width(), b.height()
	if h >= w {
		r := math.Min(0.38*w, 0.45*h)
		cx := b.cx()
		ay := b.minY + r
		by := b.maxY - r
		if ay > by {
			mid := b.cy()
			ay, by = mid, mid
		}
		return Collider{
			ID:       id,
			Kind:     ColliderCapsule,
			Role:     role,
			A:        [2]float64{cx, ay},
			B:        [2]float64{cx, by},
			Radius:   r,
			BoneName: bone,
		}
	}
	r := 0.42 * h
	cy := b.cy()
	ax := b.minX + r
	bx := b.maxX - r
	if ax > bx {
		mid := b.cx()
		ax, bx = mid, mid
	}
	return Collider{
		ID:       id,
		Kind:     ColliderCapsule,
		Role:     role,
		A:        [2]float64{ax, cy},
		B:        [2]float64{bx, cy},
		Radius:   r,
		BoneName: bone,
	}
}

func majorAxisCapsuleFromBox(id, role, bone string, b bbox, radiusRatio float64) Collider {
	w, h := b.width(), b.height()
	if h >= w {
		return verticalCapsuleFromBox(id, role, bone, b, radiusRatio)
	}
	r := math.Min(radiusRatio*h, 0.45*w)
	cy := b.cy()
	ax := b.minX + r
	bx := b.maxX - r
	if ax > bx {
		mid := b.cx()
		ax, bx = mid, mid
	}
	return Collider{
		ID:       id,
		Kind:     ColliderCapsule,
		Role:     role,
		A:        [2]float64{ax, cy},
		B:        [2]float64{bx, cy},
		Radius:   r,
		BoneName: bone,
	}
}

func shoulderCapsuleFromBox(id, role, bone string, b bbox, outwardSign float64) Collider {
	w, h := b.width(), b.height()
	r := 0.40 * math.Min(w, h)
	innerX := b.cx() - outwardSign*math.Max(0, 0.5*w-r)
	outerX := b.cx() + outwardSign*math.Max(0, 0.5*w-r)
	innerY := b.minY + r
	outerY := b.maxY - r
	if innerY > outerY {
		mid := b.cy()
		innerY, outerY = mid, mid
	}
	return Collider{
		ID:       id,
		Kind:     ColliderCapsule,
		Role:     role,
		A:        [2]float64{innerX, innerY},
		B:        [2]float64{outerX, outerY},
		Radius:   r,
		BoneName: bone,
	}
}

func synthesizeShoulder(id, role, bone string, torso, neck, arm bbox, outwardSign float64) Collider {
	tw, th := torso.width(), torso.height()
	r := math.Min(0.14*tw, 0.18*th)

	neckHalfW := 0.16 * tw
	if neck.valid {
		neckHalfW = math.Min(0.45*neck.width(), 0.35*tw)
	}

	cx := torso.cx()
	innerX := cx + outwardSign*neckHalfW
	outerX := cx + outwardSign*(0.5*tw-0.4*r)

	// If an arm box exists on this side, extend the outer shoulder tip toward the upper arm joint.
	if arm.valid && (arm.cx()-cx)*outwardSign > 0 {
		var armShoulderX float64
		if outwardSign < 0 {
			armShoulderX = arm.maxX - 0.35*arm.width()
			if armShoulderX < outerX {
				outerX = 0.5 * (outerX + armShoulderX)
			}
		} else {
			armShoulderX = arm.minX + 0.35*arm.width()
			if armShoulderX > outerX {
				outerX = 0.5 * (outerX + armShoulderX)
			}
		}
	}

	// Slight downward slope from neck base to outer shoulder tip so hair slides naturally outward.
	innerY := torso.minY + 0.6*r
	outerY := torso.minY + 1.4*r
	if outerY > torso.maxY-r {
		outerY = math.Max(innerY, torso.maxY-r)
	}

	return Collider{
		ID:       id,
		Kind:     ColliderCapsule,
		Role:     role,
		A:        [2]float64{innerX, innerY},
		B:        [2]float64{outerX, outerY},
		Radius:   r,
		BoneName: bone,
	}
}
