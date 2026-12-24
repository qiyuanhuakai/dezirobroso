package pilot

import (
	"context"
	"encoding/json"
	"image"
	"math"
	"os"
	"path/filepath"
	"testing"

	"dezirobroso/internal/adaptmesh"
	"dezirobroso/internal/corrmesh"
	"dezirobroso/internal/inochi"
	"dezirobroso/internal/inoverify"
	"dezirobroso/internal/meshopt"
	"dezirobroso/internal/rigdoctor"
	"dezirobroso/internal/sideguide"
	"dezirobroso/internal/skeleton"
)

const (
	v0431SideTorsoID = "33333333-3333-4333-8333-333333333301"
	v0431SideFaceID  = "33333333-3333-4333-8333-333333333302"
	v0431SideNoseID  = "33333333-3333-4333-8333-333333333303"
	v0431SideEyeLID  = "33333333-3333-4333-8333-333333333304"
	v0431SideMouthID = "33333333-3333-4333-8333-333333333305"

	v0431FrontEyeLID  = "44444444-4444-4444-8444-444444444401"
	v0431FrontMouthID = "44444444-4444-4444-8444-444444444402"
)

func buildV0431FrontBust(t *testing.T) Revision {
	t.Helper()
	rev := New().Revisions[0]
	rev.Width = 256
	rev.Height = 256
	rev.Brief.Title = "TurnaroundFront"
	rev.Brief.Palette = map[string]string{
		"skin":  "#f7dcd0",
		"hair":  "#3a2e54",
		"cloth": "#5a6b8c",
	}
	rev, err := rev.RebuildDrawing(map[string]Shape{
		"torso": {Path: "M 64 170 L 192 170 L 192 250 L 64 250 Z"},
		"face":  {Path: "M 84 62 L 172 62 L 172 150 L 84 150 Z"},
		"eye_l": {Path: "M 98 90 L 118 90 L 118 106 L 98 106 Z"},
		"nose":  {Path: "M 124 106 L 132 106 L 132 118 L 124 118 Z"},
		"mouth": {Path: "M 114 128 L 142 128 L 142 138 L 114 138 Z"},
	}, []Layer{
		{ID: "l-torso", Name: "torso", Marks: []Mark{fill("m-torso", "torso", "$cloth")}},
		{ID: "l-face", Name: "face", Marks: []Mark{fill("m-face", "face", "$skin")}},
		{ID: "l-eye-l", Name: "eye_L", Marks: []Mark{fill("m-eye-l", "eye_l", "#2a3b6a")}},
		{ID: "l-nose", Name: "nose", Marks: []Mark{fill("m-nose", "nose", "#e8bfa8")}},
		{ID: "l-mouth", Name: "mouth", Marks: []Mark{fill("m-mouth", "mouth", "#c86d78")}},
	})
	if err != nil {
		t.Fatalf("RebuildDrawing front: %v", err)
	}
	rev.MotionParts = []MotionPart{
		{ID: v0430TorsoID, Name: "torso", ExportEnabled: true, Marks: []string{"m-torso"}},
		{ID: v0430FaceID, Name: "face", ExportEnabled: true, Marks: []string{"m-face"}},
		{ID: v0431FrontEyeLID, Name: "eye_L", ExportEnabled: true, Marks: []string{"m-eye-l"}},
		{ID: v0430NoseID, Name: "nose", ExportEnabled: true, Marks: []string{"m-nose"}},
		{ID: v0431FrontMouthID, Name: "mouth", ExportEnabled: true, Marks: []string{"m-mouth"}},
	}
	return rev
}

func buildV0431SideBust(t *testing.T) Revision {
	t.Helper()
	rev := New().Revisions[0]
	rev.Width = 256
	rev.Height = 256
	rev.Brief.Title = "TurnaroundSide"
	rev, err := rev.RebuildDrawing(map[string]Shape{
		"torso": {Path: "M 92 170 L 166 170 L 166 250 L 92 250 Z"},
		"face":  {Path: "M 96 62 L 166 62 L 166 150 L 96 150 Z"},
		"eye_l": {Path: "M 138 90 L 154 90 L 154 106 L 138 106 Z"},
		"nose":  {Path: "M 162 106 L 178 106 L 178 118 L 162 118 Z"},
		"mouth": {Path: "M 144 128 L 166 128 L 166 138 L 144 138 Z"},
	}, []Layer{
		{ID: "sl-torso", Name: "torso", Marks: []Mark{fill("sm-torso", "torso", "#5a6b8c")}},
		{ID: "sl-face", Name: "face", Marks: []Mark{fill("sm-face", "face", "#f7dcd0")}},
		{ID: "sl-eye-l", Name: "eye_L", Marks: []Mark{fill("sm-eye-l", "eye_l", "#2a3b6a")}},
		{ID: "sl-nose", Name: "nose", Marks: []Mark{fill("sm-nose", "nose", "#e8bfa8")}},
		{ID: "sl-mouth", Name: "mouth", Marks: []Mark{fill("sm-mouth", "mouth", "#c86d78")}},
	})
	if err != nil {
		t.Fatalf("RebuildDrawing side: %v", err)
	}
	rev.MotionParts = []MotionPart{
		{ID: v0431SideTorsoID, Name: "torso", ExportEnabled: true, Marks: []string{"sm-torso"}},
		{ID: v0431SideFaceID, Name: "face", ExportEnabled: true, Marks: []string{"sm-face"}},
		{ID: v0431SideEyeLID, Name: "eye_L", ExportEnabled: true, Marks: []string{"sm-eye-l"}},
		{ID: v0431SideNoseID, Name: "nose", ExportEnabled: true, Marks: []string{"sm-nose"}},
		{ID: v0431SideMouthID, Name: "mouth", ExportEnabled: true, Marks: []string{"sm-mouth"}},
	}
	return rev
}

func TestV0431_CompileAndWriteTurnaroundINP(t *testing.T) {
	ctx := context.Background()
	frontRev := buildV0431FrontBust(t)
	sideRev := buildV0431SideBust(t)

	frontRig := &InochiRig{
		Meshes: map[string]InochiGrid{
			v0430TorsoID:      {Columns: 3, Rows: 3},
			v0430FaceID:       {Columns: 3, Rows: 3},
			v0431FrontEyeLID:  {Columns: 3, Rows: 3},
			v0430NoseID:       {Columns: 3, Rows: 3},
			v0431FrontMouthID: {Columns: 3, Rows: 3},
		},
		Parameters: []InochiParameter{
			{
				ID: "Eye::BlinkL", Name: "Eye::BlinkL", Keys: []float32{0, 1}, Default: float32Ptr(0),
				Channels: []InochiChannel{{PartID: v0431FrontEyeLID, Property: "scale_y", Values: []float32{1, 0.1}}},
			},
			{
				ID: "Mouth::Open", Name: "Mouth::Open", Keys: []float32{0, 1}, Default: float32Ptr(0),
				Channels: []InochiChannel{{PartID: v0431FrontMouthID, Property: "scale_y", Values: []float32{0.6, 1.4}}},
			},
			{
				ID: "Body::Breath", Name: "Body::Breath", Keys: []float32{-1, 0, 1}, Default: float32Ptr(0),
				Channels: []InochiChannel{{PartID: v0430TorsoID, Property: "translate_y", Values: []float32{-3, 0, 3}}},
			},
		},
	}
	sideRig := &InochiRig{
		Meshes: map[string]InochiGrid{
			v0431SideTorsoID: {Columns: 3, Rows: 3},
			v0431SideFaceID:  {Columns: 3, Rows: 3},
			v0431SideEyeLID:  {Columns: 3, Rows: 3},
			v0431SideNoseID:  {Columns: 3, Rows: 3},
			v0431SideMouthID: {Columns: 3, Rows: 3},
		},
	}

	opts := DefaultTurnaroundCompileOptions()
	combined, report, plan, err := CompileTurnaroundRig(ctx, &frontRev, &sideRev, frontRig, sideRig, opts)
	if err != nil {
		t.Fatalf("CompileTurnaroundRig failed: %v", err)
	}
	if report.MatchedRoles != 5 || report.GhostingViolations != 0 || report.FoldCount != 0 {
		t.Fatalf("unexpected turnaround report: %+v", report)
	}
	if !plan.GhostingAudit.Passed {
		t.Fatalf("expected clean ghosting audit, got %+v", plan.GhostingAudit)
	}

	// Verify shared parameter bus bound front + side_right + side_left.
	for _, wantParam := range []string{"Eye::BlinkL", "Mouth::Open", "Body::Breath"} {
		found := false
		for _, p := range combined.Parameters {
			if p.Name == wantParam {
				found = true
				if len(p.Channels) < 3 {
					t.Fatalf("expected %s to bind front+sideR+sideL (>=3 channels), got %d", wantParam, len(p.Channels))
				}
			}
		}
		if !found {
			t.Fatalf("missing shared parameter %s in combined rig", wantParam)
		}
	}

	// Write combined .inp and verify strictly stock Inochi2D v0.8.7.
	outPath := filepath.Join(t.TempDir(), "turnaround.inp")
	_, writeReport, err := WriteTurnaroundINP(ctx, outPath, &frontRev, &sideRev, frontRig, sideRig, opts)
	if err != nil {
		t.Fatalf("WriteTurnaroundINP failed: %v", err)
	}
	if writeReport.MirroredLeft != 5 {
		t.Fatalf("expected 5 mirrored left parts, got %d", writeReport.MirroredLeft)
	}

	inpBytes, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read turnaround.inp: %v", err)
	}
	verifyINPStockOK(t, inpBytes)

	// Confirm FrontRig, SideRightRig, and mirrored SideLeftRig (scale_x == -1).
	doc, err := inoverify.ParseINP(inpBytes)
	if err != nil {
		t.Fatalf("ParseINP failed: %v", err)
	}
	var sawFront, sawRight, sawLeft bool
	for _, entry := range doc.Walk() {
		name, _ := entry.Node["name"].(string)
		typ, _ := entry.Node["type"].(string)
		if typ != "Node" && typ != "Composite" {
			continue
		}
		switch name {
		case turnaroundFrontGroupName:
			sawFront = true
		case turnaroundRightGroupName:
			sawRight = true
		case turnaroundLeftGroupName:
			sawLeft = true
			tr, _ := entry.Node["transform"].(map[string]any)
			scale, _ := tr["scale"].([]any)
			if len(scale) != 2 {
				t.Fatalf("SideLeftRig missing transform.scale: %+v", tr)
			}
			var sx float64
			switch v := scale[0].(type) {
			case float64:
				sx = v
			case json.Number:
				sx, _ = v.Float64()
			default:
				t.Fatalf("unexpected scale[0] type %T (%v)", scale[0], scale[0])
			}
			if math.Abs(sx-(-1.0)) > 1e-6 {
				t.Fatalf("expected SideLeftRig scale_x=-1, got %v", sx)
			}
		}
	}
	if !sawFront || !sawRight || !sawLeft {
		t.Fatalf("missing composite groups: front=%v right=%v left=%v", sawFront, sawRight, sawLeft)
	}

	// Single-project mode (sideRev == nil) should still compile cleanly.
	singleRig, singleReport, singlePlan, err := CompileTurnaroundRig(ctx, &frontRev, nil, frontRig, nil, opts)
	if err != nil {
		t.Fatalf("single-project CompileTurnaroundRig failed: %v", err)
	}
	if singleRig == nil || singleReport == nil || singlePlan == nil || !singlePlan.GhostingAudit.Passed {
		t.Fatalf("unexpected single-project result: report=%+v plan=%+v", singleReport, singlePlan)
	}
}

func TestV0431_TurnaroundINPLiveGPU(t *testing.T) {
	ctx := context.Background()
	frontRev := buildV0431FrontBust(t)
	sideRev := buildV0431SideBust(t)

	frontRig := &InochiRig{
		Meshes: map[string]InochiGrid{
			v0430TorsoID:      {Columns: 3, Rows: 3},
			v0430FaceID:       {Columns: 3, Rows: 3},
			v0431FrontEyeLID:  {Columns: 3, Rows: 3},
			v0430NoseID:       {Columns: 3, Rows: 3},
			v0431FrontMouthID: {Columns: 3, Rows: 3},
		},
		Parameters: []InochiParameter{
			{
				ID: "Eye::BlinkL", Name: "Eye::BlinkL", Keys: []float32{0, 1}, Default: float32Ptr(0),
				Channels: []InochiChannel{{PartID: v0431FrontEyeLID, Property: "scale_y", Values: []float32{1, 0.1}}},
			},
			{
				ID: "Mouth::Open", Name: "Mouth::Open", Keys: []float32{0, 1}, Default: float32Ptr(0),
				Channels: []InochiChannel{{PartID: v0431FrontMouthID, Property: "scale_y", Values: []float32{0.6, 1.4}}},
			},
		},
	}
	sideRig := &InochiRig{
		Meshes: map[string]InochiGrid{
			v0431SideTorsoID: {Columns: 3, Rows: 3},
			v0431SideFaceID:  {Columns: 3, Rows: 3},
			v0431SideEyeLID:  {Columns: 3, Rows: 3},
			v0431SideNoseID:  {Columns: 3, Rows: 3},
			v0431SideMouthID: {Columns: 3, Rows: 3},
		},
	}

	outPath := filepath.Join(t.TempDir(), "turnaround-live.inp")
	if _, _, err := WriteTurnaroundINP(ctx, outPath, &frontRev, &sideRev, frontRig, sideRig, DefaultTurnaroundCompileOptions()); err != nil {
		t.Fatalf("WriteTurnaroundINP failed: %v", err)
	}
	inpBytes, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read turnaround-live.inp: %v", err)
	}
	verifyINPStockOK(t, inpBytes)

	// Confirm NO parameter binding carries "Stepped" (stock Inochi2D v0.8.7 only accepts Nearest/Linear/Cubic).
	doc, err := inoverify.ParseINP(inpBytes)
	if err != nil {
		t.Fatalf("ParseINP failed: %v", err)
	}
	if params, ok := doc.Payload["param"].([]any); ok {
		for _, pr := range params {
			pm, _ := pr.(map[string]any)
			bindings, _ := pm["bindings"].([]any)
			for _, br := range bindings {
				bm, _ := br.(map[string]any)
				if mode, _ := bm["interpolate_mode"].(string); mode == "Stepped" {
					t.Fatalf("parameter %v binding %v emitted unsupported stock mode \"Stepped\"", pm["name"], bm["param_name"])
				}
			}
		}
	}

	// Locate sidecar binary: honor DEZIROBROSO_INOCHI_RUNTIME or fallback to out/v0431-dzi6-check.
	if os.Getenv("DEZIROBROSO_INOCHI_RUNTIME") == "" {
		candidate, err := filepath.Abs(filepath.Join("..", "..", "out", "v0431-dzi6-check", "dezirobroso-inochi.exe"))
		if err != nil {
			t.Skipf("resolve sidecar path: %v", err)
		}
		if _, err := os.Stat(candidate); err != nil {
			t.Skipf("live GPU sidecar not found at %s", candidate)
		}
		t.Setenv("DEZIROBROSO_INOCHI_RUNTIME", candidate)
	}

	model, err := inochi.Decode(inpBytes)
	if err != nil {
		t.Fatalf("inochi.Decode failed: %v", err)
	}
	renderer, err := inochi.Start(ctx, model)
	if err != nil {
		t.Fatalf("inochi.Start failed: %v", err)
	}
	defer renderer.Close()

	renderAtYaw := func(yaw float32) (*image.RGBA, int) {
		img, err := renderer.Render(inochi.Frame{
			Width:     256,
			Height:    256,
			Zoom:      1.0,
			Fit:       true,
			NoPhysics: true,
			Pose: inochi.Pose{
				"Turnaround::Yaw": {yaw, 0},
			},
		})
		if err != nil {
			t.Fatalf("render yaw=%v failed: %v", yaw, err)
		}
		opaque := 0
		for i := 3; i < len(img.Pix); i += 4 {
			if img.Pix[i] > 0 {
				opaque++
			}
		}
		if opaque == 0 {
			t.Fatalf("rendered frame at yaw=%v is completely empty", yaw)
		}
		return img, opaque
	}

	img0, n0 := renderAtYaw(0)
	imgPos, nPos := renderAtYaw(90)
	imgNeg, nNeg := renderAtYaw(-90)

	diffPixels := func(a, b *image.RGBA) int {
		diffs := 0
		for i := 0; i < len(a.Pix); i += 4 {
			if a.Pix[i] != b.Pix[i] || a.Pix[i+1] != b.Pix[i+1] || a.Pix[i+2] != b.Pix[i+2] || a.Pix[i+3] != b.Pix[i+3] {
				diffs++
			}
		}
		return diffs
	}
	dPos := diffPixels(img0, imgPos)
	dNeg := diffPixels(img0, imgNeg)
	t.Logf("live GPU turnaround rendered: opaque(0°)=%d opaque(+90°)=%d opaque(-90°)=%d diff(0,+90)=%d diff(0,-90)=%d",
		n0, nPos, nNeg, dPos, dNeg)
	if dPos == 0 || dNeg == 0 {
		t.Fatalf("expected visible view differences between 0° and ±90° (dPos=%d dNeg=%d)", dPos, dNeg)
	}
}

func TestV0431_GenerateSideGuideForRevision(t *testing.T) {
	ctx := context.Background()
	frontRev := buildV0431FrontBust(t)

	res, img, err := GenerateSideGuideForRevision(ctx, &frontRev, sideguide.GuideInput{
		Facing: sideguide.FacingRight,
	})
	if err != nil {
		t.Fatalf("GenerateSideGuideForRevision failed: %v", err)
	}
	if img == nil || img.Bounds().Empty() {
		t.Fatalf("expected non-empty rendered side guide PNG")
	}
	if res.Facing != sideguide.FacingRight {
		t.Fatalf("expected FacingRight, got %q", res.Facing)
	}
	if res.Palette["skin"] != "#f7dcd0" {
		t.Fatalf("expected palette token 'skin' preserved, got %+v", res.Palette)
	}

	// Confirm vertical anatomical alignment matches front part bounds exactly.
	byRole := make(map[string]sideguide.ProjectedPart, len(res.ProjectedParts))
	for _, pp := range res.ProjectedParts {
		byRole[pp.Role] = pp
	}
	if len(res.Levels) == 0 {
		t.Fatalf("expected anatomical level lines, got none")
	}
	for _, pp := range res.ProjectedParts {
		if math.Abs(pp.SideBounds[1]-pp.FrontBounds[1]) > 1e-6 || math.Abs(pp.SideBounds[3]-pp.FrontBounds[3]) > 1e-6 {
			t.Fatalf("part %s Y mismatch: front=%v side=%v", pp.SourceID, pp.FrontBounds, pp.SideBounds)
		}
	}
	if _, ok := byRole["face"]; !ok {
		t.Fatalf("expected 'face' projected part, got %+v", res.ProjectedParts)
	}
}

func TestV0431_BuildCorrespondentMeshForRevisions(t *testing.T) {
	ctx := context.Background()
	frontRev := buildV0431FrontBust(t)
	sideRev := buildV0431SideBust(t)

	pair, preview, err := BuildCorrespondentMeshForRevisions(
		ctx,
		&frontRev, &sideRev,
		v0430FaceID, v0431SideFaceID,
		corrmesh.Options{CageSamples: 32, ARAPIterations: 6},
		0.5,
		256, 256,
	)
	if err != nil {
		t.Fatalf("BuildCorrespondentMeshForRevisions failed: %v", err)
	}
	if len(pair.SrcVerts) < 3 || len(pair.SrcVerts) != len(pair.DstVerts) || len(pair.Tris) == 0 {
		t.Fatalf("expected isomorphic non-empty mesh, got src=%d dst=%d tris=%d", len(pair.SrcVerts), len(pair.DstVerts), len(pair.Tris))
	}
	if pair.DstFolds != 0 {
		t.Fatalf("expected 0 DstFolds, got %d", pair.DstFolds)
	}
	if preview == nil || preview.Bounds().Empty() {
		t.Fatalf("expected non-empty morph preview image")
	}
	nonZeroAlpha := 0
	for i := 3; i < len(preview.Pix); i += 4 {
		if preview.Pix[i] > 0 {
			nonZeroAlpha++
		}
	}
	if nonZeroAlpha == 0 {
		t.Fatalf("expected visible pixels in morph preview")
	}
}

func TestV0431_AdaptiveRemeshRig(t *testing.T) {
	ctx := context.Background()
	frontRev := buildV0431FrontBust(t)

	const cols, rows = 10, 10
	nVerts := cols * rows
	frame0 := make([][]float32, nVerts)
	frame1 := make([][]float32, nVerts)
	for r := 0; r < rows; r++ {
		for c := 0; c < cols; c++ {
			idx := r*cols + c
			frame0[idx] = []float32{0, 0}
			// Localized deformation hotspot in upper-left corner.
			dx, dy := float32(0), float32(0)
			if r >= 2 && r <= 4 && c >= 2 && c <= 4 {
				dx, dy = 2.0, 3.0
			}
			frame1[idx] = []float32{dx, dy}
		}
	}

	skin := skeleton.PartSkin{Vertices: make([]skeleton.VertexInfluence, nVerts)}
	for i := range skin.Vertices {
		skin.Vertices[i] = skeleton.VertexInfluence{
			Weights: []skeleton.BoneWeight{{Bone: "head", Weight: 1.0}},
		}
	}
	rig := &InochiRig{
		Meshes: map[string]InochiGrid{
			v0430FaceID: {Columns: cols, Rows: rows},
		},
		Parameters: []InochiParameter{
			{
				ID: "Face::Cheek", Name: "Face::Cheek", Keys: []float32{0, 1}, Default: float32Ptr(0),
				Deformations: []InochiDeformation{
					{PartID: v0430FaceID, Offsets: [][][]float32{frame0, frame1}},
				},
			},
		},
		Skeleton: &skeleton.Skeleton{
			Bones: []skeleton.Bone{{Name: "head", Parent: "", X: 128, Y: 120, Length: 40}},
			Skin:  map[string]skeleton.PartSkin{v0430FaceID: skin},
		},
	}

	remeshed, batch, err := AdaptiveRemeshRig(ctx, &frontRev, rig, adaptmesh.Options{
		TargetRatio:       0.60,
		HotspotPercentile: 0.75,
		RepairFolds:       true,
	}, []string{v0430FaceID})
	if err != nil {
		t.Fatalf("AdaptiveRemeshRig failed: %v", err)
	}
	if len(batch.Parts) != 1 {
		t.Fatalf("expected 1 remeshed part, got %d", len(batch.Parts))
	}
	if batch.TotalAfterVerts >= batch.TotalBeforeVerts {
		t.Fatalf("expected vertex reduction, got %d -> %d", batch.TotalBeforeVerts, batch.TotalAfterVerts)
	}
	mesh := remeshed.Meshes[v0430FaceID]
	if mesh.Topology == nil {
		t.Fatalf("expected InochiTopology on remeshed part")
	}
	if err := mesh.Topology.validate(); err != nil {
		t.Fatalf("remeshed InochiTopology invalid: %v", err)
	}

	newVerts := len(mesh.Topology.XY) / 2
	def := remeshed.Parameters[0].Deformations[0]
	if len(def.Offsets[1]) != newVerts {
		t.Fatalf("expected %d resampled deform offsets, got %d", newVerts, len(def.Offsets[1]))
	}
	if len(remeshed.Skeleton.Skin[v0430FaceID].Vertices) != newVerts {
		t.Fatalf("expected %d transferred skin verts, got %d", newVerts, len(remeshed.Skeleton.Skin[v0430FaceID].Vertices))
	}
	// Verify zero folds in the resampled keyform.
	restV, tris := extractMeshVertsTris(mesh, image.Rect(84, 62, 172, 150))
	defV := make([][2]float64, len(restV))
	for i := range restV {
		defV[i] = [2]float64{restV[i][0] + float64(def.Offsets[1][i][0]), restV[i][1] + float64(def.Offsets[1][i][1])}
	}
	metrics, err := meshopt.ComputeMeshMetrics(restV, defV, tris, 1e-6)
	if err != nil {
		t.Fatalf("ComputeMeshMetrics failed: %v", err)
	}
	if metrics.FoldedTriangles != 0 {
		t.Fatalf("expected 0 folded triangles after adaptive remesh, got %d", metrics.FoldedTriangles)
	}
}

func TestV0431_RunRigDoctorOnRevision(t *testing.T) {
	ctx := context.Background()
	rev := buildV0430TestBustRevision(t)

	const cols, rows = 4, 4
	nVerts := cols * rows
	restFrame := make([][]float32, nVerts)
	foldedFrame := make([][]float32, nVerts)
	for i := 0; i < nVerts; i++ {
		restFrame[i] = []float32{0, 0}
		foldedFrame[i] = []float32{0, 0}
	}
	// Invert an interior vertex past its neighbors to induce folded triangles.
	foldedFrame[5] = []float32{95, 95}

	rig := &InochiRig{
		Meshes: map[string]InochiGrid{
			v0430FaceID: {Columns: cols, Rows: rows},
		},
		Parameters: []InochiParameter{
			{
				ID: "Face::Squash", Name: "Face::Squash", Keys: []float32{0, 1}, Default: float32Ptr(0),
				Deformations: []InochiDeformation{
					{PartID: v0430FaceID, Offsets: [][][]float32{restFrame, foldedFrame}},
				},
			},
			{
				ID: "Hair::Sway", Name: "Hair::Sway", Keys: []float32{-1, 0, 1}, Default: float32Ptr(0),
				Channels: []InochiChannel{
					{PartID: v0430HairSideID, Property: "rotate_z", Values: []float32{-1.2, 0, 1.2}},
				},
			},
		},
		Pendulums: []InochiPendulum{
			{
				ID:        "pend-hair-side",
				Name:      "HairSideSwing",
				Parent:    "root",
				Parameter: "Hair::Sway",
				Anchor:    []float32{75, 100},
				Length:    110,
				Damping:   0.5,
				Gain:      1.0,
			},
		},
	}

	// 1. Audit-only pass must detect BOTH folded mesh and clipping pendulum.
	auditOpts := rigdoctor.DefaultDoctorOptions()
	auditOpts.Fix = false
	_, auditRep, err := RunRigDoctorOnRevision(ctx, &rev, rig, auditOpts)
	if err != nil {
		t.Fatalf("RunRigDoctorOnRevision audit-only failed: %v", err)
	}
	if auditRep.Clean || auditRep.IssuesFound < 2 {
		t.Fatalf("expected >=2 issues in audit-only mode, got %+v", auditRep)
	}
	sawFold, sawClip := false, false
	for _, iss := range auditRep.Issues {
		if iss.Code == rigdoctor.CodeFoldedMesh {
			sawFold = true
		}
		if iss.Code == rigdoctor.CodePendulumClipping {
			sawClip = true
		}
	}
	if !sawFold || !sawClip {
		t.Fatalf("expected both FOLDED_MESH and PENDULUM_CLIPPING, got issues=%+v", auditRep.Issues)
	}

	// 2. Auto-repair pass must heal the fold and clamp the pendulum.
	fixOpts := rigdoctor.DefaultDoctorOptions()
	fixOpts.Fix = true
	repairedRig, fixRep, err := RunRigDoctorOnRevision(ctx, &rev, rig, fixOpts)
	if err != nil {
		t.Fatalf("RunRigDoctorOnRevision auto-fix failed: %v", err)
	}
	if fixRep.IssuesFixed < 2 {
		t.Fatalf("expected >=2 fixed issues, got %+v", fixRep)
	}
	if !(repairedRig.Pendulums[0].Gain < rig.Pendulums[0].Gain) {
		t.Fatalf("expected pendulum gain clamped down from %v, got %v", rig.Pendulums[0].Gain, repairedRig.Pendulums[0].Gain)
	}
	// Confirm repaired deformation has 0 folded triangles.
	repairedFrame := repairedRig.Parameters[0].Deformations[0].Offsets[1]
	restV, tris := extractMeshVertsTris(repairedRig.Meshes[v0430FaceID], image.Rect(84, 62, 172, 150))
	defV := make([][2]float64, len(restV))
	for i := range restV {
		defV[i] = [2]float64{restV[i][0] + float64(repairedFrame[i][0]), restV[i][1] + float64(repairedFrame[i][1])}
	}
	metrics, err := meshopt.ComputeMeshMetrics(restV, defV, tris, 0.05)
	if err != nil {
		t.Fatalf("ComputeMeshMetrics repaired failed: %v", err)
	}
	if metrics.FoldedTriangles != 0 {
		t.Fatalf("expected 0 folded triangles after doctor repair, got %d", metrics.FoldedTriangles)
	}
}
