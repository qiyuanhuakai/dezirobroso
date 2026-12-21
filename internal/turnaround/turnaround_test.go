package turnaround

import (
	"math"
	"testing"

	"dezirobroso/internal/skeleton"
)

// makeRadialEllipseMesh builds a clean CCW polar-ring triangle mesh for an
// ellipse centered at (cx, cy) with radii (rx, ry).
func makeRadialEllipseMesh(cx, cy, rx, ry float64, rings, sectors int) (verts [][2]float64, tris [][3]int, boundary [][2]float64) {
	verts = append(verts, [2]float64{cx, cy})
	for r := 1; r <= rings; r++ {
		frac := float64(r) / float64(rings)
		for s := 0; s < sectors; s++ {
			ang := 2.0 * math.Pi * float64(s) / float64(sectors)
			pt := [2]float64{
				cx + frac*rx*math.Cos(ang),
				cy + frac*ry*math.Sin(ang),
			}
			verts = append(verts, pt)
			if r == rings {
				boundary = append(boundary, pt)
			}
		}
	}

	// Inner fan around center vertex 0.
	for s := 0; s < sectors; s++ {
		next := (s + 1) % sectors
		tris = append(tris, [3]int{0, 1 + s, 1 + next})
	}
	// Outer concentric rings.
	for r := 1; r < rings; r++ {
		base0 := 1 + (r-1)*sectors
		base1 := 1 + r*sectors
		for s := 0; s < sectors; s++ {
			next := (s + 1) % sectors
			a := base0 + s
			b := base0 + next
			c := base1 + next
			d := base1 + s
			tris = append(tris, [3]int{a, d, c})
			tris = append(tris, [3]int{a, c, b})
		}
	}
	return verts, tris, boundary
}

func TestStaggeredHandoffOrderAndDefaults(t *testing.T) {
	partRoles := map[string]string{
		"eye_l_part": "eye_l",
		"nose_part":  "nose",
		"face_part":  "face",
		"mouth_part": "mouth",
		"hair_part":  "hair",
		"torso_part": "torso",
		"arm_r_part": "arm_r",
	}

	entries := StaggeredHandoffSchedule(partRoles, 45.0, 6.0)
	if len(entries) != len(partRoles) {
		t.Fatalf("expected %d entries, got %d", len(partRoles), len(entries))
	}

	byID := make(map[string]HandoffEntry, len(entries))
	for _, e := range entries {
		byID[e.PartID] = e
		if len(e.FrontVisibilityKeys) == 0 || len(e.SideVisibilityKeys) == 0 {
			t.Fatalf("entry %s missing visibility keys", e.PartID)
		}
		for _, k := range e.FrontVisibilityKeys {
			if k.Interp != InterpStepped {
				t.Fatalf("entry %s front key interp %q != %q", e.PartID, k.Interp, InterpStepped)
			}
		}
		for _, k := range e.SideVisibilityKeys {
			if k.Interp != InterpStepped {
				t.Fatalf("entry %s side key interp %q != %q", e.PartID, k.Interp, InterpStepped)
			}
		}
	}

	farEye := byID["eye_l_part"].CutoverYawDeg
	nose := byID["nose_part"].CutoverYawDeg
	face := byID["face_part"].CutoverYawDeg
	mouth := byID["mouth_part"].CutoverYawDeg
	hair := byID["hair_part"].CutoverYawDeg
	torso := byID["torso_part"].CutoverYawDeg
	arm := byID["arm_r_part"].CutoverYawDeg

	if !(farEye < nose && nose < face && face < mouth && mouth < torso) {
		t.Fatalf("unexpected cutover order: farEye=%v nose=%v face=%v mouth=%v torso=%v",
			farEye, nose, face, mouth, torso)
	}
	if farEye != 38 || nose != 42 || face != 45 || mouth != 48 || hair != 50 || torso != 50 || arm != 50 {
		t.Fatalf("unexpected default cutovers: farEye=%v nose=%v face=%v mouth=%v hair=%v torso=%v arm=%v",
			farEye, nose, face, mouth, hair, torso, arm)
	}
	if byID["eye_l_part"].Side != "L" {
		t.Fatalf("expected eye_l side 'L', got %q", byID["eye_l_part"].Side)
	}
	if byID["arm_r_part"].Side != "R" {
		t.Fatalf("expected arm_r side 'R', got %q", byID["arm_r_part"].Side)
	}
}

func TestAuditHandoffGhostingCleanAndCrossfade(t *testing.T) {
	partRoles := map[string]string{
		"eye_l": "far_eye",
		"nose":  "nose",
		"face":  "face",
		"mouth": "mouth",
		"torso": "torso",
	}
	entries := StaggeredHandoffSchedule(partRoles, 45.0, 6.0)

	// Dense samples including exact cutovers and negative mirrored angles.
	samples := make([]float64, 0, 361)
	for y := -90.0; y <= 90.0; y += 0.5 {
		samples = append(samples, y)
	}

	clean := AuditHandoffGhosting(entries, samples)
	if !clean.Passed || len(clean.Violations) != 0 {
		t.Fatalf("expected 0 ghosting violations on stepped schedule, got passed=%v violations=%d first=%+v",
			clean.Passed, len(clean.Violations), clean.Violations)
	}
	if clean.MaxSumError > 1e-9 {
		t.Fatalf("expected zero opacity sum error, got %v", clean.MaxSumError)
	}

	// Deliberately crossfaded schedule must be caught.
	crossfaded := []HandoffEntry{
		{
			Role:          "face",
			PartID:        "face_bad",
			CutoverYawDeg: 45,
			FrontVisibilityKeys: []VisibilityKey{
				{YawDeg: 0, Opacity: 1, Interp: InterpLinear},
				{YawDeg: 40, Opacity: 1, Interp: InterpLinear},
				{YawDeg: 50, Opacity: 0, Interp: InterpLinear},
				{YawDeg: 90, Opacity: 0, Interp: InterpLinear},
			},
			SideVisibilityKeys: []VisibilityKey{
				{YawDeg: 0, Opacity: 0, Interp: InterpLinear},
				{YawDeg: 40, Opacity: 0, Interp: InterpLinear},
				{YawDeg: 50, Opacity: 1, Interp: InterpLinear},
				{YawDeg: 90, Opacity: 1, Interp: InterpLinear},
			},
		},
	}
	bad := AuditHandoffGhosting(crossfaded, samples)
	if bad.Passed || len(bad.Violations) == 0 {
		t.Fatalf("expected ghosting audit to catch crossfaded schedule, got passed=%v violations=%d",
			bad.Passed, len(bad.Violations))
	}
	foundGhostBand := false
	for _, v := range bad.Violations {
		if v.Reason == "ghosting_band" && v.FrontOpacity > 0.15 && v.FrontOpacity < 0.85 && v.SideOpacity > 0.15 && v.SideOpacity < 0.85 {
			foundGhostBand = true
			break
		}
	}
	if !foundGhostBand {
		t.Fatalf("expected ghosting_band violation, got %+v", bad.Violations)
	}

	// Asymmetric sum != 1.0 must also be caught.
	sumBad := []HandoffEntry{
		{
			Role:          "nose",
			PartID:        "nose_sum_bad",
			CutoverYawDeg: 42,
			FrontVisibilityKeys: []VisibilityKey{
				{YawDeg: 0, Opacity: 1, Interp: InterpStepped},
				{YawDeg: 45, Opacity: 0, Interp: InterpStepped},
				{YawDeg: 90, Opacity: 0, Interp: InterpStepped},
			},
			SideVisibilityKeys: []VisibilityKey{
				{YawDeg: 0, Opacity: 0, Interp: InterpStepped},
				{YawDeg: 40, Opacity: 1, Interp: InterpStepped},
				{YawDeg: 90, Opacity: 1, Interp: InterpStepped},
			},
		},
	}
	sumReport := AuditHandoffGhosting(sumBad, []float64{38, 42, 48})
	if sumReport.Passed || len(sumReport.Violations) == 0 || sumReport.MaxSumError < 0.99 {
		t.Fatalf("expected opacity_sum_mismatch violation at 42°, got %+v", sumReport)
	}
}

func TestCompileTurnaroundContourAlignmentMirrorAndParamBus(t *testing.T) {
	frontVerts, frontTris, frontBound := makeRadialEllipseMesh(0, 0, 50, 68, 4, 24)
	sideVerts, sideTris, sideBound := makeRadialEllipseMesh(12, 2, 38, 62, 4, 24)

	eyeFVerts, eyeFTris, eyeFBound := makeRadialEllipseMesh(-18, -10, 12, 9, 2, 16)
	eyeSVerts, eyeSTris, eyeSBound := makeRadialEllipseMesh(-10, -10, 9, 9, 2, 16)

	mouthFVerts, mouthFTris, mouthFBound := makeRadialEllipseMesh(0, 22, 16, 6, 2, 16)
	mouthSVerts, mouthSTris, mouthSBound := makeRadialEllipseMesh(8, 22, 12, 6, 2, 16)

	torsoFVerts, torsoFTris, torsoFBound := makeRadialEllipseMesh(0, 120, 60, 75, 3, 20)
	torsoSVerts, torsoSTris, torsoSBound := makeRadialEllipseMesh(6, 122, 46, 72, 3, 20)

	// Attach synthetic skin and deform param to front face to confirm transfer.
	skin := &skeleton.PartSkin{Vertices: make([]skeleton.VertexInfluence, len(frontVerts))}
	for i := range frontVerts {
		skin.Vertices[i] = skeleton.VertexInfluence{
			Weights: []skeleton.BoneWeight{{Bone: "head", Weight: 1.0}},
		}
	}
	frontDeforms := map[string][][][2]float64{
		"Face::Cheek": {
			make([][2]float64, len(frontVerts)),
		},
	}
	for i := range frontVerts {
		frontDeforms["Face::Cheek"][0][i] = [2]float64{frontVerts[i][0] * 0.05, 0}
	}

	frontParts := []PartView{
		{
			ID:           "front_face",
			Name:         "Face",
			Role:         "face",
			RestVerts:    frontVerts,
			Tris:         frontTris,
			Boundary:     frontBound,
			ParamDeforms: frontDeforms,
			Skin:         skin,
			Anchors:      map[string][2]float64{"chin": {0, 68}},
		},
		{ID: "front_eye_l", Name: "EyeL", Role: "eye_l", RestVerts: eyeFVerts, Tris: eyeFTris, Boundary: eyeFBound},
		{ID: "front_mouth", Name: "Mouth", Role: "mouth", RestVerts: mouthFVerts, Tris: mouthFTris, Boundary: mouthFBound},
		{ID: "front_torso", Name: "Torso", Role: "torso", RestVerts: torsoFVerts, Tris: torsoFTris, Boundary: torsoFBound},
	}
	sideRightParts := []PartView{
		{ID: "side_face", Name: "Face", Role: "face", RestVerts: sideVerts, Tris: sideTris, Boundary: sideBound},
		{ID: "side_eye_l", Name: "EyeL", Role: "eye_l", RestVerts: eyeSVerts, Tris: eyeSTris, Boundary: eyeSBound},
		{ID: "side_mouth", Name: "Mouth", Role: "mouth", RestVerts: mouthSVerts, Tris: mouthSTris, Boundary: mouthSBound},
		{ID: "side_torso", Name: "Torso", Role: "torso", RestVerts: torsoSVerts, Tris: torsoSTris, Boundary: torsoSBound},
	}

	opts := DefaultTurnaroundOptions()
	plan, report, err := CompileTurnaround(frontParts, sideRightParts, opts)
	if err != nil {
		t.Fatalf("CompileTurnaround failed: %v", err)
	}

	if report.MatchedRoles != 4 || report.AlignedParts != 4 {
		t.Fatalf("expected 4 matched and aligned parts, got matched=%d aligned=%d", report.MatchedRoles, report.AlignedParts)
	}
	if report.GhostingViolations != 0 || !plan.GhostingAudit.Passed {
		t.Fatalf("expected 0 ghosting violations, got %d", report.GhostingViolations)
	}
	if report.FoldCount != 0 {
		t.Fatalf("expected 0 folded triangles, got %d", report.FoldCount)
	}
	if !(report.AfterMaxJumpPx < report.BeforeMaxJumpPx) {
		t.Fatalf("expected contour jump reduction, got before=%.3f after=%.3f", report.BeforeMaxJumpPx, report.AfterMaxJumpPx)
	}
	if report.AfterMaxJumpPx > opts.MaxContourJumpPx {
		t.Fatalf("expected AfterMaxJumpPx <= %.2f, got %.3f", opts.MaxContourJumpPx, report.AfterMaxJumpPx)
	}

	// Verify rig data transferred onto aligned side face.
	foundFace := false
	for _, ap := range plan.AlignedParts {
		if ap.PartID == "side_face" {
			foundFace = true
			if !ap.ARAPUsed {
				t.Fatalf("expected ARAP relaxation to run on side_face")
			}
			if ap.TransferredSkin == nil || len(ap.TransferredSkin.Vertices) != len(sideVerts) {
				t.Fatalf("expected transferred skin on side_face")
			}
			if _, ok := ap.TransferredParams["Face::Cheek"]; !ok {
				t.Fatalf("expected transferred param Face::Cheek on side_face")
			}
			if _, ok := ap.TransferredAnchors["chin"]; !ok {
				t.Fatalf("expected transferred anchor chin on side_face")
			}
		}
	}
	if !foundFace {
		t.Fatalf("side_face missing from AlignedParts")
	}

	// Verify mirrored left subtree specs (-90° with scale_x = -1).
	if report.MirroredLeft != 4 || len(plan.MirrorLeft) != 4 {
		t.Fatalf("expected 4 mirrored left specs, got report=%d len=%d", report.MirroredLeft, len(plan.MirrorLeft))
	}
	for _, ms := range plan.MirrorLeft {
		if ms.SourceView != ViewSideRight || ms.TargetView != ViewSideLeft {
			t.Fatalf("unexpected mirror view direction: %+v", ms)
		}
		if ms.ScaleX != -1.0 || ms.ScaleY != 1.0 {
			t.Fatalf("expected scale (-1, 1), got (%v, %v)", ms.ScaleX, ms.ScaleY)
		}
		if ms.YawMinDeg != -90.0 || ms.YawMaxDeg >= 0 {
			t.Fatalf("expected negative yaw span [-90, <0], got [%v, %v]", ms.YawMinDeg, ms.YawMaxDeg)
		}
		if EvalVisibilityKeys(ms.VisibilityKeys, -90) != 1.0 || EvalVisibilityKeys(ms.VisibilityKeys, 0) != 0.0 {
			t.Fatalf("unexpected mirror visibility keys: %+v", ms.VisibilityKeys)
		}
		if ms.InvertParamSign["Eye::GazeX"] != -1.0 {
			t.Fatalf("expected Eye::GazeX sign inversion on mirrored left spec")
		}
	}

	// Verify SharedParamBus links both views continuously for all default params.
	for _, param := range DefaultSharedParams() {
		if !plan.ParamBus.IsContinuous(param) {
			t.Fatalf("SharedParamBus param %q is not continuous across views: %+v", param, plan.ParamBus.Links[param])
		}
		link := plan.ParamBus.Links[param]
		if len(link.MirrorTargets) == 0 {
			t.Fatalf("SharedParamBus param %q missing mirror targets", param)
		}
	}
	gazeLink := plan.ParamBus.Links["Eye::GazeX"]
	if gazeLink.MirrorTargets[0].Scale != -1.0 {
		t.Fatalf("expected mirrored Eye::GazeX scale -1.0, got %v", gazeLink.MirrorTargets[0].Scale)
	}
}
