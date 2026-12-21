package motionfx

import (
	"math"
	"testing"
)

func TestDynamicsAnticipationNegativeR(t *testing.T) {
	// R < 0 must produce a genuine negative initial counter-motion dip before
	// moving positive toward a +1.0 step target.
	sp := NewSpring1D(0.0, PresetAnticipated)
	dt := 1.0 / 60.0

	minVal := 0.0
	minIdx := -1
	reachedPositive := false
	finalVal := 0.0

	for i := 0; i < 240; i++ {
		y := sp.Update(dt, 1.0)
		if math.IsNaN(y) || math.IsInf(y, 0) {
			t.Fatalf("step %d produced non-finite value %v", i, y)
		}
		if y < minVal {
			minVal = y
			minIdx = i
		}
		if y > 0.5 {
			reachedPositive = true
		}
		finalVal = y
	}

	if minVal >= -0.02 {
		t.Fatalf("expected genuine negative anticipation dip (< -0.02), got minVal=%f", minVal)
	}
	if minIdx < 0 || minIdx > 25 {
		t.Fatalf("expected anticipation dip near start of motion, got minIdx=%d (minVal=%f)", minIdx, minVal)
	}
	if !reachedPositive {
		t.Fatalf("expected spring to move positive after anticipation dip")
	}
	if math.Abs(finalVal-1.0) > 1e-3 {
		t.Fatalf("expected spring to settle at 1.0, got %f", finalVal)
	}
}

func TestDynamicsOvershootAndSettleUnderdamped(t *testing.T) {
	// Zeta < 1 must overshoot above the target (1.0) and then settle cleanly.
	sp := NewSpring1D(0.0, PresetBouncy)
	dt := 1.0 / 60.0

	maxVal := 0.0
	finalVal := 0.0
	for i := 0; i < 360; i++ {
		y := sp.Update(dt, 1.0)
		if y > maxVal {
			maxVal = y
		}
		finalVal = y
	}

	if maxVal <= 1.15 {
		t.Fatalf("expected underdamped overshoot > 1.15, got maxVal=%f", maxVal)
	}
	if math.Abs(finalVal-1.0) > 1e-3 {
		t.Fatalf("expected settle near 1.0, got %f", finalVal)
	}

	// Overdamped (Zeta >= 1, R = 0) should approach monotonically without overshoot.
	over := NewSpring1D(0.0, DynamicsParams{F: 2.5, Zeta: 1.2, R: 0.0})
	for i := 0; i < 360; i++ {
		y := over.Update(dt, 1.0)
		if y > 1.0+1e-6 {
			t.Fatalf("overdamped spring unexpectedly overshot target at step %d: %f", i, y)
		}
	}
	if math.Abs(over.Value()-1.0) > 1e-3 {
		t.Fatalf("overdamped spring failed to settle near 1.0: got %f", over.Value())
	}
}

func TestDynamicsStabilityLargeDtAndArbitraryFPS(t *testing.T) {
	presets := []struct {
		name   string
		params DynamicsParams
	}{
		{"Snappy", PresetSnappy},
		{"Bouncy", PresetBouncy},
		{"Heavy", PresetHeavy},
		{"Anticipated", PresetAnticipated},
		{"HairSoft", PresetHairSoft},
		{"HighFreqZeroDamp", DynamicsParams{F: 12.0, Zeta: 0.0, R: 0.0}},
		{"OverdampedHugeZeta", DynamicsParams{F: 6.0, Zeta: 5.0, R: 1.0}},
	}

	dts := []float64{
		1.0 / 240.0,
		1.0 / 60.0,
		1.0 / 30.0,
		1.0 / 15.0,
		0.1, // Large dt (10 fps)
		0.5, // Extreme lag spike
		2.0, // Massive hitch
	}

	for _, tc := range presets {
		for _, dt := range dts {
			sp := NewSpring1D(0.0, tc.params)
			for i := 0; i < 200; i++ {
				target := 1.0
				if i >= 100 {
					target = -1.0
				}
				y := sp.Update(dt, target)
				if math.IsNaN(y) || math.IsInf(y, 0) {
					t.Fatalf("preset=%s dt=%v step=%d produced non-finite value %v", tc.name, dt, i, y)
				}
				if math.Abs(y) > 50.0 {
					t.Fatalf("preset=%s dt=%v step=%d exploded: y=%v", tc.name, dt, i, y)
				}
			}
			// Damped systems must settle near -1.0 after 100 steps at dt >= 1/60.
			if tc.params.Zeta > 0 && dt >= 1.0/60.0 {
				if math.Abs(sp.Value()-(-1.0)) > 0.05 {
					t.Fatalf("preset=%s dt=%v did not settle near -1.0: got %f", tc.name, dt, sp.Value())
				}
			}
		}
	}
}

func TestSpring2DAndFilterTrack(t *testing.T) {
	s2 := NewSpring2D([2]float64{0, 0}, PresetSnappy)
	dt := 1.0 / 60.0
	for i := 0; i < 180; i++ {
		s2.Update(dt, [2]float64{10.0, -5.0})
	}
	v := s2.Value()
	if math.Abs(v[0]-10.0) > 1e-2 || math.Abs(v[1]-(-5.0)) > 1e-2 {
		t.Fatalf("Spring2D failed to converge: got %v", v)
	}

	// FilterTrack offline curve processing.
	n := 121
	times := make([]float64, n)
	vals := make([]float64, n)
	for i := 0; i < n; i++ {
		times[i] = float64(i) / 60.0
		if i >= 10 {
			vals[i] = 1.0
		}
	}
	out := FilterTrack(times, vals, PresetAnticipated)
	if len(out) != n {
		t.Fatalf("expected length %d, got %d", n, len(out))
	}
	minOut := 0.0
	for _, y := range out {
		if y < minOut {
			minOut = y
		}
	}
	if minOut >= -0.02 {
		t.Fatalf("FilterTrack with PresetAnticipated expected negative dip, got min=%f", minOut)
	}
	if math.Abs(out[n-1]-1.0) > 0.05 {
		t.Fatalf("FilterTrack expected convergence near 1.0, got %f", out[n-1])
	}
}

func TestApplyHierarchicalOverlapChain(t *testing.T) {
	// 5-level hierarchy: torso -> neck -> head -> bangs -> ponytail
	// plus an independent side branch head -> ribbon to verify tree branching.
	// Deliberately provide nodes out of topological order to verify sorting.
	nodes := []ChainNode{
		{ID: "ponytail", ParentID: "bangs"},
		{ID: "bangs", ParentID: "head"},
		{ID: "ribbon", ParentID: "head", DelayWeight: 1.5, AmplitudeGain: 1.05},
		{ID: "head", ParentID: "neck"},
		{ID: "neck", ParentID: "torso"},
		{ID: "torso", ParentID: ""},
	}

	// Smooth raised-cosine pulse on the root from t=0.1s to t=0.9s (peak at 0.5s),
	// followed by rest until t=2.0s so every child completes its follow-through.
	var rootTrack []Keyframe
	for i := 0; i <= 120; i++ {
		sec := float64(i) / 60.0
		val := 0.0
		if sec >= 0.1 && sec <= 0.9 {
			phase := (sec - 0.1) / 0.8
			val = 0.5 * (1.0 - math.Cos(2.0*math.Pi*phase))
		}
		rootTrack = append(rootTrack, Keyframe{Time: sec, Value: val})
	}

	opts := DefaultOverlapOptions()
	tracks, err := ApplyHierarchicalOverlap(nodes, rootTrack, opts)
	if err != nil {
		t.Fatalf("ApplyHierarchicalOverlap failed: %v", err)
	}

	chain := []string{"torso", "neck", "head", "bangs", "ponytail"}
	peakTime := func(kfs []Keyframe) (float64, float64) {
		bestT, bestV := kfs[0].Time, kfs[0].Value
		for _, kf := range kfs {
			if kf.Value > bestV {
				bestV = kf.Value
				bestT = kf.Time
			}
		}
		return bestT, bestV
	}

	prevT, prevV := peakTime(tracks[chain[0]])
	for _, id := range chain[1:] {
		kfs, ok := tracks[id]
		if !ok || len(kfs) == 0 {
			t.Fatalf("missing track for node %q", id)
		}
		curT, curV := peakTime(kfs)
		if curT <= prevT {
			t.Fatalf("expected %q peak time (%0.4fs) strictly after parent (%0.4fs)", id, curT, prevT)
		}
		if curV <= prevV {
			t.Fatalf("expected %q peak amplitude (%0.4f) to amplify above parent (%0.4f)", id, curV, prevV)
		}
		prevT, prevV = curT, curV
	}

	// Ribbon (DelayWeight 1.5 off head) should peak strictly later than bangs (DelayWeight 1.0 off head).
	bangsT, _ := peakTime(tracks["bangs"])
	ribbonT, _ := peakTime(tracks["ribbon"])
	if ribbonT <= bangsT {
		t.Fatalf("expected heavier ribbon peak (%0.4fs) strictly after bangs (%0.4fs)", ribbonT, bangsT)
	}
}

func TestApplyHierarchicalOverlapErrors(t *testing.T) {
	validTrack := []Keyframe{{Time: 0, Value: 0}, {Time: 1, Value: 1}}
	opts := DefaultOverlapOptions()

	// Cycle detection.
	cycleNodes := []ChainNode{
		{ID: "a", ParentID: "b"},
		{ID: "b", ParentID: "a"},
	}
	if _, err := ApplyHierarchicalOverlap(cycleNodes, validTrack, opts); err == nil {
		t.Fatalf("expected error on cycle")
	}

	// Unknown parent.
	missingParent := []ChainNode{
		{ID: "a", ParentID: "ghost"},
	}
	if _, err := ApplyHierarchicalOverlap(missingParent, validTrack, opts); err == nil {
		t.Fatalf("expected error on unknown parent")
	}

	// Duplicate ID.
	dupNodes := []ChainNode{
		{ID: "a", ParentID: ""},
		{ID: "a", ParentID: ""},
	}
	if _, err := ApplyHierarchicalOverlap(dupNodes, validTrack, opts); err == nil {
		t.Fatalf("expected error on duplicate ID")
	}

	// Empty inputs.
	if _, err := ApplyHierarchicalOverlap(nil, validTrack, opts); err == nil {
		t.Fatalf("expected error on empty nodes")
	}
	if _, err := ApplyHierarchicalOverlap([]ChainNode{{ID: "root"}}, nil, opts); err == nil {
		t.Fatalf("expected error on empty rootTrack")
	}
}

func TestComputeSquashStretchAreaPreservationAndCap(t *testing.T) {
	opts := SquashOptions{
		Sensitivity:    0.02,
		MaxStretch:     1.35,
		SpeedThreshold: 2.0,
	}

	// Below threshold -> exact identity.
	m0, s0 := ComputeSquashStretch([2]float64{1.0, 1.0}, opts)
	if s0 != 1.0 || m0 != IdentityMat2D() {
		t.Fatalf("expected identity below threshold, got m=%+v s=%f", m0, s0)
	}

	// Arbitrary directions and speeds: det(M) must be 1.0 and s <= MaxStretch.
	speeds := []float64{3.0, 10.0, 25.0, 100.0, 1000.0}
	for deg := 0; deg < 360; deg += 15 {
		rad := float64(deg) * math.Pi / 180.0
		ux, uy := math.Cos(rad), math.Sin(rad)
		nx, ny := -uy, ux

		for _, spd := range speeds {
			vel := [2]float64{ux * spd, uy * spd}
			m, s := ComputeSquashStretch(vel, opts)

			det := m.Det()
			if math.Abs(det-1.0) > 1e-12 {
				t.Fatalf("deg=%d speed=%v: det(M)=%0.15f != 1.0", deg, spd, det)
			}
			if s < 1.0 || s > opts.MaxStretch+1e-12 {
				t.Fatalf("deg=%d speed=%v: stretch s=%f out of [1.0, %f]", deg, spd, s, opts.MaxStretch)
			}

			// Verify tangent stretches by s and orthogonal normal compresses by 1/s.
			tv := m.Apply([2]float64{ux, uy})
			nv := m.Apply([2]float64{nx, ny})
			if math.Abs(math.Hypot(tv[0], tv[1])-s) > 1e-12 {
				t.Fatalf("deg=%d speed=%v: tangent stretch mismatch got %f want %f", deg, spd, math.Hypot(tv[0], tv[1]), s)
			}
			if math.Abs(math.Hypot(nv[0], nv[1])-1.0/s) > 1e-12 {
				t.Fatalf("deg=%d speed=%v: normal compression mismatch got %f want %f", deg, spd, math.Hypot(nv[0], nv[1]), 1.0/s)
			}
		}
	}

	// Verify MaxStretch cap and clamping to [1.0, 2.0].
	_, sCap := ComputeSquashStretch([2]float64{500, 0}, SquashOptions{Sensitivity: 0.1, MaxStretch: 1.35})
	if math.Abs(sCap-1.35) > 1e-12 {
		t.Fatalf("expected stretch capped at 1.35, got %f", sCap)
	}
	mClampHigh, sClampHigh := ComputeSquashStretch([2]float64{500, 0}, SquashOptions{Sensitivity: 0.1, MaxStretch: 5.0})
	if math.Abs(sClampHigh-2.0) > 1e-12 || math.Abs(mClampHigh.Det()-1.0) > 1e-12 {
		t.Fatalf("expected MaxStretch clamped to 2.0 with det=1, got s=%f det=%f", sClampHigh, mClampHigh.Det())
	}
	mClampLow, sClampLow := ComputeSquashStretch([2]float64{500, 0}, SquashOptions{Sensitivity: 0.1, MaxStretch: 0.5})
	if math.Abs(sClampLow-1.0) > 1e-12 || mClampLow != IdentityMat2D() {
		t.Fatalf("expected MaxStretch < 1.0 clamped to 1.0 (identity), got s=%f m=%+v", sClampLow, mClampLow)
	}
}

func TestApplySmearToMeshNoOpAndActiveSmear(t *testing.T) {
	// Square mesh centered at origin:
	//   0: (-10, -10) trailing
	//   1: (  0,   0) center
	//   2: ( 10, -10) leading
	//   3: ( 10,  10) leading
	//   4: (-10,  10) trailing
	rest := [][2]float64{
		{-10, -10},
		{0, 0},
		{10, -10},
		{10, 10},
		{-10, 10},
	}

	opts := SmearOptions{
		SpeedThresholdPx: 10.0,
		TrailFactor:      0.5,
		MaxSmearPx:       25.0,
		EchoCount:        3,
	}

	// 1. Below threshold: clean no-op.
	slowCur := make([][2]float64, len(rest))
	for i, v := range rest {
		slowCur[i] = [2]float64{v[0] + 6.0, v[1]}
	}
	slowRes, err := ApplySmearToMesh(rest, rest, slowCur, opts)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if slowRes.Active {
		t.Fatalf("expected Active=false below threshold")
	}
	if math.Abs(slowRes.PeakSpeedPx-6.0) > 1e-9 {
		t.Fatalf("expected PeakSpeedPx=6.0, got %f", slowRes.PeakSpeedPx)
	}
	if len(slowRes.EchoOffsets) != 0 {
		t.Fatalf("expected no echo offsets below threshold, got %v", slowRes.EchoOffsets)
	}
	for i, d := range slowRes.Deltas {
		if d != [2]float64{0, 0} {
			t.Fatalf("expected zero delta at %d below threshold, got %v", i, d)
		}
	}

	// 2. Above threshold (speed = 40 px along +X):
	//    excess = 30, pull = min(30 * 0.5, 25) = 15 px along -X.
	fastCur := make([][2]float64, len(rest))
	for i, v := range rest {
		fastCur[i] = [2]float64{v[0] + 40.0, v[1]}
	}
	fastRes, err := ApplySmearToMesh(rest, rest, fastCur, opts)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !fastRes.Active {
		t.Fatalf("expected Active=true above threshold")
	}
	if math.Abs(fastRes.PeakSpeedPx-40.0) > 1e-9 {
		t.Fatalf("expected PeakSpeedPx=40.0, got %f", fastRes.PeakSpeedPx)
	}

	// Leading vertices (indices 2, 3) must keep zero displacement (silhouette preserved).
	for _, idx := range []int{2, 3} {
		d := fastRes.Deltas[idx]
		if math.Hypot(d[0], d[1]) > 1e-9 {
			t.Fatalf("leading vertex %d should have zero smear delta, got %v", idx, d)
		}
	}

	// Trailing vertices (indices 0, 4) must pull backward along -X by 15 px.
	for _, idx := range []int{0, 4} {
		d := fastRes.Deltas[idx]
		if math.Abs(d[0]-(-15.0)) > 1e-9 || math.Abs(d[1]) > 1e-9 {
			t.Fatalf("trailing vertex %d expected (-15, 0), got %v", idx, d)
		}
	}

	// Center vertex (index 1) should pull smoothly half-way (-7.5, 0).
	if math.Abs(fastRes.Deltas[1][0]-(-7.5)) > 1e-9 || math.Abs(fastRes.Deltas[1][1]) > 1e-9 {
		t.Fatalf("center vertex expected (-7.5, 0), got %v", fastRes.Deltas[1])
	}

	// Echo offsets: 3 strictly increasing trailing offsets along -X up to 15 px.
	if len(fastRes.EchoOffsets) != 3 {
		t.Fatalf("expected 3 echo offsets, got %d", len(fastRes.EchoOffsets))
	}
	prevDist := 0.0
	for k, e := range fastRes.EchoOffsets {
		if e[0] >= 0 || math.Abs(e[1]) > 1e-9 {
			t.Fatalf("echo %d expected negative X offset, got %v", k, e)
		}
		dist := math.Hypot(e[0], e[1])
		if dist <= prevDist || dist > opts.MaxSmearPx+1e-9 {
			t.Fatalf("echo %d distance %f invalid (prev=%f max=%f)", k, dist, prevDist, opts.MaxSmearPx)
		}
		prevDist = dist
	}

	// 3. Extreme speed (500 px) must strictly clamp every vertex delta & echo to MaxSmearPx.
	extremeCur := make([][2]float64, len(rest))
	for i, v := range rest {
		extremeCur[i] = [2]float64{v[0] + 300.0, v[1] + 400.0} // speed = 500
	}
	extRes, err := ApplySmearToMesh(rest, rest, extremeCur, opts)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for i, d := range extRes.Deltas {
		if mag := math.Hypot(d[0], d[1]); mag > opts.MaxSmearPx+1e-9 {
			t.Fatalf("vertex %d delta magnitude %f exceeded MaxSmearPx %f", i, mag, opts.MaxSmearPx)
		}
	}
	for k, e := range extRes.EchoOffsets {
		if mag := math.Hypot(e[0], e[1]); mag > opts.MaxSmearPx+1e-9 {
			t.Fatalf("echo %d magnitude %f exceeded MaxSmearPx %f", k, mag, opts.MaxSmearPx)
		}
	}

	// 4. Mismatched slice lengths must return an error.
	if _, err := ApplySmearToMesh(rest, rest[:2], fastCur, opts); err == nil {
		t.Fatalf("expected error for mismatched vertex slice lengths")
	}

	// 5. EchoCount clamps cleanly to [0, 4] and partial-speed meshes leave stationary roots untouched.
	partialCur := [][2]float64{
		{-10, -10},        // stationary root
		{0, 0},            // stationary root
		{10, -10},         // stationary
		{10, 40},          // fast tip (speed 50 along +Y)
		{-10, 40},         // fast tip (speed 50 along +Y)
	}
	clampedOpts := SmearOptions{
		SpeedThresholdPx: 10.0,
		TrailFactor:      0.5,
		MaxSmearPx:       30.0,
		EchoCount:        99, // must clamp to 4
	}
	pRes, err := ApplySmearToMesh(rest, rest, partialCur, clampedOpts)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !pRes.Active || len(pRes.EchoOffsets) != 4 {
		t.Fatalf("expected Active=true and EchoCount clamped to 4, got active=%v len=%d", pRes.Active, len(pRes.EchoOffsets))
	}
	for _, idx := range []int{0, 1, 2} {
		if pRes.Deltas[idx] != [2]float64{0, 0} {
			t.Fatalf("stationary vertex %d should have zero delta, got %v", idx, pRes.Deltas[idx])
		}
	}
}

func TestDynamicsValidateAndHelpers(t *testing.T) {
	if err := PresetAnticipated.Validate(); err != nil {
		t.Fatalf("PresetAnticipated should be valid: %v", err)
	}
	if err := (DynamicsParams{F: 0, Zeta: 0.5, R: 0}).Validate(); err == nil {
		t.Fatalf("expected error for F <= 0")
	}
	if err := (DynamicsParams{F: 2.0, Zeta: -0.1, R: 0}).Validate(); err == nil {
		t.Fatalf("expected error for Zeta < 0")
	}

	sp := NewSpring1D(5.0, PresetHeavy)
	if sp.Update(0, 10.0) != 5.0 || sp.Update(-0.1, 10.0) != 5.0 {
		t.Fatalf("non-positive dt must be a safe no-op")
	}
	sp.Reset(2.0)
	if sp.Value() != 2.0 || sp.Velocity() != 0.0 {
		t.Fatalf("Reset failed: val=%f vel=%f", sp.Value(), sp.Velocity())
	}

	m, _ := ComputeSquashStretch([2]float64{100, 0}, DefaultSquashOptions())
	pivot := [2]float64{50, 50}
	if p := m.ApplyAround(pivot, pivot); p != pivot {
		t.Fatalf("ApplyAround pivot must remain fixed, got %v", p)
	}
}
