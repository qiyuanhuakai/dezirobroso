package jellyeye

import (
	"math"
	"testing"
)

func makeLashStrip(minX, y, maxX float64, count int) [][2]float64 {
	verts := make([][2]float64, count)
	for i := range count {
		t := float64(i) / float64(count-1)
		verts[i] = [2]float64{minX + t*(maxX-minX), y}
	}
	return verts
}

func TestSynthesizeWaveLashDeforms_PhaseOrdering(t *testing.T) {
	opts := DefaultOptions()
	opts.WavePhaseLag = 0.18
	bounds := [4]float64{0, 0, 60, 24}
	verts := makeLashStrip(0, 8, 60, 5)
	keys := []float32{0.0, 0.5, 1.0} // 0 = closed, 1 = open

	inner := SynthesizeWaveLashDeforms(RoleLashUpperInner, verts, bounds, keys, opts)
	mid := SynthesizeWaveLashDeforms(RoleLashUpperMid, verts, bounds, keys, opts)
	outer := SynthesizeWaveLashDeforms(RoleLashUpperOuter, verts, bounds, keys, opts)

	// At mid-blink (key=0.5, index 1), inner closes ahead of mid ahead of outer:
	// downward displacement magnitude inner > mid > outer.
	centerIdx := 2
	dInner := inner[1][centerIdx][1]
	dMid := mid[1][centerIdx][1]
	dOuter := outer[1][centerIdx][1]
	if !(dInner > dMid && dMid > dOuter && dOuter > 0) {
		t.Fatalf("expected inner (%f) > mid (%f) > outer (%f) > 0 at mid-blink", dInner, dMid, dOuter)
	}

	// At fully open (key=1.0, index 2), all offsets are zero.
	for vi := range verts {
		if inner[2][vi] != ([2]float32{0, 0}) || mid[2][vi] != ([2]float32{0, 0}) || outer[2][vi] != ([2]float32{0, 0}) {
			t.Fatalf("expected zero deformation when open at vertex %d", vi)
		}
	}

	// At fully closed (key=0.0, index 0), center curves downward more than corners (crescent arc).
	if !(inner[0][centerIdx][1] > inner[0][0][1] && inner[0][centerIdx][1] > inner[0][4][1]) {
		t.Fatalf("expected crescent arc peak at center, got %v", inner[0])
	}
}

func TestSynthesizeWaveLashDeforms_RolesAndFiniteValues(t *testing.T) {
	opts := DefaultOptions()
	bounds := [4]float64{0, 0, 60, 24}
	verts := makeLashStrip(0, 12, 60, 5)
	keys := []float32{0.0, 0.25, 0.5, 0.75, 1.0}

	upper := SynthesizeWaveLashDeforms(RoleLashUpper, verts, bounds, keys, opts)
	lower := SynthesizeWaveLashDeforms(RoleLashLower, verts, bounds, keys, opts)
	crease := SynthesizeWaveLashDeforms(RoleEyelidCrease, verts, bounds, keys, opts)
	aegyo := SynthesizeWaveLashDeforms(RoleAegyoSal, verts, bounds, keys, opts)

	// Continuous upper lash inner corner closes earlier than outer corner at mid-blink.
	if !(upper[2][0][1] > upper[2][4][1]) {
		t.Fatalf("expected RoleLashUpper inner (%f) > outer (%f) at mid-blink", upper[2][0][1], upper[2][4][1])
	}
	// Lower lash lifts upward (-Y) on close.
	if lower[0][2][1] >= 0 {
		t.Fatalf("expected RoleLashLower to lift upward (-Y) on close, got %v", lower[0][2])
	}
	// Eyelid crease bends downward (+Y) on close.
	if crease[0][2][1] <= 0 {
		t.Fatalf("expected RoleEyelidCrease to bend downward (+Y) on close, got %v", crease[0][2])
	}
	// Aegyo-sal lifts gently upward (-Y) on close.
	if aegyo[0][2][1] >= 0 {
		t.Fatalf("expected RoleAegyoSal to lift upward (-Y) on close, got %v", aegyo[0][2])
	}

	// Verify zero NaN/Inf across all outputs including NaN key input.
	for _, set := range [][][][2]float32{upper, lower, crease, aegyo} {
		for ki, frame := range set {
			for vi, d := range frame {
				if math.IsNaN(float64(d[0])) || math.IsInf(float64(d[0]), 0) ||
					math.IsNaN(float64(d[1])) || math.IsInf(float64(d[1]), 0) {
					t.Fatalf("non-finite offset at key %d vert %d: %v", ki, vi, d)
				}
			}
		}
	}

	nanOut := SynthesizeWaveLashDeforms(RoleLashUpper, verts, bounds, []float32{float32(math.NaN())}, opts)
	if len(nanOut) != 1 || nanOut[0][2] != ([2]float32{0, 0}) {
		t.Fatalf("expected safe zero offset on NaN key, got %+v", nanOut)
	}
}
