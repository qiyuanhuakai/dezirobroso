package meshopt

import (
	"image"
	"image/color"
	"math"
	"testing"
)

// makeGridMesh builds a regular (cols+1) x (rows+1) triangulated grid of size (cols*dx) x (rows*dy).
func makeGridMesh(cols, rows int, dx, dy float64) ([][2]float64, [][3]int) {
	verts := make([][2]float64, 0, (cols+1)*(rows+1))
	for r := 0; r <= rows; r++ {
		for c := 0; c <= cols; c++ {
			verts = append(verts, [2]float64{float64(c) * dx, float64(r) * dy})
		}
	}
	idx := func(c, r int) int { return r*(cols+1) + c }
	tris := make([][3]int, 0, cols*rows*2)
	for r := 0; r < rows; r++ {
		for c := 0; c < cols; c++ {
			v00 := idx(c, r)
			v10 := idx(c+1, r)
			v01 := idx(c, r+1)
			v11 := idx(c+1, r+1)
			// Alternate diagonals for symmetric isotropy.
			if (r+c)%2 == 0 {
				tris = append(tris, [3]int{v00, v10, v11})
				tris = append(tris, [3]int{v00, v11, v01})
			} else {
				tris = append(tris, [3]int{v00, v10, v01})
				tris = append(tris, [3]int{v10, v11, v01})
			}
		}
	}
	return verts, tris
}

func dist2D(a, b [2]float64) float64 {
	return math.Hypot(a[0]-b[0], a[1]-b[1])
}

func triArea(a, b, c [2]float64) float64 {
	return 0.5 * ((b[0]-a[0])*(c[1]-a[1]) - (b[1]-a[1])*(c[0]-a[0]))
}

func rotatePoint(p [2]float64, theta float64, tx, ty float64) [2]float64 {
	c, s := math.Cos(theta), math.Sin(theta)
	return [2]float64{c*p[0] - s*p[1] + tx, s*p[0] + c*p[1] + ty}
}

func TestARAPRigidMotionInvariance(t *testing.T) {
	rest, tris := makeGridMesh(5, 4, 10.0, 10.0)
	// Pin two opposite corners + one extra handle.
	handleIDs := []int{0, 5, len(rest) - 1}

	anglesDeg := []float64{37.0, 90.0, 135.0, 180.0}
	for _, deg := range anglesDeg {
		theta := deg * math.Pi / 180.0
		tx, ty := 42.5, -19.25

		handles := make(map[int][2]float64, len(handleIDs))
		for _, id := range handleIDs {
			handles[id] = rotatePoint(rest[id], theta, tx, ty)
		}

		// Case 1: nil initVerts (Procrustes + ARAP)
		res, err := SolveARAP(rest, nil, tris, handles, ARAPOptions{
			MaxIterations: 50,
			Tolerance:     1e-7,
			CGTolerance:   1e-8,
		})
		if err != nil {
			t.Fatalf("deg=%v: SolveARAP error: %v", deg, err)
		}
		if res.Energy > 1e-8 {
			t.Fatalf("deg=%v: expected near-zero ARAP energy, got %g", deg, res.Energy)
		}
		// Verify exact vertex positions, edge lengths, and triangle areas.
		for i, p := range rest {
			want := rotatePoint(p, theta, tx, ty)
			if d := dist2D(res.Vertices[i], want); d > 1e-5 {
				t.Fatalf("deg=%v: vertex %d mismatch: got %v want %v (dist=%g)", deg, i, res.Vertices[i], want, d)
			}
		}
		for ti, tri := range tris {
			a, b, c := tri[0], tri[1], tri[2]
			// Edge lengths
			for _, pair := range [][2]int{{a, b}, {b, c}, {c, a}} {
				restLen := dist2D(rest[pair[0]], rest[pair[1]])
				defLen := dist2D(res.Vertices[pair[0]], res.Vertices[pair[1]])
				if math.Abs(defLen-restLen) > 1e-5 {
					t.Fatalf("deg=%v: tri %d edge %v length changed: rest=%g def=%g", deg, ti, pair, restLen, defLen)
				}
			}
			// Signed triangle area
			rArea := triArea(rest[a], rest[b], rest[c])
			dArea := triArea(res.Vertices[a], res.Vertices[b], res.Vertices[c])
			if math.Abs(dArea-rArea) > 1e-4 {
				t.Fatalf("deg=%v: tri %d area changed: rest=%g def=%g", deg, ti, rArea, dArea)
			}
		}
	}

	// Case 2: explicitly pass unrotated restVerts as initVerts with a 60 deg rotation on handles.
	theta := 60.0 * math.Pi / 180.0
	tx, ty := 15.0, 25.0
	handles := make(map[int][2]float64, len(handleIDs))
	for _, id := range handleIDs {
		handles[id] = rotatePoint(rest[id], theta, tx, ty)
	}
	res, err := SolveARAP(rest, rest, tris, handles, ARAPOptions{
		MaxIterations: 150,
		Tolerance:     1e-6,
		CGTolerance:   1e-7,
	})
	if err != nil {
		t.Fatalf("explicit initVerts SolveARAP error: %v", err)
	}
	if res.Energy > 1e-4 {
		t.Fatalf("explicit initVerts: expected near-zero ARAP energy, got %g", res.Energy)
	}
	for i, p := range rest {
		want := rotatePoint(p, theta, tx, ty)
		if d := dist2D(res.Vertices[i], want); d > 1e-2 {
			t.Fatalf("explicit initVerts: vertex %d mismatch: got %v want %v (dist=%g)", i, res.Vertices[i], want, d)
		}
	}
}

func TestARAPStripBend60DegPreservesAreaNoFolds(t *testing.T) {
	// Long sleeve/strip mesh: 12 segments along X, 3 segments along Y (width 120, height 30).
	cols, rows := 12, 3
	rest, tris := makeGridMesh(cols, rows, 10.0, 10.0)
	idx := func(c, r int) int { return r*(cols+1) + c }

	handles := make(map[int][2]float64)
	// Pin left shoulder edge (col 0) at rest.
	for r := 0; r <= rows; r++ {
		id := idx(0, r)
		handles[id] = rest[id]
	}

	// Rotate right cuff edge (col = cols) to an arc-length-preserving 60 deg circular bend:
	// Centerline length L = 120, bend angle theta = pi/3 => radius R = L / theta.
	bendRad := 60.0 * math.Pi / 180.0
	length := float64(cols) * 10.0
	midY := float64(rows) * 10.0 * 0.5
	radius := length / bendRad
	cosB, sinB := math.Cos(bendRad), math.Sin(bendRad)
	// Center of curvature is (0, midY + radius); cuff center moves to:
	cuffCenter := [2]float64{radius * sinB, midY + radius*(1.0-cosB)}
	for r := 0; r <= rows; r++ {
		id := idx(cols, r)
		localY := rest[id][1] - midY
		// Rotated cross-section normal is (-sinB, cosB).
		handles[id] = [2]float64{
			cuffCenter[0] - sinB*localY,
			cuffCenter[1] + cosB*localY,
		}
	}

	// Initialize from restVerts (realistic bending scenario).
	res, err := SolveARAP(rest, rest, tris, handles, ARAPOptions{
		MaxIterations: 250,
		Tolerance:     1e-6,
		CGTolerance:   1e-7,
	})
	if err != nil {
		t.Fatalf("SolveARAP strip bend failed: %v", err)
	}

	metrics, err := ComputeMeshMetrics(rest, res.Vertices, tris, 1e-6)
	if err != nil {
		t.Fatalf("ComputeMeshMetrics failed: %v", err)
	}
	t.Logf("60 deg strip bend: iters=%d converged=%v energy=%.4f folds=%d areaRatio=%.5f maxStretch=%.4f",
		res.Iterations, res.Converged, res.Energy, metrics.FoldedTriangles,
		metrics.TotalDefArea/metrics.TotalRestArea, metrics.MaxStretch)
	if metrics.FoldedTriangles != 0 {
		t.Fatalf("expected 0 folded triangles on 60 deg bend, got %d", metrics.FoldedTriangles)
	}
	areaRatio := metrics.TotalDefArea / metrics.TotalRestArea
	if math.Abs(areaRatio-1.0) > 0.02 {
		t.Fatalf("expected area preservation within 2%%, got areaRatio=%.4f (rest=%.2f, def=%.2f)",
			areaRatio, metrics.TotalRestArea, metrics.TotalDefArea)
	}
	if metrics.MaxStretch > 1.25 {
		t.Fatalf("expected low stretch on 60 deg sleeve bend, got MaxStretch=%.4f", metrics.MaxStretch)
	}
	// Verify handle constraints held strictly.
	for id, target := range handles {
		if d := dist2D(res.Vertices[id], target); d > 1e-9 {
			t.Fatalf("handle %d drifted by %g", id, d)
		}
	}
}

func TestARAPObtuseTrianglesAndSoftHandles(t *testing.T) {
	// Mesh containing strongly obtuse triangles (angles > 120 deg) where raw cotangent weights are negative.
	rest := [][2]float64{
		{0, 0},
		{20, 0},
		{10, 2}, // very flat obtuse triangle (0,1,2)
		{10, 15},
		{0, 15},
		{20, 15},
	}
	tris := [][3]int{
		{0, 1, 2},
		{0, 2, 4},
		{1, 5, 2},
		{2, 5, 3},
		{2, 3, 4},
	}
	handles := map[int][2]float64{
		0: {0, 0},
		1: {20, 0},
		3: {12, 16},
	}
	// Soft handle solve must remain SPD and stable despite obtuse triangles.
	res, err := SolveARAP(rest, rest, tris, handles, ARAPOptions{
		MaxIterations: 60,
		HandleWeight:  50.0,
	})
	if err != nil {
		t.Fatalf("SolveARAP with obtuse triangles failed: %v", err)
	}
	m, err := ComputeMeshMetrics(rest, res.Vertices, tris, 1e-6)
	if err != nil {
		t.Fatalf("ComputeMeshMetrics failed: %v", err)
	}
	if m.FoldedTriangles != 0 {
		t.Fatalf("expected 0 folds with obtuse triangles + soft handles, got %d", m.FoldedTriangles)
	}
	if math.IsNaN(res.Energy) || math.IsInf(res.Energy, 0) {
		t.Fatalf("non-finite energy: %v", res.Energy)
	}
}

func TestHealMeshDeformUntanglesFoldsAndReducesStretch(t *testing.T) {
	cols, rows := 6, 6
	rest, tris := makeGridMesh(cols, rows, 10.0, 10.0)
	idx := func(c, r int) int { return r*(cols+1) + c }

	// Start with an intentional gentle silhouette sway across the whole mesh.
	deltas := make([][2]float64, len(rest))
	for r := 0; r <= rows; r++ {
		for c := 0; c <= cols; c++ {
			id := idx(c, r)
			// Smooth gentle horizontal wave of +/- 2.5px.
			sway := 2.5 * math.Sin(float64(r)/float64(rows)*math.Pi)
			deltas[id] = [2]float64{sway, 0}
		}
	}

	// Deliberately tangle and overstretch several interior vertices across neighbor triangles!
	deltas[idx(3, 3)] = [2]float64{38.0, -32.0}
	deltas[idx(2, 3)] = [2]float64{-28.0, 26.0}
	deltas[idx(4, 2)] = [2]float64{-22.0, -25.0}

	res, err := HealMeshDeform(rest, deltas, tris, HealOptions{
		MaxStretchRatio: 1.6,
	})
	if err != nil {
		t.Fatalf("HealMeshDeform failed: %v", err)
	}

	if res.BeforeFolds == 0 {
		t.Fatalf("test setup error: expected BeforeFolds > 0, got 0")
	}
	if res.BeforeMaxStretch < 3.0 {
		t.Fatalf("test setup error: expected BeforeMaxStretch >= 3.0, got %.3f", res.BeforeMaxStretch)
	}
	if res.AfterFolds != 0 {
		t.Fatalf("expected AfterFolds == 0, got %d (BeforeFolds=%d)", res.AfterFolds, res.BeforeFolds)
	}
	if res.AfterMaxStretch >= res.BeforeMaxStretch*0.5 || res.AfterMaxStretch > 1.6 {
		t.Fatalf("expected dramatically reduced stretch <= 1.6, got Before=%.3f After=%.3f",
			res.BeforeMaxStretch, res.AfterMaxStretch)
	}
	if res.Iterations == 0 {
		t.Fatalf("expected ARAP iterations > 0 during healing")
	}

	// Verify intentional silhouette motion on clean outer boundary vertices was preserved.
	for _, corner := range []int{idx(0, 0), idx(cols, 0), idx(0, rows), idx(cols, rows), idx(0, 3), idx(cols, 3)} {
		want := [2]float64{rest[corner][0] + deltas[corner][0], rest[corner][1] + deltas[corner][1]}
		if d := dist2D(res.Vertices[corner], want); d > 1e-4 {
			t.Fatalf("outer silhouette vertex %d shifted unexpectedly by %g", corner, d)
		}
	}
	// Verify Deltas consistency with Vertices.
	for i := range rest {
		if math.Abs((rest[i][0]+res.Deltas[i][0])-res.Vertices[i][0]) > 1e-9 ||
			math.Abs((rest[i][1]+res.Deltas[i][1])-res.Vertices[i][1]) > 1e-9 {
			t.Fatalf("vertex %d Deltas inconsistent with Vertices", i)
		}
	}
}

func TestHealMeshDeformBoundaryFoldAndGlobalOverstretch(t *testing.T) {
	// Subcase A: Boundary vertex dragged inward across the mesh causing boundary folds.
	cols, rows := 5, 5
	rest, tris := makeGridMesh(cols, rows, 10.0, 10.0)
	idx := func(c, r int) int { return r*(cols+1) + c }
	deltas := make([][2]float64, len(rest))
	deltas[idx(2, 0)] = [2]float64{5.0, 35.0} // pull top-center boundary vertex deep into interior

	resA, err := HealMeshDeform(rest, deltas, tris, HealOptions{MaxStretchRatio: 1.7})
	if err != nil {
		t.Fatalf("boundary fold heal failed: %v", err)
	}
	if resA.BeforeFolds == 0 {
		t.Fatalf("expected BeforeFolds > 0 for boundary fold setup")
	}
	if resA.AfterFolds != 0 {
		t.Fatalf("expected AfterFolds == 0 for boundary fold, got %d", resA.AfterFolds)
	}
	if resA.AfterMaxStretch > 1.7 {
		t.Fatalf("expected AfterMaxStretch <= 1.7, got %.3f", resA.AfterMaxStretch)
	}

	// Subcase B: Global 3.5x horizontal overstretch of entire mesh (every single triangle stretched).
	globalDeltas := make([][2]float64, len(rest))
	for i, p := range rest {
		globalDeltas[i] = [2]float64{p[0] * 2.5, 0} // total X scale = 3.5x
	}
	resB, err := HealMeshDeform(rest, globalDeltas, tris, HealOptions{MaxStretchRatio: 1.8})
	if err != nil {
		t.Fatalf("global overstretch heal failed: %v", err)
	}
	if resB.BeforeMaxStretch < 3.4 {
		t.Fatalf("expected BeforeMaxStretch >= 3.4, got %.3f", resB.BeforeMaxStretch)
	}
	if resB.AfterFolds != 0 {
		t.Fatalf("expected AfterFolds == 0 for global overstretch, got %d", resB.AfterFolds)
	}
	if resB.AfterMaxStretch >= resB.BeforeMaxStretch*0.6 {
		t.Fatalf("expected dramatic stretch reduction, Before=%.3f After=%.3f",
			resB.BeforeMaxStretch, resB.AfterMaxStretch)
	}

	// Subcase C: Already healthy mesh returns untouched with 0 iterations.
	healthyDeltas := make([][2]float64, len(rest))
	for i := range healthyDeltas {
		healthyDeltas[i] = [2]float64{3.0, -2.0}
	}
	resC, err := HealMeshDeform(rest, healthyDeltas, tris, HealOptions{})
	if err != nil {
		t.Fatalf("healthy mesh heal failed: %v", err)
	}
	if resC.Iterations != 0 || resC.BeforeFolds != 0 || resC.AfterFolds != 0 {
		t.Fatalf("expected no-op on healthy mesh, got %+v", resC)
	}
}

// makeOutlinedSkinShape creates an NRGBA image with a rounded-box/disk shape:
// clean interior fill color surrounded by a dark outline of thickness outlinePx.
func makeOutlinedSkinShape(w, h, cx, cy, radius, outlinePx int, fill, outline color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	rOuter := float64(radius)
	rInner := float64(radius - outlinePx)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			d := math.Hypot(float64(x-cx), float64(y-cy))
			if d <= rInner {
				img.SetNRGBA(x, y, fill)
			} else if d <= rOuter {
				img.SetNRGBA(x, y, outline)
			}
		}
	}
	return img
}

func colorDiff(a, b color.NRGBA) int {
	abs := func(v int) int {
		if v < 0 {
			return -v
		}
		return v
	}
	return abs(int(a.R)-int(b.R)) + abs(int(a.G)-int(b.G)) + abs(int(a.B)-int(b.B))
}

func TestSynthesizeBleedDirectionalAndInteriorColorSampling(t *testing.T) {
	skin := color.NRGBA{R: 242, G: 196, B: 168, A: 255}    // bright warm skin fill (lum ~ 0.80)
	outline := color.NRGBA{R: 18, G: 14, B: 16, A: 255}    // dark lineart outline (lum ~ 0.06)
	src := makeOutlinedSkinShape(80, 80, 40, 40, 18, 3, skin, outline)

	dir := [2]float64{1, 0} // bleed rightward (+X) only, 90 deg cone (+/- 45 deg)
	res, err := SynthesizeBleed(src, BleedOptions{
		MarginPx:            12,
		Direction:           &dir,
		ConeAngleDeg:        90,
		OutlineLuminanceMax: 0.30,
		SampleDepthPx:       3,
		ExpandCanvas:        false,
	})
	if err != nil {
		t.Fatalf("SynthesizeBleed directional failed: %v", err)
	}
	if res.AddedPixels == 0 {
		t.Fatalf("expected AddedPixels > 0")
	}
	if res.SampledInteriorPixels == 0 {
		t.Fatalf("expected SampledInteriorPixels > 0")
	}
	if res.OffsetDX != 0 || res.OffsetDY != 0 {
		t.Fatalf("expected zero offset when ExpandCanvas=false, got (%d,%d)", res.OffsetDX, res.OffsetDY)
	}

	// Pixel 6px to the right of circle edge (40+18+6 = 64, 40) must be filled with clean SKIN color, NOT black outline!
	rightPx := res.Image.NRGBAAt(64, 40)
	if rightPx.A != 255 {
		t.Fatalf("expected opaque bleed at (64,40), got alpha=%d", rightPx.A)
	}
	if diff := colorDiff(rightPx, skin); diff > 6 {
		t.Fatalf("expected bleed pixel at (64,40) to match skin %v, got %v (diff=%d)", skin, rightPx, diff)
	}

	// Pixels to the LEFT (40-18-4 = 18, 40), TOP (40, 18), and BOTTOM (40, 62) must remain transparent!
	for _, pt := range [][2]int{{18, 40}, {40, 18}, {40, 62}} {
		c := res.Image.NRGBAAt(pt[0], pt[1])
		if c.A != 0 {
			t.Fatalf("expected transparent pixel outside +X cone at %v, got %v", pt, c)
		}
	}

	// Every newly added pixel must match the interior skin fill color (zero black outline smearing!).
	for y := 0; y < 80; y++ {
		for x := 0; x < 80; x++ {
			if src.NRGBAAt(x, y).A == 0 {
				got := res.Image.NRGBAAt(x, y)
				if got.A > 0 {
					if diff := colorDiff(got, skin); diff > 6 {
						t.Fatalf("bleed pixel at (%d,%d) smeared outline/wrong color: got %v want skin %v", x, y, got, skin)
					}
				}
			} else {
				// Original opaque pixels (including dark outline) must be bit-for-bit preserved!
				if got := res.Image.NRGBAAt(x, y); got != src.NRGBAAt(x, y) {
					t.Fatalf("original pixel at (%d,%d) modified: got %v want %v", x, y, got, src.NRGBAAt(x, y))
				}
			}
		}
	}
}

func TestSynthesizeBleedOmnidirectionalExpandCanvasWorldCoordsAndFeather(t *testing.T) {
	cloth := color.NRGBA{R: 90, G: 145, B: 210, A: 255} // blue cloth fill (lum ~ 0.54)
	outline := color.NRGBA{R: 12, G: 16, B: 24, A: 255} // dark outline (lum ~ 0.06)

	// Shape touches close to all four borders of a 40x40 canvas so ExpandCanvas must grow all sides.
	src := makeOutlinedSkinShape(40, 40, 20, 20, 16, 3, cloth, outline)
	worldOriginX, worldOriginY := 120, 85

	res, err := SynthesizeBleed(src, BleedOptions{
		MarginPx:            10,
		Direction:           nil, // omnidirectional
		OutlineLuminanceMax: 0.30,
		SampleDepthPx:       3,
		FeatherEdgePx:       4,
		ExpandCanvas:        true,
	})
	if err != nil {
		t.Fatalf("SynthesizeBleed omnidirectional + expand failed: %v", err)
	}

	if res.OffsetDX >= 0 || res.OffsetDY >= 0 {
		t.Fatalf("expected negative canvas expansion offsets (padLeft/padTop > 0), got (%d,%d)", res.OffsetDX, res.OffsetDY)
	}
	if res.Image.Bounds().Dx() <= src.Bounds().Dx() || res.Image.Bounds().Dy() <= src.Bounds().Dy() {
		t.Fatalf("expected expanded canvas larger than %v, got %v", src.Bounds().Size(), res.Image.Bounds().Size())
	}

	// Verify world coordinate preservation:
	// New part origin = (worldOriginX + OffsetDX, worldOriginY + OffsetDY).
	// Every original opaque pixel at local (sx, sy) has world (worldOriginX + sx, worldOriginY + sy),
	// which corresponds to local (dx, dy) = (sx - OffsetDX, sy - OffsetDY) in res.Image.
	newOriginX := worldOriginX + res.OffsetDX
	newOriginY := worldOriginY + res.OffsetDY
	for sy := 0; sy < 40; sy++ {
		for sx := 0; sx < 40; sx++ {
			origPx := src.NRGBAAt(sx, sy)
			if origPx.A == 0 {
				continue
			}
			wx := worldOriginX + sx
			wy := worldOriginY + sy
			dx := wx - newOriginX
			dy := wy - newOriginY
			gotPx := res.Image.NRGBAAt(dx, dy)
			if gotPx != origPx {
				t.Fatalf("world coord (%d,%d) pixel mismatch: got %v want %v", wx, wy, gotPx, origPx)
			}
		}
	}

	// Verify omnidirectional bleed exists on all 4 cardinal sides outside the circle with cloth fill color.
	cx := 20 - res.OffsetDX
	cy := 20 - res.OffsetDY
	for _, pt := range [][2]int{{cx + 20, cy}, {cx - 20, cy}, {cx, cy + 20}, {cx, cy - 20}} {
		px := res.Image.NRGBAAt(pt[0], pt[1])
		if px.A != 255 {
			t.Fatalf("expected solid bleed at inner margin %v, got alpha=%d", pt, px.A)
		}
		if diff := colorDiff(px, cloth); diff > 6 {
			t.Fatalf("expected cloth fill color %v at %v, got %v", cloth, pt, px)
		}
	}

	// Verify feathering fades alpha monotonically toward the outer edge (distances 2..9 from circle radius 16).
	innerAlpha := res.Image.NRGBAAt(cx+16+3, cy).A // dist=3 <= Margin-Feather=6 -> 255
	midAlpha := res.Image.NRGBAAt(cx+16+8, cy).A   // dist=8 -> partial fade
	outerAlpha := res.Image.NRGBAAt(cx+16+11, cy).A // dist=11 > Margin=10 -> 0
	if innerAlpha != 255 {
		t.Fatalf("expected inner bleed alpha 255, got %d", innerAlpha)
	}
	if midAlpha == 0 || midAlpha == 255 {
		t.Fatalf("expected feathered mid alpha in (0,255), got %d", midAlpha)
	}
	if outerAlpha != 0 {
		t.Fatalf("expected 0 alpha beyond MarginPx, got %d", outerAlpha)
	}
}

func TestSynthesizeBleedAntiAliasedOutlineCompositing(t *testing.T) {
	// Ensure semi-transparent AA edge pixel on dark outline composites cleanly over skin bleed without halo gap.
	w, h := 30, 30
	src := image.NewNRGBA(image.Rect(0, 0, w, h))
	skin := color.NRGBA{R: 240, G: 200, B: 170, A: 255}
	outline := color.NRGBA{R: 20, G: 20, B: 20, A: 255}
	for y := 6; y <= 23; y++ {
		for x := 6; x <= 23; x++ {
			if x >= 9 && x <= 20 && y >= 9 && y <= 20 {
				src.SetNRGBA(x, y, skin)
			} else {
				src.SetNRGBA(x, y, outline)
			}
		}
	}
	// Add a 50% alpha anti-aliased fringe column at x=24.
	for y := 8; y <= 21; y++ {
		src.SetNRGBA(24, y, color.NRGBA{R: 20, G: 20, B: 20, A: 120})
	}

	dir := [2]float64{1, 0}
	res, err := SynthesizeBleed(src, BleedOptions{
		MarginPx:      5,
		Direction:     &dir,
		ConeAngleDeg:  90,
		SampleDepthPx: 3,
	})
	if err != nil {
		t.Fatalf("SynthesizeBleed AA failed: %v", err)
	}
	// AA fringe at (24, 15) should now be fully opaque (AA dark outline over opaque skin bleed).
	fringe := res.Image.NRGBAAt(24, 15)
	if fringe.A != 255 {
		t.Fatalf("expected AA fringe composited over bleed to be opaque (255), got %d", fringe.A)
	}
	// Beyond the AA fringe at (26, 15), pixel should be pure skin color.
	bleed := res.Image.NRGBAAt(26, 15)
	if colorDiff(bleed, skin) > 4 || bleed.A != 255 {
		t.Fatalf("expected pure skin bleed at (26,15), got %v", bleed)
	}
}

func TestMeshoptValidationErrors(t *testing.T) {
	if _, err := SolveARAP(nil, nil, nil, nil, ARAPOptions{}); err == nil {
		t.Fatal("expected error for empty restVerts")
	}
	if _, err := SolveARAP([][2]float64{{0, 0}, {1, 0}, {0, 1}}, [][2]float64{{0, 0}}, [][3]int{{0, 1, 2}}, nil, ARAPOptions{}); err == nil {
		t.Fatal("expected error for mismatched initVerts length")
	}
	if _, err := HealMeshDeform([][2]float64{{0, 0}, {1, 0}, {0, 1}}, nil, [][3]int{{0, 1, 2}}, HealOptions{}); err == nil {
		t.Fatal("expected error for mismatched deltas length")
	}
	if _, err := SynthesizeBleed(nil, BleedOptions{MarginPx: 8}); err == nil {
		t.Fatal("expected error for nil src image")
	}
	zeroDir := [2]float64{0, 0}
	img := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	if _, err := SynthesizeBleed(img, BleedOptions{MarginPx: 8, Direction: &zeroDir}); err == nil {
		t.Fatal("expected error for zero Direction vector")
	}
	if _, err := SynthesizeBleed(img, BleedOptions{MarginPx: -1}); err == nil {
		t.Fatal("expected error for negative MarginPx")
	}
}
