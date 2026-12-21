package sideguide

import (
	"bytes"
	"image/png"
	"math"
	"testing"
)

func sampleAnimeInput(facing Facing) GuideInput {
	return GuideInput{
		CanvasWidth:  512,
		CanvasHeight: 768,
		Facing:       facing,
		Palette: map[string]string{
			"$skin":   "#FDE0D2",
			"$hair":   "#8C6EDB",
			"$eye":    "#4EA8FF",
			"$outfit": "#6FA8DC",
			"$accent": "#FF7597",
		},
		PartBounds: map[string][4]float64{
			"hair_back":  {166, 60, 346, 360},
			"face":       {196, 110, 316, 250},
			"ear_L":      {180, 175, 198, 212},
			"ear_R":      {314, 175, 332, 212},
			"brow_L":     {214, 152, 246, 162},
			"eye_L":      {214, 168, 248, 194},
			"eye_R":      {264, 168, 298, 194},
			"nose":       {251, 200, 261, 216},
			"mouth":      {242, 224, 270, 236},
			"hair_front": {188, 72, 324, 185},
			"neck":       {238, 244, 274, 286},
			"torso":      {198, 276, 314, 430},
			"arm_L":      {152, 282, 198, 452},
			"arm_R":      {314, 282, 360, 452},
			"skirt":      {180, 420, 332, 560},
			"leg_L":      {212, 540, 250, 700},
			"leg_R":      {262, 540, 300, 700},
		},
		PartRoles: map[string]string{
			"hair_back":  "hair_back",
			"face":       "face",
			"ear_L":      "ear_L",
			"ear_R":      "ear_R",
			"brow_L":     "brow_L",
			"eye_L":      "eye_L",
			"eye_R":      "eye_R",
			"nose":       "nose",
			"mouth":      "mouth",
			"hair_front": "hair_front",
			"neck":       "neck",
			"torso":      "torso",
			"arm_L":      "arm_L",
			"arm_R":      "arm_R",
			"skirt":      "hem",
			"leg_L":      "leg_L",
			"leg_R":      "leg_R",
		},
		PartColors: map[string]string{
			"hair_back":  "$hair",
			"hair_front": "$hair",
			"face":       "$skin",
			"ear_L":      "$skin",
			"ear_R":      "$skin",
			"neck":       "$skin",
			"arm_L":      "$skin",
			"arm_R":      "$skin",
			"eye_L":      "$eye",
			"eye_R":      "$eye",
			"torso":      "$outfit",
			"skirt":      "$accent",
			"mouth":      "#FF6B81",
		},
	}
}

func indexParts(res *GuideResult) map[string]ProjectedPart {
	m := make(map[string]ProjectedPart, len(res.ProjectedParts))
	for _, p := range res.ProjectedParts {
		m[p.SourceID] = p
	}
	return m
}

func indexLevels(res *GuideResult) map[string]LevelLine {
	m := make(map[string]LevelLine, len(res.Levels))
	for _, l := range res.Levels {
		m[l.Name] = l
	}
	return m
}

func centerX(b [4]float64) float64 {
	return 0.5 * (b[0] + b[2])
}

func TestGenerateExactYAlignmentAndLevels(t *testing.T) {
	in := sampleAnimeInput("") // default facing should be FacingRight
	res, err := Generate(in)
	if err != nil {
		t.Fatalf("Generate() failed: %v", err)
	}
	if res.Facing != FacingRight {
		t.Fatalf("default Facing = %q, want %q", res.Facing, FacingRight)
	}
	if math.Abs(res.CenterX-256) > 1e-9 {
		t.Fatalf("CenterX = %v, want 256", res.CenterX)
	}

	// Verify all 10 canonical levels exist in exact order.
	wantOrder := []string{"crown", "brow", "eye", "nose", "mouth", "chin", "shoulder", "waist", "hem", "ground"}
	if len(res.Levels) != len(wantOrder) {
		t.Fatalf("len(Levels) = %d, want %d", len(res.Levels), len(wantOrder))
	}
	for i, name := range wantOrder {
		if res.Levels[i].Name != name {
			t.Errorf("Levels[%d].Name = %q, want %q", i, res.Levels[i].Name, name)
		}
	}

	levels := indexLevels(res)
	assertClose := func(label string, got, want float64) {
		t.Helper()
		if math.Abs(got-want) > 1e-9 {
			t.Errorf("%s Y = %v, want %v", label, got, want)
		}
	}

	assertClose("crown", levels["crown"].Y, 60)
	assertClose("brow", levels["brow"].Y, 157)
	assertClose("eye", levels["eye"].Y, 181)
	assertClose("nose", levels["nose"].Y, 208)
	assertClose("mouth", levels["mouth"].Y, 230)
	assertClose("chin", levels["chin"].Y, 250)
	assertClose("shoulder", levels["shoulder"].Y, 276)
	assertClose("waist", levels["waist"].Y, 430)
	assertClose("hem", levels["hem"].Y, 560)
	assertClose("ground", levels["ground"].Y, 700)

	// Verify every projected part preserves exact anatomical Y coordinates.
	for _, pp := range res.ProjectedParts {
		if pp.SideBounds[1] != pp.FrontBounds[1] || pp.SideBounds[3] != pp.FrontBounds[3] {
			t.Errorf("part %q Y drifted: side=[%v,%v] front=[%v,%v]",
				pp.SourceID, pp.SideBounds[1], pp.SideBounds[3], pp.FrontBounds[1], pp.FrontBounds[3])
		}
		if pp.DepthScale <= 0 {
			t.Errorf("part %q DepthScale = %v, want > 0", pp.SourceID, pp.DepthScale)
		}
	}

	// Verify $token references are preserved verbatim.
	parts := indexParts(res)
	if parts["hair_front"].TokenColor != "$hair" {
		t.Errorf("hair_front TokenColor = %q, want $hair", parts["hair_front"].TokenColor)
	}
	if parts["face"].TokenColor != "$skin" {
		t.Errorf("face TokenColor = %q, want $skin", parts["face"].TokenColor)
	}
	if res.Palette["$hair"] != "#8C6EDB" {
		t.Errorf("Palette[$hair] = %q, want #8C6EDB", res.Palette["$hair"])
	}
}

func TestGenerateFacingSymmetryAndVisibility(t *testing.T) {
	right, err := Generate(sampleAnimeInput(FacingRight))
	if err != nil {
		t.Fatalf("Generate(FacingRight) failed: %v", err)
	}
	left, err := Generate(sampleAnimeInput(FacingLeft))
	if err != nil {
		t.Fatalf("Generate(FacingLeft) failed: %v", err)
	}

	rp := indexParts(right)
	lp := indexParts(left)

	// FacingRight: nose strictly right of face center and past face front edge.
	if centerX(rp["nose"].SideBounds) <= centerX(rp["face"].SideBounds) {
		t.Errorf("FacingRight nose center (%v) must be > face center (%v)",
			centerX(rp["nose"].SideBounds), centerX(rp["face"].SideBounds))
	}
	if rp["nose"].SideBounds[2] <= rp["face"].SideBounds[2] {
		t.Errorf("FacingRight nose tip (%v) must protrude beyond face edge (%v)",
			rp["nose"].SideBounds[2], rp["face"].SideBounds[2])
	}

	// FacingLeft: nose strictly left of face center and mirrored symmetrically.
	if centerX(lp["nose"].SideBounds) >= centerX(lp["face"].SideBounds) {
		t.Errorf("FacingLeft nose center (%v) must be < face center (%v)",
			centerX(lp["nose"].SideBounds), centerX(lp["face"].SideBounds))
	}
	if lp["nose"].SideBounds[0] >= lp["face"].SideBounds[0] {
		t.Errorf("FacingLeft nose tip (%v) must protrude beyond face edge (%v)",
			lp["nose"].SideBounds[0], lp["face"].SideBounds[0])
	}

	// Exact mirror check across CenterX for central parts.
	for _, id := range []string{"face", "nose", "mouth", "hair_front", "hair_back", "torso", "skirt"} {
		r := rp[id].SideBounds
		l := lp[id].SideBounds
		wantMinX := 2*right.CenterX - r[2]
		wantMaxX := 2*right.CenterX - r[0]
		if math.Abs(l[0]-wantMinX) > 1e-9 || math.Abs(l[2]-wantMaxX) > 1e-9 {
			t.Errorf("mirror mismatch for %q: left=[%v,%v] want=[%v,%v]",
				id, l[0], l[2], wantMinX, wantMaxX)
		}
	}

	// Far eye/ear occluded, near eye/ear visible.
	if !rp["eye_L"].VisibleInSide || rp["eye_R"].VisibleInSide {
		t.Errorf("FacingRight eye visibility = (L:%v, R:%v), want (true, false)",
			rp["eye_L"].VisibleInSide, rp["eye_R"].VisibleInSide)
	}
	if rp["eye_R"].RecommendedZOrder != -1 {
		t.Errorf("hidden far eye RecommendedZOrder = %d, want -1", rp["eye_R"].RecommendedZOrder)
	}
	if !rp["ear_L"].VisibleInSide || rp["ear_R"].VisibleInSide {
		t.Errorf("FacingRight ear visibility = (L:%v, R:%v), want (true, false)",
			rp["ear_L"].VisibleInSide, rp["ear_R"].VisibleInSide)
	}
	if !rp["brow_L"].VisibleInSide {
		t.Errorf("FacingRight near brow_L should be visible")
	}

	// FacingLeft swaps which eye/brow/ear is visible.
	if rp["eye_L"].VisibleInSide == lp["eye_L"].VisibleInSide {
		t.Errorf("FacingLeft must flip eye_L visibility")
	}
	if !lp["eye_R"].VisibleInSide || lp["eye_L"].VisibleInSide {
		t.Errorf("FacingLeft eye visibility = (L:%v, R:%v), want (false, true)",
			lp["eye_L"].VisibleInSide, lp["eye_R"].VisibleInSide)
	}
	if lp["brow_L"].VisibleInSide {
		t.Errorf("FacingLeft far brow_L should be occluded")
	}

	// Back-to-front Z-order sanity.
	if rp["hair_back"].RecommendedZOrder >= rp["torso"].RecommendedZOrder {
		t.Errorf("hair_back z (%d) should be behind torso z (%d)",
			rp["hair_back"].RecommendedZOrder, rp["torso"].RecommendedZOrder)
	}
	if rp["torso"].RecommendedZOrder >= rp["face"].RecommendedZOrder {
		t.Errorf("torso z (%d) should be behind face z (%d)",
			rp["torso"].RecommendedZOrder, rp["face"].RecommendedZOrder)
	}
	if rp["face"].RecommendedZOrder >= rp["nose"].RecommendedZOrder {
		t.Errorf("face z (%d) should be behind nose z (%d)",
			rp["face"].RecommendedZOrder, rp["nose"].RecommendedZOrder)
	}
	if rp["eye_L"].RecommendedZOrder >= rp["hair_front"].RecommendedZOrder {
		t.Errorf("eye_L z (%d) should be behind hair_front z (%d)",
			rp["eye_L"].RecommendedZOrder, rp["hair_front"].RecommendedZOrder)
	}

	// RecommendedLayers should exclude hidden far parts.
	for _, layerID := range right.RecommendedLayers {
		if layerID == rp["eye_R"].SuggestedID || layerID == rp["ear_R"].SuggestedID {
			t.Errorf("RecommendedLayers must not include occluded part %q", layerID)
		}
	}
	if len(right.RecommendedLayers) != 15 {
		t.Errorf("len(RecommendedLayers) = %d, want 15 (17 total - 2 occluded)", len(right.RecommendedLayers))
	}
}

func TestRenderGuidePNGDeterministicAndRoundTrip(t *testing.T) {
	res, err := Generate(sampleAnimeInput(FacingRight))
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	img1, err := RenderGuidePNG(res)
	if err != nil {
		t.Fatalf("RenderGuidePNG #1 failed: %v", err)
	}
	img2, err := RenderGuidePNG(res)
	if err != nil {
		t.Fatalf("RenderGuidePNG #2 failed: %v", err)
	}

	if img1.Bounds().Dx() != res.CanvasWidth || img1.Bounds().Dy() != res.CanvasHeight {
		t.Fatalf("image size = %v, want %dx%d", img1.Bounds(), res.CanvasWidth, res.CanvasHeight)
	}
	if !bytes.Equal(img1.Pix, img2.Pix) {
		t.Fatal("RenderGuidePNG output is not deterministic")
	}

	// Check silhouette region around torso center differs from pure background.
	bg := img1.NRGBAAt(2, 2)
	torsoCenter := img1.NRGBAAt(256, 350)
	if torsoCenter == bg {
		t.Errorf("torso silhouette center pixel equals background %v", bg)
	}

	// Check horizontal level line at nose Y (208) is drawn across canvas.
	noseLinePx := img1.NRGBAAt(400, 208)
	if noseLinePx == bg {
		t.Errorf("nose level line pixel at (400,208) equals background %v", bg)
	}

	// Check palette swatch strip along bottom edge contains resolved $accent or $hair color.
	sawSwatch := false
	for x := 60; x < res.CanvasWidth-20; x++ {
		c := img1.NRGBAAt(x, res.CanvasHeight-18)
		if c.R == 0x8C && c.G == 0x6E && c.B == 0xDB { // $hair
			sawSwatch = true
			break
		}
	}
	if !sawSwatch {
		t.Error("expected $hair (#8C6EDB) swatch pixel in bottom palette strip")
	}

	// EncodePNG round-trip + determinism.
	b1, err := EncodePNG(img1)
	if err != nil {
		t.Fatalf("EncodePNG #1 failed: %v", err)
	}
	b2, err := EncodePNG(img2)
	if err != nil {
		t.Fatalf("EncodePNG #2 failed: %v", err)
	}
	if !bytes.Equal(b1, b2) {
		t.Fatal("EncodePNG output is not deterministic")
	}
	decoded, err := png.Decode(bytes.NewReader(b1))
	if err != nil {
		t.Fatalf("png.Decode round-trip failed: %v", err)
	}
	if decoded.Bounds().Dx() != res.CanvasWidth || decoded.Bounds().Dy() != res.CanvasHeight {
		t.Fatalf("decoded size = %v, want %dx%d", decoded.Bounds(), res.CanvasWidth, res.CanvasHeight)
	}

	// Verify FacingLeft renders cleanly too.
	leftRes, err := Generate(sampleAnimeInput(FacingLeft))
	if err != nil {
		t.Fatalf("Generate(FacingLeft) failed: %v", err)
	}
	leftImg, err := RenderGuidePNG(leftRes)
	if err != nil {
		t.Fatalf("RenderGuidePNG(FacingLeft) failed: %v", err)
	}
	if bytes.Equal(img1.Pix, leftImg.Pix) {
		t.Error("FacingLeft guide image should differ from FacingRight")
	}
}

func TestGenerateValidationAndWarnings(t *testing.T) {
	if _, err := Generate(GuideInput{}); err == nil {
		t.Error("expected error for empty PartBounds")
	}
	if _, err := Generate(GuideInput{
		Facing:     "up",
		PartBounds: map[string][4]float64{"face": {10, 10, 50, 50}},
	}); err == nil {
		t.Error("expected error for invalid Facing")
	}
	if _, err := RenderGuidePNG(nil); err == nil {
		t.Error("expected error for nil GuideResult")
	}
	if _, err := EncodePNG(nil); err == nil {
		t.Error("expected error for nil image")
	}

	// Unknown $token and inferred canvas size should succeed with warnings.
	res, err := Generate(GuideInput{
		PartBounds: map[string][4]float64{
			"face": {100, 100, 220, 240},
		},
		PartColors: map[string]string{
			"face": "$missing_skin",
		},
	})
	if err != nil {
		t.Fatalf("Generate with inferred canvas failed: %v", err)
	}
	if res.CanvasWidth < 256 || res.CanvasHeight < 256 {
		t.Errorf("inferred canvas size too small: %dx%d", res.CanvasWidth, res.CanvasHeight)
	}
	if len(res.Warnings) < 3 {
		t.Errorf("expected warnings for missing canvas size and unknown token, got %v", res.Warnings)
	}
	if res.ProjectedParts[0].TokenColor != "$missing_skin" {
		t.Errorf("expected unknown token preserved verbatim, got %q", res.ProjectedParts[0].TokenColor)
	}
}
