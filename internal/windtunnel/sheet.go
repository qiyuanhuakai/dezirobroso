package windtunnel

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"slices"
	"strings"

	"dezirobroso/internal/collision2d"
)

// StripOptions configures the layout of a rendered diagnostic contact-sheet PNG.
type StripOptions struct {
	Width  int    `json:"width"`
	Height int    `json:"height"`
	Panels int    `json:"panels"`
	Title  string `json:"title"`
}

var (
	colBG          = color.NRGBA{0x11, 0x14, 0x1B, 0xFF}
	colPanelBG     = color.NRGBA{0x17, 0x1C, 0x26, 0xFF}
	colPanelBorder = color.NRGBA{0x2A, 0x32, 0x42, 0xFF}
	colHeaderBG    = color.NRGBA{0x14, 0x18, 0x21, 0xFF}
	colText        = color.NRGBA{0xE2, 0xE8, 0xF0, 0xFF}
	colTextMuted   = color.NRGBA{0x94, 0xA3, 0xB8, 0xFF}
	colColliderIn  = color.NRGBA{0x24, 0x30, 0x42, 0xFF}
	colColliderOut = color.NRGBA{0x64, 0x74, 0x8B, 0xFF}
	colRestPose    = color.NRGBA{0x47, 0x55, 0x69, 0xFF}
	colContactRed  = color.NRGBA{0xEF, 0x44, 0x44, 0xFF}
	colPassGreen   = color.NRGBA{0x22, 0xC5, 0x5E, 0xFF}
	colWarnAmber   = color.NRGBA{0xF5, 0x9E, 0x0B, 0xFF}
	colFailRed     = color.NRGBA{0xEF, 0x44, 0x44, 0xFF}
	colWaveCyan    = color.NRGBA{0x38, 0xBD, 0xF8, 0xFF}
	colWaveFill    = color.NRGBA{0x19, 0x35, 0x4A, 0xFF}
	colGridLine    = color.NRGBA{0x22, 0x2A, 0x38, 0xFF}
	colExciteTint  = color.NRGBA{0x2D, 0x26, 0x18, 0xFF}

	partPalette = []color.NRGBA{
		{0x38, 0xBD, 0xF8, 0xFF}, // sky
		{0x34, 0xD3, 0x99, 0xFF}, // emerald
		{0xA7, 0x8B, 0xFA, 0xFF}, // violet
		{0xFB, 0xBF, 0x24, 0xFF}, // amber
		{0xF4, 0x72, 0xB6, 0xFF}, // pink
		{0xFB, 0x92, 0x3C, 0xFF}, // orange
	}
)

// RenderDiagnosticStrip renders a dark-studio contact sheet PNG summarizing the simulation
// frames, colliders, rest/deformed geometry, contact markers, and oscillation waveform.
func RenderDiagnosticStrip(report *Report, colliders *collision2d.Field, opts StripOptions) (*image.NRGBA, error) {
	if report == nil {
		return nil, fmt.Errorf("windtunnel: report is nil")
	}

	w := opts.Width
	if w <= 0 {
		w = 1280
	}
	h := opts.Height
	if h <= 0 {
		h = 360
	}
	panels := opts.Panels
	if panels <= 0 {
		panels = 8
	}

	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	fillRect(img, 0, 0, w, h, colBG)

	headerH := 28
	statusBarH := 4
	pad := 8
	waveH := maxInt(64, minInt(110, h/4))
	panelAreaY := headerH + pad
	panelAreaH := h - headerH - waveH - statusBarH - pad*3
	if panelAreaH < 40 {
		panelAreaH = 40
	}
	waveY := panelAreaY + panelAreaH + pad

	// Determine status badge color and text.
	statusLabel, statusCol := "PASS", colPassGreen
	if !report.Passed {
		hasErr := false
		for _, f := range report.Findings {
			if f.Severity == "error" {
				hasErr = true
				break
			}
		}
		if hasErr {
			statusLabel, statusCol = "FAIL", colFailRed
		} else {
			statusLabel, statusCol = "WARN", colWarnAmber
		}
	}

	// Draw header bar.
	fillRect(img, 0, 0, w, headerH, colHeaderBG)
	drawHLine(img, 0, w-1, headerH-1, colPanelBorder)
	title := strings.TrimSpace(opts.Title)
	if title == "" {
		title = fmt.Sprintf("WINDTUNNEL | %s | %.2FS @ %.0FFPS", strings.ToUpper(string(report.Impulse)), report.DurationSec, report.FPS)
	}
	drawText(img, pad+2, 10, title, colText, 1)

	badgeW := len(statusLabel)*6 + 16
	badgeX := w - pad - badgeW
	fillRect(img, badgeX, 5, badgeW, 18, statusCol)
	drawText(img, badgeX+8, 10, statusLabel, colBG, 1)

	// Collect sorted chain and pendulum keys for consistent color assignment.
	chainKeys, pendKeys := collectKeys(report.Frames)
	keyColor := make(map[string]color.NRGBA, len(chainKeys)+len(pendKeys))
	ci := 0
	for _, k := range chainKeys {
		keyColor[k] = partPalette[ci%len(partPalette)]
		ci++
	}
	for _, k := range pendKeys {
		keyColor[k] = partPalette[ci%len(partPalette)]
		ci++
	}

	// Compute shared world bounding box across colliders and all frames.
	minX, minY, maxX, maxY, hasBounds := computeWorldBounds(report.Frames, colliders)
	if !hasBounds {
		minX, minY, maxX, maxY = -100, -100, 100, 100
	}
	worldW := math.Max(20, maxX-minX)
	worldH := math.Max(20, maxY-minY)
	cxWorld := 0.5 * (minX + maxX)
	cyWorld := 0.5 * (minY + maxY)

	// Render panel grid.
	gap := 6
	totalGap := gap * (panels - 1)
	panelW := (w - pad*2 - totalGap) / panels
	if panelW < 16 {
		panelW = 16
	}

	var restFrame *FrameSnapshot
	if len(report.Frames) > 0 {
		restFrame = &report.Frames[0]
	}

	for pi := 0; pi < panels; pi++ {
		px := pad + pi*(panelW+gap)
		py := panelAreaY
		pw := panelW
		if pi == panels-1 {
			pw = w - pad - px
		}
		ph := panelAreaH

		fillRect(img, px, py, pw, ph, colPanelBG)
		drawRectBorder(img, px, py, pw, ph, colPanelBorder)

		// Viewport transform preserving aspect ratio.
		innerPad := 10.0
		availW := math.Max(4, float64(pw)-2*innerPad)
		availH := math.Max(4, float64(ph)-2*innerPad-14)
		scale := math.Min(availW/worldW, availH/worldH)
		screenCX := float64(px) + 0.5*float64(pw)
		screenCY := float64(py) + 0.5*(float64(ph)-12)
		toScreen := func(pt [2]float64) (int, int) {
			sx := screenCX + (pt[0]-cxWorld)*scale
			sy := screenCY + (pt[1]-cyWorld)*scale
			return int(math.Round(sx)), int(math.Round(sy))
		}

		// Clip drawing loosely to panel interior.
		clipRect := image.Rect(px+1, py+1, px+pw-1, py+ph-1)

		// 1. Colliders.
		if colliders != nil {
			for _, col := range colliders.Colliders {
				drawCollider(img, clipRect, col, toScreen, scale)
			}
		}

		// 2. Rest pose (faint gray).
		if restFrame != nil {
			for _, k := range chainKeys {
				drawChain(img, clipRect, restFrame.ChainPoints[k], colRestPose, toScreen, 1, false)
			}
			for _, k := range pendKeys {
				tip := restFrame.PendulumTips[k]
				// Draw faint rest marker dot.
				sx, sy := toScreen(tip)
				drawDisc(img, clipRect, sx, sy, 2, colRestPose)
			}
		}

		// 3. Deformed pose for sampled frame.
		if len(report.Frames) > 0 {
			fIdx := 0
			if panels > 1 {
				fIdx = int(math.Round(float64(pi) * float64(len(report.Frames)-1) / float64(panels-1)))
			}
			if fIdx >= len(report.Frames) {
				fIdx = len(report.Frames) - 1
			}
			frame := report.Frames[fIdx]

			for _, k := range chainKeys {
				pts := frame.ChainPoints[k]
				drawChain(img, clipRect, pts, keyColor[k], toScreen, 2, true)
				// Draw red contact markers where chain touches or penetrates a collider.
				if colliders != nil && frame.MaxPenetrationPx > 0 {
					for i := 1; i < len(pts); i++ {
						if nearCollider(colliders, pts[i], 3.0) {
							sx, sy := toScreen(pts[i])
							drawCircleOutline(img, clipRect, sx, sy, 4, colContactRed)
							drawDisc(img, clipRect, sx, sy, 2, colContactRed)
						}
					}
				}
			}

			for _, k := range pendKeys {
				tip, ok := frame.PendulumTips[k]
				if !ok {
					continue
				}
				sx, sy := toScreen(tip)
				// If rest tip exists, connect faint trajectory line from shifted rest root approximation.
				if restFrame != nil {
					if rTip, ok := restFrame.PendulumTips[k]; ok {
						rx, ry := toScreen(rTip)
						drawLineClipped(img, clipRect, rx, ry, sx, sy, keyColor[k])
					}
				}
				drawDisc(img, clipRect, sx, sy, 3, keyColor[k])
				if colliders != nil && frame.MaxPenetrationPx > 0 && nearCollider(colliders, tip, 3.0) {
					drawCircleOutline(img, clipRect, sx, sy, 5, colContactRed)
				}
			}

			// 4. Timestamp & progress bar at bottom of panel.
			barY := py + ph - 4
			progCol := colWaveCyan
			if frame.Impulse.ExcitationActive {
				progCol = colWarnAmber
			}
			prog := 0.0
			if report.DurationSec > 0 {
				prog = clamp01(frame.TimeSec / report.DurationSec)
			}
			barW := int(math.Round(float64(pw-2) * prog))
			fillRect(img, px+1, barY, barW, 3, progCol)

			if pw >= 44 {
				drawText(img, px+4, py+ph-13, fmt.Sprintf("%.2FS", frame.TimeSec), colTextMuted, 1)
			}
			if frame.MaxPenetrationPx > maxShoulderClipErrorPx {
				drawDisc(img, clipRect, px+pw-8, py+8, 3, colContactRed)
			}
		}
	}

	// Bottom oscillation waveform panel.
	wx := pad
	ww := w - pad*2
	fillRect(img, wx, waveY, ww, waveH, colPanelBG)
	drawRectBorder(img, wx, waveY, ww, waveH, colPanelBorder)

	// Highlight excitation window inside waveform graph.
	plotX := wx + 8
	plotY := waveY + 18
	plotW := ww - 16
	plotH := waveH - 28
	if plotW < 10 {
		plotW = 10
	}
	if plotH < 10 {
		plotH = 10
	}

	exEndSec := 0.0
	for i, f := range report.Frames {
		if f.Impulse.ExcitationActive {
			exEndSec = f.TimeSec
			if report.DurationSec > 0 {
				x0 := plotX + int(math.Round(float64(plotW)*float64(i)/float64(maxInt(1, len(report.Frames)-1))))
				x1 := plotX + int(math.Round(float64(plotW)*float64(i+1)/float64(maxInt(1, len(report.Frames)-1))))
				if x1 <= x0 {
					x1 = x0 + 1
				}
				fillRect(img, x0, plotY, x1-x0, plotH, colExciteTint)
			}
		}
	}

	// Grid lines.
	drawHLine(img, plotX, plotX+plotW-1, plotY+plotH-1, colGridLine)
	drawHLine(img, plotX, plotX+plotW-1, plotY+plotH/2, colGridLine)
	drawHLine(img, plotX, plotX+plotW-1, plotY, colGridLine)

	// Plot waveform.
	wave := report.Waveform
	if len(wave) > 0 {
		maxW := 0.0
		for _, v := range wave {
			if isFinite(v) && v > maxW {
				maxW = v
			}
		}
		if maxW <= 1e-6 {
			maxW = 1.0
		}
		waveClip := image.Rect(plotX, plotY, plotX+plotW, plotY+plotH)
		prevX, prevY := plotX, plotY+plotH-1
		for i, v := range wave {
			tFrac := 0.0
			if len(wave) > 1 {
				tFrac = float64(i) / float64(len(wave)-1)
			}
			sx := plotX + int(math.Round(tFrac*float64(plotW-1)))
			nv := 0.0
			if isFinite(v) {
				nv = clamp01(v / maxW)
			}
			sy := plotY + plotH - 1 - int(math.Round(nv*float64(plotH-2)))
			fillRect(img, sx, sy, 1, plotY+plotH-sy, colWaveFill)
			if i > 0 {
				drawLineClipped(img, waveClip, prevX, prevY, sx, sy, colWaveCyan)
			}
			prevX, prevY = sx, sy
		}
	}

	// Draw vertical settling time marker.
	if report.DurationSec > 0 {
		settleT := clamp01((exEndSec + report.MaxSettlingTimeSec) / report.DurationSec)
		mx := plotX + int(math.Round(settleT*float64(plotW-1)))
		markerCol := colPassGreen
		if report.MaxSettlingTimeSec > maxSettlingWarnSec {
			markerCol = colWarnAmber
		}
		for y := plotY; y < plotY+plotH; y += 3 {
			if img.Bounds().Intersect(image.Rect(mx, y, mx+1, y+2)) != image.ZR {
				img.SetNRGBA(mx, y, markerCol)
				if y+1 < plotY+plotH {
					img.SetNRGBA(mx, y+1, markerCol)
				}
			}
		}
	}

	// Waveform header metrics line.
	summary := fmt.Sprintf("SETTLE %.2FS  REBOUND %d  BEND %.1FDEG  DRIFT %.1FPX  CLIP %.1FPX",
		report.MaxSettlingTimeSec, report.MaxReboundCount, report.MaxTipBendDeg, report.MaxRootDriftPx, report.MaxShoulderPenetrationPx)
	drawText(img, plotX, waveY+6, summary, colTextMuted, 1)

	// Bottom PASS/WARN/FAIL indicator strip.
	fillRect(img, 0, h-statusBarH, w, statusBarH, statusCol)

	return img, nil
}

func collectKeys(frames []FrameSnapshot) (chainKeys, pendKeys []string) {
	cSet := make(map[string]struct{})
	pSet := make(map[string]struct{})
	for _, f := range frames {
		for k := range f.ChainPoints {
			cSet[k] = struct{}{}
		}
		for k := range f.PendulumTips {
			pSet[k] = struct{}{}
		}
	}
	for k := range cSet {
		chainKeys = append(chainKeys, k)
	}
	for k := range pSet {
		pendKeys = append(pendKeys, k)
	}
	slices.Sort(chainKeys)
	slices.Sort(pendKeys)
	return chainKeys, pendKeys
}

func computeWorldBounds(frames []FrameSnapshot, colliders *collision2d.Field) (minX, minY, maxX, maxY float64, ok bool) {
	expand := func(x, y float64) {
		if !isFinite(x) || !isFinite(y) {
			return
		}
		if !ok {
			minX, maxX = x, x
			minY, maxY = y, y
			ok = true
			return
		}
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
	if colliders != nil {
		for _, c := range colliders.Colliders {
			r := c.EffectiveRadius()
			expand(c.A[0]-r, c.A[1]-r)
			expand(c.A[0]+r, c.A[1]+r)
			expand(c.B[0]-r, c.B[1]-r)
			expand(c.B[0]+r, c.B[1]+r)
		}
	}
	for _, f := range frames {
		for _, pts := range f.ChainPoints {
			for _, pt := range pts {
				expand(pt[0], pt[1])
			}
		}
		for _, pt := range f.PendulumTips {
			expand(pt[0], pt[1])
		}
	}
	return
}

func nearCollider(f *collision2d.Field, pt [2]float64, tol float64) bool {
	if f == nil {
		return false
	}
	for _, c := range f.Colliders {
		dist, _, _ := c.SignedDistance(pt)
		if dist <= tol {
			return true
		}
	}
	return false
}

func drawCollider(img *image.NRGBA, clip image.Rectangle, c collision2d.Collider, toScreen func([2]float64) (int, int), scale float64) {
	rPx := int(math.Round(c.EffectiveRadius() * scale))
	if rPx < 1 {
		rPx = 1
	}
	ax, ay := toScreen(c.A)
	bx, by := toScreen(c.B)
	if c.Kind == collision2d.ColliderCircle || (ax == bx && ay == by) {
		drawDisc(img, clip, ax, ay, rPx, colColliderIn)
		drawCircleOutline(img, clip, ax, ay, rPx, colColliderOut)
		return
	}
	// Capsule body: sample discs along segment, then outline endpoints & edges.
	steps := maxInt(1, int(math.Hypot(float64(bx-ax), float64(by-ay))))
	for i := 0; i <= steps; i++ {
		t := float64(i) / float64(steps)
		x := int(math.Round(float64(ax) + float64(bx-ax)*t))
		y := int(math.Round(float64(ay) + float64(by-ay)*t))
		drawDisc(img, clip, x, y, rPx, colColliderIn)
	}
	drawCircleOutline(img, clip, ax, ay, rPx, colColliderOut)
	drawCircleOutline(img, clip, bx, by, rPx, colColliderOut)
	dx := float64(bx - ax)
	dy := float64(by - ay)
	l := math.Hypot(dx, dy)
	if l > 1e-6 {
		nx := -dy / l * float64(rPx)
		ny := dx / l * float64(rPx)
		drawLineClipped(img, clip, int(math.Round(float64(ax)+nx)), int(math.Round(float64(ay)+ny)), int(math.Round(float64(bx)+nx)), int(math.Round(float64(by)+ny)), colColliderOut)
		drawLineClipped(img, clip, int(math.Round(float64(ax)-nx)), int(math.Round(float64(ay)-ny)), int(math.Round(float64(bx)-nx)), int(math.Round(float64(by)-ny)), colColliderOut)
	}
}

func drawChain(img *image.NRGBA, clip image.Rectangle, pts [][2]float64, col color.NRGBA, toScreen func([2]float64) (int, int), thickness int, drawNodes bool) {
	if len(pts) < 2 {
		return
	}
	for i := 0; i < len(pts)-1; i++ {
		x0, y0 := toScreen(pts[i])
		x1, y1 := toScreen(pts[i+1])
		drawLineClipped(img, clip, x0, y0, x1, y1, col)
		if thickness > 1 {
			drawLineClipped(img, clip, x0+1, y0, x1+1, y1, col)
		}
	}
	if drawNodes {
		for i, pt := range pts {
			x, y := toScreen(pt)
			rad := 1
			if i == 0 || i == len(pts)-1 {
				rad = 2
			}
			drawDisc(img, clip, x, y, rad, col)
		}
	}
}

func fillRect(img *image.NRGBA, x, y, w, h int, col color.NRGBA) {
	if w <= 0 || h <= 0 {
		return
	}
	r := image.Rect(x, y, x+w, y+h).Intersect(img.Bounds())
	if r.Empty() {
		return
	}
	draw.Draw(img, r, &image.Uniform{C: col}, image.Point{}, draw.Src)
}

func drawRectBorder(img *image.NRGBA, x, y, w, h int, col color.NRGBA) {
	drawHLine(img, x, x+w-1, y, col)
	drawHLine(img, x, x+w-1, y+h-1, col)
	for py := y; py < y+h; py++ {
		setPix(img, img.Bounds(), x, py, col)
		setPix(img, img.Bounds(), x+w-1, py, col)
	}
}

func drawHLine(img *image.NRGBA, x0, x1, y int, col color.NRGBA) {
	if x0 > x1 {
		x0, x1 = x1, x0
	}
	b := img.Bounds()
	for x := x0; x <= x1; x++ {
		setPix(img, b, x, y, col)
	}
}

func drawLineClipped(img *image.NRGBA, clip image.Rectangle, x0, y0, x1, y1 int, col color.NRGBA) {
	dx := x1 - x0
	if dx < 0 {
		dx = -dx
	}
	dy := y1 - y0
	if dy < 0 {
		dy = -dy
	}
	sx := -1
	if x0 < x1 {
		sx = 1
	}
	sy := -1
	if y0 < y1 {
		sy = 1
	}
	err := dx - dy
	for {
		setPix(img, clip, x0, y0, col)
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

func drawDisc(img *image.NRGBA, clip image.Rectangle, cx, cy, r int, col color.NRGBA) {
	r2 := r * r
	for dy := -r; dy <= r; dy++ {
		for dx := -r; dx <= r; dx++ {
			if dx*dx+dy*dy <= r2 {
				setPix(img, clip, cx+dx, cy+dy, col)
			}
		}
	}
}

func drawCircleOutline(img *image.NRGBA, clip image.Rectangle, cx, cy, r int, col color.NRGBA) {
	x, y := r, 0
	err := 1 - x
	for x >= y {
		setPix(img, clip, cx+x, cy+y, col)
		setPix(img, clip, cx+y, cy+x, col)
		setPix(img, clip, cx-y, cy+x, col)
		setPix(img, clip, cx-x, cy+y, col)
		setPix(img, clip, cx-x, cy-y, col)
		setPix(img, clip, cx-y, cy-x, col)
		setPix(img, clip, cx+y, cy-x, col)
		setPix(img, clip, cx+x, cy-y, col)
		y++
		if err < 0 {
			err += 2*y + 1
		} else {
			x--
			err += 2*(y-x) + 1
		}
	}
}

func setPix(img *image.NRGBA, clip image.Rectangle, x, y int, col color.NRGBA) {
	if x < clip.Min.X || x >= clip.Max.X || y < clip.Min.Y || y >= clip.Max.Y {
		return
	}
	img.SetNRGBA(x, y, col)
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// Minimal crisp 5x7 uppercase ASCII bitmap font.
var font5x7 = map[rune][7]uint8{
	' ': {0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00},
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
	'W': {0x11, 0x11, 0x11, 0x15, 0x15, 0x15, 0x0A},
	'X': {0x11, 0x11, 0x0A, 0x04, 0x0A, 0x11, 0x11},
	'Y': {0x11, 0x11, 0x0A, 0x04, 0x04, 0x04, 0x04},
	'Z': {0x1F, 0x01, 0x02, 0x04, 0x08, 0x10, 0x1F},
	'.': {0x00, 0x00, 0x00, 0x00, 0x00, 0x0C, 0x0C},
	',': {0x00, 0x00, 0x00, 0x00, 0x0C, 0x04, 0x08},
	':': {0x00, 0x0C, 0x0C, 0x00, 0x0C, 0x0C, 0x00},
	'-': {0x00, 0x00, 0x00, 0x1F, 0x00, 0x00, 0x00},
	'_': {0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x1F},
	'|': {0x04, 0x04, 0x04, 0x04, 0x04, 0x04, 0x04},
	'/': {0x01, 0x01, 0x02, 0x04, 0x08, 0x10, 0x10},
	'@': {0x0E, 0x11, 0x17, 0x15, 0x17, 0x10, 0x0E},
	'%': {0x18, 0x19, 0x02, 0x04, 0x08, 0x13, 0x03},
	'+': {0x00, 0x04, 0x04, 0x1F, 0x04, 0x04, 0x00},
}

func drawText(img *image.NRGBA, x, y int, text string, col color.NRGBA, scale int) {
	if scale < 1 {
		scale = 1
	}
	b := img.Bounds()
	cursorX := x
	for _, r := range strings.ToUpper(text) {
		glyph, ok := font5x7[r]
		if !ok {
			glyph = font5x7[' ']
		}
		for row := 0; row < 7; row++ {
			bits := glyph[row]
			for colBit := 0; colBit < 5; colBit++ {
				if bits&(1<<(4-colBit)) != 0 {
					for sy := 0; sy < scale; sy++ {
						for sx := 0; sx < scale; sx++ {
							setPix(img, b, cursorX+colBit*scale+sx, y+row*scale+sy, col)
						}
					}
				}
			}
		}
		cursorX += 6 * scale
	}
}
