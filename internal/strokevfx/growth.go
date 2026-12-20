package strokevfx

import "sort"

const (
	// GrowthModeSequential reveals strokes one after another in Order sequence.
	GrowthModeSequential = "sequential"
	// GrowthModeParallel reveals all strokes simultaneously from 0 to 1.
	GrowthModeParallel = "parallel"
	// GrowthModeCascade staggers strokes with configurable Overlap in [0, 0.9].
	GrowthModeCascade = "cascade"

	// EaseLinear applies linear progress mapping.
	EaseLinear = "linear"
	// EaseOut applies smooth cubic deceleration.
	EaseOut = "ease_out"
	// EaseInOut applies smooth cubic S-curve acceleration and deceleration.
	EaseInOut = "ease_in_out"
)

// StrokeSpec defines one vector stroke participating in a stroke-growth VFX sequence.
type StrokeSpec struct {
	ID     string       `json:"id"`
	Points [][2]float64 `json:"points"`
	Widths []float64    `json:"widths,omitempty"` // optional per-point stroke widths
	Order  int          `json:"order,omitempty"`  // choreography ordering key (ascending)
	Weight float64      `json:"weight,omitempty"` // relative duration weight (default 1.0)
}

// GrowthOptions configures multi-stroke reveal choreography, easing, tip taper, and flare.
type GrowthOptions struct {
	Mode             string  `json:"mode"`               // "sequential", "parallel", "cascade"
	Overlap          float64 `json:"overlap"`            // 0..0.9 for "cascade" mode
	Ease             string  `json:"ease"`               // "linear", "ease_out", "ease_in_out"
	TipTaperFraction float64 `json:"tip_taper_fraction"` // 0..1 leading tip width taper to 0
	FlareLengthPx    float64 `json:"flare_length_px"`    // optional glowing tip head segment length in px
}

// GrownStroke is the evaluated state of one StrokeSpec at a given global progress.
type GrownStroke struct {
	ID            string       `json:"id"`
	Order         int          `json:"order"`
	RawProgress   float64      `json:"raw_progress"`
	LocalProgress float64      `json:"local_progress"`
	Visible       bool         `json:"visible"`
	Complete      bool         `json:"complete"`
	Points        [][2]float64 `json:"points"`
	Widths        []float64    `json:"widths,omitempty"`
	TipPos        [2]float64   `json:"tip_pos"`
	TipTangent    [2]float64   `json:"tip_tangent"`
	FlareActive   bool         `json:"flare_active"`
	FlareStart    [2]float64   `json:"flare_start"`
	FlareEnd      [2]float64   `json:"flare_end"`
	FlarePoints   [][2]float64 `json:"flare_points,omitempty"`
}

// PolylineArcLength returns the total Euclidean arc length of pts.
func PolylineArcLength(pts [][2]float64) float64 {
	if len(pts) < 2 {
		return 0
	}
	var total float64
	for i := 1; i < len(pts); i++ {
		total += dist2D(pts[i-1], pts[i])
	}
	return total
}

func applyEase(t float64, ease string) float64 {
	t = clampFloat(t, 0, 1)
	switch ease {
	case EaseOut:
		inv := 1.0 - t
		return 1.0 - inv*inv*inv
	case EaseInOut:
		if t < 0.5 {
			return 4.0 * t * t * t
		}
		inv := -2.0*t + 2.0
		return 1.0 - (inv*inv*inv)/2.0
	default: // EaseLinear or ""
		return t
	}
}

func widthAtIndex(widths []float64, idx int) float64 {
	if len(widths) == 0 {
		return 0
	}
	if idx < 0 {
		return widths[0]
	}
	if idx >= len(widths) {
		return widths[len(widths)-1]
	}
	return widths[idx]
}

// TrimPolylineByProgress performs exact arc-length trimming of pts (and optional
// per-point widths) to progress in [0, 1]. When widths are provided and tipTaper > 0,
// the leading tipTaper fraction of the grown stroke smoothly tapers to 0 width while
// preserving exact arc-length geometry.
func TrimPolylineByProgress(pts [][2]float64, widths []float64, progress float64, tipTaper float64) (outPts [][2]float64, outWidths []float64, tipPos [2]float64, tipTangent [2]float64) {
	n := len(pts)
	if n == 0 {
		return nil, nil, [2]float64{}, [2]float64{}
	}
	progress = clampFloat(progress, 0, 1)
	tipTaper = clampFloat(tipTaper, 0, 1)
	hasWidths := len(widths) > 0

	if n == 1 {
		tipTangent = [2]float64{1, 0}
		tipPos = pts[0]
		if progress <= 0 {
			return nil, nil, tipPos, tipTangent
		}
		outPts = [][2]float64{pts[0]}
		if hasWidths {
			w := widths[0]
			if tipTaper > 0 {
				w = 0
			}
			outWidths = []float64{w}
		}
		return outPts, outWidths, tipPos, tipTangent
	}

	// Cumulative arc lengths and initial non-zero tangent.
	cumLen := make([]float64, n)
	initTan := [2]float64{1, 0}
	haveInitTan := false
	for i := 1; i < n; i++ {
		segLen := dist2D(pts[i-1], pts[i])
		cumLen[i] = cumLen[i-1] + segLen
		if !haveInitTan && segLen > 1e-12 {
			initTan = [2]float64{(pts[i][0] - pts[i-1][0]) / segLen, (pts[i][1] - pts[i-1][1]) / segLen}
			haveInitTan = true
		}
	}
	totalLen := cumLen[n-1]

	if progress <= 0 {
		return nil, nil, pts[0], initTan
	}

	if totalLen <= 1e-12 {
		outPts = [][2]float64{pts[0]}
		if hasWidths {
			w := widths[0]
			if tipTaper > 0 {
				w = 0
			}
			outWidths = []float64{w}
		}
		return outPts, outWidths, pts[0], initTan
	}

	targetLen := progress * totalLen

	// Collect trimmed vertices and widths up to targetLen.
	outPts = make([][2]float64, 0, n+4)
	outArc := make([]float64, 0, n+4)
	if hasWidths {
		outWidths = make([]float64, 0, n+4)
	}

	outPts = append(outPts, pts[0])
	outArc = append(outArc, 0)
	if hasWidths {
		outWidths = append(outWidths, widthAtIndex(widths, 0))
	}

	tipPos = pts[0]
	tipTangent = initTan

	for i := 0; i < n-1; i++ {
		s0 := cumLen[i]
		s1 := cumLen[i+1]
		segLen := s1 - s0

		if segLen > 1e-12 {
			tipTangent = [2]float64{
				(pts[i+1][0] - pts[i][0]) / segLen,
				(pts[i+1][1] - pts[i][1]) / segLen,
			}
		}

		if s1 < targetLen-1e-12 {
			outPts = append(outPts, pts[i+1])
			outArc = append(outArc, s1)
			if hasWidths {
				outWidths = append(outWidths, widthAtIndex(widths, i+1))
			}
			tipPos = pts[i+1]
			continue
		}

		// Target lies on segment [i, i+1].
		alpha := 1.0
		if segLen > 1e-12 {
			alpha = clampFloat((targetLen-s0)/segLen, 0, 1)
		}
		endPt := [2]float64{
			pts[i][0] + (pts[i+1][0]-pts[i][0])*alpha,
			pts[i][1] + (pts[i+1][1]-pts[i][1])*alpha,
		}
		tipPos = endPt

		if dist2D(outPts[len(outPts)-1], endPt) > 1e-12 || len(outPts) == 1 {
			outPts = append(outPts, endPt)
			outArc = append(outArc, targetLen)
			if hasWidths {
				w0 := widthAtIndex(widths, i)
				w1 := widthAtIndex(widths, i+1)
				outWidths = append(outWidths, w0+(w1-w0)*alpha)
			}
		}
		break
	}

	// Apply smooth leading tip taper over [taperStart, targetLen].
	// Insert collinear control vertices across the taper zone so even coarse
	// 2-point segments taper smoothly without altering arc length.
	if hasWidths && tipTaper > 0 && targetLen > 1e-12 {
		taperLen := targetLen * tipTaper
		taperStart := targetLen - taperLen

		// Insert sample stations at taperStart and intermediate points inside the taper
		// if no existing vertex is already nearby.
		const taperSubdivs = 4
		stations := make([]float64, 0, taperSubdivs)
		for k := 0; k < taperSubdivs; k++ {
			st := taperStart + taperLen*float64(k)/float64(taperSubdivs)
			if st > 1e-12 && st < targetLen-1e-12 {
				stations = append(stations, st)
			}
		}
		if len(stations) > 0 {
			outPts, outWidths, outArc = insertArcStations(outPts, outWidths, outArc, stations)
		}

		for i, s := range outArc {
			if s <= taperStart {
				continue
			}
			u := clampFloat((s-taperStart)/taperLen, 0, 1)
			factor := 1.0 - quinticFade(u)
			outWidths[i] *= factor
		}
		// Guarantee exact zero width at the leading tip.
		outWidths[len(outWidths)-1] = 0
	}

	return outPts, outWidths, tipPos, tipTangent
}

// insertArcStations inserts exact collinear points at the sorted arc-length
// stations into (pts, widths, arcs), preserving polyline geometry and arc length.
func insertArcStations(pts [][2]float64, widths []float64, arcs []float64, stations []float64) ([][2]float64, []float64, []float64) {
	newPts := make([][2]float64, 0, len(pts)+len(stations))
	newW := make([]float64, 0, len(widths)+len(stations))
	newArc := make([]float64, 0, len(arcs)+len(stations))

	newPts = append(newPts, pts[0])
	newW = append(newW, widths[0])
	newArc = append(newArc, arcs[0])

	stIdx := 0
	for i := 0; i < len(pts)-1; i++ {
		s0, s1 := arcs[i], arcs[i+1]
		segLen := s1 - s0

		for stIdx < len(stations) && stations[stIdx] <= s0+1e-9 {
			stIdx++
		}
		for stIdx < len(stations) && stations[stIdx] < s1-1e-9 {
			st := stations[stIdx]
			alpha := 0.0
			if segLen > 1e-12 {
				alpha = (st - s0) / segLen
			}
			newPts = append(newPts, [2]float64{
				pts[i][0] + (pts[i+1][0]-pts[i][0])*alpha,
				pts[i][1] + (pts[i+1][1]-pts[i][1])*alpha,
			})
			newW = append(newW, widths[i]+(widths[i+1]-widths[i])*alpha)
			newArc = append(newArc, st)
			stIdx++
		}

		newPts = append(newPts, pts[i+1])
		newW = append(newW, widths[i+1])
		newArc = append(newArc, s1)
	}
	return newPts, newW, newArc
}

// extractTrailingSegment extracts the trailing sub-polyline of length <= maxLen
// ending at the last point of pts.
func extractTrailingSegment(pts [][2]float64, maxLen float64) [][2]float64 {
	n := len(pts)
	if n == 0 || maxLen <= 0 {
		return nil
	}
	if n == 1 {
		return [][2]float64{pts[0]}
	}

	rev := make([][2]float64, 0, 4)
	rev = append(rev, pts[n-1])
	remaining := maxLen

	for i := n - 1; i > 0 && remaining > 1e-12; i-- {
		segLen := dist2D(pts[i-1], pts[i])
		if segLen <= 1e-12 {
			continue
		}
		if segLen <= remaining+1e-12 {
			rev = append(rev, pts[i-1])
			remaining -= segLen
		} else {
			alpha := remaining / segLen
			p := [2]float64{
				pts[i][0] + (pts[i-1][0]-pts[i][0])*alpha,
				pts[i][1] + (pts[i-1][1]-pts[i][1])*alpha,
			}
			rev = append(rev, p)
			remaining = 0
		}
	}

	// Reverse into forward stroke direction (FlareStart -> FlareEnd).
	out := make([][2]float64, len(rev))
	for i := range rev {
		out[i] = rev[len(rev)-1-i]
	}
	return out
}

// EvaluateStrokeGrowth evaluates a collection of strokes at globalProgress in [0, 1]
// using sequential, parallel, or cascade choreography. Strokes are ordered stably
// by Order ascending (ties keep input order).
func EvaluateStrokeGrowth(strokes []StrokeSpec, globalProgress float64, opts GrowthOptions) []GrownStroke {
	n := len(strokes)
	if n == 0 {
		return nil
	}
	globalProgress = clampFloat(globalProgress, 0, 1)

	mode := opts.Mode
	if mode == "" {
		mode = GrowthModeSequential
	}
	overlap := clampFloat(opts.Overlap, 0, 0.9)
	taper := clampFloat(opts.TipTaperFraction, 0, 1)

	// Stable ordering by Order ascending.
	ordered := make([]StrokeSpec, n)
	copy(ordered, strokes)
	sort.SliceStable(ordered, func(i, j int) bool {
		return ordered[i].Order < ordered[j].Order
	})

	weights := make([]float64, n)
	for i, s := range ordered {
		if s.Weight > 0 {
			weights[i] = s.Weight
		} else {
			weights[i] = 1.0
		}
	}

	starts := make([]float64, n)
	ends := make([]float64, n)

	switch mode {
	case GrowthModeParallel:
		for i := 0; i < n; i++ {
			starts[i] = 0
			ends[i] = 1
		}
	case GrowthModeCascade:
		rawStarts := make([]float64, n)
		rawEnds := make([]float64, n)
		var totalSpan float64
		for i := 0; i < n; i++ {
			if i == 0 {
				rawStarts[i] = 0
			} else {
				rawStarts[i] = rawStarts[i-1] + weights[i-1]*(1.0-overlap)
			}
			rawEnds[i] = rawStarts[i] + weights[i]
			if rawEnds[i] > totalSpan {
				totalSpan = rawEnds[i]
			}
		}
		if totalSpan <= 1e-12 {
			totalSpan = 1.0
		}
		for i := 0; i < n; i++ {
			starts[i] = rawStarts[i] / totalSpan
			ends[i] = rawEnds[i] / totalSpan
		}
	default: // GrowthModeSequential
		var totalWeight float64
		for _, w := range weights {
			totalWeight += w
		}
		if totalWeight <= 1e-12 {
			totalWeight = 1.0
		}
		var cursor float64
		for i, w := range weights {
			starts[i] = cursor / totalWeight
			cursor += w
			ends[i] = cursor / totalWeight
		}
	}

	result := make([]GrownStroke, n)
	for i, spec := range ordered {
		span := ends[i] - starts[i]
		var rawProg float64
		if globalProgress <= starts[i] {
			rawProg = 0
		} else if globalProgress >= ends[i] || span <= 1e-12 {
			rawProg = 1
		} else {
			rawProg = clampFloat((globalProgress-starts[i])/span, 0, 1)
		}

		localProg := applyEase(rawProg, opts.Ease)
		trimmedPts, trimmedWidths, tipPos, tipTan := TrimPolylineByProgress(spec.Points, spec.Widths, localProg, taper)

		visible := localProg > 0 && len(trimmedPts) > 0
		complete := localProg >= 1.0-1e-12

		gs := GrownStroke{
			ID:            spec.ID,
			Order:         spec.Order,
			RawProgress:   rawProg,
			LocalProgress: localProg,
			Visible:       visible,
			Complete:      complete,
			Points:        trimmedPts,
			Widths:        trimmedWidths,
			TipPos:        tipPos,
			TipTangent:    tipTan,
		}

		if opts.FlareLengthPx > 0 && visible && !complete {
			flarePts := extractTrailingSegment(trimmedPts, opts.FlareLengthPx)
			if len(flarePts) > 0 {
				gs.FlareActive = true
				gs.FlarePoints = flarePts
				gs.FlareStart = flarePts[0]
				gs.FlareEnd = flarePts[len(flarePts)-1]
			}
		}

		result[i] = gs
	}
	return result
}
