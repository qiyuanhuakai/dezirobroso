package outfitpacker

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"testing"
)

func makeTestPNG(t *testing.T, w, h int, rect image.Rectangle, c color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		for x := rect.Min.X; x < rect.Max.X; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func makeTestINP(t *testing.T, doc map[string]any, textures []inpTexture, extSect []byte) []byte {
	t.Helper()
	b, err := encodeINPBytes(&parsedINP{
		Doc:      doc,
		Textures: textures,
		ExtSect:  extSect,
	})
	if err != nil {
		t.Fatalf("encodeINPBytes: %v", err)
	}
	return b
}

func quadMesh(u0, v0, u1, v1 float64) map[string]any {
	return map[string]any{
		"verts":   []float64{-10, -10, 10, -10, 10, 10, -10, 10},
		"uvs":     []float64{u0, v0, u1, v0, u1, v1, u0, v1},
		"indices": []int{0, 1, 2, 0, 2, 3},
	}
}

func TestMergeINPBytes_ThreeOutfits(t *testing.T) {
	headPNG := makeTestPNG(t, 32, 32, image.Rect(4, 4, 28, 28), color.NRGBA{255, 220, 200, 255})
	hairPNG := makeTestPNG(t, 32, 32, image.Rect(2, 2, 30, 30), color.NRGBA{40, 60, 180, 255})
	thumbPNG := makeTestPNG(t, 16, 16, image.Rect(0, 0, 16, 16), color.NRGBA{10, 20, 30, 255})
	baseDressPNG := makeTestPNG(t, 32, 32, image.Rect(4, 4, 28, 28), color.NRGBA{200, 40, 60, 255})
	summerTopPNG := makeTestPNG(t, 32, 32, image.Rect(4, 4, 28, 28), color.NRGBA{40, 200, 120, 255})
	winterCoatPNG := makeTestPNG(t, 32, 32, image.Rect(4, 4, 28, 28), color.NRGBA{100, 100, 220, 255})

	extPayload := []byte("EXT_SECT\x00\x00\x00\x01TEST")

	buildOutfit := func(dressName string, dressPNG []byte, includeThumb bool, withPhysics bool) []byte {
		textures := []inpTexture{
			{Encoding: 0, Data: headPNG},
			{Encoding: 0, Data: hairPNG},
			{Encoding: 0, Data: dressPNG},
		}
		meta := map[string]any{"name": dressName}
		if includeThumb {
			textures = append(textures, inpTexture{Encoding: 0, Data: thumbPNG})
			meta["thumbnailId"] = uint64(3)
		}
		// Intentionally reuse identical UUIDs across all three outfits to test collision-free remapping.
		children := []any{
			map[string]any{
				"uuid":     uint64(10),
				"name":     "head",
				"type":     "Part",
				"textures": []uint64{0, unusedTextureSlot, unusedTextureSlot},
				"mesh":     quadMesh(0, 0, 1, 1),
			},
			map[string]any{
				"uuid":     uint64(11),
				"name":     "rear-hair",
				"type":     "Part",
				"textures": []uint64{1, unusedTextureSlot, unusedTextureSlot},
				"mesh":     quadMesh(0, 0, 1, 1),
			},
			map[string]any{
				"uuid":     uint64(12),
				"name":     dressName,
				"type":     "Part",
				"textures": []uint64{2, unusedTextureSlot, unusedTextureSlot},
				"mesh":     quadMesh(0, 0, 1, 1),
				"masks": []any{
					map[string]any{"source": uint64(10), "mode": "Mask"},
				},
			},
		}
		params := []any{
			map[string]any{
				"uuid":        uint64(100),
				"name":        dressName + "::Sway",
				"is_vec2":     false,
				"min":         []float64{-1, 0},
				"max":         []float64{1, 0},
				"defaults":    []float64{0, 0},
				"axis_points": [][]float64{{0, 1}, {0}},
				"bindings": []any{
					map[string]any{
						"node":             uint64(12),
						"param_name":       "opacity",
						"values":           [][]float64{{1}, {1}},
						"isSet":            [][]bool{{true}, {true}},
						"interpolate_mode": "Linear",
					},
				},
			},
		}
		if withPhysics {
			children = append(children, map[string]any{
				"uuid":  uint64(20),
				"name":  "ClothPhys",
				"type":  "SimplePhysics",
				"param": uint64(100),
			})
		}
		doc := map[string]any{
			"meta":  meta,
			"nodes": map[string]any{"uuid": uint64(1), "name": "Root", "type": "Node", "children": children},
			"param": params,
		}
		var ext []byte
		if includeThumb {
			ext = extPayload
		}
		return makeTestINP(t, doc, textures, ext)
	}

	inputs := []NamedINP{
		{Name: "Base", Data: buildOutfit("base-dress", baseDressPNG, true, true)},
		{Name: "Summer", Data: buildOutfit("summer-top", summerTopPNG, false, true)},
		{Name: "Winter", Data: buildOutfit("winter-coat", winterCoatPNG, false, false)},
	}

	merged, report, err := MergeINPBytes(inputs, DefaultOptions())
	if err != nil {
		t.Fatalf("MergeINPBytes failed: %v", err)
	}

	if report.OutfitCount != 3 {
		t.Fatalf("OutfitCount=%d, want 3", report.OutfitCount)
	}
	if report.DeduplicatedParts != 4 {
		t.Fatalf("DeduplicatedParts=%d, want 4 (head & rear-hair from Summer and Winter)", report.DeduplicatedParts)
	}
	if report.OutputPartCount != 5 {
		t.Fatalf("OutputPartCount=%d, want 5", report.OutputPartCount)
	}
	if report.TextureSavingsRatio <= 0 || report.VertexSavingsRatio <= 0 {
		t.Fatalf("expected positive savings ratios, got tex=%v vert=%v", report.TextureSavingsRatio, report.VertexSavingsRatio)
	}

	// Verify binary roundtrip.
	parsed, err := parseINPBytes(merged)
	if err != nil {
		t.Fatalf("parse merged inp failed: %v", err)
	}
	// Total input textures: 4 + 3 + 3 = 10 -> deduplicated to 6 (head, hair, baseDress, thumb, summerTop, winterCoat).
	if len(parsed.Textures) != 6 {
		t.Fatalf("got %d textures in merged pool, want 6", len(parsed.Textures))
	}
	if !bytes.Equal(parsed.ExtSect, extPayload) {
		t.Fatalf("EXT_SECT mismatch: got %q, want %q", parsed.ExtSect, extPayload)
	}

	// Collect all node & param UUIDs and ensure zero collisions.
	nodeUUIDs := make(map[uint64]string)
	paramUUIDs := make(map[uint64]string)
	groupUUIDs := make(map[string]uint64)
	var physNodes []map[string]any
	var maskSources []uint64
	var walk func(n map[string]any)
	walk = func(n map[string]any) {
		u, ok := jsonUint64(n["uuid"])
		if !ok || u == 0 || u > maxINPUUID {
			t.Fatalf("invalid node uuid on %q: %v", jsonString(n["name"]), n["uuid"])
		}
		if prev, dup := nodeUUIDs[u]; dup {
			t.Fatalf("duplicate node UUID %d shared by %q and %q", u, prev, jsonString(n["name"]))
		}
		nodeUUIDs[u] = jsonString(n["name"])
		if jsonString(n["type"]) == "Composite" {
			groupUUIDs[jsonString(n["name"])] = u
		}
		if jsonString(n["type"]) == "SimplePhysics" {
			physNodes = append(physNodes, n)
		}
		for _, mv := range jsonSlice(n["masks"]) {
			if mm := jsonMap(mv); mm != nil {
				if su, ok := jsonUint64(mm["source"]); ok {
					maskSources = append(maskSources, su)
				}
			}
		}
		for _, sv := range jsonSlice(n["textures"]) {
			tu, ok := jsonUint64(sv)
			if ok && tu != unusedTextureSlot && int(tu) >= len(parsed.Textures) {
				t.Fatalf("node %q references out-of-range texture index %d (count=%d)", jsonString(n["name"]), tu, len(parsed.Textures))
			}
		}
		for _, ch := range jsonSlice(n["children"]) {
			if cm := jsonMap(ch); cm != nil {
				walk(cm)
			}
		}
	}
	walk(jsonMap(parsed.Doc["nodes"]))

	var switchParam map[string]any
	for _, pv := range jsonSlice(parsed.Doc["param"]) {
		pm := jsonMap(pv)
		u, ok := jsonUint64(pm["uuid"])
		if !ok || u == 0 || u > maxINPUUID {
			t.Fatalf("invalid param uuid on %q: %v", jsonString(pm["name"]), pm["uuid"])
		}
		if prev, dup := nodeUUIDs[u]; dup {
			t.Fatalf("param %q UUID %d collides with node %q", jsonString(pm["name"]), u, prev)
		}
		if prev, dup := paramUUIDs[u]; dup {
			t.Fatalf("duplicate param UUID %d shared by %q and %q", u, prev, jsonString(pm["name"]))
		}
		paramUUIDs[u] = jsonString(pm["name"])
		if jsonString(pm["name"]) == "Outfit::Select" {
			switchParam = pm
		}
		for _, bv := range jsonSlice(pm["bindings"]) {
			bm := jsonMap(bv)
			nu, ok := jsonUint64(bm["node"])
			if !ok {
				t.Fatalf("binding on param %q missing node uuid", jsonString(pm["name"]))
			}
			if _, exists := nodeUUIDs[nu]; !exists {
				t.Fatalf("binding on param %q references missing node UUID %d", jsonString(pm["name"]), nu)
			}
		}
	}

	// Verify SimplePhysics.param and masks[].source resolve cleanly.
	if len(physNodes) != 2 {
		t.Fatalf("expected 2 SimplePhysics nodes, got %d", len(physNodes))
	}
	for _, pn := range physNodes {
		pu, ok := jsonUint64(pn["param"])
		if !ok {
			t.Fatalf("SimplePhysics %q missing param uuid", jsonString(pn["name"]))
		}
		if _, exists := paramUUIDs[pu]; !exists {
			t.Fatalf("SimplePhysics %q references missing param UUID %d", jsonString(pn["name"]), pu)
		}
	}
	if len(maskSources) != 3 {
		t.Fatalf("expected 3 mask sources, got %d", len(maskSources))
	}
	for _, su := range maskSources {
		if _, exists := nodeUUIDs[su]; !exists {
			t.Fatalf("mask references missing source node UUID %d", su)
		}
	}

	// Verify Outfit_<name> Composite groups and Outfit::Select Nearest-mode switch.
	for _, gname := range []string{"Outfit_Base", "Outfit_Summer", "Outfit_Winter"} {
		if _, ok := groupUUIDs[gname]; !ok {
			t.Fatalf("missing Composite group %q (found: %v)", gname, groupUUIDs)
		}
	}
	if switchParam == nil {
		t.Fatal("missing Outfit::Select parameter")
	}
	maxArr := jsonSlice(switchParam["max"])
	if len(maxArr) < 1 {
		t.Fatal("Outfit::Select missing max")
	}
	if mf, _ := jsonFloat64(maxArr[0]); mf != 2 {
		t.Fatalf("Outfit::Select max[0]=%v, want 2", mf)
	}
	bindings := jsonSlice(switchParam["bindings"])
	if len(bindings) != 3 {
		t.Fatalf("Outfit::Select has %d bindings, want 3", len(bindings))
	}
	for i, bv := range bindings {
		bm := jsonMap(bv)
		if mode := jsonString(bm["interpolate_mode"]); mode != "Nearest" {
			t.Fatalf("Outfit::Select binding %d interpolate_mode=%q, want Nearest", i, mode)
		}
		if pname := jsonString(bm["param_name"]); pname != "opacity" {
			t.Fatalf("Outfit::Select binding %d param_name=%q, want opacity", i, pname)
		}
		vals := jsonSlice(bm["values"])
		for j, vv := range vals {
			inner := jsonSlice(vv)
			f, _ := jsonFloat64(inner[0])
			want := 0.0
			if j == i {
				want = 1.0
			}
			if math.Abs(f-want) > 1e-6 {
				t.Fatalf("binding %d key %d opacity=%v, want %v", i, j, f, want)
			}
		}
	}
}

func TestCompactINPAtlasesMaxRects_SparsePartsAndPixelFidelity(t *testing.T) {
	type partDef struct {
		name  string
		w, h  int
		rect  image.Rectangle
		color color.NRGBA
		uvs   [4]float64 // u0, v0, u1, v1
	}
	defs := []partDef{
		{name: "p0", w: 64, h: 64, rect: image.Rect(20, 20, 44, 44), color: color.NRGBA{255, 0, 0, 255}, uvs: [4]float64{20.0 / 64, 20.0 / 64, 44.0 / 64, 44.0 / 64}},
		{name: "p1", w: 64, h: 64, rect: image.Rect(16, 10, 48, 42), color: color.NRGBA{0, 255, 0, 255}, uvs: [4]float64{16.0 / 64, 10.0 / 64, 48.0 / 64, 42.0 / 64}},
		{name: "p2", w: 64, h: 64, rect: image.Rect(10, 24, 34, 52), color: color.NRGBA{0, 0, 255, 255}, uvs: [4]float64{10.0 / 64, 24.0 / 64, 34.0 / 64, 52.0 / 64}},
		{name: "p3_fullquad", w: 48, h: 48, rect: image.Rect(12, 12, 36, 36), color: color.NRGBA{255, 200, 0, 255}, uvs: [4]float64{0, 0, 1, 1}},
	}

	textures := make([]inpTexture, 0, 7)
	origImages := make(map[string]*image.NRGBA)
	children := make([]any, 0, 8)
	for i, d := range defs {
		raw := makeTestPNG(t, d.w, d.h, d.rect, d.color)
		dec, err := png.Decode(bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("decode %s: %v", d.name, err)
		}
		origImages[d.name] = toNRGBA(dec)
		textures = append(textures, inpTexture{Encoding: 0, Data: raw})
		children = append(children, map[string]any{
			"uuid":     uint64(10 + i),
			"name":     d.name,
			"type":     "Part",
			"textures": []uint64{uint64(i), unusedTextureSlot, unusedTextureSlot},
			"mesh":     quadMesh(d.uvs[0], d.uvs[1], d.uvs[2], d.uvs[3]),
		})
	}

	// Texture 4: shared by 2 parts (must NOT be packed).
	sharedRaw := makeTestPNG(t, 24, 24, image.Rect(2, 2, 22, 22), color.NRGBA{120, 40, 200, 255})
	textures = append(textures, inpTexture{Encoding: 0, Data: sharedRaw})
	children = append(children,
		map[string]any{"uuid": uint64(30), "name": "shared_a", "type": "Part", "textures": []uint64{4, unusedTextureSlot, unusedTextureSlot}, "mesh": quadMesh(0, 0, 1, 1)},
		map[string]any{"uuid": uint64(31), "name": "shared_b", "type": "Part", "textures": []uint64{4, unusedTextureSlot, unusedTextureSlot}, "mesh": quadMesh(0, 0, 1, 1)},
	)

	// Texture 5 + 6: material-mapped part (emissive != unusedTextureSlot -> must NOT be packed).
	matAlbedo := makeTestPNG(t, 24, 24, image.Rect(0, 0, 24, 24), color.NRGBA{200, 200, 200, 255})
	matEmissive := makeTestPNG(t, 24, 24, image.Rect(4, 4, 20, 20), color.NRGBA{255, 255, 255, 255})
	textures = append(textures,
		inpTexture{Encoding: 0, Data: matAlbedo},
		inpTexture{Encoding: 0, Data: matEmissive},
	)
	children = append(children, map[string]any{
		"uuid":     uint64(40),
		"name":     "emissive_part",
		"type":     "Part",
		"textures": []uint64{5, 6, unusedTextureSlot},
		"mesh":     quadMesh(0, 0, 1, 1),
	})

	// Texture 7: thumbnail (must NOT be packed).
	thumbRaw := makeTestPNG(t, 16, 16, image.Rect(0, 0, 16, 16), color.NRGBA{5, 5, 5, 255})
	textures = append(textures, inpTexture{Encoding: 0, Data: thumbRaw})

	extPayload := []byte("EXT_SECT\x00\x00\x00\x00")
	doc := map[string]any{
		"meta":  map[string]any{"name": "AtlasTest", "thumbnailId": uint64(7)},
		"nodes": map[string]any{"uuid": uint64(1), "name": "Root", "type": "Node", "children": children},
	}
	inBytes := makeTestINP(t, doc, textures, extPayload)

	outBytes, report, err := CompactINPAtlasesMaxRects(inBytes, AtlasOptions{
		MaxAtlasSize: 512,
		PaddingPx:    4,
	})
	if err != nil {
		t.Fatalf("CompactINPAtlasesMaxRects failed: %v", err)
	}

	if report.InputTextures != 8 {
		t.Fatalf("InputTextures=%d, want 8", report.InputTextures)
	}
	if report.PackedParts != 4 {
		t.Fatalf("PackedParts=%d, want 4", report.PackedParts)
	}
	if report.OutputTextures >= report.InputTextures {
		t.Fatalf("expected OutputTextures (%d) < InputTextures (%d)", report.OutputTextures, report.InputTextures)
	}
	// 1 atlas page + 4 skipped textures (shared, matAlbedo, matEmissive, thumb) = 5.
	if report.OutputTextures != 5 {
		t.Fatalf("OutputTextures=%d, want 5", report.OutputTextures)
	}

	parsed, err := parseINPBytes(outBytes)
	if err != nil {
		t.Fatalf("parse compacted inp failed: %v", err)
	}
	if !bytes.Equal(parsed.ExtSect, extPayload) {
		t.Fatalf("EXT_SECT not preserved verbatim")
	}

	// Verify thumbnail still decodes to the original thumbnail texture.
	meta := jsonMap(parsed.Doc["meta"])
	newThumbIdx, ok := jsonUint64(meta["thumbnailId"])
	if !ok || int(newThumbIdx) >= len(parsed.Textures) {
		t.Fatalf("invalid remapped thumbnailId: %v", meta["thumbnailId"])
	}
	if !bytes.Equal(parsed.Textures[int(newThumbIdx)].Data, thumbRaw) {
		t.Fatalf("thumbnail texture bytes changed")
	}

	// Decode every packed part's atlas and verify UVs in [0,1] and exact center pixel color.
	partByName := make(map[string]map[string]any)
	for _, ch := range jsonSlice(jsonMap(parsed.Doc["nodes"])["children"]) {
		cm := jsonMap(ch)
		partByName[jsonString(cm["name"])] = cm
	}
	for _, d := range defs {
		pn := partByName[d.name]
		slots := jsonSlice(pn["textures"])
		atlasIdx, _ := jsonUint64(slots[0])
		atlasDecoded, err := png.Decode(bytes.NewReader(parsed.Textures[int(atlasIdx)].Data))
		if err != nil {
			t.Fatalf("decode atlas for %s: %v", d.name, err)
		}
		atlasImg := toNRGBA(atlasDecoded)
		uvs := jsonSlice(jsonMap(pn["mesh"])["uvs"])
		if len(uvs) != 8 {
			t.Fatalf("part %s expected 8 uv floats, got %d", d.name, len(uvs))
		}
		var uMin, vMin, uMax, vMax float64
		uMin, vMin = 2, 2
		uMax, vMax = -1, -1
		for i := 0; i < len(uvs); i += 2 {
			u, _ := jsonFloat64(uvs[i])
			v, _ := jsonFloat64(uvs[i+1])
			if u < 0 || u > 1 || v < 0 || v > 1 {
				t.Fatalf("part %s UV out of [0,1]: (%v, %v)", d.name, u, v)
			}
			if u < uMin {
				uMin = u
			}
			if u > uMax {
				uMax = u
			}
			if v < vMin {
				vMin = v
			}
			if v > vMax {
				vMax = v
			}
		}
		// Sample center of the painted rect via remapped UV interpolation.
		cu := uMin + (uMax-uMin)*0.5
		cv := vMin + (vMax-vMin)*0.5
		px := int(math.Floor(cu * float64(atlasImg.Rect.Dx())))
		py := int(math.Floor(cv * float64(atlasImg.Rect.Dy())))
		got := atlasImg.NRGBAAt(px, py)
		if got != d.color {
			t.Fatalf("part %s pixel mismatch at atlas (%d,%d): got %v, want %v", d.name, px, py, got, d.color)
		}
	}
}
