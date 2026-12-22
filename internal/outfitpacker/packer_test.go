package outfitpacker

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"math"
	"testing"
)

func TestHashImageNRGBA(t *testing.T) {
	imgA := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	imgA.SetNRGBA(0, 0, color.NRGBA{R: 255, G: 0, B: 0, A: 255})
	imgA.SetNRGBA(1, 1, color.NRGBA{R: 0, G: 255, B: 0, A: 255})

	imgB := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	imgB.SetNRGBA(0, 0, color.NRGBA{R: 255, G: 0, B: 0, A: 255})
	imgB.SetNRGBA(1, 1, color.NRGBA{R: 0, G: 255, B: 0, A: 255})

	if HashImageNRGBA(imgA) != HashImageNRGBA(imgB) {
		t.Fatal("identical images produced different hashes")
	}
	imgB.SetNRGBA(0, 1, color.NRGBA{R: 1, G: 2, B: 3, A: 255})
	if HashImageNRGBA(imgA) == HashImageNRGBA(imgB) {
		t.Fatal("different images produced identical hashes")
	}
	if HashImageNRGBA(nil) != "" {
		t.Fatal("nil image should hash to empty string")
	}
}

func TestAnalyzeAndPackOutfits_ThreeOutfitsDedupAndHierarchy(t *testing.T) {
	headTex := []byte("shared-head-texture-bytes")
	hairTex := []byte("shared-hair-texture-bytes")
	handTex := []byte("shared-hand-texture-bytes")

	outfits := []OutfitInput{
		{
			Name: "Base",
			Parts: []OutfitPart{
				{PartID: "base-head", Name: "head", Role: "head", TextureBytes: headTex, VertexCount: 100},
				{PartID: "base-hair", Name: "rear-left", Role: "rear_hair", TextureBytes: hairTex, VertexCount: 80},
				{PartID: "base-hand", Name: "hand-left", Role: "hand", TextureBytes: handTex, VertexCount: 40},
				{PartID: "base-dress", Name: "dress-body", TextureBytes: []byte("base-dress-tex"), VertexCount: 200},
			},
		},
		{
			Name: "Summer",
			Parts: []OutfitPart{
				// Matches base-head by exact hash.
				{PartID: "summer-head", Name: "Summer_head_alt", TextureBytes: headTex, VertexCount: 100},
				// Matches base-hair by shared role+basename (different texture bytes).
				{PartID: "summer-hair", Name: "Summer_rear-left", Role: "rear_hair", TextureBytes: []byte("summer-hair-recolored"), VertexCount: 80},
				// Matches base-hand by exact hash.
				{PartID: "summer-hand", Name: "Summer_hand-left", Role: "hand", TextureBytes: handTex, VertexCount: 40},
				{PartID: "summer-top", Name: "Summer_top", TextureBytes: []byte("summer-top-tex-123"), VertexCount: 150},
			},
		},
		{
			Name: "Winter",
			Parts: []OutfitPart{
				{PartID: "winter-head", Name: "Winter_head", Role: "head", TextureBytes: headTex, VertexCount: 100},
				{PartID: "winter-hair", Name: "Winter_rear-left", Role: "rear_hair", TextureBytes: hairTex, VertexCount: 80},
				{PartID: "winter-coat", Name: "Winter_coat", TextureBytes: []byte("winter-coat-tex-999"), VertexCount: 220},
			},
		},
	}

	report, err := AnalyzeAndPackOutfits(outfits, DefaultOptions())
	if err != nil {
		t.Fatalf("AnalyzeAndPackOutfits failed: %v", err)
	}

	if report.OutfitCount != 3 {
		t.Fatalf("got OutfitCount=%d, want 3", report.OutfitCount)
	}
	if report.InputPartCount != 11 {
		t.Fatalf("got InputPartCount=%d, want 11", report.InputPartCount)
	}
	if report.DeduplicatedParts != 5 {
		t.Fatalf("got DeduplicatedParts=%d, want 5", report.DeduplicatedParts)
	}
	if report.OutputPartCount != 6 {
		t.Fatalf("got OutputPartCount=%d, want 6", report.OutputPartCount)
	}
	if report.VertexSavingsRatio <= 0 || report.TextureSavingsRatio <= 0 {
		t.Fatalf("expected positive savings ratios, got vertex=%v tex=%v",
			report.VertexSavingsRatio, report.TextureSavingsRatio)
	}

	expectedVerts := 100 + 80 + 40 + 200 + 150 + 220
	if report.OutputVertices != expectedVerts {
		t.Fatalf("got OutputVertices=%d, want %d", report.OutputVertices, expectedVerts)
	}

	// Verify both dedup reasons appeared.
	var sawHash, sawRole bool
	for _, d := range report.DuplicateFindings {
		if d.Reason == "sha256_match" {
			sawHash = true
		}
		if d.Reason == "shared_role_name" {
			sawRole = true
		}
	}
	if !sawHash || !sawRole {
		t.Fatalf("expected both sha256_match and shared_role_name findings, got %+v", report.DuplicateFindings)
	}

	// Verify Nearest-only switch channels and keys 0, 1, 2.
	if report.SwitchParamName != "Outfit::Select" {
		t.Fatalf("got SwitchParamName=%q, want Outfit::Select", report.SwitchParamName)
	}
	if len(report.SwitchKeys) != 3 || report.SwitchKeys[0] != 0 || report.SwitchKeys[1] != 1 || report.SwitchKeys[2] != 2 {
		t.Fatalf("unexpected SwitchKeys: %v", report.SwitchKeys)
	}
	if len(report.SwitchChannels) != 3 {
		t.Fatalf("got %d switch channels, want 3", len(report.SwitchChannels))
	}
	for i, ch := range report.SwitchChannels {
		if ch.InterpolateMode != "Nearest" {
			t.Fatalf("channel %d InterpolateMode=%q, want Nearest", i, ch.InterpolateMode)
		}
		for j, v := range ch.Values {
			want := float32(0)
			if j == i {
				want = 1
			}
			if math.Abs(float64(v-want)) > 1e-6 {
				t.Fatalf("channel %d key %d value=%v, want %v", i, j, v, want)
			}
		}
	}

	// Verify anatomy hierarchy & exclusive outfit Composite groups.
	groupMap := make(map[string]GroupSpec, len(report.Groups))
	for _, g := range report.Groups {
		groupMap[g.ID] = g
	}
	for _, req := range []string{"FrontRig", "TorsoRoot", "Chest", "Neck", "Head", "FaceGroup", "EyesGroup", "MouthGroup", "HairGroup", "Outfit_Base", "Outfit_Summer", "Outfit_Winter"} {
		if _, ok := groupMap[req]; !ok {
			t.Fatalf("missing required group %q", req)
		}
	}
	if groupMap["Outfit_Summer"].Kind != "Composite" || groupMap["Outfit_Summer"].ParentID != "TorsoRoot" {
		t.Fatalf("unexpected Outfit_Summer group: %+v", groupMap["Outfit_Summer"])
	}
	if report.OutfitExclusiveCounts["Base"] != 1 || report.OutfitExclusiveCounts["Summer"] != 1 || report.OutfitExclusiveCounts["Winter"] != 1 {
		t.Fatalf("unexpected OutfitExclusiveCounts: %+v", report.OutfitExclusiveCounts)
	}
}

func buildSyntheticINP(t *testing.T, root inpNode, textures [][]byte) []byte {
	t.Helper()
	jsonBytes, err := json.Marshal(inpPuppet{Nodes: &root})
	if err != nil {
		t.Fatalf("marshal puppet: %v", err)
	}
	var buf bytes.Buffer
	buf.WriteString(inpMagic)
	_ = binary.Write(&buf, binary.BigEndian, uint32(len(jsonBytes)))
	buf.Write(jsonBytes)
	if len(textures) > 0 {
		buf.WriteString(texSection)
		_ = binary.Write(&buf, binary.BigEndian, uint32(len(textures)))
		for _, tex := range textures {
			_ = binary.Write(&buf, binary.BigEndian, uint32(len(tex)))
			buf.WriteByte(0) // encoding byte (e.g. PNG)
			buf.Write(tex)
		}
	}
	return buf.Bytes()
}

func TestAnalyzeCombinedINPBytes(t *testing.T) {
	texRear := []byte("TEX_REAR_LEFT_IDENTICAL")
	texRibbon := []byte("TEX_RIBBON_IDENTICAL")
	texPin := []byte("TEX_PIN_IDENTICAL")
	texBaseSkirt := []byte("TEX_BASE_SKIRT_UNIQUE")
	texSummerTop := []byte("TEX_SUMMER_TOP_UNIQUE")

	root := inpNode{
		UUID: 1,
		Name: "Root",
		Type: "Node",
		Children: []inpNode{
			{
				UUID: 10, Name: "rear-left", Type: "Part", Textures: []int{0},
				Mesh: &inpMesh{Verts: []float64{0, 0, 1, 0, 1, 1, 0, 1}, Indices: []int{0, 1, 2, 0, 2, 3}},
			},
			{
				UUID: 11, Name: "ribbon", Type: "Part", Textures: []int{1},
				Mesh: &inpMesh{Verts: []float64{0, 0, 1, 0, 0, 1}, Indices: []int{0, 1, 2}},
			},
			{
				UUID: 12, Name: "pin-main", Type: "Part", Textures: []int{2},
				Mesh: &inpMesh{Verts: []float64{0, 0, 1, 0, 0, 1}, Indices: []int{0, 1, 2}},
			},
			{
				UUID: 13, Name: "skirt", Type: "Part", Textures: []int{3},
				Mesh: &inpMesh{Verts: []float64{0, 0, 2, 0, 2, 2, 0, 2}, Indices: []int{0, 1, 2, 0, 2, 3}},
			},
			{
				UUID: 20, Name: "Summer_rear-left", Type: "Part", Textures: []int{0},
				Mesh: &inpMesh{Verts: []float64{0, 0, 1, 0, 1, 1, 0, 1}, Indices: []int{0, 1, 2, 0, 2, 3}},
			},
			{
				UUID: 21, Name: "Summer_ribbon", Type: "Part", Textures: []int{1},
				Mesh: &inpMesh{Verts: []float64{0, 0, 1, 0, 0, 1}, Indices: []int{0, 1, 2}},
			},
			{
				UUID: 22, Name: "Summer_pin-main", Type: "Part", Textures: []int{2},
				Mesh: &inpMesh{Verts: []float64{0, 0, 1, 0, 0, 1}, Indices: []int{0, 1, 2}},
			},
			{
				UUID: 23, Name: "Summer_top", Type: "Part", Textures: []int{4},
				Mesh: &inpMesh{Verts: []float64{0, 0, 3, 0, 3, 3, 0, 3}, Indices: []int{0, 1, 2, 0, 2, 3}},
			},
		},
	}

	inpData := buildSyntheticINP(t, root, [][]byte{texRear, texRibbon, texPin, texBaseSkirt, texSummerTop})
	report, err := AnalyzeCombinedINPBytes(inpData, DefaultOptions())
	if err != nil {
		t.Fatalf("AnalyzeCombinedINPBytes failed: %v", err)
	}

	if report.OutfitCount != 2 {
		t.Fatalf("got OutfitCount=%d, want 2", report.OutfitCount)
	}
	if report.DeduplicatedParts != 3 {
		t.Fatalf("got DeduplicatedParts=%d, want 3 (rear-left, ribbon, pin-main)", report.DeduplicatedParts)
	}
	if report.OutputPartCount != 5 {
		t.Fatalf("got OutputPartCount=%d, want 5", report.OutputPartCount)
	}
	if report.TextureSavingsRatio <= 0 || report.VertexSavingsRatio <= 0 {
		t.Fatalf("expected positive savings, got tex=%v vert=%v", report.TextureSavingsRatio, report.VertexSavingsRatio)
	}
	for _, ch := range report.SwitchChannels {
		if ch.InterpolateMode != "Nearest" {
			t.Fatalf("expected Nearest interpolate mode, got %q", ch.InterpolateMode)
		}
	}
}
