package pilot

import (
	"math"
	"testing"
)

func almostEq(a, b, tol float64) bool {
	return math.Abs(a-b) <= tol
}

func TestPathBoundsRectQuadCube(t *testing.T) {
	rect, err := PathBounds("M 10 20 L 60 20 L 60 70 L 10 70 Z")
	if err != nil {
		t.Fatalf("rect PathBounds: %v", err)
	}
	if rect.Empty || rect.MinX != 10 || rect.MinY != 20 || rect.MaxX != 60 || rect.MaxY != 70 {
		t.Fatalf("unexpected rect bounds: %+v", rect)
	}
	if rect.Width != 50 || rect.Height != 50 || !almostEq(rect.Centroid[0], 35, 1e-6) || !almostEq(rect.Centroid[1], 45, 1e-6) {
		t.Fatalf("unexpected rect size/centroid: %+v", rect)
	}

	// Quadratic arch from (0,0) to (100,0) with control point (50,100) has exact peak Y = 50.
	quad, err := PathBounds("M 0 0 Q 50 100 100 0")
	if err != nil {
		t.Fatalf("quad PathBounds: %v", err)
	}
	if !almostEq(quad.MinX, 0, 1e-6) || !almostEq(quad.MaxX, 100, 1e-6) ||
		!almostEq(quad.MinY, 0, 1e-6) || !almostEq(quad.MaxY, 50, 1e-6) {
		t.Fatalf("expected exact quad peak at Y=50, got %+v", quad)
	}

	// Cubic curve with symmetric arch: (0,0) C (0,100) (100,100) (100,0) has exact peak Y = 75.
	cube, err := PathBounds("M 0 0 C 0 100 100 100 100 0")
	if err != nil {
		t.Fatalf("cube PathBounds: %v", err)
	}
	if !almostEq(cube.MinY, 0, 1e-6) || !almostEq(cube.MaxY, 75, 1e-6) {
		t.Fatalf("expected exact cubic peak at Y=75, got %+v", cube)
	}

	// Invalid path returns error.
	if _, err := PathBounds("NOT A PATH"); err == nil {
		t.Fatal("expected error for invalid path")
	}
}

func TestUnionBounds(t *testing.T) {
	if u := UnionBounds(); !u.Empty {
		t.Fatal("empty union should be Empty")
	}
	a := BoundsInfo{MinX: 10, MinY: 10, MaxX: 20, MaxY: 30, X: 10, Y: 10, Width: 10, Height: 20, Centroid: [2]float64{15, 20}}
	b := BoundsInfo{MinX: 40, MinY: 0, MaxX: 60, MaxY: 20, X: 40, Y: 0, Width: 20, Height: 20, Centroid: [2]float64{50, 10}}
	u := UnionBounds(BoundsInfo{Empty: true}, a, b)
	if u.Empty || u.MinX != 10 || u.MinY != 0 || u.MaxX != 60 || u.MaxY != 30 || u.Width != 50 || u.Height != 30 {
		t.Fatalf("unexpected union: %+v", u)
	}
}

func TestInspectGeometry(t *testing.T) {
	rev := Revision{
		Width:  200,
		Height: 200,
		Shapes: map[string]Shape{
			"box": {Path: "M 10 20 L 50 20 L 50 60 L 10 60 Z"},
		},
		Layers: []Layer{
			{
				ID:   "layer-1",
				Name: "Main",
				Marks: []Mark{
					{ID: "m1", Source: "box"},
					{ID: "m2"},
				},
			},
		},
		Frozen: []Operation{
			{ID: "m1", Path: "M 10 20 L 50 20 L 50 60 L 10 60 Z"},
			{
				ID: "m2",
				DryGrains: []DryGrain{
					{X: 100 * dryGrid, Y: 100 * dryGrid, Radius: 4 * dryGrid},
				},
			},
		},
	}
	report := InspectGeometry(rev)
	if report.Canvas != [2]int{200, 200} {
		t.Fatalf("unexpected canvas: %v", report.Canvas)
	}
	if report.Shapes["box"].Width != 40 || report.Shapes["box"].Height != 40 {
		t.Fatalf("unexpected shape bounds: %+v", report.Shapes["box"])
	}
	if len(report.Layers) != 1 {
		t.Fatalf("expected 1 layer, got %d", len(report.Layers))
	}
	lb := report.Layers[0]
	if lb.Marks["m1"].MinX != 10 || lb.Marks["m2"].MinX != 96 || lb.Marks["m2"].MaxX != 104 {
		t.Fatalf("unexpected mark bounds: %+v", lb.Marks)
	}
	if lb.Bounds.MinX != 10 || lb.Bounds.MaxX != 104 || lb.Bounds.MinY != 20 || lb.Bounds.MaxY != 104 {
		t.Fatalf("unexpected aggregated layer bounds: %+v", lb.Bounds)
	}
}
