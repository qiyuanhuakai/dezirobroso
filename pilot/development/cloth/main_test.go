package main

import (
	"testing"

	"dezirobroso/internal/cloth"
)

func TestCurtainContactAndRepeat(t *testing.T) {
	newMesh := func() *cloth.Mesh {
		t.Helper()
		mesh, err := cloth.NewStrip(columns, rows, cloth.Point{X: 78, Y: 50}, cloth.Point{X: 66, Y: 144})
		if err != nil {
			t.Fatal(err)
		}
		for range 90 {
			mesh.Step(controls(0))
		}
		return mesh
	}
	first, repeat := newMesh(), newMesh()
	contacts := 0
	for step := range frameCount * 2 {
		input := controls(float64(step) * cloth.TimeStep)
		contacts += first.Step(input)
		repeat.Step(input)
		stats := first.Measure(input)
		if stats.PinError != 0 || stats.BodyPenetration > 1e-8 || stats.FlippedFaces > 0 {
			t.Fatalf("invalid pose at step %d: %+v", step, stats)
		}
		for index, point := range first.Points {
			if point != repeat.Points[index] {
				t.Fatalf("replay diverged at step %d, vertex %d", step, index)
			}
		}
	}
	if contacts == 0 {
		t.Fatal("the motion did not exercise collision")
	}
}

func BenchmarkCurtainStep(b *testing.B) {
	mesh, err := cloth.NewStrip(columns, rows, cloth.Point{X: 78, Y: 50}, cloth.Point{X: 66, Y: 144})
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		mesh.Step(controls(float64(i%(frameCount*2)) * cloth.TimeStep))
	}
}
