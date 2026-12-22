package cornersynth

import (
	"errors"
	"fmt"
	"math"
	"strings"
)

const (
	defaultCornerDamping = 0.88
	maxCornerDamping     = 1.5
	preserveEpsilon      = 1e-4
	minAreaRatio         = 0.05
	foldBisectSteps      = 28
)

// Options configures 4-corner auto-synthesis behavior.
type Options struct {
	// CornerDamping controls how strongly non-rigid residuals (and additive channel
	// deltas) are combined at diagonal corners. Default is 0.88; valid range (0, 1.5].
	CornerDamping float64
	// PreventFolds enables triangle signed-area inversion checking and global
	// bisection attenuation for synthesized deform corners. Default is true.
	PreventFolds bool
	// PreserveExisting skips corners that already carry a non-zero offset/delta
	// exceeding 1e-4. Default is false.
	PreserveExisting bool
}

// SynthReport summarizes a batch corner-synthesis run.
type SynthReport struct {
	ParamsProcessed    int
	CornersSynthesized int
	FoldsPrevented     int
	MaxCornerDispPx    float64
}

// DefaultOptions returns the recommended default synthesis options.
func DefaultOptions() Options {
	return Options{
		CornerDamping:    defaultCornerDamping,
		PreventFolds:     true,
		PreserveExisting: false,
	}
}

func normalizeDamping(d float64) float64 {
	if math.IsNaN(d) || math.IsInf(d, 0) || d <= 0 {
		return defaultCornerDamping
	}
	if d > maxCornerDamping {
		return maxCornerDamping
	}
	return d
}

func nearestZeroIndex(keys []float32) int {
	bestIdx := 0
	bestDist := math.Abs(float64(keys[0]))
	for i := 1; i < len(keys); i++ {
		d := math.Abs(float64(keys[i]))
		if d < bestDist {
			bestDist = d
			bestIdx = i
		}
	}
	return bestIdx
}

func maxOffsetNorm(verts [][2]float32) float64 {
	maxN := 0.0
	for _, v := range verts {
		n := math.Hypot(float64(v[0]), float64(v[1]))
		if n > maxN {
			maxN = n
		}
	}
	return maxN
}

func signedTriArea(a, b, c [2]float64) float64 {
	return 0.5 * ((b[0]-a[0])*(c[1]-a[1]) - (b[1]-a[1])*(c[0]-a[0]))
}

type similarity2D struct {
	theta    float64
	scale    float64
	trans    [2]float64
	residual [][2]float64
}

func estimateProcrustes2D(rest [][2]float64, disp [][2]float64, pBar [2]float64) similarity2D {
	n := len(rest)
	var qBar [2]float64
	for i := 0; i < n; i++ {
		qBar[0] += rest[i][0] + disp[i][0]
		qBar[1] += rest[i][1] + disp[i][1]
	}
	invN := 1.0 / float64(n)
	qBar[0] *= invN
	qBar[1] *= invN

	var denom, dot, cross float64
	for i := 0; i < n; i++ {
		ux := rest[i][0] - pBar[0]
		uy := rest[i][1] - pBar[1]
		vx := (rest[i][0] + disp[i][0]) - qBar[0]
		vy := (rest[i][1] + disp[i][1]) - qBar[1]
		denom += ux*ux + uy*uy
		dot += ux*vx + uy*vy
		cross += ux*vy - uy*vx
	}

	trans := [2]float64{qBar[0] - pBar[0], qBar[1] - pBar[1]}
	theta := 0.0
	scale := 1.0
	mag := math.Hypot(dot, cross)
	if denom > 1e-12 && mag > 1e-12 {
		theta = math.Atan2(cross, dot)
		scale = mag / denom
		if scale < 0.1 {
			scale = 0.1
		} else if scale > 3.0 {
			scale = 3.0
		}
	}

	cosT := math.Cos(theta)
	sinT := math.Sin(theta)
	res := make([][2]float64, n)
	for i := 0; i < n; i++ {
		ux := rest[i][0] - pBar[0]
		uy := rest[i][1] - pBar[1]
		rx := scale*(cosT*ux-sinT*uy) + qBar[0]
		ry := scale*(sinT*ux+cosT*uy) + qBar[1]
		dRigidX := rx - rest[i][0]
		dRigidY := ry - rest[i][1]
		res[i][0] = disp[i][0] - dRigidX
		res[i][1] = disp[i][1] - dRigidY
	}

	return similarity2D{
		theta:    theta,
		scale:    scale,
		trans:    trans,
		residual: res,
	}
}

func hasTriangleFold(rest [][2]float64, center [][2]float64, delta [][2]float64, tris [][3]int, restAreas []float64, scale float64) bool {
	for t, tri := range tris {
		ra := restAreas[t]
		if math.Abs(ra) < 1e-12 {
			continue
		}
		i0, i1, i2 := tri[0], tri[1], tri[2]
		a := [2]float64{
			rest[i0][0] + center[i0][0] + scale*delta[i0][0],
			rest[i0][1] + center[i0][1] + scale*delta[i0][1],
		}
		b := [2]float64{
			rest[i1][0] + center[i1][0] + scale*delta[i1][0],
			rest[i1][1] + center[i1][1] + scale*delta[i1][1],
		}
		c := [2]float64{
			rest[i2][0] + center[i2][0] + scale*delta[i2][0],
			rest[i2][1] + center[i2][1] + scale*delta[i2][1],
		}
		if signedTriArea(a, b, c)/ra <= minAreaRatio {
			return true
		}
	}
	return false
}

// SynthesizeDeformCorners populates off-axis diagonal corners of a 2D deform
// parameter grid (flattened in X-major order: index = xi*len(keysY) + yi).
// It returns a new offsets slice, the number of corners synthesized, and the
// number of corners attenuated to prevent triangle flips.
func SynthesizeDeformCorners(
	restVerts [][2]float64,
	tris [][3]int,
	keysX, keysY []float32,
	offsets [][][2]float32,
	opts Options,
) ([][][2]float32, int, int, error) {
	nx, ny := len(keysX), len(keysY)
	if nx < 3 {
		return nil, 0, 0, errors.New("cornersynth: len(keysX) must be >= 3")
	}
	if ny < 3 {
		return nil, 0, 0, errors.New("cornersynth: len(keysY) must be >= 3")
	}
	if len(offsets) != nx*ny {
		return nil, 0, 0, fmt.Errorf("cornersynth: len(offsets)=%d does not match %dx%d=%d", len(offsets), nx, ny, nx*ny)
	}
	nVerts := len(restVerts)
	if nVerts == 0 {
		return nil, 0, 0, errors.New("cornersynth: restVerts must be non-empty")
	}
	for i, cell := range offsets {
		if len(cell) != nVerts {
			return nil, 0, 0, fmt.Errorf("cornersynth: offsets[%d] has %d vertices, want %d", i, len(cell), nVerts)
		}
	}
	for t, tri := range tris {
		for _, vi := range tri {
			if vi < 0 || vi >= nVerts {
				return nil, 0, 0, fmt.Errorf("cornersynth: tris[%d] vertex index %d out of range [0,%d)", t, vi, nVerts)
			}
		}
	}

	out := make([][][2]float32, len(offsets))
	for i, cell := range offsets {
		cp := make([][2]float32, nVerts)
		copy(cp, cell)
		out[i] = cp
	}

	damping := normalizeDamping(opts.CornerDamping)
	cx := nearestZeroIndex(keysX)
	cy := nearestZeroIndex(keysY)

	var pBar [2]float64
	for _, v := range restVerts {
		pBar[0] += v[0]
		pBar[1] += v[1]
	}
	pBar[0] /= float64(nVerts)
	pBar[1] /= float64(nVerts)

	var restAreas []float64
	if opts.PreventFolds && len(tris) > 0 {
		restAreas = make([]float64, len(tris))
		for t, tri := range tris {
			restAreas[t] = signedTriArea(restVerts[tri[0]], restVerts[tri[1]], restVerts[tri[2]])
		}
	}

	centerIdx := cx*ny + cy
	centerCell := out[centerIdx]
	center := make([][2]float64, nVerts)
	for v := 0; v < nVerts; v++ {
		center[v] = [2]float64{float64(centerCell[v][0]), float64(centerCell[v][1])}
	}

	dx := make([][2]float64, nVerts)
	dy := make([][2]float64, nVerts)
	cornerDelta := make([][2]float64, nVerts)

	synthesized := 0
	foldsPrevented := 0

	for xi := 0; xi < nx; xi++ {
		if xi == cx {
			continue
		}
		xCell := out[xi*ny+cy]
		for v := 0; v < nVerts; v++ {
			dx[v] = [2]float64{float64(xCell[v][0]) - center[v][0], float64(xCell[v][1]) - center[v][1]}
		}
		simX := estimateProcrustes2D(restVerts, dx, pBar)

		for yi := 0; yi < ny; yi++ {
			if yi == cy {
				continue
			}
			ci := xi*ny + yi
			if opts.PreserveExisting && maxOffsetNorm(out[ci]) > preserveEpsilon {
				continue
			}

			yCell := out[cx*ny+yi]
			for v := 0; v < nVerts; v++ {
				dy[v] = [2]float64{float64(yCell[v][0]) - center[v][0], float64(yCell[v][1]) - center[v][1]}
			}
			simY := estimateProcrustes2D(restVerts, dy, pBar)

			thetaC := simX.theta + simY.theta
			scaleC := math.Exp(damping * (math.Log(simX.scale) + math.Log(simY.scale)))
			transC := [2]float64{simX.trans[0] + simY.trans[0], simX.trans[1] + simY.trans[1]}

			cosC := math.Cos(thetaC)
			sinC := math.Sin(thetaC)
			for v := 0; v < nVerts; v++ {
				ux := restVerts[v][0] - pBar[0]
				uy := restVerts[v][1] - pBar[1]
				rigidX := scaleC*(cosC*ux-sinC*uy) + pBar[0] + transC[0] - restVerts[v][0]
				rigidY := scaleC*(sinC*ux+cosC*uy) + pBar[1] + transC[1] - restVerts[v][1]
				cornerDelta[v] = [2]float64{
					rigidX + damping*(simX.residual[v][0]+simY.residual[v][0]),
					rigidY + damping*(simX.residual[v][1]+simY.residual[v][1]),
				}
			}

			attenuation := 1.0
			if opts.PreventFolds && len(tris) > 0 && hasTriangleFold(restVerts, center, cornerDelta, tris, restAreas, 1.0) {
				lo, hi := 0.0, 1.0
				for iter := 0; iter < foldBisectSteps; iter++ {
					mid := 0.5 * (lo + hi)
					if hasTriangleFold(restVerts, center, cornerDelta, tris, restAreas, mid) {
						hi = mid
					} else {
						lo = mid
					}
				}
				attenuation = lo
				foldsPrevented++
			}

			dst := out[ci]
			for v := 0; v < nVerts; v++ {
				dst[v] = [2]float32{
					float32(center[v][0] + attenuation*cornerDelta[v][0]),
					float32(center[v][1] + attenuation*cornerDelta[v][1]),
				}
			}
			synthesized++
		}
	}

	return out, synthesized, foldsPrevented, nil
}

func isMultiplicativeProperty(property string) bool {
	switch strings.ToLower(strings.TrimSpace(property)) {
	case "opacity", "scale_x", "scale_y":
		return true
	default:
		return false
	}
}

// SynthesizeChannelCorners populates off-axis diagonal corners of a 2D scalar
// parameter channel grid (flattened in X-major order: index = xi*len(keysY) + yi).
func SynthesizeChannelCorners(
	property string,
	keysX, keysY []float32,
	values []float32,
	opts Options,
) ([]float32, int, error) {
	nx, ny := len(keysX), len(keysY)
	if nx < 3 {
		return nil, 0, errors.New("cornersynth: len(keysX) must be >= 3")
	}
	if ny < 3 {
		return nil, 0, errors.New("cornersynth: len(keysY) must be >= 3")
	}
	if len(values) != nx*ny {
		return nil, 0, fmt.Errorf("cornersynth: len(values)=%d does not match %dx%d=%d", len(values), nx, ny, nx*ny)
	}

	out := make([]float32, len(values))
	copy(out, values)

	damping := normalizeDamping(opts.CornerDamping)
	cx := nearestZeroIndex(keysX)
	cy := nearestZeroIndex(keysY)
	c := float64(out[cx*ny+cy])

	prop := strings.ToLower(strings.TrimSpace(property))
	mult := isMultiplicativeProperty(prop)
	synthesized := 0

	for xi := 0; xi < nx; xi++ {
		if xi == cx {
			continue
		}
		vx := float64(out[xi*ny+cy])
		for yi := 0; yi < ny; yi++ {
			if yi == cy {
				continue
			}
			ci := xi*ny + yi
			if opts.PreserveExisting && math.Abs(float64(out[ci])-c) > preserveEpsilon {
				continue
			}
			vy := float64(out[cx*ny+yi])

			var val float64
			if mult && math.Abs(c) >= 1e-9 {
				rx := vx / c
				ry := vy / c
				if rx > 0 && ry > 0 {
					val = c * math.Exp(damping*(math.Log(rx)+math.Log(ry)))
				} else {
					val = c * rx * ry
				}
			} else {
				val = c + (vx-c+vy-c)*damping
			}

			if prop == "opacity" {
				if val < 0 {
					val = 0
				} else if val > 1 {
					val = 1
				}
			}

			out[ci] = float32(val)
			synthesized++
		}
	}

	return out, synthesized, nil
}
