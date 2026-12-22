package cornersynth

import (
	"math"
	"testing"
)

func rotatePoint(p [2]float64, angleRad float64) [2]float64 {
	c, s := math.Cos(angleRad), math.Sin(angleRad)
	return [2]float64{c*p[0] - s*p[1], s*p[0] + c*p[1]}
}

func makeOffsetsFromRotate(rest [][2]float64, angleRad float64) [][2]float32 {
	out := make([][2]float32, len(rest))
	for i, p := range rest {
		rp := rotatePoint(p, angleRad)
		out[i] = [2]float32{float32(rp[0] - p[0]), float32(rp[1] - p[1])}
	}
	return out
}

func TestDefaultOptions(t *testing.T) {
	opts := DefaultOptions()
	if opts.CornerDamping != 0.88 {
		t.Fatalf("CornerDamping = %v, want 0.88", opts.CornerDamping)
	}
	if !opts.PreventFolds {
		t.Fatalf("PreventFolds = false, want true")
	}
	if opts.PreserveExisting {
		t.Fatalf("PreserveExisting = true, want false")
	}
}

func TestSynthesizeDeformCorners_RotationPreserving3x3(t *testing.T) {
	// Square quad centered at origin with 2 triangles.
	rest := [][2]float64{
		{-10, -10},
		{10, -10},
		{10, 10},
		{-10, 10},
	}
	tris := [][3]int{
		{0, 1, 2},
		{0, 2, 3},
	}
	keysX := []float32{-1, 0, 1}
	keysY := []float32{-1, 0, 1}
	offsets := make([][][2]float32, 9)
	for i := range offsets {
		offsets[i] = make([][2]float32, len(rest))
	}

	angX := 20.0 * math.Pi / 180.0
	angY := 15.0 * math.Pi / 180.0

	// X-major: index = xi*len(keysY) + yi
	offsets[0*3+1] = makeOffsetsFromRotate(rest, -angX) // (-1, 0)
	offsets[2*3+1] = makeOffsetsFromRotate(rest, angX)  // (+1, 0)
	offsets[1*3+0] = makeOffsetsFromRotate(rest, -angY) // (0, -1)
	offsets[1*3+2] = makeOffsetsFromRotate(rest, angY)  // (0, +1)

	got, synth, folds, err := SynthesizeDeformCorners(rest, tris, keysX, keysY, offsets, DefaultOptions())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if synth != 4 {
		t.Fatalf("cornersSynthesized = %d, want 4", synth)
	}
	if folds != 0 {
		t.Fatalf("foldsPrevented = %d, want 0", folds)
	}

	cases := []struct {
		xi, yi int
		angle  float64
	}{
		{0, 0, -angX - angY},
		{0, 2, -angX + angY},
		{2, 0, angX - angY},
		{2, 2, angX + angY},
	}
	for _, tc := range cases {
		cell := got[tc.xi*3+tc.yi]
		for v, p := range rest {
			want := rotatePoint(p, tc.angle)
			gx := p[0] + float64(cell[v][0])
			gy := p[1] + float64(cell[v][1])
			if math.Hypot(gx-want[0], gy-want[1]) > 1e-3 {
				t.Errorf("corner (%d,%d) vert %d = (%.4f, %.4f), want (%.4f, %.4f)",
					tc.xi, tc.yi, v, gx, gy, want[0], want[1])
			}
		}
	}
}

func TestSynthesizeDeformCorners_AntiFoldAttenuation(t *testing.T) {
	// Single triangle where X-axis pushes top vertex down-left and Y-axis pushes
	// it down-right past the bottom edge, colliding at the diagonal corner.
	rest := [][2]float64{
		{0, 0},
		{10, 0},
		{5, 10},
	}
	tris := [][3]int{{0, 1, 2}}
	keysX := []float32{-1, 0, 1}
	keysY := []float32{-1, 0, 1}
	offsets := make([][][2]float32, 9)
	for i := range offsets {
		offsets[i] = make([][2]float32, len(rest))
	}

	// Each cardinal move alone keeps area positive (> 0.05 * restArea).
	// Rest area = 50. Moving vertex 2 down by 6 leaves y=4 (area=20, ratio=0.4).
	// Combined without anti-fold, vertex 2 goes down by ~12 -> y=-2 (flipped!).
	offsets[2*3+1][2] = [2]float32{0, -6}
	offsets[1*3+2][2] = [2]float32{0, -6}

	got, synth, folds, err := SynthesizeDeformCorners(rest, tris, keysX, keysY, offsets, DefaultOptions())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if synth != 4 {
		t.Fatalf("cornersSynthesized = %d, want 4", synth)
	}
	if folds == 0 {
		t.Fatalf("foldsPrevented = 0, want > 0 for colliding cardinal axes")
	}

	restArea := signedTriArea(rest[0], rest[1], rest[2])
	corner := got[2*3+2]
	a := [2]float64{rest[0][0] + float64(corner[0][0]), rest[0][1] + float64(corner[0][1])}
	b := [2]float64{rest[1][0] + float64(corner[1][0]), rest[1][1] + float64(corner[1][1])}
	c := [2]float64{rest[2][0] + float64(corner[2][0]), rest[2][1] + float64(corner[2][1])}
	area := signedTriArea(a, b, c)
	if area/restArea <= minAreaRatio {
		t.Fatalf("attenuated corner triangle still folded: area/restArea = %v <= %v", area/restArea, minAreaRatio)
	}
}

func TestSynthesizeDeformCorners_PreserveExisting(t *testing.T) {
	rest := [][2]float64{{0, 0}, {10, 0}, {0, 10}}
	tris := [][3]int{{0, 1, 2}}
	keysX := []float32{-1, 0, 1}
	keysY := []float32{-1, 0, 1}
	offsets := make([][][2]float32, 9)
	for i := range offsets {
		offsets[i] = make([][2]float32, len(rest))
	}

	// Cardinal translations.
	for v := range rest {
		offsets[2*3+1][v] = [2]float32{5, 0}
		offsets[1*3+2][v] = [2]float32{0, 4}
	}
	// Pre-populate corner (2, 2) with custom offset.
	offsets[2*3+2][0] = [2]float32{42, -13}

	opts := DefaultOptions()
	opts.PreserveExisting = true
	got, synth, _, err := SynthesizeDeformCorners(rest, tris, keysX, keysY, offsets, opts)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if synth != 3 {
		t.Fatalf("cornersSynthesized = %d, want 3 (one preserved)", synth)
	}
	if got[2*3+2][0] != [2]float32{42, -13} {
		t.Fatalf("preserved corner overwritten: got %v, want [42 -13]", got[2*3+2][0])
	}
	// Verify input slice was not mutated on synthesized corner.
	if offsets[0*3+0][0] != [2]float32{0, 0} {
		t.Fatalf("input offsets mutated unexpectedly")
	}
}

func TestSynthesizeChannelCorners_AdditiveAndMultiplicativeAndOpacity(t *testing.T) {
	keysX := []float32{-1, 0, 1}
	keysY := []float32{-1, 0, 1}
	opts := DefaultOptions()
	opts.CornerDamping = 1.0

	// translate_x (additive), X-major indexing:
	// (0,1)= -10, (2,1)= +10, (1,0)= -4, (1,2)= +6, center(1,1)= 2
	tx := []float32{
		0, -10, 0,
		-4, 2, 6,
		0, 10, 0,
	}
	gotTX, synth, err := SynthesizeChannelCorners("translate_x", keysX, keysY, tx, opts)
	if err != nil {
		t.Fatalf("translate_x error: %v", err)
	}
	if synth != 4 {
		t.Fatalf("translate_x synth = %d, want 4", synth)
	}
	// Corner (2,2): c + (10 - 2 + 6 - 2) * 1.0 = 14
	if math.Abs(float64(gotTX[2*3+2]-14)) > 1e-4 {
		t.Errorf("translate_x (2,2) = %v, want 14", gotTX[2*3+2])
	}
	// Corner (0,0): 2 + (-10 - 2 + -4 - 2) * 1.0 = -16
	if math.Abs(float64(gotTX[0*3+0]-(-16))) > 1e-4 {
		t.Errorf("translate_x (0,0) = %v, want -16", gotTX[0*3+0])
	}

	// scale_x (multiplicative):
	// center=1.0, (2,1)=1.2, (1,2)=1.5 -> (2,2)=1.8
	sx := []float32{
		1, 0.8, 1,
		0.5, 1.0, 1.5,
		1, 1.2, 1,
	}
	gotSX, _, err := SynthesizeChannelCorners("scale_x", keysX, keysY, sx, opts)
	if err != nil {
		t.Fatalf("scale_x error: %v", err)
	}
	if math.Abs(float64(gotSX[2*3+2]-1.8)) > 1e-4 {
		t.Errorf("scale_x (2,2) = %v, want 1.8", gotSX[2*3+2])
	}
	if math.Abs(float64(gotSX[0*3+0]-0.4)) > 1e-4 {
		t.Errorf("scale_x (0,0) = %v, want 0.4", gotSX[0*3+0])
	}

	// opacity (multiplicative + clamped to [0, 1]):
	op := []float32{
		0.5, 0.8, 0.5,
		0.5, 0.5, 0.9,
		0.5, 0.9, 0.5,
	}
	gotOP, _, err := SynthesizeChannelCorners("opacity", keysX, keysY, op, opts)
	if err != nil {
		t.Fatalf("opacity error: %v", err)
	}
	// Corner (2,2): 0.5 * (0.9/0.5) * (0.9/0.5) = 1.62 -> clamped to 1.0
	if gotOP[2*3+2] != 1.0 {
		t.Errorf("opacity (2,2) = %v, want clamped 1.0", gotOP[2*3+2])
	}
	if gotOP[0*3+0] < 0 || gotOP[0*3+0] > 1 {
		t.Errorf("opacity (0,0) = %v out of [0,1]", gotOP[0*3+0])
	}
}

func TestSynthesizeChannelCorners_DampingAndXMajor(t *testing.T) {
	// Non-square 3x4 grid verifies X-major (xi*ny + yi) indexing is respected.
	keysX := []float32{-1, 0, 1}
	keysY := []float32{-1, 0, 0.5, 1}
	vals := make([]float32, 3*4)
	vals[2*4+1] = 10 // (xi=2, yi=1=centerY)
	vals[1*4+3] = 5  // (xi=1=centerX, yi=3)

	opts := DefaultOptions() // damping = 0.88
	got, synth, err := SynthesizeChannelCorners("translate_y", keysX, keysY, vals, opts)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if synth != 6 {
		t.Fatalf("synth = %d, want 6 for 3x4 grid", synth)
	}
	want := float32((10 + 5) * 0.88)
	if math.Abs(float64(got[2*4+3]-want)) > 1e-4 {
		t.Errorf("corner (2,3) = %v, want %v", got[2*4+3], want)
	}
}

func TestErrorPaths(t *testing.T) {
	rest := [][2]float64{{0, 0}, {1, 0}, {0, 1}}
	tris := [][3]int{{0, 1, 2}}
	keys3 := []float32{-1, 0, 1}
	keys2 := []float32{-1, 1}
	validOffsets := make([][][2]float32, 9)
	for i := range validOffsets {
		validOffsets[i] = make([][2]float32, 3)
	}

	if _, _, _, err := SynthesizeDeformCorners(rest, tris, keys2, keys3, validOffsets[:6], DefaultOptions()); err == nil {
		t.Error("expected error for len(keysX) < 3")
	}
	if _, _, _, err := SynthesizeDeformCorners(rest, tris, keys3, keys2, validOffsets[:6], DefaultOptions()); err == nil {
		t.Error("expected error for len(keysY) < 3")
	}
	if _, _, _, err := SynthesizeDeformCorners(rest, tris, keys3, keys3, validOffsets[:5], DefaultOptions()); err == nil {
		t.Error("expected error for mismatched offsets len")
	}
	if _, _, _, err := SynthesizeDeformCorners(nil, nil, keys3, keys3, validOffsets, DefaultOptions()); err == nil {
		t.Error("expected error for empty restVerts")
	}
	if _, _, _, err := SynthesizeDeformCorners(rest, [][3]int{{0, 1, 9}}, keys3, keys3, validOffsets, DefaultOptions()); err == nil {
		t.Error("expected error for out-of-range triangle index")
	}
	badCell := make([][][2]float32, 9)
	for i := range badCell {
		badCell[i] = make([][2]float32, 3)
	}
	badCell[0] = make([][2]float32, 2)
	if _, _, _, err := SynthesizeDeformCorners(rest, tris, keys3, keys3, badCell, DefaultOptions()); err == nil {
		t.Error("expected error for mismatched vertex count in offset cell")
	}

	if _, _, err := SynthesizeChannelCorners("translate_x", keys2, keys3, make([]float32, 6), DefaultOptions()); err == nil {
		t.Error("expected channel error for len(keysX) < 3")
	}
	if _, _, err := SynthesizeChannelCorners("translate_x", keys3, keys2, make([]float32, 6), DefaultOptions()); err == nil {
		t.Error("expected channel error for len(keysY) < 3")
	}
	if _, _, err := SynthesizeChannelCorners("translate_x", keys3, keys3, make([]float32, 5), DefaultOptions()); err == nil {
		t.Error("expected channel error for mismatched values len")
	}
}
