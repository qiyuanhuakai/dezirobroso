package normalmap

import "math"

const sdfInf = 1e20

// ComputeSignedDistance computes an exact 2D Euclidean signed distance field
// from an alpha plane using the O(W*H) Felzenszwalb-Huttenlocher separable
// squared Euclidean distance transform.
//
// Pixels with alpha >= threshold (with threshold 0 treated as 1 so fully
// transparent pixels are never inside) are considered inside the shape and
// receive positive distances; pixels outside receive negative distances.
// The half-pixel boundary convention (d - 0.5 inside, -(d - 0.5) outside)
// places the zero level set smoothly midway between adjacent inside/outside
// pixel centers so the gradient magnitude is 1 across the silhouette.
func ComputeSignedDistance(alpha []uint8, w, h int, threshold uint8) []float32 {
	if w <= 0 || h <= 0 || len(alpha) < w*h {
		return nil
	}
	if threshold == 0 {
		threshold = 1
	}

	n := w * h
	hasInside := false
	hasOutside := false
	for i := 0; i < n; i++ {
		if alpha[i] >= threshold {
			hasInside = true
		} else {
			hasOutside = true
		}
		if hasInside && hasOutside {
			break
		}
	}

	out := make([]float32, n)
	if !hasInside {
		neg := -float32(math.Hypot(float64(w), float64(h)))
		for i := range out {
			out[i] = neg
		}
		return out
	}
	if !hasOutside {
		pos := float32(math.Hypot(float64(w), float64(h)))
		for i := range out {
			out[i] = pos
		}
		return out
	}

	// Distance from inside pixels to the nearest outside pixel.
	inGrid := make([]float64, n)
	// Distance from outside pixels to the nearest inside pixel.
	outGrid := make([]float64, n)
	for i := 0; i < n; i++ {
		if alpha[i] >= threshold {
			inGrid[i] = sdfInf
			outGrid[i] = 0
		} else {
			inGrid[i] = 0
			outGrid[i] = sdfInf
		}
	}

	maxDim := w
	if h > maxDim {
		maxDim = h
	}
	scratch := newEDTScratch(maxDim)

	edt2D(inGrid, w, h, scratch)
	edt2D(outGrid, w, h, scratch)

	for i := 0; i < n; i++ {
		if alpha[i] >= threshold {
			d := math.Sqrt(inGrid[i]) - 0.5
			if d < 0.5 {
				d = 0.5
			}
			out[i] = float32(d)
		} else {
			d := math.Sqrt(outGrid[i]) - 0.5
			if d < 0.5 {
				d = 0.5
			}
			out[i] = -float32(d)
		}
	}
	return out
}

type edtScratch struct {
	f   []float64
	d   []float64
	v   []int
	z   []float64
}

func newEDTScratch(maxDim int) *edtScratch {
	return &edtScratch{
		f: make([]float64, maxDim),
		d: make([]float64, maxDim),
		v: make([]int, maxDim),
		z: make([]float64, maxDim+1),
	}
}

// edt2D performs an in-place separable squared Euclidean distance transform.
func edt2D(grid []float64, w, h int, s *edtScratch) {
	// Pass 1: transform along columns.
	for x := 0; x < w; x++ {
		for y := 0; y < h; y++ {
			s.f[y] = grid[y*w+x]
		}
		edt1D(s.f[:h], s.d[:h], s.v[:h], s.z[:h+1])
		for y := 0; y < h; y++ {
			grid[y*w+x] = s.d[y]
		}
	}
	// Pass 2: transform along rows.
	for y := 0; y < h; y++ {
		row := grid[y*w : (y+1)*w]
		copy(s.f[:w], row)
		edt1D(s.f[:w], s.d[:w], s.v[:w], s.z[:w+1])
		copy(row, s.d[:w])
	}
}

// edt1D computes D_f(q) = min_p ((q - p)^2 + f[p]) in O(n) time using the
// Felzenszwalb-Huttenlocher lower envelope of parabolas.
func edt1D(f, d []float64, v []int, z []float64) {
	n := len(f)
	if n == 0 {
		return
	}

	k := -1
	for q := 0; q < n; q++ {
		fq := f[q]
		if fq >= sdfInf {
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
		qTerm := fq + qf*qf
		for {
			vk := v[k]
			vkf := float64(vk)
			s := (qTerm - (f[vk] + vkf*vkf)) / (2.0 * (qf - vkf))
			if s <= z[k] {
				k--
				continue
			}
			k++
			v[k] = q
			z[k] = s
			z[k+1] = math.Inf(1)
			break
		}
	}

	if k < 0 {
		for q := 0; q < n; q++ {
			d[q] = sdfInf
		}
		return
	}

	idx := 0
	for q := 0; q < n; q++ {
		qf := float64(q)
		for z[idx+1] < qf {
			idx++
		}
		dx := qf - float64(v[idx])
		d[q] = dx*dx + f[v[idx]]
	}
}
