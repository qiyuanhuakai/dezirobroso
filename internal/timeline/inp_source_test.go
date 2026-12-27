package timeline

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"dezirobroso/internal/pilot"
)

func encodeSolidPNG(t *testing.T, w, h int, c color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode PNG: %v", err)
	}
	return buf.Bytes()
}

func encodeCustomPNG(t *testing.T, img *image.NRGBA) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode PNG: %v", err)
	}
	return buf.Bytes()
}

func buildSyntheticINP(t *testing.T, payload map[string]any, textures [][]byte) []byte {
	t.Helper()
	metaBytes, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal INP JSON: %v", err)
	}
	var buf bytes.Buffer
	buf.WriteString("TRNSRTS\x00")
	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(metaBytes)))
	buf.Write(lenBuf[:])
	buf.Write(metaBytes)
	buf.WriteString("TEX_SECT")
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(textures)))
	buf.Write(lenBuf[:])
	for _, tex := range textures {
		binary.BigEndian.PutUint32(lenBuf[:], uint32(len(tex)))
		buf.Write(lenBuf[:])
		buf.WriteByte(0) // PNG
		buf.Write(tex)
	}
	return buf.Bytes()
}

func makeINPPartNode(uuid uint32, name string, texIdx uint32, zsort float64, opacity float64, tx, ty float64, w, h float64, masks []map[string]any) map[string]any {
	hw, hh := w/2, h/2
	node := map[string]any{
		"uuid":          uuid,
		"name":          name,
		"type":          "Part",
		"enabled":       true,
		"zsort":         zsort,
		"transform":     map[string]any{"trans": []float64{tx, ty, 0}, "rot": []float64{0, 0, 0}, "scale": []float64{1, 1}},
		"lockToRoot":    false,
		"textures":      []uint32{texIdx, 4294967295, 4294967295},
		"blend_mode":    "Normal",
		"tint":          []float64{1, 1, 1},
		"screenTint":    []float64{0, 0, 0},
		"opacity":       opacity,
		"mesh": map[string]any{
			"verts":   []float64{-hw, -hh, hw, -hh, hw, hh, -hw, hh},
			"uvs":     []float64{0, 0, 1, 0, 1, 1, 0, 1},
			"indices": []int{0, 1, 2, 0, 2, 3},
			"origin":  []float64{0, 0},
		},
	}
	if len(masks) > 0 {
		node["masks"] = masks
		node["mask_threshold"] = 0.5
	}
	return node
}

func TestLoadINPProjectMasksVariantsAndExplode(t *testing.T) {
	// Texture 0: base body (blue)
	texBody := encodeSolidPNG(t, 80, 120, color.NRGBA{R: 60, G: 110, B: 200, A: 255})
	// Texture 1: face (skin)
	texFace := encodeSolidPNG(t, 60, 60, color.NRGBA{R: 245, G: 215, B: 195, A: 255})
	// Texture 2: left-half mask shape (opaque on left half, transparent on right)
	maskImg := image.NewNRGBA(image.Rect(0, 0, 60, 60))
	for y := 0; y < 60; y++ {
		for x := 0; x < 30; x++ {
			maskImg.SetNRGBA(x, y, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
		}
	}
	texMask := encodeCustomPNG(t, maskImg)
	// Texture 3: blush overlay (red) - clipped by Mask to left half
	texBlush := encodeSolidPNG(t, 60, 60, color.NRGBA{R: 230, G: 90, B: 100, A: 255})
	// Texture 4: dodge highlight (yellow) - punched out on left half by DodgeMask
	texDodge := encodeSolidPNG(t, 60, 60, color.NRGBA{R: 250, G: 230, B: 90, A: 255})
	// Texture 5: outfit A (spring green)
	texOutfitA := encodeSolidPNG(t, 70, 90, color.NRGBA{R: 120, G: 200, B: 130, A: 255})
	// Texture 6: outfit B (summer coral)
	texOutfitB := encodeSolidPNG(t, 70, 90, color.NRGBA{R: 235, G: 120, B: 110, A: 255})
	// Texture 7: default hand
	texHand := encodeSolidPNG(t, 30, 30, color.NRGBA{R: 240, G: 210, B: 190, A: 255})
	// Texture 8: sword hand + blade
	texSword := encodeSolidPNG(t, 40, 100, color.NRGBA{R: 190, G: 210, B: 230, A: 255})

	maskSource := makeINPPartNode(10, "mask_source", 2, 10, 0.0, 0, -30, 60, 60, nil)
	body := makeINPPartNode(1, "body_base", 0, 50, 1.0, 0, 20, 80, 120, nil)
	face := makeINPPartNode(2, "face_base", 1, 20, 1.0, 0, -30, 60, 60, nil)
	blush := makeINPPartNode(3, "face_blush", 3, 15, 1.0, 0, -30, 60, 60, []map[string]any{
		{"source": 10, "mode": "Mask"},
	})
	dodge := makeINPPartNode(4, "face_dodge", 4, 14, 1.0, 0, -30, 60, 60, []map[string]any{
		{"source": 10, "mode": "DodgeMask"},
	})
	outfitA := makeINPPartNode(5, "outfit_spring", 5, 30, 1.0, 0, 25, 70, 90, nil)
	outfitB := makeINPPartNode(6, "outfit_summer", 6, 30, 1.0, 0, 25, 70, 90, nil)
	handDef := makeINPPartNode(7, "hand_default", 7, 12, 1.0, 40, 10, 30, 30, nil)
	swordProp := makeINPPartNode(8, "prop_sword", 8, 5, 1.0, 45, -10, 40, 100, nil)

	children := []any{body, outfitA, outfitB, face, maskSource, blush, dodge, handDef, swordProp}
	outfitBindings := []any{
		map[string]any{"node": 5, "param_name": "opacity", "values": [][]float64{{1}, {0}, {0}}, "interpolate_mode": "Nearest"},
		map[string]any{"node": 6, "param_name": "opacity", "values": [][]float64{{0}, {0}, {1}}, "interpolate_mode": "Nearest"},
	}
	textures := [][]byte{texBody, texFace, texMask, texBlush, texDodge, texOutfitA, texOutfitB, texHand, texSword}
	// Add 14 tiny outfit-switchable accessories (3 outfits, >=15 opacity bindings) matching real puppets.
	for i := 0; i < 14; i++ {
		uid := uint32(30 + i)
		texIdx := uint32(len(textures))
		textures = append(textures, encodeSolidPNG(t, 12, 12, color.NRGBA{R: uint8(100 + i*8), G: 180, B: 140, A: 255}))
		children = append(children, makeINPPartNode(uid, "petal_acc_"+string(rune('a'+i)), texIdx, float64(28-i%3), 1.0, 0, 20, 12, 12, nil))
		outfitBindings = append(outfitBindings, map[string]any{
			"node": uid, "param_name": "opacity", "values": [][]float64{{0}, {1}, {0}}, "interpolate_mode": "Nearest",
		})
	}

	payload := map[string]any{
		"meta": map[string]any{"name": "TestPuppet", "version": "1.0"},
		"nodes": map[string]any{
			"uuid":      100,
			"name":      "Root",
			"type":      "Node",
			"enabled":   true,
			"zsort":     0,
			"transform": map[string]any{"trans": []float64{0, 0, 0}, "rot": []float64{0, 0, 0}, "scale": []float64{1, 1}},
			"children":  children,
		},
		"param": []any{
			map[string]any{
				"uuid":        201,
				"name":        "衣装切换",
				"is_vec2":     false,
				"min":         []float64{0, 0},
				"max":         []float64{1, 0},
				"defaults":    []float64{0, 0},
				"axis_points": []any{[]float64{0, 0.5, 1}, []float64{0}},
				"bindings":    outfitBindings,
			},
			map[string]any{
				"uuid":        202,
				"name":        "Prop::Sword",
				"is_vec2":     false,
				"min":         []float64{0, 0},
				"max":         []float64{1, 0},
				"defaults":    []float64{0, 0},
				"axis_points": []any{[]float64{0, 1}, []float64{0}},
				"bindings": []any{
					map[string]any{"node": 7, "param_name": "opacity", "values": [][]float64{{1}, {0}}, "interpolate_mode": "Nearest"},
					map[string]any{"node": 8, "param_name": "opacity", "values": [][]float64{{0}, {1}}, "interpolate_mode": "Nearest"},
				},
			},
		},
	}

	raw := buildSyntheticINP(t, payload, textures)
	inpPath := filepath.Join(t.TempDir(), "synthetic.inp")
	if err := os.WriteFile(inpPath, raw, 0644); err != nil {
		t.Fatalf("write synthetic INP: %v", err)
	}

	ctx := context.Background()
	proj, err := LoadProject(ctx, inpPath)
	if err != nil {
		t.Fatalf("LoadProject(.inp): %v", err)
	}
	if proj == nil || len(proj.Revisions) == 0 {
		t.Fatalf("expected non-nil project and revisions")
	}
	rev := &proj.Revisions[0]

	// Verify descending zsort order: body_base (50) must appear before face_base (20) and prop_sword (5).
	idxOf := func(id string) int {
		for i, l := range rev.Layers {
			if l.ID == id {
				return i
			}
		}
		return -1
	}
	if idxOf("body_base") >= idxOf("face_base") || idxOf("face_base") >= idxOf("prop_sword") {
		t.Fatalf("unexpected z-order indices: body=%d face=%d sword=%d", idxOf("body_base"), idxOf("face_base"), idxOf("prop_sword"))
	}

	// Verify Mask and DodgeMask static alpha baking in frozen layer bitmaps.
	layerImgByID := func(id string) *image.NRGBA {
		for _, l := range rev.Layers {
			if l.ID == id {
				if len(l.Marks) == 0 || l.Marks[0].Image == nil {
					t.Fatalf("layer %s missing raster image mark", id)
				}
				rawPNG, err := base64.StdEncoding.DecodeString(l.Marks[0].Image.DataBase64)
				if err != nil {
					t.Fatalf("decode base64 for %s: %v", id, err)
				}
				decoded, err := png.Decode(bytes.NewReader(rawPNG))
				if err != nil {
					t.Fatalf("decode PNG for %s: %v", id, err)
				}
				return toNRGBA(decoded)
			}
		}
		t.Fatalf("missing layer %s", id)
		return nil
	}
	blushImg := layerImgByID("face_blush")
	dodgeImg := layerImgByID("face_dodge")
	cx := blushImg.Bounds().Dx() / 2
	blushLeft, blushRight := 0, 0
	dodgeLeft, dodgeRight := 0, 0
	for y := blushImg.Bounds().Min.Y; y < blushImg.Bounds().Max.Y; y++ {
		for x := blushImg.Bounds().Min.X; x < blushImg.Bounds().Max.X; x++ {
			if blushImg.NRGBAAt(x, y).A > 128 {
				if x < cx {
					blushLeft++
				} else {
					blushRight++
				}
			}
			if dodgeImg.NRGBAAt(x, y).A > 128 {
				if x < cx {
					dodgeLeft++
				} else {
					dodgeRight++
				}
			}
		}
	}
	if blushLeft == 0 || blushRight != 0 {
		t.Fatalf("Mask failed: blush opaque pixels left=%d right=%d (want left>0, right=0)", blushLeft, blushRight)
	}
	if dodgeRight == 0 || dodgeLeft != 0 {
		t.Fatalf("DodgeMask failed: dodge opaque pixels left=%d right=%d (want left=0, right>0)", dodgeLeft, dodgeRight)
	}

	// Verify VariantSwaps & VariantOrder contain outfit and sword slots.
	if len(proj.VariantOrder) == 0 {
		t.Fatalf("expected non-empty VariantOrder")
	}
	foundOutfit, foundSword := false, false
	for _, slot := range proj.VariantOrder {
		if slices.Contains(proj.VariantSwaps[slot], "outfit_spring") {
			foundOutfit = true
		}
		if slices.Contains(proj.VariantSwaps[slot], "hand_default") {
			foundSword = true
		}
	}
	if !foundOutfit {
		t.Fatalf("expected outfit swap to hide outfit_spring, got swaps=%v order=%v", proj.VariantSwaps, proj.VariantOrder)
	}
	if !foundSword {
		t.Fatalf("expected sword prop swap to hide hand_default, got swaps=%v order=%v", proj.VariantSwaps, proj.VariantOrder)
	}

	// Compose with variants, layer panel, and 2.5D sweep explode, then render viewport frames.
	tl, err := Compose(*rev, proj.ProjectID, ComposeOptions{
		RevisionID:      rev.ID,
		DurationMS:      8000,
		IncludeVariants: true,
		LayerPanel:      &LayerPanelConfig{Enabled: true, Theme: "light", Title: "Test Model"},
		Explode:         &ExplodeConfig{DurationMS: 4000, Style: ExplodeStyleSweep},
		VariantSwaps:    proj.VariantSwaps,
		VariantShows:    proj.VariantShows,
		VariantLabels:   proj.VariantLabels,
		VariantOrder:    proj.VariantOrder,
	})
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	// Verify illustrated parts decompose into [Base, Lineart, Shade] marks in compositing order.
	for _, l := range rev.Layers {
		if l.ID == "body_base" || l.ID == "outfit_spring" {
			if len(l.Marks) != 3 {
				t.Fatalf("expected illustrated part %s to decompose into 3 marks [base, line, shade], got %d", l.ID, len(l.Marks))
			}
			if l.Marks[0].Stage != pilot.Base || l.Marks[1].Stage != pilot.Lineart || l.Marks[2].Stage != pilot.Shade {
				t.Fatalf("unexpected mark stages on %s: %s, %s, %s", l.ID, l.Marks[0].Stage, l.Marks[1].Stage, l.Marks[2].Stage)
			}
		}
	}

	// Verify Stage ordering: Lineart (structure/lineart) strictly precedes Base, which precedes Shade.
	var maxLineEnd, minBaseStart, maxBaseEnd, minShadeStart int64 = -1, 1 << 62, -1, 1 << 62
	for _, ev := range tl.Events {
		switch ev.StageID {
		case "structure", "lineart":
			if ev.EndMS > maxLineEnd {
				maxLineEnd = ev.EndMS
			}
		case "base_fills":
			if ev.StartMS < minBaseStart {
				minBaseStart = ev.StartMS
			}
			if ev.EndMS > maxBaseEnd {
				maxBaseEnd = ev.EndMS
			}
		case "shadows":
			if ev.StartMS < minShadeStart {
				minShadeStart = ev.StartMS
			}
		}
	}
	if maxLineEnd >= 0 && minBaseStart < 1<<62 && minBaseStart < maxLineEnd {
		t.Fatalf("expected base_fills (%d) to start at/after lineart ends (%d)", minBaseStart, maxLineEnd)
	}
	if maxBaseEnd >= 0 && minShadeStart < 1<<62 && minShadeStart < maxBaseEnd {
		t.Fatalf("expected shadows (%d) to start at/after base_fills ends (%d)", minShadeStart, maxBaseEnd)
	}

	eng, err := NewPlaybackEngine(proj, tl, PlaybackOptions{Scale: 1})
	if err != nil {
		t.Fatalf("NewPlaybackEngine: %v", err)
	}
	matte := color.NRGBA{R: 247, G: 242, B: 230, A: 255}
	for _, ts := range []int64{0, 2500, 6500, tl.PaintEndMS() + 1500, tl.TotalDurationMS} {
		img, _, err := eng.RenderViewportAt(ctx, ts, 960, 540, matte)
		if err != nil {
			t.Fatalf("RenderViewportAt(%d): %v", ts, err)
		}
		if img.Bounds().Dx() != 960 || img.Bounds().Dy() != 540 {
			t.Fatalf("unexpected viewport size %v at %d", img.Bounds(), ts)
		}
	}
}

func TestLoadINPUnpremultiplyAndParamOpacity(t *testing.T) {
	// Premultiplied shadow texture: (51, 41, 46, 68) represents straight RGB ~(191, 154, 173).
	texShadow := encodeSolidPNG(t, 24, 24, color.NRGBA{R: 51, G: 41, B: 46, A: 68})
	shadow := makeINPPartNode(1, "pleat_shadow", 0, 10, 1.0, 0, 0, 24, 24, nil)
	payload := map[string]any{
		"meta": map[string]any{"name": "PremulTest", "version": "1.0"},
		"nodes": map[string]any{
			"uuid":      100,
			"name":      "Root",
			"type":      "Node",
			"enabled":   true,
			"zsort":     0,
			"transform": map[string]any{"trans": []float64{0, 0, 0}, "rot": []float64{0, 0, 0}, "scale": []float64{1, 1}},
			"children":  []any{shadow},
		},
		"param": []any{
			map[string]any{
				"uuid":        201,
				"name":        "ClothRipple",
				"is_vec2":     false,
				"min":         []float64{-1, 0},
				"max":         []float64{1, 0},
				"defaults":    []float64{0, 0},
				"axis_points": []any{[]float64{0, 0.5, 1}, []float64{0}},
				"bindings": []any{
					map[string]any{"node": 1, "param_name": "opacity", "values": [][]float64{{0.25}, {0.55}, {0.85}}, "interpolate_mode": "Linear"},
				},
			},
		},
	}
	raw := buildSyntheticINP(t, payload, [][]byte{texShadow})
	inpPath := filepath.Join(t.TempDir(), "premul.inp")
	if err := os.WriteFile(inpPath, raw, 0644); err != nil {
		t.Fatalf("write premul INP: %v", err)
	}
	proj, err := LoadProject(context.Background(), inpPath)
	if err != nil {
		t.Fatalf("LoadProject: %v", err)
	}
	layer := proj.Revisions[0].Layers[0]
	mark := layer.Marks[0]
	if mark.Opacity == nil {
		t.Fatalf("expected param-evaluated opacity (~0.55) to be preserved on Mark.Opacity")
	}
	gotOp := float64(*mark.Opacity) / 65535.0
	if gotOp < 0.50 || gotOp > 0.60 {
		t.Fatalf("expected Mark.Opacity near 0.55 (at ClothRipple default 0 -> norm 0.5), got %.3f", gotOp)
	}
	rawPNG, err := base64.StdEncoding.DecodeString(mark.Image.DataBase64)
	if err != nil {
		t.Fatalf("decode base64: %v", err)
	}
	decoded, err := png.Decode(bytes.NewReader(rawPNG))
	if err != nil {
		t.Fatalf("decode PNG: %v", err)
	}
	px := toNRGBA(decoded).NRGBAAt(12, 12)
	if px.R < 180 || px.A != 68 {
		t.Fatalf("expected unpremultiplied pixel R>=180, A=68, got %+v", px)
	}
}

func TestLoadINPSubUVMeshSplit(t *testing.T) {
	// Shared 40x80 texture: top half (y<40) solid red, bottom half (y>=40) solid blue.
	shared := image.NewNRGBA(image.Rect(0, 0, 40, 80))
	for y := range 80 {
		c := color.NRGBA{R: 220, G: 40, B: 50, A: 255}
		if y >= 40 {
			c = color.NRGBA{R: 40, G: 90, B: 230, A: 255}
		}
		for x := range 40 {
			shared.SetNRGBA(x, y, c)
		}
	}
	texBytes := encodeCustomPNG(t, shared)

	shoulder := map[string]any{
		"uuid":       1,
		"name":       "sleeve_shoulder",
		"type":       "Part",
		"enabled":    true,
		"zsort":      20.0,
		"transform":  map[string]any{"trans": []float64{0, 0, 0}, "rot": []float64{0, 0, 0}, "scale": []float64{1, 1}},
		"textures":   []uint32{0, 4294967295, 4294967295},
		"blend_mode": "Normal",
		"opacity":    1.0,
		"mesh": map[string]any{
			"verts":   []float64{-20, -40, 20, -40, 20, 0, -20, 0},
			"uvs":     []float64{0, 0, 1, 0, 1, 0.5, 0, 0.5},
			"indices": []int{0, 1, 2, 0, 2, 3},
			"origin":  []float64{0, 0},
		},
	}
	lower := map[string]any{
		"uuid":       2,
		"name":       "sleeve_lower",
		"type":       "Part",
		"enabled":    true,
		"zsort":      10.0,
		"transform":  map[string]any{"trans": []float64{0, 0, 0}, "rot": []float64{0, 0, 0}, "scale": []float64{1, 1}},
		"textures":   []uint32{0, 4294967295, 4294967295},
		"blend_mode": "Normal",
		"opacity":    1.0,
		"mesh": map[string]any{
			"verts":   []float64{-20, 0, 20, 0, 20, 40, -20, 40},
			"uvs":     []float64{0, 0.5, 1, 0.5, 1, 1.0, 0, 1.0},
			"indices": []int{0, 1, 2, 0, 2, 3},
			"origin":  []float64{0, 0},
		},
	}
	payload := map[string]any{
		"meta": map[string]any{"name": "SubUVTest", "version": "1.0"},
		"nodes": map[string]any{
			"uuid":      100,
			"name":      "Root",
			"type":      "Node",
			"enabled":   true,
			"zsort":     0,
			"transform": map[string]any{"trans": []float64{0, 0, 0}, "rot": []float64{0, 0, 0}, "scale": []float64{1, 1}},
			"children":  []any{shoulder, lower},
		},
	}
	raw := buildSyntheticINP(t, payload, [][]byte{texBytes})
	inpPath := filepath.Join(t.TempDir(), "subuv.inp")
	if err := os.WriteFile(inpPath, raw, 0644); err != nil {
		t.Fatalf("write subuv INP: %v", err)
	}
	proj, err := LoadProject(context.Background(), inpPath)
	if err != nil {
		t.Fatalf("LoadProject: %v", err)
	}

	sampleLayerShade := func(id string) color.NRGBA {
		for _, l := range proj.Revisions[0].Layers {
			if l.ID == id {
				// Last mark is the exact original/rasterized Shade mark.
				m := l.Marks[len(l.Marks)-1]
				pngBytes, err := base64.StdEncoding.DecodeString(m.Image.DataBase64)
				if err != nil {
					t.Fatalf("decode %s: %v", id, err)
				}
				img, err := png.Decode(bytes.NewReader(pngBytes))
				if err != nil {
					t.Fatalf("png decode %s: %v", id, err)
				}
				nrgba := toNRGBA(img)
				return nrgba.NRGBAAt(nrgba.Rect.Dx()/2, nrgba.Rect.Dy()/2)
			}
		}
		t.Fatalf("missing layer %s", id)
		return color.NRGBA{}
	}
	shC := sampleLayerShade("sleeve_shoulder")
	loC := sampleLayerShade("sleeve_lower")
	if shC.R < 180 || shC.B > 80 {
		t.Fatalf("expected sleeve_shoulder pure red from UV v=0..0.5, got %+v", shC)
	}
	if loC.B < 180 || loC.R > 80 {
		t.Fatalf("expected sleeve_lower pure blue from UV v=0.5..1.0, got %+v", loC)
	}
}
