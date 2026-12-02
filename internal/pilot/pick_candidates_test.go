package pilot

import "testing"

func TestSummarizePixelPicksRanksDistinctVisibleSamples(t *testing.T) {
	hit := func(mark string, alpha uint16, hidden bool) PixelHit {
		return PixelHit{
			Object: ScopedObject{Scope: Scope{Kind: "mark", ID: mark}}, AlphaQ16: alpha, CoveredByOpaque: hidden,
		}
	}
	overlay := PixelPick{XY: [2]int{1, 3}, Truncated: true, Hits: []PixelHit{
		hit("accent", 100, false), hit("body", 65535, false), hit("hidden", 65535, true),
	}}
	summary := SummarizePixelPicks([]PixelPick{
		overlay,
		{XY: [2]int{2, 3}, Hits: []PixelHit{hit("body", 65535, false)}},
		{XY: [2]int{3, 3}, Hits: []PixelHit{hit("body", 65535, false)}},
		overlay,
		{XY: [2]int{4, 3}},
	})
	if summary.SampleCount != 4 || summary.CoveredSamples != 3 || summary.TruncatedSamples != 1 || len(summary.Candidates) != 2 {
		t.Fatalf("incorrect sample accounting: %+v", summary)
	}
	body := summary.Candidates[0]
	if body.Object.ID != "body" || body.HitSamples != 3 || body.FrontmostSamples != 2 || body.ExampleXY != [2]int{2, 3} ||
		summary.Candidates[1].Object.ID != "accent" || summary.Candidates[1].FrontmostSamples != 1 {
		t.Fatalf("incorrect visible candidate ranking: %+v", summary.Candidates)
	}
}
