package rigreview

import (
	"bytes"
	"testing"
)

func TestAuditComboStressDetectsCombinedCollapse(t *testing.T) {
	// Each individual param keeps area positive (100x100 right triangle),
	// but HeadYaw=max + MouthOpen=max combined collapses/inverts the triangle!
	m := &model{
		Nodes: &Part{
			ID: 1, Name: "Root", Type: "Node",
			Children: []*Part{
				{ID: 10, Name: "cheek", Type: "Part", Mesh: testTriMesh()},
			},
		},
		Param: []parameter{
			{
				Name: "HeadYaw", Min: []float64{-1, 0}, Max: []float64{1, 0},
				Axis: [][]float64{{-1, 1}, {0}},
				Bindings: []binding{
					{Node: 10, Kind: "deform", Values: mustRaw(t, [][][][]float64{
						{{{0, 0}, {0, 0}, {0, 0}}},
						{{{0, 0}, {-60, 0}, {0, 0}}},
					})},
				},
			},
			{
				Name: "MouthOpen", Min: []float64{0, 0}, Max: []float64{1, 0},
				Axis: [][]float64{{0, 1}, {0}},
				Bindings: []binding{
					{Node: 10, Kind: "deform", Values: mustRaw(t, [][][][]float64{
						{{{0, 0}, {0, 0}, {0, 0}}},
						{{{0, 0}, {-60, 0}, {0, 0}}},
					})},
				},
			},
		},
	}

	rep, err := AuditComboStressReader(bytes.NewReader(encodeINP(t, m)), ComboStressOptions{
		MaxCombos:         16,
		MinAreaRatio:      0.02,
		MaxCombinedDispPx: 180,
	})
	if err != nil {
		t.Fatalf("AuditComboStressReader failed: %v", err)
	}
	if rep.Passed {
		t.Fatalf("expected combined inversion to fail, got %+v", rep)
	}
	if rep.CombosEvaluated == 0 || rep.RiskCombos == 0 || len(rep.WorstFindings) == 0 {
		t.Fatalf("expected non-empty combo findings, got %+v", rep)
	}
	if rep.WorstFindings[0].SignedAreaRatio >= 0 {
		t.Errorf("expected inverted negative area ratio, got %f", rep.WorstFindings[0].SignedAreaRatio)
	}
	if len(rep.Poses) != rep.CombosEvaluated {
		t.Errorf("expected Poses len %d == CombosEvaluated %d", len(rep.Poses), rep.CombosEvaluated)
	}
}

func TestAuditComboStressClean(t *testing.T) {
	m := &model{
		Nodes: &Part{
			ID: 1, Name: "Root", Type: "Node",
			Children: []*Part{
				{ID: 10, Name: "cheek", Type: "Part", Mesh: testTriMesh()},
			},
		},
		Param: []parameter{
			{
				Name: "HeadYaw", Min: []float64{-1, 0}, Max: []float64{1, 0},
				Axis: [][]float64{{-1, 1}, {0}},
				Bindings: []binding{
					{Node: 10, Kind: "deform", Values: mustRaw(t, [][][][]float64{
						{{{0, 0}, {-5, 0}, {0, 0}}},
						{{{0, 0}, {5, 0}, {0, 0}}},
					})},
				},
			},
			{
				Name: "张口", Min: []float64{0, 0}, Max: []float64{1, 0},
				Axis: [][]float64{{0, 1}, {0}},
				Bindings: []binding{
					{Node: 10, Kind: "deform", Values: mustRaw(t, [][][][]float64{
						{{{0, 0}, {0, 0}, {0, 0}}},
						{{{0, 0}, {0, 5}, {0, 0}}},
					})},
				},
			},
			{
				Name: "HairWindX", Min: []float64{-1, 0}, Max: []float64{1, 0},
				Axis: [][]float64{{-1, 1}, {0}},
				Bindings: []binding{
					{Node: 10, Kind: "deform", Values: mustRaw(t, [][][][]float64{
						{{{-2, 0}, {-2, 0}, {-2, 0}}},
						{{{2, 0}, {2, 0}, {2, 0}}},
					})},
				},
			},
		},
	}

	rep, err := AuditComboStressReader(bytes.NewReader(encodeINP(t, m)), ComboStressOptions{})
	if err != nil {
		t.Fatalf("AuditComboStressReader failed: %v", err)
	}
	if !rep.Passed || rep.RiskCombos != 0 {
		t.Fatalf("expected clean combo pass, got %+v", rep)
	}
	if rep.CombosEvaluated == 0 {
		t.Errorf("expected at least 1 combo evaluated")
	}
}
