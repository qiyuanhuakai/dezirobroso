package inochi

import (
	"image"
	"image/color"
	"slices"
	"testing"
)

func TestStripLayout(t *testing.T) {
	f := Frame{Width: 720, Height: 780}
	for _, tc := range []struct{ n, focus, first, last int }{{3, 1, 1, 3}, {12, 2, 1, 9}, {100, 44, 40, 48}, {100, 100, 92, 100}} {
		got, _, err := stripLayout(tc.n, tc.focus, f, image.Rect(0, 0, 200, 150))
		if err != nil || got[0] != tc.first || got[len(got)-1] != tc.last || !slices.Contains(got, tc.focus) {
			t.Fatal(tc, got, err)
		}
	}
	for _, r := range []image.Rectangle{{}, image.Rect(-1, 0, 40, 70), image.Rect(0, 0, 721, 10)} {
		if _, _, err := stripLayout(10, 1, f, r); err == nil {
			t.Fatal("accepted", r)
		}
	}
	if _, _, err := stripLayout(10, 11, f, image.Rect(0, 0, 100, 100)); err == nil {
		t.Fatal("invalid focus")
	}
	if _, _, err := stripLayout(10, 1, Frame{Width: 4096, Height: 4096}, image.Rect(0, 0, 4096, 4096)); err == nil {
		t.Fatal("oversize")
	}
}
func TestStripCrop(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 250, 200))
	dst := image.NewRGBA(image.Rect(0, 0, 300, 366))
	c := color.RGBA{80, 0, 0, 90}
	src.SetRGBA(10, 15, c)
	tile(dst, src, image.Rect(10, 15, 110, 115), 4, 12, 12)
	if dst.RGBAAt(100, 144) != c || dst.RGBAAt(100, 122).G != 112 {
		t.Fatal("incorrect crop or focus")
	}
}
