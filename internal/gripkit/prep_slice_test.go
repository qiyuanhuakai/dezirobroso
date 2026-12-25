package gripkit

import (
	"image"
	"image/color"
	"testing"
)

func TestRemoveFlatBackgroundPreservesInteriorWhite(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 100, 100))
	bg := color.NRGBA{248, 243, 240, 255}
	outline := color.NRGBA{140, 100, 100, 255}
	white := color.NRGBA{255, 251, 252, 255}
	for y := 0; y < 100; y++ {
		for x := 0; x < 100; x++ {
			img.SetNRGBA(x, y, bg)
		}
	}
	// Draw enclosed box with brown outline and white interior (like gamepad shell).
	for y := 20; y < 80; y++ {
		for x := 20; x < 80; x++ {
			if x <= 23 || x >= 76 || y <= 23 || y >= 76 {
				img.SetNRGBA(x, y, outline)
			} else {
				img.SetNRGBA(x, y, white)
			}
		}
	}
	cut := RemoveFlatBackground(img, 22.0)
	if cut.NRGBAAt(2, 2).A != 0 {
		t.Fatalf("expected exterior background alpha=0, got %d", cut.NRGBAAt(2, 2).A)
	}
	if cut.NRGBAAt(50, 50).A != 255 {
		t.Fatalf("expected enclosed interior white preserved (alpha=255), got %d", cut.NRGBAAt(50, 50).A)
	}
}

func TestSlicePropHandKitAllModes(t *testing.T) {
	// Synthetic scene: cool pink prop center + warm peach skin patches left & right on #F8F4F2 backdrop.
	img := image.NewNRGBA(image.Rect(0, 0, 120, 100))
	bg := color.NRGBA{248, 243, 240, 255}
	prop := color.NRGBA{246, 208, 219, 255} // cool pink (G-B = -11)
	skin := color.NRGBA{254, 225, 213, 255} // warm peach (R-G=29, G-B=12, R-B=41)
	for y := 0; y < 100; y++ {
		for x := 0; x < 120; x++ {
			img.SetNRGBA(x, y, bg)
		}
	}
	for y := 25; y < 75; y++ {
		for x := 25; x < 95; x++ {
			img.SetNRGBA(x, y, prop)
		}
	}
	for y := 35; y < 65; y++ {
		for x := 10; x < 35; x++ {
			img.SetNRGBA(x, y, skin)
		}
		for x := 85; x < 110; x++ {
			img.SetNRGBA(x, y, skin)
		}
	}

	for _, mode := range []SliceMode{SliceGamepadBack, SliceMicFront, SliceSwordThumbFront} {
		kit, err := SlicePropHandKit(img, SliceOptions{Mode: mode})
		if err != nil {
			t.Fatalf("SlicePropHandKit(%s): %v", mode, err)
		}
		if kit.Metrics.PropBodyPixels == 0 || kit.Metrics.HandFrontPixels == 0 {
			t.Fatalf("%s produced empty prop or hand_front: %+v", mode, kit.Metrics)
		}
		if mode == SliceGamepadBack && (kit.Metrics.HandFrontLPixels == 0 || kit.Metrics.HandFrontRPixels == 0) {
			t.Fatalf("gamepad_back expected both L and R front hands, got %+v", kit.Metrics)
		}
		if kit.Metrics.ReconstructionMAE > 20.0 {
			t.Fatalf("%s reconstruction MAE too high: %.2f", mode, kit.Metrics.ReconstructionMAE)
		}
		t.Logf("%s metrics: %+v", mode, kit.Metrics)
	}
}

func TestRemoveFlatBackgroundPreservesWarmSkinRimHighlight(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 80, 80))
	bg := color.NRGBA{248, 243, 240, 255}
	outline := color.NRGBA{148, 110, 108, 255}
	rim := color.NRGBA{254, 240, 233, 255} // distance ~9.7 from bg; must NOT be flood-filled
	skin := color.NRGBA{254, 226, 214, 255}
	for y := 0; y < 80; y++ {
		for x := 0; x < 80; x++ {
			img.SetNRGBA(x, y, bg)
		}
	}
	// Forearm touching the bottom border (y=79) with dark outline + warm rim highlight strip inside.
	for y := 30; y < 80; y++ {
		for x := 25; x < 55; x++ {
			if x == 25 || x == 54 {
				img.SetNRGBA(x, y, outline)
			} else if x >= 26 && x <= 30 {
				img.SetNRGBA(x, y, rim)
			} else {
				img.SetNRGBA(x, y, skin)
			}
		}
	}
	cut := RemoveFlatBackground(img, 15.0)
	if cut.NRGBAAt(5, 5).A != 0 {
		t.Fatalf("expected corner backdrop alpha=0, got %d", cut.NRGBAAt(5, 5).A)
	}
	if got := cut.NRGBAAt(27, 79); got.A != 255 {
		t.Fatalf("expected bottom-border warm rim highlight preserved (alpha=255), got %+v", got)
	}
	if got := cut.NRGBAAt(27, 50); got.A != 255 {
		t.Fatalf("expected mid-forearm warm rim highlight preserved (alpha=255), got %+v", got)
	}
}

func TestSliceGamepadBackFillsOccludedPalmAndSplitsFrontFingers(t *testing.T) {
	// Construct a symmetric 260x220 gamepad scene where each hand has:
	// - upper fingers reaching inward across the pink grip handles
	// - a semicircular pink handle bite occluding the inner palm
	// - a lower wrist heel peeking below the bite and continuing down as forearm
	const w, h = 260, 220
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	bg := color.NRGBA{248, 243, 240, 255}
	prop := color.NRGBA{246, 208, 219, 255} // cool pink handle
	skin := color.NRGBA{254, 225, 213, 255} // warm peach
	outline := color.NRGBA{148, 110, 108, 255}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, bg)
		}
	}
	// Central gamepad body + side handles.
	for y := 45; y < 175; y++ {
		for x := 38; x < w-38; x++ {
			img.SetNRGBA(x, y, prop)
		}
	}
	paintHand := func(mirror bool) {
		put := func(x, y int, c color.NRGBA) {
			if mirror {
				x = w - 1 - x
			}
			img.SetNRGBA(x, y, c)
		}
		// Outer palm + forearm column (y=35..219, x=15..42).
		for y := 35; y < h; y++ {
			for x := 15; x <= 42; x++ {
				if x == 15 {
					put(x, y, outline)
				} else {
					put(x, y, skin)
				}
			}
		}
		// 4 fingers reaching inward (y=45..125, x=42..88).
		for y := 45; y <= 125; y++ {
			for x := 42; x <= 88; x++ {
				put(x, y, skin)
			}
		}
		// Pink handle bite over inner palm (y=126..165, x=42..88 stays prop!).
		// Lower wrist heel peeking inward below bite (y=166..195, x=42..72).
		for y := 166; y <= 195; y++ {
			for x := 42; x <= 72; x++ {
				if x == 72 {
					put(x, y, outline)
				} else {
					put(x, y, skin)
				}
			}
		}
		// Crisp dark outline on outer finger-to-prop edge to test clean interior bleed.
		for y := 126; y <= 165; y++ {
			put(42, y, outline)
		}
	}
	paintHand(false)
	paintHand(true)

	kit, err := SlicePropHandKit(img, SliceOptions{Mode: SliceGamepadBack})
	if err != nil {
		t.Fatalf("SlicePropHandKit(gamepad_back): %v", err)
	}
	// Occluded palm behind pink handle (x=55, y=145) MUST be solidly filled with warm peach skin in hand_back.
	backPx := kit.HandBack.NRGBAAt(55, 145)
	if backPx.A <= 200 {
		t.Fatalf("expected occluded palm filled in hand_back at (55,145), got alpha=%d (%+v)", backPx.A, backPx)
	}
	if !isWarmPeachSkin(backPx) {
		t.Fatalf("expected warm peach skin fill at (55,145) without brown halo, got %+v", backPx)
	}
	// Upper fingers must stay opaque in hand_front.
	if frontTop := kit.HandFront.NRGBAAt(70, 90); frontTop.A != 255 {
		t.Fatalf("expected upper finger opaque in hand_front at (70,90), got %+v", frontTop)
	}
	// Lower wrist heel below the bite must be dropped from hand_front.
	if frontHeel := kit.HandFront.NRGBAAt(60, 180); frontHeel.A != 0 {
		t.Fatalf("expected lower wrist heel dropped from hand_front at (60,180), got %+v", frontHeel)
	}
	if kit.Metrics.ReconstructionMAE >= 2.0 {
		t.Fatalf("expected ReconstructionMAE < 2.0, got %.3f", kit.Metrics.ReconstructionMAE)
	}
}
