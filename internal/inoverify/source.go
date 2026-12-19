package inoverify

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
)

// RunFunc invokes the workbench engine command and returns its parsed JSON output.
type RunFunc func(args ...string) (map[string]any, error)

// CheckCreatorTextureResolution verifies Creator's atlas retains enough pixels
// for each original part rectangle.
func CheckCreatorTextureResolution(doc *Document, details map[string]any) error {
	partsRaw, _ := details["parts"].([]any)
	bounds := make(map[uint32][4]float64, len(partsRaw))
	for _, item := range partsRaw {
		p, ok := item.(map[string]any)
		if !ok {
			continue
		}
		nid, ok1 := asUint32(p["node_id"])
		rect, ok2 := asFloatQuad(p["texture_bounds_xywh"])
		if ok1 && ok2 {
			bounds[nid] = rect
		}
	}
	sizes := map[uint32][2]int{}
	for _, entry := range doc.Walk() {
		node := entry.Node
		if node["type"] != "Part" {
			continue
		}
		textures, ok := node["textures"].([]any)
		if !ok || len(textures) == 0 {
			return errors.New("A Creator part has no valid color texture")
		}
		texIdx, ok := asUint32(textures[0])
		if !ok || int(texIdx) >= len(doc.Textures) {
			return errors.New("A Creator part has no valid color texture")
		}
		if _, cached := sizes[texIdx]; !cached {
			w, h, _, err := decodeImageConfig(doc.Textures[texIdx].Data)
			if err != nil {
				return fmt.Errorf("A Creator part has no valid color texture: %w", err)
			}
			sizes[texIdx] = [2]int{w, h}
		}
		mesh, _ := node["mesh"].(map[string]any)
		uvs, okU := asFloat64Slice(mesh["uvs"])
		verts, okV := asFloat64Slice(mesh["verts"])
		if !okU || !okV || len(uvs) != len(verts) || len(uvs) < 2 {
			return errors.New("A Creator part has invalid texture coordinates")
		}
		for _, v := range uvs {
			if !isFinite(v) || v < 0 || v > 1 {
				return errors.New("A Creator part has invalid texture coordinates")
			}
		}
		nid, ok := asUint32(node["uuid"])
		if !ok {
			return errors.New("A Creator part has invalid uuid")
		}
		orig, hasBounds := bounds[nid]
		if !hasBounds {
			return fmt.Errorf("A Creator part %d is missing original bounds", nid)
		}
		atlas := sizes[texIdx]
		minU, maxU := uvs[0], uvs[0]
		minV, maxV := uvs[1], uvs[1]
		for i := 2; i < len(uvs); i += 2 {
			minU = min(minU, uvs[i])
			maxU = max(maxU, uvs[i])
			minV = min(minV, uvs[i+1])
			maxV = max(maxV, uvs[i+1])
		}
		w := (maxU - minU) * float64(atlas[0])
		h := (maxV - minV) * float64(atlas[1])
		if w < orig[2]-0.5 || h < orig[3]-0.5 {
			name, _ := node["name"].(string)
			return fmt.Errorf("Creator reduced texture resolution for %s. Export at 100%% with a larger atlas.", name)
		}
	}
	return nil
}

// CompactCreatorAtlases trims unused atlas edges while keeping padding and
// texel placement intact, matching pilot/inochi_source.py:compact_creator_atlases.
func CompactCreatorAtlases(doc *Document) ([]map[string]any, error) {
	users := map[uint32][]map[string]any{}
	var order []uint32
	untouched := map[uint32]bool{}
	if meta := doc.Meta(); meta != nil {
		if thumb, ok := asUint32(meta["thumbnailId"]); ok {
			untouched[thumb] = true
		}
	}
	for _, entry := range doc.Walk() {
		node := entry.Node
		texturesRaw, exists := node["textures"]
		if !exists {
			texturesRaw = []any{}
		}
		textures, ok := texturesRaw.([]any)
		if !ok {
			return nil, nil
		}
		var active []uint32
		for _, item := range textures {
			idx, ok := asUint32(item)
			if !ok {
				return nil, nil
			}
			if idx != NoTexture {
				active = append(active, idx)
			}
		}
		first := NoTexture
		if len(textures) > 0 {
			first, _ = asUint32(textures[0])
		}
		if node["type"] == "Part" && len(active) == 1 && first == active[0] {
			mesh, _ := node["mesh"].(map[string]any)
			if _, seen := users[active[0]]; !seen {
				order = append(order, active[0])
			}
			users[active[0]] = append(users[active[0]], mesh)
		} else {
			for _, idx := range active {
				untouched[idx] = true
			}
		}
	}

	var changes []map[string]any
	for _, idx := range order {
		meshes := users[idx]
		if untouched[idx] || len(meshes) < 2 || int(idx) >= len(doc.Textures) {
			continue
		}
		tex := doc.Textures[idx]
		img, format, err := decodeTextureImage(tex.Data)
		if err != nil || (format != "PNG" && format != "TGA") {
			continue
		}
		b := img.Bounds()
		width, height := b.Dx(), b.Dy()
		maxU, maxV := 0.0, 0.0
		valid := true
		for _, mesh := range meshes {
			uvs, ok := asFloat64Slice(mesh["uvs"])
			if !ok || len(uvs) < 2 {
				valid = false
				break
			}
			for i := 0; i < len(uvs); i += 2 {
				if uvs[i] > maxU {
					maxU = uvs[i]
				}
				if uvs[i+1] > maxV {
					maxV = uvs[i+1]
				}
			}
		}
		if !valid {
			continue
		}
		croppedW := min(width, int(math.Ceil((maxU*float64(width)+16)/64))*64)
		croppedH := min(height, int(math.Ceil((maxV*float64(height)+16)/64))*64)
		if croppedW == width && croppedH == height {
			continue
		}
		rgba := toNRGBA(img)
		// Retain painted pixels even outside known mesh coverage (any nonzero channel).
		if hasAnyNonZeroPixel(rgba, croppedW, 0, width, height) || hasAnyNonZeroPixel(rgba, 0, croppedH, croppedW, height) {
			continue
		}
		cropped := image.NewNRGBA(image.Rect(0, 0, croppedW, croppedH))
		draw.Draw(cropped, cropped.Bounds(), rgba, image.Point{}, draw.Src)

		var out bytes.Buffer
		if format == "PNG" {
			if err := png.Encode(&out, cropped); err != nil {
				return nil, err
			}
		} else {
			if err := encodeTGARLE(&out, cropped); err != nil {
				return nil, err
			}
		}
		for _, mesh := range meshes {
			uvs, _ := asFloat64Slice(mesh["uvs"])
			remapped := make([]any, len(uvs))
			for i, v := range uvs {
				if i%2 == 0 {
					remapped[i] = v * float64(width) / float64(croppedW)
				} else {
					remapped[i] = v * float64(height) / float64(croppedH)
				}
			}
			mesh["uvs"] = remapped
		}
		doc.Textures[idx] = Texture{Format: tex.Format, Data: out.Bytes()}
		changes = append(changes, map[string]any{
			"index":     int(idx),
			"before_px": []int{width, height},
			"after_px":  []int{croppedW, croppedH},
		})
	}
	return changes, nil
}

// CompareTexture compares an exported source PNG cropped to bounds against the
// embedded model PNG texture bytes.
func CompareTexture(sourcePath string, encoded []byte, bounds [4]int) (map[string]any, error) {
	srcFile, err := os.Open(sourcePath)
	if err != nil {
		return nil, err
	}
	defer srcFile.Close()
	srcImg, _, err := image.Decode(srcFile)
	if err != nil {
		return nil, err
	}
	x, y, w, h := bounds[0], bounds[1], bounds[2], bounds[3]
	srcRGBA := toNRGBA(srcImg)
	expected := image.NewNRGBA(image.Rect(0, 0, w, h))
	sb := srcRGBA.Bounds()
	for py := range h {
		for px := range w {
			sx, sy := sb.Min.X+x+px, sb.Min.Y+y+py
			if sx < sb.Min.X || sx >= sb.Max.X || sy < sb.Min.Y || sy >= sb.Max.Y {
				continue
			}
			c := srcRGBA.NRGBAAt(sx, sy)
			if c.A == 0 {
				expected.SetNRGBA(px, py, colorNRGBA(0, 0, 0, 0))
				continue
			}
			// Match Pillow: alpha_composite over opaque black, then putalpha(source A).
			a := float64(c.A) / 255.0
			expected.SetNRGBA(px, py, colorNRGBA(
				uint8(math.Round(float64(c.R)*a)),
				uint8(math.Round(float64(c.G)*a)),
				uint8(math.Round(float64(c.B)*a)),
				c.A,
			))
		}
	}

	cfg, format, err := image.DecodeConfig(bytes.NewReader(encoded))
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(format, "png") || cfg.Width != w || cfg.Height != h {
		return map[string]any{
			"status":        "texture_size_or_format_mismatch",
			"expected_size": [2]int{w, h},
			"size":          [2]int{cfg.Width, cfg.Height},
		}, nil
	}
	actualImg, err := png.Decode(bytes.NewReader(encoded))
	if err != nil {
		return nil, err
	}
	actual := toNRGBA(actualImg)
	ab := actual.Bounds()
	minX, minY, maxX, maxY := w, h, -1, -1
	diffPixels := 0
	for py := range h {
		for px := range w {
			e := expected.NRGBAAt(px, py)
			a := actual.NRGBAAt(ab.Min.X+px, ab.Min.Y+py)
			if e != a {
				diffPixels++
				if px < minX {
					minX = px
				}
				if py < minY {
					minY = py
				}
				if px >= maxX {
					maxX = px + 1
				}
				if py >= maxY {
					maxY = py + 1
				}
			}
		}
	}
	if diffPixels == 0 {
		return map[string]any{"status": "matched", "differing_pixels": 0}, nil
	}
	return map[string]any{
		"status":           "pixel_mismatch",
		"differing_pixels": diffPixels,
		"bounds_xyxy":      []int{minX + x, minY + y, maxX + x, maxY + y},
	}, nil
}

// CheckModelSource compares an INP's embedded textures, ordering, and masks
// against a frozen workbench project revision via run.
func CheckModelSource(run RunFunc, project string, manifest map[string]any, doc *Document, scratchRoot string) (map[string]any, error) {
	revision, _ := manifest["revision_id"].(string)
	recordedRevision, hasRecordedRev := manifest["revision"]
	recordedProject, _ := manifest["project_id"].(string)
	mapping, err := run("inspect", "-scope", "motion", "-rev", revision, project)
	if err != nil {
		return nil, err
	}
	if !hasRecordedRev || recordedRevision == nil || recordedRevision == "" || recordedRevision == 0 || recordedProject == "" ||
		!jsonEqualNormalized(mapping["revision"], recordedRevision) || mapping["project_id"] != recordedProject {
		return nil, errors.New("The bundle was exported from a different project or revision")
	}
	motionPartsRaw, _ := mapping["motion_parts"].([]any)
	var enabled []map[string]any
	for _, item := range motionPartsRaw {
		if mp, ok := item.(map[string]any); ok {
			if en, _ := mp["export_enabled"].(bool); en {
				enabled = append(enabled, mp)
			}
		}
	}
	details, _ := manifest["model_details"].(map[string]any)
	scale, _, err := StageSampling(details)
	if err != nil {
		return nil, err
	}
	partsRaw, _ := details["parts"].([]any)
	parts := make([]map[string]any, 0, len(partsRaw))
	for _, item := range partsRaw {
		if p, ok := item.(map[string]any); ok {
			parts = append(parts, p)
		}
	}
	if len(enabled) != len(parts) {
		return nil, errors.New("The model's part order does not match the saved motion mapping")
	}
	for i := range enabled {
		if enabled[i]["id"] != parts[i]["part_id"] {
			return nil, errors.New("The model's part order does not match the saved motion mapping")
		}
	}
	if _, err := ModelBounds(doc, details); err != nil {
		return nil, err
	}
	nodes := map[uint32]map[string]any{}
	for _, entry := range doc.Walk() {
		if entry.Node["type"] == "Part" {
			if nid, ok := asUint32(entry.Node["uuid"]); ok {
				nodes[nid] = entry.Node
			}
		}
	}
	if len(nodes) != len(parts) || len(doc.Textures) != len(parts) {
		return nil, errors.New("The model needs one texture and one part node for each enabled motion part")
	}

	destinations := make(map[string]uint32, len(parts))
	for _, p := range parts {
		pid, _ := p["part_id"].(string)
		nid, ok := asUint32(p["node_id"])
		if !ok {
			return nil, fmt.Errorf("Invalid node_id for motion part %s", pid)
		}
		destinations[pid] = nid
	}

	tmpDir, err := os.MkdirTemp(scratchRoot, "source-check-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)

	canvas, _ := asIntPair(details["canvas_px"])
	observations := make([]map[string]any, 0, len(parts))
	verifiedTextures := 0
	verifiedMasks := 0
	for index, source := range enabled {
		part := parts[index]
		key, _ := source["id"].(string)
		node := nodes[destinations[key]]
		clip := source["dynamic_clip"]
		var expectedMasks []any
		if clipMap, ok := clip.(map[string]any); ok && clipMap != nil {
			targetID, _ := clipMap["target_part_id"].(string)
			expectedMasks = []any{map[string]any{"source": destinations[targetID], "mode": "Mask"}}
		} else {
			expectedMasks = []any{}
		}
		nodeMasks, _ := node["masks"].([]any)
		if nodeMasks == nil {
			nodeMasks = []any{}
		}
		if !jsonEqualNormalized(nodeMasks, expectedMasks) || !jsonEqualNormalized(clip, part["dynamic_clip"]) {
			return nil, fmt.Errorf("The model's mask binding does not match motion part %s", key)
		}
		enabledFlag, _ := node["enabled"].(bool)
		zsort, okZ := asFloat64(node["zsort"])
		textures, _ := node["textures"].([]any)
		var firstTex uint32
		var okT bool
		if len(textures) > 0 {
			firstTex, okT = asUint32(textures[0])
		}
		if !enabledFlag || node["name"] != source["name"] || !okZ || zsort != float64(-index) || !okT || int(firstTex) != index {
			return nil, fmt.Errorf("The model's texture registration does not match motion part %s", key)
		}
		pngPath := filepath.Join(tmpDir, "source.png")
		output, err := run("export", "-format", "png", "-motion-part", key, "-scale", fmt.Sprintf("%d", scale),
			"-rev", revision, "-out", pngPath, project)
		if err != nil {
			return nil, err
		}
		if output["project_id"] != recordedProject || !jsonEqualNormalized(output["revision"], recordedRevision) {
			return nil, errors.New("The project changed while checking the model textures")
		}
		bounds, okB := asIntQuad(part["texture_bounds_xywh"])
		native, _ := output["motion_part"].(map[string]any)
		nativeBounds, okNB := asIntQuad(native["texture_bounds_xywh"])
		nativeCanvas, okNC := asIntPair(native["canvas_px"])
		if !okB || !okNB || !okNC || nativeBounds != bounds || nativeCanvas != canvas || !jsonEqualNormalized(native["dynamic_clip"], clip) {
			return nil, fmt.Errorf("The model's texture bounds do not match motion part %s", key)
		}
		res, err := CompareTexture(pngPath, doc.Textures[index].Data, bounds)
		if err != nil {
			return nil, err
		}
		_ = os.Remove(pngPath)
		obs := map[string]any{"part_id": key, "name": source["name"], "mask": clip}
		for k, v := range res {
			obs[k] = v
		}
		if obs["status"] == "matched" {
			verifiedTextures++
		}
		if clip != nil {
			verifiedMasks++
		}
		observations = append(observations, obs)
	}
	status := "texture_mismatch"
	if verifiedTextures == len(observations) {
		status = "passed"
	}
	return map[string]any{
		"status":                 status,
		"project_id":             recordedProject,
		"revision":               recordedRevision,
		"model_sha256":           manifest["model_sha256"],
		"verified_texture_count": verifiedTextures,
		"verified_mask_count":    verifiedMasks,
		"parts":                  observations,
	}, nil
}

// --- image/TGA helpers ---

func toNRGBA(img image.Image) *image.NRGBA {
	if n, ok := img.(*image.NRGBA); ok {
		return n
	}
	b := img.Bounds()
	out := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(out, out.Bounds(), img, b.Min, draw.Src)
	return out
}

func hasAnyNonZeroPixel(img *image.NRGBA, x0, y0, x1, y1 int) bool {
	if x0 >= x1 || y0 >= y1 {
		return false
	}
	for y := y0; y < y1; y++ {
		off := y*img.Stride + x0*4
		row := img.Pix[off : off+(x1-x0)*4]
		for _, v := range row {
			if v != 0 {
				return true
			}
		}
	}
	return false
}

func colorNRGBA(r, g, b, a uint8) color.NRGBA {
	return color.NRGBA{R: r, G: g, B: b, A: a}
}

func decodeImageConfig(data []byte) (int, int, string, error) {
	if cfg, fmtName, err := image.DecodeConfig(bytes.NewReader(data)); err == nil {
		return cfg.Width, cfg.Height, strings.ToUpper(fmtName), nil
	}
	w, h, err := decodeTGAConfig(data)
	if err != nil {
		return 0, 0, "", err
	}
	return w, h, "TGA", nil
}

func decodeTextureImage(data []byte) (image.Image, string, error) {
	if img, fmtName, err := image.Decode(bytes.NewReader(data)); err == nil {
		return img, strings.ToUpper(fmtName), nil
	}
	img, err := decodeTGA(data)
	if err != nil {
		return nil, "", err
	}
	return img, "TGA", nil
}

func decodeTGAConfig(data []byte) (int, int, error) {
	if len(data) < 18 {
		return 0, 0, errors.New("TGA header too short")
	}
	imageType := data[2]
	if imageType != 2 && imageType != 10 {
		return 0, 0, fmt.Errorf("unsupported TGA image type %d", imageType)
	}
	w := int(binary.LittleEndian.Uint16(data[12:14]))
	h := int(binary.LittleEndian.Uint16(data[14:16]))
	bpp := data[16]
	if w <= 0 || h <= 0 || (bpp != 24 && bpp != 32) {
		return 0, 0, fmt.Errorf("invalid TGA dimensions %dx%d bpp=%d", w, h, bpp)
	}
	return w, h, nil
}

func decodeTGA(data []byte) (*image.NRGBA, error) {
	w, h, err := decodeTGAConfig(data)
	if err != nil {
		return nil, err
	}
	idLen := int(data[0])
	colorMapType := data[1]
	if colorMapType != 0 {
		return nil, errors.New("color-mapped TGA unsupported")
	}
	imageType := data[2]
	bpp := int(data[16]) / 8
	desc := data[17]
	topToBottom := (desc & 0x20) != 0
	pos := 18 + idLen
	total := w * h
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	writePixel := func(idx int, b, g, r, a uint8) {
		x := idx % w
		y := idx / w
		if !topToBottom {
			y = h - 1 - y
		}
		off := y*img.Stride + x*4
		img.Pix[off] = r
		img.Pix[off+1] = g
		img.Pix[off+2] = b
		img.Pix[off+3] = a
	}
	if imageType == 2 {
		if len(data)-pos < total*bpp {
			return nil, errors.New("truncated uncompressed TGA")
		}
		for i := range total {
			b, g, r := data[pos], data[pos+1], data[pos+2]
			a := uint8(255)
			if bpp == 4 {
				a = data[pos+3]
			}
			writePixel(i, b, g, r, a)
			pos += bpp
		}
		return img, nil
	}
	// Type 10: RLE true-color.
	i := 0
	for i < total {
		if pos >= len(data) {
			return nil, errors.New("truncated RLE TGA")
		}
		hdr := int(data[pos])
		pos++
		count := (hdr & 0x7F) + 1
		if i+count > total {
			return nil, errors.New("RLE TGA exceeds image bounds")
		}
		if hdr&0x80 != 0 {
			if len(data)-pos < bpp {
				return nil, errors.New("truncated RLE TGA packet")
			}
			b, g, r := data[pos], data[pos+1], data[pos+2]
			a := uint8(255)
			if bpp == 4 {
				a = data[pos+3]
			}
			pos += bpp
			for range count {
				writePixel(i, b, g, r, a)
				i++
			}
		} else {
			if len(data)-pos < count*bpp {
				return nil, errors.New("truncated raw TGA packet")
			}
			for range count {
				b, g, r := data[pos], data[pos+1], data[pos+2]
				a := uint8(255)
				if bpp == 4 {
					a = data[pos+3]
				}
				pos += bpp
				writePixel(i, b, g, r, a)
				i++
			}
		}
	}
	return img, nil
}

func encodeTGARLE(out *bytes.Buffer, img *image.NRGBA) error {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	var hdr [18]byte
	hdr[2] = 10 // RLE true-color
	binary.LittleEndian.PutUint16(hdr[12:14], uint16(w))
	binary.LittleEndian.PutUint16(hdr[14:16], uint16(h))
	hdr[16] = 32
	hdr[17] = 0x28 // top-left origin, 8-bit alpha
	out.Write(hdr[:])
	total := w * h
	getPix := func(i int) [4]byte {
		x, y := i%w, i/w
		off := y*img.Stride + x*4
		return [4]byte{img.Pix[off+2], img.Pix[off+1], img.Pix[off], img.Pix[off+3]} // BGRA
	}
	for i := 0; i < total; {
		p := getPix(i)
		run := 1
		for run < 128 && i+run < total && getPix(i+run) == p {
			run++
		}
		if run > 1 {
			out.WriteByte(byte(0x80 | (run - 1)))
			out.Write(p[:])
			i += run
			continue
		}
		rawLen := 1
		for rawLen < 128 && i+rawLen < total {
			if i+rawLen+1 < total && getPix(i+rawLen) == getPix(i+rawLen+1) {
				break
			}
			rawLen++
		}
		out.WriteByte(byte(rawLen - 1))
		for k := range rawLen {
			px := getPix(i + k)
			out.Write(px[:])
		}
		i += rawLen
	}
	return nil
}
