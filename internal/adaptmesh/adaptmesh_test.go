package adaptmesh

import (
	"math"
	"testing"

	"dezirobroso/internal/rigtransfer"
	"dezirobroso/internal/skeleton"
)

func makeGridMesh(nx, ny int, x0, y0, x1, y1 float64) ([][2]float64, [][3]int) {
	verts := make([][2]float64, 0, nx*ny)
	for j := 0; j < ny; j++ {
		v := float64(j) / float64(ny-1)
		for i := 0; i < nx; i++ {
			u := float64(i) / float64(nx-1)
			verts = append(verts, [2]float64{
				x0 + u*(x1-x0),
				y0 + v*(y1-y0),
			})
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

func makeLocalizedBendDeltas(verts [][2]float64, cx, cy, radius, amp float64) [][2]float64 {
	deltas := make([][2]float64, len(verts))
	for i, p := range verts {
		dx := p[0] - cx
		dy := p[1] - cy
		r := math.Hypot(dx, dy)
		if r < radius {
			t := 1.0 - r/radius
			w := t * t * (3.0 - 2.0*t) // smooth C1 bump
			// Eyelid/pinch vertical bend localized smoothly inside radius.
			deltas[i] = [2]float64{
				0.25 * amp * w * (dx / radius),
				amp * w * math.Sin(math.Pi*dy/(2*radius)),
			}
		}
	}
	return deltas
}

func makeLinearSkin(verts [][2]float64, xStart, xEnd float64) *skeleton.PartSkin {
	ps := &skeleton.PartSkin{
		Vertices: make([]skeleton.VertexInfluence, len(verts)),
	}
	for i, p := range verts {
		var t float64
		if p[0] <= xStart {
			t = 0
		} else if p[0] >= xEnd {
			t = 1
		} else {
			t = (p[0] - xStart) / (xEnd - xStart)
		}
		var ws []skeleton.BoneWeight
		if t < 1 {
			ws = append(ws, skeleton.BoneWeight{Bone: "upper", Weight: 1 - t})
		}
		if t > 0 {
			ws = append(ws, skeleton.BoneWeight{Bone: "lower", Weight: t})
		}
		ps.Vertices[i] = skeleton.VertexInfluence{Weights: ws}
	}
	ps.NormalizeWeights()
	return ps
}

func verifyMeshInvariants(t *testing.T, res *RemeshPartResult) {
	t.Helper()
	if res.AfterVerts < 3 || res.AfterVerts > MaxMeshVertices {
		t.Fatalf("%s: vertex count %d outside [3, %d]", res.Name, res.AfterVerts, MaxMeshVertices)
	}
	if res.AfterTris < 1 || res.AfterTris > MaxMeshTriangles {
		t.Fatalf("%s: triangle count %d outside [1, %d]", res.Name, res.AfterTris, MaxMeshTriangles)
	}
	if len(res.RestVerts) != res.AfterVerts || len(res.UVs) != res.AfterVerts || len(res.Tris) != res.AfterTris {
		t.Fatalf("%s: array lengths out of sync with counts", res.Name)
	}

	used := make([]bool, res.AfterVerts)
	edges := make(map[[2]int]bool, res.AfterTris*3)
	for ti, tri := range res.Tris {
		for j, vi := range tri {
			if vi < 0 || vi >= res.AfterVerts {
				t.Fatalf("%s: tri %d vertex %d out of range", res.Name, ti, vi)
			}
			used[vi] = true
			e := [2]int{vi, tri[(j+1)%3]}
			if edges[e] {
				t.Fatalf("%s: tri %d repeats oriented edge %v", res.Name, ti, e)
			}
			edges[e] = true
		}
		area := triSignedArea2(res.RestVerts[tri[0]], res.RestVerts[tri[1]], res.RestVerts[tri[2]])
		if area <= 1e-10 {
			t.Fatalf("%s: tri %d inverted/degenerate CCW area2=%g", res.Name, ti, area)
		}
	}
	for vi, u := range used {
		if !u {
			t.Fatalf("%s: unused vertex %d", res.Name, vi)
		}
	}
	for vi, uv := range res.UVs {
		if math.IsNaN(uv[0]) || math.IsInf(uv[0], 0) || uv[0] < 0 || uv[0] > 1 ||
			math.IsNaN(uv[1]) || math.IsInf(uv[1], 0) || uv[1] < 0 || uv[1] > 1 {
			t.Fatalf("%s: UV[%d]=%v outside [0,1]", res.Name, vi, uv)
		}
	}
	for pName, keys := range res.ParamDeforms {
		for ki, deltas := range keys {
			folds := rigtransfer.CountFoldedTriangles(res.RestVerts, deltas, res.Tris, 0.05)
			if folds != 0 {
				t.Errorf("%s param %q key %d: %d folded triangles remaining", res.Name, pName, ki, folds)
			}
		}
	}
}

func TestComputeStrainHeatmap_MixedRigidAndHotspot(t *testing.T) {
	verts, tris := makeGridMesh(21, 11, 0, 0, 200, 100)
	deltas := makeLocalizedBendDeltas(verts, 50, 50, 28, -10.0)
	params := map[string][][][2]float64{
		"blink": {deltas},
	}

	rep, err := ComputeStrainHeatmap(verts, tris, params, nil)
	if err != nil {
		t.Fatalf("ComputeStrainHeatmap failed: %v", err)
	}
	if len(rep.VertStrain) != len(verts) || len(rep.TriStrain) != len(tris) {
		t.Fatalf("unexpected strain lengths: verts=%d tris=%d", len(rep.VertStrain), len(rep.TriStrain))
	}
	if rep.MaxStrain <= 0.1 {
		t.Fatalf("expected significant max strain at bending hotspot, got %g", rep.MaxStrain)
	}
	if len(rep.HotspotVerts) == 0 {
		t.Fatal("expected non-empty HotspotVerts")
	}

	var maxRigid float64
	var maxHot float64
	for i, p := range verts {
		s := rep.VertStrain[i]
		if p[0] >= 120 {
			if s > maxRigid {
				maxRigid = s
			}
		} else if math.Hypot(p[0]-50, p[1]-50) <= 30 {
			if s > maxHot {
				maxHot = s
			}
		}
	}
	if maxRigid > 1e-9 {
		t.Errorf("expected ~0 strain on rigid zone (x>=120), got max=%g", maxRigid)
	}
	if maxHot < 0.2 {
		t.Errorf("expected strong strain spike inside hotspot, got max=%g", maxHot)
	}
	for _, vi := range rep.HotspotVerts {
		p := verts[vi]
		if p[0] > 95 {
			t.Errorf("hotspot vertex %d at %v leaked into rigid zone", vi, p)
		}
	}
}

func TestComputeStrainHeatmap_RigidMotionInvariant(t *testing.T) {
	verts, tris := makeGridMesh(10, 10, 0, 0, 100, 100)
	trans := make([][2]float64, len(verts))
	rot := make([][2]float64, len(verts))
	ang := math.Pi / 4
	c, s := math.Cos(ang), math.Sin(ang)
	for i, p := range verts {
		trans[i] = [2]float64{25, -17}
		rx := c*(p[0]-50) - s*(p[1]-50) + 50
		ry := s*(p[0]-50) + c*(p[1]-50) + 50
		rot[i] = [2]float64{rx - p[0], ry - p[1]}
	}
	rep, err := ComputeStrainHeatmap(verts, tris, map[string][][][2]float64{
		"rigid_move": {trans, rot},
	}, nil)
	if err != nil {
		t.Fatalf("ComputeStrainHeatmap failed: %v", err)
	}
	if rep.MaxStrain > 1e-9 {
		t.Errorf("expected Green-Lagrange strain ~0 under rigid translation/rotation, got %g", rep.MaxStrain)
	}
	if len(rep.HotspotVerts) != 0 {
		t.Errorf("expected no hotspots under rigid motion, got %v", rep.HotspotVerts)
	}
}

func TestComputeStrainHeatmap_SkinWeightGradient(t *testing.T) {
	verts, tris := makeGridMesh(21, 7, 0, 0, 200, 60)
	skin := makeLinearSkin(verts, 80, 120)

	rep, err := ComputeStrainHeatmap(verts, tris, nil, skin)
	if err != nil {
		t.Fatalf("ComputeStrainHeatmap failed: %v", err)
	}
	if rep.MaxStrain <= 0 {
		t.Fatalf("expected positive strain from skin weight transition, got %g", rep.MaxStrain)
	}
	var maxEnd, maxJoint float64
	for i, p := range verts {
		if p[0] <= 60 || p[0] >= 140 {
			if rep.VertStrain[i] > maxEnd {
				maxEnd = rep.VertStrain[i]
			}
		} else if p[0] >= 90 && p[0] <= 110 {
			if rep.VertStrain[i] > maxJoint {
				maxJoint = rep.VertStrain[i]
			}
		}
	}
	if maxEnd > 1e-9 {
		t.Errorf("expected zero weight-gradient strain on constant-weight ends, got %g", maxEnd)
	}
	if maxJoint <= 0.1 {
		t.Errorf("expected elevated weight-gradient strain at joint band, got %g", maxJoint)
	}
}

func TestAdaptiveRemeshPart_MixedRigidAndBendHotspot(t *testing.T) {
	verts, tris := makeGridMesh(21, 11, 0, 0, 200, 100)
	deltas := makeLocalizedBendDeltas(verts, 50, 50, 28, -9.0)
	skin := makeLinearSkin(verts, 35, 65)
	src := rigtransfer.PartSource{
		Name:      "eyelid_panel",
		RestVerts: verts,
		Tris:      tris,
		ParamDeforms: map[string][][][2]float64{
			"blink": {deltas},
		},
		Skin: skin,
		Anchors: map[string][2]float64{
			"lash_tip": {50, 35},
		},
	}

	opts := DefaultOptions()
	opts.TargetRatio = 0.60
	res, err := AdaptiveRemeshPart(src, opts)
	if err != nil {
		t.Fatalf("AdaptiveRemeshPart failed: %v", err)
	}
	verifyMeshInvariants(t, res)

	t.Logf("verts: %d -> %d (reduction=%.1f%%), tris: %d -> %d, maxErr=%.3fpx, repairedFolds=%d",
		res.BeforeVerts, res.AfterVerts, res.VertexReductionRatio*100,
		res.BeforeTris, res.AfterTris, res.MaxErrorPx, res.RepairedFolds)

	if res.VertexReductionRatio < 0.25 {
		t.Errorf("expected >= 25%% vertex reduction, got %.1f%% (%d -> %d)",
			res.VertexReductionRatio*100, res.BeforeVerts, res.AfterVerts)
	}

	// Compare vertex density (verts / area) inside the bending hotspot vs rigid right half.
	const hotX0, hotX1, hotY0, hotY1 = 20.0, 80.0, 20.0, 80.0
	const rigX0, rigX1, rigY0, rigY1 = 120.0, 195.0, 15.0, 85.0
	hotCount, rigCount := 0, 0
	for _, p := range res.RestVerts {
		if p[0] >= hotX0 && p[0] <= hotX1 && p[1] >= hotY0 && p[1] <= hotY1 {
			hotCount++
		}
		if p[0] >= rigX0 && p[0] <= rigX1 && p[1] >= rigY0 && p[1] <= rigY1 {
			rigCount++
		}
	}
	hotDensity := float64(hotCount) / ((hotX1 - hotX0) * (hotY1 - hotY0))
	rigDensity := float64(rigCount) / ((rigX1 - rigX0) * (rigY1 - rigY0))
	t.Logf("density: hotspot=%d verts (%.5f/px^2) vs rigid=%d verts (%.5f/px^2)",
		hotCount, hotDensity, rigCount, rigDensity)
	if hotDensity <= rigDensity*1.4 {
		t.Errorf("expected hotspot density (%.5f) significantly higher than rigid density (%.5f)",
			hotDensity, rigDensity)
	}

	if res.MaxErrorPx > 1.5 {
		t.Errorf("expected tight deformed approximation error <= 1.5px, got %.3fpx", res.MaxErrorPx)
	}

	// Verify skin weights & anchor transferred properly.
	if res.Skin == nil || len(res.Skin.Vertices) != res.AfterVerts {
		t.Fatalf("expected transferred skin weights for %d verts, got %v", res.AfterVerts, res.Skin)
	}
	anchor, ok := res.Anchors["lash_tip"]
	if !ok {
		t.Fatal("expected anchor 'lash_tip' to be transferred")
	}
	if d := math.Hypot(anchor[0]-50, anchor[1]-35); d > 1.0 {
		t.Errorf("anchor 'lash_tip' drifted to %v (err=%.3fpx)", anchor, d)
	}
}

func TestAdaptiveRemeshPart_ConcaveLShapeAndErrors(t *testing.T) {
	// Invalid inputs return errors cleanly.
	if _, err := ComputeStrainHeatmap(nil, nil, nil, nil); err == nil {
		t.Error("expected error on empty ComputeStrainHeatmap")
	}
	if _, err := AdaptiveRemeshPart(rigtransfer.PartSource{Name: "empty"}, DefaultOptions()); err == nil {
		t.Error("expected error on empty AdaptiveRemeshPart")
	}

	// Non-convex L-shaped mesh built by removing upper-right quadrant from a 15x15 grid.
	allVerts, allTris := makeGridMesh(15, 15, 0, 0, 140, 140)
	var lTris [][3]int
	for _, tri := range allTris {
		cx := (allVerts[tri[0]][0] + allVerts[tri[1]][0] + allVerts[tri[2]][0]) / 3.0
		cy := (allVerts[tri[0]][1] + allVerts[tri[1]][1] + allVerts[tri[2]][1]) / 3.0
		if cx > 60 && cy > 60 {
			continue
		}
		lTris = append(lTris, tri)
	}
	// Compact vertices belonging to the L-shape.
	remap := make([]int, len(allVerts))
	for i := range remap {
		remap[i] = -1
	}
	var lVerts [][2]float64
	for ti, tri := range lTris {
		for k, vi := range tri {
			if remap[vi] == -1 {
				remap[vi] = len(lVerts)
				lVerts = append(lVerts, allVerts[vi])
			}
			lTris[ti][k] = remap[vi]
		}
	}
	deltas := makeLocalizedBendDeltas(lVerts, 60, 60, 25, 6.0)
	src := rigtransfer.PartSource{
		Name:      "elbow_L",
		RestVerts: lVerts,
		Tris:      lTris,
		ParamDeforms: map[string][][][2]float64{
			"bend": {deltas},
		},
	}

	res, err := AdaptiveRemeshPart(src, Options{TargetRatio: 0.55, RepairFolds: true})
	if err != nil {
		t.Fatalf("AdaptiveRemeshPart(L-shape) failed: %v", err)
	}
	verifyMeshInvariants(t, res)

	// Confirm no output triangle leaks into the concave cutout (x > 65 && y > 65).
	for ti, tri := range res.Tris {
		cx := (res.RestVerts[tri[0]][0] + res.RestVerts[tri[1]][0] + res.RestVerts[tri[2]][0]) / 3.0
		cy := (res.RestVerts[tri[0]][1] + res.RestVerts[tri[1]][1] + res.RestVerts[tri[2]][1]) / 3.0
		if cx > 65 && cy > 65 {
			t.Fatalf("triangle %d centroid (%v,%v) leaked into concave L-shape cutout", ti, cx, cy)
		}
	}
}

func TestAdaptiveRemeshAll_BatchReport(t *testing.T) {
	v1, t1 := makeGridMesh(16, 10, 0, 0, 150, 90)
	d1 := makeLocalizedBendDeltas(v1, 45, 45, 22, -7.0)
	v2, t2 := makeGridMesh(12, 12, 0, 0, 110, 110)

	sources := []rigtransfer.PartSource{
		{
			Name:         "sleeve_bend",
			RestVerts:    v1,
			Tris:         t1,
			ParamDeforms: map[string][][][2]float64{"elbow": {d1}},
		},
		{
			Name:      "rigid_badge",
			RestVerts: v2,
			Tris:      t2,
		},
	}

	batch, err := AdaptiveRemeshAll(sources, DefaultOptions())
	if err != nil {
		t.Fatalf("AdaptiveRemeshAll failed: %v", err)
	}
	if len(batch.Parts) != 2 {
		t.Fatalf("expected 2 parts, got %d", len(batch.Parts))
	}
	for i := range batch.Parts {
		verifyMeshInvariants(t, &batch.Parts[i])
	}
	if batch.TotalBeforeVerts != len(v1)+len(v2) {
		t.Errorf("TotalBeforeVerts=%d, want %d", batch.TotalBeforeVerts, len(v1)+len(v2))
	}
	if batch.TotalAfterVerts >= batch.TotalBeforeVerts {
		t.Errorf("expected overall vertex reduction, got %d -> %d", batch.TotalBeforeVerts, batch.TotalAfterVerts)
	}
	if batch.OverallReductionRatio < 0.25 {
		t.Errorf("expected >= 25%% overall reduction, got %.1f%%", batch.OverallReductionRatio*100)
	}
}
