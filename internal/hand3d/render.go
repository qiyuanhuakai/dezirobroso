package hand3d

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"strings"

	"dezirobroso/internal/gripkit"
)

// RenderOptions configures 3D SDF anime hand synthesis and optional prop compositing.
type RenderOptions struct {
	Preset        PosePreset   `json:"preset"`
	Side          gripkit.Side `json:"side,omitempty"`
	Width         int          `json:"width,omitempty"`
	Height        int          `json:"height,omitempty"`
	Palette       Palette      `json:"palette,omitempty"`
	PropImage     image.Image  `json:"-"`
	PropCenterX   float64      `json:"prop_center_x,omitempty"` // relative to prop image [0..1], default 0.5
	PropCenterY   float64      `json:"prop_center_y,omitempty"` // relative to prop image [0..1], default 0.5
	PropScale     float64      `json:"prop_scale,omitempty"`    // multiplier on default fit scale
	PropOffsetX   float64      `json:"prop_offset_x,omitempty"` // pixels
	PropOffsetY   float64      `json:"prop_offset_y,omitempty"` // pixels
	LineWidthPx   float64      `json:"line_width_px,omitempty"`
	CreaseWidthPx float64      `json:"crease_width_px,omitempty"`
}

// HandRenderMetrics summarizes silhouette quality and layer occupancy.
type HandRenderMetrics struct {
	Preset            PosePreset `json:"preset"`
	Width             int        `json:"width"`
	Height            int        `json:"height"`
	BackOpaquePixels  int        `json:"back_opaque_pixels"`
	FrontOpaquePixels int        `json:"front_opaque_pixels"`
	UlnarOpaquePixels int        `json:"ulnar_opaque_pixels"`
	IndexOpaquePixels int        `json:"index_opaque_pixels"`
	ThumbOpaquePixels int        `json:"thumb_opaque_pixels"`
	Solidity          float64    `json:"solidity"`
	FrontAspectRatio  float64    `json:"front_aspect_ratio"`
	PenetrationPixels int        `json:"penetration_pixels"`
}

// HandRenderResult holds Z-buffer sliced sandwich layers and composited preview.
type HandRenderResult struct {
	BackLayer     *image.NRGBA      `json:"-"`
	FrontUlnar    *image.NRGBA      `json:"-"`
	FrontIndex    *image.NRGBA      `json:"-"`
	FrontThumb    *image.NRGBA      `json:"-"`
	FrontCombined *image.NRGBA      `json:"-"`
	Composite     *image.NRGBA      `json:"-"`
	Metrics       HandRenderMetrics `json:"metrics"`
}

type viewFraming struct {
	centerX, centerY float64
	worldSpan        float64
}

func defaultFraming(preset PosePreset) viewFraming {
	switch preset {
	case PoseGamepadPlay:
		return viewFraming{centerX: 0.0, centerY: -0.02, worldSpan: 6.1}
	case PoseMicHold:
		return viewFraming{centerX: -0.04, centerY: 0.04, worldSpan: 3.35}
	case PoseSwordHold:
		return viewFraming{centerX: 0.05, centerY: 0.04, worldSpan: 3.35}
	default:
		return viewFraming{centerX: 0, centerY: 0, worldSpan: 3.6}
	}
}

func defaultPropPlacement(preset PosePreset, w, h int, propImg image.Image) (cx, cy, drawW, drawH float64) {
	pb := propImg.Bounds()
	pw, ph := float64(pb.Dx()), float64(pb.Dy())
	if pw <= 0 || ph <= 0 {
		return 0.5, 0.5, float64(w), float64(h)
	}
	vf := defaultFraming(preset)
	pxPerWorld := float64(w) / vf.worldSpan
	switch preset {
	case PoseGamepadPlay:
		// Gamepad PNG scaled slightly larger so hands sit gracefully around pink handles and peach L1/R1.
		targetW := 4.88 * pxPerWorld
		s := targetW / pw
		return 0.50, 0.50, pw * s, ph * s
	case PoseMicHold:
		// prop_mic_only.png (273x290): grip midpoint slightly further up shaft from sakura emblem.
		targetH := 4.00 * pxPerWorld
		s := targetH / ph
		return 0.585, 0.435, pw * s, ph * s
	case PoseSwordHold:
		// prop_sword_only.png (412x695): hilt grip midpoint below gold sakura crossguard.
		targetH := 7.60 * pxPerWorld
		s := targetH / ph
		return 0.715, 0.768, pw * s, ph * s
	default:
		s := math.Min(float64(w)*0.8/pw, float64(h)*0.8/ph)
		return 0.5, 0.5, pw * s, ph * s
	}
}

func normalizeRenderOpts(opts RenderOptions) RenderOptions {
	if opts.Preset == "" {
		opts.Preset = PoseMicHold
	}
	if opts.Side == "" {
		switch opts.Preset {
		case PoseGamepadPlay:
			opts.Side = gripkit.SideBoth
		case PoseSwordHold:
			opts.Side = gripkit.SideLeft
		default:
			opts.Side = gripkit.SideRight
		}
	}
	if opts.Width <= 0 {
		if opts.Preset == PoseGamepadPlay {
			opts.Width = 512
		} else {
			opts.Width = 384
		}
	}
	if opts.Height <= 0 {
		if opts.Preset == PoseGamepadPlay {
			opts.Height = 360
		} else {
			opts.Height = 384
		}
	}
	if opts.Palette.Base.A == 0 {
		opts.Palette = DefaultPalette()
	}
	if opts.LineWidthPx <= 0 {
		opts.LineWidthPx = 2.0
	}
	if opts.CreaseWidthPx <= 0 {
		opts.CreaseWidthPx = 1.25
	}
	return opts
}

type sampleHit struct {
	hit     bool
	isBack  bool // z_hand > z_prop
	part    uint8
	z       float64
	shade   color.NRGBA
	inProp  bool
	isInk   bool
	inkAmt  float64
}

func marchRay(sc *scene3D, ro Vec3, evalProp bool) (hit bool, pos Vec3, part uint8, zProp float64) {
	rd := V3(0, 0, 1) // orthographic toward +Z
	zStart := sc.minB.Z - 0.15
	zEnd := sc.maxB.Z + 0.15
	origin := V3(ro.X, ro.Y, zStart)

	// Fast XY AABB check against scene hands.
	inAny := false
	for _, h := range sc.hands {
		if ro.X >= h.minB.X-0.05 && ro.X <= h.maxB.X+0.05 && ro.Y >= h.minB.Y-0.05 && ro.Y <= h.maxB.Y+0.05 {
			inAny = true
			break
		}
	}
	if !inAny {
		return false, Vec3{}, partNone, 1e9
	}

	t := 0.0
	tMax := zEnd - zStart
	for step := 0; step < 96; step++ {
		p := origin.Add(rd.Mul(t))
		d, pt := sc.evalHands(p)
		if d < 0.0025 {
			hit = true
			pos = p
			part = pt
			break
		}
		t += math.Max(d*0.92, 0.004)
		if t > tMax {
			break
		}
	}

	if evalProp && hit {
		// March prop along same ray to get exact front-surface z_prop for Z-buffer slicing.
		zProp = 1e9
		tp := -1.8
		for step := 0; step < 64; step++ {
			pp := V3(ro.X, ro.Y, tp)
			dp := sc.evalProp(pp)
			if dp < 0.003 {
				zProp = pp.Z
				break
			}
			tp += math.Max(dp*0.92, 0.006)
			if tp > 1.8 {
				break
			}
		}
	} else {
		zProp = 1e9
	}
	return hit, pos, part, zProp
}

func shadeAnimePixel(sc *scene3D, pos Vec3, part uint8, pal Palette) color.NRGBA {
	n := sc.normalAt(pos)
	// Upper-left key light matching standard anime portrait lighting.
	lightDir := V3(-0.42, -0.58, -0.70).Norm()
	ndotl := n.Dot(lightDir)
	ao := sc.aoAt(pos, n)

	col := pal.Base
	switch {
	case ao < 0.62 || ndotl < -0.18:
		col = pal.DeepShadow
	case ndotl < 0.24 || ao < 0.80:
		col = pal.Shadow
	case ndotl > 0.80 && part != partPalm:
		col = pal.Highlight
	}

	// Subtle warm peach blush on rounded curled knuckles for appealing anime feel.
	if part != partPalm && part != partNone {
		frontFacing := clamp(-n.Z, 0, 1)
		if frontFacing > 0.55 && ao > 0.72 {
			col = lerpCol(col, pal.Blush, 0.22*(frontFacing-0.55)/0.45)
		}
	}
	return col
}

func compositeOver(dst *image.NRGBA, src *image.NRGBA) {
	draw.Draw(dst, dst.Bounds(), src, src.Bounds().Min, draw.Over)
}

func drawScaledProp(dst *image.NRGBA, prop image.Image, preset PosePreset, anchorX, anchorY, scaleMul, offX, offY float64) {
	if prop == nil {
		return
	}
	b := dst.Bounds()
	w, h := b.Dx(), b.Dy()
	dcx, dcy, drawW, drawH := defaultPropPlacement(preset, w, h, prop)
	if anchorX > 0 {
		dcx = anchorX
	}
	if anchorY > 0 {
		dcy = anchorY
	}
	if scaleMul > 0 {
		drawW *= scaleMul
		drawH *= scaleMul
	}

	targetCX := float64(w)*0.5 + offX
	targetCY := float64(h)*0.5 + offY
	x0 := int(math.Floor(targetCX - dcx*drawW))
	y0 := int(math.Floor(targetCY - dcy*drawH))
	x1 := int(math.Ceil(float64(x0) + drawW))
	y1 := int(math.Ceil(float64(y0) + drawH))

	pb := prop.Bounds()
	pw, ph := float64(pb.Dx()), float64(pb.Dy())

	for y := y0; y <= y1; y++ {
		if y < 0 || y >= h {
			continue
		}
		sy := (float64(y-y0) + 0.5) / drawH * ph
		if sy < 0 || sy >= ph {
			continue
		}
		for x := x0; x <= x1; x++ {
			if x < 0 || x >= w {
				continue
			}
			sx := (float64(x-x0) + 0.5) / drawW * pw
			if sx < 0 || sx >= pw {
				continue
			}
			// Bilinear sample from prop PNG.
			ix := int(math.Floor(sx))
			iy := int(math.Floor(sy))
			fx := sx - float64(ix)
			fy := sy - float64(iy)
			sample := func(cx, cy int) color.NRGBA {
				if cx < 0 {
					cx = 0
				}
				if cy < 0 {
					cy = 0
				}
				if cx >= pb.Dx() {
					cx = pb.Dx() - 1
				}
				if cy >= pb.Dy() {
					cy = pb.Dy() - 1
				}
				return color.NRGBAModel.Convert(prop.At(pb.Min.X+cx, pb.Min.Y+cy)).(color.NRGBA)
			}
			c00 := sample(ix, iy)
			c10 := sample(ix+1, iy)
			c01 := sample(ix, iy+1)
			c11 := sample(ix+1, iy+1)
			a0 := float64(c00.A)*(1-fx) + float64(c10.A)*fx
			a1 := float64(c01.A)*(1-fx) + float64(c11.A)*fx
			a := a0*(1-fy) + a1*fy
			if a < 1.0 {
				continue
			}
			// Premultiplied bilinear rgb.
			ch := func(v00, v10, v01, v11 uint8) uint8 {
				p0 := float64(v00)*float64(c00.A)*(1-fx) + float64(v10)*float64(c10.A)*fx
				p1 := float64(v01)*float64(c01.A)*(1-fx) + float64(v11)*float64(c11.A)*fx
				pv := p0*(1-fy) + p1*fy
				return uint8(clamp(math.Round(pv/a), 0, 255))
			}
			src := color.NRGBA{
				R: ch(c00.R, c10.R, c01.R, c11.R),
				G: ch(c00.G, c10.G, c01.G, c11.G),
				B: ch(c00.B, c10.B, c01.B, c11.B),
				A: uint8(clamp(math.Round(a), 0, 255)),
			}
			// Source-over onto dst
			d := dst.NRGBAAt(x, y)
			sa := float64(src.A) / 255.0
			da := float64(d.A) / 255.0
			oa := sa + da*(1-sa)
			if oa < 1e-6 {
				continue
			}
			blend := func(sv, dv uint8) uint8 {
				return uint8(clamp(math.Round((float64(sv)*sa+float64(dv)*da*(1-sa))/oa), 0, 255))
			}
			dst.SetNRGBA(x, y, color.NRGBA{
				R: blend(src.R, d.R),
				G: blend(src.G, d.G),
				B: blend(src.B, d.B),
				A: uint8(clamp(math.Round(oa*255), 0, 255)),
			})
		}
	}
}

func renderProxyProp(sc *scene3D, w, h int, vf viewFraming) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	pxPerWorld := float64(w) / vf.worldSpan
	for y := 0; y < h; y++ {
		wy := vf.centerY + (float64(y)+0.5-float64(h)*0.5)/pxPerWorld
		for x := 0; x < w; x++ {
			wx := vf.centerX + (float64(x)+0.5-float64(w)*0.5)/pxPerWorld
			tp := -1.8
			for step := 0; step < 48; step++ {
				dp := sc.evalProp(V3(wx, wy, tp))
				if dp < 0.004 {
					img.SetNRGBA(x, y, color.NRGBA{235, 224, 232, 255})
					break
				}
				tp += math.Max(dp*0.92, 0.008)
				if tp > 1.8 {
					break
				}
			}
		}
	}
	return img
}

// Render synthesizes a 3D SDF anime hand pose and slices it into Z-buffered sandwich layers.
func Render(opts RenderOptions) (*HandRenderResult, error) {
	opts = normalizeRenderOpts(opts)
	sc := buildScene(opts.Preset, opts.Side)
	if len(sc.hands) == 0 {
		return nil, fmt.Errorf("hand3d: unsupported preset %q", opts.Preset)
	}

	w, h := opts.Width, opts.Height
	vf := defaultFraming(opts.Preset)
	pxPerWorld := float64(w) / vf.worldSpan

	// Supersample at 2x for crisp anti-aliased silhouettes and thin ink creases.
	const ss = 2
	sw, sh := w*ss, h*ss
	sPx := pxPerWorld * ss
	hits := make([]sampleHit, sw*sh)
	backHits := make([]sampleHit, sw*sh)

	for sy := 0; sy < sh; sy++ {
		wy := vf.centerY + (float64(sy)+0.5-float64(sh)*0.5)/sPx
		row := sy * sw
		for sx := 0; sx < sw; sx++ {
			wx := vf.centerX + (float64(sx)+0.5-float64(sw)*0.5)/sPx
			ro := V3(wx, wy, -1.8)
			ok, pos, part, zProp := marchRay(sc, ro, true)
			if !ok {
				continue
			}
			// Z-buffer slice: smaller Z is closer to camera (in front of prop).
			isBack := pos.Z > zProp+0.02
			hits[row+sx] = sampleHit{
				hit:    true,
				isBack: isBack,
				part:   part,
				z:      pos.Z,
				shade:  shadeAnimePixel(sc, pos, part, opts.Palette),
			}

			// Dedicated solid back-layer ray (never gets hollowed out by front fingers!).
			inAny := false
			for _, h := range sc.hands {
				if wx >= h.minB.X-0.05 && wx <= h.maxB.X+0.05 && wy >= h.minB.Y-0.05 && wy <= h.maxB.Y+0.05 {
					inAny = true
					break
				}
			}
			if inAny {
				zStart := sc.minB.Z - 0.15
				tMax := (sc.maxB.Z + 0.15) - zStart
				t := 0.0
				for step := 0; step < 80; step++ {
					p := V3(wx, wy, zStart+t)
					d, pt := sc.evalHandsBack(p)
					if d < 0.0025 {
						backHits[row+sx] = sampleHit{
							hit:    true,
							isBack: true,
							part:   pt,
							z:      p.Z,
							shade:  shadeAnimePixel(sc, p, pt, opts.Palette),
						}
						break
					}
					t += math.Max(d*0.92, 0.004)
					if t > tMax {
						break
					}
				}
			}
		}
	}

	// Helper to ink outer silhouette + internal creases on any hit buffer.
	inkPass := func(buf []sampleHit) {
		outerR := int(math.Max(1, math.Round(opts.LineWidthPx*0.75)))
		creaseR := int(math.Max(1, math.Round(opts.CreaseWidthPx*0.65)))
		for sy := 0; sy < sh; sy++ {
			row := sy * sw
			for sx := 0; sx < sw; sx++ {
				cur := &buf[row+sx]
				if !cur.hit {
					continue
				}
				isOuter := false
				isCrease := false
				for dy := -outerR; dy <= outerR && !isOuter; dy++ {
					ny := sy + dy
					for dx := -outerR; dx <= outerR; dx++ {
						if dx*dx+dy*dy > outerR*outerR+1 {
							continue
						}
						nx := sx + dx
						if nx < 0 || nx >= sw || ny < 0 || ny >= sh || !buf[ny*sw+nx].hit {
							isOuter = true
							break
						}
					}
				}
				if !isOuter {
					for dy := -creaseR; dy <= creaseR && !isCrease; dy++ {
						ny := sy + dy
						if ny < 0 || ny >= sh {
							continue
						}
						for dx := -creaseR; dx <= creaseR; dx++ {
							if dx == 0 && dy == 0 {
								continue
							}
							if dx*dx+dy*dy > creaseR*creaseR+1 {
								continue
							}
							nx := sx + dx
							if nx < 0 || nx >= sw {
								continue
							}
							nb := buf[ny*sw+nx]
							if !nb.hit {
								continue
							}
							if nb.part != cur.part && cur.z <= nb.z+0.03 {
								isCrease = true
								break
							}
						}
					}
				}
				if isOuter {
					cur.isInk = true
					cur.inkAmt = 1.0
				} else if isCrease {
					cur.isInk = true
					cur.inkAmt = 0.85
				}
			}
		}
	}
	inkPass(hits)
	inkPass(backHits)

	backSS := image.NewNRGBA(image.Rect(0, 0, sw, sh))
	ulnarSS := image.NewNRGBA(image.Rect(0, 0, sw, sh))
	indexSS := image.NewNRGBA(image.Rect(0, 0, sw, sh))
	thumbSS := image.NewNRGBA(image.Rect(0, 0, sw, sh))

	for sy := 0; sy < sh; sy++ {
		row := sy * sw
		for sx := 0; sx < sw; sx++ {
			if bc := backHits[row+sx]; bc.hit {
				c := bc.shade
				if bc.isInk {
					c = lerpCol(c, opts.Palette.Line, bc.inkAmt)
				}
				backSS.SetNRGBA(sx, sy, c)
			}
			cur := hits[row+sx]
			if !cur.hit || cur.isBack {
				continue
			}
			c := cur.shade
			if cur.isInk {
				c = lerpCol(c, opts.Palette.Line, cur.inkAmt)
			}
			switch cur.part {
			case partMiddle, partRing, partPinky:
				ulnarSS.SetNRGBA(sx, sy, c)
			case partIndex:
				indexSS.SetNRGBA(sx, sy, c)
			case partThumb:
				thumbSS.SetNRGBA(sx, sy, c)
			}
		}
	}

	downsample := func(src *image.NRGBA) *image.NRGBA {
		dst := image.NewNRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				var sr, sg, sb, sa float64
				for dy := 0; dy < ss; dy++ {
					for dx := 0; dx < ss; dx++ {
						c := src.NRGBAAt(x*ss+dx, y*ss+dy)
						a := float64(c.A)
						sr += float64(c.R) * a
						sg += float64(c.G) * a
						sb += float64(c.B) * a
						sa += a
					}
				}
				if sa < 1e-3 {
					continue
				}
				dst.SetNRGBA(x, y, color.NRGBA{
					R: uint8(clamp(math.Round(sr/sa), 0, 255)),
					G: uint8(clamp(math.Round(sg/sa), 0, 255)),
					B: uint8(clamp(math.Round(sb/sa), 0, 255)),
					A: uint8(clamp(math.Round(sa/float64(ss*ss)), 0, 255)),
				})
			}
		}
		return dst
	}

	back := downsample(backSS)
	ulnar := downsample(ulnarSS)
	index := downsample(indexSS)
	thumb := downsample(thumbSS)

	front := image.NewNRGBA(image.Rect(0, 0, w, h))
	compositeOver(front, ulnar)
	compositeOver(front, index)
	compositeOver(front, thumb)

	comp := image.NewNRGBA(image.Rect(0, 0, w, h))
	compositeOver(comp, back)
	if opts.PropImage != nil {
		drawScaledProp(comp, opts.PropImage, opts.Preset, opts.PropCenterX, opts.PropCenterY, opts.PropScale, opts.PropOffsetX, opts.PropOffsetY)
	} else {
		compositeOver(comp, renderProxyProp(sc, w, h, vf))
	}
	compositeOver(comp, front)

	metrics := computeHandMetrics(opts.Preset, w, h, back, ulnar, index, thumb, front)
	return &HandRenderResult{
		BackLayer:     back,
		FrontUlnar:    ulnar,
		FrontIndex:    index,
		FrontThumb:    thumb,
		FrontCombined: front,
		Composite:     comp,
		Metrics:       metrics,
	}, nil
}

func countOpaque(img *image.NRGBA) int {
	n := 0
	for i := 3; i < len(img.Pix); i += 4 {
		if img.Pix[i] > 16 {
			n++
		}
	}
	return n
}

func computeHandMetrics(preset PosePreset, w, h int, back, ulnar, index, thumb, front *image.NRGBA) HandRenderMetrics {
	m := HandRenderMetrics{
		Preset:            preset,
		Width:             w,
		Height:            h,
		BackOpaquePixels:  countOpaque(back),
		FrontOpaquePixels: countOpaque(front),
		UlnarOpaquePixels: countOpaque(ulnar),
		IndexOpaquePixels: countOpaque(index),
		ThumbOpaquePixels: countOpaque(thumb),
	}
	// Compute convex-hull solidity of the combined hand silhouette (back + front).
	minX, minY, maxX, maxY := w, h, -1, -1
	fMinX, fMinY, fMaxX, fMaxY := w, h, -1, -1
	area := 0
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			bA := back.NRGBAAt(x, y).A
			fA := front.NRGBAAt(x, y).A
			if bA > 16 || fA > 16 {
				area++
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
			if fA > 16 {
				if x < fMinX {
					fMinX = x
				}
				if x > fMaxX {
					fMaxX = x
				}
				if y < fMinY {
					fMinY = y
				}
				if y > fMaxY {
					fMaxY = y
				}
			}
		}
	}
	if maxX >= minX && maxY >= minY {
		bboxArea := (maxX - minX + 1) * (maxY - minY + 1)
		if bboxArea > 0 {
			m.Solidity = math.Round(float64(area)/float64(bboxArea)*1000) / 1000
		}
	}
	if fMaxX >= fMinX && fMaxY >= fMinY {
		fw := float64(fMaxX - fMinX + 1)
		fh := float64(fMaxY - fMinY + 1)
		m.FrontAspectRatio = math.Round((fw/math.Max(1, fh))*100) / 100
	}
	return m
}

// ComposeComparisonBoard builds a crisp 4-panel horizontal comparison sheet:
// BEFORE (old vector) | AFTER (3D anime) | LAYER: back | LAYER: front.
func ComposeComparisonBoard(title string, beforeImg, afterImg, backImg, frontImg image.Image) *image.NRGBA {
	const panelW, panelH = 384, 384
	const headerH = 44
	const pad = 12
	totalW := pad*5 + panelW*4
	totalH := headerH + panelH + pad*2

	dst := image.NewNRGBA(image.Rect(0, 0, totalW, totalH))
	bg := color.NRGBA{28, 28, 34, 255}
	card := color.NRGBA{248, 244, 242, 255}
	cardCheck := color.NRGBA{232, 226, 224, 255}
	draw.Draw(dst, dst.Bounds(), &image.Uniform{bg}, image.Point{}, draw.Src)

	drawLabelText(dst, pad, 14, strings.ToUpper(title), color.NRGBA{245, 242, 240, 255}, 2)

	panels := []struct {
		label string
		img   image.Image
		check bool
	}{
		{"BEFORE OLD", beforeImg, false},
		{"AFTER 3D", afterImg, false},
		{"HAND BACK", backImg, true},
		{"HAND FRONT", frontImg, true},
	}

	for i, pn := range panels {
		ox := pad + i*(panelW+pad)
		oy := headerH
		for y := 0; y < panelH; y++ {
			for x := 0; x < panelW; x++ {
				c := card
				if pn.check && ((x/16)+(y/16))%2 == 1 {
					c = cardCheck
				}
				dst.SetNRGBA(ox+x, oy+y, c)
			}
		}
		if pn.img != nil {
			b := pn.img.Bounds()
			iw, ih := float64(b.Dx()), float64(b.Dy())
			if iw > 0 && ih > 0 {
				s := math.Min(float64(panelW-16)/iw, float64(panelH-36)/ih)
				dw, dh := iw*s, ih*s
				dx0 := ox + int(math.Round((float64(panelW)-dw)*0.5))
				dy0 := oy + 24 + int(math.Round((float64(panelH-28)-dh)*0.5))
				for y := 0; y < int(dh); y++ {
					sy := b.Min.Y + int(float64(y)/dh*ih)
					for x := 0; x < int(dw); x++ {
						sx := b.Min.X + int(float64(x)/dw*iw)
						src := color.NRGBAModel.Convert(pn.img.At(sx, sy)).(color.NRGBA)
						if src.A == 0 {
							continue
						}
						d := dst.NRGBAAt(dx0+x, dy0+y)
						sa := float64(src.A) / 255.0
						dst.SetNRGBA(dx0+x, dy0+y, color.NRGBA{
							R: uint8(float64(src.R)*sa + float64(d.R)*(1-sa)),
							G: uint8(float64(src.G)*sa + float64(d.G)*(1-sa)),
							B: uint8(float64(src.B)*sa + float64(d.B)*(1-sa)),
							A: 255,
						})
					}
				}
			}
		}
		drawLabelText(dst, ox+10, oy+8, pn.label, color.NRGBA{90, 72, 70, 255}, 2)
	}
	return dst
}

var tinyFont = map[rune][5]uint8{
	'A': {0b010, 0b101, 0b111, 0b101, 0b101}, 'B': {0b110, 0b101, 0b110, 0b101, 0b110},
	'C': {0b011, 0b100, 0b100, 0b100, 0b011}, 'D': {0b110, 0b101, 0b101, 0b101, 0b110},
	'E': {0b111, 0b100, 0b110, 0b100, 0b111}, 'F': {0b111, 0b100, 0b110, 0b100, 0b100},
	'G': {0b011, 0b100, 0b101, 0b101, 0b011}, 'H': {0b101, 0b101, 0b111, 0b101, 0b101},
	'I': {0b111, 0b010, 0b010, 0b010, 0b111}, 'J': {0b001, 0b001, 0b001, 0b101, 0b010},
	'K': {0b101, 0b101, 0b110, 0b101, 0b101}, 'L': {0b100, 0b100, 0b100, 0b100, 0b111},
	'M': {0b101, 0b111, 0b111, 0b101, 0b101}, 'N': {0b110, 0b101, 0b101, 0b101, 0b101},
	'O': {0b010, 0b101, 0b101, 0b101, 0b010}, 'P': {0b110, 0b101, 0b110, 0b100, 0b100},
	'Q': {0b010, 0b101, 0b101, 0b111, 0b001}, 'R': {0b110, 0b101, 0b110, 0b101, 0b101},
	'S': {0b011, 0b100, 0b010, 0b001, 0b110}, 'T': {0b111, 0b010, 0b010, 0b010, 0b010},
	'U': {0b101, 0b101, 0b101, 0b101, 0b111}, 'V': {0b101, 0b101, 0b101, 0b101, 0b010},
	'W': {0b101, 0b101, 0b111, 0b111, 0b101}, 'X': {0b101, 0b101, 0b010, 0b101, 0b101},
	'Y': {0b101, 0b101, 0b010, 0b010, 0b010}, 'Z': {0b111, 0b001, 0b010, 0b100, 0b111},
	'0': {0b111, 0b101, 0b101, 0b101, 0b111}, '1': {0b010, 0b110, 0b010, 0b010, 0b111},
	'2': {0b111, 0b001, 0b111, 0b100, 0b111}, '3': {0b111, 0b001, 0b111, 0b001, 0b111},
	'4': {0b101, 0b101, 0b111, 0b001, 0b001}, '5': {0b111, 0b100, 0b111, 0b001, 0b111},
	'6': {0b111, 0b100, 0b111, 0b101, 0b111}, '7': {0b111, 0b001, 0b001, 0b010, 0b010},
	'8': {0b111, 0b101, 0b111, 0b101, 0b111}, '9': {0b111, 0b101, 0b111, 0b001, 0b111},
	'-': {0b000, 0b000, 0b111, 0b000, 0b000}, ':': {0b000, 0b010, 0b000, 0b010, 0b000},
	'_': {0b000, 0b000, 0b000, 0b000, 0b111}, '.': {0b000, 0b000, 0b000, 0b000, 0b010},
	'/': {0b001, 0b001, 0b010, 0b100, 0b100},
}

func drawLabelText(img *image.NRGBA, x, y int, text string, col color.NRGBA, scale int) {
	cx := x
	for _, ch := range strings.ToUpper(text) {
		if ch == ' ' {
			cx += 4 * scale
			continue
		}
		g, ok := tinyFont[ch]
		if !ok {
			cx += 4 * scale
			continue
		}
		for row := 0; row < 5; row++ {
			bits := g[row]
			for c := 0; c < 3; c++ {
				if (bits>>(2-c))&1 == 1 {
					for sy := 0; sy < scale; sy++ {
						for sx := 0; sx < scale; sx++ {
							img.SetNRGBA(cx+c*scale+sx, y+row*scale+sy, col)
						}
					}
				}
			}
		}
		cx += 4 * scale
	}
}
