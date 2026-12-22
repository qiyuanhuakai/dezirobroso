package vbridgermouth

import (
	"math"
	"testing"
)

func makeMouthGrid(bounds [4]float64, cols, rows int) [][2]float64 {
	verts := make([][2]float64, 0, cols*rows)
	for r := range rows {
		ty := float64(r) / float64(rows-1)
		y := bounds[1] + ty*(bounds[3]-bounds[1])
		for c := range cols {
			tx := float64(c) / float64(cols-1)
			x := bounds[0] + tx*(bounds[2]-bounds[0])
			verts = append(verts, [2]float64{x, y})
		}
	}
	return verts
}

func TestSynthesizeLipArcDeforms_AllRolesAndGridLength(t *testing.T) {
	opts := DefaultOptions()
	opts.GridCols = 4
	opts.GridRows = 3
	expectedKeys := opts.GridCols * opts.GridRows

	bounds := [4]float64{-40, -16, 40, 16}
	verts := makeMouthGrid(bounds, 5, 3)

	roles := []MouthRole{
		RoleLipUpper,
		RoleLipLower,
		RoleMouthCavity,
		RoleTeethUpper,
		RoleTeethLower,
		RoleTongueBase,
		RoleTongueTip,
		RoleMouthLegacy,
		RoleCheekPuffL,
		RoleCheekPuffR,
	}

	for _, role := range roles {
		deforms := SynthesizeLipArcDeforms(role, verts, bounds, opts)
		if len(deforms) != expectedKeys {
			t.Fatalf("role %s: len(deforms) = %d, want %d (GridCols*GridRows)", role, len(deforms), expectedKeys)
		}

		maxMag := 0.0
		for ki, frame := range deforms {
			if len(frame) != len(verts) {
				t.Fatalf("role %s frame %d: len = %d, want %d", role, ki, len(frame), len(verts))
			}
			for vi, d := range frame {
				if math.IsNaN(float64(d[0])) || math.IsInf(float64(d[0]), 0) ||
					math.IsNaN(float64(d[1])) || math.IsInf(float64(d[1]), 0) {
					t.Fatalf("role %s frame %d vert %d: non-finite offset %v", role, ki, vi, d)
				}
				mag := math.Hypot(float64(d[0]), float64(d[1]))
				if mag > maxMag {
					maxMag = mag
				}
			}
		}
		if maxMag <= 0.1 {
			t.Fatalf("role %s: expected non-zero curved deformation, maxMag = %f", role, maxMag)
		}
	}
}

func TestSynthesizeLipArcDeforms_SmileFrownAndOpenOval(t *testing.T) {
	opts := DefaultOptions() // 3x3: keysX=[-1,0,1], keysY=[0,0.5,1]
	bounds := [4]float64{-40, -16, 40, 16}
	verts := makeMouthGrid(bounds, 5, 3)

	// Upper lip smile vs frown corners (row 0, col 0 = index 0; center = index 2).
	upper := SynthesizeLipArcDeforms(RoleLipUpper, verts, bounds, opts)
	frownClosed := 0*3 + 0 // xi=0 (form=-1), yi=0 (open=0)
	smileClosed := 2*3 + 0 // xi=2 (form=+1), yi=0 (open=0)
	neutralOpen := 1*3 + 2 // xi=1 (form=0), yi=2 (open=1)

	if upper[smileClosed][0][1] >= upper[frownClosed][0][1] {
		t.Fatalf("expected smile corner (%f) higher (-Y) than frown corner (%f)",
			upper[smileClosed][0][1], upper[frownClosed][0][1])
	}
	// On open, upper lip center rises more than corner.
	if upper[neutralOpen][2][1] >= upper[neutralOpen][0][1] {
		t.Fatalf("expected upper lip center (%f) to rise more than corner (%f) on open",
			upper[neutralOpen][2][1], upper[neutralOpen][0][1])
	}

	// Lower lip drops downward (+Y) on open, center more than corner.
	lower := SynthesizeLipArcDeforms(RoleLipLower, verts, bounds, opts)
	if lower[neutralOpen][2][1] <= lower[neutralOpen][0][1] {
		t.Fatalf("expected lower lip center (%f) to drop more than corner (%f) on open",
			lower[neutralOpen][2][1], lower[neutralOpen][0][1])
	}

	// Cheek puff L shifts left (-X), R shifts right (+X).
	centerIdx := 1*5 + 2
	puffL := SynthesizeLipArcDeforms(RoleCheekPuffL, verts, bounds, opts)
	puffR := SynthesizeLipArcDeforms(RoleCheekPuffR, verts, bounds, opts)
	if puffL[smileClosed][centerIdx][0] >= 0 {
		t.Fatalf("expected CheekPuffL to push left (-X), got %v", puffL[smileClosed][centerIdx])
	}
	if puffR[smileClosed][centerIdx][0] <= 0 {
		t.Fatalf("expected CheekPuffR to push right (+X), got %v", puffR[smileClosed][centerIdx])
	}
}
