package pilot

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestV0437ColorBalance(t *testing.T) {
	tTrue := true
	tFalse := false

	cbDefault := &ColorBalanceSpec{Midtones: [3]float64{0.6, 0, -0.4}}
	cbExplicitTrue := &ColorBalanceSpec{Midtones: [3]float64{0.6, 0, -0.4}, PreserveLuma: &tTrue}
	cbFalse := &ColorBalanceSpec{Midtones: [3]float64{0.6, 0, -0.4}, PreserveLuma: &tFalse}

	if err := cbDefault.Validate(); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}
	if cbDefault.IsZero() {
		t.Fatal("expected non-zero ColorBalanceSpec")
	}
	if !(&ColorBalanceSpec{}).IsZero() {
		t.Fatal("expected empty ColorBalanceSpec to be zero")
	}
	if !cbDefault.Equal(cbDefault.Clone()) {
		t.Fatal("Clone should equal original")
	}
	if !cbDefault.Equal(cbExplicitTrue) {
		t.Fatal("nil PreserveLuma should equal explicit true")
	}
	if cbDefault.Equal(cbFalse) {
		t.Fatal("PreserveLuma true should not equal false")
	}
	if err := (&ColorBalanceSpec{Shadows: [3]float64{1.2, 0, 0}}).Validate(); err == nil {
		t.Fatal("expected error for shadows out of [-1, 1]")
	}
	if err := (&ColorBalanceSpec{Highlights: [3]float64{0, math.NaN(), 0}}).Validate(); err == nil {
		t.Fatal("expected error for NaN highlights")
	}

	// Build 3 tonal swatches: shadow (0.15), midtone (0.50), highlight (0.85) + semi-transparent + empty.
	makeSwatches := func() *image.RGBA64 {
		img := image.NewRGBA64(image.Rect(0, 0, 5, 1))
		img.SetRGBA64(0, 0, color.RGBA64{R: 9830, G: 9830, B: 9830, A: 65535})   // ~0.15
		img.SetRGBA64(1, 0, color.RGBA64{R: 32768, G: 32768, B: 32768, A: 65535}) // ~0.50
		img.SetRGBA64(2, 0, color.RGBA64{R: 55705, G: 55705, B: 55705, A: 65535}) // ~0.85
		img.SetRGBA64(3, 0, color.RGBA64{R: 16384, G: 16384, B: 16384, A: 32768}) // ~0.50 @ 50% alpha
		return img
	}

	// 1. PreserveLuma=true (default) shifts midtone warm (R up, B down) while preserving exact Rec.709 luminance.
	img1 := makeSwatches()
	adj1 := &ColorAdjust{ColorBalance: cbDefault}
	adj1.ApplyRGBA64(img1)
	mid1 := img1.RGBA64At(1, 0)
	if !(mid1.R > mid1.G && mid1.G > mid1.B) {
		t.Fatalf("midtones [0.6, 0, -0.4] should warm midtone (R > G > B), got %+v", mid1)
	}
	origMidLum := 32768.0 / 65535.0
	gotMidLum := rec709Lum(float64(mid1.R)/65535.0, float64(mid1.G)/65535.0, float64(mid1.B)/65535.0)
	if math.Abs(gotMidLum-origMidLum) > 0.002 {
		t.Fatalf("PreserveLuma=true drifted Rec.709 luminance: got %.5f want %.5f", gotMidLum, origMidLum)
	}
	// Semi-transparent pixel keeps exact alpha and premul invariant; empty stays empty.
	semi := img1.RGBA64At(3, 0)
	if semi.A != 32768 || semi.R > semi.A || semi.G > semi.A || semi.B > semi.A || semi.R <= semi.B {
		t.Fatalf("semi-transparent pixel invalid after ColorBalance: %+v", semi)
	}
	if img1.RGBA64At(4, 0).A != 0 {
		t.Fatal("transparent pixel must stay transparent")
	}

	// 2. PreserveLuma=false allows luminance shift.
	img2 := makeSwatches()
	adj2 := &ColorAdjust{ColorBalance: &ColorBalanceSpec{Midtones: [3]float64{0.8, 0.8, 0.8}, PreserveLuma: &tFalse}}
	adj2.ApplyRGBA64(img2)
	mid2 := img2.RGBA64At(1, 0)
	if mid2.R <= 45000 {
		t.Fatalf("PreserveLuma=false positive balance should brighten midtone, got %+v", mid2)
	}

	// 3. Zone isolation: Shadows shift leaves midtone (0.5) and highlight (0.85) untouched;
	// Highlights shift leaves shadow (0.15) and midtone (0.5) untouched.
	imgSh := makeSwatches()
	(&ColorAdjust{ColorBalance: &ColorBalanceSpec{Shadows: [3]float64{0.8, 0, -0.8}}}).ApplyRGBA64(imgSh)
	if imgSh.RGBA64At(0, 0).R <= imgSh.RGBA64At(0, 0).B {
		t.Fatalf("shadows balance should warm shadow swatch, got %+v", imgSh.RGBA64At(0, 0))
	}
	if imgSh.RGBA64At(1, 0).R != 32768 || imgSh.RGBA64At(2, 0).R != 55705 {
		t.Fatalf("shadows balance should not alter midtone/highlight: mid=%+v hi=%+v", imgSh.RGBA64At(1, 0), imgSh.RGBA64At(2, 0))
	}

	imgHi := makeSwatches()
	(&ColorAdjust{ColorBalance: &ColorBalanceSpec{Highlights: [3]float64{-0.8, 0, 0.8}}}).ApplyRGBA64(imgHi)
	if imgHi.RGBA64At(2, 0).B <= imgHi.RGBA64At(2, 0).R {
		t.Fatalf("highlights balance should cool highlight swatch, got %+v", imgHi.RGBA64At(2, 0))
	}
	if imgHi.RGBA64At(0, 0).R != 9830 || imgHi.RGBA64At(1, 0).R != 32768 {
		t.Fatalf("highlights balance should not alter shadow/midtone: sh=%+v mid=%+v", imgHi.RGBA64At(0, 0), imgHi.RGBA64At(1, 0))
	}
}

func TestV0437SelectiveColor(t *testing.T) {
	// Validation checks
	if err := (&ColorAdjust{SelectiveColor: []SelectiveColorRule{{Target: "invalid"}}}).Validate(); err == nil {
		t.Fatal("expected error for invalid target")
	}
	if err := (&ColorAdjust{SelectiveColor: []SelectiveColorRule{{Target: "reds", Cyan: 1.5}}}).Validate(); err == nil {
		t.Fatal("expected error for cyan > 1")
	}
	if err := (&ColorAdjust{SelectiveColor: []SelectiveColorRule{{Target: "reds", HueRange: 200}}}).Validate(); err == nil {
		t.Fatal("expected error for hue_range_deg > 180")
	}
	tooMany := make([]SelectiveColorRule, MaxSelectiveColorRules+1)
	for i := range tooMany {
		tooMany[i] = SelectiveColorRule{Target: "reds"}
	}
	if err := (&ColorAdjust{SelectiveColor: tooMany}).Validate(); err == nil {
		t.Fatal("expected error for > MaxSelectiveColorRules")
	}

	// 1. Hue target isolation: rotate "reds" +120 deg -> pure red turns green,
	// while pure blue and neutral mid-gray remain completely unchanged.
	img := image.NewRGBA64(image.Rect(0, 0, 4, 1))
	img.SetRGBA64(0, 0, color.RGBA64{R: 65535, G: 0, B: 0, A: 65535})     // pure red
	img.SetRGBA64(1, 0, color.RGBA64{R: 0, G: 0, B: 65535, A: 65535})     // pure blue
	img.SetRGBA64(2, 0, color.RGBA64{R: 32768, G: 32768, B: 32768, A: 65535}) // mid-gray
	img.SetRGBA64(3, 0, color.RGBA64{R: 65535, G: 65535, B: 0, A: 65535}) // yellow (60 deg > default 45 deg)

	adj := &ColorAdjust{
		SelectiveColor: []SelectiveColorRule{
			{Target: "reds", HueShift: 120},
		},
	}
	if err := adj.Validate(); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}
	adj.ApplyRGBA64(img)

	pRed := img.RGBA64At(0, 0)
	if pRed.G < 65000 || pRed.R > 200 || pRed.B > 200 {
		t.Fatalf("selective reds +120 deg should turn red to green, got %+v", pRed)
	}
	if img.RGBA64At(1, 0) != (color.RGBA64{R: 0, G: 0, B: 65535, A: 65535}) {
		t.Fatalf("selective reds should not touch pure blue, got %+v", img.RGBA64At(1, 0))
	}
	if img.RGBA64At(2, 0) != (color.RGBA64{R: 32768, G: 32768, B: 32768, A: 65535}) {
		t.Fatalf("selective reds should not touch gray, got %+v", img.RGBA64At(2, 0))
	}
	if img.RGBA64At(3, 0) != (color.RGBA64{R: 65535, G: 65535, B: 0, A: 65535}) {
		t.Fatalf("selective reds (range 45) should not touch yellow (60 deg), got %+v", img.RGBA64At(3, 0))
	}

	// 2. Tonal targets (whites, neutrals, blacks) + CMY shift.
	tonal := image.NewRGBA64(image.Rect(0, 0, 3, 1))
	tonal.SetRGBA64(0, 0, color.RGBA64{R: 0, G: 0, B: 0, A: 65535})           // black
	tonal.SetRGBA64(1, 0, color.RGBA64{R: 32768, G: 32768, B: 32768, A: 65535}) // neutral
	tonal.SetRGBA64(2, 0, color.RGBA64{R: 65535, G: 65535, B: 65535, A: 65535}) // white

	tonalAdj := &ColorAdjust{
		SelectiveColor: []SelectiveColorRule{
			{Target: "blacks", Cyan: -0.6},   // adds red to blacks only
			{Target: "neutrals", Magenta: -0.6}, // adds green to neutrals only
			{Target: "whites", Yellow: 0.6},  // removes blue from whites only (warm)
		},
	}
	if err := tonalAdj.Validate(); err != nil {
		t.Fatalf("tonal Validate failed: %v", err)
	}
	tonalAdj.ApplyRGBA64(tonal)

	pBlk := tonal.RGBA64At(0, 0)
	pNeu := tonal.RGBA64At(1, 0)
	pWht := tonal.RGBA64At(2, 0)
	if !(pBlk.R > 15000 && pBlk.G == 0 && pBlk.B == 0) {
		t.Fatalf("blacks rule expected lifted R only, got %+v", pBlk)
	}
	if !(pNeu.G > 45000 && pNeu.R == 32768 && pNeu.B == 32768) {
		t.Fatalf("neutrals rule expected lifted G only, got %+v", pNeu)
	}
	if !(pWht.R == 65535 && pWht.G == 65535 && pWht.B < 50000) {
		t.Fatalf("whites rule expected reduced B only, got %+v", pWht)
	}

	// 3. Custom hue target (orange at 30 deg, narrow range 20 deg).
	orangeImg := image.NewRGBA64(image.Rect(0, 0, 2, 1))
	orangeImg.SetRGBA64(0, 0, color.RGBA64{R: 65535, G: 32768, B: 0, A: 65535}) // hue=30 deg
	orangeImg.SetRGBA64(1, 0, color.RGBA64{R: 65535, G: 0, B: 0, A: 65535})     // hue=0 deg
	customAdj := &ColorAdjust{
		SelectiveColor: []SelectiveColorRule{
			{Target: "custom", HueCenter: 30, HueRange: 20, Saturation: -1.0},
		},
	}
	customAdj.ApplyRGBA64(orangeImg)
	pOrg := orangeImg.RGBA64At(0, 0)
	if math.Abs(float64(pOrg.R)-float64(pOrg.G)) > 2 || math.Abs(float64(pOrg.G)-float64(pOrg.B)) > 2 {
		t.Fatalf("custom orange target should desaturate orange to gray, got %+v", pOrg)
	}
	if orangeImg.RGBA64At(1, 0) != (color.RGBA64{R: 65535, G: 0, B: 0, A: 65535}) {
		t.Fatalf("custom orange target (range 20) should not touch red (0 deg), got %+v", orangeImg.RGBA64At(1, 0))
	}
}

func makeIdentityCube3D(n int) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "# Identity 3D LUT\nTITLE \"Identity %d\"\nDOMAIN_MIN 0.0 0.0 0.0\nDOMAIN_MAX 1.0 1.0 1.0\nLUT_3D_SIZE %d\n", n, n)
	inv := 1.0 / float64(n-1)
	for bi := range n {
		for gi := range n {
			for ri := range n {
				fmt.Fprintf(&sb, "%.6f %.6f %.6f\n", float64(ri)*inv, float64(gi)*inv, float64(bi)*inv)
			}
		}
	}
	return sb.String()
}

func TestV0437CubeLUT3DAnd1D(t *testing.T) {
	// 1. Identity 3D LUT exact roundtrip.
	idCube := makeIdentityCube3D(5)
	lut, err := ParseCubeLUT(idCube)
	if err != nil {
		t.Fatalf("ParseCubeLUT identity failed: %v", err)
	}
	if lut.Title != "Identity 5" || !lut.Is3D || lut.Size != 5 {
		t.Fatalf("unexpected metadata: %+v", lut)
	}
	testPts := [][3]float64{
		{0, 0, 0}, {1, 1, 1}, {0.5, 0.5, 0.5},
		{0.17, 0.42, 0.83}, {0.91, 0.13, 0.37}, {0.33, 0.77, 0.11},
		{0.62, 0.25, 0.79}, {0.21, 0.84, 0.55}, {0.73, 0.61, 0.09},
	}
	for _, pt := range testPts {
		r, g, b := lut.Eval(pt[0], pt[1], pt[2])
		if math.Abs(r-pt[0]) > 1e-6 || math.Abs(g-pt[1]) > 1e-6 || math.Abs(b-pt[2]) > 1e-6 {
			t.Fatalf("identity 3D LUT drift at %v: got (%g,%g,%g)", pt, r, g, b)
		}
	}

	// 2. Exact tetrahedral interpolation verification on a 2x2x2 cube where
	// off-diagonal corner (1,0,0) = 1.0 and all others = 0.0 -> tetrahedral
	// MUST give 0.0 on the neutral diagonal (0.5, 0.5, 0.5) (whereas trilinear
	// would wrongly bleed 0.125 onto the gray axis!), and exact barycentric
	// weights in each of the 6 Kuhn tetrahedra!
	// Adobe order: (0,0,0), (1,0,0), (0,1,0), (1,1,0), (0,0,1), (1,0,1), (0,1,1), (1,1,1).
	tetCube := `
# Tetrahedron verification cube
LUT_3D_SIZE 2
0.0 0.0 0.0
1.0 0.0 0.0
0.0 1.0 0.0
0.5 0.5 0.0
0.0 0.0 1.0
0.5 0.0 0.5
0.0 0.5 0.5
1.0 1.0 1.0
`
	tetLUT, err := ParseCubeLUT(tetCube)
	if err != nil {
		t.Fatalf("ParseCubeLUT tetCube failed: %v", err)
	}
	// Neutral diagonal (t, t, t) must map strictly to (t, t, t) with tetrahedral interpolation!
	for _, tv := range []float64{0.2, 0.5, 0.8} {
		r, g, b := tetLUT.Eval(tv, tv, tv)
		if math.Abs(r-tv) > 1e-9 || math.Abs(g-tv) > 1e-9 || math.Abs(b-tv) > 1e-9 {
			t.Fatalf("tetrahedral neutral diagonal failed at %.2f: got (%g,%g,%g)", tv, r, g, b)
		}
	}
	// Verify all 6 tetrahedra explicitly:
	// T1 (r>=g>=b): (0.7, 0.4, 0.1) -> (1-0.7)*c000 + (0.3)*c100 + (0.3)*c110 + (0.1)*c111
	//   R = 0.3*1 + 0.3*0.5 + 0.1*1 = 0.55, G = 0.3*0.5 + 0.1*1 = 0.25, B = 0.1
	tetCases := []struct {
		name      string
		in, want  [3]float64
	}{
		{"T1 r>=g>=b", [3]float64{0.7, 0.4, 0.1}, [3]float64{0.55, 0.25, 0.10}},
		{"T2 r>=b>g", [3]float64{0.7, 0.1, 0.4}, [3]float64{0.55, 0.10, 0.25}},
		{"T3 b>r>=g", [3]float64{0.4, 0.1, 0.7}, [3]float64{0.25, 0.10, 0.55}},
		{"T4 g>r>=b", [3]float64{0.4, 0.7, 0.1}, [3]float64{0.25, 0.55, 0.10}},
		{"T5 g>=b>r", [3]float64{0.1, 0.7, 0.4}, [3]float64{0.10, 0.55, 0.25}},
		{"T6 b>g>r", [3]float64{0.1, 0.4, 0.7}, [3]float64{0.10, 0.25, 0.55}},
	}
	for _, tc := range tetCases {
		r, g, b := tetLUT.Eval(tc.in[0], tc.in[1], tc.in[2])
		if math.Abs(r-tc.want[0]) > 1e-9 || math.Abs(g-tc.want[1]) > 1e-9 || math.Abs(b-tc.want[2]) > 1e-9 {
			t.Fatalf("%s at %v: got (%g,%g,%g) want %v", tc.name, tc.in, r, g, b, tc.want)
		}
	}

	// 3. Verify Adobe R-fastest / B-slowest indexing via R<->B swap LUT applied to an image.
	swapCube := `
TITLE "Swap R and B"
LUT_3D_SIZE 2
0 0 0
0 0 1
0 1 0
0 1 1
1 0 0
1 0 1
1 1 0
1 1 1
`
	img := image.NewRGBA64(image.Rect(0, 0, 2, 1))
	img.SetRGBA64(0, 0, color.RGBA64{R: 65535, G: 0, B: 0, A: 65535})
	img.SetRGBA64(1, 0, color.RGBA64{R: 65535, G: 0, B: 0, A: 65535})
	(&ColorAdjust{LUT3D: &LUT3DSpec{InlineCube: swapCube}}).ApplyRGBA64(img)
	pSwapped := img.RGBA64At(0, 0)
	if pSwapped.B < 65000 || pSwapped.R > 100 || pSwapped.G > 100 {
		t.Fatalf("R<->B swap 3D LUT expected pure blue, got %+v", pSwapped)
	}

	// Strength = 0.5 blends 50% between red and blue -> purple (32768, 0, 32768).
	imgHalf := image.NewRGBA64(image.Rect(0, 0, 1, 1))
	imgHalf.SetRGBA64(0, 0, color.RGBA64{R: 65535, G: 0, B: 0, A: 65535})
	(&ColorAdjust{LUT3D: &LUT3DSpec{InlineCube: swapCube, Strength: 0.5}}).ApplyRGBA64(imgHalf)
	pHalf := imgHalf.RGBA64At(0, 0)
	if math.Abs(float64(pHalf.R)-32768) > 5 || math.Abs(float64(pHalf.B)-32768) > 5 || pHalf.G != 0 {
		t.Fatalf("LUT3D strength=0.5 expected ~(32768,0,32768), got %+v", pHalf)
	}

	// 4. 1D .cube LUT with custom DOMAIN_MIN / DOMAIN_MAX.
	cube1D := `
TITLE "1D Contrast"
DOMAIN_MIN 0.2 0.2 0.2
DOMAIN_MAX 0.8 0.8 0.8
LUT_1D_SIZE 3
0.0 0.0 0.0 # inline comment
0.25 0.5 0.75
1.0 1.0 1.0
`
	lut1D, err := ParseCubeLUT(cube1D)
	if err != nil {
		t.Fatalf("ParseCubeLUT 1D failed: %v", err)
	}
	if lut1D.Is3D || lut1D.Size != 3 {
		t.Fatalf("unexpected 1D metadata: %+v", lut1D)
	}
	// At (0.5, 0.5, 0.5), normalized u = 0.5 -> table index 1 -> (0.25, 0.5, 0.75).
	r1, g1, b1 := lut1D.Eval(0.5, 0.5, 0.5)
	if math.Abs(r1-0.25) > 1e-9 || math.Abs(g1-0.5) > 1e-9 || math.Abs(b1-0.75) > 1e-9 {
		t.Fatalf("1D LUT midpoint = (%g,%g,%g), want (0.25, 0.5, 0.75)", r1, g1, b1)
	}
	// Below DOMAIN_MIN clamps to 0.
	rLo, _, _ := lut1D.Eval(0.1, 0.1, 0.1)
	if rLo != 0 {
		t.Fatalf("1D LUT below DOMAIN_MIN should clamp to 0, got %g", rLo)
	}

	// 5. File loading + sync.Map cache hit + cache invalidation on update.
	dir := t.TempDir()
	lutPath := filepath.Join(dir, "test_grade.cube")
	if err := os.WriteFile(lutPath, []byte(swapCube), 0o600); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	loaded1, err := LoadCubeLUTFile(lutPath)
	if err != nil {
		t.Fatalf("LoadCubeLUTFile (1) failed: %v", err)
	}
	loaded2, err := LoadCubeLUTFile(lutPath)
	if err != nil {
		t.Fatalf("LoadCubeLUTFile (2) failed: %v", err)
	}
	if loaded1 != loaded2 {
		t.Fatal("expected sync.Map cache hit returning identical *CubeLUT pointer")
	}
	// Update file with different content & bumped mtime -> cache must refresh.
	if err := os.WriteFile(lutPath, []byte(idCube), 0o600); err != nil {
		t.Fatalf("WriteFile update failed: %v", err)
	}
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(lutPath, future, future)
	loaded3, err := LoadCubeLUTFile(lutPath)
	if err != nil {
		t.Fatalf("LoadCubeLUTFile (3) failed: %v", err)
	}
	if loaded3 == loaded1 || loaded3.Size != 5 {
		t.Fatalf("expected cache invalidation after file update, got size=%d", loaded3.Size)
	}

	// 6. Error cases.
	badCubes := []string{
		"",
		"LUT_3D_SIZE 1\n0 0 0\n",
		"LUT_3D_SIZE 66\n",
		"LUT_1D_SIZE 1\n0 0 0\n",
		"LUT_1D_SIZE 4097\n",
		"LUT_1D_SIZE 2\nLUT_3D_SIZE 2\n0 0 0\n1 1 1\n",
		"LUT_1D_SIZE 2\n0 0 0\n", // missing entry
		"DOMAIN_MIN 1 0 0\nDOMAIN_MAX 0 1 1\nLUT_1D_SIZE 2\n0 0 0\n1 1 1\n",
		"LUT_1D_SIZE 2\n0 0 NaN\n1 1 1\n",
	}
	for i, bad := range badCubes {
		if _, err := ParseCubeLUT(bad); err == nil {
			t.Fatalf("bad cube %d unexpectedly parsed", i)
		}
	}
	if err := (&LUT3DSpec{File: lutPath, InlineCube: swapCube}).Validate(); err == nil {
		t.Fatal("expected error when both file and inline_cube are specified")
	}
	if err := (&LUT3DSpec{InlineCube: swapCube, Strength: 1.5}).Validate(); err == nil {
		t.Fatal("expected error for lut_3d strength > 1")
	}
}

func TestV0437ColorAdjustPipelineOrderAndCompat(t *testing.T) {
	// 1. Legacy ColorAdjust without v0.4.37 fields stays bit-for-bit identical and JSON omits new fields.
	legacy := &ColorAdjust{HueShift: 30, Saturation: 0.2, Contrast: 0.1}
	raw, err := json.Marshal(legacy)
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}
	js := string(raw)
	for _, absent := range []string{"color_balance", "selective_color", "lut_3d"} {
		if strings.Contains(js, absent) {
			t.Fatalf("legacy ColorAdjust JSON unexpectedly contains %q: %s", absent, js)
		}
	}

	// 2. Pipeline order test:
	// Input pixel is neutral mid-gray (0.5, 0.5, 0.5).
	// Stage 3 (ColorBalance) warms it toward red (Midtones [+1, -1, -1]).
	// Stage 4 (SelectiveColor) targets "reds" and shifts +120 deg -> turns it green!
	// Stage 7 (LUT3D) swaps R<->B (keeps green!).
	// If SelectiveColor had run BEFORE ColorBalance, mid-gray would NOT have matched "reds"!
	swapRB := "LUT_3D_SIZE 2\n0 0 0\n0 0 1\n0 1 0\n0 1 1\n1 0 0\n1 0 1\n1 1 0\n1 1 1\n"
	combo := &ColorAdjust{
		ColorBalance:   &ColorBalanceSpec{Midtones: [3]float64{1.0, -0.5, -0.5}},
		SelectiveColor: []SelectiveColorRule{{Target: "reds", HueShift: 120}},
		LUT3D:          &LUT3DSpec{InlineCube: swapRB},
	}
	if err := combo.Validate(); err != nil {
		t.Fatalf("combo.Validate failed: %v", err)
	}
	if !combo.Equal(combo.Clone()) {
		t.Fatal("combo.Clone != original")
	}
	resolved, err := combo.ResolvePalette(nil)
	if err != nil || !combo.Equal(resolved) {
		t.Fatalf("combo.ResolvePalette failed or mutated: %v", err)
	}

	img := image.NewRGBA64(image.Rect(0, 0, 2, 1))
	img.SetRGBA64(0, 0, color.RGBA64{R: 32768, G: 32768, B: 32768, A: 65535})
	img.SetRGBA64(1, 0, color.RGBA64{R: 32768, G: 32768, B: 32768, A: 65535})
	imgCopy := image.NewRGBA64(img.Bounds())
	copy(imgCopy.Pix, img.Pix)

	combo.ApplyRGBA64(img)
	combo.ApplyRGBA64(imgCopy)
	if !bytes.Equal(img.Pix, imgCopy.Pix) {
		t.Fatal("ColorAdjust v0.4.37 must be deterministic")
	}
	got := img.RGBA64At(0, 0)
	if !(got.G > got.R+10000 && got.G > got.B+10000) {
		t.Fatalf("expected ColorBalance(red) -> SelectiveColor(reds->green) -> LUT3D(swap R/B) to yield green, got %+v", got)
	}
}
