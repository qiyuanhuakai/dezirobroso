package pilot

import (
	"fmt"
	"image"
	"math"
	"sync"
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

// blurStripPixels is the column-strip width of the vertical pass. A strip's
// sliding window of 2*radius+1 scratch rows stays resident in L2 cache.
const blurStripPixels = 96

var float64Pool sync.Pool // *[]float64

func getFloat64s(n int) []float64 {
	if v := float64Pool.Get(); v != nil {
		buf := *(v.(*[]float64))
		if cap(buf) >= n {
			return buf[:n]
		}
	}
	return make([]float64, n)
}

func putFloat64s(buf []float64) {
	float64Pool.Put(&buf)
}

// blurCoverage16 applies a deterministic separable Gaussian blur to a row-major 16-bit
// coverage buffer (values in [0, 65535]) with zero-padding outside canvas bounds.
// It restricts work to the expanded bounding box of non-zero input samples.
func blurCoverage16(samples []uint32, width, height int, sigma float64) []uint32 {
	out, _, _ := blurCoverage16Rows(samples, width, height, 0, height, sigma)
	return out
}

// blurCoverage16Rows is blurCoverage16 for input whose non-zero samples all lie
// in rows [rowLo, rowHi). It returns a fresh buffer and the row range outside
// of which the output is zero. Every output sample sums its taps in the same
// ascending order as the sequential reference, so results are bit-identical.
func blurCoverage16Rows(samples []uint32, width, height, rowLo, rowHi int, sigma float64) ([]uint32, int, int) {
	if sigma <= 0 || width <= 0 || height <= 0 || len(samples) < width*height {
		return samples, rowLo, rowHi
	}
	rowLo, rowHi = max(0, rowLo), min(height, rowHi)
	// Locate tight bounding box of non-zero coverage.
	minX, minY, maxX, maxY := width, height, 0, 0
	for y := rowLo; y < rowHi; y++ {
		row := samples[y*width : (y+1)*width]
		first := -1
		for x, v := range row {
			if v != 0 {
				first = x
				break
			}
		}
		if first < 0 {
			continue
		}
		last := first
		for x := width - 1; x > first; x-- {
			if row[x] != 0 {
				last = x
				break
			}
		}
		minX, maxX = min(minX, first), max(maxX, last+1)
		minY = min(minY, y)
		maxY = y + 1
	}
	if minX >= maxX || minY >= maxY {
		return make([]uint32, width*height), 0, 0
	}

	weights, radius := gaussianKernel(sigma)

	// Output region affected by the blur.
	outMinX := max(0, minX-radius)
	outMaxX := min(width, maxX+radius)
	outMinY := max(0, minY-radius)
	outMaxY := min(height, maxY+radius)
	outW := outMaxX - outMinX

	// Horizontal pass only needs rows [minY, maxY) over columns [outMinX, outMaxX).
	tmp := getFloat64s((maxY - minY) * outW)
	defer putFloat64s(tmp)
	parallelRows(minY, maxY, outW*(2*radius+1), func(y0, y1 int) {
		for y := y0; y < y1; y++ {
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
	})

	// Vertical pass over [outMinY, outMaxY) x [outMinX, outMaxX).
	out := make([]uint32, width*height)
	parallelRows(outMinY, outMaxY, outW*(2*radius+1), func(y0, y1 int) {
		acc := make([]float64, min(outW, blurStripPixels*4))
		for c0 := 0; c0 < outW; c0 += len(acc) {
			c1 := min(outW, c0+len(acc))
			a := acc[:c1-c0]
			for oy := y0; oy < y1; oy++ {
				kStart := max(minY, oy-radius)
				kEnd := min(maxY-1, oy+radius)
				clear(a)
				for sy := kStart; sy <= kEnd; sy++ {
					kw := weights[sy-oy+radius]
					t := tmp[(sy-minY)*outW+c0 : (sy-minY)*outW+c1]
					for i, v := range t {
						a[i] += v * kw
					}
				}
				dstRow := out[oy*width+outMinX+c0 : oy*width+outMinX+c1]
				for i, v := range a {
					if v <= 0.5 {
						continue
					}
					if v >= 65535 {
						dstRow[i] = 65535
					} else {
						dstRow[i] = uint32(math.Round(v))
					}
				}
			}
		}
	})
	return out, outMinY, outMaxY
}

// blurRGBA64 applies a deterministic separable Gaussian blur in place to a
// premultiplied RGBA64 image buffer with zero-padding outside bounds.
func blurRGBA64(img *image.RGBA64, sigma float64) {
	if img == nil || sigma <= 0 {
		return
	}
	blurRGBA64In(img, rgba64AlphaBounds(img), sigma)
}

// blurRGBA64In blurs img in place given active, the tight bounds of its
// non-zero pixels. It returns bounds containing every non-zero output pixel.
// The passes are split into independent row bands and column strips, but
// each output sums its taps in the sequential reference order, so the result
// is bit-identical to the single-threaded implementation.
func blurRGBA64In(img *image.RGBA64, active image.Rectangle, sigma float64) image.Rectangle {
	if img == nil || sigma <= 0 {
		return active
	}
	b := img.Rect
	active = active.Intersect(b)
	if active.Empty() {
		return image.Rectangle{}
	}
	weights, radius := gaussianKernel(sigma)
	minX, minY, maxX, maxY := active.Min.X, active.Min.Y, active.Max.X, active.Max.Y
	outMinX := max(b.Min.X, minX-radius)
	outMaxX := min(b.Max.X, maxX+radius)
	outMinY := max(b.Min.Y, minY-radius)
	outMaxY := min(b.Max.Y, maxY+radius)
	outRect := image.Rect(outMinX, outMinY, outMaxX, outMaxY)
	if gpuBlurRGBA64(img, active, weights, radius) {
		return outRect
	}
	outW := outMaxX - outMinX
	srcW := maxX - minX
	srcH := maxY - minY

	// Horizontal pass into an interleaved 4-channel float64 scratch buffer.
	tmp := getFloat64s(srcH * outW * 4)
	defer putFloat64s(tmp)
	parallelRows(minY, maxY, outW*(2*radius+1), func(y0, y1 int) {
		src := make([]float64, srcW*4)
		for y := y0; y < y1; y++ {
			off := img.PixOffset(minX, y)
			row := img.Pix[off : off+8*srcW]
			for i := range srcW {
				p := row[8*i : 8*i+8 : 8*i+8]
				a := uint16(p[6])<<8 | uint16(p[7])
				s := src[4*i : 4*i+4 : 4*i+4]
				if a == 0 {
					// The reference skips transparent taps entirely.
					s[0], s[1], s[2], s[3] = 0, 0, 0, 0
					continue
				}
				s[0] = float64(uint16(p[0])<<8 | uint16(p[1]))
				s[1] = float64(uint16(p[2])<<8 | uint16(p[3]))
				s[2] = float64(uint16(p[4])<<8 | uint16(p[5]))
				s[3] = float64(a)
			}
			rowBase := (y - minY) * outW * 4
			for ox := outMinX; ox < outMaxX; ox++ {
				kStart := max(minX, ox-radius)
				kEnd := min(maxX-1, ox+radius)
				var ar, ag, ab, aa float64
				for sx := kStart; sx <= kEnd; sx++ {
					s := src[(sx-minX)*4 : (sx-minX)*4+4 : (sx-minX)*4+4]
					if s[3] == 0 {
						continue
					}
					kw := weights[sx-ox+radius]
					ar += s[0] * kw
					ag += s[1] * kw
					ab += s[2] * kw
					aa += s[3] * kw
				}
				idx := rowBase + (ox-outMinX)*4
				tmp[idx+0] = ar
				tmp[idx+1] = ag
				tmp[idx+2] = ab
				tmp[idx+3] = aa
			}
		}
	})

	// Vertical pass writing back to img, one cache-resident column strip at a time.
	parallelRows(outMinY, outMaxY, outW*(2*radius+1), func(y0, y1 int) {
		stripLen := min(outW, blurStripPixels) * 4
		acc := make([]float64, stripLen)
		for c0 := 0; c0 < outW*4; c0 += stripLen {
			c1 := min(outW*4, c0+stripLen)
			a := acc[:c1-c0]
			for oy := y0; oy < y1; oy++ {
				kStart := max(minY, oy-radius)
				kEnd := min(maxY-1, oy+radius)
				clear(a)
				for sy := kStart; sy <= kEnd; sy++ {
					kw := weights[sy-oy+radius]
					base := (sy - minY) * outW * 4
					t := tmp[base+c0 : base+c1]
					for i, v := range t {
						a[i] += v * kw
					}
				}
				off := img.PixOffset(outMinX, oy) + 2*c0
				dst := img.Pix[off : off+2*(c1-c0)]
				for i := 0; i < len(a); i += 4 {
					p := dst[2*i : 2*i+8 : 2*i+8]
					aOut := clampU16Float(a[i+3])
					if aOut == 0 {
						clear(p)
						continue
					}
					rOut := min(aOut, clampU16Float(a[i+0]))
					gOut := min(aOut, clampU16Float(a[i+1]))
					bOut := min(aOut, clampU16Float(a[i+2]))
					p[0], p[1] = uint8(rOut>>8), uint8(rOut)
					p[2], p[3] = uint8(gOut>>8), uint8(gOut)
					p[4], p[5] = uint8(bOut>>8), uint8(bOut)
					p[6], p[7] = uint8(aOut>>8), uint8(aOut)
				}
			}
		}
	})
	return outRect
}
