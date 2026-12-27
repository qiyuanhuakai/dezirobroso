package pilot

import (
	"crypto/sha256"
	"encoding/hex"
	"image"
	"math"
	"sync"
)

type rasterStrokeMode uint8

const (
	rasterStrokeContour rasterStrokeMode = iota
	rasterStrokeSerpentine
)

type rasterStrokeField struct {
	gw, gh  int
	timeMap []float32 // normalized arrival time in [0, 1]; > 1 means untouched transparent cell
	tipPath [][2]float64 // normalized texture coordinates [u, v] in [0, 1] x [0, 1]
	mode    rasterStrokeMode
}

type rasterFieldCacheEntry struct {
	field *rasterStrokeField
	tick  uint64
}

var (
	rasterFieldCacheMu   sync.Mutex
	rasterFieldCache     = make(map[string]*rasterFieldCacheEntry)
	rasterFieldCacheTick uint64
)

const maxRasterFieldCacheEntries = 900

func resolveRasterStrokeMode(style RevealStyle, stage Stage) rasterStrokeMode {
	if style == RevealContour || style == RevealStroke || (style == RevealAuto && stage == Lineart) {
		return rasterStrokeContour
	}
	return rasterStrokeSerpentine
}

func groupNeedsOffscreen(g LayerGroup) bool {
	return g.Hidden ||
		g.opacity() < 65535 ||
		!isNormalBlend(g.BlendMode) ||
		(g.ColorSpace != "" && g.ColorSpace != ColorSpaceSRGB) ||
		g.BlurRadius > 0 ||
		(g.ColorAdjust != nil && !g.ColorAdjust.IsZero()) ||
		len(g.Effects) > 0 ||
		g.Mask != nil ||
		g.LineartTint != nil ||
		g.Symmetry != nil ||
		g.Warp != nil
}

func getRasterStrokeFieldCached(spec *RasterImageSpec, src *image.NRGBA, mode rasterStrokeMode) *rasterStrokeField {
	if spec == nil {
		return nil
	}
	sum := sha256.Sum256([]byte(spec.DataBase64))
	modeTag := "s"
	if mode == rasterStrokeContour {
		modeTag = "c"
	}
	key := hex.EncodeToString(sum[:12]) + ":" + modeTag

	rasterFieldCacheMu.Lock()
	rasterFieldCacheTick++
	if ent, ok := rasterFieldCache[key]; ok {
		ent.tick = rasterFieldCacheTick
		f := ent.field
		rasterFieldCacheMu.Unlock()
		return f
	}
	rasterFieldCacheMu.Unlock()

	if src == nil {
		decoded, err := spec.Decode()
		if err != nil || decoded == nil {
			return nil
		}
		src = decoded
	}

	var f *rasterStrokeField
	if mode == rasterStrokeContour {
		f = buildContourStrokeField(src)
	} else {
		f = buildSerpentineStrokeField(src)
	}

	rasterFieldCacheMu.Lock()
	rasterFieldCacheTick++
	if len(rasterFieldCache) >= maxRasterFieldCacheEntries {
		var evictKey string
		var evictTick uint64
		first := true
		for k, v := range rasterFieldCache {
			if first || v.tick < evictTick {
				evictKey, evictTick, first = k, v.tick, false
			}
		}
		delete(rasterFieldCache, evictKey)
	}
	rasterFieldCache[key] = &rasterFieldCacheEntry{field: f, tick: rasterFieldCacheTick}
	rasterFieldCacheMu.Unlock()
	return f
}

func getRasterStrokeField(spec *RasterImageSpec, src *image.NRGBA, mode rasterStrokeMode) *rasterStrokeField {
	return getRasterStrokeFieldCached(spec, src, mode)
}

func (f *rasterStrokeField) sampleTime(uNorm, vNorm float64) float32 {
	if f == nil || f.gw <= 0 || f.gh <= 0 {
		return 0
	}
	gx := int(math.Floor(uNorm * float64(f.gw)))
	gy := int(math.Floor(vNorm * float64(f.gh)))
	if gx < 0 {
		gx = 0
	} else if gx >= f.gw {
		gx = f.gw - 1
	}
	if gy < 0 {
		gy = 0
	} else if gy >= f.gh {
		gy = f.gh - 1
	}
	return f.timeMap[gy*f.gw+gx]
}

func (f *rasterStrokeField) tipAt(p float64) (uNorm, vNorm, dirU, dirV float64, ok bool) {
	if f == nil || len(f.tipPath) == 0 {
		return 0.5, 0.5, 1, 0, false
	}
	if len(f.tipPath) == 1 {
		pt := f.tipPath[0]
		return pt[0], pt[1], 1, 0, true
	}
	cl := clamp01(p)
	idxF := cl * float64(len(f.tipPath)-1)
	i0 := int(math.Floor(idxF))
	if i0 >= len(f.tipPath)-1 {
		i0 = len(f.tipPath) - 2
	}
	frac := idxF - float64(i0)
	p0 := f.tipPath[i0]
	p1 := f.tipPath[i0+1]
	uNorm = p0[0] + (p1[0]-p0[0])*frac
	vNorm = p0[1] + (p1[1]-p0[1])*frac
	du := p1[0] - p0[0]
	dv := p1[1] - p0[1]
	mag := math.Hypot(du, dv)
	if mag > 1e-6 {
		dirU, dirV = du/mag, dv/mag
	} else {
		dirU, dirV = 1, 0
	}
	return uNorm, vNorm, dirU, dirV, true
}

func buildWorkingAlphaGrid(src *image.NRGBA, maxDim int) (gw, gh int, occ []bool) {
	sw, sh := src.Rect.Dx(), src.Rect.Dy()
	if sw <= 0 || sh <= 0 {
		return 1, 1, []bool{false}
	}
	scale := 1.0
	if max(sw, sh) > maxDim {
		scale = float64(maxDim) / float64(max(sw, sh))
	}
	gw = max(2, int(math.Round(float64(sw)*scale)))
	gh = max(2, int(math.Round(float64(sh)*scale)))
	occ = make([]bool, gw*gh)

	for gy := range gh {
		y0 := int(math.Floor(float64(gy) * float64(sh) / float64(gh)))
		y1 := max(y0+1, int(math.Ceil(float64(gy+1)*float64(sh)/float64(gh))))
		if y1 > sh {
			y1 = sh
		}
		for gx := range gw {
			x0 := int(math.Floor(float64(gx) * float64(sw) / float64(gw)))
			x1 := max(x0+1, int(math.Ceil(float64(gx+1)*float64(sw)/float64(gw))))
			if x1 > sw {
				x1 = sw
			}
			hit := false
			for sy := y0; sy < y1 && !hit; sy++ {
				row := src.Pix[(src.Rect.Min.Y+sy)*src.Stride:]
				for sx := x0; sx < x1; sx++ {
					if row[(src.Rect.Min.X+sx)*4+3] >= 24 {
						hit = true
						break
					}
				}
			}
			occ[gy*gw+gx] = hit
		}
	}
	return gw, gh, occ
}

// buildContourStrokeField builds a natural hand-drawn contour-walking reveal map
// and synchronized tip trajectory for lineart raster marks.
func buildContourStrokeField(src *image.NRGBA) *rasterStrokeField {
	gw, gh, occ := buildWorkingAlphaGrid(src, 180)
	timeMap := make([]float32, gw*gh)
	for i := range timeMap {
		timeMap[i] = 2.0
	}

	type pt struct{ x, y int }
	var pts []pt
	for gy := range gh {
		for gx := range gw {
			if occ[gy*gw+gx] {
				pts = append(pts, pt{gx, gy})
			}
		}
	}
	if len(pts) == 0 {
		return &rasterStrokeField{gw: gw, gh: gh, timeMap: timeMap, mode: rasterStrokeContour}
	}

	// Subsample dense ink masks slightly only during ordering, keeping >= 1600 points for smooth traces.
	stride := 1
	if len(pts) > 2200 {
		stride = max(2, int(math.Sqrt(float64(len(pts))/1600.0)))
	}
	var walkPts []pt
	if stride == 1 {
		walkPts = pts
	} else {
		for _, p := range pts {
			if p.x%stride == 0 && p.y%stride == 0 {
				walkPts = append(walkPts, p)
			}
		}
		if len(walkPts) == 0 {
			walkPts = pts
		}
	}

	visited := make([]bool, gw*gh)
	// Map walk points into a lookup slice for connected 8-neighbor traversal.
	walkable := make([]bool, gw*gh)
	for _, p := range walkPts {
		walkable[p.y*gw+p.x] = true
	}

	// Start at top-most, left-most ink point (classic top-down pen flow).
	cur := walkPts[0]
	order := make([]pt, 0, len(walkPts))
	step := max(1, stride)
	var prevDX, prevDY int

	for len(order) < len(walkPts) {
		idx := cur.y*gw + cur.x
		if !visited[idx] {
			visited[idx] = true
			order = append(order, cur)
		}
		if len(order) >= len(walkPts) {
			break
		}

		// 1. Prefer immediate connected neighbor following previous tangent direction.
		found := false
		bestScore := -1e9
		var next pt
		for dy := -step; dy <= step; dy += step {
			ny := cur.y + dy
			if ny < 0 || ny >= gh {
				continue
			}
			for dx := -step; dx <= step; dx += step {
				if dx == 0 && dy == 0 {
					continue
				}
				nx := cur.x + dx
				if nx < 0 || nx >= gw {
					continue
				}
				nIdx := ny*gw + nx
				if walkable[nIdx] && !visited[nIdx] {
					dist := math.Hypot(float64(dx), float64(dy))
					dot := float64(dx*prevDX + dy*prevDY)
					score := -dist*2.0 + dot*0.6
					if score > bestScore {
						bestScore = score
						next = pt{nx, ny}
						found = true
					}
				}
			}
		}
		if found {
			prevDX = next.x - cur.x
			prevDY = next.y - cur.y
			cur = next
			continue
		}

		// 2. Jump to the nearest unvisited ink point (smooth pen lift across separated strokes).
		bestD2 := math.MaxInt
		var jumpPt pt
		foundJump := false
		for _, cand := range walkPts {
			cIdx := cand.y*gw + cand.x
			if visited[cIdx] {
				continue
			}
			dx := cand.x - cur.x
			dy := cand.y - cur.y
			d2 := dx*dx + dy*dy
			// Slight top-bias so disconnected elements progress gracefully top-to-bottom.
			if dy > 0 {
				d2 += 0
			} else {
				d2 += 4
			}
			if d2 < bestD2 {
				bestD2 = d2
				jumpPt = cand
				foundJump = true
			}
		}
		if !foundJump {
			break
		}
		prevDX, prevDY = 0, 0
		cur = jumpPt
	}

	// Stamp arrival times along walk order + small dilation so edge pixels match their centerline.
	nOrd := len(order)
	for i, p := range order {
		tVal := float32(i) / float32(max(1, nOrd-1))
		rad := max(1, stride)
		for dy := -rad; dy <= rad; dy++ {
			ny := p.y + dy
			if ny < 0 || ny >= gh {
				continue
			}
			for dx := -rad; dx <= rad; dx++ {
				nx := p.x + dx
				if nx < 0 || nx >= gw {
					continue
				}
				ni := ny*gw + nx
				if tVal < timeMap[ni] {
					timeMap[ni] = tVal
				}
			}
		}
	}
	// Fill any remaining uncovered opaque pixels from nearest stamped neighbor.
	for _, p := range pts {
		idx := p.y*gw + p.x
		if timeMap[idx] <= 1.0 {
			continue
		}
		bestT := float32(0.0)
		bestD2 := math.MaxInt
		for _, o := range order {
			d2 := (o.x-p.x)*(o.x-p.x) + (o.y-p.y)*(o.y-p.y)
			if d2 < bestD2 {
				bestD2 = d2
				bestT = timeMap[o.y*gw+o.x]
			}
		}
		timeMap[idx] = bestT
	}

	// Sample 64..128 smooth points for tipPath.
	targetSamples := min(128, max(2, nOrd))
	tipPath := make([][2]float64, targetSamples)
	for k := range targetSamples {
		oi := int(math.Round(float64(k) * float64(nOrd-1) / float64(max(1, targetSamples-1))))
		p := order[oi]
		tipPath[k] = [2]float64{(float64(p.x) + 0.5) / float64(gw), (float64(p.y) + 0.5) / float64(gh)}
	}
	return &rasterStrokeField{
		gw:      gw,
		gh:      gh,
		timeMap: timeMap,
		tipPath: tipPath,
		mode:    rasterStrokeContour,
	}
}

// buildSerpentineStrokeField constructs alternating back-and-forth broad-brush zig-zag
// sweeps clipped tightly to the opaque silhouette on every band, so base fills and
// shading visibly sweep across the form behind the moving brush head.
func buildSerpentineStrokeField(src *image.NRGBA) *rasterStrokeField {
	gw, gh, occ := buildWorkingAlphaGrid(src, 140)
	timeMap := make([]float32, gw*gh)
	for i := range timeMap {
		timeMap[i] = 2.0
	}

	minX, minY, maxX, maxY := gw, gh, -1, -1
	for gy := range gh {
		for gx := range gw {
			if !occ[gy*gw+gx] {
				continue
			}
			if gx < minX {
				minX = gx
			}
			if gx > maxX {
				maxX = gx
			}
			if gy < minY {
				minY = gy
			}
			if gy > maxY {
				maxY = gy
			}
		}
	}
	if maxX < minX {
		return &rasterStrokeField{gw: gw, gh: gh, timeMap: timeMap, mode: rasterStrokeSerpentine}
	}

	spanX := max(1, maxX-minX+1)
	spanY := max(1, maxY-minY+1)
	// Progress along the major axis; sweep zig-zag across the minor axis.
	verticalProgress := spanY >= spanX
	majorLen := spanY
	minorLen := spanX
	if !verticalProgress {
		majorLen = spanX
		minorLen = spanY
	}
	bands := int(math.Round(float64(majorLen) / 22.0))
	if bands < 3 {
		bands = 3
	} else if bands > 11 {
		bands = 11
	}
	// Very short parts look cleaner with 2-3 calm passes.
	if majorLen < 18 {
		bands = 2
	}

	var rawPath [][2]float64
	for b := range bands {
		var m0, m1 int
		if verticalProgress {
			m0 = minY + b*spanY/bands
			m1 = minY + (b+1)*spanY/bands
			if m1 <= m0 {
				m1 = m0 + 1
			}
			if m1 > maxY+1 {
				m1 = maxY + 1
			}
			bandLo, bandHi := gw, -1
			for gy := m0; gy < m1; gy++ {
				for gx := minX; gx <= maxX; gx++ {
					if occ[gy*gw+gx] {
						if gx < bandLo {
							bandLo = gx
						}
						if gx > bandHi {
							bandHi = gx
						}
					}
				}
			}
			if bandHi < bandLo {
				bandLo, bandHi = minX, maxX
			}
			cy := (float64(m0+m1) * 0.5) / float64(gh)
			xStart, xEnd := (float64(bandLo)+0.5)/float64(gw), (float64(bandHi)+0.5)/float64(gw)
			if b%2 == 1 {
				xStart, xEnd = xEnd, xStart
			}
			const sub = 6
			for k := range sub {
				f := float64(k) / float64(sub-1)
				// Subtle organic brush arc per pass.
				arc := math.Sin(f*math.Pi) * (float64(max(1, m1-m0)) * 0.14 / float64(gh))
				rawPath = append(rawPath, [2]float64{xStart + (xEnd-xStart)*f, clamp01(cy + arc)})
			}
		} else {
			m0 = minX + b*spanX/bands
			m1 = minX + (b+1)*spanX/bands
			if m1 <= m0 {
				m1 = m0 + 1
			}
			if m1 > maxX+1 {
				m1 = maxX + 1
			}
			bandLo, bandHi := gh, -1
			for gx := m0; gx < m1; gx++ {
				for gy := minY; gy <= maxY; gy++ {
					if occ[gy*gw+gx] {
						if gy < bandLo {
							bandLo = gy
						}
						if gy > bandHi {
							bandHi = gy
						}
					}
				}
			}
			if bandHi < bandLo {
				bandLo, bandHi = minY, maxY
			}
			cx := (float64(m0+m1) * 0.5) / float64(gw)
			yStart, yEnd := (float64(bandLo)+0.5)/float64(gh), (float64(bandHi)+0.5)/float64(gh)
			if b%2 == 1 {
				yStart, yEnd = yEnd, yStart
			}
			const sub = 6
			for k := range sub {
				f := float64(k) / float64(sub-1)
				arc := math.Sin(f*math.Pi) * (float64(max(1, m1-m0)) * 0.14 / float64(gw))
				rawPath = append(rawPath, [2]float64{clamp01(cx + arc), yStart + (yEnd-yStart)*f})
			}
		}
	}

	// Resample tipPath by arc length for constant brush speed (96 points).
	cumLen := make([]float64, len(rawPath))
	for i := 1; i < len(rawPath); i++ {
		cumLen[i] = cumLen[i-1] + math.Hypot(rawPath[i][0]-rawPath[i-1][0], rawPath[i][1]-rawPath[i-1][1])
	}
	totalLen := cumLen[len(cumLen)-1]
	if totalLen <= 1e-6 {
		totalLen = 1.0
	}
	const samples = 96
	tipPath := make([][2]float64, samples)
	curSeg := 0
	for k := range samples {
		target := totalLen * float64(k) / float64(samples-1)
		for curSeg < len(rawPath)-2 && cumLen[curSeg+1] < target {
			curSeg++
		}
		segSpan := cumLen[curSeg+1] - cumLen[curSeg]
		t := 0.0
		if segSpan > 1e-8 {
			t = clamp01((target - cumLen[curSeg]) / segSpan)
		}
		tipPath[k] = [2]float64{
			rawPath[curSeg][0] + (rawPath[curSeg+1][0]-rawPath[curSeg][0])*t,
			rawPath[curSeg][1] + (rawPath[curSeg+1][1]-rawPath[curSeg][1])*t,
		}
	}

	// Assign each grid cell the arrival time of its closest serpentine path sample
	// weighted slightly along the major axis so broad brush swaths fill seamlessly behind the tip.
	_ = minorLen
	pathGX := make([]float64, len(tipPath))
	pathGY := make([]float64, len(tipPath))
	for i, pt := range tipPath {
		pathGX[i] = pt[0] * float64(gw)
		pathGY[i] = pt[1] * float64(gh)
	}
	for gy := range gh {
		py := float64(gy) + 0.5
		for gx := range gw {
			px := float64(gx) + 0.5
			bestI := 0
			bestD2 := math.MaxFloat64
			for i := range tipPath {
				dx := px - pathGX[i]
				dy := py - pathGY[i]
				d2 := dx*dx + dy*dy
				if d2 < bestD2 {
					bestD2 = d2
					bestI = i
				}
			}
			timeMap[gy*gw+gx] = float32(bestI) / float32(max(1, len(tipPath)-1))
		}
	}

	return &rasterStrokeField{
		gw:      gw,
		gh:      gh,
		timeMap: timeMap,
		tipPath: tipPath,
		mode:    rasterStrokeSerpentine,
	}
}
