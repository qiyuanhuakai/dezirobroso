package sleevesolve

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"math"
	"testing"
)

func makeSyntheticSleeveMesh(signX float64, cols, rows int) (Mesh, [2]float64, [2]float64) {
	// Vertical-ish puff sleeve running from shoulder (0, 60) to cuff (signX*-225, 645),
	// with wider puff belly around the elbow (signX*-138, 368).
	elbow := [2]float64{signX * -138.0, 368.0}
	cuff := [2]float64{signX * -225.0, 645.0}
	sh := [2]float64{signX * -12.0, 60.0}

	verts := make([]float64, 0, cols*rows*2)
	for r := 0; r < rows; r++ {
		v := float64(r) / float64(rows-1)
		var cx, cy float64
		if v < 0.52 {
			u := v / 0.52
			cx = sh[0] + u*(elbow[0]-sh[0])
			cy = sh[1] + u*(elbow[1]-sh[1])
		} else {
			u := (v - 0.52) / 0.48
			cx = elbow[0] + u*(cuff[0]-elbow[0])
			cy = elbow[1] + u*(cuff[1]-elbow[1])
		}
		halfW := 70.0 + 48.0*math.Sin(math.Pi*v)
		for c := 0; c < cols; c++ {
			u := (float64(c)/float64(cols-1))*2.0 - 1.0
			verts = append(verts, cx+u*halfW, cy)
		}
	}
	indices := make([]int, 0, (cols-1)*(rows-1)*6)
	for r := 0; r < rows-1; r++ {
		for c := 0; c < cols-1; c++ {
			a := r*cols + c
			b := a + 1
			d := (r+1)*cols + c
			e := d + 1
			indices = append(indices, a, b, e, a, e, d)
		}
	}
	return Mesh{Verts: verts, Indices: indices}, elbow, cuff
}

func makeBentPose(el, wrRest [2]float64, bendRad, lenScale, progress, armRot float64) ArmPose {
	c, s := math.Cos(bendRad), math.Sin(bendRad)
	wx := (c*wrRest[0] - s*wrRest[1]) * lenScale
	wy := (s*wrRest[0] + c*wrRest[1]) * lenScale
	return ArmPose{
		ElbowPos:      el,
		WristPos:      [2]float64{el[0] + wx, el[1] + wy},
		Progress:      progress,
		ArmRootRotRad: armRot,
	}
}

func TestMirrorSymmetry(t *testing.T) {
	cfg := DefaultConfig()
	meshL, elL, cuffL := makeSyntheticSleeveMesh(1.0, 9, 17)
	// True mirror of meshL across X=0 (mirrored vertices AND mirrored triangle connectivity).
	meshR := Mesh{Verts: make([]float64, len(meshL.Verts)), Indices: make([]int, len(meshL.Indices))}
	for i := 0; i < len(meshL.Verts); i += 2 {
		meshR.Verts[i] = -meshL.Verts[i]
		meshR.Verts[i+1] = meshL.Verts[i+1]
	}
	for i := 0; i < len(meshL.Indices); i += 3 {
		meshR.Indices[i] = meshL.Indices[i]
		meshR.Indices[i+1] = meshL.Indices[i+2]
		meshR.Indices[i+2] = meshL.Indices[i+1]
	}
	elR := [2]float64{-elL[0], elL[1]}
	cuffR := [2]float64{-cuffL[0], cuffL[1]}
	wrL := [2]float64{-122.0, 300.0}
	wrR := [2]float64{122.0, 300.0}

	solL, err := NewSolver(meshL, elL, &cuffL, cfg)
	if err != nil {
		t.Fatalf("NewSolver L: %v", err)
	}
	solR, err := NewSolver(meshR, elR, &cuffR, cfg)
	if err != nil {
		t.Fatalf("NewSolver R: %v", err)
	}

	bend := 110.0 * math.Pi / 180.0
	resL := solL.SolveFrame(makeBentPose(elL, wrL, bend, 0.85, 1.0, 0.18))
	resR := solR.SolveFrame(makeBentPose(elR, wrR, -bend, 0.85, 1.0, -0.18))

	if !resL.ZeroInversionVerified || !resR.ZeroInversionVerified {
		t.Fatalf("expected zero inversions: L=%v R=%v", resL.ZeroInversionVerified, resR.ZeroInversionVerified)
	}

	maxDiff := 0.0
	maxI := -1
	for i := 0; i < len(resL.Points); i++ {
		dx := math.Abs(resL.Points[i][0] + resR.Points[i][0])
		dy := math.Abs(resL.Points[i][1] - resR.Points[i][1])
		if dx > maxDiff {
			maxDiff = dx
			maxI = i
		}
		if dy > maxDiff {
			maxDiff = dy
			maxI = i
		}
	}
	if maxDiff > 1e-2 {
		t.Fatalf("mirror symmetry violated: maxDiff=%.5f px at %d restL=%v restR=%v pL=%v pR=%v pinSh=(%v,%v) pinCf=(%v,%v) tV=(%.2f,%.2f)",
			maxDiff, maxI, solL.rest[maxI], solR.rest[maxI], resL.Points[maxI], resR.Points[maxI],
			solL.pinSh[maxI], solR.pinSh[maxI], solL.pinCf[maxI], solR.pinCf[maxI], solL.tV[maxI], solR.tV[maxI])
	}
	sym := CompareSymmetry(resL, resR)
	if sym.SymmetryScore < 0.999 {
		t.Fatalf("expected symmetry score >= 0.999, got %+v", sym)
	}
}

func TestInwardVsOutwardCurvatureConsistency(t *testing.T) {
	cfg := DefaultConfig()
	cfg.GravitySagPx = 0.0 // Isolate pure geometric inward vs outward curvature invariance
	meshL, elL, cuffL := makeSyntheticSleeveMesh(1.0, 9, 17)
	wrL := [2]float64{-122.0, 300.0}
	sol, err := NewSolver(meshL, elL, &cuffL, cfg)
	if err != nil {
		t.Fatal(err)
	}

	bend := 115.0 * math.Pi / 180.0
	resOut := sol.SolveFrame(makeBentPose(elL, wrL, bend, 0.88, 1.0, 0.0))
	resIn := sol.SolveFrame(makeBentPose(elL, wrL, -bend, 0.88, 1.0, 0.0))

	if !resOut.ZeroInversionVerified || !resIn.ZeroInversionVerified {
		t.Fatalf("expected zero inversions: out=%.3f in=%.3f", resOut.MinAreaRatio, resIn.MinAreaRatio)
	}
	if resOut.Curvature.BendSign == resIn.Curvature.BendSign {
		t.Fatalf("expected opposite bend signs: out=%v in=%v", resOut.Curvature.BendSign, resIn.Curvature.BendSign)
	}
	dd := math.Abs(resOut.Curvature.ElbowBellyDroopRatio - resIn.Curvature.ElbowBellyDroopRatio)
	if dd > 0.15 {
		t.Fatalf("inward vs outward droop diverged: out=%.3f in=%.3f (diff=%.3f)",
			resOut.Curvature.ElbowBellyDroopRatio, resIn.Curvature.ElbowBellyDroopRatio, dd)
	}
}

func TestZeroInversionSubsteps(t *testing.T) {
	cfg := DefaultConfig()
	meshL, elL, cuffL := makeSyntheticSleeveMesh(1.0, 9, 17)
	wrL := [2]float64{-122.0, 300.0}
	sol, err := NewSolver(meshL, elL, &cuffL, cfg)
	if err != nil {
		t.Fatal(err)
	}
	poses := make([]ArmPose, 8)
	for i := range poses {
		u := float64(i) / float64(len(poses)-1)
		poses[i] = makeBentPose(elL, wrL, u*120.0*math.Pi/180.0, 1.0-0.18*u, u, 0.15*u)
	}
	seq, err := sol.SolveSequence(poses)
	if err != nil {
		t.Fatal(err)
	}
	if !seq.ZeroInversionVerified || seq.MinAreaRatio < 0.08 || seq.MinSubstepAreaRatio < 0.05 {
		t.Fatalf("substep check failed: verified=%v minArea=%.3f minSub=%.3f",
			seq.ZeroInversionVerified, seq.MinAreaRatio, seq.MinSubstepAreaRatio)
	}
}

func TestSolveINPRoundTrip(t *testing.T) {
	mesh, el, cuff := makeSyntheticSleeveMesh(1.0, 7, 13)
	wr := [2]float64{-122.0, 300.0}
	cuffVerts := []float64{cuff[0] - 40, cuff[1] - 10, cuff[0] + 40, cuff[1] - 10, cuff[0], cuff[1] + 20}
	doc := map[string]any{
		"nodes": map[string]any{
			"uuid": 1, "name": "Root", "type": "Node",
			"transform": map[string]any{"trans": []float64{0, 0, 0}, "rot": []float64{0, 0, 0}, "scale": []float64{1, 1}},
			"children": []any{
				map[string]any{
					"uuid": 10, "name": "ArmRoot_L", "type": "Node",
					"transform": map[string]any{"trans": []float64{-212, -792, 0}, "rot": []float64{0, 0, 0}, "scale": []float64{1, 1}},
					"children": []any{
						map[string]any{
							"uuid": 11, "name": "Elbow_L", "type": "Node",
							"transform": map[string]any{"trans": []float64{el[0], el[1], 0}, "rot": []float64{0, 0, 0}, "scale": []float64{1, 1}},
							"children": []any{
								map[string]any{
									"uuid": 12, "name": "Wrist_L", "type": "Node",
									"transform": map[string]any{"trans": []float64{wr[0], wr[1], 0}, "rot": []float64{0, 0, 0}, "scale": []float64{1, 1}},
								},
							},
						},
						map[string]any{
							"uuid": 20, "name": "ball-left-sleeve", "type": "Part",
							"mesh": map[string]any{"verts": mesh.Verts, "indices": mesh.Indices},
						},
						map[string]any{
							"uuid": 21, "name": "cuff-reverse-left", "type": "Part",
							"mesh": map[string]any{"verts": cuffVerts, "indices": []int{0, 1, 2}},
						},
						map[string]any{
							"uuid": 22, "name": "petal-left-sleeve-fold", "type": "Part",
							"mesh": map[string]any{"verts": cuffVerts, "indices": []int{0, 1, 2}},
						},
					},
				},
			},
		},
		"param": []any{
			map[string]any{
				"uuid": 500, "name": "左手高位挥手", "is_vec2": false,
				"axis_points": [][]float64{{0, 0.25, 0.5, 0.75, 1.0}, {0}},
				"bindings": []any{
					map[string]any{
						"node": 11, "param_name": "transform.r.z",
						"values":           [][]float64{{0}, {0.45}, {0.95}, {1.5}, {1.95}},
						"isSet":            [][]bool{{true}, {true}, {true}, {true}, {true}},
						"interpolate_mode": "Linear",
					},
				},
			},
		},
	}
	jb, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	tail := append([]byte("TEX_SECT"), 0, 0, 0, 0)
	inp := make([]byte, 12+len(jb)+len(tail))
	copy(inp[:8], "TRNSRTS\x00")
	binary.BigEndian.PutUint32(inp[8:12], uint32(len(jb)))
	copy(inp[12:12+len(jb)], jb)
	copy(inp[12+len(jb):], tail)

	out, rep, err := SolveINP(inp, INPRequest{
		ParamName:       "左手高位挥手",
		SleeveNode:      "ball-left-sleeve",
		CuffReverseNode: "cuff-reverse-left",
		FoldNode:        "petal-left-sleeve-fold",
		HideFold:        true,
		ArmRootNode:     "ArmRoot_L",
		ElbowNode:       "Elbow_L",
		WristNode:       "Wrist_L",
		CuffRestCenter:  &cuff,
		Config:          DefaultConfig(),
	})
	if err != nil {
		t.Fatalf("SolveINP: %v", err)
	}
	if !rep.ZeroInversionVerified || rep.KeyframeCount != 5 || rep.FoldNodeHidden != "petal-left-sleeve-fold" {
		t.Fatalf("unexpected report: %+v", rep)
	}
	if !bytes.HasPrefix(out, []byte("TRNSRTS\x00")) || !bytes.HasSuffix(out, tail) {
		t.Fatal("output INP framing or TEX_SECT tail corrupted")
	}
}

func TestWidthConservationAndArmScaleSymmetry(t *testing.T) {
	cfg := DefaultConfig()
	meshL, elL, cuffL := makeSyntheticSleeveMesh(1.0, 9, 17)
	meshR, elR, cuffR := makeSyntheticSleeveMesh(-1.0, 9, 17)
	wrL := [2]float64{-122.0, 300.0}
	wrR := [2]float64{122.0, 300.0}

	solL, err := NewSolver(meshL, elL, &cuffL, cfg)
	if err != nil {
		t.Fatal(err)
	}
	solR, err := NewSolver(meshR, elR, &cuffR, cfg)
	if err != nil {
		t.Fatal(err)
	}

	bend := 115.0 * math.Pi / 180.0
	poseOut := makeBentPose(elL, wrL, bend, 0.88, 1.0, 0.17)
	poseOut.ArmRootScale = 1.00
	poseIn := makeBentPose(elL, wrL, -bend, 0.88, 1.0, 0.17)
	poseIn.ArmRootScale = 1.00
	resOut := solL.SolveFrame(poseOut)
	resIn := solL.SolveFrame(poseIn)

	if !resOut.ZeroInversionVerified || !resIn.ZeroInversionVerified {
		t.Fatalf("expected zero inversions: out=%.3f in=%.3f", resOut.MinAreaRatio, resIn.MinAreaRatio)
	}
	if resOut.Curvature.MinWidthRatio < 0.82 || resOut.Curvature.MeanWidthRatio < 0.90 {
		t.Fatalf("outward sleeve narrowed too much: min=%.3f mean=%.3f", resOut.Curvature.MinWidthRatio, resOut.Curvature.MeanWidthRatio)
	}
	if resIn.Curvature.MinWidthRatio < 0.82 || resIn.Curvature.MeanWidthRatio < 0.90 {
		t.Fatalf("inward sleeve narrowed too much: min=%.3f mean=%.3f", resIn.Curvature.MinWidthRatio, resIn.Curvature.MeanWidthRatio)
	}

	// Compare 1.00x left wave vs 0.74x right mic world-space width symmetry.
	poseR := makeBentPose(elR, wrR, -bend, 0.88, 1.0, -0.35)
	poseR.ArmRootScale = 0.74
	resR := solR.SolveFrame(poseR)
	if !resR.ZeroInversionVerified {
		t.Fatalf("0.74x scaled sleeve inverted: min=%.3f sub=%.3f", resR.MinAreaRatio, resR.MinSubstepAreaRatio)
	}
	wd := math.Abs(resOut.Curvature.MeanWidthRatio - resR.Curvature.MeanWidthRatio)
	if wd > 0.15 {
		t.Fatalf("world-space width diverged between 1.00x and 0.74x sleeves: L=%.3f R=%.3f (diff=%.3f)",
			resOut.Curvature.MeanWidthRatio, resR.Curvature.MeanWidthRatio, wd)
	}
}
