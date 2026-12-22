package pilot

import (
	"bytes"
	"context"
	"math"
	"os"
	"path/filepath"
	"testing"

	"dezirobroso/internal/cornersynth"
	"dezirobroso/internal/inoverify"
	"dezirobroso/internal/outfitpacker"
	"dezirobroso/internal/rigmirror"
	"dezirobroso/internal/rigreview"
)

func buildV0445TestCharacterWithCloth(t *testing.T, clothHex string) Revision {
	t.Helper()
	rev := New().Revisions[0]
	rev.Width = 256
	rev.Height = 256
	rev.Brief.Title = "V0445Char"
	rev.Brief.Palette = map[string]string{
		"skin":   "#f7dcd0",
		"hair":   "#4455aa",
		"sclera": "#ffffff",
		"iris":   "#3366cc",
		"lash":   "#222233",
		"lip":    "#dd6677",
		"cavity": "#662233",
		"cloth":  clothHex,
	}
	shapes := map[string]Shape{
		"body":     {Path: "M 80 150 L 176 150 L 176 240 L 80 240 Z"},
		"face":     {Path: "M 88 70 L 168 70 L 168 156 L 88 156 Z"},
		"hair_f":   {Path: "M 80 48 L 176 48 L 176 120 L 80 120 Z"},
		"sclera_l": {Path: "M 96 100 L 122 100 L 122 118 L 96 118 Z"},
		"sclera_r": {Path: "M 134 100 L 160 100 L 160 118 L 134 118 Z"},
		"iris_l":   {Path: "M 103 102 L 115 102 L 115 116 L 103 116 Z"},
		"iris_r":   {Path: "M 141 102 L 153 102 L 153 116 L 141 116 Z"},
		"lash_l":   {Path: "M 94 96 L 124 96 L 124 104 L 94 104 Z"},
		"lash_r":   {Path: "M 132 96 L 162 96 L 162 104 L 132 104 Z"},
		"cavity":   {Path: "M 112 132 L 144 132 L 144 148 L 112 148 Z"},
		"lip_u":    {Path: "M 110 128 L 146 128 L 146 136 L 110 136 Z"},
		"lip_l":    {Path: "M 110 144 L 146 144 L 146 152 L 110 152 Z"},
	}
	layers := []Layer{
		{ID: "l-body", Name: "body", Marks: []Mark{fill("m-body", "body", "$cloth")}},
		{ID: "l-face", Name: "face", Marks: []Mark{fill("m-face", "face", "$skin")}},
		{ID: "l-sclera-l", Name: "sclera_L", Marks: []Mark{fill("m-sclera-l", "sclera_l", "$sclera")}},
		{ID: "l-sclera-r", Name: "sclera_R", Marks: []Mark{fill("m-sclera-r", "sclera_r", "$sclera")}},
		{ID: "l-iris-l", Name: "iris_base_L", Marks: []Mark{fill("m-iris-l", "iris_l", "$iris")}},
		{ID: "l-iris-r", Name: "iris_base_R", Marks: []Mark{fill("m-iris-r", "iris_r", "$iris")}},
		{ID: "l-lash-l", Name: "lash_upper_L", Marks: []Mark{fill("m-lash-l", "lash_l", "$lash")}},
		{ID: "l-lash-r", Name: "lash_upper_R", Marks: []Mark{fill("m-lash-r", "lash_r", "$lash")}},
		{ID: "l-cavity", Name: "mouth_cavity", Marks: []Mark{fill("m-cavity", "cavity", "$cavity")}},
		{ID: "l-lip-u", Name: "lip_upper", Marks: []Mark{fill("m-lip-u", "lip_u", "$lip")}},
		{ID: "l-lip-l", Name: "lip_lower", Marks: []Mark{fill("m-lip-l", "lip_l", "$lip")}},
		{ID: "l-hair-f", Name: "hair_front", Marks: []Mark{fill("m-hair-f", "hair_f", "$hair")}},
	}
	var err error
	rev, err = rev.RebuildDrawing(shapes, layers)
	if err != nil {
		t.Fatalf("RebuildDrawing: %v", err)
	}
	rev.MotionParts = []MotionPart{
		{ID: "77777777-7777-4777-8777-777777777001", Name: "body", ExportEnabled: true, Marks: []string{"m-body"}},
		{ID: "77777777-7777-4777-8777-777777777002", Name: "face", ExportEnabled: true, Marks: []string{"m-face"}},
		{ID: "77777777-7777-4777-8777-777777777003", Name: "sclera_L", ExportEnabled: true, Marks: []string{"m-sclera-l"}},
		{ID: "77777777-7777-4777-8777-777777777004", Name: "sclera_R", ExportEnabled: true, Marks: []string{"m-sclera-r"}},
		{ID: "77777777-7777-4777-8777-777777777005", Name: "iris_base_L", ExportEnabled: true, Marks: []string{"m-iris-l"}},
		{ID: "77777777-7777-4777-8777-777777777006", Name: "iris_base_R", ExportEnabled: true, Marks: []string{"m-iris-r"}},
		{ID: "77777777-7777-4777-8777-777777777007", Name: "lash_upper_L", ExportEnabled: true, Marks: []string{"m-lash-l"}},
		{ID: "77777777-7777-4777-8777-777777777008", Name: "lash_upper_R", ExportEnabled: true, Marks: []string{"m-lash-r"}},
		{ID: "77777777-7777-4777-8777-777777777009", Name: "mouth_cavity", ExportEnabled: true, Marks: []string{"m-cavity"}},
		{ID: "77777777-7777-4777-8777-777777777010", Name: "lip_upper", ExportEnabled: true, Marks: []string{"m-lip-u"}},
		{ID: "77777777-7777-4777-8777-777777777011", Name: "lip_lower", ExportEnabled: true, Marks: []string{"m-lip-l"}},
		{ID: "77777777-7777-4777-8777-777777777012", Name: "hair_front", ExportEnabled: true, Marks: []string{"m-hair-f"}},
	}
	return rev
}

func buildV0445TestCharacter(t *testing.T) Revision {
	t.Helper()
	return buildV0445TestCharacterWithCloth(t, "#6688aa")
}

func makeUnitGrid() InochiGrid {
	return InochiGrid{
		Topology: &InochiTopology{
			XY: []float64{
				0, 0,
				1, 0,
				0, 1,
				1, 1,
			},
			UV: []float64{
				0, 0,
				1, 0,
				0, 1,
				1, 1,
			},
			Indices: []int{
				0, 2, 1,
				1, 2, 3,
			},
		},
	}
}

func exportAndVerifyV0445INP(t *testing.T, rev Revision, rig *InochiRig) []byte {
	t.Helper()
	var buf bytes.Buffer
	if _, err := WriteInochiWithOptions(context.Background(), &buf, rev, *rig, InochiWriteOptions{
		Scale:     1,
		StageZoom: 1,
		Profile:   ProfileStockInochi08,
	}); err != nil {
		t.Fatalf("WriteInochiWithOptions(stock): %v", err)
	}
	data := buf.Bytes()
	rep, err := inoverify.VerifyINPBytes(data)
	if err != nil {
		t.Fatalf("VerifyINPBytes: %v", err)
	}
	if ok, _ := rep["ok"].(bool); !ok {
		t.Fatalf("VerifyINPBytes failed: %+v", rep)
	}
	return data
}

func TestV0445_SynthesizeRigCorners(t *testing.T) {
	rev := buildV0445TestCharacter(t)
	faceID := "77777777-7777-4777-8777-777777777002"
	def0 := float32(0)

	// X-major 3x3 grid (Y varies fastest): corners at indices 0, 2, 6, 8 are zeroed.
	offsets := make([][][]float32, 9)
	for i := range offsets {
		offsets[i] = [][]float32{{0, 0}, {0, 0}, {0, 0}, {0, 0}}
	}
	// Axis keyframes: x=-1 (idx 1), x=+1 (idx 7), y=-1 (idx 3), y=+1 (idx 5).
	offsets[1] = [][]float32{{-6, 0}, {-6, 0}, {-6, 0}, {-6, 0}}
	offsets[7] = [][]float32{{6, 0}, {6, 0}, {6, 0}, {6, 0}}
	offsets[3] = [][]float32{{0, -4}, {0, -4}, {0, -4}, {0, -4}}
	offsets[5] = [][]float32{{0, 4}, {0, 4}, {0, 4}, {0, 4}}

	rig := &InochiRig{
		Meshes: map[string]InochiGrid{
			faceID: makeUnitGrid(),
		},
		Parameters: []InochiParameter{
			{
				ID:       "head_yaw_pitch",
				Name:     "Head::YawPitch",
				Keys:     []float32{-1, 0, 1},
				KeysY:    []float32{-1, 0, 1},
				Default:  &def0,
				DefaultY: &def0,
				Deformations: []InochiDeformation{
					{PartID: faceID, Offsets: offsets},
				},
				Channels: []InochiChannel{
					{
						PartID:   faceID,
						Property: "translate_x",
						Values:   []float32{0, -10, 0, 0, 0, 0, 0, 10, 0},
					},
				},
			},
		},
	}

	out, rep, err := SynthesizeRigCorners(context.Background(), rev, rig, CornerSynthRigOptions{
		Synth: cornersynth.DefaultOptions(),
	})
	if err != nil {
		t.Fatalf("SynthesizeRigCorners: %v", err)
	}
	if rep.ParamsProcessed != 1 {
		t.Fatalf("expected 1 param processed, got %d", rep.ParamsProcessed)
	}
	if rep.CornersSynthesized < 8 {
		t.Fatalf("expected >= 8 corners synthesized (4 deform + 4 channel), got %d", rep.CornersSynthesized)
	}
	// Verify input rig was NOT mutated.
	if rig.Parameters[0].Deformations[0].Offsets[0][0][0] != 0 || rig.Parameters[0].Channels[0].Values[0] != 0 {
		t.Fatalf("input rig was mutated")
	}
	// Verify diagonal corner (idx 0 = x:-1, y:-1) was populated.
	cornerOff := out.Parameters[0].Deformations[0].Offsets[0][0]
	if cornerOff[0] >= 0 || cornerOff[1] >= 0 {
		t.Fatalf("expected negative X/Y at (-1,-1) corner, got %+v", cornerOff)
	}
	if out.Parameters[0].Channels[0].Values[0] >= 0 {
		t.Fatalf("expected negative channel value at (-1,-1) corner, got %v", out.Parameters[0].Channels[0].Values[0])
	}

	inp := exportAndVerifyV0445INP(t, rev, out)
	if _, err := rigreview.AuditReader(bytes.NewReader(inp)); err != nil {
		t.Fatalf("rigreview.AuditReader: %v", err)
	}
	if _, err := rigreview.AuditComboStressReader(bytes.NewReader(inp), rigreview.ComboStressOptions{}); err != nil {
		t.Fatalf("rigreview.AuditComboStressReader: %v", err)
	}
}

func TestV0445_MirrorRigSymmetry(t *testing.T) {
	rev := buildV0445TestCharacter(t)
	eyeL := "77777777-7777-4777-8777-777777777005"
	eyeR := "77777777-7777-4777-8777-777777777006"
	def0 := float32(0)

	rig := &InochiRig{
		Pivots: map[string][]float32{
			eyeL: {109, 109},
		},
		Meshes: map[string]InochiGrid{
			eyeL: makeUnitGrid(),
			eyeR: makeUnitGrid(),
		},
		Parameters: []InochiParameter{
			{
				ID:      "eye_sway",
				Name:    "Eye::Sway",
				Keys:    []float32{-1, 0, 1},
				Default: &def0,
				Deformations: []InochiDeformation{
					{
						PartID: eyeL,
						Offsets: [][][]float32{
							{{-4, 1}, {-4, 1}, {-4, 1}, {-4, 1}},
							{{0, 0}, {0, 0}, {0, 0}, {0, 0}},
							{{4, -1}, {4, -1}, {4, -1}, {4, -1}},
						},
					},
				},
				Channels: []InochiChannel{
					{PartID: eyeL, Property: "translate_x", Values: []float32{-5, 0, 5}},
				},
			},
			{
				ID:      "iris_jelly_l",
				Name:    "IrisJellyL",
				Keys:    []float32{-1, 0, 1},
				Default: &def0,
				Channels: []InochiChannel{
					{PartID: eyeL, Property: "translate_x", Values: []float32{-2, 0, 2}},
				},
			},
		},
		Pendulums: []InochiPendulum{
			{
				ID:        "pend_iris_l",
				Name:      "PendIrisL",
				Parent:    "root",
				Parameter: "iris_jelly_l",
				Anchor:    []float32{109, 109},
				Length:    12,
				Damping:   0.3,
				Gain:      1.0,
				Model:     "SpringPendulum",
				Frequency: 3.0,
			},
		},
	}

	out, rep, err := MirrorRigSymmetry(context.Background(), rev, rig, RigMirrorOptions{
		Direction:       rigmirror.DirLeftToRight,
		DetuneRatio:     0.12,
		MirrorDeforms:   true,
		MirrorChannels:  true,
		MirrorPendulums: true,
	})
	if err != nil {
		t.Fatalf("MirrorRigSymmetry: %v", err)
	}
	if len(rep.Pairs) == 0 {
		t.Fatalf("expected symmetric pairs, got 0")
	}
	if rep.TopologiesMirrored == 0 || rep.DeformsMirrored == 0 || rep.ChannelsMirrored == 0 || rep.PendulumsMirrored == 0 {
		t.Fatalf("expected all mirror counters > 0, got %+v", rep)
	}
	// Check mirrored pivot around canvas width 256.
	if pv := out.Pivots[eyeR]; len(pv) != 2 || math.Abs(float64(pv[0]-147)) > 0.5 {
		t.Fatalf("unexpected mirrored pivot for eyeR: %+v", pv)
	}
	// Check detuned pendulum frequency.
	if len(out.Pendulums) < 2 {
		t.Fatalf("expected >= 2 pendulums after mirror, got %d", len(out.Pendulums))
	}
	if math.Abs(out.Pendulums[1].Frequency-3.0) < 0.01 {
		t.Fatalf("expected detuned pendulum frequency != 3.0, got %v", out.Pendulums[1].Frequency)
	}
	// Verify input rig was not mutated.
	if len(rig.Pendulums) != 1 {
		t.Fatalf("input rig pendulums mutated")
	}

	exportAndVerifyV0445INP(t, rev, out)
}

func TestV0445_InpaintPartOnRevision(t *testing.T) {
	rev := buildV0445TestCharacter(t)
	res, err := InpaintPartOnRevision(context.Background(), rev, PartInpaintRigOptions{
		PartID:         "77777777-7777-4777-8777-777777777002", // face
		OccluderPartID: "77777777-7777-4777-8777-777777777012", // hair_front
	})
	if err != nil {
		t.Fatalf("InpaintPartOnRevision: %v", err)
	}
	if res == nil || res.Filled == nil || res.FilledPixels == 0 {
		t.Fatalf("expected non-empty inpaint result with FilledPixels > 0, got %+v", res)
	}
}

func TestV0445_AutoRigTiered(t *testing.T) {
	rev := buildV0445TestCharacter(t)

	for _, tier := range []string{"standard", "s", "s_plus"} {
		t.Run(tier, func(t *testing.T) {
			rig, rep, err := AutoRigTiered(context.Background(), rev, TieredAutoRigOptions{
				Tier: tier,
			})
			if err != nil {
				t.Fatalf("AutoRigTiered(%s): %v", tier, err)
			}
			if rep.Tier != tier {
				t.Fatalf("expected tier %q, got %q", tier, rep.Tier)
			}
			if len(rep.StepsRun) == 0 || rep.StepsRun[0] != "autorig" {
				t.Fatalf("expected StepsRun to start with autorig, got %+v", rep.StepsRun)
			}
			inp := exportAndVerifyV0445INP(t, rev, rig)
			if _, err := rigreview.AuditReader(bytes.NewReader(inp)); err != nil {
				t.Fatalf("rigreview.AuditReader(%s): %v", tier, err)
			}
			if _, err := rigreview.AuditComboStressReader(bytes.NewReader(inp), rigreview.ComboStressOptions{}); err != nil {
				t.Fatalf("rigreview.AuditComboStressReader(%s): %v", tier, err)
			}
		})
	}
}

func TestV0445_MergeAndCompactINPFiles(t *testing.T) {
	rev := buildV0445TestCharacter(t)
	rig, _, err := AutoRigTiered(context.Background(), rev, TieredAutoRigOptions{Tier: "standard"})
	if err != nil {
		t.Fatalf("AutoRigTiered: %v", err)
	}
	inpA := exportAndVerifyV0445INP(t, rev, rig)

	// Second outfit with modified palette so at least one part texture differs.
	revB := buildV0445TestCharacterWithCloth(t, "#cc4466")
	inpB := exportAndVerifyV0445INP(t, revB, rig)

	tmpDir := t.TempDir()
	mergedPath := filepath.Join(tmpDir, "merged.inp")
	packRep, err := MergeOutfitsINPFiles([]outfitpacker.NamedINP{
		{Name: "Casual", Data: inpA},
		{Name: "Party", Data: inpB},
	}, mergedPath, outfitpacker.DefaultOptions())
	if err != nil {
		t.Fatalf("MergeOutfitsINPFiles: %v", err)
	}
	if packRep.OutfitCount != 2 || packRep.DeduplicatedParts == 0 {
		t.Fatalf("expected 2 outfits with deduplicated parts, got %+v", packRep)
	}
	mergedBytes, err := os.ReadFile(mergedPath)
	if err != nil {
		t.Fatalf("read merged.inp: %v", err)
	}
	if vRep, err := inoverify.VerifyINPBytes(mergedBytes); err != nil {
		t.Fatalf("VerifyINPBytes(merged): %v", err)
	} else if ok, _ := vRep["ok"].(bool); !ok {
		t.Fatalf("VerifyINPBytes(merged) failed: %+v", vRep)
	}

	compactedPath := filepath.Join(tmpDir, "compacted.inp")
	atlasRep, err := CompactINPAtlasesFile(mergedPath, compactedPath, outfitpacker.AtlasOptions{
		MaxAtlasSize: 1024,
		PaddingPx:    2,
	})
	if err != nil {
		t.Fatalf("CompactINPAtlasesFile: %v", err)
	}
	if atlasRep.InputTextures == 0 || atlasRep.OutputTextures == 0 {
		t.Fatalf("unexpected atlas report: %+v", atlasRep)
	}
	compactedBytes, err := os.ReadFile(compactedPath)
	if err != nil {
		t.Fatalf("read compacted.inp: %v", err)
	}
	if vRep, err := inoverify.VerifyINPBytes(compactedBytes); err != nil {
		t.Fatalf("VerifyINPBytes(compacted): %v", err)
	} else if ok, _ := vRep["ok"].(bool); !ok {
		t.Fatalf("VerifyINPBytes(compacted) failed: %+v", vRep)
	}
	if _, err := rigreview.AuditSplitParityReaders(bytes.NewReader(mergedBytes), bytes.NewReader(compactedBytes), rigreview.SplitParityOptions{}); err != nil {
		t.Fatalf("rigreview.AuditSplitParityReaders: %v", err)
	}
}

func TestV0445_V0440DeepenedDeforms(t *testing.T) {
	ctx := context.Background()

	// 1. Hand rig with rest meshes -> expects finger skin weights & curl deforms.
	handRev := buildV0440HandFixture(t)
	handBase := &InochiRig{
		Meshes: map[string]InochiGrid{
			"66666666-6666-4666-8666-666666666006": makeUnitGrid(), // index_prox_R
			"66666666-6666-4666-8666-666666666007": makeUnitGrid(), // index_dist_R
		},
	}
	handOut, _, err := BuildHandRigForRevision(ctx, handRev, handBase, HandRigOptions{Side: "right"})
	if err != nil {
		t.Fatalf("BuildHandRigForRevision: %v", err)
	}
	if handOut.Skeleton == nil || len(handOut.Skeleton.Skin) == 0 {
		t.Fatalf("expected finger skin weights attached onto outRig.Skeleton.Skin")
	}
	foundCurlDeform := false
	for _, p := range handOut.Parameters {
		if len(p.Deformations) > 0 {
			foundCurlDeform = true
			break
		}
	}
	if !foundCurlDeform {
		t.Fatalf("expected curved finger curl deformations on hand rig")
	}
	exportAndVerifyV0445INP(t, handRev, handOut)

	// 2. VBridger mouth with rest meshes -> expects curved 2D lip-arc deforms.
	mouthRev := buildV0440MouthFixture(t)
	mouthBase := &InochiRig{
		Meshes: map[string]InochiGrid{
			mouthRev.MotionParts[0].ID: makeUnitGrid(),
		},
	}
	mouthOut, _, err := CompileVBridgerMouthForRevision(ctx, mouthRev, mouthBase, VBridgerMouthOptions{})
	if err != nil {
		t.Fatalf("CompileVBridgerMouthForRevision: %v", err)
	}
	foundMouthDeform := false
	for _, p := range mouthOut.Parameters {
		if len(p.KeysY) > 0 && len(p.Deformations) > 0 {
			foundMouthDeform = true
			break
		}
	}
	if !foundMouthDeform {
		t.Fatalf("expected curved lip-arc deformations on 2D mouth grid parameter")
	}
	exportAndVerifyV0445INP(t, mouthRev, mouthOut)

	// 3. Jelly-eye with rest meshes -> expects curved wave-lash deforms.
	eyeRev := buildV0445TestCharacter(t)
	eyeBase := &InochiRig{
		Meshes: map[string]InochiGrid{
			"77777777-7777-4777-8777-777777777007": makeUnitGrid(), // lash_upper_L
			"77777777-7777-4777-8777-777777777008": makeUnitGrid(), // lash_upper_R
		},
	}
	eyeOut, _, err := CompileJellyEyeForRevision(ctx, eyeRev, eyeBase, JellyEyeOptions{})
	if err != nil {
		t.Fatalf("CompileJellyEyeForRevision: %v", err)
	}
	foundWaveDeform := false
	for _, p := range eyeOut.Parameters {
		if len(p.Deformations) > 0 {
			foundWaveDeform = true
			break
		}
	}
	if !foundWaveDeform {
		t.Fatalf("expected curved wave-lash deformations on jelly-eye blink parameter")
	}
	exportAndVerifyV0445INP(t, eyeRev, eyeOut)
}
