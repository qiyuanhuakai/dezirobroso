package rigdoctor

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"
)

// RenderDoctorSummarySheet renders a clean pure-Go side-by-side before/after
// contact-sheet image suitable for visual inspection receipts.
//
// Each entry i draws before[i] on the left and after[i] on the right with
// optional label text rendered above the row.
func RenderDoctorSummarySheet(before, after []*image.NRGBA, labels []string) (*image.NRGBA, error) {
	n := len(before)
	if n == 0 && len(after) == 0 {
		return nil, errors.New("rigdoctor: RenderDoctorSummarySheet requires at least one before/after pair")
	}
	if len(before) != len(after) {
		return nil, fmt.Errorf("rigdoctor: before length %d != after length %d", len(before), len(after))
	}
	if len(labels) > 0 && len(labels) != n {
		return nil, fmt.Errorf("rigdoctor: labels length %d != pair count %d", len(labels), n)
	}

	// Determine uniform cell dimensions bounded so sheets remain crisp and compact.
	const (
		minCellW  = 120
		minCellH  = 90
		maxCellW  = 512
		maxCellH  = 512
		outerPad  = 16
		colGap    = 14
		rowGap    = 16
		topBanner = 28
		rowHeader = 20
		borderPx  = 1
	)

	cellW, cellH := minCellW, minCellH
	hasImage := false
	for i := 0; i < n; i++ {
		for _, img := range []*image.NRGBA{before[i], after[i]} {
			if img == nil {
				continue
			}
			b := img.Bounds()
			if b.Dx() > 0 && b.Dy() > 0 {
				hasImage = true
				if b.Dx() > cellW {
					cellW = b.Dx()
				}
				if b.Dy() > cellH {
					cellH = b.Dy()
				}
			}
		}
	}
	if !hasImage {
		return nil, errors.New("rigdoctor: all before/after images are nil or empty")
	}
	if cellW > maxCellW {
		scale := float64(maxCellW) / float64(cellW)
		cellW = maxCellW
		cellH = int(math.Round(float64(cellH) * scale))
		if cellH < minCellH {
			cellH = minCellH
		}
	}
	if cellH > maxCellH {
		scale := float64(maxCellH) / float64(cellH)
		cellH = maxCellH
		cellW = int(math.Round(float64(cellW) * scale))
		if cellW < minCellW {
			cellW = minCellW
		}
	}

	totalW := outerPad*2 + cellW*2 + colGap
	rowH := rowHeader + cellH
	totalH := outerPad*2 + topBanner + n*rowH + (n-1)*rowGap

	canvas := image.NewNRGBA(image.Rect(0, 0, totalW, totalH))
	bgColor := color.NRGBA{R: 22, G: 25, B: 32, A: 255}
	panelBg := color.NRGBA{R: 34, G: 38, B: 48, A: 255}
	borderBefore := color.NRGBA{R: 205, G: 92, B: 92, A: 255}
	borderAfter := color.NRGBA{R: 88, G: 196, B: 132, A: 255}
	textCol := color.NRGBA{R: 226, G: 232, B: 240, A: 255}
	mutedCol := color.NRGBA{R: 158, G: 168, B: 184, A: 255}

	fillRect(canvas, 0, 0, totalW, totalH, bgColor)

	// Column headers.
	leftX := outerPad
	rightX := outerPad + cellW + colGap
	drawText5x7(canvas, leftX+4, outerPad+4, "BEFORE", borderBefore, 2)
	drawText5x7(canvas, rightX+4, outerPad+4, "AFTER", borderAfter, 2)

	for i := 0; i < n; i++ {
		yTop := outerPad + topBanner + i*(rowH+rowGap)
		label := fmt.Sprintf("ITEM %d", i+1)
		if len(labels) > 0 && strings.TrimSpace(labels[i]) != "" {
			label = strings.TrimSpace(labels[i])
		}
		drawText5x7(canvas, leftX, yTop+4, label, textCol, 1)

		panelY := yTop + rowHeader
		// Draw subtle checkerboard panel frames and composite images centered & fit.
		drawPanel(canvas, leftX, panelY, cellW, cellH, panelBg, borderBefore, mutedCol, borderPx, before[i])
		drawPanel(canvas, rightX, panelY, cellW, cellH, panelBg, borderAfter, mutedCol, borderPx, after[i])
	}

	return canvas, nil
}

func drawPanel(
	dst *image.NRGBA,
	x, y, w, h int,
	bg, border, missingText color.NRGBA,
	borderPx int,
	src *image.NRGBA,
) {
	fillRect(dst, x, y, w, h, bg)
	// Subtle checkerboard inside panel so transparent edges are clearly readable.
	const tile = 8
	alt := color.NRGBA{R: 42, G: 46, B: 58, A: 255}
	for py := y; py < y+h; py++ {
		ty := (py - y) / tile
		for px := x; px < x+w; px++ {
			if ((px-x)/tile+ty)%2 == 1 {
				dst.SetNRGBA(px, py, alt)
			}
		}
	}

	if src == nil || src.Bounds().Empty() {
		drawText5x7(dst, x+8, y+h/2-4, "N/A", missingText, 1)
	} else {
		sb := src.Bounds()
		sw, sh := sb.Dx(), sb.Dy()
		innerW := w - borderPx*2
		innerH := h - borderPx*2
		if innerW > 0 && innerH > 0 {
			scale := math.Min(float64(innerW)/float64(sw), float64(innerH)/float64(sh))
			drawW := int(math.Round(float64(sw) * scale))
			drawH := int(math.Round(float64(sh) * scale))
			if drawW < 1 {
				drawW = 1
			}
			if drawH < 1 {
				drawH = 1
			}
			offX := x + borderPx + (innerW-drawW)/2
			offY := y + borderPx + (innerH-drawH)/2
			blitFitOver(dst, src, offX, offY, drawW, drawH)
		}
	}

	strokeRect(dst, x, y, w, h, border, borderPx)
}

func blitFitOver(dst, src *image.NRGBA, dx, dy, dw, dh int) {
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	db := dst.Bounds()
	for oy := 0; oy < dh; oy++ {
		py := dy + oy
		if py < db.Min.Y || py >= db.Max.Y {
			continue
		}
		syF := (float64(oy)+0.5)*float64(sh)/float64(dh) - 0.5
		sy0 := int(math.Floor(syF))
		fy := syF - float64(sy0)
		if sy0 < 0 {
			sy0 = 0
			fy = 0
		}
		sy1 := sy0 + 1
		if sy1 >= sh {
			sy1 = sh - 1
			fy = 0
		}
		for ox := 0; ox < dw; ox++ {
			px := dx + ox
			if px < db.Min.X || px >= db.Max.X {
				continue
			}
			sxF := (float64(ox)+0.5)*float64(sw)/float64(dw) - 0.5
			sx0 := int(math.Floor(sxF))
			fx := sxF - float64(sx0)
			if sx0 < 0 {
				sx0 = 0
				fx = 0
			}
			sx1 := sx0 + 1
			if sx1 >= sw {
				sx1 = sw - 1
				fx = 0
			}

			sr, sg, sbVal, sa := sampleBilinearNRGBA(src, sb.Min.X+sx0, sb.Min.Y+sy0, sb.Min.X+sx1, sb.Min.Y+sy1, fx, fy)
			if sa <= 0 {
				continue
			}
			dr := dst.NRGBAAt(px, py)
			da := float64(dr.A) / 255.0
			outA := sa + da*(1-sa)
			if outA <= 0 {
				continue
			}
			inv := 1.0 / outA
			r := (sr*sa + (float64(dr.R)/255.0)*da*(1-sa)) * inv
			g := (sg*sa + (float64(dr.G)/255.0)*da*(1-sa)) * inv
			b := (sbVal*sa + (float64(dr.B)/255.0)*da*(1-sa)) * inv
			dst.SetNRGBA(px, py, color.NRGBA{
				R: uint8(math.Round(clamp01(r) * 255.0)),
				G: uint8(math.Round(clamp01(g) * 255.0)),
				B: uint8(math.Round(clamp01(b) * 255.0)),
				A: uint8(math.Round(clamp01(outA) * 255.0)),
			})
		}
	}
}

func sampleBilinearNRGBA(src *image.NRGBA, x0, y0, x1, y1 int, fx, fy float64) (r, g, b, a float64) {
	c00 := src.NRGBAAt(x0, y0)
	c10 := src.NRGBAAt(x1, y0)
	c01 := src.NRGBAAt(x0, y1)
	c11 := src.NRGBAAt(x1, y1)

	w00 := (1 - fx) * (1 - fy)
	w10 := fx * (1 - fy)
	w01 := (1 - fx) * fy
	w11 := fx * fy

	// Premultiply before filtering to avoid dark haloing on transparent edges.
	a00 := float64(c00.A) / 255.0
	a10 := float64(c10.A) / 255.0
	a01 := float64(c01.A) / 255.0
	a11 := float64(c11.A) / 255.0

	a = w00*a00 + w10*a10 + w01*a01 + w11*a11
	if a <= 1e-6 {
		return 0, 0, 0, 0
	}
	pr := w00*(float64(c00.R)/255.0)*a00 + w10*(float64(c10.R)/255.0)*a10 + w01*(float64(c01.R)/255.0)*a01 + w11*(float64(c11.R)/255.0)*a11
	pg := w00*(float64(c00.G)/255.0)*a00 + w10*(float64(c10.G)/255.0)*a10 + w01*(float64(c01.G)/255.0)*a01 + w11*(float64(c11.G)/255.0)*a11
	pb := w00*(float64(c00.B)/255.0)*a00 + w10*(float64(c10.B)/255.0)*a10 + w01*(float64(c01.B)/255.0)*a01 + w11*(float64(c11.B)/255.0)*a11
	return pr / a, pg / a, pb / a, a
}

func fillRect(dst *image.NRGBA, x, y, w, h int, c color.NRGBA) {
	b := dst.Bounds()
	x0 := max(b.Min.X, x)
	y0 := max(b.Min.Y, y)
	x1 := min(b.Max.X, x+w)
	y1 := min(b.Max.Y, y+h)
	for py := y0; py < y1; py++ {
		for px := x0; px < x1; px++ {
			dst.SetNRGBA(px, py, c)
		}
	}
}

func strokeRect(dst *image.NRGBA, x, y, w, h int, c color.NRGBA, t int) {
	if t <= 0 {
		return
	}
	fillRect(dst, x, y, w, t, c)
	fillRect(dst, x, y+h-t, w, t, c)
	fillRect(dst, x, y, t, h, c)
	fillRect(dst, x+w-t, y, t, h, c)
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func drawText5x7(dst *image.NRGBA, x, y int, s string, c color.NRGBA, scale int) {
	if scale < 1 {
		scale = 1
	}
	cx := x
	for _, r := range strings.ToUpper(s) {
		g, ok := font5x7[r]
		if !ok {
			g = font5x7['?']
		}
		if r == ' ' {
			cx += 6 * scale
			continue
		}
		for row := 0; row < 7; row++ {
			bits := g[row]
			for col := 0; col < 5; col++ {
				if (bits>>(4-col))&1 == 1 {
					fillRect(dst, cx+col*scale, y+row*scale, scale, scale, c)
				}
			}
		}
		cx += 6 * scale
	}
}

var font5x7 = map[rune][7]uint8{
	'A': {0x0E, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11},
	'B': {0x1E, 0x11, 0x11, 0x1E, 0x11, 0x11, 0x1E},
	'C': {0x0E, 0x11, 0x10, 0x10, 0x10, 0x11, 0x0E},
	'D': {0x1E, 0x11, 0x11, 0x11, 0x11, 0x11, 0x1E},
	'E': {0x1F, 0x10, 0x10, 0x1E, 0x10, 0x10, 0x1F},
	'F': {0x1F, 0x10, 0x10, 0x1E, 0x10, 0x10, 0x10},
	'G': {0x0E, 0x11, 0x10, 0x17, 0x11, 0x11, 0x0E},
	'H': {0x11, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11},
	'I': {0x0E, 0x04, 0x04, 0x04, 0x04, 0x04, 0x0E},
	'J': {0x07, 0x02, 0x02, 0x02, 0x02, 0x12, 0x0C},
	'K': {0x11, 0x12, 0x14, 0x18, 0x14, 0x12, 0x11},
	'L': {0x10, 0x10, 0x10, 0x10, 0x10, 0x10, 0x1F},
	'M': {0x11, 0x1B, 0x15, 0x15, 0x11, 0x11, 0x11},
	'N': {0x11, 0x19, 0x15, 0x13, 0x11, 0x11, 0x11},
	'O': {0x0E, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0E},
	'P': {0x1E, 0x11, 0x11, 0x1E, 0x10, 0x10, 0x10},
	'Q': {0x0E, 0x11, 0x11, 0x11, 0x15, 0x12, 0x0D},
	'R': {0x1E, 0x11, 0x11, 0x1E, 0x14, 0x12, 0x11},
	'S': {0x0E, 0x11, 0x10, 0x0E, 0x01, 0x11, 0x0E},
	'T': {0x1F, 0x04, 0x04, 0x04, 0x04, 0x04, 0x04},
	'U': {0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0E},
	'V': {0x11, 0x11, 0x11, 0x11, 0x11, 0x0A, 0x04},
	'W': {0x11, 0x11, 0x11, 0x15, 0x15, 0x1B, 0x11},
	'X': {0x11, 0x11, 0x0A, 0x04, 0x0A, 0x11, 0x11},
	'Y': {0x11, 0x11, 0x0A, 0x04, 0x04, 0x04, 0x04},
	'Z': {0x1F, 0x01, 0x02, 0x04, 0x08, 0x10, 0x1F},
	'0': {0x0E, 0x11, 0x13, 0x15, 0x19, 0x11, 0x0E},
	'1': {0x04, 0x0C, 0x04, 0x04, 0x04, 0x04, 0x0E},
	'2': {0x0E, 0x11, 0x01, 0x02, 0x04, 0x08, 0x1F},
	'3': {0x1F, 0x02, 0x04, 0x02, 0x01, 0x11, 0x0E},
	'4': {0x02, 0x06, 0x0A, 0x12, 0x1F, 0x02, 0x02},
	'5': {0x1F, 0x10, 0x1E, 0x01, 0x01, 0x11, 0x0E},
	'6': {0x06, 0x08, 0x10, 0x1E, 0x11, 0x11, 0x0E},
	'7': {0x1F, 0x01, 0x02, 0x04, 0x08, 0x08, 0x08},
	'8': {0x0E, 0x11, 0x11, 0x0E, 0x11, 0x11, 0x0E},
	'9': {0x0E, 0x11, 0x11, 0x0F, 0x01, 0x02, 0x0C},
	'-': {0x00, 0x00, 0x00, 0x1F, 0x00, 0x00, 0x00},
	'_': {0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x1F},
	'.': {0x00, 0x00, 0x00, 0x00, 0x00, 0x0C, 0x0C},
	':': {0x00, 0x0C, 0x0C, 0x00, 0x0C, 0x0C, 0x00},
	'/': {0x01, 0x02, 0x02, 0x04, 0x08, 0x08, 0x10},
	'(': {0x02, 0x04, 0x08, 0x08, 0x08, 0x04, 0x02},
	')': {0x08, 0x04, 0x02, 0x02, 0x02, 0x04, 0x08},
	'?': {0x0E, 0x11, 0x01, 0x02, 0x04, 0x00, 0x04},
}
