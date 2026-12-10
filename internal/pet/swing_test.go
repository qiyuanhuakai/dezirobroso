package pet

import (
	"image"
	"image/color"
	"testing"
)

func marker(img *image.RGBA) (int, int, bool) {
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if c := img.RGBAAt(x, y); c.A > 200 && c.R > 200 && c.G < 60 {
				return x, y, true
			}
		}
	}
	return 0, 0, false
}

func TestSwing(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 40, 60))
	for y := range 60 {
		for x := range 40 {
			src.SetRGBA(x, y, color.RGBA{255, 255, 255, 255})
		}
	}
	for x := range 40 {
		for y := 50; y < 60; y++ {
			src.SetRGBA(x, y, color.RGBA{255, 0, 0, 255})
		}
	}
	s := Swing{Pivot: image.Point{X: 40, Y: 40}, Origin: image.Point{X: 20, Y: 30}}
	if !s.Settled() {
		t.Fatal("a new swing must be settled")
	}
	dst := image.NewRGBA(image.Rect(0, 0, 80, 120))
	s.Draw(dst, src)
	if x, y, ok := marker(dst); !ok || x != 20 || y != 80 {
		t.Fatal("settled frame moved", x, y, ok)
	}
	if dst.RGBAAt(10, 10).A != 0 {
		t.Fatal("surface outside the frame must stay transparent")
	}
	if x, y := s.Unproject(40, 85); x != 20 || y != 55 {
		t.Fatal("unproject", x, y)
	}
	if x, y := s.Unproject(20, 80); x != 0 || y != 50 {
		t.Fatal("unproject corner", x, y)
	}
	// The body trails a pointer moving right and overshoots when it stops.
	for range 30 {
		s.Step(1./30, 1.5, true)
	}
	if s.Angle <= 0 || s.Angle > MaxSwing+.02 {
		t.Fatal("carried angle", s.Angle)
	}
	s.Draw(dst, src)
	x, y, ok := marker(dst)
	if !ok || x >= 20 {
		t.Fatal("body did not trail the pointer", x, y, ok)
	}
	if ux, uy := s.Unproject(x, y); ux < 0 || uy < 50 {
		t.Fatal("unproject of a rotated pixel", ux, uy)
	}
	s.Step(1./30, 0, false)
	if s.Angle <= 0 {
		t.Fatal("release must not snap the body upright")
	}
	for range 120 {
		s.Step(1./30, 0, false)
	}
	if !s.Settled() {
		t.Fatal("released body never settled", s.Angle, s.velocity)
	}
}
