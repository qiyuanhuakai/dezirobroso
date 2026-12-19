package pixel

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Pt is an integer pixel coordinate.
type Pt struct {
	X, Y int
}

// PtF is a floating-point coordinate.
type PtF struct {
	X, Y float64
}

// NewRGBA returns a blank w×h NRGBA image (un-premultiplied, matching PIL RGBA).
func NewRGBA(w, h int) *image.NRGBA {
	if w < 0 {
		w = 0
	}
	if h < 0 {
		h = 0
	}
	return image.NewNRGBA(image.Rect(0, 0, w, h))
}

// CloneNRGBA returns a deep copy of src.
func CloneNRGBA(src *image.NRGBA) *image.NRGBA {
	if src == nil {
		return nil
	}
	b := src.Bounds()
	dst := NewRGBA(b.Dx(), b.Dy())
	for y := 0; y < b.Dy(); y++ {
		off := (b.Min.Y+y-src.Rect.Min.Y)*src.Stride + (b.Min.X-src.Rect.Min.X)*4
		copy(dst.Pix[y*dst.Stride:y*dst.Stride+b.Dx()*4], src.Pix[off:off+b.Dx()*4])
	}
	return dst
}

// ParseHex parses "#rrggbb" or "#rrggbbaa" into color.NRGBA.
func ParseHex(s string) (color.NRGBA, error) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "#")
	switch len(s) {
	case 6:
		v, err := strconv.ParseUint(s, 16, 32)
		if err != nil {
			return color.NRGBA{}, fmt.Errorf("invalid hex color %q: %w", s, err)
		}
		return color.NRGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 255}, nil
	case 8:
		v, err := strconv.ParseUint(s, 16, 32)
		if err != nil {
			return color.NRGBA{}, fmt.Errorf("invalid hex color %q: %w", s, err)
		}
		return color.NRGBA{R: uint8(v >> 24), G: uint8(v >> 16), B: uint8(v >> 8), A: uint8(v)}, nil
	default:
		return color.NRGBA{}, fmt.Errorf("invalid hex color length %q", s)
	}
}

// MustHex parses a hex color string and panics on invalid input.
func MustHex(s string) color.NRGBA {
	c, err := ParseHex(s)
	if err != nil {
		panic(err)
	}
	return c
}

// HexColor formats an opaque color as lowercase "#rrggbb".
func HexColor(c color.NRGBA) string {
	return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
}

func inBounds(img *image.NRGBA, x, y int) bool {
	return x >= 0 && y >= 0 && x < img.Rect.Dx() && y < img.Rect.Dy()
}

// SetPoint sets a single pixel if within bounds (replacing alpha/color like PIL putpixel).
func SetPoint(img *image.NRGBA, x, y int, c color.NRGBA) {
	if !inBounds(img, x, y) {
		return
	}
	i := img.PixOffset(x, y)
	img.Pix[i] = c.R
	img.Pix[i+1] = c.G
	img.Pix[i+2] = c.B
	img.Pix[i+3] = c.A
}

// BlendPoint alpha-composites c onto (x, y) using src-over.
func BlendPoint(img *image.NRGBA, x, y int, c color.NRGBA) {
	if !inBounds(img, x, y) || c.A == 0 {
		return
	}
	i := img.PixOffset(x, y)
	if c.A == 255 || img.Pix[i+3] == 0 {
		img.Pix[i] = c.R
		img.Pix[i+1] = c.G
		img.Pix[i+2] = c.B
		img.Pix[i+3] = c.A
		return
	}
	sa := float64(c.A) / 255.0
	da := float64(img.Pix[i+3]) / 255.0
	oa := sa + da*(1-sa)
	if oa <= 0 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = 0, 0, 0, 0
		return
	}
	img.Pix[i] = uint8(math.Round((float64(c.R)*sa + float64(img.Pix[i])*da*(1-sa)) / oa))
	img.Pix[i+1] = uint8(math.Round((float64(c.G)*sa + float64(img.Pix[i+1])*da*(1-sa)) / oa))
	img.Pix[i+2] = uint8(math.Round((float64(c.B)*sa + float64(img.Pix[i+2])*da*(1-sa)) / oa))
	img.Pix[i+3] = uint8(math.Round(oa * 255.0))
}

// GetPoint returns the pixel at (x, y) or zero NRGBA if out of bounds.
func GetPoint(img *image.NRGBA, x, y int) color.NRGBA {
	if !inBounds(img, x, y) {
		return color.NRGBA{}
	}
	i := img.PixOffset(x, y)
	return color.NRGBA{R: img.Pix[i], G: img.Pix[i+1], B: img.Pix[i+2], A: img.Pix[i+3]}
}

// GetBBox returns the tight bounding box of pixels with non-zero alpha.
func GetBBox(img *image.NRGBA) (image.Rectangle, bool) {
	if img == nil {
		return image.Rectangle{}, false
	}
	w, h := img.Rect.Dx(), img.Rect.Dy()
	minX, minY := w, h
	maxX, maxY := -1, -1
	for y := 0; y < h; y++ {
		row := img.Pix[y*img.Stride : y*img.Stride+w*4]
		for x := 0; x < w; x++ {
			if row[x*4+3] != 0 {
				if x < minX {
					minX = x
				}
				if x > maxX {
					maxX = x
				}
				if y < minY {
					minY = y
				}
				if y > maxY {
					maxY = y
				}
			}
		}
	}
	if maxX < 0 {
		return image.Rectangle{}, false
	}
	return image.Rect(minX, minY, maxX+1, maxY+1), true
}

// Crop extracts rect r from src into a new 0-based NRGBA image.
func Crop(src *image.NRGBA, r image.Rectangle) *image.NRGBA {
	dst := NewRGBA(r.Dx(), r.Dy())
	sw, sh := src.Rect.Dx(), src.Rect.Dy()
	for y := 0; y < r.Dy(); y++ {
		sy := r.Min.Y + y
		if sy < 0 || sy >= sh {
			continue
		}
		for x := 0; x < r.Dx(); x++ {
			sx := r.Min.X + x
			if sx < 0 || sx >= sw {
				continue
			}
			si := src.PixOffset(sx, sy)
			di := dst.PixOffset(x, y)
			copy(dst.Pix[di:di+4], src.Pix[si:si+4])
		}
	}
	return dst
}

// AlphaChannel extracts the alpha channel of img as an *image.Alpha.
func AlphaChannel(img *image.NRGBA) *image.Alpha {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	a := image.NewAlpha(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			a.Pix[y*a.Stride+x] = img.Pix[y*img.Stride+x*4+3]
		}
	}
	return a
}

// Composite alpha-composites src over dst at offset (ox, oy).
func Composite(dst, src *image.NRGBA, ox, oy int) {
	if dst == nil || src == nil {
		return
	}
	sw, sh := src.Rect.Dx(), src.Rect.Dy()
	dw, dh := dst.Rect.Dx(), dst.Rect.Dy()
	for y := 0; y < sh; y++ {
		dy := oy + y
		if dy < 0 || dy >= dh {
			continue
		}
		for x := 0; x < sw; x++ {
			dx := ox + x
			if dx < 0 || dx >= dw {
				continue
			}
			si := src.PixOffset(x, y)
			if src.Pix[si+3] == 0 {
				continue
			}
			BlendPoint(dst, dx, dy, color.NRGBA{
				R: src.Pix[si], G: src.Pix[si+1], B: src.Pix[si+2], A: src.Pix[si+3],
			})
		}
	}
}

// PasteMask replaces pixels in dst with src wherever mask alpha is non-zero.
func PasteMask(dst, src *image.NRGBA, mask *image.Alpha, ox, oy int) {
	if dst == nil || src == nil || mask == nil {
		return
	}
	mw, mh := mask.Rect.Dx(), mask.Rect.Dy()
	for y := 0; y < mh; y++ {
		for x := 0; x < mw; x++ {
			m := mask.Pix[y*mask.Stride+x]
			if m == 0 {
				continue
			}
			dx, dy := ox+x, oy+y
			if !inBounds(dst, dx, dy) || !inBounds(src, x, y) {
				continue
			}
			si := src.PixOffset(x, y)
			di := dst.PixOffset(dx, dy)
			if m == 255 {
				copy(dst.Pix[di:di+4], src.Pix[si:si+4])
			} else {
				a := float64(m) / 255.0
				for k := 0; k < 4; k++ {
					dst.Pix[di+k] = uint8(math.Round(float64(src.Pix[si+k])*a + float64(dst.Pix[di+k])*(1-a)))
				}
			}
		}
	}
}

// ClearMask zeroes pixels in dst wherever mask alpha is non-zero.
func ClearMask(dst *image.NRGBA, mask *image.Alpha) {
	w, h := dst.Rect.Dx(), dst.Rect.Dy()
	mw, mh := mask.Rect.Dx(), mask.Rect.Dy()
	if mw < w {
		w = mw
	}
	if mh < h {
		h = mh
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if mask.Pix[y*mask.Stride+x] != 0 {
				di := dst.PixOffset(x, y)
				dst.Pix[di], dst.Pix[di+1], dst.Pix[di+2], dst.Pix[di+3] = 0, 0, 0, 0
			}
		}
	}
}

// CompositeLayers composites cels bottom-to-top onto a blank canvas of size.
func CompositeLayers(cels []*image.NRGBA, size Pt) *image.NRGBA {
	out := NewRGBA(size.X, size.Y)
	for _, cel := range cels {
		Composite(out, cel, 0, 0)
	}
	return out
}

// FillRect fills inclusive rectangle [x0..x1]×[y0..y1] matching PIL ImageDraw.rectangle.
func FillRect(img *image.NRGBA, x0, y0, x1, y1 int, c color.NRGBA) {
	if x0 > x1 {
		x0, x1 = x1, x0
	}
	if y0 > y1 {
		y0, y1 = y1, y0
	}
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			SetPoint(img, x, y, c)
		}
	}
}

// DrawSegment draws a line segment between (x0,y0) and (x1,y1) with pixel thickness.
func DrawSegment(img *image.NRGBA, x0, y0, x1, y1 int, c color.NRGBA, width int) {
	if width <= 0 {
		width = 1
	}
	dx := x1 - x0
	if dx < 0 {
		dx = -dx
	}
	dy := y1 - y0
	if dy < 0 {
		dy = -dy
	}
	sx := 1
	if x0 > x1 {
		sx = -1
	}
	sy := 1
	if y0 > y1 {
		sy = -1
	}
	err := dx - dy
	rMin := -(width - 1) / 2
	rMax := width / 2
	stamp := func(cx, cy int) {
		if width == 1 {
			SetPoint(img, cx, cy, c)
			return
		}
		for oy := rMin; oy <= rMax; oy++ {
			for ox := rMin; ox <= rMax; ox++ {
				SetPoint(img, cx+ox, cy+oy, c)
			}
		}
	}
	for {
		stamp(x0, y0)
		if x0 == x1 && y0 == y1 {
			break
		}
		e2 := 2 * err
		if e2 > -dy {
			err -= dy
			x0 += sx
		}
		if e2 < dx {
			err += dx
			y0 += sy
		}
	}
}

// DrawLine draws a polyline through pts.
func DrawLine(img *image.NRGBA, pts []Pt, c color.NRGBA, width int) {
	if len(pts) == 0 {
		return
	}
	if len(pts) == 1 {
		SetPoint(img, pts[0].X, pts[0].Y, c)
		return
	}
	for i := 0; i < len(pts)-1; i++ {
		DrawSegment(img, pts[i].X, pts[i].Y, pts[i+1].X, pts[i+1].Y, c, width)
	}
}

// FillPolygon fills a polygon via scanline even-odd rasterization.
func FillPolygon(img *image.NRGBA, pts []Pt, c color.NRGBA) {
	fillPolyFn(pts, img.Rect.Dx(), img.Rect.Dy(), func(x, y int) {
		SetPoint(img, x, y, c)
	})
}

// FillPolygonAlpha fills a polygon into an alpha mask.
func FillPolygonAlpha(mask *image.Alpha, pts []Pt, val uint8) {
	fillPolyFn(pts, mask.Rect.Dx(), mask.Rect.Dy(), func(x, y int) {
		mask.Pix[y*mask.Stride+x] = val
	})
}

func fillPolyFn(pts []Pt, w, h int, plot func(x, y int)) {
	n := len(pts)
	if n < 3 {
		return
	}
	minY, maxY := pts[0].Y, pts[0].Y
	for _, p := range pts[1:] {
		if p.Y < minY {
			minY = p.Y
		}
		if p.Y > maxY {
			maxY = p.Y
		}
	}
	if minY < 0 {
		minY = 0
	}
	if maxY >= h {
		maxY = h - 1
	}
	nodes := make([]float64, 0, n)
	for y := minY; y <= maxY; y++ {
		nodes = nodes[:0]
		yf := float64(y) + 0.5
		j := n - 1
		for i := 0; i < n; i++ {
			yi := float64(pts[i].Y)
			yj := float64(pts[j].Y)
			if (yi < yf && yj >= yf) || (yj < yf && yi >= yf) {
				xi := float64(pts[i].X)
				xj := float64(pts[j].X)
				nodes = append(nodes, xi+(yf-yi)/(yj-yi)*(xj-xi))
			}
			j = i
		}
		// Insertion sort (small n).
		for i := 1; i < len(nodes); i++ {
			v := nodes[i]
			k := i - 1
			for k >= 0 && nodes[k] > v {
				nodes[k+1] = nodes[k]
				k--
			}
			nodes[k+1] = v
		}
		for i := 0; i+1 < len(nodes); i += 2 {
			x0 := int(math.Ceil(nodes[i] - 0.5))
			x1 := int(math.Floor(nodes[i+1] - 0.5))
			if x0 < 0 {
				x0 = 0
			}
			if x1 >= w {
				x1 = w - 1
			}
			for x := x0; x <= x1; x++ {
				plot(x, y)
			}
		}
	}
}

// StrokePolygon outlines a closed polygon.
func StrokePolygon(img *image.NRGBA, pts []Pt, c color.NRGBA) {
	if len(pts) < 2 {
		return
	}
	for i := 0; i < len(pts); i++ {
		a := pts[i]
		b := pts[(i+1)%len(pts)]
		DrawSegment(img, a.X, a.Y, b.X, b.Y, c, 1)
	}
}

// FillEllipse fills an ellipse bounded by inclusive box [x0..x1]×[y0..y1].
func FillEllipse(img *image.NRGBA, x0, y0, x1, y1 int, fill color.NRGBA, outline *color.NRGBA) {
	if x0 > x1 {
		x0, x1 = x1, x0
	}
	if y0 > y1 {
		y0, y1 = y1, y0
	}
	cx := float64(x0+x1) * 0.5
	cy := float64(y0+y1) * 0.5
	rx := float64(x1-x0)*0.5 + 0.5
	ry := float64(y1-y0)*0.5 + 0.5
	if rx <= 0 || ry <= 0 {
		return
	}
	for y := y0; y <= y1; y++ {
		dy := (float64(y) - cy) / ry
		for x := x0; x <= x1; x++ {
			dx := (float64(x) - cx) / rx
			if dx*dx+dy*dy <= 1.0 {
				SetPoint(img, x, y, fill)
			}
		}
	}
	if outline != nil {
		// Plot border pixels inside ellipse having an outside 4-neighbor.
		for y := y0; y <= y1; y++ {
			dy := (float64(y) - cy) / ry
			for x := x0; x <= x1; x++ {
				dx := (float64(x) - cx) / rx
				if dx*dx+dy*dy > 1.0 {
					continue
				}
				border := false
				for _, d := range [4]Pt{{-1, 0}, {1, 0}, {0, -1}, {0, 1}} {
					ndx := (float64(x+d.X) - cx) / rx
					ndy := (float64(y+d.Y) - cy) / ry
					if ndx*ndx+ndy*ndy > 1.0 {
						border = true
						break
					}
				}
				if border {
					SetPoint(img, x, y, *outline)
				}
			}
		}
	}
}

// DrawArc strokes an elliptical arc inside [x0..x1]×[y0..y1] from startDeg to endDeg.
func DrawArc(img *image.NRGBA, x0, y0, x1, y1 int, startDeg, endDeg float64, c color.NRGBA) {
	if x1 <= x0 || y1 <= y0 {
		return
	}
	cx := float64(x0+x1) * 0.5
	cy := float64(y0+y1) * 0.5
	rx := float64(x1-x0) * 0.5
	ry := float64(y1-y0) * 0.5
	span := endDeg - startDeg
	if span < 0 {
		span += 360
	}
	steps := int(math.Ceil(math.Max(rx, ry) * math.Pi * 2 * (span / 360.0) * 2))
	if steps < 8 {
		steps = 8
	}
	for i := 0; i <= steps; i++ {
		ang := (startDeg + span*float64(i)/float64(steps)) * math.Pi / 180.0
		px := int(math.Round(cx + rx*math.Cos(ang)))
		py := int(math.Round(cy + ry*math.Sin(ang)))
		SetPoint(img, px, py, c)
	}
}

// ResizeNearest resizes src to (w, h) using nearest-neighbor sampling.
func ResizeNearest(src *image.NRGBA, w, h int) *image.NRGBA {
	dst := NewRGBA(w, h)
	sw, sh := src.Rect.Dx(), src.Rect.Dy()
	if sw == 0 || sh == 0 || w == 0 || h == 0 {
		return dst
	}
	for y := 0; y < h; y++ {
		sy := y * sh / h
		for x := 0; x < w; x++ {
			sx := x * sw / w
			si := src.PixOffset(sx, sy)
			di := dst.PixOffset(x, y)
			copy(dst.Pix[di:di+4], src.Pix[si:si+4])
		}
	}
	return dst
}

// FloodFillAlpha flood-fills connected non-zero pixels in mask starting at start with val.
func FloodFillAlpha(mask *image.Alpha, start Pt, val uint8) {
	w, h := mask.Rect.Dx(), mask.Rect.Dy()
	if start.X < 0 || start.Y < 0 || start.X >= w || start.Y >= h {
		return
	}
	seed := mask.Pix[start.Y*mask.Stride+start.X]
	if seed == val {
		return
	}
	stack := []Pt{start}
	mask.Pix[start.Y*mask.Stride+start.X] = val
	for len(stack) > 0 {
		p := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, d := range [4]Pt{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
			nx, ny := p.X+d.X, p.Y+d.Y
			if nx >= 0 && ny >= 0 && nx < w && ny < h {
				idx := ny*mask.Stride + nx
				if mask.Pix[idx] == seed {
					mask.Pix[idx] = val
					stack = append(stack, Pt{nx, ny})
				}
			}
		}
	}
}

// DrawBitmapTitle renders a crisp pixel title (supports "拾春" glyphs + ASCII fallback).
func DrawBitmapTitle(img *image.NRGBA, x, y int, text string, fill color.NRGBA, stroke *color.NRGBA, scale int) {
	if scale < 1 {
		scale = 1
	}
	// Minimal crisp 12×12 bitmap glyphs for "拾" and "春" so titles render with zero font files.
	glyphs := map[rune][]string{
		'拾': {
			"..#...##....",
			"..#..#..#...",
			".###.#..#...",
			"..#.#.##.#..",
			"..##......#.",
			".###.####...",
			"..#.........",
			".##..#####..",
			"..#..#...#..",
			"..#..#...#..",
			"..#..#####..",
			".#..........",
		},
		'春': {
			"....#.......",
			".########...",
			"....#.......",
			"..######....",
			"....#.......",
			"##########..",
			"...#..#.....",
			"..#.##.#....",
			".#.####.#...",
			"...#..#.....",
			"...####.....",
			"...#..#.....",
		},
	}
	cursorX := x
	for _, r := range text {
		rows, ok := glyphs[r]
		if !ok {
			// Fallback small 4×6 block marker for unknown runes.
			if r != ' ' {
				for py := 1; py < 10; py++ {
					for px := 1; px < 6; px++ {
						if py == 1 || py == 9 || px == 1 || px == 5 {
							FillRect(img, cursorX+px*scale, y+py*scale, cursorX+(px+1)*scale-1, y+(py+1)*scale-1, fill)
						}
					}
				}
			}
			cursorX += 8 * scale
			continue
		}
		if stroke != nil {
			for gy, row := range rows {
				for gx, ch := range row {
					if ch != '#' {
						continue
					}
					for oy := -1; oy <= 1; oy++ {
						for ox := -1; ox <= 1; ox++ {
							FillRect(img, cursorX+(gx+ox)*scale, y+(gy+oy)*scale, cursorX+(gx+ox+1)*scale-1, y+(gy+oy+1)*scale-1, *stroke)
						}
					}
				}
			}
		}
		for gy, row := range rows {
			for gx, ch := range row {
				if ch != '#' {
					continue
				}
				FillRect(img, cursorX+gx*scale, y+gy*scale, cursorX+(gx+1)*scale-1, y+(gy+1)*scale-1, fill)
			}
		}
		cursorX += (len(rows[0]) + 2) * scale
	}
}

// SavePNG writes img as a PNG file, creating parent directories if needed.
func SavePNG(path string, img image.Image) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		return err
	}
	return f.Close()
}

// LoadPNG reads a PNG file and converts it to *image.NRGBA.
func LoadPNG(path string) (*image.NRGBA, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	out := NewRGBA(b.Dx(), b.Dy())
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			out.Set(x, y, img.At(b.Min.X+x, b.Min.Y+y))
		}
	}
	return out, nil
}

// ImageSHA256 returns the first hexLen hex chars of sha256(w, h, raw RGBA bytes).
func ImageSHA256(img *image.NRGBA, includeDims bool, hexLen int) string {
	h := sha256.New()
	if includeDims {
		var dims [4]byte
		binary.LittleEndian.PutUint16(dims[0:2], uint16(img.Rect.Dx()))
		binary.LittleEndian.PutUint16(dims[2:4], uint16(img.Rect.Dy()))
		h.Write(dims[:])
	}
	w := img.Rect.Dx()
	for y := 0; y < img.Rect.Dy(); y++ {
		h.Write(img.Pix[y*img.Stride : y*img.Stride+w*4])
	}
	s := hex.EncodeToString(h.Sum(nil))
	if hexLen > 0 && hexLen < len(s) {
		return s[:hexLen]
	}
	return s
}

// ImageBytesEqual returns true if a and b have identical dimensions and RGBA bytes.
func ImageBytesEqual(a, b *image.NRGBA) bool {
	if a == nil || b == nil {
		return a == b
	}
	w, h := a.Rect.Dx(), a.Rect.Dy()
	if w != b.Rect.Dx() || h != b.Rect.Dy() {
		return false
	}
	for y := 0; y < h; y++ {
		ar := a.Pix[y*a.Stride : y*a.Stride+w*4]
		br := b.Pix[y*b.Stride : b.Stride*y+w*4]
		for i := range ar {
			if ar[i] != br[i] {
				return false
			}
		}
	}
	return true
}

// Cells converts an NRGBA image to a 2D slice of hex strings ("" for transparent).
func Cells(img *image.NRGBA) [][]string {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	rows := make([][]string, h)
	for y := 0; y < h; y++ {
		row := make([]string, w)
		for x := 0; x < w; x++ {
			c := GetPoint(img, x, y)
			if c.A != 0 {
				row[x] = HexColor(c)
			}
		}
		rows[y] = row
	}
	return rows
}

// ImageFromPaletteRows reconstructs an NRGBA image from a palette map and symbol rows.
func ImageFromPaletteRows(palette map[string]string, rows []string) *image.NRGBA {
	if len(rows) == 0 {
		return NewRGBA(0, 0)
	}
	w, h := len(rows[0]), len(rows)
	img := NewRGBA(w, h)
	parsed := make(map[string]color.NRGBA, len(palette))
	for k, hexStr := range palette {
		if c, err := ParseHex(hexStr); err == nil {
			parsed[k] = c
		}
	}
	for y, row := range rows {
		for x := 0; x < len(row) && x < w; x++ {
			sym := row[x : x+1]
			if sym == "." {
				continue
			}
			if c, ok := parsed[sym]; ok {
				SetPoint(img, x, y, c)
			}
		}
	}
	return img
}
