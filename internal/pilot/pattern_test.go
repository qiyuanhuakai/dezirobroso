package pilot

import (
	"image"
	"image/color"
	"math"
	"testing"
)

func TestPatternFillLifecycleValidateAndPalette(t *testing.T) {
	p := &PatternFill{
		Kind:       PatternScreentone,
		TileWidth:  12,
		TileHeight: 12,
		Scale:      1.0,
		Angle:      30,
		OffsetX:    4,
		OffsetY:    6,
		Foreground: "$ink",
		Background: "$paper",
		Density:    0.35,
	}
	resolved, err := p.ResolvePalette(map[string]string{
		"ink":   "#112233",
		"paper": "#f8f4ec",
	})
	if err != nil {
		t.Fatalf("ResolvePalette failed: %v", err)
	}
	if resolved.Foreground != "#112233" || resolved.Background != "#f8f4ec" {
		t.Fatalf("unexpected resolved colors: %+v", resolved)
	}
	if err := resolved.Validate(); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}
	cp := resolved.Clone()
	if !resolved.Equal(cp) {
		t.Fatal("Clone should equal original")
	}
	tr := resolved.Transform(func(x, y float64) (float64, float64) { return x * 2, y + 10 }, 2.0, 15, "")
	if tr.OffsetX != 8 || tr.OffsetY != 16 || tr.Scale != 2.0 || tr.Angle != 45 {
		t.Fatalf("unexpected transformed pattern: %+v", tr)
	}
	if resolved.Equal(tr) {
		t.Fatal("Transform should not mutate original")
	}

	bad := []*PatternFill{
		{Kind: "bogus", TileWidth: 8, TileHeight: 8},
		{Kind: PatternDots, TileWidth: 0, TileHeight: 8},
		{Kind: PatternDots, TileWidth: 8, TileHeight: 2048},
		{Kind: PatternDots, TileWidth: 8, TileHeight: 8, Scale: 100},
		{Kind: PatternDots, TileWidth: 8, TileHeight: 8, Angle: 400},
		{Kind: PatternDots, TileWidth: 8, TileHeight: 8, Density: 1.5},
		{Kind: PatternDots, TileWidth: 8, TileHeight: 8, SymbolID: "x"},
		{Kind: PatternSymbol, TileWidth: 8, TileHeight: 8},
		{Kind: PatternImage, TileWidth: 8, TileHeight: 8},
	}
	for i, b := range bad {
		if err := b.Validate(); err == nil {
			t.Errorf("case %d: expected validation error for %+v", i, b)
		}
	}
}

func TestPatternFillPrepareAndSampleAllKinds(t *testing.T) {
	proceduralKinds := []string{
		PatternDots,
		PatternStripes,
		PatternChecker,
		PatternCrosshatch,
		PatternScreentone,
	}
	for _, kind := range proceduralKinds {
		p := &PatternFill{
			Kind:       kind,
			TileWidth:  16,
			TileHeight: 16,
			Foreground: "#203040",
			Background: "#ffffff",
			Density:    0.4,
		}
		pp, err := p.PreparePattern(nil, 1)
		if err != nil {
			t.Fatalf("kind %s PreparePattern failed: %v", kind, err)
		}
		// Repeating seamless check: sampling (x, y) and (x+16, y+16) must match exactly.
		var fgHits, bgHits int
		for y := range 16 {
			for x := range 16 {
				c1 := pp.Sample(x, y)
				c2 := pp.Sample(x+16, y+16)
				c3 := pp.Sample(x-32, y-16)
				if c1 != c2 || c1 != c3 {
					t.Fatalf("kind %s not seamlessly periodic at (%d,%d): %v vs %v vs %v", kind, x, y, c1, c2, c3)
				}
				if c1.R < 30000 {
					fgHits++
				} else {
					bgHits++
				}
			}
		}
		if fgHits == 0 || bgHits == 0 {
			t.Fatalf("kind %s expected both foreground (%d) and background (%d) pixels", kind, fgHits, bgHits)
		}
	}

	// Rotated pattern check: 90-degree rotation of vertical stripes becomes horizontal stripes.
	stripes90 := &PatternFill{
		Kind:       PatternStripes,
		TileWidth:  16,
		TileHeight: 16,
		Angle:      90,
		Foreground: "#000000",
		Background: "#ffffff",
		Density:    0.5,
	}
	pp90, err := stripes90.PreparePattern(nil, 1)
	if err != nil {
		t.Fatal(err)
	}
	// Along constant y=2, x=0..15 should all have identical brightness (horizontal stripe).
	ref := pp90.Sample(0, 2)
	for x := 1; x < 16; x++ {
		if got := pp90.Sample(x, 2); got != ref {
			t.Fatalf("90-deg stripe varied along X at x=%d: %v vs %v", x, got, ref)
		}
	}

	// Image pattern with nearest filter check.
	pngB64 := makeTestPNGDataBase64(t, 2, 2, func(x, y int) color.NRGBA {
		if (x+y)%2 == 0 {
			return color.NRGBA{R: 255, G: 0, B: 0, A: 255}
		}
		return color.NRGBA{R: 0, G: 0, B: 255, A: 255}
	})
	imgPat := &PatternFill{
		Kind:       PatternImage,
		TileWidth:  2,
		TileHeight: 2,
		Image:      &RasterImageSpec{DataBase64: pngB64, X: 0, Y: 0, Width: 2, Height: 2, Filter: ImageFilterNearest},
	}
	ppImg, err := imgPat.PreparePattern(nil, 1)
	if err != nil {
		t.Fatalf("image pattern prepare failed: %v", err)
	}
	if c := ppImg.Sample(0, 0); c.R != 65535 || c.B != 0 {
		t.Fatalf("expected red at (0,0), got %+v", c)
	}
	if c := ppImg.Sample(1, 0); c.B != 65535 || c.R != 0 {
		t.Fatalf("expected blue at (1,0), got %+v", c)
	}

	// Symbol pattern with pre-rendered tile.
	tile := image.NewRGBA64(image.Rect(0, 0, 4, 4))
	tile.SetRGBA64(0, 0, color.RGBA64{R: 0, G: 65535, B: 0, A: 65535})
	symPat := &PatternFill{
		Kind:       PatternSymbol,
		TileWidth:  4,
		TileHeight: 4,
		SymbolID:   "star",
	}
	if _, err := symPat.PreparePattern(nil, 1); err == nil {
		t.Fatal("symbol pattern without tileImg must return error")
	}
	ppSym, err := symPat.PreparePattern(tile, 1)
	if err != nil {
		t.Fatalf("symbol pattern with tileImg failed: %v", err)
	}
	if got := ppSym.Sample(4, 4); got != ppSym.Sample(0, 0) || got.G == 0 {
		t.Fatalf("symbol tile wrap failed: (0,0)=%+v (4,4)=%+v", ppSym.Sample(0, 0), got)
	}
}

func TestGradientPigmentAndAlongStroke(t *testing.T) {
	// Subtractive pigment gradient: Blue + Yellow -> Vivid Green midpoint (not muddy gray!).
	g := &Gradient{
		Kind:        GradientLinear,
		Start:       [2]float64{0, 0},
		End:         [2]float64{100, 0},
		ColorSpace:  GradientSpacePigment,
		AlongStroke: true,
		Stops: []GradientStop{
			{Offset: 0, Color: "#0000ff"},
			{Offset: 1, Color: "#ffff00"},
		},
	}
	if err := g.Validate(); err != nil {
		t.Fatalf("pigment along_stroke gradient validate failed: %v", err)
	}
	cp := g.Clone()
	if !g.Equal(cp) {
		t.Fatal("Clone should preserve AlongStroke and pigment ColorSpace")
	}
	cp.AlongStroke = false
	if g.Equal(cp) {
		t.Fatal("Equal must detect AlongStroke change")
	}
	if gradientCacheKey(g) == gradientCacheKey(cp) {
		t.Fatal("gradientCacheKey must distinguish AlongStroke")
	}

	// Mesh gradient rejects AlongStroke.
	meshBad := &Gradient{
		Kind:        GradientMesh,
		AlongStroke: true,
		Points: []MeshPoint{
			{X: 0, Y: 0, Color: "#0000ff"},
			{X: 10, Y: 10, Color: "#ffff00"},
		},
	}
	if err := meshBad.Validate(); err == nil {
		t.Fatal("mesh gradient should reject along_stroke")
	}

	pg, err := prepareGradient(g, 1)
	if err != nil {
		t.Fatalf("prepareGradient failed: %v", err)
	}

	// Endpoints exact.
	r0, g0, b0, a0 := pg.sampleAtT(0)
	if r0 != 0 || g0 != 0 || b0 != 65535 || a0 != 65535 {
		t.Fatalf("t=0 endpoint mismatch: %d,%d,%d,%d", r0, g0, b0, a0)
	}
	r1, g1, b1, a1 := pg.sampleAtT(1)
	if r1 != 65535 || g1 != 65535 || b1 != 0 || a1 != 65535 {
		t.Fatalf("t=1 endpoint mismatch: %d,%d,%d,%d", r1, g1, b1, a1)
	}

	// Midpoint of Blue + Yellow in pigment space must be clearly GREEN (G >> R and G >> B).
	rm, gm, bm, am := pg.sampleAtT(0.5)
	if am != 65535 {
		t.Fatalf("unexpected alpha %d", am)
	}
	if !(gm > rm+10000 && gm > bm+5000) {
		t.Fatalf("expected vivid green midpoint for blue+yellow pigment mix, got RGB16=(%d, %d, %d)", rm, gm, bm)
	}

	// Red + Yellow -> Rich Orange (R > G > B, B near 0).
	ry := &Gradient{
		Kind:       GradientLinear,
		Start:      [2]float64{0, 0},
		End:        [2]float64{10, 0},
		ColorSpace: GradientSpacePigment,
		Stops: []GradientStop{
			{Offset: 0, Color: "#ff0000"},
			{Offset: 1, Color: "#ffff00"},
		},
	}
	pgRY, err := prepareGradient(ry, 1)
	if err != nil {
		t.Fatal(err)
	}
	ro, go_, bo, _ := pgRY.sampleAtT(0.5)
	if !(ro > 50000 && go_ > 20000 && go_ < ro && bo < 5000) {
		t.Fatalf("expected rich orange for red+yellow pigment mix, got RGB16=(%d, %d, %d)", ro, go_, bo)
	}

	// Exact round-trip through pigment encode/decode for arbitrary colors.
	for _, rgb := range [][3]uint16{
		{0, 0, 0},
		{65535, 65535, 65535},
		{50000, 12000, 34000},
		{10000, 55000, 20000},
	} {
		ks := gradEncodePigmentKS(float64(rgb[0]), float64(rgb[1]), float64(rgb[2]))
		dr, dg, db := gradDecodePigmentKS(ks)
		if math.Abs(float64(dr)-float64(rgb[0])) > 3 ||
			math.Abs(float64(dg)-float64(rgb[1])) > 3 ||
			math.Abs(float64(db)-float64(rgb[2])) > 3 {
			t.Fatalf("pigment round-trip drift: in=%v out=(%d,%d,%d)", rgb, dr, dg, db)
		}
	}

	// Mesh gradient with pigment space works too.
	meshPigment := &Gradient{
		Kind:       GradientMesh,
		ColorSpace: GradientSpacePigment,
		Points: []MeshPoint{
			{X: 0, Y: 0, Color: "#0000ff"},
			{X: 100, Y: 0, Color: "#ffff00"},
		},
	}
	pgMesh, err := prepareGradient(meshPigment, 1)
	if err != nil {
		t.Fatal(err)
	}
	mr, mg, mb, _ := pgMesh.sample(50, 0)
	if !(mg > mr+10000 && mg > mb+5000) {
		t.Fatalf("expected green midpoint in pigment mesh gradient, got (%d,%d,%d)", mr, mg, mb)
	}

	// TransformGradient preserves AlongStroke.
	tr := TransformGradient(g, func(x, y float64) (float64, float64) { return x + 10, y + 20 }, 1, 0, "")
	if !tr.AlongStroke || tr.ColorSpace != GradientSpacePigment {
		t.Fatalf("TransformGradient dropped AlongStroke or ColorSpace: %+v", tr)
	}
}
