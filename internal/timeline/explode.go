package timeline

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"math"
	"runtime"
	"strings"
	"sync"

	"dezirobroso/internal/pilot"
)

// explodedLayer caches a pre-rasterized layer bitmap in premultiplied RGBA
// tightly cropped to its non-transparent pixel Bounds for low memory usage
// on 300-500+ layer projects.
type explodedLayer struct {
	ID          string
	Name        string
	Width       int // Full canvas width
	Height      int // Full canvas height
	Pix         []uint8 // Premultiplied RGBA cropped to Bounds, stride = Bounds.Dx()*4
	Bounds      image.Rectangle
	NZPixels    int
	IsAlternate bool
}

type explodeEval struct {
	inExplode bool
	expand    float64 // [0, 1]: 0 = intact painting, 1 = full exploded fan
	wavePos   float64 // Traveling elevation wave position in layer-index space [0..1]
	waveAmp   float64 // Wave visibility multiplier [0, 1]
	breathe   float64 // Gentle parallax breathing offset
	panBlend  float64 // [0, 1]: sweep camera blend from center to ribbon track
	panPos    float64 // [0, 1]: sweep camera position along ribbon (0 = rear, 1 = front)
}

type cardTransform struct {
	cx, cy      float64
	wCard       float64
	hCard       float64
	shearY      float64
	persp       float64
	waveGlow    float64
	frameAlpha  float64
	opacityMul  float32
	isAlternate bool
	shadowDX    float64
	shadowDY    float64
	minX, maxX  int
	minY, maxY  int
}

// evaluateExplode computes the smooth 2.5D explode choreography parameters at timeMS.
func (e *PlaybackEngine) evaluateExplode(timeMS int64) explodeEval {
	cfg := e.tl.Explode
	if !cfg.Enabled() {
		return explodeEval{}
	}
	startMS := e.tl.PaintEndMS()
	if timeMS < startMS {
		return explodeEval{}
	}
	dur := cfg.DurationMS
	elapsed := timeMS - startMS
	if elapsed <= 0 {
		return explodeEval{inExplode: true, expand: 0}
	}
	if elapsed > dur {
		elapsed = dur
	}

	reassemble := cfg.ShouldReassemble()
	finalHold := cfg.ResolvedHoldFinalMS()
	activeDur := dur - finalHold
	if activeDur <= 0 {
		return explodeEval{inExplode: true, expand: 0}
	}
	if reassemble && elapsed >= activeDur {
		return explodeEval{inExplode: true, expand: 0}
	}

	u := clampFloat(float64(elapsed)/float64(activeDur), 0, 1)
	expandEnd, holdEnd := cfg.phaseRatios()

	if cfg.ResolvedStyle() == ExplodeStyleSweep {
		if reassemble {
			switch {
			case u < expandEnd:
				exp := easeInOutCubic(u / expandEnd)
				return explodeEval{
					inExplode: true,
					expand:    exp,
					wavePos:   0,
					waveAmp:   exp * exp,
					panBlend:  exp,
					panPos:    0,
				}
			case u < holdEnd:
				wt := (u - expandEnd) / (holdEnd - expandEnd)
				pos := easeInOutSine(wt)
				return explodeEval{
					inExplode: true,
					expand:    1.0,
					wavePos:   pos,
					waveAmp:   1.0,
					breathe:   math.Sin(wt*2*math.Pi) * 0.012,
					panBlend:  1.0,
					panPos:    pos,
				}
			default:
				rt := (u - holdEnd) / (1.0 - holdEnd)
				rem := 1.0 - easeInOutCubic(rt)
				return explodeEval{
					inExplode: true,
					expand:    rem,
					wavePos:   1.0,
					waveAmp:   rem * rem,
					panBlend:  rem,
					panPos:    1.0,
				}
			}
		}
		// Non-reassembling sweep: expand into rear layers, glide across every layer, and hold cleanly.
		if u < expandEnd {
			exp := easeInOutCubic(u / expandEnd)
			return explodeEval{
				inExplode: true,
				expand:    exp,
				wavePos:   0,
				waveAmp:   exp * exp,
				panBlend:  exp,
				panPos:    0,
			}
		}
		wt := clampFloat((u-expandEnd)/(holdEnd-expandEnd), 0, 1)
		pos := easeInOutSine(wt)
		return explodeEval{
			inExplode: true,
			expand:    1.0,
			wavePos:   pos,
			waveAmp:   1.0,
			breathe:   math.Sin(wt*2*math.Pi) * 0.012,
			panBlend:  1.0,
			panPos:    pos,
		}
	}

	if reassemble {
		switch {
		case u < expandEnd:
			exp := easeInOutCubic(u / expandEnd)
			return explodeEval{inExplode: true, expand: exp, wavePos: -0.35, waveAmp: 0}
		case u < holdEnd:
			wt := (u - expandEnd) / (holdEnd - expandEnd)
			return explodeEval{
				inExplode: true,
				expand:    1.0,
				wavePos:   -0.18 + 1.36*wt,
				waveAmp:   1.0,
				breathe:   math.Sin(wt*2*math.Pi) * 0.025,
			}
		default:
			rt := (u - holdEnd) / (1.0 - holdEnd)
			exp := 1.0 - easeInOutCubic(rt)
			return explodeEval{inExplode: true, expand: exp, wavePos: 1.5, waveAmp: 0}
		}
	}

	// Non-reassembling mode: expand cleanly and hold expanded with showcase wave.
	if u < expandEnd {
		return explodeEval{inExplode: true, expand: easeInOutCubic(u / expandEnd), wavePos: -0.35, waveAmp: 0}
	}
	wt := clampFloat((u-expandEnd)/(holdEnd-expandEnd), 0, 1)
	return explodeEval{
		inExplode: true,
		expand:    1.0,
		wavePos:   -0.18 + 1.36*wt,
		waveAmp:   1.0,
		breathe:   math.Sin(wt*2*math.Pi) * 0.025,
	}
}

func easeInOutCubic(t float64) float64 {
	t = clampFloat(t, 0, 1)
	if t < 0.5 {
		return 4 * t * t * t
	}
	f := -2*t + 2
	return 1 - (f*f*f)/2
}

func easeInOutSine(t float64) float64 {
	t = clampFloat(t, 0, 1)
	return 0.5 - 0.5*math.Cos(math.Pi*t)
}

// ensureExplodeCache lazily pre-rasterizes all visible non-empty layers and the intact final composite.
func (e *PlaybackEngine) ensureExplodeCache(ctx context.Context) error {
	if e.explodeReady {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	// Cache intact finished painting at PaintEndMS (pixel-identical to RenderAtScale).
	finalImg, _, err := e.renderPaintingAt(ctx, e.tl.PaintEndMS())
	if err != nil {
		return err
	}

	var allowedLayers []pilot.Layer
	for _, layer := range e.finalRev.Layers {
		if layerAllowedWithVariants(layer, e.layerFilter, e.tl.IncludeVariants) && !e.finalRev.IsGroupHidden(layer.Group) {
			allowedLayers = append(allowedLayers, layer)
		}
	}
	type explodePrepared struct {
		layer explodedLayer
		valid bool
		err   error
	}
	prepared := make([]explodePrepared, len(allowedLayers))
	if len(allowedLayers) > 0 {
		workers := min(runtime.GOMAXPROCS(0), len(allowedLayers), 8)
		pctx, cancel := context.WithCancel(ctx)
		defer cancel()
		jobs := make(chan int, len(allowedLayers))
		for i := range allowedLayers {
			jobs <- i
		}
		close(jobs)
		var wg sync.WaitGroup
		wg.Add(workers)
		for range workers {
			go func() {
				defer wg.Done()
				for i := range jobs {
					if pctx.Err() != nil {
						prepared[i].err = pctx.Err()
						continue
					}
					layer := allowedLayers[i]
					img, rerr := pilot.RenderAtScale(pctx, e.finalRev, "full", layer.ID, e.scale)
					if rerr != nil {
						prepared[i].err = fmt.Errorf("explode layer %q: %w", layer.ID, rerr)
						cancel()
						continue
					}
					pix, bounds, nz := nrgbaToCroppedPremul(img)
					if bounds.Empty() {
						continue
					}
					prepared[i] = explodePrepared{
						valid: true,
						layer: explodedLayer{
							ID:          layer.ID,
							Name:        layer.Name,
							Width:       img.Bounds().Dx(),
							Height:      img.Bounds().Dy(),
							Pix:         pix,
							Bounds:      bounds,
							NZPixels:    nz,
							IsAlternate: layer.Alternate,
						},
					}
				}
			}()
		}
		wg.Wait()
	}
	layers := make([]explodedLayer, 0, len(allowedLayers))
	for _, p := range prepared {
		if p.err != nil {
			return p.err
		}
		if p.valid {
			layers = append(layers, p.layer)
		}
	}

	if e.tl.Explode != nil && e.tl.Explode.MaxLayers > 0 && len(layers) > e.tl.Explode.MaxLayers {
		layers = coalesceExplodedLayers(layers, e.tl.Explode.MaxLayers)
	}

	e.explodeFinal = finalImg
	e.explodeLayers = layers
	e.explodeReady = true
	return nil
}

// coalesceExplodedLayers merges contiguous bottom-to-top layers into <= maxLayers
// balanced composite sheets using exact premultiplied Porter-Duff source-over.
// Adjacent pairs that share a semantic stem (e.g. brow-left/brow-right, fringe-*)
// or have small pixel mass are merged first so major body/subject parts stay distinct.
func coalesceExplodedLayers(layers []explodedLayer, maxLayers int) []explodedLayer {
	if maxLayers <= 0 || len(layers) <= maxLayers {
		return layers
	}
	type cluster struct {
		start int
		end   int // exclusive index into layers
		nz    int
	}
	n := len(layers)
	totalNZ := 0
	clusters := make([]cluster, n)
	for i, l := range layers {
		clusters[i] = cluster{start: i, end: i + 1, nz: max(l.NZPixels, 1)}
		totalNZ += max(l.NZPixels, 1)
	}
	avgTargetNZ := max(float64(totalNZ)/float64(maxLayers), 1.0)
	avgTargetCount := max(float64(n)/float64(maxLayers), 1.0)

	for len(clusters) > maxLayers {
		bestIdx := 0
		bestCost := math.MaxFloat64
		for i := 0; i < len(clusters)-1; i++ {
			a := clusters[i]
			b := clusters[i+1]
			mass := float64(a.nz+b.nz) / avgTargetNZ
			countFactor := float64((a.end-a.start)+(b.end-b.start)) / avgTargetCount
			affinity := layerSemanticAffinity(layers[a.end-1].ID, layers[b.start].ID)
			if layers[a.end-1].IsAlternate != layers[b.start].IsAlternate {
				affinity *= 12.0
			}
			cost := (mass + 0.35*countFactor) * affinity
			if cost < bestCost {
				bestCost = cost
				bestIdx = i
			}
		}
		clusters[bestIdx].end = clusters[bestIdx+1].end
		clusters[bestIdx].nz += clusters[bestIdx+1].nz
		clusters = append(clusters[:bestIdx+1], clusters[bestIdx+2:]...)
	}

	out := make([]explodedLayer, len(clusters))
	for i, c := range clusters {
		if c.end-c.start == 1 {
			out[i] = layers[c.start]
			continue
		}
		first := layers[c.start]
		last := layers[c.end-1]
		w, h := first.Width, first.Height
		bounds := first.Bounds
		for k := c.start + 1; k < c.end; k++ {
			bounds = bounds.Union(layers[k].Bounds)
		}
		bw, bh := bounds.Dx(), bounds.Dy()
		pix := make([]uint8, bw*bh*4)
		for k := c.start; k < c.end; k++ {
			src := layers[k]
			compositeCroppedPremulOver(pix, bounds, src.Pix, src.Bounds)
		}
		nz := countNonZeroAlpha(pix, bw, image.Rect(0, 0, bw, bh))
		out[i] = explodedLayer{
			ID:          first.ID + ".." + last.ID,
			Name:        first.Name + " + " + last.Name,
			Width:       w,
			Height:      h,
			Pix:         pix,
			Bounds:      bounds,
			NZPixels:    nz,
			IsAlternate: first.IsAlternate,
		}
	}
	return out
}

func layerSemanticAffinity(idA, idB string) float64 {
	toksA := layerSemanticTokens(idA)
	toksB := layerSemanticTokens(idB)
	if len(toksA) == 0 || len(toksB) == 0 {
		return 1.0
	}
	if strings.Join(toksA, "-") == strings.Join(toksB, "-") {
		return 0.30
	}
	if toksA[0] == toksB[0] || toksA[len(toksA)-1] == toksB[len(toksB)-1] {
		return 0.60
	}
	return 1.0
}

func layerSemanticTokens(id string) []string {
	raw := strings.FieldsFunc(strings.ToLower(id), func(r rune) bool {
		return r == '-' || r == '_' || r == ' ' || r == '/' || r == '.'
	})
	out := make([]string, 0, len(raw))
	for _, tok := range raw {
		switch tok {
		case "", "left", "right", "center", "centre", "mid", "middle", "l", "r",
			"sub", "main", "interior", "exterior", "inner", "outer",
			"a", "b", "c", "0", "1", "2", "3", "4", "5", "6", "7", "8", "9":
			continue
		}
		out = append(out, tok)
	}
	return out
}

func compositeCroppedPremulOver(dst []uint8, dstBounds image.Rectangle, src []uint8, srcBounds image.Rectangle) {
	dw := dstBounds.Dx()
	sw := srcBounds.Dx()
	for y := srcBounds.Min.Y; y < srcBounds.Max.Y; y++ {
		dRowOff := (y - dstBounds.Min.Y) * dw * 4
		sRowOff := (y - srcBounds.Min.Y) * sw * 4
		for x := srcBounds.Min.X; x < srcBounds.Max.X; x++ {
			so := sRowOff + (x-srcBounds.Min.X)*4
			sa := uint32(src[so+3])
			if sa == 0 {
				continue
			}
			do := dRowOff + (x-dstBounds.Min.X)*4
			if sa == 255 || dst[do+3] == 0 {
				dst[do] = src[so]
				dst[do+1] = src[so+1]
				dst[do+2] = src[so+2]
				dst[do+3] = uint8(sa)
				continue
			}
			inv := 255 - sa
			r := uint32(src[so]) + (uint32(dst[do])*inv+127)/255
			g := uint32(src[so+1]) + (uint32(dst[do+1])*inv+127)/255
			b := uint32(src[so+2]) + (uint32(dst[do+2])*inv+127)/255
			a := sa + (uint32(dst[do+3])*inv+127)/255
			if r > 255 {
				r = 255
			}
			if g > 255 {
				g = 255
			}
			if b > 255 {
				b = 255
			}
			if a > 255 {
				a = 255
			}
			dst[do] = uint8(r)
			dst[do+1] = uint8(g)
			dst[do+2] = uint8(b)
			dst[do+3] = uint8(a)
		}
	}
}

func countNonZeroAlpha(pix []uint8, w int, bounds image.Rectangle) int {
	nz := 0
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		rowOff := y * w * 4
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			if pix[rowOff+x*4+3] != 0 {
				nz++
			}
		}
	}
	return nz
}

func nrgbaToCroppedPremul(src *image.NRGBA) ([]uint8, image.Rectangle, int) {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	minX, minY := w, h
	maxX, maxY := 0, 0
	nz := 0
	for y := range h {
		sRow := src.Pix[y*src.Stride : y*src.Stride+w*4]
		for x := range w {
			if sRow[x*4+3] == 0 {
				continue
			}
			nz++
			if x < minX {
				minX = x
			}
			if x+1 > maxX {
				maxX = x + 1
			}
			if y < minY {
				minY = y
			}
			if y+1 > maxY {
				maxY = y + 1
			}
		}
	}
	if minX >= maxX || minY >= maxY {
		return nil, image.Rectangle{}, 0
	}
	bounds := image.Rect(minX, minY, maxX, maxY)
	bw, bh := bounds.Dx(), bounds.Dy()
	dst := make([]uint8, bw*bh*4)
	for dy := range bh {
		sRow := src.Pix[(minY+dy)*src.Stride : (minY+dy)*src.Stride+w*4]
		dRow := dst[dy*bw*4 : (dy+1)*bw*4]
		for dx := range bw {
			sOff := (minX + dx) * 4
			a := uint32(sRow[sOff+3])
			if a == 0 {
				continue
			}
			dOff := dx * 4
			if a == 255 {
				dRow[dOff] = sRow[sOff]
				dRow[dOff+1] = sRow[sOff+1]
				dRow[dOff+2] = sRow[sOff+2]
				dRow[dOff+3] = 255
			} else {
				dRow[dOff] = uint8((uint32(sRow[sOff])*a + 127) / 255)
				dRow[dOff+1] = uint8((uint32(sRow[sOff+1])*a + 127) / 255)
				dRow[dOff+2] = uint8((uint32(sRow[sOff+2])*a + 127) / 255)
				dRow[dOff+3] = uint8(a)
			}
		}
	}
	return dst, bounds, nz
}

func nrgbaToPremul(src *image.NRGBA) ([]uint8, image.Rectangle, int) {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := make([]uint8, w*h*4)
	minX, minY := w, h
	maxX, maxY := 0, 0
	nz := 0
	for y := range h {
		sRow := src.Pix[y*src.Stride : y*src.Stride+w*4]
		dRow := dst[y*w*4 : (y+1)*w*4]
		for x := range w {
			off := x * 4
			a := uint32(sRow[off+3])
			if a == 0 {
				continue
			}
			nz++
			if x < minX {
				minX = x
			}
			if x+1 > maxX {
				maxX = x + 1
			}
			if y < minY {
				minY = y
			}
			if y+1 > maxY {
				maxY = y + 1
			}
			if a == 255 {
				dRow[off] = sRow[off]
				dRow[off+1] = sRow[off+1]
				dRow[off+2] = sRow[off+2]
				dRow[off+3] = 255
			} else {
				dRow[off] = uint8((uint32(sRow[off])*a + 127) / 255)
				dRow[off+1] = uint8((uint32(sRow[off+1])*a + 127) / 255)
				dRow[off+2] = uint8((uint32(sRow[off+2])*a + 127) / 255)
				dRow[off+3] = uint8(a)
			}
		}
	}
	if minX >= maxX || minY >= maxY {
		return dst, image.Rectangle{}, 0
	}
	return dst, image.Rect(minX, minY, maxX, maxY), nz
}

// RenderViewportAt renders the painting or full-viewport 2.5D exploded-layer breakdown
// into an explicit output viewport (outW x outH) over matte.
// During painting (timeMS < PaintEndMS) and at expand == 0, the artwork fits cleanly into the
// centered aspect-preserving rect; during layer explode, layers fan out across the entire viewport.
func (e *PlaybackEngine) RenderViewportAt(ctx context.Context, timeMS int64, outW, outH int, matte color.NRGBA) (*image.NRGBA, FrameInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, FrameInfo{}, err
	}
	if outW <= 0 || outH <= 0 || outW > pilot.MaxCanvasDimension || outH > pilot.MaxCanvasDimension {
		return nil, FrameInfo{}, fmt.Errorf("E_SCHEMA: invalid viewport dimensions %dx%d", outW, outH)
	}
	if timeMS < 0 {
		timeMS = 0
	}
	if timeMS > e.tl.TotalDurationMS {
		timeMS = e.tl.TotalDurationMS
	}

	panelW := e.tl.LayerPanel.ResolvedWidth(outW)
	stageW := outW - panelW

	ev := e.evaluateExplode(timeMS)
	if !ev.inExplode {
		img, info, err := e.renderPaintingAt(ctx, timeMS)
		if err != nil {
			return nil, FrameInfo{}, err
		}
		var out *image.NRGBA
		if panelW > 0 {
			stageImg := compositeFittedToViewport(img, stageW, outH, matte)
			if e.tl.Cursor.Active() {
				srcW := float64(img.Bounds().Dx())
				srcH := float64(img.Bounds().Dy())
				vpScale := min(float64(stageW)/srcW, float64(outH)/srcH)
				offX := (float64(stageW) - srcW*vpScale) * 0.5
				offY := (float64(outH) - srcH*vpScale) * 0.5
				e.overlayPaintingCursor(stageImg, timeMS, vpScale*float64(e.scale), offX, offY)
			}
			out = embedStageWithMatte(stageImg, outW, outH, matte)
			e.overlayLayerPanel(out, timeMS, stageW, outW, outH, matte, ev)
		} else {
			out = compositeFittedToViewport(img, outW, outH, matte)
			if e.tl.Cursor.Active() {
				srcW := float64(img.Bounds().Dx())
				srcH := float64(img.Bounds().Dy())
				vpScale := min(float64(outW)/srcW, float64(outH)/srcH)
				offX := (float64(outW) - srcW*vpScale) * 0.5
				offY := (float64(outH) - srcH*vpScale) * 0.5
				e.overlayPaintingCursor(out, timeMS, vpScale*float64(e.scale), offX, offY)
			}
		}
		return out, info, nil
	}

	if err := e.ensureExplodeCache(ctx); err != nil {
		return nil, FrameInfo{}, err
	}
	info := e.explodeFrameInfo(timeMS)

	// Seamless zero-jump continuity at expand == 0 (start of explode & reassembled final hold).
	var out *image.NRGBA
	if ev.expand <= 1e-6 || len(e.explodeLayers) == 0 {
		stageImg := compositeFittedToViewport(e.explodeFinal, stageW, outH, matte)
		if panelW > 0 {
			out = embedStageWithMatte(stageImg, outW, outH, matte)
		} else {
			out = stageImg
		}
	} else {
		stageImg := e.renderExplodeViewport(ctx, ev, stageW, outH, matte)
		if panelW > 0 {
			out = embedStageWithMatte(stageImg, outW, outH, matte)
		} else {
			out = stageImg
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, FrameInfo{}, err
	}
	if panelW > 0 {
		e.overlayLayerPanel(out, timeMS, stageW, outW, outH, matte, ev)
	}
	return out, info, nil
}

func embedStageWithMatte(stage *image.NRGBA, outW, outH int, matte color.NRGBA) *image.NRGBA {
	out := image.NewNRGBA(image.Rect(0, 0, outW, outH))
	sw := min(stage.Bounds().Dx(), outW)
	sh := min(stage.Bounds().Dy(), outH)
	for y := range outH {
		dRow := out.Pix[y*out.Stride : y*out.Stride+outW*4]
		if y < sh {
			sRow := stage.Pix[y*stage.Stride : y*stage.Stride+sw*4]
			copy(dRow[:sw*4], sRow)
		}
		for x := sw; x < outW; x++ {
			o := x * 4
			dRow[o] = matte.R
			dRow[o+1] = matte.G
			dRow[o+2] = matte.B
			dRow[o+3] = matte.A
		}
	}
	return out
}

func (e *PlaybackEngine) explodeFrameInfo(timeMS int64) FrameInfo {
	normT := 1.0
	if e.tl.TotalDurationMS > 0 {
		normT = float64(timeMS) / float64(e.tl.TotalDurationMS)
	}
	label := "拆层爆炸"
	for _, st := range e.tl.Stages {
		if st.ID == StageLayerExplode && st.Label != "" {
			label = st.Label
			break
		}
	}
	return FrameInfo{
		TimeMS:      timeMS,
		NormalizedT: normT,
		StageID:     StageLayerExplode,
		StageLabel:  label,
		Completed:   len(e.tl.Events),
		Total:       len(e.tl.Events),
	}
}

func smoothstep(edge0, edge1, x float64) float64 {
	if edge1 <= edge0 {
		if x >= edge1 {
			return 1
		}
		return 0
	}
	t := clampFloat((x-edge0)/(edge1-edge0), 0, 1)
	return t * t * (3 - 2*t)
}

func (e *PlaybackEngine) applyAlternateFade(transforms []cardTransform, expand float64) []cardTransform {
	altOpacity := float32(smoothstep(0.0, 0.22, expand))
	for i := range transforms {
		if e.explodeLayers[i].IsAlternate {
			transforms[i].isAlternate = true
			transforms[i].opacityMul = altOpacity
		} else {
			transforms[i].opacityMul = 1.0
		}
	}
	return transforms
}

func (e *PlaybackEngine) computeCardTransforms(ev explodeEval, outW, outH int) []cardTransform {
	n := len(e.explodeLayers)
	if n == 0 {
		return nil
	}
	switch e.tl.Explode.ResolvedStyle() {
	case ExplodeStyleSweep:
		return e.applyAlternateFade(e.computeSweepCardTransforms(ev, outW, outH), ev.expand)
	case ExplodeStyleShelf:
		return e.applyAlternateFade(e.computeShelfCardTransforms(ev, outW, outH), ev.expand)
	}
	cfg := e.tl.Explode
	srcW := float64(e.explodeFinal.Bounds().Dx())
	srcH := float64(e.explodeFinal.Bounds().Dy())
	fw, fh := float64(outW), float64(outH)

	baseScale := min(fw/srcW, fh/srcH)
	tiltRad := cfg.ResolvedTiltDeg() * math.Pi / 180.0
	sinT := math.Sin(tiltRad)
	spread := cfg.ResolvedSpread()

	var targetForeshorten, targetShearY, targetPersp, dirX, dirY float64
	switch cfg.ResolvedStyle() {
	case ExplodeStyleHorizontal:
		targetForeshorten = math.Cos(tiltRad * 0.85)
		targetShearY = 0
		targetPersp = 0.04 * sinT
		dirX, dirY = 1.0, 0.0
	case ExplodeStyleCascade:
		targetForeshorten = math.Cos(tiltRad * 1.45)
		targetShearY = -0.22 * sinT
		targetPersp = 0.10 * sinT
		dirX, dirY = 0.86, -0.34
	default: // ExplodeStyleIsometric
		targetForeshorten = math.Cos(tiltRad * 1.35)
		targetShearY = -0.14 * sinT
		targetPersp = 0.08 * sinT
		dirX, dirY = 1.0, -0.11
	}
	if targetForeshorten < 0.35 {
		targetForeshorten = 0.35
	}

	// Auto-fit card scale and total fan span cleanly inside viewport with ~7% margin.
	availW := fw * 0.86
	availH := fh * 0.82
	waveLiftPx := clampFloat(fh*0.022, 8, 24)
	if outH < 400 {
		waveLiftPx = clampFloat(fh*0.025, 4, 10)
	}

	// Target card scale: generous in widescreen, compact in native/portrait so layers fan clearly.
	var scaleRatio float64
	switch {
	case n == 1:
		scaleRatio = 0.82
	case (fw / fh) > (srcW/srcH)*1.25:
		scaleRatio = 0.72
	default:
		scaleRatio = 0.54
	}
	targetCardScale := baseScale * scaleRatio

	cardDims := func(s float64) (cw, ch float64) {
		cw = srcW * s * targetForeshorten
		ch = srcH*s*(1+math.Abs(targetPersp)*0.5) + cw*math.Abs(targetShearY)
		return cw, ch
	}

	cw, ch := cardDims(targetCardScale)
	maxCardH := availH - waveLiftPx
	if cfg.ResolvedStyle() == ExplodeStyleCascade && n > 1 {
		maxCardH = (availH - waveLiftPx) * 0.72
	} else if math.Abs(dirY) > 0.01 && n > 1 {
		maxCardH = (availH - waveLiftPx) * 0.84
	}
	if ch > maxCardH && ch > 0 {
		targetCardScale *= maxCardH / ch
		cw, ch = cardDims(targetCardScale)
	}
	if cw > availW*0.65 && n > 1 && cw > 0 {
		targetCardScale *= (availW * 0.65) / cw
		cw, ch = cardDims(targetCardScale)
	}

	// Determine total center-to-center fan span (spanX, spanY) independently bounded
	// within (availW, availH) so widescreen viewports always get full horizontal fan-out.
	var spanX, spanY float64
	if n > 1 {
		maxSpanX := max(0, availW-cw)
		maxSpanY := max(0, availH-ch-waveLiftPx)
		// Desired span scales naturally with layer count so 2-4 layers don't drift too far apart,
		// while 10-25 layers luxuriate across the full widescreen canvas.
		desiredSpanX := float64(n-1) * cw * 0.45 * spread
		if desiredSpanX > maxSpanX {
			desiredSpanX = maxSpanX
		}
		if math.Abs(dirX) > 1e-6 {
			signX := 1.0
			if dirX < 0 {
				signX = -1.0
			}
			spanX = signX * desiredSpanX
		}
		if math.Abs(dirY) > 1e-6 {
			signY := 1.0
			if dirY < 0 {
				signY = -1.0
			}
			desiredSpanY := desiredSpanX * math.Abs(dirY/max(math.Abs(dirX), 1e-6))
			if desiredSpanY > maxSpanY {
				desiredSpanY = maxSpanY
			}
			spanY = signY * desiredSpanY
		}
	}

	exp := ev.expand
	curScale := baseScale + (targetCardScale-baseScale)*exp
	curForeshorten := 1.0 + (targetForeshorten-1.0)*exp
	curShearY := targetShearY * exp
	curPersp := targetPersp * exp
	curSpanX := spanX * (1.0 + ev.breathe) * exp
	curSpanY := spanY * (1.0 + ev.breathe) * exp

	wCard := srcW * curScale * curForeshorten
	hCard := srcH * curScale
	centerX := fw * 0.5
	centerY := fh * 0.5

	showFrame := cfg.ShowCardFrame()
	frameAlpha := 0.0
	if showFrame {
		frameAlpha = clampFloat(exp*1.25, 0, 1)
	}
	shadowScale := clampFloat(fh/1080.0, 0.35, 1.5)
	shadowDX := -10.0 * shadowScale * exp
	shadowDY := 12.0 * shadowScale * exp
	shadowPad := int(math.Ceil(28.0 * shadowScale * exp))

	transforms := make([]cardTransform, n)
	for i := range n {
		var z float64
		var ni float64
		if n > 1 {
			ni = float64(i) / float64(n-1)
			z = ni - 0.5
		}
		waveBump := 0.0
		if ev.waveAmp > 0 {
			d := (ni - ev.wavePos) / 0.14
			waveBump = math.Exp(-d*d) * ev.waveAmp
		}
		cx := centerX + z*curSpanX
		cy := centerY + z*curSpanY - waveLiftPx*waveBump

		transforms[i] = buildCardTransform(cx, cy, wCard, hCard, curShearY, curPersp, waveBump, frameAlpha, shadowDX, shadowDY, shadowPad, outW, outH)
	}
	return e.applyAlternateFade(transforms, ev.expand)
}

func buildCardTransform(
	cx, cy, wCard, hCard, shearY, persp, waveGlow, frameAlpha, shadowDX, shadowDY float64,
	shadowPad, outW, outH int,
) cardTransform {
	// Exact viewport bounding box of the 4 perspective-sheared corners + shadow margin.
	halfW := wCard * 0.5
	halfH := hCard * 0.5 * (1.0 + math.Abs(persp)*0.5)
	shearSpan := halfW * math.Abs(shearY)

	rawMinX := int(math.Floor(cx-halfW)) - shadowPad - 2
	rawMaxX := int(math.Ceil(cx+halfW)) + shadowPad + 2
	rawMinY := int(math.Floor(cy-halfH-shearSpan)) - shadowPad - 2
	rawMaxY := int(math.Ceil(cy+halfH+shearSpan)) + shadowPad + 2

	// Frustum cull cards completely outside the output viewport.
	if rawMaxX <= 0 || rawMinX >= outW || rawMaxY <= 0 || rawMinY >= outH {
		return cardTransform{
			cx: cx, cy: cy, wCard: wCard, hCard: hCard,
			shearY: shearY, persp: persp, waveGlow: waveGlow,
			frameAlpha: frameAlpha, shadowDX: shadowDX, shadowDY: shadowDY,
		}
	}
	minX := max(0, rawMinX)
	maxX := min(outW, rawMaxX)
	minY := max(0, rawMinY)
	maxY := min(outH, rawMaxY)
	return cardTransform{
		cx:         cx,
		cy:         cy,
		wCard:      wCard,
		hCard:      hCard,
		shearY:     shearY,
		persp:      persp,
		waveGlow:   waveGlow,
		frameAlpha: frameAlpha,
		shadowDX:   shadowDX,
		shadowDY:   shadowDY,
		minX:       minX,
		maxX:       maxX,
		minY:       minY,
		maxY:       maxY,
	}
}

// computeSweepCardTransforms builds a spacious 2.5D isometric ribbon where card size
// and horizontal spacing stay generous regardless of layer count (20..150+ layers),
// while the camera smoothly pans across every layer with frustum culling.
func (e *PlaybackEngine) computeSweepCardTransforms(ev explodeEval, outW, outH int) []cardTransform {
	n := len(e.explodeLayers)
	cfg := e.tl.Explode
	srcW := float64(e.explodeFinal.Bounds().Dx())
	srcH := float64(e.explodeFinal.Bounds().Dy())
	fw, fh := float64(outW), float64(outH)

	baseScale := min(fw/srcW, fh/srcH)
	tiltRad := cfg.ResolvedTiltDeg() * math.Pi / 180.0
	sinT := math.Sin(tiltRad)
	spread := cfg.ResolvedSpread()

	targetForeshorten := max(0.35, math.Cos(tiltRad*1.35))
	targetShearY := -0.14 * sinT
	targetPersp := 0.08 * sinT

	waveLiftPx := clampFloat(fh*0.018, 6, 20)
	if outH < 400 {
		waveLiftPx = clampFloat(fh*0.02, 4, 10)
	}

	cardDims := func(s float64) (cw, ch float64) {
		cw = srcW * s * targetForeshorten
		ch = srcH*s*(1+math.Abs(targetPersp)*0.5) + cw*math.Abs(targetShearY)
		return cw, ch
	}

	// Keep generous ~72% viewport card height (never squished by high layer count).
	scaleRatio := 0.72
	if n == 1 {
		scaleRatio = 0.82
	}
	targetCardScale := baseScale * scaleRatio
	cw, ch := cardDims(targetCardScale)
	maxCardH := fh * 0.74
	if ch > maxCardH && ch > 0 {
		targetCardScale *= maxCardH / ch
		cw, ch = cardDims(targetCardScale)
	}
	maxCardW := fw * 0.48
	if n == 1 {
		maxCardW = fw * 0.78
	}
	if cw > maxCardW && cw > 0 {
		targetCardScale *= maxCardW / cw
		cw, ch = cardDims(targetCardScale)
	}

	// Spacious inter-card pitch (~105px at 1080p) bounded relative to card width.
	stepX := fw * 0.056 * spread
	minStepX := cw * 0.22 * spread
	maxStepX := cw * 0.65 * spread
	if stepX < minStepX {
		stepX = minStepX
	}
	if stepX > maxStepX {
		stepX = maxStepX
	}
	stepY := -stepX * 0.065

	totalRibbonX := float64(max(n-1, 0)) * stepX
	totalRibbonY := float64(max(n-1, 0)) * stepY

	centerX := fw * 0.5
	centerY := fh * 0.5
	startScreenX := clampFloat(cw*0.5+fw*0.08, fw*0.14, fw*0.32)
	maxCamShiftX := max(0, totalRibbonX*0.5-(centerX-startScreenX))
	maxLocalHalfY := max(0, (fh*0.84-ch-waveLiftPx)*0.5)
	maxCamShiftY := max(0, math.Abs(totalRibbonY)*0.5-maxLocalHalfY)

	exp := ev.expand
	curScale := baseScale + (targetCardScale-baseScale)*exp
	curForeshorten := 1.0 + (targetForeshorten-1.0)*exp
	curShearY := targetShearY * exp
	curPersp := targetPersp * exp

	wCard := srcW * curScale * curForeshorten
	hCard := srcH * curScale
	camX := (-1.0 + 2.0*ev.panPos) * maxCamShiftX * ev.panBlend
	camY := (1.0 - 2.0*ev.panPos) * maxCamShiftY * ev.panBlend

	showFrame := cfg.ShowCardFrame()
	frameAlpha := 0.0
	if showFrame {
		frameAlpha = clampFloat(exp*1.25, 0, 1)
	}
	shadowScale := clampFloat(fh/1080.0, 0.35, 1.5)
	shadowDX := -10.0 * shadowScale * exp
	shadowDY := 12.0 * shadowScale * exp
	shadowPad := int(math.Ceil(28.0 * shadowScale * exp))

	sigma := clampFloat(2.2/float64(max(n-1, 1)), 0.04, 0.16)
	transforms := make([]cardTransform, n)
	for i := range n {
		var ni float64
		if n > 1 {
			ni = float64(i) / float64(n-1)
		}
		offsetIdx := float64(i) - float64(n-1)*0.5
		worldX := offsetIdx * stepX * (1.0 + ev.breathe) * exp
		worldY := offsetIdx * stepY * (1.0 + ev.breathe) * exp

		waveBump := 0.0
		if ev.waveAmp > 0 {
			d := (ni - ev.wavePos) / sigma
			waveBump = math.Exp(-d*d) * ev.waveAmp
		}
		cx := centerX + worldX - camX
		cy := centerY + worldY - camY - waveLiftPx*waveBump

		transforms[i] = buildCardTransform(cx, cy, wCard, hCard, curShearY, curPersp, waveBump, frameAlpha, shadowDX, shadowDY, shadowPad, outW, outH)
	}
	return e.applyAlternateFade(transforms, ev.expand)
}

// shelfRowCount picks balanced exhibition-wall rows for n layers.
func shelfRowCount(n int) int {
	switch {
	case n <= 14:
		return 1
	case n <= 30:
		return 2
	case n <= 54:
		return 3
	default:
		return 4
	}
}

// computeShelfCardTransforms arranges layers onto a multi-row 2.5D exhibition wall
// so every layer is visible simultaneously in a single frame without crowding.
func (e *PlaybackEngine) computeShelfCardTransforms(ev explodeEval, outW, outH int) []cardTransform {
	n := len(e.explodeLayers)
	cfg := e.tl.Explode
	srcW := float64(e.explodeFinal.Bounds().Dx())
	srcH := float64(e.explodeFinal.Bounds().Dy())
	fw, fh := float64(outW), float64(outH)

	baseScale := min(fw/srcW, fh/srcH)
	tiltRad := cfg.ResolvedTiltDeg() * math.Pi / 180.0
	sinT := math.Sin(tiltRad)
	spread := cfg.ResolvedSpread()

	targetForeshorten := max(0.40, math.Cos(tiltRad*1.15))
	targetShearY := -0.09 * sinT
	targetPersp := 0.06 * sinT

	rows := shelfRowCount(n)
	baseCols := n / rows
	extraCols := n % rows
	maxCols := baseCols
	if extraCols > 0 {
		maxCols++
	}

	availW := fw * 0.90
	availH := fh * 0.88
	rowGap := 0.0
	if rows > 1 {
		rowGap = clampFloat(fh*0.026, 6, 30)
	}
	waveLiftPx := clampFloat(fh*0.018, 4, 18)
	switch {
	case rows == 2:
		waveLiftPx *= 0.78
	case rows >= 3:
		waveLiftPx *= 0.62
	}

	cardDims := func(s float64) (cw, ch float64) {
		cw = srcW * s * targetForeshorten
		ch = srcH*s*(1+math.Abs(targetPersp)*0.5) + cw*math.Abs(targetShearY)
		return cw, ch
	}

	maxCardH := max(1.0, (availH-rowGap*float64(rows-1)-waveLiftPx)/float64(rows))
	targetCardScale := baseScale * 0.82
	cw, ch := cardDims(targetCardScale)
	if ch > maxCardH && ch > 0 {
		targetCardScale *= maxCardH / ch
		cw, ch = cardDims(targetCardScale)
	}
	if maxCols > 1 && cw > availW*0.65 && cw > 0 {
		targetCardScale *= (availW * 0.65) / cw
		cw, ch = cardDims(targetCardScale)
	}

	stepX := 0.0
	if maxCols > 1 {
		maxStepX := max(0, availW-cw) / float64(maxCols-1)
		desiredStepX := cw * 0.85 * spread
		stepX = min(maxStepX, desiredStepX)
	}
	rowPitchY := ch + rowGap
	totalRowsH := float64(rows-1) * rowPitchY

	exp := ev.expand
	curScale := baseScale + (targetCardScale-baseScale)*exp
	curForeshorten := 1.0 + (targetForeshorten-1.0)*exp
	curShearY := targetShearY * exp
	curPersp := targetPersp * exp

	wCard := srcW * curScale * curForeshorten
	hCard := srcH * curScale
	centerX := fw * 0.5
	centerY := fh * 0.5

	showFrame := cfg.ShowCardFrame()
	frameAlpha := 0.0
	if showFrame {
		frameAlpha = clampFloat(exp*1.25, 0, 1)
	}
	shadowScale := clampFloat(fh/1080.0, 0.35, 1.5)
	if rows >= 2 {
		shadowScale *= 0.80
	}
	shadowDX := -10.0 * shadowScale * exp
	shadowDY := 12.0 * shadowScale * exp
	shadowPad := int(math.Ceil(28.0 * shadowScale * exp))

	sigma := clampFloat(2.5/float64(max(n-1, 1)), 0.045, 0.14)
	transforms := make([]cardTransform, n)
	idx := 0
	for r := range rows {
		cols := baseCols
		if r < extraCols {
			cols++
		}
		rowSpanX := float64(max(cols-1, 0)) * stepX
		// Subtle alternating gallery stagger when spare horizontal room exists.
		spareHalfX := max(0, (availW-(rowSpanX+cw))*0.5)
		staggerX := 0.0
		if rows > 1 && spareHalfX > 2 {
			sign := 1.0
			if r%2 == 0 {
				sign = -1.0
			}
			staggerX = sign * min(stepX*0.18, spareHalfX*0.6)
		}
		rowCenterY := centerY - totalRowsH*0.5 + float64(r)*rowPitchY + waveLiftPx*0.25
		for c := range cols {
			var ni float64
			if n > 1 {
				ni = float64(idx) / float64(n-1)
			}
			targetX := centerX + staggerX - rowSpanX*0.5 + float64(c)*stepX
			targetY := rowCenterY

			waveBump := 0.0
			if ev.waveAmp > 0 {
				d := (ni - ev.wavePos) / sigma
				waveBump = math.Exp(-d*d) * ev.waveAmp
			}
			cx := centerX + (targetX-centerX)*(1.0+ev.breathe)*exp
			cy := centerY + (targetY-centerY)*(1.0+ev.breathe)*exp - waveLiftPx*waveBump

			transforms[idx] = buildCardTransform(cx, cy, wCard, hCard, curShearY, curPersp, waveBump, frameAlpha, shadowDX, shadowDY, shadowPad, outW, outH)
			idx++
		}
	}
	return transforms
}

func (e *PlaybackEngine) renderExplodeViewport(ctx context.Context, ev explodeEval, outW, outH int, matte color.NRGBA) *image.NRGBA {
	transforms := e.computeCardTransforms(ev, outW, outH)
	dst := image.NewNRGBA(image.Rect(0, 0, outW, outH))
	layers := e.explodeLayers

	// Pre-filter frustum-culled and fully transparent alternate cards once per frame.
	visible := make([]int, 0, len(layers))
	for i := range layers {
		tr := &transforms[i]
		if tr.minX < tr.maxX && tr.minY < tr.maxY && tr.wCard > 0 && tr.hCard > 0 && tr.opacityMul > 0.001 {
			visible = append(visible, i)
		}
	}

	// Premultiplied float matte background.
	mA := float32(matte.A) / 255.0
	mR := float32(matte.R) / 255.0 * mA
	mG := float32(matte.G) / 255.0 * mA
	mB := float32(matte.B) / 255.0 * mA

	workers := min(runtime.NumCPU(), 16)
	if workers < 1 || outH < 64 {
		workers = 1
	}

	var wg sync.WaitGroup
	rowsPerWorker := (outH + workers - 1) / workers

	for w := range workers {
		y0 := w * rowsPerWorker
		if y0 >= outH {
			break
		}
		y1 := min(outH, y0+rowsPerWorker)
		wg.Add(1)
		go func(startY, endY int) {
			defer wg.Done()
			renderExplodeBand(ctx, dst, layers, transforms, visible, startY, endY, outW, mR, mG, mB, mA)
		}(y0, y1)
	}
	wg.Wait()
	return dst
}

func renderExplodeBand(
	ctx context.Context,
	dst *image.NRGBA,
	layers []explodedLayer,
	transforms []cardTransform,
	visible []int,
	startY, endY, outW int,
	mR, mG, mB, mA float32,
) {
	// Pre-allocate one reusable premultiplied scanline buffer (4 floats per pixel).
	rowBuf := make([]float32, outW*4)

	for y := startY; y < endY; y++ {
		if (y&31) == 0 && ctx.Err() != nil {
			return
		}
		// Initialize scanline with matte.
		for x := range outW {
			o := x * 4
			rowBuf[o] = mR
			rowBuf[o+1] = mG
			rowBuf[o+2] = mB
			rowBuf[o+3] = mA
		}

		py := float64(y) + 0.5

		// Composite each visible layer card in strict bottom-to-top order.
		for _, i := range visible {
			tr := &transforms[i]
			if y < tr.minY || y >= tr.maxY {
				continue
			}
			layer := &layers[i]
			invW := 1.0 / tr.wCard
			srcW := float64(layer.Width)
			srcH := float64(layer.Height)
			bMinX := float64(layer.Bounds.Min.X) - 1.5
			bMaxX := float64(layer.Bounds.Max.X) + 0.5
			bMinY := float64(layer.Bounds.Min.Y) - 1.5
			bMaxY := float64(layer.Bounds.Max.Y) + 0.5

			opMul := tr.opacityMul
			if opMul <= 0.001 {
				continue
			}
			showFrame := tr.frameAlpha > 0.002
			fa := float32(tr.frameAlpha) * opMul
			wg := float32(tr.waveGlow)
			layerCount := float64(max(len(layers), 1))
			tintDensity := float32(min(1.0, 6.0/layerCount))
			shadowDensity := float32(min(1.0, 7.0/layerCount))

			// Border width in normalized card coordinates (~1.6px).
			borderU := 1.6 * invW
			// Crystal-clear bright warm-white cel tint (scaled by layer count so 12-44+ sheets stay vibrant)
			// plus crisp silver-slate (or cool-lavender/pearl for swap variants) -> luminous warm-gold hairline border.
			tintA := (0.014 + 0.028*wg) * tintDensity * fa
			borderA := (0.44 + 0.46*wg) * fa
			baseBR, baseBG, baseBB := float32(0.55), float32(0.60), float32(0.67)
			tintR, tintG, tintB := float32(1.0), float32(0.996), float32(0.985)
			if tr.isAlternate {
				baseBR, baseBG, baseBB = 0.62, 0.56, 0.86
				tintR, tintG, tintB = 0.96, 0.94, 1.0
				borderA = (0.52 + 0.42*wg) * fa
			}
			borderR := (baseBR + (0.96-baseBR)*wg) * borderA
			borderG := (baseBG + (0.78-baseBG)*wg) * borderA
			borderB := (baseBB + (0.42-baseBB)*wg) * borderA

			// Downscale supersampling flag: when shrinking > 1.4x, 2x2 box keeps thin lines razor-sharp.
			useSuper := (srcW*invW > 1.4) || (srcH/tr.hCard > 1.4)

			for x := tr.minX; x < tr.maxX; x++ {
				px := float64(x) + 0.5
				off := x * 4

				// Compute card coordinate inverse mapping first so exterior shadow never darkens the card interior.
				dx := px - tr.cx
				u := dx * invW
				yScale := 1.0 + tr.persp*u
				var v, invH, aaU, aaV float64
				var edgeCov float32
				insideCard := false
				if yScale > 0.1 {
					invH = 1.0 / (tr.hCard * yScale)
					dy := py - tr.cy - dx*tr.shearY
					v = dy * invH
					aaU = (0.5 - math.Abs(u)) / invW
					aaV = (0.5 - math.Abs(v)) / invH
					if aaU > -0.5 && aaV > -0.5 {
						edgeCov = float32(clampFloat(min(aaU+0.5, aaV+0.5), 0, 1))
						insideCard = edgeCov > 0
					}
				}

				// 1. Soft exterior drop shadow cast ONLY outside this cel card's interior,
				// preventing dark gray accumulation across 12-20 overlapping transparent sheets.
				if showFrame && edgeCov < 1 {
					sdx := (px - tr.shadowDX) - tr.cx
					su := sdx * invW
					sScale := 1.0 + tr.persp*su
					if sScale > 0.1 {
						sdy := (py - tr.shadowDY) - tr.cy - sdx*tr.shearY
						sv := sdy / (tr.hCard * sScale)
						duOut := math.Abs(su) - 0.5
						dvOut := math.Abs(sv) - 0.5
						if duOut < 0.048 && dvOut < 0.048 {
							var dist float64
							if duOut > 0 && dvOut > 0 {
								dist = math.Hypot(duOut, dvOut)
							} else if duOut > 0 {
								dist = duOut
							} else if dvOut > 0 {
								dist = dvOut
							}
							if dist < 0.045 {
								k := 1.0 - dist/0.045
								sa := float32(0.16*k*k) * shadowDensity * fa * (1 - edgeCov)
								if sa > 0.001 {
									inv := 1 - sa
									rowBuf[off] = 0.10*sa + rowBuf[off]*inv
									rowBuf[off+1] = 0.11*sa + rowBuf[off+1]*inv
									rowBuf[off+2] = 0.16*sa + rowBuf[off+2]*inv
									rowBuf[off+3] = sa + rowBuf[off+3]*inv
								}
							}
						}
					}
				}

				if !insideCard {
					continue
				}

				// 2. Crystal-clear subtle bright cel sheen.
				if showFrame && tintA > 0.0005 {
					ta := tintA * edgeCov
					inv := 1 - ta
					rowBuf[off] = tintR*ta + rowBuf[off]*inv
					rowBuf[off+1] = tintG*ta + rowBuf[off+1]*inv
					rowBuf[off+2] = tintB*ta + rowBuf[off+2]*inv
					rowBuf[off+3] = ta + rowBuf[off+3]*inv
				}

				// 3. Bilinear-sampled tightly-cropped layer artwork (skipping empty regions outside tight bounds).
				sx := (u+0.5)*srcW - 0.5
				sy := (v+0.5)*srcH - 0.5
				if sx >= bMinX && sx <= bMaxX && sy >= bMinY && sy <= bMaxY {
					lx := sx - float64(layer.Bounds.Min.X)
					ly := sy - float64(layer.Bounds.Min.Y)
					lw, lh := layer.Bounds.Dx(), layer.Bounds.Dy()
					var sr, sg, sb, sa float32
					if useSuper {
						stepX := 0.25 * srcW * invW
						stepY := 0.25 * srcH * invH
						sr, sg, sb, sa = samplePremulBox2x2(layer.Pix, lw, lh, lx, ly, stepX, stepY)
					} else {
						sr, sg, sb, sa = samplePremulBilinear(layer.Pix, lw, lh, lx, ly)
					}
					if sa > 0.0005 {
						scaleCov := edgeCov * opMul
						if scaleCov < 1 {
							sr *= scaleCov
							sg *= scaleCov
							sb *= scaleCov
							sa *= scaleCov
						}
						inv := 1 - sa
						rowBuf[off] = sr + rowBuf[off]*inv
						rowBuf[off+1] = sg + rowBuf[off+1]*inv
						rowBuf[off+2] = sb + rowBuf[off+2]*inv
						rowBuf[off+3] = sa + rowBuf[off+3]*inv
					}
				}

				// 4. Crisp anti-aliased cel hairline border on top of sheet edge.
				if showFrame {
					distU := 0.5 - math.Abs(u)
					distV := 0.5 - math.Abs(v)
					borderV := 1.6 * invH
					if distU < borderU || distV < borderV {
						innerCov := float32(clampFloat(min((borderU-distU)/invW+0.5, 1), 0, 1))
						innerCovV := float32(clampFloat(min((borderV-distV)/invH+0.5, 1), 0, 1))
						bCov := max(innerCov, innerCovV) * edgeCov
						ba := borderA * bCov
						if ba > 0.001 {
							inv := 1 - ba
							rowBuf[off] = borderR*bCov + rowBuf[off]*inv
							rowBuf[off+1] = borderG*bCov + rowBuf[off+1]*inv
							rowBuf[off+2] = borderB*bCov + rowBuf[off+2]*inv
							rowBuf[off+3] = ba + rowBuf[off+3]*inv
						}
					}
				}
			}
		}

		// Write scanline to straight-alpha NRGBA destination.
		dRow := dst.Pix[y*dst.Stride : y*dst.Stride+outW*4]
		for x := range outW {
			o := x * 4
			a := rowBuf[o+3]
			if a <= 0.0005 {
				dRow[o] = 0
				dRow[o+1] = 0
				dRow[o+2] = 0
				dRow[o+3] = 0
				continue
			}
			if a >= 0.9995 {
				dRow[o] = floatToU8(rowBuf[o])
				dRow[o+1] = floatToU8(rowBuf[o+1])
				dRow[o+2] = floatToU8(rowBuf[o+2])
				dRow[o+3] = 255
			} else {
				invA := 1.0 / a
				dRow[o] = floatToU8(rowBuf[o] * invA)
				dRow[o+1] = floatToU8(rowBuf[o+1] * invA)
				dRow[o+2] = floatToU8(rowBuf[o+2] * invA)
				dRow[o+3] = floatToU8(a)
			}
		}
	}
}

func samplePremulBox2x2(pix []uint8, w, h int, sx, sy, dx, dy float64) (r, g, b, a float32) {
	r0, g0, b0, a0 := samplePremulBilinear(pix, w, h, sx-dx, sy-dy)
	r1, g1, b1, a1 := samplePremulBilinear(pix, w, h, sx+dx, sy-dy)
	r2, g2, b2, a2 := samplePremulBilinear(pix, w, h, sx-dx, sy+dy)
	r3, g3, b3, a3 := samplePremulBilinear(pix, w, h, sx+dx, sy+dy)
	return (r0 + r1 + r2 + r3) * 0.25,
		(g0 + g1 + g2 + g3) * 0.25,
		(b0 + b1 + b2 + b3) * 0.25,
		(a0 + a1 + a2 + a3) * 0.25
}

func samplePremulBilinear(pix []uint8, w, h int, sx, sy float64) (r, g, b, a float32) {
	x0 := int(math.Floor(sx))
	y0 := int(math.Floor(sy))
	fx := float32(sx - float64(x0))
	fy := float32(sy - float64(y0))
	x1 := x0 + 1
	y1 := y0 + 1

	const inv255 = float32(1.0 / 255.0)
	var r00, g00, b00, a00 float32
	var r10, g10, b10, a10 float32
	var r01, g01, b01, a01 float32
	var r11, g11, b11, a11 float32

	if y0 >= 0 && y0 < h {
		row := y0 * w * 4
		if x0 >= 0 && x0 < w {
			o := row + x0*4
			r00, g00, b00, a00 = float32(pix[o]), float32(pix[o+1]), float32(pix[o+2]), float32(pix[o+3])
		}
		if x1 >= 0 && x1 < w {
			o := row + x1*4
			r10, g10, b10, a10 = float32(pix[o]), float32(pix[o+1]), float32(pix[o+2]), float32(pix[o+3])
		}
	}
	if y1 >= 0 && y1 < h {
		row := y1 * w * 4
		if x0 >= 0 && x0 < w {
			o := row + x0*4
			r01, g01, b01, a01 = float32(pix[o]), float32(pix[o+1]), float32(pix[o+2]), float32(pix[o+3])
		}
		if x1 >= 0 && x1 < w {
			o := row + x1*4
			r11, g11, b11, a11 = float32(pix[o]), float32(pix[o+1]), float32(pix[o+2]), float32(pix[o+3])
		}
	}

	ix := 1 - fx
	iy := 1 - fy
	w00 := ix * iy * inv255
	w10 := fx * iy * inv255
	w01 := ix * fy * inv255
	w11 := fx * fy * inv255

	r = w00*r00 + w10*r10 + w01*r01 + w11*r11
	g = w00*g00 + w10*g10 + w01*g01 + w11*g11
	b = w00*b00 + w10*b10 + w01*b01 + w11*b11
	a = w00*a00 + w10*a10 + w01*a01 + w11*a11
	return r, g, b, a
}

// compositeFittedToViewport scales and centers src into outW x outH over matte using
// premultiplied bilinear (or 2x2 area-box when downscaling) resampling.
func compositeFittedToViewport(src *image.NRGBA, outW, outH int, matte color.NRGBA) *image.NRGBA {
	srcW := src.Bounds().Dx()
	srcH := src.Bounds().Dy()
	dst := image.NewNRGBA(image.Rect(0, 0, outW, outH))

	// Fast 1:1 exact path when viewport matches source dimensions.
	if srcW == outW && srcH == outH {
		if matte.A == 0 {
			copy(dst.Pix, src.Pix)
			return dst
		}
		compositeOverMatteNRGBA(dst, src, matte)
		return dst
	}

	premul, _, _ := nrgbaToPremul(src)
	scale := min(float64(outW)/float64(srcW), float64(outH)/float64(srcH))
	fitW := float64(srcW) * scale
	fitH := float64(srcH) * scale
	offX := (float64(outW) - fitW) * 0.5
	offY := (float64(outH) - fitH) * 0.5
	invScale := 1.0 / scale
	useSuper := invScale > 1.4

	mA := float32(matte.A) / 255.0
	mR := float32(matte.R) / 255.0 * mA
	mG := float32(matte.G) / 255.0 * mA
	mB := float32(matte.B) / 255.0 * mA

	minX := max(0, int(math.Floor(offX)))
	maxX := min(outW, int(math.Ceil(offX+fitW)))
	minY := max(0, int(math.Floor(offY)))
	maxY := min(outH, int(math.Ceil(offY+fitH)))

	// Fill entire output with matte first.
	for y := range outH {
		row := dst.Pix[y*dst.Stride : y*dst.Stride+outW*4]
		for x := 0; x < outW*4; x += 4 {
			row[x] = matte.R
			row[x+1] = matte.G
			row[x+2] = matte.B
			row[x+3] = matte.A
		}
	}

	workers := min(runtime.NumCPU(), 16)
	if workers < 1 || (maxY-minY) < 64 {
		workers = 1
	}
	var wg sync.WaitGroup
	rowsPerWorker := ((maxY - minY) + workers - 1) / workers
	for w := range workers {
		y0 := minY + w*rowsPerWorker
		if y0 >= maxY {
			break
		}
		y1 := min(maxY, y0+rowsPerWorker)
		wg.Add(1)
		go func(startY, endY int) {
			defer wg.Done()
			for y := startY; y < endY; y++ {
				sy := (float64(y)+0.5-offY)*invScale - 0.5
				row := dst.Pix[y*dst.Stride : y*dst.Stride+outW*4]
				for x := minX; x < maxX; x++ {
					sx := (float64(x)+0.5-offX)*invScale - 0.5
					var sr, sg, sb, sa float32
					if useSuper {
						step := 0.25 * invScale
						sr, sg, sb, sa = samplePremulBox2x2(premul, srcW, srcH, sx, sy, step, step)
					} else {
						sr, sg, sb, sa = samplePremulBilinear(premul, srcW, srcH, sx, sy)
					}
					if sa <= 0.0005 {
						continue
					}
					inv := 1 - sa
					r := sr + mR*inv
					g := sg + mG*inv
					b := sb + mB*inv
					a := sa + mA*inv
					o := x * 4
					if a >= 0.9995 {
						row[o] = floatToU8(r)
						row[o+1] = floatToU8(g)
						row[o+2] = floatToU8(b)
						row[o+3] = 255
					} else {
						invA := 1.0 / a
						row[o] = floatToU8(r * invA)
						row[o+1] = floatToU8(g * invA)
						row[o+2] = floatToU8(b * invA)
						row[o+3] = floatToU8(a)
					}
				}
			}
		}(y0, y1)
	}
	wg.Wait()
	return dst
}

func compositeOverMatteNRGBA(dst, src *image.NRGBA, matte color.NRGBA) {
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	mA := float32(matte.A) / 255.0
	mR := float32(matte.R) / 255.0 * mA
	mG := float32(matte.G) / 255.0 * mA
	mB := float32(matte.B) / 255.0 * mA
	for y := range h {
		sRow := src.Pix[y*src.Stride : y*src.Stride+w*4]
		dRow := dst.Pix[y*dst.Stride : y*dst.Stride+w*4]
		for x := 0; x < w*4; x += 4 {
			a := sRow[x+3]
			switch a {
			case 0:
				dRow[x] = matte.R
				dRow[x+1] = matte.G
				dRow[x+2] = matte.B
				dRow[x+3] = matte.A
			case 255:
				dRow[x] = sRow[x]
				dRow[x+1] = sRow[x+1]
				dRow[x+2] = sRow[x+2]
				dRow[x+3] = 255
			default:
				sa := float32(a) / 255.0
				inv := 1 - sa
				outA := sa + mA*inv
				r := (float32(sRow[x])/255.0)*sa + mR*inv
				g := (float32(sRow[x+1])/255.0)*sa + mG*inv
				b := (float32(sRow[x+2])/255.0)*sa + mB*inv
				if outA >= 0.9995 {
					dRow[x] = floatToU8(r)
					dRow[x+1] = floatToU8(g)
					dRow[x+2] = floatToU8(b)
					dRow[x+3] = 255
				} else {
					invA := 1.0 / outA
					dRow[x] = floatToU8(r * invA)
					dRow[x+1] = floatToU8(g * invA)
					dRow[x+2] = floatToU8(b * invA)
					dRow[x+3] = floatToU8(outA)
				}
			}
		}
	}
}

func floatToU8(v float32) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 1 {
		return 255
	}
	return uint8(v*255.0 + 0.5)
}
