package vbridgermouth

import "math"

func finite32(v float64) float32 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return float32(v)
}

func sortedBounds(b [4]float64) (minX, minY, maxX, maxY float64) {
	minX, maxX = b[0], b[2]
	if maxX < minX {
		minX, maxX = maxX, minX
	}
	minY, maxY = b[1], b[3]
	if maxY < minY {
		minY, maxY = maxY, minY
	}
	return minX, minY, maxX, maxY
}

// SynthesizeLipArcDeforms generates flattened X-major (GridCols * GridRows,
// Y varying fastest) curved mesh vertex offsets modeling M-lip Cupid's bow,
// smile/frown corners, open-oval expansion, and subtle cheek puff for the
// given MouthRole.
func SynthesizeLipArcDeforms(role MouthRole, restVerts [][2]float64, bounds [4]float64, opts Options) [][][2]float32 {
	normOpts, err := normalizeOptions(opts)
	if err != nil {
		normOpts = DefaultOptions()
	}

	keysX := linspace(-1.0, 1.0, normOpts.GridCols)
	keysY := linspace(0.0, 1.0, normOpts.GridRows)
	nKeys := len(keysX) * len(keysY)
	out := make([][][2]float32, nKeys)

	if len(restVerts) == 0 {
		for i := range out {
			out[i] = make([][2]float32, 0)
		}
		return out
	}

	minX, minY, maxX, maxY := sortedBounds(bounds)
	w := maxX - minX
	h := maxY - minY
	if w <= 1e-9 {
		w = 1.0
	}
	if h <= 1e-9 {
		h = 1.0
	}

	openPx := normOpts.MaxOpenPx
	widePx := normOpts.MaxWidePx

	// Precompute normalized coordinates in [-1, 1] for each vertex.
	type normCoord struct {
		u, v         float64
		absU         float64
		cornerFactor float64
		centerArch   float64
		cupidsBow    float64
		centerDip    float64
		radial       float64
	}
	coords := make([]normCoord, len(restVerts))
	for i, pt := range restVerts {
		u := 2.0*clamp01((pt[0]-minX)/w) - 1.0
		v := 2.0*clamp01((pt[1]-minY)/h) - 1.0
		absU := math.Abs(u)
		corner := u * u
		arch := 1.0 - corner
		bow := math.Exp(-math.Pow((absU-0.28)/0.22, 2))
		dip := math.Exp(-math.Pow(u/0.18, 2))
		rad := math.Max(0.0, 1.0-(u*u+v*v)*0.55)
		coords[i] = normCoord{
			u:            u,
			v:            v,
			absU:         absU,
			cornerFactor: corner,
			centerArch:   arch,
			cupidsBow:    bow,
			centerDip:    dip,
			radial:       rad,
		}
	}

	for xi, fx := range keysX {
		form := float64(fx)
		for yi, fy := range keysY {
			open := float64(fy)
			idx := xi*len(keysY) + yi
			deforms := make([][2]float32, len(restVerts))

			for vi, c := range coords {
				var dx, dy float64
				switch role {
				case RoleLipUpper:
					smileLift := -form * openPx * 0.22 * c.cornerFactor
					mLip := (0.14*c.centerDip - 0.16*c.cupidsBow) * openPx * (0.35 + 0.65*math.Max(0, form))
					openRise := -open * openPx * 0.34 * (0.55 + 0.45*c.centerArch)
					dx = c.u * form * widePx * 0.55 * (0.5 + 0.5*c.absU)
					dy = smileLift + mLip + openRise

				case RoleLipLower:
					smileLift := -form * openPx * 0.18 * c.cornerFactor
					openDrop := open * openPx * 0.66 * (0.45 + 0.55*c.centerArch)
					dx = c.u * form * widePx * 0.48 * (0.5 + 0.5*c.absU)
					dy = smileLift + openDrop

				case RoleMouthCavity:
					ovalX := 0.5 + 0.5*math.Sqrt(math.Max(0.0, 1.0-c.v*c.v*0.5))
					dx = c.u * (form*widePx*0.60 - (1.0-open)*widePx*0.18) * ovalX
					dy = c.v*open*openPx*0.52*(0.6+0.4*c.centerArch) +
						open*openPx*0.16*c.centerArch -
						form*openPx*0.16*c.cornerFactor

				case RoleTeethUpper:
					dx = c.u * form * widePx * 0.28
					dy = -open*openPx*0.16*(0.7+0.3*c.centerArch) - form*openPx*0.06*c.cornerFactor

				case RoleTeethLower:
					dx = c.u * form * widePx * 0.28
					dy = open*openPx*0.40*(0.7+0.3*c.centerArch) - form*openPx*0.06*c.cornerFactor

				case RoleTongueBase:
					dx = c.u * form * widePx * 0.22
					dy = open * openPx * 0.26 * (0.65 + 0.35*c.centerArch)

				case RoleTongueTip:
					dx = c.u * (form*widePx*0.18 + open*widePx*0.06)
					dy = open*openPx*0.38*(0.55+0.45*c.centerArch) + c.v*open*openPx*0.10

				case RoleMouthLegacy:
					mLip := (0.08*c.centerDip - 0.10*c.cupidsBow) * openPx * math.Max(0, form)
					dx = c.u * form * widePx * 0.55
					dy = -form*openPx*0.22*c.cornerFactor +
						c.v*open*openPx*0.44*(0.55+0.45*c.centerArch) +
						mLip

				case RoleCheekPuffL:
					puff := (0.35 + 0.65*math.Abs(form)) * (0.3 + 0.7*(1.0-open*0.4))
					dx = (-0.55 + c.u*0.45) * widePx * 0.32 * c.radial * puff
					dy = c.v * openPx * 0.14 * c.radial * puff

				case RoleCheekPuffR:
					puff := (0.35 + 0.65*math.Abs(form)) * (0.3 + 0.7*(1.0-open*0.4))
					dx = (0.55 + c.u*0.45) * widePx * 0.32 * c.radial * puff
					dy = c.v * openPx * 0.14 * c.radial * puff

				case RoleLipCornerL:
					dx = -form * widePx * 0.85 * (0.6 + 0.4*c.centerArch)
					dy = -form*openPx*0.24 + open*openPx*0.16

				case RoleLipCornerR:
					dx = form * widePx * 0.85 * (0.6 + 0.4*c.centerArch)
					dy = -form*openPx*0.24 + open*openPx*0.16

				default:
					// Subtle follow for shadow roles and unrecognized fallback roles.
					dy = open * openPx * 0.10 * (0.6 + 0.4*c.centerArch)
				}

				deforms[vi] = [2]float32{finite32(dx), finite32(dy)}
			}
			out[idx] = deforms
		}
	}

	return out
}
