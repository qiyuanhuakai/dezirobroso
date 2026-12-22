package rigmirror

import (
	"math"
	"testing"
)

func signedArea(xy []float64, a, b, c int) float64 {
	x1, y1 := xy[a*2], xy[a*2+1]
	x2, y2 := xy[b*2], xy[b*2+1]
	x3, y3 := xy[c*2], xy[c*2+1]
	return 0.5 * ((x2-x1)*(y3-y1) - (x3-x1)*(y2-y1))
}

func TestDefaultOptions(t *testing.T) {
	opts := DefaultOptions()
	if opts.Direction != DirLeftToRight {
		t.Fatalf("expected DirLeftToRight, got %q", opts.Direction)
	}
	if math.Abs(opts.DetuneRatio-0.12) > 1e-9 {
		t.Fatalf("expected DetuneRatio 0.12, got %v", opts.DetuneRatio)
	}
}

func TestMatchSymmetricPairs_ExplicitAndNamesAndCentroid(t *testing.T) {
	parts := []PartMeta{
		{ID: "p1", Name: "custom_alpha", CenterX: 100},
		{ID: "p2", Name: "custom_beta", CenterX: 900},
		{ID: "e_l", Name: "eye_l", CenterX: 350},
		{ID: "e_r", Name: "eye_r", CenterX: 650},
		{ID: "b_l", Name: "brow-left", CenterX: 340},
		{ID: "b_r", Name: "brow-right", CenterX: 660},
		{ID: "h_l", Name: "Left Side Hair", CenterX: 250},
		{ID: "h_r", Name: "Right Side Hair", CenterX: 750},
		{ID: "c_l", Name: "左耳", CenterX: 200},
		{ID: "c_r", Name: "右耳", CenterX: 800},
		{ID: "m_l", Name: "ribbon_a", CenterX: 150},
		{ID: "m_r", Name: "ribbon_b", CenterX: 848},
		{ID: "mid", Name: "nose", CenterX: 500},
	}

	opts := Options{
		Direction:     DirLeftToRight,
		CanvasWidth:   1000,
		ExplicitPairs: map[string]string{"p1": "p2"},
	}

	pairs := MatchSymmetricPairs(parts, opts)
	if len(pairs) != 6 {
		t.Fatalf("expected 6 pairs, got %d: %+v", len(pairs), pairs)
	}

	byKey := make(map[string]MirrorPair)
	for _, p := range pairs {
		byKey[p.SourceID+"->"+p.TargetID] = p
	}

	checks := []struct {
		key    string
		method string
	}{
		{"p1->p2", "explicit"},
		{"e_l->e_r", "name_match"},
		{"b_l->b_r", "name_match"},
		{"h_l->h_r", "name_match"},
		{"c_l->c_r", "name_match"},
		{"m_l->m_r", "centroid_mirror"},
	}
	for _, tc := range checks {
		got, ok := byKey[tc.key]
		if !ok {
			t.Errorf("missing expected pair %s in %+v", tc.key, pairs)
			continue
		}
		if got.Method != tc.method {
			t.Errorf("pair %s method = %q, want %q", tc.key, got.Method, tc.method)
		}
	}
}

func TestMatchSymmetricPairs_RightToLeft(t *testing.T) {
	parts := []PartMeta{
		{ID: "l_eye", Name: "左目", CenterX: 350},
		{ID: "r_eye", Name: "右目", CenterX: 650},
		{ID: "l_acc", Name: "acc_one", CenterX: 120},
		{ID: "r_acc", Name: "acc_two", CenterX: 880},
	}
	pairs := MatchSymmetricPairs(parts, Options{
		Direction:   DirRightToLeft,
		CanvasWidth: 1000,
	})
	if len(pairs) != 2 {
		t.Fatalf("expected 2 pairs, got %d: %+v", len(pairs), pairs)
	}
	if pairs[0].SourceID != "r_eye" || pairs[0].TargetID != "l_eye" || pairs[0].Method != "name_match" {
		t.Errorf("unexpected name pair: %+v", pairs[0])
	}
	if pairs[1].SourceID != "r_acc" || pairs[1].TargetID != "l_acc" || pairs[1].Method != "centroid_mirror" {
		t.Errorf("unexpected centroid pair: %+v", pairs[1])
	}
}

func TestMirrorTopology_PreservesNegativeSignedArea(t *testing.T) {
	// Two triangles forming a quad, explicitly oriented with strictly negative signed area.
	xy := []float64{
		0.1, 0.1, // 0
		0.4, 0.1, // 1
		0.4, 0.5, // 2
		0.1, 0.5, // 3
	}
	uv := []float64{
		0.1, 0.1,
		0.4, 0.1,
		0.4, 0.5,
		0.1, 0.5,
	}
	// Winding (0,2,1) and (0,3,2) have negative signed area in standard coords.
	idx := []int{0, 2, 1, 0, 3, 2}

	for tri := 0; tri < len(idx); tri += 3 {
		a := signedArea(xy, idx[tri], idx[tri+1], idx[tri+2])
		if a >= 0 {
			t.Fatalf("test setup error: triangle %d area = %v, expected < 0", tri/3, a)
		}
	}

	mXY, mUV, mIdx, err := MirrorTopology(xy, uv, idx)
	if err != nil {
		t.Fatalf("MirrorTopology failed: %v", err)
	}

	// Verify X mirrored on both xy and uv.
	for i := 0; i < len(xy); i += 2 {
		if math.Abs(mXY[i]-(1.0-xy[i])) > 1e-12 || mXY[i+1] != xy[i+1] {
			t.Errorf("vertex %d xy mismatch: got (%v,%v)", i/2, mXY[i], mXY[i+1])
		}
		if math.Abs(mUV[i]-(1.0-uv[i])) > 1e-12 || mUV[i+1] != uv[i+1] {
			t.Errorf("vertex %d uv mismatch: got (%v,%v)", i/2, mUV[i], mUV[i+1])
		}
	}

	// Verify every mirrored triangle keeps strictly negative signed area and exact magnitude.
	for tri := 0; tri < len(mIdx); tri += 3 {
		origArea := signedArea(xy, idx[tri], idx[tri+1], idx[tri+2])
		mirArea := signedArea(mXY, mIdx[tri], mIdx[tri+1], mIdx[tri+2])
		if mirArea >= 0 {
			t.Errorf("mirrored triangle %d area = %v, want < 0", tri/3, mirArea)
		}
		if math.Abs(mirArea-origArea) > 1e-12 {
			t.Errorf("mirrored triangle %d area = %v, want %v", tri/3, mirArea, origArea)
		}
	}

	// Mutating original slices must not affect returned slices.
	xy[0] = 99
	uv[0] = 99
	idx[0] = 99
	if mXY[0] == 99 || mUV[0] == 99 || mIdx[0] == 99 {
		t.Fatal("MirrorTopology returned aliased slices")
	}
}

func TestMirrorTopology_ValidationErrors(t *testing.T) {
	cases := []struct {
		name string
		xy   []float64
		uv   []float64
		idx  []int
	}{
		{"odd xy", []float64{0, 0, 1}, []float64{0, 0, 1}, []int{0, 0, 0}},
		{"odd uv", []float64{0, 0}, []float64{0}, []int{}},
		{"xy uv mismatch", []float64{0, 0, 1, 0}, []float64{0, 0}, []int{}},
		{"bad index count", []float64{0, 0, 1, 0, 0, 1}, []float64{0, 0, 1, 0, 0, 1}, []int{0, 1}},
		{"index negative", []float64{0, 0, 1, 0, 0, 1}, []float64{0, 0, 1, 0, 0, 1}, []int{-1, 1, 2}},
		{"index overflow", []float64{0, 0, 1, 0, 0, 1}, []float64{0, 0, 1, 0, 0, 1}, []int{0, 1, 3}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, _, err := MirrorTopology(tc.xy, tc.uv, tc.idx); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}

func TestMirrorDeformations_EqualAndMismatched(t *testing.T) {
	// Equal vertex count.
	srcVerts := [][2]float64{{0.1, 0.2}, {0.3, 0.2}, {0.2, 0.5}}
	dstVerts := [][2]float64{{0.9, 0.2}, {0.7, 0.2}, {0.8, 0.5}}
	srcOffsets := [][][2]float32{
		{{2.0, 3.0}, {-1.5, 0.0}, {0.0, -4.0}},
	}

	got := MirrorDeformations(srcVerts, dstVerts, srcOffsets, true)
	if len(got) != 1 || len(got[0]) != 3 {
		t.Fatalf("unexpected shape: %+v", got)
	}
	if got[0][0] != [2]float32{-2.0, 3.0} || got[0][1] != [2]float32{1.5, 0.0} || got[0][2] != [2]float32{0.0, -4.0} {
		t.Fatalf("unexpected mirrored equal offsets: %+v", got[0])
	}
	// Verify no aliasing.
	srcOffsets[0][0][0] = 999
	if got[0][0][0] == 999 {
		t.Fatal("returned slice aliases srcOffsets")
	}

	// Mismatched vertex count (3 src -> 2 dst).
	srcOffsets2 := [][][2]float32{
		{{10.0, 1.0}, {20.0, 2.0}, {30.0, 3.0}},
	}
	dstShort := [][2]float64{{0.88, 0.2}, {0.72, 0.2}} // mirrors of src[0] (0.1->0.9) and src[1] (0.3->0.7)
	gotNN := MirrorDeformations(srcVerts, dstShort, srcOffsets2, true)
	if len(gotNN) != 1 || len(gotNN[0]) != 2 {
		t.Fatalf("unexpected NN shape: %+v", gotNN)
	}
	if gotNN[0][0] != [2]float32{-10.0, 1.0} {
		t.Errorf("dst[0] matched wrong vertex: got %+v, want {-10, 1}", gotNN[0][0])
	}
	if gotNN[0][1] != [2]float32{-20.0, 2.0} {
		t.Errorf("dst[1] matched wrong vertex: got %+v, want {-20, 2}", gotNN[0][1])
	}
}

func TestMirrorChannelValues(t *testing.T) {
	in := []float32{1.5, -2.0, 0.0}

	negProps := []string{"translate_x", "rotate_z", "transform.t.x", "transform.r.z"}
	for _, prop := range negProps {
		got := MirrorChannelValues(prop, in)
		if got[0] != -1.5 || got[1] != 2.0 || got[2] != 0.0 {
			t.Errorf("%s: got %+v, want [-1.5, 2.0, 0.0]", prop, got)
		}
		got[0] = 99
		if in[0] == 99 {
			t.Errorf("%s: aliased input slice", prop)
		}
	}

	keepProps := []string{"translate_y", "scale_x", "scale_y", "opacity", "z_sort"}
	for _, prop := range keepProps {
		got := MirrorChannelValues(prop, in)
		if got[0] != 1.5 || got[1] != -2.0 || got[2] != 0.0 {
			t.Errorf("%s: got %+v, want %+v", prop, got, in)
		}
		got[0] = 99
		if in[0] == 99 {
			t.Errorf("%s: aliased input slice", prop)
		}
	}
}

func TestMirrorPivot(t *testing.T) {
	got := MirrorPivot([2]float32{320, 480}, 1024)
	if got[0] != 704 || got[1] != 480 {
		t.Fatalf("got %+v, want [704 480]", got)
	}
}

func TestMirrorPendulumFrequency(t *testing.T) {
	lr := MirrorPendulumFrequency(2.0, 0.12, DirLeftToRight)
	if math.Abs(lr-2.24) > 1e-9 {
		t.Errorf("L->R freq = %v, want 2.24", lr)
	}

	rl := MirrorPendulumFrequency(2.0, 0.12, DirRightToLeft)
	if math.Abs(rl-1.76) > 1e-9 {
		t.Errorf("R->L freq = %v, want 1.76", rl)
	}

	clampedHigh := MirrorPendulumFrequency(2.0, 0.9, DirLeftToRight)
	if math.Abs(clampedHigh-2.5) > 1e-9 {
		t.Errorf("high detune clamp = %v, want 2.5", clampedHigh)
	}

	clampedLow := MirrorPendulumFrequency(0.01, 0.25, DirRightToLeft)
	if clampedLow <= 0.05 {
		t.Errorf("low freq clamp = %v, want > 0.05", clampedLow)
	}
}
