package rigreview

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"testing"
)

func encodeINP(t *testing.T, m *model) []byte {
	t.Helper()
	body, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	buf.WriteString("TRNSRTS\x00")
	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(body)))
	buf.Write(lenBuf[:])
	buf.Write(body)
	return buf.Bytes()
}

func testTriMesh() struct {
	Verts   []float64
	UVs     []float64 `json:"uvs"`
	Indices []int
} {
	return struct {
		Verts   []float64
		UVs     []float64 `json:"uvs"`
		Indices []int
	}{
		Verts:   []float64{0, 0, 100, 0, 0, 100},
		Indices: []int{0, 1, 2},
	}
}

func hasParityRule(issues []ParityIssue, rule string) bool {
	for _, it := range issues {
		if it.Rule == rule {
			return true
		}
	}
	return false
}

func TestAuditSplitParityDetectsRegressions(t *testing.T) {
	before := &model{
		Nodes: &Part{
			ID: 1, Name: "Root", Type: "Node",
			Children: []*Part{
				{
					ID: 10, Name: "hair_main", Type: "Part", ZSort: 1.0,
					Masks: []struct {
						Source uint32 `json:"source"`
						Mode   string `json:"mode"`
					}{{Source: 99, Mode: "Mask"}},
					Mesh: testTriMesh(),
				},
				{ID: 11, Name: "HeadNode", Type: "Node"},
			},
		},
		Param: []parameter{
			{
				Name: "HeadYaw", Min: []float64{-1, 0}, Max: []float64{1, 0},
				Axis: [][]float64{{-1, 1}, {0}},
				Bindings: []binding{
					{Node: 11, Kind: "transform.t.x", Values: mustRaw(t, [][]float64{{-10}, {10}})},
				},
			},
			{
				Name: "HairWindX", Min: []float64{-1, 0}, Max: []float64{1, 0},
				Axis: [][]float64{{-1, 1}, {0}},
				Bindings: []binding{
					{Node: 10, Kind: "deform", Values: mustRaw(t, [][][][]float64{
						{{{-5, 0}, {0, 0}, {0, 0}}},
						{{{5, 0}, {0, 0}, {0, 0}}},
					})},
				},
			},
		},
	}

	after := &model{
		Nodes: &Part{
			ID: 1, Name: "Root", Type: "Node",
			Children: []*Part{
				// Lost mask & shifted zsort > 0.5
				{ID: 10, Name: "hair_main", Type: "Part", ZSort: 3.5, Mesh: testTriMesh()},
				// New orphan part (no bindings, no bound ancestor)
				{ID: 20, Name: "split_orphan", Type: "Part", Mesh: testTriMesh()},
				// Bound parent transform with child having large deform -> double_transform_risk
				{
					ID: 11, Name: "HeadNode", Type: "Node",
					Children: []*Part{
						{ID: 21, Name: "split_double_tx", Type: "Part", Mesh: testTriMesh()},
					},
				},
			},
		},
		Param: []parameter{
			{
				// Changed axis range (-1..1 -> -0.5..0.5)
				Name: "HeadYaw", Min: []float64{-0.5, 0}, Max: []float64{0.5, 0},
				Axis: [][]float64{{-0.5, 0.5}, {0}},
				Bindings: []binding{
					{Node: 11, Kind: "transform.t.x", Values: mustRaw(t, [][]float64{{-10}, {10}})},
					{Node: 21, Kind: "deform", Values: mustRaw(t, [][][][]float64{
						{{{0, 0}, {0, 0}, {0, 0}}},
						{{{25, 0}, {25, 0}, {25, 0}}},
					})},
				},
			},
			// HairWindX intentionally removed -> missing_parameter
			{
				Name: "NewCompatBad", Min: []float64{0, 0}, Max: []float64{1, 0},
				Axis: [][]float64{{0, 1}, {0}},
				Bindings: []binding{
					{Node: 10, Kind: "opacity", Interpolate: "Stepped", Values: mustRaw(t, [][]float64{{1}, {0}})},
				},
			},
		},
	}

	rep, err := AuditSplitParityReaders(bytes.NewReader(encodeINP(t, before)), bytes.NewReader(encodeINP(t, after)), SplitParityOptions{})
	if err != nil {
		t.Fatalf("AuditSplitParityReaders failed: %v", err)
	}
	if rep.Passed {
		t.Fatalf("expected parity audit to fail, got passed report: %+v", rep)
	}
	for _, rule := range []string{
		"missing_parameter",
		"axis_range_changed",
		"orphan_split_part",
		"double_transform_risk",
		"mask_regression",
		"zsort_regression",
		"new_structural_issue",
	} {
		if !hasParityRule(rep.Issues, rule) {
			t.Errorf("expected parity rule %q, got issues: %+v", rule, rep.Issues)
		}
	}
	if len(rep.NewStructuralIssues) == 0 {
		t.Errorf("expected new structural issues to be populated")
	}
}

func TestAuditSplitParityClean(t *testing.T) {
	m := &model{
		Nodes: &Part{
			ID: 1, Name: "Root", Type: "Node",
			Children: []*Part{
				{ID: 10, Name: "face", Type: "Part", ZSort: 1.0, Mesh: testTriMesh()},
			},
		},
		Param: []parameter{
			{
				Name: "HeadYaw", Min: []float64{-1, 0}, Max: []float64{1, 0},
				Axis: [][]float64{{-1, 1}, {0}},
				Bindings: []binding{
					{Node: 10, Kind: "deform", Values: mustRaw(t, [][][][]float64{
						{{{-2, 0}, {0, 0}, {0, 0}}},
						{{{2, 0}, {0, 0}, {0, 0}}},
					})},
				},
			},
		},
	}
	b := encodeINP(t, m)
	rep, err := AuditSplitParityReaders(bytes.NewReader(b), bytes.NewReader(b), SplitParityOptions{})
	if err != nil {
		t.Fatalf("AuditSplitParityReaders failed: %v", err)
	}
	if !rep.Passed || len(rep.Issues) != 0 {
		t.Fatalf("expected clean pass, got %+v", rep)
	}
}

func TestAuditImageParity(t *testing.T) {
	img1 := image.NewNRGBA(image.Rect(0, 0, 5, 5))
	img2 := image.NewNRGBA(image.Rect(0, 0, 5, 5))
	for y := 0; y < 5; y++ {
		for x := 0; x < 5; x++ {
			img1.SetNRGBA(x, y, color.NRGBA{R: 120, G: 130, B: 140, A: 255})
			img2.SetNRGBA(x, y, color.NRGBA{R: 120, G: 130, B: 140, A: 255})
		}
	}
	// Identical images: zero diff.
	s0, err := AuditImageParity(img1, img2)
	if err != nil {
		t.Fatal(err)
	}
	if s0.DeltaE00P95 != 0 || s0.MaxAlphaDiff != 0 || s0.SeamGapPx != 0 || s0.DiffPixels != 0 {
		t.Fatalf("expected zero diff for identical images, got %+v", s0)
	}

	// Punch a 1px transparent seam gap at center (2,2) surrounded by opaque pixels.
	img2.SetNRGBA(2, 2, color.NRGBA{R: 120, G: 130, B: 140, A: 0})
	// Also shift color of another pixel.
	img2.SetNRGBA(0, 0, color.NRGBA{R: 250, G: 20, B: 20, A: 255})
	img2.SetNRGBA(0, 1, color.NRGBA{R: 250, G: 20, B: 20, A: 255})

	s1, err := AuditImageParity(img1, img2)
	if err != nil {
		t.Fatal(err)
	}
	if s1.SeamGapPx != 1 {
		t.Errorf("expected SeamGapPx=1, got %d", s1.SeamGapPx)
	}
	if s1.MaxAlphaDiff != 255 {
		t.Errorf("expected MaxAlphaDiff=255, got %d", s1.MaxAlphaDiff)
	}
	if s1.DiffPixels != 3 {
		t.Errorf("expected DiffPixels=3, got %d", s1.DiffPixels)
	}
	if s1.DeltaE00P95 <= 0 {
		t.Errorf("expected positive DeltaE00P95, got %f", s1.DeltaE00P95)
	}
}
