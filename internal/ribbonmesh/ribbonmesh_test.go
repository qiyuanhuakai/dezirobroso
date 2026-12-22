package ribbonmesh

import (
	"image"
	"image/color"
	"math"
	"testing"

	"dezirobroso/internal/skeleton"
)

func fillDisc(img *image.NRGBA, cx, cy, r float64, c color.NRGBA) {
	b := img.Bounds()
	r2 := r * r
	x0 := int(math.Floor(cx - r))
	x1 := int(math.Ceil(cx + r))
	y0 := int(math.Floor(cy - r))
	y1 := int(math.Ceil(cy + r))
	if x0 < 0 {
		x0 = 0
	}
	if y0 < 0 {
		y0 = 0
	}
	if x1 >= b.Dx() {
		x1 = b.Dx() - 1
	}
	if y1 >= b.Dy() {
		y1 = b.Dy() - 1
	}
	for y := y0; y <= y1; y++ {
		dy := float64(y) + 0.5 - cy
		for x := x0; x <= x1; x++ {
			dx := float64(x) + 0.5 - cx
			if dx*dx+dy*dy <= r2 {
				off := y*img.Stride + x*4
				img.Pix[off] = c.R
				img.Pix[off+1] = c.G
				img.Pix[off+2] = c.B
				img.Pix[off+3] = c.A
			}
		}
	}
}

func makeVerticalStrand(w, h int, xCenter, halfW float64, y0, y1 int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	opaque := color.NRGBA{R: 180, G: 120, B: 200, A: 255}
	for y := y0; y <= y1; y++ {
		if y < 0 || y >= h {
			continue
		}
		for x := 0; x < w; x++ {
			if math.Abs(float64(x)+0.5-xCenter) <= halfW {
				off := y*img.Stride + x*4
				img.Pix[off] = opaque.R
				img.Pix[off+1] = opaque.G
				img.Pix[off+2] = opaque.B
				img.Pix[off+3] = opaque.A
			}
		}
	}
	return img
}

func makeSWaveHair(w, h int, amp, baseHalfW float64) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	opaque := color.NRGBA{R: 80, G: 100, B: 220, A: 255}
	cx := float64(w) / 2.0
	steps := h * 2
	for i := 0; i <= steps; i++ {
		t := float64(i) / float64(steps)
		y := 6.0 + t*float64(h-12)
		x := cx + amp*math.Sin(2.0*math.Pi*t)
		// Slightly taper toward the tip.
		r := baseHalfW * (1.0 - 0.45*t)
		if r < 1.5 {
			r = 1.5
		}
		fillDisc(img, x, y, r, opaque)
	}
	return img
}

func makeDiagonalSleeve(w, h int, halfW float64) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	opaque := color.NRGBA{R: 220, G: 160, B: 100, A: 255}
	x0, y0 := 14.0, 14.0
	x1, y1 := float64(w)-14.0, float64(h)-14.0
	steps := int(math.Hypot(x1-x0, y1-y0) * 2)
	for i := 0; i <= steps; i++ {
		t := float64(i) / float64(steps)
		x := x0 + t*(x1-x0)
		y := y0 + t*(y1-y0)
		r := halfW * (0.85 + 0.35*t)
		fillDisc(img, x, y, r, opaque)
	}
	return img
}

func assertValidRibbonMesh(t *testing.T, res *RibbonMeshResult, wantBones bool) {
	t.Helper()
	if res == nil {
		t.Fatal("nil RibbonMeshResult")
	}
	n := res.Rows * res.Cols
	if n < 3 || n > 4096 {
		t.Fatalf("vertex count %d outside [3, 4096]", n)
	}
	if len(res.RestVerts) != n {
		t.Fatalf("RestVerts len %d != %d", len(res.RestVerts), n)
	}
	if len(res.XY) != 2*n || len(res.UV) != 2*n {
		t.Fatalf("XY/UV len (%d/%d) != %d", len(res.XY), len(res.UV), 2*n)
	}
	if len(res.Indices) == 0 || len(res.Indices)%3 != 0 || len(res.Indices)/3 > 8192 {
		t.Fatalf("invalid Indices len %d", len(res.Indices))
	}
	if len(res.Tris) != len(res.Indices)/3 {
		t.Fatalf("Tris len %d != Indices/3 (%d)", len(res.Tris), len(res.Indices)/3)
	}

	// Normalized coordinates in [0, 1].
	for i, arr := range [][]float64{res.XY, res.UV} {
		for j, v := range arr {
			if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 1 {
				t.Fatalf("array %d index %d value %g outside [0, 1]", i, j, v)
			}
		}
	}

	// Exact InochiTopology invariants on Indices.
	used := make([]bool, n)
	edges := make(map[[2]int]bool, len(res.Indices))
	for i := 0; i < len(res.Indices); i += 3 {
		tri := res.Indices[i : i+3]
		for j, v := range tri {
			if v < 0 || v >= n {
				t.Fatalf("Indices tri %d vertex %d out of range [0, %d)", i/3, v, n)
			}
			used[v] = true
			edge := [2]int{v, tri[(j+1)%3]}
			if edges[edge] {
				t.Fatalf("Indices tri %d repeats oriented edge %v", i/3, edge)
			}
			edges[edge] = true
		}
		a, b, c := 2*tri[0], 2*tri[1], 2*tri[2]
		areaXY := flatTriArea(res.XY, a, b, c)
		areaUV := flatTriArea(res.UV, a, b, c)
		if areaXY >= -1e-10 {
			t.Fatalf("Indices tri %d XY signed area %g >= -1e-10", i/3, areaXY)
		}
		if math.Abs(areaUV) < 1e-10 {
			t.Fatalf("Indices tri %d |UV area| %g < 1e-10", i/3, math.Abs(areaUV))
		}
	}
	for i, u := range used {
		if !u {
			t.Fatalf("unused vertex %d in Indices", i)
		}
	}

	// Positive signed area and unique oriented edges on Tris (rigtransfer math coords).
	triEdges := make(map[[2]int]bool, len(res.Tris)*3)
	for i, tri := range res.Tris {
		for j, v := range tri {
			if v < 0 || v >= n {
				t.Fatalf("Tris[%d] vertex %d out of range [0, %d)", i, v, n)
			}
			edge := [2]int{v, tri[(j+1)%3]}
			if triEdges[edge] {
				t.Fatalf("Tris[%d] repeats oriented edge %v", i, edge)
			}
			triEdges[edge] = true
		}
		area := vertTriArea(res.RestVerts, tri)
		if area <= 0 {
			t.Fatalf("Tris[%d] signed area %g <= 0", i, area)
		}
	}

	// Monotonic RootWeights: 0 at row 0, 1 at last row.
	if len(res.RootWeights) != n {
		t.Fatalf("RootWeights len %d != %d", len(res.RootWeights), n)
	}
	for c := 0; c < res.Cols; c++ {
		if res.RootWeights[c] != 0 {
			t.Fatalf("row 0 col %d root weight %g != 0", c, res.RootWeights[c])
		}
		last := (res.Rows-1)*res.Cols + c
		if res.RootWeights[last] != 1 {
			t.Fatalf("last row col %d root weight %g != 1", c, res.RootWeights[last])
		}
		for r := 1; r < res.Rows; r++ {
			prev := res.RootWeights[(r-1)*res.Cols+c]
			curr := res.RootWeights[r*res.Cols+c]
			if curr+1e-12 < prev {
				t.Fatalf("RootWeights non-monotonic at col %d row %d: %g < %g", c, r, curr, prev)
			}
		}
	}

	if !wantBones {
		if len(res.Bones) != 0 {
			t.Fatalf("expected no bones, got %d", len(res.Bones))
		}
		if res.Skin != nil {
			t.Fatalf("expected nil Skin when BoneCount == 0")
		}
		return
	}

	if len(res.Bones) == 0 || res.Skin == nil {
		t.Fatalf("expected bones and skin, got %d bones, skin=%v", len(res.Bones), res.Skin)
	}
	if len(res.Skin.Vertices) != n {
		t.Fatalf("Skin vertices %d != %d", len(res.Skin.Vertices), n)
	}
	// Root row pinned strictly to bone 0.
	rootBone := res.Bones[0].Name
	for c := 0; c < res.Cols; c++ {
		ws := res.Skin.Vertices[c].Weights
		if len(ws) != 1 || ws[0].Bone != rootBone || math.Abs(ws[0].Weight-1.0) > 1e-9 {
			t.Fatalf("root vertex col %d expected pinned to %q=1.0, got %+v", c, rootBone, ws)
		}
	}
	// Every vertex weight sums to 1.0.
	for vi, inf := range res.Skin.Vertices {
		var sum float64
		for _, bw := range inf.Weights {
			if bw.Weight < 0 {
				t.Fatalf("vertex %d has negative weight %g", vi, bw.Weight)
			}
			sum += bw.Weight
		}
		if math.Abs(sum-1.0) > 1e-6 {
			t.Fatalf("vertex %d weights sum to %g, want 1.0", vi, sum)
		}
	}
	// Verify full skeleton integrity via skeleton.Validate().
	sk := skeleton.Skeleton{
		Name:  "ribbon_test",
		Bones: res.Bones,
		Skin:  map[string]skeleton.PartSkin{"ribbon": *res.Skin},
	}
	if err := sk.Validate(); err != nil {
		t.Fatalf("skeleton.Validate() failed: %v", err)
	}
}

func TestStraightVerticalStrand(t *testing.T) {
	img := makeVerticalStrand(40, 120, 20.0, 5.5, 10, 109)
	opts := DefaultOptions()
	res, err := GenerateRibbonMesh(img, opts)
	if err != nil {
		t.Fatalf("GenerateRibbonMesh failed: %v", err)
	}
	assertValidRibbonMesh(t, res, true)

	if res.Rows != opts.SpineSegments+1 || res.Cols != opts.CrossCols {
		t.Fatalf("got grid %dx%d, want %dx%d", res.Rows, res.Cols, opts.SpineSegments+1, opts.CrossCols)
	}
	if res.Axis.Root[1] >= res.Axis.Tip[1] {
		t.Fatalf("auto root Y (%g) should be above tip Y (%g)", res.Axis.Root[1], res.Axis.Tip[1])
	}
	if res.Axis.AspectRatio < 4.0 {
		t.Fatalf("expected elongated aspect ratio >= 4.0, got %g", res.Axis.AspectRatio)
	}
	// TipDensityBias = 1.5 => first spine segment longer than last spine segment.
	firstLen := math.Hypot(res.Axis.Points[1].Pos[0]-res.Axis.Points[0].Pos[0], res.Axis.Points[1].Pos[1]-res.Axis.Points[0].Pos[1])
	last := len(res.Axis.Points) - 1
	lastLen := math.Hypot(res.Axis.Points[last].Pos[0]-res.Axis.Points[last-1].Pos[0], res.Axis.Points[last].Pos[1]-res.Axis.Points[last-1].Pos[1])
	if firstLen <= lastLen {
		t.Fatalf("expected root segment (%g) longer than tip segment (%g) for TipDensityBias=%g", firstLen, lastLen, opts.TipDensityBias)
	}
}

func TestCurvedSWaveHair(t *testing.T) {
	img := makeSWaveHair(80, 180, 18.0, 7.0)
	opts := DefaultOptions()
	opts.SpineSegments = 16
	opts.CrossCols = 5
	opts.BoneCount = 6
	opts.BonePrefix = "hair_wave"

	res, err := GenerateRibbonMesh(img, opts)
	if err != nil {
		t.Fatalf("GenerateRibbonMesh failed: %v", err)
	}
	assertValidRibbonMesh(t, res, true)

	if len(res.Bones) != 6 || res.Bones[0].Name != "hair_wave_0" {
		t.Fatalf("unexpected bones: %+v", res.Bones)
	}

	// Verify medial axis actually follows the S-wave sideways deviation.
	var minX, maxX = math.Inf(1), math.Inf(-1)
	for _, sp := range res.Axis.Points {
		if sp.Pos[0] < minX {
			minX = sp.Pos[0]
		}
		if sp.Pos[0] > maxX {
			maxX = sp.Pos[0]
		}
	}
	if maxX-minX < 20.0 {
		t.Fatalf("S-wave spine X span %g too small; expected curved tracking", maxX-minX)
	}
}

func TestDiagonalSleeve(t *testing.T) {
	img := makeDiagonalSleeve(120, 120, 10.0)
	opts := DefaultOptions()
	opts.SpineSegments = 10
	opts.CrossCols = 4
	res, err := GenerateRibbonMesh(img, opts)
	if err != nil {
		t.Fatalf("GenerateRibbonMesh failed: %v", err)
	}
	assertValidRibbonMesh(t, res, true)

	// Root should be near top-left (smaller Y) and tip near bottom-right (larger Y).
	if res.Axis.Root[1] >= res.Axis.Tip[1] || res.Axis.Root[0] >= res.Axis.Tip[0] {
		t.Fatalf("unexpected diagonal orientation: root=%v tip=%v", res.Axis.Root, res.Axis.Tip)
	}
}

func TestThinRibbonAndTightCrop(t *testing.T) {
	cases := []struct {
		name string
		img  *image.NRGBA
	}{
		{"padded_thin", makeVerticalStrand(20, 90, 10.0, 0.6, 5, 84)},
		{"tight_crop_3px", makeVerticalStrand(3, 80, 1.5, 1.5, 0, 79)},
		{"tight_crop_1px", makeVerticalStrand(1, 60, 0.5, 0.5, 0, 59)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := DefaultOptions()
			opts.MarginPx = 3.0 // intentionally exceeds tight crop width
			res, err := GenerateRibbonMesh(tc.img, opts)
			if err != nil {
				t.Fatalf("GenerateRibbonMesh(%s) failed: %v", tc.name, err)
			}
			assertValidRibbonMesh(t, res, true)
		})
	}
}

func TestRootModeAnchorAndDirections(t *testing.T) {
	vert := makeVerticalStrand(40, 100, 20.0, 5.0, 8, 91)

	// Anchor near bottom overrides default top root.
	bottomAnchor := [2]float64{20, 95}
	opts := DefaultOptions()
	opts.RootMode = RootModeAnchor
	opts.RootAnchor = &bottomAnchor
	res, err := GenerateRibbonMesh(vert, opts)
	if err != nil {
		t.Fatalf("RootModeAnchor bottom failed: %v", err)
	}
	assertValidRibbonMesh(t, res, true)
	if res.Axis.Root[1] <= res.Axis.Tip[1] {
		t.Fatalf("RootModeAnchor near bottom expected root.Y > tip.Y, got root=%v tip=%v", res.Axis.Root, res.Axis.Tip)
	}

	// RootModeBottom.
	opts.RootMode = RootModeBottom
	opts.RootAnchor = nil
	resBot, err := GenerateRibbonMesh(vert, opts)
	if err != nil {
		t.Fatalf("RootModeBottom failed: %v", err)
	}
	assertValidRibbonMesh(t, resBot, true)
	if resBot.Axis.Root[1] <= resBot.Axis.Tip[1] {
		t.Fatalf("RootModeBottom expected root.Y > tip.Y, got root=%v tip=%v", resBot.Axis.Root, resBot.Axis.Tip)
	}

	// Horizontal ribbon for Left / Right modes.
	horiz := image.NewNRGBA(image.Rect(0, 0, 100, 30))
	opaque := color.NRGBA{R: 255, G: 200, B: 100, A: 255}
	for y := 10; y <= 20; y++ {
		for x := 6; x <= 93; x++ {
			off := y*horiz.Stride + x*4
			horiz.Pix[off] = opaque.R
			horiz.Pix[off+1] = opaque.G
			horiz.Pix[off+2] = opaque.B
			horiz.Pix[off+3] = opaque.A
		}
	}

	opts.RootMode = RootModeLeft
	resL, err := GenerateRibbonMesh(horiz, opts)
	if err != nil {
		t.Fatalf("RootModeLeft failed: %v", err)
	}
	assertValidRibbonMesh(t, resL, true)
	if resL.Axis.Root[0] >= resL.Axis.Tip[0] {
		t.Fatalf("RootModeLeft expected root.X < tip.X, got root=%v tip=%v", resL.Axis.Root, resL.Axis.Tip)
	}

	opts.RootMode = RootModeRight
	resR, err := GenerateRibbonMesh(horiz, opts)
	if err != nil {
		t.Fatalf("RootModeRight failed: %v", err)
	}
	assertValidRibbonMesh(t, resR, true)
	if resR.Axis.Root[0] <= resR.Axis.Tip[0] {
		t.Fatalf("RootModeRight expected root.X > tip.X, got root=%v tip=%v", resR.Axis.Root, resR.Axis.Tip)
	}
}

func TestBoneCountZeroDisablesBonesAndSkin(t *testing.T) {
	img := makeVerticalStrand(40, 100, 20.0, 5.0, 10, 89)
	opts := DefaultOptions()
	opts.BoneCount = 0
	res, err := GenerateRibbonMesh(img, opts)
	if err != nil {
		t.Fatalf("GenerateRibbonMesh failed: %v", err)
	}
	assertValidRibbonMesh(t, res, false)
}

func TestEvaluateFlowWeight(t *testing.T) {
	if got := EvaluateFlowWeight(-0.5, 1.35); got != 0 {
		t.Fatalf("EvaluateFlowWeight(-0.5) = %g, want 0", got)
	}
	if got := EvaluateFlowWeight(0, 1.35); got != 0 {
		t.Fatalf("EvaluateFlowWeight(0) = %g, want 0", got)
	}
	if got := EvaluateFlowWeight(1, 1.35); got != 1 {
		t.Fatalf("EvaluateFlowWeight(1) = %g, want 1", got)
	}
	if got := EvaluateFlowWeight(1.5, 1.35); got != 1 {
		t.Fatalf("EvaluateFlowWeight(1.5) = %g, want 1", got)
	}
	prev := 0.0
	for i := 1; i <= 10; i++ {
		w := EvaluateFlowWeight(float64(i)/10.0, 1.35)
		if w <= prev {
			t.Fatalf("EvaluateFlowWeight not strictly increasing at %d/10: %g <= %g", i, w, prev)
		}
		prev = w
	}
}

func TestOptionClampingAndErrors(t *testing.T) {
	if _, err := ExtractMedialAxis(nil, DefaultOptions()); err == nil {
		t.Fatal("expected error for nil image")
	}
	empty := image.NewNRGBA(image.Rect(0, 0, 0, 0))
	if _, err := ExtractMedialAxis(empty, DefaultOptions()); err == nil {
		t.Fatal("expected error for empty image")
	}
	blank := image.NewNRGBA(image.Rect(0, 0, 20, 20))
	if _, err := ExtractMedialAxis(blank, DefaultOptions()); err == nil {
		t.Fatal("expected error for blank image")
	}

	img := makeVerticalStrand(40, 100, 20.0, 5.0, 10, 89)
	opts := DefaultOptions()
	opts.SpineSegments = 1 // clamp to 3
	opts.CrossCols = 1     // clamp to 2
	res, err := GenerateRibbonMesh(img, opts)
	if err != nil {
		t.Fatalf("clamped low opts failed: %v", err)
	}
	if res.Rows != 4 || res.Cols != 2 {
		t.Fatalf("got %dx%d, want clamped 4x2", res.Rows, res.Cols)
	}
	assertValidRibbonMesh(t, res, true)

	opts.SpineSegments = 200 // clamp to 64
	opts.CrossCols = 50      // clamp to 9
	resHi, err := GenerateRibbonMesh(img, opts)
	if err != nil {
		t.Fatalf("clamped high opts failed: %v", err)
	}
	if resHi.Rows != 65 || resHi.Cols != 9 {
		t.Fatalf("got %dx%d, want clamped 65x9", resHi.Rows, resHi.Cols)
	}
	assertValidRibbonMesh(t, resHi, true)
}

func TestNonZeroImageBoundsOrigin(t *testing.T) {
	sub := image.NewNRGBA(image.Rect(100, 200, 140, 300))
	opaque := color.NRGBA{R: 120, G: 220, B: 180, A: 255}
	for y := 210; y < 290; y++ {
		for x := 115; x < 125; x++ {
			sub.SetNRGBA(x, y, opaque)
		}
	}
	res, err := GenerateRibbonMesh(sub, DefaultOptions())
	if err != nil {
		t.Fatalf("GenerateRibbonMesh on offset bounds failed: %v", err)
	}
	assertValidRibbonMesh(t, res, true)
	if res.Axis.Root[0] < 0 || res.Axis.Root[0] > 40 || res.Axis.Root[1] < 0 || res.Axis.Root[1] > 100 {
		t.Fatalf("expected crop-local coords in [0,40]x[0,100], got root=%v", res.Axis.Root)
	}

	// SubImage slice sharing parent Pix buffer.
	parent := image.NewNRGBA(image.Rect(0, 0, 200, 200))
	for y := 60; y < 140; y++ {
		for x := 105; x < 115; x++ {
			parent.SetNRGBA(x, y, opaque)
		}
	}
	cropped := parent.SubImage(image.Rect(90, 50, 130, 150)).(*image.NRGBA)
	resSub, err := GenerateRibbonMesh(cropped, DefaultOptions())
	if err != nil {
		t.Fatalf("GenerateRibbonMesh on SubImage failed: %v", err)
	}
	assertValidRibbonMesh(t, resSub, true)
	if resSub.Axis.Root[0] < 15 || resSub.Axis.Root[0] > 25 {
		t.Fatalf("expected SubImage crop-local X near 20, got %v", resSub.Axis.Root)
	}
}
