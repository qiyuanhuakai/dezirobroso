package handrig

import (
	"math"
	"testing"

	"dezirobroso/internal/skeleton"
)

func testHandBones() []skeleton.Bone {
	return []skeleton.Bone{
		{Name: "Wrist", Parent: "", X: 100, Y: 200, ScaleX: 1, ScaleY: 1, Length: 0},
		{Name: "IndexRoot", Parent: "Wrist", X: -12, Y: -24, ScaleX: 1, ScaleY: 1, Length: 30},
		{Name: "IndexMid", Parent: "IndexRoot", X: 0, Y: -30, ScaleX: 1, ScaleY: 1, Length: 24},
		{Name: "ThumbRoot", Parent: "Wrist", X: -26, Y: -10, ScaleX: 1, ScaleY: 1, Length: 22},
		{Name: "ThumbMid", Parent: "ThumbRoot", X: -14, Y: -18, ScaleX: 1, ScaleY: 1, Length: 18},
	}
}

func makeVerticalFingerGrid(minX, minY, maxX, maxY float64, cols, rows int) [][2]float64 {
	verts := make([][2]float64, 0, cols*rows)
	for r := range rows {
		ty := float64(r) / float64(rows-1)
		y := maxY - ty*(maxY-minY) // row 0 is root (maxY), last row is tip (minY)
		for c := range cols {
			tx := float64(c) / float64(cols-1)
			x := minX + tx*(maxX-minX)
			verts = append(verts, [2]float64{x, y})
		}
	}
	return verts
}

func TestBuildFingerSkinWeights_NormalizedAndPinnedRoot(t *testing.T) {
	bones := testHandBones()
	verts := makeVerticalFingerGrid(82, 122, 94, 176, 3, 6)

	skin := BuildFingerSkinWeights(verts, bones, "index_prox")
	if skin == nil || len(skin.Vertices) != len(verts) {
		t.Fatalf("expected %d weighted vertices, got %v", len(verts), skin)
	}

	for vi, inf := range skin.Vertices {
		if len(inf.Weights) == 0 {
			t.Fatalf("vertex %d has no weights", vi)
		}
		var sum float64
		for _, w := range inf.Weights {
			if math.IsNaN(w.Weight) || math.IsInf(w.Weight, 0) || w.Weight < 0 {
				t.Fatalf("vertex %d has invalid weight %+v", vi, w)
			}
			sum += w.Weight
		}
		if math.Abs(sum-1.0) > 1e-6 {
			t.Fatalf("vertex %d weight sum = %f, want 1.0", vi, sum)
		}
	}

	// Root row (row 0, indices 0..2) must be pinned strictly to Wrist.
	for i := range 3 {
		ws := skin.Vertices[i].Weights
		if len(ws) != 1 || ws[0].Bone != "Wrist" || math.Abs(ws[0].Weight-1.0) > 1e-6 {
			t.Fatalf("root vertex %d = %+v, want strictly Wrist=1.0", i, ws)
		}
	}

	// Tip row (last 3 vertices) must favor IndexMid.
	for i := len(verts) - 3; i < len(verts); i++ {
		var distW float64
		for _, w := range skin.Vertices[i].Weights {
			if w.Bone == "IndexMid" {
				distW = w.Weight
			}
		}
		if distW < 0.99 {
			t.Fatalf("tip vertex %d IndexMid weight = %f, want ~1.0", i, distW)
		}
	}
}

func TestBuildFingerSkinWeights_DistalAndFallback(t *testing.T) {
	bones := testHandBones()
	verts := makeVerticalFingerGrid(82, 122, 94, 150, 2, 4)

	// Distal segment pins root to IndexRoot and tip to IndexMid.
	distSkin := BuildFingerSkinWeights(verts, bones, "index_dist")
	if ws := distSkin.Vertices[0].Weights; len(ws) != 1 || ws[0].Bone != "IndexRoot" || math.Abs(ws[0].Weight-1.0) > 1e-6 {
		t.Fatalf("distal root vertex = %+v, want IndexRoot=1.0", ws)
	}
	if ws := distSkin.Vertices[len(verts)-1].Weights; len(ws) != 1 || ws[0].Bone != "IndexMid" || math.Abs(ws[0].Weight-1.0) > 1e-6 {
		t.Fatalf("distal tip vertex = %+v, want IndexMid=1.0", ws)
	}

	// Palm / unknown role falls back to Wrist=1.0.
	palmSkin := BuildFingerSkinWeights(verts, bones, "palm")
	for vi, inf := range palmSkin.Vertices {
		if len(inf.Weights) != 1 || inf.Weights[0].Bone != "Wrist" || math.Abs(inf.Weights[0].Weight-1.0) > 1e-6 {
			t.Fatalf("palm fallback vertex %d = %+v, want Wrist=1.0", vi, inf.Weights)
		}
	}

	// Unmatched finger bone falls back to Wrist without panicking.
	tierABones := []skeleton.Bone{{Name: "Wrist", ScaleX: 1, ScaleY: 1}}
	fallbackSkin := BuildFingerSkinWeights(verts, tierABones, "pinky_prox")
	if len(fallbackSkin.Vertices) != len(verts) || fallbackSkin.Vertices[0].Weights[0].Bone != "Wrist" {
		t.Fatalf("expected Wrist fallback for Tier A bones, got %+v", fallbackSkin.Vertices[0].Weights)
	}
}

func TestSynthesizeFingerCurlDeforms_PinnedRootAndQuadraticArc(t *testing.T) {
	bounds := [4]float64{82, 122, 94, 176}
	verts := makeVerticalFingerGrid(82, 122, 94, 176, 3, 5)
	keys := []float32{0, 0.5, 1.0}

	deforms := SynthesizeFingerCurlDeforms(verts, bounds, 78.0, keys)
	if len(deforms) != len(keys) {
		t.Fatalf("len(deforms) = %d, want %d", len(deforms), len(keys))
	}

	for ki, frame := range deforms {
		if len(frame) != len(verts) {
			t.Fatalf("frame %d len = %d, want %d", ki, len(frame), len(verts))
		}
		for vi, d := range frame {
			if math.IsNaN(float64(d[0])) || math.IsInf(float64(d[0]), 0) ||
				math.IsNaN(float64(d[1])) || math.IsInf(float64(d[1]), 0) {
				t.Fatalf("frame %d vert %d has non-finite offset %v", ki, vi, d)
			}
		}
		// Proximal root row (indices 0..2) must remain strictly pinned at [0, 0].
		for i := range 3 {
			if frame[i][0] != 0 || frame[i][1] != 0 {
				t.Fatalf("frame %d root vertex %d moved: %v", ki, i, frame[i])
			}
		}
	}

	// Key 0 (extended) must be zero everywhere.
	for vi, d := range deforms[0] {
		if d[0] != 0 || d[1] != 0 {
			t.Fatalf("extended key 0 vertex %d = %v, want [0,0]", vi, d)
		}
	}

	// Key 1 (full curl) must produce non-zero curved deflection increasing smoothly toward tip.
	midIdx := 2*3 + 1
	tipIdx := 4*3 + 1
	midMag := math.Hypot(float64(deforms[2][midIdx][0]), float64(deforms[2][midIdx][1]))
	tipMag := math.Hypot(float64(deforms[2][tipIdx][0]), float64(deforms[2][tipIdx][1]))
	if midMag <= 0.01 || tipMag <= midMag*2.0 {
		t.Fatalf("expected quadratic growth from mid (%f) to tip (%f)", midMag, tipMag)
	}
	if deforms[2][tipIdx][1] <= 0 {
		t.Fatalf("expected downward (+Y) curl deflection at tip, got %v", deforms[2][tipIdx])
	}

	// Guard against NaN key and degenerate bounds.
	nanDeforms := SynthesizeFingerCurlDeforms(verts, [4]float64{10, 10, 10, 10}, math.NaN(), []float32{float32(math.NaN())})
	if len(nanDeforms) != 1 || nanDeforms[0][tipIdx] != ([2]float32{0, 0}) {
		t.Fatalf("expected zero safe output for degenerate/NaN input, got %+v", nanDeforms)
	}
}
