package rigtransfer

import (
	"math"
	"testing"

	"dezirobroso/internal/skeleton"
)

// makeGridMesh creates an (nx x ny) triangulated rectangular grid mesh over
// [x0, x1] x [y0, y1], optionally deformed by a coordinate warp function.
func makeGridMesh(
	nx, ny int,
	x0, y0, x1, y1 float64,
	warp func(u, v float64) [2]float64,
) ([][2]float64, [][3]int) {
	verts := make([][2]float64, 0, nx*ny)
	for j := 0; j < ny; j++ {
		v := float64(j) / float64(ny-1)
		for i := 0; i < nx; i++ {
			u := float64(i) / float64(nx-1)
			if warp != nil {
				verts = append(verts, warp(u, v))
			} else {
				verts = append(verts, [2]float64{
					x0 + u*(x1-x0),
					y0 + v*(y1-y0),
				})
			}
		}
	}
	tris := make([][3]int, 0, 2*(nx-1)*(ny-1))
	for j := 0; j < ny-1; j++ {
		for i := 0; i < nx-1; i++ {
			a := j*nx + i
			b := j*nx + (i + 1)
			c := (j+1)*nx + (i + 1)
			d := (j+1)*nx + i
			tris = append(tris, [3]int{a, b, c}, [3]int{a, c, d})
		}
	}
	return verts, tris
}

func checkMVCProperties(t *testing.T, name string, cage [][2]float64, pt [2]float64, tol float64) []float64 {
	t.Helper()
	w := ComputeMVC(cage, pt)
	if len(w) != len(cage) {
		t.Fatalf("%s: expected %d weights, got %d", name, len(cage), len(w))
	}
	var sumW float64
	var rx, ry float64
	for i, wi := range w {
		if math.IsNaN(wi) || math.IsInf(wi, 0) {
			t.Fatalf("%s: weight[%d] is non-finite (%v)", name, i, wi)
		}
		sumW += wi
		rx += wi * cage[i][0]
		ry += wi * cage[i][1]
	}
	if math.Abs(sumW-1.0) > tol {
		t.Errorf("%s: partition of unity violated: sum=%g (want 1.0)", name, sumW)
	}
	errPos := math.Hypot(rx-pt[0], ry-pt[1])
	if errPos > tol {
		t.Errorf("%s: linear precision violated at %v: recon=(%g,%g) err=%g", name, pt, rx, ry, errPos)
	}
	return w
}

func TestComputeMVC_NonConvexLShapeAndStar(t *testing.T) {
	// Non-convex L-shaped polygon (CCW).
	lShape := [][2]float64{
		{0, 0},
		{100, 0},
		{100, 40},
		{40, 40}, // reflex corner
		{40, 100},
		{0, 100},
	}

	testPoints := []struct {
		label string
		pt    [2]float64
	}{
		{"interior_lower_arm", [2]float64{70, 20}},
		{"interior_upper_arm", [2]float64{20, 70}},
		{"interior_near_reflex", [2]float64{38, 38}},
		{"interior_corner_bisector", [2]float64{39.9, 39.9}},
		{"edge_midpoint_bottom", [2]float64{50, 0}},
		{"edge_quarter_reflex", [2]float64{55, 40}},
		{"near_edge_eps", [2]float64{50, 1e-8}},
		{"exact_vertex_0", [2]float64{0, 0}},
		{"exact_reflex_vertex", [2]float64{40, 40}},
		{"exterior_concave_notch", [2]float64{70, 70}},
		{"exterior_far", [2]float64{140, 120}},
		{"exterior_negative", [2]float64{-25, 30}},
	}

	for _, tc := range testPoints {
		w := checkMVCProperties(t, "L-CCW/"+tc.label, lShape, tc.pt, 1e-9)
		if tc.label == "exact_reflex_vertex" && math.Abs(w[3]-1.0) > 1e-12 {
			t.Errorf("exact reflex vertex weight[3]=%g, want 1.0", w[3])
		}
		if tc.label == "edge_midpoint_bottom" {
			if math.Abs(w[0]-0.5) > 1e-12 || math.Abs(w[1]-0.5) > 1e-12 {
				t.Errorf("edge midpoint weights = (%g, %g), want (0.5, 0.5)", w[0], w[1])
			}
		}
	}

	// Verify CW orientation gives identical linear precision & partition of unity.
	lShapeCW := make([][2]float64, len(lShape))
	copy(lShapeCW, lShape)
	reversePoints(lShapeCW)
	for _, tc := range testPoints {
		checkMVCProperties(t, "L-CW/"+tc.label, lShapeCW, tc.pt, 1e-9)
	}

	// Non-convex 5-pointed star polygon.
	star := make([][2]float64, 10)
	for i := 0; i < 10; i++ {
		ang := float64(i) * math.Pi / 5.0
		rad := 80.0
		if i%2 == 1 {
			rad = 30.0
		}
		star[i] = [2]float64{rad * math.Cos(ang), rad * math.Sin(ang)}
	}
	starPts := [][2]float64{
		{0, 0},
		{55, 0},
		{-20, 12},
		star[0],
		star[3],
		{0.5 * (star[0][0] + star[1][0]), 0.5 * (star[0][1] + star[1][1])},
		{45, 35},   // exterior concave valley
		{-95, -80}, // exterior far
	}
	for i, pt := range starPts {
		checkMVCProperties(t, "Star/pt"+string(rune('0'+i)), star, pt, 1e-9)
	}
}

func TestExtractOrderedBoundaryAndResample(t *testing.T) {
	// 1. Grid mesh with an interior hole removed: ExtractOrderedBoundary must
	// return the outer boundary loop (not the hole!).
	verts, allTris := makeGridMesh(5, 5, 0, 0, 100, 100, nil)
	var trisWithHole [][3]int
	for _, tri := range allTris {
		// Remove the central cell (i=2, j=2): vertices 12,13,18,17.
		cx := (verts[tri[0]][0] + verts[tri[1]][0] + verts[tri[2]][0]) / 3.0
		cy := (verts[tri[0]][1] + verts[tri[1]][1] + verts[tri[2]][1]) / 3.0
		if cx > 50 && cx < 75 && cy > 50 && cy < 75 {
			continue
		}
		trisWithHole = append(trisWithHole, tri)
	}

	bound := ExtractOrderedBoundary(verts, trisWithHole)
	if len(bound) != 16 {
		t.Fatalf("expected 16 outer boundary vertices on 5x5 grid with hole, got %d", len(bound))
	}
	area := polygonSignedArea(bound)
	if math.Abs(area-10000.0) > 1e-6 {
		t.Errorf("expected outer boundary area 10000 (CCW), got %g", area)
	}

	// 2. ResampleClosedLoop: uniform arc-length spacing & invariance to cyclic
	// rotation and winding reversal.
	rA := ResampleClosedLoop(bound, 48)
	if len(rA) != 48 {
		t.Fatalf("expected 48 resampled vertices, got %d", len(rA))
	}
	// Check uniform spacing (perimeter=400, step=400/48=8.333...).
	expectedStep := 400.0 / 48.0
	for i := 0; i < len(rA); i++ {
		j := (i + 1) % len(rA)
		d := dist2(rA[i], rA[j])
		if d > expectedStep+1e-6 || d < expectedStep*0.7 {
			t.Errorf("segment %d chord length %g outside expected range around %g", i, d, expectedStep)
		}
	}

	// Shift & reverse input polygon; canonical start-angle alignment must
	// produce the exact same resampled loop!
	shiftedCW := make([][2]float64, len(bound))
	for i := range bound {
		shiftedCW[i] = bound[(i+7)%len(bound)]
	}
	reversePoints(shiftedCW)
	rB := ResampleClosedLoop(shiftedCW, 48)
	for i := range rA {
		if d := dist2(rA[i], rB[i]); d > 1e-7 {
			t.Fatalf("canonical start-angle alignment mismatch at %d: %v vs %v (dist=%g)", i, rA[i], rB[i], d)
		}
	}
}

func TestTransferPart_IdentityAllMethods(t *testing.T) {
	verts, tris := makeGridMesh(6, 8, 10, 20, 90, 180, nil)
	n := len(verts)

	sway := make([][2]float64, n)
	puff := make([][2]float64, n)
	skin := &skeleton.PartSkin{Vertices: make([]skeleton.VertexInfluence, n)}
	for i, v := range verts {
		tY := (v[1] - 20) / 160.0
		sway[i] = [2]float64{12.0 * tY * tY, -2.0 * tY}
		puff[i] = [2]float64{0.15 * (v[0] - 50), 0}
		skin.Vertices[i] = skeleton.VertexInfluence{
			Weights: []skeleton.BoneWeight{
				{Bone: "upper_arm", Weight: 1.0 - tY},
				{Bone: "forearm", Weight: tY},
			},
		}
	}
	skin.NormalizeWeights()

	anchors := map[string][2]float64{
		"shoulder_pin": {50, 35},
		"elbow_pin":    {50, 100},
		"cuff_pin":     {50, 165},
	}

	src := PartSource{
		Name:      "sleeve",
		RestVerts: verts,
		Tris:      tris,
		ParamDeforms: map[string][][][2]float64{
			"Arm::Sway": {sway},
			"Arm::Puff": {puff},
		},
		Skin:    skin,
		Anchors: anchors,
	}
	dst := PartTarget{
		Name:      "sleeve",
		RestVerts: verts,
		Tris:      tris,
	}

	for _, method := range []string{MethodHybrid, MethodMVC, MethodRBF} {
		t.Run(method, func(t *testing.T) {
			opts := DefaultOptions()
			opts.Method = method
			tp, rep, err := TransferPart(src, dst, opts)
			if err != nil {
				t.Fatalf("TransferPart(%s): %v", method, err)
			}
			if rep.MaxResidualPx > 1e-5 {
				t.Errorf("%s: identity MaxResidualPx=%g, want < 1e-5", method, rep.MaxResidualPx)
			}
			if rep.RemainingFolds != 0 {
				t.Errorf("%s: identity RemainingFolds=%d, want 0", method, rep.RemainingFolds)
			}

			// Verify deltas match source to near-zero residual.
			var maxDeltaErr float64
			for i := 0; i < n; i++ {
				got := tp.ParamDeforms["Arm::Sway"][0][i]
				if errD := dist2(got, sway[i]); errD > maxDeltaErr {
					maxDeltaErr = errD
				}
			}
			if maxDeltaErr > 1e-4 {
				t.Errorf("%s: identity delta max error=%g, want < 1e-4", method, maxDeltaErr)
			}

			// Verify skin weights match source.
			for i := 0; i < n; i++ {
				var sum float64
				for _, bw := range tp.Skin.Vertices[i].Weights {
					sum += bw.Weight
				}
				if math.Abs(sum-1.0) > 1e-9 {
					t.Errorf("%s: vert %d skin weight sum=%g", method, i, sum)
				}
			}

			// Verify anchors match source.
			for k, want := range anchors {
				got := tp.Anchors[k]
				if d := dist2(got, want); d > 1e-5 {
					t.Errorf("%s: anchor %q mismatch: got %v want %v (dist=%g)", method, k, got, want, d)
				}
			}
		})
	}
}

func TestTransferPart_WidenedSleeveAndReshapedGarment(t *testing.T) {
	// Source: fitted sleeve (5x9 grid, width 40px, height 160px).
	srcVerts, srcTris := makeGridMesh(5, 9, -20, 0, 20, 160, nil)
	nSrc := len(srcVerts)

	sway := make([][2]float64, nSrc)
	puff := make([][2]float64, nSrc)
	srcSkin := &skeleton.PartSkin{Vertices: make([]skeleton.VertexInfluence, nSrc)}
	for i, v := range srcVerts {
		tY := v[1] / 160.0 // 0 at shoulder, 1 at cuff
		sway[i] = [2]float64{14.0 * tY * tY, -2.5 * tY}
		puff[i] = [2]float64{0.25 * v[0] * tY, 0}
		srcSkin.Vertices[i] = skeleton.VertexInfluence{
			Weights: []skeleton.BoneWeight{
				{Bone: "upper_arm", Weight: 1.0 - tY},
				{Bone: "forearm", Weight: tY},
			},
		}
	}
	srcSkin.NormalizeWeights()

	src := PartSource{
		Name:      "fitted_sleeve",
		RestVerts: srcVerts,
		Tris:      srcTris,
		ParamDeforms: map[string][][][2]float64{
			"Sleeve::Sway": {sway},
			"Sleeve::Puff": {puff},
		},
		Skin: srcSkin,
		Anchors: map[string][2]float64{
			"elbow_pin":  {0, 80},
			"cuff_pin_L": {-12, 148},
			"cuff_pin_R": {12, 148},
		},
	}

	// Target: redesigned wider flared kimono sleeve with completely different
	// vertex count (7x12 = 84 verts vs 45 verts), 2x wider at the cuff and
	// shifted +10px horizontally.
	dstVerts, dstTris := makeGridMesh(7, 12, 0, 0, 1, 1, func(u, v float64) [2]float64 {
		// Half-width grows smoothly from 24px at shoulder to 55px at cuff.
		halfW := 24.0 + 31.0*v*v
		x := 10.0 + (2*u-1)*halfW
		y := v * 175.0
		return [2]float64{x, y}
	})
	dst := PartTarget{
		Name:      "kimono_sleeve",
		RestVerts: dstVerts,
		Tris:      dstTris,
	}

	opts := DefaultOptions()
	tp, rep, err := TransferPart(src, dst, opts)
	if err != nil {
		t.Fatalf("TransferPart widened sleeve: %v", err)
	}

	if rep.TransferredParams != 2 || rep.TransferredKeys != 2 {
		t.Fatalf("unexpected param counts: %+v", rep)
	}
	if !rep.TransferredSkin {
		t.Fatalf("expected TransferredSkin=true")
	}
	if rep.TransferredAnchors != 3 {
		t.Fatalf("expected 3 transferred anchors, got %d", rep.TransferredAnchors)
	}
	if rep.RemainingFolds != 0 {
		t.Errorf("widened sleeve produced %d folded triangles, want 0", rep.RemainingFolds)
	}
	for name, keys := range tp.ParamDeforms {
		for ki, deltas := range keys {
			if folds := CountFoldedTriangles(dstVerts, deltas, dstTris, opts.MinAreaRatio); folds != 0 {
				t.Errorf("param %s key %d has %d folded triangles", name, ki, folds)
			}
		}
	}

	// Verify proportional Jacobian scaling on Sleeve::Puff: since the kimono cuff
	// is ~2.75x wider than the fitted sleeve (55 vs 20), right-edge cuff puff
	// delta should be significantly larger than the source max puff (5px).
	puffOut := tp.ParamDeforms["Sleeve::Puff"][0]
	cuffRightIdx := 11*7 + 6 // bottom-right corner
	if puffOut[cuffRightIdx][0] <= 7.0 {
		t.Errorf("expected wider cuff puff delta > 7px via local Jacobian scaling, got %v", puffOut[cuffRightIdx])
	}

	// Compare with PreserveMagnitude=true: cuff puff should stay close to source (~5px).
	optsMag := DefaultOptions()
	optsMag.PreserveMagnitude = true
	tpMag, _, err := TransferPart(src, dst, optsMag)
	if err != nil {
		t.Fatalf("TransferPart PreserveMagnitude: %v", err)
	}
	puffMag := tpMag.ParamDeforms["Sleeve::Puff"][0][cuffRightIdx]
	if math.Abs(math.Hypot(puffMag[0], puffMag[1])-5.0) > 1.5 {
		t.Errorf("expected PreserveMagnitude puff ~5px, got %v", puffMag)
	}

	// Verify bone weights are normalized to 1.0 on every target vertex and vary
	// smoothly from upper_arm at shoulder to forearm at cuff.
	if len(tp.Skin.Vertices) != len(dstVerts) {
		t.Fatalf("skin vertex count mismatch: got %d want %d", len(tp.Skin.Vertices), len(dstVerts))
	}
	boneW := func(vi int, bone string) float64 {
		for _, bw := range tp.Skin.Vertices[vi].Weights {
			if bw.Bone == bone {
				return bw.Weight
			}
		}
		return 0
	}
	for vi, inf := range tp.Skin.Vertices {
		if len(inf.Weights) == 0 {
			t.Fatalf("dst vert %d has no bone weights", vi)
		}
		var sum float64
		for _, bw := range inf.Weights {
			if bw.Weight < 0 || math.IsNaN(bw.Weight) {
				t.Fatalf("dst vert %d invalid weight %v", vi, bw)
			}
			sum += bw.Weight
		}
		if math.Abs(sum-1.0) > 1e-9 {
			t.Errorf("dst vert %d skin weights sum=%g, want 1.0", vi, sum)
		}
	}
	shoulderUpper := boneW(3, "upper_arm") // top center
	cuffForearm := boneW(11*7+3, "forearm")
	if shoulderUpper < 0.9 || cuffForearm < 0.9 {
		t.Errorf("expected shoulder upper_arm >= 0.9 (%g) and cuff forearm >= 0.9 (%g)", shoulderUpper, cuffForearm)
	}

	// Verify cloth anchors land strictly inside the new kimono sleeve boundary
	// and preserve anatomical ordering (elbow above cuff, left cuff < right cuff).
	dstBound := ExtractOrderedBoundary(dstVerts, dstTris)
	for name, pos := range tp.Anchors {
		if !pointInPolygon(pos, dstBound) {
			t.Errorf("transferred anchor %q landed outside new sleeve boundary: %v", name, pos)
		}
	}
	elbow := tp.Anchors["elbow_pin"]
	cuffL := tp.Anchors["cuff_pin_L"]
	cuffR := tp.Anchors["cuff_pin_R"]
	if !(elbow[1] < cuffL[1] && elbow[1] < cuffR[1]) {
		t.Errorf("anchor vertical order broken: elbow=%v cuffL=%v cuffR=%v", elbow, cuffL, cuffR)
	}
	if !(cuffL[0] < cuffR[0] && (cuffR[0]-cuffL[0]) > 40.0) {
		t.Errorf("cuff anchors did not widen with kimono sleeve: cuffL=%v cuffR=%v", cuffL, cuffR)
	}
}

func TestTransferPart_RepairFoldsHealsAggressiveDelta(t *testing.T) {
	verts, tris := makeGridMesh(6, 6, 0, 0, 100, 100, nil)
	n := len(verts)

	// Intentionally aggressive deformation that violently folds central vertices
	// across their neighbors.
	aggressive := make([][2]float64, n)
	for i, v := range verts {
		aggressive[i] = [2]float64{3.0, 1.5} // gentle baseline motion
		if v[0] > 35 && v[0] < 65 && v[1] > 35 && v[1] < 65 {
			aggressive[i] = [2]float64{85.0, -70.0} // extreme spike folding adjacent tris
		}
	}

	src := PartSource{
		Name:      "cloth",
		RestVerts: verts,
		Tris:      tris,
		ParamDeforms: map[string][][][2]float64{
			"Cloth::Extreme": {aggressive},
		},
	}
	dstVerts, dstTris := makeGridMesh(7, 7, -5, 0, 115, 105, nil)
	dst := PartTarget{
		Name:      "cloth_new",
		RestVerts: dstVerts,
		Tris:      dstTris,
	}

	// First run with RepairFolds=false to confirm raw transfer contains folds.
	optsNoRepair := DefaultOptions()
	optsNoRepair.RepairFolds = false
	_, repRaw, err := TransferPart(src, dst, optsNoRepair)
	if err != nil {
		t.Fatalf("TransferPart(no repair): %v", err)
	}
	if repRaw.DetectedFolds == 0 || repRaw.RemainingFolds == 0 {
		t.Fatalf("expected raw aggressive transfer to detect folds, got %+v", repRaw)
	}
	if repRaw.RepairedFolds != 0 {
		t.Errorf("expected RepairedFolds=0 when RepairFolds=false, got %d", repRaw.RepairedFolds)
	}

	// Now run with RepairFolds=true: all folds must be healed!
	optsRepair := DefaultOptions()
	optsRepair.RepairFolds = true
	tp, repHealed, err := TransferPart(src, dst, optsRepair)
	if err != nil {
		t.Fatalf("TransferPart(repair): %v", err)
	}
	if repHealed.RepairedFolds <= 0 {
		t.Errorf("expected RepairedFolds > 0, got %+v", repHealed)
	}
	if repHealed.RemainingFolds != 0 {
		t.Errorf("expected RemainingFolds == 0 after repair, got %d", repHealed.RemainingFolds)
	}
	if got := CountFoldedTriangles(dstVerts, tp.ParamDeforms["Cloth::Extreme"][0], dstTris, optsRepair.MinAreaRatio); got != 0 {
		t.Errorf("CountFoldedTriangles after repair = %d, want 0", got)
	}
}

func TestTransferPart_ExplicitLandmarksAndExtrapolation(t *testing.T) {
	// Source is a compact square mesh [0,100]^2.
	srcVerts, srcTris := makeGridMesh(5, 5, 0, 0, 100, 100, nil)
	deform := make([][2]float64, len(srcVerts))
	for i, v := range srcVerts {
		deform[i] = [2]float64{0.1 * v[0], 0.05 * v[1]}
	}

	// Target has vertices extending slightly outside its explicit inner boundary
	// (testing TPS extrapolation) plus an explicit interior landmark pin.
	dstVerts, dstTris := makeGridMesh(6, 6, -15, -10, 130, 115, nil)
	src := PartSource{
		Name:      "bodice",
		RestVerts: srcVerts,
		Tris:      srcTris,
		ParamDeforms: map[string][][][2]float64{
			"Breath": {deform},
		},
		Anchors: map[string][2]float64{
			"collar_center": {50, 25},
		},
	}
	dst := PartTarget{
		Name:      "bodice_v2",
		RestVerts: dstVerts,
		Tris:      dstTris,
		// Explicit boundary slightly inset so outer vertices test smooth RBF extrapolation.
		Boundary: [][2]float64{{0, 0}, {110, 0}, {110, 100}, {0, 100}},
	}

	opts := DefaultOptions()
	opts.ExplicitLandmarks = []LandmarkPair{
		{Src: [2]float64{50, 25}, Dst: [2]float64{62, 32}},
	}

	tp, rep, err := TransferPart(src, dst, opts)
	if err != nil {
		t.Fatalf("TransferPart landmarks: %v", err)
	}
	if rep.ExtrapolatedVerts == 0 {
		t.Errorf("expected some extrapolated vertices outside inset boundary, got 0")
	}
	gotAnchor := tp.Anchors["collar_center"]
	if d := dist2(gotAnchor, [2]float64{62, 32}); d > 1e-3 {
		t.Errorf("explicit landmark pin not respected: got %v want (62,32) dist=%g", gotAnchor, d)
	}
	for i, d := range tp.ParamDeforms["Breath"][0] {
		if math.IsNaN(d[0]) || math.IsNaN(d[1]) || math.IsInf(d[0], 0) || math.IsInf(d[1], 0) {
			t.Fatalf("extrapolated delta[%d] is non-finite: %v", i, d)
		}
	}
}

func TestTransferAll_BatchMigration(t *testing.T) {
	sleeveV, sleeveT := makeGridMesh(4, 6, 0, 0, 40, 120, nil)
	torsoV, torsoT := makeGridMesh(5, 5, 0, 0, 100, 120, nil)

	sleeveDeltas := make([][2]float64, len(sleeveV))
	sleeveSkin := &skeleton.PartSkin{Vertices: make([]skeleton.VertexInfluence, len(sleeveV))}
	for i, v := range sleeveV {
		ty := v[1] / 120.0
		sleeveDeltas[i] = [2]float64{8 * ty, 0}
		sleeveSkin.Vertices[i] = skeleton.VertexInfluence{
			Weights: []skeleton.BoneWeight{{Bone: "arm", Weight: 1}},
		}
	}

	torsoDeltas := make([][2]float64, len(torsoV))
	for i, v := range torsoV {
		torsoDeltas[i] = [2]float64{0, -4 * (1 - v[1]/120.0)}
	}

	sources := []PartSource{
		{
			Name:      "sleeve_L",
			RestVerts: sleeveV,
			Tris:      sleeveT,
			ParamDeforms: map[string][][][2]float64{
				"Arm::Swing": {sleeveDeltas},
			},
			Skin:    sleeveSkin,
			Anchors: map[string][2]float64{"cuff": {20, 110}},
		},
		{
			Name:      "torso",
			RestVerts: torsoV,
			Tris:      torsoT,
			ParamDeforms: map[string][][][2]float64{
				"Body::Breath": {torsoDeltas},
			},
			Anchors: map[string][2]float64{"chest_pin": {50, 40}},
		},
	}

	wideSleeveV, wideSleeveT := makeGridMesh(6, 8, -10, 0, 60, 130, nil)
	newTorsoV, newTorsoT := makeGridMesh(6, 6, -5, 0, 105, 125, nil)
	ribbonV, ribbonT := makeGridMesh(3, 3, 0, 0, 20, 40, nil)

	targets := []PartTarget{
		{Name: "kimono_sleeve_L", RestVerts: wideSleeveV, Tris: wideSleeveT},
		{Name: "torso", RestVerts: newTorsoV, Tris: newTorsoT},
		{Name: "ribbon_new", RestVerts: ribbonV, Tris: ribbonT},
	}

	partMap := map[string]string{
		"kimono_sleeve_L": "sleeve_L",
	}

	res, err := TransferAll(sources, targets, partMap, DefaultOptions())
	if err != nil {
		t.Fatalf("TransferAll: %v", err)
	}
	r := res.Report
	if r.MatchedParts != 2 {
		t.Errorf("MatchedParts=%d, want 2", r.MatchedParts)
	}
	if len(r.UnmatchedTargets) != 1 || r.UnmatchedTargets[0] != "ribbon_new" {
		t.Errorf("UnmatchedTargets=%v, want [ribbon_new]", r.UnmatchedTargets)
	}
	if r.TransferredParams != 2 {
		t.Errorf("TransferredParams=%d, want 2", r.TransferredParams)
	}
	if r.TransferredSkins != 1 {
		t.Errorf("TransferredSkins=%d, want 1", r.TransferredSkins)
	}
	if r.TransferredAnchors != 2 {
		t.Errorf("TransferredAnchors=%d, want 2", r.TransferredAnchors)
	}
	if len(res.Parts) != 2 {
		t.Fatalf("len(res.Parts)=%d, want 2", len(res.Parts))
	}
}

func TestTransferPart_NonConvexLShapedAndRotatedSleeve(t *testing.T) {
	// Build a non-convex L-shaped triangulated mesh (a bent sleeve).
	makeLMesh := func(armW, armLen, scaleX, scaleY, rotDeg float64) ([][2]float64, [][3]int) {
		// 5x5 grid with the top-right 2x2 quadrant removed -> clean L-shape.
		const nx, ny = 5, 5
		idxMap := make(map[[2]int]int)
		var verts [][2]float64
		rad := rotDeg * math.Pi / 180.0
		cr, sr := math.Cos(rad), math.Sin(rad)
		for j := 0; j < ny; j++ {
			for i := 0; i < nx; i++ {
				if i > 2 && j > 2 {
					continue
				}
				u := float64(i) / float64(nx-1)
				v := float64(j) / float64(ny-1)
				x := u * armLen * scaleX
				y := v * armW * scaleY
				rx := cr*x - sr*y
				ry := sr*x + cr*y
				idxMap[[2]int{i, j}] = len(verts)
				verts = append(verts, [2]float64{rx, ry})
			}
		}
		var tris [][3]int
		for j := 0; j < ny-1; j++ {
			for i := 0; i < nx-1; i++ {
				if i >= 2 && j >= 2 {
					continue
				}
				a := idxMap[[2]int{i, j}]
				b := idxMap[[2]int{i + 1, j}]
				c := idxMap[[2]int{i + 1, j + 1}]
				d := idxMap[[2]int{i, j + 1}]
				tris = append(tris, [3]int{a, b, c}, [3]int{a, c, d})
			}
		}
		return verts, tris
	}

	srcV, srcT := makeLMesh(100, 100, 1.0, 1.0, 0)
	dstV, dstT := makeLMesh(100, 100, 1.25, 1.15, 20)

	deform := make([][2]float64, len(srcV))
	skin := &skeleton.PartSkin{Vertices: make([]skeleton.VertexInfluence, len(srcV))}
	for i, v := range srcV {
		tX := v[0] / 100.0
		deform[i] = [2]float64{5.0 * tX, 3.0 * (v[1] / 100.0)}
		skin.Vertices[i] = skeleton.VertexInfluence{
			Weights: []skeleton.BoneWeight{
				{Bone: "shoulder", Weight: 1 - 0.5*tX},
				{Bone: "wrist", Weight: 0.5 * tX},
			},
		}
	}
	skin.NormalizeWeights()

	src := PartSource{
		Name:      "bent_sleeve",
		RestVerts: srcV,
		Tris:      srcT,
		ParamDeforms: map[string][][][2]float64{
			"Bend": {deform},
		},
		Skin: skin,
		Anchors: map[string][2]float64{
			"inner_elbow": {25, 25},
			"lower_cuff":  {80, 25},
			"upper_cuff":  {25, 80},
		},
	}
	dst := PartTarget{
		Name:      "bent_sleeve_wide",
		RestVerts: dstV,
		Tris:      dstT,
	}

	tp, rep, err := TransferPart(src, dst, DefaultOptions())
	if err != nil {
		t.Fatalf("TransferPart non-convex L-shape: %v", err)
	}
	if rep.RemainingFolds != 0 {
		t.Errorf("non-convex L-shape transfer had %d folded triangles", rep.RemainingFolds)
	}

	dstBound := ExtractOrderedBoundary(dstV, dstT)
	for name, pos := range tp.Anchors {
		if !pointInPolygon(pos, dstBound) {
			t.Errorf("non-convex L-shape anchor %q landed outside dst boundary: %v", name, pos)
		}
	}

	for vi, inf := range tp.Skin.Vertices {
		var sum float64
		for _, bw := range inf.Weights {
			sum += bw.Weight
		}
		if math.Abs(sum-1.0) > 1e-9 {
			t.Errorf("non-convex vert %d skin weight sum=%g", vi, sum)
		}
	}
}

