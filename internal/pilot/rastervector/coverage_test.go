package vector

import (
	"math/rand"
	"slices"
	"testing"
)

// TestCoverageRowsMatchFullAccumulation checks that the touched-row
// bookkeeping (partial clears and row-limited accumulation on a reused
// rasterizer) is bit-identical to accumulating the whole buffer on a fresh one.
func TestCoverageRowsMatchFullAccumulation(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	sizes := [][2]int{{64, 48}, {300, 200}, {700, 90}, {90, 700}}
	for _, size := range sizes {
		w, h := size[0], size[1]
		var reused Rasterizer
		for iter := range 120 {
			evenOdd := iter%3 == 0
			n := 3 + rng.Intn(6)
			pts := make([][2]float32, n)
			cy := rng.Float32()*float32(h+40) - 20
			span := rng.Float32() * float32(h) * 0.4
			for i := range pts {
				pts[i] = [2]float32{rng.Float32()*float32(w+40) - 20, cy + (rng.Float32()-0.5)*span}
			}
			draw := func(z *Rasterizer) {
				z.MoveTo(pts[0][0], pts[0][1])
				for _, p := range pts[1:] {
					if rng.Intn(4) == 0 {
						z.QuadTo(p[0]+3, p[1]-5, p[0], p[1])
					} else {
						z.LineTo(p[0], p[1])
					}
				}
				z.ClosePath()
			}
			seed := rng.Int63()
			reused.Reset(w, h)
			rng = rand.New(rand.NewSource(seed))
			draw(&reused)
			var got []uint32
			if evenOdd {
				got = slices.Clone(reused.Coverage16EvenOdd())
			} else {
				got = slices.Clone(reused.Coverage16())
			}
			lo, hi := reused.CoverageRows()

			fresh := NewRasterizer(w, h)
			rng = rand.New(rand.NewSource(seed))
			draw(fresh)
			fresh.markAllRows()
			var want []uint32
			if evenOdd {
				want = fresh.Coverage16EvenOdd()
			} else {
				want = fresh.Coverage16()
			}
			if !slices.Equal(got, want) {
				t.Fatalf("%dx%d iter %d evenOdd=%v: coverage differs", w, h, iter, evenOdd)
			}
			for y := range h {
				if y >= lo && y < hi {
					continue
				}
				for x := range w {
					if got[y*w+x] != 0 {
						t.Fatalf("%dx%d iter %d: non-zero sample outside CoverageRows [%d,%d) at row %d", w, h, iter, lo, hi, y)
					}
				}
			}
		}
	}
}
