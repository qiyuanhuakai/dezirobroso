package refdiag

import (
	"errors"
	"math"
)

// StyleBands holds multi-scale luminance decomposition bands for one image.
type StyleBands struct {
	Value        *Gray
	CoarseValue  *Gray
	FineContrast *Gray
	MidContrast  *Gray
	DarkDetail   *Gray
}

// StyleSampleMetrics holds per-region tonal and contrast metrics for one image.
type StyleSampleMetrics struct {
	MedianRGB          [3]int  `json:"median_rgb"`
	ValueP10P50P90     [3]int  `json:"value_p10_p50_p90"`
	FineContrastMean   float64 `json:"fine_contrast_mean"`
	MidContrastMean    float64 `json:"mid_contrast_mean"`
	DarkDetailCoverage float64 `json:"dark_detail_coverage"`
}

// CoarseValueDiff compares coarse luminance between a candidate and reference.
type CoarseValueDiff struct {
	MeanSignedDelta   float64 `json:"mean_signed_delta"`
	MeanAbsoluteDelta float64 `json:"mean_absolute_delta"`
	CenteredRMSDelta  float64 `json:"centered_rms_delta"`
}

// StyleRegionEntry holds style measurements for reference, draft, optional baseline, and coarse diffs.
type StyleRegionEntry struct {
	BoxXYXY                Box                        `json:"box_xyxy"`
	Reference              StyleSampleMetrics         `json:"reference"`
	Draft                  StyleSampleMetrics         `json:"draft"`
	Baseline               *StyleSampleMetrics        `json:"baseline,omitempty"`
	CoarseValueDifferences map[string]CoarseValueDiff `json:"coarse_value_differences"`
	Preview                *HotspotPreviewInfo        `json:"preview,omitempty"`
}

// StyleReport is returned by CompareStyleSamples and DiagnoseStyleRegion.
type StyleReport struct {
	Settings map[string]any              `json:"settings"`
	Regions  map[string]StyleRegionEntry `json:"regions"`
}

// LuminanceBands decomposes an RGB image into fine, broad, and coarse luminance bands.
func LuminanceBands(img *RGB, sampleScale int) StyleBands {
	if sampleScale <= 0 {
		sampleScale = 1
	}
	lum := img.L()
	fine := lum.GaussianBlur(float64(sampleScale))
	broad := lum.GaussianBlur(float64(4 * sampleScale))
	coarse := lum.GaussianBlur(float64(12 * sampleScale))
	return StyleBands{
		Value:        broad,
		CoarseValue:  coarse,
		FineContrast: Difference(lum, fine),
		MidContrast:  Difference(fine, broad),
		DarkDetail:   Subtract(fine, lum),
	}
}

func histMedian(h [256]int, total int) int {
	half := total / 2
	sum := 0
	for i := 0; i < 256; i++ {
		sum += h[i]
		if sum > half {
			return i
		}
	}
	return 0
}

func histMean(h [256]int, total int) float64 {
	if total == 0 {
		return 0
	}
	var sum float64
	for i, c := range h {
		sum += float64(i * c)
	}
	return sum / float64(total)
}

func histMeanSq(h [256]int, total int) float64 {
	if total == 0 {
		return 0
	}
	var sum float64
	for i, c := range h {
		sum += float64(i*i) * float64(c)
	}
	return sum / float64(total)
}

// MeasureStyleSample computes value, local contrast, and dark detail for one box.
func MeasureStyleSample(img *RGB, bands StyleBands, box Box) (StyleSampleMetrics, error) {
	valHist := bands.Value.Crop(box).Histogram()
	size := box.W() * box.H()
	if size <= 0 {
		return StyleSampleMetrics{}, errors.New("Material sample needs at least one pixel")
	}
	pct := func(q float64) int {
		target := q * float64(size)
		count := 0
		for v, px := range valHist {
			count += px
			if float64(count) >= target {
				return v
			}
		}
		return 255
	}
	cropRGB := img.Crop(box)
	var rgbHist [3][256]int
	for i := 0; i < len(cropRGB.Pix); i += 3 {
		rgbHist[0][cropRGB.Pix[i]]++
		rgbHist[1][cropRGB.Pix[i+1]]++
		rgbHist[2][cropRGB.Pix[i+2]]++
	}
	darkHist := bands.DarkDetail.Crop(box).Histogram()
	darkCount := 0
	for i := 6; i < 256; i++ {
		darkCount += darkHist[i]
	}
	fineHist := bands.FineContrast.Crop(box).Histogram()
	midHist := bands.MidContrast.Crop(box).Histogram()
	return StyleSampleMetrics{
		MedianRGB:          [3]int{histMedian(rgbHist[0], size), histMedian(rgbHist[1], size), histMedian(rgbHist[2], size)},
		ValueP10P50P90:     [3]int{pct(0.1), pct(0.5), pct(0.9)},
		FineContrastMean:   RoundN(histMean(fineHist, size), 3),
		MidContrastMean:    RoundN(histMean(midHist, size), 3),
		DarkDetailCoverage: RoundN(float64(darkCount)/float64(size), 4),
	}, nil
}

// CompareCoarseValue computes signed, absolute, and centered RMS luminance differences.
func CompareCoarseValue(reference, candidate *Gray, box Box) CoarseValueDiff {
	ref := reference.Crop(box)
	samp := candidate.Crop(box)
	size := box.W() * box.H()
	bHist := Subtract(samp, ref).Histogram()
	dHist := Subtract(ref, samp).Histogram()
	bMean := histMean(bHist, size)
	dMean := histMean(dHist, size)
	bias := bMean - dMean
	meanSq := histMeanSq(bHist, size) + histMeanSq(dHist, size)
	return CoarseValueDiff{
		MeanSignedDelta:   RoundN(bias, 3),
		MeanAbsoluteDelta: RoundN(bMean+dMean, 3),
		CenteredRMSDelta:  RoundN(math.Sqrt(max(0, meanSq-bias*bias)), 3),
	}
}

// CompareStyleSamples compares regional material style metrics across reference, draft, and optional baseline.
func CompareStyleSamples(regions map[string]Box, reference, draft, baseline *RGB, sampleScale int) (StyleReport, error) {
	if sampleScale <= 0 {
		sampleScale = 1
	}
	refBands := LuminanceBands(reference, sampleScale)
	draftBands := LuminanceBands(draft, sampleScale)
	var baseBands StyleBands
	if baseline != nil {
		baseBands = LuminanceBands(baseline, sampleScale)
	}
	out := make(map[string]StyleRegionEntry, len(regions))
	for name, box := range regions {
		rm, err := MeasureStyleSample(reference, refBands, box)
		if err != nil {
			return StyleReport{}, err
		}
		dm, err := MeasureStyleSample(draft, draftBands, box)
		if err != nil {
			return StyleReport{}, err
		}
		diffs := map[string]CoarseValueDiff{
			"draft": CompareCoarseValue(refBands.CoarseValue, draftBands.CoarseValue, box),
		}
		var bmPtr *StyleSampleMetrics
		if baseline != nil {
			bm, err := MeasureStyleSample(baseline, baseBands, box)
			if err != nil {
				return StyleReport{}, err
			}
			bmPtr = &bm
			diffs["baseline"] = CompareCoarseValue(refBands.CoarseValue, baseBands.CoarseValue, box)
		}
		out[name] = StyleRegionEntry{
			BoxXYXY:                box,
			Reference:              rm,
			Draft:                  dm,
			Baseline:               bmPtr,
			CoarseValueDifferences: diffs,
		}
	}
	return StyleReport{
		Settings: map[string]any{
			"fine_blur_px":                     1,
			"broad_blur_px":                    4,
			"coarse_blur_px":                   12,
			"dark_detail_threshold_luminance":  6,
		},
		Regions: out,
	}, nil
}

// DiagnoseStyleRegion compares material areas at the aligned reference's sampling scale
// and reports boxes in canvas coordinates.
func DiagnoseStyleRegion(
	reference, draft *RGB,
	canvasBox Box,
	regions map[string]Box,
	baseline *RGB,
	sampleScale int,
) (StyleReport, error) {
	if sampleScale == 0 {
		sampleScale = 1
	}
	if err := ValidateSampleScale(sampleScale); err != nil {
		return StyleReport{}, err
	}
	if draft.W%sampleScale != 0 || draft.H%sampleScale != 0 {
		return StyleReport{}, errors.New("The draft size must be divisible by sample_scale")
	}
	if err := ValidateBox(canvasBox, "reference canvas box", draft.W/sampleScale, draft.H/sampleScale); err != nil {
		return StyleReport{}, err
	}
	if reference.W != canvasBox.W()*sampleScale || reference.H != canvasBox.H()*sampleScale {
		return StyleReport{}, errors.New("The aligned reference size must match its canvas box times sample_scale")
	}
	if baseline != nil && (baseline.W != draft.W || baseline.H != draft.H) {
		return StyleReport{}, errors.New("The baseline needs the same canvas and sampling scale as the draft")
	}
	frame := Box{
		canvasBox[0] * sampleScale, canvasBox[1] * sampleScale,
		canvasBox[2] * sampleScale, canvasBox[3] * sampleScale,
	}
	local := make(map[string]Box, len(regions))
	for name, box := range regions {
		at := Box{
			(box[0] - canvasBox[0]) * sampleScale,
			(box[1] - canvasBox[1]) * sampleScale,
			(box[2] - canvasBox[0]) * sampleScale,
			(box[3] - canvasBox[1]) * sampleScale,
		}
		if err := ValidateBox(at, name, reference.W, reference.H); err != nil {
			return StyleReport{}, err
		}
		local[name] = at
	}
	var baseCrop *RGB
	if baseline != nil {
		baseCrop = baseline.Crop(frame)
	}
	res, err := CompareStyleSamples(local, reference, draft.Crop(frame), baseCrop, sampleScale)
	if err != nil {
		return StyleReport{}, err
	}
	res.Settings["sample_px_per_canvas_px"] = sampleScale
	for name, entry := range res.Regions {
		entry.BoxXYXY = regions[name]
		res.Regions[name] = entry
	}
	return res, nil
}
