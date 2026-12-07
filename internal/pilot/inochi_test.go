package pilot

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"image/color"
	"image/png"
	"reflect"

	"testing"
)

func TestInochiTextureRegistrationAndMask(t *testing.T) {
	rev := New().Revisions[0]
	rev, err := rev.RebuildDrawing(map[string]Shape{
		"eye": {Path: "M 20 20 L 39 20 L 39 30 L 20 30 Z"},
	}, []Layer{{ID: "eye-paint", Name: "眼睛", Marks: []Mark{
		fill("white", "eye", "#efdbd0"),
		{ID: "iris", Stage: Base, Color: "#405e46", Clip: "eye", Path: "M 24.5 15 L 36 15 L 36 35 L 24.5 35 Z"},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	const whiteID = "53c8ddec-c3ad-4d9b-8849-1938be7be7e2"
	const irisID = "ad7545fb-2ec7-4aed-ad81-4c4b6a8ba70d"
	const headID = "aa7545fb-2ec7-4aed-ad81-4c4b6a8ba70f"
	rev.MotionParts = []MotionPart{
		{ID: whiteID, Name: "眼白", ExportEnabled: true, Marks: []string{"white"}},
		{ID: irisID, Name: "虹膜", ExportEnabled: true, Marks: []string{"iris"}, Clip: &MotionClip{TargetPartID: whiteID, ShapeID: "eye"}},
	}
	var out bytes.Buffer
	rig := InochiRig{
		Pivots: map[string][]float32{irisID: {29, 26}},
		Groups: []InochiGroup{{ID: headID, Name: "Head", Pivot: []float32{30, 41}, Parts: []string{whiteID, irisID}}},
		Parameters: []InochiParameter{
			{Name: "Gaze X", Translations: []InochiTranslation{
				{PartID: irisID, Negative: []float32{-4, 0}, Positive: []float32{5, 0}},
			}},
			{Name: "Blink", Keys: []float32{0, 0.65, 1}, Channels: []InochiChannel{
				{PartID: irisID, Property: "opacity", Values: []float32{1, 0.7, 0}},
			}, Tracking: &InochiTracking{Source: "eyeBlinkRight", InputRange: []float32{0, 1}}},
			{Name: "Tilt", Channels: []InochiChannel{
				{PartID: headID, Property: "rotate_z", Values: []float32{-0.15, 0, 0.15}},
			}, Tracking: &InochiTracking{Source: "Head", Kind: "bone_roll", InputRange: []float32{-25, 25}}},
		},
	}
	report, err := WriteInochi(t.Context(), &out, rev, rig)
	if err != nil {
		t.Fatal(err)
	}
	rows := report.CompatibilityFor(rig, false)
	var textures, masks int
	for _, r := range rows {
		if r.Outcome == "baked" {
			textures++
			if r.Bake == nil || r.Bake.Samples != r.Bake.Crop[2]*r.Bake.Crop[3] || r.Bake.Scale != 1 || r.Bake.MaxError > 0.5 {
				t.Fatalf("invalid texture metrics %+v", r.Bake)
			}
		}
		if r.Feature == "Mask: "+whiteID && r.Outcome == "direct" {
			masks++
		}
	}
	if textures != 2 || masks != 1 {
		t.Fatalf("incomplete report: %+v", rows)
	}
	file := out.Bytes()
	if string(file[:8]) != "TRNSRTS\x00" {
		t.Fatal("invalid INP magic")
	}
	size := int(binary.BigEndian.Uint32(file[8:12]))
	type readbackNode struct {
		ID        uint32          `json:"uuid"`
		Name      string          `json:"name"`
		Type      string          `json:"type"`
		ZSort     int             `json:"zsort"`
		Transform inochiTransform `json:"transform"`
		Mesh      inochiMesh      `json:"mesh"`
		Masks     []inochiMask    `json:"masks"`
		Children  []readbackNode  `json:"children"`
	}
	var payload struct {
		Root       readbackNode      `json:"nodes"`
		Parameters []inochiParameter `json:"param"`
	}
	if err := json.Unmarshal(file[12:12+size], &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Root.Children) != 1 || len(payload.Root.Children[0].Children) != 2 || len(report.Groups) != 1 {
		t.Fatal("head group did not retain both parts")
	}
	head := payload.Root.Children[0]
	white, iris := head.Children[0], head.Children[1]
	if head.Type != "Node" || head.ID != report.Groups[0].NodeID || report.Parts[1].GroupID != headID {
		t.Fatalf("incorrect head group: %+v", report.Groups)
	}
	if report.Parameters != 3 || report.Tracking != 2 || len(payload.Parameters) != 3 || len(payload.Parameters[0].Bindings) != 1 {
		t.Fatalf("incorrect gaze binding: %+v", payload.Parameters)
	}
	if binding := payload.Parameters[2].Bindings[0]; binding.NodeID != head.ID || binding.Name != "transform.r.z" {
		t.Fatalf("tilt is not bound to the group: %+v", binding)
	}
	binding := payload.Parameters[0].Bindings[0]
	if binding.NodeID != iris.ID || binding.Name != "transform.t.x" ||
		!reflect.DeepEqual(binding.Values, [][]float32{{-4}, {0}, {5}}) ||
		!reflect.DeepEqual(binding.IsSet, [][]bool{{true}, {true}, {true}}) {
		t.Fatalf("incorrect gaze keys: %+v", binding)
	}
	if white.Name != "眼白" || iris.Name != "虹膜" || iris.ZSort >= white.ZSort ||
		len(iris.Masks) != 1 || iris.Masks[0] != (inochiMask{Source: white.ID, Mode: "Mask"}) ||
		report.Parts[1].MaskNodeID != white.ID {
		t.Fatalf("incorrect INP draw order or mask: %+v", iris)
	}
	offset := 12 + size
	if string(file[offset:offset+8]) != "TEX_SECT" || binary.BigEndian.Uint32(file[offset+8:offset+12]) != 2 {
		t.Fatal("missing texture section")
	}
	offset += 12
	offset += 5 + int(binary.BigEndian.Uint32(file[offset:offset+4]))
	textureSize := int(binary.BigEndian.Uint32(file[offset : offset+4]))
	endTexture := offset + 5 + textureSize
	if file[offset+4] != 0 || len(file) <= endTexture {
		t.Fatal("invalid PNG texture record")
	}
	texture, err := png.Decode(bytes.NewReader(file[offset+5 : endTexture]))
	if err != nil {
		t.Fatal(err)
	}
	outputBounds := report.Parts[1].Bounds
	if texture.Bounds().Dx() != outputBounds[2] || texture.Bounds().Dy() != outputBounds[3] || outputBounds[1] != 15 {
		t.Fatalf("texture lost hidden pixels: %+v", outputBounds)
	}
	left := head.Transform.Translation[0] + iris.Transform.Translation[0] + iris.Mesh.Vertices[0] + float64(rev.Width)/2
	top := head.Transform.Translation[1] + iris.Transform.Translation[1] + iris.Mesh.Vertices[1] + float64(rev.Height)/2
	if left != float64(outputBounds[0]) || top != float64(outputBounds[1]) {
		t.Fatalf("cropped texture shifted to %v,%v", left, top)
	}
	pivot := report.Parts[1].Pivot
	if pivot == nil || *pivot != [2]float64{29, 26} || iris.Transform.Translation[1] != 26-41 {
		t.Fatalf("explicit pivot missing from mesh and report: %v", pivot)
	}

	extension := file[endTexture:]
	if string(extension[:8]) != "EXT_SECT" || binary.BigEndian.Uint32(extension[8:12]) != 1 {
		t.Fatal("missing Session bindings")
	}
	nameEnd := 16 + int(binary.BigEndian.Uint32(extension[12:16]))
	if string(extension[16:nameEnd]) != "com.inochi2d.inochi-session.bindings" {
		t.Fatal("incorrect extension vendor key")
	}
	if len(extension)-nameEnd-4 != int(binary.BigEndian.Uint32(extension[nameEnd:nameEnd+4])) {
		t.Fatal("incorrect extension payload length")
	}
	var tracking []inochiSessionBinding
	if err := json.Unmarshal(extension[nameEnd+4:], &tracking); err != nil {
		t.Fatal(err)
	}
	if len(tracking) != 2 || tracking[0].ParameterID != payload.Parameters[1].ID ||
		tracking[0].Source != "eyeBlinkRight" || tracking[0].OutputRange != [2]float32{0, 1} ||
		tracking[1].ParameterID != payload.Parameters[2].ID || tracking[1].SourceType != "BoneRotRoll" ||
		tracking[1].Source != "Head" || tracking[1].OutputRange != [2]float32{-1, 1} {
		t.Fatalf("incorrect blink tracking mapping: %+v", tracking)
	}
	// Read raw PNG channels directly so the color check does not apply a
	// second alpha multiplication through color.Color.RGBA.
	raw := color.NRGBAModel.Convert(texture.At(0, 0)).(color.NRGBA)
	source, _, err := RenderMotionPart(t.Context(), rev, irisID)
	if err != nil {
		t.Fatal(err)
	}
	pixel := source.NRGBAAt(outputBounds[0], outputBounds[1])
	premultiply := func(c uint8) uint8 { return uint8((uint16(c)*uint16(pixel.A) + 127) / 255) }
	want := color.NRGBA{R: premultiply(pixel.R), G: premultiply(pixel.G), B: premultiply(pixel.B), A: pixel.A}
	if pixel.A == 0 || pixel.A == 255 || raw != want {
		t.Fatalf("translucent texture edge = %+v, want %+v (source %+v)", raw, want, pixel)
	}
}
