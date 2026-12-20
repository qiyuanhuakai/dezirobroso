package strokevfx

import (
	"math"
	"reflect"
	"testing"
)

func makeStraightPolyline(n int, totalLen float64) [][2]float64 {
	pts := make([][2]float64, n)
	for i := 0; i < n; i++ {
		t := float64(i) / float64(n-1)
		pts[i] = [2]float64{t * totalLen, 0}
	}
	return pts
}

func makeCirclePolyline(segments int, radius float64, repeatStart bool) [][2]float64 {
	count := segments
	if repeatStart {
		count++
	}
	pts := make([][2]float64, count)
	for i := 0; i < segments; i++ {
		ang := 2.0 * math.Pi * float64(i) / float64(segments)
		pts[i] = [2]float64{radius * math.Cos(ang), radius * math.Sin(ang)}
	}
	if repeatStart {
		pts[segments] = pts[0]
	}
	return pts
}

func maxPointDiff(a, b [][2]float64) float64 {
	if len(a) != len(b) {
		return math.Inf(1)
	}
	var m float64
	for i := range a {
		d := dist2D(a[i], b[i])
		if d > m {
			m = d
		}
	}
	return m
}

func TestLineBoilOnTwosAndCycleWrap(t *testing.T) {
	pts := makeStraightPolyline(41, 200)
	opts := BoilOptions{
		AmplitudePx: 1.5,
		Frequency:   0.06,
		HoldFrames:  2, // On Twos
		CycleFrames: 3,
		Seed:        42,
	}

	f0 := ApplyLineBoilToPolyline(pts, "outline_hair", 0, opts)
	f1 := ApplyLineBoilToPolyline(pts, "outline_hair", 1, opts)
	f2 := ApplyLineBoilToPolyline(pts, "outline_hair", 2, opts)
	f3 := ApplyLineBoilToPolyline(pts, "outline_hair", 3, opts)
	f4 := ApplyLineBoilToPolyline(pts, "outline_hair", 4, opts)
	f5 := ApplyLineBoilToPolyline(pts, "outline_hair", 5, opts)
	f6 := ApplyLineBoilToPolyline(pts, "outline_hair", 6, opts)
	f7 := ApplyLineBoilToPolyline(pts, "outline_hair", 7, opts)

	if !reflect.DeepEqual(f0, f1) {
		t.Fatalf("On-Twos violation: frame 0 != frame 1")
	}
	if !reflect.DeepEqual(f2, f3) {
		t.Fatalf("On-Twos violation: frame 2 != frame 3")
	}
	if !reflect.DeepEqual(f4, f5) {
		t.Fatalf("On-Twos violation: frame 4 != frame 5")
	}
	if maxPointDiff(f0, f2) < 1e-3 {
		t.Fatalf("expected phase 1 (frames 2,3) to differ from phase 0 (frames 0,1)")
	}
	if maxPointDiff(f2, f4) < 1e-3 || maxPointDiff(f0, f4) < 1e-3 {
		t.Fatalf("expected phase 2 (frames 4,5) to differ from earlier phases")
	}
	if !reflect.DeepEqual(f0, f6) || !reflect.DeepEqual(f1, f7) {
		t.Fatalf("CycleFrames=3 wrap violation: frames 6,7 must match frames 0,1")
	}

	// Verify On-Threes stepping and negative frame wrapping via BoilPhase.
	wantThrees := []int{0, 0, 0, 1, 1, 1, 2, 2, 2, 3, 3, 3, 0}
	for frame, want := range wantThrees {
		if got := BoilPhase(frame, 3, 4); got != want {
			t.Fatalf("BoilPhase(%d, 3, 4) = %d, want %d", frame, got, want)
		}
	}
	if got := BoilPhase(-1, 2, 3); got != 2 {
		t.Fatalf("BoilPhase(-1, 2, 3) = %d, want 2", got)
	}
}

func TestLineBoilPreserveEndpointsClosedLoopAndDeterminism(t *testing.T) {
	// 1. Open polyline with PreserveEndpoints=true.
	openPts := makeStraightPolyline(51, 250)
	openOpts := BoilOptions{
		AmplitudePx:       2.0,
		Frequency:         0.05,
		HoldFrames:        2,
		CycleFrames:       3,
		Seed:              777,
		PreserveEndpoints: true,
	}

	b1 := ApplyLineBoilToPolyline(openPts, "arm_l", 2, openOpts)
	b2 := ApplyLineBoilToPolyline(openPts, "arm_l", 2, openOpts)
	if !reflect.DeepEqual(b1, b2) {
		t.Fatalf("ApplyLineBoilToPolyline is not deterministic across identical calls")
	}
	if b1[0] != openPts[0] {
		t.Fatalf("start endpoint drifted: got %v, want %v", b1[0], openPts[0])
	}
	if b1[len(b1)-1] != openPts[len(openPts)-1] {
		t.Fatalf("end endpoint drifted: got %v, want %v", b1[len(b1)-1], openPts[len(openPts)-1])
	}
	maxDisp := maxPointDiff(openPts, b1)
	if maxDisp <= 0.1 || maxDisp > openOpts.AmplitudePx+1e-9 {
		t.Fatalf("unexpected open polyline max displacement: got %v (amplitude %v)", maxDisp, openOpts.AmplitudePx)
	}

	// Distinct pathIDs must boil independently.
	other := ApplyLineBoilToPolyline(openPts, "arm_r", 2, openOpts)
	if maxPointDiff(b1, other) < 1e-3 {
		t.Fatalf("expected different pathIDs to produce distinct boil displacements")
	}

	// 2. Closed contour with duplicated start/end vertex.
	circle := makeCirclePolyline(64, 80, true)
	closedOpts := BoilOptions{
		AmplitudePx: 1.8,
		Frequency:   0.04,
		HoldFrames:  2,
		CycleFrames: 4,
		Seed:        99,
		ClosedLoop:  true,
	}
	boiledCircle := ApplyLineBoilToPolyline(circle, "face_contour", 4, closedOpts)
	if boiledCircle[0] != boiledCircle[len(boiledCircle)-1] {
		t.Fatalf("ClosedLoop seam mismatch: start=%v, end=%v", boiledCircle[0], boiledCircle[len(boiledCircle)-1])
	}
	// Seam continuity check: displacement delta across seam (63->0->1) should be smooth,
	// comparable to interior vertex-to-vertex displacement delta (no sudden jump/kink).
	dispAt := func(i int) [2]float64 {
		return [2]float64{boiledCircle[i][0] - circle[i][0], boiledCircle[i][1] - circle[i][1]}
	}
	seamJump := dist2D(dispAt(len(circle)-2), dispAt(0))
	nextJump := dist2D(dispAt(0), dispAt(1))
	if seamJump > 0.6 || nextJump > 0.6 {
		t.Fatalf("ClosedLoop seam kink detected: seamJump=%v, nextJump=%v", seamJump, nextJump)
	}
	if d := maxPointDiff(circle, boiledCircle); d <= 0.1 || d > closedOpts.AmplitudePx+1e-9 {
		t.Fatalf("unexpected closed loop max displacement: %v", d)
	}
}

func TestBakeBoilCycle(t *testing.T) {
	// 5x5 grid mesh centered at origin.
	var verts [][2]float64
	for y := -2; y <= 2; y++ {
		for x := -2; x <= 2; x++ {
			verts = append(verts, [2]float64{float64(x) * 20, float64(y) * 20})
		}
	}

	opts := BoilOptions{
		AmplitudePx: 1.4,
		Frequency:   0.05,
		HoldFrames:  3, // On Threes
		CycleFrames: 4,
		Seed:        12345,
		FPS:         24,
	}
	cycle := BakeBoilCycle(verts, "body_part", opts)
	if cycle == nil {
		t.Fatalf("BakeBoilCycle returned nil")
	}
	if cycle.CycleFrames != 4 || len(cycle.Phases) != 4 || len(cycle.Keyframes) != 4 || len(cycle.AxisPoints) != 4 {
		t.Fatalf("unexpected cycle dimensions: cycle=%d phases=%d kfs=%d axis=%d",
			cycle.CycleFrames, len(cycle.Phases), len(cycle.Keyframes), len(cycle.AxisPoints))
	}
	if cycle.Interpolation != "Stepped" {
		t.Fatalf("Interpolation = %q, want Stepped", cycle.Interpolation)
	}
	if cycle.ParamName != BoilParamName {
		t.Fatalf("ParamName = %q, want %q", cycle.ParamName, BoilParamName)
	}
	if cycle.TotalFrames != 12 {
		t.Fatalf("TotalFrames = %d, want 12", cycle.TotalFrames)
	}
	if cycle.AxisPoints[0] != 0 || math.Abs(float64(cycle.AxisPoints[3])-1.0) > 1e-6 {
		t.Fatalf("unexpected AxisPoints endpoints: %v", cycle.AxisPoints)
	}

	for p := 0; p < cycle.CycleFrames; p++ {
		if cycle.Keyframes[p].Frame != p*opts.HoldFrames {
			t.Fatalf("keyframe %d frame = %d, want %d", p, cycle.Keyframes[p].Frame, p*opts.HoldFrames)
		}
		if cycle.Keyframes[p].Value != cycle.AxisPoints[p] {
			t.Fatalf("keyframe %d value = %v, want %v", p, cycle.Keyframes[p].Value, cycle.AxisPoints[p])
		}
		if len(cycle.Phases[p]) != len(verts) {
			t.Fatalf("phase %d vertex count = %d, want %d", p, len(cycle.Phases[p]), len(verts))
		}
		var maxMag float64
		for _, d := range cycle.Phases[p] {
			mag := math.Hypot(d[0], d[1])
			if mag > opts.AmplitudePx+1e-9 {
				t.Fatalf("phase %d delta magnitude %v exceeds AmplitudePx %v", p, mag, opts.AmplitudePx)
			}
			if mag > maxMag {
				maxMag = mag
			}
		}
		if maxMag < 0.05 {
			t.Fatalf("phase %d deltas unexpectedly near zero: maxMag=%v", p, maxMag)
		}

		// Verify On-Threes consistency with direct ApplyLineBoilToMesh calls.
		directHeld := ApplyLineBoilToMesh(verts, "body_part", p*opts.HoldFrames+1, opts)
		if !reflect.DeepEqual(cycle.Phases[p], directHeld) {
			t.Fatalf("phase %d does not match ApplyLineBoilToMesh at held frame %d", p, p*opts.HoldFrames+1)
		}
	}

	// Ensure distinct phases differ.
	if maxPointDiff(cycle.Phases[0], cycle.Phases[1]) < 1e-3 {
		t.Fatalf("expected phase 0 and phase 1 mesh deltas to differ")
	}
}

func TestTrimPolylineByProgressAndTipTaper(t *testing.T) {
	// L-shaped polyline: 60px right + 40px down = 100px total arc-length.
	pts := [][2]float64{{0, 0}, {60, 0}, {60, 40}}
	widths := []float64{8, 8, 8}
	total := PolylineArcLength(pts)
	if math.Abs(total-100.0) > 1e-9 {
		t.Fatalf("PolylineArcLength = %v, want 100", total)
	}

	checkPoints := []struct {
		progress float64
		wantLen  float64
		wantPos  [2]float64
		wantTan  [2]float64
	}{
		{0.0, 0, [2]float64{0, 0}, [2]float64{1, 0}},
		{0.25, 25, [2]float64{25, 0}, [2]float64{1, 0}},
		{0.50, 50, [2]float64{50, 0}, [2]float64{1, 0}},
		{0.75, 75, [2]float64{60, 15}, [2]float64{0, 1}},
		{1.00, 100, [2]float64{60, 40}, [2]float64{0, 1}},
	}

	for _, tc := range checkPoints {
		outPts, outW, tipPos, tipTan := TrimPolylineByProgress(pts, widths, tc.progress, 0.25)
		gotLen := PolylineArcLength(outPts)
		if math.Abs(gotLen-tc.wantLen) > 1e-9 {
			t.Errorf("progress=%.2f: arcLen=%.9f, want %.9f", tc.progress, gotLen, tc.wantLen)
		}
		if dist2D(tipPos, tc.wantPos) > 1e-9 {
			t.Errorf("progress=%.2f: tipPos=%v, want %v", tc.progress, tipPos, tc.wantPos)
		}
		if dist2D(tipTan, tc.wantTan) > 1e-9 {
			t.Errorf("progress=%.2f: tipTan=%v, want %v", tc.progress, tipTan, tc.wantTan)
		}
		if tc.progress == 0 {
			if len(outPts) != 0 || len(outW) != 0 {
				t.Errorf("progress=0 expected empty output, got %d pts / %d widths", len(outPts), len(outW))
			}
			continue
		}
		if len(outPts) != len(outW) {
			t.Fatalf("progress=%.2f: len(outPts)=%d != len(outW)=%d", tc.progress, len(outPts), len(outW))
		}
		// Start width stays full (8.0), tapers monotonically down to 0.0 at leading tip.
		if math.Abs(outW[0]-8.0) > 1e-9 {
			t.Errorf("progress=%.2f: start width=%v, want 8.0", tc.progress, outW[0])
		}
		if outW[len(outW)-1] != 0 {
			t.Errorf("progress=%.2f: tip width=%v, want 0.0", tc.progress, outW[len(outW)-1])
		}
		for i := 1; i < len(outW); i++ {
			if outW[i] > outW[i-1]+1e-9 {
				t.Errorf("progress=%.2f: width increased from %v to %v at idx %d", tc.progress, outW[i-1], outW[i], i)
			}
		}
	}
}

func TestEvaluateStrokeGrowthModes(t *testing.T) {
	strokes := []StrokeSpec{
		{ID: "second", Order: 2, Weight: 1, Points: [][2]float64{{0, 20}, {100, 20}}, Widths: []float64{6, 6}},
		{ID: "first", Order: 1, Weight: 1, Points: [][2]float64{{0, 0}, {100, 0}}, Widths: []float64{6, 6}},
		{ID: "third", Order: 3, Weight: 2, Points: [][2]float64{{0, 40}, {100, 40}}, Widths: []float64{6, 6}},
	}

	// 1. Sequential mode (weights 1, 1, 2 -> intervals [0,0.25], [0.25,0.5], [0.5,1.0]).
	seq := EvaluateStrokeGrowth(strokes, 0.375, GrowthOptions{
		Mode:             GrowthModeSequential,
		Ease:             EaseLinear,
		TipTaperFraction: 0.2,
		FlareLengthPx:    15,
	})
	if len(seq) != 3 {
		t.Fatalf("expected 3 strokes, got %d", len(seq))
	}
	if seq[0].ID != "first" || seq[1].ID != "second" || seq[2].ID != "third" {
		t.Fatalf("unexpected stroke ordering: %s, %s, %s", seq[0].ID, seq[1].ID, seq[2].ID)
	}
	if !seq[0].Complete || seq[0].FlareActive {
		t.Fatalf("stroke 0 should be complete without active flare: %+v", seq[0])
	}
	if math.Abs(seq[1].LocalProgress-0.5) > 1e-9 || !seq[1].Visible || seq[1].Complete {
		t.Fatalf("stroke 1 should be at 0.5 progress: %+v", seq[1])
	}
	if !seq[1].FlareActive || math.Abs(PolylineArcLength(seq[1].FlarePoints)-15.0) > 1e-6 {
		t.Fatalf("stroke 1 flare expected length 15, got active=%v len=%v", seq[1].FlareActive, PolylineArcLength(seq[1].FlarePoints))
	}
	if seq[2].Visible || seq[2].LocalProgress != 0 {
		t.Fatalf("stroke 2 should not have started yet: %+v", seq[2])
	}

	// 2. Parallel mode with ease_out.
	par := EvaluateStrokeGrowth(strokes, 0.5, GrowthOptions{
		Mode: GrowthModeParallel,
		Ease: EaseOut,
	})
	wantEaseOut := 1.0 - math.Pow(0.5, 3) // 0.875
	for _, s := range par {
		if math.Abs(s.LocalProgress-wantEaseOut) > 1e-9 {
			t.Fatalf("parallel stroke %s progress = %v, want %v", s.ID, s.LocalProgress, wantEaseOut)
		}
		if math.Abs(PolylineArcLength(s.Points)-87.5) > 1e-6 {
			t.Fatalf("parallel stroke %s arcLen = %v, want 87.5", s.ID, PolylineArcLength(s.Points))
		}
	}

	// 3. Cascade mode with Overlap=0.5 on 2 equal strokes:
	// raw spans [0..1] and [0.5..1.5], normalized [0..2/3] and [1/3..1].
	// At globalProgress=0.5: stroke 0 raw=0.75, stroke 1 raw=0.25.
	pair := []StrokeSpec{
		{ID: "a", Points: [][2]float64{{0, 0}, {100, 0}}},
		{ID: "b", Points: [][2]float64{{0, 10}, {100, 10}}},
	}
	cas := EvaluateStrokeGrowth(pair, 0.5, GrowthOptions{
		Mode:    GrowthModeCascade,
		Overlap: 0.5,
		Ease:    EaseLinear,
	})
	if math.Abs(cas[0].LocalProgress-0.75) > 1e-9 || math.Abs(cas[1].LocalProgress-0.25) > 1e-9 {
		t.Fatalf("cascade progress got (%.6f, %.6f), want (0.75, 0.25)", cas[0].LocalProgress, cas[1].LocalProgress)
	}
	if !cas[0].Visible || !cas[1].Visible || cas[0].Complete || cas[1].Complete {
		t.Fatalf("cascade expected both strokes actively growing: %+v", cas)
	}

	// EaseInOut boundary & symmetry sanity check.
	casMid := EvaluateStrokeGrowth(pair[:1], 0.5, GrowthOptions{Mode: GrowthModeParallel, Ease: EaseInOut})
	if math.Abs(casMid[0].LocalProgress-0.5) > 1e-9 {
		t.Fatalf("ease_in_out(0.5) = %v, want 0.5", casMid[0].LocalProgress)
	}
}

func TestSVGPathRoundTripAndBoilIntegration(t *testing.T) {
	// Multi-subpath SVG using M, L, H, V, Q, C, Z plus relative m, l, q, c.
	pathD := "M 0 0 H 40 V 20 Q 60 40 40 60 C 20 80 0 60 0 40 Z m 100 0 l 20 0 q 10 10 0 20 c -10 10 -20 0 -20 -10"

	maxSeg := 5.0
	subpaths, closed, err := SampleSVGPathD(pathD, maxSeg)
	if err != nil {
		t.Fatalf("SampleSVGPathD error: %v", err)
	}
	if len(subpaths) != 2 || len(closed) != 2 {
		t.Fatalf("expected 2 subpaths, got %d / %d", len(subpaths), len(closed))
	}
	if !closed[0] || closed[1] {
		t.Fatalf("unexpected closed flags: %v, want [true false]", closed)
	}
	// Verify closed subpath loops back to start and all segments respect maxSeg.
	if dist2D(subpaths[0][0], subpaths[0][len(subpaths[0])-1]) > 1e-9 {
		t.Fatalf("closed subpath 0 did not return to start: start=%v end=%v", subpaths[0][0], subpaths[0][len(subpaths[0])-1])
	}
	for si, sp := range subpaths {
		for i := 1; i < len(sp); i++ {
			if d := dist2D(sp[i-1], sp[i]); d > maxSeg+1e-6 {
				t.Fatalf("subpath %d segment %d length %v exceeds maxSegLen %v", si, i, d, maxSeg)
			}
		}
	}

	// Serialize and re-sample to verify exact round-trip preservation.
	serialized := SerializePolylinesToSVGPathD(subpaths, closed)
	if serialized == "" {
		t.Fatalf("SerializePolylinesToSVGPathD returned empty string")
	}
	rtSubpaths, rtClosed, err := SampleSVGPathD(serialized, maxSeg*2)
	if err != nil {
		t.Fatalf("round-trip SampleSVGPathD error: %v", err)
	}
	if !reflect.DeepEqual(closed, rtClosed) {
		t.Fatalf("round-trip closed flags mismatch: got %v, want %v", rtClosed, closed)
	}
	if len(rtSubpaths) != len(subpaths) {
		t.Fatalf("round-trip subpath count mismatch: got %d, want %d", len(rtSubpaths), len(subpaths))
	}
	for si := range subpaths {
		if len(rtSubpaths[si]) != len(subpaths[si]) {
			t.Fatalf("subpath %d vertex count mismatch: got %d, want %d", si, len(rtSubpaths[si]), len(subpaths[si]))
		}
		if d := maxPointDiff(subpaths[si], rtSubpaths[si]); d > 1e-5 {
			t.Fatalf("subpath %d round-trip max vertex drift = %v", si, d)
		}
	}

	// Compact SVG syntax (negative sign and dot-separated numbers).
	compact, cClosed, err := SampleSVGPathD("M10-20.5L15.5.5", 50)
	if err != nil {
		t.Fatalf("compact SVG parse error: %v", err)
	}
	if len(compact) != 1 || cClosed[0] || len(compact[0]) != 2 {
		t.Fatalf("unexpected compact parse: %v, closed=%v", compact, cClosed)
	}
	if dist2D(compact[0][0], [2]float64{10, -20.5}) > 1e-9 || dist2D(compact[0][1], [2]float64{15.5, 0.5}) > 1e-9 {
		t.Fatalf("unexpected compact points: %v", compact[0])
	}

	// Invalid SVG path must report an error.
	if _, _, err := SampleSVGPathD("10 20", 4); err == nil {
		t.Fatalf("expected error for path missing initial command")
	}
	if _, _, err := SampleSVGPathD("M 0 0 X 10 10", 4); err == nil {
		t.Fatalf("expected error for unsupported command X")
	}
	if _, _, err := SampleSVGPathD("M 10", 4); err == nil {
		t.Fatalf("expected error for truncated MoveTo")
	}

	// End-to-end: sample -> boil -> serialize.
	boiledSubs := make([][][2]float64, len(subpaths))
	for i, sp := range subpaths {
		boiledSubs[i] = ApplyLineBoilToPolyline(sp, "shape_0", 2, BoilOptions{
			AmplitudePx:       1.2,
			ClosedLoop:        closed[i],
			PreserveEndpoints: !closed[i],
			Seed:              7,
		})
	}
	boiledD := SerializePolylinesToSVGPathD(boiledSubs, closed)
	if boiledD == "" || boiledD == serialized {
		t.Fatalf("expected boiled SVG path to differ from original")
	}
}
