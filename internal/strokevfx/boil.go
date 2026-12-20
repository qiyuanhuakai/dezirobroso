// Package strokevfx provides pure-Go deterministic hand-drawn line boil ("沸腾线"),
// cel-animation On-Twos/Threes frame stepping, arc-length stroke-growth VFX
// ("矢量笔触生长特效"), and lightweight SVG path polyline sampling/serialization.
package strokevfx

import (
	"hash/fnv"
	"math"
)

const (
	defaultBoilAmplitudePx = 1.2
	defaultBoilFrequency   = 0.06
	defaultBoilHoldFrames  = 2
	defaultBoilCycleFrames = 3
	defaultBoilFPS         = 24.0

	// BoilParamName is the standard Inochi2D parameter name for baked line boil.
	BoilParamName = "Boil::Phase"
	// BoilAnimationName is the standard Inochi2D animation clip name for baked line boil.
	BoilAnimationName = "Boil::Loop"
)

// BoilOptions configures deterministic hand-drawn line boil and cel frame stepping.
type BoilOptions struct {
	// AmplitudePx is the maximum displacement magnitude in pixels (default 1.2).
	AmplitudePx float64 `json:"amplitude_px"`
	// Frequency is the spatial frequency along arc-length or 2D space (default 0.06).
	Frequency float64 `json:"frequency"`
	// HoldFrames controls cel stepping: 2 = On Twos, 3 = On Threes (default 2).
	HoldFrames int `json:"hold_frames"`
	// CycleFrames is the number of distinct hand-drawn phases in the boil loop (default 3).
	CycleFrames int `json:"cycle_frames"`
	// Seed provides deterministic variation across independent assets/takes.
	Seed uint64 `json:"seed"`
	// PreserveEndpoints smoothly tapers displacement to 0 at open polyline endpoints
	// so joints and anchors never detach.
	PreserveEndpoints bool `json:"preserve_endpoints"`
	// ClosedLoop enforces periodic C2 continuity along closed contours so start==end
	// with zero seam kink.
	ClosedLoop bool `json:"closed_loop"`
	// FPS is the playback frame rate used by BakeBoilCycle for animation timing (default 24.0).
	FPS float64 `json:"fps,omitempty"`
}

// DefaultBoilOptions returns the standard hand-drawn On-Twos line boil configuration.
func DefaultBoilOptions() BoilOptions {
	return BoilOptions{
		AmplitudePx: defaultBoilAmplitudePx,
		Frequency:   defaultBoilFrequency,
		HoldFrames:  defaultBoilHoldFrames,
		CycleFrames: defaultBoilCycleFrames,
		FPS:         defaultBoilFPS,
	}
}

func normalizeBoilOptions(opts BoilOptions) BoilOptions {
	if opts.AmplitudePx == 0 {
		opts.AmplitudePx = defaultBoilAmplitudePx
	} else if opts.AmplitudePx < 0 {
		opts.AmplitudePx = 0
	}
	if opts.Frequency <= 0 {
		opts.Frequency = defaultBoilFrequency
	}
	if opts.HoldFrames <= 0 {
		opts.HoldFrames = defaultBoilHoldFrames
	}
	if opts.CycleFrames <= 0 {
		opts.CycleFrames = defaultBoilCycleFrames
	}
	if opts.FPS <= 0 {
		opts.FPS = defaultBoilFPS
	}
	return opts
}

// BoilPhase computes the stepped cel phase index in [0, cycleFrames) for frameIdx.
// HoldFrames=2 produces On-Twos stepping (0,0,1,1,2,2,...); HoldFrames=3 produces On-Threes.
func BoilPhase(frameIdx, holdFrames, cycleFrames int) int {
	if holdFrames <= 0 {
		holdFrames = defaultBoilHoldFrames
	}
	if cycleFrames <= 0 {
		cycleFrames = defaultBoilCycleFrames
	}
	step := floorDiv(frameIdx, holdFrames)
	phase := step % cycleFrames
	if phase < 0 {
		phase += cycleFrames
	}
	return phase
}

func floorDiv(a, b int) int {
	q := a / b
	r := a % b
	if r != 0 && (r < 0) != (b < 0) {
		q--
	}
	return q
}

// splitmix64 is a fast, deterministic 64-bit bijective hash mixer.
func splitmix64(x uint64) uint64 {
	x += 0x9e3779b97f4a7c15
	x = (x ^ (x >> 30)) * 0xbf58476d1ce4e5b9
	x = (x ^ (x >> 27)) * 0x94d049bb133111eb
	return x ^ (x >> 31)
}

func hashID(seed uint64, id string) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(id))
	return splitmix64(seed ^ h.Sum64() ^ 0x517cc1b727220a95)
}

// hashToUnitSigned maps a 64-bit hash to [-1, 1] deterministically.
func hashToUnitSigned(h uint64) float64 {
	// Use top 53 bits for exact float64 uniform mantissa in [0, 1).
	u := float64(h>>11) * (1.0 / (1 << 53))
	return u*2.0 - 1.0
}

func quinticFade(t float64) float64 {
	return t * t * t * (t*(t*6.0-15.0) + 10.0)
}

func latticeNoise1D(seed uint64, i int64) float64 {
	return hashToUnitSigned(splitmix64(seed ^ (uint64(i) * 0x9e3779b97f4a7c15)))
}

func valueNoise1D(seed uint64, x float64) float64 {
	fl := math.Floor(x)
	i0 := int64(fl)
	f := x - fl
	u := quinticFade(f)
	v0 := latticeNoise1D(seed, i0)
	v1 := latticeNoise1D(seed, i0+1)
	return v0 + u*(v1-v0)
}

func valueNoise1DPeriodic(seed uint64, x float64, period int64) float64 {
	if period <= 1 {
		return latticeNoise1D(seed, 0)
	}
	fl := math.Floor(x)
	i0 := int64(fl) % period
	if i0 < 0 {
		i0 += period
	}
	i1 := (i0 + 1) % period
	f := x - fl
	u := quinticFade(f)
	v0 := latticeNoise1D(seed, i0)
	v1 := latticeNoise1D(seed, i1)
	return v0 + u*(v1-v0)
}

func latticeNoise2D(seed uint64, ix, iy int64) float64 {
	h := splitmix64(seed ^ (uint64(ix) * 0x9e3779b97f4a7c15))
	h = splitmix64(h ^ (uint64(iy) * 0xbf58476d1ce4e5b9))
	return hashToUnitSigned(h)
}

func valueNoise2D(seed uint64, x, y float64) float64 {
	fx := math.Floor(x)
	fy := math.Floor(y)
	ix := int64(fx)
	iy := int64(fy)
	ux := quinticFade(x - fx)
	uy := quinticFade(y - fy)

	n00 := latticeNoise2D(seed, ix, iy)
	n10 := latticeNoise2D(seed, ix+1, iy)
	n01 := latticeNoise2D(seed, ix, iy+1)
	n11 := latticeNoise2D(seed, ix+1, iy+1)

	nx0 := n00 + ux*(n10-n00)
	nx1 := n01 + ux*(n11-n01)
	return nx0 + uy*(nx1-nx0)
}

func phaseChannelSeed(seed uint64, phase int, channel uint64) uint64 {
	h := splitmix64(seed ^ (uint64(int64(phase)) * 0x2545f4914f6cdd1d))
	return splitmix64(h ^ (channel * 0x94d049bb133111eb))
}

// BoilOffset evaluates a deterministic, C2-smooth, multi-octave 1D hand-drawn
// perturbation pair in [-1, 1] x [-1, 1] at arc-length s for the given seed,
// stepped phase, and spatial frequency.
func BoilOffset(seed uint64, phase int, s float64, freq float64) [2]float64 {
	if freq <= 0 {
		freq = defaultBoilFrequency
	}
	x := s * freq

	s0 := phaseChannelSeed(seed, phase, 1)
	s1 := phaseChannelSeed(seed, phase, 2)

	// 3-octave coherent value noise (weights sum to 1.0 -> strictly within [-1, 1]).
	c0 := 0.65*valueNoise1D(s0, x) +
		0.25*valueNoise1D(s0^0x123456789abcdef0, x*2.03+17.3) +
		0.10*valueNoise1D(s0^0x0fedcba987654321, x*3.97+41.7)

	c1 := 0.65*valueNoise1D(s1, x+5.13) +
		0.25*valueNoise1D(s1^0x123456789abcdef0, x*2.03+29.1) +
		0.10*valueNoise1D(s1^0x0fedcba987654321, x*3.97+63.4)

	return [2]float64{clampFloat(c0, -1, 1), clampFloat(c1, -1, 1)}
}

// boilOffsetPeriodic evaluates periodic 1D coherent noise on [0, totalLen] so
// closed contours wrap seamlessly across s=0 and s=totalLen with C2 continuity.
func boilOffsetPeriodic(seed uint64, phase int, s, totalLen, freq float64) [2]float64 {
	if totalLen <= 1e-12 {
		return BoilOffset(seed, phase, 0, freq)
	}
	if freq <= 0 {
		freq = defaultBoilFrequency
	}
	period := int64(math.Round(totalLen * freq))
	if period < 3 {
		period = 3
	}
	u := (s / totalLen) * float64(period)

	s0 := phaseChannelSeed(seed, phase, 3)
	s1 := phaseChannelSeed(seed, phase, 4)

	c0 := 0.65*valueNoise1DPeriodic(s0, u, period) +
		0.25*valueNoise1DPeriodic(s0^0x123456789abcdef0, u*2.0, period*2) +
		0.10*valueNoise1DPeriodic(s0^0x0fedcba987654321, u*4.0, period*4)

	c1 := 0.65*valueNoise1DPeriodic(s1, u, period) +
		0.25*valueNoise1DPeriodic(s1^0x123456789abcdef0, u*2.0, period*2) +
		0.10*valueNoise1DPeriodic(s1^0x0fedcba987654321, u*4.0, period*4)

	return [2]float64{clampFloat(c0, -1, 1), clampFloat(c1, -1, 1)}
}

// BoilOffset2D evaluates a deterministic, smooth 2D coherent displacement vector
// mapped isotropically onto the unit disk (hypot(dx, dy) <= 1).
func BoilOffset2D(seed uint64, phase int, x, y float64, freq float64) [2]float64 {
	if freq <= 0 {
		freq = defaultBoilFrequency
	}
	sx := x * freq
	sy := y * freq

	s0 := phaseChannelSeed(seed, phase, 5)
	s1 := phaseChannelSeed(seed, phase, 6)

	u := 0.70*valueNoise2D(s0, sx, sy) +
		0.30*valueNoise2D(s0^0x3c6ef372fe94f82b, sx*2.07+11.7, sy*2.07-7.3)
	v := 0.70*valueNoise2D(s1, sx+19.1, sy-13.7) +
		0.30*valueNoise2D(s1^0x3c6ef372fe94f82b, sx*2.07-5.9, sy*2.07+23.4)

	u = clampFloat(u, -1, 1)
	v = clampFloat(v, -1, 1)

	// Elliptical grid mapping maps [-1,1]^2 smoothly onto the unit disk.
	dx := u * math.Sqrt(math.Max(0, 1.0-0.5*v*v))
	dy := v * math.Sqrt(math.Max(0, 1.0-0.5*u*u))
	return [2]float64{dx, dy}
}

// ApplyLineBoilToPolyline perturbs polyline vertices along local normals and tangents
// deterministically, respecting HoldFrames cel stepping, CycleFrames looping,
// PreserveEndpoints tapering, and ClosedLoop periodic continuity.
func ApplyLineBoilToPolyline(pts [][2]float64, pathID string, frameIdx int, opts BoilOptions) [][2]float64 {
	n := len(pts)
	if n == 0 {
		return nil
	}
	opts = normalizeBoilOptions(opts)
	effSeed := hashID(opts.Seed, pathID)
	phase := BoilPhase(frameIdx, opts.HoldFrames, opts.CycleFrames)

	out := make([][2]float64, n)
	if opts.AmplitudePx == 0 {
		copy(out, pts)
		return out
	}
	if n == 1 {
		if opts.PreserveEndpoints && !opts.ClosedLoop {
			out[0] = pts[0]
			return out
		}
		nv := BoilOffset(effSeed, phase, 0, opts.Frequency)
		dx := nv[0] * math.Sqrt(math.Max(0, 1.0-0.5*nv[1]*nv[1])) * opts.AmplitudePx
		dy := nv[1] * math.Sqrt(math.Max(0, 1.0-0.5*nv[0]*nv[0])) * opts.AmplitudePx
		out[0] = [2]float64{pts[0][0] + dx, pts[0][1] + dy}
		return out
	}

	// Cumulative arc-length along the polyline.
	cumLen := make([]float64, n)
	for i := 1; i < n; i++ {
		cumLen[i] = cumLen[i-1] + dist2D(pts[i-1], pts[i])
	}
	totalLen := cumLen[n-1]

	// Determine whether a closed loop explicitly repeats pts[0] at pts[n-1].
	coincide := opts.ClosedLoop && dist2D(pts[0], pts[n-1]) <= 1e-9
	perimeter := totalLen
	if opts.ClosedLoop && !coincide {
		perimeter += dist2D(pts[n-1], pts[0])
	}

	const (
		normalWeight   = 0.92 // sqrt(0.92^2 + 0.35^2) = 0.984 <= 1.0
		tangentWeight  = 0.35
		endpointTaper  = 0.15
	)

	for i := 0; i < n; i++ {
		if coincide && i == n-1 {
			out[i] = out[0]
			continue
		}

		// Open-polyline endpoint preservation: exact 0 displacement at ends,
		// smooth quintic ramp across the first/last 15% of arc-length.
		weight := 1.0
		if !opts.ClosedLoop && opts.PreserveEndpoints {
			if i == 0 || i == n-1 {
				out[i] = pts[i]
				continue
			}
			if totalLen > 1e-12 {
				t := cumLen[i] / totalLen
				rStart := 1.0
				if t < endpointTaper {
					rStart = quinticFade(t / endpointTaper)
				}
				rEnd := 1.0
				if 1.0-t < endpointTaper {
					rEnd = quinticFade((1.0 - t) / endpointTaper)
				}
				weight = rStart * rEnd
			}
		}

		tan := polylineTangentAt(pts, i, opts.ClosedLoop, coincide)
		norm := [2]float64{-tan[1], tan[0]}

		var nv [2]float64
		if opts.ClosedLoop && perimeter > 1e-12 {
			nv = boilOffsetPeriodic(effSeed, phase, cumLen[i], perimeter, opts.Frequency)
		} else {
			nv = BoilOffset(effSeed, phase, cumLen[i], opts.Frequency)
		}

		dn := nv[0] * opts.AmplitudePx * normalWeight * weight
		dt := nv[1] * opts.AmplitudePx * tangentWeight * weight

		out[i] = [2]float64{
			pts[i][0] + norm[0]*dn + tan[0]*dt,
			pts[i][1] + norm[1]*dn + tan[1]*dt,
		}
	}
	return out
}

func polylineTangentAt(pts [][2]float64, i int, closed, coincide bool) [2]float64 {
	n := len(pts)
	ringLen := n
	if closed && coincide {
		ringLen = n - 1
	}

	var prevDir, nextDir [2]float64
	var hasPrev, hasNext bool

	if closed && ringLen >= 2 {
		idx := i % ringLen
		prevIdx := (idx - 1 + ringLen) % ringLen
		nextIdx := (idx + 1) % ringLen
		if d, ok := unitDir(pts[prevIdx], pts[idx]); ok {
			prevDir, hasPrev = d, true
		}
		if d, ok := unitDir(pts[idx], pts[nextIdx]); ok {
			nextDir, hasNext = d, true
		}
	} else {
		if i > 0 {
			if d, ok := unitDir(pts[i-1], pts[i]); ok {
				prevDir, hasPrev = d, true
			}
		}
		if i < n-1 {
			if d, ok := unitDir(pts[i], pts[i+1]); ok {
				nextDir, hasNext = d, true
			}
		}
	}

	if hasPrev && hasNext {
		sx := prevDir[0] + nextDir[0]
		sy := prevDir[1] + nextDir[1]
		l := math.Hypot(sx, sy)
		if l > 1e-9 {
			return [2]float64{sx / l, sy / l}
		}
		return nextDir
	}
	if hasNext {
		return nextDir
	}
	if hasPrev {
		return prevDir
	}
	return [2]float64{1, 0}
}

// ApplyLineBoilToMesh generates coherent per-vertex additive displacement deltas
// [dx, dy] (bounded within opts.AmplitudePx) using a smooth, boundary-weighted 2D
// field ready to bake into an Inochi2D Boil::Phase DeformationParameterBinding.
func ApplyLineBoilToMesh(restVerts [][2]float64, partID string, frameIdx int, opts BoilOptions) [][2]float64 {
	n := len(restVerts)
	if n == 0 {
		return nil
	}
	opts = normalizeBoilOptions(opts)
	deltas := make([][2]float64, n)
	if opts.AmplitudePx == 0 {
		return deltas
	}

	effSeed := hashID(opts.Seed, partID)
	phase := BoilPhase(frameIdx, opts.HoldFrames, opts.CycleFrames)

	// Compute mesh centroid and max radius for gentle boundary weighting
	// (interior texture swims less than silhouette contours).
	var cx, cy float64
	for _, v := range restVerts {
		cx += v[0]
		cy += v[1]
	}
	cx /= float64(n)
	cy /= float64(n)

	var maxR float64
	for _, v := range restVerts {
		r := math.Hypot(v[0]-cx, v[1]-cy)
		if r > maxR {
			maxR = r
		}
	}

	for i, v := range restVerts {
		weight := 1.0
		if maxR > 1e-9 {
			rNorm := clampFloat(math.Hypot(v[0]-cx, v[1]-cy)/maxR, 0, 1)
			weight = 0.35 + 0.65*quinticFade(rNorm)
		}
		off := BoilOffset2D(effSeed, phase, v[0], v[1], opts.Frequency)
		scale := opts.AmplitudePx * weight
		deltas[i] = [2]float64{off[0] * scale, off[1] * scale}
	}
	return deltas
}

// BoilKeyframe represents one stepped animation keyframe targeting the Boil::Phase
// parameter in an Inochi2D .inp "animations" clip.
type BoilKeyframe struct {
	Frame   int     `json:"frame"`
	Value   float32 `json:"value"`
	Tension float32 `json:"tension,omitempty"`
}

// BoilCycle contains CycleFrames stepped mesh deformation delta sets plus
// recommended stepped Inochi2D .inp parameter and animation metadata.
type BoilCycle struct {
	PartID        string         `json:"part_id"`
	ParamName     string         `json:"param_name"`
	AnimationName string         `json:"animation_name"`
	CycleFrames   int            `json:"cycle_frames"`
	HoldFrames    int            `json:"hold_frames"`
	FPS           float64        `json:"fps"`
	Timestep      float32        `json:"timestep"`
	TotalFrames   int            `json:"total_frames"`
	Interpolation string         `json:"interpolation"`
	MergeMode     string         `json:"merge_mode"`
	AxisPoints    []float32      `json:"axis_points"`
	Phases        [][][2]float64 `json:"phases"`
	Keyframes     []BoilKeyframe `json:"keyframes"`
}

// BakeBoilCycle bakes CycleFrames stepped mesh deformation delta sets and
// recommended stepped animation keyframes (Interpolation: "Stepped") for
// zero-effort Inochi2D .inp hand-drawn line boiling.
func BakeBoilCycle(restVerts [][2]float64, partID string, opts BoilOptions) *BoilCycle {
	opts = normalizeBoilOptions(opts)

	axisPoints := make([]float32, opts.CycleFrames)
	if opts.CycleFrames == 1 {
		axisPoints[0] = 0
	} else {
		denom := float64(opts.CycleFrames - 1)
		for p := 0; p < opts.CycleFrames; p++ {
			axisPoints[p] = float32(float64(p) / denom)
		}
	}

	phases := make([][][2]float64, opts.CycleFrames)
	keyframes := make([]BoilKeyframe, opts.CycleFrames)
	for p := 0; p < opts.CycleFrames; p++ {
		frameIdx := p * opts.HoldFrames
		phases[p] = ApplyLineBoilToMesh(restVerts, partID, frameIdx, opts)
		keyframes[p] = BoilKeyframe{
			Frame: frameIdx,
			Value: axisPoints[p],
		}
	}

	return &BoilCycle{
		PartID:        partID,
		ParamName:     BoilParamName,
		AnimationName: BoilAnimationName,
		CycleFrames:   opts.CycleFrames,
		HoldFrames:    opts.HoldFrames,
		FPS:           opts.FPS,
		Timestep:      float32(1.0 / opts.FPS),
		TotalFrames:   opts.CycleFrames * opts.HoldFrames,
		Interpolation: "Stepped",
		MergeMode:     "Forced",
		AxisPoints:    axisPoints,
		Phases:        phases,
		Keyframes:     keyframes,
	}
}

func dist2D(a, b [2]float64) float64 {
	return math.Hypot(b[0]-a[0], b[1]-a[1])
}

func unitDir(a, b [2]float64) ([2]float64, bool) {
	dx := b[0] - a[0]
	dy := b[1] - a[1]
	l := math.Hypot(dx, dy)
	if l <= 1e-12 {
		return [2]float64{}, false
	}
	return [2]float64{dx / l, dy / l}, true
}

func clampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
