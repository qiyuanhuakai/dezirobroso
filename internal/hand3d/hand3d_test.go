package hand3d

import (
	"testing"
)

func TestFixedBoneLengthProportions(t *testing.T) {
	for _, preset := range []PosePreset{PoseGamepadPlay, PoseMicHold, PoseSwordHold} {
		sc := buildScene(preset, "")
		if len(sc.hands) == 0 {
			t.Fatalf("empty scene for %s", preset)
		}
		for hi, h := range sc.hands {
			lThumb := BoneLength(h.fingers[0])
			lIndex := BoneLength(h.fingers[1])
			lMiddle := BoneLength(h.fingers[2])
			lRing := BoneLength(h.fingers[3])
			lPinky := BoneLength(h.fingers[4])
			if !(lPinky < lIndex && lIndex < lMiddle && lRing < lMiddle) {
				t.Fatalf("%s hand[%d] invalid bone lengths: thumb=%.3f index=%.3f middle=%.3f ring=%.3f pinky=%.3f",
					preset, hi, lThumb, lIndex, lMiddle, lRing, lPinky)
			}
			if ratio := lIndex / lMiddle; ratio < 0.85 || ratio > 0.95 {
				t.Fatalf("%s hand[%d] index/middle ratio=%.3f outside anatomical [0.85,0.95]", preset, hi, ratio)
			}
			t.Logf("%s hand[%d] FK lengths: thumb=%.3f index=%.3f middle=%.3f ring=%.3f pinky=%.3f",
				preset, hi, lThumb, lIndex, lMiddle, lRing, lPinky)
		}
	}
}

func TestRenderAllPresetsAnatomicalOcclusion(t *testing.T) {
	// 1. Gamepad (screen_facing_user): thumb occluded behind, 4 normal fingers in front per hand.
	gp, err := Render(RenderOptions{Preset: PoseGamepadPlay, Width: 256, Height: 192})
	if err != nil {
		t.Fatalf("Render gamepad: %v", err)
	}
	if gp.Metrics.ThumbOpaquePixels != 0 {
		t.Fatalf("gamepad_play must occlude thumb behind prop, got %d front thumb pixels", gp.Metrics.ThumbOpaquePixels)
	}
	if gp.Metrics.UlnarOpaquePixels == 0 || gp.Metrics.IndexOpaquePixels == 0 {
		t.Fatalf("gamepad_play missing front fingers: %+v", gp.Metrics)
	}

	// 2. Mic (in front of body): ALL 4 FINGERS in front, THUMB occluded behind!
	mic, err := Render(RenderOptions{Preset: PoseMicHold, Width: 192, Height: 192})
	if err != nil {
		t.Fatalf("Render mic: %v", err)
	}
	if mic.Metrics.ThumbOpaquePixels != 0 {
		t.Fatalf("mic_hold must keep thumb behind shaft (4 fingers in front), got %d front thumb pixels", mic.Metrics.ThumbOpaquePixels)
	}
	if mic.Metrics.UlnarOpaquePixels == 0 || mic.Metrics.IndexOpaquePixels == 0 {
		t.Fatalf("mic_hold must show all 4 fingers in front, got %+v", mic.Metrics)
	}

	// 3. Sword (outside of body): THUMB prominently in front, 4 fingers wrap behind!
	sw, err := Render(RenderOptions{Preset: PoseSwordHold, Width: 192, Height: 192})
	if err != nil {
		t.Fatalf("Render sword: %v", err)
	}
	if sw.Metrics.ThumbOpaquePixels == 0 {
		t.Fatalf("sword_hold must show thumb in front of hilt, got 0")
	}
	if sw.Metrics.BackOpaquePixels <= sw.Metrics.FrontOpaquePixels {
		t.Fatalf("sword_hold should have larger back layer (palm + 4 fingers wrapping behind), got %+v", sw.Metrics)
	}

	t.Logf("gamepad: %+v\nmic: %+v\nsword: %+v", gp.Metrics, mic.Metrics, sw.Metrics)
}

func TestGamepadMirrorSymmetry(t *testing.T) {
	res, err := Render(RenderOptions{
		Preset: PoseGamepadPlay,
		Width:  256,
		Height: 192,
	})
	if err != nil {
		t.Fatalf("Render gamepad: %v", err)
	}
	leftCount, rightCount, centerCount := 0, 0, 0
	w, h := res.FrontCombined.Bounds().Dx(), res.FrontCombined.Bounds().Dy()
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if res.FrontCombined.NRGBAAt(x, y).A <= 16 {
				continue
			}
			switch {
			case x < int(float64(w)*0.38):
				leftCount++
			case x > int(float64(w)*0.62):
				rightCount++
			case x > int(float64(w)*0.42) && x < int(float64(w)*0.58):
				centerCount++
			}
		}
	}
	if leftCount == 0 || rightCount == 0 {
		t.Fatalf("expected bilateral front grip fingers, got left=%d right=%d", leftCount, rightCount)
	}
	if centerCount != 0 {
		t.Fatalf("expected 0 front finger pixels intruding into gamepad center, got %d", centerCount)
	}
}
