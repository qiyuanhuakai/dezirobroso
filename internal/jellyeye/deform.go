package jellyeye

import "math"

func finite32(v float64) float32 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return float32(v)
}

func resolveEyeBounds(bounds [4]float64) (minX, minY, maxX, maxY float64) {
	if bounds[2] > bounds[0] && bounds[3] > bounds[1] {
		return bounds[0], bounds[1], bounds[2], bounds[3]
	}
	// Fallback for [x, y, w, h] convention used by PartInput.
	minX, minY = bounds[0], bounds[1]
	maxX = minX + math.Abs(bounds[2])
	maxY = minY + math.Abs(bounds[3])
	return minX, minY, maxX, maxY
}

func waveOpenAmount(key float32, lag float64) float64 {
	k := float64(key)
	if math.IsNaN(k) || math.IsInf(k, 0) {
		return 1.0
	}
	if k <= 0 {
		return 0.0
	}
	if k >= 1 {
		return 1.0
	}
	return clamp01(k + lag)
}

// SynthesizeWaveLashDeforms generates per-keyframe curved crescent mesh vertex
// offsets for eye lashes and eyelid folds. keys follow the blink convention
// (0 = closed, 1 = open). Upper lashes curve downward with inner->mid->outer
// phase lag driven by opts.WavePhaseLag; lower lashes lift upward smoothly on
// close; eyelid crease and aegyo-sal bend gently.
func SynthesizeWaveLashDeforms(role EyeRole, restVerts [][2]float64, bounds [4]float64, keys []float32, opts Options) [][][2]float32 {
	opts = normalizeOptions(opts)
	out := make([][][2]float32, len(keys))
	if len(keys) == 0 {
		return out
	}
	if len(restVerts) == 0 {
		for ki := range keys {
			out[ki] = make([][2]float32, 0)
		}
		return out
	}

	minX, minY, maxX, maxY := resolveEyeBounds(bounds)
	w := maxX - minX
	h := maxY - minY
	if w <= 1e-9 {
		w = 1.0
	}
	if h <= 1e-9 {
		h = 1.0
	}

	type lashCoord struct {
		u        float64
		centered float64
		crescent float64
	}
	coords := make([]lashCoord, len(restVerts))
	for i, pt := range restVerts {
		u := clamp01((pt[0] - minX) / w)
		centered := 2.0*u - 1.0
		crescent := 1.0 - centered*centered
		coords[i] = lashCoord{
			u:        u,
			centered: centered,
			crescent: crescent,
		}
	}

	for ki, key := range keys {
		deforms := make([][2]float32, len(restVerts))

		for vi, c := range coords {
			var dx, dy float64
			switch role {
			case RoleLashUpper:
				// Continuous inner->outer phase lag across the lash strip.
				localLag := c.u * opts.WavePhaseLag * 2.0
				closeAmt := 1.0 - waveOpenAmount(key, localLag)
				maxDrop := math.Max(7.0, h*0.72)
				dy = closeAmt * maxDrop * (0.40 + 0.60*c.crescent)
				dx = c.centered * closeAmt * maxDrop * 0.10

			case RoleLashUpperInner:
				closeAmt := 1.0 - waveOpenAmount(key, 0.0)
				maxDrop := math.Max(6.0, h*0.65)
				dy = closeAmt * maxDrop * (0.42 + 0.58*c.crescent)
				dx = c.centered * closeAmt * maxDrop * 0.08

			case RoleLashUpperMid:
				closeAmt := 1.0 - waveOpenAmount(key, opts.WavePhaseLag)
				maxDrop := math.Max(7.5, h*0.78)
				dy = closeAmt * maxDrop * (0.38 + 0.62*c.crescent)
				dx = c.centered * closeAmt * maxDrop * 0.09

			case RoleLashUpperOuter:
				closeAmt := 1.0 - waveOpenAmount(key, opts.WavePhaseLag*2.0)
				maxDrop := math.Max(6.5, h*0.68)
				dy = closeAmt * maxDrop * (0.42 + 0.58*c.crescent)
				dx = c.centered * closeAmt * maxDrop * 0.10

			case RoleLashLower:
				// Lower lash lifts smoothly upward (-Y) as the eye closes.
				closeAmt := 1.0 - waveOpenAmount(key, 0.0)
				maxLift := math.Max(3.0, h*0.32)
				dy = -closeAmt * maxLift * (0.35 + 0.65*c.crescent)
				dx = -c.centered * closeAmt * maxLift * 0.06

			case RoleEyelidCrease:
				// Eyelid crease bends gently downward with the upper lid.
				closeAmt := 1.0 - waveOpenAmount(key, opts.WavePhaseLag*0.5)
				maxDrop := math.Max(2.5, h*0.26)
				dy = closeAmt * maxDrop * (0.45 + 0.55*c.crescent)

			case RoleAegyoSal:
				// Aegyo-sal lifts gently upward on close.
				closeAmt := 1.0 - waveOpenAmount(key, 0.0)
				maxLift := math.Max(1.8, h*0.20)
				dy = -closeAmt * maxLift * (0.30 + 0.70*c.crescent)

			default:
				dx, dy = 0, 0
			}

			deforms[vi] = [2]float32{finite32(dx), finite32(dy)}
		}

		out[ki] = deforms
	}

	return out
}
