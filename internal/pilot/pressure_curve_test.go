package pilot

import (
	"slices"
	"testing"
)

func TestCubicPressureUsesHandlesAndKeepsTheJunction(t *testing.T) {
	stroke := PressureStroke{
		Brush: PressureBrush, Sampling: PressureCubic, PressureMode: "explicit", CoordinateSpace: "document", MaxWidth: 4,
		Samples: []PressureSample{
			{2, 16, 0}, {2, 4, 1}, {18, 4, 1}, {18, 16, 0.5},
			{20, 22, 0.3}, {27, 25, 0.1}, {32, 24, 0},
		},
	}
	if err := stroke.ValidateForEditing(); err != nil {
		t.Fatal(err)
	}
	points, err := stroke.sampleCubics()
	if err != nil {
		t.Fatal(err)
	}
	if points[0] != stroke.Samples[0] || points[len(points)-1] != stroke.Samples[6] ||
		!slices.Contains(points, stroke.Samples[3]) || !slices.Contains(points, PressureSample{10, 7, 0.8125}) {
		t.Fatalf("the curve lost its endpoints, join or pressure apex: %v", points)
	}
	for i := 1; i+1 < len(stroke.Samples); i++ {
		if i == 4 {
			continue
		}
		incomplete := stroke
		incomplete.Samples = incomplete.Samples[:i]
		if err := incomplete.ValidateForEditing(); err == nil {
			t.Fatalf("accepted incomplete cubic with %d control points", i)
		}
	}
	one, err := stroke.outline()
	if err != nil {
		t.Fatal(err)
	}
	two, err := stroke.outline()
	if err != nil || one != two {
		t.Fatalf("cubic brush replay was unstable: %v", err)
	}
}
