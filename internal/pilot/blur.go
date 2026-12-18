package pilot

import (
	"fmt"
	"image"
	"image/color"
	"math"
)

const MaxBlurRadius = 128

// ValidateBlurRadius checks that radius is finite and within [0, MaxBlurRadius].
func ValidateBlurRadius(radius float32) error {
	if math.IsNaN(float64(radius)) || math.IsInf(float64(radius), 0) || radius < 0 || radius > MaxBlurRadius {
		return fmt.Errorf("blur_radius_px must be in [0, %d]", MaxBlurRadius)
	}
	return nil
}

// gaussianKernel builds a normalized 1D symmetric Gaussian kernel for sigma > 0.
// Length is 2*radius+1 where radius = max(1, ceil(3*sigma)).
func gaussianKernel(sigma float64) ([]float64, int) {
	radius := max(1, int(math.Ceil(3.0*sigma)))
	weights := make([]float64, 2*radius+1)
	inv2s2 := 1.0 / (2.0 * sigma * sigma)
	var sum float64
	for i := -radius; i <= radius; i++ {
		w := math.Exp(-float64(i*i) * inv2s2)
		weights[i+radius] = w
		sum += w
	}
	invSum := 1.0 / sum
	for i := range weights {
		weights[i] *= invSum
	}
	return weights, radius
}

// blurCoverage16 applies a deterministic separable Gaussian blur to a row-major 16-bit
// coverage buffer (values in [0, 65535]) with zero-padding outside canvas bounds.
// It restricts work to the expanded bounding box of non-zero input samples.
func blurCoverage16(samples []uint32, width, height int, sigma float64) []uint32 {
	if sigma <= 0 || width <= 0 || height <= 0 || len(samples) < width*height {
		return samples
	}
	// Locate tight bounding box of non-zero coverage.
	minX, minY, maxX, maxY := width, height, 0, 0
	for y := range height {
		row := samples[y*width : (y+1)*width]
		for x, v := range row {
			if v != 0 {
				if x < minX {
					minX = x
				}
				if x+1 > maxX {
					maxX = x + 1
				}
				if y < minY {
					minY = y
				}
				if y+1 > maxY {
					maxY = y + 1
				}
			}
		}
	}
	if minX >= maxX || minY >= maxY {
		return make([]uint32, width*height)
	}

	weights, radius := gaussianKernel(sigma)

	// Output region affected by the blur.
	outMinX := max(0, minX-radius)
	outMaxX := min(width, maxX+radius)
	outMinY := max(0, minY-radius)
	outMaxY := min(height, maxY+radius)
	outW := outMaxX - outMinX
	outH := outMaxY - outMinY

	// Horizontal pass only needs rows [minY, maxY) over columns [outMinX, outMaxX).
	tmp := make([]float64, (maxY-minY)*outW)
	for y := minY; y < maxY; y++ {
		srcRow := samples[y*width : (y+1)*width]
		dstRow := tmp[(y-minY)*outW : (y-minY+1)*outW]
		for ox := outMinX; ox < outMaxX; ox++ {
			kStart := max(minX, ox-radius)
			kEnd := min(maxX-1, ox+radius)
			var acc float64
			for sx := kStart; sx <= kEnd; sx++ {
				acc += float64(srcRow[sx]) * weights[sx-ox+radius]
			}
			dstRow[ox-outMinX] = acc
		}
	}

	// Vertical pass over [outMinY, outMaxY) x [outMinX, outMaxX).
	out := make([]uint32, width*height)
	for oy := outMinY; oy < outMaxY; oy++ {
		kStart := max(minY, oy-radius)
		kEnd := min(maxY-1, oy+radius)
		dstRow := out[oy*width+outMinX : oy*width+outMaxX]
		for i := range outW {
			var acc float64
			for sy := kStart; sy <= kEnd; sy++ {
				acc += tmp[(sy-minY)*outW+i] * weights[sy-oy+radius]
			}
			if acc <= 0.5 {
				continue
			}
			if acc >= 65535 {
				dstRow[i] = 65535
			} else {
				dstRow[i] = uint32(math.Round(acc))
			}
		}
	}
	_ = outH
	return out
}

// blurRGBA64 applies a deterministic separable Gaussian blur in place to a
// premultiplied RGBA64 image buffer with zero-padding outside bounds.
func blurRGBA64(img *image.RGBA64, sigma float64) {
	if img == nil || sigma <= 0 {
		return
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return
	}

	// Find tight bounding box of non-zero pixels.
	minX, minY, maxX, maxY := b.Max.X, b.Max.Y, b.Min.X, b.Min.Y
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if img.RGBA64At(x, y).A != 0 {
				if x < minX {
					minX = x
				}
				if x+1 > maxX {
					maxX = x + 1
				}
				if y < minY {
					minY = y
				}
				if y+1 > maxY {
					maxY = y + 1
				}
			}
		}
	}
	if minX >= maxX || minY >= maxY {
		return
	}

	weights, radius := gaussianKernel(sigma)
	outMinX := max(b.Min.X, minX-radius)
	outMaxX := min(b.Max.X, maxX+radius)
	outMinY := max(b.Min.Y, minY-radius)
	outMaxY := min(b.Max.Y, maxY+radius)
	outW := outMaxX - outMinX
	srcH := maxY - minY

	// Horizontal pass into interleaved 4-channel float64 scratch buffer.
	tmp := make([]float64, srcH*outW*4)
	for y := minY; y < maxY; y++ {
		rowBase := (y - minY) * outW * 4
		for ox := outMinX; ox < outMaxX; ox++ {
			kStart := max(minX, ox-radius)
			kEnd := min(maxX-1, ox+radius)
			var ar, ag, ab, aa float64
			for sx := kStart; sx <= kEnd; sx++ {
				p := img.RGBA64At(sx, y)
				if p.A == 0 {
					continue
				}
				kw := weights[sx-ox+radius]
				ar += float64(p.R) * kw
				ag += float64(p.G) * kw
				ab += float64(p.B) * kw
				aa += float64(p.A) * kw
			}
			idx := rowBase + (ox-outMinX)*4
			tmp[idx+0] = ar
			tmp[idx+1] = ag
			tmp[idx+2] = ab
			tmp[idx+3] = aa
		}
	}

	// Vertical pass writing back to img.
	for oy := outMinY; oy < outMaxY; oy++ {
		kStart := max(minY, oy-radius)
		kEnd := min(maxY-1, oy+radius)
		for i := range outW {
			var ar, ag, ab, aa float64
			for sy := kStart; sy <= kEnd; sy++ {
				kw := weights[sy-oy+radius]
				idx := ((sy-minY)*outW + i) * 4
				ar += tmp[idx+0] * kw
				ag += tmp[idx+1] * kw
				ab += tmp[idx+2] * kw
				aa += tmp[idx+3] * kw
			}
			aOut := clampU16Float(aa)
			if aOut == 0 {
				img.SetRGBA64(outMinX+i, oy, color.RGBA64{})
				continue
			}
			rOut := min(aOut, clampU16Float(ar))
			gOut := min(aOut, clampU16Float(ag))
			bOut := min(aOut, clampU16Float(ab))
			img.SetRGBA64(outMinX+i, oy, color.RGBA64{R: rOut, G: gOut, B: bOut, A: aOut})
		}
	}
}
