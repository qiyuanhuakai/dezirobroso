package pilot

import (
	"context"
	"fmt"
	"image"
	"math"
	"slices"
)

const (
	WarpPerspective = "perspective"
	WarpLattice     = "lattice"
	MinWarpGrid     = 2
	MaxWarpGrid     = 8
)

// WarpSpec defines a non-linear perspective homography or bicubic Catmull-Rom
// lattice/cage deformation mapping SrcRect (defaulting to the canvas bounds
// when nil) to DstQuad or a Cols x Rows grid of destination control Points.
type WarpSpec struct {
	Kind    string       `json:"kind"`
	SrcRect *[4]float64  `json:"src_rect,omitempty"`
	DstQuad [][2]float64 `json:"dst_quad,omitempty"`
	Cols    int          `json:"cols,omitempty"`
	Rows    int          `json:"rows,omitempty"`
	Points  [][2]float64 `json:"points,omitempty"`
}

// Clone returns a deep copy of w.
func (w *WarpSpec) Clone() *WarpSpec {
	if w == nil {
		return nil
	}
	cp := *w
	if w.SrcRect != nil {
		r := *w.SrcRect
		cp.SrcRect = &r
	}
	if w.DstQuad != nil {
		cp.DstQuad = slices.Clone(w.DstQuad)
	}
	if w.Points != nil {
		cp.Points = slices.Clone(w.Points)
	}
	return &cp
}

// Equal reports whether two WarpSpecs are structurally and numerically identical.
func (w *WarpSpec) Equal(other *WarpSpec) bool {
	if w == nil || other == nil {
		return w == other
	}
	if w.Kind != other.Kind || w.Cols != other.Cols || w.Rows != other.Rows {
		return false
	}
	if (w.SrcRect == nil) != (other.SrcRect == nil) {
		return false
	}
	if w.SrcRect != nil && *w.SrcRect != *other.SrcRect {
		return false
	}
	return slices.Equal(w.DstQuad, other.DstQuad) && slices.Equal(w.Points, other.Points)
}

// Validate checks warp kind, optional SrcRect, DstQuad convexity/invertibility,
// and lattice grid dimensions and point counts.
func (w *WarpSpec) Validate() error {
	if w == nil {
		return nil
	}
	if w.SrcRect != nil {
		r := *w.SrcRect
		if !finiteCoord(r[0]) || !finiteCoord(r[1]) ||
			math.IsNaN(r[2]) || math.IsInf(r[2], 0) || r[2] <= 0 ||
			math.IsNaN(r[3]) || math.IsInf(r[3], 0) || r[3] <= 0 ||
			!finiteCoord(r[0]+r[2]) || !finiteCoord(r[1]+r[3]) {
			return fmt.Errorf("warp src_rect must have finite coordinates and positive dimensions")
		}
	}
	switch w.Kind {
	case WarpPerspective:
		if len(w.DstQuad) != 4 {
			return fmt.Errorf("perspective warp requires exactly 4 dst_quad corners, got %d", len(w.DstQuad))
		}
		if w.Cols != 0 || w.Rows != 0 || len(w.Points) != 0 {
			return fmt.Errorf("perspective warp does not support cols, rows, or lattice points")
		}
		for i, pt := range w.DstQuad {
			if !finiteCoord(pt[0]) || !finiteCoord(pt[1]) {
				return fmt.Errorf("perspective warp dst_quad[%d] out of range", i)
			}
		}
		if !warpQuadStrictlyConvex(w.DstQuad) {
			return fmt.Errorf("perspective warp dst_quad must be strictly convex and non-degenerate")
		}
		if _, _, ok := warpSolveUnitToQuadHomography(w.DstQuad); !ok {
			return fmt.Errorf("perspective warp dst_quad produces a singular homography")
		}
		return nil

	case WarpLattice:
		if len(w.DstQuad) != 0 {
			return fmt.Errorf("lattice warp does not support dst_quad")
		}
		if w.Cols < MinWarpGrid || w.Cols > MaxWarpGrid || w.Rows < MinWarpGrid || w.Rows > MaxWarpGrid {
			return fmt.Errorf("lattice warp requires cols and rows in [%d, %d], got %dx%d",
				MinWarpGrid, MaxWarpGrid, w.Cols, w.Rows)
		}
		want := w.Cols * w.Rows
		if len(w.Points) != want {
			return fmt.Errorf("lattice warp requires %d control points (%dx%d), got %d",
				want, w.Cols, w.Rows, len(w.Points))
		}
		for i, pt := range w.Points {
			if !finiteCoord(pt[0]) || !finiteCoord(pt[1]) {
				return fmt.Errorf("lattice warp point[%d] out of range", i)
			}
		}
		return nil

	default:
		return fmt.Errorf("unsupported warp kind %q", w.Kind)
	}
}

func (w *WarpSpec) effectiveRect(defaultRect [4]float64) [4]float64 {
	if w != nil && w.SrcRect != nil {
		return *w.SrcRect
	}
	return defaultRect
}

type preparedWarp struct {
	spec *WarpSpec
	rect [4]float64

	// Perspective matrices: H maps unit square (u,v) -> (dx,dy); Hinv maps (dx,dy) -> (u,v).
	h    [9]float64
	hInv [9]float64

	// Lattice precomputed destination bounding box & per-cell quads for fast initial guesses.
	dstMinX, dstMinY float64
	dstMaxX, dstMaxY float64
	cells            []warpLatticeCell
}

type warpLatticeCell struct {
	ci, cj             int
	p00, p10, p11, p01 [2]float64
	minX, minY         float64
	maxX, maxY         float64
}

func prepareWarp(w *WarpSpec, defaultRect [4]float64) (*preparedWarp, error) {
	if w == nil {
		return nil, fmt.Errorf("warp spec is nil")
	}
	if err := w.Validate(); err != nil {
		return nil, err
	}
	rect := w.effectiveRect(defaultRect)
	if math.IsNaN(rect[0]) || math.IsInf(rect[0], 0) ||
		math.IsNaN(rect[1]) || math.IsInf(rect[1], 0) ||
		math.IsNaN(rect[2]) || math.IsInf(rect[2], 0) || rect[2] <= 0 ||
		math.IsNaN(rect[3]) || math.IsInf(rect[3], 0) || rect[3] <= 0 {
		return nil, fmt.Errorf("warp source rectangle must have positive finite dimensions")
	}
	pw := &preparedWarp{spec: w, rect: rect}
	switch w.Kind {
	case WarpPerspective:
		h, hInv, ok := warpSolveUnitToQuadHomography(w.DstQuad)
		if !ok {
			return nil, fmt.Errorf("perspective warp homography is singular")
		}
		pw.h = h
		pw.hInv = hInv
		pw.dstMinX, pw.dstMaxX = w.DstQuad[0][0], w.DstQuad[0][0]
		pw.dstMinY, pw.dstMaxY = w.DstQuad[0][1], w.DstQuad[0][1]
		for _, pt := range w.DstQuad[1:] {
			pw.dstMinX = min(pw.dstMinX, pt[0])
			pw.dstMaxX = max(pw.dstMaxX, pt[0])
			pw.dstMinY = min(pw.dstMinY, pt[1])
			pw.dstMaxY = max(pw.dstMaxY, pt[1])
		}
	case WarpLattice:
		pw.dstMinX, pw.dstMaxX = w.Points[0][0], w.Points[0][0]
		pw.dstMinY, pw.dstMaxY = w.Points[0][1], w.Points[0][1]
		for _, pt := range w.Points[1:] {
			pw.dstMinX = min(pw.dstMinX, pt[0])
			pw.dstMaxX = max(pw.dstMaxX, pt[0])
			pw.dstMinY = min(pw.dstMinY, pt[1])
			pw.dstMaxY = max(pw.dstMaxY, pt[1])
		}
		// Pad bounding box conservatively to account for bicubic Catmull-Rom overshoot.
		padX := max(4.0, (pw.dstMaxX-pw.dstMinX)*0.25)
		padY := max(4.0, (pw.dstMaxY-pw.dstMinY)*0.25)
		pw.dstMinX -= padX
		pw.dstMaxX += padX
		pw.dstMinY -= padY
		pw.dstMaxY += padY

		pw.cells = make([]warpLatticeCell, 0, (w.Rows-1)*(w.Cols-1))
		for ci := range w.Rows - 1 {
			for cj := range w.Cols - 1 {
				p00 := w.Points[ci*w.Cols+cj]
				p10 := w.Points[ci*w.Cols+cj+1]
				p11 := w.Points[(ci+1)*w.Cols+cj+1]
				p01 := w.Points[(ci+1)*w.Cols+cj]
				cMinX := min(min(p00[0], p10[0]), min(p11[0], p01[0]))
				cMaxX := max(max(p00[0], p10[0]), max(p11[0], p01[0]))
				cMinY := min(min(p00[1], p10[1]), min(p11[1], p01[1]))
				cMaxY := max(max(p00[1], p10[1]), max(p11[1], p01[1]))
				pw.cells = append(pw.cells, warpLatticeCell{
					ci: ci, cj: cj,
					p00: p00, p10: p10, p11: p11, p01: p01,
					minX: cMinX, minY: cMinY, maxX: cMaxX, maxY: cMaxY,
				})
			}
		}
	}
	return pw, nil
}

// Forward maps a document-space point (x, y) through w into warped destination
// coordinates.
func (w *WarpSpec) Forward(x, y float64, defaultRect [4]float64) (float64, float64) {
	if w == nil {
		return x, y
	}
	pw, err := prepareWarp(w, defaultRect)
	if err != nil {
		return x, y
	}
	return pw.forward(x, y)
}

func (pw *preparedWarp) forward(x, y float64) (float64, float64) {
	u := (x - pw.rect[0]) / pw.rect[2]
	v := (y - pw.rect[1]) / pw.rect[3]
	return pw.forwardUV(u, v)
}

func (pw *preparedWarp) forwardUV(u, v float64) (float64, float64) {
	switch pw.spec.Kind {
	case WarpPerspective:
		denom := pw.h[6]*u + pw.h[7]*v + pw.h[8]
		if math.Abs(denom) < 1e-12 {
			if denom < 0 {
				denom = -1e-12
			} else {
				denom = 1e-12
			}
		}
		dx := (pw.h[0]*u + pw.h[1]*v + pw.h[2]) / denom
		dy := (pw.h[3]*u + pw.h[4]*v + pw.h[5]) / denom
		return dx, dy
	case WarpLattice:
		dx, dy, _, _, _, _ := pw.evalLatticeAndJacobian(u, v)
		return dx, dy
	default:
		return pw.rect[0] + u*pw.rect[2], pw.rect[1] + v*pw.rect[3]
	}
}

// Inverse maps a warped destination coordinate (dx, dy) back to its source
// document coordinate (sx, sy). For perspective warps this uses the exact
// inverse homography; for lattice warps it uses a damped Newton-Raphson solver.
func (w *WarpSpec) Inverse(dx, dy float64, defaultRect [4]float64) (float64, float64, bool) {
	if w == nil {
		return dx, dy, true
	}
	pw, err := prepareWarp(w, defaultRect)
	if err != nil {
		return 0, 0, false
	}
	return pw.inverse(dx, dy, false, 0, 0)
}

func (pw *preparedWarp) inverse(dx, dy float64, hasHint bool, hintU, hintV float64) (float64, float64, bool) {
	switch pw.spec.Kind {
	case WarpPerspective:
		denom := pw.hInv[6]*dx + pw.hInv[7]*dy + pw.hInv[8]
		if math.Abs(denom) < 1e-12 {
			return 0, 0, false
		}
		u := (pw.hInv[0]*dx + pw.hInv[1]*dy + pw.hInv[2]) / denom
		v := (pw.hInv[3]*dx + pw.hInv[4]*dy + pw.hInv[5]) / denom
		// Reject points that crossed behind the projective vanishing line.
		if pw.h[6]*u+pw.h[7]*v+pw.h[8] <= 1e-9 {
			return 0, 0, false
		}
		return pw.rect[0] + u*pw.rect[2], pw.rect[1] + v*pw.rect[3], true

	case WarpLattice:
		u, v, ok := pw.inverseLatticeUV(dx, dy, hasHint, hintU, hintV)
		if !ok {
			return 0, 0, false
		}
		return pw.rect[0] + u*pw.rect[2], pw.rect[1] + v*pw.rect[3], true

	default:
		return dx, dy, true
	}
}

// WarpPath adaptively subdivides and warps an SVG path (supporting open and
// closed M/L/Q/C/A/Z contours) through w.
func (w *WarpSpec) WarpPath(pathData string, defaultRect [4]float64) (string, error) {
	if w == nil {
		return pathData, nil
	}
	pw, err := prepareWarp(w, defaultRect)
	if err != nil {
		return "", err
	}
	segments, err := parseContours(pathData, true)
	if err != nil {
		return "", err
	}
	if len(segments) == 0 {
		return pathData, nil
	}

	const warpFlatTol = 0.25
	const maxDepth = 7

	var out EditablePath
	var start, pen [2]float64

	emitPoint := func(kind string, x, y float64) error {
		if !validPathPoint(x, y) {
			return fmt.Errorf("warped path coordinates exceed ±%d px", PathCoordinateLimit)
		}
		out = append(out, PathCommand{Kind: kind, Points: []PathPoint{{X: float32(x), Y: float32(y)}}})
		return nil
	}

	var warpLine func(a, b, wa, wb [2]float64, depth int) error
	warpLine = func(a, b, wa, wb [2]float64, depth int) error {
		if depth < maxDepth {
			mx, my := 0.5*(a[0]+b[0]), 0.5*(a[1]+b[1])
			wmx, wmy := pw.forward(mx, my)
			wm := [2]float64{wmx, wmy}
			dMid := warpPointSegDist(wm, wa, wb)
			// Also sample quarter points on early levels to catch S-inflections.
			needSplit := dMid > warpFlatTol
			if !needSplit && depth < 2 {
				q1x, q1y := pw.forward(0.75*a[0]+0.25*b[0], 0.75*a[1]+0.25*b[1])
				q3x, q3y := pw.forward(0.25*a[0]+0.75*b[0], 0.25*a[1]+0.75*b[1])
				if warpPointSegDist([2]float64{q1x, q1y}, wa, wb) > warpFlatTol ||
					warpPointSegDist([2]float64{q3x, q3y}, wa, wb) > warpFlatTol {
					needSplit = true
				}
			}
			if needSplit {
				mid := [2]float64{mx, my}
				if err := warpLine(a, mid, wa, wm, depth+1); err != nil {
					return err
				}
				return warpLine(mid, b, wm, wb, depth+1)
			}
		}
		return emitPoint("L", wb[0], wb[1])
	}

	var warpQuad func(p0, p1, p2, w0, w2 [2]float64, depth int) error
	warpQuad = func(p0, p1, p2, w0, w2 [2]float64, depth int) error {
		if depth < maxDepth {
			m01 := [2]float64{0.5 * (p0[0] + p1[0]), 0.5 * (p0[1] + p1[1])}
			m12 := [2]float64{0.5 * (p1[0] + p2[0]), 0.5 * (p1[1] + p2[1])}
			mid := [2]float64{0.5 * (m01[0] + m12[0]), 0.5 * (m01[1] + m12[1])}
			wmx, wmy := pw.forward(mid[0], mid[1])
			wm := [2]float64{wmx, wmy}

			needSplit := warpPointSegDist(wm, w0, w2) > warpFlatTol
			if !needSplit && depth < 2 {
				q1 := [2]float64{evalQuad1D(p0[0], p1[0], p2[0], 0.25), evalQuad1D(p0[1], p1[1], p2[1], 0.25)}
				q3 := [2]float64{evalQuad1D(p0[0], p1[0], p2[0], 0.75), evalQuad1D(p0[1], p1[1], p2[1], 0.75)}
				wq1x, wq1y := pw.forward(q1[0], q1[1])
				wq3x, wq3y := pw.forward(q3[0], q3[1])
				if warpPointSegDist([2]float64{wq1x, wq1y}, w0, w2) > warpFlatTol ||
					warpPointSegDist([2]float64{wq3x, wq3y}, w0, w2) > warpFlatTol {
					needSplit = true
				}
			}
			if needSplit {
				if err := warpQuad(p0, m01, mid, w0, wm, depth+1); err != nil {
					return err
				}
				return warpQuad(mid, m12, p2, wm, w2, depth+1)
			}
		}
		return emitPoint("L", w2[0], w2[1])
	}

	var warpCube func(p0, p1, p2, p3, w0, w3 [2]float64, depth int) error
	warpCube = func(p0, p1, p2, p3, w0, w3 [2]float64, depth int) error {
		if depth < maxDepth {
			m01 := [2]float64{0.5 * (p0[0] + p1[0]), 0.5 * (p0[1] + p1[1])}
			m12 := [2]float64{0.5 * (p1[0] + p2[0]), 0.5 * (p1[1] + p2[1])}
			m23 := [2]float64{0.5 * (p2[0] + p3[0]), 0.5 * (p2[1] + p3[1])}
			m012 := [2]float64{0.5 * (m01[0] + m12[0]), 0.5 * (m01[1] + m12[1])}
			m123 := [2]float64{0.5 * (m12[0] + m23[0]), 0.5 * (m12[1] + m23[1])}
			mid := [2]float64{0.5 * (m012[0] + m123[0]), 0.5 * (m012[1] + m123[1])}
			wmx, wmy := pw.forward(mid[0], mid[1])
			wm := [2]float64{wmx, wmy}

			needSplit := warpPointSegDist(wm, w0, w3) > warpFlatTol
			if !needSplit && depth < 3 {
				q1 := [2]float64{evalCube1D(p0[0], p1[0], p2[0], p3[0], 0.25), evalCube1D(p0[1], p1[1], p2[1], p3[1], 0.25)}
				q3 := [2]float64{evalCube1D(p0[0], p1[0], p2[0], p3[0], 0.75), evalCube1D(p0[1], p1[1], p2[1], p3[1], 0.75)}
				wq1x, wq1y := pw.forward(q1[0], q1[1])
				wq3x, wq3y := pw.forward(q3[0], q3[1])
				if warpPointSegDist([2]float64{wq1x, wq1y}, w0, w3) > warpFlatTol ||
					warpPointSegDist([2]float64{wq3x, wq3y}, w0, w3) > warpFlatTol {
					needSplit = true
				}
			}
			if needSplit {
				if err := warpCube(p0, m01, m012, mid, w0, wm, depth+1); err != nil {
					return err
				}
				return warpCube(mid, m123, m23, p3, wm, w3, depth+1)
			}
		}
		return emitPoint("L", w3[0], w3[1])
	}

	var wPen, wStart [2]float64
	for _, seg := range segments {
		switch seg.kind {
		case "M":
			p := [2]float64{float64(seg.points[0].x), float64(seg.points[0].y)}
			wx, wy := pw.forward(p[0], p[1])
			if err := emitPoint("M", wx, wy); err != nil {
				return "", err
			}
			start, pen = p, p
			wStart, wPen = [2]float64{wx, wy}, [2]float64{wx, wy}
		case "L":
			p := [2]float64{float64(seg.points[0].x), float64(seg.points[0].y)}
			wx, wy := pw.forward(p[0], p[1])
			wp := [2]float64{wx, wy}
			if err := warpLine(pen, p, wPen, wp, 0); err != nil {
				return "", err
			}
			pen, wPen = p, wp
		case "Q":
			p1 := [2]float64{float64(seg.points[0].x), float64(seg.points[0].y)}
			p2 := [2]float64{float64(seg.points[1].x), float64(seg.points[1].y)}
			wx, wy := pw.forward(p2[0], p2[1])
			wp := [2]float64{wx, wy}
			if err := warpQuad(pen, p1, p2, wPen, wp, 0); err != nil {
				return "", err
			}
			pen, wPen = p2, wp
		case "C":
			p1 := [2]float64{float64(seg.points[0].x), float64(seg.points[0].y)}
			p2 := [2]float64{float64(seg.points[1].x), float64(seg.points[1].y)}
			p3 := [2]float64{float64(seg.points[2].x), float64(seg.points[2].y)}
			wx, wy := pw.forward(p3[0], p3[1])
			wp := [2]float64{wx, wy}
			if err := warpCube(pen, p1, p2, p3, wPen, wp, 0); err != nil {
				return "", err
			}
			pen, wPen = p3, wp
		case "Z":
			// If closing segment is non-zero length, warp it smoothly before Z.
			if math.Hypot(start[0]-pen[0], start[1]-pen[1]) > 1e-5 {
				if err := warpLine(pen, start, wPen, wStart, 0); err != nil {
					return "", err
				}
			}
			out = append(out, PathCommand{Kind: "Z"})
			pen, wPen = start, wStart
		}
	}
	return out.String(), nil
}

// WarpRGBA64 warps a premultiplied RGBA64 image buffer via exact inverse lookup
// and bilinear premultiplied interpolation.
func (w *WarpSpec) WarpRGBA64(ctx context.Context, src *image.RGBA64, defaultRect [4]float64, scale int) (*image.RGBA64, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if src == nil {
		return nil, fmt.Errorf("warp source buffer is nil")
	}
	sc := float64(max(1, scale))
	invSc := 1.0 / sc
	b := src.Bounds()
	if defaultRect[2] <= 0 || defaultRect[3] <= 0 {
		defaultRect = [4]float64{
			float64(b.Min.X) * invSc,
			float64(b.Min.Y) * invSc,
			float64(b.Dx()) * invSc,
			float64(b.Dy()) * invSc,
		}
	}
	if w == nil {
		cp := image.NewRGBA64(b)
		copy(cp.Pix, src.Pix)
		return cp, nil
	}
	pw, err := prepareWarp(w, defaultRect)
	if err != nil {
		return nil, err
	}

	dst := image.NewRGBA64(b)
	if b.Empty() {
		return dst, nil
	}

	// Restrict output scanlines to the destination bounding box of the warped rect.
	yLo := max(b.Min.Y, int(math.Floor(pw.dstMinY*sc))-1)
	yHi := min(b.Max.Y, int(math.Ceil(pw.dstMaxY*sc))+1)
	xLo := max(b.Min.X, int(math.Floor(pw.dstMinX*sc))-1)
	xHi := min(b.Max.X, int(math.Ceil(pw.dstMaxX*sc))+1)
	if yLo >= yHi || xLo >= xHi {
		return dst, nil
	}

	rx0, ry0 := pw.rect[0], pw.rect[1]
	rx1, ry1 := pw.rect[0]+pw.rect[2], pw.rect[1]+pw.rect[3]
	rowCost := (xHi - xLo) * 8
	if w.Kind == WarpLattice {
		rowCost *= 4
	}

	parallelRows(yLo, yHi, rowCost, func(y0, y1 int) {
		for py := y0; py < y1; py++ {
			if ctx.Err() != nil {
				return
			}
			docY := (float64(py) + 0.5) * invSc
			rowOff := dst.PixOffset(xLo, py)
			hasHint := false
			var hintU, hintV float64

			for px := xLo; px < xHi; px++ {
				docX := (float64(px) + 0.5) * invSc
				sxDoc, syDoc, ok := pw.inverse(docX, docY, hasHint, hintU, hintV)
				if !ok {
					hasHint = false
					continue
				}
				if w.Kind == WarpLattice {
					hasHint = true
					hintU = (sxDoc - rx0) / pw.rect[2]
					hintV = (syDoc - ry0) / pw.rect[3]
				}
				// Clip cleanly to the warped source rectangle.
				if sxDoc < rx0-1e-6 || sxDoc > rx1+1e-6 || syDoc < ry0-1e-6 || syDoc > ry1+1e-6 {
					continue
				}
				sr, sg, sb, sa := symSampleRGBA64Bilinear(src, sxDoc*sc-0.5, syDoc*sc-0.5)
				if sa == 0 {
					continue
				}
				off := rowOff + (px-xLo)*8
				dst.Pix[off] = uint8(sr >> 8)
				dst.Pix[off+1] = uint8(sr)
				dst.Pix[off+2] = uint8(sg >> 8)
				dst.Pix[off+3] = uint8(sg)
				dst.Pix[off+4] = uint8(sb >> 8)
				dst.Pix[off+5] = uint8(sb)
				dst.Pix[off+6] = uint8(sa >> 8)
				dst.Pix[off+7] = uint8(sa)
			}
		}
	})
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return dst, nil
}

// ============================================================================
// Perspective Homography Solver (3x3 exact Gaussian elimination)
// ============================================================================

func warpQuadStrictlyConvex(quad [][2]float64) bool {
	if len(quad) != 4 {
		return false
	}
	sign := 0
	for i := range 4 {
		a := quad[i]
		b := quad[(i+1)%4]
		c := quad[(i+2)%4]
		cross := (b[0]-a[0])*(c[1]-b[1]) - (b[1]-a[1])*(c[0]-b[0])
		if math.Abs(cross) <= 1e-6 {
			return false
		}
		if cross > 0 {
			if sign < 0 {
				return false
			}
			sign = 1
		} else {
			if sign > 0 {
				return false
			}
			sign = -1
		}
	}
	return sign != 0
}

func warpSolveUnitToQuadHomography(dst [][2]float64) ([9]float64, [9]float64, bool) {
	var zero [9]float64
	if len(dst) != 4 {
		return zero, zero, false
	}
	src := [4][2]float64{{0, 0}, {1, 0}, {1, 1}, {0, 1}}
	var mat [8][9]float64
	for i := range 4 {
		u, v := src[i][0], src[i][1]
		x, y := dst[i][0], dst[i][1]
		r0 := 2 * i
		mat[r0] = [9]float64{u, v, 1, 0, 0, 0, -u * x, -v * x, x}
		r1 := r0 + 1
		mat[r1] = [9]float64{0, 0, 0, u, v, 1, -u * y, -v * y, y}
	}

	// Gaussian elimination with partial pivoting.
	for col := range 8 {
		pivotRow := col
		pivotAbs := math.Abs(mat[col][col])
		for r := col + 1; r < 8; r++ {
			if a := math.Abs(mat[r][col]); a > pivotAbs {
				pivotAbs = a
				pivotRow = r
			}
		}
		if pivotAbs < 1e-12 {
			return zero, zero, false
		}
		if pivotRow != col {
			mat[col], mat[pivotRow] = mat[pivotRow], mat[col]
		}
		piv := mat[col][col]
		for c := col; c < 9; c++ {
			mat[col][c] /= piv
		}
		for r := range 8 {
			if r == col {
				continue
			}
			f := mat[r][col]
			if f == 0 {
				continue
			}
			for c := col; c < 9; c++ {
				mat[r][c] -= f * mat[col][c]
			}
		}
	}

	h := [9]float64{
		mat[0][8], mat[1][8], mat[2][8],
		mat[3][8], mat[4][8], mat[5][8],
		mat[6][8], mat[7][8], 1.0,
	}

	// Exact analytical 3x3 inverse via cofactors.
	c00 := h[4]*h[8] - h[5]*h[7]
	c01 := -(h[3]*h[8] - h[5]*h[6])
	c02 := h[3]*h[7] - h[4]*h[6]
	c10 := -(h[1]*h[8] - h[2]*h[7])
	c11 := h[0]*h[8] - h[2]*h[6]
	c12 := -(h[0]*h[7] - h[1]*h[6])
	c20 := h[1]*h[5] - h[2]*h[4]
	c21 := -(h[0]*h[5] - h[2]*h[3])
	c22 := h[0]*h[4] - h[1]*h[3]

	det := h[0]*c00 + h[1]*c01 + h[2]*c02
	if math.IsNaN(det) || math.IsInf(det, 0) || math.Abs(det) < 1e-12 {
		return zero, zero, false
	}
	invDet := 1.0 / det
	hInv := [9]float64{
		c00 * invDet, c10 * invDet, c20 * invDet,
		c01 * invDet, c11 * invDet, c21 * invDet,
		c02 * invDet, c12 * invDet, c22 * invDet,
	}
	return h, hInv, true
}

// ============================================================================
// Lattice Bicubic Catmull-Rom Surface & Damped Newton-Raphson Inverse Solver
// ============================================================================

func warpCRWeights(t float64) (w [4]float64, dw [4]float64) {
	t2 := t * t
	t3 := t2 * t
	w[0] = 0.5 * (-t + 2*t2 - t3)
	w[1] = 0.5 * (2 - 5*t2 + 3*t3)
	w[2] = 0.5 * (t + 4*t2 - 3*t3)
	w[3] = 0.5 * (-t2 + t3)

	dw[0] = 0.5 * (-1 + 4*t - 3*t2)
	dw[1] = 0.5 * (-10*t + 9*t2)
	dw[2] = 0.5 * (1 + 8*t - 9*t2)
	dw[3] = 0.5 * (-2*t + 3*t2)
	return w, dw
}

// latticePoint retrieves control point (row, col), using linear phantom
// extrapolation outside [0, Rows-1] x [0, Cols-1] so uniform grids reproduce
// the exact identity map with zero boundary pinching.
func (pw *preparedWarp) latticePoint(row, col int) (float64, float64) {
	cols, rows := pw.spec.Cols, pw.spec.Rows
	pts := pw.spec.Points

	atCol := func(r, c int) (float64, float64) {
		if c < 0 {
			p0 := pts[r*cols]
			p1 := pts[r*cols+1]
			return 2*p0[0] - p1[0], 2*p0[1] - p1[1]
		}
		if c >= cols {
			p0 := pts[r*cols+cols-1]
			p1 := pts[r*cols+cols-2]
			return 2*p0[0] - p1[0], 2*p0[1] - p1[1]
		}
		p := pts[r*cols+c]
		return p[0], p[1]
	}

	if row < 0 {
		x0, y0 := atCol(0, col)
		x1, y1 := atCol(1, col)
		return 2*x0 - x1, 2*y0 - y1
	}
	if row >= rows {
		x0, y0 := atCol(rows-1, col)
		x1, y1 := atCol(rows-2, col)
		return 2*x0 - x1, 2*y0 - y1
	}
	return atCol(row, col)
}

func (pw *preparedWarp) evalLatticeAndJacobian(u, v float64) (sx, sy, dSdu, dSdv, dTdu, dTdv float64) {
	colsM1 := float64(pw.spec.Cols - 1)
	rowsM1 := float64(pw.spec.Rows - 1)
	gx := u * colsM1
	gy := v * rowsM1

	ix := int(math.Floor(gx))
	if ix < 0 {
		ix = 0
	} else if ix > pw.spec.Cols-2 {
		ix = pw.spec.Cols - 2
	}
	iy := int(math.Floor(gy))
	if iy < 0 {
		iy = 0
	} else if iy > pw.spec.Rows-2 {
		iy = pw.spec.Rows - 2
	}

	tx := gx - float64(ix)
	ty := gy - float64(iy)
	wx, dwx := warpCRWeights(tx)
	wy, dwy := warpCRWeights(ty)

	for a := range 4 {
		wa := wy[a]
		dwa := dwy[a]
		r := iy - 1 + a
		for b := range 4 {
			px, py := pw.latticePoint(r, ix-1+b)
			wab := wa * wx[b]
			sx += wab * px
			sy += wab * py

			duw := wa * dwx[b]
			dSdu += duw * px
			dTdu += duw * py

			dvw := dwa * wx[b]
			dSdv += dvw * px
			dTdv += dvw * py
		}
	}
	dSdu *= colsM1
	dTdu *= colsM1
	dSdv *= rowsM1
	dTdv *= rowsM1
	return sx, sy, dSdu, dSdv, dTdu, dTdv
}

func (pw *preparedWarp) inverseLatticeUV(dx, dy float64, hasHint bool, hintU, hintV float64) (float64, float64, bool) {
	if dx < pw.dstMinX || dx > pw.dstMaxX || dy < pw.dstMinY || dy > pw.dstMaxY {
		return 0, 0, false
	}

	// Fast path: warm-started Newton-Raphson from adjacent pixel.
	if hasHint {
		if u, v, ok := pw.newtonSolveLattice(dx, dy, hintU, hintV); ok {
			return u, v, true
		}
	}

	// Find candidate initial guesses from grid cells containing (dx, dy) or nearest cell center.
	colsM1 := float64(pw.spec.Cols - 1)
	rowsM1 := float64(pw.spec.Rows - 1)
	bestDistSq := math.Inf(1)
	bestU, bestV := 0.5, 0.5
	triedHit := false

	for i := range pw.cells {
		c := &pw.cells[i]
		// Check bilinear triangle containment first for an almost-exact seed.
		if dx >= c.minX-1e-3 && dx <= c.maxX+1e-3 && dy >= c.minY-1e-3 && dy <= c.maxY+1e-3 {
			if lu, lv, hit := warpQuadLocalUV(dx, dy, c.p00, c.p10, c.p11, c.p01); hit {
				u0 := (float64(c.cj) + lu) / colsM1
				v0 := (float64(c.ci) + lv) / rowsM1
				if u, v, ok := pw.newtonSolveLattice(dx, dy, u0, v0); ok {
					return u, v, true
				}
				triedHit = true
			}
		}
		cx := 0.25 * (c.p00[0] + c.p10[0] + c.p11[0] + c.p01[0])
		cy := 0.25 * (c.p00[1] + c.p10[1] + c.p11[1] + c.p01[1])
		d2 := (dx-cx)*(dx-cx) + (dy-cy)*(dy-cy)
		if d2 < bestDistSq {
			bestDistSq = d2
			bestU = (float64(c.cj) + 0.5) / colsM1
			bestV = (float64(c.ci) + 0.5) / rowsM1
		}
	}

	if u, v, ok := pw.newtonSolveLattice(dx, dy, bestU, bestV); ok {
		return u, v, true
	}
	if !triedHit {
		// One final check from the domain center in case of strong bicubic bulge.
		if u, v, ok := pw.newtonSolveLattice(dx, dy, 0.5, 0.5); ok {
			return u, v, true
		}
	}
	return 0, 0, false
}

func (pw *preparedWarp) newtonSolveLattice(dx, dy, u0, v0 float64) (float64, float64, bool) {
	u := max(-0.05, min(1.05, u0))
	v := max(-0.05, min(1.05, v0))

	const maxIter = 16
	const tolSq = 1e-10
	const acceptTolSq = 1e-4

	for range maxIter {
		sx, sy, j00, j01, j10, j11 := pw.evalLatticeAndJacobian(u, v)
		rx := sx - dx
		ry := sy - dy
		err2 := rx*rx + ry*ry
		if err2 <= tolSq {
			if u >= -1e-4 && u <= 1+1e-4 && v >= -1e-4 && v <= 1+1e-4 {
				return max(0, min(1, u)), max(0, min(1, v)), true
			}
			return 0, 0, false
		}
		det := j00*j11 - j01*j10
		if math.Abs(det) < 1e-12 {
			break
		}
		du := (j11*rx - j01*ry) / det
		dv := (-j10*rx + j00*ry) / det

		// Clamp step length to avoid jumping across folds.
		stepNorm := math.Hypot(du, dv)
		if stepNorm > 0.35 {
			s := 0.35 / stepNorm
			du *= s
			dv *= s
		}

		// Backtracking line search for guaranteed descent.
		accepted := false
		alpha := 1.0
		for range 5 {
			nu := max(-0.08, min(1.08, u-alpha*du))
			nv := max(-0.08, min(1.08, v-alpha*dv))
			nsx, nsy, _, _, _, _ := pw.evalLatticeAndJacobian(nu, nv)
			nrx, nry := nsx-dx, nsy-dy
			if nrx*nrx+nry*nry < err2 {
				u, v = nu, nv
				accepted = true
				break
			}
			alpha *= 0.5
		}
		if !accepted {
			break
		}
	}

	sx, sy, _, _, _, _ := pw.evalLatticeAndJacobian(u, v)
	rx, ry := sx-dx, sy-dy
	if rx*rx+ry*ry <= acceptTolSq && u >= -1e-4 && u <= 1+1e-4 && v >= -1e-4 && v <= 1+1e-4 {
		return max(0, min(1, u)), max(0, min(1, v)), true
	}
	return 0, 0, false
}

func warpQuadLocalUV(px, py float64, p00, p10, p11, p01 [2]float64) (float64, float64, bool) {
	// Check triangle (p00, p10, p11) where p00=(0,0), p10=(1,0), p11=(1,1).
	if a, b, ok := warpBarycentric(px, py, p00, p10, p11); ok {
		return a + b, b, true
	}
	// Check triangle (p00, p11, p01) where p00=(0,0), p11=(1,1), p01=(0,1).
	if a, b, ok := warpBarycentric(px, py, p00, p11, p01); ok {
		return a, a + b, true
	}
	return 0, 0, false
}

func warpBarycentric(px, py float64, a, b, c [2]float64) (float64, float64, bool) {
	v0x, v0y := b[0]-a[0], b[1]-a[1]
	v1x, v1y := c[0]-a[0], c[1]-a[1]
	v2x, v2y := px-a[0], py-a[1]
	den := v0x*v1y - v1x*v0y
	if math.Abs(den) < 1e-12 {
		return 0, 0, false
	}
	inv := 1.0 / den
	u := (v2x*v1y - v1x*v2y) * inv
	v := (v0x*v2y - v2x*v0y) * inv
	if u >= -1e-4 && v >= -1e-4 && u+v <= 1+1e-4 {
		return u, v, true
	}
	return 0, 0, false
}

func warpPointSegDist(p, a, b [2]float64) float64 {
	dx, dy := b[0]-a[0], b[1]-a[1]
	lenSq := dx*dx + dy*dy
	if lenSq <= 1e-18 {
		return math.Hypot(p[0]-a[0], p[1]-a[1])
	}
	t := ((p[0]-a[0])*dx + (p[1]-a[1])*dy) / lenSq
	t = max(0, min(1, t))
	projX := a[0] + t*dx
	projY := a[1] + t*dy
	return math.Hypot(p[0]-projX, p[1]-projY)
}
