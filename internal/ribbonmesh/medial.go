// Package ribbonmesh provides pure-Go medial-axis / spine-curve extraction and
// flow-aligned quad-strip mesh generation for elongated hair strands, ribbons,
// sleeves, and pleated skirts.
package ribbonmesh

import (
	"errors"
	"fmt"
	"image"
	"math"
)

// RootMode controls how the extracted medial axis is oriented from root to tip.
type RootMode string

const (
	// RootModeAuto places the root at the top-most endpoint in screen coords (-Y).
	RootModeAuto RootMode = "auto"
	// RootModeTop places the root at the endpoint with smaller Y.
	RootModeTop RootMode = "top"
	// RootModeBottom places the root at the endpoint with larger Y.
	RootModeBottom RootMode = "bottom"
	// RootModeLeft places the root at the endpoint with smaller X.
	RootModeLeft RootMode = "left"
	// RootModeRight places the root at the endpoint with larger X.
	RootModeRight RootMode = "right"
	// RootModeAnchor places the root at the endpoint closest to Options.RootAnchor.
	RootModeAnchor RootMode = "anchor"
)

const (
	defaultSpineSegments  = 8
	minSpineSegments      = 3
	maxSpineSegments      = 64
	defaultCrossCols      = 3
	minCrossCols          = 2
	maxCrossCols          = 9
	defaultTipDensityBias = 1.5
	minTipDensityBias     = 0.25
	maxTipDensityBias     = 4.0
	defaultMarginPx       = 2.0
	defaultAlphaThreshold = 16
	defaultWeightPower    = 1.35
	defaultBoneCount      = 4
	maxBoneCount          = 64
	defaultBonePrefix     = "ribbon"
	minHalfWidthPx        = 0.5
	smoothIterations      = 4
)

// Options configures medial-axis extraction, quad-strip tessellation, flow
// weighting, and skeletal skin generation.
//
// Start from DefaultOptions() so BoneCount defaults to 4 and MarginPx defaults
// to 2.0; set BoneCount to 0 to disable bone and skin generation.
type Options struct {
	SpineSegments  int
	CrossCols      int
	TipDensityBias float64
	MarginPx       float64
	AlphaThreshold uint8
	WeightPower    float64
	RootMode       RootMode
	RootAnchor     *[2]float64
	BoneCount      int
	BonePrefix     string
}

// DefaultOptions returns recommended defaults for elongated hair strands,
// ribbons, sleeves, and pleated skirts.
func DefaultOptions() Options {
	return Options{
		SpineSegments:  defaultSpineSegments,
		CrossCols:      defaultCrossCols,
		TipDensityBias: defaultTipDensityBias,
		MarginPx:       defaultMarginPx,
		AlphaThreshold: defaultAlphaThreshold,
		WeightPower:    defaultWeightPower,
		RootMode:       RootModeAuto,
		BoneCount:      defaultBoneCount,
		BonePrefix:     defaultBonePrefix,
	}
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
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

func normalizeOptions(opts Options) Options {
	if opts.SpineSegments <= 0 {
		opts.SpineSegments = defaultSpineSegments
	}
	opts.SpineSegments = clampInt(opts.SpineSegments, minSpineSegments, maxSpineSegments)

	if opts.CrossCols <= 0 {
		opts.CrossCols = defaultCrossCols
	}
	opts.CrossCols = clampInt(opts.CrossCols, minCrossCols, maxCrossCols)

	if opts.TipDensityBias <= 0 || !isFinite(opts.TipDensityBias) {
		opts.TipDensityBias = defaultTipDensityBias
	}
	opts.TipDensityBias = clampFloat(opts.TipDensityBias, minTipDensityBias, maxTipDensityBias)

	if !isFinite(opts.MarginPx) || opts.MarginPx < 0 {
		opts.MarginPx = 0
	}

	if opts.AlphaThreshold == 0 {
		opts.AlphaThreshold = defaultAlphaThreshold
	}

	if opts.WeightPower <= 0 || !isFinite(opts.WeightPower) {
		opts.WeightPower = defaultWeightPower
	}

	switch opts.RootMode {
	case RootModeAuto, RootModeTop, RootModeBottom, RootModeLeft, RootModeRight, RootModeAnchor:
	default:
		opts.RootMode = RootModeAuto
	}

	if opts.BoneCount < 0 {
		opts.BoneCount = 0
	} else if opts.BoneCount > maxBoneCount {
		opts.BoneCount = maxBoneCount
	}

	if opts.BonePrefix == "" {
		opts.BonePrefix = defaultBonePrefix
	}
	return opts
}

// SpinePoint describes one sampled point along the extracted medial axis in
// crop-local pixel coordinates (screen-down +Y).
type SpinePoint struct {
	Pos       [2]float64
	Tangent   [2]float64
	Normal    [2]float64
	HalfWidth float64
	ArcT      float64
}

// MedialAxis holds the resampled root-to-tip spine curve and summary geometry
// metrics for an elongated part.
type MedialAxis struct {
	Points        []SpinePoint
	TotalLengthPx float64
	MeanWidthPx   float64
	AspectRatio   float64
	Root          [2]float64
	Tip           [2]float64
}

// EvaluateFlowWeight maps normalized spine arc parameter arcT in [0, 1] to a
// monotonic root-to-tip flow weight (0.0 at root, 1.0 at tip).
func EvaluateFlowWeight(arcT, power float64) float64 {
	if !isFinite(arcT) {
		return 0
	}
	arcT = clampFloat(arcT, 0, 1)
	if !isFinite(power) || power <= 0 {
		power = defaultWeightPower
	}
	if arcT == 0 {
		return 0
	}
	if arcT == 1 {
		return 1
	}
	return math.Pow(arcT, power)
}

type rawSlice struct {
	s, t      float64
	halfWidth float64
	count     int
}

// ExtractMedialAxis extracts a smoothed, non-uniformly resampled medial axis
// from the opaque silhouette of img (alpha >= opts.AlphaThreshold).
func ExtractMedialAxis(img *image.NRGBA, opts Options) (*MedialAxis, error) {
	if img == nil {
		return nil, errors.New("ribbonmesh: image is nil")
	}
	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("ribbonmesh: empty image bounds %dx%d", w, h)
	}

	opts = normalizeOptions(opts)

	// 1. Collect opaque pixels in crop-local coordinates [0, w] x [0, h].
	var pixels [][2]float64
	var sumX, sumY float64
	for y := 0; y < h; y++ {
		rowOff := img.PixOffset(bounds.Min.X, bounds.Min.Y+y)
		py := float64(y) + 0.5
		for x := 0; x < w; x++ {
			if img.Pix[rowOff+x*4+3] >= opts.AlphaThreshold {
				px := float64(x) + 0.5
				pixels = append(pixels, [2]float64{px, py})
				sumX += px
				sumY += py
			}
		}
	}
	if len(pixels) < 3 {
		return nil, fmt.Errorf("ribbonmesh: need at least 3 opaque pixels (alpha >= %d), got %d", opts.AlphaThreshold, len(pixels))
	}

	invN := 1.0 / float64(len(pixels))
	meanX := sumX * invN
	meanY := sumY * invN

	// 2. Principal axis via 2x2 covariance PCA.
	var cxx, cxy, cyy float64
	for _, p := range pixels {
		dx := p[0] - meanX
		dy := p[1] - meanY
		cxx += dx * dx
		cxy += dx * dy
		cyy += dy * dy
	}
	cxx *= invN
	cxy *= invN
	cyy *= invN

	axis, perp := principalAxis2D(cxx, cxy, cyy)

	// 3. Project opaque pixels onto (axis, perp) and find longitudinal extent.
	sMin := math.Inf(1)
	sMax := math.Inf(-1)
	sVals := make([]float64, len(pixels))
	tVals := make([]float64, len(pixels))
	for i, p := range pixels {
		dx := p[0] - meanX
		dy := p[1] - meanY
		s := dx*axis[0] + dy*axis[1]
		t := dx*perp[0] + dy*perp[1]
		sVals[i] = s
		tVals[i] = t
		if s < sMin {
			sMin = s
		}
		if s > sMax {
			sMax = s
		}
	}

	sSpan := sMax - sMin
	if sSpan < 1e-6 {
		sMin = -0.5
		sMax = 0.5
		sSpan = 1.0
	}

	// 4. Slice along principal axis into bins; compute centroid and transverse half-width.
	minBins := opts.SpineSegments * 2
	if minBins < 16 {
		minBins = 16
	}
	numBins := int(math.Round(sSpan / 2.0))
	numBins = clampInt(numBins, minBins, 128)

	slices := make([]rawSlice, numBins)
	tMinBin := make([]float64, numBins)
	tMaxBin := make([]float64, numBins)
	for i := range slices {
		tMinBin[i] = math.Inf(1)
		tMaxBin[i] = math.Inf(-1)
	}
	for i := range pixels {
		b := int(((sVals[i] - sMin) / sSpan) * float64(numBins))
		b = clampInt(b, 0, numBins-1)
		slices[b].s += sVals[i]
		slices[b].t += tVals[i]
		slices[b].count++
		if tVals[i] < tMinBin[b] {
			tMinBin[b] = tVals[i]
		}
		if tVals[i] > tMaxBin[b] {
			tMaxBin[b] = tVals[i]
		}
	}
	for i := range slices {
		if slices[i].count > 0 {
			invC := 1.0 / float64(slices[i].count)
			slices[i].s *= invC
			slices[i].t *= invC
			slices[i].halfWidth = math.Max(minHalfWidthPx, 0.5*(tMaxBin[i]-tMinBin[i])+0.5)
		}
	}

	// 5. Fill empty/sparse bins by linear interpolation (and nearest-neighbor at ends).
	interpolateEmptySlices(slices, sMin, sSpan)

	// Anchor end longitudinal coordinates to cover the full opaque span.
	slices[0].s = sMin
	slices[numBins-1].s = sMax

	// 6. Laplacian-smooth centerline (in (s,t) coordinates) and half-widths.
	smoothSlices(slices, smoothIterations)

	// Convert smoothed (s, t) points back into crop-local pixel space.
	pts := make([][2]float64, numBins)
	hws := make([]float64, numBins)
	for i, sl := range slices {
		pts[i] = [2]float64{
			meanX + sl.s*axis[0] + sl.t*perp[0],
			meanY + sl.s*axis[1] + sl.t*perp[1],
		}
		hws[i] = math.Max(minHalfWidthPx, sl.halfWidth)
	}

	// 7. Orient root -> tip according to RootMode.
	if shouldReverseForRootMode(pts[0], pts[len(pts)-1], opts.RootMode, opts.RootAnchor) {
		reverseVec2(pts)
		reverseFloat64(hws)
	}

	// 8. Compute cumulative arc length along the smoothed polyline.
	cumLen := make([]float64, len(pts))
	for i := 1; i < len(pts); i++ {
		seg := math.Hypot(pts[i][0]-pts[i-1][0], pts[i][1]-pts[i-1][1])
		cumLen[i] = cumLen[i-1] + seg
	}
	totalLen := cumLen[len(cumLen)-1]
	if totalLen < 1e-6 {
		// Degenerate single-cluster fallback: extend slightly along principal axis.
		half := 0.5
		pts = [][2]float64{
			{meanX - half*axis[0], meanY - half*axis[1]},
			{meanX + half*axis[0], meanY + half*axis[1]},
		}
		hws = []float64{hws[0], hws[len(hws)-1]}
		if shouldReverseForRootMode(pts[0], pts[1], opts.RootMode, opts.RootAnchor) {
			reverseVec2(pts)
			reverseFloat64(hws)
		}
		cumLen = []float64{0, 1.0}
		totalLen = 1.0
	}

	// 9. Resample non-uniformly so root segments are longer and mid/tip denser
	// when TipDensityBias > 1: arcT(u) = 1 - (1 - u)^TipDensityBias.
	count := opts.SpineSegments + 1
	spine := make([]SpinePoint, count)
	for i := 0; i < count; i++ {
		var u float64
		if count > 1 {
			u = float64(i) / float64(count-1)
		}
		var arcT float64
		switch {
		case i == 0:
			arcT = 0
		case i == count-1:
			arcT = 1
		default:
			arcT = 1.0 - math.Pow(1.0-u, opts.TipDensityBias)
		}
		targetLen := arcT * totalLen
		pos, hw := samplePolyline(pts, hws, cumLen, targetLen)
		spine[i] = SpinePoint{
			Pos:       pos,
			HalfWidth: hw,
			ArcT:      arcT,
		}
	}

	// 10. Compute consistent tangent, right-handed normal, and oblique-slice
	// half-width correction along the resampled spine.
	var sumWidth float64
	for i := range spine {
		var dx, dy float64
		switch {
		case i == 0:
			dx = spine[1].Pos[0] - spine[0].Pos[0]
			dy = spine[1].Pos[1] - spine[0].Pos[1]
		case i == len(spine)-1:
			dx = spine[i].Pos[0] - spine[i-1].Pos[0]
			dy = spine[i].Pos[1] - spine[i-1].Pos[1]
		default:
			dx = spine[i+1].Pos[0] - spine[i-1].Pos[0]
			dy = spine[i+1].Pos[1] - spine[i-1].Pos[1]
		}
		tan := normalizeVec2(dx, dy, axis)
		norm := [2]float64{-tan[1], tan[0]}
		spine[i].Tangent = tan
		spine[i].Normal = norm

		// Compensate for global-axis slice obliqueness on strongly curved strands.
		cosOblique := math.Abs(norm[0]*perp[0] + norm[1]*perp[1])
		if cosOblique < 0.25 {
			cosOblique = 0.25
		}
		spine[i].HalfWidth = math.Max(minHalfWidthPx, spine[i].HalfWidth*cosOblique)
		sumWidth += 2.0 * spine[i].HalfWidth
	}

	meanWidth := sumWidth / float64(len(spine))
	aspectRatio := totalLen / math.Max(meanWidth, 1e-6)

	return &MedialAxis{
		Points:        spine,
		TotalLengthPx: totalLen,
		MeanWidthPx:   meanWidth,
		AspectRatio:   aspectRatio,
		Root:          spine[0].Pos,
		Tip:           spine[len(spine)-1].Pos,
	}, nil
}

func principalAxis2D(cxx, cxy, cyy float64) (axis, perp [2]float64) {
	diff := cxx - cyy
	disc := math.Hypot(diff, 2.0*cxy)
	lambda1 := 0.5 * (cxx + cyy + disc)

	if math.Abs(cxy) > 1e-12 {
		axis = normalizeVec2(lambda1-cyy, cxy, [2]float64{0, 1})
	} else if cxx >= cyy {
		axis = [2]float64{1, 0}
	} else {
		axis = [2]float64{0, 1}
	}
	perp = [2]float64{-axis[1], axis[0]}
	return axis, perp
}

func normalizeVec2(x, y float64, fallback [2]float64) [2]float64 {
	l := math.Hypot(x, y)
	if l < 1e-12 {
		return fallback
	}
	return [2]float64{x / l, y / l}
}

func interpolateEmptySlices(slices []rawSlice, sMin, sSpan float64) {
	n := len(slices)
	first := -1
	last := -1
	for i := 0; i < n; i++ {
		if slices[i].count > 0 {
			if first == -1 {
				first = i
			}
			last = i
		}
	}
	if first == -1 {
		return
	}

	// Fill leading empty bins from first populated bin.
	for i := 0; i < first; i++ {
		slices[i].s = sMin + ((float64(i)+0.5)/float64(n))*sSpan
		slices[i].t = slices[first].t
		slices[i].halfWidth = slices[first].halfWidth
	}
	// Fill trailing empty bins from last populated bin.
	for i := last + 1; i < n; i++ {
		slices[i].s = sMin + ((float64(i)+0.5)/float64(n))*sSpan
		slices[i].t = slices[last].t
		slices[i].halfWidth = slices[last].halfWidth
	}
	// Linearly interpolate interior empty runs.
	prev := first
	for i := first + 1; i <= last; i++ {
		if slices[i].count == 0 {
			continue
		}
		gap := i - prev
		if gap > 1 {
			for j := prev + 1; j < i; j++ {
				alpha := float64(j-prev) / float64(gap)
				slices[j].s = slices[prev].s + alpha*(slices[i].s-slices[prev].s)
				slices[j].t = slices[prev].t + alpha*(slices[i].t-slices[prev].t)
				slices[j].halfWidth = slices[prev].halfWidth + alpha*(slices[i].halfWidth-slices[prev].halfWidth)
			}
		}
		prev = i
	}
}

func smoothSlices(slices []rawSlice, iterations int) {
	n := len(slices)
	if n < 3 {
		return
	}
	tmpT := make([]float64, n)
	tmpW := make([]float64, n)
	for iter := 0; iter < iterations; iter++ {
		tmpT[0] = slices[0].t
		tmpT[n-1] = slices[n-1].t
		tmpW[0] = 0.75*slices[0].halfWidth + 0.25*slices[1].halfWidth
		tmpW[n-1] = 0.75*slices[n-1].halfWidth + 0.25*slices[n-2].halfWidth
		for i := 1; i < n-1; i++ {
			tmpT[i] = 0.5*slices[i].t + 0.25*(slices[i-1].t+slices[i+1].t)
			tmpW[i] = 0.5*slices[i].halfWidth + 0.25*(slices[i-1].halfWidth+slices[i+1].halfWidth)
		}
		for i := 0; i < n; i++ {
			slices[i].t = tmpT[i]
			slices[i].halfWidth = tmpW[i]
		}
	}
}

func shouldReverseForRootMode(first, last [2]float64, mode RootMode, anchor *[2]float64) bool {
	const tieEps = 1e-6
	switch mode {
	case RootModeBottom:
		if math.Abs(last[1]-first[1]) > tieEps {
			return last[1] > first[1]
		}
		return last[0] < first[0]
	case RootModeLeft:
		if math.Abs(last[0]-first[0]) > tieEps {
			return last[0] < first[0]
		}
		return last[1] < first[1]
	case RootModeRight:
		if math.Abs(last[0]-first[0]) > tieEps {
			return last[0] > first[0]
		}
		return last[1] < first[1]
	case RootModeAnchor:
		if anchor != nil {
			dFirst := sqDist2(first, *anchor)
			dLast := sqDist2(last, *anchor)
			return dLast < dFirst
		}
		fallthrough
	case RootModeAuto, RootModeTop:
		if math.Abs(last[1]-first[1]) > tieEps {
			return last[1] < first[1]
		}
		return last[0] < first[0]
	default:
		if math.Abs(last[1]-first[1]) > tieEps {
			return last[1] < first[1]
		}
		return last[0] < first[0]
	}
}

func sqDist2(a, b [2]float64) float64 {
	dx := a[0] - b[0]
	dy := a[1] - b[1]
	return dx*dx + dy*dy
}

func reverseVec2(s [][2]float64) {
	for i, j := 0, len(s)-1; i < j; i, j = i+1, j-1 {
		s[i], s[j] = s[j], s[i]
	}
}

func reverseFloat64(s []float64) {
	for i, j := 0, len(s)-1; i < j; i, j = i+1, j-1 {
		s[i], s[j] = s[j], s[i]
	}
}

func samplePolyline(pts [][2]float64, hws, cumLen []float64, targetLen float64) ([2]float64, float64) {
	n := len(pts)
	if n == 0 {
		return [2]float64{}, minHalfWidthPx
	}
	if targetLen <= 0 || n == 1 {
		return pts[0], hws[0]
	}
	total := cumLen[n-1]
	if targetLen >= total {
		return pts[n-1], hws[n-1]
	}
	// Binary search for segment containing targetLen.
	lo, hi := 0, n-1
	for lo+1 < hi {
		mid := (lo + hi) / 2
		if cumLen[mid] <= targetLen {
			lo = mid
		} else {
			hi = mid
		}
	}
	segLen := cumLen[hi] - cumLen[lo]
	var alpha float64
	if segLen > 1e-12 {
		alpha = (targetLen - cumLen[lo]) / segLen
	}
	pos := [2]float64{
		pts[lo][0] + alpha*(pts[hi][0]-pts[lo][0]),
		pts[lo][1] + alpha*(pts[hi][1]-pts[lo][1]),
	}
	hw := hws[lo] + alpha*(hws[hi]-hws[lo])
	return pos, hw
}
