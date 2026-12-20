package pilot

import (
	"image"
	"math"
)

// LuminanceReport summarizes Rec.709 tonal distribution and value separation
// across opaque pixels (alpha >= 128) of an image.
type LuminanceReport struct {
	Width             int        `json:"width"`
	Height            int        `json:"height"`
	OpaquePixels      int        `json:"opaque_pixels"`
	MeanLuma          float64    `json:"mean_luma"`
	StdLuma           float64    `json:"std_luma"`
	MinLuma           float64    `json:"min_luma"`
	MaxLuma           float64    `json:"max_luma"`
	DarkPct           float64    `json:"dark_pct"`
	MidPct            float64    `json:"mid_pct"`
	LightPct          float64    `json:"light_pct"`
	Histogram16       [16]float64 `json:"histogram_16"`
	ValueSeparationOK bool       `json:"value_separation_ok"`
	Notes             []string   `json:"notes,omitempty"`
}

// EdgeHaloAudit detects semi-transparent fringe pixels that will produce
// visible bright halos on dark backgrounds or dark halos on light backgrounds.
type EdgeHaloAudit struct {
	SemiTransparentPixels int  `json:"semi_transparent_pixels"`
	DarkBgHaloRiskPixels  int  `json:"dark_bg_halo_risk_pixels"`
	LightBgHaloRiskPixels int  `json:"light_bg_halo_risk_pixels"`
	CleanAlphaOK          bool `json:"clean_alpha_ok"`
}

// SilhouetteReport summarizes silhouette readability, coverage, bounding box,
// perimeter, isoperimetric compactness, and alpha-edge halo cleanliness.
type SilhouetteReport struct {
	Width        int           `json:"width"`
	Height       int           `json:"height"`
	FilledPixels int           `json:"filled_pixels"`
	CoveragePct  float64       `json:"coverage_pct"`
	Bounds       BoundsInfo    `json:"bounds"`
	PerimeterPx  int           `json:"perimeter_px"`
	Compactness  float64       `json:"compactness"`
	EdgeAudit    EdgeHaloAudit `json:"edge_audit"`
}

// AnalyzeLuminance computes Rec.709 luminance statistics, 3-band value
// distribution (dark < 1/3, mid [1/3, 2/3), light >= 2/3), a normalized 16-bin
// histogram summing to 1.0, and value-separation diagnostics over opaque pixels
// (alpha >= 128).
func AnalyzeLuminance(img image.Image) LuminanceReport {
	if img == nil || img.Bounds().Empty() {
		return LuminanceReport{Notes: []string{"image is empty"}}
	}
	nrgba := diagToNRGBA(img)
	b := nrgba.Bounds()
	w, h := b.Dx(), b.Dy()
	rep := LuminanceReport{Width: w, Height: h}

	var sum, sumSq float64
	minLuma := 1.0
	maxLuma := 0.0
	var darkCount, midCount, lightCount int
	var hist [16]int

	for y := range h {
		off := nrgba.PixOffset(b.Min.X, b.Min.Y+y)
		row := nrgba.Pix[off : off+4*w]
		for x := range w {
			p := row[4*x : 4*x+4 : 4*x+4]
			if p[3] < 128 {
				continue
			}
			l := diagRec709(p[0], p[1], p[2])
			rep.OpaquePixels++
			sum += l
			sumSq += l * l
			if l < minLuma {
				minLuma = l
			}
			if l > maxLuma {
				maxLuma = l
			}
			switch {
			case l < 1.0/3.0:
				darkCount++
			case l < 2.0/3.0:
				midCount++
			default:
				lightCount++
			}
			bin := int(l * 16.0)
			if bin > 15 {
				bin = 15
			}
			hist[bin]++
		}
	}

	if rep.OpaquePixels == 0 {
		rep.Notes = []string{"no opaque pixels found"}
		return rep
	}

	invN := 1.0 / float64(rep.OpaquePixels)
	mean := sum * invN
	variance := sumSq*invN - mean*mean
	if variance < 0 {
		variance = 0
	}
	rep.MeanLuma = mean
	rep.StdLuma = math.Sqrt(variance)
	rep.MinLuma = minLuma
	rep.MaxLuma = maxLuma
	rep.DarkPct = float64(darkCount) * invN * 100.0
	rep.MidPct = float64(midCount) * invN * 100.0
	rep.LightPct = float64(lightCount) * invN * 100.0
	for i := range 16 {
		rep.Histogram16[i] = float64(hist[i]) * invN
	}

	rangeLuma := rep.MaxLuma - rep.MinLuma
	rep.ValueSeparationOK = rep.StdLuma >= 0.12 && rangeLuma >= 0.35

	if rep.StdLuma < 0.12 {
		rep.Notes = append(rep.Notes, "low tonal contrast (std_luma < 0.12); strengthen dark/light separation")
	}
	if rangeLuma < 0.35 {
		rep.Notes = append(rep.Notes, "narrow value range (max_luma - min_luma < 0.35)")
	}
	if rep.DarkPct < 5.0 {
		rep.Notes = append(rep.Notes, "very few dark accents (dark_pct < 5%)")
	}
	if rep.LightPct < 5.0 {
		rep.Notes = append(rep.Notes, "very few light highlights (light_pct < 5%)")
	}
	if rep.MidPct > 85.0 {
		rep.Notes = append(rep.Notes, "image dominated by midtones (mid_pct > 85%)")
	}
	return rep
}

// RenderLuminanceImage converts img to straight-alpha Rec.709 grayscale while
// preserving each pixel's alpha channel verbatim.
func RenderLuminanceImage(img image.Image) *image.NRGBA {
	if img == nil || img.Bounds().Empty() {
		return image.NewNRGBA(image.Rectangle{})
	}
	src := diagToNRGBA(img)
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))

	for y := range h {
		sOff := src.PixOffset(b.Min.X, b.Min.Y+y)
		dOff := dst.PixOffset(0, y)
		sRow := src.Pix[sOff : sOff+4*w]
		dRow := dst.Pix[dOff : dOff+4*w]
		for x := range w {
			sp := sRow[4*x : 4*x+4 : 4*x+4]
			dp := dRow[4*x : 4*x+4 : 4*x+4]
			if sp[3] == 0 {
				continue
			}
			l := diagRec709Byte(sp[0], sp[1], sp[2])
			dp[0] = l
			dp[1] = l
			dp[2] = l
			dp[3] = sp[3]
		}
	}
	return dst
}

// AnalyzeSilhouette evaluates silhouette coverage, tight bounds, exposed
// 4-connected perimeter, isoperimetric compactness (4*pi*area/perimeter^2),
// and semi-transparent alpha-edge halo risks against dark and light backgrounds.
func AnalyzeSilhouette(img image.Image) SilhouetteReport {
	if img == nil || img.Bounds().Empty() {
		return SilhouetteReport{
			Bounds:    BoundsInfo{Empty: true},
			EdgeAudit: EdgeHaloAudit{CleanAlphaOK: true},
		}
	}
	src := diagToNRGBA(img)
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	rep := SilhouetteReport{Width: w, Height: h}

	filled := make([]uint8, w*h)
	alphaGrid := make([]uint8, w*h)
	lumaGrid := make([]float64, w*h)

	minX, minY := w, h
	maxX, maxY := -1, -1
	var sumX, sumY float64

	for y := range h {
		off := src.PixOffset(b.Min.X, b.Min.Y+y)
		row := src.Pix[off : off+4*w]
		rowIdx := y * w
		for x := range w {
			p := row[4*x : 4*x+4 : 4*x+4]
			a := p[3]
			idx := rowIdx + x
			alphaGrid[idx] = a
			if a > 0 {
				lumaGrid[idx] = diagRec709(p[0], p[1], p[2])
			}
			if a >= 128 {
				filled[idx] = 1
				rep.FilledPixels++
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
				sumX += float64(b.Min.X+x) + 0.5
				sumY += float64(b.Min.Y+y) + 0.5
			}
		}
	}

	if rep.FilledPixels == 0 {
		rep.Bounds = BoundsInfo{Empty: true}
	} else {
		rep.CoveragePct = 100.0 * float64(rep.FilledPixels) / float64(w*h)
		rep.Bounds = BoundsInfo{
			MinX:     float64(b.Min.X + minX),
			MinY:     float64(b.Min.Y + minY),
			MaxX:     float64(b.Min.X + maxX + 1),
			MaxY:     float64(b.Min.Y + maxY + 1),
			X:        float64(b.Min.X + minX),
			Y:        float64(b.Min.Y + minY),
			Width:    float64(maxX - minX + 1),
			Height:   float64(maxY - minY + 1),
			Centroid: [2]float64{sumX / float64(rep.FilledPixels), sumY / float64(rep.FilledPixels)},
		}

		// Exposed 4-connected perimeter edge count.
		perim := 0
		for y := minY; y <= maxY; y++ {
			rowIdx := y * w
			for x := minX; x <= maxX; x++ {
				if filled[rowIdx+x] == 0 {
					continue
				}
				if x == 0 || filled[rowIdx+x-1] == 0 {
					perim++
				}
				if x+1 == w || filled[rowIdx+x+1] == 0 {
					perim++
				}
				if y == 0 || filled[rowIdx-w+x] == 0 {
					perim++
				}
				if y+1 == h || filled[rowIdx+w+x] == 0 {
					perim++
				}
			}
		}
		rep.PerimeterPx = perim
		if perim > 0 {
			c := 4.0 * math.Pi * float64(rep.FilledPixels) / float64(perim*perim)
			if c > 1.0 {
				c = 1.0
			}
			rep.Compactness = c
		}
	}

	// Edge Halo Audit: inspect semi-transparent pixels (0 < a < 255) for bright
	// fringes that pop out on dark backgrounds or dark fringes that pop out on
	// light backgrounds, comparing against any adjacent opaque interior pixels
	// so clean straight-alpha antialiasing produces zero false positives.
	var audit EdgeHaloAudit
	for y := range h {
		rowIdx := y * w
		for x := range w {
			idx := rowIdx + x
			a := alphaGrid[idx]
			if a == 0 || a == 255 {
				continue
			}
			audit.SemiTransparentPixels++
			if a < 8 || a > 235 {
				continue
			}

			luma := lumaGrid[idx]
			hasOpaqueNbr := false
			minNbrLuma := 1.0
			maxNbrLuma := 0.0
			y0, y1 := max(0, y-1), min(h-1, y+1)
			x0, x1 := max(0, x-1), min(w-1, x+1)
			for ny := y0; ny <= y1; ny++ {
				nRow := ny * w
				for nx := x0; nx <= x1; nx++ {
					if nx == x && ny == y {
						continue
					}
					nIdx := nRow + nx
					if alphaGrid[nIdx] >= 240 {
						hasOpaqueNbr = true
						nl := lumaGrid[nIdx]
						if nl < minNbrLuma {
							minNbrLuma = nl
						}
						if nl > maxNbrLuma {
							maxNbrLuma = nl
						}
					}
				}
			}

			if luma >= 0.78 && (!hasOpaqueNbr || luma > maxNbrLuma+0.25) {
				audit.DarkBgHaloRiskPixels++
			}
			if luma <= 0.22 && (!hasOpaqueNbr || luma < minNbrLuma-0.25) {
				audit.LightBgHaloRiskPixels++
			}
		}
	}
	audit.CleanAlphaOK = audit.DarkBgHaloRiskPixels == 0 && audit.LightBgHaloRiskPixels == 0
	rep.EdgeAudit = audit
	return rep
}

// RenderSilhouetteImage renders a crisp pure-black (#000000) silhouette of img
// composited onto a pure-white (#FFFFFF) background.
func RenderSilhouetteImage(img image.Image) *image.NRGBA {
	if img == nil || img.Bounds().Empty() {
		return image.NewNRGBA(image.Rectangle{})
	}
	src := diagToNRGBA(img)
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))

	for y := range h {
		sOff := src.PixOffset(b.Min.X, b.Min.Y+y)
		dOff := dst.PixOffset(0, y)
		sRow := src.Pix[sOff : sOff+4*w]
		dRow := dst.Pix[dOff : dOff+4*w]
		for x := range w {
			a := sRow[4*x+3]
			v := 255 - a
			dp := dRow[4*x : 4*x+4 : 4*x+4]
			dp[0] = v
			dp[1] = v
			dp[2] = v
			dp[3] = 255
		}
	}
	return dst
}

// RenderDualBackgroundComparison composites img side-by-side onto pure black
// (left half [0, W)) and pure white (right half [W, 2*W)) to expose alpha
// fringes, halos, and stray semi-transparent pixels on sprites and desktop pets.
func RenderDualBackgroundComparison(img image.Image) *image.NRGBA {
	if img == nil || img.Bounds().Empty() {
		return image.NewNRGBA(image.Rectangle{})
	}
	src := diagToNRGBA(img)
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := image.NewNRGBA(image.Rect(0, 0, w*2, h))

	for y := range h {
		sOff := src.PixOffset(b.Min.X, b.Min.Y+y)
		lOff := dst.PixOffset(0, y)
		rOff := dst.PixOffset(w, y)
		sRow := src.Pix[sOff : sOff+4*w]
		lRow := dst.Pix[lOff : lOff+4*w]
		rRow := dst.Pix[rOff : rOff+4*w]
		for x := range w {
			sp := sRow[4*x : 4*x+4 : 4*x+4]
			r, g, bl, a := uint32(sp[0]), uint32(sp[1]), uint32(sp[2]), uint32(sp[3])
			invA := 255 - a

			// Left half: src over pure black (0, 0, 0, 255).
			lp := lRow[4*x : 4*x+4 : 4*x+4]
			lp[0] = uint8((r*a + 127) / 255)
			lp[1] = uint8((g*a + 127) / 255)
			lp[2] = uint8((bl*a + 127) / 255)
			lp[3] = 255

			// Right half: src over pure white (255, 255, 255, 255).
			rp := rRow[4*x : 4*x+4 : 4*x+4]
			rp[0] = uint8((r*a + 255*invA + 127) / 255)
			rp[1] = uint8((g*a + 255*invA + 127) / 255)
			rp[2] = uint8((bl*a + 255*invA + 127) / 255)
			rp[3] = 255
		}
	}
	return dst
}

func diagRec709(r, g, b uint8) float64 {
	return (0.2126*float64(r) + 0.7152*float64(g) + 0.0722*float64(b)) / 255.0
}

func diagRec709Byte(r, g, b uint8) uint8 {
	v := math.Round(0.2126*float64(r) + 0.7152*float64(g) + 0.0722*float64(b))
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(v)
}

func diagToNRGBA(img image.Image) *image.NRGBA {
	if nrgba, ok := img.(*image.NRGBA); ok {
		return nrgba
	}
	b := img.Bounds()
	dst := image.NewNRGBA(b)
	switch src := img.(type) {
	case *image.RGBA:
		for y := b.Min.Y; y < b.Max.Y; y++ {
			sOff := src.PixOffset(b.Min.X, y)
			dOff := dst.PixOffset(b.Min.X, y)
			for x := range b.Dx() {
				sp := src.Pix[sOff+4*x : sOff+4*x+4 : sOff+4*x+4]
				a := uint32(sp[3])
				if a == 0 {
					continue
				}
				dp := dst.Pix[dOff+4*x : dOff+4*x+4 : dOff+4*x+4]
				if a == 255 {
					dp[0], dp[1], dp[2], dp[3] = sp[0], sp[1], sp[2], 255
				} else {
					dp[0] = uint8(min(255, (uint32(sp[0])*255+a/2)/a))
					dp[1] = uint8(min(255, (uint32(sp[1])*255+a/2)/a))
					dp[2] = uint8(min(255, (uint32(sp[2])*255+a/2)/a))
					dp[3] = uint8(a)
				}
			}
		}
	default:
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				r, g, bl, a := img.At(x, y).RGBA()
				if a == 0 {
					continue
				}
				off := dst.PixOffset(x, y)
				dst.Pix[off] = uint8(min(255, (r*255+a/2)/a))
				dst.Pix[off+1] = uint8(min(255, (g*255+a/2)/a))
				dst.Pix[off+2] = uint8(min(255, (bl*255+a/2)/a))
				dst.Pix[off+3] = uint8((a*255 + 32767) / 65535)
			}
		}
	}
	return dst
}
