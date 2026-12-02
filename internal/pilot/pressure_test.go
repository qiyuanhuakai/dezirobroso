package pilot

import (
	"bytes"
	"encoding/json"
	"maps"
	"math"
	"strings"
	"testing"
)

func TestPressureWidthAndLinearResampling(t *testing.T) {
	sparse := pressureFixture(16, PressureSample{64, 100, 0.5}, PressureSample{96, 100, 0.5},
		PressureSample{136, 100, 1}, PressureSample{168, 100, 1})
	dense := pressureFixture(16, PressureSample{64, 100, 0.5}, PressureSample{80, 100, 0.5},
		PressureSample{96, 100, 0.5}, PressureSample{106, 100, 0.625}, PressureSample{116, 100, 0.75},
		PressureSample{136, 100, 1}, PressureSample{152, 100, 1}, PressureSample{168, 100, 1})
	path, err := sparse.outline()
	if err != nil {
		t.Fatal(err)
	}
	resampled, err := dense.outline()
	if err != nil || resampled != path {
		t.Fatalf("linear resampling changed the frozen outline: %v", err)
	}
	mask, err := pathMask(path, 0, Width, Height)
	if err != nil {
		t.Fatal(err)
	}
	width := func(x int) int {
		n := 0
		for y := 80; y < 120; y++ {
			if mask.Alpha16At(x, y).A > 32767 {
				n++
			}
		}
		return n
	}
	if thin, thick := width(80), width(152); thin != 8 || thick != 16 {
		t.Fatalf("expected strokes of width 8 and 16, got %d and %d", thin, thick)
	}
}

func TestPressurePathologyAndValidation(t *testing.T) {
	for _, tc := range []struct {
		name string
		ink  bool
		data []PressureSample
	}{
		{"dot", true, []PressureSample{{100, 100, 0.5}}},
		{"zero pressure", false, []PressureSample{{100, 100, 0}, {130, 100, 0}}},
		{"repeat", true, []PressureSample{{100, 100, 0}, {100, 100, 0.6}, {100, 100, 0.6}}},
		{"short contained tangent", true, []PressureSample{{100, 100, 0.2}, {100.0001, 100, 1}}},
		{"turn and reverse", true, []PressureSample{{100, 100, 0}, {130, 100, 0.8}, {101, 101, 0.6}, {126, 125, 0}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := pressureFixture(32, tc.data...)
			path, err := s.outline()
			if err != nil {
				t.Fatal(err)
			}
			mask, err := pathMask(path, 0, Width, Height)
			if err != nil {
				t.Fatal(err)
			}
			visible := false
			for y := range Height {
				for x := range Width {
					if mask.Alpha16At(x, y).A != 0 {
						visible = true
						if x < 84 || x > 146 || y < 84 || y > 141 {
							t.Fatalf("coverage escapes bounded nib envelope at %d,%d", x, y)
						}
					}
				}
			}
			if visible != tc.ink {
				t.Fatalf("expected visible=%t, got %t", tc.ink, visible)
			}
		})
	}
	for _, value := range []float64{-0.1, 1.1, math.NaN(), math.Inf(1)} {
		invalid := pressureFixture(10, PressureSample{100, 100, value})
		if _, err := invalid.outline(); err == nil {
			t.Fatalf("invalid pressure accepted: %v", value)
		}
	}
	var sample PressureSample
	if json.Unmarshal([]byte("[100,100]"), &sample) == nil ||
		json.Unmarshal([]byte("[100,100,null]"), &sample) == nil {
		t.Fatal("missing or null pressure accepted")
	}
	oversized := pressureFixture(10, make([]PressureSample, MaxPressureSamples+1)...)
	if _, err := oversized.outline(); err == nil || !strings.Contains(err.Error(), "E_RESOURCE_LIMIT") {
		t.Fatalf("oversized trajectory returned %v", err)
	}
}

func TestRetiredPressureReplayAndMaskRebind(t *testing.T) {
	rev := New().Revisions[0]
	recipe := pressureFixture(6, PressureSample{130, 483, 1}, PressureSample{170, 483, 0})
	layer := Layer{ID: "seam", Name: "Seam", Marks: []Mark{
		{ID: "seam-1", Stage: Lineart, Clip: "coat", Color: "#243a37", Pressure: &recipe},
	}}
	rev, err := rev.RebuildDrawing(rev.Shapes, append(rev.Layers, layer))
	if err != nil {
		t.Fatal(err)
	}
	pixels := renderTest(t, rev)
	last := len(rev.Frozen) - 1
	recipe.Brush = "pressure-retired.v0"
	rev.Frozen[last].PressureBinding, err = recipe.binding(rev.Frozen[last].Path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(pixels.Pix, renderTest(t, rev).Pix) {
		t.Fatal("resolving a retired brush changed the drawing")
	}
	shapes := maps.Clone(rev.Shapes)
	clip := Shape{Path: "M 120 465 L 156 465 L 156 494 L 120 494 Z"}
	shapes["coat"] = clip
	candidate, err := rev.RebuildDrawing(shapes, rev.Layers)
	if err != nil {
		t.Fatal(err)
	}
	newOp, oldOp := candidate.Frozen[last], rev.Frozen[last]
	if newOp.Path != oldOp.Path || newOp.PressureBinding != oldOp.PressureBinding || newOp.ClipPath != clip.Path {
		t.Fatal("updating the mask regenerated the retired stroke")
	}
	if err := candidate.Validate(); err != nil {
		t.Fatal(err)
	}
	candidate.Frozen[last].Path = "M 0 0 Z"
	if err := candidate.checkFrozen(); err == nil {
		t.Fatal("a path that does not match the binding was accepted")
	}
}

func pressureFixture(width float64, samples ...PressureSample) PressureStroke {
	return PressureStroke{Brush: PressureBrush, CoordinateSpace: "document", PressureMode: "explicit",
		Sampling: PressureSampling, MaxWidth: width, Samples: samples}
}
