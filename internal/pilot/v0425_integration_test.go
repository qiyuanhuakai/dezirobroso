package pilot

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"io"
	"strings"
	"testing"
)

func makeV0425TestPNGBase64(t *testing.T, w, h int, c color.NRGBA) string {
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

func diffNRGBA(a, b *image.NRGBA) int {
	if a.Bounds() != b.Bounds() {
		return -1
	}
	diff := 0
	for i := 0; i < len(a.Pix); i += 4 {
		if a.Pix[i] != b.Pix[i] || a.Pix[i+1] != b.Pix[i+1] || a.Pix[i+2] != b.Pix[i+2] || a.Pix[i+3] != b.Pix[i+3] {
			diff++
		}
	}
	return diff
}

func TestV0425FullFeatureIntegrationAndZeroDiff(t *testing.T) {
	ctx := context.Background()
	stampPNG := makeV0425TestPNGBase64(t, 6, 6, color.NRGBA{R: 255, G: 210, B: 80, A: 255})
	op75 := uint16(49152)
	op60 := uint16(39321)
	axisX := 64.0

	plan := Plan{
		Format: PlanFormat,
		Canvas: [2]int{128, 128},
		Brief: Brief{
			Title:      "v0425-integration",
			Prompt:     "Exercise all 8 v0.4.25 painting tool categories end-to-end",
			ColorSpace: ColorSpaceSRGB,
			Palette: map[string]string{
				"sky":     "#3388ee",
				"sun":     "#ffee44",
				"ink":     "#14101a",
				"blush":   "#f06688",
				"shadow":  "#201838",
				"mint":    "#55ddaa",
				"pattern": "#442266",
			},
		},
		Shapes: map[string]Shape{
			"arc":  {Path: "M 16 108 Q 64 90 112 108 Q 64 122 16 108 Z"},
			"body": {Path: "M 24 24 L 104 24 L 104 104 L 24 104 Z"},
		},
		Groups: []LayerGroup{
			{
				ID:   "grp-fx",
				Name: "FX Group",
				ColorAdjust: &ColorAdjust{
					GradientMap: []GradientStop{
						{Offset: 0, Color: "$shadow"},
						{Offset: 1, Color: "$sun"},
					},
					GradientMapStrength: 0.2,
					GradientMapSpace:    ColorSpaceOKLab,
				},
			},
		},
		Symbols: map[string]Symbol{
			"leaf": {
				Marks: []Mark{
					{ID: "leaf-body", Stage: Base, Path: "M 0 4 L 4 0 L 8 4 L 4 8 Z", Color: "$mint"},
				},
			},
			"tile-dot": {
				Marks: []Mark{
					{ID: "td", Stage: Base, Path: "M 2 2 L 6 2 L 6 6 L 2 6 Z", Color: "$pattern"},
				},
			},
		},
		Layers: []Layer{
			{
				ID:         "bg-pigment",
				Name:       "Pigment Base",
				ColorSpace: ColorSpacePigment,
				Marks: []Mark{
					{
						ID:    "sky-grad",
						Stage: Base,
						Path:  "M 0 0 L 128 0 L 128 128 L 0 128 Z",
						Gradient: &Gradient{
							Kind:       GradientLinear,
							Start:      [2]float64{0, 0},
							End:        [2]float64{128, 0},
							ColorSpace: GradientSpacePigment,
							Stops: []GradientStop{
								{Offset: 0, Color: "#0000ff"},
								{Offset: 1, Color: "#ffff00"},
							},
						},
					},
					{
						ID:    "smudge-mix",
						Stage: Shade,
						Color: "$blush",
						Smudge: &SmudgeBrush{
							Path:     "M 20 64 L 108 64",
							Radius:   10,
							Strength: 0.7,
							Hardness: 0.4,
							Charge:   0.2,
						},
					},
				},
			},
			{
				ID:   "pattern-and-speed",
				Name: "Pattern & Speedlines",
				Marks: []Mark{
					{
						ID:     "pat-symbol",
						Stage:  Base,
						Source: "body",
						Pattern: &PatternFill{
							Kind:       PatternSymbol,
							TileWidth:  12,
							TileHeight: 12,
							SymbolID:   "tile-dot",
						},
						Opacity: &op75,
					},
					{
						ID:    "pat-tone",
						Stage: Shade,
						Path:  "M 32 32 L 96 32 L 96 96 L 32 96 Z",
						Pattern: &PatternFill{
							Kind:       PatternScreentone,
							TileWidth:  8,
							TileHeight: 8,
							Foreground: "$blush",
							Density:    0.45,
						},
						BlendMode: BlendColor,
						Opacity:   &op60,
					},
					{
						ID:    "speed-focus",
						Stage: Lineart,
						Color: "$ink",
						Speedlines: &SpeedlinesSpec{
							Kind:        SpeedlinesFocus,
							CenterX:     64,
							CenterY:     64,
							InnerRadius: 36,
							OuterRadius: 62,
							Count:       16,
							MinWidth:    0.8,
							MaxWidth:    2.4,
							Taper:       0.8,
							Seed:        7,
						},
						Opacity: &op60,
					},
				},
			},
			{
				ID:    "subject",
				Name:  "Subject With FX",
				Group: "grp-fx",
				ColorAdjust: &ColorAdjust{
					Levels: &ToneLevels{InBlack: 0.05, InWhite: 0.95, Gamma: 1.1},
					Curves: &ToneCurves{
						Master: []CurvePoint{{X: 0, Y: 0}, {X: 0.5, Y: 0.58}, {X: 1, Y: 1}},
					},
				},
				Symmetry: &SymmetrySpec{Kind: SymmetryHorizontal, AxisX: &axisX},
				Effects: []LayerEffect{
					{Kind: EffectInnerShadow, Color: "$shadow", OffsetX: 2, OffsetY: 2, BlurRadius: 2},
					{Kind: EffectWetEdge, BlurRadius: 2, Strength: 0.5},
					{Kind: EffectLightWrap, BlurRadius: 4, Strength: 0.5},
					{Kind: EffectBloom, Threshold: 0.72, BlurRadius: 4, Strength: 0.4},
				},
				Marks: []Mark{
					{
						ID:    "left-petal",
						Stage: Base,
						Path:  "M 28 36 L 54 36 L 54 78 L 28 78 Z",
						Color: "#ffeecc",
					},
					{
						ID:    "along-stroke-ribbon",
						Stage: Shade,
						Gradient: &Gradient{
							Kind:        GradientLinear,
							Start:       [2]float64{0, 0},
							End:         [2]float64{10, 0},
							AlongStroke: true,
							ColorSpace:  GradientSpaceOKLab,
							Stops: []GradientStop{
								{Offset: 0, Color: "$sky"},
								{Offset: 1, Color: "$blush"},
							},
						},
						Texture: &TextureOverlay{Kind: TexturePaperGrain, Scale: 6, Strength: 0.25, Seed: 3},
						Pressure: &PressureStroke{
							Brush:           PressureBrush,
							CoordinateSpace: "document",
							PressureMode:    "explicit",
							Sampling:        PressureSampling,
							MaxWidth:        6,
							Samples:         []PressureSample{{24, 50, 0.5}, {44, 42, 1.0}, {56, 60, 0.4}},
						},
					},
					{
						ID:    "stamp-sym-brush",
						Stage: Shade,
						Color: "$mint",
						Dry: &DryBrush{
							Generator:       DryPathGenerator,
							Random:          DryRandom,
							CoordinateSpace: "document",
							Seed:            11,
							Epoch:           1,
							Path:            "M 20 84 L 58 84",
							Spacing:         12,
							Spread:          2,
							GrainsPerStamp:  1,
							Diameter:        4,
							Opacity:         65535,
							StampSymbol:     "leaf",
						},
					},
					{
						ID:    "stamp-img-brush",
						Stage: Shade,
						Color: "$sun",
						Dry: &DryBrush{
							Generator:       DryGenerator,
							Random:          DryRandom,
							CoordinateSpace: "document",
							Seed:            19,
							Epoch:           1,
							Centers:         []DryCenter{{ID: "c1", X: 40, Y: 30, Spread: 6}},
							GrainsPerStamp:  3,
							Diameter:        4,
							Opacity:         65535,
							StampImage:      &RasterImageSpec{DataBase64: stampPNG, X: 0, Y: 0, Width: 6, Height: 6},
						},
					},
				},
			},
			{
				ID:   "lineart-tinted",
				Name: "Auto-Tinted Lineart",
				LineartTint: &LineartTintSpec{
					Radius:          4,
					Darken:          0.4,
					SaturationBoost: 0.25,
					Strength:        0.9,
				},
				Marks: []Mark{
					{
						ID:     "ink-box",
						Stage:  Lineart,
						Path:   "M 28 36 L 100 36 L 100 78 L 28 78 Z",
						Color:  "#000000",
						Stroke: 3,
					},
					{
						ID:    "text-follow",
						Stage: Lineart,
						Color: "$ink",
						Text: &TextSpec{
							Content:     "HI",
							X:           16,
							Y:           108,
							Size:        14,
							FollowShape: "arc",
						},
					},
				},
			},
			{
				ID:        "warp-overlay",
				Name:      "Perspective Warped Accent",
				BlendMode: BlendLuminosity,
				Opacity:   &op60,
				Warp: &WarpSpec{
					Kind:    WarpPerspective,
					SrcRect: &[4]float64{20, 20, 40, 40},
					DstQuad: [][2]float64{{24, 22}, {62, 18}, {58, 62}, {20, 58}},
				},
				Marks: []Mark{
					{ID: "w1", Stage: Shade, Path: "M 24 24 L 56 24 L 56 56 L 24 56 Z", Color: "#ffffff"},
				},
			},
		},
	}

	proj, err := plan.Compile()
	if err != nil {
		t.Fatalf("plan.Compile failed: %v", err)
	}
	rev := proj.Revisions[0]
	if err := rev.Validate(); err != nil {
		t.Fatalf("rev.Validate failed: %v", err)
	}

	// Verify Mark.UsesShape/ShapeInputs includes Text.FollowShape.
	var textMark Mark
	for _, m := range rev.Layers[3].Marks {
		if m.ID == "text-follow" {
			textMark = m
		}
	}
	if !textMark.UsesShape("arc") {
		t.Fatal("expected text-follow mark to report UsesShape(arc) == true")
	}

	// Verify InspectGeometry covers Smudge and Speedlines bounds.
	geom := InspectGeometry(rev)
	if geom.Layers[0].Marks["smudge-mix"].Empty {
		t.Fatal("expected non-empty InspectGeometry bounds for smudge-mix")
	}
	if geom.Layers[1].Marks["speed-focus"].Empty {
		t.Fatal("expected non-empty InspectGeometry bounds for speed-focus")
	}

	// Verify determinism and 0-pixel-diff between RenderAtScale and RenderProgressive (t=1.0) at scale=1 and scale=2.
	for _, scale := range []int{1, 2} {
		img1, err := RenderAtScale(ctx, rev, "full", "", scale)
		if err != nil {
			t.Fatalf("RenderAtScale(scale=%d) #1 failed: %v", scale, err)
		}
		img2, err := RenderAtScale(ctx, rev, "full", "", scale)
		if err != nil {
			t.Fatalf("RenderAtScale(scale=%d) #2 failed: %v", scale, err)
		}
		if d := diffNRGBA(img1, img2); d != 0 {
			t.Fatalf("RenderAtScale(scale=%d) non-deterministic: %d differing pixels", scale, d)
		}

		frame := ProgressiveFrameFromRevision(rev, scale, 1.0)
		progImg, err := RenderProgressive(ctx, frame)
		if err != nil {
			t.Fatalf("RenderProgressive(scale=%d) failed: %v", scale, err)
		}
		if d := diffNRGBA(img1, progImg); d != 0 {
			t.Fatalf("scale=%d: RenderAtScale vs RenderProgressive(t=1.0) had %d differing pixels (want 0)", scale, d)
		}
	}
}

func TestV0425ClipToBelowChaining(t *testing.T) {
	ctx := context.Background()
	op50 := uint16(32768)
	plan := Plan{
		Format: PlanFormat,
		Canvas: [2]int{80, 80},
		Brief:  Brief{Title: "clip-chain", Prompt: "Verify ClipToBelow chains to nearest non-ClipToBelow base"},
		Layers: []Layer{
			{
				ID:   "base-a",
				Name: "Base A",
				Marks: []Mark{
					{ID: "a-box", Stage: Base, Path: "M 10 10 L 40 10 L 40 40 L 10 40 Z", Color: "#ffffff"},
				},
			},
			{
				ID:          "clip-a1",
				Name:        "Clip A1",
				ClipToBelow: true,
				BlendMode:   BlendColor,
				Marks: []Mark{
					{ID: "a1-fill", Stage: Shade, Path: "M 0 0 L 80 0 L 80 80 L 0 80 Z", Color: "#ff0000"},
				},
			},
			{
				ID:          "clip-a2",
				Name:        "Clip A2",
				ClipToBelow: true,
				Opacity:     &op50,
				Marks: []Mark{
					{ID: "a2-stripe", Stage: Shade, Path: "M 0 20 L 80 20 L 80 30 L 0 30 Z", Color: "#00ff00"},
				},
			},
			{
				ID:   "base-b",
				Name: "Base B",
				Marks: []Mark{
					{ID: "b-box", Stage: Base, Path: "M 45 45 L 70 45 L 70 70 L 45 70 Z", Color: "#cccccc"},
				},
			},
			{
				ID:          "clip-b1",
				Name:        "Clip B1",
				ClipToBelow: true,
				Marks: []Mark{
					{ID: "b1-fill", Stage: Shade, Path: "M 0 0 L 80 0 L 80 80 L 0 80 Z", Color: "#0000ff"},
				},
			},
		},
	}
	proj, err := plan.Compile()
	if err != nil {
		t.Fatal(err)
	}
	rev := proj.Revisions[0]
	img, err := RenderAtScale(ctx, rev, "full", "", 1)
	if err != nil {
		t.Fatal(err)
	}
	// Outside both base boxes: strictly transparent.
	if got := img.NRGBAAt(5, 25); got.A != 0 {
		t.Fatalf("expected transparent outside base-a at (5,25), got %+v", got)
	}
	if got := img.NRGBAAt(42, 60); got.A != 0 {
		t.Fatalf("expected transparent outside base-b at (42,60), got %+v", got)
	}
	// Inside base-a stripe (20,25): green blended over white/red, NOT blue from clip-b1!
	if got := img.NRGBAAt(20, 25); got.G < 100 || got.B > 160 {
		t.Fatalf("expected base-a + clip-a1 + clip-a2 at (20,25), got %+v", got)
	}
	// Inside base-b (55,55): pure blue from clip-b1!
	if got := img.NRGBAAt(55, 55); got != (color.NRGBA{R: 0, G: 0, B: 255, A: 255}) {
		t.Fatalf("expected base-b clipped blue at (55,55), got %+v", got)
	}
	// Progressive t=1.0 must match RenderAtScale with 0 differing pixels!
	progImg, err := RenderProgressive(ctx, ProgressiveFrameFromRevision(rev, 1, 1.0))
	if err != nil {
		t.Fatal(err)
	}
	if d := diffNRGBA(img, progImg); d != 0 {
		t.Fatalf("ClipToBelow chaining progressive diff = %d pixels, want 0", d)
	}
}

func TestV0425PostProcessingOrder(t *testing.T) {
	ctx := context.Background()
	axisX := 32.0
	// Symmetry mirrors left square [10..22, 20..40] to right [42..54, 20..40];
	// Mask clips to right half [32..64, 0..64] AFTER Symmetry, so ONLY the mirrored
	// right copy survives, and DropShadow runs AFTER Mask in blue (untinted by ColorAdjust)!
	plan := Plan{
		Format: PlanFormat,
		Canvas: [2]int{64, 64},
		Brief:  Brief{Title: "post-order-v0425", Prompt: "Verify ColorAdjust->Symmetry->Mask->Effects order"},
		Shapes: map[string]Shape{
			"right-half": {Path: "M 32 0 L 64 0 L 64 64 L 32 64 Z"},
		},
		Layers: []Layer{
			{
				ID:          "ordered",
				Name:        "Ordered",
				ColorAdjust: &ColorAdjust{HueShift: 120}, // red -> green
				Symmetry:    &SymmetrySpec{Kind: SymmetryHorizontal, AxisX: &axisX},
				Mask:        &AlphaMask{Kind: MaskShape, Shape: "right-half"},
				Effects: []LayerEffect{
					{Kind: EffectDropShadow, Color: "#0000ff", OffsetX: 4, OffsetY: 0},
				},
				Marks: []Mark{
					{ID: "left-sq", Stage: Base, Path: "M 10 20 L 22 20 L 22 40 L 10 40 Z", Color: "#ff0000"},
				},
			},
		},
	}
	proj, err := plan.Compile()
	if err != nil {
		t.Fatal(err)
	}
	img, err := RenderAtScale(ctx, proj.Revisions[0], "full", "", 1)
	if err != nil {
		t.Fatal(err)
	}
	// Original left square was masked out after Symmetry.
	if got := img.NRGBAAt(16, 30); got.A != 0 {
		t.Fatalf("expected original left square masked out, got %+v", got)
	}
	// Mirrored right square survived Mask and is green from ColorAdjust.
	if got := img.NRGBAAt(48, 30); got.G < 240 || got.R > 10 || got.B > 10 {
		t.Fatalf("expected mirrored green square at (48,30), got %+v", got)
	}
	// DropShadow shifted +4px right of mirrored square (56,30) is pure blue (Effects after Mask & ColorAdjust).
	if got := img.NRGBAAt(56, 30); got.B < 240 || got.G > 10 {
		t.Fatalf("expected blue drop shadow at (56,30), got %+v", got)
	}
}

func TestV0425ORAAndPSDHSLBlendModes(t *testing.T) {
	ctx := context.Background()
	plan := Plan{
		Format: PlanFormat,
		Canvas: [2]int{32, 32},
		Brief:  Brief{Title: "hsl-exporters", Prompt: "Verify ORA and PSD emit 4 new HSL blend modes"},
		Layers: []Layer{
			{ID: "l-hue", Name: "Hue", BlendMode: BlendHue, Marks: []Mark{{ID: "m1", Stage: Base, Path: "M 4 4 L 28 4 L 28 28 L 4 28 Z", Color: "#ff0000"}}},
			{ID: "l-sat", Name: "Sat", BlendMode: BlendSaturation, Marks: []Mark{{ID: "m2", Stage: Base, Path: "M 4 4 L 28 4 L 28 28 L 4 28 Z", Color: "#00ff00"}}},
			{ID: "l-col", Name: "Col", BlendMode: BlendColor, Marks: []Mark{{ID: "m3", Stage: Base, Path: "M 4 4 L 28 4 L 28 28 L 4 28 Z", Color: "#0000ff"}}},
			{ID: "l-lum", Name: "Lum", BlendMode: BlendLuminosity, Marks: []Mark{{ID: "m4", Stage: Base, Path: "M 4 4 L 28 4 L 28 28 L 4 28 Z", Color: "#888888"}}},
		},
	}
	proj, err := plan.Compile()
	if err != nil {
		t.Fatal(err)
	}
	rev := proj.Revisions[0]

	var oraBuf bytes.Buffer
	if err := WriteORAContext(ctx, &oraBuf, rev); err != nil {
		t.Fatalf("WriteORAContext failed: %v", err)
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
			raw, _ := io.ReadAll(rc)
			rc.Close()
			stackXML = string(raw)
		}
	}
	for _, want := range []string{`composite-op="svg:hue"`, `composite-op="svg:saturation"`, `composite-op="svg:color"`, `composite-op="svg:luminosity"`} {
		if !strings.Contains(stackXML, want) {
			t.Fatalf("ORA stack.xml missing %s:\n%s", want, stackXML)
		}
	}

	var psdBuf bytes.Buffer
	if _, err := WritePSD(ctx, &psdBuf, rev); err != nil {
		t.Fatalf("WritePSD failed: %v", err)
	}
	psdRaw := psdBuf.Bytes()
	for _, key := range []string{"hue ", "sat ", "colr", "lum "} {
		if !bytes.Contains(psdRaw, []byte("8BIM"+key)) {
			t.Fatalf("PSD output missing 8BIM%q blend key", key)
		}
	}
}

func TestV0425SVGStrictVectorVsHybrid(t *testing.T) {
	ctx := context.Background()

	// 1. Pure vector v0.4.25 features (Speedlines, FollowShape/Vertical Text, HSL blend modes) MUST pass SVGStrictVector!
	strictPlan := Plan{
		Format: PlanFormat,
		Canvas: [2]int{96, 96},
		Brief:  Brief{Title: "strict-v0425", Prompt: "Pure vector v0.4.25 SVG export"},
		Shapes: map[string]Shape{
			"wave": {Path: "M 10 80 Q 48 64 86 80 Q 48 92 10 80 Z"},
		},
		Layers: []Layer{
			{
				ID:        "vec",
				Name:      "Vector",
				BlendMode: BlendColor,
				Marks: []Mark{
					{
						ID:    "spd",
						Stage: Lineart,
						Color: "#111111",
						Speedlines: &SpeedlinesSpec{
							Kind: SpeedlinesParallel, Angle: 0, Width: 80, Height: 40, Count: 6, MinWidth: 1, MaxWidth: 2, Seed: 1,
						},
					},
					{
						ID:    "txt",
						Stage: Lineart,
						Color: "#222222",
						Text:  &TextSpec{Content: "GO", X: 10, Y: 80, Size: 12, FollowShape: "wave"},
					},
				},
			},
		},
	}
	strictProj, err := strictPlan.Compile()
	if err != nil {
		t.Fatal(err)
	}
	var strictSVG bytes.Buffer
	rep, err := WriteSVG(ctx, &strictSVG, strictProj.Revisions[0], "", SVGStrictVector)
	if err != nil {
		t.Fatalf("SVGStrictVector failed for pure-vector v0.4.25 features: %v", err)
	}
	if rep.VectorCount != 2 || len(rep.RasterizedParts) != 0 {
		t.Fatalf("expected 2 vector ops and 0 rasterized parts, got %+v", rep)
	}
	if !strings.Contains(strictSVG.String(), "mix-blend-mode:color") {
		t.Fatalf("expected CSS mix-blend-mode:color in strict SVG")
	}

	// 2. Raster-only v0.4.25 features must fail SVGStrictVector with E_SVG_RASTER_REQUIRED and succeed in SVGHybrid!
	cases := []struct {
		name string
		plan Plan
	}{
		{
			name: "smudge",
			plan: Plan{
				Format: PlanFormat, Canvas: [2]int{48, 48}, Brief: Brief{Title: "s", Prompt: "p"},
				Layers: []Layer{{ID: "l1", Name: "L1", Marks: []Mark{
					{ID: "m1", Stage: Base, Path: "M 4 4 L 44 4 L 44 44 L 4 44 Z", Color: "#ff0000"},
					{ID: "m2", Stage: Shade, Smudge: &SmudgeBrush{Path: "M 8 24 L 40 24", Radius: 4, Strength: 0.5}},
				}}},
			},
		},
		{
			name: "pattern",
			plan: Plan{
				Format: PlanFormat, Canvas: [2]int{48, 48}, Brief: Brief{Title: "s", Prompt: "p"},
				Layers: []Layer{{ID: "l1", Name: "L1", Marks: []Mark{
					{ID: "m1", Stage: Base, Path: "M 4 4 L 44 4 L 44 44 L 4 44 Z", Pattern: &PatternFill{Kind: PatternDots, TileWidth: 8, TileHeight: 8, Foreground: "#000000"}},
				}}},
			},
		},
		{
			name: "lineart_tint",
			plan: Plan{
				Format: PlanFormat, Canvas: [2]int{48, 48}, Brief: Brief{Title: "s", Prompt: "p"},
				Layers: []Layer{{ID: "l1", Name: "L1", LineartTint: &LineartTintSpec{Radius: 3, Darken: 0.4, Strength: 0.8}, Marks: []Mark{
					{ID: "m1", Stage: Lineart, Path: "M 4 24 L 44 24", Stroke: 2, Color: "#000000"},
				}}},
			},
		},
		{
			name: "symmetry",
			plan: Plan{
				Format: PlanFormat, Canvas: [2]int{48, 48}, Brief: Brief{Title: "s", Prompt: "p"},
				Layers: []Layer{{ID: "l1", Name: "L1", Symmetry: &SymmetrySpec{Kind: SymmetryHorizontal}, Marks: []Mark{
					{ID: "m1", Stage: Base, Path: "M 4 4 L 16 4 L 16 16 L 4 16 Z", Color: "#ff0000"},
				}}},
			},
		},
		{
			name: "warp",
			plan: Plan{
				Format: PlanFormat, Canvas: [2]int{48, 48}, Brief: Brief{Title: "s", Prompt: "p"},
				Layers: []Layer{{ID: "l1", Name: "L1", Warp: &WarpSpec{Kind: WarpPerspective, DstQuad: [][2]float64{{2, 2}, {46, 4}, {44, 46}, {4, 44}}}, Marks: []Mark{
					{ID: "m1", Stage: Base, Path: "M 8 8 L 40 8 L 40 40 L 8 40 Z", Color: "#ff0000"},
				}}},
			},
		},
		{
			name: "along_stroke",
			plan: Plan{
				Format: PlanFormat, Canvas: [2]int{48, 48}, Brief: Brief{Title: "s", Prompt: "p"},
				Layers: []Layer{{ID: "l1", Name: "L1", Marks: []Mark{
					{ID: "m1", Stage: Base, Path: "M 8 24 L 40 24", Stroke: 4, Gradient: &Gradient{
						Kind: GradientLinear, Start: [2]float64{0, 0}, End: [2]float64{10, 0}, AlongStroke: true,
						Stops: []GradientStop{{Offset: 0, Color: "#ff0000"}, {Offset: 1, Color: "#0000ff"}},
					}},
				}}},
			},
		},
		{
			name: "pigment_space",
			plan: Plan{
				Format: PlanFormat, Canvas: [2]int{48, 48}, Brief: Brief{Title: "s", Prompt: "p", ColorSpace: ColorSpacePigment},
				Layers: []Layer{{ID: "l1", Name: "L1", Marks: []Mark{
					{ID: "m1", Stage: Base, Path: "M 8 8 L 40 8 L 40 40 L 8 40 Z", Color: "#0000ff"},
				}}},
			},
		},
		{
			name: "bloom_effect",
			plan: Plan{
				Format: PlanFormat, Canvas: [2]int{48, 48}, Brief: Brief{Title: "s", Prompt: "p"},
				Layers: []Layer{{ID: "l1", Name: "L1", Effects: []LayerEffect{{Kind: EffectBloom, BlurRadius: 4, Strength: 0.6}}, Marks: []Mark{
					{ID: "m1", Stage: Base, Path: "M 16 16 L 32 16 L 32 32 L 16 32 Z", Color: "#ffffff"},
				}}},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			proj, err := tc.plan.Compile()
			if err != nil {
				t.Fatalf("compile failed: %v", err)
			}
			var strictBuf bytes.Buffer
			if _, err := WriteSVG(ctx, &strictBuf, proj.Revisions[0], "", SVGStrictVector); err == nil || !strings.Contains(err.Error(), "E_SVG_RASTER_REQUIRED") {
				t.Fatalf("expected E_SVG_RASTER_REQUIRED in strict-vector for %s, got %v", tc.name, err)
			}
			var hybridBuf bytes.Buffer
			hRep, err := WriteSVG(ctx, &hybridBuf, proj.Revisions[0], "", SVGHybrid)
			if err != nil {
				t.Fatalf("SVGHybrid failed for %s: %v", tc.name, err)
			}
			if len(hRep.RasterizedParts) == 0 {
				t.Fatalf("expected embedded rasterized part in SVGHybrid for %s", tc.name)
			}
		})
	}
}
