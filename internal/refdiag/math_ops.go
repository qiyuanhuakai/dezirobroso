package refdiag

import (
	"math"
	"sort"
)

// ---------------------------------------------------------------------------
// Colorimetry: sRGB -> CIELAB (D65, 2°) and CIEDE2000 (Sharma 2005),
// matching skimage.color.rgb2lab and skimage.color.deltaE_ciede2000.

var srgbLinearLUT [256]float64

func init() {
	for i := 0; i < 256; i++ {
		srgbLinearLUT[i] = srgbToLinear(float64(float32(i) / 255.0))
	}
}

func srgbToLinear(c float64) float64 {
	if c <= 0.04045 {
		return c / 12.92
	}
	return math.Pow((c+0.055)/1.055, 2.4)
}

func labF(t float64) float64 {
	const delta = 6.0 / 29.0
	const delta3 = delta * delta * delta
	if t > delta3 {
		return math.Cbrt(t)
	}
	return t/(3*delta*delta) + 4.0/29.0
}

// RGBToLab converts an RGB image to flat [L, a, b, ...] float64 values
// matching skimage.color.rgb2lab(rgb.astype(float32)/255).
func RGBToLab(m *RGB) []float64 {
	n := m.W * m.H
	out := make([]float64, n*3)
	// Exact sRGB -> XYZ D65 matrix from scikit-image / IEC 61966-2-1.
	const (
		invXn = 1.0 / 0.95047
		invYn = 1.0 / 1.00000
		invZn = 1.0 / 1.08883
	)
	parallelPixels(m.W, m.H, func(lo, hi int) {
		for y := lo; y < hi; y++ {
			base := y * m.W
			for x := 0; x < m.W; x++ {
				i := (base + x) * 3
				r := srgbLinearLUT[m.Pix[i]]
				g := srgbLinearLUT[m.Pix[i+1]]
				b := srgbLinearLUT[m.Pix[i+2]]
				X := 0.412453*r + 0.357580*g + 0.180423*b
				Y := 0.212671*r + 0.715160*g + 0.072169*b
				Z := 0.019334*r + 0.119193*g + 0.950227*b
				fx := labF(X * invXn)
				fy := labF(Y * invYn)
				fz := labF(Z * invZn)
				out[i] = 116*fy - 16
				out[i+1] = 500 * (fx - fy)
				out[i+2] = 200 * (fy - fz)
			}
		}
	})
	return out
}

// CIEDE2000 computes pixel-wise ΔE00 (kL=kC=kH=1) matching skimage.color.deltaE_ciede2000.
func CIEDE2000(lab1, lab2 []float64, w, h int) []float64 {
	out := make([]float64, w*h)
	const (
		pow25_7 = 6103515625.0 // 25^7
		deg2rad = math.Pi / 180.0
		rad2deg = 180.0 / math.Pi
	)
	parallelPixels(w, h, func(lo, hi int) {
		for y := lo; y < hi; y++ {
			row := y * w
			for x := 0; x < w; x++ {
				idx := row + x
				i := idx * 3
				L1, a1, b1 := lab1[i], lab1[i+1], lab1[i+2]
				L2, a2, b2 := lab2[i], lab2[i+1], lab2[i+2]
				if L1 == L2 && a1 == a2 && b1 == b2 {
					continue
				}

				C1 := math.Hypot(a1, b1)
				C2 := math.Hypot(a2, b2)
				Cbar := 0.5 * (C1 + C2)
				Cbar7 := Cbar * Cbar * Cbar * Cbar * Cbar * Cbar * Cbar
				G := 0.5 * (1.0 - math.Sqrt(Cbar7/(Cbar7+pow25_7)))

				a1p := (1.0 + G) * a1
				a2p := (1.0 + G) * a2
				C1p := math.Hypot(a1p, b1)
				C2p := math.Hypot(a2p, b2)

				h1p := 0.0
				if b1 != 0 || a1p != 0 {
					h1p = math.Atan2(b1, a1p) * rad2deg
					if h1p < 0 {
						h1p += 360.0
					}
				}
				h2p := 0.0
				if b2 != 0 || a2p != 0 {
					h2p = math.Atan2(b2, a2p) * rad2deg
					if h2p < 0 {
						h2p += 360.0
					}
				}

				dLp := L2 - L1
				dCp := C2p - C1p
				var dhp float64
				if C1p*C2p == 0 {
					dhp = 0
				} else {
					dh := h2p - h1p
					if math.Abs(dh) <= 180 {
						dhp = dh
					} else if dh > 180 {
						dhp = dh - 360
					} else {
						dhp = dh + 360
					}
				}
				dHp := 2.0 * math.Sqrt(C1p*C2p) * math.Sin(0.5*dhp*deg2rad)

				Lbarp := 0.5 * (L1 + L2)
				Cbarp := 0.5 * (C1p + C2p)
				var Hbarp float64
				if C1p*C2p == 0 {
					Hbarp = h1p + h2p
				} else {
					if math.Abs(h1p-h2p) <= 180 {
						Hbarp = 0.5 * (h1p + h2p)
					} else if h1p+h2p < 360 {
						Hbarp = 0.5 * (h1p + h2p + 360)
					} else {
						Hbarp = 0.5 * (h1p + h2p - 360)
					}
				}

				T := 1.0 -
					0.17*math.Cos((Hbarp-30.0)*deg2rad) +
					0.24*math.Cos((2.0*Hbarp)*deg2rad) +
					0.32*math.Cos((3.0*Hbarp+6.0)*deg2rad) -
					0.20*math.Cos((4.0*Hbarp-63.0)*deg2rad)

				dTheta := 30.0 * math.Exp(-((Hbarp-275.0)/25.0)*((Hbarp-275.0)/25.0))
				Cbarp7 := Cbarp * Cbarp * Cbarp * Cbarp * Cbarp * Cbarp * Cbarp
				RC := 2.0 * math.Sqrt(Cbarp7/(Cbarp7+pow25_7))
				L50 := Lbarp - 50.0
				SL := 1.0 + (0.015*L50*L50)/math.Sqrt(20.0+L50*L50)
				SC := 1.0 + 0.045*Cbarp
				SH := 1.0 + 0.015*Cbarp*T
				RT := -math.Sin(2.0*dTheta*deg2rad) * RC

				tL := dLp / SL
				tC := dCp / SC
				tH := dHp / SH
				val := tL*tL + tC*tC + tH*tH + RT*tC*tH
				if val < 0 {
					val = 0
				}
				out[idx] = math.Sqrt(val)
			}
		}
	})
	return out
}

// ---------------------------------------------------------------------------
// Scipy-compatible separable Gaussian, Sobel, Canny, Distance Transform, Morphology.

// reflectIndex mirrors index i into [0, n) matching scipy.ndimage mode='reflect' (d c b a | a b c d | d c b a).
func reflectIndex(i, n int) int {
	if n <= 1 {
		return 0
	}
	period := 2 * n
	i %= period
	if i < 0 {
		i += period
	}
	if i >= n {
		return period - 1 - i
	}
	return i
}

// gaussianKernel1D builds the normalized 1D Gaussian kernel matching scipy.ndimage.gaussian_filter(truncate=4.0).
func gaussianKernel1D(sigma float64) ([]float64, int) {
	if sigma <= 0 {
		return []float64{1}, 0
	}
	r := int(4.0*sigma + 0.5)
	k := make([]float64, 2*r+1)
	s2 := 2 * sigma * sigma
	var sum float64
	for i := -r; i <= r; i++ {
		v := math.Exp(-float64(i*i) / s2)
		k[i+r] = v
		sum += v
	}
	for i := range k {
		k[i] /= sum
	}
	return k, r
}

// GaussianFilterF64 applies separable 2D Gaussian smoothing (scipy.ndimage.gaussian_filter, mode='reflect').
func GaussianFilterF64(src []float64, w, h int, sigma float64) []float64 {
	if sigma <= 0 || w == 0 || h == 0 {
		return append([]float64(nil), src...)
	}
	k, r := gaussianKernel1D(sigma)
	tmp := make([]float64, w*h)
	parallelRows(h, func(lo, hi int) {
		for y := lo; y < hi; y++ {
			row := src[y*w : (y+1)*w]
			out := tmp[y*w : (y+1)*w]
			for x := 0; x < w; x++ {
				var acc float64
				if x >= r && x+r < w {
					for j := -r; j <= r; j++ {
						acc += row[x+j] * k[j+r]
					}
				} else {
					for j := -r; j <= r; j++ {
						acc += row[reflectIndex(x+j, w)] * k[j+r]
					}
				}
				out[x] = acc
			}
		}
	})
	dst := make([]float64, w*h)
	parallelRows(h, func(lo, hi int) {
		for y := lo; y < hi; y++ {
			out := dst[y*w : (y+1)*w]
			for j := -r; j <= r; j++ {
				wt := k[j+r]
				ry := reflectIndex(y+j, h) * w
				for x := 0; x < w; x++ {
					out[x] += tmp[ry+x] * wt
				}
			}
		}
	})
	return dst
}

// SobelF64 computes the Sobel derivative along axis 0 (y) or axis 1 (x),
// matching scipy.ndimage.sobel(..., mode='reflect').
func SobelF64(src []float64, w, h int, axis int) []float64 {
	tmp := make([]float64, w*h)
	dst := make([]float64, w*h)
	if axis == 1 {
		// Horizontal derivative [-1, 0, 1], then vertical smoothing [1, 2, 1].
		parallelRows(h, func(lo, hi int) {
			for y := lo; y < hi; y++ {
				row := src[y*w : (y+1)*w]
				out := tmp[y*w : (y+1)*w]
				for x := 0; x < w; x++ {
					out[x] = row[reflectIndex(x+1, w)] - row[reflectIndex(x-1, w)]
				}
			}
		})
		parallelRows(h, func(lo, hi int) {
			for y := lo; y < hi; y++ {
				r0 := tmp[reflectIndex(y-1, h)*w:]
				r1 := tmp[y*w:]
				r2 := tmp[reflectIndex(y+1, h)*w:]
				out := dst[y*w : (y+1)*w]
				for x := 0; x < w; x++ {
					out[x] = r0[x] + 2*r1[x] + r2[x]
				}
			}
		})
	} else {
		// Horizontal smoothing [1, 2, 1], then vertical derivative [-1, 0, 1].
		parallelRows(h, func(lo, hi int) {
			for y := lo; y < hi; y++ {
				row := src[y*w : (y+1)*w]
				out := tmp[y*w : (y+1)*w]
				for x := 0; x < w; x++ {
					out[x] = row[reflectIndex(x-1, w)] + 2*row[x] + row[reflectIndex(x+1, w)]
				}
			}
		})
		parallelRows(h, func(lo, hi int) {
			for y := lo; y < hi; y++ {
				r0 := tmp[reflectIndex(y-1, h)*w:]
				r2 := tmp[reflectIndex(y+1, h)*w:]
				out := dst[y*w : (y+1)*w]
				for x := 0; x < w; x++ {
					out[x] = r2[x] - r0[x]
				}
			}
		})
	}
	return dst
}

// BinaryErosion applies 4-connected binary erosion matching scipy.ndimage.binary_erosion.
func BinaryErosion(mask []bool, w, h, iterations int, borderValue bool) []bool {
	cur := append([]bool(nil), mask...)
	nxt := make([]bool, w*h)
	for it := 0; it < iterations; it++ {
		parallelRows(h, func(lo, hi int) {
			for y := lo; y < hi; y++ {
				row := y * w
				for x := 0; x < w; x++ {
					if !cur[row+x] {
						nxt[row+x] = false
						continue
					}
					up := borderValue
					if y > 0 {
						up = cur[row-w+x]
					}
					dn := borderValue
					if y+1 < h {
						dn = cur[row+w+x]
					}
					lt := borderValue
					if x > 0 {
						lt = cur[row+x-1]
					}
					rt := borderValue
					if x+1 < w {
						rt = cur[row+x+1]
					}
					nxt[row+x] = up && dn && lt && rt
				}
			}
		})
		cur, nxt = nxt, cur
	}
	return cur
}

// CannyEdges computes Canny edges + Sobel gradient orientations matching
// likeness_review.line_map (skimage.feature.canny + arctan2(sobel_y, sobel_x)).
func CannyEdges(light []float64, w, h int, sigma, lowThresh, highThresh float64, mask []bool) ([]bool, []float64) {
	blur := GaussianFilterF64(light, w, h, sigma)
	dy := SobelF64(blur, w, h, 0)
	dx := SobelF64(blur, w, h, 1)
	orient := make([]float64, w*h)
	for i := range orient {
		orient[i] = math.Atan2(dy[i], dx[i])
	}

	// skimage.feature.canny computes gradient via [-1, 0, 1] / 2 on masked smoothed image.
	// When mask is provided, skimage smooths masked image normalized by smoothed mask,
	// then erodes the mask by 1 pixel (8-connected) before NMS.
	var smooth []float64
	erodedMask := make([]bool, w*h)
	if mask != nil {
		// Smooth image*mask / smooth(mask) as in skimage._preprocess.
		masked := make([]float64, w*h)
		mfloat := make([]float64, w*h)
		for i, ok := range mask {
			if ok {
				masked[i] = light[i]
				mfloat[i] = 1
			}
		}
		smImg := GaussianFilterF64(masked, w, h, sigma)
		smMsk := GaussianFilterF64(mfloat, w, h, sigma)
		smooth = make([]float64, w*h)
		for i := range smooth {
			if smMsk[i] > 0 {
				smooth[i] = smImg[i] / smMsk[i]
			}
		}
		// 8-connected erosion of mask (skimage uses 3x3 ones structuring element).
		for y := 1; y < h-1; y++ {
			for x := 1; x < w-1; x++ {
				ok := true
				for oy := -1; oy <= 1 && ok; oy++ {
					for ox := -1; ox <= 1; ox++ {
						if !mask[(y+oy)*w+(x+ox)] {
							ok = false
							break
						}
					}
				}
				erodedMask[y*w+x] = ok
			}
		}
	} else {
		smooth = blur
		for y := 1; y < h-1; y++ {
			for x := 1; x < w-1; x++ {
				erodedMask[y*w+x] = true
			}
		}
	}

	// skimage.feature.canny uses scipy.ndimage.sobel directly without /4 scaling.
	gx := SobelF64(smooth, w, h, 1)
	gy := SobelF64(smooth, w, h, 0)
	mag := make([]float64, w*h)
	for i := range mag {
		mag[i] = math.Hypot(gx[i], gy[i])
	}

	// Interpolated non-maximum suppression (exact skimage.feature._canny).
	localMax := make([]float64, w*h)
	parallelRows(h, func(lo, hi int) {
		for y := max(1, lo); y < min(h-1, hi); y++ {
			for x := 1; x < w-1; x++ {
				i := y*w + x
				if !erodedMask[i] {
					continue
				}
				m := mag[i]
				if m < lowThresh {
					continue
				}
				ix := gx[i]
				iy := gy[i]
				ax, ay := math.Abs(ix), math.Abs(iy)
				var n1, n2 float64
				if (iy >= 0 && ix >= 0) || (iy <= 0 && ix <= 0) {
					// Same sign: diagonal is (+1,+1) / (-1,-1).
					if ay >= ax {
						w1 := ax / ay
						n1 = mag[(y+1)*w+x]*(1-w1) + mag[(y+1)*w+x+1]*w1
						n2 = mag[(y-1)*w+x]*(1-w1) + mag[(y-1)*w+x-1]*w1
					} else {
						w1 := ay / ax
						n1 = mag[y*w+x+1]*(1-w1) + mag[(y+1)*w+x+1]*w1
						n2 = mag[y*w+x-1]*(1-w1) + mag[(y-1)*w+x-1]*w1
					}
				} else {
					// Opposite sign: diagonal is (+1,-1) / (-1,+1).
					if ay >= ax {
						w1 := ax / ay
						n1 = mag[(y+1)*w+x]*(1-w1) + mag[(y+1)*w+x-1]*w1
						n2 = mag[(y-1)*w+x]*(1-w1) + mag[(y-1)*w+x+1]*w1
					} else {
						w1 := ay / ax
						n1 = mag[y*w+x+1]*(1-w1) + mag[(y-1)*w+x+1]*w1
						n2 = mag[y*w+x-1]*(1-w1) + mag[(y+1)*w+x-1]*w1
					}
				}
				if m >= n1 && m >= n2 {
					localMax[i] = m
				}
			}
		}
	})

	// Hysteresis thresholding (8-connected BFS from high >= highThresh through low >= lowThresh).
	edges := make([]bool, w*h)
	var queue []int
	for i, m := range localMax {
		if m >= highThresh {
			edges[i] = true
			queue = append(queue, i)
		}
	}
	for head := 0; head < len(queue); head++ {
		idx := queue[head]
		cx, cy := idx%w, idx/w
		for oy := -1; oy <= 1; oy++ {
			ny := cy + oy
			if ny < 0 || ny >= h {
				continue
			}
			for ox := -1; ox <= 1; ox++ {
				if ox == 0 && oy == 0 {
					continue
				}
				nx := cx + ox
				if nx < 0 || nx >= w {
					continue
				}
				ni := ny*w + nx
				if !edges[ni] && localMax[ni] >= lowThresh {
					edges[ni] = true
					queue = append(queue, ni)
				}
			}
		}
	}
	return edges, orient
}

// DistanceTransformEDT computes exact 2D Euclidean distance transform matching
// scipy.ndimage.distance_transform_edt(input, return_indices=True), where
// input[i] == false are zero-distance seeds and input[i] == true are queried.
// Uses Felzenszwalb & Huttenlocher's O(W*H) lower-envelope algorithm, parallelized.
func DistanceTransformEDT(input []bool, w, h int) ([]float64, []int) {
	const inf = 1e20
	// Pass 1: column-wise squared distance + nearest y index.
	colDist := make([]float64, w*h)
	colSrcY := make([]int, w*h)
	parallelRows(w, func(lo, hi int) {
		v := make([]int, h)
		z := make([]float64, h+1)
		for x := lo; x < hi; x++ {
			k := 0
			hasSeed := false
			for y := 0; y < h; y++ {
				if !input[y*w+x] {
					if !hasSeed {
						v[0] = y
						z[0] = -inf
						z[1] = inf
						hasSeed = true
						continue
					}
					q := y
					var s float64
					for {
						r := v[k]
						s = float64(q*q-r*r) / float64(2*(q-r))
						if s > z[k] {
							break
						}
						k--
					}
					k++
					v[k] = q
					z[k] = s
					z[k+1] = inf
				}
			}
			if !hasSeed {
				for y := 0; y < h; y++ {
					colDist[y*w+x] = inf
					colSrcY[y*w+x] = -1
				}
				continue
			}
			j := 0
			for y := 0; y < h; y++ {
				for z[j+1] < float64(y) {
					j++
				}
				d := float64(y - v[j])
				colDist[y*w+x] = d * d
				colSrcY[y*w+x] = v[j]
			}
		}
	})

	// Pass 2: row-wise lower envelope of parabolas f(q) + (x - q)^2.
	dist := make([]float64, w*h)
	nearest := make([]int, w*h)
	parallelRows(h, func(lo, hi int) {
		v := make([]int, w)
		z := make([]float64, w+1)
		for y := lo; y < hi; y++ {
			row := y * w
			k := 0
			hasFinite := false
			for q := 0; q < w; q++ {
				fq := colDist[row+q]
				if fq >= inf*0.5 {
					continue
				}
				if !hasFinite {
					v[0] = q
					z[0] = -inf
					z[1] = inf
					hasFinite = true
					continue
				}
				var s float64
				for {
					r := v[k]
					fr := colDist[row+r]
					s = ((fq + float64(q*q)) - (fr + float64(r*r))) / float64(2*(q-r))
					if s > z[k] {
						break
					}
					k--
					if k < 0 {
						k = 0
						s = -inf
						break
					}
				}
				if s == -inf {
					v[0] = q
					z[0] = -inf
					z[1] = inf
				} else {
					k++
					v[k] = q
					z[k] = s
					z[k+1] = inf
				}
			}
			if !hasFinite {
				for x := 0; x < w; x++ {
					dist[row+x] = inf
					nearest[row+x] = -1
				}
				continue
			}
			j := 0
			for x := 0; x < w; x++ {
				for z[j+1] < float64(x) {
					j++
				}
				sx := v[j]
				dx := float64(x - sx)
				d2 := dx*dx + colDist[row+sx]
				dist[row+x] = math.Sqrt(d2)
				nearest[row+x] = colSrcY[row+sx]*w + sx
			}
		}
	})
	return dist, nearest
}

// MaxFilterBool applies a square maximum filter of size (2r+1) with constant-false border.
func MaxFilterBool(src []bool, w, h, size int) []bool {
	if size <= 1 {
		return append([]bool(nil), src...)
	}
	r := size / 2
	tmp := make([]bool, w*h)
	parallelRows(h, func(lo, hi int) {
		for y := lo; y < hi; y++ {
			row := y * w
			// Sliding window count of true values.
			cnt := 0
			for x := 0; x < min(w, r+1); x++ {
				if src[row+x] {
					cnt++
				}
			}
			for x := 0; x < w; x++ {
				tmp[row+x] = cnt > 0
				if x-r >= 0 && src[row+x-r] {
					cnt--
				}
				if x+r+1 < w && src[row+x+r+1] {
					cnt++
				}
			}
		}
	})
	dst := make([]bool, w*h)
	parallelRows(w, func(lo, hi int) {
		for x := lo; x < hi; x++ {
			cnt := 0
			for y := 0; y < min(h, r+1); y++ {
				if tmp[y*w+x] {
					cnt++
				}
			}
			for y := 0; y < h; y++ {
				dst[y*w+x] = cnt > 0
				if y-r >= 0 && tmp[(y-r)*w+x] {
					cnt--
				}
				if y+r+1 < h && tmp[(y+r+1)*w+x] {
					cnt++
				}
			}
		}
	})
	return dst
}

// MinFilterBool applies a square minimum filter of size (2r+1) with constant-false border.
func MinFilterBool(src []bool, w, h, size int) []bool {
	if size <= 1 {
		return append([]bool(nil), src...)
	}
	r := size / 2
	need := 2*r + 1
	tmp := make([]bool, w*h)
	parallelRows(h, func(lo, hi int) {
		for y := lo; y < hi; y++ {
			row := y * w
			cnt := 0
			for x := 0; x < min(w, r+1); x++ {
				if src[row+x] {
					cnt++
				}
			}
			for x := 0; x < w; x++ {
				// Window is [x-r, x+r]; pixels outside [0, w) are false.
				tmp[row+x] = cnt == need
				if x-r >= 0 && src[row+x-r] {
					cnt--
				}
				if x+r+1 < w && src[row+x+r+1] {
					cnt++
				}
			}
		}
	})
	dst := make([]bool, w*h)
	parallelRows(w, func(lo, hi int) {
		for x := lo; x < hi; x++ {
			cnt := 0
			for y := 0; y < min(h, r+1); y++ {
				if tmp[y*w+x] {
					cnt++
				}
			}
			for y := 0; y < h; y++ {
				dst[y*w+x] = cnt == need
				if y-r >= 0 && tmp[(y-r)*w+x] {
					cnt--
				}
				if y+r+1 < h && tmp[(y+r+1)*w+x] {
					cnt++
				}
			}
		}
	})
	return dst
}

// MaxFilterF64 applies a square maximum filter of size (2r+1) with reflect border.
func MaxFilterF64(src []float64, w, h, size int) []float64 {
	if size <= 1 {
		return append([]float64(nil), src...)
	}
	r := size / 2
	tmp := make([]float64, w*h)
	parallelRows(h, func(lo, hi int) {
		for y := lo; y < hi; y++ {
			row := src[y*w : (y+1)*w]
			out := tmp[y*w : (y+1)*w]
			for x := 0; x < w; x++ {
				best := -math.MaxFloat64
				for k := x - r; k <= x+r; k++ {
					v := row[reflectIndex(k, w)]
					if v > best {
						best = v
					}
				}
				out[x] = best
			}
		}
	})
	dst := make([]float64, w*h)
	parallelRows(h, func(lo, hi int) {
		for y := lo; y < hi; y++ {
			out := dst[y*w : (y+1)*w]
			for x := 0; x < w; x++ {
				best := -math.MaxFloat64
				for k := y - r; k <= y+r; k++ {
					v := tmp[reflectIndex(k, h)*w+x]
					if v > best {
						best = v
					}
				}
				out[x] = best
			}
		}
	})
	return dst
}

// LargestComponentArea returns the area of the largest 4-connected true component.
func LargestComponentArea(mask []bool, w, h int) int {
	visited := make([]bool, w*h)
	best := 0
	var stack []int
	for i, on := range mask {
		if !on || visited[i] {
			continue
		}
		visited[i] = true
		stack = append(stack[:0], i)
		area := 0
		for len(stack) > 0 {
			cur := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			area++
			cx, cy := cur%w, cur/w
			if cx > 0 && mask[cur-1] && !visited[cur-1] {
				visited[cur-1] = true
				stack = append(stack, cur-1)
			}
			if cx+1 < w && mask[cur+1] && !visited[cur+1] {
				visited[cur+1] = true
				stack = append(stack, cur+1)
			}
			if cy > 0 && mask[cur-w] && !visited[cur-w] {
				visited[cur-w] = true
				stack = append(stack, cur-w)
			}
			if cy+1 < h && mask[cur+w] && !visited[cur+w] {
				visited[cur+w] = true
				stack = append(stack, cur+w)
			}
		}
		if area > best {
			best = area
		}
	}
	return best
}

// ---------------------------------------------------------------------------
// Normalized Cross-Correlation (skimage.feature.match_template).

// MatchTemplateNCC computes valid normalized cross-correlation between img (iw x ih)
// and tmpl (tw x th). Returns the score grid of size (iw-tw+1) x (ih-th+1).
func MatchTemplateNCC(img []float64, iw, ih int, tmpl []float64, tw, th int) ([]float64, int, int) {
	ow := iw - tw + 1
	oh := ih - th + 1
	if ow <= 0 || oh <= 0 {
		return nil, 0, 0
	}
	tn := float64(tw * th)
	var tSum float64
	for _, v := range tmpl {
		tSum += v
	}
	tMean := tSum / tn
	tZero := make([]float64, len(tmpl))
	var tSSD float64
	for i, v := range tmpl {
		d := v - tMean
		tZero[i] = d
		tSSD += d * d
	}

	// Build 2D integral images of img and img^2 for O(1) window mean/variance.
	s1 := make([]float64, (ih+1)*(iw+1))
	s2 := make([]float64, (ih+1)*(iw+1))
	stride := iw + 1
	for y := 0; y < ih; y++ {
		var r1, r2 float64
		for x := 0; x < iw; x++ {
			v := img[y*iw+x]
			r1 += v
			r2 += v * v
			idx := (y+1)*stride + (x + 1)
			s1[idx] = s1[idx-stride] + r1
			s2[idx] = s2[idx-stride] + r2
		}
	}

	scores := make([]float64, ow*oh)
	if tSSD <= 1e-12 {
		return scores, ow, oh
	}
	parallelRows(oh, func(lo, hi int) {
		for oy := lo; oy < hi; oy++ {
			for ox := 0; ox < ow; ox++ {
				// Integral window sum of img and img^2 over [ox..ox+tw, oy..oy+th).
				a := oy*stride + ox
				b := oy*stride + (ox + tw)
				c := (oy+th)*stride + ox
				d := (oy+th)*stride + (ox + tw)
				wSum := s1[d] - s1[b] - s1[c] + s1[a]
				wSum2 := s2[d] - s2[b] - s2[c] + s2[a]
				wVar := wSum2 - (wSum*wSum)/tn
				if wVar <= 1e-12 {
					scores[oy*ow+ox] = 0
					continue
				}
				var dot float64
				for ty := 0; ty < th; ty++ {
					iRow := img[(oy+ty)*iw+ox:]
					tRow := tZero[ty*tw:]
					for tx := 0; tx < tw; tx++ {
						dot += iRow[tx] * tRow[tx]
					}
				}
				denom := math.Sqrt(wVar * tSSD)
				val := dot / denom
				if val > 1 {
					val = 1
				} else if val < -1 {
					val = -1
				}
				scores[oy*ow+ox] = val
			}
		}
	})
	return scores, ow, oh
}

// ---------------------------------------------------------------------------
// Optical flow TV-L1 (Zach-Pock-Bischof) + bilinear map_coordinates.

// MapCoordinatesBilinear evaluates src at continuous (sy, sx) coordinates with
// nearest-border clamping, matching scipy.ndimage.map_coordinates(..., order=1, mode="nearest").
func MapCoordinatesBilinear(src []float64, w, h int, sy, sx []float64) []float64 {
	out := make([]float64, w*h)
	parallelRows(h, func(lo, hi int) {
		for y := lo; y < hi; y++ {
			row := y * w
			for x := 0; x < w; x++ {
				i := row + x
				fx := sx[i]
				fy := sy[i]
				if fx < 0 {
					fx = 0
				} else if fx > float64(w-1) {
					fx = float64(w - 1)
				}
				if fy < 0 {
					fy = 0
				} else if fy > float64(h-1) {
					fy = float64(h - 1)
				}
				x0 := int(math.Floor(fx))
				y0 := int(math.Floor(fy))
				x1 := min(x0+1, w-1)
				y1 := min(y0+1, h-1)
				wx := fx - float64(x0)
				wy := fy - float64(y0)
				top := src[y0*w+x0]*(1-wx) + src[y0*w+x1]*wx
				bot := src[y1*w+x0]*(1-wx) + src[y1*w+x1]*wx
				out[i] = top*(1-wy) + bot*wy
			}
		}
	})
	return out
}

// OpticalFlowTVL1 estimates dense (dy, dx) displacement from ref to mov
// using a coarse-to-fine Zach-Pock-Bischof TV-L1 solver matching skimage.registration.optical_flow_tvl1.
func OpticalFlowTVL1(ref, mov []float64, w, h int, numWarp int) (dy, dx []float64) {
	if numWarp < 1 {
		numWarp = 4
	}
	const (
		attachment = 15.0
		tightness  = 0.3
		tau        = 0.25
		numIter    = 10
		tol        = 1e-4
	)
	// Build image pyramid down to ~16px minimum side.
	type level struct {
		w, h     int
		ref, mov []float64
	}
	levels := []level{{w: w, h: h, ref: ref, mov: mov}}
	for min(levels[len(levels)-1].w, levels[len(levels)-1].h) > 16 {
		prev := levels[len(levels)-1]
		nw, nh := max(1, prev.w/2), max(1, prev.h/2)
		if nw == prev.w && nh == prev.h {
			break
		}
		sr := GaussianFilterF64(prev.ref, prev.w, prev.h, 0.8)
		sm := GaussianFilterF64(prev.mov, prev.w, prev.h, 0.8)
		levels = append(levels, level{
			w:   nw,
			h:   nh,
			ref: ResizeBilinearF64(sr, prev.w, prev.h, nw, nh),
			mov: ResizeBilinearF64(sm, prev.w, prev.h, nw, nh),
		})
	}

	var u, v []float64
	for li := len(levels) - 1; li >= 0; li-- {
		lv := levels[li]
		lw, lh := lv.w, lv.h
		n := lw * lh
		if u == nil {
			u = make([]float64, n)
			v = make([]float64, n)
		} else {
			prev := levels[li+1]
			u = ResizeBilinearF64(u, prev.w, prev.h, lw, lh)
			v = ResizeBilinearF64(v, prev.w, prev.h, lw, lh)
			sx := float64(lw) / float64(prev.w)
			sy := float64(lh) / float64(prev.h)
			for i := range u {
				u[i] *= sx
				v[i] *= sy
			}
		}

		// Spatial gradients of mov.
		gx := make([]float64, n)
		gy := make([]float64, n)
		for y := 0; y < lh; y++ {
			for x := 0; x < lw; x++ {
				xm, xp := max(0, x-1), min(lw-1, x+1)
				ym, yp := max(0, y-1), min(lh-1, y+1)
				gx[y*lw+x] = 0.5 * (lv.mov[y*lw+xp] - lv.mov[y*lw+xm])
				gy[y*lw+x] = 0.5 * (lv.mov[yp*lw+x] - lv.mov[ym*lw+x])
			}
		}

		pux := make([]float64, n)
		puy := make([]float64, n)
		pvx := make([]float64, n)
		pvy := make([]float64, n)
		syBuf := make([]float64, n)
		sxBuf := make([]float64, n)
		lt := attachment * tightness
		step := tau / tightness

		rho0 := make([]float64, n)
		g2 := make([]float64, n)
		for warp := 0; warp < numWarp; warp++ {
			for y := 0; y < lh; y++ {
				for x := 0; x < lw; x++ {
					i := y*lw + x
					sxBuf[i] = float64(x) + u[i]
					syBuf[i] = float64(y) + v[i]
				}
			}
			warped := MapCoordinatesBilinear(lv.mov, lw, lh, syBuf, sxBuf)
			wgx := MapCoordinatesBilinear(gx, lw, lh, syBuf, sxBuf)
			wgy := MapCoordinatesBilinear(gy, lw, lh, syBuf, sxBuf)

			for i := 0; i < n; i++ {
				rho0[i] = warped[i] - wgx[i]*u[i] - wgy[i]*v[i] - lv.ref[i]
				g2[i] = max(wgx[i]*wgx[i]+wgy[i]*wgy[i], 1e-9)
			}

			for iter := 0; iter < numIter; iter++ {
				maxDiff := 0.0
				// Update u, v via thresholding + divergence of dual variables.
				for y := 0; y < lh; y++ {
					for x := 0; x < lw; x++ {
						i := y*lw + x
						divU := pux[i] + puy[i]
						divV := pvx[i] + pvy[i]
						if x > 0 {
							divU -= pux[i-1]
							divV -= pvx[i-1]
						}
						if y > 0 {
							divU -= puy[i-lw]
							divV -= pvy[i-lw]
						}
						if x == lw-1 {
							divU -= pux[i]
							divV -= pvx[i]
						}
						if y == lh-1 {
							divU -= puy[i]
							divV -= pvy[i]
						}
						uBar := u[i] + tightness*divU
						vBar := v[i] + tightness*divV

						rho := rho0[i] + wgx[i]*uBar + wgy[i]*vBar
						var du, dv float64
						thr := lt * g2[i]
						if rho < -thr {
							du = lt * wgx[i]
							dv = lt * wgy[i]
						} else if rho > thr {
							du = -lt * wgx[i]
							dv = -lt * wgy[i]
						} else {
							s := -rho / g2[i]
							du = s * wgx[i]
							dv = s * wgy[i]
						}
						nu := uBar + du
						nv := vBar + dv
						diff := math.Abs(nu-u[i]) + math.Abs(nv-v[i])
						if diff > maxDiff {
							maxDiff = diff
						}
						u[i] = nu
						v[i] = nv
					}
				}
				// Update dual variables p with projection onto unit L2 ball.
				for y := 0; y < lh; y++ {
					for x := 0; x < lw; x++ {
						i := y*lw + x
						var ux, uy, vx, vy float64
						if x+1 < lw {
							ux = u[i+1] - u[i]
							vx = v[i+1] - v[i]
						}
						if y+1 < lh {
							uy = u[i+lw] - u[i]
							vy = v[i+lw] - v[i]
						}
						nu := 1.0 + step*math.Hypot(ux, uy)
						nv := 1.0 + step*math.Hypot(vx, vy)
						pux[i] = (pux[i] + step*ux) / nu
						puy[i] = (puy[i] + step*uy) / nu
						pvx[i] = (pvx[i] + step*vx) / nv
						pvy[i] = (pvy[i] + step*vy) / nv
					}
				}
				if maxDiff < tol {
					break
				}
			}
		}
	}
	return v, u
}

// ---------------------------------------------------------------------------
// Marching Squares (skimage.measure.find_contours at level 0.5 on binary mask)
// and Douglas-Peucker polygon simplification (skimage.measure.approximate_polygon).

// FindContours extracts closed iso-contours at level 0.5 from a 1-pixel zero-padded
// binary mask, returning contours as slices of [y, x] coordinates in padded space
// (matching skimage.measure.find_contours(np.pad(mask, 1), 0.5)).
func FindContours(mask []bool, w, h int) [][][2]float64 {
	pw, ph := w+2, h+2
	val := func(r, c int) bool {
		if r < 1 || r > h || c < 1 || c > w {
			return false
		}
		return mask[(r-1)*w+(c-1)]
	}
	// Each grid edge is identified by integer half-coordinates (2*y, 2*x).
	type pt2 struct{ y2, x2 int }
	type seg struct{ a, b pt2 }

	// Build directed contour segments using standard marching squares lookup
	// with low-connectivity saddle resolution (matching skimage fully_connected='low').
	adj := make(map[pt2][]pt2)
	addSeg := func(a, b pt2) {
		adj[a] = append(adj[a], b)
	}
	for r := 0; r < ph-1; r++ {
		for c := 0; c < pw-1; c++ {
			ul := val(r, c)
			ur := val(r, c+1)
			ll := val(r+1, c)
			lr := val(r+1, c+1)
			code := 0
			if ul {
				code |= 8
			}
			if ur {
				code |= 4
			}
			if lr {
				code |= 2
			}
			if ll {
				code |= 1
			}
			if code == 0 || code == 15 {
				continue
			}
			top := pt2{2 * r, 2*c + 1}
			right := pt2{2*r + 1, 2 * (c + 1)}
			bottom := pt2{2 * (r + 1), 2*c + 1}
			left := pt2{2*r + 1, 2 * c}

			// Orient segments so interior (1) is on the right (clockwise around 1-regions,
			// matching skimage positive_orientation='low').
			switch code {
			case 1:
				addSeg(left, bottom)
			case 2:
				addSeg(bottom, right)
			case 3:
				addSeg(left, right)
			case 4:
				addSeg(right, top)
			case 5: // saddle: ur & ll (low connectivity separates 1s)
				addSeg(left, bottom)
				addSeg(right, top)
			case 6:
				addSeg(bottom, top)
			case 7:
				addSeg(left, top)
			case 8:
				addSeg(top, left)
			case 9:
				addSeg(top, bottom)
			case 10: // saddle: ul & lr
				addSeg(top, left)
				addSeg(bottom, right)
			case 11:
				addSeg(top, right)
			case 12:
				addSeg(right, left)
			case 13:
				addSeg(right, bottom)
			case 14:
				addSeg(bottom, left)
			}
		}
	}

	// Deterministic traversal order over start vertices.
	starts := make([]pt2, 0, len(adj))
	for k := range adj {
		starts = append(starts, k)
	}
	sort.Slice(starts, func(i, j int) bool {
		if starts[i].y2 != starts[j].y2 {
			return starts[i].y2 < starts[j].y2
		}
		return starts[i].x2 < starts[j].x2
	})

	used := make(map[seg]bool, len(adj)*2)
	var contours [][][2]float64
	for _, start := range starts {
		for _, next := range adj[start] {
			s0 := seg{start, next}
			if used[s0] {
				continue
			}
			used[s0] = true
			pts := [][2]float64{
				{float64(start.y2) * 0.5, float64(start.x2) * 0.5},
				{float64(next.y2) * 0.5, float64(next.x2) * 0.5},
			}
			cur := next
			for cur != start {
				found := false
				for _, cand := range adj[cur] {
					sc := seg{cur, cand}
					if !used[sc] {
						used[sc] = true
						pts = append(pts, [2]float64{float64(cand.y2) * 0.5, float64(cand.x2) * 0.5})
						cur = cand
						found = true
						break
					}
				}
				if !found {
					break
				}
			}
			contours = append(contours, pts)
		}
	}
	return contours
}

// ApproximatePolygon simplifies a polyline using Douglas-Peucker with exact
// tolerance semantics matching skimage.measure.approximate_polygon.
func ApproximatePolygon(pts [][2]float64, tolerance float64) [][2]float64 {
	if tolerance <= 0 || len(pts) <= 2 {
		return append([][2]float64(nil), pts...)
	}
	keep := make([]bool, len(pts))
	keep[0] = true
	keep[len(pts)-1] = true

	type span struct{ lo, hi int }
	stack := []span{{0, len(pts) - 1}}
	for len(stack) > 0 {
		sp := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if sp.hi-sp.lo <= 1 {
			continue
		}
		p0, p1 := pts[sp.lo], pts[sp.hi]
		dy, dx := p1[0]-p0[0], p1[1]-p0[1]
		segLen := math.Hypot(dy, dx)
		maxDist := -1.0
		maxIdx := sp.lo
		for i := sp.lo + 1; i < sp.hi; i++ {
			var d float64
			if segLen == 0 {
				d = math.Hypot(pts[i][0]-p0[0], pts[i][1]-p0[1])
			} else {
				d = math.Abs(dy*(pts[i][1]-p0[1])-dx*(pts[i][0]-p0[0])) / segLen
			}
			if d > maxDist {
				maxDist = d
				maxIdx = i
			}
		}
		if maxDist > tolerance {
			keep[maxIdx] = true
			stack = append(stack, span{sp.lo, maxIdx}, span{maxIdx, sp.hi})
		}
	}
	out := make([][2]float64, 0, len(pts))
	for i, ok := range keep {
		if ok {
			out = append(out, pts[i])
		}
	}
	return out
}

// ---------------------------------------------------------------------------
// Statistical helpers.

// PercentileF64 computes the q-th percentile (0..100) using linear interpolation (np.percentile).
func PercentileF64(vals []float64, q float64) (float64, bool) {
	if len(vals) == 0 {
		return 0, false
	}
	cp := append([]float64(nil), vals...)
	sort.Float64s(cp)
	pos := (q / 100.0) * float64(len(cp)-1)
	lo := int(math.Floor(pos))
	hi := int(math.Ceil(pos))
	if lo == hi {
		return cp[lo], true
	}
	return cp[lo] + (pos-float64(lo))*(cp[hi]-cp[lo]), true
}

// MedianLowInt returns statistics.median_low on a non-empty int slice.
func MedianLowInt(vals []int) int {
	cp := append([]int(nil), vals...)
	sort.Ints(cp)
	n := len(cp)
	if n%2 == 1 {
		return cp[n/2]
	}
	return cp[n/2-1]
}
