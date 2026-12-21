package rigdoctor

import (
	"image"
	"image/color"
	"testing"

	"dezirobroso/internal/collision2d"
	"dezirobroso/internal/meshopt"
	"dezirobroso/internal/turnaround"
)

func buildTestGrid(cols, rows int, width, height float64) ([][2]float64, [][3]int) {
	verts := make([][2]float64, 0, cols*rows)
	for r := 0; r < rows; r++ {
		y := float64(r) * height / float64(rows-1)
		for c := 0; c < cols; c++ {
			x := float64(c) * width / float64(cols-1)
			verts = append(verts, [2]float64{x, y})
		}
	}
	tris := make([][3]int, 0, (cols-1)*(rows-1)*2)
	for r := 0; r < rows-1; r++ {
		for c := 0; c < cols-1; c++ {
			i0 := r*cols + c
			i1 := i0 + 1
			i2 := i0 + cols
			i3 := i2 + 1
			tris = append(tris, [3]int{i0, i1, i3})
			tris = append(tris, [3]int{i0, i3, i2})
		}
	}
	return verts, tris
}

func makeJointTestImage(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	skin := color.NRGBA{R: 245, G: 210, B: 185, A: 255}
	outline := color.NRGBA{R: 30, G: 24, B: 22, A: 255}
	for y := 12; y < h-12; y++ {
		for x := 12; x < w-12; x++ {
			isEdge := x < 14 || x >= w-14 || y < 14 || y >= h-14
			if isEdge {
				img.SetNRGBA(x, y, outline)
			} else {
				img.SetNRGBA(x, y, skin)
			}
		}
	}
	return img
}

func buildBrokenRigInput() (DoctorInput, *collision2d.Field) {
	restVerts, tris := buildTestGrid(5, 5, 100, 100)

	// Defect 1: Folded interior mesh keyform (center vertex idx 12 dragged far across neighbors).
	foldedDeltas := make([][2]float64, len(restVerts))
	foldedDeltas[12] = [2]float64{48, 42}

	// Defect 4: Neck/joint image eligible for occlusion bleed.
	neckImg := makeJointTestImage(48, 48)

	bounds := map[string][4]float64{
		"head":  {150, 40, 250, 140},
		"neck":  {182, 138, 218, 168},
		"torso": {140, 165, 260, 320},
		"arm_L": {95, 170, 140, 300},
		"arm_R": {260, 170, 305, 300},
	}
	roles := map[string]string{
		"head":  "head",
		"neck":  "neck",
		"torso": "torso",
		"arm_L": "arm_L",
		"arm_R": "arm_R",
	}
	field := collision2d.AutoBodyColliders(bounds, roles)

	// Defect 2: Side hair pendulum hanging clear of shoulder/arm at 0° rest pose,
	// but swinging ±45° clips into shoulder_R / arm_R.
	pendulum := PendulumInput{
		ID:          "hair_side_R",
		Name:        "Side Hair Right",
		ParameterID: "Hair::SideR",
		Pivot:       [2]float64{312, 95},
		SamplePoints: [][2]float64{
			{312, 115},
			{312, 145},
			{312, 175},
			{312, 200},
		},
		RequestedMaxAngleDeg: 45,
		ParticleRadius:       5,
	}

	// Defect 3: Deliberately wide Linear crossfade causing double-image ghosting around 45°.
	ghostingHandoffs := []turnaround.HandoffEntry{
		{
			Role:          "face",
			PartID:        "face_main",
			CutoverYawDeg: 45,
			FrontVisibilityKeys: []turnaround.VisibilityKey{
				{YawDeg: 0, Opacity: 1, Interp: turnaround.InterpLinear},
				{YawDeg: 30, Opacity: 1, Interp: turnaround.InterpLinear},
				{YawDeg: 60, Opacity: 0, Interp: turnaround.InterpLinear},
				{YawDeg: 90, Opacity: 0, Interp: turnaround.InterpLinear},
			},
			SideVisibilityKeys: []turnaround.VisibilityKey{
				{YawDeg: 0, Opacity: 0, Interp: turnaround.InterpLinear},
				{YawDeg: 30, Opacity: 0, Interp: turnaround.InterpLinear},
				{YawDeg: 60, Opacity: 1, Interp: turnaround.InterpLinear},
				{YawDeg: 90, Opacity: 1, Interp: turnaround.InterpLinear},
			},
		},
	}

	return DoctorInput{
		Parts: []PartInput{
			{
				ID:        "neck",
				Name:      "Neck",
				Role:      "neck",
				RestVerts: restVerts,
				Tris:      tris,
				ParamDeforms: map[string][][][2]float64{
					"Head::Yaw": {foldedDeltas},
				},
				Image:  neckImg,
				Bounds: bounds["neck"],
			},
		},
		Pendulums:          []PendulumInput{pendulum},
		TurnaroundHandoffs: ghostingHandoffs,
		Bounds:             bounds,
		Roles:              roles,
		ColliderField:      nil, // exercise AutoBodyColliders auto-build path
	}, field
}

func TestRunDoctorAuditOnlyDetectsAllDefects(t *testing.T) {
	input, _ := buildBrokenRigInput()

	opts := DoctorOptions{
		Fix:             false,
		HealARAP:        true,
		SynthesizeBleed: true,
		BleedMarginPx:   8,
		ClampCollisions: true,
		FixGhosting:     true,
		MaxStretchRatio: 2.2,
		MinAreaRatio:    0.05,
	}

	report, repaired, err := RunDoctor(input, opts)
	if err != nil {
		t.Fatalf("RunDoctor(Fix:false) error: %v", err)
	}
	if report.Clean {
		t.Fatalf("expected Clean=false for broken rig, got report=%+v", report)
	}
	if report.IssuesFound < 3 {
		t.Fatalf("expected IssuesFound >= 3, got %d (%+v)", report.IssuesFound, report.Issues)
	}
	if report.IssuesFixed != 0 {
		t.Fatalf("expected IssuesFixed=0 when Fix=false, got %d", report.IssuesFixed)
	}
	if report.RemainingIssues != report.IssuesFound {
		t.Fatalf("expected RemainingIssues==IssuesFound, got %d != %d", report.RemainingIssues, report.IssuesFound)
	}

	seen := make(map[string]bool)
	for _, iss := range report.Issues {
		seen[iss.Code] = true
	}
	for _, want := range []string{CodeFoldedMesh, CodePendulumClipping, CodeHandoffGhosting} {
		if !seen[want] {
			t.Errorf("expected issue code %q in %+v", want, report.Issues)
		}
	}
	if len(repaired.BleedImages) != 0 {
		t.Errorf("expected no bleed images synthesized when Fix=false, got %d", len(repaired.BleedImages))
	}
}

func TestRunDoctorAutoRepairsAllFourDefectClasses(t *testing.T) {
	input, field := buildBrokenRigInput()
	origCenterDelta := input.Parts[0].ParamDeforms["Head::Yaw"][0][12]

	opts := DoctorOptions{
		Fix:             true,
		HealARAP:        true,
		SynthesizeBleed: true,
		BleedMarginPx:   8,
		ClampCollisions: true,
		FixGhosting:     true,
		MaxStretchRatio: 2.2,
		MinAreaRatio:    0.05,
	}

	report, repaired, err := RunDoctor(input, opts)
	if err != nil {
		t.Fatalf("RunDoctor(Fix:true) error: %v", err)
	}
	if !report.Clean {
		t.Fatalf("expected Clean=true after auto-repair, got remaining=%d issues=%+v", report.RemainingIssues, report.Issues)
	}
	if report.IssuesFound != report.IssuesFixed+report.RemainingIssues {
		t.Fatalf("invariant broken: found=%d fixed=%d remaining=%d", report.IssuesFound, report.IssuesFixed, report.RemainingIssues)
	}
	if report.IssuesFixed < 4 {
		t.Fatalf("expected at least 4 fixed entries (mesh+pendulum+handoff+bleed), got %d (%+v)", report.IssuesFixed, report.Issues)
	}

	// Verify caller input was not mutated.
	if input.Parts[0].ParamDeforms["Head::Yaw"][0][12] != origCenterDelta {
		t.Fatalf("input deform slice was mutated in place")
	}

	// 1. Verify repaired mesh has 0 folded triangles.
	healedDeltas := repaired.RepairedDeforms["neck"]["Head::Yaw"][0]
	deformed := applyDeltas(input.Parts[0].RestVerts, healedDeltas)
	metrics, err := meshopt.ComputeMeshMetrics(input.Parts[0].RestVerts, deformed, input.Parts[0].Tris, opts.MinAreaRatio)
	if err != nil {
		t.Fatalf("ComputeMeshMetrics on repaired mesh: %v", err)
	}
	if metrics.FoldedTriangles != 0 {
		t.Fatalf("expected AfterFolds==0, got %d", metrics.FoldedTriangles)
	}

	// 2. Verify clamped pendulum safe angle is strictly reduced and has 0 penetration.
	safeAngle, ok := repaired.ClampedPendulums["hair_side_R"]
	if !ok {
		t.Fatalf("missing ClampedPendulums entry for hair_side_R")
	}
	if safeAngle >= 45 {
		t.Fatalf("expected safeAngle < 45°, got %.2f°", safeAngle)
	}
	verifySwing := collision2d.AuditAndClampSwing(collision2d.SwingSpec{
		PartID:               "hair_side_R",
		Pivot:                input.Pendulums[0].Pivot,
		SamplePoints:         input.Pendulums[0].SamplePoints,
		RequestedMaxAngleDeg: safeAngle,
		ParticleRadius:       input.Pendulums[0].ParticleRadius,
	}, field)
	if verifySwing.Clipped || verifySwing.MaxPenetrationPx > 0 {
		t.Fatalf("expected 0 penetration at safe angle %.2f°, got %+v", safeAngle, verifySwing)
	}

	// 3. Verify turnaround handoffs have 0 ghosting violations.
	ghostAudit := turnaround.AuditHandoffGhosting(repaired.FixedHandoffs, nil)
	if !ghostAudit.Passed || len(ghostAudit.Violations) != 0 {
		t.Fatalf("expected 0 ghosting violations after repair, got %+v", ghostAudit)
	}

	// 4. Verify occlusion bleed image was synthesized and expanded with clean pixels.
	bleedRes, ok := repaired.BleedImages["neck"]
	if !ok || bleedRes == nil || bleedRes.Image == nil {
		t.Fatalf("expected synthesized bleed image for neck part")
	}
	if bleedRes.AddedPixels <= 0 {
		t.Fatalf("expected bleed AddedPixels > 0, got %d", bleedRes.AddedPixels)
	}
	// Verify we did not copy dark outline RGB into the bleed zone outside the left edge.
	p := bleedRes.Image.NRGBAAt(8, bleedRes.Image.Bounds().Dy()/2)
	if p.A == 0 {
		t.Fatalf("expected non-zero bleed alpha outside original silhouette")
	}
	lum := (0.2126*float64(p.R) + 0.7152*float64(p.G) + 0.0722*float64(p.B)) / 255.0
	if lum < 0.35 {
		t.Fatalf("expected bright interior skin bleed color, got dark pixel %+v (lum=%.2f)", p, lum)
	}
}

func TestRunDoctorCombinedPoseFoldDetectionAndRepair(t *testing.T) {
	restVerts, tris := buildTestGrid(5, 5, 100, 100)

	// Each param alone pushes center vertex by +16 (clean, no fold: cell width is 25),
	// but together (+32, +32) they cross the neighboring edge and fold triangles!
	dA := make([][2]float64, len(restVerts))
	dA[12] = [2]float64{16, 16}
	dB := make([][2]float64, len(restVerts))
	dB[12] = [2]float64{16, 16}

	input := DoctorInput{
		Parts: []PartInput{
			{
				ID:        "cheek",
				Name:      "Cheek",
				Role:      "face",
				RestVerts: restVerts,
				Tris:      tris,
				ParamDeforms: map[string][][][2]float64{
					"ParamA": {dA},
					"ParamB": {dB},
				},
			},
		},
	}

	auditReport, _, err := RunDoctor(input, DoctorOptions{Fix: false, MaxStretchRatio: 2.2, MinAreaRatio: 0.05})
	if err != nil {
		t.Fatalf("audit error: %v", err)
	}
	if auditReport.Clean || auditReport.IssuesFound == 0 {
		t.Fatalf("expected combined pose fold to be detected, got %+v", auditReport)
	}

	fixReport, repaired, err := RunDoctor(input, DoctorOptions{Fix: true, HealARAP: true, MaxStretchRatio: 2.2, MinAreaRatio: 0.05})
	if err != nil {
		t.Fatalf("fix error: %v", err)
	}
	if !fixReport.Clean {
		t.Fatalf("expected combined pose to be clean after repair, got %+v", fixReport)
	}

	sum := make([][2]float64, len(restVerts))
	for i := range restVerts {
		a := repaired.RepairedDeforms["cheek"]["ParamA"][0][i]
		b := repaired.RepairedDeforms["cheek"]["ParamB"][0][i]
		sum[i] = [2]float64{a[0] + b[0], a[1] + b[1]}
	}
	metrics, err := meshopt.ComputeMeshMetrics(restVerts, applyDeltas(restVerts, sum), tris, 0.05)
	if err != nil {
		t.Fatalf("metrics error: %v", err)
	}
	if metrics.FoldedTriangles != 0 {
		t.Fatalf("expected 0 folded triangles in repaired combined pose, got %d", metrics.FoldedTriangles)
	}
}

func TestRunDoctorCleanRig(t *testing.T) {
	restVerts, tris := buildTestGrid(3, 3, 60, 60)
	tinyShift := make([][2]float64, len(restVerts))
	for i := range tinyShift {
		tinyShift[i] = [2]float64{2, -1}
	}

	schedule := turnaround.StaggeredHandoffSchedule(map[string]string{"face": "face", "torso": "torso"}, 45, 6)

	report, _, err := RunDoctor(DoctorInput{
		Parts: []PartInput{
			{
				ID:        "face",
				Role:      "face",
				RestVerts: restVerts,
				Tris:      tris,
				ParamDeforms: map[string][][][2]float64{
					"Head::Yaw": {tinyShift},
				},
			},
		},
		TurnaroundHandoffs: schedule,
	}, DefaultDoctorOptions())
	if err != nil {
		t.Fatalf("RunDoctor clean rig error: %v", err)
	}
	if !report.Clean || report.IssuesFound != 0 || report.RemainingIssues != 0 {
		t.Fatalf("expected spotless clean report, got %+v", report)
	}
}

func TestRenderDoctorSummarySheet(t *testing.T) {
	before1 := makeJointTestImage(48, 48)
	bleedRes, err := meshopt.SynthesizeBleed(before1, meshopt.BleedOptions{MarginPx: 6, ExpandCanvas: true})
	if err != nil {
		t.Fatalf("SynthesizeBleed: %v", err)
	}

	before2 := image.NewNRGBA(image.Rect(0, 0, 160, 90))
	after2 := image.NewNRGBA(image.Rect(0, 0, 160, 90))
	for y := 20; y < 70; y++ {
		for x := 30; x < 130; x++ {
			before2.SetNRGBA(x, y, color.NRGBA{R: 220, G: 80, B: 80, A: 255})
			after2.SetNRGBA(x, y, color.NRGBA{R: 70, G: 195, B: 120, A: 255})
		}
	}

	sheet, err := RenderDoctorSummarySheet(
		[]*image.NRGBA{before1, before2},
		[]*image.NRGBA{bleedRes.Image, after2},
		[]string{"NECK BLEED", "TURNAROUND HANDOFF"},
	)
	if err != nil {
		t.Fatalf("RenderDoctorSummarySheet error: %v", err)
	}
	b := sheet.Bounds()
	if b.Dx() < 260 || b.Dy() < 220 {
		t.Fatalf("unexpected sheet bounds: %v", b)
	}

	// Ensure pixels are not uniform (content + headers rendered).
	first := sheet.NRGBAAt(0, 0)
	diffCount := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if sheet.NRGBAAt(x, y) != first {
				diffCount++
			}
		}
	}
	if diffCount < 1000 {
		t.Fatalf("expected rich contact-sheet content, only %d non-bg pixels", diffCount)
	}

	// Ensure validation rejects empty and mismatched inputs.
	if _, err := RenderDoctorSummarySheet(nil, nil, nil); err == nil {
		t.Fatalf("expected error for empty input")
	}
	if _, err := RenderDoctorSummarySheet([]*image.NRGBA{before1}, nil, nil); err == nil {
		t.Fatalf("expected error for mismatched lengths")
	}
	if _, err := RenderDoctorSummarySheet([]*image.NRGBA{before1}, []*image.NRGBA{after2}, []string{"a", "b"}); err == nil {
		t.Fatalf("expected error for mismatched label count")
	}
}
