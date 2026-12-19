package inochi

import (
	"image"
	"image/color"
	"testing"
)

func drawBox(img *image.NRGBA, x0, y0, x1, y1 int, col color.NRGBA) {
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			img.SetNRGBA(x, y, col)
		}
	}
}

func TestTransitionAuditCatchesPopAndDoubleContour(t *testing.T) {
	w, h := 120, 120
	crop := image.Rect(0, 0, w, h)

	// 1. Smooth sliding bar -> should PASS with low pop_ratio & edge_inflation ~1.0!
	smooth := make([]*image.NRGBA, 12)
	for i := range smooth {
		im := image.NewNRGBA(crop)
		drawBox(im, 20+i*4, 30, 50+i*4, 90, color.NRGBA{240, 210, 200, 255})
		smooth[i] = im
	}
	repSmooth, err := AuditTransitionImages(smooth, crop, "")
	if err != nil {
		t.Fatal(err)
	}
	if repSmooth.Status != "pass" {
		t.Fatalf("expected smooth slide to PASS, got %s (pop=%.2f, infl=%.2f, findings=%+v)",
			repSmooth.Status, repSmooth.PopRatio, repSmooth.PeakEdgeInflation, repSmooth.Findings)
	}

	// 2. Double-contour crossfade (two offset bars visible simultaneously at midpoint!) -> must catch DOUBLE_CONTOUR!
	ghost := make([]*image.NRGBA, 11)
	for i := range ghost {
		im := image.NewNRGBA(crop)
		if i <= 6 {
			drawBox(im, 15, 30, 45, 90, color.NRGBA{240, 210, 200, 255})
		}
		if i >= 4 {
			drawBox(im, 70, 30, 100, 90, color.NRGBA{240, 210, 200, 255})
		}
		ghost[i] = im
	}
	repGhost, err := AuditTransitionImages(ghost, crop, "")
	if err != nil {
		t.Fatal(err)
	}
	if repGhost.Status == "pass" || repGhost.PeakEdgeInflation < 1.5 {
		t.Fatalf("expected double-contour crossfade to FAIL with edge inflation >1.5, got status=%s infl=%.2f",
			repGhost.Status, repGhost.PeakEdgeInflation)
	}

	// 3. Additive double-limb (old limb never disappears while a second limb appears -> sleeve clipping!)
	dbl := make([]*image.NRGBA, 8)
	for i := range dbl {
		im := image.NewNRGBA(crop)
		drawBox(im, 20, 20, 50, 100, color.NRGBA{240, 210, 200, 255}) // unhidden old sleeve!
		if i >= 4 {
			drawBox(im, 55, 20, 85, 95, color.NRGBA{255, 225, 210, 255}) // new bent limb shoots out beside it!
		}
		dbl[i] = im
	}
	repDbl, err := AuditTransitionImages(dbl, crop, "")
	if err != nil {
		t.Fatal(err)
	}
	foundAdd := false
	for _, f := range repDbl.Findings {
		if f.Code == "FAIL_ADDITIVE_DOUBLE_LIMB" {
			foundAdd = true
		}
	}
	if !foundAdd {
		t.Fatalf("expected FAIL_ADDITIVE_DOUBLE_LIMB, got findings=%+v", repDbl.Findings)
	}

	// 4. Limb thickness mismatch (30px old arm replaced by skinny 12px arm!)
	skinny := make([]*image.NRGBA, 8)
	for i := range skinny {
		im := image.NewNRGBA(crop)
		if i < 4 {
			drawBox(im, 15, 20, 47, 100, color.NRGBA{240, 210, 200, 255}) // 32px thick old arm
		} else {
			drawBox(im, 70, 20, 82, 100, color.NRGBA{240, 210, 200, 255}) // 12px skinny swapped arm
		}
		skinny[i] = im
	}
	repSkinny, err := AuditTransitionImages(skinny, crop, "")
	if err != nil {
		t.Fatal(err)
	}
	foundThick := false
	for _, f := range repSkinny.Findings {
		if f.Code == "FAIL_LIMB_THICKNESS_MISMATCH" {
			foundThick = true
		}
	}
	if !foundThick {
		t.Fatalf("expected FAIL_LIMB_THICKNESS_MISMATCH, got thickR=%.2f findings=%+v", repSkinny.EndpointThicknessRatio, repSkinny.Findings)
	}
}

func TestSDKMotionAuditCatchesClampPlateau(t *testing.T) {
	// Simulate 40 frames where driver moves continuously but hair tip hits hard clamp wall at 40px for 12 frames.
	poses := make([]Pose, 40)
	sp := &sampledPart{
		node:  &Node{ID: 7, Name: "rear-left"},
		tipDX: make([]float64, 40),
		tipDY: make([]float64, 40),
	}
	for i := range poses {
		poses[i] = Pose{"HeadYaw": Pair{float32(i) / 39.0, 0}}
		if i < 14 {
			sp.tipDX[i] = float64(i) * 3.0
		} else if i < 28 {
			sp.tipDX[i] = 40.0 // flat hard-clamp plateau!
		} else {
			sp.tipDX[i] = 40.0 - float64(i-27)*3.0
		}
	}
	findings := auditSDKMotionTrajectories(map[uint32]*sampledPart{7: sp}, poses)
	found := false
	for _, f := range findings {
		if f.Code == "FAIL_PHYSICS_CLAMP_PLATEAU" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected FAIL_PHYSICS_CLAMP_PLATEAU, got %+v", findings)
	}
}
