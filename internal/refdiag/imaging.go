// Package refdiag replaces the Python reference-diagnostics scripts in pilot/
// with deterministic, parallel, pure-Go implementations. The primitives in
// this file mirror the Pillow operations those scripts relied upon (mode "L",
// "RGB" and "RGBA" images, ImageChops, ImageFilter rank and Gaussian filters,
// alpha compositing) bit-for-bit where Pillow's integer arithmetic is known.
package refdiag

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"runtime"
	"strings"
	"sync"
)

// Box is a [left, top, right, bottom) pixel rectangle.
type Box [4]int

// W returns the box width.
func (b Box) W() int { return b[2] - b[0] }

// H returns the box height.
func (b Box) H() int { return b[3] - b[1] }

// Gray is an 8-bit single channel image (Pillow mode "L").
type Gray struct {
	W, H int
	Pix  []uint8
}

// RGB is an 8-bit three channel image (Pillow mode "RGB").
type RGB struct {
	W, H int
	Pix  []uint8
}

// RGBA is an 8-bit straight-alpha image (Pillow mode "RGBA").
type RGBA struct {
	W, H int
	Pix  []uint8
}

// NewGray allocates a black gray image.
func NewGray(w, h int) *Gray { return &Gray{W: w, H: h, Pix: make([]uint8, w*h)} }

// NewRGB allocates an RGB image filled with c.
func NewRGB(w, h int, c [3]uint8) *RGB {
	img := &RGB{W: w, H: h, Pix: make([]uint8, w*h*3)}
	if c != [3]uint8{} {
		for i := 0; i < len(img.Pix); i += 3 {
			img.Pix[i], img.Pix[i+1], img.Pix[i+2] = c[0], c[1], c[2]
		}
	}
	return img
}

// NewRGBA allocates a transparent RGBA image.
func NewRGBA(w, h int) *RGBA { return &RGBA{W: w, H: h, Pix: make([]uint8, w*h*4)} }

// Size returns the width and height.
func (g *Gray) Size() (int, int) { return g.W, g.H }

// Size returns the width and height.
func (m *RGB) Size() (int, int) { return m.W, m.H }

// Size returns the width and height.
func (m *RGBA) Size() (int, int) { return m.W, m.H }

// Clone copies the image.
func (g *Gray) Clone() *Gray { return &Gray{g.W, g.H, append([]uint8(nil), g.Pix...)} }

// Clone copies the image.
func (m *RGB) Clone() *RGB { return &RGB{m.W, m.H, append([]uint8(nil), m.Pix...)} }

// Clone copies the image.
func (m *RGBA) Clone() *RGBA { return &RGBA{m.W, m.H, append([]uint8(nil), m.Pix...)} }

// ---------------------------------------------------------------------------
// Parallel helpers.

// parallelRows runs fn over [0, n) split into contiguous chunks when n is large
// enough to amortize goroutine launch overhead.
func parallelRows(n int, fn func(lo, hi int)) {
	if n <= 0 {
		return
	}
	if n < 128 {
		fn(0, n)
		return
	}
	workers := runtime.GOMAXPROCS(0)
	if maxW := n / 32; maxW < workers {
		workers = maxW
	}
	if workers <= 1 {
		fn(0, n)
		return
	}
	var wg sync.WaitGroup
	chunk := (n + workers - 1) / workers
	for lo := 0; lo < n; lo += chunk {
		hi := min(lo+chunk, n)
		wg.Add(1)
		go func(lo, hi int) {
			defer wg.Done()
			fn(lo, hi)
		}(lo, hi)
	}
	wg.Wait()
}

// parallelPixels runs fn over rows [0, h) in parallel only when w*h is large
// enough to benefit from multiple cores (avoiding goroutine overhead on small tiles).
func parallelPixels(w, h int, fn func(lo, hi int)) {
	if h <= 0 {
		return
	}
	work := w * h
	if work < 16384 || h < 16 {
		fn(0, h)
		return
	}
	workers := runtime.GOMAXPROCS(0)
	if maxW := work / 2048; maxW < workers {
		workers = maxW
	}
	if workers > h {
		workers = h
	}
	if workers <= 1 {
		fn(0, h)
		return
	}
	var wg sync.WaitGroup
	chunk := (h + workers - 1) / workers
	for lo := 0; lo < h; lo += chunk {
		hi := min(lo+chunk, h)
		wg.Add(1)
		go func(lo, hi int) {
			defer wg.Done()
			fn(lo, hi)
		}(lo, hi)
	}
	wg.Wait()
}

// parallelEach runs fn(i) for i in [0, n) concurrently with bounded workers.
func parallelEach(n int, fn func(i int)) {
	workers := min(runtime.GOMAXPROCS(0), n)
	if workers <= 1 {
		for i := 0; i < n; i++ {
			fn(i)
		}
		return
	}
	var wg sync.WaitGroup
	next := make(chan int)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				fn(i)
			}
		}()
	}
	for i := 0; i < n; i++ {
		next <- i
	}
	close(next)
	wg.Wait()
}

// ---------------------------------------------------------------------------
// Conversions.

// FromImage converts any decoded image to straight-alpha RGBA the way
// Pillow's convert("RGBA") does for 8-bit sources.
func FromImage(src image.Image) *RGBA {
	b := src.Bounds()
	out := NewRGBA(b.Dx(), b.Dy())
	switch s := src.(type) {
	case *image.NRGBA:
		for y := 0; y < out.H; y++ {
			copy(out.Pix[y*out.W*4:(y+1)*out.W*4], s.Pix[(y)*s.Stride:])
		}
		return out
	case *image.Gray:
		for y := 0; y < out.H; y++ {
			for x := 0; x < out.W; x++ {
				v := s.Pix[y*s.Stride+x]
				i := (y*out.W + x) * 4
				out.Pix[i], out.Pix[i+1], out.Pix[i+2], out.Pix[i+3] = v, v, v, 255
			}
		}
		return out
	case *image.YCbCr:
		// Use Go's conversion which matches libjpeg's integer YCbCr->RGB.
	}
	parallelRows(out.H, func(lo, hi int) {
		for y := lo; y < hi; y++ {
			for x := 0; x < out.W; x++ {
				c := color.NRGBAModel.Convert(src.At(b.Min.X+x, b.Min.Y+y)).(color.NRGBA)
				i := (y*out.W + x) * 4
				out.Pix[i], out.Pix[i+1], out.Pix[i+2], out.Pix[i+3] = c.R, c.G, c.B, c.A
			}
		}
	})
	return out
}

// ToImage exposes the RGBA buffer as an image.NRGBA without copying.
func (m *RGBA) ToImage() *image.NRGBA {
	return &image.NRGBA{Pix: m.Pix, Stride: m.W * 4, Rect: image.Rect(0, 0, m.W, m.H)}
}

// ToImage converts to an image.NRGBA (opaque).
func (m *RGB) ToImage() *image.NRGBA {
	out := image.NewNRGBA(image.Rect(0, 0, m.W, m.H))
	for i, j := 0, 0; i < len(m.Pix); i, j = i+3, j+4 {
		out.Pix[j], out.Pix[j+1], out.Pix[j+2], out.Pix[j+3] = m.Pix[i], m.Pix[i+1], m.Pix[i+2], 255
	}
	return out
}

// ToImage exposes the gray buffer as an image.Gray without copying.
func (g *Gray) ToImage() *image.Gray {
	return &image.Gray{Pix: g.Pix, Stride: g.W, Rect: image.Rect(0, 0, g.W, g.H)}
}

// RGB drops the alpha channel (Pillow convert("RGB") on RGBA).
func (m *RGBA) RGB() *RGB {
	out := &RGB{W: m.W, H: m.H, Pix: make([]uint8, m.W*m.H*3)}
	for i, j := 0, 0; j < len(out.Pix); i, j = i+4, j+3 {
		out.Pix[j], out.Pix[j+1], out.Pix[j+2] = m.Pix[i], m.Pix[i+1], m.Pix[i+2]
	}
	return out
}

// RGBA adds an opaque alpha channel.
func (m *RGB) RGBA() *RGBA {
	out := NewRGBA(m.W, m.H)
	for i, j := 0, 0; i < len(m.Pix); i, j = i+3, j+4 {
		out.Pix[j], out.Pix[j+1], out.Pix[j+2], out.Pix[j+3] = m.Pix[i], m.Pix[i+1], m.Pix[i+2], 255
	}
	return out
}

// Channel extracts band c (0=R, 1=G, 2=B, 3=A).
func (m *RGBA) Channel(c int) *Gray {
	out := NewGray(m.W, m.H)
	for i := range out.Pix {
		out.Pix[i] = m.Pix[i*4+c]
	}
	return out
}

// Channel extracts band c (0=R, 1=G, 2=B).
func (m *RGB) Channel(c int) *Gray {
	out := NewGray(m.W, m.H)
	for i := range out.Pix {
		out.Pix[i] = m.Pix[i*3+c]
	}
	return out
}

// Split returns the three bands.
func (m *RGB) Split() [3]*Gray { return [3]*Gray{m.Channel(0), m.Channel(1), m.Channel(2)} }

// luma is Pillow's ITU-R 601-2 L conversion with rounding (L24 macro).
func luma(r, g, b uint8) uint8 {
	return uint8((uint32(r)*19595 + uint32(g)*38470 + uint32(b)*7471 + 0x8000) >> 16)
}

// L converts to grayscale exactly as Pillow convert("L").
func (m *RGB) L() *Gray {
	out := NewGray(m.W, m.H)
	for i := range out.Pix {
		out.Pix[i] = luma(m.Pix[i*3], m.Pix[i*3+1], m.Pix[i*3+2])
	}
	return out
}

// L converts to grayscale ignoring alpha, as Pillow convert("L") on RGBA.
func (m *RGBA) L() *Gray {
	out := NewGray(m.W, m.H)
	for i := range out.Pix {
		out.Pix[i] = luma(m.Pix[i*4], m.Pix[i*4+1], m.Pix[i*4+2])
	}
	return out
}

// GrayToRGB replicates a gray image into three bands.
func GrayToRGB(g *Gray) *RGB {
	out := &RGB{W: g.W, H: g.H, Pix: make([]uint8, g.W*g.H*3)}
	for i, v := range g.Pix {
		out.Pix[i*3], out.Pix[i*3+1], out.Pix[i*3+2] = v, v, v
	}
	return out
}

func div255Shift(a uint32) uint32 { return ((a >> 8) + a) >> 8 }

// alphaOver composites straight src over straight dst using Pillow's
// ImagingAlphaComposite fixed-point arithmetic.
func alphaOver(dst, src [4]uint8) [4]uint8 {
	if src[3] == 0 {
		return dst
	}
	const precision = 7
	blend := uint32(dst[3]) * (255 - uint32(src[3]))
	outa255 := uint32(src[3])*255 + blend
	coef1 := uint32(src[3]) * 255 * 255 * (1 << precision) / outa255
	coef2 := 255*(1<<precision) - coef1
	var out [4]uint8
	for c := 0; c < 3; c++ {
		tmp := uint32(src[c])*coef1 + uint32(dst[c])*coef2
		out[c] = uint8(div255Shift(tmp+(0x80<<precision)) >> precision)
	}
	out[3] = uint8(div255Shift(outa255 + 0x80))
	return out
}

// CompositeOver alpha-composites the image over an opaque background and
// returns RGB (Pillow: Image.new("RGBA", bg).alpha_composite(img).convert("RGB")).
func (m *RGBA) CompositeOver(bg [3]uint8) *RGB {
	out := &RGB{W: m.W, H: m.H, Pix: make([]uint8, m.W*m.H*3)}
	parallelRows(m.H, func(lo, hi int) {
		for i := lo * m.W; i < hi*m.W; i++ {
			p := alphaOver([4]uint8{bg[0], bg[1], bg[2], 255}, [4]uint8{m.Pix[i*4], m.Pix[i*4+1], m.Pix[i*4+2], m.Pix[i*4+3]})
			out.Pix[i*3], out.Pix[i*3+1], out.Pix[i*3+2] = p[0], p[1], p[2]
		}
	})
	return out
}

// AlphaComposite composites src over m in place (Pillow alpha_composite).
func (m *RGBA) AlphaComposite(src *RGBA) {
	for i := 0; i < m.W*m.H; i++ {
		p := alphaOver([4]uint8(m.Pix[i*4:i*4+4]), [4]uint8(src.Pix[i*4:i*4+4]))
		copy(m.Pix[i*4:i*4+4], p[:])
	}
}

// ---------------------------------------------------------------------------
// Crops and pastes (Pillow fills out-of-range crop areas with zero).

func cropBytes(pix []uint8, w, h, ch int, b Box) []uint8 {
	cw, chh := b.W(), b.H()
	out := make([]uint8, cw*chh*ch)
	for y := 0; y < chh; y++ {
		sy := b[1] + y
		if sy < 0 || sy >= h {
			continue
		}
		for x := 0; x < cw; x++ {
			sx := b[0] + x
			if sx < 0 || sx >= w {
				continue
			}
			copy(out[(y*cw+x)*ch:(y*cw+x+1)*ch], pix[(sy*w+sx)*ch:(sy*w+sx+1)*ch])
		}
	}
	return out
}

// Crop returns a copy of the box (zero outside the image).
func (g *Gray) Crop(b Box) *Gray { return &Gray{b.W(), b.H(), cropBytes(g.Pix, g.W, g.H, 1, b)} }

// Crop returns a copy of the box (zero outside the image).
func (m *RGB) Crop(b Box) *RGB { return &RGB{b.W(), b.H(), cropBytes(m.Pix, m.W, m.H, 3, b)} }

// Crop returns a copy of the box (zero outside the image).
func (m *RGBA) Crop(b Box) *RGBA { return &RGBA{b.W(), b.H(), cropBytes(m.Pix, m.W, m.H, 4, b)} }

// Paste copies src into g at (x, y), clipping to bounds.
func (g *Gray) Paste(src *Gray, x0, y0 int) {
	for y := 0; y < src.H; y++ {
		ty := y0 + y
		if ty < 0 || ty >= g.H {
			continue
		}
		for x := 0; x < src.W; x++ {
			tx := x0 + x
			if tx >= 0 && tx < g.W {
				g.Pix[ty*g.W+tx] = src.Pix[y*src.W+x]
			}
		}
	}
}

// Fill sets the box to v.
func (g *Gray) Fill(b Box, v uint8) {
	for y := max(0, b[1]); y < min(g.H, b[3]); y++ {
		for x := max(0, b[0]); x < min(g.W, b[2]); x++ {
			g.Pix[y*g.W+x] = v
		}
	}
}

// Paste copies src into m at (x, y), clipping to bounds.
func (m *RGB) Paste(src *RGB, x0, y0 int) {
	for y := 0; y < src.H; y++ {
		ty := y0 + y
		if ty < 0 || ty >= m.H {
			continue
		}
		for x := 0; x < src.W; x++ {
			tx := x0 + x
			if tx >= 0 && tx < m.W {
				copy(m.Pix[(ty*m.W+tx)*3:(ty*m.W+tx)*3+3], src.Pix[(y*src.W+x)*3:(y*src.W+x)*3+3])
			}
		}
	}
}

func blendMask(in, out, mask uint8) uint8 {
	tmp := uint32(out)*(255-uint32(mask)) + uint32(in)*uint32(mask) + 128
	return uint8(((tmp >> 8) + tmp) >> 8)
}

// PasteColor paints c through an L mask placed at the top-left of box
// (Pillow image.paste(color, box, mask)). A nil mask fills the box.
func (m *RGB) PasteColor(c [3]uint8, b Box, mask *Gray) {
	for y := 0; y < b.H(); y++ {
		ty := b[1] + y
		if ty < 0 || ty >= m.H {
			continue
		}
		for x := 0; x < b.W(); x++ {
			tx := b[0] + x
			if tx < 0 || tx >= m.W {
				continue
			}
			i := (ty*m.W + tx) * 3
			if mask == nil {
				m.Pix[i], m.Pix[i+1], m.Pix[i+2] = c[0], c[1], c[2]
				continue
			}
			if x >= mask.W || y >= mask.H {
				continue
			}
			a := mask.Pix[y*mask.W+x]
			switch a {
			case 0:
			case 255:
				m.Pix[i], m.Pix[i+1], m.Pix[i+2] = c[0], c[1], c[2]
			default:
				for k := 0; k < 3; k++ {
					m.Pix[i+k] = blendMask(c[k], m.Pix[i+k], a)
				}
			}
		}
	}
}

// SetMask paints c on every pixel where mask is nonzero (numpy rgba[mask] = c).
func (m *RGB) SetMask(mask []bool, c [3]uint8) {
	for i, on := range mask {
		if on {
			m.Pix[i*3], m.Pix[i*3+1], m.Pix[i*3+2] = c[0], c[1], c[2]
		}
	}
}

// ---------------------------------------------------------------------------
// ImageChops on L images.

func grayOp(a, b *Gray, fn func(x, y uint8) uint8) *Gray {
	out := NewGray(a.W, a.H)
	for i := range out.Pix {
		out.Pix[i] = fn(a.Pix[i], b.Pix[i])
	}
	return out
}

// Subtract is ImageChops.subtract (clipped).
func Subtract(a, b *Gray) *Gray {
	return grayOp(a, b, func(x, y uint8) uint8 {
		if x > y {
			return x - y
		}
		return 0
	})
}

// Darker is ImageChops.darker (minimum).
func Darker(a, b *Gray) *Gray { return grayOp(a, b, func(x, y uint8) uint8 { return min(x, y) }) }

// Lighter is ImageChops.lighter (maximum).
func Lighter(a, b *Gray) *Gray { return grayOp(a, b, func(x, y uint8) uint8 { return max(x, y) }) }

// Difference is ImageChops.difference.
func Difference(a, b *Gray) *Gray {
	return grayOp(a, b, func(x, y uint8) uint8 {
		if x > y {
			return x - y
		}
		return y - x
	})
}

// Invert is ImageChops.invert.
func Invert(a *Gray) *Gray {
	out := NewGray(a.W, a.H)
	for i, v := range a.Pix {
		out.Pix[i] = 255 - v
	}
	return out
}

// DifferenceRGB is ImageChops.difference on RGB images.
func DifferenceRGB(a, b *RGB) *RGB {
	out := &RGB{W: a.W, H: a.H, Pix: make([]uint8, len(a.Pix))}
	for i := range out.Pix {
		x, y := a.Pix[i], b.Pix[i]
		if x > y {
			out.Pix[i] = x - y
		} else {
			out.Pix[i] = y - x
		}
	}
	return out
}

// Threshold maps v >= t to 255 and everything else to 0.
func (g *Gray) Threshold(t int) *Gray {
	out := NewGray(g.W, g.H)
	for i, v := range g.Pix {
		if int(v) >= t {
			out.Pix[i] = 255
		}
	}
	return out
}

// Point applies a 256-entry lookup table.
func (g *Gray) Point(lut func(v uint8) uint8) *Gray {
	var table [256]uint8
	for i := range table {
		table[i] = lut(uint8(i))
	}
	out := NewGray(g.W, g.H)
	for i, v := range g.Pix {
		out.Pix[i] = table[v]
	}
	return out
}

// Count returns how many pixels equal 255 (Pillow histogram()[255]).
func (g *Gray) Count() int {
	if g == nil {
		return 0
	}
	n := 0
	for _, v := range g.Pix {
		if v == 255 {
			n++
		}
	}
	return n
}

// Histogram returns the 256-bin histogram.
func (g *Gray) Histogram() [256]int {
	var h [256]int
	for _, v := range g.Pix {
		h[v]++
	}
	return h
}

// Bbox returns the bounding box of nonzero pixels, or ok=false when empty.
func (g *Gray) Bbox() (Box, bool) {
	x0, y0, x1, y1 := g.W, g.H, -1, -1
	for y := 0; y < g.H; y++ {
		row := g.Pix[y*g.W : (y+1)*g.W]
		for x, v := range row {
			if v != 0 {
				x0, x1 = min(x0, x), max(x1, x)
				y0, y1 = min(y0, y), max(y1, y)
			}
		}
	}
	if x1 < 0 {
		return Box{}, false
	}
	return Box{x0, y0, x1 + 1, y1 + 1}, true
}

// Any reports whether any pixel is nonzero.
func (g *Gray) Any() bool {
	for _, v := range g.Pix {
		if v != 0 {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// Rank filters (ImageFilter.MaxFilter / MinFilter with edge replication).

func rankFilter(g *Gray, size int, takeMax bool) *Gray {
	if size <= 1 {
		return g.Clone()
	}
	r := size / 2
	pick := func(a, b uint8) uint8 {
		if takeMax {
			return max(a, b)
		}
		return min(a, b)
	}
	tmp := NewGray(g.W, g.H)
	parallelRows(g.H, func(lo, hi int) {
		for y := lo; y < hi; y++ {
			row := g.Pix[y*g.W : (y+1)*g.W]
			dst := tmp.Pix[y*g.W : (y+1)*g.W]
			for x := range row {
				v := row[x]
				for k := x - r; k <= x+r; k++ {
					v = pick(v, row[min(max(k, 0), g.W-1)])
				}
				dst[x] = v
			}
		}
	})
	out := NewGray(g.W, g.H)
	parallelRows(g.H, func(lo, hi int) {
		for y := lo; y < hi; y++ {
			for x := 0; x < g.W; x++ {
				v := tmp.Pix[y*g.W+x]
				for k := y - r; k <= y+r; k++ {
					v = pick(v, tmp.Pix[min(max(k, 0), g.H-1)*g.W+x])
				}
				out.Pix[y*g.W+x] = v
			}
		}
	})
	return out
}

// MaxFilter is ImageFilter.MaxFilter(size).
func (g *Gray) MaxFilter(size int) *Gray { return rankFilter(g, size, true) }

// MinFilter is ImageFilter.MinFilter(size).
func (g *Gray) MinFilter(size int) *Gray { return rankFilter(g, size, false) }

// ---------------------------------------------------------------------------
// Pillow GaussianBlur: three passes of an extended box blur.

func pillowBoxRadius(radius float64, passes int) float32 {
	sigma2 := float32(radius) * float32(radius) / float32(passes)
	L := float32(math.Sqrt(float64(12*sigma2 + 1)))
	l := float32(math.Floor(float64((L - 1) / 2)))
	a := (2*l + 1) * (l*(l+1) - 3*sigma2)
	a /= 6 * (sigma2 - (l+1)*(l+1))
	return l + a
}

func boxBlurLine(out, in []uint8, stride, n int, radius int, ww, fw uint32) {
	// in/out address elements i*stride for i in [0, n).
	lastx := n - 1
	edgeA := min(radius+1, n)
	edgeB := max(n-radius-1, 0)
	at := func(i int) uint32 { return uint32(in[i*stride]) }
	acc := at(0) * uint32(radius+1)
	for x := 0; x < edgeA-1; x++ {
		acc += at(x)
	}
	acc += at(lastx) * uint32(radius-edgeA+1)
	save := func(x int, bulk uint32) { out[x] = uint8((bulk + (1 << 23)) >> 24) }
	if edgeA <= edgeB {
		for x := 0; x < edgeA; x++ {
			acc += at(x+radius) - at(0)
			save(x, acc*ww+(at(0)+at(x+radius+1))*fw)
		}
		for x := edgeA; x < edgeB; x++ {
			acc += at(x+radius) - at(x-radius-1)
			save(x, acc*ww+(at(x-radius-1)+at(x+radius+1))*fw)
		}
		for x := edgeB; x <= lastx; x++ {
			acc += at(lastx) - at(x-radius-1)
			save(x, acc*ww+(at(x-radius-1)+at(lastx))*fw)
		}
	} else {
		for x := 0; x < edgeB; x++ {
			acc += at(x+radius) - at(0)
			save(x, acc*ww+(at(0)+at(lastx))*fw)
		}
		for x := edgeB; x < edgeA; x++ {
			acc += at(lastx) - at(0)
			save(x, acc*ww+(at(0)+at(lastx))*fw)
		}
		for x := edgeA; x <= lastx; x++ {
			acc += at(lastx) - at(x-radius-1)
			save(x, acc*ww+(at(x-radius-1)+at(lastx))*fw)
		}
	}
}

// boxBlurPlanes blurs interleaved channels in place.
func boxBlurPlanes(pix []uint8, w, h, ch int, radius float64) {
	if radius == 0 || w == 0 || h == 0 {
		return
	}
	const passes = 3
	fr := pillowBoxRadius(radius, passes)
	ir := int(fr)
	ww := uint32(float32(1<<24) / (fr*2 + 1))
	fw := ((1 << 24) - uint32(ir*2+1)*ww) / 2
	// Horizontal passes.
	parallelRows(h, func(lo, hi int) {
		line := make([]uint8, w)
		for y := lo; y < hi; y++ {
			for c := 0; c < ch; c++ {
				base := pix[y*w*ch+c:]
				for p := 0; p < passes; p++ {
					boxBlurLine(line, base, ch, w, ir, ww, fw)
					for x := 0; x < w; x++ {
						base[x*ch] = line[x]
					}
				}
			}
		}
	})
	// Vertical passes.
	parallelRows(w, func(lo, hi int) {
		line := make([]uint8, h)
		for x := lo; x < hi; x++ {
			for c := 0; c < ch; c++ {
				base := pix[x*ch+c:]
				for p := 0; p < passes; p++ {
					boxBlurLine(line, base, w*ch, h, ir, ww, fw)
					for y := 0; y < h; y++ {
						base[y*w*ch] = line[y]
					}
				}
			}
		}
	})
}

// GaussianBlur is ImageFilter.GaussianBlur(radius) on an L image.
func (g *Gray) GaussianBlur(radius float64) *Gray {
	out := g.Clone()
	boxBlurPlanes(out.Pix, out.W, out.H, 1, radius)
	return out
}

// GaussianBlur is ImageFilter.GaussianBlur(radius) on an RGB image.
func (m *RGB) GaussianBlur(radius float64) *RGB {
	out := m.Clone()
	boxBlurPlanes(out.Pix, out.W, out.H, 3, radius)
	return out
}

// ---------------------------------------------------------------------------
// Statistics.

// MeanRGB returns the per-band mean of m over pixels where mask is nonzero
// (ImageStat.Stat(image, mask).mean). A nil mask uses every pixel.
func MeanRGB(m *RGB, mask *Gray) ([3]float64, int) {
	var sum [3]float64
	n := 0
	for i := 0; i < m.W*m.H; i++ {
		if mask != nil && mask.Pix[i] == 0 {
			continue
		}
		n++
		sum[0] += float64(m.Pix[i*3])
		sum[1] += float64(m.Pix[i*3+1])
		sum[2] += float64(m.Pix[i*3+2])
	}
	if n == 0 {
		return [3]float64{}, 0
	}
	return [3]float64{sum[0] / float64(n), sum[1] / float64(n), sum[2] / float64(n)}, n
}

// MeanGray returns the mean of g over pixels where mask is nonzero.
func MeanGray(g *Gray, mask *Gray) (float64, int) {
	var sum float64
	n := 0
	for i, v := range g.Pix {
		if mask != nil && mask.Pix[i] == 0 {
			continue
		}
		n++
		sum += float64(v)
	}
	if n == 0 {
		return 0, 0
	}
	return sum / float64(n), n
}

// Blend is Image.blend(a, b, alpha) with Pillow's float truncation.
func Blend(a, b *RGB, alpha float32) *RGB {
	out := &RGB{W: a.W, H: a.H, Pix: make([]uint8, len(a.Pix))}
	for i := range out.Pix {
		out.Pix[i] = uint8(float32(int(a.Pix[i])) + alpha*float32(int(b.Pix[i])-int(a.Pix[i])))
	}
	return out
}

// ---------------------------------------------------------------------------
// Colors.

var namedColors = map[string][3]uint8{
	"white": {255, 255, 255}, "black": {0, 0, 0}, "red": {255, 0, 0}, "green": {0, 128, 0},
	"blue": {0, 0, 255}, "yellow": {255, 255, 0}, "gray": {128, 128, 128}, "grey": {128, 128, 128},
	"magenta": {255, 0, 255}, "cyan": {0, 255, 255}, "orange": {255, 165, 0},
}

// ParseColor implements the subset of ImageColor.getcolor(value, "RGB")
// used by the scripts: #rgb, #rrggbb, #rrggbbaa and a few CSS names.
func ParseColor(value string) ([3]uint8, error) {
	trimmed := strings.TrimSpace(value)
	if c, ok := namedColors[strings.ToLower(trimmed)]; ok {
		return c, nil
	}
	if len(trimmed) > 0 && trimmed[0] == '#' {
		hex := trimmed[1:]
		parse := func(s string) (uint8, bool) {
			var v uint8
			for _, r := range s {
				var d uint8
				switch {
				case r >= '0' && r <= '9':
					d = uint8(r - '0')
				case r >= 'a' && r <= 'f':
					d = uint8(r-'a') + 10
				case r >= 'A' && r <= 'F':
					d = uint8(r-'A') + 10
				default:
					return 0, false
				}
				v = v*16 + d
			}
			return v, true
		}
		switch len(hex) {
		case 3, 4:
			var c [3]uint8
			for i := 0; i < len(hex); i++ {
				v, ok := parse(hex[i : i+1])
				if !ok {
					return c, fmt.Errorf("unknown color specifier: %q", value)
				}
				if i < 3 {
					c[i] = v * 17
				}
			}
			return c, nil
		case 6, 8:
			var c [3]uint8
			for i := 0; i < len(hex)/2; i++ {
				v, ok := parse(hex[i*2 : i*2+2])
				if !ok {
					return c, fmt.Errorf("unknown color specifier: %q", value)
				}
				if i < 3 {
					c[i] = v
				}
			}
			return c, nil
		}
	}
	return [3]uint8{}, fmt.Errorf("unknown color specifier: %q", value)
}

// MustColor parses a constant color literal.
func MustColor(value string) [3]uint8 {
	c, err := ParseColor(value)
	if err != nil {
		panic(err)
	}
	return c
}

// HexColor formats an RGB triple as #rrggbb.
func HexColor(c [3]uint8) string { return fmt.Sprintf("#%02x%02x%02x", c[0], c[1], c[2]) }
