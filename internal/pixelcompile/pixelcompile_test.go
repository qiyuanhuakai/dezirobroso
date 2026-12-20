package pixelcompile

import (
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func fillRect(img *image.NRGBA, x0, y0, x1, y1 int, c color.NRGBA) {
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
}

func countOpaque(img *image.NRGBA) int {
	n := 0
	for i := 3; i < len(img.Pix); i += 4 {
		if img.Pix[i] != 0 {
			n++
		}
	}
	return n
}

func count8ConnectedComponents(img *image.NRGBA) int {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	visited := make([]bool, w*h)
	components := 0
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if img.NRGBAAt(x, y).A == 0 || visited[y*w+x] {
				continue
			}
			components++
			queue := []image.Point{image.Pt(x, y)}
			visited[y*w+x] = true
			for len(queue) > 0 {
				cur := queue[0]
				queue = queue[1:]
				for dy := -1; dy <= 1; dy++ {
					for dx := -1; dx <= 1; dx++ {
						if dx == 0 && dy == 0 {
							continue
						}
						nx, ny := cur.X+dx, cur.Y+dy
						if nx < 0 || ny < 0 || nx >= w || ny >= h {
							continue
						}
						if !visited[ny*w+nx] && img.NRGBAAt(nx, ny).A != 0 {
							visited[ny*w+nx] = true
							queue = append(queue, image.Pt(nx, ny))
						}
					}
				}
			}
		}
	}
	return components
}

func assertBinaryAlphaAndPalette(t *testing.T, img *image.NRGBA, palette []color.NRGBA) {
	t.Helper()
	allowed := make(map[color.NRGBA]struct{}, len(palette))
	for _, c := range palette {
		allowed[color.NRGBA{R: c.R, G: c.G, B: c.B, A: 255}] = struct{}{}
	}
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := img.NRGBAAt(x, y)
			if c.A != 0 && c.A != 255 {
				t.Fatalf("non-binary alpha %d at (%d,%d)", c.A, x, y)
			}
			if c.A == 255 {
				if _, ok := allowed[c]; !ok {
					t.Fatalf("off-palette color %+v at (%d,%d)", c, x, y)
				}
			}
		}
	}
}

func TestOKLabConversionAndPaletteSnapping(t *testing.T) {
	// 1. Verify exact sRGB <-> OKLab round-trip across representative colors.
	samples := []color.NRGBA{
		{0, 0, 0, 255},
		{255, 255, 255, 255},
		{255, 0, 0, 255},
		{0, 255, 0, 255},
		{0, 0, 255, 255},
		{255, 214, 190, 255}, // anime peach skin
		{42, 34, 68, 255},    // anime dark plum outline
		{98, 174, 245, 255},  // anime sky hair
	}
	for _, s := range samples {
		got := OKLabToRGB(RGBToOKLab(s))
		if math.Abs(float64(int(got.R)-int(s.R))) > 1 ||
			math.Abs(float64(int(got.G)-int(s.G))) > 1 ||
			math.Abs(float64(int(got.B)-int(s.B))) > 1 ||
			got.A != 255 {
			t.Fatalf("OKLab round-trip mismatch for %+v: got %+v", s, got)
		}
	}

	// 2. Verify perceptual OKLab beats naive RGB Euclidean on anime skin lightness/hue preservation.
	// In the bright sRGB range, a green shift changes perceived luminance and hue far more than
	// a larger numerical blue shift:
	//   target      = (220, 175, 160) (anime peach skin)
	//   warmPeach   = (220, 175, 105) -> dRGB^2 = 3025 (similar perceived lightness, warm peach tone)
	//   sicklyGreen = (220, 225, 160) -> dRGB^2 = 2500 (closer in naive RGB, bright green-yellow shift!)
	target := color.NRGBA{R: 220, G: 175, B: 160, A: 255}
	warmPeach := color.NRGBA{R: 220, G: 175, B: 105, A: 255}
	sicklyGreen := color.NRGBA{R: 220, G: 225, B: 160, A: 255}
	rgbDistSq := func(a, b color.NRGBA) int {
		dr, dg, db := int(a.R)-int(b.R), int(a.G)-int(b.G), int(a.B)-int(b.B)
		return dr*dr + dg*dg + db*db
	}
	if rgbDistSq(target, sicklyGreen) >= rgbDistSq(target, warmPeach) {
		t.Fatalf("test precondition failed: expected sicklyGreen to be closer in naive RGB")
	}
	got := NearestPaletteColor(target, []color.NRGBA{sicklyGreen, warmPeach})
	if got != warmPeach {
		t.Fatalf("expected OKLab to choose warmPeach (%+v) over sicklyGreen (%+v), got %+v (dPeach=%.6f, dGreen=%.6f)",
			warmPeach, sicklyGreen, got,
			OKLabDistSq(RGBToOKLab(target), RGBToOKLab(warmPeach)),
			OKLabDistSq(RGBToOKLab(target), RGBToOKLab(sicklyGreen)),
		)
	}

	// 3. ParseHexPalette validation and deduplication.
	pal, err := ParseHexPalette([]string{"#1A1A24", "ffd6be", "#f8a", "#FFD6BEFF"})
	if err != nil {
		t.Fatalf("ParseHexPalette failed: %v", err)
	}
	if len(pal) != 3 {
		t.Fatalf("expected 3 deduplicated palette colors, got %d: %+v", len(pal), pal)
	}
	if _, err := ParseHexPalette([]string{"#11223380"}); err == nil {
		t.Fatalf("expected error for non-opaque #RRGGBBAA palette entry")
	}
	if _, err := ParseHexPalette(nil); err == nil {
		t.Fatalf("expected error for empty hex palette")
	}

	// 4. Downsample anti-aliased high-res layer -> strictly binary alpha & zero off-palette pixels.
	hiRes := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	// Softly anti-aliased circle-like patch with gradient colors & partial alpha fringes.
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			dx := float64(x) - 31.5
			dy := float64(y) - 31.5
			dist := math.Hypot(dx, dy)
			if dist < 24 {
				alpha := uint8(255)
				if dist > 20 {
					alpha = uint8(math.Round((24 - dist) / 4.0 * 255))
				}
				// Smooth gradient across skin & rose tones
				tVal := float64(x) / 63.0
				r := uint8(math.Round(255*(1-tVal) + 240*tVal))
				g := uint8(math.Round(215*(1-tVal) + 120*tVal))
				b := uint8(math.Round(190*(1-tVal) + 160*tVal))
				hiRes.SetNRGBA(x, y, color.NRGBA{R: r, G: g, B: b, A: alpha})
			}
		}
	}

	cf, err := CompileFrame([]LayerFrame{{Name: "face", Image: hiRes, ZOrder: 0}}, Options{
		TargetWidth:    16,
		TargetHeight:   16,
		Palette:        pal,
		AlphaThreshold: 0.45,
		DitherStrength: 0.0,
	})
	if err != nil {
		t.Fatalf("CompileFrame failed: %v", err)
	}
	if countOpaque(cf.Composite) == 0 {
		t.Fatalf("expected non-empty compiled frame")
	}
	assertBinaryAlphaAndPalette(t, cf.Composite, pal)
	assertBinaryAlphaAndPalette(t, cf.Layers[0].Full, pal)
	assertBinaryAlphaAndPalette(t, cf.Layers[0].Cel, pal)

	// 5. Bayer ordered dithering (2x2 and 4x4) stays strictly palette-locked with binary alpha,
	// and introduces ordered checkerboard transitions on a mid-tone halfway between two palette colors.
	midTone := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	fillRect(midTone, 0, 0, 8, 8, color.NRGBA{R: 135, G: 120, B: 112, A: 255})
	twoTone := []color.NRGBA{
		{R: 40, G: 35, B: 45, A: 255},
		{R: 230, G: 215, B: 200, A: 255},
	}
	cfFlat, err := CompileFrame([]LayerFrame{{Name: "mid", Image: midTone, ZOrder: 0}}, Options{
		TargetWidth:    8,
		TargetHeight:   8,
		Palette:        twoTone,
		DitherStrength: 0.0,
	})
	if err != nil {
		t.Fatalf("CompileFrame flat mid-tone failed: %v", err)
	}
	flatColors := make(map[color.NRGBA]int)
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			flatColors[cfFlat.Composite.NRGBAAt(x, y)]++
		}
	}
	if len(flatColors) != 1 {
		t.Fatalf("expected flat cel (1 color) when DitherStrength=0, got %d colors", len(flatColors))
	}

	for _, bayerSize := range []int{2, 4} {
		cfDither, err := CompileFrame([]LayerFrame{{Name: "mid", Image: midTone, ZOrder: 0}}, Options{
			TargetWidth:    8,
			TargetHeight:   8,
			Palette:        twoTone,
			DitherStrength: 0.35,
			BayerSize:      bayerSize,
		})
		if err != nil {
			t.Fatalf("CompileFrame with Bayer %dx%d failed: %v", bayerSize, bayerSize, err)
		}
		assertBinaryAlphaAndPalette(t, cfDither.Composite, twoTone)
		ditherColors := make(map[color.NRGBA]int)
		for y := 0; y < 8; y++ {
			for x := 0; x < 8; x++ {
				ditherColors[cfDither.Composite.NRGBAAt(x, y)]++
			}
		}
		if len(ditherColors) != 2 {
			t.Fatalf("expected Bayer %dx%d dithering to blend both palette tones, got %+v", bayerSize, bayerSize, ditherColors)
		}
	}

	// 6. Deterministic ExtractPalette fallback.
	p1 := ExtractPalette([]*image.NRGBA{hiRes}, 4)
	p2 := ExtractPalette([]*image.NRGBA{hiRes}, 4)
	if len(p1) == 0 || len(p1) > 4 {
		t.Fatalf("unexpected extracted palette size: %d", len(p1))
	}
	if len(p1) != len(p2) {
		t.Fatalf("ExtractPalette non-deterministic length: %d vs %d", len(p1), len(p2))
	}
	for i := range p1 {
		if p1[i] != p2[i] {
			t.Fatalf("ExtractPalette non-deterministic at %d: %+v vs %+v", i, p1[i], p2[i])
		}
	}
}

func TestCleanOutlineJaggyCleanup(t *testing.T) {
	ink := color.NRGBA{R: 24, G: 20, B: 36, A: 255}
	fill := color.NRGBA{R: 240, G: 200, B: 170, A: 255}

	// Case 1: 1px diagonal staircase with double-thick L-corners.
	stair := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	stairPts := []image.Point{
		{1, 1}, {2, 1}, // L-corner at (2,1)
		{2, 2}, {3, 2}, // L-corner at (3,2)
		{3, 3}, {4, 3}, // L-corner at (4,3)
		{4, 4}, {5, 4}, // L-corner at (5,4)
		{5, 5},
	}
	for _, pt := range stairPts {
		stair.SetNRGBA(pt.X, pt.Y, ink)
	}

	cf, err := CompileFrame([]LayerFrame{{Name: "stroke", Image: stair, ZOrder: 0}}, Options{
		TargetWidth:  8,
		TargetHeight: 8,
		Palette:      []color.NRGBA{ink},
		CleanOutline: true,
	})
	if err != nil {
		t.Fatalf("CompileFrame failed: %v", err)
	}

	got := cf.Layers[0].Full
	if comps := count8ConnectedComponents(got); comps != 1 {
		t.Fatalf("CleanOutline broke 8-connectivity: got %d components", comps)
	}
	// Endpoints and diagonal spine must survive; L-corners (2,1),(3,2),(4,3),(5,4) must be removed.
	for _, spine := range []image.Point{{1, 1}, {2, 2}, {3, 3}, {4, 4}, {5, 5}} {
		if got.NRGBAAt(spine.X, spine.Y).A != 255 {
			t.Fatalf("expected diagonal spine pixel %v to be preserved", spine)
		}
	}
	for _, jaggy := range []image.Point{{2, 1}, {3, 2}, {4, 3}, {5, 4}} {
		if got.NRGBAAt(jaggy.X, jaggy.Y).A != 0 {
			t.Fatalf("expected jaggy L-corner pixel %v to be removed", jaggy)
		}
	}

	// Case 2: 8-connected thick outline around an interior fill should shave the 4 boxy outer corners
	// without touching the interior fill or breaking outline connectivity.
	boxed := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	fillRect(boxed, 1, 1, 7, 7, ink)
	fillRect(boxed, 2, 2, 6, 6, fill)

	cfBox, err := CompileFrame([]LayerFrame{{Name: "panel", Image: boxed, ZOrder: 0}}, Options{
		TargetWidth:  8,
		TargetHeight: 8,
		Palette:      []color.NRGBA{ink, fill},
		CleanOutline: true,
	})
	if err != nil {
		t.Fatalf("CompileFrame boxed failed: %v", err)
	}
	gotBox := cfBox.Layers[0].Full
	for _, corner := range []image.Point{{1, 1}, {6, 1}, {1, 6}, {6, 6}} {
		if gotBox.NRGBAAt(corner.X, corner.Y).A != 0 {
			t.Fatalf("expected outer 8-connected outline corner %v to be shaved", corner)
		}
	}
	for y := 2; y < 6; y++ {
		for x := 2; x < 6; x++ {
			if gotBox.NRGBAAt(x, y) != fill {
				t.Fatalf("interior fill at (%d,%d) was altered: %+v", x, y, gotBox.NRGBAAt(x, y))
			}
		}
	}
	if comps := count8ConnectedComponents(gotBox); comps != 1 {
		t.Fatalf("expected single connected shape after outline cleanup, got %d", comps)
	}

	// Case 3: Solid single-color rectangle must NOT lose its 90-degree corners.
	solid := image.NewNRGBA(image.Rect(0, 0, 6, 6))
	fillRect(solid, 1, 1, 5, 5, fill)
	cfSolid, err := CompileFrame([]LayerFrame{{Name: "solid", Image: solid, ZOrder: 0}}, Options{
		TargetWidth:  6,
		TargetHeight: 6,
		Palette:      []color.NRGBA{fill},
		CleanOutline: true,
	})
	if err != nil {
		t.Fatalf("CompileFrame solid failed: %v", err)
	}
	if countOpaque(cfSolid.Layers[0].Full) != 16 {
		t.Fatalf("expected solid 4x4 rectangle to keep all 16 pixels, got %d", countOpaque(cfSolid.Layers[0].Full))
	}
}

func TestRemoveOrphansPreservesTinyFeatures(t *testing.T) {
	col := color.NRGBA{R: 60, G: 130, B: 230, A: 255}

	// Layer with main 4x4 body + 3px diagonal line + two isolated 1px noise specks.
	noisy := image.NewNRGBA(image.Rect(0, 0, 12, 12))
	fillRect(noisy, 1, 1, 5, 5, col) // 16px body
	noisy.SetNRGBA(7, 7, col)        // 3px diagonal stroke
	noisy.SetNRGBA(8, 8, col)
	noisy.SetNRGBA(9, 9, col)
	noisy.SetNRGBA(10, 1, col) // isolated 1px speck #1
	noisy.SetNRGBA(1, 10, col) // isolated 1px speck #2

	// Tiny eye highlight layer (area = 2px <= 4px).
	tinyEye := image.NewNRGBA(image.Rect(0, 0, 12, 12))
	tinyEye.SetNRGBA(3, 3, col)
	tinyEye.SetNRGBA(8, 3, col)

	// With RemoveOrphans: true -> noisy specks removed, diagonal preserved, tinyEye preserved!
	cfClean, err := CompileFrame([]LayerFrame{
		{Name: "body", Image: noisy, ZOrder: 0},
		{Name: "eyes", Image: tinyEye, ZOrder: 1},
	}, Options{
		TargetWidth:   12,
		TargetHeight:  12,
		Palette:       []color.NRGBA{col},
		RemoveOrphans: true,
	})
	if err != nil {
		t.Fatalf("CompileFrame RemoveOrphans=true failed: %v", err)
	}
	bodyImg := cfClean.Layers[0].Full
	if bodyImg.NRGBAAt(10, 1).A != 0 || bodyImg.NRGBAAt(1, 10).A != 0 {
		t.Fatalf("expected isolated 1px noise specks to be removed")
	}
	if bodyImg.NRGBAAt(7, 7).A != 255 || bodyImg.NRGBAAt(8, 8).A != 255 || bodyImg.NRGBAAt(9, 9).A != 255 {
		t.Fatalf("expected 1px diagonal stroke to survive orphan removal")
	}
	if countOpaque(bodyImg) != 19 {
		t.Fatalf("expected 19 body pixels (16 block + 3 diag), got %d", countOpaque(bodyImg))
	}

	eyesImg := cfClean.Layers[1].Full
	if countOpaque(eyesImg) != 2 || eyesImg.NRGBAAt(3, 3).A != 255 || eyesImg.NRGBAAt(8, 3).A != 255 {
		t.Fatalf("expected tiny eye feature (area <= 4px) to be preserved, got %d px", countOpaque(eyesImg))
	}

	// With RemoveOrphans: false -> specks remain intact.
	cfKeep, err := CompileFrame([]LayerFrame{
		{Name: "body", Image: noisy, ZOrder: 0},
	}, Options{
		TargetWidth:   12,
		TargetHeight:  12,
		Palette:       []color.NRGBA{col},
		RemoveOrphans: false,
	})
	if err != nil {
		t.Fatalf("CompileFrame RemoveOrphans=false failed: %v", err)
	}
	if countOpaque(cfKeep.Layers[0].Full) != 21 {
		t.Fatalf("expected all 21 pixels when RemoveOrphans=false, got %d", countOpaque(cfKeep.Layers[0].Full))
	}
}

func TestMultiLayerContactCheck(t *testing.T) {
	sleeveCol := color.NRGBA{R: 70, G: 90, B: 180, A: 255}
	handCol := color.NRGBA{R: 245, G: 205, B: 175, A: 255}
	cloakCol := color.NRGBA{R: 40, G: 35, B: 55, A: 255}
	pal := []color.NRGBA{sleeveCol, handCol, cloakCol}

	// Sleeve occupies x=[2..6), y=[4..8).
	sleeve := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	fillRect(sleeve, 2, 4, 6, 8, sleeveCol)

	// 1. Valid 4-neighbor touching hand at x=[6..9), y=[5..7) (6 pixels, directly touches x=5).
	handTouching := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	fillRect(handTouching, 6, 5, 9, 7, handCol)

	cfOK, err := CompileFrame([]LayerFrame{
		// Deliberately pass out of ZOrder to verify sorting.
		{Name: "hand", Image: handTouching, ZOrder: 2},
		{Name: "sleeve", Image: sleeve, ZOrder: 1},
	}, Options{
		TargetWidth:  16,
		TargetHeight: 16,
		Palette:      pal,
		Contacts: []ContactRule{
			{Part: "hand", Joint: "sleeve", MinVisible: 4},
		},
	})
	if err != nil {
		t.Fatalf("CompileFrame valid contact failed: %v", err)
	}
	if len(cfOK.ContactViolations) != 0 {
		t.Fatalf("expected zero contact violations for touching sleeve-hand, got %+v", cfOK.ContactViolations)
	}
	if cfOK.Layers[0].Name != "sleeve" || cfOK.Layers[1].Name != "hand" {
		t.Fatalf("expected layers sorted by ZOrder ascending, got %q then %q", cfOK.Layers[0].Name, cfOK.Layers[1].Name)
	}

	// 2. Detached hand at x=[8..11), y=[5..7) (2px gap from sleeve at x=5).
	handDetached := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	fillRect(handDetached, 8, 5, 11, 7, handCol)

	cfDetached, err := CompileFrame([]LayerFrame{
		{Name: "sleeve", Image: sleeve, ZOrder: 1},
		{Name: "hand", Image: handDetached, ZOrder: 2},
	}, Options{
		TargetWidth:  16,
		TargetHeight: 16,
		Palette:      pal,
		Contacts: []ContactRule{
			{Part: "hand", Joint: "sleeve", MinVisible: 4},
		},
	})
	if err != nil {
		t.Fatalf("CompileFrame detached contact failed: %v", err)
	}
	if len(cfDetached.ContactViolations) != 1 {
		t.Fatalf("expected 1 contact violation for detached hand, got %d", len(cfDetached.ContactViolations))
	}
	if cfDetached.ContactViolations[0].Connected {
		t.Fatalf("expected Connected=false for detached hand violation: %+v", cfDetached.ContactViolations[0])
	}

	// 3. Connected hand heavily occluded by foreground cloak (ZOrder=5), leaving only 2 visible pixels < MinVisible=4.
	cloak := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	fillRect(cloak, 6, 5, 8, 7, cloakCol) // covers 4 of the 6 hand pixels

	cfOccluded, err := CompileFrame([]LayerFrame{
		{Name: "sleeve", Image: sleeve, ZOrder: 1},
		{Name: "hand", Image: handTouching, ZOrder: 2},
		{Name: "cloak", Image: cloak, ZOrder: 5},
	}, Options{
		TargetWidth:  16,
		TargetHeight: 16,
		Palette:      pal,
		Contacts: []ContactRule{
			{Part: "hand", Joint: "sleeve", MinVisible: 4},
		},
	})
	if err != nil {
		t.Fatalf("CompileFrame occluded contact failed: %v", err)
	}
	if len(cfOccluded.ContactViolations) != 1 {
		t.Fatalf("expected 1 visibility violation for occluded hand, got %d", len(cfOccluded.ContactViolations))
	}
	v := cfOccluded.ContactViolations[0]
	if !v.Connected || v.Visible != 2 || v.MinVisible != 4 {
		t.Fatalf("unexpected occlusion violation details: %+v", v)
	}
}

func TestCompileSequenceAndWritePixelScene(t *testing.T) {
	pal, err := ParseHexPalette([]string{"#1A1A28", "#4A6FA5", "#F7C9A6", "#E05A7A"})
	if err != nil {
		t.Fatalf("ParseHexPalette: %v", err)
	}
	outline := pal[0]
	bodyCol := pal[1]
	handCol := pal[2]
	sparkCol := pal[3]

	// High-res 32x32 input layers compiled to 16x16 pixel art.
	makeBody := func(dx, dy int) *image.NRGBA {
		img := image.NewNRGBA(image.Rect(0, 0, 32, 32))
		fillRect(img, 8+dx, 8+dy, 20+dx, 24+dy, bodyCol)
		return img
	}
	makeHand := func(dx, dy int) *image.NRGBA {
		img := image.NewNRGBA(image.Rect(0, 0, 32, 32))
		fillRect(img, 20+dx, 12+dy, 26+dx, 18+dy, handCol)
		return img
	}
	makeSpark := func() *image.NRGBA {
		img := image.NewNRGBA(image.Rect(0, 0, 32, 32))
		fillRect(img, 2, 2, 6, 6, sparkCol)
		return img
	}

	frames := []SequenceFrame{
		{
			Name:       "idle_0",
			DurationMS: 120,
			Layers: []LayerFrame{
				{Name: "body", Image: makeBody(0, 0), ZOrder: 0},
				{Name: "hand", Image: makeHand(0, 0), ZOrder: 1},
				{Name: "spark", Image: image.NewNRGBA(image.Rect(0, 0, 32, 32)), ZOrder: 2}, // empty in frame 0
			},
		},
		{
			Name:       "idle_1",
			DurationMS: 120,
			Layers: []LayerFrame{
				// Identical body & hand sprites shifted by +2 hi-res px (+1 target px) -> must reuse same SHA-256 cels!
				{Name: "body", Image: makeBody(2, 0), ZOrder: 0},
				{Name: "hand", Image: makeHand(2, 0), ZOrder: 1},
				{Name: "spark", Image: makeSpark(), ZOrder: 2},
			},
		},
		{
			Name:       "wave_2",
			DurationMS: 90,
			Layers: []LayerFrame{
				// Same body sprite shifted by +4 hi-res px (+2 target px); hand moved higher.
				{Name: "body", Image: makeBody(4, 0), ZOrder: 0},
				{Name: "hand", Image: makeHand(4, -4), ZOrder: 1},
				{Name: "spark", Image: makeSpark(), ZOrder: 2},
			},
		},
	}

	seq, err := CompileSequence(frames, Options{
		TargetWidth:   16,
		TargetHeight:  16,
		Palette:       pal,
		AutoOutline:   true,
		OutlineColor:  outline,
		CleanOutline:  true,
		RemoveOrphans: true,
		Contacts: []ContactRule{
			{Part: "hand", Joint: "body", MinVisible: 4},
		},
	})
	if err != nil {
		t.Fatalf("CompileSequence failed: %v", err)
	}
	seq.ActionName = "idle_wave"
	seq.Loop = true

	// Total non-empty layer instances across 3 frames:
	// frame 0: body, hand (2)
	// frame 1: body (dup), hand (dup), spark (3)
	// frame 2: body (dup), hand (dup shape shifted!), spark (dup) (3)
	// Total instances = 8, unique cropped shapes = 3 (body, hand, spark)!
	if len(seq.UniqueCels) != 3 {
		t.Fatalf("expected 3 deduplicated unique cels (body, hand, spark), got %d", len(seq.UniqueCels))
	}
	for i, cf := range seq.Frames {
		if len(cf.ContactViolations) != 0 {
			t.Fatalf("frame %d had unexpected contact violations: %+v", i, cf.ContactViolations)
		}
		assertBinaryAlphaAndPalette(t, cf.Composite, pal)
	}

	outDir := t.TempDir()
	scenePath, err := WritePixelScene(seq, outDir)
	if err != nil {
		t.Fatalf("WritePixelScene failed: %v", err)
	}

	raw, err := os.ReadFile(scenePath)
	if err != nil {
		t.Fatalf("read scene.json: %v", err)
	}
	var doc PixelSceneDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal scene.json: %v", err)
	}

	if doc.Format != PixelSceneFormat {
		t.Fatalf("unexpected format %q, want %q", doc.Format, PixelSceneFormat)
	}
	if doc.Size != [2]int{16, 16} {
		t.Fatalf("unexpected size %v", doc.Size)
	}
	if len(doc.Layers) != 3 || doc.Layers[0] != "body" || doc.Layers[1] != "hand" || doc.Layers[2] != "spark" {
		t.Fatalf("unexpected layer order: %v", doc.Layers)
	}
	if len(doc.Contacts) != 1 || doc.Contacts[0].Part != "hand" || doc.Contacts[0].Joint != "body" || doc.Contacts[0].MinVisible != 4 {
		t.Fatalf("unexpected contacts in manifest: %+v", doc.Contacts)
	}
	if len(doc.Actions) != 1 || doc.Actions[0].Name != "idle_wave" || !doc.Actions[0].Loop || len(doc.Actions[0].Frames) != 3 {
		t.Fatalf("unexpected actions in manifest: %+v", doc.Actions)
	}
	if _, hasEmptySpark := doc.Poses["idle_0"]["spark"]; hasEmptySpark {
		t.Fatalf("empty layer 'spark' should be omitted from idle_0 pose")
	}

	// Verify idle_0 and idle_1 share the exact same body cel PNG at shifted AtX coordinates.
	ref0 := doc.Poses["idle_0"]["body"]
	ref1 := doc.Poses["idle_1"]["body"]
	if ref0.PNG == "" || ref0.PNG != ref1.PNG {
		t.Fatalf("expected deduplicated body PNG across frames: %q vs %q", ref0.PNG, ref1.PNG)
	}
	if ref1.At[0] != ref0.At[0]+1 || ref1.At[1] != ref0.At[1] {
		t.Fatalf("expected body At offset to shift by (+1,0): idle_0=%v, idle_1=%v", ref0.At, ref1.At)
	}

	// Verify every PNG file on disk decodes cleanly with strictly binary alpha and palette lock.
	pngSeen := make(map[string]struct{})
	for poseName, layerMap := range doc.Poses {
		for layerName, ref := range layerMap {
			pngSeen[ref.PNG] = struct{}{}
			f, err := os.Open(filepath.Join(outDir, filepath.FromSlash(ref.PNG)))
			if err != nil {
				t.Fatalf("open cel PNG for %s/%s (%s): %v", poseName, layerName, ref.PNG, err)
			}
			decoded, err := png.Decode(f)
			_ = f.Close()
			if err != nil {
				t.Fatalf("decode cel PNG %s: %v", ref.PNG, err)
			}
			nrgba, ok := decoded.(*image.NRGBA)
			if !ok {
				b := decoded.Bounds()
				nrgba = image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
				for y := b.Min.Y; y < b.Max.Y; y++ {
					for x := b.Min.X; x < b.Max.X; x++ {
						nrgba.Set(x-b.Min.X, y-b.Min.Y, decoded.At(x, y))
					}
				}
			}
			if nrgba.Bounds().Empty() {
				t.Fatalf("cel PNG %s is empty", ref.PNG)
			}
			assertBinaryAlphaAndPalette(t, nrgba, pal)
		}
	}
	if len(pngSeen) != 3 {
		t.Fatalf("expected exactly 3 unique cel PNG files referenced, got %d", len(pngSeen))
	}
}
