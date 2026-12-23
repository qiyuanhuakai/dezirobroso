package rigreview

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"os"
	"sort"
	"strings"
)

// ContactPairSpec defines a pair of parts whose seam/overlap is audited.
type ContactPairSpec struct {
	Name  string `json:"name"`
	PartA string `json:"part_a"`
	PartB string `json:"part_b"`
	Kind  string `json:"kind,omitempty"`
	Label string `json:"label,omitempty"`
}

// ContactOptions configures joint contact seam auditing and zoom-strip rendering.
type ContactOptions struct {
	GridSize            int               `json:"grid_size,omitempty"`
	MinOverlapRetention float64           `json:"min_overlap_retention,omitempty"`
	MaxGapPx            float64           `json:"max_gap_px,omitempty"`
	MaxSeamDriftPx      float64           `json:"max_seam_drift_px,omitempty"`
	CustomPairs         []ContactPairSpec `json:"custom_pairs,omitempty"`
}

// DefaultContactOptions returns sensible defaults for joint contact seam auditing.
func DefaultContactOptions() ContactOptions {
	return ContactOptions{
		GridSize:            96,
		MinOverlapRetention: 0.35,
		MaxGapPx:            1.5,
		MaxSeamDriftPx:      16.0,
	}
}

func (o ContactOptions) withDefaults() ContactOptions {
	d := DefaultContactOptions()
	if o.GridSize <= 0 {
		o.GridSize = d.GridSize
	}
	if o.MinOverlapRetention <= 0 {
		o.MinOverlapRetention = d.MinOverlapRetention
	}
	if o.MaxGapPx <= 0 {
		o.MaxGapPx = d.MaxGapPx
	}
	if o.MaxSeamDriftPx <= 0 {
		o.MaxSeamDriftPx = d.MaxSeamDriftPx
	}
	return o
}

// ContactFinding reports a single seam separation, thinning, or drift violation.
type ContactFinding struct {
	Rule            string  `json:"rule"`
	Severity        string  `json:"severity"` // "error" or "warn"
	Pair            string  `json:"pair"`
	PartA           string  `json:"part_a"`
	PartB           string  `json:"part_b"`
	Parameter       string  `json:"parameter"`
	ParamKey        float64 `json:"param_key"`
	RestOverlapArea int     `json:"rest_overlap_area"`
	OverlapArea     int     `json:"overlap_area"`
	OverlapRatio    float64 `json:"overlap_ratio"`
	GapDistancePx   float64 `json:"gap_distance_px"`
	SeamDriftPx     float64 `json:"seam_drift_px"`
	Detail          string  `json:"detail"`
}

// ContactPairResult stores rest and worst-case evaluated metrics for a pair so
// RenderContactZoomStrip can visualize the seam directly.
type ContactPairResult struct {
	Pair            string  `json:"pair"`
	Kind            string  `json:"kind,omitempty"`
	Label           string  `json:"label,omitempty"`
	PartA           string  `json:"part_a"`
	PartB           string  `json:"part_b"`
	PartAID         uint32  `json:"part_a_id"`
	PartBID         uint32  `json:"part_b_id"`
	WorstParameter  string  `json:"worst_parameter,omitempty"`
	WorstKeyIdx     int     `json:"worst_key_idx"`
	WorstParamKey   float64 `json:"worst_param_key"`
	RestOverlapArea int     `json:"rest_overlap_area"`
	OverlapArea     int     `json:"overlap_area"`
	OverlapRatio    float64 `json:"overlap_ratio"`
	GapDistancePx   float64 `json:"gap_distance_px"`
	SeamDriftPx     float64 `json:"seam_drift_px"`
	CentroidX       float64 `json:"centroid_x"`
	CentroidY       float64 `json:"centroid_y"`
	Separated       bool    `json:"separated"`
	Status          string  `json:"status"` // "ok", "warn", or "error"
}

// ContactAuditReport summarizes contact seam evaluation across discovered/custom pairs.
type ContactAuditReport struct {
	ModelHash      string              `json:"model_hash,omitempty"`
	PairsEvaluated int                 `json:"pairs_evaluated"`
	Findings       []ContactFinding    `json:"findings,omitempty"`
	Results        []ContactPairResult `json:"results,omitempty"`
	Passed         bool                `json:"passed"`
	Summary        string              `json:"summary"`
}

// ROMOptions configures anatomical range-of-motion guards.
type ROMOptions struct {
	MaxElbowFlexRad  float64 `json:"max_elbow_flex_rad,omitempty"`
	MaxWristTwistDeg float64 `json:"max_wrist_twist_deg,omitempty"`
	MinFingerCurlDeg float64 `json:"min_finger_curl_deg,omitempty"`
	MaxFingerCurlDeg float64 `json:"max_finger_curl_deg,omitempty"`
	MaxTendonDiffDeg float64 `json:"max_tendon_diff_deg,omitempty"`
	MaxKneeBowRad    float64 `json:"max_knee_bow_rad,omitempty"`
	MaxHeadRollDeg   float64 `json:"max_head_roll_deg,omitempty"`
}

// DefaultROMOptions returns anatomical ROM defaults for stylized 2D avatars.
func DefaultROMOptions() ROMOptions {
	return ROMOptions{
		MaxElbowFlexRad:  2.44, // ~140 deg
		MaxWristTwistDeg: 55.0,
		MinFingerCurlDeg: -15.0,
		MaxFingerCurlDeg: 95.0,
		MaxTendonDiffDeg: 35.0,
		MaxKneeBowRad:    0.12,
		MaxHeadRollDeg:   35.0,
	}
}

func (o ROMOptions) withDefaults() ROMOptions {
	d := DefaultROMOptions()
	if o.MaxElbowFlexRad <= 0 {
		o.MaxElbowFlexRad = d.MaxElbowFlexRad
	}
	if o.MaxWristTwistDeg <= 0 {
		o.MaxWristTwistDeg = d.MaxWristTwistDeg
	}
	if o.MinFingerCurlDeg == 0 && o.MaxFingerCurlDeg == 0 {
		o.MinFingerCurlDeg = d.MinFingerCurlDeg
		o.MaxFingerCurlDeg = d.MaxFingerCurlDeg
	}
	if o.MaxTendonDiffDeg <= 0 {
		o.MaxTendonDiffDeg = d.MaxTendonDiffDeg
	}
	if o.MaxKneeBowRad <= 0 {
		o.MaxKneeBowRad = d.MaxKneeBowRad
	}
	if o.MaxHeadRollDeg <= 0 {
		o.MaxHeadRollDeg = d.MaxHeadRollDeg
	}
	return o
}

// ROMReport summarizes anatomical ROM validation results.
type ROMReport struct {
	ModelHash     string            `json:"model_hash,omitempty"`
	CheckedParams int               `json:"checked_params"`
	Issues        []StructuralIssue `json:"issues,omitempty"`
	Passed        bool              `json:"passed"`
	Summary       string            `json:"summary"`
}

// ---------------------------------------------------------------------------
// 2D Affine Transform Helpers
// ---------------------------------------------------------------------------

// affine2D represents:
//
//	x' = a*x + b*y + c
//	y' = d*x + e*y + f
type affine2D struct {
	a, b, c float64
	d, e, f float64
}

func identityAffine() affine2D {
	return affine2D{a: 1, e: 1}
}

func makeLocalAffine(tx, ty, rz, sx, sy float64) affine2D {
	c := math.Cos(rz)
	s := math.Sin(rz)
	return affine2D{
		a: c * sx, b: -s * sy, c: tx,
		d: s * sx, e: c * sy, f: ty,
	}
}

func mulAffine(p, l affine2D) affine2D {
	return affine2D{
		a: p.a*l.a + p.b*l.d,
		b: p.a*l.b + p.b*l.e,
		c: p.a*l.c + p.b*l.f + p.c,
		d: p.d*l.a + p.e*l.d,
		e: p.d*l.b + p.e*l.e,
		f: p.d*l.c + p.e*l.f + p.f,
	}
}

func (m affine2D) apply(x, y float64) (float64, float64) {
	return m.a*x + m.b*y + m.c, m.d*x + m.e*y + m.f
}

func (m affine2D) invert() (affine2D, bool) {
	det := m.a*m.e - m.b*m.d
	if math.Abs(det) < 1e-12 {
		return identityAffine(), false
	}
	inv := 1.0 / det
	a := m.e * inv
	b := -m.b * inv
	d := -m.d * inv
	e := m.a * inv
	c := -(a*m.c + b*m.f)
	f := -(d*m.c + e*m.f)
	return affine2D{a: a, b: b, c: c, d: d, e: e, f: f}, true
}

func nodeBaseTransform(n *Part) (tx, ty, rz, sx, sy float64) {
	sx, sy = 1.0, 1.0
	if len(n.Transform.Trans) >= 2 {
		tx, ty = n.Transform.Trans[0], n.Transform.Trans[1]
	}
	if len(n.Transform.Rot) >= 3 {
		rz = n.Transform.Rot[2]
	}
	if len(n.Transform.Scale) >= 2 {
		sx, sy = n.Transform.Scale[0], n.Transform.Scale[1]
	}
	return
}

type nodePoseDelta struct {
	tx, ty, rz float64
	sx, sy     float64
	hasSX      bool
	hasSY      bool
	deform     binding
	hasDeform  bool
}

type poseState struct {
	deltas map[uint32]*nodePoseDelta
}

func buildPoseState(p *parameter, keyIdx int) poseState {
	ps := poseState{deltas: map[uint32]*nodePoseDelta{}}
	if p == nil || len(p.Axis) == 0 || len(p.Axis[0]) == 0 {
		return ps
	}
	for _, b := range p.Bindings {
		d := ps.deltas[b.Node]
		if d == nil {
			d = &nodePoseDelta{sx: 1.0, sy: 1.0}
			ps.deltas[b.Node] = d
		}
		if b.Kind == "deform" {
			d.deform = b
			d.hasDeform = true
			continue
		}
		v, ok := scalarAt(b, keyIdx)
		if !ok {
			continue
		}
		switch b.Kind {
		case "transform.t.x":
			d.tx += v
		case "transform.t.y":
			d.ty += v
		case "transform.r.z":
			d.rz += v
		case "transform.s.x":
			d.sx *= v
			d.hasSX = true
		case "transform.s.y":
			d.sy *= v
			d.hasSY = true
		}
	}
	return ps
}

func worldAffineForNode(n *Part, parents map[uint32]*Part, pose *poseState) affine2D {
	var chain []*Part
	for cur := n; cur != nil; cur = parents[cur.ID] {
		chain = append(chain, cur)
	}
	w := identityAffine()
	for i := len(chain) - 1; i >= 0; i-- {
		cur := chain[i]
		tx, ty, rz, sx, sy := nodeBaseTransform(cur)
		if pose != nil {
			if d := pose.deltas[cur.ID]; d != nil {
				tx += d.tx
				ty += d.ty
				rz += d.rz
				if d.hasSX {
					sx *= d.sx
				}
				if d.hasSY {
					sy *= d.sy
				}
			}
		}
		w = mulAffine(w, makeLocalAffine(tx, ty, rz, sx, sy))
	}
	return w
}

func deformFrameAt(b binding, keyIdx int) ([][]float64, bool) {
	var frames [][][][]float64
	if err := json.Unmarshal(b.Values, &frames); err != nil || len(frames) == 0 {
		return nil, false
	}
	if keyIdx < 0 {
		keyIdx = 0
	}
	if keyIdx >= len(frames) {
		keyIdx = len(frames) - 1
	}
	if len(frames[keyIdx]) == 0 {
		return nil, false
	}
	return frames[keyIdx][0], true
}

func transformedVerts(n *Part, w affine2D, pose *poseState, keyIdx int) []point {
	nv := len(n.Mesh.Verts) / 2
	pts := make([]point, nv)
	var def [][]float64
	if pose != nil {
		if d := pose.deltas[n.ID]; d != nil && d.hasDeform {
			if f, ok := deformFrameAt(d.deform, keyIdx); ok && len(f) == nv {
				def = f
			}
		}
	}
	for i := 0; i < nv; i++ {
		x, y := n.Mesh.Verts[2*i], n.Mesh.Verts[2*i+1]
		if def != nil && len(def[i]) >= 2 {
			x += def[i][0]
			y += def[i][1]
		}
		wx, wy := w.apply(x, y)
		pts[i] = point{wx, wy}
	}
	return pts
}

func vertsBounds(pts []point) (minX, minY, maxX, maxY float64) {
	if len(pts) == 0 {
		return 0, 0, 0, 0
	}
	minX, maxX = pts[0][0], pts[0][0]
	minY, maxY = pts[0][1], pts[0][1]
	for _, p := range pts[1:] {
		if p[0] < minX {
			minX = p[0]
		}
		if p[0] > maxX {
			maxX = p[0]
		}
		if p[1] < minY {
			minY = p[1]
		}
		if p[1] > maxY {
			maxY = p[1]
		}
	}
	return
}

// ---------------------------------------------------------------------------
// Rasterization & Geometry Metrics
// ---------------------------------------------------------------------------

func rasterizeMesh(pts []point, indices []int, gridSize int, cx, cy, pxSize float64) []bool {
	mask := make([]bool, gridSize*gridSize)
	half := float64(gridSize) * 0.5
	for j := 0; j+2 < len(indices); j += 3 {
		i0, i1, i2 := indices[j], indices[j+1], indices[j+2]
		if i0 < 0 || i1 < 0 || i2 < 0 || i0 >= len(pts) || i1 >= len(pts) || i2 >= len(pts) {
			continue
		}
		ax := (pts[i0][0]-cx)/pxSize + half
		ay := (pts[i0][1]-cy)/pxSize + half
		bx := (pts[i1][0]-cx)/pxSize + half
		by := (pts[i1][1]-cy)/pxSize + half
		dx := (pts[i2][0]-cx)/pxSize + half
		dy := (pts[i2][1]-cy)/pxSize + half

		area := (bx-ax)*(dy-ay) - (by-ay)*(dx-ax)
		if math.Abs(area) < 1e-9 {
			continue
		}
		minGX := int(math.Floor(math.Min(ax, math.Min(bx, dx))))
		maxGX := int(math.Ceil(math.Max(ax, math.Max(bx, dx))))
		minGY := int(math.Floor(math.Min(ay, math.Min(by, dy))))
		maxGY := int(math.Ceil(math.Max(ay, math.Max(by, dy))))
		if minGX < 0 {
			minGX = 0
		}
		if minGY < 0 {
			minGY = 0
		}
		if maxGX >= gridSize {
			maxGX = gridSize - 1
		}
		if maxGY >= gridSize {
			maxGY = gridSize - 1
		}
		invSign := 1.0
		if area < 0 {
			invSign = -1.0
		}
		for gy := minGY; gy <= maxGY; gy++ {
			py := float64(gy) + 0.5
			row := gy * gridSize
			for gx := minGX; gx <= maxGX; gx++ {
				px := float64(gx) + 0.5
				w0 := ((bx-ax)*(py-ay) - (by-ay)*(px-ax)) * invSign
				w1 := ((dx-bx)*(py-by) - (dy-by)*(px-bx)) * invSign
				w2 := ((ax-dx)*(py-dy) - (ay-dy)*(px-dx)) * invSign
				if w0 >= -1e-6 && w1 >= -1e-6 && w2 >= -1e-6 {
					mask[row+gx] = true
				}
			}
		}
	}
	return mask
}

func maskOverlapAndCentroid(maskA, maskB []bool, gridSize int, cx, cy, pxSize float64) (overlap int, ocx, ocy float64) {
	half := float64(gridSize) * 0.5
	var sx, sy float64
	for gy := 0; gy < gridSize; gy++ {
		row := gy * gridSize
		for gx := 0; gx < gridSize; gx++ {
			if maskA[row+gx] && maskB[row+gx] {
				overlap++
				sx += cx + (float64(gx)+0.5-half)*pxSize
				sy += cy + (float64(gy)+0.5-half)*pxSize
			}
		}
	}
	if overlap > 0 {
		ocx = sx / float64(overlap)
		ocy = sy / float64(overlap)
	}
	return
}

func minMaskGapPx(maskA, maskB []bool, gridSize int, pxSize float64) (float64, bool) {
	var ptsA, ptsB [][2]int
	isBorder := func(m []bool, gx, gy int) bool {
		if !m[gy*gridSize+gx] {
			return false
		}
		if gx == 0 || gx == gridSize-1 || gy == 0 || gy == gridSize-1 {
			return true
		}
		return !m[gy*gridSize+(gx-1)] || !m[gy*gridSize+(gx+1)] || !m[(gy-1)*gridSize+gx] || !m[(gy+1)*gridSize+gx]
	}
	for gy := 0; gy < gridSize; gy++ {
		for gx := 0; gx < gridSize; gx++ {
			if isBorder(maskA, gx, gy) {
				ptsA = append(ptsA, [2]int{gx, gy})
			}
			if isBorder(maskB, gx, gy) {
				ptsB = append(ptsB, [2]int{gx, gy})
			}
		}
	}
	if len(ptsA) == 0 || len(ptsB) == 0 {
		return 0, false
	}
	bestSq := math.MaxFloat64
	for _, a := range ptsA {
		for _, b := range ptsB {
			dx := float64(a[0] - b[0])
			dy := float64(a[1] - b[1])
			d2 := dx*dx + dy*dy
			if d2 < bestSq {
				bestSq = d2
			}
		}
	}
	if bestSq == math.MaxFloat64 {
		return 0, false
	}
	return math.Sqrt(bestSq) * pxSize, true
}

func pointToSegmentDistSq(p, a, b point) float64 {
	abx, aby := b[0]-a[0], b[1]-a[1]
	apx, apy := p[0]-a[0], p[1]-a[1]
	denom := abx*abx + aby*aby
	if denom < 1e-12 {
		return apx*apx + apy*apy
	}
	t := (apx*abx + apy*aby) / denom
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	cx, cy := a[0]+t*abx, a[1]+t*aby
	dx, dy := p[0]-cx, p[1]-cy
	return dx*dx + dy*dy
}

func minMeshGapWorld(ptsA []point, idxA []int, ptsB []point, idxB []int) float64 {
	bestSq := math.MaxFloat64
	for _, p := range ptsA {
		for j := 0; j+2 < len(idxB); j += 3 {
			i0, i1, i2 := idxB[j], idxB[j+1], idxB[j+2]
			if i0 >= 0 && i1 >= 0 && i2 >= 0 && i0 < len(ptsB) && i1 < len(ptsB) && i2 < len(ptsB) {
				if d := pointToSegmentDistSq(p, ptsB[i0], ptsB[i1]); d < bestSq {
					bestSq = d
				}
				if d := pointToSegmentDistSq(p, ptsB[i1], ptsB[i2]); d < bestSq {
					bestSq = d
				}
				if d := pointToSegmentDistSq(p, ptsB[i2], ptsB[i0]); d < bestSq {
					bestSq = d
				}
			}
		}
	}
	for _, p := range ptsB {
		for j := 0; j+2 < len(idxA); j += 3 {
			i0, i1, i2 := idxA[j], idxA[j+1], idxA[j+2]
			if i0 >= 0 && i1 >= 0 && i2 >= 0 && i0 < len(ptsA) && i1 < len(ptsA) && i2 < len(ptsA) {
				if d := pointToSegmentDistSq(p, ptsA[i0], ptsA[i1]); d < bestSq {
					bestSq = d
				}
				if d := pointToSegmentDistSq(p, ptsA[i1], ptsA[i2]); d < bestSq {
					bestSq = d
				}
				if d := pointToSegmentDistSq(p, ptsA[i2], ptsA[i0]); d < bestSq {
					bestSq = d
				}
			}
		}
	}
	if bestSq == math.MaxFloat64 {
		return 0
	}
	return math.Sqrt(bestSq)
}

func closestVertPairMidpoint(ptsA, ptsB []point) (float64, float64) {
	if len(ptsA) == 0 || len(ptsB) == 0 {
		return 0, 0
	}
	bestSq := math.MaxFloat64
	var mx, my float64
	for _, a := range ptsA {
		for _, b := range ptsB {
			dx, dy := a[0]-b[0], a[1]-b[1]
			d2 := dx*dx + dy*dy
			if d2 < bestSq {
				bestSq = d2
				mx = 0.5 * (a[0] + b[0])
				my = 0.5 * (a[1] + b[1])
			}
		}
	}
	return mx, my
}

// ---------------------------------------------------------------------------
// Auto-Discovery (EN + CN, L/R, Outfit Prefixes)
// ---------------------------------------------------------------------------

func detectSide(name string) string {
	nl := strings.ToLower(name)
	switch {
	case strings.Contains(name, "左"):
		return "L"
	case strings.Contains(name, "右"):
		return "R"
	case strings.HasSuffix(nl, "_l") || strings.HasSuffix(nl, "-l") || strings.Contains(nl, "_left") || strings.Contains(nl, "-left") || strings.HasPrefix(nl, "left_") || strings.HasPrefix(nl, "left-"):
		return "L"
	case strings.HasSuffix(nl, "_r") || strings.HasSuffix(nl, "-r") || strings.Contains(nl, "_right") || strings.Contains(nl, "-right") || strings.HasPrefix(nl, "right_") || strings.HasPrefix(nl, "right-"):
		return "R"
	case strings.Contains(nl, "left"):
		return "L"
	case strings.Contains(nl, "right"):
		return "R"
	default:
		return ""
	}
}

func isOutsoleName(name string) bool {
	nl := strings.ToLower(name)
	return strings.Contains(nl, "outsole") || strings.Contains(nl, "sole") || strings.Contains(name, "鞋底")
}

func isShoeName(name string) bool {
	if isOutsoleName(name) {
		return false
	}
	nl := strings.ToLower(name)
	return strings.Contains(nl, "shoe") || strings.Contains(name, "鞋")
}

func isCalfName(name string) bool {
	nl := strings.ToLower(name)
	return strings.Contains(nl, "calf") || strings.Contains(nl, "leg_lower") || strings.Contains(nl, "lower_leg") || strings.Contains(name, "小腿")
}

func isThighName(name string) bool {
	nl := strings.ToLower(name)
	return strings.Contains(nl, "thigh") || strings.Contains(name, "大腿")
}

func isUpperArmName(name string) bool {
	nl := strings.ToLower(name)
	return strings.Contains(nl, "upper_arm") || strings.Contains(nl, "upperarm") || strings.Contains(nl, "upper-arm") || strings.Contains(name, "上臂")
}

func isForearmName(name string) bool {
	nl := strings.ToLower(name)
	return strings.Contains(nl, "forearm") || strings.Contains(name, "前臂")
}

func isWristOrPalmName(name string) bool {
	nl := strings.ToLower(name)
	return strings.Contains(nl, "wrist") || strings.Contains(nl, "palm") || strings.Contains(name, "手腕") || strings.Contains(name, "手掌")
}

func isNeckName(name string) bool {
	nl := strings.ToLower(name)
	return strings.Contains(nl, "neck") || strings.Contains(name, "脖子") || strings.Contains(name, "颈")
}

func isFaceBaseName(name string) bool {
	nl := strings.ToLower(name)
	return strings.Contains(nl, "face_base") || strings.Contains(nl, "face-base") || nl == "face" || strings.Contains(name, "脸")
}

type resolvedPair struct {
	spec  ContactPairSpec
	partA *Part
	partB *Part
}

func discoverContactPairs(ctx *structuralContext, custom []ContactPairSpec) []resolvedPair {
	var parts []*Part
	byName := map[string]*Part{}
	byNameLower := map[string]*Part{}
	for _, n := range ctx.nodes {
		if n == nil || n.Type != "Part" || len(n.Mesh.Verts) < 6 || len(n.Mesh.Indices) < 3 {
			continue
		}
		parts = append(parts, n)
		byName[n.Name] = n
		byNameLower[strings.ToLower(n.Name)] = n
	}
	sort.Slice(parts, func(i, j int) bool { return parts[i].Name < parts[j].Name })

	seen := map[string]bool{}
	var out []resolvedPair
	addPair := func(spec ContactPairSpec, a, b *Part) {
		if a == nil || b == nil || a.ID == b.ID {
			return
		}
		key := fmt.Sprintf("%d:%d", a.ID, b.ID)
		if a.ID > b.ID {
			key = fmt.Sprintf("%d:%d", b.ID, a.ID)
		}
		if seen[key] {
			return
		}
		seen[key] = true
		if spec.Name == "" {
			spec.Name = a.Name + "__" + b.Name
		}
		spec.PartA = a.Name
		spec.PartB = b.Name
		out = append(out, resolvedPair{spec: spec, partA: a, partB: b})
	}

	// Custom pairs first.
	for _, cp := range custom {
		a := byName[cp.PartA]
		if a == nil {
			a = byNameLower[strings.ToLower(cp.PartA)]
		}
		b := byName[cp.PartB]
		if b == nil {
			b = byNameLower[strings.ToLower(cp.PartB)]
		}
		if a != nil && b != nil {
			addPair(cp, a, b)
		}
	}

	type matcherSpec struct {
		kind     string
		matchA   func(string) bool
		matchB   func(string) bool
		needSide bool
	}
	matchers := []matcherSpec{
		{kind: "calf_shoe", matchA: isCalfName, matchB: isShoeName, needSide: true},
		{kind: "shoe_outsole", matchA: isShoeName, matchB: isOutsoleName, needSide: true},
		{kind: "thigh_calf", matchA: isThighName, matchB: isCalfName, needSide: true},
		{kind: "upper_arm_forearm", matchA: isUpperArmName, matchB: isForearmName, needSide: true},
		{kind: "forearm_wrist", matchA: isForearmName, matchB: isWristOrPalmName, needSide: true},
		{kind: "neck_face", matchA: isNeckName, matchB: isFaceBaseName, needSide: false},
	}

	prefixCompat := func(pa, pb string) bool {
		return pa == pb || pa == "base" || pb == "base"
	}

	for _, ms := range matchers {
		for _, a := range parts {
			if !ms.matchA(a.Name) {
				continue
			}
			sa := detectSide(a.Name)
			pa := outfitPrefix(a.Name)
			for _, b := range parts {
				if a.ID == b.ID || !ms.matchB(b.Name) {
					continue
				}
				if ms.needSide {
					sb := detectSide(b.Name)
					if sa == "" || sb == "" || sa != sb {
						continue
					}
				}
				pb := outfitPrefix(b.Name)
				if !prefixCompat(pa, pb) {
					continue
				}
				label := ms.kind
				if ms.needSide && sa != "" {
					label += "_" + sa
				}
				pairName := label
				if pa != "base" {
					pairName = pa + "_" + label
				} else if pb != "base" {
					pairName = pb + "_" + label
				}
				addPair(ContactPairSpec{
					Name:  pairName,
					Kind:  ms.kind,
					Label: label,
				}, a, b)
			}
		}
	}

	return out
}

func isContactRelevantParam(name string) bool {
	nl := strings.ToLower(name)
	if strings.HasPrefix(name, "Prop::") || strings.HasPrefix(nl, "arm") {
		return true
	}
	for _, kw := range []string{
		"bodycrouch", "bodyjump", "bodysquat", "bodybounce",
		"kneel", "squat", "leg", "knee", "ankle", "elbow", "wrist", "hand", "neck", "head",
		"身体起伏与屈膝", "左膝弯曲", "右膝弯曲", "左臂抬摆", "右臂抬摆",
		"膝", "腿", "脚", "鞋", "臂", "腕", "手", "颈", "头",
	} {
		if strings.Contains(nl, strings.ToLower(kw)) || strings.Contains(name, kw) {
			return true
		}
	}
	return false
}

func pairAffectedByParam(pair resolvedPair, parents map[uint32]*Part, p *parameter) bool {
	if p == nil || len(p.Bindings) == 0 {
		return false
	}
	anc := map[uint32]bool{}
	for cur := pair.partA; cur != nil; cur = parents[cur.ID] {
		anc[cur.ID] = true
	}
	for cur := pair.partB; cur != nil; cur = parents[cur.ID] {
		anc[cur.ID] = true
	}
	for _, b := range p.Bindings {
		if anc[b.Node] {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// Public Contact Seam Audit API
// ---------------------------------------------------------------------------

// AuditContactSeams evaluates joint contact seams in an INP file on disk.
func AuditContactSeams(inpPath string, opts ContactOptions) (ContactAuditReport, error) {
	f, err := os.Open(inpPath)
	if err != nil {
		return ContactAuditReport{}, err
	}
	defer f.Close()
	return AuditContactSeamsReader(f, opts)
}

// AuditContactSeamsReader evaluates joint contact seams from an INP stream.
func AuditContactSeamsReader(r io.Reader, opts ContactOptions) (ContactAuditReport, error) {
	opts = opts.withDefaults()
	m, hash, err := readModel(r)
	if err != nil {
		return ContactAuditReport{}, err
	}
	report := ContactAuditReport{
		ModelHash: hash,
		Passed:    true,
	}
	if m.Nodes == nil {
		report.Summary = "no nodes found"
		return report, nil
	}
	ctx := newStructuralContext(&m)
	pairs := discoverContactPairs(ctx, opts.CustomPairs)
	customSet := map[string]bool{}
	for _, cp := range opts.CustomPairs {
		customSet[strings.ToLower(cp.PartA+"|"+cp.PartB)] = true
	}

	report.PairsEvaluated = len(pairs)
	errCount, warnCount := 0, 0

	for _, pair := range pairs {
		restWA := worldAffineForNode(pair.partA, ctx.parents, nil)
		restWB := worldAffineForNode(pair.partB, ctx.parents, nil)
		restPtsA := transformedVerts(pair.partA, restWA, nil, 0)
		restPtsB := transformedVerts(pair.partB, restWB, nil, 0)

		ax0, ay0, ax1, ay1 := vertsBounds(restPtsA)
		bx0, by0, bx1, by1 := vertsBounds(restPtsB)

		// Choose rest viewport centered on overlap box or closest vertex pair.
		var cx, cy, winWorld float64
		ix0, iy0 := math.Max(ax0, bx0), math.Max(ay0, by0)
		ix1, iy1 := math.Min(ax1, bx1), math.Min(ay1, by1)
		if ix1 >= ix0 && iy1 >= iy0 {
			cx = 0.5 * (ix0 + ix1)
			cy = 0.5 * (iy0 + iy1)
			span := math.Max(ix1-ix0, iy1-iy0)
			winWorld = math.Max(span*2.5, 48.0)
		} else {
			cx, cy = closestVertPairMidpoint(restPtsA, restPtsB)
			gap := minMeshGapWorld(restPtsA, pair.partA.Mesh.Indices, restPtsB, pair.partB.Mesh.Indices)
			winWorld = math.Max(gap*3.0, 48.0)
		}
		pxSize := winWorld / float64(opts.GridSize)

		restMaskA := rasterizeMesh(restPtsA, pair.partA.Mesh.Indices, opts.GridSize, cx, cy, pxSize)
		restMaskB := rasterizeMesh(restPtsB, pair.partB.Mesh.Indices, opts.GridSize, cx, cy, pxSize)
		restOverlap, ocx, ocy := maskOverlapAndCentroid(restMaskA, restMaskB, opts.GridSize, cx, cy, pxSize)
		if restOverlap > 0 {
			cx, cy = ocx, ocy
		}

		restGap := 0.0
		if restOverlap == 0 {
			if g, ok := minMaskGapPx(restMaskA, restMaskB, opts.GridSize, pxSize); ok {
				restGap = g
			} else {
				restGap = minMeshGapWorld(restPtsA, pair.partA.Mesh.Indices, restPtsB, pair.partB.Mesh.Indices)
			}
		}

		invA, okInvA := restWA.invert()
		invB, okInvB := restWB.invert()
		var localAx, localAy, localBx, localBy float64
		if okInvA {
			localAx, localAy = invA.apply(cx, cy)
		}
		if okInvB {
			localBx, localBy = invB.apply(cx, cy)
		}

		res := ContactPairResult{
			Pair:            pair.spec.Name,
			Kind:            pair.spec.Kind,
			Label:           pair.spec.Label,
			PartA:           pair.partA.Name,
			PartB:           pair.partB.Name,
			PartAID:         pair.partA.ID,
			PartBID:         pair.partB.ID,
			RestOverlapArea: restOverlap,
			OverlapArea:     restOverlap,
			OverlapRatio:    1.0,
			GapDistancePx:   restGap,
			CentroidX:       cx,
			CentroidY:       cy,
			Separated:       restOverlap == 0 && restGap > opts.MaxGapPx,
			Status:          "ok",
		}
		if restOverlap == 0 {
			res.OverlapRatio = 0.0
		}

		isCustom := customSet[strings.ToLower(pair.partA.Name+"|"+pair.partB.Name)]
		worstSeverity := ""
		worstScore := -1.0

		var worstSep, worstThin, worstDrift *ContactFinding

		for i := range m.Param {
			p := &m.Param[i]
			if len(p.Axis) == 0 || len(p.Axis[0]) == 0 {
				continue
			}
			if !isCustom && !isContactRelevantParam(p.Name) {
				continue
			}
			if !pairAffectedByParam(pair, ctx.parents, p) {
				continue
			}
			for ki, keyVal := range p.Axis[0] {
				pose := buildPoseState(p, ki)
				wa := worldAffineForNode(pair.partA, ctx.parents, &pose)
				wb := worldAffineForNode(pair.partB, ctx.parents, &pose)
				ptsA := transformedVerts(pair.partA, wa, &pose, ki)
				ptsB := transformedVerts(pair.partB, wb, &pose, ki)

				var posAx, posAy, posBx, posBy float64
				if okInvA {
					posAx, posAy = wa.apply(localAx, localAy)
				}
				if okInvB {
					posBx, posBy = wb.apply(localBx, localBy)
				}
				drift := 0.0
				if okInvA && okInvB {
					drift = math.Hypot(posAx-posBx, posAy-posBy)
				}
				activeCX, activeCY := cx, cy
				if okInvA && okInvB {
					activeCX = 0.5 * (posAx + posBx)
					activeCY = 0.5 * (posAy + posBy)
				}

				maskA := rasterizeMesh(ptsA, pair.partA.Mesh.Indices, opts.GridSize, activeCX, activeCY, pxSize)
				maskB := rasterizeMesh(ptsB, pair.partB.Mesh.Indices, opts.GridSize, activeCX, activeCY, pxSize)
				overlap, _, _ := maskOverlapAndCentroid(maskA, maskB, opts.GridSize, activeCX, activeCY, pxSize)

				ratio := 1.0
				if restOverlap > 0 {
					ratio = float64(overlap) / float64(restOverlap)
				} else if overlap == 0 {
					ratio = 0.0
				}

				gap := 0.0
				if overlap == 0 {
					if g, ok := minMaskGapPx(maskA, maskB, opts.GridSize, pxSize); ok {
						gap = g
					} else {
						gap = minMeshGapWorld(ptsA, pair.partA.Mesh.Indices, ptsB, pair.partB.Mesh.Indices)
					}
				}

				poseScore := gap*10.0 + drift*0.5 + (1.0-ratio)*5.0
				if poseScore > worstScore {
					worstScore = poseScore
					res.WorstParameter = p.Name
					res.WorstKeyIdx = ki
					res.WorstParamKey = keyVal
					res.OverlapArea = overlap
					res.OverlapRatio = ratio
					res.GapDistancePx = gap
					res.SeamDriftPx = drift
					res.CentroidX = activeCX
					res.CentroidY = activeCY
					res.Separated = restOverlap > 0 && (overlap == 0 || gap > opts.MaxGapPx)
				}

				if restOverlap > 0 && (overlap == 0 || gap > opts.MaxGapPx) {
					f := &ContactFinding{
						Rule:            "joint_contact_separated",
						Severity:        "error",
						Pair:            pair.spec.Name,
						PartA:           pair.partA.Name,
						PartB:           pair.partB.Name,
						Parameter:       p.Name,
						ParamKey:        keyVal,
						RestOverlapArea: restOverlap,
						OverlapArea:     overlap,
						OverlapRatio:    ratio,
						GapDistancePx:   gap,
						SeamDriftPx:     drift,
						Detail:          fmt.Sprintf("%s separated under %s=%.2f (gap=%.2fpx, overlap=%d/%d)", pair.spec.Name, p.Name, keyVal, gap, overlap, restOverlap),
					}
					if worstSep == nil || gap > worstSep.GapDistancePx || (gap == worstSep.GapDistancePx && overlap < worstSep.OverlapArea) {
						worstSep = f
					}
					worstSeverity = "error"
				} else if restOverlap > 0 && overlap > 0 && gap <= opts.MaxGapPx && ratio < opts.MinOverlapRetention {
					f := &ContactFinding{
						Rule:            "joint_contact_thin",
						Severity:        "warn",
						Pair:            pair.spec.Name,
						PartA:           pair.partA.Name,
						PartB:           pair.partB.Name,
						Parameter:       p.Name,
						ParamKey:        keyVal,
						RestOverlapArea: restOverlap,
						OverlapArea:     overlap,
						OverlapRatio:    ratio,
						GapDistancePx:   gap,
						SeamDriftPx:     drift,
						Detail:          fmt.Sprintf("%s overlap thinned under %s=%.2f (ratio=%.2f < %.2f)", pair.spec.Name, p.Name, keyVal, ratio, opts.MinOverlapRetention),
					}
					if worstThin == nil || ratio < worstThin.OverlapRatio {
						worstThin = f
					}
					if worstSeverity == "" {
						worstSeverity = "warn"
					}
				}

				if drift > opts.MaxSeamDriftPx {
					sev := "warn"
					if drift > 2.0*opts.MaxSeamDriftPx {
						sev = "error"
					}
					f := &ContactFinding{
						Rule:            "joint_seam_drift",
						Severity:        sev,
						Pair:            pair.spec.Name,
						PartA:           pair.partA.Name,
						PartB:           pair.partB.Name,
						Parameter:       p.Name,
						ParamKey:        keyVal,
						RestOverlapArea: restOverlap,
						OverlapArea:     overlap,
						OverlapRatio:    ratio,
						GapDistancePx:   gap,
						SeamDriftPx:     drift,
						Detail:          fmt.Sprintf("%s seam drifted %.2fpx under %s=%.2f (limit=%.2fpx)", pair.spec.Name, drift, p.Name, keyVal, opts.MaxSeamDriftPx),
					}
					if worstDrift == nil || drift > worstDrift.SeamDriftPx {
						worstDrift = f
					}
					if sev == "error" {
						worstSeverity = "error"
					} else if worstSeverity == "" {
						worstSeverity = "warn"
					}
				}
			}
		}

		for _, f := range []*ContactFinding{worstSep, worstThin, worstDrift} {
			if f == nil {
				continue
			}
			report.Findings = append(report.Findings, *f)
			if f.Severity == "error" {
				errCount++
			} else {
				warnCount++
			}
		}

		if worstSeverity != "" {
			res.Status = worstSeverity
		}
		report.Results = append(report.Results, res)
	}

	report.Passed = errCount == 0
	report.Summary = fmt.Sprintf("evaluated %d contact pairs: %d errors, %d warnings", report.PairsEvaluated, errCount, warnCount)
	return report, nil
}

// ---------------------------------------------------------------------------
// Contact Zoom Strip PNG Renderer (Pure Go, zero font dependencies)
// ---------------------------------------------------------------------------

// RenderContactZoomStrip writes a horizontal PNG strip visualizing each pair in report
// at 4x zoom around its seam centroid (256x256 per panel).
func RenderContactZoomStrip(inpPath string, report *ContactAuditReport, outPath string, opts ContactOptions) error {
	data, err := os.ReadFile(inpPath)
	if err != nil {
		return err
	}
	pngBytes, err := RenderContactZoomStripBytes(data, report, opts)
	if err != nil {
		return err
	}
	return os.WriteFile(outPath, pngBytes, 0o644)
}

// RenderContactZoomStripBytes renders the contact zoom strip PNG into memory.
func RenderContactZoomStripBytes(inpData []byte, report *ContactAuditReport, opts ContactOptions) ([]byte, error) {
	opts = opts.withDefaults()
	m, _, err := readModel(bytes.NewReader(inpData))
	if err != nil {
		return nil, err
	}
	if report == nil {
		r, err := AuditContactSeamsReader(bytes.NewReader(inpData), opts)
		if err != nil {
			return nil, err
		}
		report = &r
	}

	const panelSize = 256
	const zoom = 4.0
	pxWorld := 1.0 / zoom // 0.25 world units per panel pixel -> 64x64 world view

	nPanels := len(report.Results)
	width := nPanels * panelSize
	if width == 0 {
		width = panelSize
	}
	img := image.NewRGBA(image.Rect(0, 0, width, panelSize))

	bg := color.RGBA{24, 26, 32, 255}
	colA := color.RGBA{48, 128, 255, 255}
	colB := color.RGBA{255, 72, 72, 255}
	colOverlap := color.RGBA{186, 64, 255, 255}
	colCross := color.RGBA{90, 96, 112, 255}
	colYellow := color.RGBA{255, 224, 32, 255}
	colHeader := color.RGBA{12, 14, 18, 255}
	colText := color.RGBA{235, 238, 244, 255}

	// Fill background
	for y := 0; y < panelSize; y++ {
		for x := 0; x < width; x++ {
			img.SetRGBA(x, y, bg)
		}
	}

	ctx := newStructuralContext(&m)
	for idx, res := range report.Results {
		ox := idx * panelSize
		partA := ctx.nodes[res.PartAID]
		partB := ctx.nodes[res.PartBID]
		if partA == nil || partB == nil {
			continue
		}
		var pose *poseState
		if res.WorstParameter != "" {
			if p, ok := ctx.paramByName[res.WorstParameter]; ok {
				ps := buildPoseState(&p, res.WorstKeyIdx)
				pose = &ps
			}
		}
		wa := worldAffineForNode(partA, ctx.parents, pose)
		wb := worldAffineForNode(partB, ctx.parents, pose)
		ptsA := transformedVerts(partA, wa, pose, res.WorstKeyIdx)
		ptsB := transformedVerts(partB, wb, pose, res.WorstKeyIdx)

		maskA := rasterizeMesh(ptsA, partA.Mesh.Indices, panelSize, res.CentroidX, res.CentroidY, pxWorld)
		maskB := rasterizeMesh(ptsB, partB.Mesh.Indices, panelSize, res.CentroidX, res.CentroidY, pxWorld)

		for y := 0; y < panelSize; y++ {
			row := y * panelSize
			for x := 0; x < panelSize; x++ {
				a := maskA[row+x]
				b := maskB[row+x]
				switch {
				case a && b:
					img.SetRGBA(ox+x, y, colOverlap)
				case a:
					img.SetRGBA(ox+x, y, colA)
				case b:
					img.SetRGBA(ox+x, y, colB)
				}
			}
		}

		// Subtle center crosshair
		mid := panelSize / 2
		for d := 0; d < panelSize; d++ {
			if d%4 == 0 {
				img.SetRGBA(ox+mid, d, colCross)
				img.SetRGBA(ox+d, mid, colCross)
			}
		}

		// Header label bar
		for y := 0; y < 18; y++ {
			for x := 0; x < panelSize; x++ {
				img.SetRGBA(ox+x, y, colHeader)
			}
		}
		label := strings.ToUpper(res.Pair)
		if len(label) > 22 {
			label = label[:22]
		}
		statusTxt := fmt.Sprintf(" %s GAP=%.1f", strings.ToUpper(res.Status), res.GapDistancePx)
		drawBitmapText(img, ox+6, 5, label+statusTxt, colText, ox+panelSize-6)

		// Frame separated/error panels with a bright yellow border
		if res.Separated || res.Status == "error" {
			for t := 0; t < 4; t++ {
				for x := 0; x < panelSize; x++ {
					img.SetRGBA(ox+x, t, colYellow)
					img.SetRGBA(ox+x, panelSize-1-t, colYellow)
				}
				for y := 0; y < panelSize; y++ {
					img.SetRGBA(ox+t, y, colYellow)
					img.SetRGBA(ox+panelSize-1-t, y, colYellow)
				}
			}
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Tiny 3x5 uppercase ASCII bitmap font for crisp zero-dep panel labels.
var miniGlyphs = map[rune][5]uint8{
	'A': {0b010, 0b101, 0b111, 0b101, 0b101},
	'B': {0b110, 0b101, 0b110, 0b101, 0b110},
	'C': {0b011, 0b100, 0b100, 0b100, 0b011},
	'D': {0b110, 0b101, 0b101, 0b101, 0b110},
	'E': {0b111, 0b100, 0b110, 0b100, 0b111},
	'F': {0b111, 0b100, 0b110, 0b100, 0b100},
	'G': {0b011, 0b100, 0b101, 0b101, 0b011},
	'H': {0b101, 0b101, 0b111, 0b101, 0b101},
	'I': {0b111, 0b010, 0b010, 0b010, 0b111},
	'J': {0b001, 0b001, 0b001, 0b101, 0b010},
	'K': {0b101, 0b101, 0b110, 0b101, 0b101},
	'L': {0b100, 0b100, 0b100, 0b100, 0b111},
	'M': {0b101, 0b111, 0b111, 0b101, 0b101},
	'N': {0b110, 0b101, 0b101, 0b101, 0b101},
	'O': {0b010, 0b101, 0b101, 0b101, 0b010},
	'P': {0b110, 0b101, 0b110, 0b100, 0b100},
	'Q': {0b010, 0b101, 0b101, 0b111, 0b001},
	'R': {0b110, 0b101, 0b110, 0b101, 0b101},
	'S': {0b011, 0b100, 0b010, 0b001, 0b110},
	'T': {0b111, 0b010, 0b010, 0b010, 0b010},
	'U': {0b101, 0b101, 0b101, 0b101, 0b111},
	'V': {0b101, 0b101, 0b101, 0b101, 0b010},
	'W': {0b101, 0b101, 0b111, 0b111, 0b101},
	'X': {0b101, 0b101, 0b010, 0b101, 0b101},
	'Y': {0b101, 0b101, 0b010, 0b010, 0b010},
	'Z': {0b111, 0b001, 0b010, 0b100, 0b111},
	'0': {0b111, 0b101, 0b101, 0b101, 0b111},
	'1': {0b010, 0b110, 0b010, 0b010, 0b111},
	'2': {0b111, 0b001, 0b111, 0b100, 0b111},
	'3': {0b111, 0b001, 0b111, 0b001, 0b111},
	'4': {0b101, 0b101, 0b111, 0b001, 0b001},
	'5': {0b111, 0b100, 0b111, 0b001, 0b111},
	'6': {0b111, 0b100, 0b111, 0b101, 0b111},
	'7': {0b111, 0b001, 0b001, 0b010, 0b010},
	'8': {0b111, 0b101, 0b111, 0b101, 0b111},
	'9': {0b111, 0b101, 0b111, 0b001, 0b111},
	'_': {0b000, 0b000, 0b000, 0b000, 0b111},
	'-': {0b000, 0b000, 0b111, 0b000, 0b000},
	'.': {0b000, 0b000, 0b000, 0b000, 0b010},
	'=': {0b000, 0b111, 0b000, 0b111, 0b000},
	':': {0b000, 0b010, 0b000, 0b010, 0b000},
}

func drawBitmapText(img *image.RGBA, x, y int, text string, col color.RGBA, maxX int) {
	cx := x
	for _, ch := range strings.ToUpper(text) {
		if cx+4 > maxX {
			break
		}
		if ch == ' ' {
			cx += 4
			continue
		}
		g, ok := miniGlyphs[ch]
		if !ok {
			cx += 4
			continue
		}
		for row := 0; row < 5; row++ {
			bits := g[row]
			for c := 0; c < 3; c++ {
				if (bits>>(2-c))&1 == 1 {
					img.SetRGBA(cx+c, y+row, col)
				}
			}
		}
		cx += 4
	}
}

// ---------------------------------------------------------------------------
// Anatomical ROM Guard API
// ---------------------------------------------------------------------------

func radToDeg(r float64) float64 {
	return r * 180.0 / math.Pi
}

func fingerSlot(name string) string {
	nl := strings.ToLower(name)
	switch {
	case strings.Contains(nl, "middle") || strings.Contains(name, "中指"):
		return "middle"
	case strings.Contains(nl, "ring") || strings.Contains(name, "无名指"):
		return "ring"
	case strings.Contains(nl, "pinky") || strings.Contains(nl, "little") || strings.Contains(name, "小指"):
		return "pinky"
	case strings.Contains(nl, "index") || strings.Contains(name, "食指"):
		return "index"
	case strings.Contains(nl, "thumb") || strings.Contains(name, "拇指"):
		return "thumb"
	default:
		return ""
	}
}

func isElbowNode(name string) bool {
	nl := strings.ToLower(name)
	return strings.Contains(nl, "elbow") || strings.Contains(name, "肘")
}

func isWristNode(name string) bool {
	nl := strings.ToLower(name)
	return strings.Contains(nl, "wrist") || strings.Contains(name, "手腕") || strings.Contains(name, "腕")
}

func isFingerNode(name string) bool {
	nl := strings.ToLower(name)
	return strings.Contains(nl, "finger") || strings.Contains(name, "指")
}

func isKneeNode(name string) bool {
	nl := strings.ToLower(name)
	return strings.Contains(nl, "knee") || strings.Contains(name, "膝")
}

func isHeadNode(name string) bool {
	nl := strings.ToLower(name)
	if strings.Contains(nl, "hair") || strings.Contains(nl, "headband") || strings.Contains(nl, "headphone") {
		return false
	}
	return strings.Contains(nl, "head") || strings.Contains(name, "头")
}

// AuditAnatomicalROM checks rotational bindings in an INP file against anatomical ROM limits.
func AuditAnatomicalROM(inpPath string, opts ROMOptions) (ROMReport, error) {
	f, err := os.Open(inpPath)
	if err != nil {
		return ROMReport{}, err
	}
	defer f.Close()
	return AuditAnatomicalROMReader(f, opts)
}

// AuditAnatomicalROMReader checks rotational bindings from an INP stream against anatomical ROM limits.
func AuditAnatomicalROMReader(r io.Reader, opts ROMOptions) (ROMReport, error) {
	opts = opts.withDefaults()
	m, hash, err := readModel(r)
	if err != nil {
		return ROMReport{}, err
	}
	report := ROMReport{
		ModelHash: hash,
		Passed:    true,
	}
	if m.Nodes == nil {
		report.Summary = "no nodes found"
		return report, nil
	}
	ctx := newStructuralContext(&m)

	for _, p := range m.Param {
		if len(p.Axis) == 0 || len(p.Axis[0]) == 0 {
			continue
		}
		report.CheckedParams++
		pLower := strings.ToLower(p.Name)
		isHeadRollParam := strings.Contains(pLower, "headroll") || strings.Contains(pLower, "head_roll") ||
			strings.Contains(p.Name, "头倾") || strings.Contains(p.Name, "头部旋转")
		isFingerParam := strings.Contains(pLower, "handcurl") || strings.Contains(pLower, "finger") || strings.Contains(p.Name, "指")

		// Track sibling finger rotations per side and key index for tendon coupling checks.
		type sideFingerKey struct {
			side string
			ki   int
		}
		fingerAngles := map[sideFingerKey]map[string]float64{}

		for _, b := range p.Bindings {
			if b.Kind != "transform.r.z" {
				continue
			}
			n := ctx.nodes[b.Node]
			if n == nil {
				continue
			}
			_, _, baseRZ, _, _ := nodeBaseTransform(n)

			flaggedElbow, flaggedWrist, flaggedFinger, flaggedKnee, flaggedHead := false, false, false, false, false

			for ki, keyVal := range p.Axis[0] {
				deltaRZ, ok := scalarAt(b, ki)
				if !ok {
					continue
				}
				rz := baseRZ + deltaRZ
				absRZ := math.Abs(rz)
				deg := radToDeg(rz)
				absDeg := math.Abs(deg)

				if !flaggedElbow && isElbowNode(n.Name) && absRZ > opts.MaxElbowFlexRad {
					flaggedElbow = true
					report.Issues = append(report.Issues, StructuralIssue{
						Rule: "rom_elbow_overflex", Severity: "error",
						Parameter: p.Name, Part: n.Name, NodeID: n.ID,
						Value: math.Round(absRZ*1000) / 1000, Limit: opts.MaxElbowFlexRad,
						Detail: fmt.Sprintf("%s rotates %s to %.3f rad (%.1f°) at key %.2f (limit %.3f rad)", p.Name, n.Name, rz, deg, keyVal, opts.MaxElbowFlexRad),
					})
				}

				if !flaggedWrist && isWristNode(n.Name) && absDeg > opts.MaxWristTwistDeg {
					flaggedWrist = true
					report.Issues = append(report.Issues, StructuralIssue{
						Rule: "rom_wrist_overtwist", Severity: "error",
						Parameter: p.Name, Part: n.Name, NodeID: n.ID,
						Value: math.Round(absDeg*10) / 10, Limit: opts.MaxWristTwistDeg,
						Detail: fmt.Sprintf("%s twists %s to %.1f° at key %.2f (limit ±%.1f°)", p.Name, n.Name, deg, keyVal, opts.MaxWristTwistDeg),
					})
				}

				if isFingerNode(n.Name) || isFingerParam {
					if !flaggedFinger && (deg < opts.MinFingerCurlDeg || deg > opts.MaxFingerCurlDeg) {
						flaggedFinger = true
						limit := opts.MaxFingerCurlDeg
						if deg < opts.MinFingerCurlDeg {
							limit = opts.MinFingerCurlDeg
						}
						report.Issues = append(report.Issues, StructuralIssue{
							Rule: "rom_finger_hyperextension", Severity: "error",
							Parameter: p.Name, Part: n.Name, NodeID: n.ID,
							Value: math.Round(deg*10) / 10, Limit: limit,
							Detail: fmt.Sprintf("%s curls %s to %.1f° at key %.2f (allowed [%.1f°, %.1f°])", p.Name, n.Name, deg, keyVal, opts.MinFingerCurlDeg, opts.MaxFingerCurlDeg),
						})
					}
					if slot := fingerSlot(n.Name); slot != "" {
						side := detectSide(n.Name)
						if side == "" {
							side = "C"
						}
						sk := sideFingerKey{side: side, ki: ki}
						if fingerAngles[sk] == nil {
							fingerAngles[sk] = map[string]float64{}
						}
						// Keep largest magnitude curl per slot if multiple phalanges exist.
						if prev, exists := fingerAngles[sk][slot]; !exists || math.Abs(deg) > math.Abs(prev) {
							fingerAngles[sk][slot] = deg
						}
					}
				}

				if !flaggedKnee && isKneeNode(n.Name) && absRZ > opts.MaxKneeBowRad {
					flaggedKnee = true
					report.Issues = append(report.Issues, StructuralIssue{
						Rule: "rom_knee_overbow", Severity: "error",
						Parameter: p.Name, Part: n.Name, NodeID: n.ID,
						Value: math.Round(absRZ*1000) / 1000, Limit: opts.MaxKneeBowRad,
						Detail: fmt.Sprintf("%s rotates %s to %.3f rad (%.1f°) at key %.2f (limit ±%.3f rad)", p.Name, n.Name, rz, deg, keyVal, opts.MaxKneeBowRad),
					})
				}

				if !flaggedHead && (isHeadNode(n.Name) || isHeadRollParam) && absDeg > opts.MaxHeadRollDeg {
					flaggedHead = true
					report.Issues = append(report.Issues, StructuralIssue{
						Rule: "rom_head_overroll", Severity: "error",
						Parameter: p.Name, Part: n.Name, NodeID: n.ID,
						Value: math.Round(absDeg*10) / 10, Limit: opts.MaxHeadRollDeg,
						Detail: fmt.Sprintf("%s rolls %s to %.1f° at key %.2f (limit ±%.1f°)", p.Name, n.Name, deg, keyVal, opts.MaxHeadRollDeg),
					})
				}
			}
		}

		// Tendon coupling check across sibling fingers per side.
		reportedTendon := map[string]bool{}
		var keys []sideFingerKey
		for sk := range fingerAngles {
			keys = append(keys, sk)
		}
		sort.Slice(keys, func(i, j int) bool {
			if keys[i].side != keys[j].side {
				return keys[i].side < keys[j].side
			}
			return keys[i].ki < keys[j].ki
		})
		for _, sk := range keys {
			ang := fingerAngles[sk]
			pairs := [][2]string{{"middle", "ring"}, {"ring", "pinky"}}
			for _, pr := range pairs {
				a, okA := ang[pr[0]]
				b, okB := ang[pr[1]]
				if !okA || !okB {
					continue
				}
				diff := math.Abs(a - b)
				rk := sk.side + ":" + pr[0] + "-" + pr[1]
				if diff > opts.MaxTendonDiffDeg && !reportedTendon[rk] {
					reportedTendon[rk] = true
					report.Issues = append(report.Issues, StructuralIssue{
						Rule: "rom_finger_tendon_violation", Severity: "error",
						Parameter: p.Name, Part: fmt.Sprintf("%s_%s_%s", pr[0], pr[1], sk.side),
						Value: math.Round(diff*10) / 10, Limit: opts.MaxTendonDiffDeg,
						Detail: fmt.Sprintf("%s sibling fingers %s (%.1f°) and %s (%.1f°) diverge by %.1f° on side %s (limit %.1f°)",
							p.Name, pr[0], a, pr[1], b, diff, sk.side, opts.MaxTendonDiffDeg),
					})
				}
			}
		}
	}

	errCount := 0
	for _, iss := range report.Issues {
		if iss.Severity == "error" {
			errCount++
		}
	}
	report.Passed = errCount == 0
	report.Summary = fmt.Sprintf("checked %d params: %d ROM issues (%d errors)", report.CheckedParams, len(report.Issues), errCount)
	return report, nil
}
