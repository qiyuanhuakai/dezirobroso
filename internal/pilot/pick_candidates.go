package pilot

import (
	"cmp"
	"slices"
)

type PixelPickCandidate struct {
	Object           ScopedObject `json:"object"`
	LayerName        string       `json:"layer_name"`
	FrontmostSamples int          `json:"frontmost_samples"`
	HitSamples       int          `json:"hit_samples"`
	ExampleXY        [2]int       `json:"example_xy"`
}

type PixelPickSummary struct {
	SampleCount      int                  `json:"sample_count"`
	CoveredSamples   int                  `json:"covered_samples"`
	TruncatedSamples int                  `json:"truncated_samples"`
	Candidates       []PixelPickCandidate `json:"candidates"`
}

// SummarizePixelPicks ranks visible drawing marks at distinct sample points.
// The example coordinate prefers a point where a mark was frontmost.
func SummarizePixelPicks(picks []PixelPick) PixelPickSummary {
	summary := PixelPickSummary{Candidates: []PixelPickCandidate{}}
	points := make(map[[2]int]bool, len(picks))
	indices := make(map[string]int)
	for _, point := range picks {
		if points[point.XY] {
			continue
		}
		points[point.XY] = true
		summary.SampleCount++
		if point.Truncated {
			summary.TruncatedSamples++
		}
		frontmost := true
		for _, hit := range point.Hits {
			if hit.CoveredByOpaque || hit.AlphaQ16 == 0 {
				continue
			}
			i, present := indices[hit.Object.ID]
			if !present {
				i = len(summary.Candidates)
				indices[hit.Object.ID] = i
				summary.Candidates = append(summary.Candidates, PixelPickCandidate{
					Object: hit.Object, LayerName: hit.LayerName, ExampleXY: point.XY,
				})
			}
			candidate := &summary.Candidates[i]
			candidate.HitSamples++
			if frontmost {
				summary.CoveredSamples++
				if candidate.FrontmostSamples == 0 {
					candidate.ExampleXY = point.XY
				}
				candidate.FrontmostSamples++
				frontmost = false
			}
		}
	}
	slices.SortFunc(summary.Candidates, func(a, b PixelPickCandidate) int {
		if order := cmp.Compare(b.FrontmostSamples, a.FrontmostSamples); order != 0 {
			return order
		}
		if order := cmp.Compare(b.HitSamples, a.HitSamples); order != 0 {
			return order
		}
		return cmp.Compare(a.Object.ID, b.Object.ID)
	})
	return summary
}
