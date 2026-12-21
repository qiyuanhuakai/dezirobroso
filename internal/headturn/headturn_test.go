package headturn

import (
	"math"
	"testing"
)

func makeRectVerts(cx, cy, halfW, halfH float64) [][2]float64 {
	return [][2]float64{
		{cx - halfW, cy - halfH},
		{cx, cy - halfH},
		{cx + halfW, cy - halfH},
		{cx - halfW, cy},
		{cx, cy},
		{cx + halfW, cy},
		{cx - halfW, cy + halfH},
		{cx, cy + halfH},
		{cx + halfW, cy + halfH},
	}
}

func standardHeadRig() ([]PartMesh, TurnOptions) {
	// Head centered at (200, 200) with HeadRadiusX = 100, HeadRadiusY = 120.
	pivot := [2]float64{200, 200}
	opts := DefaultTurnOptions()
	opts.HeadPivot = pivot
	opts.HeadRadiusX = 100
	opts.HeadRadiusY = 120

	parts := []PartMesh{
		{ID: "hair_back", Role: "hair_back", Origin: [2]float64{200, 210}, RestVerts: makeRectVerts(200, 210, 120, 140)},
		{ID: "ear_L", Role: "ear_L", Origin: [2]float64{100, 205}, RestVerts: makeRectVerts(100, 205, 15, 28)},
		{ID: "ear_R", Role: "ear_R", Origin: [2]float64{300, 205}, RestVerts: makeRectVerts(300, 205, 15, 28)},
		{ID: "face", Role: "face", Origin: [2]float64{200, 200}, RestVerts: makeRectVerts(200, 200, 95, 115)},
		{ID: "eye_L", Role: "eye_L", Origin: [2]float64{160, 185}, RestVerts: makeRectVerts(160, 185, 18, 12)},
		{ID: "eye_R", Role: "eye_R", Origin: [2]float64{240, 185}, RestVerts: makeRectVerts(240, 185, 18, 12)},
		{ID: "nose", Role: "nose", Origin: [2]float64{200, 210}, RestVerts: makeRectVerts(200, 210, 6, 10)},
		{ID: "mouth", Role: "mouth", Origin: [2]float64{200, 245}, RestVerts: makeRectVerts(200, 245, 20, 8)},
		{ID: "hair_side_L", Role: "hair_side_L", Origin: [2]float64{110, 220}, RestVerts: makeRectVerts(110, 220, 18, 80)},
		{ID: "hair_side_R", Role: "hair_side_R", Origin: [2]float64{290, 220}, RestVerts: makeRectVerts(290, 220, 18, 80)},
		{ID: "hair_front", Role: "hair_front", Origin: [2]float64{200, 145}, RestVerts: makeRectVerts(200, 145, 90, 45)},
		{ID: "neck", Role: "neck", Origin: [2]float64{200, 340}, RestVerts: makeRectVerts(200, 340, 30, 35)},
		{ID: "torso", Role: "torso", Origin: [2]float64{200, 430}, RestVerts: makeRectVerts(200, 430, 110, 80)},
	}
	return parts, opts
}

func TestIdentityAtRest(t *testing.T) {
	parts, opts := standardHeadRig()

	// Also attach reference poses to ensure zero-pinned RBF preserves exact rest identity.
	opts.ReferencePoses = []ReferencePose{
		{
			Yaw:   1.0,
			Pitch: 0.0,
			PartLandmarks: map[string][]LandmarkTarget{
				"nose": {{Rest: [2]float64{200, 210}, Target: [2]float64{245, 212}}},
			},
		},
	}

	for _, gridSize := range []int{3, 5} {
		opts.GridCols = gridSize
		opts.GridRows = gridSize
		res, err := SynthesizeGrid(parts, opts)
		if err != nil {
			t.Fatalf("SynthesizeGrid(%dx%d) failed: %v", gridSize, gridSize, err)
		}

		mid := gridSize / 2
		if res.YawKeys[mid] != 0 || res.PitchKeys[mid] != 0 {
			t.Fatalf("center keys = (%v, %v), want (0, 0)", res.YawKeys[mid], res.PitchKeys[mid])
		}

		for _, p := range parts {
			centerVerts := res.DeformGrids[p.ID][mid][mid]
			for vi, d := range centerVerts {
				if d[0] != 0 || d[1] != 0 {
					t.Errorf("grid %dx%d part %q vert[%d] at (Yaw=0,Pitch=0) = %v, want exact [0, 0]",
						gridSize, gridSize, p.ID, vi, d)
				}
			}
			rollCenter := res.RollDeforms[p.ID][mid]
			for vi, d := range rollCenter {
				if d[0] != 0 || d[1] != 0 {
					t.Errorf("grid %dx%d part %q vert[%d] at Roll=0 = %v, want exact [0, 0]",
						gridSize, gridSize, p.ID, vi, d)
				}
			}
		}
	}
}

func TestLeftRightMirrorSymmetry(t *testing.T) {
	parts, opts := standardHeadRig()
	opts.GridCols = 3
	opts.GridRows = 3

	res, err := SynthesizeGrid(parts, opts)
	if err != nil {
		t.Fatalf("SynthesizeGrid failed: %v", err)
	}

	// For makeRectVerts (3x3 row-major), mirroring left<->right swaps col 0 and col 2 on each row.
	mirrorIdx := []int{2, 1, 0, 5, 4, 3, 8, 7, 6}
	pairs := [][2]string{
		{"eye_L", "eye_R"},
		{"ear_L", "ear_R"},
		{"hair_side_L", "hair_side_R"},
	}

	const tol = 1e-12
	for _, pair := range pairs {
		leftID, rightID := pair[0], pair[1]
		leftGrid := res.DeformGrids[leftID]
		rightGrid := res.DeformGrids[rightID]

		// Verify across EVERY Pitch row (top, middle, bottom) for Yaw=+1 vs Yaw=-1.
		for row := 0; row < opts.GridRows; row++ {
			leftAtPosYaw := leftGrid[row][2]   // Yaw = +1
			rightAtNegYaw := rightGrid[row][0] // Yaw = -1
			leftAtNegYaw := leftGrid[row][0]   // Yaw = -1
			rightAtPosYaw := rightGrid[row][2] // Yaw = +1

			for vi, mvi := range mirrorIdx {
				if diff := math.Abs(leftAtPosYaw[vi][0] + rightAtNegYaw[mvi][0]); diff > tol {
					t.Errorf("%s/%s row %d vert %d: dx(L,+1)=%v vs -dx(R,-1)=%v (diff=%g)",
						leftID, rightID, row, vi, leftAtPosYaw[vi][0], -rightAtNegYaw[mvi][0], diff)
				}
				if diff := math.Abs(leftAtPosYaw[vi][1] - rightAtNegYaw[mvi][1]); diff > tol {
					t.Errorf("%s/%s row %d vert %d: dy(L,+1)=%v vs dy(R,-1)=%v (diff=%g)",
						leftID, rightID, row, vi, leftAtPosYaw[vi][1], rightAtNegYaw[mvi][1], diff)
				}
				if diff := math.Abs(leftAtNegYaw[vi][0] + rightAtPosYaw[mvi][0]); diff > tol {
					t.Errorf("%s/%s row %d vert %d: dx(L,-1)=%v vs -dx(R,+1)=%v (diff=%g)",
						leftID, rightID, row, vi, leftAtNegYaw[vi][0], -rightAtPosYaw[mvi][0], diff)
				}
				if diff := math.Abs(leftAtNegYaw[vi][1] - rightAtPosYaw[mvi][1]); diff > tol {
					t.Errorf("%s/%s row %d vert %d: dy(L,-1)=%v vs dy(R,+1)=%v (diff=%g)",
						leftID, rightID, row, vi, leftAtNegYaw[vi][1], rightAtPosYaw[mvi][1], diff)
				}
			}
		}

		// Foreshortening ratios must also be mirror symmetric.
		repL := res.Foreshorten[leftID]
		repR := res.Foreshorten[rightID]
		if diff := math.Abs(repL.FarWidthRatio - repR.FarWidthRatio); diff > tol {
			t.Errorf("%s/%s FarWidthRatio mismatch: %v vs %v", leftID, rightID, repL.FarWidthRatio, repR.FarWidthRatio)
		}
		if diff := math.Abs(repL.NearWidthRatio - repR.NearWidthRatio); diff > tol {
			t.Errorf("%s/%s NearWidthRatio mismatch: %v vs %v", leftID, rightID, repL.NearWidthRatio, repR.NearWidthRatio)
		}
	}

	// Check zSort track mirror symmetry for ear_L vs ear_R.
	zL := res.ZSortTracks["ear_L"]
	zR := res.ZSortTracks["ear_R"]
	if len(zL) == 0 || len(zL) != len(zR) {
		t.Fatalf("unexpected zSort track lengths: ear_L=%d ear_R=%d", len(zL), len(zR))
	}
	for i := range zL {
		j := len(zR) - 1 - i
		if math.Abs(zL[i].Yaw+zR[j].Yaw) > tol || math.Abs(zL[i].Delta-zR[j].Delta) > tol {
			t.Errorf("zSort mirror mismatch: ear_L[%d]=%+v vs ear_R[%d]=%+v", i, zL[i], j, zR[j])
		}
	}
}

func TestTrue25DParallaxOrdering(t *testing.T) {
	// Place single center-line test vertices at the exact same (200, 200) pivot
	// so horizontal shift differences are purely driven by 2.5D depth BaseZ.
	pivot := [2]float64{200, 200}
	opts := DefaultTurnOptions()
	opts.HeadPivot = pivot
	opts.HeadRadiusX = 100
	opts.HeadRadiusY = 120

	parts := []PartMesh{
		{ID: "nose", Role: "nose", Origin: pivot, RestVerts: [][2]float64{pivot}},
		{ID: "face", Role: "face", Origin: pivot, RestVerts: [][2]float64{pivot}},
		{ID: "hair_back", Role: "hair_back", Origin: pivot, RestVerts: [][2]float64{pivot}},
	}

	res, err := SynthesizeGrid(parts, opts)
	if err != nil {
		t.Fatalf("SynthesizeGrid failed: %v", err)
	}

	// Row 1 = Pitch 0, Col 2 = Yaw +1.
	noseDX := res.DeformGrids["nose"][1][2][0][0]
	faceDX := res.DeformGrids["face"][1][2][0][0]
	backDX := res.DeformGrids["hair_back"][1][2][0][0]

	if !(noseDX > faceDX && faceDX > 0) {
		t.Fatalf("expected noseDX > faceDX > 0 under positive Yaw, got nose=%.4f face=%.4f", noseDX, faceDX)
	}
	if !(backDX < 0) {
		t.Fatalf("expected hair_back DX < 0 (opposite direction) under positive Yaw, got %.4f", backDX)
	}
	if math.Abs(noseDX/faceDX) < 2.5 {
		t.Errorf("expected strong 2.5D parallax ratio nose/face >= 2.5 (BaseZ +0.45 vs +0.15), got %.3f", noseDX/faceDX)
	}

	// Also verify vertical Pitch parallax ordering at Row 2 = Pitch +1, Col 1 = Yaw 0.
	noseDY := res.DeformGrids["nose"][2][1][0][1]
	faceDY := res.DeformGrids["face"][2][1][0][1]
	backDY := res.DeformGrids["hair_back"][2][1][0][1]
	if !(noseDY > faceDY && faceDY > 0 && backDY < 0) {
		t.Fatalf("expected noseDY > faceDY > 0 > backDY under positive Pitch, got nose=%.4f face=%.4f back=%.4f",
			noseDY, faceDY, backDY)
	}
}

func TestEarForeshorteningAndZSortFlip(t *testing.T) {
	parts, opts := standardHeadRig()
	opts.MaxYawDeg = 35.0
	opts.GridCols = 5
	opts.GridRows = 5

	res, err := SynthesizeGrid(parts, opts)
	if err != nil {
		t.Fatalf("SynthesizeGrid failed: %v", err)
	}

	for _, earID := range []string{"ear_L", "ear_R"} {
		rep, ok := res.Foreshorten[earID]
		if !ok {
			t.Fatalf("missing ForeshortenReport for %s", earID)
		}
		if rep.FarWidthRatio >= 0.85 {
			t.Errorf("%s FarWidthRatio = %.4f, want < 0.85 at Yaw=35°", earID, rep.FarWidthRatio)
		}
		if rep.MaxDXSpanRatio < 0.18 {
			t.Errorf("%s MaxDXSpanRatio = %.4f, want >= 0.18 (FAIL_EAR_YAW_NO_FORESHORTEN)", earID, rep.MaxDXSpanRatio)
		}
		if !rep.MonotonicFar {
			t.Errorf("%s expected MonotonicFar = true", earID)
		}
		if !rep.PassesAudit {
			t.Errorf("%s expected PassesAudit = true, report = %+v", earID, rep)
		}

		// Verify no vertex foldover on the far side (inner X stays strictly ordered vs outer X).
		var farCol int
		if earID == "ear_R" {
			farCol = 4 // Yaw = +1
		} else {
			farCol = 0 // Yaw = -1
		}
		var part PartMesh
		for _, p := range parts {
			if p.ID == earID {
				part = p
				break
			}
		}
		deltas := res.DeformGrids[earID][2][farCol] // Pitch = 0, extreme far Yaw
		// In makeRectVerts, index 3 is left edge (mid-row), index 5 is right edge (mid-row).
		xLeft := part.RestVerts[3][0] + deltas[3][0]
		xRight := part.RestVerts[5][0] + deltas[5][0]
		if xRight <= xLeft {
			t.Errorf("%s folded over on far side: xLeft=%.3f xRight=%.3f", earID, xLeft, xRight)
		}

		// Verify zSort occlusion flip track.
		track, ok := res.ZSortTracks[earID]
		if !ok || len(track) < 3 {
			t.Fatalf("%s missing valid ZSortTrack: %+v", earID, track)
		}
		foundZero := false
		for i, k := range track {
			if i > 0 && k.Yaw <= track[i-1].Yaw {
				t.Errorf("%s ZSortTrack not strictly ascending at idx %d: %+v", earID, i, track)
			}
			if k.Yaw == 0 {
				foundZero = true
				if k.Delta != 0 {
					t.Errorf("%s ZSortTrack rest delta = %v, want 0", earID, k.Delta)
				}
			}
		}
		if !foundZero {
			t.Errorf("%s ZSortTrack missing rest key Yaw=0", earID)
		}
		first, last := track[0], track[len(track)-1]
		if earID == "ear_R" {
			// ear_R turns behind at Yaw=+1 (positive delta) and forward at Yaw=-1 (negative delta).
			if !(last.Delta > 0 && first.Delta < 0) {
				t.Errorf("ear_R zSort flip signs wrong: Yaw=-1 delta=%v (want <0), Yaw=+1 delta=%v (want >0)",
					first.Delta, last.Delta)
			}
		} else {
			// ear_L turns behind at Yaw=-1 (positive delta) and forward at Yaw=+1 (negative delta).
			if !(first.Delta > 0 && last.Delta < 0) {
				t.Errorf("ear_L zSort flip signs wrong: Yaw=-1 delta=%v (want >0), Yaw=+1 delta=%v (want <0)",
					first.Delta, last.Delta)
			}
		}
	}

	// Non-flipping center parts (nose, face, hair_back) should not emit zSort flip tracks.
	for _, id := range []string{"nose", "face", "hair_back"} {
		if track, exists := res.ZSortTracks[id]; exists && len(track) > 0 {
			t.Errorf("unexpected zSort flip track for center part %q: %+v", id, track)
		}
	}
}

func TestFiveByFiveGridAndReferencePosesRBF(t *testing.T) {
	parts, opts := standardHeadRig()
	opts.GridCols = 5
	opts.GridRows = 5

	// Artist-drawn 3/4 right view (Yaw=+1, Pitch=0) and looking-down view (Yaw=0, Pitch=+1),
	// including a duplicate landmark point to verify ridge-regularized RBF stability.
	noseCenter := [2]float64{200, 210}
	artistNoseRight := [2]float64{242, 206}
	artistNoseDown := [2]float64{200, 238}

	opts.ReferencePoses = []ReferencePose{
		{
			Yaw:   1.0,
			Pitch: 0.0,
			PartLandmarks: map[string][]LandmarkTarget{
				"nose": {
					{Rest: noseCenter, Target: artistNoseRight},
					{Rest: noseCenter, Target: artistNoseRight}, // duplicate stress test
				},
				"face": {
					{Rest: [2]float64{295, 200}, Target: [2]float64{282, 202}},
					{Rest: [2]float64{200, 315}, Target: [2]float64{222, 312}},
				},
			},
			GlobalLandmarks: []LandmarkTarget{
				{Rest: [2]float64{200, 145}, Target: [2]float64{226, 147}},
			},
		},
		{
			Yaw:   0.0,
			Pitch: 1.0,
			PartLandmarks: map[string][]LandmarkTarget{
				"nose": {
					{Rest: noseCenter, Target: artistNoseDown},
				},
			},
		},
	}

	res, err := SynthesizeGrid(parts, opts)
	if err != nil {
		t.Fatalf("SynthesizeGrid(5x5 + RBF) failed: %v", err)
	}

	if len(res.YawKeys) != 5 || len(res.PitchKeys) != 5 {
		t.Fatalf("expected 5x5 keys, got %dx%d", len(res.YawKeys), len(res.PitchKeys))
	}

	// 1. Zero NaN / Inf across every grid cell, roll key, and report.
	for id, grid := range res.DeformGrids {
		if len(grid) != 5 {
			t.Fatalf("part %q grid rows = %d, want 5", id, len(grid))
		}
		for r := range grid {
			if len(grid[r]) != 5 {
				t.Fatalf("part %q grid row %d cols = %d, want 5", id, r, len(grid[r]))
			}
			for c := range grid[r] {
				for vi, d := range grid[r][c] {
					if !isFinite2(d) {
						t.Fatalf("non-finite delta in part %q [%d][%d][%d]: %v", id, r, c, vi, d)
					}
				}
			}
		}
	}

	// 2. Verify reference pose landmark tracking on nose center (vert index 4) at Yaw=+1, Pitch=0.
	// With two references (1,0) and (0,1), the corner-coupling overlap is small (<10%),
	// so the nose center should land within ~3px of the artist target (vs >15px without RBF).
	noRefOpts := opts
	noRefOpts.ReferencePoses = nil
	baseRes, err := SynthesizeGrid(parts, noRefOpts)
	if err != nil {
		t.Fatalf("baseline SynthesizeGrid failed: %v", err)
	}

	noseDeltaRBF := res.DeformGrids["nose"][2][4][4]
	noseDeltaBase := baseRes.DeformGrids["nose"][2][4][4]
	posRBF := [2]float64{noseCenter[0] + noseDeltaRBF[0], noseCenter[1] + noseDeltaRBF[1]}
	posBase := [2]float64{noseCenter[0] + noseDeltaBase[0], noseCenter[1] + noseDeltaBase[1]}
	errRBF := math.Hypot(posRBF[0]-artistNoseRight[0], posRBF[1]-artistNoseRight[1])
	errBase := math.Hypot(posBase[0]-artistNoseRight[0], posBase[1]-artistNoseRight[1])
	if errRBF >= errBase*0.35 {
		t.Errorf("RBF did not pull nose cleanly toward artist target: errRBF=%.3f errBase=%.3f (posRBF=%v target=%v)",
			errRBF, errBase, posRBF, artistNoseRight)
	}

	// 3. Verify genuine non-additive 3D corner coupling on face corner vertex (top-right, index 2)
	// at (Pitch=+1, Yaw=+1) compared to pure additive delta(0,+1) + delta(+1,0).
	faceGrid := baseRes.DeformGrids["face"]
	cornerDelta := faceGrid[4][4][2]
	pureYaw := faceGrid[2][4][2]
	purePitch := faceGrid[4][2][2]
	couplingMag := math.Hypot(
		cornerDelta[0]-(pureYaw[0]+purePitch[0]),
		cornerDelta[1]-(pureYaw[1]+purePitch[1]),
	)
	if couplingMag < 0.5 {
		t.Errorf("expected genuine 3D Euler coupled diagonal difference >= 0.5px, got %.4fpx", couplingMag)
	}

	// 4. Verify smoothness along the 5x5 grid rows/cols (bounded discrete second differences).
	for _, id := range []string{"nose", "face", "eye_L", "ear_R"} {
		g := res.DeformGrids[id]
		for r := 0; r < 5; r++ {
			for c := 1; c < 4; c++ {
				prev := g[r][c-1][4]
				cur := g[r][c][4]
				next := g[r][c+1][4]
				d2x := math.Abs(next[0] - 2*cur[0] + prev[0])
				d2y := math.Abs(next[1] - 2*cur[1] + prev[1])
				if d2x > 25.0 || d2y > 25.0 {
					t.Errorf("part %q row %d col %d abrupt curvature jump: d2=(%.2f, %.2f)", id, r, c, d2x, d2y)
				}
			}
		}
	}
}

func TestDefaultDepthRolesAndSurfaces(t *testing.T) {
	roles := []string{
		"nose", "mouth",
		"eye_L", "eye_R", "iris_L", "iris_R", "brow_L", "brow_R", "lash_L", "lash_R",
		"blush", "face",
		"hair_front", "hair_side_L", "hair_side_R", "ear_L", "ear_R", "hair_back",
		"neck", "torso", "accessory", "unknown_custom",
	}
	for _, r := range roles {
		spec := DefaultDepthForRole(r)
		if spec.Surface != SurfaceEllipsoid && spec.Surface != SurfaceCylinder && spec.Surface != SurfacePlane {
			t.Errorf("role %q has invalid SurfaceKind %q", r, spec.Surface)
		}
		if spec.ParallaxScale <= 0 {
			t.Errorf("role %q has non-positive ParallaxScale %v", r, spec.ParallaxScale)
		}
		// SurfaceZ must stay finite and left-right symmetric even far outside unit circle.
		for _, nx := range []float64{0, 0.5, 1.0, 1.5, 3.0} {
			for _, ny := range []float64{-2.0, 0, 0.8, 2.5} {
				zPos := SurfaceZ(spec, nx, ny)
				zNeg := SurfaceZ(spec, -nx, ny)
				if !isFinite(zPos) || !isFinite(zNeg) {
					t.Fatalf("role %q SurfaceZ(%v,%v) non-finite", r, nx, ny)
				}
				if math.Abs(zPos-zNeg) > 1e-12 {
					t.Errorf("role %q SurfaceZ not symmetric in nx: (%v)=%v vs (%v)=%v", r, nx, zPos, -nx, zNeg)
				}
			}
		}
	}

	// Verify SurfacePlane is constant everywhere, SurfaceCylinder is independent of ny,
	// and SurfaceEllipsoid varies with both nx and ny.
	planeSpec := DepthSpec{Surface: SurfacePlane, BaseZ: 0.25, Curvature: 0.4}
	if SurfaceZ(planeSpec, 0.8, 0.9) != 0.25 {
		t.Errorf("SurfacePlane varied with coordinates: got %v, want 0.25", SurfaceZ(planeSpec, 0.8, 0.9))
	}
	cylSpec := DepthSpec{Surface: SurfaceCylinder, BaseZ: 0.2, Curvature: 0.3}
	if SurfaceZ(cylSpec, 0.5, -0.9) != SurfaceZ(cylSpec, 0.5, 1.2) {
		t.Errorf("SurfaceCylinder varied with ny")
	}
	if SurfaceZ(cylSpec, 0.8, 0) >= SurfaceZ(cylSpec, 0.1, 0) {
		t.Errorf("SurfaceCylinder failed to curve backward as |nx| increased")
	}
	ellSpec := DepthSpec{Surface: SurfaceEllipsoid, BaseZ: 0.2, Curvature: 0.3}
	if SurfaceZ(ellSpec, 0, 0.8) >= SurfaceZ(ellSpec, 0, 0.1) {
		t.Errorf("SurfaceEllipsoid failed to curve backward as |ny| increased")
	}
}

func TestAutoBoundsRollAndValidation(t *testing.T) {
	parts, _ := standardHeadRig()
	// Leave HeadPivot and HeadRadius zero so SynthesizeGrid infers them from "face".
	res, err := SynthesizeGrid(parts, TurnOptions{})
	if err != nil {
		t.Fatalf("SynthesizeGrid with auto-inferred bounds failed: %v", err)
	}
	if res.ResolvedOptions.HeadRadiusX <= 0 || res.ResolvedOptions.HeadRadiusY <= 0 {
		t.Fatalf("expected inferred positive head radii, got %+v", res.ResolvedOptions)
	}
	// Verify RollDeforms rotates a top-of-head vertex to the right under positive Roll.
	topFaceVert := res.RollDeforms["face"][2][1] // Roll=+1, top-center vertex (200, 85) -> y < pivotY
	if topFaceVert[0] <= 0 {
		t.Errorf("expected clockwise Roll=+1 to shift top-of-head vertex in +X, got dx=%.4f", topFaceVert[0])
	}

	// Verify ProjectPoint and ProjectPart agree when no ReferencePoses are configured.
	pt := parts[6].RestVerts[4] // nose center
	pDelta := ProjectPoint(pt, DefaultDepthForRole("nose"), 0.5, -0.5, 0.25, res.ResolvedOptions)
	partDeltas := ProjectPart(parts[6], 0.5, -0.5, 0.25, res.ResolvedOptions)
	if math.Abs(pDelta[0]-partDeltas[4][0]) > 1e-12 || math.Abs(pDelta[1]-partDeltas[4][1]) > 1e-12 {
		t.Errorf("ProjectPoint %v != ProjectPart %v", pDelta, partDeltas[4])
	}

	// Error validation cases.
	if _, err := SynthesizeGrid(nil, TurnOptions{}); err == nil {
		t.Errorf("expected error for empty parts")
	}
	if _, err := SynthesizeGrid([]PartMesh{{ID: "", Role: "face"}}, TurnOptions{}); err == nil {
		t.Errorf("expected error for empty part ID")
	}
	if _, err := SynthesizeGrid([]PartMesh{
		{ID: "dup", Role: "face", RestVerts: makeRectVerts(0, 0, 50, 50)},
		{ID: "dup", Role: "nose", RestVerts: makeRectVerts(0, 0, 5, 5)},
	}, TurnOptions{}); err == nil {
		t.Errorf("expected error for duplicate part ID")
	}
	if _, err := SynthesizeGrid(parts, TurnOptions{GridCols: 1}); err == nil {
		t.Errorf("expected error for GridCols=1")
	}
	if _, err := SynthesizeGrid([]PartMesh{
		{ID: "bad", Role: "face", RestVerts: [][2]float64{{math.NaN(), 0}}},
	}, TurnOptions{HeadRadiusX: 100, HeadRadiusY: 100}); err == nil {
		t.Errorf("expected error for NaN vertex")
	}

	// Custom Depth override & single-reference exact RBF target reproduction.
	customDepth := &DepthSpec{
		Surface:       SurfacePlane,
		BaseZ:         0.60,
		ParallaxScale: 1.0,
	}
	targetPt := [2]float64{260, 215}
	overrideOpts := DefaultTurnOptions()
	overrideOpts.HeadPivot = [2]float64{200, 200}
	overrideOpts.HeadRadiusX = 100
	overrideOpts.HeadRadiusY = 120
	overrideOpts.ReferencePoses = []ReferencePose{
		{
			Yaw:   1.0,
			Pitch: 0.0,
			PartLandmarks: map[string][]LandmarkTarget{
				"nose": {{Rest: [2]float64{200, 200}, Target: targetPt}},
			},
		},
	}
	ovRes, err := SynthesizeGrid([]PartMesh{
		{ID: "custom_nose", Role: "nose", Origin: [2]float64{200, 200}, RestVerts: [][2]float64{{200, 200}}, Depth: customDepth},
	}, overrideOpts)
	if err != nil {
		t.Fatalf("SynthesizeGrid with Depth override failed: %v", err)
	}
	d := ovRes.DeformGrids["custom_nose"][1][2][0] // Pitch=0, Yaw=+1
	gotPt := [2]float64{200 + d[0], 200 + d[1]}
	if math.Hypot(gotPt[0]-targetPt[0], gotPt[1]-targetPt[1]) > 1e-3 {
		t.Errorf("single-reference RBF target mismatch: got %v, want %v", gotPt, targetPt)
	}
}
