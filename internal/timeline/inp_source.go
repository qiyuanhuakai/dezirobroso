package timeline

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"dezirobroso/internal/inoverify"
	"dezirobroso/internal/pilot"
)

const (
	inpMaxCanvasDim  = 1536
	inpMarginFrac    = 0.025
	inpOpacityThresh = 0.01
)

type inpNodePart struct {
	uuid        uint32
	name        string
	preOrder    int
	worldX      float64
	worldY      float64
	worldZ      float64
	worldScaleX float64
	worldScaleY float64
	opacity     float64
	blendMode   string
	texIdx      uint32
	masks       []inpMaskRef
	bbox        [4]float64 // minX, minY, maxX, maxY in world space
	hasVerts    bool
	worldVerts  [][2]float64
	uvs         [][2]float64
	indices     []int
	subUV       bool
}

type inpMaskRef struct {
	sourceUUID uint32
	dodge      bool
}

type inpParamInfo struct {
	name       string
	min0       float64
	max0       float64
	defNorm    float64
	axis0      []float64
	opBindings map[uint32][]float64
}

type inpSlotDef struct {
	name        string
	label       string
	group       string
	paramValues map[string]float64 // param name -> normalized [0, 1] value
}

// LoadINPProject ingests a layered Inochi2D .inp puppet directly into a replayable
// ProjectData revision (with world-space placement, descending zsort draw order,
// pre-baked static alpha masks, dominant pigment colors, and parameter-driven
// multi-outfit / prop / expression VariantSwaps & VariantShows).
func LoadINPProject(ctx context.Context, inpPath string) (*ProjectData, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(inpPath)
	if err != nil {
		return nil, fmt.Errorf("E_IO: read INP %s: %w", inpPath, err)
	}
	doc, err := inoverify.ParseINP(raw)
	if err != nil {
		return nil, fmt.Errorf("E_SCHEMA: parse INP %s: %w", inpPath, err)
	}
	root := doc.Root()
	if root == nil {
		return nil, errors.New("E_SCHEMA: INP has no root node")
	}

	// 1. Decode embedded textures referenced by Parts lazily (once per slot).
	decodedTex := make(map[uint32]*image.NRGBA)
	decodeTex := func(idx uint32) (*image.NRGBA, error) {
		if idx == inoverify.NoTexture || int(idx) >= len(doc.Textures) {
			return nil, fmt.Errorf("missing texture slot %d", idx)
		}
		if img, ok := decodedTex[idx]; ok {
			return img, nil
		}
		tex := doc.Textures[idx]
		var img image.Image
		var decErr error
		if tex.Format == inoverify.TextureFormatPNG {
			img, _, decErr = image.Decode(bytes.NewReader(tex.Data))
		} else {
			img, _, decErr = image.Decode(bytes.NewReader(tex.Data))
		}
		if decErr != nil {
			return nil, fmt.Errorf("decode INP texture %d (fmt=%d): %w", idx, tex.Format, decErr)
		}
		nrgba := inpUnpremultiplyIfNeeded(toNRGBA(img))
		decodedTex[idx] = nrgba
		return nrgba, nil
	}

	// 2. Walk node tree accumulating world transforms & collecting Parts.
	var parts []*inpNodePart
	byUUID := make(map[uint32]*inpNodePart)
	preOrder := 0
	var walk func(n map[string]any, px, py, pz, sx, sy float64)
	walk = func(n map[string]any, px, py, pz, sx, sy float64) {
		preOrder++
		tx, ty := inpReadTransXY(n)
		lsx, lsy := inpReadScaleXY(n)
		lz := inpFloat(n["zsort"], 0)
		wx := px + tx*sx
		wy := py + ty*sy
		wz := pz + lz
		wsx := sx * lsx
		wsy := sy * lsy

		if typ, _ := n["type"].(string); typ == "Part" {
			uuid := inpUint32(n["uuid"])
			texIdx := inpPrimaryTexture(n)
			if texIdx != inoverify.NoTexture && int(texIdx) < len(doc.Textures) {
				part := &inpNodePart{
					uuid:        uuid,
					name:        inpString(n["name"], fmt.Sprintf("part-%d", uuid)),
					preOrder:    preOrder,
					worldX:      wx,
					worldY:      wy,
					worldZ:      wz,
					worldScaleX: wsx,
					worldScaleY: wsy,
					opacity:     inpFloat(n["opacity"], 1.0),
					blendMode:   inpBlendMode(inpString(n["blend_mode"], "Normal")),
					texIdx:      texIdx,
					masks:       inpReadMasks(n),
				}
				if bbox, wverts, uvs, indices, subUV, ok := inpReadMeshData(n, wx, wy, wsx, wsy); ok {
					part.bbox = bbox
					part.hasVerts = true
					part.worldVerts = wverts
					part.uvs = uvs
					part.indices = indices
					part.subUV = subUV
				}
				parts = append(parts, part)
				byUUID[uuid] = part
			}
		}
		if children, ok := n["children"].([]any); ok {
			for _, ch := range children {
				if cm, ok := ch.(map[string]any); ok {
					walk(cm, wx, wy, wz, wsx, wsy)
				}
			}
		}
	}
	walk(root, 0, 0, 0, 1, 1)
	if len(parts) == 0 {
		return nil, errors.New("E_SCHEMA: INP contains no drawable Part layers")
	}

	// Fill fallback bboxes for parts lacking mesh vertices using texture dimensions.
	for _, p := range parts {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		texImg, err := decodeTex(p.texIdx)
		if err != nil {
			return nil, err
		}
		if !p.hasVerts {
			hw := float64(texImg.Rect.Dx()) * 0.5 * math.Abs(p.worldScaleX)
			hh := float64(texImg.Rect.Dy()) * 0.5 * math.Abs(p.worldScaleY)
			p.bbox = [4]float64{p.worldX - hw, p.worldY - hh, p.worldX + hw, p.worldY + hh}
		}
	}

	// 3. Compute union world bbox & linear mapping to clean canvas (max dim 1536, even).
	uMinX, uMinY := parts[0].bbox[0], parts[0].bbox[1]
	uMaxX, uMaxY := parts[0].bbox[2], parts[0].bbox[3]
	for _, p := range parts[1:] {
		if p.bbox[0] < uMinX {
			uMinX = p.bbox[0]
		}
		if p.bbox[1] < uMinY {
			uMinY = p.bbox[1]
		}
		if p.bbox[2] > uMaxX {
			uMaxX = p.bbox[2]
		}
		if p.bbox[3] > uMaxY {
			uMaxY = p.bbox[3]
		}
	}
	worldW := max(1.0, uMaxX-uMinX)
	worldH := max(1.0, uMaxY-uMinY)
	padX := worldW * inpMarginFrac
	padY := worldH * inpMarginFrac
	uMinX -= padX
	uMinY -= padY
	uMaxX += padX
	uMaxY += padY
	worldW = uMaxX - uMinX
	worldH = uMaxY - uMinY

	mapScale := float64(inpMaxCanvasDim) / max(worldW, worldH)
	canvasW := evenUp(max(2, int(math.Round(worldW*mapScale))))
	canvasH := evenUp(max(2, int(math.Round(worldH*mapScale))))
	if canvasW > inpMaxCanvasDim {
		canvasW = inpMaxCanvasDim
	}
	if canvasH > inpMaxCanvasDim {
		canvasH = inpMaxCanvasDim
	}
	// Uniform scale to preserve exact 1:1 proportions inside [canvasW, canvasH].
	mapScale = min(float64(canvasW)/worldW, float64(canvasH)/worldH)
	offX := (float64(canvasW) - worldW*mapScale) * 0.5
	offY := (float64(canvasH) - worldH*mapScale) * 0.5
	toCanvas := func(wx, wy float64) (float64, float64) {
		return offX + (wx-uMinX)*mapScale, offY + (wy-uMinY)*mapScale
	}

	// 4. Sort Parts bottom-to-top: descending worldZ (largest zsort behind, most negative in front).
	slices.SortStableFunc(parts, func(a, b *inpNodePart) int {
		if a.worldZ > b.worldZ {
			return -1
		}
		if a.worldZ < b.worldZ {
			return 1
		}
		return a.preOrder - b.preOrder
	})

	// 5. Parse parameter opacity bindings & classify default vs variant/outfit parts.
	params := inpParseParams(doc.Payload)
	defaultOp := make(map[uint32]float64, len(parts))
	for _, p := range parts {
		defaultOp[p.uuid] = p.opacity
	}
	for _, pr := range params {
		for uid := range pr.opBindings {
			if _, ok := defaultOp[uid]; ok {
				defaultOp[uid] *= pr.evalOpacity(uid, pr.defNorm)
			}
		}
	}

	// Helper to evaluate opacity of every part under a map of overridden param values.
	evalAllAt := func(overrides map[string]float64) map[uint32]float64 {
		res := make(map[uint32]float64, len(parts))
		for _, p := range parts {
			res[p.uuid] = p.opacity
		}
		for _, pr := range params {
			v := pr.defNorm
			if ov, ok := overrides[pr.name]; ok {
				v = ov
			}
			for uid := range pr.opBindings {
				if _, ok := res[uid]; ok {
					res[uid] *= pr.evalOpacity(uid, v)
				}
			}
		}
		return res
	}

	// Unique layer IDs for all 430 parts.
	layerIDByUUID := make(map[uint32]string, len(parts))
	usedIDs := make(map[string]int, len(parts))
	for _, p := range parts {
		base := sanitizeLayerID(p.name)
		usedIDs[base]++
		id := base
		if usedIDs[base] > 1 {
			id = fmt.Sprintf("%s-%d", base, usedIDs[base])
		}
		layerIDByUUID[p.uuid] = id
	}

	isDefault := make(map[uint32]bool, len(parts))
	for _, p := range parts {
		isDefault[p.uuid] = defaultOp[p.uuid] > inpOpacityThresh
	}

	// Detect outfit switcher param (e.g. 衣装切换).
	outfitParam := inpFindOutfitSwitcher(params, parts)
	var slots []inpSlotDef
	variantGroupByUUID := make(map[uint32]string)
	variantNameByUUID := make(map[uint32]string)

	// 5a. Pure outfit slots (e.g. outfit:petal, outfit:summer).
	if outfitParam != nil {
		defKeyIdx := closestAxisIndex(outfitParam.axis0, outfitParam.defNorm)
		for ki, kv := range outfitParam.axis0 {
			if ki == defKeyIdx {
				continue
			}
			slotName, slotLabel, grp := inpOutfitSlotMeta(outfitParam.name, ki, kv, parts, evalAllAt, outfitParam.defNorm)
			slots = append(slots, inpSlotDef{
				name:        slotName,
				label:       slotLabel,
				group:       grp,
				paramValues: map[string]float64{outfitParam.name: kv},
			})
			ops := evalAllAt(map[string]float64{outfitParam.name: kv})
			for _, p := range parts {
				if !isDefault[p.uuid] && ops[p.uuid] > 0.2 {
					if _, taken := variantNameByUUID[p.uuid]; !taken {
						variantGroupByUUID[p.uuid] = "outfit"
						variantNameByUUID[p.uuid] = slotName
					}
				}
			}
		}
	}

	// 5b. Curated prop / gesture / expression / FX / turn slots (evaluated on default outfit).
	curatedSlots := inpCuratedSingleParamSlots(params)
	for _, cs := range curatedSlots {
		slots = append(slots, cs)
		ops := evalAllAt(cs.paramValues)
		for _, p := range parts {
			if !isDefault[p.uuid] && ops[p.uuid] > 0.2 {
				if _, taken := variantNameByUUID[p.uuid]; !taken {
					grpKey, _, _ := strings.Cut(cs.name, ":")
					variantGroupByUUID[p.uuid] = grpKey
					variantNameByUUID[p.uuid] = cs.name
				}
			}
		}
	}

	// 5c. Assign any remaining combo/multi-param hidden parts (e.g. petal-only prop arms).
	for _, p := range parts {
		if isDefault[p.uuid] {
			continue
		}
		if _, taken := variantNameByUUID[p.uuid]; taken {
			continue
		}
		lower := strings.ToLower(p.name)
		var slotName, grp string
		switch {
		case strings.Contains(lower, "petal"):
			slotName, grp = "combo:petal", "outfit"
		case strings.Contains(lower, "summer"):
			slotName, grp = "combo:summer", "outfit"
		default:
			slotName, grp = "extra:misc", "extra"
		}
		variantGroupByUUID[p.uuid] = grp
		variantNameByUUID[p.uuid] = slotName
	}

	// Ensure combo/extra slots exist if any parts landed in them.
	slotExists := make(map[string]bool, len(slots))
	for _, s := range slots {
		slotExists[s.name] = true
	}
	if outfitParam != nil {
		for _, extra := range []struct {
			name, label, group, keyHint string
		}{
			{"combo:petal", "此去人间 · 道具差分", "此去人间", "petal"},
			{"combo:summer", "桃溪夏露 · 道具差分", "桃溪夏露", "summer"},
		} {
			used := false
			for _, vn := range variantNameByUUID {
				if vn == extra.name {
					used = true
					break
				}
			}
			if used && !slotExists[extra.name] {
				pv := make(map[string]float64)
				for _, kv := range outfitParam.axis0 {
					if extra.keyHint == "petal" && math.Abs(kv-0.5) < 0.2 {
						pv[outfitParam.name] = kv
					}
					if extra.keyHint == "summer" && math.Abs(kv-1.0) < 0.2 {
						pv[outfitParam.name] = kv
					}
				}
				slots = append(slots, inpSlotDef{name: extra.name, label: extra.label, group: extra.group, paramValues: pv})
				slotExists[extra.name] = true
			}
		}
	}
	hasMisc := false
	for _, vn := range variantNameByUUID {
		if vn == "extra:misc" {
			hasMisc = true
			break
		}
	}
	if hasMisc && !slotExists["extra:misc"] {
		slots = append(slots, inpSlotDef{name: "extra:misc", label: "补充动作与眨眼差分", group: "表情与特效"})
	}

	// Build VariantSwaps, VariantShows, VariantLabels, and VariantOrder.
	variantSwaps := make(map[string][]string, len(slots))
	variantShows := make(map[string][]string, len(slots))
	variantLabels := make(map[string]string, len(slots))
	variantOrder := make([]string, 0, len(slots))
	for _, s := range slots {
		// Only keep slots that actually have at least one assigned alternate layer.
		count := 0
		for _, vn := range variantNameByUUID {
			if vn == s.name {
				count++
			}
		}
		if count == 0 {
			continue
		}
		variantOrder = append(variantOrder, s.name)
		variantLabels[s.name] = s.label
		if len(s.paramValues) > 0 {
			ops := evalAllAt(s.paramValues)
			var hides, shows []string
			for _, p := range parts {
				lid := layerIDByUUID[p.uuid]
				if isDefault[p.uuid] && ops[p.uuid] <= inpOpacityThresh {
					hides = append(hides, lid)
				} else if !isDefault[p.uuid] && variantNameByUUID[p.uuid] != s.name && ops[p.uuid] > 0.2 {
					shows = append(shows, lid)
				}
			}
			if len(hides) > 0 {
				variantSwaps[s.name] = hides
			}
			if len(shows) > 0 {
				variantShows[s.name] = shows
			}
		}
	}

	// 6. Build pilot.Layers (with pre-baked static alpha masks and dominant pigment color).
	groupOrder := []string{"基础与阴影", "面部与五官", "头发分层", "春日花信", "此去人间", "桃溪夏露", "道具与手势", "表情与特效"}
	groupIDByLabel := map[string]string{
		"基础与阴影": "base-shadow",
		"面部与五官": "face-eyes",
		"头发分层":  "hair",
		"春日花信":  "outfit-spring",
		"此去人间":  "outfit-petal",
		"桃溪夏露":  "outfit-summer",
		"道具与手势": "props-hands",
		"表情与特效": "expr-fx",
	}
	groups := make([]pilot.LayerGroup, 0, len(groupOrder))
	for _, lbl := range groupOrder {
		groups = append(groups, pilot.LayerGroup{ID: groupIDByLabel[lbl], Name: lbl})
	}

	slotByName := make(map[string]inpSlotDef, len(slots))
	for _, s := range slots {
		slotByName[s.name] = s
	}
	layers := make([]pilot.Layer, 0, len(parts))
	for _, p := range parts {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		texImg, err := decodeTex(p.texIdx)
		if err != nil {
			return nil, err
		}
		if p.subUV {
			texImg = inpRasterizeSubUVMesh(texImg, p)
		}
		cx0, cy0 := toCanvas(p.bbox[0], p.bbox[1])
		cx1, cy1 := toCanvas(p.bbox[2], p.bbox[3])
		cw := max(1.0, cx1-cx0)
		ch := max(1.0, cy1-cy0)

		finalImg := texImg
		if len(p.masks) > 0 {
			finalImg = inpBakeMasks(texImg, p.bbox, p.masks, byUUID, decodeTex)
		}
		grpLabel := inpCategoryLabel(p.name, variantNameByUUID[p.uuid])
		effOp := p.opacity
		if isDefault[p.uuid] {
			effOp = defaultOp[p.uuid]
		} else if s, ok := slotByName[variantNameByUUID[p.uuid]]; ok && len(s.paramValues) > 0 {
			if slotOp := evalAllAt(s.paramValues)[p.uuid]; slotOp > inpOpacityThresh {
				effOp = slotOp
			}
		}
		var opacityPtr *uint16
		if effOp < 0.999 {
			q := uint16(math.Round(clampFloat(effOp, 0, 1) * 65535))
			opacityPtr = &q
		}
		lid := layerIDByUUID[p.uuid]
		marks, err := inpBuildMarksForPart(lid, p, finalImg, cx0, cy0, cw, ch, opacityPtr)
		if err != nil {
			return nil, err
		}
		layers = append(layers, pilot.Layer{
			ID:           lid,
			Name:         p.name,
			Group:        groupIDByLabel[grpLabel],
			Alternate:    !isDefault[p.uuid],
			VariantGroup: variantGroupByUUID[p.uuid],
			VariantName:  variantNameByUUID[p.uuid],
			Marks:        marks,
		})
	}

	title := strings.TrimSuffix(filepath.Base(inpPath), filepath.Ext(inpPath))
	if meta := doc.Meta(); meta != nil {
		if nm, ok := meta["name"].(string); ok && strings.TrimSpace(nm) != "" {
			title = strings.TrimSpace(nm)
		}
	}

	rev := pilot.Revision{
		ID:      "r001",
		Width:   canvasW,
		Height:  canvasH,
		Profile: pilot.RenderProfile,
		Brief: pilot.Brief{
			Title:  title,
			Prompt: fmt.Sprintf("Inochi2D .inp layered replay (%d parts, %d textures, %d parameters)", len(parts), len(doc.Textures), len(params)),
		},
		Groups: groups,
		Layers: layers,
	}
	if err := rev.FreezeAll(); err != nil {
		return nil, fmt.Errorf("E_SCHEMA: freeze INP revision: %w", err)
	}

	return &ProjectData{
		ProjectID:     title,
		IsDir:         false,
		Revisions:     []pilot.Revision{rev},
		ByID:          map[string]pilot.Revision{"r001": rev},
		VariantSwaps:  variantSwaps,
		VariantShows:  variantShows,
		VariantLabels: variantLabels,
		VariantOrder:  variantOrder,
	}, nil
}

// inpUnpremultiplyIfNeeded detects Inochi2D premultiplied-alpha PNG textures
// (semi-transparent pixels with rgb <= a+2 throughout) and converts them to
// straight-alpha NRGBA so progressive compositing avoids dark seam halos and
// darkened Multiply shadows.
func inpUnpremultiplyIfNeeded(img *image.NRGBA) *image.NRGBA {
	if img == nil {
		return nil
	}
	w, h := img.Rect.Dx(), img.Rect.Dy()
	semi := 0
	for y := range h {
		row := img.Pix[y*img.Stride : y*img.Stride+w*4]
		for x := 0; x < len(row); x += 4 {
			a := row[x+3]
			if a > 0 && a < 255 {
				semi++
				lim := int(a) + 2
				if int(row[x]) > lim || int(row[x+1]) > lim || int(row[x+2]) > lim {
					return img
				}
			}
		}
	}
	if semi == 0 {
		return img
	}
	for y := range h {
		row := img.Pix[y*img.Stride : y*img.Stride+w*4]
		for x := 0; x < len(row); x += 4 {
			a := int(row[x+3])
			if a > 0 && a < 255 {
				half := a / 2
				row[x] = uint8(min(255, (int(row[x])*255+half)/a))
				row[x+1] = uint8(min(255, (int(row[x+1])*255+half)/a))
				row[x+2] = uint8(min(255, (int(row[x+2])*255+half)/a))
			}
		}
	}
	return img
}

// inpBakeMasks bakes static Inochi2D Mask / DodgeMask references into src's pixel space.
func inpBakeMasks(src *image.NRGBA, dstBox [4]float64, masks []inpMaskRef, byUUID map[uint32]*inpNodePart, decodeTex func(uint32) (*image.NRGBA, error)) *image.NRGBA {
	w, h := src.Rect.Dx(), src.Rect.Dy()
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	copy(out.Pix, src.Pix)
	dw := dstBox[2] - dstBox[0]
	dh := dstBox[3] - dstBox[1]
	if dw <= 0 || dh <= 0 || w <= 0 || h <= 0 {
		return out
	}

	var incMasks, dodgeMasks []struct {
		img *image.NRGBA
		box [4]float64
	}
	for _, m := range masks {
		mp, ok := byUUID[m.sourceUUID]
		if !ok {
			continue
		}
		mimg, err := decodeTex(mp.texIdx)
		if err != nil {
			continue
		}
		if mp.subUV {
			mimg = inpRasterizeSubUVMesh(mimg, mp)
		}
		item := struct {
			img *image.NRGBA
			box [4]float64
		}{img: mimg, box: mp.bbox}
		if m.dodge {
			dodgeMasks = append(dodgeMasks, item)
		} else {
			incMasks = append(incMasks, item)
		}
	}
	if len(incMasks) == 0 && len(dodgeMasks) == 0 {
		return out
	}

	sampleAlpha := func(mimg *image.NRGBA, mbox [4]float64, wx, wy float64) float64 {
		mw := mbox[2] - mbox[0]
		mh := mbox[3] - mbox[1]
		if mw <= 0 || mh <= 0 {
			return 0
		}
		u := (wx - mbox[0]) / mw * float64(mimg.Rect.Dx())
		v := (wy - mbox[1]) / mh * float64(mimg.Rect.Dy())
		if u < 0 || u >= float64(mimg.Rect.Dx()) || v < 0 || v >= float64(mimg.Rect.Dy()) {
			return 0
		}
		sx := min(mimg.Rect.Dx()-1, max(0, int(u)))
		sy := min(mimg.Rect.Dy()-1, max(0, int(v)))
		off := mimg.PixOffset(mimg.Rect.Min.X+sx, mimg.Rect.Min.Y+sy)
		return float64(mimg.Pix[off+3]) / 255.0
	}

	for y := range h {
		wy := dstBox[1] + (float64(y)+0.5)/float64(h)*dh
		for x := range w {
			off := y*out.Stride + x*4
			a := out.Pix[off+3]
			if a == 0 {
				continue
			}
			wx := dstBox[0] + (float64(x)+0.5)/float64(w)*dw
			fac := 1.0
			if len(incMasks) > 0 {
				mA := 0.0
				for _, im := range incMasks {
					if v := sampleAlpha(im.img, im.box, wx, wy); v > mA {
						mA = v
					}
				}
				fac *= mA
			}
			for _, dm := range dodgeMasks {
				fac *= 1.0 - sampleAlpha(dm.img, dm.box, wx, wy)
			}
			if fac <= 0 {
				out.Pix[off+3] = 0
			} else if fac < 1 {
				out.Pix[off+3] = uint8(float64(a)*fac + 0.5)
			}
		}
	}
	return out
}

func inpDominantHex(img *image.NRGBA) string {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return "#a89898"
	}
	stepX := max(1, w/24)
	stepY := max(1, h/24)
	var sr, sg, sb, sw float64
	for y := b.Min.Y; y < b.Max.Y; y += stepY {
		for x := b.Min.X; x < b.Max.X; x += stepX {
			c := img.NRGBAAt(x, y)
			if c.A < 32 {
				continue
			}
			wt := float64(c.A) / 255.0
			sr += float64(c.R) * wt
			sg += float64(c.G) * wt
			sb += float64(c.B) * wt
			sw += wt
		}
	}
	if sw <= 0 {
		return "#b8a8a8"
	}
	r := uint8(clampFloat(math.Round(sr/sw), 0, 255))
	g := uint8(clampFloat(math.Round(sg/sw), 0, 255))
	bl := uint8(clampFloat(math.Round(sb/sw), 0, 255))
	return fmt.Sprintf("#%02x%02x%02x", r, g, bl)
}

func inpStageForPart(p *inpNodePart) pilot.Stage {
	lower := strings.ToLower(p.name)
	if p.blendMode != pilot.BlendNormal && p.blendMode != "" {
		return pilot.Shade
	}
	for _, kw := range []string{"shade", "shadow", "highlight", "hi_", "glow", "sparkle", "blush", "fx", "tear", "sweat", "anger", "rim", "shine", "angel", "crease", "ao"} {
		if strings.Contains(lower, kw) {
			return pilot.Shade
		}
	}
	for _, kw := range []string{"lash", "brow", "line", "outline", "pupil"} {
		if strings.Contains(lower, kw) {
			return pilot.Lineart
		}
	}
	return pilot.Base
}

func inpCategoryLabel(name, variantName string) string {
	lower := strings.ToLower(name)
	switch {
	case strings.HasPrefix(variantName, "prop:") || strings.HasPrefix(variantName, "gesture:") ||
		strings.Contains(lower, "prop_") || strings.Contains(lower, "prop-") ||
		strings.Contains(lower, "grip_") || strings.Contains(lower, "finger") || strings.Contains(lower, "hand"):
		return "道具与手势"
	case strings.HasPrefix(variantName, "expr:") || strings.HasPrefix(variantName, "fx:") ||
		strings.Contains(lower, "fx_") || strings.Contains(lower, "eye_fx"):
		return "表情与特效"
	case strings.Contains(lower, "petal") || strings.HasPrefix(variantName, "outfit:petal") || variantName == "combo:petal":
		return "此去人间"
	case strings.Contains(lower, "summer") || strings.HasPrefix(variantName, "outfit:summer") || variantName == "combo:summer":
		return "桃溪夏露"
	case strings.Contains(lower, "spring"):
		return "春日花信"
	case strings.Contains(lower, "hair") || strings.Contains(lower, "fringe") || strings.Contains(lower, "bang") || strings.Contains(lower, "sidelock") || strings.Contains(lower, "ahoge"):
		return "头发分层"
	case strings.Contains(lower, "eye") || strings.Contains(lower, "brow") || strings.Contains(lower, "lip") ||
		strings.Contains(lower, "mouth") || strings.Contains(lower, "nose") || strings.Contains(lower, "face") ||
		strings.Contains(lower, "cheek") || strings.Contains(lower, "sclera") || strings.Contains(lower, "tongue") ||
		strings.Contains(lower, "teeth") || strings.Contains(lower, "ear"):
		return "面部与五官"
	default:
		return "基础与阴影"
	}
}

func inpParseParams(payload map[string]any) []inpParamInfo {
	rawParams, _ := payload["param"].([]any)
	out := make([]inpParamInfo, 0, len(rawParams))
	for _, rp := range rawParams {
		pm, ok := rp.(map[string]any)
		if !ok {
			continue
		}
		name := inpString(pm["name"], "")
		if name == "" {
			continue
		}
		min0 := inpVecElem(pm["min"], 0, 0)
		max0 := inpVecElem(pm["max"], 0, 1)
		def0 := inpVecElem(pm["defaults"], 0, 0)
		defNorm := 0.0
		if math.Abs(max0-min0) > 1e-6 {
			defNorm = clampFloat((def0-min0)/(max0-min0), 0, 1)
		}
		var axis0 []float64
		if aps, ok := pm["axis_points"].([]any); ok && len(aps) > 0 {
			if ax0, ok := aps[0].([]any); ok {
				for _, av := range ax0 {
					axis0 = append(axis0, inpFloat(av, 0))
				}
			}
		}
		if len(axis0) == 0 {
			axis0 = []float64{0, 1}
		}
		opB := make(map[uint32][]float64)
		if bindings, ok := pm["bindings"].([]any); ok {
			for _, rb := range bindings {
				bm, ok := rb.(map[string]any)
				if !ok {
					continue
				}
				if inpString(bm["param_name"], "") != "opacity" {
					continue
				}
				uid := inpUint32(bm["node"])
				vals, ok := bm["values"].([]any)
				if !ok || len(vals) == 0 {
					continue
				}
				row := make([]float64, len(vals))
				for i, v := range vals {
					if vl, ok := v.([]any); ok && len(vl) > 0 {
						row[i] = inpFloat(vl[0], 1)
					} else {
						row[i] = inpFloat(v, 1)
					}
				}
				opB[uid] = row
			}
		}
		if len(opB) > 0 {
			out = append(out, inpParamInfo{
				name:       name,
				min0:       min0,
				max0:       max0,
				defNorm:    defNorm,
				axis0:      axis0,
				opBindings: opB,
			})
		}
	}
	return out
}

func (p inpParamInfo) evalOpacity(uid uint32, normVal float64) float64 {
	vals, ok := p.opBindings[uid]
	if !ok || len(vals) == 0 {
		return 1.0
	}
	if len(vals) == 1 || len(p.axis0) <= 1 {
		return clampFloat(vals[0], 0, 1)
	}
	u := clampFloat(normVal, 0, 1)
	if u <= p.axis0[0] {
		return clampFloat(vals[0], 0, 1)
	}
	n := min(len(p.axis0), len(vals))
	for i := 0; i < n-1; i++ {
		if u <= p.axis0[i+1] {
			span := p.axis0[i+1] - p.axis0[i]
			t := 0.0
			if span > 1e-6 {
				t = (u - p.axis0[i]) / span
			}
			return clampFloat(vals[i]*(1-t)+vals[i+1]*t, 0, 1)
		}
	}
	return clampFloat(vals[n-1], 0, 1)
}

func inpFindOutfitSwitcher(params []inpParamInfo, _ []*inpNodePart) *inpParamInfo {
	for i := range params {
		if params[i].name == "衣装切换" || params[i].name == "Outfit::Select" {
			if len(params[i].opBindings) >= 15 && len(params[i].axis0) >= 3 {
				return &params[i]
			}
		}
	}
	bestIdx := -1
	bestCnt := 0
	for i := range params {
		if len(params[i].axis0) >= 3 && len(params[i].opBindings) >= 30 && len(params[i].opBindings) > bestCnt {
			bestCnt = len(params[i].opBindings)
			bestIdx = i
		}
	}
	if bestIdx >= 0 {
		return &params[bestIdx]
	}
	return nil
}

func inpOutfitSlotMeta(_ string, keyIdx int, keyVal float64, parts []*inpNodePart, evalAllAt func(map[string]float64) map[uint32]float64, _ float64) (slotName, slotLabel, grp string) {
	// Detect dominant outfit prefix among newly visible parts at this key.
	_ = evalAllAt
	prefix := fmt.Sprintf("key%d", keyIdx)
	if math.Abs(keyVal-0.5) < 0.2 {
		for _, p := range parts {
			if strings.HasPrefix(strings.ToLower(p.name), "petal") {
				return "outfit:petal", "换装 · 此去人间", "此去人间"
			}
		}
		prefix = "mid"
	} else if math.Abs(keyVal-1.0) < 0.2 {
		for _, p := range parts {
			if strings.HasPrefix(strings.ToLower(p.name), "summer") {
				return "outfit:summer", "换装 · 桃溪夏露", "桃溪夏露"
			}
		}
		prefix = "alt"
	}
	return "outfit:" + prefix, fmt.Sprintf("换装 · 衣装 %d", keyIdx+1), "春日花信"
}

func inpCuratedSingleParamSlots(params []inpParamInfo) []inpSlotDef {
	byName := make(map[string]inpParamInfo, len(params))
	for _, p := range params {
		byName[p.name] = p
	}
	specs := []struct {
		name   string
		label  string
		group  string
		params map[string]float64
	}{
		{"prop:mic", "道具 · 持麦演唱", "道具与手势", map[string]float64{"右手持麦演唱": 1.0}},
		{"prop:sword", "道具 · 佩剑", "道具与手势", map[string]float64{"Prop::Sword": 1.0}},
		{"prop:gamepad", "道具 · 游戏手柄", "道具与手势", map[string]float64{"Prop::Gamepad": 1.0}},
		{"gesture:wave-up", "手势 · 高位挥手", "道具与手势", map[string]float64{"左手高位挥手": 1.0}},
		{"gesture:hands", "手势 · 差分切换", "道具与手势", map[string]float64{"左手手势差分": 1.0, "右手手势差分": 1.0, "HandFlip_L": 1.0, "HandFlip_R": 1.0}},
		{"expr:smile", "表情 · 笑眼", "表情与特效", map[string]float64{"笑眼": 1.0}},
		{"expr:mouth", "表情 · 口腔差分", "表情与特效", map[string]float64{"张口": 1.0, "CheekPuff": 1.0}},
		{"fx:eye", "眼部特效 · 星光泪滴", "表情与特效", map[string]float64{"EyeFX::Sparkle": 1.0, "EyeFX::Heart": 1.0, "EyeFX::Star": 1.0, "EyeFX::Tear": 1.0}},
		{"fx:face", "颜艺与氛围特效", "表情与特效", map[string]float64{"FX::DarkFace": 1.0, "FX::BlushLines": 1.0, "FX::Pale": 1.0, "FX::Sweat": 1.0, "FX::Anger": 1.0, "FX::DarkEye": 1.0, "FX::SwirlEye": 1.0, "FX::BrowMode": 1.0}},
		{"turn:head", "转面 · 侧脸差分", "面部与五官", map[string]float64{"头部左右": 1.0}},
	}
	var out []inpSlotDef
	for _, sp := range specs {
		pv := make(map[string]float64)
		for pn, val := range sp.params {
			if _, ok := byName[pn]; ok {
				pv[pn] = val
			}
		}
		if len(pv) > 0 {
			out = append(out, inpSlotDef{name: sp.name, label: sp.label, group: sp.group, paramValues: pv})
		}
	}
	return out
}

func closestAxisIndex(axis []float64, val float64) int {
	best := 0
	bestD := math.Inf(1)
	for i, v := range axis {
		if d := math.Abs(v - val); d < bestD {
			bestD = d
			best = i
		}
	}
	return best
}

func sanitizeLayerID(name string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(name) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_':
			b.WriteRune(r)
		case r > 127:
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	s := strings.Trim(b.String(), "-")
	if s == "" {
		return "part"
	}
	return s
}

func toNRGBA(img image.Image) *image.NRGBA {
	if n, ok := img.(*image.NRGBA); ok {
		return n
	}
	b := img.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := range b.Dy() {
		for x := range b.Dx() {
			dst.Set(x, y, color.NRGBAModel.Convert(img.At(b.Min.X+x, b.Min.Y+y)))
		}
	}
	return dst
}

func inpReadTransXY(n map[string]any) (float64, float64) {
	tr, _ := n["transform"].(map[string]any)
	return inpVecElem(tr["trans"], 0, 0), inpVecElem(tr["trans"], 1, 0)
}

func inpReadScaleXY(n map[string]any) (float64, float64) {
	tr, _ := n["transform"].(map[string]any)
	return inpVecElem(tr["scale"], 0, 1), inpVecElem(tr["scale"], 1, 1)
}

func inpPrimaryTexture(n map[string]any) uint32 {
	ts, ok := n["textures"].([]any)
	if !ok || len(ts) == 0 {
		return inoverify.NoTexture
	}
	return inpUint32(ts[0])
}

func inpReadMasks(n map[string]any) []inpMaskRef {
	raw, ok := n["masks"].([]any)
	if !ok || len(raw) == 0 {
		return nil
	}
	out := make([]inpMaskRef, 0, len(raw))
	for _, rm := range raw {
		mm, ok := rm.(map[string]any)
		if !ok {
			continue
		}
		src := inpUint32(mm["source"])
		if src == 0 {
			continue
		}
		dodge := strings.EqualFold(inpString(mm["mode"], "Mask"), "DodgeMask")
		out = append(out, inpMaskRef{sourceUUID: src, dodge: dodge})
	}
	return out
}

func inpReadMeshData(n map[string]any, wx, wy, wsx, wsy float64) (bbox [4]float64, worldVerts, uvs [][2]float64, indices []int, subUV, ok bool) {
	mesh, mok := n["mesh"].(map[string]any)
	if !mok {
		return bbox, nil, nil, nil, false, false
	}
	verts, vok := mesh["verts"].([]any)
	if !vok || len(verts) < 2 {
		return bbox, nil, nil, nil, false, false
	}
	ox := inpVecElem(mesh["origin"], 0, 0)
	oy := inpVecElem(mesh["origin"], 1, 0)
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	worldVerts = make([][2]float64, 0, len(verts)/2)
	for i := 0; i+1 < len(verts); i += 2 {
		vx := wx + (inpFloat(verts[i], 0)-ox)*wsx
		vy := wy + (inpFloat(verts[i+1], 0)-oy)*wsy
		worldVerts = append(worldVerts, [2]float64{vx, vy})
		if vx < minX {
			minX = vx
		}
		if vx > maxX {
			maxX = vx
		}
		if vy < minY {
			minY = vy
		}
		if vy > maxY {
			maxY = vy
		}
	}
	if maxX <= minX || maxY <= minY {
		return bbox, nil, nil, nil, false, false
	}
	bbox = [4]float64{minX, minY, maxX, maxY}

	if rawUVs, uok := mesh["uvs"].([]any); uok && len(rawUVs) >= len(worldVerts)*2 {
		uvs = make([][2]float64, 0, len(worldVerts))
		uMin, vMin := math.Inf(1), math.Inf(1)
		uMax, vMax := math.Inf(-1), math.Inf(-1)
		for i := range len(worldVerts) {
			u := inpFloat(rawUVs[i*2], 0)
			v := inpFloat(rawUVs[i*2+1], 0)
			uvs = append(uvs, [2]float64{u, v})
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
		if rawIdx, iok := mesh["indices"].([]any); iok && len(rawIdx) >= 3 {
			indices = make([]int, 0, len(rawIdx))
			for _, rv := range rawIdx {
				idx := int(inpFloat(rv, -1))
				if idx >= 0 && idx < len(worldVerts) {
					indices = append(indices, idx)
				}
			}
		}
		if len(indices) >= 3 && (uMin > 0.005 || uMax < 0.995 || vMin > 0.005 || vMax < 0.995) {
			subUV = true
		}
	}
	return bbox, worldVerts, uvs, indices, subUV, true
}

// inpRasterizeSubUVMesh renders a Part whose triangle mesh maps a sub-UV slice of a
// shared texture into p.bbox pixel space at native texel density.
func inpRasterizeSubUVMesh(tex *image.NRGBA, p *inpNodePart) *image.NRGBA {
	if tex == nil || p == nil || len(p.worldVerts) == 0 || len(p.uvs) != len(p.worldVerts) || len(p.indices) < 3 {
		return tex
	}
	texW, texH := tex.Rect.Dx(), tex.Rect.Dy()
	bw := p.bbox[2] - p.bbox[0]
	bh := p.bbox[3] - p.bbox[1]
	if texW <= 0 || texH <= 0 || bw <= 0 || bh <= 0 {
		return tex
	}

	uMin, vMin := math.Inf(1), math.Inf(1)
	uMax, vMax := math.Inf(-1), math.Inf(-1)
	for _, uv := range p.uvs {
		if uv[0] < uMin {
			uMin = uv[0]
		}
		if uv[0] > uMax {
			uMax = uv[0]
		}
		if uv[1] < vMin {
			vMin = uv[1]
		}
		if uv[1] > vMax {
			vMax = uv[1]
		}
	}
	uSpan := max(1e-4, clampFloat(uMax, 0, 1)-clampFloat(uMin, 0, 1))
	vSpan := max(1e-4, clampFloat(vMax, 0, 1)-clampFloat(vMin, 0, 1))
	outW := max(2, min(texW, int(math.Round(float64(texW)*uSpan))))
	outH := max(2, min(texH, int(math.Round(float64(texH)*vSpan))))
	out := image.NewNRGBA(image.Rect(0, 0, outW, outH))

	invBW := float64(outW) / bw
	invBH := float64(outH) / bh
	const edgeEps = -1e-4

	sampleTex := func(u, v float64) (r, g, b, a uint8) {
		fx := clampFloat(u, 0, 1)*float64(texW-1)
		fy := clampFloat(v, 0, 1)*float64(texH-1)
		x0 := int(math.Floor(fx))
		y0 := int(math.Floor(fy))
		x1 := min(texW-1, x0+1)
		y1 := min(texH-1, y0+1)
		tx := fx - float64(x0)
		ty := fy - float64(y0)
		p00 := tex.Pix[tex.PixOffset(tex.Rect.Min.X+x0, tex.Rect.Min.Y+y0):]
		p10 := tex.Pix[tex.PixOffset(tex.Rect.Min.X+x1, tex.Rect.Min.Y+y0):]
		p01 := tex.Pix[tex.PixOffset(tex.Rect.Min.X+x0, tex.Rect.Min.Y+y1):]
		p11 := tex.Pix[tex.PixOffset(tex.Rect.Min.X+x1, tex.Rect.Min.Y+y1):]
		w00 := (1 - tx) * (1 - ty)
		w10 := tx * (1 - ty)
		w01 := (1 - tx) * ty
		w11 := tx * ty
		a00, a10, a01, a11 := float64(p00[3]), float64(p10[3]), float64(p01[3]), float64(p11[3])
		af := a00*w00 + a10*w10 + a01*w01 + a11*w11
		if af <= 0.5 {
			return 0, 0, 0, 0
		}
		// Alpha-weighted bilinear interpolation avoids dark fringes along transparent texels.
		w00 *= a00
		w10 *= a10
		w01 *= a01
		w11 *= a11
		invA := 1.0 / af
		rf := (float64(p00[0])*w00 + float64(p10[0])*w10 + float64(p01[0])*w01 + float64(p11[0])*w11) * invA
		gf := (float64(p00[1])*w00 + float64(p10[1])*w10 + float64(p01[1])*w01 + float64(p11[1])*w11) * invA
		bf := (float64(p00[2])*w00 + float64(p10[2])*w10 + float64(p01[2])*w01 + float64(p11[2])*w11) * invA
		return uint8(clampFloat(rf+0.5, 0, 255)),
			uint8(clampFloat(gf+0.5, 0, 255)),
			uint8(clampFloat(bf+0.5, 0, 255)),
			uint8(clampFloat(af+0.5, 0, 255))
	}

	for t := 0; t+2 < len(p.indices); t += 3 {
		i0, i1, i2 := p.indices[t], p.indices[t+1], p.indices[t+2]
		x0 := (p.worldVerts[i0][0] - p.bbox[0]) * invBW
		y0 := (p.worldVerts[i0][1] - p.bbox[1]) * invBH
		x1 := (p.worldVerts[i1][0] - p.bbox[0]) * invBW
		y1 := (p.worldVerts[i1][1] - p.bbox[1]) * invBH
		x2 := (p.worldVerts[i2][0] - p.bbox[0]) * invBW
		y2 := (p.worldVerts[i2][1] - p.bbox[1]) * invBH

		denom := (y1-y2)*(x0-x2) + (x2-x1)*(y0-y2)
		if math.Abs(denom) < 1e-8 {
			continue
		}
		invDenom := 1.0 / denom

		bx0 := max(0, int(math.Floor(min(x0, min(x1, x2)))))
		bx1 := min(outW-1, int(math.Ceil(max(x0, max(x1, x2)))))
		by0 := max(0, int(math.Floor(min(y0, min(y1, y2)))))
		by1 := min(outH-1, int(math.Ceil(max(y0, max(y1, y2)))))
		uv0, uv1, uv2 := p.uvs[i0], p.uvs[i1], p.uvs[i2]

		for py := by0; py <= by1; py++ {
			cy := float64(py) + 0.5
			rowOff := py * out.Stride
			for px := bx0; px <= bx1; px++ {
				cx := float64(px) + 0.5
				w0 := ((y1-y2)*(cx-x2) + (x2-x1)*(cy-y2)) * invDenom
				w1 := ((y2-y0)*(cx-x2) + (x0-x2)*(cy-y2)) * invDenom
				w2 := 1.0 - w0 - w1
				if w0 < edgeEps || w1 < edgeEps || w2 < edgeEps {
					continue
				}
				u := w0*uv0[0] + w1*uv1[0] + w2*uv2[0]
				v := w0*uv0[1] + w1*uv1[1] + w2*uv2[1]
				r, g, b, a := sampleTex(u, v)
				if a == 0 {
					continue
				}
				off := rowOff + px*4
				if a >= out.Pix[off+3] {
					out.Pix[off] = r
					out.Pix[off+1] = g
					out.Pix[off+2] = b
					out.Pix[off+3] = a
				}
			}
		}
	}
	return out
}

func inpBlendMode(name string) string {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "normal":
		return pilot.BlendNormal
	case "multiply":
		return pilot.BlendMultiply
	case "screen":
		return pilot.BlendScreen
	case "overlay":
		return pilot.BlendOverlay
	case "softlight", "soft_light", "soft-light":
		return pilot.BlendSoftLight
	case "hardlight", "hard_light", "hard-light":
		return pilot.BlendHardLight
	case "add", "linearadd", "lineardodge":
		return pilot.BlendAdd
	case "darken":
		return pilot.BlendDarken
	case "lighten":
		return pilot.BlendLighten
	case "colordodge", "color_dodge", "color-dodge":
		return pilot.BlendColorDodge
	case "colorburn", "color_burn", "color-burn":
		return pilot.BlendColorBurn
	default:
		return pilot.BlendNormal
	}
}

func inpVecElem(v any, idx int, fallback float64) float64 {
	sl, ok := v.([]any)
	if !ok || idx < 0 || idx >= len(sl) {
		return fallback
	}
	return inpFloat(sl[idx], fallback)
}

func inpFloat(v any, fallback float64) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case float32:
		return float64(x)
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case json.Number:
		if f, err := x.Float64(); err == nil {
			return f
		}
	case string:
		if f, err := strconv.ParseFloat(x, 64); err == nil {
			return f
		}
	}
	return fallback
}

func inpUint32(v any) uint32 {
	switch x := v.(type) {
	case json.Number:
		if u, err := strconv.ParseUint(x.String(), 10, 32); err == nil {
			return uint32(u)
		}
		if f, err := x.Float64(); err == nil && f >= 0 {
			return uint32(f)
		}
	case float64:
		if x >= 0 {
			return uint32(x)
		}
	case int:
		if x >= 0 {
			return uint32(x)
		}
	case int64:
		if x >= 0 {
			return uint32(x)
		}
	}
	return 0
}

func inpString(v any, fallback string) string {
	if s, ok := v.(string); ok {
		return s
	}
	return fallback
}
