package inochi

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"math"
	"testing"
)

func buildExtractTestINP(t *testing.T, doc map[string]any, texPNGs [][]byte) *Model {
	t.Helper()
	payload, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal doc: %v", err)
	}
	var buf bytes.Buffer
	buf.WriteString("TRNSRTS\x00")
	buf.Write(binary.BigEndian.AppendUint32(nil, uint32(len(payload))))
	buf.Write(payload)
	buf.WriteString("TEX_SECT")
	buf.Write(binary.BigEndian.AppendUint32(nil, uint32(len(texPNGs))))
	for _, b := range texPNGs {
		buf.Write(binary.BigEndian.AppendUint32(nil, uint32(len(b))))
		buf.WriteByte(0)
		buf.Write(b)
	}
	m, err := Decode(buf.Bytes())
	if err != nil {
		t.Fatalf("decode test INP: %v", err)
	}
	return m
}

func encodePremulTestPNG(t *testing.T, img *image.NRGBA) []byte {
	t.Helper()
	b := img.Bounds()
	pm := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			c := img.NRGBAAt(b.Min.X+x, b.Min.Y+y)
			r := (int(c.R)*int(c.A) + 127) / 255
			g := (int(c.G)*int(c.A) + 127) / 255
			bl := (int(c.B)*int(c.A) + 127) / 255
			pm.SetNRGBA(x, y, color.NRGBA{R: uint8(r), G: uint8(g), B: uint8(bl), A: c.A})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, pm); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func TestExtractPartsUnpremultiplyAndCrop(t *testing.T) {
	// 40x40 image with a 10x10 semi-transparent warm peach square at [10..20, 12..22]
	src := image.NewNRGBA(image.Rect(0, 0, 40, 40))
	want := color.NRGBA{R: 250, G: 200, B: 180, A: 128}
	for y := 12; y < 22; y++ {
		for x := 10; x < 20; x++ {
			src.SetNRGBA(x, y, want)
		}
	}
	texBytes := encodePremulTestPNG(t, src)

	doc := map[string]any{
		"meta": map[string]any{"name": "TestPuppet", "version": "v0.8.6"},
		"nodes": map[string]any{
			"uuid": 100, "name": "Root", "type": "Node", "enabled": true, "zsort": 0,
			"transform": map[string]any{"trans": []float64{0, 0, 0}, "rot": []float64{0, 0, 0}, "scale": []float64{1, 1}},
			"children": []any{
				map[string]any{
					"uuid": 1, "name": "peach_patch", "type": "Part", "enabled": true, "zsort": -2,
					"opacity": 1.0, "blend_mode": "Normal", "textures": []uint32{0, ^uint32(0), ^uint32(0)},
					"transform": map[string]any{"trans": []float64{20, 30, 0}, "rot": []float64{0, 0, 0}, "scale": []float64{1, 1}},
					"mesh": map[string]any{
						"verts": []float64{-20, -20, -20, 20, 20, -20, 20, 20},
						"uvs":   []float64{0, 0, 0, 1, 1, 0, 1, 1},
					},
				},
			},
		},
		"param": []any{},
	}

	m := buildExtractTestINP(t, doc, [][]byte{texBytes})
	scene, err := m.ExtractParts(ExtractOptions{})
	if err != nil {
		t.Fatalf("ExtractParts: %v", err)
	}
	if len(scene.Parts) != 1 {
		t.Fatalf("got %d parts, want 1", len(scene.Parts))
	}
	p := scene.Parts[0]
	if p.Image.Bounds() != image.Rect(0, 0, 10, 10) {
		t.Fatalf("cropped image bounds = %v, want (0,0)-(10,10)", p.Image.Bounds())
	}
	got := p.Image.NRGBAAt(5, 5)
	if math.Abs(float64(got.R)-float64(want.R)) > 2 ||
		math.Abs(float64(got.G)-float64(want.G)) > 2 ||
		math.Abs(float64(got.B)-float64(want.B)) > 2 ||
		got.A != want.A {
		t.Fatalf("unpremultiplied pixel = %+v, want ~%+v", got, want)
	}
	// World rect should shift by crop (10..20, 12..22) relative to mesh (-20..20) + trans (20,30)
	// => X: 20 + (-20+10) = 10 .. 20, Y: 30 + (-20+12) = 22 .. 32
	wantRect := [4]float64{10, 22, 20, 32}
	for i := range 4 {
		if math.Abs(p.WorldRect[i]-wantRect[i]) > 0.01 {
			t.Fatalf("WorldRect[%d] = %v, want %v (full=%v)", i, p.WorldRect[i], wantRect[i], p.WorldRect)
		}
	}
}

func TestExtractPartsRestOpacityAndStageZoom(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			src.SetNRGBA(x, y, color.NRGBA{R: 100, G: 120, B: 200, A: 255})
		}
	}
	tex := encodePremulTestPNG(t, src)

	partNode := func(uuid uint32, name string, z float64, tx, ty float64) map[string]any {
		return map[string]any{
			"uuid": uuid, "name": name, "type": "Part", "enabled": true, "zsort": z,
			"opacity": 1.0, "blend_mode": "Normal", "textures": []uint32{0, ^uint32(0), ^uint32(0)},
			"transform": map[string]any{"trans": []float64{tx, ty, 0}, "rot": []float64{0, 0, 0}, "scale": []float64{1, 1}},
			"mesh": map[string]any{
				"verts": []float64{-200, -300, -200, 300, 200, -300, 200, 300},
				"uvs":   []float64{0, 0, 0, 1, 1, 0, 1, 1},
			},
		}
	}

	doc := map[string]any{
		"meta": map[string]any{"name": "StageTest", "version": "v0.8.6"},
		"nodes": map[string]any{
			"uuid": 999, "name": "Session Stage", "type": "Node", "enabled": true, "zsort": 0,
			"transform": map[string]any{"trans": []float64{0, 0, 0}, "rot": []float64{0, 0, 0}, "scale": []float64{2, 2}},
			"children": []any{
				map[string]any{
					"uuid": 998, "name": "Root", "type": "Node", "enabled": true, "zsort": 0,
					"transform": map[string]any{"trans": []float64{0, 0, 0}, "rot": []float64{0, 0, 0}, "scale": []float64{1, 1}},
					"children": []any{
						partNode(1, "front_visible", -10, 0, 0),
						partNode(2, "back_visible", 5, 0, 0),
						partNode(3, "swap_hidden_mul", -20, 0, 0),
						partNode(4, "swap_hidden_add", -25, 0, 0),
					},
				},
			},
		},
		"param": []any{
			map[string]any{
				"uuid": 500, "name": "Prop::Mul", "is_vec2": false,
				"min": []float64{0, 0}, "max": []float64{1, 0}, "defaults": []float64{0, 0},
				"axis_points": []any{[]float64{0, 1}, []float64{0}},
				"merge_mode":  "Multiplicative",
				"bindings": []any{
					map[string]any{
						"node": 3, "param_name": "opacity",
						"values": []any{[]float64{0}, []float64{1}},
						"isSet":  []any{[]bool{true}, []bool{true}},
					},
				},
			},
			map[string]any{
				"uuid": 501, "name": "Prop::Add", "is_vec2": false,
				"min": []float64{0, 0}, "max": []float64{1, 0}, "defaults": []float64{0, 0},
				"axis_points": []any{[]float64{0, 1}, []float64{0}},
				"merge_mode":  "Additive",
				"bindings": []any{
					map[string]any{
						"node": 4, "param_name": "opacity",
						"values": []any{[]float64{-1}, []float64{0}},
						"isSet":  []any{[]bool{true}, []bool{true}},
					},
				},
			},
			map[string]any{
				"uuid": 502, "name": "ZShift", "is_vec2": false,
				"min": []float64{0, 0}, "max": []float64{1, 0}, "defaults": []float64{0, 0},
				"axis_points": []any{[]float64{0, 1}, []float64{0}},
				"merge_mode":  "Additive",
				"bindings": []any{
					map[string]any{
						"node": 2, "param_name": "zSort",
						"values": []any{[]float64{-30}, []float64{0}},
						"isSet":  []any{[]bool{true}, []bool{true}},
					},
				},
			},
		},
	}

	m := buildExtractTestINP(t, doc, [][]byte{tex})
	scene, err := m.ExtractParts(ExtractOptions{})
	if err != nil {
		t.Fatalf("ExtractParts: %v", err)
	}
	if scene.StageZoom != 2 {
		t.Fatalf("StageZoom = %v, want 2", scene.StageZoom)
	}
	byName := map[string]ExtractedPart{}
	for _, p := range scene.Parts {
		byName[p.Name] = p
	}
	if byName["swap_hidden_mul"].RestOpacity != 0 {
		t.Fatalf("swap_hidden_mul RestOpacity = %v, want 0", byName["swap_hidden_mul"].RestOpacity)
	}
	if byName["swap_hidden_add"].RestOpacity != 0 {
		t.Fatalf("swap_hidden_add RestOpacity = %v, want 0", byName["swap_hidden_add"].RestOpacity)
	}
	if byName["back_visible"].RestZSort != -25 {
		t.Fatalf("back_visible RestZSort = %v, want -25", byName["back_visible"].RestZSort)
	}
	// front_visible has z=-10, back_visible has rest z=-25 => front_visible draws first (behind)
	frontIdx, backIdx := -1, -1
	for i, p := range scene.Parts {
		if p.Name == "front_visible" {
			frontIdx = i
		}
		if p.Name == "back_visible" {
			backIdx = i
		}
	}
	if frontIdx >= backIdx {
		t.Fatalf("expected front_visible (z=-10) before back_visible (rest z=-25), got %d vs %d", frontIdx, backIdx)
	}

	// Pre-stage bounds are [-200..200, -300..300] => canvas 200x300 at scale 2.
	if sc := AutoDetectRasterScale(scene, 200, 300); sc != 2 {
		t.Fatalf("AutoDetectRasterScale = %d, want 2", sc)
	}
	if sc := AutoDetectRasterScale(scene, 400, 600); sc != 1 {
		t.Fatalf("AutoDetectRasterScale = %d, want 1", sc)
	}
}

func TestExtractPartsCumulativeZSort(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			src.SetNRGBA(x, y, color.NRGBA{R: 255, G: 0, B: 0, A: 255})
		}
	}
	tex := encodePremulTestPNG(t, src)
	partNode := func(uuid uint32, name string, z float64) map[string]any {
		return map[string]any{
			"uuid": uuid, "name": name, "type": "Part", "enabled": true, "zsort": z,
			"opacity": 1.0, "blend_mode": "Normal", "textures": []uint32{0, ^uint32(0), ^uint32(0)},
			"transform": map[string]any{"trans": []float64{0, 0, 0}, "rot": []float64{0, 0, 0}, "scale": []float64{1, 1}},
			"mesh": map[string]any{
				"verts": []float64{-4, -4, -4, 4, 4, -4, 4, 4},
				"uvs":   []float64{0, 0, 0, 1, 1, 0, 1, 1},
			},
		}
	}
	doc := map[string]any{
		"meta": map[string]any{"name": "CumZ", "version": "v0.8.6"},
		"nodes": map[string]any{
			"uuid": 100, "name": "Root", "type": "Node", "enabled": true, "zsort": 0,
			"transform": map[string]any{"trans": []float64{0, 0, 0}, "rot": []float64{0, 0, 0}, "scale": []float64{1, 1}},
			"children": []any{
				partNode(1, "mid_sibling", -10),
				map[string]any{
					"uuid": 200, "name": "FrontGroup", "type": "Node", "enabled": true, "zsort": -50,
					"transform": map[string]any{"trans": []float64{0, 0, 0}, "rot": []float64{0, 0, 0}, "scale": []float64{1, 1}},
					"children":  []any{partNode(2, "nested_front", -1)},
				},
			},
		},
		"param": []any{},
	}
	m := buildExtractTestINP(t, doc, [][]byte{tex})
	scene, err := m.ExtractParts(ExtractOptions{})
	if err != nil {
		t.Fatalf("ExtractParts: %v", err)
	}
	if len(scene.Parts) != 2 {
		t.Fatalf("got %d parts, want 2", len(scene.Parts))
	}
	// mid_sibling (-10) must be drawn before nested_front (-51).
	if scene.Parts[0].Name != "mid_sibling" || scene.Parts[1].Name != "nested_front" {
		t.Fatalf("unexpected z-order: %+v", []string{scene.Parts[0].Name, scene.Parts[1].Name})
	}
	if scene.Parts[1].RestZSort != -51 {
		t.Fatalf("nested_front RestZSort = %v, want -51", scene.Parts[1].RestZSort)
	}
}
