package refdiag

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	EditErrorOverlayName = "edit-error-changes.png"
	LineDetailOverlayName = "line-detail.png"
	HotspotLinkLimit     = 3
	SamplesPerHotspot    = 3

	lowerErrorLabel  = uint8(1)
	higherErrorLabel = uint8(2)
)

var (
	ChangeOverlays = map[string]string{
		"contours":            "contour-changes.png",
		"interior_appearance": "appearance-changes.png",
	}
	ChangeColors = map[string]string{
		"resolved":   "#31dbca",
		"introduced": "#ff537b",
	}
	EditErrorColors = map[string]string{
		"lower_error":  "#31dbca",
		"higher_error": "#ff537b",
	}
	EditScopePreviews = map[string]string{
		"inside_focus":  "edit-inside-focus.png",
		"outside_focus": "edit-outside-focus.png",
	}
)

// ---------------------------------------------------------------------------
// Core types for DiagnoseReference & DiagnoseLineRegion.

// HotspotPreviewInfo records the file and crop geometry of a saved preview strip.
type HotspotPreviewInfo struct {
	File        string `json:"file"`
	CropBoxXYXY Box    `json:"crop_box_xyxy"`
	Scale       int    `json:"scale,omitempty"`
}

// ContourMetrics summarizes unmatched edge pixels inside a region.
type ContourMetrics struct {
	ReferencePixels             int      `json:"reference_pixels"`
	DraftPixels                 int      `json:"draft_pixels"`
	ReferenceUnmatchedPixels    int      `json:"reference_unmatched_pixels"`
	DraftUnmatchedPixels        int      `json:"draft_unmatched_pixels"`
	ReferenceUnmatchedBounds    *Box     `json:"reference_unmatched_bounds_xyxy"`
	DraftUnmatchedBounds        *Box     `json:"draft_unmatched_bounds_xyxy"`
	ReferenceEdgeRecall         *float64 `json:"reference_edge_recall"`
	DraftEdgePrecision          *float64 `json:"draft_edge_precision"`
}

// AppearanceMetrics summarizes interior RGB differences inside a region.
type AppearanceMetrics struct {
	InteriorPixels             int         `json:"interior_pixels"`
	InteriorMeanRGBAbsError    *float64    `json:"interior_mean_rgb_absolute_error"`
	InteriorColorErrorPixels   int         `json:"interior_color_error_pixels"`
	InteriorColorErrorBounds   *Box        `json:"interior_color_error_bounds_xyxy"`
	DraftMinusRefRGBOnErrors   *[3]float64 `json:"draft_minus_reference_rgb_on_color_errors"`
}

// RegionMeasurement holds contour and appearance diagnostics for one box.
type RegionMeasurement struct {
	BoxXYXY              Box                 `json:"box_xyxy"`
	MeanRGBAbsoluteError *float64            `json:"mean_rgb_absolute_error"`
	Contours             ContourMetrics      `json:"contours"`
	Appearance           AppearanceMetrics   `json:"appearance"`
	Preview              *HotspotPreviewInfo `json:"preview,omitempty"`
	ProjectSamples       map[string][]any    `json:"project_samples,omitempty"`
}

// DifferenceMasks holds full-canvas binary masks from DifferenceMaps.
type DifferenceMasks struct {
	ReferenceUnmatched *Gray
	DraftUnmatched     *Gray
	InteriorColorError *Gray
	Interior           *Gray
}

// ColorProbeSpec defines a swatch region check.
type ColorProbeSpec struct {
	BoxXYXY         Box    `json:"box_xyxy"`
	SwatchRGB       [3]int `json:"swatch_rgb"`
	MaxChannelDelta int    `json:"max_channel_delta"`
}

// SwatchMaskSummary holds overlap and bounds between reference and candidate swatch masks.
type SwatchMaskSummary struct {
	ReferenceMatchPixels int      `json:"reference_match_pixels"`
	CandidateMatchPixels int      `json:"candidate_match_pixels"`
	SharedMatchPixels    int      `json:"shared_match_pixels"`
	MatchIoU             *float64 `json:"match_iou"`
	MissingMatchPixels   int      `json:"missing_match_pixels"`
	ExtraMatchPixels     int      `json:"extra_match_pixels"`
	MissingBoundsXYXY    *Box     `json:"missing_bounds_xyxy"`
	ExtraBoundsXYXY      *Box     `json:"extra_bounds_xyxy"`
}

// ColorProbeMeasurement extends SwatchMaskSummary with contour proximity and RGB means.
type ColorProbeMeasurement struct {
	SwatchMaskSummary
	ReferenceMatchPixelsNearContours     int         `json:"reference_match_pixels_near_contours"`
	CandidateMatchPixelsNearContours     int         `json:"candidate_match_pixels_near_contours"`
	ReferenceMeanRGB                     *[3]float64 `json:"reference_mean_rgb"`
	CandidateMeanRGBAtReferenceMatches   *[3]float64 `json:"candidate_mean_rgb_at_reference_matches"`
	CandidateMinusRefRGBAtRefMatches     *[3]float64 `json:"candidate_minus_reference_rgb_at_reference_matches"`
	MeanRGBAbsErrorAtReferenceMatches    *float64    `json:"mean_rgb_absolute_error_at_reference_matches"`
}

// ColorProbeResult holds probe settings and draft/baseline measurements.
type ColorProbeResult struct {
	BoxXYXY            Box                    `json:"box_xyxy"`
	SwatchRGB          [3]int                 `json:"swatch_rgb"`
	MaxChannelDelta    int                    `json:"max_channel_delta"`
	Draft              ColorProbeMeasurement  `json:"draft"`
	Baseline           *ColorProbeMeasurement `json:"baseline,omitempty"`
	DraftMinusBaseline map[string]*float64    `json:"draft_minus_baseline,omitempty"`
	Preview            *HotspotPreviewInfo    `json:"preview,omitempty"`
	ProjectSamples     map[string][]any       `json:"project_samples,omitempty"`
}

// MetricChange tracks baseline, draft, and draft-baseline delta.
type MetricChange struct {
	Baseline *float64 `json:"baseline"`
	Draft    *float64 `json:"draft"`
	Delta    *float64 `json:"delta"`
}

// FootprintMeasurement summarizes RGB error change over a changed-pixel footprint.
type FootprintMeasurement struct {
	MeanRGBAbsoluteError MetricChange `json:"mean_rgb_absolute_error"`
	LowerError           int          `json:"lower_error"`
	HigherError          int          `json:"higher_error"`
	EqualError           int          `json:"equal_error"`
}

// EditScopeEntry extends FootprintMeasurement with changed count and bounds.
type EditScopeEntry struct {
	ChangedRGBAPixels int  `json:"changed_rgba_pixels"`
	BoundsXYXY        *Box `json:"bounds_xyxy"`
	FootprintMeasurement
}

// PreviewEvidence holds verified observation.json identity and change bounds.
type PreviewEvidence struct {
	Observation           FileRecord            `json:"observation"`
	RenderProfile         string                `json:"render_profile"`
	Base                  map[string]any        `json:"base"`
	CandidateDigest       string                `json:"candidate_digest"`
	BaselineRenderDigest  string                `json:"baseline_render_digest"`
	CandidateRenderDigest string                `json:"candidate_render_digest"`
	ChangedRGBAPixels     int                   `json:"changed_rgba_pixels"`
	BoundsXYXY            *Box                  `json:"bounds_xyxy"`
	EditFootprint         *FootprintMeasurement `json:"edit_footprint,omitempty"`
}

// ---------------------------------------------------------------------------
// Core image difference helpers.

// EdgeMask detects edges using 3x3 morphological gradient thresholded at threshold.
func EdgeMask(img *RGB, threshold int) *Gray {
	lum := img.L()
	return Subtract(lum.MaxFilter(3), lum.MinFilter(3)).Threshold(threshold)
}

// OverlayImage blends a dimmed grayscale draft with colored binary mask highlights.
func OverlayImage(draft *RGB, highlights []OverlayHighlight) *RGB {
	grayRGB := GrayToRGB(draft.L())
	preview := Blend(NewRGB(draft.W, draft.H, MustColor("#202028")), grayRGB, 0.55)
	full := Box{0, 0, draft.W, draft.H}
	for _, h := range highlights {
		preview.PasteColor(h.Color, full, h.Mask)
	}
	return preview
}

// OverlayHighlight pairs an RGB highlight color with a full-size L mask.
type OverlayHighlight struct {
	Color [3]uint8
	Mask  *Gray
}

// TileBoxes partitions box into cellSize x cellSize tiles in row-major order.
func TileBoxes(box Box, cellSize int) []Box {
	var out []Box
	for y := box[1]; y < box[3]; y += cellSize {
		for x := box[0]; x < box[2]; x += cellSize {
			out = append(out, Box{x, y, min(x+cellSize, box[2]), min(y+cellSize, box[3])})
		}
	}
	return out
}

// DifferenceMaps computes contour and interior appearance error masks and a zero-allocation regional measurer.
func DifferenceMaps(
	reference, draft *RGB,
	edgeThreshold, radius, colorThreshold int,
) (func(box Box, selection *Gray) RegionMeasurement, DifferenceMasks) {
	w, h := reference.W, reference.H
	n := w * h
	refEdges := EdgeMask(reference, edgeThreshold)
	draftEdges := EdgeMask(draft, edgeThreshold)
	ksize := radius*2 + 1
	nearRef := refEdges.MaxFilter(ksize)
	nearDraft := draftEdges.MaxFilter(ksize)

	// Fuse missing, extra, interior, and colorErr into a single pass with zero extra intermediates.
	missing := NewGray(w, h)
	extra := NewGray(w, h)
	interior := NewGray(w, h)
	colorErr := NewGray(w, h)
	refE, drfE := refEdges.Pix, draftEdges.Pix
	nRef, nDrf := nearRef.Pix, nearDraft.Pix
	rPix, dPix := reference.Pix, draft.Pix
	missP, extraP, intP, colP := missing.Pix, extra.Pix, interior.Pix, colorErr.Pix
	for i := 0; i < n; i++ {
		re, de := refE[i], drfE[i]
		nr, nd := nRef[i], nDrf[i]
		if re > nd {
			missP[i] = re - nd
		}
		if de > nr {
			extraP[i] = de - nr
		}
		near := nr
		if nd > near {
			near = nd
		}
		iv := 255 - near
		intP[i] = iv
		if iv != 0 {
			o := i * 3
			dr := int(rPix[o]) - int(dPix[o])
			if dr < 0 {
				dr = -dr
			}
			dg := int(rPix[o+1]) - int(dPix[o+1])
			if dg < 0 {
				dg = -dg
			}
			db := int(rPix[o+2]) - int(dPix[o+2])
			if db < 0 {
				db = -db
			}
			mx := max(dr, max(dg, db))
			if mx >= colorThreshold {
				colP[i] = iv
			}
		}
	}

	measure := func(box Box, selection *Gray) RegionMeasurement {
		var selP []uint8
		if selection != nil {
			selP = selection.Pix
		}
		var refCnt, draftCnt, missCnt, extraCnt, intCnt, colCnt, samplePx int
		var allDeltaSum, intDeltaSum int64
		var refColR, refColG, refColB, drfColR, drfColG, drfColB int64
		mx0, my0, mx1, my1 := w, h, -1, -1
		ex0, ey0, ex1, ey1 := w, h, -1, -1
		cx0, cy0, cx1, cy1 := w, h, -1, -1

		for y := box[1]; y < box[3]; y++ {
			row := y * w
			for x := box[0]; x < box[2]; x++ {
				i := row + x
				if selP != nil && selP[i] == 0 {
					continue
				}
				samplePx++
				o := i * 3
				r0, r1, r2 := int(rPix[o]), int(rPix[o+1]), int(rPix[o+2])
				d0, d1, d2 := int(dPix[o]), int(dPix[o+1]), int(dPix[o+2])
				dr := r0 - d0
				if dr < 0 {
					dr = -dr
				}
				dg := r1 - d1
				if dg < 0 {
					dg = -dg
				}
				db := r2 - d2
				if db < 0 {
					db = -db
				}
				dsum := int64(dr + dg + db)
				allDeltaSum += dsum

				if refE[i] == 255 {
					refCnt++
				}
				if drfE[i] == 255 {
					draftCnt++
				}
				if missP[i] == 255 {
					missCnt++
					if x < mx0 {
						mx0 = x
					}
					if x > mx1 {
						mx1 = x
					}
					if y < my0 {
						my0 = y
					}
					if y > my1 {
						my1 = y
					}
				}
				if extraP[i] == 255 {
					extraCnt++
					if x < ex0 {
						ex0 = x
					}
					if x > ex1 {
						ex1 = x
					}
					if y < ey0 {
						ey0 = y
					}
					if y > ey1 {
						ey1 = y
					}
				}
				if intP[i] == 255 {
					intCnt++
					intDeltaSum += dsum
				}
				if colP[i] == 255 {
					colCnt++
					refColR += int64(r0)
					refColG += int64(r1)
					refColB += int64(r2)
					drfColR += int64(d0)
					drfColG += int64(d1)
					drfColB += int64(d2)
					if x < cx0 {
						cx0 = x
					}
					if x > cx1 {
						cx1 = x
					}
					if y < cy0 {
						cy0 = y
					}
					if y > cy1 {
						cy1 = y
					}
				}
			}
		}

		makeBounds := func(x0, y0, x1, y1 int) *Box {
			if x1 < 0 {
				return nil
			}
			b := Box{x0, y0, x1 + 1, y1 + 1}
			return &b
		}

		var meanAbsErr *float64
		if samplePx > 0 {
			v := RoundN(float64(allDeltaSum)/float64(samplePx*3), 3)
			meanAbsErr = &v
		}
		var recallPtr, precPtr *float64
		if refCnt > 0 {
			v := RoundN(1.0-float64(missCnt)/float64(refCnt), 4)
			recallPtr = &v
		}
		if draftCnt > 0 {
			v := RoundN(1.0-float64(extraCnt)/float64(draftCnt), 4)
			precPtr = &v
		}
		var intMeanPtr *float64
		if intCnt > 0 {
			v := RoundN(float64(intDeltaSum)/float64(intCnt*3), 3)
			intMeanPtr = &v
		}
		var diffMeanPtr *[3]float64
		if colCnt > 0 {
			fc := float64(colCnt)
			d := [3]float64{
				RoundN(float64(drfColR)/fc-float64(refColR)/fc, 2),
				RoundN(float64(drfColG)/fc-float64(refColG)/fc, 2),
				RoundN(float64(drfColB)/fc-float64(refColB)/fc, 2),
			}
			diffMeanPtr = &d
		}

		return RegionMeasurement{
			BoxXYXY:              box,
			MeanRGBAbsoluteError: meanAbsErr,
			Contours: ContourMetrics{
				ReferencePixels:          refCnt,
				DraftPixels:              draftCnt,
				ReferenceUnmatchedPixels: missCnt,
				DraftUnmatchedPixels:     extraCnt,
				ReferenceUnmatchedBounds: makeBounds(mx0, my0, mx1, my1),
				DraftUnmatchedBounds:     makeBounds(ex0, ey0, ex1, ey1),
				ReferenceEdgeRecall:      recallPtr,
				DraftEdgePrecision:       precPtr,
			},
			Appearance: AppearanceMetrics{
				InteriorPixels:           intCnt,
				InteriorMeanRGBAbsError:  intMeanPtr,
				InteriorColorErrorPixels: colCnt,
				InteriorColorErrorBounds: makeBounds(cx0, cy0, cx1, cy1),
				DraftMinusRefRGBOnErrors: diffMeanPtr,
			},
		}
	}

	return measure, DifferenceMasks{
		ReferenceUnmatched: missing,
		DraftUnmatched:     extra,
		InteriorColorError: colorErr,
		Interior:           interior,
	}
}

// ComputeMetricChange constructs a MetricChange rounded to precision decimals.
func ComputeMetricChange(baseline, draft *float64, precision int) MetricChange {
	var bPtr, dPtr, deltaPtr *float64
	if baseline != nil {
		v := RoundN(*baseline, precision)
		bPtr = &v
	}
	if draft != nil {
		v := RoundN(*draft, precision)
		dPtr = &v
	}
	if baseline != nil && draft != nil {
		v := RoundN(*draft-*baseline, precision)
		deltaPtr = &v
	}
	return MetricChange{Baseline: bPtr, Draft: dPtr, Delta: deltaPtr}
}

// ChangedPixelMask returns 255 wherever any RGBA channel differs between baseline and candidate.
func ChangedPixelMask(baseline, candidate *RGBA) *Gray {
	out := NewGray(baseline.W, baseline.H)
	for i := 0; i < baseline.W*baseline.H; i++ {
		o := i * 4
		if baseline.Pix[o] != candidate.Pix[o] ||
			baseline.Pix[o+1] != candidate.Pix[o+1] ||
			baseline.Pix[o+2] != candidate.Pix[o+2] ||
			baseline.Pix[o+3] != candidate.Pix[o+3] {
			out.Pix[i] = 255
		}
	}
	return out
}

var (
	reRenderProfile = regexp.MustCompile(`^[a-zA-Z0-9_.+-]+$`)
	reHex64         = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

// VerifyPreview validates an observation.json against baseline and candidate RGBA renders.
func VerifyPreview(obsPath string, baseline, candidate *RGBA) (PreviewEvidence, *Gray, error) {
	data, err := os.ReadFile(obsPath)
	if err != nil {
		return PreviewEvidence{}, nil, err
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil || raw == nil {
		return PreviewEvidence{}, nil, errors.New("preview observation must be a JSON object from dezirobroso preview")
	}
	profile, _ := raw["render_profile"].(string)
	if !reRenderProfile.MatchString(profile) {
		return PreviewEvidence{}, nil, errors.New("preview observation has an invalid render profile")
	}
	base, ok := raw["base"].(map[string]any)
	baseNum, numOK := jsonInt(base["number"])
	baseSha, _ := base["blob_sha256"].(string)
	candDigest, _ := raw["candidate_digest"].(string)
	if !ok || !numOK || baseNum < 1 || !reHex64.MatchString(baseSha) || !reHex64.MatchString(candDigest) {
		return PreviewEvidence{}, nil, errors.New("preview observation is missing its base or candidate identity")
	}
	for _, role := range []struct {
		name   string
		pixels *RGBA
	}{
		{"baseline", baseline},
		{"candidate", candidate},
	} {
		header := fmt.Sprintf("dezirobroso-render-v1\n%q\n%d %d\nstraight-alpha RGBA8\n", profile, role.pixels.W, role.pixels.H)
		buf := make([]byte, 0, len(header)+len(role.pixels.Pix))
		buf = append(buf, header...)
		buf = append(buf, role.pixels.Pix...)
		got := SHA256Hex(buf)
		want, _ := raw[role.name+"_render_digest"].(string)
		if got != want {
			return PreviewEvidence{}, nil, fmt.Errorf("%s RGBA pixels do not match the preview observation", role.name)
		}
	}

	footprint := ChangedPixelMask(baseline, candidate)
	bounds, hasBounds := footprint.Bbox()
	xywh := [4]int{0, 0, 0, 0}
	var boxPtr *Box
	if hasBounds {
		xywh = [4]int{bounds[0], bounds[1], bounds.W(), bounds.H()}
		b := bounds
		boxPtr = &b
	}
	changed := footprint.Count()
	obsChanged, okC := jsonInt(raw["changed_pixels"])
	obsBounds, okB := jsonInt4(raw["bounds_xywh"])
	if !okC || obsChanged != changed || !okB || obsBounds != xywh {
		return PreviewEvidence{}, nil, errors.New("pixel change count or bounds do not match the preview observation")
	}
	baseDigest, _ := raw["baseline_render_digest"].(string)
	candRenderDigest, _ := raw["candidate_render_digest"].(string)
	return PreviewEvidence{
		Observation:           FileRecord{Path: obsPath, SHA256: SHA256Hex(data)},
		RenderProfile:         profile,
		Base:                  base,
		CandidateDigest:       candDigest,
		BaselineRenderDigest:  baseDigest,
		CandidateRenderDigest: candRenderDigest,
		ChangedRGBAPixels:     changed,
		BoundsXYXY:            boxPtr,
	}, footprint, nil
}

func jsonInt(v any) (int, bool) {
	switch x := v.(type) {
	case float64:
		if x == math.Trunc(x) {
			return int(x), true
		}
	case int:
		return x, true
	}
	return 0, false
}

func jsonInt4(v any) ([4]int, bool) {
	arr, ok := v.([]any)
	if !ok || len(arr) != 4 {
		return [4]int{}, false
	}
	var out [4]int
	for i := 0; i < 4; i++ {
		n, ok := jsonInt(arr[i])
		if !ok {
			return [4]int{}, false
		}
		out[i] = n
	}
	return out, true
}

// MeasureFootprint measures RGB error improvement/regression over pixels selected by footprint.
func MeasureFootprint(footprint *Gray, reference, baseline, candidate *RGB, locateErrors bool) (FootprintMeasurement, *Box, *Gray) {
	box, ok := footprint.Bbox()
	if !ok {
		return FootprintMeasurement{MeanRGBAbsoluteError: ComputeMetricChange(nil, nil, 3)}, nil, nil
	}
	mask := footprint.Crop(box)
	before := DifferenceRGB(reference.Crop(box), baseline.Crop(box))
	after := DifferenceRGB(reference.Crop(box), candidate.Crop(box))
	var labels *Gray
	if locateErrors {
		labels = NewGray(box.W(), box.H())
	}
	var beforeSum, afterSum, lower, higher, equal int
	for i, sel := range mask.Pix {
		if sel == 0 {
			continue
		}
		o := i * 3
		oldErr := int(before.Pix[o]) + int(before.Pix[o+1]) + int(before.Pix[o+2])
		newErr := int(after.Pix[o]) + int(after.Pix[o+1]) + int(after.Pix[o+2])
		beforeSum += oldErr
		afterSum += newErr
		switch {
		case newErr < oldErr:
			lower++
			if labels != nil {
				labels.Pix[i] = lowerErrorLabel
			}
		case newErr > oldErr:
			higher++
			if labels != nil {
				labels.Pix[i] = higherErrorLabel
			}
		default:
			equal++
		}
	}
	total := float64((lower + higher + equal) * 3)
	bMean := float64(beforeSum) / total
	aMean := float64(afterSum) / total
	bCopy := box
	return FootprintMeasurement{
		MeanRGBAbsoluteError: ComputeMetricChange(&bMean, &aMean, 3),
		LowerError:           lower,
		HigherError:          higher,
		EqualError:           equal,
	}, &bCopy, labels
}

// MeasurePreviewFootprint wraps MeasureFootprint without per-pixel error labels.
func MeasurePreviewFootprint(footprint *Gray, reference, baseline, candidate *RGB) FootprintMeasurement {
	m, _, _ := MeasureFootprint(footprint, reference, baseline, candidate, false)
	return m
}

// SwatchMask selects pixels where every RGB channel is within delta (inclusive) of swatch.
func SwatchMask(img *RGB, swatch [3]int, delta int) *Gray {
	out := NewGray(img.W, img.H)
	for i := 0; i < img.W*img.H; i++ {
		o := i * 3
		dr := int(img.Pix[o]) - swatch[0]
		dg := int(img.Pix[o+1]) - swatch[1]
		db := int(img.Pix[o+2]) - swatch[2]
		if dr < 0 {
			dr = -dr
		}
		if dg < 0 {
			dg = -dg
		}
		if db < 0 {
			db = -db
		}
		if dr <= delta && dg <= delta && db <= delta {
			out.Pix[i] = 255
		}
	}
	return out
}

// SummarizeSwatchMasks compares reference and candidate swatch masks inside box.
func SummarizeSwatchMasks(refMask, candMask *Gray, box Box) (SwatchMaskSummary, *Gray, *Gray) {
	missing := Subtract(refMask, candMask)
	extra := Subtract(candMask, refMask)
	shared := Darker(refMask, candMask).Count()
	refPx, candPx := refMask.Count(), candMask.Count()
	union := refPx + candPx - shared
	var iouPtr *float64
	if union > 0 {
		v := RoundN(float64(shared)/float64(union), 4)
		iouPtr = &v
	}
	bounds := func(m *Gray) *Box {
		b, ok := m.Bbox()
		if !ok {
			return nil
		}
		res := Box{b[0] + box[0], b[1] + box[1], b[2] + box[0], b[3] + box[1]}
		return &res
	}
	return SwatchMaskSummary{
		ReferenceMatchPixels: refPx,
		CandidateMatchPixels: candPx,
		SharedMatchPixels:    shared,
		MatchIoU:             iouPtr,
		MissingMatchPixels:   refPx - shared,
		ExtraMatchPixels:     candPx - shared,
		MissingBoundsXYXY:    bounds(missing),
		ExtraBoundsXYXY:      bounds(extra),
	}, missing, extra
}

// MeasureColorProbe measures swatch match metrics and RGB differences in box.
func MeasureColorProbe(reference, candidate *RGB, refMask, candMask, interior *Gray, box Box) (ColorProbeMeasurement, *Gray, *Gray) {
	sum, missing, extra := SummarizeSwatchMasks(refMask, candMask, box)
	res := ColorProbeMeasurement{
		SwatchMaskSummary:                sum,
		ReferenceMatchPixelsNearContours: Subtract(refMask, interior).Count(),
		CandidateMatchPixelsNearContours: Subtract(candMask, interior).Count(),
	}
	if sum.ReferenceMatchPixels > 0 {
		rm, _ := MeanRGB(reference, refMask)
		cm, _ := MeanRGB(candidate, refMask)
		rRound := [3]float64{RoundN(rm[0], 2), RoundN(rm[1], 2), RoundN(rm[2], 2)}
		cRound := [3]float64{RoundN(cm[0], 2), RoundN(cm[1], 2), RoundN(cm[2], 2)}
		dRound := [3]float64{RoundN(cm[0]-rm[0], 2), RoundN(cm[1]-rm[1], 2), RoundN(cm[2]-rm[2], 2)}
		dm, _ := MeanRGB(DifferenceRGB(reference, candidate), refMask)
		mae := RoundN((dm[0]+dm[1]+dm[2])/3.0, 3)
		res.ReferenceMeanRGB = &rRound
		res.CandidateMeanRGBAtReferenceMatches = &cRound
		res.CandidateMinusRefRGBAtRefMatches = &dRound
		res.MeanRGBAbsErrorAtReferenceMatches = &mae
	}
	return res, missing, extra
}

// ValidateSwatch validates a single ColorProbeSpec.
func ValidateSwatch(name string, probe ColorProbeSpec, w, h int) error {
	if err := ValidateBox(probe.BoxXYXY, fmt.Sprintf("color probe %q", name), w, h); err != nil {
		return err
	}
	for _, c := range probe.SwatchRGB {
		if c < 0 || c > 255 {
			return fmt.Errorf("color probe %q needs three RGB values between 0 and 255", name)
		}
	}
	if probe.MaxChannelDelta < 0 || probe.MaxChannelDelta > 255 {
		return fmt.Errorf("color probe %q needs a max_channel_delta between 0 and 255", name)
	}
	return nil
}

func parseColorProbeEntry(name string, obj map[string]any, w, h int) (ColorProbeSpec, error) {
	boxArr, okBox := jsonInt4(obj["box_xyxy"])
	if !okBox {
		return ColorProbeSpec{}, fmt.Errorf("invalid rectangle for color probe %q", name)
	}
	box := Box(boxArr)
	if err := ValidateBox(box, fmt.Sprintf("color probe %q", name), w, h); err != nil {
		return ColorProbeSpec{}, err
	}
	rawSwatch, okSw := obj["swatch_rgb"].([]any)
	if !okSw || len(rawSwatch) != 3 {
		return ColorProbeSpec{}, fmt.Errorf("color probe %q needs three RGB values between 0 and 255", name)
	}
	var swatch [3]int
	for i := 0; i < 3; i++ {
		if _, isBool := rawSwatch[i].(bool); isBool {
			return ColorProbeSpec{}, fmt.Errorf("color probe %q needs three RGB values between 0 and 255", name)
		}
		v, ok := jsonInt(rawSwatch[i])
		if !ok || v < 0 || v > 255 {
			return ColorProbeSpec{}, fmt.Errorf("color probe %q needs three RGB values between 0 and 255", name)
		}
		swatch[i] = v
	}
	if _, isBool := obj["max_channel_delta"].(bool); isBool {
		return ColorProbeSpec{}, fmt.Errorf("color probe %q needs a max_channel_delta between 0 and 255", name)
	}
	delta, okDelta := jsonInt(obj["max_channel_delta"])
	if !okDelta || delta < 0 || delta > 255 {
		return ColorProbeSpec{}, fmt.Errorf("color probe %q needs a max_channel_delta between 0 and 255", name)
	}
	return ColorProbeSpec{BoxXYXY: box, SwatchRGB: swatch, MaxChannelDelta: delta}, nil
}

// ReadColorProbesJSON reads and validates a color probes JSON file.
func ReadColorProbesJSON(path string, w, h int) (map[string]ColorProbeSpec, []string, FileRecord, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, FileRecord{}, err
	}
	clean := stripUTF8BOM(data)
	var raw map[string]any
	if err := json.Unmarshal(clean, &raw); err != nil || len(raw) == 0 {
		return nil, nil, FileRecord{}, errors.New("color probes must be a nonempty JSON object mapping names to probe settings")
	}
	order := orderedJSONKeys(clean)
	out := make(map[string]ColorProbeSpec, len(raw))
	for _, name := range order {
		val, ok := raw[name]
		if !ok {
			continue
		}
		probeObj, okObj := val.(map[string]any)
		if strings.TrimSpace(name) == "" || !okObj || len(probeObj) != 3 {
			return nil, nil, FileRecord{}, fmt.Errorf("color probe %q needs a name, box_xyxy, swatch_rgb and max_channel_delta", name)
		}
		for _, k := range []string{"box_xyxy", "swatch_rgb", "max_channel_delta"} {
			if _, exists := probeObj[k]; !exists {
				return nil, nil, FileRecord{}, fmt.Errorf("color probe %q needs a name, box_xyxy, swatch_rgb and max_channel_delta", name)
			}
		}
		spec, err := parseColorProbeEntry(name, probeObj, w, h)
		if err != nil {
			return nil, nil, FileRecord{}, err
		}
		out[name] = spec
	}
	return out, order, FileRecord{Path: path, SHA256: SHA256Hex(data)}, nil
}

// CompareColorProbes evaluates all named color probes against reference, draft, and optional baseline.
func CompareColorProbes(
	probes map[string]ColorProbeSpec,
	reference, draft *RGB,
	draftInterior *Gray,
	baseline *RGB,
	baselineInterior *Gray,
) (map[string]*ColorProbeResult, map[string][2]*Gray) {
	results := make(map[string]*ColorProbeResult, len(probes))
	diffs := make(map[string][2]*Gray, len(probes))
	for name, probe := range probes {
		box := probe.BoxXYXY
		refCrop, curCrop := reference.Crop(box), draft.Crop(box)
		refMask := SwatchMask(refCrop, probe.SwatchRGB, probe.MaxChannelDelta)
		candMask := SwatchMask(curCrop, probe.SwatchRGB, probe.MaxChannelDelta)
		draftMeas, missing, extra := MeasureColorProbe(refCrop, curCrop, refMask, candMask, draftInterior.Crop(box), box)
		item := &ColorProbeResult{
			BoxXYXY:         box,
			SwatchRGB:       probe.SwatchRGB,
			MaxChannelDelta: probe.MaxChannelDelta,
			Draft:           draftMeas,
		}
		if baseline != nil {
			baseCrop := baseline.Crop(box)
			baseMask := SwatchMask(baseCrop, probe.SwatchRGB, probe.MaxChannelDelta)
			before, _, _ := MeasureColorProbe(refCrop, baseCrop, refMask, baseMask, baselineInterior.Crop(box), box)
			item.Baseline = &before
			fMissB, fMissD := float64(before.MissingMatchPixels), float64(draftMeas.MissingMatchPixels)
			fExtB, fExtD := float64(before.ExtraMatchPixels), float64(draftMeas.ExtraMatchPixels)
			item.DraftMinusBaseline = map[string]*float64{
				"missing_match_pixels":                         ComputeMetricChange(&fMissB, &fMissD, 0).Delta,
				"extra_match_pixels":                           ComputeMetricChange(&fExtB, &fExtD, 0).Delta,
				"match_iou":                                    ComputeMetricChange(before.MatchIoU, draftMeas.MatchIoU, 4).Delta,
				"mean_rgb_absolute_error_at_reference_matches": ComputeMetricChange(before.MeanRGBAbsErrorAtReferenceMatches, draftMeas.MeanRGBAbsErrorAtReferenceMatches, 3).Delta,
			}
		}
		results[name] = item
		diffs[name] = [2]*Gray{missing, extra}
	}
	return results, diffs
}

// ---------------------------------------------------------------------------
// Hotspot preview strips & review boards.

// PreviewPanel pairs a label with a full-size RGB source image.
type PreviewPanel struct {
	Label string
	Image *RGB
}

// PanelMark paints color through mask at box on the last preview panel.
type PanelMark struct {
	Color [3]uint8
	Box   Box
	Mask  *Gray
}

// WriteHotspotPreview builds and saves a zoomed multi-panel crop strip with a box outline.
func WriteHotspotPreview(path string, box Box, panels []PreviewPanel, zoom int, lastMarks []PanelMark) (HotspotPreviewInfo, error) {
	if zoom <= 0 {
		zoom = 1
	}
	ref := panels[0].Image
	const margin = 12
	left := max(0, box[0]-margin)
	top := max(0, box[1]-margin)
	right := min(ref.W, box[2]+margin)
	bottom := min(ref.H, box[3]+margin)
	cropBox := Box{left, top, right, bottom}
	w, h := right-left, bottom-top
	scale := max(1, min(zoom, 256/max(w, h)))
	sw, sh := w*scale, h*scale
	panelW := max(sw, 64)
	const gutter, header = 8, 20
	result := NewRGB(len(panels)*(panelW+gutter)-gutter, sh+header, MustColor("#202028"))
	white := [3]uint8{255, 255, 255}
	for i, p := range panels {
		off := i * (panelW + gutter)
		crop := p.Image.Crop(cropBox)
		if i == len(panels)-1 {
			for _, mk := range lastMarks {
				localBox := Box{mk.Box[0] - left, mk.Box[1] - top, mk.Box[2] - left, mk.Box[3] - top}
				crop.PasteColor(mk.Color, localBox, mk.Mask)
			}
		}
		if scale > 1 {
			crop = ResizeNearest(crop, sw, sh)
		}
		result.Paste(crop, off, header)
		DrawText(result, off+2, 3, p.Label, white)
	}
	lastOff := (len(panels) - 1) * (panelW + gutter)
	gap := 0
	if zoom > 1 {
		gap = 1
	}
	DrawRectOutline(result,
		lastOff+(box[0]-left)*scale-gap,
		header+(box[1]-top)*scale-gap,
		lastOff+(box[2]-left)*scale-1+gap,
		header+(box[3]-top)*scale-1+gap,
		MustColor("#f6f6fa"),
	)
	if err := WritePNG(path, result.ToImage()); err != nil {
		return HotspotPreviewInfo{}, err
	}
	info := HotspotPreviewInfo{File: filepath.Base(path), CropBoxXYXY: cropBox}
	if zoom > 1 {
		info.Scale = scale
	}
	return info, nil
}

// MakeReviewBoard builds an aligned side-by-side comparison board (build_reference_review.make_board).
func MakeReviewBoard(images []*RGB, box Box, labels []string) (*RGB, error) {
	if len(images) == 0 || len(images) != len(labels) {
		return nil, errors.New("images and labels must be non-empty and match in length")
	}
	crops := make([]*RGB, len(images))
	for i, im := range images {
		crops[i] = im.Crop(box)
	}
	sw, sh := crops[0].W, crops[0].H
	scale := min(1.5, min(460.0/float64(sw), 720.0/float64(sh)))
	w := max(1, int(math.RoundToEven(float64(sw)*scale)))
	h := max(1, int(math.RoundToEven(float64(sh)*scale)))
	col := max(w, 64)
	const gutter, header = 12, 24
	board := NewRGB(len(crops)*(col+gutter)-gutter, h+header, MustColor("#202028"))
	white := [3]uint8{255, 255, 255}
	for i, label := range labels {
		x := i * (col + gutter)
		DrawText(board, x+6, 5, label, white)
		board.Paste(ResizeLanczosRGB(crops[i], w, h), x, header)
	}
	return board, nil
}

// ReferenceReviewOptions configures BuildReferenceReview.
type ReferenceReviewOptions struct {
	RegionsPath string
	AlphaMode   string // default "composite"
	Background  string // default "#a18b92"
	// ShuffleSeed when non-nil produces deterministic ordering in tests; when nil uses crypto/rand.
	ShuffleSwap *bool
}

// ReferenceReviewBoardEntry records one generated review board PNG.
type ReferenceReviewBoardEntry struct {
	Region  string `json:"region"`
	File    string `json:"file"`
	BoxXYXY Box    `json:"box_xyxy"`
	SHA256  string `json:"sha256"`
}

// ReferenceReviewKey is written to review-key.json by BuildReferenceReview.
type ReferenceReviewKey struct {
	Format        string                      `json:"format"`
	Reference     FileRecord                  `json:"reference"`
	Drafts        map[string]FileRecord       `json:"drafts"`
	CanvasSize    [2]int                      `json:"canvas_size"`
	AlphaMode     string                      `json:"alpha_mode"`
	BackgroundRGB *[3]int                     `json:"background_rgb"`
	Boards        []ReferenceReviewBoardEntry `json:"boards"`
	HumanReview   map[string]any              `json:"human_review"`
}

// BuildReferenceReview creates anonymized side-by-side comparison boards and review-key.json.
func BuildReferenceReview(refPath, draftAPath, draftBPath, outDir string, opts ReferenceReviewOptions) (ReferenceReviewKey, error) {
	alphaMode := opts.AlphaMode
	if alphaMode == "" {
		alphaMode = "composite"
	}
	bgStr := opts.Background
	if bgStr == "" {
		bgStr = "#a18b92"
	}
	bg, err := ParseColor(bgStr)
	if err != nil {
		return ReferenceReviewKey{}, err
	}
	refImg, refRec, err := ReadRGBA(refPath)
	if err != nil {
		return ReferenceReviewKey{}, err
	}
	d1, rec1, err := ReadRGBA(draftAPath)
	if err != nil {
		return ReferenceReviewKey{}, err
	}
	d2, rec2, err := ReadRGBA(draftBPath)
	if err != nil {
		return ReferenceReviewKey{}, err
	}
	if d1.W != refImg.W || d1.H != refImg.H || d2.W != refImg.W || d2.H != refImg.H {
		return ReferenceReviewKey{}, errors.New("reference and both drafts must share the same aligned canvas")
	}
	if refRec.SHA256 == rec1.SHA256 || refRec.SHA256 == rec2.SHA256 || rec1.SHA256 == rec2.SHA256 {
		return ReferenceReviewKey{}, errors.New("the reference and drafts must be distinct files by content")
	}
	regions, regionOrder, err := ReadRegionsJSON(opts.RegionsPath, refImg.W, refImg.H)
	if err != nil {
		return ReferenceReviewKey{}, err
	}
	swap := false
	if opts.ShuffleSwap != nil {
		swap = *opts.ShuffleSwap
	} else {
		var b [1]byte
		_, _ = rand.Read(b[:])
		swap = (b[0] & 1) == 1
	}
	draftImgs := [2]*RGBA{d1, d2}
	draftRecs := [2]FileRecord{rec1, rec2}
	if swap {
		draftImgs[0], draftImgs[1] = draftImgs[1], draftImgs[0]
		draftRecs[0], draftRecs[1] = draftRecs[1], draftRecs[0]
	}
	if _, err := os.Stat(outDir); err == nil {
		return ReferenceReviewKey{}, fmt.Errorf("%w: %s", os.ErrExist, outDir)
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return ReferenceReviewKey{}, err
	}
	imgs := []*RGB{
		ComparisonRGB(refImg, bg, alphaMode),
		ComparisonRGB(draftImgs[0], bg, alphaMode),
		ComparisonRGB(draftImgs[1], bg, alphaMode),
	}
	type boardSpec struct {
		region string
		file   string
		box    Box
	}
	list := []boardSpec{{region: "overview", file: "overview.png", box: Box{0, 0, refImg.W, refImg.H}}}
	for i, name := range regionOrder {
		list = append(list, boardSpec{region: name, file: fmt.Sprintf("detail-%02d.png", i+1), box: regions[name]})
	}
	boards := make([]ReferenceReviewBoardEntry, 0, len(list))
	for _, b := range list {
		img, err := MakeReviewBoard(imgs, b.box, []string{"Reference", "A", "B"})
		if err != nil {
			return ReferenceReviewKey{}, err
		}
		p := filepath.Join(outDir, b.file)
		if err := WritePNG(p, img.ToImage()); err != nil {
			return ReferenceReviewKey{}, err
		}
		rec, err := ReadFileRecord(p)
		if err != nil {
			return ReferenceReviewKey{}, err
		}
		boards = append(boards, ReferenceReviewBoardEntry{
			Region: b.region, File: b.file, BoxXYXY: b.box, SHA256: rec.SHA256,
		})
	}
	var bgPtr *[3]int
	if alphaMode == "composite" {
		v := [3]int{int(bg[0]), int(bg[1]), int(bg[2])}
		bgPtr = &v
	}
	key := ReferenceReviewKey{
		Format:        "dezirobroso-reference-review-v1",
		Reference:     refRec,
		Drafts:        map[string]FileRecord{"A": draftRecs[0], "B": draftRecs[1]},
		CanvasSize:    [2]int{refImg.W, refImg.H},
		AlphaMode:     alphaMode,
		BackgroundRGB: bgPtr,
		Boards:        boards,
		HumanReview:   map[string]any{"status": "pending", "received_responses": []any{}},
	}
	if err := WriteJSON(filepath.Join(outDir, "review-key.json"), key); err != nil {
		return ReferenceReviewKey{}, err
	}
	return key, nil
}

// ---------------------------------------------------------------------------
// Project engine lookup & sampling (reference_project.py).

// EngineError wraps a non-zero exit from the dezirobroso CLI engine.
type EngineError struct {
	Command    string
	Output     string
	Diagnostic map[string]any
}

func (e *EngineError) Error() string {
	return fmt.Sprintf("project engine %s failed: %s", e.Command, e.Output)
}

// EngineRunner executes a dezirobroso engine subcommand and returns parsed JSON.
type EngineRunner func(engine string, args ...string) (map[string]any, error)

// DefaultEngineRunner invokes the external dezirobroso executable with a timeout.
func DefaultEngineRunner(engine string, args ...string) (map[string]any, error) {
	if engine == "" {
		engine = "dezirobroso"
	}
	cmd := exec.Command(engine, args...)
	done := make(chan error, 1)
	var outBuf, errBuf strings.Builder
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	if err := cmd.Start(); err != nil {
		return nil, &EngineError{Command: firstArg(args), Output: err.Error(), Diagnostic: map[string]any{}}
	}
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			msg := strings.TrimSpace(errBuf.String())
			if msg == "" {
				msg = strings.TrimSpace(outBuf.String())
			}
			if msg == "" {
				msg = err.Error()
			}
			var diag map[string]any
			_ = json.Unmarshal([]byte(msg), &diag)
			if diag == nil {
				diag = map[string]any{}
			}
			return nil, &EngineError{Command: firstArg(args), Output: msg, Diagnostic: diag}
		}
	case <-time.After(190 * time.Second):
		_ = cmd.Process.Kill()
		return nil, fmt.Errorf("project engine timed out during %s", firstArg(args))
	}
	var data map[string]any
	if err := json.Unmarshal([]byte(outBuf.String()), &data); err != nil || data == nil {
		return nil, fmt.Errorf("project engine %s did not return a JSON object", firstArg(args))
	}
	return data, nil
}

func firstArg(args []string) string {
	if len(args) == 0 {
		return ""
	}
	return args[0]
}

// SnapshotIdentity extracts project_id, revision_id, revision, and render_profile.
func SnapshotIdentity(report map[string]any) (map[string]any, error) {
	keys := []string{"project_id", "revision_id", "revision", "render_profile"}
	id := make(map[string]any, 4)
	for _, k := range keys {
		v, ok := report[k]
		if !ok || v == nil || v == "" {
			return nil, errors.New("the engine must return an identified directory project revision")
		}
		id[k] = v
	}
	return id, nil
}

// SampleErrorPixels picks up to limit evenly spaced occupied (==255) pixels in row order inside box.
func SampleErrorPixels(mask *Gray, box Box, origin [2]int, limit int) [][2]int {
	if limit <= 0 {
		limit = SamplesPerHotspot
	}
	cropBox := Box{box[0] - origin[0], box[1] - origin[1], box[2] - origin[0], box[3] - origin[1]}
	crop := mask.Crop(cropBox)
	total := crop.Count()
	count := min(total, limit)
	if count == 0 {
		return nil
	}
	indices := make(map[int]bool, count)
	for i := 0; i < count; i++ {
		indices[((2*i+1)*total)/(2*count)] = true
	}
	pts := make([][2]int, 0, count)
	seen := 0
	for off, v := range crop.Pix {
		if v != 255 {
			continue
		}
		if indices[seen] {
			pts = append(pts, [2]int{box[0] + off%crop.W, box[1] + off/crop.W})
		}
		seen++
	}
	return pts
}

// PickObject describes a hit drawing mark returned by dezirobroso pick.
type PickObject struct {
	ID               string   `json:"id"`
	LayerID          string   `json:"layer_id"`
	Stage            string   `json:"stage,omitempty"`
	Kind             string   `json:"kind,omitempty"`
	EditOperations   []string `json:"edit_operations,omitempty"`
	RequiredWriteIDs []string `json:"required_write_ids,omitempty"`
}

// PickHit represents one hit in a pixel pick stack.
type PickHit struct {
	Object           PickObject `json:"object"`
	LayerName        string     `json:"layer_name,omitempty"`
	AlphaQ16         int        `json:"alpha_q16"`
	CoveredByOpaque  bool       `json:"covered_by_opaque"`
}

// PickStackRecord is a pixel lookup record containing ordered front-to-back hits.
type PickStackRecord struct {
	XY        [2]int    `json:"xy"`
	Hits      []PickHit `json:"hits"`
	Truncated bool      `json:"truncated,omitempty"`
}

// LinePickerFunc resolves frontmost lineart hits for sampled pixels.
type LinePickerFunc func(points [][2]int) map[[2]int]*PickHit

// PaintStackPickerFunc resolves full paint stacks (including occluded) for sampled pixels.
type PaintStackPickerFunc func(points [][2]int) map[[2]int]PickStackRecord

// ExtraLineMarkSummary aggregates sampled hits for one mark.
type ExtraLineMarkSummary struct {
	MarkID          string     `json:"mark_id"`
	LayerID         string     `json:"layer_id"`
	LayerName       string     `json:"layer_name"`
	Stage           string     `json:"stage,omitempty"`
	Hits            int        `json:"hits"`
	ExampleSampleXY [2]int     `json:"example_sample_xy"`
	ExampleCanvasXY [2]float64 `json:"example_canvas_xy"`
}

// ExtraLineSourceReport reports frontmost marks covering extra line samples in a region.
type ExtraLineSourceReport struct {
	SampleCount int                    `json:"sample_count"`
	Unassigned  int                    `json:"unassigned"`
	Marks       []ExtraLineMarkSummary `json:"marks"`
}

// PaintOcclusionBlocker pairs a covered line mark with the opaque paint mark covering it.
type PaintOcclusionBlocker struct {
	LineMarkID      string     `json:"line_mark_id"`
	LineLayerID     string     `json:"line_layer_id"`
	PaintMarkID     string     `json:"paint_mark_id"`
	PaintLayerID    string     `json:"paint_layer_id"`
	PaintStage      string     `json:"paint_stage"`
	Hits            int        `json:"hits"`
	ExampleSampleXY [2]int     `json:"example_sample_xy"`
	ExampleCanvasXY [2]float64 `json:"example_canvas_xy"`
}

// PaintOcclusionReport summarizes line visibility vs opaque paint cover in a region.
type PaintOcclusionReport struct {
	SampleCount          int                     `json:"sample_count"`
	VisibleStack         int                     `json:"visible_stack"`
	CoveredByOpaquePaint int                     `json:"covered_by_opaque_paint"`
	Unresolved           int                     `json:"unresolved"`
	Blockers             []PaintOcclusionBlocker `json:"blockers"`
	VisibleMarks         []ExtraLineMarkSummary  `json:"visible_marks"`
}

func countLineSample(marks map[string]*ExtraLineMarkSummary, obj PickObject, layerName string, pt [2]int, scale int) {
	m, ok := marks[obj.ID]
	if !ok {
		m = &ExtraLineMarkSummary{
			MarkID:          obj.ID,
			LayerID:         obj.LayerID,
			LayerName:       layerName,
			Stage:           obj.Stage,
			ExampleSampleXY: pt,
			ExampleCanvasXY: [2]float64{(float64(pt[0]) + 0.5) / float64(scale), (float64(pt[1]) + 0.5) / float64(scale)},
		}
		marks[obj.ID] = m
	}
	m.Hits++
}

// LinkExtraLineSources ranks frontmost marks covering sampled extra-line pixels.
func LinkExtraLineSources(samples map[string][][2]int, hits map[[2]int]*PickHit, scale int) map[string]ExtraLineSourceReport {
	out := make(map[string]ExtraLineSourceReport, len(samples))
	for name, pts := range samples {
		marks := make(map[string]*ExtraLineMarkSummary)
		unassigned := 0
		for _, pt := range pts {
			h := hits[pt]
			if h == nil {
				unassigned++
				continue
			}
			countLineSample(marks, h.Object, h.LayerName, pt, scale)
		}
		list := make([]ExtraLineMarkSummary, 0, len(marks))
		for _, m := range marks {
			list = append(list, *m)
		}
		sort.Slice(list, func(i, j int) bool {
			if list[i].Hits != list[j].Hits {
				return list[i].Hits > list[j].Hits
			}
			return list[i].MarkID < list[j].MarkID
		})
		out[name] = ExtraLineSourceReport{SampleCount: len(pts), Unassigned: unassigned, Marks: list}
	}
	return out
}

// ReportPaintOcclusion identifies extra-line marks covered by opaque base/shade paint.
func ReportPaintOcclusion(
	samples map[string][][2]int,
	lineHits map[[2]int]*PickHit,
	paintStacks map[[2]int]PickStackRecord,
	scale int,
) map[string]PaintOcclusionReport {
	out := make(map[string]PaintOcclusionReport, len(samples))
	for name, pts := range samples {
		var visCnt, covCnt, unresCnt int
		pairs := make(map[[2]string]*PaintOcclusionBlocker)
		visible := make(map[string]*ExtraLineMarkSummary)
		for _, pt := range pts {
			line := lineHits[pt]
			if line == nil {
				unresCnt++
				continue
			}
			src := line.Object
			var blocker *PickObject
			found := false
			for _, hit := range paintStacks[pt].Hits {
				if hit.Object.ID == src.ID {
					found = true
					if !hit.CoveredByOpaque {
						visCnt++
						countLineSample(visible, src, line.LayerName, pt, scale)
					} else if blocker != nil && (blocker.Stage == "base" || blocker.Stage == "shade") {
						covCnt++
						key := [2]string{src.ID, blocker.ID}
						p, ok := pairs[key]
						if !ok {
							p = &PaintOcclusionBlocker{
								LineMarkID:      src.ID,
								LineLayerID:     src.LayerID,
								PaintMarkID:     blocker.ID,
								PaintLayerID:    blocker.LayerID,
								PaintStage:      blocker.Stage,
								ExampleSampleXY: pt,
								ExampleCanvasXY: [2]float64{(float64(pt[0]) + 0.5) / float64(scale), (float64(pt[1]) + 0.5) / float64(scale)},
							}
							pairs[key] = p
						}
						p.Hits++
					} else {
						unresCnt++
					}
					break
				}
				if blocker == nil && hit.AlphaQ16 == 65535 {
					obj := hit.Object
					blocker = &obj
				}
			}
			if !found {
				unresCnt++
			}
		}
		blockList := make([]PaintOcclusionBlocker, 0, len(pairs))
		for _, p := range pairs {
			blockList = append(blockList, *p)
		}
		sort.Slice(blockList, func(i, j int) bool {
			if blockList[i].Hits != blockList[j].Hits {
				return blockList[i].Hits > blockList[j].Hits
			}
			if blockList[i].LineMarkID != blockList[j].LineMarkID {
				return blockList[i].LineMarkID < blockList[j].LineMarkID
			}
			return blockList[i].PaintMarkID < blockList[j].PaintMarkID
		})
		visList := make([]ExtraLineMarkSummary, 0, len(visible))
		for _, m := range visible {
			visList = append(visList, *m)
		}
		sort.Slice(visList, func(i, j int) bool {
			if visList[i].Hits != visList[j].Hits {
				return visList[i].Hits > visList[j].Hits
			}
			return visList[i].MarkID < visList[j].MarkID
		})
		out[name] = PaintOcclusionReport{
			SampleCount:          len(pts),
			VisibleStack:         visCnt,
			CoveredByOpaquePaint: covCnt,
			Unresolved:           unresCnt,
			Blockers:             blockList,
			VisibleMarks:         visList,
		}
	}
	return out
}

// ReviewLineVisibility follows selected line marks through the full paint stack.
func ReviewLineVisibility(
	markSamples map[string][][2]int,
	lineart, painting map[[2]int]PickStackRecord,
	sampleScale int,
) map[string]map[string]any {
	results := make(map[string]map[string]any, len(markSamples))
	for markID, pts := range markSamples {
		counts := map[string]int{
			"clear": 0, "translucent_cover": 0, "opaque_cover": 0,
			"no_lineart_sample": 0, "unresolved": 0,
		}
		samples := make([]map[string]any, 0, len(pts))
		for _, pt := range pts {
			sample := map[string]any{
				"sample_xy": pt,
				"canvas_xy": [2]float64{(float64(pt[0]) + 0.5) / float64(sampleScale), (float64(pt[1]) + 0.5) / float64(sampleScale)},
			}
			ink := lineart[pt]
			paint := painting[pt]
			var inkHit *PickHit
			for i := range ink.Hits {
				if ink.Hits[i].Object.ID == markID {
					inkHit = &ink.Hits[i]
					break
				}
			}
			var status string
			if inkHit == nil {
				if ink.Truncated {
					status = "unresolved"
				} else {
					status = "no_lineart_sample"
				}
			} else {
				sample["lineart_alpha_q16"] = inkHit.AlphaQ16
				var above []PickHit
				var paintHit *PickHit
				for i := range paint.Hits {
					if paint.Hits[i].Object.ID == markID {
						paintHit = &paint.Hits[i]
						break
					}
					above = append(above, paint.Hits[i])
				}
				if paintHit == nil {
					status = "unresolved"
				} else {
					blockers := make([]map[string]any, len(above))
					for i, a := range above {
						blockers[i] = map[string]any{
							"mark": a.Object.ID, "layer": a.Object.LayerID,
							"stage": a.Object.Stage, "alpha_q16": a.AlphaQ16,
						}
					}
					switch {
					case paintHit.CoveredByOpaque:
						status = "opaque_cover"
					case len(blockers) > 0:
						status = "translucent_cover"
					default:
						status = "clear"
					}
					sample["blocking_marks_front_to_back"] = blockers
					sample["full_alpha_q16"] = paintHit.AlphaQ16
				}
			}
			sample["status"] = status
			counts[status]++
			samples = append(samples, sample)
		}
		results[markID] = map[string]any{
			"sample_count":      len(pts),
			"clear":             counts["clear"],
			"translucent_cover": counts["translucent_cover"],
			"opaque_cover":      counts["opaque_cover"],
			"no_lineart_sample": counts["no_lineart_sample"],
			"unresolved":        counts["unresolved"],
			"samples":           samples,
		}
	}
	return results
}

// ReviewGuidedLineVisibility attributes ridge pixels to frontmost lineart marks and checks paint cover.
func ReviewGuidedLineVisibility(
	guideSamples map[string][][2]int,
	lineart, painting map[[2]int]PickStackRecord,
	sampleScale int,
) map[string]map[string]any {
	res := make(map[string]map[string]any, len(guideSamples))
	for name, pts := range guideSamples {
		byMark := make(map[string][][2]int)
		unassigned := make([][2]int, 0)
		for _, pt := range pts {
			hits := lineart[pt].Hits
			if len(hits) == 0 || hits[0].Object.Stage != "lineart" {
				unassigned = append(unassigned, pt)
				continue
			}
			id := hits[0].Object.ID
			byMark[id] = append(byMark[id], pt)
		}
		res[name] = map[string]any{
			"sample_count":         len(pts),
			"unassigned_sample_xy": unassigned,
			"marks":                ReviewLineVisibility(byMark, lineart, painting, sampleScale),
		}
	}
	return res
}

// ---------------------------------------------------------------------------
// DiagnoseLineRegion (analyze_reference.diagnose_line_region).

// DiagnoseLineRegionOptions configures DiagnoseLineRegion.
type DiagnoseLineRegionOptions struct {
	FocusMask            *Gray
	SampleScale          int
	ExtraLinePicker      LinePickerFunc
	PaintStackPicker     PaintStackPickerFunc
	Centerline           bool
	SupportingReference  *RGB
	Lineart              *RGB
	NearbyRadiusCanvasPx int
	Baseline             *RGB
}

func validateNearbyRadius(value, sampleScale int) (int, error) {
	if value == 0 {
		return 0, nil
	}
	if value < 1 || value > 6 {
		return 0, errors.New("nearby_radius_canvas_px must be an integer from 1 to 6")
	}
	r := value * sampleScale
	if r <= LineMatchRadius {
		return 0, errors.New("The nearby line radius must exceed the standard match radius at this sample scale")
	}
	return r, nil
}

func rankLineHotspots(tiles []LineRegionMeasurement, scoreFn func(LineRegionMeasurement) int, limit int) []LineRegionMeasurement {
	cp := append([]LineRegionMeasurement(nil), tiles...)
	sort.SliceStable(cp, func(i, j int) bool { return scoreFn(cp[i]) > scoreFn(cp[j]) })
	var out []LineRegionMeasurement
	for i := 0; i < min(len(cp), limit); i++ {
		if scoreFn(cp[i]) > 0 {
			out = append(out, cp[i])
		}
	}
	if out == nil {
		out = []LineRegionMeasurement{}
	}
	return out
}

// DiagnoseLineRegion compares a registered crop's dark lines in canvas coordinates,
// returning the JSON-ready detail map, cropped local draft, and color-coded difference overlay.
func DiagnoseLineRegion(
	reference, draft *RGB,
	canvasBox Box,
	regions map[string]Box,
	opts DiagnoseLineRegionOptions,
) (map[string]any, *RGB, *RGB, error) {
	if opts.PaintStackPicker != nil && opts.ExtraLinePicker == nil {
		return nil, nil, nil, errors.New("Paint occlusion review needs a line-art pixel lookup")
	}
	scale := opts.SampleScale
	if scale == 0 {
		scale = 1
	}
	if err := ValidateSampleScale(scale); err != nil {
		return nil, nil, nil, err
	}
	nearbyRadius, err := validateNearbyRadius(opts.NearbyRadiusCanvasPx, scale)
	if err != nil {
		return nil, nil, nil, err
	}
	if draft.W%scale != 0 || draft.H%scale != 0 {
		return nil, nil, nil, errors.New("The draft size must be divisible by sample_scale")
	}
	if opts.Lineart != nil && (opts.Lineart.W != draft.W || opts.Lineart.H != draft.H) {
		return nil, nil, nil, errors.New("Lineart and painting must share the same canvas and sampling scale")
	}
	if opts.Baseline != nil && (opts.Baseline.W != draft.W || opts.Baseline.H != draft.H) {
		return nil, nil, nil, errors.New("The baseline and draft must share the same canvas and sampling scale")
	}
	if err := ValidateBox(canvasBox, "reference canvas box", draft.W/scale, draft.H/scale); err != nil {
		return nil, nil, nil, err
	}
	cropW, cropH := canvasBox.W()*scale, canvasBox.H()*scale
	if reference.W != cropW || reference.H != cropH {
		return nil, nil, nil, errors.New("The aligned reference size must match its canvas box times sample_scale")
	}
	if opts.SupportingReference != nil && (opts.SupportingReference.W != cropW || opts.SupportingReference.H != cropH) {
		return nil, nil, nil, errors.New("The supporting reference must cover the same canvas box and sample scale")
	}
	margin := LineMargin
	if opts.Centerline {
		margin = LineCenterlineMargin
		if min(cropW, cropH) <= 2*margin {
			return nil, nil, nil, fmt.Errorf("Centerline measurement needs more than %d sampled pixels on each side", 2*margin)
		}
	}
	frame := Box{canvasBox[0] * scale, canvasBox[1] * scale, canvasBox[2] * scale, canvasBox[3] * scale}
	localDraft := draft.Crop(frame)
	localRegions := make(map[string]Box, len(regions))
	for name, b := range regions {
		loc := Box{
			(b[0] - canvasBox[0]) * scale,
			(b[1] - canvasBox[1]) * scale,
			(b[2] - canvasBox[0]) * scale,
			(b[3] - canvasBox[1]) * scale,
		}
		if err := ValidateBox(loc, name, reference.W, reference.H); err != nil {
			return nil, nil, nil, err
		}
		localRegions[name] = loc
	}

	var selection *Gray
	if opts.FocusMask != nil {
		if opts.FocusMask.W != reference.W || opts.FocusMask.H != reference.H {
			return nil, nil, nil, errors.New("The focus mask size must match the aligned reference")
		}
		selection = Darker(opts.FocusMask, SupportedArea(reference.W, reference.H, margin))
		if !selection.Any() {
			return nil, nil, nil, errors.New("The focus mask selects no pixels inside the line detector's border")
		}
	}

	refLines := DirectionalLines(reference, opts.Centerline)
	draftLines := DirectionalLines(localDraft, opts.Centerline)
	var supLines *[8]*Gray
	if opts.SupportingReference != nil {
		sl := DirectionalLines(opts.SupportingReference, opts.Centerline)
		supLines = &sl
	}

	measure, masks := CompareLineMasks(refLines, draftLines, LineMatchRadius, LineCompareOptions{
		MatchSelection:      selection,
		SupportingReference: supLines,
		NearbyRadius:        nearbyRadius,
	})

	var stageMasks map[string]*Gray
	if opts.Lineart != nil {
		laLines := DirectionalLines(opts.Lineart.Crop(frame), opts.Centerline)
		_, laMasks := CompareLineMasks(refLines, laLines, LineMatchRadius, LineCompareOptions{
			MatchSelection:      selection,
			SupportingReference: supLines,
		})
		stageMasks = ComparePaintStages(laMasks, masks)
	}

	var revisionMasks map[string]*Gray
	if opts.Baseline != nil {
		baseLines := DirectionalLines(opts.Baseline.Crop(frame), opts.Centerline)
		_, baseMasks := CompareLineMasks(refLines, baseLines, LineMatchRadius, LineCompareOptions{
			MatchSelection:      selection,
			SupportingReference: supLines,
		})
		changes := ComparePaintStages(baseMasks, masks)
		revisionMasks = map[string]*Gray{
			"lost_match":        changes["matched_only_in_lineart"],
			"recovered_match":   changes["matched_only_in_painting"],
			"unmatched_in_both": changes["unmatched_in_both"],
		}
	}

	inCanvas := func(box Box) LineRegionMeasurement {
		rec := measure(box, nil)
		rec.BoxXYXY = Box{
			box[0]/scale + canvasBox[0],
			box[1]/scale + canvasBox[1],
			box[2]/scale + canvasBox[0],
			box[3]/scale + canvasBox[1],
		}
		if selection != nil {
			c := selection.Crop(box).Count()
			rec.SelectedPixels = &c
		}
		if stageMasks != nil {
			stages := make(map[string]int, 4)
			sum := 0
			for k, m := range stageMasks {
				cnt := m.Crop(box).Count()
				stages[k+"_pixels"] = cnt
				sum += cnt
			}
			stages["matched_in_both_pixels"] = rec.ReferencePixels - sum
			rec.PaintStages = stages
		}
		if nearbyRadius > 0 {
			lp := make(map[string]int, len(masks.Placement))
			for k, m := range masks.Placement {
				lp[k+"_pixels"] = m.Crop(box).Count()
			}
			rec.LinePlacement = lp
		}
		if revisionMasks != nil {
			rd := make(map[string]int, len(revisionMasks))
			for k, m := range revisionMasks {
				rd[k+"_pixels"] = m.Crop(box).Count()
			}
			rec.RevisionDelta = rd
		}
		return rec
	}

	area := Box{0, 0, reference.W, reference.H}
	rawTiles := TileBoxes(area, 32*scale)
	tiles := make([]LineRegionMeasurement, len(rawTiles))
	for i, tb := range rawTiles {
		tiles[i] = inCanvas(tb)
	}
	hotspots := rankLineHotspots(tiles, func(r LineRegionMeasurement) int {
		return r.ReferenceUnmatchedPixels + r.DraftUnmatchedPixels
	}, 12)

	settingsMap := LineDetailSettings(LineMatchRadius, opts.Centerline)
	settingsMap["sample_px_per_canvas_px"] = scale
	settingsMap["match_radius_canvas_px"] = float64(LineMatchRadius) / float64(scale)

	regOut := make(map[string]LineRegionMeasurement, len(localRegions))
	for name, b := range localRegions {
		regOut[name] = inCanvas(b)
	}
	detail := map[string]any{
		"settings": settingsMap,
		"overview": inCanvas(area),
		"regions":  regOut,
		"hotspots": hotspots,
	}

	if opts.SupportingReference != nil {
		settingsMap["reference_policy"] = "missing_if_confirmed_by_both_extra_if_matched_by_neither"
		detail["confirmed_missing_hotspots"] = rankLineHotspots(tiles, func(r LineRegionMeasurement) int {
			return r.ReferenceUnmatchedPixels
		}, 12)
	}
	if nearbyRadius > 0 {
		settingsMap["nearby_radius_canvas_px"] = opts.NearbyRadiusCanvasPx
		detail["nearby_line_hotspots"] = map[string][]LineRegionMeasurement{
			"reference_matched_nearby":   rankLineHotspots(tiles, func(r LineRegionMeasurement) int { return r.LinePlacement["reference_matched_nearby_pixels"] }, 12),
			"reference_unmatched_nearby": rankLineHotspots(tiles, func(r LineRegionMeasurement) int { return r.LinePlacement["reference_unmatched_nearby_pixels"] }, 12),
			"draft_unmatched_nearby":     rankLineHotspots(tiles, func(r LineRegionMeasurement) int { return r.LinePlacement["draft_unmatched_nearby_pixels"] }, 12),
		}
	}
	stageLegend := map[string]string{
		"unmatched_in_both":        "#31dbca",
		"matched_only_in_lineart":  "#ffb857",
		"matched_only_in_painting": "#99df6d",
	}
	if stageMasks != nil {
		settingsMap["overlay_legend"] = stageLegend
		detail["paint_stage_hotspots"] = rankLineHotspots(tiles, func(r LineRegionMeasurement) int {
			return r.PaintStages["matched_only_in_lineart_pixels"]
		}, 12)
	}
	revLegend := map[string]string{
		"lost_match":        "#ff537b",
		"recovered_match":   "#99df6d",
		"unmatched_in_both": "#31dbca",
	}
	if revisionMasks != nil {
		settingsMap["overlay_legend"] = revLegend
		detail["revision_hotspots"] = map[string][]LineRegionMeasurement{
			"lost_match":      rankLineHotspots(tiles, func(r LineRegionMeasurement) int { return r.RevisionDelta["lost_match_pixels"] }, 12),
			"recovered_match": rankLineHotspots(tiles, func(r LineRegionMeasurement) int { return r.RevisionDelta["recovered_match_pixels"] }, 12),
		}
	}
	if opts.ExtraLinePicker != nil {
		targets := make(map[string]Box)
		if len(regOut) > 0 {
			for k, v := range regOut {
				targets[k] = v.BoxXYXY
			}
		} else {
			for i, h := range hotspots {
				targets[fmt.Sprintf("hotspot_%d", i+1)] = h.BoxXYXY
			}
		}
		gridOrigin := [2]int{canvasBox[0] * scale, canvasBox[1] * scale}
		samples := make(map[string][][2]int, len(targets))
		ptSet := make(map[[2]int]bool)
		for name, box := range targets {
			scaledBox := Box{box[0] * scale, box[1] * scale, box[2] * scale, box[3] * scale}
			pts := SampleErrorPixels(masks.DraftUnmatched, scaledBox, gridOrigin, 64)
			samples[name] = pts
			for _, pt := range pts {
				ptSet[pt] = true
			}
		}
		pts := make([][2]int, 0, len(ptSet))
		for pt := range ptSet {
			pts = append(pts, pt)
		}
		sort.Slice(pts, func(i, j int) bool {
			if pts[i][0] != pts[j][0] {
				return pts[i][0] < pts[j][0]
			}
			return pts[i][1] < pts[j][1]
		})
		var hits map[[2]int]*PickHit
		if len(pts) > 0 {
			hits = opts.ExtraLinePicker(pts)
		} else {
			hits = map[[2]int]*PickHit{}
		}
		detail["extra_line_sources"] = LinkExtraLineSources(samples, hits, scale)
		if opts.PaintStackPicker != nil {
			var stacks map[[2]int]PickStackRecord
			if len(pts) > 0 {
				stacks = opts.PaintStackPicker(pts)
			} else {
				stacks = map[[2]int]PickStackRecord{}
			}
			detail["paint_occlusion"] = ReportPaintOcclusion(samples, hits, stacks, scale)
		}
	}

	var highlights []OverlayHighlight
	switch {
	case revisionMasks != nil:
		for _, k := range []string{"lost_match", "recovered_match", "unmatched_in_both"} {
			highlights = append(highlights, OverlayHighlight{Color: MustColor(revLegend[k]), Mask: revisionMasks[k]})
		}
	case stageMasks != nil:
		for _, k := range []string{"unmatched_in_both", "matched_only_in_lineart", "matched_only_in_painting"} {
			highlights = append(highlights, OverlayHighlight{Color: MustColor(stageLegend[k]), Mask: stageMasks[k]})
		}
	case nearbyRadius > 0:
		nearLegend := map[string]string{
			"reference_unmatched_nearby": "#31dbca",
			"draft_unmatched_nearby":     "#ff537b",
			"reference_matched_nearby":   "#ffb857",
			"draft_matched_nearby":       "#bda8ff",
		}
		settingsMap["overlay_legend"] = nearLegend
		for _, k := range []string{"reference_unmatched_nearby", "draft_unmatched_nearby", "reference_matched_nearby", "draft_matched_nearby"} {
			highlights = append(highlights, OverlayHighlight{Color: MustColor(nearLegend[k]), Mask: masks.Placement[k]})
		}
	default:
		highlights = []OverlayHighlight{
			{Color: MustColor("#31dbca"), Mask: masks.ReferenceUnmatched},
			{Color: MustColor("#ff537b"), Mask: masks.DraftUnmatched},
		}
	}
	diffImg := OverlayImage(localDraft, highlights)
	return detail, localDraft, diffImg, nil
}

// ---------------------------------------------------------------------------
// DiagnoseReference (analyze_reference.analyze).

// DiagnoseOptions configures DiagnoseReference.
type DiagnoseOptions struct {
	ReferencePath          string
	DraftPath              string
	OutDir                 string
	BaselinePath           string
	PreviewObservationPath string
	RegionsPath            string
	ColorProbesPath        string
	StyleRegionsPath       string
	FocusRegion            string
	FocusMaskPath          string
	LineDetail             bool
	AlphaMode              string // default "composite"
	Background             string // default "#a18b92"
	EdgeThreshold          int    // default 24
	EdgeRadius             int    // default 3 (when !EdgeRadiusSet and EdgeRadius == 0)
	EdgeRadiusSet          bool   // set true when EdgeRadius is explicitly provided (allows 0)
	ColorThreshold         int    // default 24
	CellSize               int    // default 64
	MaxHotspots            int    // default 12
	Previews               int    // default 0
	// Optional project linking via dezirobroso engine:
	DraftProject    string
	DraftRev        string
	DraftProposal   string
	BaselineProject string
	BaselineRev     string
	Engine          string
	Runner          EngineRunner
}

func rankRegionHotspots(records []RegionMeasurement, scoreFn func(RegionMeasurement) int, limit int) []RegionMeasurement {
	cp := append([]RegionMeasurement(nil), records...)
	sort.SliceStable(cp, func(i, j int) bool { return scoreFn(cp[i]) > scoreFn(cp[j]) })
	out := make([]RegionMeasurement, 0, min(len(cp), limit))
	for i := 0; i < min(len(cp), limit); i++ {
		if scoreFn(cp[i]) > 0 {
			out = append(out, cp[i])
		}
	}
	return out
}

type diagPicker interface {
	sourceMap() map[string]any
	hits(points [][2]int, batchLimit int) (map[[2]int]any, error)
}

type diagProjectPicker struct {
	runner   EngineRunner
	engine   string
	project  string
	identity map[string]any
	source   map[string]any
}

func newDiagProjectPicker(runner EngineRunner, engine, project, revision string, diagImg *RGBA, label string) (*diagProjectPicker, error) {
	fi, err := os.Stat(project)
	if err != nil || !fi.IsDir() {
		return nil, fmt.Errorf("%s project must be a directory: %s", label, project)
	}
	tmpDir, err := os.MkdirTemp("", "refdiag-project-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)
	pngPath := filepath.Join(tmpDir, "project-render.png")
	args := []string{"export", "-format", "png", "-timeout", "2m"}
	if revision != "" {
		args = append(args, "-rev", revision)
	}
	args = append(args, "-out", pngPath, project)
	exported, err := runner(engine, args...)
	if err != nil {
		return nil, err
	}
	identity, err := SnapshotIdentity(exported)
	if err != nil {
		return nil, err
	}
	rgba, _, err := ReadRGBA(pngPath)
	if err != nil {
		return nil, err
	}
	if rgba.W != diagImg.W || rgba.H != diagImg.H || !bytes.Equal(rgba.Pix, diagImg.Pix) {
		return nil, fmt.Errorf("%s project revision %v does not reproduce the input image's RGBA pixels", label, identity["revision_id"])
	}
	src := map[string]any{
		"path":                          project,
		"verified_matching_rgba_pixels": true,
	}
	for k, v := range identity {
		src[k] = v
	}
	return &diagProjectPicker{
		runner:   runner,
		engine:   engine,
		project:  project,
		identity: identity,
		source:   src,
	}, nil
}

func (p *diagProjectPicker) sourceMap() map[string]any { return p.source }

func (p *diagProjectPicker) hits(points [][2]int, batchLimit int) (map[[2]int]any, error) {
	revID, _ := p.identity["revision_id"].(string)
	verify := func(res map[string]any) error {
		got, err := SnapshotIdentity(res)
		if err != nil || !jsonEqualAny(got, p.identity) {
			return errors.New("the project snapshot changed between rendering and hotspot lookup")
		}
		return nil
	}
	return queryDiagPickHits(p.runner, p.engine, p.project, []string{"-rev", revID}, points, batchLimit, verify)
}

type diagProposalPicker struct {
	runner   EngineRunner
	engine   string
	project  string
	path     string
	identity map[string]any
	source   map[string]any
}

func newDiagProposalPicker(base *diagProjectPicker, proposalPath string, preview *PreviewEvidence) (*diagProposalPicker, error) {
	fi, err := os.Stat(proposalPath)
	if err != nil || fi.IsDir() {
		return nil, fmt.Errorf("draft proposal must be a file: %s", proposalPath)
	}
	identity := map[string]any{
		"base":                    preview.Base,
		"render_profile":          preview.RenderProfile,
		"candidate_digest":        preview.CandidateDigest,
		"candidate_render_digest": preview.CandidateRenderDigest,
		"project_id":              base.identity["project_id"],
	}
	src := map[string]any{
		"path":                          proposalPath,
		"verified_matching_rgba_pixels": false,
	}
	for k, v := range identity {
		src[k] = v
	}
	return &diagProposalPicker{
		runner:   base.runner,
		engine:   base.engine,
		project:  base.project,
		path:     proposalPath,
		identity: identity,
		source:   src,
	}, nil
}

func (p *diagProposalPicker) sourceMap() map[string]any { return p.source }

func (p *diagProposalPicker) hits(points [][2]int, batchLimit int) (map[[2]int]any, error) {
	verify := func(res map[string]any) error {
		for k, want := range p.identity {
			if !jsonEqualAny(res[k], want) {
				return errors.New("the frozen proposal or its rendered pixels do not match the preview observation")
			}
		}
		p.source["verified_matching_rgba_pixels"] = true
		p.source["revision_id"] = res["revision_id"]
		if aw, ok := res["actual_write_ids"]; ok && aw != nil {
			p.source["actual_write_ids"] = aw
		} else {
			p.source["actual_write_ids"] = []any{}
		}
		return nil
	}
	return queryDiagPickHits(p.runner, p.engine, p.project, []string{"-proposal", p.path}, points, batchLimit, verify)
}

func jsonEqualAny(a, b any) bool {
	ab, err1 := json.Marshal(a)
	bb, err2 := json.Marshal(b)
	return err1 == nil && err2 == nil && bytes.Equal(ab, bb)
}

func queryDiagPickHits(
	runner EngineRunner,
	engine, project string,
	sourceFlags []string,
	points [][2]int,
	batchLimit int,
	verify func(map[string]any) error,
) (map[[2]int]any, error) {
	found := make(map[[2]int]any, len(points))
	if len(points) == 0 {
		return found, nil
	}
	checkRecord := func(pt [2]int, raw any) (any, error) {
		rec, ok := raw.(map[string]any)
		if !ok {
			return nil, errors.New("the project engine did not return the requested pixel lookup")
		}
		xy, okXY := rec["xy"].([]any)
		if !okXY || len(xy) != 2 {
			return nil, errors.New("the project engine did not return the requested pixel lookup")
		}
		rx, okX := jsonInt(xy[0])
		ry, okY := jsonInt(xy[1])
		hits, okH := rec["hits"].([]any)
		if !okX || !okY || rx != pt[0] || ry != pt[1] || !okH {
			return nil, errors.New("the project engine did not return the requested pixel lookup")
		}
		if len(hits) == 0 {
			return nil, nil
		}
		return hits[0], nil
	}
	common := append([]string{"pick"}, sourceFlags...)
	common = append(common, "-limit", "1")
	if batchLimit <= 0 {
		for _, pt := range points {
			args := append(append([]string(nil), common...), "-at", fmt.Sprintf("%d,%d", pt[0], pt[1]), project)
			res, err := runner(engine, args...)
			if err != nil {
				return nil, err
			}
			if err := verify(res); err != nil {
				return nil, err
			}
			h, err := checkRecord(pt, res)
			if err != nil {
				return nil, err
			}
			found[pt] = h
		}
		return found, nil
	}
	tmpDir, err := os.MkdirTemp("", "refdiag-hlinks-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)
	ptsPath := filepath.Join(tmpDir, "points.json")
	for start := 0; start < len(points); start += batchLimit {
		batch := points[start:min(start+batchLimit, len(points))]
		if err := WriteJSON(ptsPath, batch); err != nil {
			return nil, err
		}
		args := append(append([]string(nil), common...), "-points", ptsPath, project)
		res, err := runner(engine, args...)
		if err != nil {
			return nil, err
		}
		if err := verify(res); err != nil {
			return nil, err
		}
		records, ok := res["points"].([]any)
		if !ok || len(records) != len(batch) {
			return nil, errors.New("the project engine returned the wrong number of pixel lookups")
		}
		for i, pt := range batch {
			h, err := checkRecord(pt, records[i])
			if err != nil {
				return nil, err
			}
			found[pt] = h
		}
	}
	return found, nil
}

type pendingHotspotLink struct {
	attach  func(kind string, samples []any)
	kind    string
	points  [][2]int
	pickers map[string]diagPicker
}

type diagHotspotLinks struct {
	pending []pendingHotspotLink
	points  map[diagPicker]map[[2]int]struct{}
}

func newDiagHotspotLinks() *diagHotspotLinks {
	return &diagHotspotLinks{points: make(map[diagPicker]map[[2]int]struct{})}
}

func (hl *diagHotspotLinks) addBox(
	box Box,
	attach func(kind string, samples []any),
	errorKind string,
	mask *Gray,
	pickers map[string]diagPicker,
	selection *Gray,
	origin [2]int,
) {
	m := mask
	if selection != nil {
		m = Darker(m, selection)
	}
	pts := SampleErrorPixels(m, box, origin, SamplesPerHotspot)
	if len(pts) > 0 {
		for _, p := range pickers {
			set, ok := hl.points[p]
			if !ok {
				set = make(map[[2]int]struct{})
				hl.points[p] = set
			}
			for _, pt := range pts {
				set[pt] = struct{}{}
			}
		}
	}
	hl.pending = append(hl.pending, pendingHotspotLink{
		attach:  attach,
		kind:    errorKind,
		points:  pts,
		pickers: pickers,
	})
}

func (hl *diagHotspotLinks) resolve(runner EngineRunner, engine string) error {
	found := make(map[diagPicker]map[[2]int]any, len(hl.points))
	if len(hl.points) > 0 {
		caps, err := runner(engine, "capabilities")
		if err != nil {
			return err
		}
		batchLimit := 0
		if rawLim, ok := caps["pixel_pick_max_points"]; ok && rawLim != nil {
			if _, isBool := rawLim.(bool); isBool {
				return errors.New("project engine returned an invalid pick batch limit")
			}
			v, okInt := jsonInt(rawLim)
			if !okInt || v < 0 {
				return errors.New("project engine returned an invalid pick batch limit")
			}
			batchLimit = v
		}
		for picker, ptSet := range hl.points {
			pts := make([][2]int, 0, len(ptSet))
			for pt := range ptSet {
				pts = append(pts, pt)
			}
			sort.Slice(pts, func(i, j int) bool {
				if pts[i][0] != pts[j][0] {
					return pts[i][0] < pts[j][0]
				}
				return pts[i][1] < pts[j][1]
			})
			res, err := picker.hits(pts, batchLimit)
			if err != nil {
				return err
			}
			found[picker] = res
		}
	}
	for _, item := range hl.pending {
		samples := make([]any, len(item.points))
		for i, pt := range item.points {
			entry := map[string]any{"xy": [2]int{pt[0], pt[1]}}
			for name, picker := range item.pickers {
				entry[name] = found[picker][pt]
			}
			samples[i] = entry
		}
		item.attach(item.kind, samples)
	}
	return nil
}

// DiagnoseReference runs full reference vs draft diagnostics, writing overlays,
// optional hotspot previews, and diagnostics.json into opts.OutDir.
func DiagnoseReference(opts DiagnoseOptions) (map[string]any, error) {
	if opts.AlphaMode == "" {
		opts.AlphaMode = "composite"
	}
	if opts.AlphaMode != "composite" && opts.AlphaMode != "stored-rgb" {
		return nil, fmt.Errorf("invalid alpha mode: %q", opts.AlphaMode)
	}
	if opts.Background == "" {
		opts.Background = "#a18b92"
	}
	if opts.EdgeThreshold == 0 {
		opts.EdgeThreshold = 24
	}
	if !opts.EdgeRadiusSet && opts.EdgeRadius == 0 {
		opts.EdgeRadius = 3
	}
	if opts.ColorThreshold == 0 {
		opts.ColorThreshold = 24
	}
	if opts.CellSize == 0 {
		opts.CellSize = 64
	}
	if opts.MaxHotspots == 0 {
		opts.MaxHotspots = 12
	}
	if opts.EdgeThreshold < 1 || opts.EdgeThreshold > 255 || opts.ColorThreshold < 1 || opts.ColorThreshold > 255 {
		return nil, errors.New("edge and color thresholds must be between 1 and 255")
	}
	if opts.EdgeRadius < 0 || opts.EdgeRadius > 16 {
		return nil, errors.New("edge radius must be between 0 and 16 pixels")
	}
	if opts.CellSize < 16 || opts.MaxHotspots < 1 {
		return nil, errors.New("cell size must be at least 16 pixels and the hotspot limit must be positive")
	}
	if opts.Previews < 0 || opts.Previews > opts.MaxHotspots {
		return nil, errors.New("preview count must be between zero and the hotspot limit")
	}
	if (opts.DraftRev != "" && opts.DraftProject == "") || (opts.BaselineRev != "" && opts.BaselineProject == "") {
		return nil, errors.New("project revision flags require the corresponding project directory")
	}
	if opts.BaselineProject != "" && opts.BaselinePath == "" {
		return nil, errors.New("--baseline-project requires --baseline")
	}
	if opts.PreviewObservationPath != "" && opts.BaselinePath == "" {
		return nil, errors.New("--preview-observation requires --baseline")
	}
	if opts.DraftProposal != "" && (opts.DraftProject != "" || opts.BaselineProject == "" || opts.PreviewObservationPath == "") {
		return nil, errors.New("--draft-proposal requires --baseline-project and --preview-observation and excludes --draft-project")
	}

	bg, err := ParseColor(opts.Background)
	if err != nil {
		return nil, err
	}
	refRGBA, refSrc, err := ReadRGBA(opts.ReferencePath)
	if err != nil {
		return nil, err
	}
	draftRGBA, draftSrc, err := ReadRGBA(opts.DraftPath)
	if err != nil {
		return nil, err
	}
	if refRGBA.W != draftRGBA.W || refRGBA.H != draftRGBA.H {
		return nil, fmt.Errorf("images must have the same pixel size after orientation: (%d, %d) vs (%d, %d)",
			refRGBA.W, refRGBA.H, draftRGBA.W, draftRGBA.H)
	}
	w, h := refRGBA.W, refRGBA.H
	fullBox := Box{0, 0, w, h}

	styleRegions, styleOrder, err := ReadRegionsJSON(opts.StyleRegionsPath, w, h)
	if err != nil {
		return nil, err
	}
	var colorProbes map[string]ColorProbeSpec
	var colorProbeOrder []string
	var colorProbeSrc FileRecord
	if opts.ColorProbesPath != "" {
		colorProbes, colorProbeOrder, colorProbeSrc, err = ReadColorProbesJSON(opts.ColorProbesPath, w, h)
		if err != nil {
			return nil, err
		}
	}
	var baselineRGBA *RGBA
	var baselineSrc FileRecord
	if opts.BaselinePath != "" {
		baselineRGBA, baselineSrc, err = ReadRGBA(opts.BaselinePath)
		if err != nil {
			return nil, err
		}
		if baselineRGBA.W != w || baselineRGBA.H != h {
			return nil, fmt.Errorf("baseline must have the same pixel size after orientation: (%d, %d) vs (%d, %d)",
				baselineRGBA.W, baselineRGBA.H, w, h)
		}
	}
	regions, _, err := ReadRegionsJSON(opts.RegionsPath, w, h)
	if err != nil {
		return nil, err
	}
	focusBox := fullBox
	if opts.FocusRegion != "" {
		b, ok := regions[opts.FocusRegion]
		if !ok {
			return nil, fmt.Errorf("focus region %q was not defined by --regions", opts.FocusRegion)
		}
		focusBox = b
	}

	focusDetails := map[string]any{
		"region":   nil,
		"box_xyxy": focusBox,
	}
	if opts.FocusRegion != "" {
		focusDetails["region"] = opts.FocusRegion
	}

	var selection *Gray
	if opts.FocusMaskPath != "" {
		mask, maskInfo, err := ReadFocusMask(opts.FocusMaskPath, w, h)
		if err != nil {
			return nil, err
		}
		selection = NewGray(w, h)
		selection.Paste(mask.Crop(focusBox), focusBox[0], focusBox[1])
		samplePx := selection.Count()
		if samplePx == 0 {
			return nil, errors.New("focus mask selects no pixels inside the focus rectangle")
		}
		focusDetails["mask"] = maskInfo
		focusDetails["sample_pixels"] = samplePx
	} else if opts.FocusRegion != "" {
		selection = NewGray(w, h)
		selection.Fill(focusBox, 255)
	}

	var previewEv *PreviewEvidence
	var footprint *Gray
	if opts.PreviewObservationPath != "" {
		ev, fp, err := VerifyPreview(opts.PreviewObservationPath, baselineRGBA, draftRGBA)
		if err != nil {
			return nil, err
		}
		previewEv = &ev
		footprint = fp
	} else if baselineRGBA != nil && selection != nil {
		footprint = ChangedPixelMask(baselineRGBA, draftRGBA)
	}

	reference := ComparisonRGB(refRGBA, bg, opts.AlphaMode)
	draft := ComparisonRGB(draftRGBA, bg, opts.AlphaMode)
	measure, maps := DifferenceMaps(reference, draft, opts.EdgeThreshold, opts.EdgeRadius, opts.ColorThreshold)

	if opts.FocusMaskPath != "" {
		focusDetails["measurement"] = measure(focusBox, selection)
	}
	tiles := TileBoxes(focusBox, opts.CellSize)
	records := make([]RegionMeasurement, len(tiles))
	for i, tb := range tiles {
		records[i] = measure(tb, selection)
	}

	contourHotspots := rankRegionHotspots(records, func(r RegionMeasurement) int {
		return r.Contours.ReferenceUnmatchedPixels + r.Contours.DraftUnmatchedPixels
	}, opts.MaxHotspots)
	appearanceHotspots := rankRegionHotspots(records, func(r RegionMeasurement) int {
		return r.Appearance.InteriorColorErrorPixels
	}, opts.MaxHotspots)

	overlays := map[string]map[string]string{
		"contours":            {"file": "contours.png", "reference_unmatched": "#31dbca", "draft_unmatched": "#ff537b"},
		"interior_appearance": {"file": "appearance.png", "interior_color_error": "#ffc14f"},
	}
	var bgSetting any
	if opts.AlphaMode == "composite" {
		bgSetting = [3]int{int(bg[0]), int(bg[1]), int(bg[2])}
	}
	regMeasurements := make(map[string]RegionMeasurement, len(regions))
	for name, box := range regions {
		regMeasurements[name] = measure(box, nil)
	}

	report := map[string]any{
		"format":      "dezirobroso-reference-diagnostics-v1",
		"reference":   refSrc,
		"draft":       draftSrc,
		"canvas_size": [2]int{w, h},
		"settings": map[string]any{
			"edge_threshold_luminance":             opts.EdgeThreshold,
			"edge_match_radius_pixels":             opts.EdgeRadius,
			"interior_color_max_channel_threshold": opts.ColorThreshold,
			"alpha_mode":                           opts.AlphaMode,
			"background_rgb":                       bgSetting,
			"cell_size_pixels":                     opts.CellSize,
			"hotspot_limit_per_kind":               opts.MaxHotspots,
		},
		"whole_image":         measure(fullBox, nil),
		"regions":             regMeasurements,
		"focus":               focusDetails,
		"contour_hotspots":    contourHotspots,
		"appearance_hotspots": appearanceHotspots,
		"overlays":            overlays,
	}

	// Check all output paths are distinct from each other and all inputs.
	contourPath := filepath.Join(opts.OutDir, "contours.png")
	appearancePath := filepath.Join(opts.OutDir, "appearance.png")
	reportPath := filepath.Join(opts.OutDir, "diagnostics.json")
	inputSet := map[string]bool{}
	for _, p := range []string{
		opts.ReferencePath, opts.DraftPath, opts.RegionsPath, opts.FocusMaskPath,
		opts.BaselinePath, opts.PreviewObservationPath, opts.DraftProposal,
		opts.ColorProbesPath, opts.StyleRegionsPath,
	} {
		if p != "" {
			if abs, err := filepath.Abs(p); err == nil {
				inputSet[abs] = true
			}
		}
	}
	plannedOutputs := []string{contourPath, appearancePath, reportPath}
	for rank := 1; rank <= opts.Previews; rank++ {
		plannedOutputs = append(plannedOutputs,
			filepath.Join(opts.OutDir, fmt.Sprintf("contour-%02d.png", rank)),
			filepath.Join(opts.OutDir, fmt.Sprintf("appearance-%02d.png", rank)),
		)
		if opts.LineDetail {
			plannedOutputs = append(plannedOutputs, filepath.Join(opts.OutDir, fmt.Sprintf("line-detail-%02d.png", rank)))
		}
	}
	if opts.LineDetail {
		plannedOutputs = append(plannedOutputs, filepath.Join(opts.OutDir, LineDetailOverlayName))
	}
	if opts.FocusMaskPath != "" {
		plannedOutputs = append(plannedOutputs,
			filepath.Join(opts.OutDir, "focus-contours.png"),
			filepath.Join(opts.OutDir, "focus-appearance.png"),
		)
	}
	if opts.BaselinePath != "" {
		for _, fn := range ChangeOverlays {
			plannedOutputs = append(plannedOutputs, filepath.Join(opts.OutDir, fn))
		}
		if opts.FocusRegion != "" || opts.FocusMaskPath != "" {
			plannedOutputs = append(plannedOutputs, filepath.Join(opts.OutDir, EditErrorOverlayName))
			if opts.Previews > 0 {
				for _, fn := range EditScopePreviews {
					plannedOutputs = append(plannedOutputs, filepath.Join(opts.OutDir, fn))
				}
			}
		}
	}
	if opts.Previews > 0 {
		for i := range styleOrder {
			plannedOutputs = append(plannedOutputs, filepath.Join(opts.OutDir, fmt.Sprintf("style-sample-%02d.png", i+1)))
		}
		for i := range colorProbeOrder {
			plannedOutputs = append(plannedOutputs, filepath.Join(opts.OutDir, fmt.Sprintf("color-probe-%02d.png", i+1)))
		}
	}
	destSet := make(map[string]bool, len(plannedOutputs))
	for _, p := range plannedOutputs {
		abs, err := filepath.Abs(p)
		if err != nil {
			continue
		}
		if destSet[abs] || inputSet[abs] {
			return nil, errors.New("output files must be distinct from each other and the inputs")
		}
		destSet[abs] = true
	}

	// Optional project linking via dezirobroso engine.
	runner := opts.Runner
	if runner == nil {
		runner = DefaultEngineRunner
	}
	engine := opts.Engine
	if engine == "" {
		engine = "dezirobroso"
	}
	pickers := make(map[string]diagPicker)
	var basePicker *diagProjectPicker
	var propPicker *diagProposalPicker
	if opts.DraftProject != "" {
		dp, err := newDiagProjectPicker(runner, engine, opts.DraftProject, opts.DraftRev, draftRGBA, "draft")
		if err != nil {
			return nil, err
		}
		pickers["draft"] = dp
	}
	if opts.BaselineProject != "" {
		baseRev := opts.BaselineRev
		if previewEv != nil && baseRev == "" {
			if num, ok := jsonInt(previewEv.Base["number"]); ok {
				baseRev = parseRevisionFlag(num)
			}
		}
		bp, err := newDiagProjectPicker(runner, engine, opts.BaselineProject, baseRev, baselineRGBA, "baseline")
		if err != nil {
			return nil, err
		}
		if previewEv != nil {
			if !jsonEqualAny(bp.identity["revision"], previewEv.Base) || bp.identity["render_profile"] != previewEv.RenderProfile {
				return nil, errors.New("baseline project revision does not match the preview base")
			}
		}
		basePicker = bp
		pickers["baseline"] = bp
	}
	if opts.DraftProposal != "" {
		pp, err := newDiagProposalPicker(basePicker, opts.DraftProposal, previewEv)
		if err != nil {
			return nil, err
		}
		propPicker = pp
		pickers["draft"] = pp
	}
	links := newDiagHotspotLinks()
	if draftPicker, ok := pickers["draft"]; ok {
		dpMap := map[string]diagPicker{"draft": draftPicker}
		for i := 0; i < min(len(contourHotspots), HotspotLinkLimit); i++ {
			idx := i
			attach := func(kind string, samples []any) {
				if contourHotspots[idx].ProjectSamples == nil {
					contourHotspots[idx].ProjectSamples = map[string][]any{}
				}
				contourHotspots[idx].ProjectSamples[kind] = samples
			}
			links.addBox(contourHotspots[idx].BoxXYXY, attach, "reference_unmatched", maps.ReferenceUnmatched, dpMap, selection, [2]int{})
			links.addBox(contourHotspots[idx].BoxXYXY, attach, "draft_unmatched", maps.DraftUnmatched, dpMap, selection, [2]int{})
		}
		for i := 0; i < min(len(appearanceHotspots), HotspotLinkLimit); i++ {
			idx := i
			attach := func(kind string, samples []any) {
				if appearanceHotspots[idx].ProjectSamples == nil {
					appearanceHotspots[idx].ProjectSamples = map[string][]any{}
				}
				appearanceHotspots[idx].ProjectSamples[kind] = samples
			}
			links.addBox(appearanceHotspots[idx].BoxXYXY, attach, "interior_color_error", maps.InteriorColorError, dpMap, selection, [2]int{})
		}
	}
	if len(pickers) > 0 {
		sources := make(map[string]any, len(pickers))
		for name, p := range pickers {
			sources[name] = p.sourceMap()
		}
		report["project_linking"] = map[string]any{
			"sources":                  sources,
			"linked_hotspots_per_list": HotspotLinkLimit,
			"samples_per_error_kind":   SamplesPerHotspot,
		}
	}

	var baselineRGB *RGB
	var baselineInterior *Gray
	var changeHighlights map[string][]OverlayHighlight
	type errorMaskItem struct {
		bounds Box
		labels *Gray
	}
	var editErrMasks map[string]errorMaskItem
	var editErrHotspots map[string]map[string]any

	if baselineRGBA != nil {
		baselineRGB = ComparisonRGB(baselineRGBA, bg, opts.AlphaMode)
		baseMeasure, baseMaps := DifferenceMaps(reference, baselineRGB, opts.EdgeThreshold, opts.EdgeRadius, opts.ColorThreshold)
		baselineInterior = baseMaps.Interior

		commonInt := Darker(baseMaps.Interior, maps.Interior)
		kindChanges := make(map[string]map[string]*Gray, 3)
		for _, spec := range []struct {
			name   string
			before *Gray
			after  *Gray
		}{
			{"reference_unmatched", baseMaps.ReferenceUnmatched, maps.ReferenceUnmatched},
			{"draft_unmatched", baseMaps.DraftUnmatched, maps.DraftUnmatched},
			{"interior_color_error", baseMaps.InteriorColorError, maps.InteriorColorError},
		} {
			res := Subtract(spec.before, spec.after)
			intro := Subtract(spec.after, spec.before)
			if spec.name == "interior_color_error" {
				res = Darker(res, commonInt)
				intro = Darker(intro, commonInt)
			}
			kindChanges[spec.name] = map[string]*Gray{"resolved": res, "introduced": intro}
		}

		countMask := func(m *Gray, box Box, sel *Gray) int {
			cnt := 0
			var selP []uint8
			if sel != nil {
				selP = sel.Pix
			}
			mp := m.Pix
			for y := box[1]; y < box[3]; y++ {
				row := y * w
				for x := box[0]; x < box[2]; x++ {
					i := row + x
					if mp[i] == 255 && (selP == nil || selP[i] != 0) {
						cnt++
					}
				}
			}
			return cnt
		}
		measureChanges := func(box Box, draftRec RegionMeasurement, sel *Gray) map[string]any {
			baseRec := baseMeasure(box, sel)
			errPx := make(map[string]map[string]int, 3)
			for kind, dirs := range kindChanges {
				errPx[kind] = map[string]int{
					"resolved":   countMask(dirs["resolved"], box, sel),
					"introduced": countMask(dirs["introduced"], box, sel),
				}
			}
			return map[string]any{
				"box_xyxy":                box,
				"mean_rgb_absolute_error": ComputeMetricChange(baseRec.MeanRGBAbsoluteError, draftRec.MeanRGBAbsoluteError, 3),
				"reference_edge_recall":   ComputeMetricChange(baseRec.Contours.ReferenceEdgeRecall, draftRec.Contours.ReferenceEdgeRecall, 4),
				"draft_edge_precision":    ComputeMetricChange(baseRec.Contours.DraftEdgePrecision, draftRec.Contours.DraftEdgePrecision, 4),
				"common_interior_pixels":  countMask(commonInt, box, sel),
				"error_pixels":            errPx,
			}
		}

		display := map[string]map[string]*Gray{
			"contours": {
				"resolved":   Lighter(kindChanges["reference_unmatched"]["resolved"], kindChanges["draft_unmatched"]["resolved"]),
				"introduced": Lighter(kindChanges["reference_unmatched"]["introduced"], kindChanges["draft_unmatched"]["introduced"]),
			},
			"interior_appearance": kindChanges["interior_color_error"],
		}
		changeHotspots := make(map[string]map[string][]map[string]any, 2)
		changeHighlights = make(map[string][]OverlayHighlight, 2)
		for _, kind := range []string{"contours", "interior_appearance"} {
			changeHotspots[kind] = make(map[string][]map[string]any, 2)
			for _, dir := range []string{"resolved", "introduced"} {
				m := display[kind][dir]
				focused := m
				if selection != nil {
					focused = Darker(m, selection)
				}
				var list []map[string]any
				for _, tb := range tiles {
					px := focused.Crop(tb).Count()
					if px > 0 {
						list = append(list, map[string]any{"box_xyxy": tb, "pixels": px})
					}
				}
				sort.SliceStable(list, func(i, j int) bool { return list[i]["pixels"].(int) > list[j]["pixels"].(int) })
				if len(list) > opts.MaxHotspots {
					list = list[:opts.MaxHotspots]
				}
				if list == nil {
					list = []map[string]any{}
				}
				changeHotspots[kind][dir] = list
				if len(pickers) > 0 {
					for i := 0; i < min(len(list), HotspotLinkLimit); i++ {
						spot := list[i]
						links.addBox(spot["box_xyxy"].(Box), func(k string, samples []any) {
							ps, _ := spot["project_samples"].(map[string][]any)
							if ps == nil {
								ps = map[string][]any{}
								spot["project_samples"] = ps
							}
							ps[k] = samples
						}, kind, focused, pickers, nil, [2]int{})
					}
				}
				changeHighlights[kind] = append(changeHighlights[kind], OverlayHighlight{
					Color: MustColor(ChangeColors[dir]), Mask: focused,
				})
			}
		}

		compRegions := make(map[string]any, len(regMeasurements))
		for name, dr := range regMeasurements {
			compRegions[name] = measureChanges(dr.BoxXYXY, dr, nil)
		}
		comparison := map[string]any{
			"baseline":    baselineSrc,
			"whole_image": measureChanges(fullBox, report["whole_image"].(RegionMeasurement), nil),
			"regions":     compRegions,
			"focus":       measureChanges(focusBox, measure(focusBox, selection), selection),
			"hotspots":    changeHotspots,
			"overlays": map[string]map[string]string{
				"contours":            {"file": ChangeOverlays["contours"], "resolved": ChangeColors["resolved"], "introduced": ChangeColors["introduced"]},
				"interior_appearance": {"file": ChangeOverlays["interior_appearance"], "resolved": ChangeColors["resolved"], "introduced": ChangeColors["introduced"]},
			},
		}

		if selection != nil {
			inside := Darker(footprint, selection)
			outside := Subtract(footprint, selection)
			scope := make(map[string]EditScopeEntry, 2)
			editErrMasks = make(map[string]errorMaskItem)
			editErrHotspots = make(map[string]map[string]any)
			for _, item := range []struct {
				name string
				mask *Gray
			}{{"inside_focus", inside}, {"outside_focus", outside}} {
				m, b, labels := MeasureFootprint(item.mask, reference, baselineRGB, draft, true)
				scope[item.name] = EditScopeEntry{
					ChangedRGBAPixels:    m.LowerError + m.HigherError + m.EqualError,
					BoundsXYXY:           b,
					FootprintMeasurement: m,
				}
				if labels != nil && (m.LowerError > 0 || m.HigherError > 0) {
					editErrMasks[item.name] = errorMaskItem{bounds: *b, labels: labels}
					// Best hotspot tile by (higher_error, lower_error).
					labelTiles := TileBoxes(Box{0, 0, labels.W, labels.H}, opts.CellSize)
					bestTile := labelTiles[0]
					bestH, bestL := -1, -1
					for _, tb := range labelTiles {
						hist := labels.Crop(tb).Histogram()
						hc, lc := hist[higherErrorLabel], hist[lowerErrorLabel]
						if hc > bestH || (hc == bestH && lc > bestL) {
							bestH, bestL = hc, lc
							bestTile = tb
						}
					}
					cbox := Box{bestTile[0] + b[0], bestTile[1] + b[1], bestTile[2] + b[0], bestTile[3] + b[1]}
					spot := map[string]any{
						"box_xyxy": cbox, "higher_error": bestH, "lower_error": bestL,
					}
					if len(pickers) > 0 {
						for _, kv := range []struct {
							key string
							val uint8
						}{{"lower_error", lowerErrorLabel}, {"higher_error", higherErrorLabel}} {
							labelMask := labels.Point(func(v uint8) uint8 {
								if v == kv.val {
									return 255
								}
								return 0
							})
							links.addBox(cbox, func(k string, samples []any) {
								ps, _ := spot["project_samples"].(map[string][]any)
								if ps == nil {
									ps = map[string][]any{}
									spot["project_samples"] = ps
								}
								ps[k] = samples
							}, kv.key, labelMask, pickers, nil, [2]int{b[0], b[1]})
						}
					}
					editErrHotspots[item.name] = spot
				}
			}
			comparison["edit_scope"] = scope
		}
		if previewEv != nil {
			fpMeas := MeasurePreviewFootprint(footprint, reference, baselineRGB, draft)
			previewEv.EditFootprint = &fpMeas
			comparison["preview"] = previewEv
		}
		report["comparison"] = comparison
	}

	var probeResults map[string]*ColorProbeResult
	var probeDiffs map[string][2]*Gray
	if colorProbes != nil {
		probeResults, probeDiffs = CompareColorProbes(colorProbes, reference, draft, maps.Interior, baselineRGB, baselineInterior)
		if len(pickers) > 0 {
			for idx, spec := range []struct {
				kind string
				get  func(*ColorProbeResult) int
			}{
				{"reference_only", func(r *ColorProbeResult) int { return r.Draft.MissingMatchPixels }},
				{"draft_only", func(r *ColorProbeResult) int { return r.Draft.ExtraMatchPixels }},
			} {
				ranked := append([]string(nil), colorProbeOrder...)
				sort.SliceStable(ranked, func(i, j int) bool {
					return spec.get(probeResults[ranked[i]]) > spec.get(probeResults[ranked[j]])
				})
				for _, name := range ranked[:min(len(ranked), HotspotLinkLimit)] {
					item := probeResults[name]
					if spec.get(item) == 0 {
						break
					}
					probeItem := item
					links.addBox(probeItem.BoxXYXY, func(k string, samples []any) {
						if probeItem.ProjectSamples == nil {
							probeItem.ProjectSamples = map[string][]any{}
						}
						probeItem.ProjectSamples[k] = samples
					}, spec.kind, probeDiffs[name][idx], pickers, nil, [2]int{probeItem.BoxXYXY[0], probeItem.BoxXYXY[1]})
				}
			}
		}
		report["color_probes"] = map[string]any{
			"source":         colorProbeSrc,
			"match_rule":     "every RGB channel within max_channel_delta of the chosen swatch, inclusive",
			"preview_colors": map[string]string{"reference_only": ChangeColors["resolved"], "draft_only": ChangeColors["introduced"]},
			"probes":         probeResults,
		}
	}

	var styleReport StyleReport
	if len(styleRegions) > 0 {
		styleReport, err = CompareStyleSamples(styleRegions, reference, draft, baselineRGB, 1)
		if err != nil {
			return nil, err
		}
		report["style_samples"] = styleReport
	}

	var lineMaps LineCompareMasks
	var lineHotspots []LineRegionMeasurement
	if opts.LineDetail {
		refLines := DirectionalLines(reference, false)
		draftLines := DirectionalLines(draft, false)
		measureLines, lm := CompareLineMasks(refLines, draftLines, LineMatchRadius, LineCompareOptions{})
		lineMaps = lm
		lineRegions := make(map[string]LineRegionMeasurement, len(regions))
		for name, box := range regions {
			lineRegions[name] = measureLines(box, nil)
		}
		lineTiles := make([]LineRegionMeasurement, len(tiles))
		for i, tb := range tiles {
			lineTiles[i] = measureLines(tb, selection)
		}
		lineHotspots = rankLineHotspots(lineTiles, func(r LineRegionMeasurement) int {
			return r.ReferenceUnmatchedPixels + r.DraftUnmatchedPixels
		}, opts.MaxHotspots)
		ld := map[string]any{
			"settings": LineDetailSettings(LineMatchRadius, false),
			"overlay":  LineDetailOverlayName,
			"focus":    measureLines(focusBox, selection),
			"regions":  lineRegions,
		}
		if baselineRGB != nil {
			baseLines := DirectionalLines(baselineRGB, false)
			measureBaseLines, _ := CompareLineMasks(refLines, baseLines, LineMatchRadius, LineCompareOptions{})
			baseLineRegs := make(map[string]LineRegionMeasurement, len(regions))
			for name, box := range regions {
				baseLineRegs[name] = measureBaseLines(box, nil)
			}
			ld["baseline"] = map[string]any{
				"focus":   measureBaseLines(focusBox, selection),
				"regions": baseLineRegs,
			}
		}
		report["line_detail"] = ld
		report["line_detail_hotspots"] = lineHotspots
		if draftPicker, ok := pickers["draft"]; ok {
			dpMap := map[string]diagPicker{"draft": draftPicker}
			for i := 0; i < min(len(lineHotspots), HotspotLinkLimit); i++ {
				idx := i
				attach := func(k string, samples []any) {
					if lineHotspots[idx].ProjectSamples == nil {
						lineHotspots[idx].ProjectSamples = map[string][]any{}
					}
					lineHotspots[idx].ProjectSamples[k] = samples
				}
				links.addBox(lineHotspots[idx].BoxXYXY, attach, "reference_unmatched", lineMaps.ReferenceUnmatched, dpMap, selection, [2]int{})
				links.addBox(lineHotspots[idx].BoxXYXY, attach, "draft_unmatched", lineMaps.DraftUnmatched, dpMap, selection, [2]int{})
			}
		}
	}

	if err := links.resolve(runner, engine); err != nil {
		return nil, err
	}
	if propPicker != nil && propPicker.source["verified_matching_rgba_pixels"] != true {
		// A clean comparison may have no hotspot pixels to query.
		if _, err := propPicker.hits([][2]int{{0, 0}}, 0); err != nil {
			return nil, err
		}
	}

	// Write output artifacts in parallel.
	if err := os.MkdirAll(opts.OutDir, 0o755); err != nil {
		return nil, err
	}
	contourImg := OverlayImage(draft, []OverlayHighlight{
		{Color: MustColor("#31dbca"), Mask: maps.ReferenceUnmatched},
		{Color: MustColor("#ff537b"), Mask: maps.DraftUnmatched},
	})
	appearanceImg := OverlayImage(draft, []OverlayHighlight{
		{Color: MustColor("#ffc14f"), Mask: maps.InteriorColorError},
	})
	pngJobs := []pngWriteJob{
		{path: contourPath, img: contourImg.ToImage()},
		{path: appearancePath, img: appearanceImg.ToImage()},
	}
	if baselineRGBA != nil {
		for kind, filename := range ChangeOverlays {
			pngJobs = append(pngJobs, pngWriteJob{
				path: filepath.Join(opts.OutDir, filename),
				img:  OverlayImage(draft, changeHighlights[kind]).ToImage(),
			})
		}
		if selection != nil {
			diffErr := OverlayImage(draft, nil)
			var previewBg *RGB
			if opts.Previews > 0 && len(editErrMasks) > 0 {
				previewBg = diffErr.Clone()
			}
			panels := []PreviewPanel{
				{Label: "Reference", Image: reference},
				{Label: "Before", Image: baselineRGB},
				{Label: "Candidate", Image: draft},
				{Label: "Diff", Image: previewBg},
			}
			editPreviews := map[string]any{}
			for _, name := range []string{"inside_focus", "outside_focus"} {
				item, ok := editErrMasks[name]
				if !ok {
					continue
				}
				var marks []PanelMark
				for _, kv := range []struct {
					key string
					val uint8
				}{{"lower_error", lowerErrorLabel}, {"higher_error", higherErrorLabel}} {
					m := item.labels.Point(func(v uint8) uint8 {
						if v == kv.val {
							return 255
						}
						return 0
					})
					c := MustColor(EditErrorColors[kv.key])
					diffErr.PasteColor(c, item.bounds, m)
					marks = append(marks, PanelMark{Color: c, Box: item.bounds, Mask: m})
				}
				if previewBg != nil {
					spot := editErrHotspots[name]
					info, err := WriteHotspotPreview(filepath.Join(opts.OutDir, EditScopePreviews[name]),
						spot["box_xyxy"].(Box), panels, 3, marks)
					if err != nil {
						return nil, err
					}
					editPreviews[name] = map[string]any{
						"box_xyxy":      spot["box_xyxy"],
						"higher_error":  spot["higher_error"],
						"lower_error":   spot["lower_error"],
						"file":          info.File,
						"crop_box_xyxy": info.CropBoxXYXY,
						"scale":         info.Scale,
					}
				}
			}
			pngJobs = append(pngJobs, pngWriteJob{
				path: filepath.Join(opts.OutDir, EditErrorOverlayName),
				img:  diffErr.ToImage(),
			})
			report["comparison"].(map[string]any)["edit_error_map"] = map[string]any{
				"file":     EditErrorOverlayName,
				"colors":   EditErrorColors,
				"hotspots": editErrHotspots,
				"previews": editPreviews,
			}
		}
	}

	if opts.FocusMaskPath != "" {
		fcPath := filepath.Join(opts.OutDir, "focus-contours.png")
		faPath := filepath.Join(opts.OutDir, "focus-appearance.png")
		contourImg = OverlayImage(draft, []OverlayHighlight{
			{Color: MustColor("#31dbca"), Mask: Darker(maps.ReferenceUnmatched, selection)},
			{Color: MustColor("#ff537b"), Mask: Darker(maps.DraftUnmatched, selection)},
		})
		appearanceImg = OverlayImage(draft, []OverlayHighlight{
			{Color: MustColor("#ffc14f"), Mask: Darker(maps.InteriorColorError, selection)},
		})
		pngJobs = append(pngJobs,
			pngWriteJob{path: fcPath, img: contourImg.ToImage()},
			pngWriteJob{path: faPath, img: appearanceImg.ToImage()},
		)
		focusDetails["overlays"] = map[string]string{"contours": "focus-contours.png", "appearance": "focus-appearance.png"}
	}

	var linesImg *RGB
	if opts.LineDetail {
		rm, dm := lineMaps.ReferenceUnmatched, lineMaps.DraftUnmatched
		if selection != nil {
			rm = Darker(rm, selection)
			dm = Darker(dm, selection)
		}
		linesImg = OverlayImage(draft, []OverlayHighlight{
			{Color: MustColor("#31dbca"), Mask: rm},
			{Color: MustColor("#ff537b"), Mask: dm},
		})
		pngJobs = append(pngJobs, pngWriteJob{
			path: filepath.Join(opts.OutDir, LineDetailOverlayName),
			img:  linesImg.ToImage(),
		})
	}
	if err := writePNGsParallel(pngJobs); err != nil {
		return nil, err
	}

	if opts.Previews > 0 {
		for i := 0; i < min(opts.Previews, len(contourHotspots)); i++ {
			p := filepath.Join(opts.OutDir, fmt.Sprintf("contour-%02d.png", i+1))
			info, err := WriteHotspotPreview(p, contourHotspots[i].BoxXYXY, []PreviewPanel{
				{"Reference", reference}, {"Draft", draft}, {"Diff", contourImg},
			}, 1, nil)
			if err != nil {
				return nil, err
			}
			contourHotspots[i].Preview = &info
		}
		for i := 0; i < min(opts.Previews, len(appearanceHotspots)); i++ {
			p := filepath.Join(opts.OutDir, fmt.Sprintf("appearance-%02d.png", i+1))
			info, err := WriteHotspotPreview(p, appearanceHotspots[i].BoxXYXY, []PreviewPanel{
				{"Reference", reference}, {"Draft", draft}, {"Diff", appearanceImg},
			}, 1, nil)
			if err != nil {
				return nil, err
			}
			appearanceHotspots[i].Preview = &info
		}
		if opts.LineDetail {
			for i := 0; i < min(opts.Previews, len(lineHotspots)); i++ {
				p := filepath.Join(opts.OutDir, fmt.Sprintf("line-detail-%02d.png", i+1))
				info, err := WriteHotspotPreview(p, lineHotspots[i].BoxXYXY, []PreviewPanel{
					{"Reference", reference}, {"Draft", draft}, {"Diff", linesImg},
				}, 1, nil)
				if err != nil {
					return nil, err
				}
				lineHotspots[i].Preview = &info
			}
			report["line_detail_hotspots"] = lineHotspots
		}
		if colorProbes != nil {
			panels := []PreviewPanel{{"Reference", reference}}
			if baselineRGB != nil {
				panels = append(panels, PreviewPanel{"Baseline", baselineRGB})
			}
			panels = append(panels, PreviewPanel{"Draft", draft}, PreviewPanel{"Swatch diff", draft})
			for i, name := range colorProbeOrder {
				p := filepath.Join(opts.OutDir, fmt.Sprintf("color-probe-%02d.png", i+1))
				item := probeResults[name]
				diff := probeDiffs[name]
				info, err := WriteHotspotPreview(p, item.BoxXYXY, panels, 4, []PanelMark{
					{Color: MustColor(ChangeColors["resolved"]), Box: item.BoxXYXY, Mask: diff[0]},
					{Color: MustColor(ChangeColors["introduced"]), Box: item.BoxXYXY, Mask: diff[1]},
				})
				if err != nil {
					return nil, err
				}
				item.Preview = &info
			}
		}
		if len(styleRegions) > 0 {
			panels := []PreviewPanel{{"Reference", reference}}
			if baselineRGB != nil {
				panels = append(panels, PreviewPanel{"Baseline", baselineRGB})
			}
			panels = append(panels, PreviewPanel{"Draft", draft})
			for i, name := range styleOrder {
				p := filepath.Join(opts.OutDir, fmt.Sprintf("style-sample-%02d.png", i+1))
				info, err := WriteHotspotPreview(p, styleRegions[name], panels, 2, nil)
				if err != nil {
					return nil, err
				}
				entry := styleReport.Regions[name]
				entry.Preview = &info
				styleReport.Regions[name] = entry
			}
			report["style_samples"] = styleReport
		}
	}

	report["contour_hotspots"] = contourHotspots
	report["appearance_hotspots"] = appearanceHotspots
	if err := WriteJSON(reportPath, report); err != nil {
		return nil, err
	}
	return report, nil
}

// Helper for random UUID hex (used by SuggestPaintColor).
func randomUUIDHex() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x%04x%04x%04x%012x",
		binary.BigEndian.Uint32(b[0:4]),
		binary.BigEndian.Uint16(b[4:6]),
		binary.BigEndian.Uint16(b[6:8]),
		binary.BigEndian.Uint16(b[8:10]),
		b[10:16],
	)
}

func parseRevisionFlag(num int) string { return fmt.Sprintf("r%03d", num) }

func strconvItoa(v int) string { return strconv.Itoa(v) }
