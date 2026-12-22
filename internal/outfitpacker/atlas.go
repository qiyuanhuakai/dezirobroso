package outfitpacker

import (
	"bytes"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"math"
	"sort"
)

// AtlasOptions configures MaxRects shared texture atlas compaction.
type AtlasOptions struct {
	MaxAtlasSize int
	PaddingPx    int
}

// AtlasReport summarizes the result of CompactINPAtlasesMaxRects.
type AtlasReport struct {
	InputTextures  int
	OutputTextures int
	PackedParts    int
	InputBytes     int
	OutputBytes    int
	SavingsRatio   float64
}

func normalizeAtlasOptions(opts AtlasOptions) AtlasOptions {
	if opts.MaxAtlasSize == 0 {
		opts.MaxAtlasSize = 2048
	}
	if opts.MaxAtlasSize < 128 {
		opts.MaxAtlasSize = 128
	}
	if opts.MaxAtlasSize > 8192 {
		opts.MaxAtlasSize = 8192
	}
	if opts.PaddingPx < 0 {
		opts.PaddingPx = 0
	}
	if opts.PaddingPx > 32 {
		opts.PaddingPx = 32
	}
	return opts
}

func toNRGBA(src image.Image) *image.NRGBA {
	if nrgba, ok := src.(*image.NRGBA); ok {
		return nrgba
	}
	b := src.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	return dst
}

// computeSafeCropRect returns a crop rectangle covering all non-transparent pixels
// with at least a 2px safety margin, unioned with the mesh UV bounds (when within [0,1])
// so zero painted pixels are lost and all remapped UVs remain strictly inside [0,1].
func computeSafeCropRect(img *image.NRGBA, uvs []float64) image.Rectangle {
	w := img.Rect.Dx()
	h := img.Rect.Dy()
	full := image.Rect(0, 0, w, h)
	if w <= 0 || h <= 0 {
		return full
	}

	minX, minY := w, h
	maxX, maxY := -1, -1
	for y := 0; y < h; y++ {
		off := y * img.Stride
		for x := 0; x < w; x++ {
			if img.Pix[off+x*4+3] != 0 {
				if x < minX {
					minX = x
				}
				if x > maxX {
					maxX = x
				}
				if y < minY {
					minY = y
				}
				if y > maxY {
					maxY = y
				}
			}
		}
	}

	if maxX < 0 {
		// Fully transparent image: keep a tiny 4x4 rect (or full if smaller).
		cw := minInt(w, 4)
		ch := minInt(h, 4)
		return image.Rect(0, 0, cw, ch)
	}

	const margin = 2
	x0 := maxInt(0, minX-margin)
	y0 := maxInt(0, minY-margin)
	x1 := minInt(w, maxX+1+margin)
	y1 := minInt(h, maxY+1+margin)

	if len(uvs) >= 2 {
		minU, maxU := math.Inf(1), math.Inf(-1)
		minV, maxV := math.Inf(1), math.Inf(-1)
		valid := true
		for i := 0; i+1 < len(uvs); i += 2 {
			u, v := uvs[i], uvs[i+1]
			if math.IsNaN(u) || math.IsInf(u, 0) || math.IsNaN(v) || math.IsInf(v, 0) ||
				u < 0 || u > 1 || v < 0 || v > 1 {
				valid = false
				break
			}
			if u < minU {
				minU = u
			}
			if u > maxU {
				maxU = u
			}
			if v < minV {
				minV = v
			}
			if v > maxV {
				maxV = v
			}
		}
		if valid && maxU >= minU && maxV >= minV {
			ux0 := maxInt(0, int(math.Floor(minU*float64(w))))
			uy0 := maxInt(0, int(math.Floor(minV*float64(h))))
			ux1 := minInt(w, int(math.Ceil(maxU*float64(w))))
			uy1 := minInt(h, int(math.Ceil(maxV*float64(h))))
			x0 = minInt(x0, ux0)
			y0 = minInt(y0, uy0)
			x1 = maxInt(x1, ux1)
			y1 = maxInt(y1, uy1)
		}
	}

	if x1 <= x0 || y1 <= y0 {
		return full
	}
	return image.Rect(x0, y0, x1, y1)
}

type maxRectsItem struct {
	texIdx int
	node   map[string]any
	img    *image.NRGBA
	origW  int
	origH  int
	crop   image.Rectangle
	uvs    []float64
	page   int
	dst    image.Point
}

type maxRectsPage struct {
	maxSize   int
	pad       int
	freeRects []image.Rectangle
	items     []*maxRectsItem
	usedW     int
	usedH     int
}

func newMaxRectsPage(maxSize, pad int) *maxRectsPage {
	inner := image.Rect(pad, pad, maxSize-pad, maxSize-pad)
	return &maxRectsPage{
		maxSize:   maxSize,
		pad:       pad,
		freeRects: []image.Rectangle{inner},
	}
}

func (p *maxRectsPage) scoreRect(w, h int) (pos image.Point, shortSide, longSide int, ok bool) {
	shortSide = math.MaxInt
	longSide = math.MaxInt
	for _, fr := range p.freeRects {
		if fr.Dx() >= w && fr.Dy() >= h {
			leftX := fr.Dx() - w
			leftY := fr.Dy() - h
			ss := minInt(leftX, leftY)
			ls := maxInt(leftX, leftY)
			if ss < shortSide || (ss == shortSide && ls < longSide) {
				pos = fr.Min
				shortSide = ss
				longSide = ls
				ok = true
			}
		}
	}
	return pos, shortSide, longSide, ok
}

func (p *maxRectsPage) place(item *maxRectsItem, pos image.Point) {
	cw := item.crop.Dx()
	ch := item.crop.Dy()
	placed := image.Rect(pos.X, pos.Y, pos.X+cw, pos.Y+ch)
	// Reserve padding around the placed rectangle so adjacent items stay separated by PaddingPx.
	blocked := image.Rect(
		maxInt(0, placed.Min.X-p.pad),
		maxInt(0, placed.Min.Y-p.pad),
		minInt(p.maxSize, placed.Max.X+p.pad),
		minInt(p.maxSize, placed.Max.Y+p.pad),
	)

	next := make([]image.Rectangle, 0, len(p.freeRects)+4)
	for _, fr := range p.freeRects {
		if !fr.Overlaps(blocked) {
			next = append(next, fr)
			continue
		}
		if blocked.Min.X > fr.Min.X && blocked.Min.X < fr.Max.X {
			next = append(next, image.Rect(fr.Min.X, fr.Min.Y, blocked.Min.X, fr.Max.Y))
		}
		if blocked.Max.X < fr.Max.X && blocked.Max.X > fr.Min.X {
			next = append(next, image.Rect(blocked.Max.X, fr.Min.Y, fr.Max.X, fr.Max.Y))
		}
		if blocked.Min.Y > fr.Min.Y && blocked.Min.Y < fr.Max.Y {
			next = append(next, image.Rect(fr.Min.X, fr.Min.Y, fr.Max.X, blocked.Min.Y))
		}
		if blocked.Max.Y < fr.Max.Y && blocked.Max.Y > fr.Min.Y {
			next = append(next, image.Rect(fr.Min.X, blocked.Max.Y, fr.Max.X, fr.Max.Y))
		}
	}

	// Prune rectangles completely contained in another free rectangle.
	pruned := next[:0]
	for i := range next {
		if next[i].Empty() {
			continue
		}
		contained := false
		for j := range next {
			if i == j || next[j].Empty() {
				continue
			}
			if next[i].In(next[j]) {
				contained = true
				break
			}
		}
		if !contained {
			pruned = append(pruned, next[i])
		}
	}
	p.freeRects = pruned

	item.dst = pos
	p.items = append(p.items, item)
	if endX := placed.Max.X + p.pad; endX > p.usedW {
		p.usedW = minInt(p.maxSize, endX)
	}
	if endY := placed.Max.Y + p.pad; endY > p.usedH {
		p.usedH = minInt(p.maxSize, endY)
	}
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// CompactINPAtlasesMaxRects trims transparent margins from eligible single-user PNG Part
// textures, packs them into shared RGBA PNG atlas pages using MaxRects Best-Short-Side-Fit,
// linearly remaps each packed part's mesh.uvs, and re-encodes valid .inp bytes preserving EXT_SECT.
func CompactINPAtlasesMaxRects(data []byte, opts AtlasOptions) ([]byte, *AtlasReport, error) {
	opts = normalizeAtlasOptions(opts)
	parsed, err := parseINPBytes(data)
	if err != nil {
		return nil, nil, err
	}

	report := &AtlasReport{
		InputTextures: len(parsed.Textures),
	}
	for _, t := range parsed.Textures {
		report.InputBytes += len(t.Data)
	}

	if len(parsed.Textures) <= 1 {
		report.OutputTextures = len(parsed.Textures)
		report.OutputBytes = report.InputBytes
		out, err := encodeINPBytes(parsed)
		return out, report, err
	}

	// Count all texture references across the entire node tree.
	texRefCount := make(map[int]int, len(parsed.Textures))
	partNodes := make([]map[string]any, 0)
	var scan func(n map[string]any)
	scan = func(n map[string]any) {
		if n == nil {
			return
		}
		if slots := jsonSlice(n["textures"]); len(slots) > 0 {
			for _, sv := range slots {
				tu, ok := jsonUint64(sv)
				if ok && tu != unusedTextureSlot && int(tu) < len(parsed.Textures) {
					texRefCount[int(tu)]++
				}
			}
		}
		if isPartNode(n) {
			partNodes = append(partNodes, n)
		}
		for _, ch := range jsonSlice(n["children"]) {
			if cm := jsonMap(ch); cm != nil {
				scan(cm)
			}
		}
	}
	scan(jsonMap(parsed.Doc["nodes"]))

	thumbIdx := -1
	if meta := jsonMap(parsed.Doc["meta"]); meta != nil {
		if tid, ok := jsonUint64(meta["thumbnailId"]); ok && tid != unusedTextureSlot {
			thumbIdx = int(tid)
		}
	}

	maxInner := opts.MaxAtlasSize - 2*opts.PaddingPx
	if maxInner <= 0 {
		report.OutputTextures = len(parsed.Textures)
		report.OutputBytes = report.InputBytes
		out, err := encodeINPBytes(parsed)
		return out, report, err
	}

	eligible := make([]*maxRectsItem, 0)
	for _, n := range partNodes {
		slots := jsonSlice(n["textures"])
		if len(slots) == 0 {
			continue
		}
		primaryU, ok := jsonUint64(slots[0])
		if !ok || primaryU == unusedTextureSlot || int(primaryU) >= len(parsed.Textures) {
			continue
		}
		texIdx := int(primaryU)

		// Skip thumbnail texture and textures referenced by multiple parts/slots.
		if texIdx == thumbIdx || texRefCount[texIdx] != 1 {
			continue
		}

		// Skip multi-texture/material-map parts where extra slots != 4294967295.
		hasMaterialMap := false
		for s := 1; s < len(slots); s++ {
			su, ok := jsonUint64(slots[s])
			if ok && su != unusedTextureSlot {
				hasMaterialMap = true
				break
			}
		}
		if hasMaterialMap {
			continue
		}

		tex := parsed.Textures[texIdx]
		if tex.Encoding != 0 {
			continue
		}

		mesh := jsonMap(n["mesh"])
		if mesh == nil {
			continue
		}
		uvRaw := jsonSlice(mesh["uvs"])
		if len(uvRaw) < 2 || len(uvRaw)%2 != 0 {
			continue
		}
		uvs := make([]float64, len(uvRaw))
		uvOK := true
		for i, v := range uvRaw {
			f, ok := jsonFloat64(v)
			if !ok {
				uvOK = false
				break
			}
			uvs[i] = f
		}
		if !uvOK {
			continue
		}

		decoded, err := png.Decode(bytes.NewReader(tex.Data))
		if err != nil {
			continue
		}
		nrgba := toNRGBA(decoded)
		crop := computeSafeCropRect(nrgba, uvs)
		if crop.Dx() > maxInner || crop.Dy() > maxInner {
			continue
		}

		eligible = append(eligible, &maxRectsItem{
			texIdx: texIdx,
			node:   n,
			img:    nrgba,
			origW:  nrgba.Rect.Dx(),
			origH:  nrgba.Rect.Dy(),
			crop:   crop,
			uvs:    uvs,
		})
	}

	if len(eligible) < 2 {
		report.OutputTextures = len(parsed.Textures)
		report.OutputBytes = report.InputBytes
		out, err := encodeINPBytes(parsed)
		return out, report, err
	}

	// Deterministic sort: tallest/widest first, then area, then texture index.
	sort.Slice(eligible, func(i, j int) bool {
		mi := maxInt(eligible[i].crop.Dx(), eligible[i].crop.Dy())
		mj := maxInt(eligible[j].crop.Dx(), eligible[j].crop.Dy())
		if mi != mj {
			return mi > mj
		}
		ai := eligible[i].crop.Dx() * eligible[i].crop.Dy()
		aj := eligible[j].crop.Dx() * eligible[j].crop.Dy()
		if ai != aj {
			return ai > aj
		}
		return eligible[i].texIdx < eligible[j].texIdx
	})

	pages := make([]*maxRectsPage, 0)
	for _, item := range eligible {
		cw := item.crop.Dx()
		ch := item.crop.Dy()
		bestPage := -1
		bestPos := image.Point{}
		bestSS := math.MaxInt
		bestLS := math.MaxInt
		for pi, pg := range pages {
			pos, ss, ls, ok := pg.scoreRect(cw, ch)
			if ok && (ss < bestSS || (ss == bestSS && ls < bestLS)) {
				bestPage = pi
				bestPos = pos
				bestSS = ss
				bestLS = ls
			}
		}
		if bestPage == -1 {
			pg := newMaxRectsPage(opts.MaxAtlasSize, opts.PaddingPx)
			pos, _, _, ok := pg.scoreRect(cw, ch)
			if !ok {
				continue
			}
			bestPage = len(pages)
			bestPos = pos
			pages = append(pages, pg)
		}
		item.page = bestPage
		pages[bestPage].place(item, bestPos)
	}

	// Only materialize atlas pages that actually combine >= 2 textures.
	packedTexToAtlas := make(map[int]int)
	newTextures := make([]inpTexture, 0, len(parsed.Textures))
	packedItems := make(map[int]*maxRectsItem)

	pageAtlasTexIdx := make([]int, len(pages))
	for i := range pageAtlasTexIdx {
		pageAtlasTexIdx[i] = -1
	}

	for pi, pg := range pages {
		if len(pg.items) < 2 {
			continue
		}
		atlasW := pg.usedW
		atlasH := pg.usedH
		if atlasW <= 0 || atlasH <= 0 {
			continue
		}
		canvas := image.NewNRGBA(image.Rect(0, 0, atlasW, atlasH))
		for _, item := range pg.items {
			dstRect := image.Rect(item.dst.X, item.dst.Y, item.dst.X+item.crop.Dx(), item.dst.Y+item.crop.Dy())
			draw.Draw(canvas, dstRect, item.img, item.crop.Min, draw.Src)
		}
		var pngBuf bytes.Buffer
		if err := png.Encode(&pngBuf, canvas); err != nil {
			return nil, nil, fmt.Errorf("outfitpacker: encode atlas page %d: %w", pi, err)
		}
		atlasTexIdx := len(newTextures)
		newTextures = append(newTextures, inpTexture{
			Encoding: 0,
			Data:     pngBuf.Bytes(),
		})
		pageAtlasTexIdx[pi] = atlasTexIdx
		for _, item := range pg.items {
			packedTexToAtlas[item.texIdx] = atlasTexIdx
			packedItems[item.texIdx] = item
		}
	}

	if len(packedItems) == 0 {
		report.OutputTextures = len(parsed.Textures)
		report.OutputBytes = report.InputBytes
		out, err := encodeINPBytes(parsed)
		return out, report, err
	}

	// Append all non-packed original textures and record index remapping.
	oldToNewTex := make(map[int]int, len(parsed.Textures))
	for oldIdx, tex := range parsed.Textures {
		if atlasIdx, packed := packedTexToAtlas[oldIdx]; packed {
			oldToNewTex[oldIdx] = atlasIdx
			continue
		}
		oldToNewTex[oldIdx] = len(newTextures)
		newTextures = append(newTextures, tex)
	}

	// Remap node texture slots and packed part UVs.
	var rewriteNodes func(n map[string]any)
	rewriteNodes = func(n map[string]any) {
		if n == nil {
			return
		}
		if slots := jsonSlice(n["textures"]); len(slots) > 0 {
			newSlots := make([]uint64, len(slots))
			for s, sv := range slots {
				tu, ok := jsonUint64(sv)
				if !ok || tu == unusedTextureSlot || int(tu) >= len(parsed.Textures) {
					newSlots[s] = unusedTextureSlot
					continue
				}
				newSlots[s] = uint64(oldToNewTex[int(tu)])
			}
			// Remap UVs if this node's primary texture was packed into an atlas.
			if primaryU, ok := jsonUint64(slots[0]); ok && primaryU != unusedTextureSlot {
				if item, packed := packedItems[int(primaryU)]; packed {
					pg := pages[item.page]
					atlasW := float64(pg.usedW)
					atlasH := float64(pg.usedH)
					origW := float64(item.origW)
					origH := float64(item.origH)
					cropX0 := float64(item.crop.Min.X)
					cropY0 := float64(item.crop.Min.Y)
					dstX := float64(item.dst.X)
					dstY := float64(item.dst.Y)

					newUVs := make([]float64, len(item.uvs))
					for i := 0; i+1 < len(item.uvs); i += 2 {
						u := (dstX + (item.uvs[i]*origW - cropX0)) / atlasW
						v := (dstY + (item.uvs[i+1]*origH - cropY0)) / atlasH
						if u < 0 {
							u = 0
						} else if u > 1 {
							u = 1
						}
						if v < 0 {
							v = 0
						} else if v > 1 {
							v = 1
						}
						newUVs[i] = u
						newUVs[i+1] = v
					}
					if mesh := jsonMap(n["mesh"]); mesh != nil {
						mesh["uvs"] = newUVs
					}
				}
			}
			n["textures"] = newSlots
		}
		for _, ch := range jsonSlice(n["children"]) {
			if cm := jsonMap(ch); cm != nil {
				rewriteNodes(cm)
			}
		}
	}
	rewriteNodes(jsonMap(parsed.Doc["nodes"]))

	if meta := jsonMap(parsed.Doc["meta"]); meta != nil && thumbIdx >= 0 {
		if mapped, ok := oldToNewTex[thumbIdx]; ok {
			meta["thumbnailId"] = uint64(mapped)
		}
	}

	parsed.Textures = newTextures
	outBytes, err := encodeINPBytes(parsed)
	if err != nil {
		return nil, nil, err
	}

	report.OutputTextures = len(newTextures)
	report.PackedParts = len(packedItems)
	for _, t := range newTextures {
		report.OutputBytes += len(t.Data)
	}
	report.SavingsRatio = ratioSaved(report.InputBytes, report.OutputBytes)

	return outBytes, report, nil
}
