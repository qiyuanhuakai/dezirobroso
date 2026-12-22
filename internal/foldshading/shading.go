package foldshading

import (
	"errors"
	"fmt"
	"math"
	"sort"
)

const interpolateModeLinear = "Linear"

// KeyformState represents a single deformed mesh keyform for a parameter.
type KeyformState struct {
	ParamName     string
	KeyIndex      int
	KeyValue      float64
	DeformedVerts [][2]float64
}

// PartInput describes a mesh part and optional dynamic fold-shadow / highlight
// companion part IDs.
type PartInput struct {
	PartID          string
	Name            string
	Role            string // "hair", "cloth", "skirt", "ribbon", etc.
	RestVerts       [][2]float64
	Tris            [][3]int
	ShadowPartID    string
	HighlightPartID string
	Keyforms        []KeyformState
}

// Options configures dynamic fold-shadow opacity and highlight slide compilation.
type Options struct {
	ShadowBaseOpacity    float64
	ShadowMaxOpacity     float64
	ShadowGain           float64
	ShadowTint           [3]float64
	HighlightBlendMode   string
	HighlightSlideGain   float64
	MaxSlidePx           float64
	CurvatureSensitivity float64
}

// DefaultOptions returns stock Inochi2D v0.8.7 compatible defaults.
func DefaultOptions() Options {
	return Options{
		ShadowBaseOpacity:    0.05,
		ShadowMaxOpacity:     0.65,
		ShadowGain:           1.0,
		ShadowTint:           [3]float64{0.38, 0.30, 0.44},
		HighlightBlendMode:   "Screen",
		HighlightSlideGain:   0.50,
		MaxSlidePx:           18.0,
		CurvatureSensitivity: 1.0,
	}
}

// OpacityChannelSpec binds a parameter's keyform values to a shadow part's opacity.
type OpacityChannelSpec struct {
	ParamName       string
	TargetPartID    string
	Values          []float32
	InterpolateMode string
}

// SlideChannelSpec binds a parameter's keyform values to a highlight part's
// local translation ("translate_x" or "translate_y").
type SlideChannelSpec struct {
	ParamName       string
	TargetPartID    string
	Property        string
	Values          []float32
	InterpolateMode string
}

// PartStyleSpec declares stock Inochi2D blend/mask/tint styling for a part.
type PartStyleSpec struct {
	PartID           string
	BlendMode        string
	MaskTargetPartID string
	BaseOpacity      float64
	Tint             *[3]float64
}

// PartShadingSummary reports peak curvature and highlight slide stats per part.
type PartShadingSummary struct {
	PartID            string
	ShadowPartID      string
	HighlightPartID   string
	PeakFoldIntensity float64
	PeakSlidePx       float64
	KeyformCount      int
}

// FoldShadingPlan is the compiled dynamic fold-shading and highlight-slide plan.
type FoldShadingPlan struct {
	Parts           []PartShadingSummary
	Styles          []PartStyleSpec
	OpacityChannels []OpacityChannelSpec
	SlideChannels   []SlideChannelSpec
}

// CompileFoldShadingPlan analyzes each part's deformed keyforms and emits stock
// Inochi2D v0.8.7 Multiply/Screen/AddGlow styles and Linear parameter bindings.
func CompileFoldShadingPlan(parts []PartInput, opts Options) (*FoldShadingPlan, error) {
	blendMode, err := normalizeOptions(&opts)
	if err != nil {
		return nil, err
	}

	plan := &FoldShadingPlan{
		Parts:           make([]PartShadingSummary, 0, len(parts)),
		Styles:          make([]PartStyleSpec, 0),
		OpacityChannels: make([]OpacityChannelSpec, 0),
		SlideChannels:   make([]SlideChannelSpec, 0),
	}

	minOp32 := float32(opts.ShadowBaseOpacity)
	maxOp32 := float32(opts.ShadowMaxOpacity)

	for pi, part := range parts {
		if part.PartID == "" {
			return nil, fmt.Errorf("foldshading: part[%d] has empty PartID", pi)
		}

		summary := PartShadingSummary{
			PartID:          part.PartID,
			ShadowPartID:    part.ShadowPartID,
			HighlightPartID: part.HighlightPartID,
			KeyformCount:    len(part.Keyforms),
		}

		if part.ShadowPartID != "" {
			tint := opts.ShadowTint
			plan.Styles = append(plan.Styles, PartStyleSpec{
				PartID:           part.ShadowPartID,
				BlendMode:        "Multiply",
				MaskTargetPartID: part.PartID,
				BaseOpacity:      opts.ShadowBaseOpacity,
				Tint:             &tint,
			})
		}

		if part.HighlightPartID != "" {
			plan.Styles = append(plan.Styles, PartStyleSpec{
				PartID:           part.HighlightPartID,
				BlendMode:        blendMode,
				MaskTargetPartID: part.PartID,
				BaseOpacity:      1.0,
			})
		}

		if part.ShadowPartID == "" && part.HighlightPartID == "" {
			plan.Parts = append(plan.Parts, summary)
			continue
		}

		// Group keyforms by ParamName and sort each group by KeyIndex.
		grouped := make(map[string][]KeyformState)
		for ki, kf := range part.Keyforms {
			if kf.ParamName == "" {
				return nil, fmt.Errorf("foldshading: part %q keyform[%d] has empty ParamName", part.PartID, ki)
			}
			grouped[kf.ParamName] = append(grouped[kf.ParamName], kf)
		}

		paramNames := make([]string, 0, len(grouped))
		for name := range grouped {
			paramNames = append(paramNames, name)
		}
		sort.Strings(paramNames)

		for _, paramName := range paramNames {
			kfs := grouped[paramName]
			sort.SliceStable(kfs, func(i, j int) bool {
				if kfs[i].KeyIndex != kfs[j].KeyIndex {
					return kfs[i].KeyIndex < kfs[j].KeyIndex
				}
				return kfs[i].KeyValue < kfs[j].KeyValue
			})

			var opVals []float32
			var txVals []float32
			var tyVals []float32
			if part.ShadowPartID != "" {
				opVals = make([]float32, len(kfs))
			}
			if part.HighlightPartID != "" {
				txVals = make([]float32, len(kfs))
				tyVals = make([]float32, len(kfs))
			}

			for i, kf := range kfs {
				metrics, err := ComputeFoldCurvature(part.RestVerts, part.Tris, kf.DeformedVerts, opts.CurvatureSensitivity)
				if err != nil {
					return nil, fmt.Errorf("foldshading: part %q param %q key %d: %w", part.PartID, paramName, kf.KeyIndex, err)
				}
				if metrics.FoldIntensity > summary.PeakFoldIntensity {
					summary.PeakFoldIntensity = metrics.FoldIntensity
				}

				if part.ShadowPartID != "" {
					t := clamp01(metrics.FoldIntensity * opts.ShadowGain)
					op := opts.ShadowBaseOpacity + (opts.ShadowMaxOpacity-opts.ShadowBaseOpacity)*t
					op = clamp(op, opts.ShadowBaseOpacity, opts.ShadowMaxOpacity)
					op32 := float32(op)
					if op32 < minOp32 {
						op32 = minOp32
					}
					if op32 > maxOp32 {
						op32 = maxOp32
					}
					opVals[i] = op32
				}

				if part.HighlightPartID != "" {
					fx, fy, mag := clampSlideVector(
						metrics.TangentShift[0]*opts.HighlightSlideGain,
						metrics.TangentShift[1]*opts.HighlightSlideGain,
						opts.MaxSlidePx,
					)
					if mag > summary.PeakSlidePx {
						summary.PeakSlidePx = mag
					}
					txVals[i] = fx
					tyVals[i] = fy
				}
			}

			if part.ShadowPartID != "" {
				plan.OpacityChannels = append(plan.OpacityChannels, OpacityChannelSpec{
					ParamName:       paramName,
					TargetPartID:    part.ShadowPartID,
					Values:          opVals,
					InterpolateMode: interpolateModeLinear,
				})
			}

			if part.HighlightPartID != "" {
				plan.SlideChannels = append(plan.SlideChannels,
					SlideChannelSpec{
						ParamName:       paramName,
						TargetPartID:    part.HighlightPartID,
						Property:        "translate_x",
						Values:          txVals,
						InterpolateMode: interpolateModeLinear,
					},
					SlideChannelSpec{
						ParamName:       paramName,
						TargetPartID:    part.HighlightPartID,
						Property:        "translate_y",
						Values:          tyVals,
						InterpolateMode: interpolateModeLinear,
					},
				)
			}
		}

		plan.Parts = append(plan.Parts, summary)
	}

	return plan, nil
}

func normalizeOptions(opts *Options) (string, error) {
	blend := opts.HighlightBlendMode
	if blend == "" {
		blend = "Screen"
	}
	if blend != "Screen" && blend != "AddGlow" {
		return "", fmt.Errorf("foldshading: unsupported HighlightBlendMode %q (must be \"Screen\" or \"AddGlow\")", blend)
	}

	if !isFinite(opts.ShadowBaseOpacity) || !isFinite(opts.ShadowMaxOpacity) {
		return "", errors.New("foldshading: shadow opacity bounds must be finite")
	}
	if opts.ShadowBaseOpacity < 0 || opts.ShadowBaseOpacity > 1 || opts.ShadowMaxOpacity < 0 || opts.ShadowMaxOpacity > 1 {
		return "", errors.New("foldshading: shadow opacity bounds must be within [0, 1]")
	}
	if opts.ShadowBaseOpacity > opts.ShadowMaxOpacity {
		return "", fmt.Errorf("foldshading: ShadowBaseOpacity (%v) > ShadowMaxOpacity (%v)", opts.ShadowBaseOpacity, opts.ShadowMaxOpacity)
	}
	if !isFinite(opts.ShadowGain) || opts.ShadowGain < 0 {
		return "", fmt.Errorf("foldshading: invalid ShadowGain %v", opts.ShadowGain)
	}
	if !isFinite(opts.HighlightSlideGain) || opts.HighlightSlideGain < 0 {
		return "", fmt.Errorf("foldshading: invalid HighlightSlideGain %v", opts.HighlightSlideGain)
	}
	if !isFinite(opts.MaxSlidePx) || opts.MaxSlidePx < 0 {
		return "", fmt.Errorf("foldshading: invalid MaxSlidePx %v", opts.MaxSlidePx)
	}
	if !isFinite(opts.CurvatureSensitivity) || opts.CurvatureSensitivity < 0 {
		return "", fmt.Errorf("foldshading: invalid CurvatureSensitivity %v", opts.CurvatureSensitivity)
	}
	if opts.CurvatureSensitivity == 0 {
		opts.CurvatureSensitivity = 1.0
	}
	for i, c := range opts.ShadowTint {
		if !isFinite(c) || c < 0 || c > 1 {
			return "", fmt.Errorf("foldshading: invalid ShadowTint[%d] %v (must be within [0, 1])", i, c)
		}
	}

	return blend, nil
}

func clampSlideVector(sx, sy, maxPx float64) (float32, float32, float64) {
	if maxPx == 0 {
		return 0, 0, 0
	}
	mag := math.Hypot(sx, sy)
	if mag > maxPx {
		scale := maxPx / mag
		sx *= scale
		sy *= scale
	}
	fx := float32(sx)
	fy := float32(sy)
	mag32 := math.Hypot(float64(fx), float64(fy))
	if mag32 > maxPx {
		// Prevent float32 rounding overshoot above maxPx.
		shrink := (maxPx / mag32) * (1.0 - 1e-6)
		fx = float32(float64(fx) * shrink)
		fy = float32(float64(fy) * shrink)
		mag32 = math.Hypot(float64(fx), float64(fy))
	}
	return fx, fy, mag32
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}
