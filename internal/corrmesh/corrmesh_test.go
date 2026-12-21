package corrmesh

import (
	"image"
	"image/color"
	"math"
	"testing"
)

// makeCircleMesh builds a clean radial fan+ring triangulation of a circle
// centered at (cx, cy) with radius r. Boundary vertices lie on the outer ring.
func makeCircleMesh(cx, cy, r float64, rings, segs int) (verts [][2]float64, tris [][3]int, boundary [][2]float64) {
	verts = append(verts, [2]float64{cx, cy}) // index 0 = center
	for ri := 1; ri <= rings; ri++ {
		rr := r * float64(ri) / float64(rings)
		for si := 0; si < segs; si++ {
			ang := 2.0 * math.Pi * float64(si) / float64(segs)
			verts = append(verts, [2]float64{cx + rr*math.Cos(ang), cy + rr*math.Sin(ang)})
		}
	}

	ringIdx := func(ri, si int) int {
		return 1 + (ri-1)*segs + (si % segs)
	}

	// Center fan (CCW).
	for si := 0; si < segs; si++ {
		tris = append(tris, [3]int{0, ringIdx(1, si), ringIdx(1, si+1)})
	}
	// Outer quad strips.
	for ri := 1; ri < rings; ri++ {
		for si := 0; si < segs; si++ {
			a := ringIdx(ri, si)
			b := ringIdx(ri+1, si)
			c := ringIdx(ri+1, si+1)
			d := ringIdx(ri, si+1)
			tris = append(tris, [3]int{a, b, c}, [3]int{a, c, d})
		}
	}

	boundary = make([][2]float64, segs)
	for si := 0; si < segs; si++ {
		boundary[si] = verts[ringIdx(rings, si)]
	}
	return verts, tris, boundary
}

// makeSideProfileContour generates a non-convex side-profile head silhouette
// with a protruding nose on the +X side and slight chin/mouth indentation.
func makeSideProfileContour(cx, cy, r float64, segs int) [][2]float64 {
	pts := make([][2]float64, segs)
	for i := 0; i < segs; i++ {
		ang := 2.0 * math.Pi * float64(i) / float64(segs)
		// Nose bump around angle 0 (+X), slight under-nose dip around +0.38 rad,
		// chin around +0.75 rad, gentle flattening on the back (-X).
		rad := r * (1.0 +
			0.42*math.Exp(-math.Pow(wrapAngle(ang-0.0)/0.22, 2)) -
			0.10*math.Exp(-math.Pow(wrapAngle(ang-0.36)/0.14, 2)) +
			0.08*math.Exp(-math.Pow(wrapAngle(ang-0.78)/0.25, 2)) -
			0.06*math.Exp(-math.Pow(wrapAngle(ang-math.Pi)/0.75, 2)))
		pts[i] = [2]float64{cx + rad*math.Cos(ang), cy + rad*math.Sin(ang)}
	}
	return pts
}

func wrapAngle(a float64) float64 {
	for a > math.Pi {
		a -= 2 * math.Pi
	}
	for a < -math.Pi {
		a += 2 * math.Pi
	}
	return a
}

func pointInPoly(px, py float64, poly [][2]float64) bool {
	inside := false
	n := len(poly)
	for i, j := 0, n-1; i < n; j, i = i, i+1 {
		xi, yi := poly[i][0], poly[i][1]
		xj, yj := poly[j][0], poly[j][1]
		if (yi > py) != (yj > py) {
			xInt := (xj-xi)*(py-yi)/(yj-yi) + xi
			if px < xInt {
				inside = !inside
			}
		}
	}
	return inside
}

func rasterizePolyImage(w, h int, poly [][2]float64, fill color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		py := float64(y) + 0.5
		for x := 0; x < w; x++ {
			px := float64(x) + 0.5
			if pointInPoly(px, py, poly) {
				img.SetNRGBA(x, y, fill)
			}
		}
	}
	return img
}

func assertFiniteMesh(t *testing.T, m *CorrespondentMesh) {
	t.Helper()
	for i, p := range m.SrcVerts {
		if !isFinitePt(p) {
			t.Fatalf("SrcVerts[%d] non-finite: %v", i, p)
		}
	}
	for i, p := range m.DstVerts {
		if !isFinitePt(p) {
			t.Fatalf("DstVerts[%d] non-finite: %v", i, p)
		}
	}
	for i, uv := range m.SrcUVs {
		if !isFinitePt(uv) {
			t.Fatalf("SrcUVs[%d] non-finite: %v", i, uv)
		}
	}
	for i, uv := range m.DstUVs {
		if !isFinitePt(uv) {
			t.Fatalf("DstUVs[%d] non-finite: %v", i, uv)
		}
	}
	if math.IsNaN(m.MaxLandmarkErrorPx) || math.IsInf(m.MaxLandmarkErrorPx, 0) {
		t.Fatalf("MaxLandmarkErrorPx non-finite: %v", m.MaxLandmarkErrorPx)
	}
	if math.IsNaN(m.ARAPEnergy) || math.IsInf(m.ARAPEnergy, 0) {
		t.Fatalf("ARAPEnergy non-finite: %v", m.ARAPEnergy)
	}
}

func TestBuildIdenticalContour(t *testing.T) {
	srcVerts, tris, boundary := makeCircleMesh(100, 100, 50, 4, 24)
	dstBoundary := clonePts(boundary)

	pair, err := Build(srcVerts, tris, boundary, dstBoundary, Options{
		CageSamples:    48,
		ARAPIterations: 8,
	})
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	assertFiniteMesh(t, pair)

	if len(pair.SrcVerts) != len(srcVerts) || len(pair.DstVerts) != len(srcVerts) {
		t.Fatalf("vertex count mismatch: src=%d dst=%d want=%d", len(pair.SrcVerts), len(pair.DstVerts), len(srcVerts))
	}
	if len(pair.Tris) != len(tris) {
		t.Fatalf("triangle count mismatch: got=%d want=%d", len(pair.Tris), len(tris))
	}
	if pair.SrcFolds != 0 {
		t.Fatalf("expected SrcFolds == 0, got %d", pair.SrcFolds)
	}
	if pair.DstFolds != 0 {
		t.Fatalf("expected DstFolds == 0, got %d", pair.DstFolds)
	}

	var maxDiff float64
	for i := range pair.SrcVerts {
		d := math.Hypot(pair.DstVerts[i][0]-pair.SrcVerts[i][0], pair.DstVerts[i][1]-pair.SrcVerts[i][1])
		if d > maxDiff {
			maxDiff = d
		}
	}
	if maxDiff > 0.25 {
		t.Fatalf("identical contour moved vertices too far: maxDiff=%g", maxDiff)
	}
	t.Logf("identical contour: verts=%d tris=%d maxDiff=%.6f energy=%.6f", len(pair.SrcVerts), len(pair.Tris), maxDiff, pair.ARAPEnergy)
}

func TestBuildCircleToSideProfileWithLandmarks(t *testing.T) {
	const cx, cy, r = 128.0, 128.0, 60.0
	const segs = 32
	srcVerts, tris, srcBoundary := makeCircleMesh(cx, cy, r, 4, segs)
	dstBoundary := makeSideProfileContour(cx, cy, r, segs)

	landmarks := []Landmark{
		{Src: srcBoundary[0], Dst: dstBoundary[0], Label: "nose_tip"},
		{Src: srcBoundary[segs/4], Dst: dstBoundary[segs/4], Label: "chin"},
		{Src: srcBoundary[segs/2], Dst: dstBoundary[segs/2], Label: "back_of_head"},
		{Src: srcBoundary[3*segs/4], Dst: dstBoundary[3*segs/4], Label: "top_of_head"},
		{Src: [2]float64{cx + 0.25*r, cy - 0.25*r}, Dst: [2]float64{cx + 0.45*r, cy - 0.22*r}, Label: "eye_corner"},
	}

	pair, err := Build(srcVerts, tris, srcBoundary, dstBoundary, Options{
		CageSamples:    48,
		ARAPIterations: 12,
		Landmarks:      landmarks,
	})
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	assertFiniteMesh(t, pair)

	// Exact isomorphic topology.
	if len(pair.SrcVerts) != len(pair.DstVerts) {
		t.Fatalf("vertex count mismatch: src=%d dst=%d", len(pair.SrcVerts), len(pair.DstVerts))
	}
	if len(pair.Tris) != len(tris) {
		t.Fatalf("triangle count mismatch: got=%d want=%d", len(pair.Tris), len(tris))
	}
	for i := range tris {
		if pair.Tris[i] != tris[i] {
			t.Fatalf("triangle %d topology altered: got=%v want=%v", i, pair.Tris[i], tris[i])
		}
	}

	if pair.SrcFolds != 0 {
		t.Fatalf("expected SrcFolds == 0, got %d", pair.SrcFolds)
	}
	if pair.DstFolds != 0 {
		t.Fatalf("expected DstFolds == 0, got %d", pair.DstFolds)
	}

	// Landmarks should be pinned closely.
	if pair.MaxLandmarkErrorPx > 2.5 {
		for _, lm := range landmarks {
			vi, d := nearestVertex(pair.SrcVerts, lm.Src)
			mp := mapPointThroughMesh(lm.Src, pair.SrcVerts, pair.DstVerts, pair.Tris)
			errPx := math.Hypot(mp[0]-lm.Dst[0], mp[1]-lm.Dst[1])
			t.Logf("landmark %q: vi=%d d=%.4f srcV=%v dstV=%v lmSrc=%v lmDst=%v mapped=%v err=%.4f",
				lm.Label, vi, d, pair.SrcVerts[vi], pair.DstVerts[vi], lm.Src, lm.Dst, mp, errPx)
		}
		t.Fatalf("MaxLandmarkErrorPx too high: %g (dstFolds=%d arapE=%.2f)", pair.MaxLandmarkErrorPx, pair.DstFolds, pair.ARAPEnergy)
	}

	// Destination contour should protrude substantially on +X for the nose.
	if pair.DstBounds[2] < pair.SrcBounds[2]+18.0 {
		t.Fatalf("expected protruding nose (+X), got srcMaxX=%.2f dstMaxX=%.2f", pair.SrcBounds[2], pair.DstBounds[2])
	}

	// EvalViewMorph exact endpoint and midpoint checks.
	v0, err := EvalViewMorph(pair, 0)
	if err != nil {
		t.Fatalf("EvalViewMorph(0) failed: %v", err)
	}
	v1, err := EvalViewMorph(pair, 1)
	if err != nil {
		t.Fatalf("EvalViewMorph(1) failed: %v", err)
	}
	vMid, err := EvalViewMorph(pair, 0.5)
	if err != nil {
		t.Fatalf("EvalViewMorph(0.5) failed: %v", err)
	}
	for i := range pair.SrcVerts {
		if v0[i] != pair.SrcVerts[i] {
			t.Fatalf("EvalViewMorph(0)[%d] = %v, want %v", i, v0[i], pair.SrcVerts[i])
		}
		if v1[i] != pair.DstVerts[i] {
			t.Fatalf("EvalViewMorph(1)[%d] = %v, want %v", i, v1[i], pair.DstVerts[i])
		}
		wantX := 0.5 * (pair.SrcVerts[i][0] + pair.DstVerts[i][0])
		wantY := 0.5 * (pair.SrcVerts[i][1] + pair.DstVerts[i][1])
		if math.Abs(vMid[i][0]-wantX) > 1e-12 || math.Abs(vMid[i][1]-wantY) > 1e-12 {
			t.Fatalf("EvalViewMorph(0.5)[%d] = %v, want (%v,%v)", i, vMid[i], wantX, wantY)
		}
	}

	t.Logf("circle->profile: verts=%d tris=%d srcFolds=%d dstFolds=%d maxLmErr=%.4f arapE=%.2f dstMaxX=%.2f",
		len(pair.SrcVerts), len(pair.Tris), pair.SrcFolds, pair.DstFolds, pair.MaxLandmarkErrorPx, pair.ARAPEnergy, pair.DstBounds[2])
}

func alphaBBox(img *image.NRGBA) (minX, minY, maxX, maxY, solid int) {
	b := img.Bounds()
	minX, minY = b.Max.X, b.Max.Y
	maxX, maxY = -1, -1
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if img.NRGBAAt(x, y).A > 16 {
				solid++
				if x < minX {
					minX = x
				}
				if y < minY {
					minY = y
				}
				if x > maxX {
					maxX = x
				}
				if y > maxY {
					maxY = y
				}
			}
		}
	}
	return
}

func TestBuildFromImagesAndRenderViewMorphPreview(t *testing.T) {
	const w, h = 128, 128
	const cx, cy, r = 56.0, 64.0, 34.0

	_, _, srcPoly := makeCircleMesh(cx, cy, r, 1, 48)
	dstPoly := makeSideProfileContour(cx, cy, r, 48)

	srcColor := color.NRGBA{R: 30, G: 90, B: 230, A: 255}
	dstColor := color.NRGBA{R: 230, G: 60, B: 40, A: 255}

	srcImg := rasterizePolyImage(w, h, srcPoly, srcColor)
	dstImg := rasterizePolyImage(w, h, dstPoly, dstColor)

	pair, err := BuildFromImages(srcImg, dstImg, Options{
		CageSamples:    48,
		ARAPIterations: 10,
		TargetMaxVerts: 256,
	})
	if err != nil {
		t.Fatalf("BuildFromImages failed: %v", err)
	}
	assertFiniteMesh(t, pair)

	if len(pair.SrcVerts) != len(pair.DstVerts) || len(pair.SrcVerts) < 3 {
		t.Fatalf("invalid isomorphic mesh vertex counts: src=%d dst=%d", len(pair.SrcVerts), len(pair.DstVerts))
	}
	if pair.DstFolds != 0 {
		t.Fatalf("expected DstFolds == 0 from images, got %d", pair.DstFolds)
	}

	frame0, err := RenderViewMorphPreview(srcImg, dstImg, pair, 0.0, w, h)
	if err != nil {
		t.Fatalf("RenderViewMorphPreview(0.0) failed: %v", err)
	}
	frameMid, err := RenderViewMorphPreview(srcImg, dstImg, pair, 0.5, w, h)
	if err != nil {
		t.Fatalf("RenderViewMorphPreview(0.5) failed: %v", err)
	}
	frame1, err := RenderViewMorphPreview(srcImg, dstImg, pair, 1.0, w, h)
	if err != nil {
		t.Fatalf("RenderViewMorphPreview(1.0) failed: %v", err)
	}

	_, _, maxX0, _, solid0 := alphaBBox(frame0)
	_, _, maxXMid, _, solidMid := alphaBBox(frameMid)
	_, _, maxX1, _, solid1 := alphaBBox(frame1)

	if solid0 == 0 || solidMid == 0 || solid1 == 0 {
		t.Fatalf("expected non-empty rendered frames, got solid=%d,%d,%d", solid0, solidMid, solid1)
	}

	// Silhouette nose protrusion (+X) must progress smoothly from t=0 to t=0.5 to t=1.
	if !(maxX0 < maxXMid && maxXMid < maxX1) {
		t.Fatalf("expected monotonic nose protrusion maxX0 < maxXMid < maxX1, got %d, %d, %d", maxX0, maxXMid, maxX1)
	}

	// Center pixel color should transition smoothly from blue -> purple -> red.
	c0 := frame0.NRGBAAt(int(cx), int(cy))
	cMid := frameMid.NRGBAAt(int(cx), int(cy))
	c1 := frame1.NRGBAAt(int(cx), int(cy))
	if c0.A != 255 || cMid.A != 255 || c1.A != 255 {
		t.Fatalf("expected opaque center pixels, got A=%d,%d,%d", c0.A, cMid.A, c1.A)
	}
	if !(c0.B > c0.R && c1.R > c1.B) {
		t.Fatalf("unexpected endpoint colors: c0=%v c1=%v", c0, c1)
	}
	if !(cMid.R > c0.R && cMid.R < c1.R && cMid.B < c0.B && cMid.B > c1.B) {
		t.Fatalf("midpoint color not smoothly blended: c0=%v cMid=%v c1=%v", c0, cMid, c1)
	}

	// Verify zero interior cracks (no transparent pixels inside an inner disk).
	yLo, yHi := int(math.Floor(cy-r*0.55)), int(math.Ceil(cy+r*0.55))
	xLo, xHi := int(math.Floor(cx-r*0.55)), int(math.Ceil(cx+r*0.55))
	for y := yLo; y <= yHi; y++ {
		for x := xLo; x <= xHi; x++ {
			if math.Hypot(float64(x)-cx, float64(y)-cy) <= r*0.55 {
				if a := frameMid.NRGBAAt(x, y).A; a < 250 {
					t.Fatalf("crack detected in midpoint preview at (%d,%d): alpha=%d", x, y, a)
				}
			}
		}
	}

	t.Logf("images->morph: verts=%d tris=%d dstFolds=%d maxX=(%d,%d,%d) solid=(%d,%d,%d) center=(%v -> %v -> %v)",
		len(pair.SrcVerts), len(pair.Tris), pair.DstFolds, maxX0, maxXMid, maxX1, solid0, solidMid, solid1, c0, cMid, c1)
}

func TestValidationErrors(t *testing.T) {
	verts, tris, bnd := makeCircleMesh(10, 10, 5, 2, 8)
	if _, err := Build(nil, tris, bnd, bnd, Options{}); err == nil {
		t.Fatal("expected error for empty srcVerts")
	}
	if _, err := Build(verts, nil, bnd, bnd, Options{}); err == nil {
		t.Fatal("expected error for empty tris")
	}
	if _, err := Build(verts, tris, bnd, bnd[:2], Options{}); err == nil {
		t.Fatal("expected error for short dstBoundary")
	}
	badVerts := clonePts(verts)
	badVerts[0][0] = math.NaN()
	if _, err := Build(badVerts, tris, bnd, bnd, Options{}); err == nil {
		t.Fatal("expected error for NaN vertex")
	}

	emptyImg := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	if _, err := BuildFromImages(emptyImg, emptyImg, Options{}); err == nil {
		t.Fatal("expected error for empty alpha silhouette")
	}

	pair, err := Build(verts, tris, bnd, bnd, Options{})
	if err != nil {
		t.Fatalf("unexpected Build error: %v", err)
	}
	if _, err := EvalViewMorph(pair, math.NaN()); err == nil {
		t.Fatal("expected error for NaN t")
	}
	if _, err := RenderViewMorphPreview(emptyImg, emptyImg, pair, 0.5, 0, 16); err == nil {
		t.Fatal("expected error for invalid outW")
	}
}
