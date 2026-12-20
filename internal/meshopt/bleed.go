package meshopt

import (
	"errors"
	"fmt"
	"image"
	"math"
)

const (
	defaultConeAngleDeg        = 90.0
	defaultOutlineLuminanceMax = 0.30
	defaultSampleDepthPx       = 3
	defaultAlphaThreshold      = 128
	voronoiInf                 = 1e20
)

// BleedOptions configures automatic occlusion bleed ("补肉") synthesis around a part silhouette.
type BleedOptions struct {
	// MarginPx is the outward bleed distance in pixels (e.g. 8..32).
	MarginPx int
	// Direction optionally restricts bleed to a directional cone (e.g. toward shoulder/neck/behind-ear).
	// Nil enables omnidirectional bleed.
	Direction *[2]float64
	// ConeAngleDeg is the full angular width (degrees) of the directional cone centered on Direction (default 90).
	ConeAngleDeg float64
	// OutlineLuminanceMax is the normalized Rec.709 luminance threshold in [0,1] at or below which
	// pixels are treated as dark outline and excluded from interior fill sampling (default 0.30).
	// Set a negative value to disable luminance filtering.
	OutlineLuminanceMax float64
	// SampleDepthPx is the minimum inward distance (pixels from silhouette edge) used to sample
	// clean interior fill colors instead of dark lineart (default 3).
	SampleDepthPx int
	// FeatherEdgePx optionally fades bleed alpha smoothly over the outermost FeatherEdgePx pixels.
	// Zero produces solid opaque bleed alpha.
	FeatherEdgePx int
	// ExpandCanvas expands the output canvas as needed so the bleed is not clipped, returning
	// (OffsetDX, OffsetDY) = (-padLeft, -padTop) so the caller can shift the part origin with zero pixel shift.
	ExpandCanvas bool
	// AlphaThreshold defines the minimum alpha [1..255] treated as solid silhouette interior (default 128).
	AlphaThreshold uint8
}

// BleedResult holds the synthesized bleed image and expansion metadata.
type BleedResult struct {
	// Image is the resulting NRGBA image containing original pixels composited over the synthesized bleed.
	Image *image.NRGBA
	// OffsetDX and OffsetDY are the top-left origin shifts (-padLeft, -padTop) applied when ExpandCanvas is true.
	// Original source pixel (sx, sy) resides at (sx - OffsetDX, sy - OffsetDY) in Image.
	OffsetDX, OffsetDY int
	// AddedPixels is the count of previously fully transparent pixels that now have non-zero bleed alpha.
	AddedPixels int
	// SampledInteriorPixels is the count of distinct clean interior fill pixels sampled to synthesize the bleed.
	SampledInteriorPixels int
}

type voronoiField struct {
	w, h  int
	dist2 []float64
	srcX  []int
	srcY  []int
}

// euclideanVoronoi computes the exact 2D Euclidean squared distance transform and nearest site
// coordinates (srcX, srcY) for every pixel in O(W*H) time using Felzenszwalb-Huttenlocher's
// parabola lower-envelope algorithm.
func euclideanVoronoi(w, h int, sites []bool) voronoiField {
	total := w * h
	colDist2 := make([]float64, total)
	colSiteY := make([]int, total)

	// Pass 1: exact 1D nearest site along each column.
	for x := 0; x < w; x++ {
		lastY := -1
		for y := 0; y < h; y++ {
			idx := y*w + x
			if sites[idx] {
				lastY = y
				colDist2[idx] = 0
				colSiteY[idx] = y
			} else if lastY >= 0 {
				dy := float64(y - lastY)
				colDist2[idx] = dy * dy
				colSiteY[idx] = lastY
			} else {
				colDist2[idx] = voronoiInf
				colSiteY[idx] = -1
			}
		}
		lastY = -1
		for y := h - 1; y >= 0; y-- {
			idx := y*w + x
			if sites[idx] {
				lastY = y
			} else if lastY >= 0 {
				dy := float64(lastY - y)
				d2 := dy * dy
				if d2 < colDist2[idx] {
					colDist2[idx] = d2
					colSiteY[idx] = lastY
				}
			}
		}
	}

	// Pass 2: exact 1D lower envelope of parabolas along each row.
	dist2 := make([]float64, total)
	srcX := make([]int, total)
	srcY := make([]int, total)

	v := make([]int, w)
	z := make([]float64, w+1)

	for y := 0; y < h; y++ {
		rowOff := y * w
		k := -1
		for q := 0; q < w; q++ {
			fq := colDist2[rowOff+q]
			if fq >= voronoiInf*0.5 {
				continue
			}
			if k < 0 {
				k = 0
				v[0] = q
				z[0] = math.Inf(-1)
				z[1] = math.Inf(1)
				continue
			}
			qf := float64(q)
			for {
				r := v[k]
				rf := float64(r)
				fr := colDist2[rowOff+r]
				s := ((fq + qf*qf) - (fr + rf*rf)) / (2.0 * (qf - rf))
				if s <= z[k] {
					k--
					if k < 0 {
						k = 0
						v[0] = q
						z[0] = math.Inf(-1)
						z[1] = math.Inf(1)
						break
					}
				} else {
					k++
					v[k] = q
					z[k] = s
					z[k+1] = math.Inf(1)
					break
				}
			}
		}

		if k < 0 {
			for x := 0; x < w; x++ {
				idx := rowOff + x
				dist2[idx] = voronoiInf
				srcX[idx] = -1
				srcY[idx] = -1
			}
			continue
		}

		cur := 0
		for x := 0; x < w; x++ {
			xf := float64(x)
			for z[cur+1] < xf {
				cur++
			}
			bestX := v[cur]
			dx := xf - float64(bestX)
			idx := rowOff + x
			dist2[idx] = dx*dx + colDist2[rowOff+bestX]
			srcX[idx] = bestX
			srcY[idx] = colSiteY[rowOff+bestX]
		}
	}

	return voronoiField{
		w:     w,
		h:     h,
		dist2: dist2,
		srcX:  srcX,
		srcY:  srcY,
	}
}

func pixelLuminance(r, g, b uint8) float64 {
	return (0.2126*float64(r) + 0.7152*float64(g) + 0.0722*float64(b)) / 255.0
}

// conePaddingExtents computes how far a directional cone of radius margin extends in -X, +X, -Y, +Y.
func conePaddingExtents(margin int, hasDir bool, dirX, dirY, halfRad float64) (extL, extR, extT, extB int) {
	if !hasDir || halfRad >= math.Pi-1e-9 {
		return margin, margin, margin, margin
	}
	baseAngle := math.Atan2(dirY, dirX)
	m := float64(margin)

	angleInCone := func(target float64) bool {
		diff := math.Remainder(target-baseAngle, 2*math.Pi)
		return math.Abs(diff) <= halfRad+1e-9
	}

	// Candidate extreme angles: the two cone rays plus any cardinal axis inside the cone.
	angles := []float64{baseAngle - halfRad, baseAngle + halfRad}
	for _, card := range []float64{0, math.Pi / 2, math.Pi, -math.Pi / 2} {
		if angleInCone(card) {
			angles = append(angles, card)
		}
	}

	var minDX, maxDX, minDY, maxDY float64
	for _, a := range angles {
		dx := m * math.Cos(a)
		dy := m * math.Sin(a)
		if dx < minDX {
			minDX = dx
		}
		if dx > maxDX {
			maxDX = dx
		}
		if dy < minDY {
			minDY = dy
		}
		if dy > maxDY {
			maxDY = dy
		}
	}

	extL = int(math.Ceil(-minDX))
	extR = int(math.Ceil(maxDX))
	extT = int(math.Ceil(-minDY))
	extB = int(math.Ceil(maxDY))
	if extL < 0 {
		extL = 0
	}
	if extR < 0 {
		extR = 0
	}
	if extT < 0 {
		extT = 0
	}
	if extB < 0 {
		extB = 0
	}
	return extL, extR, extT, extB
}

// SynthesizeBleed extends hidden interior fill pixels outward beyond a part silhouette
// ("关节/转头自动补肉") while avoiding smearing dark outline pixels.
func SynthesizeBleed(src *image.NRGBA, opts BleedOptions) (*BleedResult, error) {
	if src == nil {
		return nil, errors.New("meshopt: src image is nil")
	}
	b := src.Bounds()
	srcW, srcH := b.Dx(), b.Dy()
	if srcW <= 0 || srcH <= 0 {
		return nil, fmt.Errorf("meshopt: src image has empty bounds %v", b)
	}
	if opts.MarginPx < 0 {
		return nil, fmt.Errorf("meshopt: MarginPx must be >= 0, got %d", opts.MarginPx)
	}
	if opts.FeatherEdgePx < 0 {
		return nil, fmt.Errorf("meshopt: FeatherEdgePx must be >= 0, got %d", opts.FeatherEdgePx)
	}
	if opts.SampleDepthPx < 0 {
		return nil, fmt.Errorf("meshopt: SampleDepthPx must be >= 0, got %d", opts.SampleDepthPx)
	}

	hasDir := opts.Direction != nil
	var dirX, dirY, cosHalf, halfRad float64
	if hasDir {
		dx, dy := opts.Direction[0], opts.Direction[1]
		if math.IsNaN(dx) || math.IsInf(dx, 0) || math.IsNaN(dy) || math.IsInf(dy, 0) {
			return nil, errors.New("meshopt: Direction contains non-finite values")
		}
		dLen := math.Hypot(dx, dy)
		if dLen < 1e-12 {
			return nil, errors.New("meshopt: Direction vector must be non-zero")
		}
		dirX = dx / dLen
		dirY = dy / dLen
		coneDeg := opts.ConeAngleDeg
		if coneDeg <= 0 {
			coneDeg = defaultConeAngleDeg
		}
		if coneDeg > 360 {
			coneDeg = 360
		}
		halfRad = (coneDeg * 0.5) * (math.Pi / 180.0)
		cosHalf = math.Cos(halfRad)
	}

	alphaThresh := opts.AlphaThreshold
	if alphaThresh == 0 {
		alphaThresh = defaultAlphaThreshold
	}
	sampleDepth := opts.SampleDepthPx
	if sampleDepth == 0 {
		sampleDepth = defaultSampleDepthPx
	}
	lumMax := opts.OutlineLuminanceMax
	if lumMax == 0 {
		lumMax = defaultOutlineLuminanceMax
	}

	// Copy utility for zero-margin or completely transparent inputs.
	copySource := func() *BleedResult {
		out := image.NewNRGBA(image.Rect(0, 0, srcW, srcH))
		for y := 0; y < srcH; y++ {
			srcRow := (b.Min.Y+y-src.Rect.Min.Y)*src.Stride + (b.Min.X-src.Rect.Min.X)*4
			dstRow := y * out.Stride
			copy(out.Pix[dstRow:dstRow+srcW*4], src.Pix[srcRow:srcRow+srcW*4])
		}
		return &BleedResult{Image: out}
	}

	if opts.MarginPx == 0 {
		return copySource(), nil
	}

	// Find tight bounding box of non-transparent pixels and solid pixels.
	minX, minY := srcW, srcH
	maxX, maxY := -1, -1
	solidCount := 0
	for y := 0; y < srcH; y++ {
		rowOff := (b.Min.Y+y-src.Rect.Min.Y)*src.Stride + (b.Min.X-src.Rect.Min.X)*4
		for x := 0; x < srcW; x++ {
			a := src.Pix[rowOff+x*4+3]
			if a > 0 {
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
			if a >= alphaThresh {
				solidCount++
			}
		}
	}
	if maxX < 0 {
		// Entire image is transparent.
		return copySource(), nil
	}
	// If image only has faint semi-transparent pixels below alphaThresh, lower threshold to 1.
	if solidCount == 0 {
		alphaThresh = 1
	}

	// Determine canvas expansion padding.
	var padL, padR, padT, padB int
	if opts.ExpandCanvas {
		extL, extR, extT, extB := conePaddingExtents(opts.MarginPx, hasDir, dirX, dirY, halfRad)
		if extL-minX > 0 {
			padL = extL - minX
		}
		if extT-minY > 0 {
			padT = extT - minY
		}
		if (maxX+extR)-(srcW-1) > 0 {
			padR = (maxX + extR) - (srcW - 1)
		}
		if (maxY+extB)-(srcH-1) > 0 {
			padB = (maxY + extB) - (srcH - 1)
		}
	}

	dstW := srcW + padL + padR
	dstH := srcH + padT + padB
	dst := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))

	// Copy original pixels into expanded canvas at (padL, padT) and build solid mask.
	total := dstW * dstH
	inside := make([]bool, total)
	outside := make([]bool, total)
	for i := range outside {
		outside[i] = true
	}

	for y := 0; y < srcH; y++ {
		srcRow := (b.Min.Y+y-src.Rect.Min.Y)*src.Stride + (b.Min.X-src.Rect.Min.X)*4
		dstY := y + padT
		dstRow := dstY * dst.Stride
		copy(dst.Pix[dstRow+padL*4:dstRow+(padL+srcW)*4], src.Pix[srcRow:srcRow+srcW*4])

		for x := 0; x < srcW; x++ {
			a := src.Pix[srcRow+x*4+3]
			if a >= alphaThresh {
				idx := dstY*dstW + (x + padL)
				inside[idx] = true
				outside[idx] = false
			}
		}
	}

	// 1. Inward Euclidean distance from exterior into silhouette.
	inField := euclideanVoronoi(dstW, dstH, outside)

	// 2. Classify clean interior fill pixels using tiered fallback so dark outlines are skipped
	// while still supporting thin shapes or genuinely dark parts.
	interiorMask := make([]bool, total)
	depth2 := float64(sampleDepth * sampleDepth)
	countInterior := func(requireDepth, requireBright bool) int {
		cnt := 0
		for i := range interiorMask {
			interiorMask[i] = false
		}
		for y := 0; y < dstH; y++ {
			rowPix := y * dst.Stride
			rowIdx := y * dstW
			for x := 0; x < dstW; x++ {
				idx := rowIdx + x
				if !inside[idx] {
					continue
				}
				if requireDepth && inField.dist2[idx] < depth2-1e-9 {
					continue
				}
				if requireBright && lumMax > 0 {
					p := rowPix + x*4
					if pixelLuminance(dst.Pix[p], dst.Pix[p+1], dst.Pix[p+2]) <= lumMax {
						continue
					}
				}
				interiorMask[idx] = true
				cnt++
			}
		}
		return cnt
	}

	if countInterior(true, true) == 0 {
		if countInterior(false, true) == 0 {
			if countInterior(true, false) == 0 {
				countInterior(false, false)
			}
		}
	}

	// 3. Outward Euclidean Voronoi from silhouette (`inside`) and from clean interior fill (`interiorMask`).
	outField := euclideanVoronoi(dstW, dstH, inside)
	fillField := euclideanVoronoi(dstW, dstH, interiorMask)

	// Snapshot original dst pixels so compositing reads unmodified source values.
	origPix := make([]byte, len(dst.Pix))
	copy(origPix, dst.Pix)

	// Helper to sample smoothed clean interior RGB around (cx, cy) using ONLY interiorMask pixels.
	sampleCleanColor := func(cx, cy int) (uint8, uint8, uint8) {
		var rSum, gSum, bSum, wSum float64
		for dy := -1; dy <= 1; dy++ {
			ny := cy + dy
			if ny < 0 || ny >= dstH {
				continue
			}
			for dx := -1; dx <= 1; dx++ {
				nx := cx + dx
				if nx < 0 || nx >= dstW {
					continue
				}
				nIdx := ny*dstW + nx
				if !interiorMask[nIdx] {
					continue
				}
				w := 1.0
				if dx == 0 && dy == 0 {
					w = 4.0
				} else if dx == 0 || dy == 0 {
					w = 2.0
				}
				p := ny*dst.Stride + nx*4
				rSum += w * float64(origPix[p])
				gSum += w * float64(origPix[p+1])
				bSum += w * float64(origPix[p+2])
				wSum += w
			}
		}
		if wSum <= 0 {
			p := cy*dst.Stride + cx*4
			return origPix[p], origPix[p+1], origPix[p+2]
		}
		return uint8(math.Round(rSum / wSum)),
			uint8(math.Round(gSum / wSum)),
			uint8(math.Round(bSum / wSum))
	}

	marginF := float64(opts.MarginPx)
	margin2 := marginF * marginF
	featherF := float64(opts.FeatherEdgePx)

	addedPixels := 0
	sampledUsed := make([]bool, total)
	sampledCount := 0

	for y := 0; y < dstH; y++ {
		rowIdx := y * dstW
		rowPix := y * dst.Stride
		for x := 0; x < dstW; x++ {
			idx := rowIdx + x
			if inside[idx] {
				continue
			}
			d2 := outField.dist2[idx]
			if d2 <= 0 || d2 > margin2+1e-9 {
				continue
			}
			sx, sy := outField.srcX[idx], outField.srcY[idx]
			if sx < 0 || sy < 0 {
				continue
			}

			dist := math.Sqrt(d2)
			if hasDir {
				vx := float64(x - sx)
				vy := float64(y - sy)
				dot := (vx*dirX + vy*dirY) / dist
				if dot < cosHalf-1e-9 {
					continue
				}
			}

			// Compute bleed alpha (solid or feathered over outermost FeatherEdgePx pixels).
			bleedA := uint8(255)
			if featherF > 0 {
				fadeStart := marginF - featherF
				if dist > fadeStart {
					t := (marginF - dist) / featherF
					if t < 0 {
						t = 0
					} else if t > 1 {
						t = 1
					}
					bleedA = uint8(math.Round(255.0 * t))
				}
			}
			if bleedA == 0 {
				continue
			}

			// Look up clean interior fill pixel closest to the silhouette boundary pixel (sx, sy).
			silIdx := sy*dstW + sx
			fx, fy := fillField.srcX[silIdx], fillField.srcY[silIdx]
			if fx < 0 || fy < 0 {
				fx, fy = fillField.srcX[idx], fillField.srcY[idx]
			}
			if fx < 0 || fy < 0 {
				continue
			}

			fillIdx := fy*dstW + fx
			if !sampledUsed[fillIdx] {
				sampledUsed[fillIdx] = true
				sampledCount++
			}

			br, bg, bb := sampleCleanColor(fx, fy)
			p := rowPix + x*4
			origA := origPix[p+3]

			if origA == 0 {
				dst.Pix[p] = br
				dst.Pix[p+1] = bg
				dst.Pix[p+2] = bb
				dst.Pix[p+3] = bleedA
				addedPixels++
			} else if origA < 255 {
				// Composite original anti-aliased edge pixel OVER synthesized bleed (Porter-Duff src-over).
				sa := float64(origA) / 255.0
				ba := float64(bleedA) / 255.0
				outA := sa + ba*(1.0-sa)
				if outA > 0 {
					invOutA := 1.0 / outA
					dst.Pix[p] = uint8(math.Round((float64(origPix[p])*sa + float64(br)*ba*(1.0-sa)) * invOutA))
					dst.Pix[p+1] = uint8(math.Round((float64(origPix[p+1])*sa + float64(bg)*ba*(1.0-sa)) * invOutA))
					dst.Pix[p+2] = uint8(math.Round((float64(origPix[p+2])*sa + float64(bb)*ba*(1.0-sa)) * invOutA))
					dst.Pix[p+3] = uint8(math.Round(outA * 255.0))
				}
			}
		}
	}

	return &BleedResult{
		Image:                 dst,
		OffsetDX:              -padL,
		OffsetDY:              -padT,
		AddedPixels:           addedPixels,
		SampledInteriorPixels: sampledCount,
	}, nil
}
