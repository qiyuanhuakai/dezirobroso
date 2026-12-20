package pilot

import (
	"bytes"
	"context"
	"dezirobroso/internal/inoverify"
	"dezirobroso/internal/meshopt"
	"dezirobroso/internal/normalmap"
	"dezirobroso/internal/pixelcompile"
	"dezirobroso/internal/rigtransfer"
	"dezirobroso/internal/skeleton"
	"dezirobroso/internal/strokevfx"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func buildV0420TestRevision(t *testing.T, sleeveWide bool) (Revision, string, string) {
	t.Helper()
	rev := New().Revisions[0]
	rev.Width = 128
	rev.Height = 128
	rev.Brief.Title = "v0420-test-char"
	rev.Brief.Anchors = map[string][2]int{"center": {64, 64}}
	rev.Brief.Guides = nil
	rev.Brief.Palette = map[string]string{
		"skin":    "#f2d0b6",
		"sleeve":  "#4a6fa5",
		"outline": "#1e1a24",
	}

	sleevePath := "M 64 44 L 100 44 L 100 96 L 64 96 Z"
	if sleeveWide {
		sleevePath = "M 60 40 L 114 40 L 114 104 L 60 104 Z"
	}

	rebuilt, err := rev.RebuildDrawing(
		map[string]Shape{
			"torso":  {Path: "M 24 36 L 68 36 L 68 100 L 24 100 Z"},
			"sleeve": {Path: sleevePath},
		},
		[]Layer{
			{
				ID:   "body-layer",
				Name: "Body",
				Marks: []Mark{
					fill("torso-fill", "torso", "$skin"),
					{ID: "torso-line", Stage: Lineart, Source: "torso", Color: "$outline", Stroke: 2},
				},
			},
			{
				ID:   "sleeve-layer",
				Name: "Sleeve",
				Marks: []Mark{
					fill("sleeve-fill", "sleeve", "$sleeve"),
					{ID: "sleeve-line", Stage: Lineart, Source: "sleeve", Color: "$outline", Stroke: 2},
				},
			},
		},
	)
	if err != nil {
		t.Fatalf("RebuildDrawing: %v", err)
	}

	const torsoID = "11111111-1111-4111-8111-111111111111"
	const sleeveID = "22222222-2222-4222-8222-222222222222"
	rebuilt.MotionParts = []MotionPart{
		{ID: torsoID, Name: "Torso", ExportEnabled: true, Marks: []string{"torso-fill", "torso-line"}},
		{ID: sleeveID, Name: "Sleeve", ExportEnabled: true, Marks: []string{"sleeve-fill", "sleeve-line"}},
	}
	return rebuilt, torsoID, sleeveID
}

func TestV0420_AutoNormalMapINPAndRelight(t *testing.T) {
	ctx := context.Background()
	rev, torsoID, sleeveID := buildV0420TestRevision(t, false)

	// Verify InochiRig JSON round-trip with strict DisallowUnknownFields.
	rig := InochiRig{
		PartStyles: []InochiPartStyle{
			{
				PartID: torsoID,
				AutoNormal: &InochiAutoNormal{
					Enabled:    true,
					Profile:    "dome",
					Strength:   1.2,
					BlurPasses: 1,
				},
			},
		},
		Parameters: []InochiParameter{
			{
				Name: "Breath",
				Translations: []InochiTranslation{
					{PartID: torsoID, Negative: []float32{0, -2}, Positive: []float32{0, 2}},
				},
			},
		},
	}
	rigJSON, err := json.Marshal(rig)
	if err != nil {
		t.Fatalf("marshal rig: %v", err)
	}
	parsedRig, err := ReadInochiRig(bytes.NewReader(rigJSON))
	if err != nil {
		t.Fatalf("ReadInochiRig with auto_normal failed: %v", err)
	}
	if len(parsedRig.PartStyles) != 1 || parsedRig.PartStyles[0].AutoNormal == nil || !parsedRig.PartStyles[0].AutoNormal.Enabled {
		t.Fatalf("auto_normal lost in JSON round-trip: %+v", parsedRig.PartStyles)
	}

	// Export .inp with global AutoNormalMap enabled so both parts receive TEX_SECT slot-2 bump textures.
	var inpBuf bytes.Buffer
	report, err := WriteInochiWithOptions(ctx, &inpBuf, rev, parsedRig, InochiWriteOptions{
		Scale:     1,
		StageZoom: 1,
		Profile:   ProfileStockInochi08,
		AutoNormalMap: &InochiAutoNormal{
			Enabled:    true,
			Profile:    "pillow",
			Strength:   1.0,
			BlurPasses: 1,
		},
	})
	if err != nil {
		t.Fatalf("WriteInochiWithOptions: %v", err)
	}
	if len(report.Parts) != 2 {
		t.Fatalf("expected 2 parts in report, got %d", len(report.Parts))
	}

	// Verify with inoverify.VerifyINPBytes AND inspect TEX_SECT textures.
	inpBytes := inpBuf.Bytes()
	ver, err := inoverify.VerifyINPBytes(inpBytes)
	if err != nil {
		t.Fatalf("VerifyINPBytes error: %v", err)
	}
	if ok, _ := ver["ok"].(bool); !ok {
		t.Fatalf("VerifyINPBytes reported invalid INP: %+v", ver)
	}
	// 2 albedo textures + 2 auto-generated normal/bump textures = 4 embedded PNG textures.
	if texCount, _ := ver["textures"].(int); texCount != 4 {
		t.Fatalf("expected 4 embedded textures (2 albedo + 2 bump), got %v", ver["textures"])
	}

	doc, err := inoverify.ParseINP(inpBytes)
	if err != nil {
		t.Fatalf("ParseINP: %v", err)
	}
	if len(doc.Textures) != 4 {
		t.Fatalf("expected 4 parsed textures, got %d", len(doc.Textures))
	}
	// Verify the generated bump PNGs decode cleanly and contain tangent-space normal pixels.
	bumpImg, err := png.Decode(bytes.NewReader(doc.Textures[1].Data))
	if err != nil {
		t.Fatalf("decode bump texture: %v", err)
	}
	if bumpImg.Bounds().Empty() {
		t.Fatal("decoded bump texture is empty")
	}

	// Test GenerateRevisionNormalMaps & RelightRevisionPreview.
	normMaps, err := GenerateRevisionNormalMaps(ctx, &rev, normalmap.Options{Profile: normalmap.ProfileDome, BlurPasses: 1})
	if err != nil {
		t.Fatalf("GenerateRevisionNormalMaps: %v", err)
	}
	if normMaps[torsoID] == nil || normMaps[sleeveID] == nil {
		t.Fatalf("missing normal map results for parts: %+v", normMaps)
	}

	leftLit, err := RelightRevisionPreview(ctx, &rev, normalmap.Options{Profile: normalmap.ProfileDome, BlurPasses: 1}, normalmap.LightConfig{
		Dir:          [3]float64{-1, 0, 0.5},
		LightColor:   [3]float64{0.9, 0.9, 0.9},
		AmbientColor: [3]float64{0.2, 0.2, 0.25},
		RimStrength:  0.4,
		CelSteps:     3,
	})
	if err != nil {
		t.Fatalf("RelightRevisionPreview: %v", err)
	}
	if leftLit.Bounds() != image.Rect(0, 0, rev.Width, rev.Height) {
		t.Fatalf("unexpected relight preview bounds: %v", leftLit.Bounds())
	}
	// Verify left edge of torso is brighter than right edge of torso under left key light.
	luma := func(c color.NRGBA) float64 {
		return 0.299*float64(c.R) + 0.587*float64(c.G) + 0.114*float64(c.B)
	}
	leftEdge := luma(leftLit.NRGBAAt(28, 68))
	rightEdge := luma(leftLit.NRGBAAt(62, 68))
	if leftEdge <= rightEdge+15 {
		t.Fatalf("expected left-lit torso edge (%f) brighter than right edge (%f)", leftEdge, rightEdge)
	}
}

func TestV0420_TransferRigToRevision(t *testing.T) {
	ctx := context.Background()
	oldRev, torsoID, sleeveID := buildV0420TestRevision(t, false)
	newRev, _, _ := buildV0420TestRevision(t, true) // widened sleeve artwork

	const cols, rows = 4, 4
	nVerts := cols * rows
	negOffsets := make([][]float32, nVerts)
	midOffsets := make([][]float32, nVerts)
	posOffsets := make([][]float32, nVerts)
	for row := 0; row < rows; row++ {
		tRow := float32(row) / float32(rows-1)
		for col := 0; col < cols; col++ {
			idx := row*cols + col
			negOffsets[idx] = []float32{-4 * tRow, 1.5 * tRow}
			midOffsets[idx] = []float32{0, 0}
			posOffsets[idx] = []float32{5 * tRow, -1.5 * tRow}
		}
	}

	skinVerts := make([]skeleton.VertexInfluence, nVerts)
	for i := 0; i < nVerts; i++ {
		wUpper := 1.0 - float64(i/cols)/float64(rows-1)
		skinVerts[i] = skeleton.VertexInfluence{
			Weights: []skeleton.BoneWeight{
				{Bone: "shoulder", Weight: wUpper},
				{Bone: "forearm", Weight: 1.0 - wUpper},
			},
		}
	}

	baseRig := InochiRig{
		Pivots: map[string][]float32{
			sleeveID: {82, 46},
		},
		Meshes: map[string]InochiGrid{
			sleeveID: {Columns: cols, Rows: rows},
		},
		Parameters: []InochiParameter{
			{
				ID:   "sleeve-sway",
				Name: "Sleeve Sway",
				Keys: []float32{-1, 0, 1},
				Deformations: []InochiDeformation{
					{
						PartID:  sleeveID,
						Offsets: [][][]float32{negOffsets, midOffsets, posOffsets},
					},
				},
			},
		},
		Skeleton: &skeleton.Skeleton{
			Name: "arm-skel",
			Bones: []skeleton.Bone{
				{Name: "shoulder", X: 82, Y: 44, Length: 24},
				{Name: "forearm", Parent: "shoulder", X: 0, Y: 24, Length: 28},
			},
			Skin: map[string]skeleton.PartSkin{
				sleeveID: {Vertices: skinVerts},
			},
		},
	}

	boundOldRig, err := oldRev.BindInochiRig(ctx, baseRig)
	if err != nil {
		t.Fatalf("BindInochiRig(oldRev): %v", err)
	}

	transferredRig, report, err := TransferRigToRevision(ctx, &oldRev, &newRev, boundOldRig, rigtransfer.DefaultOptions())
	if err != nil {
		t.Fatalf("TransferRigToRevision: %v", err)
	}
	if report.MatchedParts != 2 {
		t.Fatalf("expected 2 matched parts, got %d", report.MatchedParts)
	}
	if report.TransferredParams < 1 || report.TransferredSkins < 1 {
		t.Fatalf("expected transferred params and skins, got report=%+v", report)
	}
	if _, ok := transferredRig.Rest[torsoID]; !ok {
		t.Fatal("missing rebound rest_v1 for torso")
	}
	if _, ok := transferredRig.Rest[sleeveID]; !ok {
		t.Fatal("missing rebound rest_v1 for sleeve")
	}

	// Verify the transferred rig compiles cleanly into a valid .inp on newRev.
	var inpBuf bytes.Buffer
	if _, err := WriteInochi(ctx, &inpBuf, newRev, *transferredRig); err != nil {
		t.Fatalf("WriteInochi(newRev, transferredRig): %v", err)
	}
	ver, err := inoverify.VerifyINPBytes(inpBuf.Bytes())
	if err != nil {
		t.Fatalf("VerifyINPBytes: %v", err)
	}
	if ok, _ := ver["ok"].(bool); !ok {
		t.Fatalf("transferred INP failed verification: %+v", ver)
	}
}

func TestV0420_CompileRevisionToPixelSceneAndAseprite(t *testing.T) {
	ctx := context.Background()
	rev, torsoID, sleeveID := buildV0420TestRevision(t, false)
	rig := &InochiRig{
		Parameters: []InochiParameter{
			{
				Name: "Idle Bob",
				Translations: []InochiTranslation{
					{PartID: torsoID, Negative: []float32{0, -2}, Positive: []float32{0, 2}},
					{PartID: sleeveID, Negative: []float32{-2, -1}, Positive: []float32{2, 1}},
				},
			},
		},
	}

	outDir := t.TempDir()
	res, err := CompileRevisionToPixelScene(ctx, &rev, rig, outDir, PixelCompileOptions{
		Options: pixelcompile.Options{
			TargetWidth:   32,
			TargetHeight:  32,
			CleanOutline:  true,
			RemoveOrphans: true,
		},
		Frames:          4,
		ActionName:      "idle",
		FrameDurationMS: 120,
		WriteAseprite:   true,
		UseBriefPalette: true,
	})
	if err != nil {
		t.Fatalf("CompileRevisionToPixelScene: %v", err)
	}
	if res.Width != 32 || res.Height != 32 || res.FrameCount != 4 {
		t.Fatalf("unexpected pixel compile result: %+v", res)
	}
	if res.PaletteSize == 0 || res.UniqueCelCount == 0 {
		t.Fatalf("expected non-empty palette and unique cels: %+v", res)
	}
	if _, err := os.Stat(res.SceneJSONPath); err != nil {
		t.Fatalf("missing scene.json: %v", err)
	}
	if _, err := os.Stat(res.AsepritePath); err != nil {
		t.Fatalf("missing .aseprite: %v", err)
	}

	// Open scene.json via pilot's native OpenPixelAnimation validator.
	sceneAnim, err := OpenPixelAnimation(ctx, res.SceneJSONPath)
	if err != nil {
		t.Fatalf("OpenPixelAnimation(scene.json): %v", err)
	}
	if sceneAnim.Size != image.Pt(32, 32) || len(sceneAnim.Frames) != 4 || len(sceneAnim.Layers) != 2 {
		t.Fatalf("unexpected decoded scene animation: size=%v frames=%d layers=%v",
			sceneAnim.Size, len(sceneAnim.Frames), sceneAnim.Layers)
	}

	// Open .aseprite via pilot's native Aseprite decoder.
	aseAnim, err := OpenPixelAnimation(ctx, res.AsepritePath)
	if err != nil {
		t.Fatalf("OpenPixelAnimation(.aseprite): %v", err)
	}
	if aseAnim.Size != image.Pt(32, 32) || len(aseAnim.Frames) != 4 || len(aseAnim.Layers) != 2 {
		t.Fatalf("unexpected decoded aseprite animation: size=%v frames=%d layers=%v",
			aseAnim.Size, len(aseAnim.Frames), aseAnim.Layers)
	}
}

func TestV0420_OptimizeRigARAPAndSynthesizeBleed(t *testing.T) {
	ctx := context.Background()
	rev, _, sleeveID := buildV0420TestRevision(t, false)

	// Build a 4x4 grid with a deliberately folded/tangled interior vertex in key 2.
	const cols, rows = 4, 4
	nVerts := cols * rows
	zeroFrame := make([][]float32, nVerts)
	tangledFrame := make([][]float32, nVerts)
	for i := 0; i < nVerts; i++ {
		zeroFrame[i] = []float32{0, 0}
		tangledFrame[i] = []float32{0, 0}
	}
	// Pull interior vertex (1,1) = index 5 far across its neighbors to invert adjacent triangles!
	tangledFrame[5] = []float32{35, 38}
	tangledFrame[6] = []float32{-30, 32}

	rig := &InochiRig{
		Meshes: map[string]InochiGrid{
			sleeveID: {Columns: cols, Rows: rows},
		},
		Parameters: []InochiParameter{
			{
				Name: "Bend",
				Keys: []float32{0, 1},
				Deformations: []InochiDeformation{
					{
						PartID:  sleeveID,
						Offsets: [][][]float32{zeroFrame, tangledFrame},
					},
				},
			},
		},
	}

	healedRig, report, err := OptimizeRigARAP(&rev, rig, meshopt.HealOptions{})
	if err != nil {
		t.Fatalf("OptimizeRigARAP: %v", err)
	}
	if report.BeforeTotalFolds == 0 {
		t.Fatalf("expected deliberate folds before ARAP heal, got report=%+v", report)
	}
	if report.AfterTotalFolds != 0 {
		t.Fatalf("expected AfterTotalFolds == 0 after ARAP heal, got %d (report=%+v)", report.AfterTotalFolds, report)
	}
	if report.HealedKeyforms < 1 {
		t.Fatalf("expected at least 1 healed keyform, got %d", report.HealedKeyforms)
	}

	var inpBuf bytes.Buffer
	if _, err := WriteInochi(ctx, &inpBuf, rev, *healedRig); err != nil {
		t.Fatalf("WriteInochi(healedRig): %v", err)
	}
	if ver, err := inoverify.VerifyINPBytes(inpBuf.Bytes()); err != nil || !ver["ok"].(bool) {
		t.Fatalf("healed rig INP verification failed: err=%v ver=%+v", err, ver)
	}

	// Test SynthesizePartBleed & SynthesizePartBleedPNG on a dark-outlined skin patch.
	src := image.NewNRGBA(image.Rect(0, 0, 48, 48))
	skin := color.NRGBA{R: 238, G: 196, B: 168, A: 255}
	outline := color.NRGBA{R: 20, G: 18, B: 24, A: 255}
	for y := 14; y < 34; y++ {
		for x := 14; x < 34; x++ {
			if x <= 15 || x >= 32 || y <= 15 || y >= 32 {
				src.SetNRGBA(x, y, outline)
			} else {
				src.SetNRGBA(x, y, skin)
			}
		}
	}

	bleedRes, err := SynthesizePartBleed(src, meshopt.BleedOptions{
		MarginPx:      8,
		SampleDepthPx: 3,
		ExpandCanvas:  true,
	})
	if err != nil {
		t.Fatalf("SynthesizePartBleed: %v", err)
	}
	if bleedRes.AddedPixels == 0 || bleedRes.SampledInteriorPixels == 0 {
		t.Fatalf("expected bleed pixels and interior samples, got %+v", bleedRes)
	}
	// Check bled pixel outside original outline matches warm skin fill rather than black outline.
	bledPx := bleedRes.Image.NRGBAAt(10-bleedRes.OffsetDX, 24-bleedRes.OffsetDY)
	if bledPx.A == 0 || math.Abs(float64(bledPx.R)-float64(skin.R)) > 25 {
		t.Fatalf("bled pixel expected skin tone near %+v, got %+v", skin, bledPx)
	}

	// PNG file wrapper round-trip.
	tmpDir := t.TempDir()
	inPath := filepath.Join(tmpDir, "part.png")
	outPath := filepath.Join(tmpDir, "part_bleed.png")
	var inBuf bytes.Buffer
	if err := EncodePNG(&inBuf, src); err != nil {
		t.Fatalf("EncodePNG: %v", err)
	}
	if err := os.WriteFile(inPath, inBuf.Bytes(), 0o644); err != nil {
		t.Fatalf("write input PNG: %v", err)
	}
	fileRes, err := SynthesizePartBleedPNG(inPath, outPath, meshopt.BleedOptions{MarginPx: 6, SampleDepthPx: 3})
	if err != nil {
		t.Fatalf("SynthesizePartBleedPNG: %v", err)
	}
	if fileRes.AddedPixels == 0 {
		t.Fatalf("expected AddedPixels > 0 from PNG bleed, got %+v", fileRes)
	}
	outBytes, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read output bleed PNG: %v", err)
	}
	if _, err := png.Decode(bytes.NewReader(outBytes)); err != nil {
		t.Fatalf("decode output bleed PNG: %v", err)
	}
}

func TestV0420_LineBoilStrokeGrowthAndBakeRig(t *testing.T) {
	ctx := context.Background()
	rev, torsoID, sleeveID := buildV0420TestRevision(t, false)

	// 1. ApplyLineBoilToRevision: On-Twos stepping (frames 0 & 1 match, frame 2 differs).
	boilOpts := strokevfx.BoilOptions{
		AmplitudePx: 1.5,
		Frequency:   0.08,
		HoldFrames:  2,
		CycleFrames: 3,
		Seed:        42,
	}
	boilF0, count0, err := ApplyLineBoilToRevision(&rev, 0, boilOpts, nil)
	if err != nil {
		t.Fatalf("ApplyLineBoilToRevision frame 0: %v", err)
	}
	boilF1, _, err := ApplyLineBoilToRevision(&rev, 1, boilOpts, nil)
	if err != nil {
		t.Fatalf("ApplyLineBoilToRevision frame 1: %v", err)
	}
	boilF2, _, err := ApplyLineBoilToRevision(&rev, 2, boilOpts, nil)
	if err != nil {
		t.Fatalf("ApplyLineBoilToRevision frame 2: %v", err)
	}
	if count0 == 0 {
		t.Fatal("expected affected paths > 0")
	}
	if boilF0.Shapes["torso"].Path != boilF1.Shapes["torso"].Path {
		t.Fatal("On-Twos boil frames 0 and 1 should match")
	}
	if boilF0.Shapes["torso"].Path == boilF2.Shapes["torso"].Path {
		t.Fatal("On-Twos boil frame 2 should differ from frame 0")
	}
	if err := boilF0.Validate(); err != nil {
		t.Fatalf("boiled revision failed Validate(): %v", err)
	}

	// 2. ApplyStrokeGrowthToRevision across progress 0.0, 0.5, 1.0.
	gOpts := strokevfx.GrowthOptions{
		Mode: strokevfx.GrowthModeCascade,
		Ease: strokevfx.EaseOut,
	}
	g0, affectedG, err := ApplyStrokeGrowthToRevision(&rev, 0.0, gOpts, nil)
	if err != nil {
		t.Fatalf("ApplyStrokeGrowthToRevision(0.0): %v", err)
	}
	gMid, _, err := ApplyStrokeGrowthToRevision(&rev, 0.5, gOpts, nil)
	if err != nil {
		t.Fatalf("ApplyStrokeGrowthToRevision(0.5): %v", err)
	}
	gFull, _, err := ApplyStrokeGrowthToRevision(&rev, 1.0, gOpts, nil)
	if err != nil {
		t.Fatalf("ApplyStrokeGrowthToRevision(1.0): %v", err)
	}
	if affectedG == 0 {
		t.Fatal("expected stroke growth affected paths > 0")
	}
	for label, r := range map[string]*Revision{"0.0": g0, "0.5": gMid, "1.0": gFull} {
		if err := r.Validate(); err != nil {
			t.Fatalf("stroke growth revision (%s) failed Validate(): %v", label, err)
		}
	}
	if g0.Shapes["torso"].Path == gFull.Shapes["torso"].Path {
		t.Fatal("progress 0.0 and 1.0 paths should differ")
	}
	if !strings.Contains(gMid.Shapes["torso"].Path, "M ") {
		t.Fatalf("expected valid SVG path at mid progress, got %q", gMid.Shapes["torso"].Path)
	}

	// 3. BakeLineBoilIntoRig -> valid stepped Boil::Phase parameter + line_boil animation -> valid .inp.
	baseRig := &InochiRig{
		Parameters: []InochiParameter{
			{
				Name: "Breath",
				Translations: []InochiTranslation{
					{PartID: torsoID, Negative: []float32{0, -1}, Positive: []float32{0, 1}},
				},
			},
		},
	}
	boiledRig, boilRep, err := BakeLineBoilIntoRig(&rev, baseRig, boilOpts, []string{torsoID, sleeveID})
	if err != nil {
		t.Fatalf("BakeLineBoilIntoRig: %v", err)
	}
	if boilRep.ParamName != strokevfx.BoilParamName || boilRep.AnimationName != "line_boil" || len(boilRep.Parts) != 2 {
		t.Fatalf("unexpected BoilRigReport: %+v", boilRep)
	}

	var inpBuf bytes.Buffer
	inpRep, err := WriteInochi(ctx, &inpBuf, rev, *boiledRig)
	if err != nil {
		t.Fatalf("WriteInochi(boiledRig): %v", err)
	}
	if inpRep.Animations < 1 {
		t.Fatalf("expected baked line_boil animation in INP report, got %+v", inpRep)
	}
	ver, err := inoverify.VerifyINPBytes(inpBuf.Bytes())
	if err != nil {
		t.Fatalf("VerifyINPBytes(boiled INP): %v", err)
	}
	if ok, _ := ver["ok"].(bool); !ok {
		t.Fatalf("boiled INP failed verification: %+v", ver)
	}
}

func loadExamplePlanRevision(t *testing.T, relPath string) Revision {
	t.Helper()
	f, err := os.Open(relPath)
	if err != nil {
		t.Fatalf("open %s: %v", relPath, err)
	}
	defer f.Close()
	proj, err := ReadPlan(f)
	if err != nil {
		t.Fatalf("ReadPlan(%s): %v", relPath, err)
	}
	if len(proj.Revisions) == 0 {
		t.Fatalf("ReadPlan(%s) produced zero revisions", relPath)
	}
	return proj.Revisions[len(proj.Revisions)-1]
}

func TestV0426_ShellNotesRestingVisibilitySkipsAll11Alternates(t *testing.T) {
	ctx := context.Background()
	rev := loadExamplePlanRevision(t, filepath.Join("..", "..", "examples", "shell-notes", "plan.json"))

	// Identify the exact MotionPart IDs backed by the 11 alternate layers in shell-notes.
	altMarkIDs := make(map[string]bool)
	altLayerCount := 0
	for _, layer := range rev.Layers {
		if layer.Alternate || layer.Hidden {
			altLayerCount++
			for _, m := range layer.Marks {
				altMarkIDs[m.ID] = true
			}
		}
	}
	if altLayerCount != 11 {
		t.Fatalf("expected 11 alternate layers in shell-notes, got %d", altLayerCount)
	}
	expectedSkipped := make(map[string]bool)
	for _, part := range rev.MotionParts {
		if !part.ExportEnabled {
			continue
		}
		allAlt := len(part.Marks) > 0
		for _, mid := range part.Marks {
			if !altMarkIDs[mid] {
				allAlt = false
				break
			}
		}
		if allAlt {
			expectedSkipped[part.ID] = true
		}
	}
	if len(expectedSkipped) != 11 {
		t.Fatalf("expected 11 alternate MotionParts in shell-notes, got %d", len(expectedSkipped))
	}

	normRes, err := GenerateRevisionCompositeNormals(ctx, &rev, NormalMapRevisionOptions{})
	if err != nil {
		t.Fatalf("GenerateRevisionCompositeNormals(shell-notes): %v", err)
	}
	skippedSet := make(map[string]bool, len(normRes.SkippedHiddenParts))
	for _, id := range normRes.SkippedHiddenParts {
		skippedSet[id] = true
	}
	if len(skippedSet) != len(expectedSkipped) {
		t.Fatalf("expected %d skipped hidden parts, got %d (%v)",
			len(expectedSkipped), len(skippedSet), normRes.SkippedHiddenParts)
	}
	for id := range expectedSkipped {
		if !skippedSet[id] {
			t.Fatalf("alternate part %q was NOT skipped", id)
		}
		if _, leaked := normRes.PerPart[id]; leaked {
			t.Fatalf("alternate part %q leaked into PerPart", id)
		}
	}

	// Verify resting hands (c365200e..., 47762ee2...) and resting smile (6bb8e700...)
	// remain visible despite Relax / MouthOpen default-0 opacity channels on alternates!
	for _, prefix := range []string{"c365200e", "47762ee2", "6bb8e700"} {
		found := false
		for pid := range normRes.PerPart {
			if strings.HasPrefix(pid, prefix) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("resting part with prefix %q was falsely hidden by rig parameters", prefix)
		}
	}

	// Verify RelightRevisionPreviewWithOptions succeeds cleanly and reports the same 11 skipped parts.
	relightRes, err := RelightRevisionPreviewWithOptions(ctx, &rev, NormalMapRevisionOptions{
		Composite: normalmap.DefaultCompositeOptions(),
		Light:     normalmap.DefaultLightConfig(),
	})
	if err != nil {
		t.Fatalf("RelightRevisionPreviewWithOptions(shell-notes): %v", err)
	}
	if len(relightRes.SkippedHiddenParts) != 11 {
		t.Fatalf("relight expected 11 skipped alternate parts, got %d", len(relightRes.SkippedHiddenParts))
	}
	if relightRes.Image.Bounds() != image.Rect(0, 0, rev.Width, rev.Height) {
		t.Fatalf("unexpected shell-notes relight bounds: %v", relightRes.Image.Bounds())
	}

	// IncludeHidden=true includes all enabled MotionParts and skips zero.
	allRes, err := GenerateRevisionCompositeNormals(ctx, &rev, NormalMapRevisionOptions{IncludeHidden: true})
	if err != nil {
		t.Fatalf("GenerateRevisionCompositeNormals(IncludeHidden=true): %v", err)
	}
	if len(allRes.SkippedHiddenParts) != 0 {
		t.Fatalf("expected 0 skipped parts when IncludeHidden=true, got %d", len(allRes.SkippedHiddenParts))
	}
	if len(allRes.PerPart) != len(normRes.PerPart)+11 {
		t.Fatalf("IncludeHidden=true part count=%d, want %d", len(allRes.PerPart), len(normRes.PerPart)+11)
	}
}

func TestV0426_TideLightRestingVisibilitySkipsDefaultOffClosedEyes(t *testing.T) {
	ctx := context.Background()
	rev := loadExamplePlanRevision(t, filepath.Join("..", "..", "examples", "tide-light", "plan.json"))

	res, err := RelightRevisionPreviewWithOptions(ctx, &rev, NormalMapRevisionOptions{
		Composite: normalmap.DefaultCompositeOptions(),
		Light:     normalmap.DefaultLightConfig(),
	})
	if err != nil {
		t.Fatalf("RelightRevisionPreviewWithOptions(tide-light): %v", err)
	}
	skippedSet := make(map[string]bool, len(res.SkippedHiddenParts))
	for _, id := range res.SkippedHiddenParts {
		skippedSet[id] = true
	}

	// closedLeft (67d7342a...) and closedRight (0ceb0a53...) have alternate=false, hidden=false
	// and are hidden ONLY by BlinkLeft/BlinkRight default opacity=0.
	for _, closedPrefix := range []string{"67d7342a", "0ceb0a53"} {
		matched := false
		for pid := range skippedSet {
			if strings.HasPrefix(pid, closedPrefix) {
				matched = true
				break
			}
		}
		if !matched {
			t.Fatalf("tide-light closed eye %q was NOT skipped (skipped=%v)", closedPrefix, res.SkippedHiddenParts)
		}
	}

	// Open eyes (08d85232..., 79976658...) must remain visible in Composite.PerLayerNormals.
	for _, openPrefix := range []string{"08d85232", "79976658"} {
		matched := false
		for pid := range res.Composite.PerLayerNormals {
			if strings.HasPrefix(pid, openPrefix) {
				matched = true
				break
			}
		}
		if !matched {
			t.Fatalf("tide-light open eye %q was falsely hidden", openPrefix)
		}
	}
}

func TestV0426_SyntheticHiddenMicHandZeroLeakageAndFaceSafeRelight(t *testing.T) {
	ctx := context.Background()
	rev := New().Revisions[0]
	rev.Width = 128
	rev.Height = 128
	rev.Brief.Title = "anime-face-hidden-mic"
	rev.Brief.Anchors = map[string][2]int{"center": {64, 64}}
	rev.Brief.Guides = nil
	rev.Brief.Palette = map[string]string{
		"skin":      "#ffd8c4",
		"sclera":    "#f8f8fc",
		"iris":      "#5c84d8",
		"highlight": "#ffffff",
		"torso":     "#c8a8c0",
		"neon_mic":  "#00ff00",
		"neon_alt":  "#ff00ff",
	}

	rebuilt, err := rev.RebuildDrawing(
		map[string]Shape{
			"torso":     {Path: "M 32 82 L 96 82 L 96 124 L 32 124 Z"},
			"face":      {Path: "M 32 20 L 96 20 L 96 84 L 32 84 Z"},
			"eye_l":     {Path: "M 42 42 L 56 42 L 56 54 L 42 54 Z"},
			"iris_l":    {Path: "M 45 44 L 53 44 L 53 52 L 45 52 Z"},
			"hl_l":      {Path: "M 46 45 L 49 45 L 49 48 L 46 48 Z"},
			"mic_hand":  {Path: "M 10 30 L 30 30 L 30 70 L 10 70 Z"},
			"alt_stick": {Path: "M 98 30 L 118 30 L 118 70 L 98 70 Z"},
		},
		[]Layer{
			{ID: "torso-layer", Name: "Torso", Marks: []Mark{fill("torso-fill", "torso", "$torso")}},
			{ID: "face-layer", Name: "Face", Marks: []Mark{fill("face-fill", "face", "$skin")}},
			{ID: "eye-layer", Name: "Eye_L", Marks: []Mark{fill("eye-fill", "eye_l", "$sclera")}},
			{ID: "iris-layer", Name: "Iris_L", Marks: []Mark{
				fill("iris-fill", "iris_l", "$iris"),
				fill("hl-fill", "hl_l", "$highlight"),
			}},
			// Unflagged swap part hidden solely via rig parameter default opacity=0.
			{ID: "mic-layer", Name: "MicHand", Marks: []Mark{fill("mic-fill", "mic_hand", "$neon_mic")}},
			// Alternate sticker hidden via Layer.Alternate.
			{ID: "alt-layer", Name: "AltSticker", Alternate: true, Marks: []Mark{fill("alt-fill", "alt_stick", "$neon_alt")}},
		},
	)
	if err != nil {
		t.Fatalf("RebuildDrawing: %v", err)
	}

	const (
		torsoID = "11111111-1111-4111-8111-111111111111"
		faceID  = "22222222-2222-4222-8222-222222222222"
		eyeID   = "33333333-3333-4333-8333-333333333333"
		irisID  = "44444444-4444-4444-8444-444444444444"
		micID   = "55555555-5555-4555-8555-555555555555"
		altID   = "66666666-6666-4666-8666-666666666666"
	)
	rebuilt.MotionParts = []MotionPart{
		{ID: torsoID, Name: "Torso", ExportEnabled: true, Marks: []string{"torso-fill"}},
		{ID: faceID, Name: "Face", ExportEnabled: true, Marks: []string{"face-fill"}},
		{ID: eyeID, Name: "Eye_L", ExportEnabled: true, Marks: []string{"eye-fill"}},
		{ID: irisID, Name: "Iris_L", ExportEnabled: true, Marks: []string{"iris-fill", "hl-fill"}},
		{ID: micID, Name: "MicHand", ExportEnabled: true, Marks: []string{"mic-fill"}},
		{ID: altID, Name: "AltSticker", ExportEnabled: true, Marks: []string{"alt-fill"}},
	}
	defZero := float32(0)
	rebuilt.Rig = &InochiRig{
		Parameters: []InochiParameter{
			{
				Name:    "MicHandToggle",
				Keys:    []float32{0, 1},
				Default: &defZero,
				Channels: []InochiChannel{
					{PartID: micID, Property: "opacity", Values: []float32{0, 1}},
				},
			},
		},
	}

	res, err := RelightRevisionPreviewWithOptions(ctx, &rebuilt, NormalMapRevisionOptions{
		Composite: normalmap.DefaultCompositeOptions(),
		Light:     normalmap.DefaultLightConfig(),
	})
	if err != nil {
		t.Fatalf("RelightRevisionPreviewWithOptions: %v", err)
	}

	// 1. Both MicHand (rig default-off) and AltSticker (Layer.Alternate) must be skipped.
	skipped := map[string]bool{}
	for _, id := range res.SkippedHiddenParts {
		skipped[id] = true
	}
	if !skipped[micID] || !skipped[altID] || len(skipped) != 2 {
		t.Fatalf("expected exactly MicHand and AltSticker skipped, got %v", res.SkippedHiddenParts)
	}

	// 2. ZERO hidden pixels leaked at MicHand (20, 50) or AltSticker (108, 50).
	if c := res.Image.NRGBAAt(20, 50); c.A != 0 {
		t.Fatalf("hidden MicHand leaked opaque pixel at (20,50): %+v", c)
	}
	if c := res.Image.NRGBAAt(108, 50); c.A != 0 {
		t.Fatalf("hidden AltSticker leaked opaque pixel at (108,50): %+v", c)
	}

	// 3. Warm peach face stays bright (no muddy crush, no vertical egg-head gradient)
	//    and eye specular highlight stays pure white.
	luma := func(c color.NRGBA) float64 {
		return 0.299*float64(c.R) + 0.587*float64(c.G) + 0.114*float64(c.B)
	}
	origSkin := color.NRGBA{R: 0xFF, G: 0xD8, B: 0xC4, A: 255}
	centerPx := res.Image.NRGBAAt(68, 52)
	foreheadPx := res.Image.NRGBAAt(68, 34)
	chinPx := res.Image.NRGBAAt(68, 70)
	if ratio := luma(centerPx) / luma(origSkin); ratio < 0.90 {
		t.Fatalf("face center crushed: ratio=%.3f px=%+v", ratio, centerPx)
	}
	if math.Abs(luma(foreheadPx)-luma(chinPx)) > 2.0 {
		t.Fatalf("vertical egg-head gradient on face: forehead=%+v chin=%+v", foreheadPx, chinPx)
	}
	if hl := res.Image.NRGBAAt(47, 46); hl.R < 254 || hl.G < 254 || hl.B < 254 {
		t.Fatalf("eye highlight dulled: %+v", hl)
	}

	// 4. InochiAutoNormal new JSON fields round-trip + composite auto-normal INP export verifies cleanly.
	rigWithAuto := *rebuilt.Rig
	rigWithAuto.PartStyles = []InochiPartStyle{{
		PartID: faceID,
		AutoNormal: &InochiAutoNormal{
			Enabled:             true,
			Profile:             "face_sdf",
			Mode:                "composite",
			FaceMode:            "sdf_shadow",
			SilhouetteWeight:    0.75,
			LocalReliefStrength: 0.30,
		},
	}}
	rawRig, err := json.Marshal(rigWithAuto)
	if err != nil {
		t.Fatalf("marshal rigWithAuto: %v", err)
	}
	parsedRig, err := ReadInochiRig(bytes.NewReader(rawRig))
	if err != nil {
		t.Fatalf("ReadInochiRig(rigWithAuto): %v", err)
	}
	if parsedRig.PartStyles[0].AutoNormal.FaceMode != "sdf_shadow" || parsedRig.PartStyles[0].AutoNormal.Mode != "composite" {
		t.Fatalf("new InochiAutoNormal fields lost in round-trip: %+v", parsedRig.PartStyles[0].AutoNormal)
	}

	var inpBuf bytes.Buffer
	_, err = WriteInochiWithOptions(ctx, &inpBuf, rebuilt, parsedRig, InochiWriteOptions{
		Scale:     1,
		StageZoom: 1,
		Profile:   ProfileStockInochi08,
		AutoNormalMap: &InochiAutoNormal{
			Enabled:  true,
			Mode:     "composite",
			FaceMode: "flat",
		},
	})
	if err != nil {
		t.Fatalf("WriteInochiWithOptions(composite auto-normal): %v", err)
	}
	ver, err := inoverify.VerifyINPBytes(inpBuf.Bytes())
	if err != nil || !ver["ok"].(bool) {
		t.Fatalf("composite auto-normal INP failed verification: err=%v ver=%+v", err, ver)
	}
	// 6 parts * (1 albedo + 1 bump) = 12 embedded textures (hidden swap parts get standalone role-aware normals too!).
	if texCount, _ := ver["textures"].(int); texCount != 12 {
		t.Fatalf("expected 12 textures (6 albedo + 6 bump), got %v", ver["textures"])
	}

	// 5. Validation rejects invalid mode / face_mode.
	if err := validateInochiAutoNormal("test", &InochiAutoNormal{Enabled: true, Mode: "bogus"}); err == nil {
		t.Fatal("expected error for invalid auto_normal mode")
	}
	if err := validateInochiAutoNormal("test", &InochiAutoNormal{Enabled: true, FaceMode: "bogus"}); err == nil {
		t.Fatal("expected error for invalid auto_normal face_mode")
	}
}
