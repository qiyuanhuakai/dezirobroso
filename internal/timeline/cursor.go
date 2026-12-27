package timeline

import (
	"image"
	"math"

	"dezirobroso/internal/pilot"
)

const (
	cursorFadeInMS   int64   = 150
	cursorFadeOutMS  int64   = 280
	cursorHopMS      int64   = 35
	cursorHopMinDist float64 = 40.0
	cursorTrailMS    int64   = 340
	cursorTrailSteps int     = 18
)

type cursorPoint struct {
	x, y float64
}

type cursorEval struct {
	visible    bool
	x, y       float64 // Canvas-space tip coordinates (before scale)
	radius     float64 // Suggested brush radius in canvas px
	alpha      float64 // [0, 1]
	lift       float64 // [0, 1]: 0 = touching canvas, 1 = lifted mid-hop
	softWash   bool    // True during base_fills / shadows / highlights for softer brush halo
	pigmentRGB [3]uint8
	trail      []cursorPoint // Oldest -> newest canvas-space points behind tip
}

func isCursorTrackableEvent(ev TimelineEvent) bool {
	switch ev.Kind {
	case EventGuideDraw, EventMarkDraw, EventMarkErase, EventMarkModify:
		return true
	default:
		return false
	}
}

// cursorFadeOutEndMS returns the earliest timestamp at or after all painting events
// where the live cursor is guaranteed to have alpha == 0.
func cursorFadeOutEndMS(tl Timeline) int64 {
	var lastDrawEnd int64
	hasDraw := false
	for _, ev := range tl.Events {
		if !isCursorTrackableEvent(ev) {
			continue
		}
		if !hasDraw || ev.EndMS > lastDrawEnd {
			lastDrawEnd = ev.EndMS
			hasDraw = true
		}
	}
	paintEnd := tl.PaintEndMS()
	if !hasDraw || !tl.Cursor.Active() {
		return lastDrawEnd
	}
	return min(paintEnd, lastDrawEnd+cursorFadeOutMS)
}

func (e *PlaybackEngine) tipForEventAt(ev TimelineEvent, timeMS int64, overrideP *float64) (pilot.StrokeTip, [3]uint8) {
	defaultRGB := [3]uint8{0x5a, 0x42, 0x4c}
	var p float64
	if overrideP != nil {
		p = clampFloat(*overrideP, 0, 1)
	} else {
		var raw float64
		if timeMS >= ev.EndMS || ev.EndMS <= ev.StartMS {
			raw = 1.0
		} else if timeMS <= ev.StartMS {
			raw = 0.0
		} else {
			raw = float64(timeMS-ev.StartMS) / float64(ev.EndMS-ev.StartMS)
		}
		p = applyEasing(raw, ev.Easing)
	}

	if ev.Kind == EventGuideDraw {
		if rgb, err := parseHexRGB(e.guideColor); err == nil {
			defaultRGB = rgb
		}
		if ev.GuideIndex != nil {
			idx := *ev.GuideIndex
			if idx >= 0 && idx < len(e.guideRev.Brief.Guides) {
				return pilot.EstimateGuideTip(e.guideRev.Brief.Guides[idx], p), defaultRGB
			}
		}
		return pilot.StrokeTip{}, defaultRGB
	}

	revID := ev.RevisionID
	if ev.Kind == EventMarkErase && ev.FromRevision != "" {
		revID = ev.FromRevision
	}
	if revID == "" {
		revID = e.finalRev.ID
	}
	im, ok := e.lookupMark(revID, ev.MarkID)
	if !ok && revID != e.finalRev.ID {
		im, ok = e.lookupMark(e.finalRev.ID, ev.MarkID)
	}
	if !ok {
		return pilot.StrokeTip{}, defaultRGB
	}
	if rgb, err := parseHexRGB(im.op.Color); err == nil {
		defaultRGB = rgb
	} else if rgb, err := parseHexRGB(im.mark.Color); err == nil {
		defaultRGB = rgb
	}
	wipeAngle := 0.0
	autoAngle := true
	if ev.WipeAngleDeg != nil {
		wipeAngle = *ev.WipeAngleDeg
		autoAngle = false
	}
	reverse := ev.Kind == EventMarkErase
	tipP := p
	if reverse {
		tipP = 1.0 - p
	}
	tip := pilot.EstimateOperationTip(im.mark, im.op, tipP, ev.RevealStyle, wipeAngle, autoAngle, reverse)
	return tip, defaultRGB
}

func (e *PlaybackEngine) inCanvas(x, y float64) bool {
	if math.IsNaN(x) || math.IsNaN(y) || math.IsInf(x, 0) || math.IsInf(y, 0) {
		return false
	}
	w := float64(e.finalRev.Width)
	h := float64(e.finalRev.Height)
	return x >= 0 && x <= w && y >= 0 && y <= h
}

func isSoftWashStage(stageID string) bool {
	switch stageID {
	case "base_fills", "shadows", "highlights":
		return true
	default:
		return false
	}
}

// evaluateCursor deterministically computes the live brush cursor state at timeMS.
// Strictly returns visible=false at timeMS >= PaintEndMS() and after the fade-out window,
// preserving bit-for-bit 0-diff identity on the intact final artwork.
func (e *PlaybackEngine) evaluateCursor(timeMS int64) cursorEval {
	cfg := e.tl.Cursor
	if !cfg.Active() {
		return cursorEval{}
	}
	paintEnd := e.tl.PaintEndMS()
	if timeMS >= paintEnd || timeMS < 0 {
		return cursorEval{}
	}

	var firstDrawStart int64 = math.MaxInt64
	var lastDrawEnd int64 = -1
	activeIdx := -1
	var activeTip pilot.StrokeTip
	var activeRGB [3]uint8
	prevCompletedIdx := -1
	nextUpcomingIdx := -1

	for i, ev := range e.tl.Events {
		if !isCursorTrackableEvent(ev) {
			continue
		}
		if ev.StartMS < firstDrawStart {
			firstDrawStart = ev.StartMS
		}
		if ev.EndMS > lastDrawEnd {
			lastDrawEnd = ev.EndMS
		}
		if ev.StartMS <= timeMS && timeMS < ev.EndMS {
			// Pick the most recently started active event whose active tip is inside the canvas
			// so off-canvas bleed segments never lure the brush into the widescreen matte margin.
			if activeIdx < 0 || ev.StartMS >= e.tl.Events[activeIdx].StartMS {
				tip, rgb := e.tipForEventAt(ev, timeMS, nil)
				if tip.Valid && e.inCanvas(tip.X, tip.Y) {
					activeIdx = i
					activeTip = tip
					activeRGB = rgb
				}
			}
		} else if ev.EndMS <= timeMS {
			if prevCompletedIdx < 0 || ev.EndMS >= e.tl.Events[prevCompletedIdx].EndMS {
				prevCompletedIdx = i
			}
		} else if ev.StartMS > timeMS {
			if nextUpcomingIdx < 0 || ev.StartMS < e.tl.Events[nextUpcomingIdx].StartMS {
				nextUpcomingIdx = i
			}
		}
	}

	if lastDrawEnd < 0 || timeMS < firstDrawStart {
		return cursorEval{}
	}

	// Smooth fade-in over first 150ms.
	alpha := 1.0
	if elapsed := timeMS - firstDrawStart; elapsed < cursorFadeInMS {
		alpha *= easeInOutCubic(float64(elapsed) / float64(cursorFadeInMS))
	}

	// Smooth fade-out strictly reaching 0 before PaintEndMS().
	if timeMS >= lastDrawEnd {
		fadeDur := min(cursorFadeOutMS, paintEnd-lastDrawEnd)
		if fadeDur <= 0 || timeMS >= lastDrawEnd+fadeDur {
			return cursorEval{}
		}
		ft := float64(timeMS-lastDrawEnd) / float64(fadeDur)
		alpha *= 1.0 - easeInOutCubic(ft)
	}
	if alpha <= 0.002 {
		return cursorEval{}
	}

	// Case 1: Active drawing stroke (guaranteed in-canvas).
	if activeIdx >= 0 {
		ev := e.tl.Events[activeIdx]
		curTip, rgb := activeTip, activeRGB
		if !curTip.Valid || !e.inCanvas(curTip.X, curTip.Y) {
			return cursorEval{}
		}
		x, y := curTip.X, curTip.Y
		lift := 0.0

		// Smooth pen-lift hop over the first ~35ms when jumping > 40px from the previous on-canvas stroke.
		if elapsedIn := timeMS - ev.StartMS; elapsedIn >= 0 && elapsedIn < cursorHopMS {
			prevIdx := -1
			for j := activeIdx - 1; j >= 0; j-- {
				if isCursorTrackableEvent(e.tl.Events[j]) && e.tl.Events[j].StartMS < ev.StartMS {
					prevIdx = j
					break
				}
			}
			if prevIdx >= 0 {
				prevEv := e.tl.Events[prevIdx]
				var prevTip pilot.StrokeTip
				if prevEv.EndMS <= ev.StartMS {
					one := 1.0
					prevTip, _ = e.tipForEventAt(prevEv, prevEv.EndMS, &one)
				} else {
					prevTip, _ = e.tipForEventAt(prevEv, ev.StartMS, nil)
				}
				if prevTip.Valid && e.inCanvas(prevTip.X, prevTip.Y) && math.Hypot(curTip.X-prevTip.X, curTip.Y-prevTip.Y) > cursorHopMinDist {
					ht := float64(elapsedIn) / float64(cursorHopMS)
					s := easeInOutCubic(ht)
					x = prevTip.X + (curTip.X-prevTip.X)*s
					y = prevTip.Y + (curTip.Y-prevTip.Y)*s
					lift = math.Sin(math.Pi * ht)
				}
			}
		}

		var trail []cursorPoint
		if cfg.ShouldShowTrail() && lift < 0.25 {
			tStart := max(ev.StartMS, timeMS-cursorTrailMS)
			if timeMS > tStart {
				trail = make([]cursorPoint, 0, cursorTrailSteps+1)
				for s := range cursorTrailSteps {
					st := tStart + int64(float64(timeMS-tStart)*float64(s)/float64(cursorTrailSteps))
					tp, _ := e.tipForEventAt(ev, st, nil)
					if tp.Valid && e.inCanvas(tp.X, tp.Y) {
						trail = append(trail, cursorPoint{x: tp.X, y: tp.Y})
					}
				}
				trail = append(trail, cursorPoint{x: x, y: y})
			}
		}

		return cursorEval{
			visible:    true,
			x:          x,
			y:          y,
			radius:     curTip.Radius,
			alpha:      alpha,
			lift:       lift,
			softWash:   isSoftWashStage(ev.StageID),
			pigmentRGB: rgb,
			trail:      trail,
		}
	}

	// Case 2: Short gap between strokes (e.g., variant pose hold or sequential gap).
	if prevCompletedIdx >= 0 && nextUpcomingIdx >= 0 {
		prevEv := e.tl.Events[prevCompletedIdx]
		nextEv := e.tl.Events[nextUpcomingIdx]
		one, zero := 1.0, 0.0
		p0, rgb0 := e.tipForEventAt(prevEv, prevEv.EndMS, &one)
		p1, rgb1 := e.tipForEventAt(nextEv, nextEv.StartMS, &zero)
		p0OK := p0.Valid && e.inCanvas(p0.X, p0.Y)
		p1OK := p1.Valid && e.inCanvas(p1.X, p1.Y)
		if !p0OK && !p1OK {
			return cursorEval{}
		}
		if !p0OK {
			p0, rgb0 = p1, rgb1
		}
		if !p1OK {
			p1, rgb1 = p0, rgb0
		}
		gap := max(int64(1), nextEv.StartMS-prevEv.EndMS)
		gt := clampFloat(float64(timeMS-prevEv.EndMS)/float64(gap), 0, 1)
		s := easeInOutCubic(gt)
		lift := math.Sin(math.Pi * gt)
		// Softly dim during long pose holds (> 350ms) so the cursor feels calm and unobtrusive.
		gapAlpha := alpha
		if gap > 350 {
			gapAlpha *= 0.45 + 0.55*math.Abs(2*gt-1)
		}
		return cursorEval{
			visible:    true,
			x:          p0.X + (p1.X-p0.X)*s,
			y:          p0.Y + (p1.Y-p0.Y)*s,
			radius:     p0.Radius + (p1.Radius-p0.Radius)*s,
			alpha:      gapAlpha,
			lift:       lift,
			softWash:   isSoftWashStage(nextEv.StageID),
			pigmentRGB: rgb0,
		}
	}

	// Case 3: Post-painting smooth fade-out hold at the final painted stroke tip.
	if prevCompletedIdx >= 0 {
		prevEv := e.tl.Events[prevCompletedIdx]
		one := 1.0
		p0, rgb0 := e.tipForEventAt(prevEv, prevEv.EndMS, &one)
		if !p0.Valid || !e.inCanvas(p0.X, p0.Y) {
			return cursorEval{}
		}
		fadeDur := max(int64(1), min(cursorFadeOutMS, paintEnd-lastDrawEnd))
		ft := clampFloat(float64(timeMS-lastDrawEnd)/float64(fadeDur), 0, 1)
		return cursorEval{
			visible:    true,
			x:          p0.X,
			y:          p0.Y,
			radius:     p0.Radius,
			alpha:      alpha,
			lift:       ft,
			softWash:   isSoftWashStage(prevEv.StageID),
			pigmentRGB: rgb0,
		}
	}

	return cursorEval{}
}

// overlayPaintingCursor draws the live brush/pen/ring cursor onto dst when active at timeMS,
// strictly clipped to the rendered artwork canvas rectangle so neither trails nor the brush
// ever draw outside the painting into widescreen matte margins.
// For native canvas renders, pass fitScale=float64(e.scale), offX=0, offY=0.
// For fitted viewport renders, pass the exact viewport fit transform.
func (e *PlaybackEngine) overlayPaintingCursor(dst *image.NRGBA, timeMS int64, fitScale, offX, offY float64) {
	ev := e.evaluateCursor(timeMS)
	if !ev.visible || ev.alpha <= 0.002 {
		return
	}
	clip := image.Rect(
		int(math.Floor(offX)),
		int(math.Floor(offY)),
		int(math.Ceil(offX+float64(e.finalRev.Width)*fitScale)),
		int(math.Ceil(offY+float64(e.finalRev.Height)*fitScale)),
	).Intersect(dst.Bounds())
	if clip.Empty() {
		return
	}
	drawPaintingCursor(dst, clip, ev, e.tl.Cursor, fitScale, offX, offY)
}

func drawPaintingCursor(dst *image.NRGBA, clip image.Rectangle, ev cursorEval, cfg *CursorConfig, fitScale, offX, offY float64) {
	b := dst.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 || clip.Empty() {
		return
	}

	tipX := ev.x*fitScale + offX
	tipY := ev.y*fitScale + offY
	uiScale := clampFloat(float64(h)/1080.0, 0.45, 2.2) * cfg.ResolvedScale()
	alpha := float32(clampFloat(ev.alpha, 0, 1))
	lift := ev.lift

	pR := float32(ev.pigmentRGB[0]) / 255.0
	pG := float32(ev.pigmentRGB[1]) / 255.0
	pB := float32(ev.pigmentRGB[2]) / 255.0

	// 1. Optional vivid fading pigment motion ribbon behind the moving tip.
	if len(ev.trail) >= 2 && cfg.ShouldShowTrail() {
		drawCursorTrail(dst, clip, ev.trail, ev.softWash, fitScale, offX, offY, uiScale, alpha, pR, pG, pB)
	}

	// 2. Contact wash halo + wet-tip pigment bead right at (tipX, tipY).
	haloR := 10.5 * uiScale
	if ev.softWash {
		haloR = 17.5 * uiScale
	}
	haloStrength := float32((0.26 - 0.14*lift)) * alpha
	if haloStrength > 0.004 {
		drawSoftDisc(dst, clip, tipX, tipY, haloR, pR, pG, pB, haloStrength)
	}
	if lift < 0.45 {
		beadA := float32(0.88*(1.0-lift*1.8)) * alpha
		lum := 0.299*pR + 0.587*pG + 0.114*pB
		if lum > 0.76 {
			drawSoftDisc(dst, clip, tipX, tipY, 5.4*uiScale, 0.52, 0.40, 0.39, beadA*0.58)
		}
		drawSoftDisc(dst, clip, tipX, tipY, 4.0*uiScale, pR, pG, pB, beadA)
	}

	switch cfg.ResolvedStyle() {
	case CursorStyleRing:
		ringR := max(8.5*uiScale, min(ev.radius*fitScale, 30.0*uiScale))
		drawRingCursorSSAA(dst, clip, tipX, tipY, ringR, uiScale, alpha, lift, pR, pG, pB)
	case CursorStylePen:
		drawStylusCursorSSAA(dst, clip, tipX, tipY, uiScale, alpha, lift, pR, pG, pB, true)
	default: // CursorStyleBrush
		drawStylusCursorSSAA(dst, clip, tipX, tipY, uiScale, alpha, lift, pR, pG, pB, false)
	}
}

func drawCursorTrail(dst *image.NRGBA, clip image.Rectangle, trail []cursorPoint, softWash bool, fitScale, offX, offY, uiScale float64, alpha, pR, pG, pB float32) {
	n := len(trail)
	maxWidth := 3.8 * uiScale
	if softWash {
		maxWidth = 6.2 * uiScale
	}
	lum := 0.299*pR + 0.587*pG + 0.114*pB
	needsRim := lum > 0.76

	for i := 1; i < n; i++ {
		x0 := trail[i-1].x*fitScale + offX
		y0 := trail[i-1].y*fitScale + offY
		x1 := trail[i].x*fitScale + offX
		y1 := trail[i].y*fitScale + offY
		segLen := math.Hypot(x1-x0, y1-y0)
		if segLen < 0.25 {
			continue
		}
		frac := float64(i) / float64(n-1)
		rad := max(0.9, maxWidth*frac*0.78)
		segAlpha := float32(0.46*frac*frac) * alpha
		if segAlpha <= 0.002 {
			continue
		}
		outerRad := rad
		if needsRim {
			outerRad = rad + 1.8*uiScale
		}
		pad := int(math.Ceil(outerRad)) + 2
		minX := max(clip.Min.X, int(math.Floor(min(x0, x1)))-pad)
		maxX := min(clip.Max.X, int(math.Ceil(max(x0, x1)))+pad)
		minY := max(clip.Min.Y, int(math.Floor(min(y0, y1)))-pad)
		maxY := min(clip.Max.Y, int(math.Ceil(max(y0, y1)))+pad)
		dx, dy := x1-x0, y1-y0
		invLen2 := 1.0 / (dx*dx + dy*dy)
		for y := minY; y < maxY; y++ {
			py := float64(y) + 0.5
			for x := minX; x < maxX; x++ {
				px := float64(x) + 0.5
				t := clampFloat(((px-x0)*dx+(py-y0)*dy)*invLen2, 0, 1)
				cx, cy := x0+t*dx, y0+t*dy
				d := math.Hypot(px-cx, py-cy)
				if needsRim && d < outerRad+1.0 {
					rimCov := float32(clampFloat((outerRad+0.5-d)/1.6, 0, 1))
					if ra := float32(0.26*frac*frac) * alpha * rimCov; ra > 0.002 {
						blendNRGBAPixel(dst, x, y, 0.604, 0.486, 0.463, ra)
					}
				}
				if d >= rad+1.0 {
					continue
				}
				cov := float32(clampFloat((rad+0.5-d)/1.5, 0, 1))
				if a := segAlpha * cov; a > 0.002 {
					blendNRGBAPixel(dst, x, y, pR, pG, pB, a)
				}
			}
		}
	}
}

func drawSoftDisc(dst *image.NRGBA, clip image.Rectangle, cx, cy, r float64, cr, cg, cb, maxAlpha float32) {
	pad := int(math.Ceil(r)) + 1
	minX := max(clip.Min.X, int(math.Floor(cx))-pad)
	maxX := min(clip.Max.X, int(math.Ceil(cx))+pad)
	minY := max(clip.Min.Y, int(math.Floor(cy))-pad)
	maxY := min(clip.Max.Y, int(math.Ceil(cy))+pad)
	if minX >= maxX || minY >= maxY {
		return
	}
	invR := 1.0 / max(r, 1e-6)
	for y := minY; y < maxY; y++ {
		dy := (float64(y) + 0.5) - cy
		for x := minX; x < maxX; x++ {
			dx := (float64(x) + 0.5) - cx
			d := math.Hypot(dx, dy) * invR
			if d >= 1.0 {
				continue
			}
			k := 1.0 - d
			a := maxAlpha * float32(k*k)
			if a > 0.002 {
				blendNRGBAPixel(dst, x, y, cr, cg, cb, a)
			}
		}
	}
}

// overPremul composites straight color (sr,sg,sb) with alpha sa over premultiplied (pr,pg,pb,pa).
func overPremul(pr, pg, pb, pa, sr, sg, sb, sa float32) (float32, float32, float32, float32) {
	if sa <= 0 {
		return pr, pg, pb, pa
	}
	inv := 1.0 - sa
	return sr*sa + pr*inv, sg*sa + pg*inv, sb*sa + pb*inv, sa + pa*inv
}

// blendPremulOverNRGBA composites a premultiplied float32 sample onto dst at (x, y).
func blendPremulOverNRGBA(dst *image.NRGBA, x, y int, pr, pg, pb, pa float32) {
	if pa <= 0.0015 {
		return
	}
	off := dst.PixOffset(x, y)
	if pa >= 0.999 {
		dst.Pix[off] = floatToU8(pr)
		dst.Pix[off+1] = floatToU8(pg)
		dst.Pix[off+2] = floatToU8(pb)
		dst.Pix[off+3] = 255
		return
	}
	da := float32(dst.Pix[off+3]) / 255.0
	dr := float32(dst.Pix[off]) / 255.0 * da
	dg := float32(dst.Pix[off+1]) / 255.0 * da
	db := float32(dst.Pix[off+2]) / 255.0 * da
	inv := 1.0 - pa
	outA := pa + da*inv
	outR := pr + dr*inv
	outG := pg + dg*inv
	outB := pb + db*inv
	if outA >= 0.9995 {
		dst.Pix[off] = floatToU8(outR)
		dst.Pix[off+1] = floatToU8(outG)
		dst.Pix[off+2] = floatToU8(outB)
		dst.Pix[off+3] = 255
		return
	}
	if outA <= 0.0005 {
		return
	}
	invA := 1.0 / outA
	dst.Pix[off] = floatToU8(outR * invA)
	dst.Pix[off+1] = floatToU8(outG * invA)
	dst.Pix[off+2] = floatToU8(outB * invA)
	dst.Pix[off+3] = floatToU8(outA)
}

// drawRingCursorSSAA renders a 4x4 supersampled (16x MSAA) tablet brush reticle + active pigment dot.
func drawRingCursorSSAA(dst *image.NRGBA, clip image.Rectangle, tipX, tipY, radius, uiScale float64, alpha float32, lift float64, pR, pG, pB float32) {
	r := radius * (1.0 + 0.14*lift)
	tickLen := 4.0 * uiScale
	pad := int(math.Ceil(r+tickLen)) + 4
	minX := max(clip.Min.X, int(math.Floor(tipX))-pad)
	maxX := min(clip.Max.X, int(math.Ceil(tipX))+pad)
	minY := max(clip.Min.Y, int(math.Floor(tipY))-pad)
	maxY := min(clip.Max.Y, int(math.Ceil(tipY))+pad)
	if minX >= maxX || minY >= maxY {
		return
	}

	outerHalf := max(0.75, 1.05*uiScale)
	innerHalf := max(0.60, 0.85*uiScale)
	dotR := max(1.7, 2.3*uiScale)
	tickHalfW := max(0.55, 0.72*uiScale)
	const inv16 = float32(1.0 / 16.0)
	var subOff = [4]float64{0.125, 0.375, 0.625, 0.875}

	for y := minY; y < maxY; y++ {
		for x := minX; x < maxX; x++ {
			var accR, accG, accB, accA float32
			for _, oy := range subOff {
				dy := (float64(y) + oy) - tipY
				for _, ox := range subOff {
					dx := (float64(x) + ox) - tipX
					dist := math.Hypot(dx, dy)
					var pr, pg, pb, pa float32

					// Outer dark contrast ring (visible on ivory/blush paper).
					if math.Abs(dist-(r+innerHalf)) <= outerHalf {
						pr, pg, pb, pa = overPremul(pr, pg, pb, pa, 0.15, 0.13, 0.19, 0.78)
					}
					// Inner luminous ivory ring (visible on dark hair/lines).
					if math.Abs(dist-r) <= innerHalf {
						pr, pg, pb, pa = overPremul(pr, pg, pb, pa, 0.99, 0.98, 0.96, 0.94)
					}
					// 4 cardinal micro-ticks outside ring.
					if dist >= r+outerHalf+innerHalf*0.4 && dist <= r+outerHalf+innerHalf*0.4+tickLen {
						if min(math.Abs(dx), math.Abs(dy)) <= tickHalfW {
							pr, pg, pb, pa = overPremul(pr, pg, pb, pa, 0.18, 0.16, 0.22, 0.72)
						}
					}
					// Crisp center pinpoint dot tinted with active pigment + bright rim.
					if dist <= dotR+0.9*uiScale {
						if dist <= dotR {
							pr, pg, pb, pa = overPremul(pr, pg, pb, pa, pR, pG, pB, 0.96)
						} else {
							pr, pg, pb, pa = overPremul(pr, pg, pb, pa, 0.99, 0.98, 0.96, 0.88)
						}
					}
					accR += pr
					accG += pg
					accB += pb
					accA += pa
				}
			}
			if accA > 0 {
				blendPremulOverNRGBA(dst, x, y, accR*inv16*alpha, accG*inv16*alpha, accB*inv16*alpha, accA*inv16*alpha)
			}
		}
	}
}

// drawStylusCursorSSAA renders a 4x4 supersampled (16x MSAA) studio-grade artist sable brush
// (penMode=false) or precision steel fountain/drafting pen nib (penMode=true) angled ~38° upper-right
// so its needle-sharp tip touches the exact active drawing pixel (tipX, tipY).
func drawStylusCursorSSAA(dst *image.NRGBA, clip image.Rectangle, tipX, tipY, uiScale float64, alpha float32, lift float64, pR, pG, pB float32, penMode bool) {
	// Unit vector along barrel pointing up-right (~38° clockwise from vertical).
	const angle = -52.0 * math.Pi / 180.0
	ax := math.Cos(angle) // +0.616
	ay := math.Sin(angle) // -0.788
	pxVec := -ay          // +0.788 (perpendicular down-right)
	pyVec := ax           // +0.616

	totalLen := 58.0 * uiScale
	if penMode {
		totalLen = 54.0 * uiScale
	}
	maxHalfW := 4.8 * uiScale
	liftShiftX := (3.2 + 5.2*lift) * uiScale
	liftShiftY := (5.2 + 6.8*lift) * uiScale

	// Tight bounding box covering brush + soft drop shadow + contrast rim, strictly clipped to canvas.
	endX := tipX + ax*totalLen
	endY := tipY + ay*totalLen
	pad := int(math.Ceil(maxHalfW + 13.0*uiScale))
	minX := max(clip.Min.X, int(math.Floor(min(tipX, endX)))-pad)
	maxX := min(clip.Max.X, int(math.Ceil(max(tipX, endX)+liftShiftX))+pad)
	minY := max(clip.Min.Y, int(math.Floor(min(tipY, endY)))-pad)
	maxY := min(clip.Max.Y, int(math.Ceil(max(tipY, endY)+liftShiftY))+pad)
	if minX >= maxX || minY >= maxY {
		return
	}

	bristleEnd := 15.5 * uiScale
	ferruleEnd := 23.0 * uiScale
	nibEnd := 17.0 * uiScale
	collarEnd := 21.0 * uiScale

	profileHalfW := func(u float64) float64 {
		if u < 0 || u > totalLen {
			return -1
		}
		if penMode {
			if u <= nibEnd {
				t := u / nibEnd
				// Fine needle point flaring into beveled fountain-nib shoulders.
				shoulder := math.Sin(math.Pow(t, 0.72) * math.Pi * 0.62)
				return (0.28 + 3.45*shoulder) * uiScale
			}
			if u <= collarEnd {
				return 3.55 * uiScale
			}
			t := (u - collarEnd) / (totalLen - collarEnd)
			hw := (3.70 - 1.35*t) * uiScale
			capDist := totalLen - u
			if capDist < hw {
				hw = math.Sqrt(max(0, hw*hw-(hw-capDist)*(hw-capDist)))
			}
			return hw
		}
		// Classical sable artist brush profile:
		// needle-sharp flame-like bristle tip -> sleek champagne-gold ferrule -> sculpted walnut/ebony handle.
		if u <= bristleEnd {
			t := u / bristleEnd
			// Needle-sharp tip swelling smoothly to a lush sable belly at t~0.68, tucking neatly into ferrule.
			belly := math.Sin(math.Pow(t, 0.85) * math.Pi * 0.82)
			return (0.26 + 3.65*belly) * uiScale
		}
		if u <= ferruleEnd {
			t := (u - bristleEnd) / (ferruleEnd - bristleEnd)
			return (3.35 + 0.25*t) * uiScale
		}
		// Sculpted painter's handle: gentle ergonomic swell near ferrule, tapering gracefully to rounded tail.
		t := (u - ferruleEnd) / (totalLen - ferruleEnd)
		swell := math.Sin(math.Min(t*2.4, 1.0) * math.Pi * 0.5)
		hw := (3.60 + 0.50*swell*(1.0-t) - 1.75*math.Pow(t, 1.15)) * uiScale
		capDist := totalLen - u
		if capDist < hw {
			hw = math.Sqrt(max(0, hw*hw-(hw-capDist)*(hw-capDist)))
		}
		return hw
	}

	rimW := max(0.85, 1.05*uiScale)
	shadowBlur := (3.2 + 2.4*lift) * uiScale
	shadowAlphaMax := float32(0.22*(1.0-0.35*lift)) * alpha
	glintR := max(1.1, 1.5*uiScale)
	glintAlpha := float32(0.75 * (1.0 - 0.55*lift))
	const inv16 = float32(1.0 / 16.0)
	var subOff = [4]float64{0.125, 0.375, 0.625, 0.875}

	for y := minY; y < maxY; y++ {
		// Center-sample soft drop shadow once per pixel (Gaussian blur is already smooth).
		pyC := float64(y) + 0.5
		for x := minX; x < maxX; x++ {
			pxC := float64(x) + 0.5

			// 1. Soft offset drop shadow underneath brush.
			sdx := (pxC - liftShiftX) - tipX
			sdy := (pyC - liftShiftY) - tipY
			su := sdx*ax + sdy*ay
			if su >= -shadowBlur && su <= totalLen+shadowBlur {
				scu := clampFloat(su, 0, totalLen)
				shw := profileHalfW(scu)
				if shw > 0 {
					sv := math.Abs(sdx*pxVec + sdy*pyVec)
					distS := math.Hypot(max(0, sv-shw), su-scu)
					if distS < shadowBlur {
						k := 1.0 - distS/shadowBlur
						sa := shadowAlphaMax * float32(k*k)
						if sa > 0.002 {
							blendNRGBAPixel(dst, x, y, 0.12, 0.10, 0.15, sa)
						}
					}
				}
			}

			// Fast pixel-level reject before 4x4 SSAA loop.
			dxC := pxC - tipX
			dyC := pyC - tipY
			uC := dxC*ax + dyC*ay
			vC := math.Abs(dxC*pxVec + dyC*pyVec)
			if uC < -rimW-2 || uC > totalLen+rimW+2 || vC > maxHalfW+rimW+2 {
				continue
			}

			// 2. 4x4 supersampled (16x MSAA) body + contrast rim + fine metallic details + tip glint.
			var accR, accG, accB, accA float32
			for _, oy := range subOff {
				py := float64(y) + oy
				dy := py - tipY
				for _, ox := range subOff {
					px := float64(x) + ox
					dx := px - tipX
					u := dx*ax + dy*ay
					v := dx*pxVec + dy*pyVec

					var pr, pg, pb, pa float32
					if u >= -rimW && u <= totalLen+rimW {
						cu := clampFloat(u, 0, totalLen)
						hw := profileHalfW(cu)
						if hw > 0 {
							absV := math.Abs(v)
							dist := math.Hypot(max(0, absV-hw), u-cu)
							if dist <= 0 {
								vn := clampFloat(v/max(hw, 1e-6), -1, 1) // -1 = upper-left lit bevel, +1 = lower shaded side
								spec := float32(math.Exp(-math.Pow((vn+0.42)/0.28, 2)))
								bounce := float32(math.Exp(-math.Pow((vn-0.72)/0.26, 2))) * 0.12
								shade := float32(clampFloat(0.5*(vn+1.0), 0, 1))

								var cr, cg, cb float32
								if penMode {
									switch {
									case u <= nibEnd:
										// Brushed steel fountain nib with beveled shoulders, fine center slit & breather hole.
										cr = 0.78 - 0.28*shade + 0.24*spec + bounce
										cg = 0.81 - 0.28*shade + 0.22*spec + bounce
										cb = 0.86 - 0.26*shade + 0.18*spec + bounce
										if u < 4.5*uiScale {
											k := float32(1.0 - u/(4.5*uiScale))
											cr = cr*(1-k*0.70) + pR*k*0.70
											cg = cg*(1-k*0.70) + pG*k*0.70
											cb = cb*(1-k*0.70) + pB*k*0.70
										}
										// Precision nib slit and circular breather hole.
										breatherDist := math.Hypot(u-10.2*uiScale, v)
										if breatherDist < 0.78*uiScale || (math.Abs(v) < 0.28*uiScale && u > 1.2*uiScale && u < 10.2*uiScale) {
											cr, cg, cb = 0.18, 0.17, 0.22
										}
									case u <= collarEnd:
										// Polished silver/chrome collar with fine groove rings.
										cr = 0.86 - 0.30*shade + 0.18*spec + bounce
										cg = 0.88 - 0.30*shade + 0.16*spec + bounce
										cb = 0.92 - 0.26*shade + 0.12*spec + bounce
										if math.Abs(u-nibEnd) < 0.45*uiScale || math.Abs(u-collarEnd) < 0.45*uiScale {
											cr *= 0.52
											cg *= 0.52
											cb *= 0.56
										}
									default:
										// Sleek matte charcoal-graphite drafting barrel with crisp highlight ridge.
										cr = 0.23 - 0.09*shade + 0.24*spec + bounce
										cg = 0.24 - 0.09*shade + 0.24*spec + bounce
										cb = 0.29 - 0.10*shade + 0.26*spec + bounce
									}
								} else {
									switch {
									case u <= bristleEnd:
										// Sable calligraphy bristle: dark-ink belly smoothly dipped into active pigment at needle point.
										tipBlend := float32(clampFloat(1.0-u/(7.5*uiScale), 0, 1))
										tipBlend = tipBlend * tipBlend
										grain := float32(0.03 * math.Sin(vn*9.0))
										baseR := float32(0.19 - 0.07*shade + 0.18*spec + bounce + grain)
										baseG := float32(0.15 - 0.06*shade + 0.15*spec + bounce + grain)
										baseB := float32(0.18 - 0.07*shade + 0.16*spec + bounce + grain)
										cr = baseR*(1-tipBlend*0.80) + pR*tipBlend*0.80
										cg = baseG*(1-tipBlend*0.80) + pG*tipBlend*0.80
										cb = baseB*(1-tipBlend*0.80) + pB*tipBlend*0.80
									case u <= ferruleEnd:
										// Brushed champagne-gold metallic ferrule with razor-thin crimped seam grooves.
										cr = 0.82 - 0.28*shade + 0.22*spec + bounce
										cg = 0.70 - 0.25*shade + 0.24*spec + bounce
										cb = 0.48 - 0.18*shade + 0.26*spec + bounce
										if math.Abs(u-bristleEnd) < 0.42*uiScale ||
											math.Abs(u-(bristleEnd+1.6*uiScale)) < 0.34*uiScale ||
											math.Abs(u-(ferruleEnd-1.6*uiScale)) < 0.34*uiScale ||
											math.Abs(u-ferruleEnd) < 0.42*uiScale {
											cr *= 0.56
											cg *= 0.54
											cb *= 0.52
										}
									default:
										// Sculpted rosewood/ebony studio brush handle with lengthwise glossy specular ridge.
										cr = 0.28 - 0.10*shade + 0.28*spec + bounce
										cg = 0.21 - 0.08*shade + 0.22*spec + bounce
										cb = 0.24 - 0.09*shade + 0.22*spec + bounce
									}
								}
								pr, pg, pb, pa = overPremul(pr, pg, pb, pa, clampF32(cr), clampF32(cg), clampF32(cb), 1.0)
							} else if dist <= rimW {
								// Crisp soft ivory contrast rim so brush pops on dark hair and light paper alike.
								rk := float32(1.0 - dist/rimW)
								pr, pg, pb, pa = overPremul(pr, pg, pb, pa, 0.99, 0.98, 0.96, 0.82*rk)
							}
						}
					}

					// Subtle pinpoint targeting glint right at exact (tipX, tipY) when touching canvas.
					if tipDist := math.Hypot(dx, dy); tipDist <= glintR {
						gk := float32(1.0 - tipDist/glintR)
						pr, pg, pb, pa = overPremul(pr, pg, pb, pa, 1.0, 0.99, 0.95, glintAlpha*gk)
					}

					accR += pr
					accG += pg
					accB += pb
					accA += pa
				}
			}

			if accA > 0 {
				blendPremulOverNRGBA(dst, x, y, accR*inv16*alpha, accG*inv16*alpha, accB*inv16*alpha, accA*inv16*alpha)
			}
		}
	}
}

func blendNRGBAPixel(dst *image.NRGBA, x, y int, sr, sg, sb, sa float32) {
	off := dst.PixOffset(x, y)
	if sa >= 0.999 {
		dst.Pix[off] = floatToU8(sr)
		dst.Pix[off+1] = floatToU8(sg)
		dst.Pix[off+2] = floatToU8(sb)
		dst.Pix[off+3] = 255
		return
	}
	da := float32(dst.Pix[off+3]) / 255.0
	dr := float32(dst.Pix[off]) / 255.0 * da
	dg := float32(dst.Pix[off+1]) / 255.0 * da
	db := float32(dst.Pix[off+2]) / 255.0 * da
	inv := 1.0 - sa
	outA := sa + da*inv
	outR := sr*sa + dr*inv
	outG := sg*sa + dg*inv
	outB := sb*sa + db*inv
	if outA >= 0.9995 {
		dst.Pix[off] = floatToU8(outR)
		dst.Pix[off+1] = floatToU8(outG)
		dst.Pix[off+2] = floatToU8(outB)
		dst.Pix[off+3] = 255
		return
	}
	if outA <= 0.0005 {
		return
	}
	invA := 1.0 / outA
	dst.Pix[off] = floatToU8(outR * invA)
	dst.Pix[off+1] = floatToU8(outG * invA)
	dst.Pix[off+2] = floatToU8(outB * invA)
	dst.Pix[off+3] = floatToU8(outA)
}

func clampF32(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
