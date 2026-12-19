package refdiag

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
)

var (
	LineDirections       = [8]float64{0, 22.5, 45, 67.5, 90, 112.5, 135, 157.5}
	LineCenterlineScales = [3][2]float64{{0.65, 2.5}, {1.4, 4.5}, {2.2, 7}}
	PathStageColors      = map[string]string{
		"both":                  "#80dc91",
		"missing":               "#22e2e7",
		"lineart_only":          "#ffad55",
		"painting_only":         "#ff8fe2",
		"unconfirmed_reference": "#a3a3ae",
		"missing_context":       "#dad4ca",
	}
)

const (
	LineSmoothing        = 0.65
	LineFlankDistance    = 2.5
	LineTangentDistance  = 2.5
	LineMinContrast      = 8
	LineMatchRadius      = 2
	LineMargin           = 5  // ceil(2.5 + 2.5)
	LineCenterlineMargin = 11 // ceil(7 + 2.5 + 1)
	GuideSamples         = 21
)

// GuideSupportSummary reports trimmed mean flank contrast and supported sample count.
type GuideSupportSummary struct {
	MeanFlankContrast float64 `json:"mean_flank_contrast"`
	SupportedSamples  int     `json:"supported_samples"`
}

// SegmentProbeResult reports guide vs fitted placement for one straight segment.
type SegmentProbeResult struct {
	GuideCanvasXY           [2][2]float64       `json:"guide_canvas_xy"`
	SuggestedCanvasXY       [2][2]float64       `json:"suggested_canvas_xy"`
	NormalEndpointOffsetsPx [2]float64          `json:"normal_endpoint_offsets_px"`
	GuideSupport            GuideSupportSummary `json:"guide_support"`
	SuggestedSupport        GuideSupportSummary `json:"suggested_support"`
}

// ProbeSegmentsResult is returned by ProbeSegments.
type ProbeSegmentsResult struct {
	SamplesPerSegment     int                           `json:"samples_per_segment"`
	SamplePxPerCanvasPx   int                           `json:"sample_px_per_canvas_px"`
	SearchRadiusCanvasPx  float64                       `json:"search_radius_canvas_px"`
	FlankDistanceCanvasPx float64                       `json:"flank_distance_canvas_px"`
	MinContrastLuminance  int                           `json:"min_contrast_luminance"`
	Segments              map[string]SegmentProbeResult `json:"segments"`
}

// EvidenceRun is a contiguous run of equal reference ink-support flags along a span.
type EvidenceRun struct {
	CanvasXY   [2][2]float64 `json:"canvas_xy"`
	Samples    int           `json:"samples"`
	InkSupport []*bool       `json:"ink_support"`
}

// PathSpanResult summarizes support along one span of a probed polyline.
type PathSpanResult struct {
	FromPoint        int                 `json:"from_point"`
	ToPoint          int                 `json:"to_point"`
	GuideSupport     GuideSupportSummary `json:"guide_support"`
	SuggestedSupport GuideSupportSummary `json:"suggested_support"`
	HasInkSupport    bool                `json:"has_ink_support"`
	EvidenceRuns     []EvidenceRun       `json:"evidence_runs"`
}

// ProbePathOptions configures ProbePath.
type ProbePathOptions struct {
	SupportingReference *RGB
	FitSharedInk        bool
}

// ProbePathResult is returned by ProbePath.
type ProbePathResult struct {
	GuideCanvasXY           [][2]float64     `json:"guide_canvas_xy"`
	SuggestedCanvasXY       [][2]float64     `json:"suggested_canvas_xy"`
	NormalOffsetsCanvasPx   []float64        `json:"normal_offsets_canvas_px"`
	Spans                   []PathSpanResult `json:"spans"`
	EvidenceSources         []string         `json:"evidence_sources"`
	FitEvidence             string           `json:"fit_evidence"`
	SamplesPerSpan          int              `json:"samples_per_span"`
	MinimumSupportedSamples int              `json:"minimum_supported_samples"`
	SamplePxPerCanvasPx     int              `json:"sample_px_per_canvas_px"`
	SearchRadiusCanvasPx    float64          `json:"search_radius_canvas_px"`
	FlankDistanceCanvasPx   float64          `json:"flank_distance_canvas_px"`
	MinContrastLuminance    int              `json:"min_contrast_luminance"`
}

// PathStageRun is a contiguous run of stage classification along a guided path.
type PathStageRun struct {
	State    string       `json:"state"`
	CanvasXY [][2]float64 `json:"canvas_xy"`
	Samples  int          `json:"samples"`
}

// GuidedPathEntry holds runs and sample counts for one named guided path.
type GuidedPathEntry struct {
	GuideCanvasXY     [][2]float64   `json:"guide_canvas_xy"`
	SuggestedCanvasXY [][2]float64   `json:"suggested_canvas_xy"`
	Runs              []PathStageRun `json:"runs"`
	SampleCounts      map[string]int `json:"sample_counts"`
}

// GuidedPathsOptions configures CompareGuidedPaths.
type GuidedPathsOptions struct {
	SupportingReference *RGB
	FocusMask           *Gray
	LineartOnlySamples  map[string][][2]int
}

// GuidedPathsReport is returned by CompareGuidedPaths.
type GuidedPathsReport struct {
	ReferenceCount            int                        `json:"reference_count"`
	DrawingMatchRadiusCanvasPx int                       `json:"drawing_match_radius_canvas_px"`
	FlankDistanceCanvasPx     float64                    `json:"flank_distance_canvas_px"`
	MinContrastLuminance      int                        `json:"min_contrast_luminance"`
	Colors                    map[string]string          `json:"colors"`
	Paths                     map[string]GuidedPathEntry `json:"paths"`
}

// LineDirectionCount holds matched/unmatched line pixel counts for one direction.
type LineDirectionCount struct {
	DirectionDeg             float64 `json:"direction_deg"`
	ReferencePixels          int     `json:"reference_pixels"`
	DraftPixels              int     `json:"draft_pixels"`
	ReferenceUnmatchedPixels int     `json:"reference_unmatched_pixels"`
	DraftUnmatchedPixels     int     `json:"draft_unmatched_pixels"`
}

// LineRegionMeasurement reports directional line comparison metrics for one box.
type LineRegionMeasurement struct {
	BoxXYXY                  Box                  `json:"box_xyxy"`
	ReferencePixels          int                  `json:"reference_pixels"`
	DraftPixels              int                  `json:"draft_pixels"`
	ReferenceUnmatchedPixels int                  `json:"reference_unmatched_pixels"`
	DraftUnmatchedPixels     int                  `json:"draft_unmatched_pixels"`
	Directions               []LineDirectionCount `json:"directions"`
	ReferenceAgreement       map[string]int       `json:"reference_agreement,omitempty"`
	SelectedPixels           *int                 `json:"selected_pixels,omitempty"`
	PaintStages              map[string]int       `json:"paint_stages,omitempty"`
	LinePlacement            map[string]int       `json:"line_placement,omitempty"`
	RevisionDelta            map[string]int       `json:"revision_delta,omitempty"`
	Preview                  *HotspotPreviewInfo  `json:"preview,omitempty"`
	ProjectSamples           map[string][]any     `json:"project_samples,omitempty"`
}

// LineCompareOptions configures CompareLineMasks.
type LineCompareOptions struct {
	MatchSelection      *Gray
	SupportingReference *[8]*Gray
	NearbyRadius        int
}

// LineCompareMasks holds full-size unmatched masks from CompareLineMasks.
type LineCompareMasks struct {
	ReferenceUnmatched *Gray
	DraftUnmatched     *Gray
	Placement          map[string]*Gray
}

// ---------------------------------------------------------------------------
// Reference sampler & guide probing.

type refSampler struct {
	gray   *Gray
	left   float64
	top    float64
	right  float64
	bottom float64
	scale  float64
}

func newRefSampler(img *RGB, canvasBox Box, sampleScale int) (*refSampler, error) {
	if canvasBox[0] < 0 || canvasBox[1] < 0 ||
		img.W != canvasBox.W()*sampleScale || img.H != canvasBox.H()*sampleScale {
		return nil, errors.New("The reference must match its canvas box at the supplied sample scale")
	}
	return &refSampler{
		gray:   img.L().GaussianBlur(0.9),
		left:   float64(canvasBox[0]),
		top:    float64(canvasBox[1]),
		right:  float64(canvasBox[2]),
		bottom: float64(canvasBox[3]),
		scale:  float64(sampleScale),
	}, nil
}

func (s *refSampler) inside(x, y float64) bool {
	return s.left <= x && x < s.right && s.top <= y && y < s.bottom
}

func (s *refSampler) sample(x, y float64) (float64, bool) {
	u := (x-s.left)*s.scale - 0.5
	v := (y-s.top)*s.scale - 0.5
	if !(0 <= u && u < float64(s.gray.W-1) && 0 <= v && v < float64(s.gray.H-1)) {
		return 0, false
	}
	i, j := int(u), int(v)
	dx, dy := u-float64(i), v-float64(j)
	w := s.gray.W
	p00 := float64(s.gray.Pix[j*w+i])
	p10 := float64(s.gray.Pix[j*w+i+1])
	p01 := float64(s.gray.Pix[(j+1)*w+i])
	p11 := float64(s.gray.Pix[(j+1)*w+i+1])
	return (p00*(1-dx)+p10*dx)*(1-dy) + (p01*(1-dx)+p11*dx)*dy, true
}

func flankContrast(s *refSampler, x, y, nx, ny float64) (float64, bool) {
	center, ok0 := s.sample(x, y)
	flank1, ok1 := s.sample(x+nx, y+ny)
	flank2, ok2 := s.sample(x-nx, y-ny)
	if !ok0 || !ok1 || !ok2 {
		return 0, false
	}
	return min(flank1, flank2) - center, true
}

func guideStatistics(values []float64) (float64, int) {
	ordered := append([]float64(nil), values...)
	sort.Float64s(ordered)
	var sum float64
	for _, v := range ordered[3 : len(ordered)-3] {
		sum += v
	}
	sup := 0
	for _, v := range values {
		if v >= LineMinContrast {
			sup++
		}
	}
	return sum / float64(GuideSamples-6), sup
}

func guideSummary(mean float64, sup int) GuideSupportSummary {
	return GuideSupportSummary{MeanFlankContrast: RoundN(mean, 3), SupportedSamples: sup}
}

// ProbeSegments measures dark-line support near authored straight guides in canvas coordinates.
func ProbeSegments(
	img *RGB,
	canvasBox Box,
	sampleScale int,
	segments map[string][2][2]float64,
	searchRadius, flankDistance float64,
) (ProbeSegmentsResult, error) {
	s, err := newRefSampler(img, canvasBox, sampleScale)
	if err != nil {
		return ProbeSegmentsResult{}, err
	}
	if len(segments) < 1 || len(segments) > 24 || searchRadius < 0 || searchRadius > 4 || flankDistance < 0.5 || flankDistance > 6 {
		return ProbeSegmentsResult{}, errors.New("Use 1–24 segments, a search radius from 0 to 4, and a flank distance from 0.5 to 6")
	}
	radius := int(math.Floor(searchRadius * float64(sampleScale)))
	shifts := make([]float64, 0, 2*radius+1)
	for off := -radius; off <= radius; off++ {
		shifts = append(shifts, float64(off)/float64(sampleScale))
	}
	output := make(map[string]SegmentProbeResult, len(segments))
	for name, seg := range segments {
		start, end := seg[0], seg[1]
		if !s.inside(start[0], start[1]) || !s.inside(end[0], end[1]) {
			return ProbeSegmentsResult{}, fmt.Errorf("Guide %q must be inside the reference box", name)
		}
		dx, dy := end[0]-start[0], end[1]-start[1]
		length := math.Hypot(dx, dy)
		if length < 4 {
			return ProbeSegmentsResult{}, fmt.Errorf("Guide %q must span at least four canvas pixels", name)
		}
		nx, ny := -dy/length, dx/length
		observe := func(offStart, offEnd float64) (float64, int, bool) {
			vals := make([]float64, GuideSamples)
			for step := 0; step < GuideSamples; step++ {
				t := 0.12 + 0.76*float64(step)/float64(GuideSamples-1)
				shift := offStart*(1-t) + offEnd*t
				x := start[0] + dx*t + nx*shift
				y := start[1] + dy*t + ny*shift
				c, ok := flankContrast(s, x, y, nx*flankDistance, ny*flankDistance)
				if !ok {
					return 0, 0, false
				}
				vals[step] = c
			}
			m, sup := guideStatistics(vals)
			return m, sup, true
		}
		baseMean, baseSup, ok := observe(0, 0)
		if !ok {
			return ProbeSegmentsResult{}, fmt.Errorf("Guide %q needs image context on both sides", name)
		}
		bestMean, bestSup := baseMean, baseSup
		bestPen := 0.0
		bestShifts := [2]float64{0, 0}

		var startShifts, endShifts []float64
		for _, sh := range shifts {
			if s.inside(start[0]+nx*sh, start[1]+ny*sh) {
				startShifts = append(startShifts, sh)
			}
			if s.inside(end[0]+nx*sh, end[1]+ny*sh) {
				endShifts = append(endShifts, sh)
			}
		}
		for _, ss := range startShifts {
			for _, es := range endShifts {
				m, sup, ok := observe(ss, es)
				if !ok {
					continue
				}
				pen := -math.Abs(ss) - math.Abs(es)
				better := m > bestMean ||
					(m == bestMean && sup > bestSup) ||
					(m == bestMean && sup == bestSup && pen > bestPen)
				if better {
					bestMean, bestSup, bestPen = m, sup, pen
					bestShifts = [2]float64{ss, es}
				}
			}
		}
		output[name] = SegmentProbeResult{
			GuideCanvasXY: [2][2]float64{start, end},
			SuggestedCanvasXY: [2][2]float64{
				{RoundN(start[0]+nx*bestShifts[0], 3), RoundN(start[1]+ny*bestShifts[0], 3)},
				{RoundN(end[0]+nx*bestShifts[1], 3), RoundN(end[1]+ny*bestShifts[1], 3)},
			},
			NormalEndpointOffsetsPx: bestShifts,
			GuideSupport:            guideSummary(baseMean, baseSup),
			SuggestedSupport:        guideSummary(bestMean, bestSup),
		}
	}
	return ProbeSegmentsResult{
		SamplesPerSegment:     GuideSamples,
		SamplePxPerCanvasPx:   sampleScale,
		SearchRadiusCanvasPx:  searchRadius,
		FlankDistanceCanvasPx: flankDistance,
		MinContrastLuminance:  LineMinContrast,
		Segments:              output,
	}, nil
}

func observeGuideSpan(s *refSampler, start, end, normal [2]float64, flankDistance float64, supSampler *refSampler) (float64, int, bool) {
	dx, dy := end[0]-start[0], end[1]-start[1]
	if dx*normal[1]-dy*normal[0] < 2 {
		return 0, 0, false
	}
	nx, ny := normal[0]*flankDistance, normal[1]*flankDistance
	vals := make([]float64, GuideSamples)
	for step := 0; step < GuideSamples; step++ {
		t := 0.12 + 0.76*float64(step)/float64(GuideSamples-1)
		x, y := start[0]+dx*t, start[1]+dy*t
		c, ok := flankContrast(s, x, y, nx, ny)
		if !ok {
			return 0, 0, false
		}
		if supSampler != nil {
			sc, ok := flankContrast(supSampler, x, y, nx, ny)
			if !ok {
				return 0, 0, false
			}
			c = min(c, sc)
		}
		vals[step] = c
	}
	m, sup := guideStatistics(vals)
	return m, sup, true
}

func guideSpanNormal(start, end [2]float64) ([2]float64, error) {
	dx, dy := end[0]-start[0], end[1]-start[1]
	length := math.Hypot(dx, dy)
	if length < 4 {
		return [2]float64{}, errors.New("Each guide span must cover at least four canvas pixels")
	}
	return [2]float64{-dy / length, dx / length}, nil
}

func guideEvidenceRuns(sources []*refSampler, start, end [2]float64, flankDistance float64) []EvidenceRun {
	dx, dy := end[0]-start[0], end[1]-start[1]
	length := math.Hypot(dx, dy)
	nx, ny := -dy*flankDistance/length, dx*flankDistance/length
	samples := int(math.Ceil(length))
	pt := func(t float64) [2]float64 { return [2]float64{start[0] + dx*t, start[1] + dy*t} }
	evalFlags := func(i int) []*bool {
		p := pt((float64(i) + 0.5) / float64(samples))
		out := make([]*bool, len(sources))
		for k, src := range sources {
			v, ok := flankContrast(src, p[0], p[1], nx, ny)
			if ok {
				b := v >= LineMinContrast
				out[k] = &b
			}
		}
		return out
	}
	flagsEq := func(a, b []*bool) bool {
		if len(a) != len(b) {
			return false
		}
		for i := range a {
			if (a[i] == nil) != (b[i] == nil) {
				return false
			}
			if a[i] != nil && *a[i] != *b[i] {
				return false
			}
		}
		return true
	}
	var runs []EvidenceRun
	first := 0
	for first < samples {
		f0 := evalFlags(first)
		last := first + 1
		for last < samples && flagsEq(f0, evalFlags(last)) {
			last++
		}
		pA := pt(float64(first) / float64(samples))
		pB := pt(float64(last) / float64(samples))
		runs = append(runs, EvidenceRun{
			CanvasXY: [2][2]float64{
				{RoundN(pA[0], 3), RoundN(pA[1], 3)},
				{RoundN(pB[0], 3), RoundN(pB[1], 3)},
			},
			Samples:    last - first,
			InkSupport: f0,
		})
		first = last
	}
	return runs
}

// ProbePath fits a shared sequence of polyline vertices to a hand-placed guide.
func ProbePath(
	img *RGB,
	canvasBox Box,
	sampleScale int,
	guide [][2]float64,
	searchRadius, flankDistance float64,
	opts ProbePathOptions,
) (ProbePathResult, error) {
	primary, err := newRefSampler(img, canvasBox, sampleScale)
	if err != nil {
		return ProbePathResult{}, err
	}
	sources := []*refSampler{primary}
	if opts.SupportingReference != nil {
		sup, err := newRefSampler(opts.SupportingReference, canvasBox, sampleScale)
		if err != nil {
			return ProbePathResult{}, err
		}
		sources = append(sources, sup)
	}
	if opts.FitSharedInk && opts.SupportingReference == nil {
		return ProbePathResult{}, errors.New("Shared ink fitting requires a supporting reference")
	}
	var fitSample *refSampler
	if opts.FitSharedInk {
		fitSample = sources[1]
	}
	if len(guide) < 3 || len(guide) > 25 || searchRadius < 0 || searchRadius > 4 || flankDistance < 0.5 || flankDistance > 6 {
		return ProbePathResult{}, errors.New("Use 3–25 points, a search radius from 0 to 4, and a flank distance from 0.5 to 6")
	}
	for _, p := range guide {
		if !primary.inside(p[0], p[1]) {
			return ProbePathResult{}, errors.New("Guide points must be inside the reference box")
		}
	}
	normals := make([][2]float64, len(guide)-1)
	for i := 0; i+1 < len(guide); i++ {
		n, err := guideSpanNormal(guide[i], guide[i+1])
		if err != nil {
			return ProbePathResult{}, err
		}
		normals[i] = n
	}
	pointNormals := make([][2]float64, len(guide))
	pointNormals[0] = normals[0]
	for i := 0; i+1 < len(normals); i++ {
		ax, ay := normals[i][0], normals[i][1]
		bx, by := normals[i+1][0], normals[i+1][1]
		l := math.Hypot(ax+bx, ay+by)
		if l < 0.5 {
			return ProbePathResult{}, errors.New("Guide turns back on itself. Use separate guides for its two sides")
		}
		pointNormals[i+1] = [2]float64{(ax + bx) / l, (ay + by) / l}
	}
	pointNormals[len(guide)-1] = normals[len(normals)-1]

	radius := int(math.Floor(searchRadius * float64(sampleScale)))
	type shiftOpt struct {
		d  float64
		pt [2]float64
	}
	pointOptions := make([][]shiftOpt, len(guide))
	for i, p := range guide {
		nx, ny := pointNormals[i][0], pointNormals[i][1]
		for k := -radius; k <= radius; k++ {
			d := float64(k) / float64(sampleScale)
			cand := [2]float64{p[0] + nx*d, p[1] + ny*d}
			if primary.inside(cand[0], cand[1]) {
				pointOptions[i] = append(pointOptions[i], shiftOpt{d: d, pt: cand})
			}
		}
	}

	minSupported := (GuideSamples + 1) / 2
	type dpState struct {
		score float64
		path  []int // indices into pointOptions[k]
	}
	scores := make([]*dpState, len(pointOptions[0]))
	for j, opt := range pointOptions[0] {
		scores[j] = &dpState{score: -math.Abs(opt.d), path: []int{j}}
	}
	type obsVal struct {
		mean float64
		sup  int
	}
	type spanObs struct {
		base obsVal
		grid map[[2]int]obsVal
	}
	observations := make([]spanObs, len(normals))
	for i, normal := range normals {
		bm, bs, ok := observeGuideSpan(primary, guide[i], guide[i+1], normal, flankDistance, fitSample)
		if !ok {
			return ProbePathResult{}, fmt.Errorf("Guide span %d needs image context on both sides", i+1)
		}
		grid := make(map[[2]int]obsVal)
		nextScores := make([]*dpState, len(pointOptions[i+1]))
		for ej, eOpt := range pointOptions[i+1] {
			var best *dpState
			for sj, st := range scores {
				if st == nil {
					continue
				}
				sOpt := pointOptions[i][sj]
				om, osup, ok := observeGuideSpan(primary, sOpt.pt, eOpt.pt, normal, flankDistance, fitSample)
				if !ok {
					continue
				}
				grid[[2]int{sj, ej}] = obsVal{mean: om, sup: osup}
				ink := 0.0
				if osup >= minSupported && om > 0 {
					ink = om / (1 + om/35.0)
				}
				rank := st.score + ink - math.Abs(eOpt.d) - 1.5*math.Abs(eOpt.d-sOpt.d)
				if best == nil || rank > best.score {
					np := make([]int, len(st.path)+1)
					copy(np, st.path)
					np[len(st.path)] = ej
					best = &dpState{score: rank, path: np}
				}
			}
			nextScores[ej] = best
		}
		observations[i] = spanObs{base: obsVal{mean: bm, sup: bs}, grid: grid}
		scores = nextScores
	}

	var bestFinal *dpState
	for _, st := range scores {
		if st != nil && (bestFinal == nil || st.score > bestFinal.score) {
			bestFinal = st
		}
	}
	if bestFinal == nil {
		return ProbePathResult{}, errors.New("Guide path could not be fitted inside the image")
	}

	chosenOffsets := make([]float64, len(guide))
	points := make([][2]float64, len(guide))
	roundedPoints := make([][2]float64, len(guide))
	for i, idx := range bestFinal.path {
		opt := pointOptions[i][idx]
		chosenOffsets[i] = opt.d
		points[i] = opt.pt
		roundedPoints[i] = [2]float64{RoundN(opt.pt[0], 3), RoundN(opt.pt[1], 3)}
	}
	spans := make([]PathSpanResult, len(observations))
	for i, ob := range observations {
		sug := ob.grid[[2]int{bestFinal.path[i], bestFinal.path[i+1]}]
		spans[i] = PathSpanResult{
			FromPoint:        i,
			ToPoint:          i + 1,
			GuideSupport:     guideSummary(ob.base.mean, ob.base.sup),
			SuggestedSupport: guideSummary(sug.mean, sug.sup),
			HasInkSupport:    sug.sup >= minSupported,
			EvidenceRuns:     guideEvidenceRuns(sources, points[i], points[i+1], flankDistance),
		}
	}
	evSources := []string{"reference"}
	if len(sources) > 1 {
		evSources = append(evSources, "supporting_reference")
	}
	fitEv := "reference"
	if opts.FitSharedInk {
		fitEv = "shared_ink"
	}
	return ProbePathResult{
		GuideCanvasXY:           guide,
		SuggestedCanvasXY:       roundedPoints,
		NormalOffsetsCanvasPx:   chosenOffsets,
		Spans:                   spans,
		EvidenceSources:         evSources,
		FitEvidence:             fitEv,
		SamplesPerSpan:          GuideSamples,
		MinimumSupportedSamples: minSupported,
		SamplePxPerCanvasPx:     sampleScale,
		SearchRadiusCanvasPx:    searchRadius,
		FlankDistanceCanvasPx:   flankDistance,
		MinContrastLuminance:    LineMinContrast,
	}, nil
}

func drawingInkSupport(s *refSampler, pt, normal [2]float64, flank float64, sampleScale int, selected func(x, y float64) bool) (*bool, [2]float64) {
	var hasBest bool
	var bestContrast float64
	var bestPos [2]float64
	for i := -sampleScale; i <= sampleScale; i++ {
		dist := float64(i) / float64(sampleScale)
		sx, sy := pt[0]+normal[0]*dist, pt[1]+normal[1]*dist
		if !selected(sx, sy) {
			continue
		}
		c, ok := flankContrast(s, sx, sy, normal[0]*flank, normal[1]*flank)
		if ok && (!hasBest || c > bestContrast) {
			hasBest = true
			bestContrast = c
			bestPos = [2]float64{sx, sy}
		}
	}
	if !hasBest {
		return nil, [2]float64{}
	}
	ok := bestContrast >= LineMinContrast
	return &ok, bestPos
}

// CompareGuidedPaths traces guides on reference only, then compares lineart and painting along those paths.
func CompareGuidedPaths(
	reference, lineart, painting *RGB,
	canvasBox Box,
	sampleScale int,
	guides map[string][][2]float64,
	opts GuidedPathsOptions,
) (GuidedPathsReport, *RGB, error) {
	if len(guides) < 1 || len(guides) > 24 {
		return GuidedPathsReport{}, nil, errors.New("Supply 1–24 named guides for the drawing-stage comparison")
	}
	left, top, right, bottom := float64(canvasBox[0]), float64(canvasBox[1]), float64(canvasBox[2]), float64(canvasBox[3])
	primary, err := newRefSampler(reference, canvasBox, sampleScale)
	if err != nil {
		return GuidedPathsReport{}, nil, err
	}
	references := []*refSampler{primary}
	if opts.SupportingReference != nil {
		sup, err := newRefSampler(opts.SupportingReference, canvasBox, sampleScale)
		if err != nil {
			return GuidedPathsReport{}, nil, err
		}
		references = append(references, sup)
	}
	sampleInk, err := newRefSampler(lineart, canvasBox, sampleScale)
	if err != nil {
		return GuidedPathsReport{}, nil, err
	}
	samplePaint, err := newRefSampler(painting, canvasBox, sampleScale)
	if err != nil {
		return GuidedPathsReport{}, nil, err
	}
	if opts.FocusMask != nil && (opts.FocusMask.W != reference.W || opts.FocusMask.H != reference.H) {
		return GuidedPathsReport{}, nil, errors.New("The focus mask size must match the guide images")
	}
	for name := range guides {
		if strings.TrimSpace(name) == "" {
			return GuidedPathsReport{}, nil, errors.New("Each guide needs a name")
		}
	}
	selected := func(x, y float64) bool {
		if !(left <= x && x < right && top <= y && y < bottom) {
			return false
		}
		if opts.FocusMask == nil {
			return true
		}
		px := int((x - left) * float64(sampleScale))
		py := int((y - top) * float64(sampleScale))
		return opts.FocusMask.Pix[py*opts.FocusMask.W+px] > 0
	}

	names := make([]string, 0, len(guides))
	for k := range guides {
		names = append(names, k)
	}
	sort.Strings(names)

	overlayImg := Blend(painting, NewRGB(painting.W, painting.H, MustColor("#3a3430")), 0.54)
	output := make(map[string]GuidedPathEntry, len(guides))
	for _, name := range names {
		guide := guides[name]
		fit, err := ProbePath(reference, canvasBox, sampleScale, guide, 3.0, 1.8, ProbePathOptions{})
		if err != nil {
			return GuidedPathsReport{}, nil, err
		}
		pts := fit.SuggestedCanvasXY
		var lineartOnly [][2]int
		var runs []PathStageRun
		for si := 0; si+1 < len(pts); si++ {
			start, end := pts[si], pts[si+1]
			dx, dy := end[0]-start[0], end[1]-start[1]
			length := math.Hypot(dx, dy)
			normal := [2]float64{-dy / length, dx / length}
			count := int(math.Ceil(length))
			ptAt := func(t float64) [2]float64 { return [2]float64{start[0] + dx*t, start[1] + dy*t} }
			classify := func(i int) string {
				p := ptAt((float64(i) + 0.5) / float64(count))
				if !selected(p[0], p[1]) {
					return "outside_focus"
				}
				for _, rs := range references {
					c, ok := flankContrast(rs, p[0], p[1], normal[0]*1.8, normal[1]*1.8)
					if !ok {
						return "missing_context"
					}
					if c < LineMinContrast {
						return "unconfirmed_reference"
					}
				}
				ink, inkPos := drawingInkSupport(sampleInk, p, normal, 1.8, sampleScale, selected)
				paint, _ := drawingInkSupport(samplePaint, p, normal, 1.8, sampleScale, selected)
				if ink == nil || paint == nil {
					return "missing_context"
				}
				if *ink && !*paint && opts.LineartOnlySamples != nil {
					lineartOnly = append(lineartOnly, [2]int{
						int(math.Floor(inkPos[0] * float64(sampleScale))),
						int(math.Floor(inkPos[1] * float64(sampleScale))),
					})
				}
				switch {
				case *ink && *paint:
					return "both"
				case !*ink && !*paint:
					return "missing"
				case *ink && !*paint:
					return "lineart_only"
				default:
					return "painting_only"
				}
			}
			first := 0
			for first < count {
				st := classify(first)
				last := first + 1
				for last < count && classify(last) == st {
					last++
				}
				pA := ptAt(float64(first) / float64(count))
				pB := ptAt(float64(last) / float64(count))
				a := [2]float64{RoundN(pA[0], 3), RoundN(pA[1], 3)}
				b := [2]float64{RoundN(pB[0], 3), RoundN(pB[1], 3)}
				if first == 0 && len(runs) > 0 && runs[len(runs)-1].State == st {
					runs[len(runs)-1].CanvasXY = append(runs[len(runs)-1].CanvasXY, b)
					runs[len(runs)-1].Samples += last - first
				} else {
					runs = append(runs, PathStageRun{State: st, CanvasXY: [][2]float64{a, b}, Samples: last - first})
				}
				first = last
			}
		}
		if opts.LineartOnlySamples != nil {
			seen := make(map[[2]int]bool, len(lineartOnly))
			unique := make([][2]int, 0, len(lineartOnly))
			for _, pt := range lineartOnly {
				if !seen[pt] {
					seen[pt] = true
					unique = append(unique, pt)
				}
			}
			cnt := min(len(unique), 16)
			picked := make([][2]int, cnt)
			for i := 0; i < cnt; i++ {
				picked[i] = unique[((2*i+1)*len(unique))/(2*cnt)]
			}
			opts.LineartOnlySamples[name] = picked
		}
		counts := make(map[string]int)
		for _, r := range runs {
			counts[r.State] += r.Samples
			if hexColor, ok := PathStageColors[r.State]; ok {
				pixPts := make([][2]float64, len(r.CanvasXY))
				for i, p := range r.CanvasXY {
					pixPts[i] = [2]float64{(p[0] - left) * float64(sampleScale), (p[1] - top) * float64(sampleScale)}
				}
				DrawPolyline(overlayImg, pixPts, MustColor(hexColor), max(2, sampleScale))
			}
		}
		output[name] = GuidedPathEntry{
			GuideCanvasXY:     guide,
			SuggestedCanvasXY: pts,
			Runs:              runs,
			SampleCounts:      counts,
		}
	}
	return GuidedPathsReport{
		ReferenceCount:             len(references),
		DrawingMatchRadiusCanvasPx: 1,
		FlankDistanceCanvasPx:      1.8,
		MinContrastLuminance:       LineMinContrast,
		Colors:                     PathStageColors,
		Paths:                      output,
	}, overlayImg, nil
}

// ---------------------------------------------------------------------------
// Directional dark-line detection & matching.

// SupportedArea builds a mask excluding margin pixels on every border.
func SupportedArea(w, h, margin int) *Gray {
	interior := NewGray(w, h)
	if w > margin*2 && h > margin*2 {
		interior.Fill(Box{margin, margin, w - margin, h - margin}, 255)
	}
	return interior
}

func lineResponse(img *Gray, tx, ty, flankDistance float64) *Gray {
	nx, ny := -ty*flankDistance, tx*flankDistance
	flanks := Darker(OffsetGray(img, nx, ny), OffsetGray(img, -nx, -ny))
	contrast := Subtract(flanks, img)
	dx, dy := tx*LineTangentDistance, ty*LineTangentDistance
	return Darker(contrast, Darker(OffsetGray(contrast, dx, dy), OffsetGray(contrast, -dx, -dy)))
}

// DirectionalLines detects continuous dark lines in 8 orientations (0..157.5°),
// parallelized across orientations.
func DirectionalLines(img *RGB, centerline bool) [8]*Gray {
	gray := img.L()
	type scaleSpec struct {
		blurred *Gray
		flank   float64
	}
	var scales []scaleSpec
	if centerline {
		scales = make([]scaleSpec, len(LineCenterlineScales))
		for i, sc := range LineCenterlineScales {
			scales[i] = scaleSpec{blurred: gray.GaussianBlur(sc[0]), flank: sc[1]}
		}
	} else {
		scales = []scaleSpec{{blurred: gray.GaussianBlur(LineSmoothing), flank: LineFlankDistance}}
	}
	margin := LineMargin
	if centerline {
		margin = LineCenterlineMargin
	}
	interior := SupportedArea(gray.W, gray.H, margin)

	var masks [8]*Gray
	parallelEach(8, func(idx int) {
		angle := LineDirections[idx] * math.Pi / 180.0
		tx, ty := math.Cos(angle), math.Sin(angle)
		coherent := lineResponse(scales[0].blurred, tx, ty, scales[0].flank)
		for _, sc := range scales[1:] {
			coherent = Lighter(coherent, lineResponse(sc.blurred, tx, ty, sc.flank))
		}
		detected := coherent.Threshold(LineMinContrast)
		if centerline {
			nx, ny := -ty, tx
			rises := Subtract(coherent, OffsetGray(coherent, nx, ny)).Point(func(v uint8) uint8 {
				if v != 0 {
					return 255
				}
				return 0
			})
			falls := Subtract(OffsetGray(coherent, -nx, -ny), coherent).Point(func(v uint8) uint8 {
				if v != 0 {
					return 0
				}
				return 255
			})
			detected = Darker(detected, Darker(rises, falls))
		}
		masks[idx] = Darker(detected, interior)
	})
	return masks
}

// UnionMasks returns pixel-wise maximum across masks.
func UnionMasks(masks []*Gray) *Gray {
	res := NewGray(masks[0].W, masks[0].H)
	for _, m := range masks {
		for i, v := range m.Pix {
			if v > res.Pix[i] {
				res.Pix[i] = v
			}
		}
	}
	return res
}

// SquareNeighborhood expands a binary mask by a Chebyshev radius.
func SquareNeighborhood(mask *Gray, radius int) *Gray {
	if radius == 0 {
		return mask
	}
	if radius <= LineMatchRadius {
		return mask.MaxFilter(2*radius + 1)
	}
	cur := mask
	for axis := 0; axis < 2; axis++ {
		expanded := 0
		for expanded < radius {
			step := min(radius-expanded, expanded+1)
			var dx, dy float64
			if axis == 0 {
				dx = float64(step)
			} else {
				dy = float64(step)
			}
			cur = UnionMasks([]*Gray{cur, OffsetGray(cur, dx, dy), OffsetGray(cur, -dx, -dy)})
			expanded += step
		}
	}
	return cur
}

// MatchedMasks matches each directional mask in source against adjacent directions in target within radius.
func MatchedMasks(source, target [8]*Gray, radius int) [8]*Gray {
	var near [8]*Gray
	if radius > 0 {
		parallelEach(8, func(i int) {
			near[i] = SquareNeighborhood(target[i], radius)
		})
	} else {
		near = target
	}
	var out [8]*Gray
	for i := 0; i < 8; i++ {
		u := UnionMasks([]*Gray{near[(i+7)%8], near[i], near[(i+1)%8]})
		out[i] = Darker(source[i], u)
	}
	return out
}

// LineDetailSettings builds the settings metadata map for line detail reports.
func LineDetailSettings(radius int, centerline bool) map[string]any {
	res := map[string]any{
		"directions_clockwise_deg": LineDirections,
		"direction_tolerance_deg":  22.5,
		"match_radius_px":          radius,
		"flank_distance_px":        LineFlankDistance,
		"continuity_span_px":       LineTangentDistance * 2,
		"smoothing_radius_px":      LineSmoothing,
		"min_contrast_luminance":   LineMinContrast,
		"excluded_border_px":       LineMargin,
	}
	if centerline {
		delete(res, "flank_distance_px")
		delete(res, "smoothing_radius_px")
		res["measurement"] = "centerline"
		res["excluded_border_px"] = LineCenterlineMargin
		res["smoothing_and_flank_px"] = LineCenterlineScales
	}
	return res
}

// CompareLineMasks compares 8-direction reference and draft masks.
func CompareLineMasks(
	reference, draft [8]*Gray,
	radius int,
	opts LineCompareOptions,
) (func(box Box, selection *Gray) LineRegionMeasurement, LineCompareMasks) {
	if opts.MatchSelection != nil {
		for i := 0; i < 8; i++ {
			reference[i] = Darker(reference[i], opts.MatchSelection)
			draft[i] = Darker(draft[i], opts.MatchSelection)
		}
		if opts.SupportingReference != nil {
			sup := *opts.SupportingReference
			for i := 0; i < 8; i++ {
				sup[i] = Darker(sup[i], opts.MatchSelection)
			}
			opts.SupportingReference = &sup
		}
	}

	draftRef := reference
	var agreement map[string]*Gray
	if opts.SupportingReference != nil {
		sup := *opts.SupportingReference
		shared := MatchedMasks(reference, sup, radius)
		sharedSup := MatchedMasks(sup, reference, radius)
		refAll := UnionMasks(reference[:])
		sharedAll := UnionMasks(shared[:])
		supAll := UnionMasks(sup[:])
		sharedSupAll := UnionMasks(sharedSup[:])
		agreement = map[string]*Gray{
			"confirmed_primary": sharedAll,
			"primary_only":      Subtract(refAll, sharedAll),
			"supporting_only":   Subtract(supAll, sharedSupAll),
		}
		for i := 0; i < 8; i++ {
			draftRef[i] = Lighter(reference[i], sup[i])
		}
		reference = shared
	}

	refMatch := MatchedMasks(reference, draft, radius)
	draftMatch := MatchedMasks(draft, draftRef, radius)
	refLines := UnionMasks(reference[:])
	draftLines := UnionMasks(draft[:])
	missing := Subtract(refLines, UnionMasks(refMatch[:]))
	extra := Subtract(draftLines, UnionMasks(draftMatch[:]))

	masks := LineCompareMasks{ReferenceUnmatched: missing, DraftUnmatched: extra}
	if opts.NearbyRadius > 0 {
		placement := make(map[string]*Gray, 4)
		refNearby := Darker(missing, UnionMasks(matchedSlice(MatchedMasks(reference, draft, opts.NearbyRadius))))
		placement["reference_matched_nearby"] = refNearby
		placement["reference_unmatched_nearby"] = Subtract(missing, refNearby)
		draftNearby := Darker(extra, UnionMasks(matchedSlice(MatchedMasks(draft, draftRef, opts.NearbyRadius))))
		placement["draft_matched_nearby"] = draftNearby
		placement["draft_unmatched_nearby"] = Subtract(extra, draftNearby)
		masks.Placement = placement
	}

	type dirMasks struct {
		ref, cand, missed, added *Gray
	}
	var byDir [8]dirMasks
	for i := 0; i < 8; i++ {
		byDir[i] = dirMasks{
			ref:    reference[i],
			cand:   draft[i],
			missed: Subtract(reference[i], refMatch[i]),
			added:  Subtract(draft[i], draftMatch[i]),
		}
	}

	measure := func(box Box, selection *Gray) LineRegionMeasurement {
		var selCrop *Gray
		if selection != nil {
			selCrop = selection.Crop(box)
		}
		pixels := func(m *Gray) int {
			c := m.Crop(box)
			if selCrop != nil {
				c = Darker(c, selCrop)
			}
			return c.Count()
		}
		dirs := make([]LineDirectionCount, 8)
		for i, d := range byDir {
			dirs[i] = LineDirectionCount{
				DirectionDeg:             LineDirections[i],
				ReferencePixels:          pixels(d.ref),
				DraftPixels:              pixels(d.cand),
				ReferenceUnmatchedPixels: pixels(d.missed),
				DraftUnmatchedPixels:     pixels(d.added),
			}
		}
		res := LineRegionMeasurement{
			BoxXYXY:                  box,
			ReferencePixels:          pixels(refLines),
			DraftPixels:              pixels(draftLines),
			ReferenceUnmatchedPixels: pixels(missing),
			DraftUnmatchedPixels:     pixels(extra),
			Directions:               dirs,
		}
		if agreement != nil {
			res.ReferenceAgreement = map[string]int{
				"confirmed_primary_pixels": pixels(agreement["confirmed_primary"]),
				"primary_only_pixels":      pixels(agreement["primary_only"]),
				"supporting_only_pixels":   pixels(agreement["supporting_only"]),
			}
		}
		return res
	}
	return measure, masks
}

func matchedSlice(a [8]*Gray) []*Gray { return a[:] }

// ComparePaintStages partitions unmatched reference pixels between lineart and painting stages.
func ComparePaintStages(lineart, painting LineCompareMasks) map[string]*Gray {
	lm := lineart.ReferenceUnmatched
	pm := painting.ReferenceUnmatched
	return map[string]*Gray{
		"unmatched_in_both":        Darker(lm, pm),
		"matched_only_in_lineart":  Subtract(pm, lm),
		"matched_only_in_painting": Subtract(lm, pm),
	}
}
