package pilot

import (
	"bytes"
	"context"
	"image/png"
	"math"
	"strings"
	"testing"

	"dezirobroso/internal/foldshading"
	"dezirobroso/internal/inoverify"
	"dezirobroso/internal/physicspreset"
	"dezirobroso/internal/ribbonmesh"
	"dezirobroso/internal/windtunnel"
)

const (
	v0435TorsoID      = "55555555-5555-4555-8555-555555555501"
	v0435FaceID       = "55555555-5555-4555-8555-555555555502"
	v0435TwintailLID  = "55555555-5555-4555-8555-555555555503"
	v0435TwintailRID  = "55555555-5555-4555-8555-555555555504"
	v0435SkirtID      = "55555555-5555-4555-8555-555555555505"
	v0435SkirtShadID  = "55555555-5555-4555-8555-555555555506"
	v0435TwinLHighID  = "55555555-5555-4555-8555-555555555507"
	v0435HiddenHairID = "55555555-5555-4555-8555-555555555508"
)

func buildV0435Fixture(t *testing.T) Revision {
	t.Helper()
	rev := New().Revisions[0]
	rev.Width = 256
	rev.Height = 256
	rev.Brief.Title = "V0435HairCloth"
	rev.Brief.Palette = map[string]string{
		"skin":  "#f7dcd0",
		"hair":  "#4e3d75",
		"cloth": "#6a7ca8",
	}
	rev, err := rev.RebuildDrawing(map[string]Shape{
		"torso":      {Path: "M 88 118 L 168 118 L 168 190 L 88 190 Z"},
		"face":       {Path: "M 96 42 L 160 42 L 160 112 L 96 112 Z"},
		"twintail_l": {Path: "M 48 56 L 80 56 L 72 210 L 40 210 Z"},
		"twintail_r": {Path: "M 176 56 L 208 56 L 216 210 L 184 210 Z"},
		"skirt":      {Path: "M 76 184 L 180 184 L 200 244 L 56 244 Z"},
		"skirt_shad": {Path: "M 88 196 L 168 196 L 184 240 L 72 240 Z"},
		"twin_l_hi":  {Path: "M 52 80 L 74 80 L 70 110 L 50 110 Z"},
		"hidden_alt": {Path: "M 110 20 L 146 20 L 146 60 L 110 60 Z"},
	}, []Layer{
		{ID: "l-torso", Name: "torso", Marks: []Mark{fill("m-torso", "torso", "$cloth")}},
		{ID: "l-face", Name: "face", Marks: []Mark{fill("m-face", "face", "$skin")}},
		{ID: "l-twin-l", Name: "twintail_L", Marks: []Mark{fill("m-twin-l", "twintail_l", "$hair")}},
		{ID: "l-twin-r", Name: "twintail_R", Marks: []Mark{fill("m-twin-r", "twintail_r", "$hair")}},
		{ID: "l-skirt", Name: "skirt", Marks: []Mark{fill("m-skirt", "skirt", "$cloth")}},
		{ID: "l-skirt-shad", Name: "skirt_shadow", Marks: []Mark{fill("m-skirt-shad", "skirt_shad", "#313b5e")}},
		{ID: "l-twin-l-hi", Name: "twintail_L_highlight", Marks: []Mark{fill("m-twin-l-hi", "twin_l_hi", "#c9bff0")}},
		{ID: "l-hidden", Name: "hidden_hair_alt", Hidden: true, Alternate: true, Marks: []Mark{fill("m-hidden", "hidden_alt", "$hair")}},
	})
	if err != nil {
		t.Fatalf("RebuildDrawing: %v", err)
	}
	rev.MotionParts = []MotionPart{
		{ID: v0435TorsoID, Name: "torso", ExportEnabled: true, Marks: []string{"m-torso"}},
		{ID: v0435FaceID, Name: "face", ExportEnabled: true, Marks: []string{"m-face"}},
		{ID: v0435TwintailLID, Name: "twintail_L", ExportEnabled: true, Marks: []string{"m-twin-l"}},
		{ID: v0435TwintailRID, Name: "twintail_R", ExportEnabled: true, Marks: []string{"m-twin-r"}},
		{ID: v0435SkirtID, Name: "skirt", ExportEnabled: true, Marks: []string{"m-skirt"}},
		{ID: v0435SkirtShadID, Name: "skirt_shadow", ExportEnabled: true, Marks: []string{"m-skirt-shad"}},
		{ID: v0435TwinLHighID, Name: "twintail_L_highlight", ExportEnabled: true, Marks: []string{"m-twin-l-hi"}},
		{ID: v0435HiddenHairID, Name: "hidden_hair_alt", ExportEnabled: true, Marks: []string{"m-hidden"}},
	}
	return rev
}

func verifyV0435INP(t *testing.T, rev Revision, rig *InochiRig) []byte {
	t.Helper()
	var buf bytes.Buffer
	if _, err := WriteInochiWithOptions(context.Background(), &buf, rev, *rig, InochiWriteOptions{
		Scale:     1,
		StageZoom: 1,
		Profile:   ProfileStockInochi08,
	}); err != nil {
		t.Fatalf("WriteInochiWithOptions(stock): %v", err)
	}
	rep, err := inoverify.VerifyINPBytes(buf.Bytes())
	if err != nil {
		t.Fatalf("VerifyINPBytes: %v", err)
	}
	if ok, _ := rep["ok"].(bool); !ok {
		t.Fatalf("VerifyINPBytes failed: %+v", rep)
	}
	return buf.Bytes()
}

func TestV0435GenerateRibbonMeshForRig(t *testing.T) {
	ctx := context.Background()
	rev := buildV0435Fixture(t)

	// Build an initial rig with a 3x5 grid and sway deformation on twintail_L.
	const cols, rows = 3, 5
	deformFrames := make([][][]float32, 3)
	for ki, sign := range []float32{-1, 0, 1} {
		frame := make([][]float32, rows*cols)
		for r := 0; r < rows; r++ {
			wt := float32(r) / float32(rows-1)
			for c := 0; c < cols; c++ {
				frame[r*cols+c] = []float32{sign * 14 * wt, 0}
			}
		}
		deformFrames[ki] = frame
	}
	def0 := float32(0)
	baseRig := &InochiRig{
		Meshes: map[string]InochiGrid{
			v0435TwintailLID: {Columns: cols, Rows: rows},
		},
		Parameters: []InochiParameter{{
			ID:      "hair_sway_l",
			Name:    "HairSwayL",
			Keys:    []float32{-1, 0, 1},
			Default: &def0,
			Deformations: []InochiDeformation{{
				PartID:  v0435TwintailLID,
				Offsets: deformFrames,
			}},
		}},
	}
	boundRig, err := rev.BindInochiRig(ctx, *baseRig)
	if err != nil {
		t.Fatalf("BindInochiRig: %v", err)
	}

	opts := RibbonMeshRigOptions{
		Mesh:           ribbonmesh.DefaultOptions(),
		AttachSkeleton: true,
	}
	outRig, rep, err := GenerateRibbonMeshForRig(ctx, rev, boundRig, opts)
	if err != nil {
		t.Fatalf("GenerateRibbonMeshForRig: %v", err)
	}

	// Verify input rig was not mutated.
	if boundRig.Meshes[v0435TwintailLID].Topology != nil {
		t.Fatalf("input rig was mutated with Topology")
	}
	if boundRig.Skeleton != nil {
		t.Fatalf("input rig skeleton was mutated")
	}

	// Verify twintail_L, twintail_R, skirt were processed, and hidden_hair_alt was skipped.
	processed := map[string]bool{}
	for _, pr := range rep.Parts {
		processed[pr.PartID] = true
		grid, ok := outRig.Meshes[pr.PartID]
		if !ok || grid.Topology == nil {
			t.Fatalf("part %s missing ribbon Topology", pr.PartID)
		}
		if grid.Columns != 0 || grid.Rows != 0 {
			t.Fatalf("part %s custom Topology must have Columns=0, Rows=0", pr.PartID)
		}
		if err := grid.Topology.validate(); err != nil {
			t.Fatalf("part %s invalid topology: %v", pr.PartID, err)
		}
	}
	for _, want := range []string{v0435TwintailLID, v0435TwintailRID, v0435SkirtID} {
		if !processed[want] {
			t.Fatalf("expected part %s to be auto-selected", want)
		}
	}
	if processed[v0435HiddenHairID] {
		t.Fatalf("hidden_hair_alt should be skipped by auto-selection")
	}
	if processed[v0435SkirtShadID] || processed[v0435TwinLHighID] {
		t.Fatalf("overlay shadow/highlight layers should be skipped by auto-selection")
	}

	// Verify deformation was resampled onto the new ribbon mesh vertex count and stayed non-zero.
	newVerts := len(outRig.Meshes[v0435TwintailLID].Topology.XY) / 2
	var maxDisp float64
	foundDef := false
	for _, p := range outRig.Parameters {
		if p.ID != "hair_sway_l" {
			continue
		}
		for _, def := range p.Deformations {
			if def.PartID != v0435TwintailLID {
				continue
			}
			foundDef = true
			if len(def.Offsets[2]) != newVerts {
				t.Fatalf("resampled vertex count = %d, want %d", len(def.Offsets[2]), newVerts)
			}
			for _, off := range def.Offsets[2] {
				if d := math.Hypot(float64(off[0]), float64(off[1])); d > maxDisp {
					maxDisp = d
				}
			}
		}
	}
	if !foundDef || maxDisp < 1.0 {
		t.Fatalf("expected resampled deformation with nonzero sway, found=%v maxDisp=%g", foundDef, maxDisp)
	}

	// Verify skeleton bones and skin were attached cleanly.
	if outRig.Skeleton == nil || len(outRig.Skeleton.Bones) == 0 {
		t.Fatalf("expected attached skeleton bones")
	}
	if err := outRig.Skeleton.Validate(); err != nil {
		t.Fatalf("attached skeleton invalid: %v", err)
	}
	if sk, ok := outRig.Skeleton.Skin[v0435TwintailLID]; !ok || len(sk.Vertices) != newVerts {
		t.Fatalf("expected skin for twintail_L with %d vertices", newVerts)
	}
	if rep.ParamsResampled < 1 || rep.TotalBonesAdded < 4 {
		t.Fatalf("unexpected report stats: %+v", rep)
	}

	// Verify stock .inp export passes inoverify.
	verifyV0435INP(t, rev, outRig)
}

func TestV0435ApplyPhysicsPresetToRig(t *testing.T) {
	ctx := context.Background()
	rev := buildV0435Fixture(t)

	rig0 := &InochiRig{
		Meshes:     map[string]InochiGrid{},
		Parameters: []InochiParameter{},
	}

	opts := PhysicsPresetRigOptions{
		PartIDs: []string{v0435TwintailLID, v0435TwintailRID},
		Preset:  string(physicspreset.PresetLongHair),
	}
	rig1, plan1, err := ApplyPhysicsPresetToRig(ctx, rev, rig0, opts)
	if err != nil {
		t.Fatalf("ApplyPhysicsPresetToRig first run: %v", err)
	}
	if len(rig0.Pendulums) != 0 || len(rig0.Parameters) != 0 {
		t.Fatalf("input rig was mutated")
	}
	if plan1.DetunedPairs < 1 {
		t.Fatalf("expected bilateral detuned pairs >= 1, got %d", plan1.DetunedPairs)
	}
	if len(rig1.Pendulums) != 6 {
		t.Fatalf("expected 6 pendulums (2 twin-tails x 3 stages), got %d", len(rig1.Pendulums))
	}

	// Verify L and R root stage frequencies are detuned.
	var freqL, freqR float64
	for _, p := range rig1.Pendulums {
		if p.Parent != "root" {
			t.Fatalf("pendulum %q parent = %q, want valid group or root", p.ID, p.Parent)
		}
		if strings.Contains(strings.ToLower(p.ID), v0435SanitizeID(v0435TwintailLID)) && strings.HasSuffix(p.ID, "_root") {
			freqL = p.Frequency
		}
		if strings.Contains(strings.ToLower(p.ID), v0435SanitizeID(v0435TwintailRID)) && strings.HasSuffix(p.ID, "_root") {
			freqR = p.Frequency
		}
	}
	if freqL == 0 || freqR == 0 || math.Abs(freqL-freqR) < 1e-3 {
		t.Fatalf("expected detuned L/R frequencies, got L=%g R=%g", freqL, freqR)
	}

	// Verify no Stepped bindings and root row is strictly pinned at [0,0].
	for _, param := range rig1.Parameters {
		if param.InterpolateMode == "Stepped" {
			t.Fatalf("parameter %q emitted forbidden Stepped mode", param.ID)
		}
		for _, def := range param.Deformations {
			if def.InterpolateMode == "Stepped" {
				t.Fatalf("deformation %q emitted forbidden Stepped mode", def.PartID)
			}
			grid := rig1.Meshes[def.PartID]
			for ki, frame := range def.Offsets {
				for c := 0; c < grid.Columns; c++ {
					if frame[c][0] != 0 || frame[c][1] != 0 {
						t.Fatalf("param %q key %d root col %d not pinned: %v", param.ID, ki, c, frame[c])
					}
				}
			}
		}
	}

	// Verify idempotence on repeated application.
	rig2, _, err := ApplyPhysicsPresetToRig(ctx, rev, rig1, opts)
	if err != nil {
		t.Fatalf("ApplyPhysicsPresetToRig second run: %v", err)
	}
	if len(rig2.Pendulums) != len(rig1.Pendulums) || len(rig2.Parameters) != len(rig1.Parameters) {
		t.Fatalf("ApplyPhysicsPresetToRig is not idempotent: %d/%d -> %d/%d",
			len(rig1.Pendulums), len(rig1.Parameters), len(rig2.Pendulums), len(rig2.Parameters))
	}

	verifyV0435INP(t, rev, rig2)

	// Verify SpringPendulum XY preset (fluffy_tail) also exports cleanly.
	tailRig, _, err := ApplyPhysicsPresetToRig(ctx, rev, rig0, PhysicsPresetRigOptions{
		PartIDs: []string{v0435SkirtID},
		Preset:  string(physicspreset.PresetFluffyTail),
	})
	if err != nil {
		t.Fatalf("ApplyPhysicsPresetToRig fluffy_tail: %v", err)
	}
	verifyV0435INP(t, rev, tailRig)
}

func TestV0435RunWindTunnelOnRevision(t *testing.T) {
	ctx := context.Background()
	rev := buildV0435Fixture(t)

	rig, _, err := ApplyPhysicsPresetToRig(ctx, rev, nil, PhysicsPresetRigOptions{
		Preset: string(physicspreset.PresetLongHair),
	})
	if err != nil {
		t.Fatalf("ApplyPhysicsPresetToRig: %v", err)
	}

	rep, strip, err := RunWindTunnelOnRevision(ctx, rev, rig, WindTunnelRigOptions{
		Impulse:     windtunnel.ImpulseHeadFlickStop,
		DurationSec: 1.0,
		FPS:         30,
		Amplitude:   1.0,
		Strip: windtunnel.StripOptions{
			Width:  640,
			Height: 240,
			Panels: 4,
		},
	})
	if err != nil {
		t.Fatalf("RunWindTunnelOnRevision: %v", err)
	}
	if rep.FrameCount != 30 || len(rep.Waveform) != 30 || len(rep.Parts) == 0 {
		t.Fatalf("unexpected windtunnel report: frames=%d wave=%d parts=%d",
			rep.FrameCount, len(rep.Waveform), len(rep.Parts))
	}
	if strip == nil || strip.Bounds().Dx() != 640 || strip.Bounds().Dy() != 240 {
		t.Fatalf("unexpected strip bounds: %v", strip)
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, strip); err != nil {
		t.Fatalf("encode diagnostic strip PNG: %v", err)
	}
	if pngBuf.Len() == 0 {
		t.Fatalf("diagnostic strip PNG is empty")
	}
	// Ensure strip is non-blank (at least 2 distinct colors).
	first := strip.NRGBAAt(0, 0)
	varied := false
	for y := 0; y < strip.Bounds().Dy() && !varied; y += 4 {
		for x := 0; x < strip.Bounds().Dx() && !varied; x += 4 {
			if strip.NRGBAAt(x, y) != first {
				varied = true
			}
		}
	}
	if !varied {
		t.Fatalf("diagnostic strip image is blank")
	}
}

func TestV0435CompileFoldShadingIntoRig(t *testing.T) {
	ctx := context.Background()
	rev := buildV0435Fixture(t)

	// Add a clip relationship on face->torso to verify checkMasks safety won't break.
	// Also build sway deformations on skirt and twintail_L so auto-pairing fires.
	rig, _, err := ApplyPhysicsPresetToRig(ctx, rev, nil, PhysicsPresetRigOptions{
		PartIDs: []string{v0435TwintailLID, v0435SkirtID},
		Preset:  string(physicspreset.PresetPleatedSkirt),
	})
	if err != nil {
		t.Fatalf("ApplyPhysicsPresetToRig: %v", err)
	}

	fsOpts := FoldShadingRigOptions{
		Shading: foldshading.Options{
			ShadowBaseOpacity:    0.05,
			ShadowMaxOpacity:     0.65,
			ShadowGain:           1.0,
			ShadowTint:           [3]float64{0.35, 0.28, 0.44},
			HighlightBlendMode:   "AddGlow",
			HighlightSlideGain:   0.5,
			MaxSlidePx:           12,
			CurvatureSensitivity: 1.0,
		},
	}
	shaded, plan, err := CompileFoldShadingIntoRig(ctx, rev, rig, fsOpts)
	if err != nil {
		t.Fatalf("CompileFoldShadingIntoRig: %v", err)
	}
	if len(rig.PartStyles) != 0 {
		t.Fatalf("input rig was mutated")
	}

	styleByPart := map[string]InochiPartStyle{}
	for _, st := range shaded.PartStyles {
		styleByPart[st.PartID] = st
	}
	if st, ok := styleByPart[v0435SkirtShadID]; !ok || st.BlendMode != "Multiply" {
		t.Fatalf("expected skirt_shadow Multiply style, got %+v", styleByPart[v0435SkirtShadID])
	}
	if st, ok := styleByPart[v0435TwinLHighID]; !ok || st.BlendMode != "AddGlow" {
		t.Fatalf("expected twintail_L_highlight AddGlow style, got %+v", styleByPart[v0435TwinLHighID])
	}
	if len(plan.OpacityChannels) == 0 || len(plan.SlideChannels) == 0 {
		t.Fatalf("expected opacity and slide channels, got op=%d slide=%d", len(plan.OpacityChannels), len(plan.SlideChannels))
	}
	if len(shaded.Masks[v0435SkirtShadID]) != 1 || shaded.Masks[v0435SkirtShadID][0].Part != v0435SkirtID {
		t.Fatalf("expected skirt_shadow masked onto skirt, got %+v", shaded.Masks[v0435SkirtShadID])
	}
	if len(shaded.Masks[v0435TwinLHighID]) != 1 || shaded.Masks[v0435TwinLHighID][0].Part != v0435TwintailLID {
		t.Fatalf("expected twintail_L_highlight masked onto twintail_L, got %+v", shaded.Masks[v0435TwinLHighID])
	}

	// Verify idempotence.
	shaded2, _, err := CompileFoldShadingIntoRig(ctx, rev, shaded, fsOpts)
	if err != nil {
		t.Fatalf("CompileFoldShadingIntoRig second run: %v", err)
	}
	if len(shaded2.PartStyles) != len(shaded.PartStyles) {
		t.Fatalf("part styles duplicated on re-run")
	}
	if len(shaded2.Masks[v0435SkirtShadID]) != 1 {
		t.Fatalf("masks duplicated on re-run")
	}

	// Ensure no Stepped channels were emitted.
	for _, p := range shaded2.Parameters {
		for _, ch := range p.Channels {
			if ch.InterpolateMode == "Stepped" {
				t.Fatalf("channel %q on %q emitted Stepped mode", ch.Property, ch.PartID)
			}
		}
	}

	// Verify checkMasks safety when the base part itself is clipped.
	clippedRev := rev
	clippedRev, err = clippedRev.RebuildDrawing(map[string]Shape{
		"torso":      {Path: "M 88 118 L 168 118 L 168 190 L 88 190 Z"},
		"face":       {Path: "M 96 42 L 160 42 L 160 112 L 96 112 Z"},
		"twintail_l": {Path: "M 48 56 L 80 56 L 72 210 L 40 210 Z"},
		"twintail_r": {Path: "M 176 56 L 208 56 L 216 210 L 184 210 Z"},
		"skirt":      {Path: "M 76 184 L 180 184 L 200 244 L 56 244 Z"},
		"skirt_shad": {Path: "M 88 196 L 168 196 L 184 240 L 72 240 Z"},
		"twin_l_hi":  {Path: "M 52 80 L 74 80 L 70 110 L 50 110 Z"},
		"hidden_alt": {Path: "M 110 20 L 146 20 L 146 60 L 110 60 Z"},
	}, []Layer{
		{ID: "l-torso", Name: "torso", Marks: []Mark{fill("m-torso", "torso", "$cloth")}},
		{ID: "l-face", Name: "face", Marks: []Mark{fill("m-face", "face", "$skin")}},
		{ID: "l-twin-l", Name: "twintail_L", Marks: []Mark{fill("m-twin-l", "twintail_l", "$hair")}},
		{ID: "l-twin-r", Name: "twintail_R", Marks: []Mark{fill("m-twin-r", "twintail_r", "$hair")}},
		{ID: "l-skirt", Name: "skirt", Marks: []Mark{{ID: "m-skirt", Stage: Base, Color: "$cloth", Clip: "torso", Path: "M 76 184 L 180 184 L 200 244 L 56 244 Z"}}},
		{ID: "l-skirt-shad", Name: "skirt_shadow", Marks: []Mark{fill("m-skirt-shad", "skirt_shad", "#313b5e")}},
		{ID: "l-twin-l-hi", Name: "twintail_L_highlight", Marks: []Mark{fill("m-twin-l-hi", "twin_l_hi", "#c9bff0")}},
		{ID: "l-hidden", Name: "hidden_hair_alt", Hidden: true, Alternate: true, Marks: []Mark{fill("m-hidden", "hidden_alt", "$hair")}},
	})
	if err != nil {
		t.Fatalf("RebuildDrawing clipped: %v", err)
	}
	clippedRev.MotionParts = append([]MotionPart(nil), rev.MotionParts...)
	for i := range clippedRev.MotionParts {
		if clippedRev.MotionParts[i].ID == v0435SkirtID {
			clippedRev.MotionParts[i].Clip = &MotionClip{TargetPartID: v0435TorsoID, ShapeID: "torso"}
		}
	}
	clippedRig, _, err := ApplyPhysicsPresetToRig(ctx, clippedRev, nil, PhysicsPresetRigOptions{
		PartIDs: []string{v0435TwintailLID, v0435SkirtID},
		Preset:  string(physicspreset.PresetPleatedSkirt),
	})
	if err != nil {
		t.Fatalf("ApplyPhysicsPresetToRig clipped: %v", err)
	}
	clippedShaded, _, err := CompileFoldShadingIntoRig(ctx, clippedRev, clippedRig, fsOpts)
	if err != nil {
		t.Fatalf("CompileFoldShadingIntoRig clipped base: %v", err)
	}
	if len(clippedShaded.Masks[v0435SkirtShadID]) != 0 {
		t.Fatalf("clipped base part must not be wired as a mask source")
	}
	verifyV0435INP(t, clippedRev, clippedShaded)

	// Export standard shaded rig to stock .inp and verify.
	verifyV0435INP(t, rev, shaded2)
}

func TestV0435EndToEndPipeline(t *testing.T) {
	ctx := context.Background()
	rev := buildV0435Fixture(t)

	rig, rmRep, err := GenerateRibbonMeshForRig(ctx, rev, nil, RibbonMeshRigOptions{
		Mesh:           ribbonmesh.DefaultOptions(),
		AttachSkeleton: false,
	})
	if err != nil {
		t.Fatalf("GenerateRibbonMeshForRig: %v", err)
	}
	if len(rmRep.Parts) < 3 {
		t.Fatalf("expected at least 3 ribbon parts, got %d", len(rmRep.Parts))
	}

	rig, physPlan, err := ApplyPhysicsPresetToRig(ctx, rev, rig, PhysicsPresetRigOptions{
		Preset: string(physicspreset.PresetLongHair),
	})
	if err != nil {
		t.Fatalf("ApplyPhysicsPresetToRig: %v", err)
	}
	if physPlan.DetunedPairs < 1 {
		t.Fatalf("expected detuned bilateral twin-tail pair")
	}

	rig, fsPlan, err := CompileFoldShadingIntoRig(ctx, rev, rig, FoldShadingRigOptions{})
	if err != nil {
		t.Fatalf("CompileFoldShadingIntoRig: %v", err)
	}
	if len(fsPlan.Styles) < 2 {
		t.Fatalf("expected shadow+highlight styles, got %d", len(fsPlan.Styles))
	}

	wtRep, strip, err := RunWindTunnelOnRevision(ctx, rev, rig, WindTunnelRigOptions{
		Impulse:     windtunnel.ImpulseGustPulse,
		DurationSec: 0.8,
		FPS:         30,
	})
	if err != nil {
		t.Fatalf("RunWindTunnelOnRevision: %v", err)
	}
	if wtRep.FrameCount < 20 || strip == nil {
		t.Fatalf("invalid windtunnel output")
	}

	verifyV0435INP(t, rev, rig)
}
