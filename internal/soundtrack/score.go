// Package soundtrack composes a deterministic soundtrack for a painting replay
// timeline and muxes it into the exported MP4.
package soundtrack

import "dezirobroso/internal/timeline"

// Section kinds derived from timeline stages and explode sub-cues.
const (
	KindPaint             = "paint"
	KindReveal            = "reveal"
	KindExplode           = "explode"
	KindExplodeStart      = "explode_start"
	KindExplodePeak       = "explode_peak"
	KindExplodeReassemble = "explode_reassemble"
)

// Section is one musical section derived from a timeline stage or explode sub-cue.
type Section struct {
	ID      string
	Kind    string
	StartMS int64
	EndMS   int64
}

// Stroke is one brush event used for the optional painting foley layer.
type Stroke struct {
	StartMS int64
	EndMS   int64
	Stage   string  // timeline stage ID (e.g. guides, lineart, base_fills, shadows, highlights)
	Weight  float64 // 0..1 loudness hint derived from stroke duration
}

// Score is the neutral musical input derived from a painting timeline.
type Score struct {
	TotalMS  int64
	Sections []Section
	Strokes  []Stroke
}

// FromTimeline converts a painting timeline into a musical score: one section per
// stage, explode sub-cues for the 2.5D breakdown, and one stroke per brush event.
func FromTimeline(tl timeline.Timeline) Score {
	score := Score{TotalMS: tl.TotalDurationMS}
	for _, st := range tl.Stages {
		kind := KindPaint
		switch st.ID {
		case "reveal":
			kind = KindReveal
		case timeline.StageLayerExplode:
			kind = KindExplode
		}
		score.Sections = append(score.Sections, Section{
			ID:      st.ID,
			Kind:    kind,
			StartMS: st.StartMS,
			EndMS:   st.EndMS,
		})
	}
	if tl.Explode.Enabled() {
		startMS := tl.PaintEndMS()
		dur := tl.Explode.DurationMS
		hold := tl.Explode.ResolvedHoldFinalMS()
		active := max(dur-hold, 1)
		expandRatio, holdEndRatio := explodePhaseRatios(tl.Explode)
		peakMS := startMS + int64(float64(active)*expandRatio)
		reassembleMS := startMS + int64(float64(active)*holdEndRatio)
		score.Sections = append(score.Sections,
			Section{ID: "explode_start", Kind: KindExplodeStart, StartMS: startMS, EndMS: peakMS},
			Section{ID: "explode_peak", Kind: KindExplodePeak, StartMS: peakMS, EndMS: reassembleMS},
		)
		if tl.Explode.ShouldReassemble() {
			score.Sections = append(score.Sections, Section{
				ID:      "explode_reassemble",
				Kind:    KindExplodeReassemble,
				StartMS: reassembleMS,
				EndMS:   startMS + active,
			})
		}
	}
	for _, ev := range tl.Events {
		if ev.Kind != timeline.EventMarkDraw && ev.Kind != timeline.EventGuideDraw {
			continue
		}
		dur := float64(ev.EndMS - ev.StartMS)
		stage := ev.StageID
		if stage == "" && ev.Kind == timeline.EventGuideDraw {
			stage = "guides"
		}
		score.Strokes = append(score.Strokes, Stroke{
			StartMS: ev.StartMS,
			EndMS:   ev.EndMS,
			Stage:   stage,
			Weight:  clamp(dur/600.0, 0.25, 1.0),
		})
	}
	return score
}

func explodePhaseRatios(cfg *timeline.ExplodeConfig) (expandRatio, holdEndRatio float64) {
	if cfg != nil && cfg.ResolvedStyle() == timeline.ExplodeStyleSweep {
		if cfg.ShouldReassemble() {
			return 0.14, 0.84
		}
		return 0.16, 0.96
	}
	if cfg != nil && cfg.ShouldReassemble() {
		return 0.31, 0.78
	}
	return 0.30, 0.96
}
