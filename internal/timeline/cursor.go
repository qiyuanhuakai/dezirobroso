package timeline

import (
	"image"
	"math"

	"dezirobroso/internal/pilot"
)

const (
	cursorFadeInMS   int64   = 150
	cursorFadeOutMS  int64   = 280
	cursorHopMS      int64   = 85
	cursorHopMinDist float64 = 20.0
	cursorTrailMS    int64   = 180
	cursorTrailSteps int     = 8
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
			// Pick the most recently started active event (tie-break by later event order)
			// so the cursor tracks one coherent stroke without teleporting between overlaps.
			if activeIdx < 0 || ev.StartMS >= e.tl.Events[activeIdx].StartMS {
				activeIdx = i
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

	// Case 1: Active drawing stroke.
	if activeIdx >= 0 {
		ev := e.tl.Events[activeIdx]
		curTip, rgb := e.tipForEventAt(ev, timeMS, nil)
		if !curTip.Valid {
			return cursorEval{}
		}
		x, y := curTip.X, curTip.Y
		lift := 0.0

		// Smooth pen-lift hop over the first ~85ms when jumping > 20px from the previous stroke.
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
				if prevTip.Valid && math.Hypot(curTip.X-prevTip.X, curTip.Y-prevTip.Y) > cursorHopMinDist {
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
					if tp.Valid {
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
		if !p0.Valid && !p1.Valid {
			return cursorEval{}
		}
		if !p0.Valid {
			p0, rgb0 = p1, rgb1
		}
		if !p1.Valid {
			p1, rgb1 = p0, rgb0
		}
		gap := max(int64(1), nextEv.StartMS-prevEv.StartMS)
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
		if !p0.Valid {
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

// overlayPaintingCursor draws the live brush/pen/ring cursor onto dst when active at timeMS.
// For native canvas renders, pass fitScale=float64(e.scale), offX=0, offY=0.
// For fitted viewport renders, pass the exact viewport fit transform.
func (e *PlaybackEngine) overlayPaintingCursor(dst *image.NRGBA, timeMS int64, fitScale, offX, offY float64) {
	ev := e.evaluateCursor(timeMS)
	if !ev.visible || ev.alpha <= 0.002 {
		return
	}
	drawPaintingCursor(dst, ev, e.tl.Cursor, fitScale, offX, offY)
}

func drawPaintingCursor(dst *image.NRGBA, ev cursorEval, cfg *CursorConfig, fitScale, offX, offY float64) {
	b := dst.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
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

	// 1. Optional subtle fading pigment motion ribbon behind the moving tip.
	if len(ev.trail) >= 2 && cfg.ShouldShowTrail() {
		drawCursorTrail(dst, ev.trail, fitScale, offX, offY, uiScale, alpha, pR, pG, pB)
	}

	// 2. Contact halo & targeting glint at the exact active tip pixel (tipX, tipY).
	haloR := 8.5 * uiScale
	if ev.softWash {
		haloR = 13.5 * uiScale
	}
	haloStrength := float32((0.24 - 0.14*lift)) * alpha
	if haloStrength > 0.004 {
		drawSoftDisc(dst, tipX, tipY, haloR, pR, pG, pB, haloStrength)
	}

	switch cfg.ResolvedStyle() {
	case CursorStyleRing:
		ringR := max(7.5*uiScale, min(ev.radius*fitScale, 28.0*uiScale))
		drawRingCursor(dst, tipX, tipY, ringR, uiScale, alpha, lift, pR, pG, pB)
	case CursorStylePen:
		drawStylusCursor(dst, tipX, tipY, uiScale, alpha, lift, pR, pG, pB, true)
	default: // CursorStyleBrush
		drawStylusCursor(dst, tipX, tipY, uiScale, alpha, lift, pR, pG, pB, false)
	}
}

func drawCursorTrail(dst *image.NRGBA, trail []cursorPoint, fitScale, offX, offY, uiScale float64, alpha, pR, pG, pB float32) {
	n := len(trail)
	b := dst.Bounds()
	w, h := b.Dx(), b.Dy()
	maxWidth := 3.2 * uiScale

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
		rad := max(0.8, maxWidth*frac*0.75)
		segAlpha := float32(0.28*frac*frac) * alpha
		if segAlpha <= 0.002 {
			continue
		}
		pad := int(math.Ceil(rad)) + 2
		minX := max(0, int(math.Floor(min(x0, x1)))-pad)
		maxX := min(w, int(math.Ceil(max(x0, x1)))+pad)
		minY := max(0, int(math.Floor(min(y0, y1)))-pad)
		maxY := min(h, int(math.Ceil(max(y0, y1)))+pad)
		dx, dy := x1-x0, y1-y0
		invLen2 := 1.0 / (dx*dx + dy*dy)
		for y := minY; y < maxY; y++ {
			py := float64(y) + 0.5
			for x := minX; x < maxX; x++ {
				px := float64(x) + 0.5
				t := clampFloat(((px-x0)*dx+(py-y0)*dy)*invLen2, 0, 1)
				cx, cy := x0+t*dx, y0+t*dy
				d := math.Hypot(px-cx, py-cy)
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

func drawSoftDisc(dst *image.NRGBA, cx, cy, r float64, cr, cg, cb, maxAlpha float32) {
	b := dst.Bounds()
	w, h := b.Dx(), b.Dy()
	pad := int(math.Ceil(r)) + 1
	minX := max(0, int(math.Floor(cx))-pad)
	maxX := min(w, int(math.Ceil(cx))+pad)
	minY := max(0, int(math.Floor(cy))-pad)
	maxY := min(h, int(math.Ceil(cy))+pad)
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

func drawRingCursor(dst *image.NRGBA, tipX, tipY, radius, uiScale float64, alpha float32, lift float64, pR, pG, pB float32) {
	b := dst.Bounds()
	w, h := b.Dx(), b.Dy()
	r := radius * (1.0 + 0.14*lift)
	tickLen := 3.5 * uiScale
	pad := int(math.Ceil(r+tickLen)) + 4
	minX := max(0, int(math.Floor(tipX))-pad)
	maxX := min(w, int(math.Ceil(tipX))+pad)
	minY := max(0, int(math.Floor(tipY))-pad)
	maxY := min(h, int(math.Ceil(tipY))+pad)
	if minX >= maxX || minY >= maxY {
		return
	}

	outerW := max(1.1, 1.4*uiScale)
	innerW := max(0.9, 1.1*uiScale)
	dotR := max(1.8, 2.4*uiScale)

	for y := minY; y < maxY; y++ {
		dy := (float64(y) + 0.5) - tipY
		for x := minX; x < maxX; x++ {
			dx := (float64(x) + 0.5) - tipX
			dist := math.Hypot(dx, dy)

			// Outer dark contrast ring (visible on ivory/light paper).
			dOuter := math.Abs(dist - (r + innerW*0.7))
			if dOuter < outerW {
				cov := float32(clampFloat((outerW-dOuter)/0.9, 0, 1))
				blendNRGBAPixel(dst, x, y, 0.16, 0.15, 0.20, 0.72*alpha*cov)
			}
			// Inner crisp ivory ring (visible on dark hair/night skies).
			dInner := math.Abs(dist - r)
			if dInner < innerW {
				cov := float32(clampFloat((innerW-dInner)/0.9, 0, 1))
				blendNRGBAPixel(dst, x, y, 0.99, 0.98, 0.96, 0.92*alpha*cov)
			}
			// 4 subtle cardinal micro-ticks outside ring.
			if dist >= r+outerW*0.5 && dist <= r+outerW*0.5+tickLen {
				axisDist := min(math.Abs(dx), math.Abs(dy))
				if axisDist < 1.1*uiScale {
					cov := float32(clampFloat((1.1*uiScale-axisDist)/0.8, 0, 1))
					blendNRGBAPixel(dst, x, y, 0.20, 0.18, 0.24, 0.65*alpha*cov)
				}
			}
			// Crisp targeting center dot tinted with active pigment + bright center rim.
			if dist < dotR+1.0 {
				if dist < dotR {
					cov := float32(clampFloat((dotR-dist)/0.85, 0, 1))
					blendNRGBAPixel(dst, x, y, pR, pG, pB, 0.95*alpha*cov)
				} else {
					cov := float32(clampFloat((dotR+0.9-dist)/0.9, 0, 1))
					blendNRGBAPixel(dst, x, y, 0.98, 0.97, 0.96, 0.85*alpha*cov)
				}
			}
		}
	}
}

// drawStylusCursor renders a sleek, hi-DPI SDF anti-aliased artist brush (penMode=false)
// or precision drafting/fountain pen nib (penMode=true) angled ~38° upper-right so its
// exact tip touches (tipX, tipY).
func drawStylusCursor(dst *image.NRGBA, tipX, tipY, uiScale float64, alpha float32, lift float64, pR, pG, pB float32, penMode bool) {
	b := dst.Bounds()
	w, h := b.Dx(), b.Dy()

	// Unit vector along barrel pointing up-right (~38° clockwise from vertical).
	const angle = -52.0 * math.Pi / 180.0
	ax := math.Cos(angle) // +0.616
	ay := math.Sin(angle) // -0.788
	pxVec := -ay          // +0.788 (perpendicular down-right)
	pyVec := ax           // +0.616

	totalLen := 46.0 * uiScale
	if penMode {
		totalLen = 43.0 * uiScale
	}
	maxHalfW := 4.4 * uiScale
	liftShiftX := (3.0 + 5.0*lift) * uiScale
	liftShiftY := (5.0 + 6.5*lift) * uiScale

	// Compute tight bounding box covering brush + shadow + tip glint.
	endX := tipX + ax*totalLen
	endY := tipY + ay*totalLen
	pad := int(math.Ceil(maxHalfW + 12.0*uiScale))
	minX := max(0, int(math.Floor(min(tipX, endX)))-pad)
	maxX := min(w, int(math.Ceil(max(tipX, endX)+liftShiftX))+pad)
	minY := max(0, int(math.Floor(min(tipY, endY)))-pad)
	maxY := min(h, int(math.Ceil(max(tipY, endY)+liftShiftY))+pad)
	if minX >= maxX || minY >= maxY {
		return
	}

	profileHalfW := func(u float64) float64 {
		if u < 0 || u > totalLen {
			return -1
		}
		if penMode {
			nibEnd := 14.0 * uiScale
			if u <= nibEnd {
				t := u / nibEnd
				return (0.45 + 2.85*math.Pow(t, 0.82)) * uiScale
			}
			// Tapered drafting barrel with rounded end cap.
			t := (u - nibEnd) / (totalLen - nibEnd)
			hw := (3.30 - 0.95*t) * uiScale
			capDist := totalLen - u
			if capDist < hw {
				hw = math.Sqrt(max(0, hw*hw-(hw-capDist)*(hw-capDist)))
			}
			return hw
		}
		// Brush profile: organic teardrop calligraphy bristle -> slim ferrule -> wooden handle.
		bristleEnd := 12.0 * uiScale
		ferruleEnd := 18.0 * uiScale
		if u <= bristleEnd {
			t := u / bristleEnd
			// Swells cleanly from fine point to lush belly at t~0.7, tucking neatly into ferrule.
			belly := math.Sin(math.Pow(t, 0.78) * math.Pi * 0.82)
			return (0.45 + 3.15*belly) * uiScale
		}
		if u <= ferruleEnd {
			return 2.95 * uiScale
		}
		t := (u - ferruleEnd) / (totalLen - ferruleEnd)
		hw := (3.00 - 0.95*t) * uiScale
		capDist := totalLen - u
		if capDist < hw {
			hw = math.Sqrt(max(0, hw*hw-(hw-capDist)*(hw-capDist)))
		}
		return hw
	}

	outlineW := max(0.85, 1.05*uiScale)
	shadowBlur := (2.6 + 2.2*lift) * uiScale
	shadowAlphaMax := float32(0.24*(1.0-0.35*lift)) * alpha

	for y := minY; y < maxY; y++ {
		py := float64(y) + 0.5
		for x := minX; x < maxX; x++ {
			px := float64(x) + 0.5

			// 1. Soft offset drop shadow underneath brush.
			sdx := (px - liftShiftX) - tipX
			sdy := (py - liftShiftY) - tipY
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

			// 2. Main brush / pen body SDF.
			dx := px - tipX
			dy := py - tipY
			u := dx*ax + dy*ay
			v := dx*pxVec + dy*pyVec

			if u >= -outlineW-1 && u <= totalLen+outlineW+1 {
				cu := clampFloat(u, 0, totalLen)
				hw := profileHalfW(cu)
				if hw > 0 {
					absV := math.Abs(v)
					dist := math.Hypot(max(0, absV-hw), u-cu)
					if dist < outlineW+1.0 {
						// Subtle pale rim halo for visibility against dark hair/lines.
						rimCov := float32(clampFloat((outlineW+0.5-dist)/1.1, 0, 1))
						bodyCov := float32(clampFloat((0.5-dist)/1.0, 0, 1))
						if rimCov > bodyCov {
							ra := (rimCov - bodyCov) * 0.72 * alpha
							if ra > 0.002 {
								blendNRGBAPixel(dst, x, y, 0.99, 0.98, 0.96, ra)
							}
						}
						if bodyCov > 0.002 {
							vn := clampFloat(v/max(hw, 1e-6), -1, 1) // -1 = upper-left lit side, +1 = shaded side
							spec := float32(math.Exp(-math.Pow((vn+0.38)/0.34, 2)))
							shade := float32(clampFloat(0.5*(vn+1.0), 0, 1))

							var cr, cg, cb float32
							if penMode {
								nibEnd := 14.0 * uiScale
								ringEnd := 17.0 * uiScale
								switch {
								case u <= nibEnd:
									// Brushed steel fountain nib + fine center slit & breather hole.
									cr = 0.76 - 0.24*shade + 0.22*spec
									cg = 0.79 - 0.24*shade + 0.21*spec
									cb = 0.84 - 0.22*shade + 0.16*spec
									if u < 3.5*uiScale {
										// Pigment-dipped nib point.
										k := float32(1.0 - u/(3.5*uiScale))
										cr = cr*(1-k*0.65) + pR*k*0.65
										cg = cg*(1-k*0.65) + pG*k*0.65
										cb = cb*(1-k*0.65) + pB*k*0.65
									} else if math.Abs(v) < 0.45*uiScale && u < 9.5*uiScale {
										// Nib slit.
										cr, cg, cb = 0.22, 0.22, 0.28
									}
								case u <= ringEnd:
									// Polished silver/chrome collar ring.
									cr = 0.84 - 0.28*shade + 0.16*spec
									cg = 0.86 - 0.28*shade + 0.14*spec
									cb = 0.90 - 0.24*shade + 0.10*spec
								default:
									// Sleek matte graphite barrel with soft specular ridge.
									cr = 0.24 - 0.08*shade + 0.18*spec
									cg = 0.25 - 0.08*shade + 0.18*spec
									cb = 0.30 - 0.09*shade + 0.20*spec
								}
							} else {
								bristleEnd := 12.0 * uiScale
								ferruleEnd := 18.0 * uiScale
								switch {
								case u <= bristleEnd:
									// Fine calligraphy bristle: rich dark ink base blending into active pigment at the very tip.
									tipBlend := float32(clampFloat(1.0-u/(6.5*uiScale), 0, 1))
									baseR := float32(0.18 - 0.06*shade + 0.14*spec)
									baseG := float32(0.15 - 0.05*shade + 0.12*spec)
									baseB := float32(0.19 - 0.06*shade + 0.14*spec)
									cr = baseR*(1-tipBlend*0.72) + pR*tipBlend*0.72
									cg = baseG*(1-tipBlend*0.72) + pG*tipBlend*0.72
									cb = baseB*(1-tipBlend*0.72) + pB*tipBlend*0.72
								case u <= ferruleEnd:
									// Champagne-gold metallic ferrule with warm specular sheen.
									cr = 0.78 - 0.24*shade + 0.20*spec
									cg = 0.66 - 0.22*shade + 0.22*spec
									cb = 0.44 - 0.16*shade + 0.24*spec
								default:
									// Warm dark-ebony / rosewood studio brush handle.
									cr = 0.27 - 0.09*shade + 0.22*spec
									cg = 0.22 - 0.08*shade + 0.18*spec
									cb = 0.25 - 0.09*shade + 0.18*spec
								}
							}
							blendNRGBAPixel(dst, x, y, clampF32(cr), clampF32(cg), clampF32(cb), bodyCov*alpha)
						}
					}
				}
			}

			// 3. Crisp 2px targeting pinpoint glint right at (tipX, tipY) when touching canvas.
			tipDist := math.Hypot(dx, dy)
			glintR := max(1.3, 1.8*uiScale)
			if tipDist < glintR+0.8 {
				cov := float32(clampFloat((glintR+0.4-tipDist)/0.9, 0, 1))
				ga := float32(0.85*(1.0-0.55*lift)) * alpha * cov
				if ga > 0.002 {
					blendNRGBAPixel(dst, x, y, 1.0, 0.98, 0.94, ga)
				}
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
