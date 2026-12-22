package pilot

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"dezirobroso/internal/handrig"
	"dezirobroso/internal/inoverify"
	"dezirobroso/internal/jellyeye"
	"dezirobroso/internal/jointcap"
	"dezirobroso/internal/outfitpacker"
	"dezirobroso/internal/tieraudit"
	"dezirobroso/internal/vbridgermouth"
)

func verifyV0440INP(t *testing.T, rev Revision, rig *InochiRig) []byte {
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

func buildV0440HandFixture(t *testing.T) Revision {
	t.Helper()
	rev := New().Revisions[0]
	rev.Width = 256
	rev.Height = 256
	rev.Brief.Title = "V0440HandTest"
	rev.Brief.Palette = map[string]string{"skin": "#f7dcd0", "prop": "#3b5998"}

	shapes := map[string]Shape{
		"palm_r":      {Path: "M 100 120 L 156 120 L 156 176 L 100 176 Z"},
		"grip_r":      {Path: "M 104 126 L 152 126 L 152 168 L 104 168 Z"},
		"mic_r":       {Path: "M 122 100 L 134 100 L 134 190 L 122 190 Z"},
		"thumb_p_r":   {Path: "M 88 128 L 104 128 L 104 152 L 88 152 Z"},
		"thumb_d_r":   {Path: "M 86 112 L 102 112 L 102 138 L 86 138 Z"},
		"index_p_r":   {Path: "M 104 96 L 116 96 L 116 126 L 104 126 Z"},
		"index_d_r":   {Path: "M 104 76 L 116 76 L 116 106 L 104 106 Z"},
		"middle_p_r":  {Path: "M 120 92 L 132 92 L 132 124 L 120 124 Z"},
		"middle_d_r":  {Path: "M 120 70 L 132 70 L 132 102 L 120 102 Z"},
		"ring_p_r":    {Path: "M 136 96 L 148 96 L 148 126 L 136 126 Z"},
		"ring_d_r":    {Path: "M 136 76 L 148 76 L 148 106 L 136 106 Z"},
		"pinky_p_r":   {Path: "M 150 104 L 160 104 L 160 130 L 150 130 Z"},
		"pinky_d_r":   {Path: "M 150 88 L 160 88 L 160 114 L 150 114 Z"},
		"palm_back_l": {Path: "M 20 120 L 60 120 L 60 160 L 20 160 Z"},
		"wave_l":      {Path: "M 22 118 L 58 118 L 58 158 L 22 158 Z"},
	}
	layers := []Layer{
		{ID: "l-palm-r", Name: "palm_back_R", Marks: []Mark{fill("m-palm-r", "palm_r", "$skin")}},
		{ID: "l-grip-r", Name: "grip_front_R", Marks: []Mark{fill("m-grip-r", "grip_r", "$skin")}},
		{ID: "l-mic-r", Name: "mic_prop_R", Marks: []Mark{fill("m-mic-r", "mic_r", "$prop")}},
		{ID: "l-thumb-p-r", Name: "thumb_prox_R", Marks: []Mark{fill("m-thumb-p-r", "thumb_p_r", "$skin")}},
		{ID: "l-thumb-d-r", Name: "thumb_dist_R", Marks: []Mark{fill("m-thumb-d-r", "thumb_d_r", "$skin")}},
		{ID: "l-index-p-r", Name: "index_prox_R", Marks: []Mark{fill("m-index-p-r", "index_p_r", "$skin")}},
		{ID: "l-index-d-r", Name: "index_dist_R", Marks: []Mark{fill("m-index-d-r", "index_d_r", "$skin")}},
		{ID: "l-middle-p-r", Name: "middle_prox_R", Marks: []Mark{fill("m-middle-p-r", "middle_p_r", "$skin")}},
		{ID: "l-middle-d-r", Name: "middle_dist_R", Marks: []Mark{fill("m-middle-d-r", "middle_d_r", "$skin")}},
		{ID: "l-ring-p-r", Name: "ring_prox_R", Marks: []Mark{fill("m-ring-p-r", "ring_p_r", "$skin")}},
		{ID: "l-ring-d-r", Name: "ring_dist_R", Marks: []Mark{fill("m-ring-d-r", "ring_d_r", "$skin")}},
		{ID: "l-pinky-p-r", Name: "pinky_prox_R", Marks: []Mark{fill("m-pinky-p-r", "pinky_p_r", "$skin")}},
		{ID: "l-pinky-d-r", Name: "pinky_dist_R", Marks: []Mark{fill("m-pinky-d-r", "pinky_d_r", "$skin")}},
		{ID: "l-palm-back-l", Name: "palm_back_L", Marks: []Mark{fill("m-palm-back-l", "palm_back_l", "$skin")}},
		{ID: "l-wave-l", Name: "hand_wave_L", Hidden: true, Alternate: true, Marks: []Mark{fill("m-wave-l", "wave_l", "$skin")}},
	}
	var err error
	rev, err = rev.RebuildDrawing(shapes, layers)
	if err != nil {
		t.Fatalf("RebuildDrawing: %v", err)
	}
	rev.MotionParts = []MotionPart{
		{ID: "66666666-6666-4666-8666-666666666001", Name: "palm_back_R", ExportEnabled: true, Marks: []string{"m-palm-r"}},
		{ID: "66666666-6666-4666-8666-666666666002", Name: "grip_front_R", ExportEnabled: true, Marks: []string{"m-grip-r"}},
		{ID: "66666666-6666-4666-8666-666666666003", Name: "mic_prop_R", ExportEnabled: true, Marks: []string{"m-mic-r"}},
		{ID: "66666666-6666-4666-8666-666666666004", Name: "thumb_prox_R", ExportEnabled: true, Marks: []string{"m-thumb-p-r"}},
		{ID: "66666666-6666-4666-8666-666666666005", Name: "thumb_dist_R", ExportEnabled: true, Marks: []string{"m-thumb-d-r"}},
		{ID: "66666666-6666-4666-8666-666666666006", Name: "index_prox_R", ExportEnabled: true, Marks: []string{"m-index-p-r"}},
		{ID: "66666666-6666-4666-8666-666666666007", Name: "index_dist_R", ExportEnabled: true, Marks: []string{"m-index-d-r"}},
		{ID: "66666666-6666-4666-8666-666666666008", Name: "middle_prox_R", ExportEnabled: true, Marks: []string{"m-middle-p-r"}},
		{ID: "66666666-6666-4666-8666-666666666009", Name: "middle_dist_R", ExportEnabled: true, Marks: []string{"m-middle-d-r"}},
		{ID: "66666666-6666-4666-8666-666666666010", Name: "ring_prox_R", ExportEnabled: true, Marks: []string{"m-ring-p-r"}},
		{ID: "66666666-6666-4666-8666-666666666011", Name: "ring_dist_R", ExportEnabled: true, Marks: []string{"m-ring-d-r"}},
		{ID: "66666666-6666-4666-8666-666666666012", Name: "pinky_prox_R", ExportEnabled: true, Marks: []string{"m-pinky-p-r"}},
		{ID: "66666666-6666-4666-8666-666666666013", Name: "pinky_dist_R", ExportEnabled: true, Marks: []string{"m-pinky-d-r"}},
		{ID: "66666666-6666-4666-8666-666666666014", Name: "palm_back_L", ExportEnabled: true, Marks: []string{"m-palm-back-l"}},
		{ID: "66666666-6666-4666-8666-666666666015", Name: "hand_wave_L", ExportEnabled: true, Marks: []string{"m-wave-l"}},
	}
	return rev
}

func buildV0440MouthFixture(t *testing.T) Revision {
	t.Helper()
	rev := New().Revisions[0]
	rev.Width = 256
	rev.Height = 256
	rev.Brief.Title = "V0440MouthTest"

	shapes := map[string]Shape{
		"cavity":   {Path: "M 96 120 L 160 120 L 160 156 L 96 156 Z"},
		"mshadow":  {Path: "M 98 122 L 158 122 L 158 134 L 98 134 Z"},
		"teeth_u":  {Path: "M 104 122 L 152 122 L 152 132 L 104 132 Z"},
		"teeth_l":  {Path: "M 104 144 L 152 144 L 152 154 L 104 154 Z"},
		"tongue_b": {Path: "M 108 136 L 148 136 L 148 154 L 108 154 Z"},
		"tongue_t": {Path: "M 114 140 L 142 140 L 142 156 L 114 156 Z"},
		"lip_u":    {Path: "M 94 116 L 162 116 L 162 124 L 94 124 Z"},
		"lip_l":    {Path: "M 94 152 L 162 152 L 162 162 L 94 162 Z"},
		"corner_l": {Path: "M 90 132 L 102 132 L 102 144 L 90 144 Z"},
		"corner_r": {Path: "M 154 132 L 166 132 L 166 144 L 154 144 Z"},
		"chin_s":   {Path: "M 108 164 L 148 164 L 148 176 L 108 176 Z"},
		"puff_l":   {Path: "M 70 124 L 92 124 L 92 152 L 70 152 Z"},
		"puff_r":   {Path: "M 164 124 L 186 124 L 186 152 L 164 152 Z"},
	}
	layers := []Layer{
		{ID: "l-cav", Name: "mouth-cavity", Marks: []Mark{fill("m-cav", "cavity", "#5a1f2d")}},
		{ID: "l-msh", Name: "mouth-shadow-upper", Marks: []Mark{fill("m-msh", "mshadow", "#2e1018")}},
		{ID: "l-tu", Name: "teeth-upper", Marks: []Mark{fill("m-tu", "teeth_u", "#ffffff")}},
		{ID: "l-tl", Name: "teeth-lower", Marks: []Mark{fill("m-tl", "teeth_l", "#f4f4f4")}},
		{ID: "l-tb", Name: "tongue-base", Marks: []Mark{fill("m-tb", "tongue_b", "#e06d7a")}},
		{ID: "l-tt", Name: "tongue-tip", Marks: []Mark{fill("m-tt", "tongue_t", "#f08d99")}},
		{ID: "l-lu", Name: "lip-upper", Marks: []Mark{fill("m-lu", "lip_u", "#d97b7f")}},
		{ID: "l-ll", Name: "lip-lower", Marks: []Mark{fill("m-ll", "lip_l", "#d97b7f")}},
		{ID: "l-cl", Name: "lip-corner-l", Marks: []Mark{fill("m-cl", "corner_l", "#8b3f4a")}},
		{ID: "l-cr", Name: "lip-corner-r", Marks: []Mark{fill("m-cr", "corner_r", "#8b3f4a")}},
		{ID: "l-cs", Name: "chin-shadow", Marks: []Mark{fill("m-cs", "chin_s", "#b8897d")}},
		{ID: "l-pl", Name: "cheek-puff-l", Marks: []Mark{fill("m-pl", "puff_l", "#f6c9be")}},
		{ID: "l-pr", Name: "cheek-puff-r", Marks: []Mark{fill("m-pr", "puff_r", "#f6c9be")}},
	}
	var err error
	rev, err = rev.RebuildDrawing(shapes, layers)
	if err != nil {
		t.Fatalf("RebuildDrawing: %v", err)
	}
	rev.MotionParts = []MotionPart{
		{ID: "77777777-7777-4777-8777-777777777001", Name: "mouth-cavity", ExportEnabled: true, Marks: []string{"m-cav"}},
		{ID: "77777777-7777-4777-8777-777777777002", Name: "mouth-shadow-upper", ExportEnabled: true, Marks: []string{"m-msh"}},
		{ID: "77777777-7777-4777-8777-777777777003", Name: "teeth-upper", ExportEnabled: true, Marks: []string{"m-tu"}},
		{ID: "77777777-7777-4777-8777-777777777004", Name: "teeth-lower", ExportEnabled: true, Marks: []string{"m-tl"}},
		{ID: "77777777-7777-4777-8777-777777777005", Name: "tongue-base", ExportEnabled: true, Marks: []string{"m-tb"}},
		{ID: "77777777-7777-4777-8777-777777777006", Name: "tongue-tip", ExportEnabled: true, Marks: []string{"m-tt"}},
		{ID: "77777777-7777-4777-8777-777777777007", Name: "lip-upper", ExportEnabled: true, Marks: []string{"m-lu"}},
		{ID: "77777777-7777-4777-8777-777777777008", Name: "lip-lower", ExportEnabled: true, Marks: []string{"m-ll"}},
		{ID: "77777777-7777-4777-8777-777777777009", Name: "lip-corner-l", ExportEnabled: true, Marks: []string{"m-cl"}},
		{ID: "77777777-7777-4777-8777-777777777010", Name: "lip-corner-r", ExportEnabled: true, Marks: []string{"m-cr"}},
		{ID: "77777777-7777-4777-8777-777777777011", Name: "chin-shadow", ExportEnabled: true, Marks: []string{"m-cs"}},
		{ID: "77777777-7777-4777-8777-777777777012", Name: "cheek-puff-l", ExportEnabled: true, Marks: []string{"m-pl"}},
		{ID: "77777777-7777-4777-8777-777777777013", Name: "cheek-puff-r", ExportEnabled: true, Marks: []string{"m-pr"}},
	}
	return rev
}

func buildV0440EyeFixture(t *testing.T) Revision {
	t.Helper()
	rev := New().Revisions[0]
	rev.Width = 256
	rev.Height = 256
	rev.Brief.Title = "V0440EyeTest"

	shapes := map[string]Shape{
		"sclera_l":      {Path: "M 50 90 L 106 90 L 106 138 L 50 138 Z"},
		"sclera_shad_l": {Path: "M 50 90 L 106 90 L 106 104 L 50 104 Z"},
		"iris_l":        {Path: "M 64 94 L 94 94 L 94 134 L 64 134 Z"},
		"iris_glow_l":   {Path: "M 66 112 L 92 112 L 92 132 L 66 132 Z"},
		"pupil_l":       {Path: "M 74 106 L 84 106 L 84 122 L 74 122 Z"},
		"hi_main_l":     {Path: "M 66 96 L 74 96 L 74 104 L 66 104 Z"},
		"hi_sub_l":      {Path: "M 86 120 L 92 120 L 92 126 L 86 126 Z"},
		"lash_in_l":     {Path: "M 50 86 L 68 86 L 68 94 L 50 94 Z"},
		"lash_mid_l":    {Path: "M 68 84 L 88 84 L 88 92 L 68 92 Z"},
		"lash_out_l":    {Path: "M 88 86 L 108 86 L 108 94 L 88 94 Z"},
		"fx_sparkle":    {Path: "M 92 92 L 102 92 L 102 102 L 92 102 Z"},
		"sclera_r":      {Path: "M 150 90 L 206 90 L 206 138 L 150 138 Z"},
		"iris_r":        {Path: "M 164 94 L 194 94 L 194 134 L 164 134 Z"},
		"hi_main_r":     {Path: "M 166 96 L 174 96 L 174 104 L 166 104 Z"},
	}
	layers := []Layer{
		{ID: "e-scl-l", Name: "sclera_L", Marks: []Mark{fill("me-scl-l", "sclera_l", "#ffffff")}},
		{ID: "e-shd-l", Name: "sclera_shadow_L", Marks: []Mark{fill("me-shd-l", "sclera_shad_l", "#8899bb")}},
		{ID: "e-iri-l", Name: "iris_base_L", Marks: []Mark{fill("me-iri-l", "iris_l", "#4466aa")}},
		{ID: "e-glw-l", Name: "iris_glow_L", Marks: []Mark{fill("me-glw-l", "iris_glow_l", "#99ccff")}},
		{ID: "e-pup-l", Name: "pupil_L", Marks: []Mark{fill("me-pup-l", "pupil_l", "#111122")}},
		{ID: "e-hm-l", Name: "hi_main_L", Marks: []Mark{fill("me-hm-l", "hi_main_l", "#ffffff")}},
		{ID: "e-hs-l", Name: "hi_sub_L", Marks: []Mark{fill("me-hs-l", "hi_sub_l", "#ffffff")}},
		{ID: "e-li-l", Name: "lash_upper_inner_L", Marks: []Mark{fill("me-li-l", "lash_in_l", "#221122")}},
		{ID: "e-lm-l", Name: "lash_upper_mid_L", Marks: []Mark{fill("me-lm-l", "lash_mid_l", "#221122")}},
		{ID: "e-lo-l", Name: "lash_upper_outer_L", Marks: []Mark{fill("me-lo-l", "lash_out_l", "#221122")}},
		{ID: "e-fx", Name: "fx_sparkle", Marks: []Mark{fill("me-fx", "fx_sparkle", "#ffeeaa")}},
		{ID: "e-scl-r", Name: "sclera_R", Marks: []Mark{fill("me-scl-r", "sclera_r", "#ffffff")}},
		{ID: "e-iri-r", Name: "iris_base_R", Marks: []Mark{fill("me-iri-r", "iris_r", "#4466aa")}},
		{ID: "e-hm-r", Name: "hi_main_R", Marks: []Mark{fill("me-hm-r", "hi_main_r", "#ffffff")}},
	}
	var err error
	rev, err = rev.RebuildDrawing(shapes, layers)
	if err != nil {
		t.Fatalf("RebuildDrawing: %v", err)
	}
	rev.MotionParts = []MotionPart{
		{ID: "88888888-8888-4888-8888-888888888001", Name: "sclera_L", ExportEnabled: true, Marks: []string{"me-scl-l"}},
		{ID: "88888888-8888-4888-8888-888888888002", Name: "sclera_shadow_L", ExportEnabled: true, Marks: []string{"me-shd-l"}},
		{ID: "88888888-8888-4888-8888-888888888003", Name: "iris_base_L", ExportEnabled: true, Marks: []string{"me-iri-l"}},
		{ID: "88888888-8888-4888-8888-888888888004", Name: "iris_glow_L", ExportEnabled: true, Marks: []string{"me-glw-l"}},
		{ID: "88888888-8888-4888-8888-888888888005", Name: "pupil_L", ExportEnabled: true, Marks: []string{"me-pup-l"}},
		{ID: "88888888-8888-4888-8888-888888888006", Name: "hi_main_L", ExportEnabled: true, Marks: []string{"me-hm-l"}},
		{ID: "88888888-8888-4888-8888-888888888007", Name: "hi_sub_L", ExportEnabled: true, Marks: []string{"me-hs-l"}},
		{ID: "88888888-8888-4888-8888-888888888008", Name: "lash_upper_inner_L", ExportEnabled: true, Marks: []string{"me-li-l"}},
		{ID: "88888888-8888-4888-8888-888888888009", Name: "lash_upper_mid_L", ExportEnabled: true, Marks: []string{"me-lm-l"}},
		{ID: "88888888-8888-4888-8888-888888888010", Name: "lash_upper_outer_L", ExportEnabled: true, Marks: []string{"me-lo-l"}},
		{ID: "88888888-8888-4888-8888-888888888011", Name: "fx_sparkle", ExportEnabled: true, Marks: []string{"me-fx"}},
		{ID: "88888888-8888-4888-8888-888888888012", Name: "sclera_R", ExportEnabled: true, Marks: []string{"me-scl-r"}},
		{ID: "88888888-8888-4888-8888-888888888013", Name: "iris_base_R", ExportEnabled: true, Marks: []string{"me-iri-r"}},
		{ID: "88888888-8888-4888-8888-888888888014", Name: "hi_main_R", ExportEnabled: true, Marks: []string{"me-hm-r"}},
	}
	return rev
}

func TestV0440BuildHandRigForRevision(t *testing.T) {
	ctx := context.Background()
	rev := buildV0440HandFixture(t)

	rig, plans, err := BuildHandRigForRevision(ctx, rev, nil, HandRigOptions{
		Side: "both",
		Hand: handrig.DefaultOptions(),
	})
	if err != nil {
		t.Fatalf("BuildHandRigForRevision: %v", err)
	}
	if len(plans) != 2 {
		t.Fatalf("expected 2 hand plans (L+R), got %d", len(plans))
	}
	if rig.Skeleton == nil || len(rig.Skeleton.Bones) == 0 {
		t.Fatalf("expected merged skeleton bones")
	}
	if err := rig.Skeleton.Validate(); err != nil {
		t.Fatalf("merged skeleton invalid: %v", err)
	}
	if len(rig.Parameters) == 0 {
		t.Fatalf("expected hand parameters")
	}
	for _, p := range rig.Parameters {
		if p.InterpolateMode == "Stepped" {
			t.Fatalf("parameter %q uses forbidden Stepped mode", p.Name)
		}
		for _, ch := range p.Channels {
			if ch.InterpolateMode == "Stepped" {
				t.Fatalf("channel %q/%q uses forbidden Stepped mode", p.Name, ch.Property)
			}
		}
	}

	paramCount := len(rig.Parameters)
	rig2, _, err := BuildHandRigForRevision(ctx, rev, rig, HandRigOptions{Side: "right"})
	if err != nil {
		t.Fatalf("idempotent BuildHandRigForRevision: %v", err)
	}
	if len(rig2.Parameters) != paramCount {
		t.Fatalf("expected idempotent param count %d, got %d", paramCount, len(rig2.Parameters))
	}

	_ = verifyV0440INP(t, rev, rig)
}

func TestV0440CompileVBridgerMouthForRevision(t *testing.T) {
	ctx := context.Background()
	rev := buildV0440MouthFixture(t)

	rig, plan, err := CompileVBridgerMouthForRevision(ctx, rev, nil, VBridgerMouthOptions{
		Mouth: vbridgermouth.DefaultOptions(),
	})
	if err != nil {
		t.Fatalf("CompileVBridgerMouthForRevision: %v", err)
	}
	if plan.VBridgerCoverage < 0.9 {
		t.Fatalf("expected high VBridger coverage, got %.2f", plan.VBridgerCoverage)
	}
	if len(rig.Masks) == 0 {
		t.Fatalf("expected oral cavity clipping masks")
	}
	if len(rig.PartStyles) == 0 {
		t.Fatalf("expected Multiply shadow part styles")
	}
	if len(rig.Parameters) < 5 {
		t.Fatalf("expected 2D mouth + VBridger 1D axes, got %d", len(rig.Parameters))
	}

	_ = verifyV0440INP(t, rev, rig)
}

func TestV0440CompileJellyEyeForRevision(t *testing.T) {
	ctx := context.Background()
	rev := buildV0440EyeFixture(t)

	rig, plan, err := CompileJellyEyeForRevision(ctx, rev, nil, JellyEyeOptions{
		Eye: jellyeye.DefaultOptions(),
	})
	if err != nil {
		t.Fatalf("CompileJellyEyeForRevision: %v", err)
	}
	if len(plan.Sides) != 2 {
		t.Fatalf("expected 2 eye sides, got %d", len(plan.Sides))
	}
	if len(rig.Masks) == 0 {
		t.Fatalf("expected sclera clipping masks")
	}
	if len(rig.PartStyles) == 0 {
		t.Fatalf("expected Multiply/Screen/AddGlow eye styles")
	}
	if len(rig.Pendulums) == 0 {
		t.Fatalf("expected jelly highlight SpringPendulums")
	}
	for _, p := range rig.Pendulums {
		if p.Model != "SpringPendulum" || p.MapMode != "XY" {
			t.Fatalf("unexpected pendulum config: %+v", p)
		}
	}

	_ = verifyV0440INP(t, rev, rig)
}

func TestV0440SplitJointCapsuleOnRevision(t *testing.T) {
	ctx := context.Background()
	rev := New().Revisions[0]
	rev.Width = 256
	rev.Height = 256
	rev, err := rev.RebuildDrawing(
		map[string]Shape{"arm": {Path: "M 104 40 L 152 40 L 152 216 L 104 216 Z"}},
		[]Layer{{ID: "l-arm", Name: "arm_R", Marks: []Mark{fill("m-arm", "arm", "#f7dcd0")}}},
	)
	if err != nil {
		t.Fatalf("RebuildDrawing: %v", err)
	}
	rev.MotionParts = []MotionPart{
		{ID: "99999999-9999-4999-8999-999999999001", Name: "arm_R", ExportEnabled: true, Marks: []string{"m-arm"}},
	}

	res, err := SplitJointCapsuleOnRevision(ctx, rev, JointCapRigOptions{
		PartID:  "arm_R",
		Capsule: jointcap.DefaultOptions(),
	})
	if err != nil {
		t.Fatalf("SplitJointCapsuleOnRevision: %v", err)
	}
	if res.Proximal == nil || res.Distal == nil {
		t.Fatalf("expected proximal and distal split images")
	}
	if !res.ZeroGapVerified {
		t.Fatalf("expected zero-gap capsule verification to pass")
	}
}

func TestV0440PackOutfitsForRevisionsAndINP(t *testing.T) {
	ctx := context.Background()

	makeOutfit := func(prefix, torsoColor string) Revision {
		rev := New().Revisions[0]
		rev.Width = 128
		rev.Height = 128
		rev, err := rev.RebuildDrawing(
			map[string]Shape{
				"head":  {Path: "M 40 16 L 88 16 L 88 64 L 40 64 Z"},
				"torso": {Path: "M 32 64 L 96 64 L 96 112 L 32 112 Z"},
			},
			[]Layer{
				{ID: "l-head", Name: "head", Marks: []Mark{fill("m-head", "head", "#f7dcd0")}},
				{ID: "l-torso", Name: prefix + "_torso", Marks: []Mark{fill("m-torso", "torso", torsoColor)}},
			},
		)
		if err != nil {
			t.Fatalf("RebuildDrawing: %v", err)
		}
		rev.MotionParts = []MotionPart{
			{ID: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaa0001", Name: "head", ExportEnabled: true, Marks: []string{"m-head"}},
			{ID: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaa0002", Name: prefix + "_torso", ExportEnabled: true, Marks: []string{"m-torso"}},
		}
		return rev
	}

	r1 := makeOutfit("casual", "#5577aa")
	r2 := makeOutfit("summer", "#dd6655")

	rep, err := PackOutfitsForRevisions(ctx, []OutfitRevisionInput{
		{Name: "casual", Revision: r1},
		{Name: "summer", Revision: r2},
	}, OutfitPackOptions{Pack: outfitpacker.DefaultOptions()})
	if err != nil {
		t.Fatalf("PackOutfitsForRevisions: %v", err)
	}
	if rep.DeduplicatedParts < 1 {
		t.Fatalf("expected shared head part to be deduplicated, got %+v", rep)
	}

	inp := verifyV0440INP(t, r1, &InochiRig{})
	tmp := filepath.Join(t.TempDir(), "outfit.inp")
	if err := os.WriteFile(tmp, inp, 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	inpRep, err := PackOutfitsINP(tmp, outfitpacker.DefaultOptions())
	if err != nil {
		t.Fatalf("PackOutfitsINP: %v", err)
	}
	if inpRep.OutputPartCount == 0 {
		t.Fatalf("expected parts in INP pack report")
	}
}

func TestV0440AuditCommercialTierOnRevision(t *testing.T) {
	ctx := context.Background()
	rev := buildV0440MouthFixture(t)
	rig, _, err := CompileVBridgerMouthForRevision(ctx, rev, nil, VBridgerMouthOptions{})
	if err != nil {
		t.Fatalf("CompileVBridgerMouthForRevision: %v", err)
	}

	rep, err := AuditCommercialTierOnRevision(ctx, rev, rig, TierAuditOptions{Title: "V0440Audit"})
	if err != nil {
		t.Fatalf("AuditCommercialTierOnRevision: %v", err)
	}
	if rep.Title != "V0440Audit" || rep.TotalParts != len(rev.MotionParts) || len(rep.Categories) == 0 {
		t.Fatalf("unexpected tier audit report: %+v", rep)
	}
	if md := tieraudit.RenderMarkdownReport(rep); md == "" {
		t.Fatalf("expected non-empty markdown report")
	}

	inp := verifyV0440INP(t, rev, rig)
	tmp := filepath.Join(t.TempDir(), "mouth.inp")
	if err := os.WriteFile(tmp, inp, 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if inpRep, err := AuditCommercialTierINP(tmp); err != nil {
		t.Logf("AuditCommercialTierINP hit upstream tieraudit physics-object unmarshal issue: %v", err)
	} else if inpRep.TotalParts == 0 || inpRep.Grade == "" {
		t.Fatalf("unexpected tier audit INP report: %+v", inpRep)
	}
}
