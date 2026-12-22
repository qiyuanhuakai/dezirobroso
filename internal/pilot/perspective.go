package pilot

import (
	"fmt"
	"math"
	"sort"
)

const (
	Perspective1Pt = "1pt"
	Perspective2Pt = "2pt"
	Perspective3Pt = "3pt"

	PlaneGround    = "ground"
	PlaneLeftWall  = "left-wall"
	PlaneRightWall = "right-wall"
	PlaneCeiling   = "ceiling"

	DefaultPerspectiveDivisions = 12
	MinPerspectiveDivisions     = 2
	MaxPerspectiveDivisions     = 128

	maxPerspectiveCoord = PathCoordinateLimit * 8
)

// PerspectiveSpec defines a 1-point, 2-point, or 3-point linear perspective
// guide system with a horizon line and up to three vanishing points.
type PerspectiveSpec struct {
	Kind          string      `json:"kind"`
	HorizonY      float64     `json:"horizon_y"`
	VP1           [2]float64  `json:"vp1"`
	VP2           *[2]float64 `json:"vp2,omitempty"`
	VP3           *[2]float64 `json:"vp3,omitempty"`
	GridDivisions int         `json:"grid_divisions,omitempty"`
	Color         string      `json:"color,omitempty"`
	Opacity       *uint16     `json:"opacity_q16,omitempty"`
}

// PlaneProjectionSpec specifies a rectangular plane in perspective space to be
// projected onto a 4-corner WarpPerspective destination quad [TL, TR, BR, BL].
type PlaneProjectionSpec struct {
	Plane   string  `json:"plane"`
	OriginX float64 `json:"origin_x,omitempty"`
	OriginY float64 `json:"origin_y,omitempty"`
	Width   float64 `json:"width_px,omitempty"`
	Depth   float64 `json:"depth_px,omitempty"`
	Height  float64 `json:"height_px,omitempty"`
}

// Clone returns a deep copy of s.
func (s *PerspectiveSpec) Clone() *PerspectiveSpec {
	if s == nil {
		return nil
	}
	cp := *s
	if s.VP2 != nil {
		v := *s.VP2
		cp.VP2 = &v
	}
	if s.VP3 != nil {
		v := *s.VP3
		cp.VP3 = &v
	}
	if s.Opacity != nil {
		v := *s.Opacity
		cp.Opacity = &v
	}
	return &cp
}

// Equal reports whether two PerspectiveSpecs are structurally and numerically identical.
func (s *PerspectiveSpec) Equal(other *PerspectiveSpec) bool {
	if s == nil || other == nil {
		return s == other
	}
	if s.Kind != other.Kind || s.HorizonY != other.HorizonY || s.VP1 != other.VP1 ||
		s.GridDivisions != other.GridDivisions || s.Color != other.Color {
		return false
	}
	if (s.VP2 == nil) != (other.VP2 == nil) {
		return false
	}
	if s.VP2 != nil && *s.VP2 != *other.VP2 {
		return false
	}
	if (s.VP3 == nil) != (other.VP3 == nil) {
		return false
	}
	if s.VP3 != nil && *s.VP3 != *other.VP3 {
		return false
	}
	if (s.Opacity == nil) != (other.Opacity == nil) {
		return false
	}
	if s.Opacity != nil && *s.Opacity != *other.Opacity {
		return false
	}
	return true
}

func perspFiniteCoord(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && math.Abs(v) <= maxPerspectiveCoord
}

// Validate checks perspective kind, vanishing point configuration, grid
// divisions, and optional color styling.
func (s *PerspectiveSpec) Validate() error {
	if s == nil {
		return nil
	}
	if !perspFiniteCoord(s.HorizonY) {
		return fmt.Errorf("perspective horizon_y out of range")
	}
	if !perspFiniteCoord(s.VP1[0]) || !perspFiniteCoord(s.VP1[1]) {
		return fmt.Errorf("perspective vp1 out of range")
	}
	if s.VP2 != nil && (!perspFiniteCoord(s.VP2[0]) || !perspFiniteCoord(s.VP2[1])) {
		return fmt.Errorf("perspective vp2 out of range")
	}
	if s.VP3 != nil && (!perspFiniteCoord(s.VP3[0]) || !perspFiniteCoord(s.VP3[1])) {
		return fmt.Errorf("perspective vp3 out of range")
	}
	if s.GridDivisions != 0 && (s.GridDivisions < MinPerspectiveDivisions || s.GridDivisions > MaxPerspectiveDivisions) {
		return fmt.Errorf("perspective grid_divisions must be 0 or in [%d, %d], got %d",
			MinPerspectiveDivisions, MaxPerspectiveDivisions, s.GridDivisions)
	}
	if s.Color != "" {
		if _, err := parseColor(s.Color); err != nil {
			return fmt.Errorf("perspective color: %w", err)
		}
	}

	switch s.Kind {
	case Perspective1Pt:
		if s.VP2 != nil || s.VP3 != nil {
			return fmt.Errorf("1pt perspective does not accept vp2 or vp3")
		}
	case Perspective2Pt:
		if s.VP2 == nil {
			return fmt.Errorf("2pt perspective requires vp2")
		}
		if s.VP3 != nil {
			return fmt.Errorf("2pt perspective does not accept vp3")
		}
		if math.Hypot(s.VP2[0]-s.VP1[0], s.VP2[1]-s.VP1[1]) < 1e-3 {
			return fmt.Errorf("2pt perspective requires distinct vp1 and vp2")
		}
	case Perspective3Pt:
		if s.VP2 == nil || s.VP3 == nil {
			return fmt.Errorf("3pt perspective requires both vp2 and vp3")
		}
		d12 := math.Hypot(s.VP2[0]-s.VP1[0], s.VP2[1]-s.VP1[1])
		if d12 < 1e-3 {
			return fmt.Errorf("3pt perspective requires distinct vp1 and vp2")
		}
		cross := (s.VP2[0]-s.VP1[0])*(s.VP3[1]-s.VP1[1]) - (s.VP2[1]-s.VP1[1])*(s.VP3[0]-s.VP1[0])
		if math.Abs(cross)/d12 < 1e-3 {
			return fmt.Errorf("3pt perspective requires vp3 not collinear with vp1 and vp2")
		}
	default:
		return fmt.Errorf("unsupported perspective kind %q", s.Kind)
	}
	return nil
}

// Transform returns a deep copy of s with its horizon and vanishing points
// mapped by (x, y) -> (x*sx + dx, y*sy + dy).
func (s *PerspectiveSpec) Transform(dx, dy, sx, sy float64) *PerspectiveSpec {
	if s == nil {
		return nil
	}
	out := s.Clone()
	out.HorizonY = out.HorizonY*sy + dy
	out.VP1 = [2]float64{out.VP1[0]*sx + dx, out.VP1[1]*sy + dy}
	if out.VP2 != nil {
		p := [2]float64{out.VP2[0]*sx + dx, out.VP2[1]*sy + dy}
		out.VP2 = &p
	}
	if out.VP3 != nil {
		p := [2]float64{out.VP3[0]*sx + dx, out.VP3[1]*sy + dy}
		out.VP3 = &p
	}
	return out
}

// ProjectPlaneQuad computes the exact 4-corner perspective destination quad
// [TL, TR, BR, BL] for proj under spec using ray intersections toward
// VP1/VP2/VP3. The returned quad is strictly convex and plugs directly into
// WarpSpec{Kind: WarpPerspective, DstQuad: quad}.
func ProjectPlaneQuad(spec *PerspectiveSpec, proj PlaneProjectionSpec, canvasW, canvasH int) ([][2]float64, error) {
	if spec == nil {
		return nil, fmt.Errorf("perspective spec is nil")
	}
	if err := spec.Validate(); err != nil {
		return nil, err
	}
	if canvasW <= 0 || canvasH <= 0 {
		return nil, fmt.Errorf("canvas dimensions must be positive, got %dx%d", canvasW, canvasH)
	}
	switch proj.Plane {
	case PlaneGround, PlaneLeftWall, PlaneRightWall, PlaneCeiling:
	default:
		return nil, fmt.Errorf("unsupported projection plane %q", proj.Plane)
	}
	if !perspFiniteCoord(proj.OriginX) || !perspFiniteCoord(proj.OriginY) {
		return nil, fmt.Errorf("plane projection origin out of range")
	}
	for _, pair := range []struct {
		name string
		val  float64
	}{
		{"width_px", proj.Width},
		{"depth_px", proj.Depth},
		{"height_px", proj.Height},
	} {
		if math.IsNaN(pair.val) || math.IsInf(pair.val, 0) || pair.val < 0 || pair.val > maxPerspectiveCoord {
			return nil, fmt.Errorf("plane projection %s must be finite and non-negative", pair.name)
		}
	}

	fw, fh := float64(canvasW), float64(canvasH)
	focal := math.Hypot(fw, fh) * 0.5
	w := proj.Width
	if w == 0 {
		w = fw * 0.5
	}
	d := proj.Depth
	if d == 0 {
		d = min(fw, fh) * 0.45
	}
	h := proj.Height
	if h == 0 {
		h = fh * 0.5
	}

	hasOrigin := proj.OriginX != 0 || proj.OriginY != 0
	tDepth := perspRecessionT(d, focal)
	tWidth := perspRecessionT(w, focal)
	tHeight := perspRecessionT(h, focal)

	var quad [][2]float64
	var err error

	switch spec.Kind {
	case Perspective1Pt:
		quad, err = projectPlane1Pt(spec.VP1, proj, hasOrigin, fw, fh, w, h, tDepth)
	case Perspective2Pt:
		vpL, vpR := perspOrderLR(spec.VP1, *spec.VP2)
		quad, err = projectPlane2Pt(vpL, vpR, proj, hasOrigin, fw, fh, h, tWidth, tDepth)
	case Perspective3Pt:
		vpL, vpR := perspOrderLR(spec.VP1, *spec.VP2)
		vpV := *spec.VP3
		quad, err = projectPlane3Pt(vpL, vpR, vpV, spec.HorizonY, proj, hasOrigin, fw, fh, tWidth, tDepth, tHeight)
	}
	if err != nil {
		return nil, err
	}

	for i, pt := range quad {
		if !finiteCoord(pt[0]) || !finiteCoord(pt[1]) {
			return nil, fmt.Errorf("projected quad corner %d exceeds coordinate limit", i)
		}
	}
	if !warpQuadStrictlyConvex(quad) {
		return nil, fmt.Errorf("projected %s plane quad is degenerate or non-convex", proj.Plane)
	}
	if _, _, ok := warpSolveUnitToQuadHomography(quad); !ok {
		return nil, fmt.Errorf("projected %s plane quad produces a singular homography", proj.Plane)
	}
	return quad, nil
}

func perspRecessionT(dist, focal float64) float64 {
	t := dist / (dist + focal)
	if t < 0.02 {
		return 0.02
	}
	if t > 0.92 {
		return 0.92
	}
	return t
}

func perspLerp(a, b [2]float64, t float64) [2]float64 {
	return [2]float64{
		a[0] + (b[0]-a[0])*t,
		a[1] + (b[1]-a[1])*t,
	}
}

func perspOrderLR(a, b [2]float64) (left, right [2]float64) {
	if a[0] <= b[0] {
		return a, b
	}
	return b, a
}

// perspIntersectLines returns the intersection of infinite lines (a1->a2) and (b1->b2).
func perspIntersectLines(a1, a2, b1, b2 [2]float64) ([2]float64, bool) {
	dx1, dy1 := a2[0]-a1[0], a2[1]-a1[1]
	dx2, dy2 := b2[0]-b1[0], b2[1]-b1[1]
	denom := dx1*dy2 - dy1*dx2
	if math.Abs(denom) < 1e-9 {
		return [2]float64{}, false
	}
	t := ((b1[0]-a1[0])*dy2 - (b1[1]-a1[1])*dx2) / denom
	return [2]float64{a1[0] + t*dx1, a1[1] + t*dy1}, true
}

func projectPlane1Pt(vp [2]float64, proj PlaneProjectionSpec, hasOrigin bool, fw, fh, w, h, tDepth float64) ([][2]float64, error) {
	ox, oy := proj.OriginX, proj.OriginY
	switch proj.Plane {
	case PlaneGround:
		if !hasOrigin {
			ox = (fw - w) * 0.5
			oy = fh * 0.85
			if oy <= vp[1]+10 {
				oy = vp[1] + max(fh*0.35, 60)
			}
		}
		if oy <= vp[1]+1e-3 {
			return nil, fmt.Errorf("1pt ground plane origin_y (%g) must be below vanishing point y (%g)", oy, vp[1])
		}
		bl := [2]float64{ox, oy}
		br := [2]float64{ox + w, oy}
		tl := perspLerp(bl, vp, tDepth)
		tr := perspLerp(br, vp, tDepth)
		return [][2]float64{tl, tr, br, bl}, nil

	case PlaneCeiling:
		if !hasOrigin {
			ox = (fw - w) * 0.5
			oy = fh * 0.15
			if oy >= vp[1]-10 {
				oy = vp[1] - max(fh*0.35, 60)
			}
		}
		if oy >= vp[1]-1e-3 {
			return nil, fmt.Errorf("1pt ceiling plane origin_y (%g) must be above vanishing point y (%g)", oy, vp[1])
		}
		tl := [2]float64{ox, oy}
		tr := [2]float64{ox + w, oy}
		bl := perspLerp(tl, vp, tDepth)
		br := perspLerp(tr, vp, tDepth)
		return [][2]float64{tl, tr, br, bl}, nil

	case PlaneLeftWall:
		if !hasOrigin {
			ox = fw * 0.12
			if ox >= vp[0]-10 {
				ox = vp[0] - max(fw*0.35, 60)
			}
			oy = (fh - h) * 0.5
		}
		if ox >= vp[0]-1e-3 {
			return nil, fmt.Errorf("1pt left-wall origin_x (%g) must be left of vanishing point x (%g)", ox, vp[0])
		}
		tl := [2]float64{ox, oy}
		bl := [2]float64{ox, oy + h}
		tr := perspLerp(tl, vp, tDepth)
		br := perspLerp(bl, vp, tDepth)
		return [][2]float64{tl, tr, br, bl}, nil

	case PlaneRightWall:
		if !hasOrigin {
			ox = fw * 0.88
			if ox <= vp[0]+10 {
				ox = vp[0] + max(fw*0.35, 60)
			}
			oy = (fh - h) * 0.5
		}
		if ox <= vp[0]+1e-3 {
			return nil, fmt.Errorf("1pt right-wall origin_x (%g) must be right of vanishing point x (%g)", ox, vp[0])
		}
		tr := [2]float64{ox, oy}
		br := [2]float64{ox, oy + h}
		tl := perspLerp(tr, vp, tDepth)
		bl := perspLerp(br, vp, tDepth)
		return [][2]float64{tl, tr, br, bl}, nil
	}
	return nil, fmt.Errorf("unsupported projection plane %q", proj.Plane)
}

func projectHorizontal2Pt(vpL, vpR [2]float64, plane string, ox, oy float64, hasOrigin bool, fw, fh, tL, tR float64) ([][2]float64, error) {
	// Evaluate horizon Y at a given x along the line vpL -> vpR.
	horizonAt := func(x float64) float64 {
		dx := vpR[0] - vpL[0]
		if math.Abs(dx) < 1e-6 {
			return 0.5 * (vpL[1] + vpR[1])
		}
		return vpL[1] + (vpR[1]-vpL[1])*((x-vpL[0])/dx)
	}

	if !hasOrigin {
		ox = fw * 0.5
		hy := horizonAt(ox)
		if plane == PlaneGround {
			oy = fh * 0.85
			if oy <= hy+10 {
				oy = hy + max(fh*0.35, 60)
			}
		} else {
			oy = fh * 0.15
			if oy >= hy-10 {
				oy = hy - max(fh*0.35, 60)
			}
		}
	}

	p0 := [2]float64{ox, oy}
	cross := (vpR[0]-vpL[0])*(p0[1]-vpL[1]) - (vpR[1]-vpL[1])*(p0[0]-vpL[0])
	if plane == PlaneGround && cross <= 1e-3 {
		return nil, fmt.Errorf("ground plane origin (%g, %g) must lie below the horizon line", ox, oy)
	}
	if plane == PlaneCeiling && cross >= -1e-3 {
		return nil, fmt.Errorf("ceiling plane origin (%g, %g) must lie above the horizon line", ox, oy)
	}

	pL := perspLerp(p0, vpL, tL)
	pR := perspLerp(p0, vpR, tR)
	pF, ok := perspIntersectLines(pL, vpR, pR, vpL)
	if !ok {
		return nil, fmt.Errorf("failed to intersect vanishing rays for %s plane", plane)
	}

	if plane == PlaneGround {
		// TL=pL, TR=pF, BR=pR, BL=p0: u increases toward vpR (+X), v increases toward viewer (+Y).
		return [][2]float64{pL, pF, pR, p0}, nil
	}
	// PlaneCeiling: TL=p0, TR=pR, BR=pF, BL=pL: u increases toward vpR (+X), v increases downward (+Y).
	return [][2]float64{p0, pR, pF, pL}, nil
}

func projectPlane2Pt(vpL, vpR [2]float64, proj PlaneProjectionSpec, hasOrigin bool, fw, fh, h, tWidth, tDepth float64) ([][2]float64, error) {
	switch proj.Plane {
	case PlaneGround, PlaneCeiling:
		return projectHorizontal2Pt(vpL, vpR, proj.Plane, proj.OriginX, proj.OriginY, hasOrigin, fw, fh, tWidth, tDepth)

	case PlaneLeftWall, PlaneRightWall:
		vp := vpL
		if proj.Plane == PlaneRightWall {
			vp = vpR
		}
		ox, oy := proj.OriginX, proj.OriginY
		if !hasOrigin {
			ox = fw * 0.5
			if math.Abs(ox-vp[0]) < 10 {
				if proj.Plane == PlaneLeftWall {
					ox = vp[0] + max(fw*0.35, 60)
				} else {
					ox = vp[0] - max(fw*0.35, 60)
				}
			}
			oy = (fh - h) * 0.5
		}
		if math.Abs(ox-vp[0]) < 1e-3 {
			return nil, fmt.Errorf("2pt %s origin_x (%g) coincides with vanishing point x (%g)", proj.Plane, ox, vp[0])
		}
		nearTop := [2]float64{ox, oy}
		nearBot := [2]float64{ox, oy + h}
		farTop := perspLerp(nearTop, vp, tDepth)
		farBot := perspLerp(nearBot, vp, tDepth)
		if ox > vp[0] {
			// Recedes leftward: far edge is on the left, near edge on the right.
			return [][2]float64{farTop, nearTop, nearBot, farBot}, nil
		}
		// Recedes rightward: near edge is on the left, far edge on the right.
		return [][2]float64{nearTop, farTop, farBot, nearBot}, nil
	}
	return nil, fmt.Errorf("unsupported projection plane %q", proj.Plane)
}

func projectPlane3Pt(vpL, vpR, vpV [2]float64, horizonY float64, proj PlaneProjectionSpec, hasOrigin bool, fw, fh, tWidth, tDepth, tHeight float64) ([][2]float64, error) {
	switch proj.Plane {
	case PlaneGround, PlaneCeiling:
		return projectHorizontal2Pt(vpL, vpR, proj.Plane, proj.OriginX, proj.OriginY, hasOrigin, fw, fh, tWidth, tDepth)

	case PlaneLeftWall, PlaneRightWall:
		vpH := vpL
		if proj.Plane == PlaneRightWall {
			vpH = vpR
		}
		ox, oy := proj.OriginX, proj.OriginY
		if !hasOrigin {
			ox = fw * 0.5
			if vpV[1] > horizonY {
				// Bird's-eye (nadir VP3 below horizon): anchor near top, recede down toward VP3.
				oy = fh * 0.22
			} else {
				// Worm's-eye (zenith VP3 above horizon): anchor near bottom, recede up toward VP3.
				oy = fh * 0.78
			}
		}
		p0 := [2]float64{ox, oy}
		// Ensure p0 is not collinear with (vpH, vpV).
		dHV := math.Hypot(vpV[0]-vpH[0], vpV[1]-vpH[1])
		cross := (vpV[0]-vpH[0])*(p0[1]-vpH[1]) - (vpV[1]-vpH[1])*(p0[0]-vpH[0])
		if dHV < 1e-6 || math.Abs(cross)/dHV < 1e-3 {
			return nil, fmt.Errorf("3pt %s origin (%g, %g) is collinear with vanishing points", proj.Plane, ox, oy)
		}

		pH := perspLerp(p0, vpH, tDepth)
		pV := perspLerp(p0, vpV, tHeight)
		pF, ok := perspIntersectLines(pH, vpV, pV, vpH)
		if !ok {
			return nil, fmt.Errorf("failed to intersect 3pt vanishing rays for %s", proj.Plane)
		}

		// Pair the two horizontal edges (p0, pH) and (pV, pF) into top vs bottom,
		// and order left-to-right so quad is [TL, TR, BR, BL] with CW winding.
		topA, topB := p0, pH
		botA, botB := pV, pF
		if (pV[1] + pF[1]) < (p0[1] + pH[1]) {
			topA, topB = pV, pF
			botA, botB = p0, pH
		}
		if (topA[0] + botA[0]) <= (topB[0] + botB[0]) {
			return [][2]float64{topA, topB, botB, botA}, nil
		}
		return [][2]float64{topB, topA, botA, botB}, nil
	}
	return nil, fmt.Errorf("unsupported projection plane %q", proj.Plane)
}

// CompilePerspectiveGridPath generates crisp vector perspective guide rays and
// the horizon line clipped to [0, canvasW] x [0, canvasH] as an SVG path.
func CompilePerspectiveGridPath(spec *PerspectiveSpec, canvasW, canvasH int) (string, error) {
	if spec == nil {
		return "", fmt.Errorf("perspective spec is nil")
	}
	if err := spec.Validate(); err != nil {
		return "", err
	}
	if canvasW <= 0 || canvasH <= 0 {
		return "", fmt.Errorf("canvas dimensions must be positive, got %dx%d", canvasW, canvasH)
	}

	fw, fh := float64(canvasW), float64(canvasH)
	divs := spec.GridDivisions
	if divs == 0 {
		divs = DefaultPerspectiveDivisions
	}

	var out EditablePath
	emitClippedLine := func(x0, y0, x1, y1 float64) {
		cx0, cy0, cx1, cy1, ok := perspClipSegment(x0, y0, x1, y1, 0, 0, fw, fh)
		if !ok || math.Hypot(cx1-cx0, cy1-cy0) < 1e-4 {
			return
		}
		out = append(out,
			PathCommand{Kind: "M", Points: []PathPoint{{X: float32(cx0), Y: float32(cy0)}}},
			PathCommand{Kind: "L", Points: []PathPoint{{X: float32(cx1), Y: float32(cy1)}}},
		)
	}

	// 1. Horizon line.
	if spec.Kind == Perspective1Pt {
		if spec.HorizonY >= 0 && spec.HorizonY <= fh {
			emitClippedLine(0, spec.HorizonY, fw, spec.HorizonY)
		}
	} else {
		// Horizon runs through VP1 and VP2 (exact horizontal when VP1.y == VP2.y).
		dx := spec.VP2[0] - spec.VP1[0]
		dy := spec.VP2[1] - spec.VP1[1]
		l := math.Hypot(dx, dy)
		if l > 1e-6 {
			reach := math.Hypot(fw, fh)*2 + math.Hypot(spec.VP1[0], spec.VP1[1]) + math.Hypot(spec.VP2[0], spec.VP2[1])
			ux, uy := dx/l, dy/l
			mx, my := 0.5*(spec.VP1[0]+spec.VP2[0]), 0.5*(spec.VP1[1]+spec.VP2[1])
			emitClippedLine(mx-ux*reach, my-uy*reach, mx+ux*reach, my+uy*reach)
		}
	}

	// 2. Converging guide rays from each vanishing point.
	vps := [][2]float64{spec.VP1}
	if spec.VP2 != nil {
		vps = append(vps, *spec.VP2)
	}
	if spec.VP3 != nil {
		vps = append(vps, *spec.VP3)
	}

	for _, vp := range vps {
		inside := vp[0] >= 0 && vp[0] <= fw && vp[1] >= 0 && vp[1] <= fh
		reach := math.Hypot(fw, fh)*2 + math.Hypot(vp[0]-fw*0.5, vp[1]-fh*0.5)
		if inside {
			step := 2 * math.Pi / float64(divs)
			for i := range divs {
				ang := float64(i) * step
				sinA, cosA := math.Sincos(ang)
				emitClippedLine(vp[0], vp[1], vp[0]+cosA*reach, vp[1]+sinA*reach)
			}
			continue
		}

		// VP lies outside the canvas: distribute rays across the exact angular
		// cone subtended by the 4 canvas corners from vp.
		corners := [4][2]float64{{0, 0}, {fw, 0}, {fw, fh}, {0, fh}}
		angles := make([]float64, 4)
		for i, c := range corners {
			angles[i] = math.Atan2(c[1]-vp[1], c[0]-vp[0])
		}
		sort.Float64s(angles)
		// Find largest circular gap to unwrap the minimal angular interval.
		maxGap := -1.0
		gapIdx := 0
		for i := range 4 {
			next := angles[(i+1)%4]
			if i == 3 {
				next += 2 * math.Pi
			}
			if g := next - angles[i]; g > maxGap {
				maxGap = g
				gapIdx = i
			}
		}
		startAng := angles[(gapIdx+1)%4]
		span := 2*math.Pi - maxGap
		if span <= 1e-6 {
			continue
		}
		for i := range divs {
			frac := (float64(i) + 0.5) / float64(divs)
			ang := startAng + frac*span
			sinA, cosA := math.Sincos(ang)
			emitClippedLine(vp[0], vp[1], vp[0]+cosA*reach, vp[1]+sinA*reach)
		}
	}

	if len(out) == 0 {
		return "", fmt.Errorf("perspective grid produced no visible segments on %dx%d canvas", canvasW, canvasH)
	}
	return out.String(), nil
}

// perspClipSegment performs Liang-Barsky clipping of (x0,y0)-(x1,y1) against [minX,maxX]x[minY,maxY].
func perspClipSegment(x0, y0, x1, y1, minX, minY, maxX, maxY float64) (float64, float64, float64, float64, bool) {
	dx, dy := x1-x0, y1-y0
	t0, t1 := 0.0, 1.0
	clip := func(p, q float64) bool {
		if math.Abs(p) < 1e-12 {
			return q >= 0
		}
		r := q / p
		if p < 0 {
			if r > t1 {
				return false
			}
			if r > t0 {
				t0 = r
			}
		} else {
			if r < t0 {
				return false
			}
			if r < t1 {
				t1 = r
			}
		}
		return true
	}
	if !clip(-dx, x0-minX) || !clip(dx, maxX-x0) || !clip(-dy, y0-minY) || !clip(dy, maxY-y0) {
		return 0, 0, 0, 0, false
	}
	if t1 < t0 {
		return 0, 0, 0, 0, false
	}
	return x0 + t0*dx, y0 + t0*dy, x0 + t1*dx, y0 + t1*dy, true
}
