package motionpreview

import (
	"context"
	"image"
	"testing"
	"time"

	"dezirobroso/internal/inochi"
)

func TestParseCanvasSpec(t *testing.T) {
	for _, tc := range []struct {
		spec    string
		w, h    int
		wantErr bool
	}{
		{"1200x900", 1200, 900, false},
		{" 1200 X 900 ", 1200, 900, false},
		{"1200", 0, 0, true},
		{"1200x", 0, 0, true},
		{"0x900", 0, 0, true},
		{"axb", 0, 0, true},
	} {
		w, h, err := ParseCanvasSpec(tc.spec)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("ParseCanvasSpec(%q) = %d,%d, want an error", tc.spec, w, h)
			}
			continue
		}
		if err != nil || w != tc.w || h != tc.h {
			t.Fatalf("ParseCanvasSpec(%q) = %d,%d,%v, want %d,%d,nil", tc.spec, w, h, err, tc.w, tc.h)
		}
	}
}

func TestBlendFrames(t *testing.T) {
	if got := BlendFrames(500*time.Millisecond, 30); got != 15 {
		t.Fatalf("BlendFrames(500ms, 30) = %d, want 15", got)
	}
	if got := BlendFrames(0, 30); got != 0 {
		t.Fatalf("BlendFrames(0, 30) = %d, want 0", got)
	}
	if got := BlendFrames(time.Second, 0); got != 0 {
		t.Fatalf("BlendFrames(1s, 0) = %d, want 0", got)
	}
}

func TestLerpPoseKeepsMissingKeys(t *testing.T) {
	from := inochi.Pose{"a": {0, 0}, "b": {0, 5}}
	to := inochi.Pose{"a": {1, 0}, "c": {2, 0}}
	got := lerpPose(from, to, 0.5)
	if got["a"] != (inochi.Pair{0.5, 0}) {
		t.Fatalf("a = %v, want {0.5 0}", got["a"])
	}
	if got["b"] != (inochi.Pair{0, 5}) {
		t.Fatalf("b = %v, want {0 5}", got["b"])
	}
	if got["c"] != (inochi.Pair{2, 0}) {
		t.Fatalf("c = %v, want {2 0}", got["c"])
	}
}

// Build must reject bad options before it touches the filesystem, so a caller
// that mistypes a flag never gets as far as loading a model.
func TestBuildRejectsBadOptions(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		o    Options
	}{
		{"no model", Options{FPS: 30}},
		{"fps too low", Options{Model: "x.inp", FPS: 0}},
		{"fps too high", Options{Model: "x.inp", FPS: 121}},
		{"negative duration", Options{Model: "x.inp", FPS: 30, Duration: -time.Second}},
		{"half canvas", Options{Model: "x.inp", FPS: 30, CanvasW: 100}},
		{"negative blend", Options{Model: "x.inp", FPS: 30, Blend: -1}},
	} {
		if _, err := Build(ctx, tc.o); err == nil {
			t.Fatalf("%s: Build returned no error", tc.name)
		}
	}
}

func TestCompositeClipsToCanvasRect(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for i := 0; i < 4; i++ {
		src.Pix[i*4+0] = 200
		src.Pix[i*4+3] = 255
	}
	dst := make([]byte, 4*4*4)
	matte := [3]uint8{10, 20, 30}
	compositePremulOverMatte(dst, 4, 4, src, 1, 1, matte)
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			o := (y*4 + x) * 4
			want := matte
			if x >= 1 && x < 3 && y >= 1 && y < 3 {
				want = [3]uint8{200, 0, 0}
			}
			if dst[o] != want[0] || dst[o+1] != want[1] || dst[o+2] != want[2] || dst[o+3] != 255 {
				t.Fatalf("pixel (%d,%d) = %v, want %v", x, y, dst[o:o+4], want)
			}
		}
	}
}

func TestCompositeFlattensTranslucentPixels(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 1, 1))
	// Half-transparent white, premultiplied: 128 out of 255.
	src.Pix[0], src.Pix[1], src.Pix[2], src.Pix[3] = 128, 128, 128, 128
	dst := make([]byte, 4)
	compositePremulOverMatte(dst, 1, 1, src, 0, 0, [3]uint8{0, 0, 0})
	if dst[0] != 128 || dst[3] != 255 {
		t.Fatalf("pixel = %v, want [128 128 128 255]", dst)
	}
}

func TestCompositeIgnoresShortBuffer(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 2, 2))
	dst := make([]byte, 8)
	compositePremulOverMatte(dst, 4, 4, src, 0, 0, [3]uint8{1, 2, 3})
	for _, b := range dst {
		if b != 0 {
			t.Fatalf("dst = %v, want it untouched", dst)
		}
	}
}
