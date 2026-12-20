package rigtransfer

import "math"

// tpsKernel evaluates the 2D Thin-Plate Spline radial basis kernel U(r) = r^2 * ln(r).
func tpsKernel(rSq float64) float64 {
	if rSq <= 1e-30 {
		return 0
	}
	return 0.5 * rSq * math.Log(rSq)
}

// tpsBasis holds a pre-factored 2D TPS interpolation system for a fixed set of
// control points so multiple vector/scalar fields (e.g., parameter keyforms)
// can be fitted in O(m^2) time.
type tpsBasis struct {
	ctrl    [][2]float64 // normalized control points
	mean    [2]float64
	scale   float64
	n       int
	dim     int
	lu      []float64 // (n+3)x(n+3) row-major LU factorization
	piv     []int
	validLU bool
}

// tpsWarp2D represents a smooth 2D Thin-Plate Spline mapping R^2 -> R^2.
type tpsWarp2D struct {
	basis *tpsBasis
	wx    []float64 // length n
	wy    []float64 // length n
	ax    [3]float64
	ay    [3]float64

	// Fallback affine transform when control points are degenerate (<3 or collinear).
	useAffine bool
	affA      [3]float64 // x' = affA[0] + affA[1]*x + affA[2]*y
	affB      [3]float64 // y' = affB[0] + affB[1]*x + affB[2]*y
}

func newTPSBasis(pts [][2]float64, reg float64) *tpsBasis {
	n := len(pts)
	b := &tpsBasis{n: n, dim: n + 3}
	if n == 0 {
		return b
	}
	var mx, my float64
	for _, p := range pts {
		mx += p[0]
		my += p[1]
	}
	mx /= float64(n)
	my /= float64(n)
	b.mean = [2]float64{mx, my}

	var rmsSq float64
	for _, p := range pts {
		dx := p[0] - mx
		dy := p[1] - my
		rmsSq += dx*dx + dy*dy
	}
	scale := math.Sqrt(rmsSq / float64(n))
	if scale < 1e-12 {
		scale = 1
	}
	b.scale = scale

	invScale := 1.0 / scale
	b.ctrl = make([][2]float64, n)
	for i, p := range pts {
		b.ctrl[i] = [2]float64{(p[0] - mx) * invScale, (p[1] - my) * invScale}
	}

	if n < 3 {
		return b
	}

	dim := n + 3
	mat := make([]float64, dim*dim)
	for i := 0; i < n; i++ {
		mat[i*dim+i] = reg
		for j := i + 1; j < n; j++ {
			dx := b.ctrl[i][0] - b.ctrl[j][0]
			dy := b.ctrl[i][1] - b.ctrl[j][1]
			v := tpsKernel(dx*dx + dy*dy)
			mat[i*dim+j] = v
			mat[j*dim+i] = v
		}
		mat[i*dim+n] = 1
		mat[i*dim+n+1] = b.ctrl[i][0]
		mat[i*dim+n+2] = b.ctrl[i][1]

		mat[n*dim+i] = 1
		mat[(n+1)*dim+i] = b.ctrl[i][0]
		mat[(n+2)*dim+i] = b.ctrl[i][1]
	}

	lu, piv, ok := luFactorize(mat, dim)
	if ok {
		b.lu = lu
		b.piv = piv
		b.validLU = true
	}
	return b
}

func (b *tpsBasis) fit2D(targets [][2]float64) *tpsWarp2D {
	w := &tpsWarp2D{basis: b}
	n := b.n
	if n == 0 || len(targets) < n {
		w.useAffine = true
		w.affA = [3]float64{0, 1, 0}
		w.affB = [3]float64{0, 0, 1}
		return w
	}

	if b.validLU {
		dim := b.dim
		rhsX := make([]float64, dim)
		rhsY := make([]float64, dim)
		for i := 0; i < n; i++ {
			rhsX[i] = targets[i][0]
			rhsY[i] = targets[i][1]
		}
		solX := luSolve(b.lu, b.piv, rhsX, dim)
		solY := luSolve(b.lu, b.piv, rhsY, dim)
		if finiteSlice(solX) && finiteSlice(solY) {
			w.wx = solX[:n]
			w.wy = solY[:n]
			w.ax = [3]float64{solX[n], solX[n+1], solX[n+2]}
			w.ay = [3]float64{solY[n], solY[n+1], solY[n+2]}
			return w
		}
	}

	// Fallback: best-fit similarity / translation transform in original space.
	w.useAffine = true
	w.affA, w.affB = fitSimilarityFallback(b, targets[:n])
	return w
}

func fitTPS2D(src, dst [][2]float64, reg float64) *tpsWarp2D {
	// Deduplicate near-identical source points so K is always well-conditioned.
	n := len(src)
	if len(dst) < n {
		n = len(dst)
	}
	scale := polygonScale(src[:n])
	dedupEps := 1e-7 * math.Max(1.0, scale)

	cleanSrc := make([][2]float64, 0, n)
	cleanDst := make([][2]float64, 0, n)
	for i := 0; i < n; i++ {
		dup := false
		for j := range cleanSrc {
			if dist2(src[i], cleanSrc[j]) <= dedupEps {
				dup = true
				break
			}
		}
		if !dup {
			cleanSrc = append(cleanSrc, src[i])
			cleanDst = append(cleanDst, dst[i])
		}
	}
	basis := newTPSBasis(cleanSrc, reg)
	return basis.fit2D(cleanDst)
}

func (w *tpsWarp2D) eval(pt [2]float64) [2]float64 {
	if w == nil {
		return pt
	}
	if w.useAffine {
		return [2]float64{
			w.affA[0] + w.affA[1]*pt[0] + w.affA[2]*pt[1],
			w.affB[0] + w.affB[1]*pt[0] + w.affB[2]*pt[1],
		}
	}
	b := w.basis
	nx := (pt[0] - b.mean[0]) / b.scale
	ny := (pt[1] - b.mean[1]) / b.scale

	ox := w.ax[0] + w.ax[1]*nx + w.ax[2]*ny
	oy := w.ay[0] + w.ay[1]*nx + w.ay[2]*ny
	for i := 0; i < b.n; i++ {
		dx := nx - b.ctrl[i][0]
		dy := ny - b.ctrl[i][1]
		k := tpsKernel(dx*dx + dy*dy)
		ox += w.wx[i] * k
		oy += w.wy[i] * k
	}
	return [2]float64{ox, oy}
}

func fitSimilarityFallback(b *tpsBasis, targets [][2]float64) (affA, affB [3]float64) {
	n := b.n
	if n == 0 {
		return [3]float64{0, 1, 0}, [3]float64{0, 0, 1}
	}
	if n == 1 {
		tx := targets[0][0] - b.mean[0]
		ty := targets[0][1] - b.mean[1]
		return [3]float64{tx, 1, 0}, [3]float64{ty, 0, 1}
	}
	// Compute optimal 2D similarity (scale + rotation + translation) from
	// normalized ctrl points back to original space.
	var tmx, tmy float64
	for i := 0; i < n; i++ {
		tmx += targets[i][0]
		tmy += targets[i][1]
	}
	tmx /= float64(n)
	tmy /= float64(n)

	var denom, numCos, numSin float64
	for i := 0; i < n; i++ {
		sx := b.ctrl[i][0] * b.scale
		sy := b.ctrl[i][1] * b.scale
		tx := targets[i][0] - tmx
		ty := targets[i][1] - tmy
		denom += sx*sx + sy*sy
		numCos += sx*tx + sy*ty
		numSin += sx*ty - sy*tx
	}
	if denom <= 1e-18 {
		return [3]float64{tmx - b.mean[0], 1, 0}, [3]float64{tmy - b.mean[1], 0, 1}
	}
	c := numCos / denom
	s := numSin / denom
	// x' = tmx + c*(x - meanX) - s*(y - meanY)
	// y' = tmy + s*(x - meanX) + c*(y - meanY)
	affA = [3]float64{tmx - c*b.mean[0] + s*b.mean[1], c, -s}
	affB = [3]float64{tmy - s*b.mean[0] - c*b.mean[1], s, c}
	return affA, affB
}

func luFactorize(mat []float64, n int) ([]float64, []int, bool) {
	lu := make([]float64, len(mat))
	copy(lu, mat)
	piv := make([]int, n)
	for i := 0; i < n; i++ {
		piv[i] = i
	}

	for k := 0; k < n; k++ {
		// Partial pivoting: find row p >= k with max |lu[p, k]|.
		p := k
		maxVal := math.Abs(lu[k*n+k])
		for i := k + 1; i < n; i++ {
			v := math.Abs(lu[i*n+k])
			if v > maxVal {
				maxVal = v
				p = i
			}
		}
		if maxVal < 1e-12 || math.IsNaN(maxVal) || math.IsInf(maxVal, 0) {
			return nil, nil, false
		}
		if p != k {
			piv[k], piv[p] = piv[p], piv[k]
			for j := 0; j < n; j++ {
				lu[k*n+j], lu[p*n+j] = lu[p*n+j], lu[k*n+j]
			}
		}

		diag := lu[k*n+k]
		invDiag := 1.0 / diag
		for i := k + 1; i < n; i++ {
			factor := lu[i*n+k] * invDiag
			lu[i*n+k] = factor
			for j := k + 1; j < n; j++ {
				lu[i*n+j] -= factor * lu[k*n+j]
			}
		}
	}
	return lu, piv, true
}

func luSolve(lu []float64, piv []int, rhs []float64, n int) []float64 {
	x := make([]float64, n)
	for i := 0; i < n; i++ {
		x[i] = rhs[piv[i]]
	}
	// Forward substitution: L * y = P * rhs
	for i := 1; i < n; i++ {
		sum := x[i]
		row := i * n
		for j := 0; j < i; j++ {
			sum -= lu[row+j] * x[j]
		}
		x[i] = sum
	}
	// Back substitution: U * x = y
	for i := n - 1; i >= 0; i-- {
		sum := x[i]
		row := i * n
		for j := i + 1; j < n; j++ {
			sum -= lu[row+j] * x[j]
		}
		x[i] = sum / lu[row+i]
	}
	return x
}

func finiteSlice(xs []float64) bool {
	for _, v := range xs {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return true
}
