package pixelcompile

import (
	"image"
	"image/color"
	"testing"
)

func TestCompileFrameAdaptiveEyeRetentionAndHairMerge(t *testing.T) {
	makeSolid := func(w, h int, x0, y0, x1, y1 int, c color.NRGBA) *image.NRGBA {
		img := image.NewNRGBA(image.Rect(0, 0, w, h))
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				img.SetNRGBA(x, y, c)
			}
		}
		return img
	}
	layers := []LayerFrame{
		{Name: "hair_back", Image: makeSolid(128, 128, 20, 10, 108, 100, color.NRGBA{40, 40, 60, 255}), ZOrder: 0},
		{Name: "hair_front_L", Image: makeSolid(128, 128, 30, 15, 50, 70, color.NRGBA{50, 50, 75, 255}), ZOrder: 1},
		{Name: "face_base", Image: makeSolid(128, 128, 40, 30, 88, 80, color.NRGBA{250, 220, 200, 255}), ZOrder: 2},
		// Tiny 2x2 pupil that would normally disappear at 32x32 without adaptive focal retention.
		{Name: "eye_pupil_L", Image: makeSolid(128, 128, 52, 52, 54, 54, color.NRGBA{20, 15, 45, 255}), ZOrder: 3},
		// 1x1 micro accessory pin.
		{Name: "acc_pin", Image: makeSolid(128, 128, 90, 20, 91, 21, color.NRGBA{255, 210, 90, 255}), ZOrder: 4},
	}

	cf, err := CompileFrameAdaptive(layers, Options{
		TargetWidth:  32,
		TargetHeight: 32,
		MaxColors:    8,
	}, V2Options{Preset: Preset32})
	if err != nil {
		t.Fatalf("CompileFrameAdaptive: %v", err)
	}
	var hasHair, hasPupil, hasAcc bool
	for _, cl := range cf.Layers {
		if cl.Name == "hair_back" {
			hasHair = true
		}
		if cl.Name == "eye_pupil_L" {
			hasPupil = countOpaquePixels(cl.Full) > 0
		}
		if cl.Name == "acc_pin" {
			hasAcc = true
		}
	}
	if !hasHair {
		t.Fatalf("expected merged hair layer")
	}
	if !hasPupil {
		t.Fatalf("expected tiny eye_pupil_L retained at 32x32 preset")
	}
	if hasAcc {
		t.Fatalf("expected 1x1 micro accessory dropped at 32x32 preset")
	}
}

func TestCompileSequenceV2TemporalStabilityFootLockAndPatches(t *testing.T) {
	makeFrame := func(bodyShiftX int, bodyCol color.NRGBA, footY int) []LayerFrame {
		body := image.NewNRGBA(image.Rect(0, 0, 32, 32))
		for y := 8; y < 22; y++ {
			for x := 10 + bodyShiftX; x < 22+bodyShiftX; x++ {
				body.SetNRGBA(x, y, bodyCol)
			}
		}
		foot := image.NewNRGBA(image.Rect(0, 0, 32, 32))
		for y := footY; y < footY+3; y++ {
			for x := 12; x < 20; x++ {
				foot.SetNRGBA(x, y, color.NRGBA{60, 40, 40, 255})
			}
		}
		return []LayerFrame{
			{Name: "body", Image: body, ZOrder: 0},
			{Name: "foot_L", Image: foot, ZOrder: 1},
		}
	}

	c1 := color.NRGBA{200, 120, 120, 255}
	c2 := color.NRGBA{205, 122, 122, 255} // within hysteresis=12 of c1
	frames := []SequenceFrame{
		{Name: "f0", DurationMS: 100, Layers: makeFrame(0, c1, 24)},
		{Name: "f1", DurationMS: 100, Layers: makeFrame(0, c2, 25)}, // 1px foot jitter + slight flicker
		{Name: "f2", DurationMS: 100, Layers: makeFrame(0, c1, 24)}, // duplicate after stabilization
	}
	seq, rep, err := CompileSequenceV2(frames, Options{
		TargetWidth:  32,
		TargetHeight: 32,
		Palette:      []color.NRGBA{c1, c2, {60, 40, 40, 255}},
	}, V2Options{
		Temporal: TemporalOptions{
			Hysteresis:        15.0,
			SupportFootLayer:  "foot_L",
			DeduplicateFrames: true,
		},
	})
	if err != nil {
		t.Fatalf("CompileSequenceV2: %v", err)
	}
	if rep.FlickerPixelsStabilized == 0 {
		t.Fatalf("expected flicker pixels stabilized, got %+v", rep)
	}
	if rep.FootLockedFrames == 0 {
		t.Fatalf("expected foot lock triggered, got %+v", rep)
	}
	if rep.MergedFrames == 0 || len(seq.Frames) >= 3 {
		t.Fatalf("expected duplicate frames merged, got %+v (len=%d)", rep, len(seq.Frames))
	}

	// Test anchor-relative human edit extraction & reapplication after shifting body +3px right.
	edited := image.NewNRGBA(seq.Frames[0].Composite.Bounds())
	copy(edited.Pix, seq.Frames[0].Composite.Pix)
	accent := color.NRGBA{255, 255, 0, 255}
	edited.SetNRGBA(12, 10, accent) // relative to body (10,8) => dx=2, dy=2

	patches, err := ExtractPixelPatches(seq, map[int]*image.NRGBA{0: edited})
	if err != nil || len(patches.Patches) == 0 {
		t.Fatalf("ExtractPixelPatches failed: %v (count=%d)", err, len(patches.Patches))
	}

	shiftedSeq, _, err := CompileSequenceV2([]SequenceFrame{
		{Name: "f0", DurationMS: 100, Layers: makeFrame(3, c1, 24)},
	}, Options{
		TargetWidth:  32,
		TargetHeight: 32,
		Palette:      []color.NRGBA{c1, {60, 40, 40, 255}},
	}, V2Options{
		ApplyPatches: patches,
	})
	if err != nil {
		t.Fatalf("CompileSequenceV2 with patches: %v", err)
	}
	// Edit must have followed the body shift to (15, 10)!
	if got := shiftedSeq.Frames[0].Composite.NRGBAAt(15, 10); got != accent {
		t.Fatalf("expected human edit shifted to (15,10)=%+v, got %+v", accent, got)
	}
}
