package pilot

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"image"
	"image/color"
	"io"
	"math"
	"strings"
	"testing"
)

func u16ptr(v uint16) *uint16 { return &v }

func makeTestRev(t *testing.T, w, h int, brief Brief, shapes map[string]Shape, layers []Layer) Revision {
	t.Helper()
	if brief.Title == "" {
		brief.Title = "v0.4 test"
	}
	if brief.Prompt == "" {
		brief.Prompt = "v0.4 feature test"
	}
	rev := Revision{
		ID:      "r001",
		Width:   w,
		Height:  h,
		Profile: RenderProfile,
		Brief:   brief,
		Shapes:  shapes,
		Layers:  layers,
	}
	if err := rev.freezeAll(); err != nil {
		t.Fatalf("freezeAll: %v", err)
	}
	if err := rev.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	return rev
}

func TestV04GradientsLinearRadialSVGAndValidation(t *testing.T) {
	half := u16ptr(32768)
	rev := makeTestRev(t, 100, 100, Brief{
		Palette: map[string]string{
			"warm": "#ff0000",
			"cool": "#0000ff",
		},
	}, nil, []Layer{{
		ID:   "grads",
		Name: "Gradients",
		Marks: []Mark{
			{
				ID:    "lin",
				Stage: Base,
				Path:  "M 0 0 L 100 0 L 100 50 L 0 50 Z",
				Gradient: &Gradient{
					Kind:  GradientLinear,
					Start: [2]float64{0, 25},
					End:   [2]float64{100, 25},
					Stops: []GradientStop{
						{Offset: 0, Color: "$warm"},
						{Offset: 1, Color: "$cool"},
					},
				},
			},
			{
				ID:    "rad",
				Stage: Base,
				Path:  "M 0 50 L 100 50 L 100 100 L 0 100 Z",
				Gradient: &Gradient{
					Kind:   GradientRadial,
					Start:  [2]float64{50.5, 75.5},
					Radius: 25,
					Stops: []GradientStop{
						{Offset: 0, Color: "#00ff00"},
						{Offset: 1, Color: "#00ff00", Opacity: half},
					},
				},
			},
		},
	}})

	// Palette tokens must be resolved into concrete hex in Frozen.
	if got := rev.Frozen[0].Gradient.Stops[0].Color; got != "#ff0000" {
		t.Fatalf("expected resolved stop 0 color #ff0000, got %q", got)
	}

	img1, err := Render(rev, "full", "")
	if err != nil {
		t.Fatal(err)
	}
	// Linear gradient left should be mostly red, middle purple, right mostly blue.
	left := img1.NRGBAAt(2, 25)
	mid := img1.NRGBAAt(50, 25)
	right := img1.NRGBAAt(98, 25)
	if left.R < 240 || left.B > 15 || right.B < 240 || right.R > 15 {
		t.Fatalf("unexpected linear gradient endpoints: left=%v right=%v", left, right)
	}
	if mid.R < 110 || mid.R > 145 || mid.B < 110 || mid.B > 145 {
		t.Fatalf("unexpected linear gradient midpoint: %v", mid)
	}

	// Radial gradient center opaque green, outer semi-transparent green.
	center := img1.NRGBAAt(50, 75)
	edge := img1.NRGBAAt(90, 75)
	if center.G != 255 || center.A != 255 {
		t.Fatalf("expected opaque green radial center, got %v", center)
	}
	if edge.G != 255 || edge.A < 120 || edge.A > 136 {
		t.Fatalf("expected ~50%% alpha at radial edge, got %v", edge)
	}

	// Scale=2 must scale gradient coordinates properly.
	img2, err := RenderAtScale(t.Context(), rev, "full", "", 2)
	if err != nil {
		t.Fatal(err)
	}
	scaledMid := img2.NRGBAAt(100, 50)
	if scaledMid.R < 110 || scaledMid.R > 145 || scaledMid.B < 110 || scaledMid.B > 145 {
		t.Fatalf("scaled linear gradient midpoint shifted: %v", scaledMid)
	}

	// SVG export must emit <linearGradient> and <radialGradient>.
	var svg bytes.Buffer
	if _, err := WriteSVG(t.Context(), &svg, rev, "", SVGStrictVector); err != nil {
		t.Fatal(err)
	}
	svgStr := svg.String()
	for _, want := range []string{"<linearGradient", "<radialGradient", `fill="url(#grad-1)"`, `fill="url(#grad-2)"`, `stop-opacity=`} {
		if !strings.Contains(svgStr, want) {
			t.Fatalf("SVG missing %q:\n%s", want, svgStr)
		}
	}

	// Validation errors.
	badGrads := []*Gradient{
		{Kind: "spiral", Stops: []GradientStop{{Offset: 0, Color: "#000000"}, {Offset: 1, Color: "#ffffff"}}},
		{Kind: GradientLinear, Stops: []GradientStop{{Offset: 0, Color: "#000000"}}},
		{Kind: GradientLinear, Stops: []GradientStop{{Offset: 0.7, Color: "#000000"}, {Offset: 0.3, Color: "#ffffff"}}},
		{Kind: GradientRadial, Radius: 0, Stops: []GradientStop{{Offset: 0, Color: "#000000"}, {Offset: 1, Color: "#ffffff"}}},
	}
	for i, bg := range badGrads {
		if err := bg.Validate(); err == nil {
			t.Fatalf("badGrad[%d] unexpectedly validated", i)
		}
	}
}

func TestV04BlendModesAllModesAndValidation(t *testing.T) {
	modes := []string{
		BlendNormal, BlendMultiply, BlendScreen, BlendOverlay, BlendSoftLight,
		BlendHardLight, BlendAdd, BlendDarken, BlendLighten, BlendColorDodge, BlendColorBurn,
	}
	results := make(map[string]color.NRGBA)
	for _, mode := range modes {
		rev := makeTestRev(t, 16, 16, Brief{}, nil, []Layer{{
			ID: "blend",
			Marks: []Mark{
				{ID: "bg", Stage: Base, Path: "M 0 0 L 16 0 L 16 16 L 0 16 Z", Color: "#8040c0"},
				{ID: "fg", Stage: Shade, Path: "M 0 0 L 16 0 L 16 16 L 0 16 Z", Color: "#c08040", BlendMode: mode},
			},
		}})
		img, err := Render(rev, "full", "")
		if err != nil {
			t.Fatalf("mode %q render failed: %v", mode, err)
		}
		results[mode] = img.NRGBAAt(8, 8)
	}
	// Spot check exact mathematical expectations on bg=(128,64,192), fg=(192,128,64):
	// multiply: (128*192/255 ≈ 96, 64*128/255 ≈ 32, 192*64/255 ≈ 48)
	if p := results[BlendMultiply]; p.R < 94 || p.R > 98 || p.G < 30 || p.G > 34 || p.B < 46 || p.B > 50 {
		t.Fatalf("multiply mismatch: %v", p)
	}
	// add: (min(255, 320)=255, 192, 255)
	if p := results[BlendAdd]; p.R != 255 || p.G < 190 || p.G > 194 || p.B != 255 {
		t.Fatalf("add mismatch: %v", p)
	}
	// darken: (128, 64, 64)
	if p := results[BlendDarken]; p != (color.NRGBA{128, 64, 64, 255}) {
		t.Fatalf("darken mismatch: %v", p)
	}
	// lighten: (192, 128, 192)
	if p := results[BlendLighten]; p != (color.NRGBA{192, 128, 192, 255}) {
		t.Fatalf("lighten mismatch: %v", p)
	}
	// screen must be brighter than both inputs in every channel.
	if p := results[BlendScreen]; p.R <= 192 || p.G <= 128 || p.B <= 192 {
		t.Fatalf("screen not brighter: %v", p)
	}
	if err := ValidateBlendMode("invalid-mode"); err == nil {
		t.Fatal("expected invalid blend mode to fail")
	}
}

func TestV04OffscreenLayerCompositingClipToBelowAndExporters(t *testing.T) {
	half := u16ptr(32768)
	rev := makeTestRev(t, 64, 64, Brief{}, nil, []Layer{
		{
			ID:   "base",
			Name: "Base",
			Marks: []Mark{
				{ID: "box", Stage: Base, Path: "M 16 16 L 48 16 L 48 48 L 16 48 Z", Color: "#ffffff"},
			},
		},
		{
			ID:   "empty-mid",
			Name: "Empty Mid",
		},
		{
			ID:          "shade-layer",
			Name:        "Shade Layer",
			BlendMode:   BlendMultiply,
			Opacity:     half,
			ClipToBelow: true,
			Marks: []Mark{
				// Covers entire canvas, but must be clipped strictly to Base's [16..48] box!
				{ID: "wash", Stage: Shade, Path: "M 0 0 L 64 0 L 64 64 L 0 64 Z", Color: "#ff0000"},
			},
		},
		{
			ID:          "chained-clip",
			Name:        "Chained Clip",
			ClipToBelow: true,
			Marks: []Mark{
				// Second consecutive ClipToBelow layer also clips to Base silhouette!
				{ID: "stripe", Stage: Shade, Path: "M 0 28 L 64 28 L 64 36 L 0 36 Z", Color: "#0000ff"},
			},
		},
	})

	img, err := Render(rev, "full", "")
	if err != nil {
		t.Fatal(err)
	}
	// Outside base box must stay completely transparent!
	if got := img.NRGBAAt(4, 4); got.A != 0 {
		t.Fatalf("clip_to_below leaked outside base at (4,4): %v", got)
	}
	if got := img.NRGBAAt(4, 32); got.A != 0 {
		t.Fatalf("chained clip_to_below leaked outside base at (4,32): %v", got)
	}
	// Inside base box (20,20): white multiplied by 50% red -> (255, 127, 127, 255).
	if got := img.NRGBAAt(20, 20); got.R != 255 || got.G < 124 || got.G > 130 || got.B < 124 || got.B > 130 || got.A != 255 {
		t.Fatalf("expected 50%% multiply red over white at (20,20), got %v", got)
	}
	// Inside base box & chained stripe (20,32): pure blue.
	if got := img.NRGBAAt(20, 32); got != (color.NRGBA{0, 0, 255, 255}) {
		t.Fatalf("expected chained clip blue at (20,32), got %v", got)
	}

	// Verify ORA preserves opacity, composite-op, and clip-to-below.
	var oraBuf bytes.Buffer
	if err := WriteORAContext(t.Context(), &oraBuf, rev); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(oraBuf.Bytes()), int64(oraBuf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	var stackXML string
	for _, f := range zr.File {
		if f.Name == "stack.xml" {
			rc, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			data, _ := io.ReadAll(rc)
			rc.Close()
			stackXML = string(data)
		}
	}
	for _, want := range []string{`composite-op="svg:multiply"`, `clip-to-below="true"`, `opacity="0.5000076295109483"`} {
		if !strings.Contains(stackXML, want) {
			t.Fatalf("ORA stack.xml missing %q:\n%s", want, stackXML)
		}
	}

	// Verify PSD preserves blend mode key "8BIMmul ", opacity byte ~128, and clipping=1.
	var psdBuf bytes.Buffer
	report, err := WritePSD(t.Context(), &psdBuf, rev)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(psdBuf.Bytes(), []byte("8BIMmul ")) {
		t.Fatal("PSD missing 8BIMmul  blend key")
	}
	foundShade := false
	for _, li := range report.Layers {
		if li.LayerID == "shade-layer" {
			foundShade = true
			if li.BlendMode != BlendMultiply || li.Opacity == nil || *li.Opacity != 128 || !li.ClipToBelow {
				t.Fatalf("unexpected PSD layer report for shade-layer: %+v", li)
			}
		}
	}
	if !foundShade {
		t.Fatal("shade-layer missing from PSD report")
	}

	// Verify SVG preserves mix-blend-mode, opacity, and data-clip-to-below.
	var svgBuf bytes.Buffer
	if _, err := WriteSVG(t.Context(), &svgBuf, rev, "", SVGStrictVector); err != nil {
		t.Fatal(err)
	}
	svgStr := svgBuf.String()
	for _, want := range []string{`mix-blend-mode:multiply`, `data-clip-to-below="true"`, `opacity="0.5000076295109483"`} {
		if !strings.Contains(svgStr, want) {
			t.Fatalf("SVG missing %q:\n%s", want, svgStr)
		}
	}
}

func TestV04GaussianBlurBeforeClipAndLayerBlur(t *testing.T) {
	shapes := map[string]Shape{
		"face": {Path: "M 20 20 L 60 20 L 60 60 L 20 60 Z"},
	}
	rev := makeTestRev(t, 80, 80, Brief{}, shapes, []Layer{
		{
			ID: "blush",
			Marks: []Mark{
				// Blush touches edge of face clip at x=20..36; blur=6 must soften inside face, NEVER leak outside x<20!
				{ID: "cheek", Stage: Shade, Path: "M 20 30 L 36 30 L 36 50 L 20 50 Z", Clip: "face", Color: "#ff4466", BlurRadius: 6},
			},
		},
	})

	img, err := Render(rev, "full", "")
	if err != nil {
		t.Fatal(err)
	}
	// Strictly outside clip must have zero alpha despite blur=6!
	if got := img.NRGBAAt(18, 40); got.A != 0 {
		t.Fatalf("blurred mark leaked outside clip at (18,40): %v", got)
	}
	// Inside clip but outside unblurred blush rect (x=40, y=40): must have soft partial alpha from blur!
	soft := img.NRGBAAt(40, 40)
	if soft.A == 0 || soft.A == 255 {
		t.Fatalf("expected soft blurred falloff at (40,40), got %v", soft)
	}
	// Center of blush should be stronger than falloff.
	center := img.NRGBAAt(28, 40)
	if center.A <= soft.A {
		t.Fatalf("expected center alpha > falloff alpha: center=%v soft=%v", center, soft)
	}

	// Layer-level blur test.
	layerBlurRev := makeTestRev(t, 80, 80, Brief{}, nil, []Layer{{
		ID:         "glow",
		BlurRadius: 4,
		Marks: []Mark{
			{ID: "core", Stage: Base, Path: "M 30 30 L 50 30 L 50 50 L 30 50 Z", Color: "#ffffff"},
		},
	}})
	glowImg, err := Render(layerBlurRev, "full", "")
	if err != nil {
		t.Fatal(err)
	}
	if a := glowImg.NRGBAAt(53, 40).A; a == 0 || a == 255 {
		t.Fatalf("expected soft halo outside core from layer blur, got alpha=%d", a)
	}
	if err := ValidateBlurRadius(129); err == nil {
		t.Fatal("expected blur_radius_px=129 to fail validation")
	}
}

func TestV04ValidationLimitsAndPaletteStaleness(t *testing.T) {
	// Palette staleness: mutating Brief.Palette without rebuilding Frozen must fail Validate.
	rev := makeTestRev(t, 32, 32, Brief{
		Palette: map[string]string{"accent": "#112233"},
	}, nil, []Layer{{
		ID:    "p",
		Marks: []Mark{{ID: "m", Stage: Base, Path: "M 0 0 L 10 0 L 10 10 L 0 10 Z", Color: "$accent"}},
	}})
	rev.Brief.Palette = map[string]string{"accent": "#445566"}
	if err := rev.Validate(); err == nil {
		t.Fatal("expected stale frozen operation after palette change")
	}

	// Unknown palette token must fail freezeAll.
	badRev := Revision{
		ID: "r001", Width: 32, Height: 32, Profile: RenderProfile,
		Brief:  Brief{Title: "t", Prompt: "p"},
		Layers: []Layer{{ID: "l", Marks: []Mark{{ID: "m", Stage: Base, Path: "M 0 0 L 10 0 L 10 10 Z", Color: "$missing"}}}},
	}
	if err := badRev.freezeAll(); err == nil {
		t.Fatal("expected unknown palette token to fail")
	}

	// ClipToBelow with no prior visible non-empty layer produces transparent output.
	orphanClip := makeTestRev(t, 32, 32, Brief{}, nil, []Layer{{
		ID:          "orphan",
		ClipToBelow: true,
		Marks:       []Mark{{ID: "m", Stage: Base, Path: "M 0 0 L 32 0 L 32 32 L 0 32 Z", Color: "#ff0000"}},
	}})
	img, err := Render(orphanClip, "full", "")
	if err != nil {
		t.Fatal(err)
	}
	if img.NRGBAAt(16, 16).A != 0 {
		t.Fatalf("orphan clip_to_below should be invisible, got %v", img.NRGBAAt(16, 16))
	}

	// Stroke dash > 16 entries rejected.
	tooManyDashes := make([]float32, 17)
	for i := range tooManyDashes {
		tooManyDashes[i] = 2
	}
	if err := ValidateStrokeStyle("", "", tooManyDashes); err == nil {
		t.Fatal("expected >16 stroke_dash entries to fail")
	}

	// Multi-clip > 8 rejected.
	shapes := make(map[string]Shape)
	clips := make([]string, 9)
	for i := range 9 {
		id := string(rune('a' + i))
		shapes[id] = Shape{Path: "M 0 0 L 10 0 L 10 10 Z"}
		clips[i] = id
	}
	tooManyClips := Revision{
		ID: "r001", Width: 32, Height: 32, Profile: RenderProfile,
		Brief:  Brief{Title: "t", Prompt: "p"},
		Shapes: shapes,
		Layers: []Layer{{ID: "l", Marks: []Mark{{ID: "m", Stage: Base, Path: "M 0 0 L 10 0 L 10 10 Z", Clips: clips, Color: "#000000"}}}},
	}
	if err := tooManyClips.freezeAll(); err == nil {
		t.Fatal("expected >8 clips to fail")
	}
}

func TestV04ProceduralTexturesDeterminismAndKinds(t *testing.T) {
	for _, kind := range []string{TexturePaperGrain, TextureNoise, TextureHalftone} {
		t.Run(kind, func(t *testing.T) {
			rev1 := makeTestRev(t, 64, 64, Brief{}, nil, []Layer{{
				ID: "tex",
				Marks: []Mark{{
					ID:    "swatch",
					Stage: Base,
					Path:  "M 4 4 L 60 4 L 60 60 L 4 60 Z",
					Color: "#8899aa",
					Texture: &TextureOverlay{
						Kind:     kind,
						Scale:    8,
						Strength: 0.7,
						Seed:     42,
					},
				}},
			}})
			imgA, err := Render(rev1, "full", "")
			if err != nil {
				t.Fatal(err)
			}
			imgB, err := Render(rev1, "full", "")
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(imgA.Pix, imgB.Pix) {
				t.Fatalf("texture %q is not deterministic", kind)
			}

			// Verify texture actually varies across the swatch (not flat solid color).
			distinct := make(map[color.NRGBA]bool)
			for y := 10; y < 54; y++ {
				for x := 10; x < 54; x++ {
					distinct[imgA.NRGBAAt(x, y)] = true
				}
			}
			if len(distinct) < 4 {
				t.Fatalf("texture %q produced too few distinct pixel values: %d", kind, len(distinct))
			}

			// Different seed must produce different pixels.
			revSeed2 := makeTestRev(t, 64, 64, Brief{}, nil, []Layer{{
				ID: "tex",
				Marks: []Mark{{
					ID:    "swatch",
					Stage: Base,
					Path:  "M 4 4 L 60 4 L 60 60 L 4 60 Z",
					Color: "#8899aa",
					Texture: &TextureOverlay{
						Kind:     kind,
						Scale:    8,
						Strength: 0.7,
						Seed:     999,
					},
				}},
			}})
			imgC, err := Render(revSeed2, "full", "")
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Equal(imgA.Pix, imgC.Pix) {
				t.Fatalf("texture %q ignored seed change", kind)
			}
		})
	}
}

func TestV04StrokeStylesWideStrokeFillRuleEvenOddMultiClipFlatNibAndRotate(t *testing.T) {
	// 1. StrokeCap butt vs square vs round, StrokeJoin miter vs bevel, StrokeDash, and wide stroke=40 (>24!).
	revStroke := makeTestRev(t, 160, 120, Brief{}, nil, []Layer{{
		ID: "strokes",
		Marks: []Mark{
			{ID: "butt", Stage: Lineart, Path: "M 20 20 L 60 20", Color: "#000000", Stroke: 12, StrokeCap: StrokeCapButt},
			{ID: "square", Stage: Lineart, Path: "M 20 40 L 60 40", Color: "#000000", Stroke: 12, StrokeCap: StrokeCapSquare},
			{ID: "dashed", Stage: Lineart, Path: "M 20 60 L 140 60", Color: "#000000", Stroke: 6, StrokeCap: StrokeCapButt, StrokeDash: []float32{10, 10}},
			{ID: "miter", Stage: Lineart, Path: "M 20 90 L 50 90 L 50 110", Color: "#000000", Stroke: 8, StrokeJoin: StrokeJoinMiter, StrokeCap: StrokeCapButt},
			{ID: "wide", Stage: Base, Path: "M 100 95 L 130 95", Color: "#cc3333", Stroke: 40, StrokeCap: StrokeCapButt},
		},
	}})
	imgS, err := Render(revStroke, "full", "")
	if err != nil {
		t.Fatal(err)
	}
	// Butt cap must NOT extend past x=60; square cap MUST extend to x=64!
	if imgS.NRGBAAt(63, 20).A != 0 {
		t.Fatalf("butt cap extended past endpoint: %v", imgS.NRGBAAt(63, 20))
	}
	if imgS.NRGBAAt(63, 40).A == 0 {
		t.Fatalf("square cap did not extend past endpoint: %v", imgS.NRGBAAt(63, 40))
	}
	// Dashed stroke: covered at x=25 (first dash 20..30), empty at x=35 (first gap 30..40), covered at x=45 (second dash 40..50).
	if imgS.NRGBAAt(25, 60).A == 0 || imgS.NRGBAAt(35, 60).A != 0 || imgS.NRGBAAt(45, 60).A == 0 {
		t.Fatalf("dash pattern broken: x25=%v x35=%v x45=%v", imgS.NRGBAAt(25, 60), imgS.NRGBAAt(35, 60), imgS.NRGBAAt(45, 60))
	}
	// Miter corner at (53, 87) (outside-top-right of right-angle bend at (50,90) with radius 4) should be filled.
	if imgS.NRGBAAt(53, 87).A == 0 {
		t.Fatalf("miter join missing outer corner at (53,87): %v", imgS.NRGBAAt(53, 87))
	}
	// Wide stroke (40px, radius 20) centered at y=95 must cover y=77 and y=113.
	if imgS.NRGBAAt(115, 77).A == 0 || imgS.NRGBAAt(115, 113).A == 0 {
		t.Fatalf("wide stroke width=40 did not render full width")
	}

	// 2. FillRule evenodd on BOTH fixed-point (<=512) and floating-point (>512) rasterizer paths!
	donut := "M 10 10 L 90 10 L 90 90 L 10 90 Z M 30 30 L 70 30 L 70 70 L 30 70 Z"
	for _, size := range [][2]int{{128, 128}, {540, 128}} {
		revEO := makeTestRev(t, size[0], size[1], Brief{}, nil, []Layer{{
			ID: "eo",
			Marks: []Mark{
				{ID: "donut", Stage: Base, Path: donut, Color: "#224488", FillRule: FillRuleEvenOdd},
			},
		}})
		imgEO, err := Render(revEO, "full", "")
		if err != nil {
			t.Fatal(err)
		}
		// Ring at (20, 50) must be filled; center hole at (50, 50) must be transparent!
		if imgEO.NRGBAAt(20, 50).A != 255 {
			t.Fatalf("evenodd %dx%d ring not filled: %v", size[0], size[1], imgEO.NRGBAAt(20, 50))
		}
		if imgEO.NRGBAAt(50, 50).A != 0 {
			t.Fatalf("evenodd %dx%d hole not cut out: %v", size[0], size[1], imgEO.NRGBAAt(50, 50))
		}
		var svgBuf bytes.Buffer
		if _, err := WriteSVG(t.Context(), &svgBuf, revEO, "", SVGStrictVector); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(svgBuf.String(), `fill-rule="evenodd"`) {
			t.Fatalf("SVG missing fill-rule=evenodd")
		}
	}

	// 3. Multi-clip intersection (Clip + Clips).
	shapes := map[string]Shape{
		"c1": {Path: "M 10 10 L 60 10 L 60 60 L 10 60 Z"},
		"c2": {Path: "M 30 10 L 80 10 L 80 60 L 30 60 Z"},
		"c3": {Path: "M 10 30 L 80 30 L 80 80 L 10 80 Z"},
	}
	revMC := makeTestRev(t, 96, 96, Brief{}, shapes, []Layer{{
		ID: "mc",
		Marks: []Mark{{
			ID:    "intersect",
			Stage: Base,
			Path:  "M 0 0 L 96 0 L 96 96 L 0 96 Z",
			Clip:  "c1",
			Clips: []string{"c2", "c3"},
			Color: "#33aa55",
		}},
	}})
	if !revMC.Layers[0].Marks[0].UsesShape("c3") {
		t.Fatal("Mark.UsesShape did not include Clips")
	}
	imgMC, err := Render(revMC, "full", "")
	if err != nil {
		t.Fatal(err)
	}
	// Intersection is [30..60] x [30..60].
	if imgMC.NRGBAAt(45, 45).A != 255 {
		t.Fatalf("expected multi-clip intersection filled at (45,45): %v", imgMC.NRGBAAt(45, 45))
	}
	if imgMC.NRGBAAt(20, 45).A != 0 || imgMC.NRGBAAt(45, 20).A != 0 || imgMC.NRGBAAt(70, 45).A != 0 {
		t.Fatal("multi-clip leaked outside intersection")
	}
	pick, err := PickPixel(t.Context(), revMC, image.Pt(20, 45), 4, false)
	if err != nil || len(pick.Hits) != 0 {
		t.Fatalf("PickPixel should respect Clips: %+v, %v", pick, err)
	}

	// 4. PressureFlatBrush calligraphy nib (tip_aspect=0.2, tip_angle=0 -> wide horizontally, thin vertically).
	// A vertical stroke moves perpendicular to major axis (wide!); a horizontal stroke moves along major axis (thin!).
	revFlat := makeTestRev(t, 128, 128, Brief{}, nil, []Layer{{
		ID: "calligraphy",
		Marks: []Mark{
			{
				ID:    "horiz",
				Stage: Lineart,
				Color: "#111111",
				Pressure: &PressureStroke{
					Brush:           PressureFlatBrush,
					CoordinateSpace: "document",
					PressureMode:    "explicit",
					Sampling:        PressureSampling,
					MaxWidth:        20,
					TipAspect:       0.2,
					TipAngle:        0,
					Samples:         []PressureSample{{20, 30, 1}, {100, 30, 1}},
				},
			},
			{
				ID:    "vert",
				Stage: Lineart,
				Color: "#111111",
				Pressure: &PressureStroke{
					Brush:           PressureFlatBrush,
					CoordinateSpace: "document",
					PressureMode:    "explicit",
					Sampling:        PressureSampling,
					MaxWidth:        20,
					TipAspect:       0.2,
					TipAngle:        0,
					Samples:         []PressureSample{{64, 60, 1}, {64, 110, 1}},
				},
			},
		},
	}})
	imgFlat, err := Render(revFlat, "full", "")
	if err != nil {
		t.Fatal(err)
	}
	// Horizontal stroke thickness at x=60 (ry = 10*0.2 = 2 -> ~4px thick).
	horizThick := 0
	for y := 20; y <= 40; y++ {
		if imgFlat.NRGBAAt(60, y).A > 128 {
			horizThick++
		}
	}
	// Vertical stroke width at y=85 (rx = 10 -> ~20px wide).
	vertWidth := 0
	for x := 44; x <= 84; x++ {
		if imgFlat.NRGBAAt(x, 85).A > 128 {
			vertWidth++
		}
	}
	if vertWidth < 16 || horizThick > 6 || vertWidth <= horizThick*2 {
		t.Fatalf("flat brush lacked anisotropic calligraphy profile: horizThick=%d vertWidth=%d", horizThick, vertWidth)
	}

	// 5. RotatePath 90° and 360° round-trip.
	orig := "M 20 10 L 40 10 Z"
	rot90, err := RotatePath(orig, PathPoint{20, 10}, 90)
	if err != nil {
		t.Fatal(err)
	}
	ep, err := ParseEditablePath(rot90)
	if err != nil {
		t.Fatal(err)
	}
	// (40,10) rotated 90° clockwise around (20,10) -> (20, 30).
	gotPt := ep[1].Points[0]
	if math.Abs(float64(gotPt.X-20)) > 1e-4 || math.Abs(float64(gotPt.Y-30)) > 1e-4 {
		t.Fatalf("RotatePath 90deg mismatch: got (%g,%g), want (20,30)", gotPt.X, gotPt.Y)
	}
	if same, err := RotatePath(orig, PathPoint{20, 10}, 0); err != nil || same != orig {
		t.Fatalf("RotatePath 0deg altered path: %q, %v", same, err)
	}
	if _, err := RotatePath(orig, PathPoint{20, 10}, math.NaN()); err == nil {
		t.Fatal("RotatePath accepted NaN angle")
	}
}

func TestV04ProgressiveT1ZeroPixelDiffAllFeatures(t *testing.T) {
	half := u16ptr(32768)
	layerOp := u16ptr(48000)
	shapes := map[string]Shape{
		"clip-a":   {Path: "M 12 12 L 116 12 L 116 116 L 12 116 Z"},
		"clip-b":   {Path: "M 24 24 L 104 24 L 104 104 L 24 104 Z"},
		"occluder": {Path: "M 54 54 L 74 54 L 74 74 L 54 74 Z"},
	}
	dry := &DryBrush{
		Generator: DryGenerator, Random: DryRandom, CoordinateSpace: "document",
		Seed: 1234, GrainsPerStamp: 24, Diameter: 2.2, Opacity: 26000,
		Centers: []DryCenter{{ID: "c1", X: 64, Y: 64, Spread: 14}},
	}
	rev := makeTestRev(t, 128, 128, Brief{
		Palette: map[string]string{
			"sky":   "#4a90d9",
			"peach": "#f6b28b",
			"ink":   "#2a1e24",
		},
	}, shapes, []Layer{
		{
			ID:   "bg",
			Name: "Background",
			Marks: []Mark{
				{
					ID:    "sky-grad",
					Stage: Base,
					Path:  "M 0 0 L 128 0 L 128 128 L 0 128 Z",
					Gradient: &Gradient{
						Kind:  GradientLinear,
						Start: [2]float64{0, 0},
						End:   [2]float64{128, 128},
						Stops: []GradientStop{
							{Offset: 0, Color: "$sky"},
							{Offset: 1, Color: "$peach"},
						},
					},
					Texture: &TextureOverlay{Kind: TexturePaperGrain, Scale: 10, Strength: 0.4, Seed: 7},
				},
			},
		},
		{
			ID:   "subject",
			Name: "Subject Base",
			Marks: []Mark{
				{
					ID:       "donut-body",
					Stage:    Base,
					Path:     "M 16 16 L 112 16 L 112 112 L 16 112 Z M 44 44 L 84 44 L 84 84 L 44 84 Z",
					Color:    "$peach",
					FillRule: FillRuleEvenOdd,
				},
			},
		},
		{
			ID:          "soft-shade",
			Name:        "Soft Clipped Shade",
			BlendMode:   BlendMultiply,
			Opacity:     layerOp,
			BlurRadius:  2,
			ClipToBelow: true,
			Texture:     &TextureOverlay{Kind: TextureNoise, Scale: 6, Strength: 0.25, Seed: 13},
			Marks: []Mark{
				{
					ID:         "blush",
					Stage:      Shade,
					Path:       "M 20 20 L 90 20 L 90 90 L 20 90 Z",
					Clip:       "clip-a",
					Clips:      []string{"clip-b"},
					OccludedBy: []string{"occluder"},
					Color:      "#d86878",
					Opacity:    half,
					BlurRadius: 3,
				},
				{
					ID:         "dry-accent",
					Stage:      Shade,
					Clip:       "clip-a",
					Color:      "$ink",
					BlendMode:  BlendOverlay,
					BlurRadius: 1.5,
					Dry:        dry,
				},
			},
		},
		{
			ID:   "ink",
			Name: "Ink",
			Marks: []Mark{
				{
					ID:         "dashed-frame",
					Stage:      Lineart,
					Path:       "M 14 14 L 114 14 L 114 114 L 14 114 Z",
					Color:      "$ink",
					Stroke:     4,
					StrokeCap:  StrokeCapSquare,
					StrokeJoin: StrokeJoinMiter,
					StrokeDash: []float32{12, 6},
					Texture:    &TextureOverlay{Kind: TextureHalftone, Scale: 4, Strength: 0.3, Seed: 5},
				},
				{
					ID:    "callig-flourish",
					Stage: Lineart,
					Color: "$ink",
					Pressure: &PressureStroke{
						Brush:           PressureFlatBrush,
						CoordinateSpace: "document",
						PressureMode:    "explicit",
						Sampling:        PressureCubic,
						MaxWidth:        10,
						TipAspect:       0.3,
						TipAngle:        35,
						Samples:         []PressureSample{{20, 100, 0.3}, {50, 80, 1.0}, {80, 110, 0.9}, {108, 92, 0.2}},
					},
				},
			},
		},
	})

	for _, scale := range []int{1, 2} {
		want, err := RenderAtScale(t.Context(), rev, "full", "", scale)
		if err != nil {
			t.Fatalf("RenderAtScale(%d): %v", scale, err)
		}
		sess, err := NewProgressiveSession(rev.Width, rev.Height, scale)
		if err != nil {
			t.Fatal(err)
		}
		// Render intermediate progress frames first to exercise partial reveal & caching.
		for _, prog := range []float64{0.25, 0.6} {
			partialFrame := ProgressiveFrameFromRevision(rev, scale, prog)
			if _, err := sess.RenderFrame(t.Context(), partialFrame); err != nil {
				t.Fatalf("RenderFrame(scale=%d, p=%g): %v", scale, prog, err)
			}
		}
		// Now render t=1.0 and assert ZERO pixel difference!
		fullFrame := ProgressiveFrameFromRevision(rev, scale, 1.0)
		got, err := sess.RenderFrame(t.Context(), fullFrame)
		if err != nil {
			t.Fatalf("RenderFrame(scale=%d, p=1.0): %v", scale, err)
		}
		if !bytes.Equal(want.Pix, got.Pix) {
			diffCount := 0
			for i := 0; i < len(want.Pix); i += 4 {
				if want.Pix[i] != got.Pix[i] || want.Pix[i+1] != got.Pix[i+1] || want.Pix[i+2] != got.Pix[i+2] || want.Pix[i+3] != got.Pix[i+3] {
					diffCount++
				}
			}
			t.Fatalf("Progressive t=1.0 at scale=%d differed from RenderAtScale on %d pixels", scale, diffCount)
		}
	}
}

func TestV04BackwardCompatibilityDefaultPortrait(t *testing.T) {
	p := New()
	rev := p.Revisions[0]
	if rev.Profile != RenderProfile || PlanFormat != "dezirobroso-plan-p0b-v1" {
		t.Fatalf("backward-compatible constants changed: profile=%q plan=%q", rev.Profile, PlanFormat)
	}
	if err := rev.Validate(); err != nil {
		t.Fatalf("default portrait failed Validate: %v", err)
	}
	img1, err := Render(rev, "full", "")
	if err != nil {
		t.Fatal(err)
	}
	img2, err := Render(rev, "full", "")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(img1.Pix, img2.Pix) {
		t.Fatal("default portrait render is not deterministic")
	}
	// Verify default SVG has no v0.4.0 filter/gradient/mix-blend-mode clutter.
	var svg bytes.Buffer
	if _, err := WriteSVG(t.Context(), &svg, rev, "", SVGStrictVector); err != nil {
		t.Fatal(err)
	}
	for _, unexpected := range []string{"mix-blend-mode", "<linearGradient", "<radialGradient", "<feGaussianBlur", "data-clip-to-below"} {
		if strings.Contains(svg.String(), unexpected) {
			t.Fatalf("default portrait SVG unexpectedly contained %q", unexpected)
		}
	}
	// Verify default ORA still parses cleanly and has no clip-to-below attribute.
	var ora bytes.Buffer
	if err := WriteORAContext(t.Context(), &ora, rev); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(ora.Bytes()), int64(ora.Len()))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range zr.File {
		if f.Name == "stack.xml" {
			rc, _ := f.Open()
			data, _ := io.ReadAll(rc)
			rc.Close()
			var parsed oraImage
			if err := xml.Unmarshal(data, &parsed); err != nil {
				t.Fatalf("ORA stack.xml invalid XML: %v", err)
			}
			if bytes.Contains(data, []byte("clip-to-below")) {
				t.Fatal("default ORA unexpectedly contained clip-to-below")
			}
		}
	}
}
