package jointcap

import (
	"image"
	"image/color"
	"math"
	"testing"
)

func drawCapsuleCylinder(w, h int, x0, y0, x1, y1, radius float64, c color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	vx := x1 - x0
	vy := y1 - y0
	lenSq := vx*vx + vy*vy
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			px := float64(x) + 0.5
			py := float64(y) + 0.5
			t := 0.0
			if lenSq > 0 {
				t = ((px-x0)*vx + (py-y0)*vy) / lenSq
				if t < 0 {
					t = 0
				} else if t > 1 {
					t = 1
				}
			}
			cx := x0 + t*vx
			cy := y0 + t*vy
			if math.Hypot(px-cx, py-cy) <= radius {
				img.SetNRGBA(x, y, c)
			}
		}
	}
	return img
}

func countBleedPixels(img *image.NRGBA) int {
	b := img.Bounds()
	count := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			off := img.PixOffset(x, y)
			if img.Pix[off+3] == 0 && (img.Pix[off] != 0 || img.Pix[off+1] != 0 || img.Pix[off+2] != 0) {
				count++
			}
		}
	}
	return count
}

func TestSplitJointCapsule_VerticalArm(t *testing.T) {
	skin := color.NRGBA{R: 235, G: 196, B: 170, A: 255}
	img := drawCapsuleCylinder(128, 220, 64, 30, 64, 190, 22, skin)

	opts := DefaultOptions()
	opts.Kind = JointElbow
	opts.AutoCenter = true

	res, err := SplitJointCapsule(img, opts)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.ZeroGapVerified {
		t.Fatalf("expected ZeroGapVerified=true on vertical arm cylinder")
	}
	if res.MaxRotationTestedDeg != 90.0 {
		t.Fatalf("expected MaxRotationTestedDeg=90.0, got %v", res.MaxRotationTestedDeg)
	}
	if math.Abs(res.AxisDir[1]) < 0.98 {
		t.Fatalf("expected near-vertical AxisDir, got %v", res.AxisDir)
	}
	if math.Abs(res.JointCenter[0]-64) > 1.5 || math.Abs(res.JointCenter[1]-110) > 1.5 {
		t.Fatalf("unexpected auto-center %v", res.JointCenter)
	}
	if res.ProximalBounds.Empty() || res.DistalBounds.Empty() {
		t.Fatalf("expected non-empty proximal and distal bounds")
	}
	if res.Crease == nil || res.CreaseBounds.Empty() {
		t.Fatalf("expected crease layer to be generated with non-empty bounds")
	}
	if countBleedPixels(res.Proximal) == 0 || countBleedPixels(res.Distal) == 0 {
		t.Fatalf("expected non-empty RGB alpha bleed margin pixels on both halves")
	}
}

func TestSplitJointCapsule_DiagonalSleeve(t *testing.T) {
	sleeve := color.NRGBA{R: 92, G: 118, B: 168, A: 255}
	img := drawCapsuleCylinder(220, 220, 40, 40, 180, 180, 24, sleeve)

	opts := DefaultOptions()
	opts.Kind = JointShoulder
	opts.AutoCenter = true

	res, err := SplitJointCapsule(img, opts)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.ZeroGapVerified {
		t.Fatalf("expected ZeroGapVerified=true on diagonal sleeve")
	}
	expected := math.Sqrt2 / 2
	if math.Abs(math.Abs(res.AxisDir[0])-expected) > 0.08 || math.Abs(math.Abs(res.AxisDir[1])-expected) > 0.08 {
		t.Fatalf("expected ~45deg AxisDir, got %v", res.AxisDir)
	}
	if res.Crease == nil || res.CreaseBounds.Empty() {
		t.Fatalf("expected non-empty crease on diagonal sleeve")
	}
}

func TestSplitJointCapsule_ThinFinger(t *testing.T) {
	skin := color.NRGBA{R: 240, G: 205, B: 185, A: 255}
	img := drawCapsuleCylinder(64, 140, 32, 20, 32, 120, 6, skin)

	opts := DefaultOptions()
	opts.Kind = JointFinger
	opts.AutoCenter = true
	opts.BleedMarginPx = 3

	res, err := SplitJointCapsule(img, opts)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.ZeroGapVerified {
		t.Fatalf("expected ZeroGapVerified=true on thin finger")
	}
	if res.LimbWidthPx < 10 || res.LimbWidthPx > 16 {
		t.Fatalf("unexpected finger LimbWidthPx: %v", res.LimbWidthPx)
	}
	if res.RadiusPx <= 0 {
		t.Fatalf("expected positive RadiusPx, got %v", res.RadiusPx)
	}
	if countBleedPixels(res.Proximal) == 0 || countBleedPixels(res.Distal) == 0 {
		t.Fatalf("expected bleed margin pixels on thin finger")
	}
}

func TestSplitJointCapsule_ExplicitJointCenterAndCreaseDisabled(t *testing.T) {
	colorLeg := color.NRGBA{R: 180, G: 130, B: 120, A: 255}
	img := drawCapsuleCylinder(120, 220, 60, 20, 60, 200, 20, colorLeg)

	opts := DefaultOptions()
	opts.Kind = JointKnee
	opts.AutoCenter = false
	opts.JointCenter = [2]float64{60, 140}
	opts.GenerateCrease = false

	res, err := SplitJointCapsule(img, opts)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.JointCenter != [2]float64{60, 140} {
		t.Fatalf("expected explicit JointCenter [60 140], got %v", res.JointCenter)
	}
	if res.Crease != nil {
		t.Fatalf("expected nil Crease when GenerateCrease=false")
	}
	if !res.CreaseBounds.Empty() {
		t.Fatalf("expected empty CreaseBounds when GenerateCrease=false")
	}
	if !res.ZeroGapVerified {
		t.Fatalf("expected ZeroGapVerified=true at explicit knee center")
	}
}

func TestSplitJointCapsule_OverlapRatioClampingAndSubImage(t *testing.T) {
	skin := color.NRGBA{R: 220, G: 180, B: 155, A: 255}
	full := drawCapsuleCylinder(200, 260, 110, 60, 110, 210, 18, skin)
	sub := full.SubImage(image.Rect(60, 30, 170, 240)).(*image.NRGBA)

	opts := DefaultOptions()
	opts.OverlapRatio = 2.0 // should clamp to 0.95
	opts.AutoCenter = true

	res, err := SplitJointCapsule(sub, opts)
	if err != nil {
		t.Fatalf("unexpected error on SubImage: %v", err)
	}
	if res.OverlapRatio != 0.95 {
		t.Fatalf("expected OverlapRatio clamped to 0.95, got %v", res.OverlapRatio)
	}
	if res.Proximal.Bounds() != sub.Bounds() || res.Distal.Bounds() != sub.Bounds() {
		t.Fatalf("expected output bounds to match SubImage bounds %v", sub.Bounds())
	}
	if !res.ZeroGapVerified {
		t.Fatalf("expected ZeroGapVerified=true on SubImage")
	}

	opts.OverlapRatio = 0.1 // should clamp to 0.35
	resLow, err := SplitJointCapsule(sub, opts)
	if err != nil {
		t.Fatalf("unexpected error on low overlap: %v", err)
	}
	if resLow.OverlapRatio != 0.35 {
		t.Fatalf("expected OverlapRatio clamped to 0.35, got %v", resLow.OverlapRatio)
	}
}

func TestSplitJointCapsule_Errors(t *testing.T) {
	if _, err := SplitJointCapsule(nil, DefaultOptions()); err == nil {
		t.Fatal("expected error for nil image")
	}
	empty := image.NewNRGBA(image.Rectangle{})
	if _, err := SplitJointCapsule(empty, DefaultOptions()); err == nil {
		t.Fatal("expected error for empty image")
	}
	transparent := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	if _, err := SplitJointCapsule(transparent, DefaultOptions()); err == nil {
		t.Fatal("expected error for fully transparent image")
	}
}
