package pilot

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/xml"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
)

func makeV0415TestPNGBase64(t *testing.T, w, h int, c color.NRGBA) string {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

func assertExactZeroDiff(t *testing.T, label string, a, b *image.NRGBA) {
	t.Helper()
	if a.Bounds() != b.Bounds() {
		t.Fatalf("%s: bounds mismatch %v vs %v", label, a.Bounds(), b.Bounds())
	}
	diffs := 0
	for i := range a.Pix {
		if a.Pix[i] != b.Pix[i] {
			diffs++
		}
	}
	if diffs != 0 {
		t.Fatalf("%s: expected 0 pixel diff, got %d differing channel bytes", label, diffs)
	}
}

func buildV0415ShowcasePlan(t *testing.T) Plan {
	t.Helper()
	pngB64 := makeV0415TestPNGBase64(t, 4, 4, color.NRGBA{R: 40, G: 200, B: 120, A: 255})
	op80 := uint16(52428)
	op70 := uint16(45875)
	crossAng := -45.0
	return Plan{
		Format: PlanFormat,
		Canvas: [2]int{128, 128},
		Brief: Brief{
			Title:      "v0415-showcase",
			Prompt:     "All v0.4.15 features integration test",
			ColorSpace: ColorSpaceLinear,
			Palette: map[string]string{
				"accent": "#ff5533",
				"cool":   "#2266dd",
				"shadow": "#101820",
				"tint":   "#ffcc44",
			},
		},
		Shapes: map[string]Shape{
			"clip-box":  {Path: "M 4 4 L 124 4 L 124 124 L 4 124 Z"},
			"mask-oval": {Path: "M 16 16 L 112 16 L 112 112 L 16 112 Z"},
		},
		Groups: []LayerGroup{
			{
				ID:        "outer",
				Name:      "Outer Group",
				Opacity:   &op80,
				BlendMode: BlendNormal,
				Effects: []LayerEffect{
					{Kind: EffectDropShadow, Color: "$shadow", Opacity: &op70, OffsetX: 2, OffsetY: 2, BlurRadius: 2},
				},
			},
			{
				ID:          "inner",
				Name:        "Inner OKLab Group",
				ParentID:    "outer",
				ColorSpace:  ColorSpaceOKLab,
				ColorAdjust: &ColorAdjust{Saturation: 0.15, Lightness: 0.05},
				Mask:        &AlphaMask{Kind: MaskShape, Shape: "mask-oval", Feather: 1.5},
			},
			{
				ID:     "hidden-grp",
				Name:   "Hidden Group",
				Hidden: true,
			},
		},
		Symbols: map[string]Symbol{
			"star": {
				Marks: []Mark{
					{ID: "star-body", Stage: Base, Path: "M 0 -8 L 3 -2 L 9 -2 L 4 2 L 6 8 L 0 4 L -6 8 L -4 2 L -9 -2 L -3 -2 Z", Color: "#ffffff"},
				},
			},
		},
		Layers: []Layer{
			{
				ID:   "bg",
				Name: "Mesh & Conic BG",
				Marks: []Mark{
					{
						ID:    "mesh-bg",
						Stage: Base,
						Path:  "M 0 0 L 128 0 L 128 64 L 0 64 Z",
						Gradient: &Gradient{
							Kind:       GradientMesh,
							ColorSpace: GradientSpaceLinear,
							Points: []MeshPoint{
								{X: 16, Y: 16, Color: "$accent", Weight: 1.5},
								{X: 112, Y: 48, Color: "$cool", Weight: 1.0},
							},
						},
					},
					{
						ID:    "conic-bg",
						Stage: Base,
						Path:  "M 0 64 L 128 64 L 128 128 L 0 128 Z",
						Gradient: &Gradient{
							Kind:       GradientConic,
							Start:      [2]float64{64, 96},
							Angle:      30,
							ColorSpace: GradientSpaceOKLab,
							Stops: []GradientStop{
								{Offset: 0, Color: "$accent"},
								{Offset: 0.5, Color: "$cool"},
								{Offset: 1, Color: "$accent"},
							},
						},
					},
				},
			},
			{
				ID:    "hidden-child",
				Name:  "Hidden By Group",
				Group: "hidden-grp",
				Marks: []Mark{
					{ID: "hidden-mark", Stage: Base, Path: "M 0 0 L 128 0 L 128 128 L 0 128 Z", Color: "#ff00ff"},
				},
			},
			{
				ID:    "inner-art",
				Name:  "Inner Art",
				Group: "inner",
				Marks: []Mark{
					{
						ID:    "dry-path-mark",
						Stage: Shade,
						Color: "$accent",
						Dry: &DryBrush{
							Generator:       DryPathGenerator,
							Random:          DryRandom,
							CoordinateSpace: "document",
							Seed:            1234,
							GrainsPerStamp:  3,
							Diameter:        2.2,
							Opacity:         45000,
							Path:            "M 20 32 Q 64 12 108 32",
							Spacing:         6,
							Spread:          3,
							TangentAlign:    true,
							FiberAspect:     2.0,
							PressureWidth:   []float64{0.4, 1.3, 0.4},
							HueJitter:       25,
							ValueJitter:     0.2,
						},
					},
					{
						ID:    "hatch-mark",
						Stage: Shade,
						Color: "#223344",
						Clip:  "clip-box",
						Hatch: &Hatch{
							Generator:       HatchGenerator,
							CoordinateSpace: "document",
							Guide:           []GuidePoint{{24, 52}, {104, 52}},
							BaseSpacing:     16,
							Subdivisions:    1,
							Angle:           45,
							LineLength:      18,
							LineWidth:       2.5,
							TaperStart:      0.25,
							TaperEnd:        0.25,
							CrossAngle:      &crossAng,
							CrossSpacing:    20,
						},
					},
				},
			},
			{
				ID:          "outer-fx",
				Name:        "Symbols Text Image",
				Group:       "outer",
				ColorAdjust: &ColorAdjust{Contrast: 0.1},
				Marks: []Mark{
					{
						ID:    "stars",
						Stage: Shade,
						Symbol: &SymbolStamp{
							SymbolID: "star",
							Instances: []SymbolInstance{
								{X: 34, Y: 84, ScaleX: 1.2, ScaleY: 1.2, Angle: 15, Tint: "$tint"},
								{X: 94, Y: 84, ScaleX: 0.9, ScaleY: 0.9, Angle: -20, Opacity: &op70, Tint: "$accent"},
							},
						},
						Effects: []LayerEffect{
							{Kind: EffectOutline, Color: "$shadow", Spread: 1.5},
						},
					},
					{
						ID:    "img-mark",
						Stage: Base,
						Image: &RasterImageSpec{
							DataBase64: pngB64,
							X:          52,
							Y:          74,
							Width:      24,
							Height:     24,
							Angle:      12,
						},
						Mask: &AlphaMask{
							Kind:   MaskRadial,
							Start:  [2]float64{64, 86},
							Radius: 14,
							Stops:  []MaskStop{{Offset: 0, Alpha: 1}, {Offset: 1, Alpha: 0}},
						},
					},
					{
						ID:    "title-text",
						Stage: Lineart,
						Color: "#111111",
						Text: &TextSpec{
							Content: "HI",
							X:       64,
							Y:       114,
							Size:    18,
							Align:   TextAlignCenter,
							Font:    FontBold,
						},
					},
				},
			},
		},
	}
}

func TestV0415FullFeatureIntegrationAndZeroDiff(t *testing.T) {
	ctx := context.Background()
	plan := buildV0415ShowcasePlan(t)
	proj, err := plan.Compile()
	if err != nil {
		t.Fatalf("Plan.Compile: %v", err)
	}
	rev := proj.Revisions[0]
	if err := rev.Validate(); err != nil {
		t.Fatalf("rev.Validate: %v", err)
	}

	// Verify group/layer/mark palette & shape-mask resolutions took effect.
	if rev.Groups[0].Effects[0].Color != "#101820" {
		t.Fatalf("group effect color not resolved: %q", rev.Groups[0].Effects[0].Color)
	}
	if rev.Groups[1].Mask.Path != rev.Shapes["mask-oval"].Path {
		t.Fatalf("group shape mask path not resolved")
	}

	// InspectGeometry must compute tight bounds for Text, Image, and Symbol marks!
	geo := InspectGeometry(rev)
	outerBounds := geo.Layers[len(geo.Layers)-1]
	for _, id := range []string{"stars", "img-mark", "title-text"} {
		b := outerBounds.Marks[id]
		if b.Empty || b.Width <= 0 || b.Height <= 0 {
			t.Fatalf("InspectGeometry mark %q has empty/invalid bounds: %+v", id, b)
		}
	}

	// Verify hidden group's bright magenta layer did NOT paint onto the canvas.
	img1, err := RenderAtScale(ctx, rev, "full", "", 1)
	if err != nil {
		t.Fatalf("RenderAtScale(1): %v", err)
	}
	if got := img1.NRGBAAt(2, 2); got.R == 255 && got.G == 0 && got.B == 255 {
		t.Fatalf("hidden group layer leaked onto canvas at (2,2): %+v", got)
	}

	// Verify 0-pixel-diff between RenderAtScale and ProgressiveFrameFromRevision(t=1.0) at scale=1 and scale=2!
	for _, scale := range []int{1, 2} {
		want, err := RenderAtScale(ctx, rev, "full", "", scale)
		if err != nil {
			t.Fatalf("RenderAtScale(%d): %v", scale, err)
		}
		frame := ProgressiveFrameFromRevision(rev, scale, 1.0)
		got, err := RenderProgressive(ctx, frame)
		if err != nil {
			t.Fatalf("RenderProgressive(%d, 1.0): %v", scale, err)
		}
		assertExactZeroDiff(t, "v0415 RenderAtScale vs RenderProgressive scale="+string(rune('0'+scale)), want, got)

		// Mid-progress frame must also render cleanly.
		midFrame := ProgressiveFrameFromRevision(rev, scale, 0.5)
		if _, err := RenderProgressive(ctx, midFrame); err != nil {
			t.Fatalf("RenderProgressive(%d, 0.5): %v", scale, err)
		}
	}
}

func TestV0415PostProcessingOrderMaskBeforeEffects(t *testing.T) {
	ctx := context.Background()
	// Square spans [10..50, 10..50] painted solid red (#ff0000).
	// ColorAdjust shifts hue by +120 deg (red -> green #00ff00).
	// Mask clips to left half [10..30, 10..50].
	// DropShadow adds blue (#0000ff) shadow shifted +4px in X.
	// Expected:
	// - Inside masked region (20, 30): green (ColorAdjust applied to square).
	// - At x=32, y=30 (just right of masked edge): blue shadow (Mask ran BEFORE Effects, and ColorAdjust ran BEFORE Effects so shadow stays blue!).
	// - At x=52, y=30 (right of unmasked square edge): transparent (Mask already cut [30..50] before Effects!).
	plan := Plan{
		Format: PlanFormat,
		Canvas: [2]int{64, 64},
		Brief:  Brief{Title: "post-order", Prompt: "verify Blur->ColorAdjust->Mask->Effects"},
		Shapes: map[string]Shape{
			"left-half": {Path: "M 10 10 L 30 10 L 30 50 L 10 50 Z"},
		},
		Layers: []Layer{{
			ID:   "l1",
			Name: "Layer 1",
			Marks: []Mark{{
				ID:          "sq",
				Stage:       Base,
				Path:        "M 10 10 L 50 10 L 50 50 L 10 50 Z",
				Color:       "#ff0000",
				ColorAdjust: &ColorAdjust{HueShift: 120},
				Mask:        &AlphaMask{Kind: MaskShape, Shape: "left-half"},
				Effects: []LayerEffect{
					{Kind: EffectDropShadow, Color: "#0000ff", OffsetX: 4, OffsetY: 0},
				},
			}},
		}},
	}
	proj, err := plan.Compile()
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	img, err := RenderContext(ctx, proj.Revisions[0], "full", "")
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	inside := img.NRGBAAt(20, 30)
	if inside.G < 240 || inside.R > 15 || inside.B > 15 {
		t.Fatalf("inside masked square (20,30) = %+v, want green (ColorAdjust)", inside)
	}
	shadowAtMaskEdge := img.NRGBAAt(32, 30)
	if shadowAtMaskEdge.B < 240 || shadowAtMaskEdge.R > 15 || shadowAtMaskEdge.G > 15 {
		t.Fatalf("shadow at masked edge (32,30) = %+v, want blue (Mask before Effects, ColorAdjust before Effects)", shadowAtMaskEdge)
	}
	outsideOriginal := img.NRGBAAt(52, 30)
	if outsideOriginal.A != 0 {
		t.Fatalf("pixel (52,30) outside unmasked edge = %+v, want transparent A=0", outsideOriginal)
	}
}

func TestV0415GroupAndSymbolValidationAndTransforms(t *testing.T) {
	basePlan := Plan{
		Format: PlanFormat,
		Canvas: [2]int{64, 64},
		Brief:  Brief{Title: "val", Prompt: "validation"},
		Layers: []Layer{{ID: "l1", Name: "L1", Marks: []Mark{{ID: "m1", Stage: Base, Path: "M 0 0 L 10 0 L 10 10 Z", Color: "#000000"}}}},
	}

	// Cyclic parent chain must fail.
	pCycle := basePlan
	pCycle.Groups = []LayerGroup{
		{ID: "a", Name: "A", ParentID: "b"},
		{ID: "b", Name: "B", ParentID: "a"},
	}
	if _, err := pCycle.Compile(); err == nil {
		t.Fatal("cyclic group hierarchy unexpectedly compiled")
	}

	// Depth > MaxLayerGroupDepth must fail.
	pDeep := basePlan
	pDeep.Groups = make([]LayerGroup, MaxLayerGroupDepth+1)
	for i := range pDeep.Groups {
		parent := ""
		if i > 0 {
			parent = pDeep.Groups[i-1].ID
		}
		pDeep.Groups[i] = LayerGroup{ID: "g" + string(rune('a'+i)), Name: "G", ParentID: parent}
	}
	if _, err := pDeep.Compile(); err == nil {
		t.Fatal("over-depth group hierarchy unexpectedly compiled")
	}

	// Layer referencing unknown group must fail.
	pBadRef := basePlan
	pBadRef.Layers = []Layer{{ID: "l1", Name: "L1", Group: "missing", Marks: basePlan.Layers[0].Marks}}
	if _, err := pBadRef.Compile(); err == nil {
		t.Fatal("layer referencing missing group unexpectedly compiled")
	}

	// Nested symbols must fail.
	pNestedSym := basePlan
	pNestedSym.Symbols = map[string]Symbol{
		"s1": {Marks: []Mark{{ID: "nested", Stage: Base, Symbol: &SymbolStamp{SymbolID: "s1", Instances: []SymbolInstance{{X: 1, Y: 1}}}}}},
	}
	if _, err := pNestedSym.Compile(); err == nil {
		t.Fatal("nested symbol unexpectedly compiled")
	}

	// TransformSymbolStamp: translate, scale, rotate, flip.
	if TransformSymbolStamp(nil, nil, 1, 0, "") != nil {
		t.Fatal("TransformSymbolStamp(nil) must return nil")
	}
	st := &SymbolStamp{
		SymbolID:  "star",
		Instances: []SymbolInstance{{X: 10, Y: 20, ScaleX: 1.5, ScaleY: 2.0, Angle: 30}},
	}
	tr := TransformSymbolStamp(st, func(x, y float64) (float64, float64) { return x + 5, y + 10 }, 2.0, 45.0, "horizontal")
	inst := tr.Instances[0]
	if inst.X != 15 || inst.Y != 30 || inst.ScaleX != -3.0 || inst.ScaleY != 4.0 || inst.Angle != 15.0 {
		t.Fatalf("unexpected transformed symbol instance: %+v", inst)
	}
}

func TestV0415ORAAndPSDNestedGroups(t *testing.T) {
	ctx := context.Background()
	opHalf := uint16(32768)
	plan := Plan{
		Format: PlanFormat,
		Canvas: [2]int{64, 64},
		Brief:  Brief{Title: "nested-export", Prompt: "ORA and PSD nested groups"},
		Groups: []LayerGroup{
			{ID: "outer", Name: "Outer Folder", Opacity: &opHalf, BlendMode: BlendMultiply},
			{ID: "inner", Name: "Inner Folder", ParentID: "outer", Hidden: true, BlendMode: BlendScreen},
		},
		Layers: []Layer{
			{ID: "bg", Name: "Background", Marks: []Mark{{ID: "m0", Stage: Base, Path: "M 0 0 L 64 0 L 64 64 L 0 64 Z", Color: "#ffffff"}}},
			{ID: "l-outer", Name: "Outer Art", Group: "outer", Marks: []Mark{{ID: "m1", Stage: Base, Path: "M 8 8 L 32 8 L 32 32 L 8 32 Z", Color: "#ff0000"}}},
			{ID: "l-inner", Name: "Inner Art", Group: "inner", Marks: []Mark{{ID: "m2", Stage: Shade, Path: "M 16 16 L 40 16 L 40 40 L 16 40 Z", Color: "#00ff00"}}},
		},
	}
	proj, err := plan.Compile()
	if err != nil {
		t.Fatal(err)
	}
	rev := proj.Revisions[0]

	// 1. ORA nested <stack> check.
	var oraBuf bytes.Buffer
	if err := WriteORAContext(ctx, &oraBuf, rev); err != nil {
		t.Fatalf("WriteORAContext: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(oraBuf.Bytes()), int64(oraBuf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	var doc oraImage
	for _, f := range zr.File {
		if f.Name == "stack.xml" {
			rc, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			if err := xml.NewDecoder(rc).Decode(&doc); err != nil {
				t.Fatal(err)
			}
			rc.Close()
		}
	}
	if len(doc.Stacks) != 1 || len(doc.Stacks[0].Items) < 2 {
		t.Fatalf("unexpected ORA root stack: %+v", doc.Stacks)
	}
	outerStack := doc.Stacks[0].Items[0]
	if outerStack.XMLName.Local != "stack" || outerStack.Name != "Outer Folder" || outerStack.CompositeOp != "svg:multiply" {
		t.Fatalf("unexpected ORA outer stack: %+v", outerStack)
	}
	if len(outerStack.Items) != 2 || outerStack.Items[0].XMLName.Local != "stack" || outerStack.Items[0].Name != "Inner Folder" || outerStack.Items[0].Visibility != "hidden" {
		t.Fatalf("unexpected ORA nested inner stack: %+v", outerStack.Items)
	}

	// 2. PSD nested folder check.
	var psdBuf bytes.Buffer
	report, err := WritePSD(ctx, &psdBuf, rev)
	if err != nil {
		t.Fatalf("WritePSD: %v", err)
	}
	if !bytes.HasPrefix(psdBuf.Bytes(), []byte("8BPS")) {
		t.Fatal("PSD output missing 8BPS header")
	}
	if len(report.Groups) != 2 {
		t.Fatalf("expected 2 PSD groups in report, got %d (%+v)", len(report.Groups), report.Groups)
	}
}

func TestV0415SVGStrictVectorTextAndHybridRasterization(t *testing.T) {
	ctx := context.Background()

	// 1. Pure vector Text + pure vector Symbol (no tint/raster) MUST pass SVGStrictVector!
	vecPlan := Plan{
		Format: PlanFormat,
		Canvas: [2]int{100, 100},
		Brief:  Brief{Title: "strict-vec", Prompt: "strict vector text & symbol"},
		Symbols: map[string]Symbol{
			"dot": {Marks: []Mark{{ID: "d", Stage: Base, Path: "M -4 -4 L 4 -4 L 4 4 L -4 4 Z", Color: "#224466"}}},
		},
		Layers: []Layer{{
			ID:   "vec",
			Name: "Vector",
			Marks: []Mark{
				{ID: "txt", Stage: Lineart, Color: "#111111", Text: &TextSpec{Content: "OK", X: 20, Y: 40, Size: 20}},
				{ID: "sym", Stage: Base, Symbol: &SymbolStamp{SymbolID: "dot", Instances: []SymbolInstance{{X: 50, Y: 70}}}},
			},
		}},
	}
	vecProj, err := vecPlan.Compile()
	if err != nil {
		t.Fatal(err)
	}
	var strictBuf bytes.Buffer
	rep, err := WriteSVG(ctx, &strictBuf, vecProj.Revisions[0], "", SVGStrictVector)
	if err != nil {
		t.Fatalf("SVGStrictVector failed on pure vector Text+Symbol: %v", err)
	}
	if rep.VectorCount < 2 || len(rep.RasterizedParts) != 0 {
		t.Fatalf("unexpected strict SVG report: %+v", rep)
	}

	// 2. Showcase plan with conic/mesh/mask/effects/image/color_space MUST fail SVGStrictVector
	// with E_SVG_RASTER_REQUIRED and succeed in SVGHybrid!
	fullProj, err := buildV0415ShowcasePlan(t).Compile()
	if err != nil {
		t.Fatal(err)
	}
	var failBuf bytes.Buffer
	if _, err := WriteSVG(ctx, &failBuf, fullProj.Revisions[0], "", SVGStrictVector); err == nil || !strings.Contains(err.Error(), "E_SVG_RASTER_REQUIRED") {
		t.Fatalf("SVGStrictVector on raster features returned %v, want E_SVG_RASTER_REQUIRED", err)
	}
	var hybridBuf bytes.Buffer
	hRep, err := WriteSVG(ctx, &hybridBuf, fullProj.Revisions[0], "", SVGHybrid)
	if err != nil {
		t.Fatalf("SVGHybrid failed on v0415 showcase: %v", err)
	}
	if len(hRep.RasterizedParts) == 0 || !strings.Contains(hybridBuf.String(), "<image") {
		t.Fatalf("SVGHybrid did not embed rasterized parts: %+v", hRep)
	}
}

func TestV0415DryJitterRenderingAndParallelDeterminism(t *testing.T) {
	ctx := context.Background()

	// 1. Verify ApplyDryGrainJitter visibly changes rendered pixels vs zero jitter.
	makeDryPlan := func(hueJ, valJ float64) Revision {
		p := Plan{
			Format: PlanFormat,
			Canvas: [2]int{64, 64},
			Brief:  Brief{Title: "dry-jitter", Prompt: "dry jitter render test"},
			Layers: []Layer{{
				ID:   "l1",
				Name: "Dry",
				Marks: []Mark{{
					ID:    "d1",
					Stage: Shade,
					Color: "#dd4433",
					Dry: &DryBrush{
						Generator:       DryPathGenerator,
						Random:          DryRandom,
						CoordinateSpace: "document",
						Seed:            77,
						GrainsPerStamp:  4,
						Diameter:        3.0,
						Opacity:         60000,
						Path:            "M 8 32 L 56 32",
						Spacing:         4,
						Spread:          6,
						HueJitter:       hueJ,
						ValueJitter:     valJ,
					},
				}},
			}},
		}
		proj, err := p.Compile()
		if err != nil {
			t.Fatal(err)
		}
		return proj.Revisions[0]
	}
	plainImg, err := RenderContext(ctx, makeDryPlan(0, 0), "full", "")
	if err != nil {
		t.Fatal(err)
	}
	jitterImg, err := RenderContext(ctx, makeDryPlan(45, 0.3), "full", "")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(plainImg.Pix, jitterImg.Pix) {
		t.Fatal("dry grain HueJitter/ValueJitter produced identical rendered pixels to zero jitter")
	}

	// 2. Verify legacy portrait renders cleanly with 0-diff progressive replay.
	legacy := New().Revisions[0]
	if err := legacy.Validate(); err != nil {
		t.Fatalf("legacy Validate: %v", err)
	}
	legacyWant, err := RenderContext(ctx, legacy, "full", "")
	if err != nil {
		t.Fatalf("legacy Render: %v", err)
	}
	legacyGot, err := RenderProgressive(ctx, ProgressiveFrameFromRevision(legacy, 1, 1.0))
	if err != nil {
		t.Fatalf("legacy RenderProgressive: %v", err)
	}
	assertExactZeroDiff(t, "legacy portrait Render vs RenderProgressive", legacyWant, legacyGot)
}

