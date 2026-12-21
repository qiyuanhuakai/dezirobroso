package sideguide

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"sort"
	"strconv"
	"strings"
)

// Guide visual palette constants (subtle dark studio blueprint theme).
var (
	guideBgColor     = color.NRGBA{R: 0x1A, G: 0x1D, B: 0x24, A: 0xFF}
	guideMinorGrid   = color.NRGBA{R: 0x22, G: 0x26, B: 0x30, A: 0xFF}
	guideMajorGrid   = color.NRGBA{R: 0x2C, G: 0x32, B: 0x40, A: 0xFF}
	guideAxisColor   = color.NRGBA{R: 0x52, G: 0x71, B: 0x94, A: 0xFF}
	guideTextLight   = color.NRGBA{R: 0xF1, G: 0xF4, B: 0xF9, A: 0xFF}
	guideTextMuted   = color.NRGBA{R: 0xA8, G: 0xB3, B: 0xC5, A: 0xFF}
	guideStripBg     = color.NRGBA{R: 0x11, G: 0x13, B: 0x18, A: 0xDC}
	guideStripBorder = color.NRGBA{R: 0x3A, G: 0x42, B: 0x52, A: 0xFF}
)

var levelLineColors = map[string]color.NRGBA{
	"crown":    {R: 0xF6, G: 0xB9, B: 0x3B, A: 0xFF},
	"brow":     {R: 0x78, G: 0xE0, B: 0x8F, A: 0xFF},
	"eye":      {R: 0x4B, G: 0xCF, B: 0xFA, A: 0xFF},
	"nose":     {R: 0xFF, G: 0x9F, B: 0x43, A: 0xFF},
	"mouth":    {R: 0xFF, G: 0x6B, B: 0x81, A: 0xFF},
	"chin":     {R: 0xE0, G: 0x56, B: 0xFD, A: 0xFF},
	"shoulder": {R: 0x70, G: 0xA1, B: 0xFF, A: 0xFF},
	"waist":    {R: 0x2E, G: 0xD5, B: 0x73, A: 0xFF},
	"hem":      {R: 0xFF, G: 0xA5, B: 0x02, A: 0xFF},
	"ground":   {R: 0xA4, G: 0xB0, B: 0xBE, A: 0xFF},
}

var roleFallbackPastels = map[string]color.NRGBA{
	"face":       {R: 0xFD, G: 0xDB, B: 0xCC, A: 0xFF},
	"neck":       {R: 0xF3, G: 0xC6, B: 0xB6, A: 0xFF},
	"ear":        {R: 0xF8, G: 0xCE, B: 0xBE, A: 0xFF},
	"nose":       {R: 0xF4, G: 0xB3, B: 0xA2, A: 0xFF},
	"mouth":      {R: 0xF2, G: 0x8B, B: 0x9B, A: 0xFF},
	"cheek":      {R: 0xFA, G: 0xA0, B: 0xB2, A: 0xFF},
	"eye":        {R: 0x8D, G: 0xC6, B: 0xFF, A: 0xFF},
	"iris":       {R: 0x5E, G: 0xA8, B: 0xF8, A: 0xFF},
	"lash":       {R: 0x45, G: 0x4A, B: 0x61, A: 0xFF},
	"brow":       {R: 0x6D, G: 0x5B, B: 0x7B, A: 0xFF},
	"hair_front": {R: 0xC5, G: 0xA3, B: 0xFF, A: 0xFF},
	"hair_side":  {R: 0xB3, G: 0x8E, B: 0xF7, A: 0xFF},
	"hair_back":  {R: 0x8E, G: 0x6C, B: 0xD1, A: 0xFF},
	"ahoge":      {R: 0xD4, G: 0xB8, B: 0xFF, A: 0xFF},
	"hair_acc":   {R: 0xFF, G: 0xC3, B: 0x6D, A: 0xFF},
	"hat":        {R: 0xD6, G: 0x9E, B: 0x7B, A: 0xFF},
	"torso":      {R: 0x9B, G: 0xD4, B: 0xE8, A: 0xFF},
	"collar":     {R: 0xFF, G: 0xB8, B: 0xC6, A: 0xFF},
	"arm":        {R: 0xB2, G: 0xE1, B: 0xF0, A: 0xFF},
	"sleeve":     {R: 0xA0, G: 0xD8, B: 0xEA, A: 0xFF},
	"hand":       {R: 0xFA, G: 0xD2, B: 0xC2, A: 0xFF},
	"skirt":      {R: 0xF6, G: 0xA6, B: 0xC1, A: 0xFF},
	"leg":        {R: 0xE9, G: 0xC2, B: 0xB4, A: 0xFF},
	"foot":       {R: 0x8C, G: 0x9E, B: 0xB5, A: 0xFF},
	"tail":       {R: 0xB8, G: 0x9B, B: 0xE6, A: 0xFF},
	"wing":       {R: 0xD1, G: 0xE8, B: 0xFF, A: 0xFF},
	"generic":    {R: 0xB8, G: 0xC4, B: 0xD4, A: 0xFF},
}

// RenderGuidePNG renders a crisp, deterministic visual scaffold image containing
// a dark blueprint grid, center axis line, semi-transparent 2.5D side-view
// silhouette block-out shapes, colored horizontal anatomical level lines with
// labels, facing indicator, and a bottom palette swatch strip for $token colors.
func RenderGuidePNG(result *GuideResult) (*image.NRGBA, error) {
	if result == nil {
		return nil, errors.New("sideguide: GuideResult must not be nil")
	}
	if result.CanvasWidth <= 0 || result.CanvasHeight <= 0 {
		return nil, fmt.Errorf("sideguide: invalid canvas size %dx%d", result.CanvasWidth, result.CanvasHeight)
	}

	w, h := result.CanvasWidth, result.CanvasHeight
	img := image.NewNRGBA(image.Rect(0, 0, w, h))

	// 1. Background and subtle grid.
	fillRect(img, 0, 0, w, h, guideBgColor)
	for x := 0; x < w; x += 32 {
		c := guideMinorGrid
		if x%128 == 0 {
			c = guideMajorGrid
		}
		drawVLine(img, x, 0, h-1, c)
	}
	for y := 0; y < h; y += 32 {
		c := guideMinorGrid
		if y%128 == 0 {
			c = guideMajorGrid
		}
		drawHLine(img, 0, w-1, y, c)
	}

	// 2. Center vertical axis line (dashed).
	cx := int(math.Round(result.CenterX))
	if cx >= 0 && cx < w {
		for y := 0; y < h; y++ {
			if (y/6)%2 == 0 {
				blendPixel(img, cx, y, color.NRGBA{R: guideAxisColor.R, G: guideAxisColor.G, B: guideAxisColor.B, A: 0xB8})
			}
		}
	}

	// 3. Soft semi-transparent 2.5D side silhouette shapes (back-to-front).
	parts := make([]ProjectedPart, len(result.ProjectedParts))
	copy(parts, result.ProjectedParts)
	sort.SliceStable(parts, func(i, j int) bool {
		return parts[i].RecommendedZOrder < parts[j].RecommendedZOrder
	})

	facing := result.Facing
	if facing == "" {
		facing = FacingRight
	}

	for _, pp := range parts {
		if !pp.VisibleInSide {
			continue
		}
		baseRole, _ := canonicalizeRole(pp.Role)
		col := resolvePartColor(pp.TokenColor, result.Palette, baseRole)
		drawPartSilhouette(img, pp.SideBounds, baseRole, facing, col)
	}

	// 4. Crisp colored horizontal anatomical level lines spanning canvas.
	lastLabelY := -100
	for _, lv := range result.Levels {
		y := int(math.Round(lv.Y))
		if y < 0 || y >= h {
			continue
		}
		lc, ok := levelLineColors[lv.Name]
		if !ok {
			lc = color.NRGBA{R: 0x90, G: 0xA4, B: 0xAE, A: 0xFF}
		}
		drawHLineBlend(img, 0, w-1, y, color.NRGBA{R: lc.R, G: lc.G, B: lc.B, A: 0xD8})

		// Pill label on left edge (avoid vertical collisions between close levels).
		label := strings.ToUpper(lv.Name)
		labelY := y - 9
		if labelY < 2 {
			labelY = y + 2
		}
		if labelY < lastLabelY+11 {
			labelY = lastLabelY + 11
		}
		if labelY+9 < h-40 {
			pw := len(label)*6 + 8
			fillRectBlend(img, 6, labelY, 6+pw, labelY+10, color.NRGBA{R: 0x10, G: 0x12, B: 0x18, A: 0xC8})
			fillRectBlend(img, 6, labelY, 9, labelY+10, lc)
			drawText5x7(img, 12, labelY+2, label, lc)
			lastLabelY = labelY
		}

		// Right-edge exact Y pixel coordinate readout.
		yText := strconv.Itoa(y)
		rx := w - len(yText)*6 - 8
		if rx > 120 {
			drawText5x7(img, rx, labelY+2, yText, color.NRGBA{R: lc.R, G: lc.G, B: lc.B, A: 0xC0})
		}
	}

	// 5. Top-center facing badge.
	badge := "SIDE-R >"
	if facing == FacingLeft {
		badge = "< SIDE-L"
	}
	bw := len(badge)*6 + 12
	bx := cx - bw/2
	if bx < 8 {
		bx = 8
	}
	if bx+bw > w-8 {
		bx = w - bw - 8
	}
	if bx >= 0 && w >= bw+4 && h >= 24 {
		fillRectBlend(img, bx, 6, bx+bw, 20, guideStripBg)
		drawRectBorder(img, bx, 6, bx+bw-1, 19, guideAxisColor)
		drawText5x7(img, bx+6, 10, badge, guideTextLight)
	}

	// 6. Palette swatch strip along bottom edge for $token colors.
	if len(result.Palette) > 0 && w >= 48 && h >= 44 {
		drawPaletteStrip(img, result.Palette)
	}

	return img, nil
}

// EncodePNG encodes img as a standard PNG byte slice.
func EncodePNG(img *image.NRGBA) ([]byte, error) {
	if img == nil {
		return nil, errors.New("sideguide: image must not be nil")
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, fmt.Errorf("sideguide: encode png: %w", err)
	}
	return buf.Bytes(), nil
}

func drawPartSilhouette(img *image.NRGBA, bounds [4]float64, baseRole string, facing Facing, base color.NRGBA) {
	fill := color.NRGBA{R: base.R, G: base.G, B: base.B, A: 0x78}
	edge := color.NRGBA{R: base.R, G: base.G, B: base.B, A: 0xD8}

	x0, y0, x1, y1 := bounds[0], bounds[1], bounds[2], bounds[3]
	if x1 <= x0 || y1 <= y0 {
		return
	}

	ix0 := int(math.Floor(x0))
	iy0 := int(math.Floor(y0))
	ix1 := int(math.Ceil(x1))
	iy1 := int(math.Ceil(y1))
	bw := x1 - x0
	bh := y1 - y0
	pcx := 0.5 * (x0 + x1)
	pcy := 0.5 * (y0 + y1)

	switch baseRole {
	case "nose":
		// Directional triangular wedge pointing toward facing direction.
		dirRight := facing != FacingLeft
		for y := iy0; y <= iy1; y++ {
			t := (float64(y) + 0.5 - y0) / math.Max(bh, 1)
			if t < 0 || t > 1 {
				continue
			}
			// Widest near base-bottom (t≈0.72), tapering sharply to bridge at top.
			span := math.Min(1.0, t/0.72)
			if t > 0.72 {
				span = math.Max(0.25, 1.0-(t-0.72)/0.45)
			}
			for x := ix0; x <= ix1; x++ {
				u := (float64(x) + 0.5 - x0) / math.Max(bw, 1)
				if u < 0 || u > 1 {
					continue
				}
				inside := (dirRight && u <= span) || (!dirRight && u >= 1.0-span)
				if inside {
					distEdge := math.Abs(u - span)
					if !dirRight {
						distEdge = math.Abs(u - (1.0 - span))
					}
					if distEdge*bw < 1.2 || y == iy0 || y == iy1 {
						blendPixel(img, x, y, edge)
					} else {
						blendPixel(img, x, y, fill)
					}
				}
			}
		}

	case "face", "eye", "iris", "cheek", "ear":
		// Soft ellipse silhouette.
		rx := math.Max(bw*0.5, 1)
		ry := math.Max(bh*0.5, 1)
		for y := iy0; y <= iy1; y++ {
			ny := (float64(y) + 0.5 - pcy) / ry
			for x := ix0; x <= ix1; x++ {
				nx := (float64(x) + 0.5 - pcx) / rx
				d := math.Hypot(nx, ny)
				if d <= 1.0 {
					if d >= 1.0-1.3/math.Min(rx, ry) {
						blendPixel(img, x, y, edge)
					} else {
						blendPixel(img, x, y, fill)
					}
				}
			}
		}

	case "skirt":
		// Flared trapezoid silhouette (narrower waist at top, wider hem at bottom).
		for y := iy0; y <= iy1; y++ {
			t := (float64(y) + 0.5 - y0) / math.Max(bh, 1)
			if t < 0 || t > 1 {
				continue
			}
			halfSpan := bw * (0.28 + 0.22*t)
			lx := int(math.Floor(pcx - halfSpan))
			rx := int(math.Ceil(pcx + halfSpan))
			for x := lx; x <= rx; x++ {
				if x == lx || x == rx || y == iy0 || y == iy1 {
					blendPixel(img, x, y, edge)
				} else {
					blendPixel(img, x, y, fill)
				}
			}
		}

	default:
		// Rounded rectangle silhouette.
		rad := math.Min(math.Min(bw, bh)*0.28, 12.0)
		for y := iy0; y <= iy1; y++ {
			for x := ix0; x <= ix1; x++ {
				fx := float64(x) + 0.5
				fy := float64(y) + 0.5
				if fx < x0 || fx > x1 || fy < y0 || fy > y1 {
					continue
				}
				dx := math.Max(0, math.Abs(fx-pcx)-(bw*0.5-rad))
				dy := math.Max(0, math.Abs(fy-pcy)-(bh*0.5-rad))
				d := math.Hypot(dx, dy)
				if d <= rad+0.1 {
					isBorder := (rad-d) < 1.25 || x == ix0 || x == ix1 || y == iy0 || y == iy1
					if isBorder {
						blendPixel(img, x, y, edge)
					} else {
						blendPixel(img, x, y, fill)
					}
				}
			}
		}
	}
}

func drawPaletteStrip(img *image.NRGBA, palette map[string]string) {
	keys := make([]string, 0, len(palette))
	for k := range palette {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	w := img.Bounds().Dx()
	h := img.Bounds().Dy()
	stripH := 30
	sy0 := h - stripH - 4
	sx0 := 6
	sx1 := w - 6
	if sy0 < 0 || sx1 <= sx0 {
		return
	}

	fillRectBlend(img, sx0, sy0, sx1, sy0+stripH, guideStripBg)
	drawRectBorder(img, sx0, sy0, sx1-1, sy0+stripH-1, guideStripBorder)

	title := "PALETTE"
	drawText5x7(img, sx0+8, sy0+11, title, guideTextMuted)
	x := sx0 + 8 + len(title)*6 + 10

	for _, k := range keys {
		hexVal := palette[k]
		col, ok := parseHexColor(hexVal)
		if !ok {
			col = color.NRGBA{R: 0x80, G: 0x80, B: 0x80, A: 0xFF}
		}
		label := strings.ToUpper(strings.TrimPrefix(k, "$"))
		if len(label) > 10 {
			label = label[:10]
		}
		itemW := 18 + len(label)*6 + 12
		if x+itemW > sx1-4 {
			break
		}
		// Color swatch square.
		fillRect(img, x, sy0+7, x+16, sy0+23, col)
		drawRectBorder(img, x, sy0+7, x+15, sy0+22, color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0x88})
		drawText5x7(img, x+20, sy0+11, label, guideTextLight)
		x += itemW
	}
}

func resolvePartColor(tokenColor string, palette map[string]string, baseRole string) color.NRGBA {
	if tokenColor != "" {
		if hexVal, ok := lookupPaletteColor(tokenColor, palette); ok {
			if c, ok := parseHexColor(hexVal); ok {
				return c
			}
		}
		if c, ok := parseHexColor(tokenColor); ok {
			return c
		}
	}
	if c, ok := roleFallbackPastels[baseRole]; ok {
		return c
	}
	return roleFallbackPastels["generic"]
}

func parseHexColor(s string) (color.NRGBA, bool) {
	h := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "#"))
	switch len(h) {
	case 3:
		r, ok1 := parseHexByte(string([]byte{h[0], h[0]}))
		g, ok2 := parseHexByte(string([]byte{h[1], h[1]}))
		b, ok3 := parseHexByte(string([]byte{h[2], h[2]}))
		if ok1 && ok2 && ok3 {
			return color.NRGBA{R: r, G: g, B: b, A: 0xFF}, true
		}
	case 6:
		r, ok1 := parseHexByte(h[0:2])
		g, ok2 := parseHexByte(h[2:4])
		b, ok3 := parseHexByte(h[4:6])
		if ok1 && ok2 && ok3 {
			return color.NRGBA{R: r, G: g, B: b, A: 0xFF}, true
		}
	case 8:
		r, ok1 := parseHexByte(h[0:2])
		g, ok2 := parseHexByte(h[2:4])
		b, ok3 := parseHexByte(h[4:6])
		a, ok4 := parseHexByte(h[6:8])
		if ok1 && ok2 && ok3 && ok4 {
			return color.NRGBA{R: r, G: g, B: b, A: a}, true
		}
	}
	return color.NRGBA{}, false
}

func parseHexByte(s string) (uint8, bool) {
	v, err := strconv.ParseUint(s, 16, 8)
	if err != nil {
		return 0, false
	}
	return uint8(v), true
}

func fillRect(img *image.NRGBA, x0, y0, x1, y1 int, c color.NRGBA) {
	b := img.Bounds()
	if x0 < b.Min.X {
		x0 = b.Min.X
	}
	if y0 < b.Min.Y {
		y0 = b.Min.Y
	}
	if x1 > b.Max.X {
		x1 = b.Max.X
	}
	if y1 > b.Max.Y {
		y1 = b.Max.Y
	}
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
}

func fillRectBlend(img *image.NRGBA, x0, y0, x1, y1 int, c color.NRGBA) {
	b := img.Bounds()
	if x0 < b.Min.X {
		x0 = b.Min.X
	}
	if y0 < b.Min.Y {
		y0 = b.Min.Y
	}
	if x1 > b.Max.X {
		x1 = b.Max.X
	}
	if y1 > b.Max.Y {
		y1 = b.Max.Y
	}
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			blendPixel(img, x, y, c)
		}
	}
}

func drawHLine(img *image.NRGBA, x0, x1, y int, c color.NRGBA) {
	b := img.Bounds()
	if y < b.Min.Y || y >= b.Max.Y {
		return
	}
	if x0 < b.Min.X {
		x0 = b.Min.X
	}
	if x1 >= b.Max.X {
		x1 = b.Max.X - 1
	}
	for x := x0; x <= x1; x++ {
		img.SetNRGBA(x, y, c)
	}
}

func drawHLineBlend(img *image.NRGBA, x0, x1, y int, c color.NRGBA) {
	b := img.Bounds()
	if y < b.Min.Y || y >= b.Max.Y {
		return
	}
	if x0 < b.Min.X {
		x0 = b.Min.X
	}
	if x1 >= b.Max.X {
		x1 = b.Max.X - 1
	}
	for x := x0; x <= x1; x++ {
		blendPixel(img, x, y, c)
	}
}

func drawVLine(img *image.NRGBA, x, y0, y1 int, c color.NRGBA) {
	b := img.Bounds()
	if x < b.Min.X || x >= b.Max.X {
		return
	}
	if y0 < b.Min.Y {
		y0 = b.Min.Y
	}
	if y1 >= b.Max.Y {
		y1 = b.Max.Y - 1
	}
	for y := y0; y <= y1; y++ {
		img.SetNRGBA(x, y, c)
	}
}

func drawRectBorder(img *image.NRGBA, x0, y0, x1, y1 int, c color.NRGBA) {
	drawHLineBlend(img, x0, x1, y0, c)
	drawHLineBlend(img, x0, x1, y1, c)
	for y := y0; y <= y1; y++ {
		blendPixel(img, x0, y, c)
		blendPixel(img, x1, y, c)
	}
}

func blendPixel(img *image.NRGBA, x, y int, src color.NRGBA) {
	b := img.Bounds()
	if x < b.Min.X || x >= b.Max.X || y < b.Min.Y || y >= b.Max.Y {
		return
	}
	if src.A == 0 {
		return
	}
	if src.A == 255 {
		img.SetNRGBA(x, y, src)
		return
	}
	dst := img.NRGBAAt(x, y)
	sa := float64(src.A) / 255.0
	da := float64(dst.A) / 255.0
	oa := sa + da*(1-sa)
	if oa <= 0 {
		return
	}
	r := (float64(src.R)*sa + float64(dst.R)*da*(1-sa)) / oa
	g := (float64(src.G)*sa + float64(dst.G)*da*(1-sa)) / oa
	bl := (float64(src.B)*sa + float64(dst.B)*da*(1-sa)) / oa
	img.SetNRGBA(x, y, color.NRGBA{
		R: uint8(math.Round(r)),
		G: uint8(math.Round(g)),
		B: uint8(math.Round(bl)),
		A: uint8(math.Round(oa * 255)),
	})
}

func drawText5x7(img *image.NRGBA, x, y int, s string, col color.NRGBA) {
	cx := x
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch >= 'a' && ch <= 'z' {
			ch -= 'a' - 'A'
		}
		glyph, ok := font5x7[ch]
		if !ok {
			glyph = font5x7[' ']
		}
		for row := 0; row < 7; row++ {
			bits := glyph[row]
			for colIdx := 0; colIdx < 5; colIdx++ {
				if (bits>>(4-colIdx))&1 == 1 {
					blendPixel(img, cx+colIdx, y+row, col)
				}
			}
		}
		cx += 6
	}
}

// Compact deterministic 5x7 uppercase bitmap font (stdlib-only, zero deps).
var font5x7 = map[byte][7]uint8{
	' ': {0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00},
	'-': {0x00, 0x00, 0x00, 0x1F, 0x00, 0x00, 0x00},
	'_': {0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x1F},
	'<': {0x02, 0x04, 0x08, 0x10, 0x08, 0x04, 0x02},
	'>': {0x08, 0x04, 0x02, 0x01, 0x02, 0x04, 0x08},
	'$': {0x04, 0x0F, 0x14, 0x0E, 0x05, 0x1E, 0x04},
	'#': {0x0A, 0x0A, 0x1F, 0x0A, 0x1F, 0x0A, 0x0A},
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
	'A': {0x0E, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11},
	'B': {0x1E, 0x11, 0x11, 0x1E, 0x11, 0x11, 0x1E},
	'C': {0x0E, 0x11, 0x10, 0x10, 0x10, 0x11, 0x0E},
	'D': {0x1C, 0x12, 0x11, 0x11, 0x11, 0x12, 0x1C},
	'E': {0x1F, 0x10, 0x10, 0x1E, 0x10, 0x10, 0x1F},
	'F': {0x1F, 0x10, 0x10, 0x1E, 0x10, 0x10, 0x10},
	'G': {0x0E, 0x11, 0x10, 0x17, 0x11, 0x11, 0x0F},
	'H': {0x11, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11},
	'I': {0x0E, 0x04, 0x04, 0x04, 0x04, 0x04, 0x0E},
	'J': {0x07, 0x02, 0x02, 0x02, 0x02, 0x12, 0x0C},
	'K': {0x11, 0x12, 0x14, 0x18, 0x14, 0x12, 0x11},
	'L': {0x10, 0x10, 0x10, 0x10, 0x10, 0x10, 0x1F},
	'M': {0x11, 0x1B, 0x15, 0x15, 0x11, 0x11, 0x11},
	'N': {0x11, 0x11, 0x19, 0x15, 0x13, 0x11, 0x11},
	'O': {0x0E, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0E},
	'P': {0x1E, 0x11, 0x11, 0x1E, 0x10, 0x10, 0x10},
	'Q': {0x0E, 0x11, 0x11, 0x11, 0x15, 0x12, 0x0D},
	'R': {0x1E, 0x11, 0x11, 0x1E, 0x14, 0x12, 0x11},
	'S': {0x0F, 0x10, 0x10, 0x0E, 0x01, 0x01, 0x1E},
	'T': {0x1F, 0x04, 0x04, 0x04, 0x04, 0x04, 0x04},
	'U': {0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0E},
	'V': {0x11, 0x11, 0x11, 0x11, 0x11, 0x0A, 0x04},
	'W': {0x11, 0x11, 0x11, 0x15, 0x15, 0x1B, 0x11},
	'X': {0x11, 0x11, 0x0A, 0x04, 0x0A, 0x11, 0x11},
	'Y': {0x11, 0x11, 0x0A, 0x04, 0x04, 0x04, 0x04},
	'Z': {0x1F, 0x01, 0x02, 0x04, 0x08, 0x10, 0x1F},
}
