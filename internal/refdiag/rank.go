package refdiag

import (
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"sort"
)

// RankPreviewsOptions configures RankReferencePreviews.
type RankPreviewsOptions struct {
	ReferencePath string
	BaselinePath  string
	PreviewDirs   []string
	RegionsPath   string
	FocusRegion   string
	FocusMaskPath string
	AlphaMode     string // default "composite"
	Background    string // default "#a18b92"
	OutPath       string // optional: writes report exclusively if non-empty
}

// OutsideFocusInfo reports out-of-focus pixel changes for a preview candidate.
type OutsideFocusInfo struct {
	Pixels     int  `json:"pixels"`
	BoundsXYXY *Box `json:"bounds_xyxy"`
}

// PreviewCandidateResult holds verified metrics and status for one preview directory.
type PreviewCandidateResult struct {
	Status                 string               `json:"status"`
	PreviewDir             string               `json:"preview_dir"`
	Image                  FileRecord           `json:"image"`
	CandidateDigest        string               `json:"candidate_digest"`
	CandidateRenderDigest  string               `json:"candidate_render_digest"`
	ChangedRGBAPixels      int                  `json:"changed_rgba_pixels"`
	ChangedOutsideFocus    OutsideFocusInfo     `json:"changed_outside_focus"`
	MeanRGBAbsoluteError   MetricChange         `json:"mean_rgb_absolute_error"`
	TotalChannelErrorDelta int                  `json:"total_channel_error_delta"`
	ChangedInsideFocus     FootprintMeasurement `json:"changed_inside_focus"`
}

// RankPreviewsReport is the dezirobroso-reference-preview-ranking-v1 report.
type RankPreviewsReport struct {
	Format          string                   `json:"format"`
	Status          string                   `json:"status"`
	Reference       FileRecord               `json:"reference"`
	Baseline        map[string]any           `json:"baseline"`
	Focus           map[string]any           `json:"focus"`
	Settings        map[string]any           `json:"settings"`
	RankedPreviews  []string                 `json:"ranked_previews"`
	SelectedPreview *string                  `json:"selected_preview"`
	Candidates      []PreviewCandidateResult `json:"candidates"`
}

func totalMaskedError(targetCrop, drawCrop *RGB, scoreMask *Gray) int {
	delta := DifferenceRGB(targetCrop, drawCrop)
	total := 0
	for i, on := range scoreMask.Pix {
		if on == 0 {
			continue
		}
		o := i * 3
		total += int(delta.Pix[o]) + int(delta.Pix[o+1]) + int(delta.Pix[o+2])
	}
	return total
}

// RankReferencePreviews compares frozen preview directories in a fixed focus region.
func RankReferencePreviews(opts RankPreviewsOptions) (RankPreviewsReport, error) {
	if len(opts.PreviewDirs) == 0 {
		return RankPreviewsReport{}, errors.New("supply at least one preview directory")
	}
	alphaMode := opts.AlphaMode
	if alphaMode == "" {
		alphaMode = "composite"
	}
	if alphaMode != "composite" && alphaMode != "stored-rgb" {
		return RankPreviewsReport{}, fmt.Errorf("invalid alpha mode: %q", alphaMode)
	}
	bgStr := opts.Background
	if bgStr == "" {
		bgStr = "#a18b92"
	}
	bg, err := ParseColor(bgStr)
	if err != nil {
		return RankPreviewsReport{}, err
	}

	refImg, refInfo, err := ReadRGBA(opts.ReferencePath)
	if err != nil {
		return RankPreviewsReport{}, err
	}
	baseImg, baseInfo, err := ReadRGBA(opts.BaselinePath)
	if err != nil {
		return RankPreviewsReport{}, err
	}
	if refImg.W != baseImg.W || refImg.H != baseImg.H {
		return RankPreviewsReport{}, errors.New("the reference and baseline must have the same oriented pixel dimensions")
	}
	regions, _, err := ReadRegionsJSON(opts.RegionsPath, refImg.W, refImg.H)
	if err != nil {
		return RankPreviewsReport{}, err
	}
	box, ok := regions[opts.FocusRegion]
	if !ok {
		return RankPreviewsReport{}, fmt.Errorf("focus region %q was not defined by --regions", opts.FocusRegion)
	}

	selection := NewGray(refImg.W, refImg.H)
	var maskInfo any
	if opts.FocusMaskPath != "" {
		mask, info, err := ReadFocusMask(opts.FocusMaskPath, refImg.W, refImg.H)
		if err != nil {
			return RankPreviewsReport{}, err
		}
		maskInfo = info
		selection.Paste(mask.Crop(box), box[0], box[1])
	} else {
		selection.Fill(box, 255)
	}
	selectedPx := selection.Count()
	if selectedPx == 0 {
		return RankPreviewsReport{}, errors.New("the focus selects no pixels")
	}

	target := ComparisonRGB(refImg, bg, alphaMode)
	original := ComparisonRGB(baseImg, bg, alphaMode)
	scoreMask := selection.Crop(box)
	targetCrop := target.Crop(box)
	baseError := totalMaskedError(targetCrop, original.Crop(box), scoreMask)
	divisor := float64(3 * selectedPx)

	var identity map[string]any
	candidates := make([]PreviewCandidateResult, 0, len(opts.PreviewDirs))
	for _, folder := range opts.PreviewDirs {
		candImg, srcInfo, err := ReadRGBA(filepath.Join(folder, "preview.png"))
		if err != nil {
			return RankPreviewsReport{}, err
		}
		if candImg.W != baseImg.W || candImg.H != baseImg.H {
			return RankPreviewsReport{}, fmt.Errorf("candidate %s must have the same oriented pixel dimensions as the baseline", folder)
		}
		ev, footprint, err := VerifyPreview(filepath.Join(folder, "observation.json"), baseImg, candImg)
		if err != nil {
			return RankPreviewsReport{}, err
		}
		candBase := map[string]any{
			"base":                   ev.Base,
			"render_profile":         ev.RenderProfile,
			"baseline_render_digest": ev.BaselineRenderDigest,
		}
		if identity == nil {
			identity = candBase
		} else if !reflect.DeepEqual(candBase, identity) {
			return RankPreviewsReport{}, fmt.Errorf("candidate %s does not share the same baseline project snapshot", folder)
		}
		outside := Subtract(footprint, selection)
		outsidePx := outside.Count()
		var outBounds *Box
		if b, ok := outside.Bbox(); ok {
			outBounds = &b
		}
		candRGB := ComparisonRGB(candImg, bg, alphaMode)
		errSum := totalMaskedError(targetCrop, candRGB.Crop(box), scoreMask)
		delta := errSum - baseError
		status := "no_measured_improvement"
		if outsidePx > 0 {
			status = "outside_focus"
		} else if delta < 0 {
			status = "improved"
		}
		changedInside := Darker(footprint, selection)
		baseMean := float64(baseError) / divisor
		candMean := float64(errSum) / divisor
		candidates = append(candidates, PreviewCandidateResult{
			Status:                 status,
			PreviewDir:             folder,
			Image:                  srcInfo,
			CandidateDigest:        ev.CandidateDigest,
			CandidateRenderDigest:  ev.CandidateRenderDigest,
			ChangedRGBAPixels:      ev.ChangedRGBAPixels,
			ChangedOutsideFocus:    OutsideFocusInfo{Pixels: outsidePx, BoundsXYXY: outBounds},
			MeanRGBAbsoluteError:   ComputeMetricChange(&baseMean, &candMean, 3),
			TotalChannelErrorDelta: delta,
			ChangedInsideFocus:     MeasurePreviewFootprint(changedInside, target, original, candRGB),
		})
	}

	var improved []PreviewCandidateResult
	for _, c := range candidates {
		if c.Status == "improved" {
			improved = append(improved, c)
		}
	}
	sort.SliceStable(improved, func(i, j int) bool {
		if improved[i].TotalChannelErrorDelta != improved[j].TotalChannelErrorDelta {
			return improved[i].TotalChannelErrorDelta < improved[j].TotalChannelErrorDelta
		}
		return improved[i].ChangedRGBAPixels < improved[j].ChangedRGBAPixels
	})

	rankedDirs := make([]string, len(improved))
	for i, c := range improved {
		rankedDirs[i] = c.PreviewDir
	}
	status := "keep_baseline"
	var selected *string
	if len(rankedDirs) > 0 {
		status = "improved"
		s := rankedDirs[0]
		selected = &s
	}
	var bgSetting any
	if alphaMode == "composite" {
		bgSetting = [3]int{int(bg[0]), int(bg[1]), int(bg[2])}
	}
	baselineMap := map[string]any{
		"path":                   baseInfo.Path,
		"sha256":                 baseInfo.SHA256,
		"base":                   identity["base"],
		"render_profile":         identity["render_profile"],
		"baseline_render_digest": identity["baseline_render_digest"],
	}
	report := RankPreviewsReport{
		Format:    "dezirobroso-reference-preview-ranking-v1",
		Status:    status,
		Reference: refInfo,
		Baseline:  baselineMap,
		Focus: map[string]any{
			"name":          opts.FocusRegion,
			"box_xyxy":      box,
			"sample_pixels": selectedPx,
			"mask":          maskInfo,
		},
		Settings: map[string]any{
			"alpha_mode":     alphaMode,
			"background_rgb": bgSetting,
		},
		RankedPreviews:  rankedDirs,
		SelectedPreview: selected,
		Candidates:      candidates,
	}
	if opts.OutPath != "" {
		if err := WriteJSONExclusive(opts.OutPath, report); err != nil {
			return RankPreviewsReport{}, err
		}
	}
	return report, nil
}
