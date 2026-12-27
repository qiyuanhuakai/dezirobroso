package timeline

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
	"math"
	"slices"
	"strings"

	"dezirobroso/internal/pilot"
)

type inpPartKind int

const (
	inpPartIllustrated inpPartKind = iota
	inpPartSoftTwoPass
	inpPartPureLineart
	inpPartPureShadow
	inpPartPureHighlight
)

func inpClassifyPart(p *inpNodePart, opaqueCount int) inpPartKind {
	lower := strings.ToLower(p.name)

	// Pure shadow layers (Multiply blend).
	if p.blendMode == pilot.BlendMultiply {
		return inpPartPureShadow
	}
	// Pure highlight / FX / glow layers (Screen / Add or explicit highlight/fx keywords).
	if p.blendMode == pilot.BlendScreen || p.blendMode == pilot.BlendAdd ||
		p.blendMode == pilot.BlendColorDodge {
		return inpPartPureHighlight
	}
	for _, kw := range []string{"highlight", "hi_", "_hi", "angel_ring", "glow", "sparkle", "eye_fx", "fx_", "shine", "glint", "rim"} {
		if strings.Contains(lower, kw) {
			return inpPartPureHighlight
		}
	}
	// Pure lineart features (brows, lashes, pupils, lip lines, nose, closed/happy eyes, creases).
	for _, kw := range []string{"brow", "lash", "pupil", "lip_upper_line", "lip_lower_line", "nose", "closed-", "happy-", "crease", "double_lid"} {
		if strings.Contains(lower, kw) {
			return inpPartPureLineart
		}
	}
	// Tiny parts or soft internal seam/cast/boundary/lining parts skip artificial silhouette outlines.
	if opaqueCount < 180 {
		return inpPartSoftTwoPass
	}
	for _, kw := range []string{"bridge", "socket", "cast-", "cast_", "boundary", "lining", "outsole", "shadow", "shade", "blush", "cheek", "aegyo", "sclera", "ground", "dark"} {
		if strings.Contains(lower, kw) {
			return inpPartSoftTwoPass
		}
	}
	return inpPartIllustrated
}

func inpCountOpaque(img *image.NRGBA) int {
	if img == nil {
		return 0
	}
	w, h := img.Rect.Dx(), img.Rect.Dy()
	cnt := 0
	for y := range h {
		row := img.Pix[y*img.Stride : y*img.Stride+w*4]
		for x := 3; x < len(row); x += 4 {
			if row[x] >= 32 {
				cnt++
			}
		}
	}
	return cnt
}

func inpEncodePNGBase64(img *image.NRGBA) (string, error) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes()), nil
}

// inpBuildMarksForPart decomposes an unpremultiplied .inp Part into painterly stage marks
// in strict compositing order: [Base, Lineart, Shade] for illustrated parts (so Stage 1
// sketches crisp lineart, Stage 2 lays flat cel color underneath, Stage 3 paints 3D
// shading over both to match the exact original .inp pixels bit-for-bit!).
func inpBuildMarksForPart(
	lid string,
	p *inpNodePart,
	finalImg *image.NRGBA,
	cx0, cy0, cw, ch float64,
	opacityPtr *uint16,
) ([]pilot.Mark, error) {
	opaqueCount := inpCountOpaque(finalImg)
	kind := inpClassifyPart(p, opaqueCount)

	makeSpec := func(b64 string) *pilot.RasterImageSpec {
		return &pilot.RasterImageSpec{
			DataBase64: b64,
			X:          cx0,
			Y:          cy0,
			Width:      cw,
			Height:     ch,
			Filter:     pilot.ImageFilterBilinear,
		}
	}

	origB64, err := inpEncodePNGBase64(finalImg)
	if err != nil {
		return nil, fmt.Errorf("encode INP layer %q: %w", p.name, err)
	}
	domHex := inpDominantHex(finalImg)

	switch kind {
	case inpPartPureShadow:
		return []pilot.Mark{{
			ID:        lid + "-shade",
			Stage:     pilot.Shade,
			Color:     inpShadeAccentHex(finalImg),
			BlendMode: p.blendMode,
			Opacity:   opacityPtr,
			Image:     makeSpec(origB64),
		}}, nil
	case inpPartPureHighlight:
		return []pilot.Mark{{
			ID:        lid + "-highlight",
			Stage:     pilot.Shade,
			Color:     domHex,
			BlendMode: p.blendMode,
			Opacity:   opacityPtr,
			Image:     makeSpec(origB64),
		}}, nil
	case inpPartPureLineart:
		return []pilot.Mark{{
			ID:        lid + "-line",
			Stage:     pilot.Lineart,
			Color:     domHex,
			BlendMode: p.blendMode,
			Opacity:   opacityPtr,
			Image:     makeSpec(origB64),
		}}, nil
	case inpPartSoftTwoPass:
		baseImg := inpExtractFlatBase(finalImg)
		baseB64, err := inpEncodePNGBase64(baseImg)
		if err != nil {
			return nil, fmt.Errorf("encode flat base for %q: %w", p.name, err)
		}
		return []pilot.Mark{
			{
				ID:        lid + "-base",
				Stage:     pilot.Base,
				Color:     inpDominantHex(baseImg),
				BlendMode: p.blendMode,
				Opacity:   opacityPtr,
				Image:     makeSpec(baseB64),
			},
			{
				ID:        lid + "-shade",
				Stage:     pilot.Shade,
				Color:     inpShadeAccentHex(finalImg),
				BlendMode: p.blendMode,
				Opacity:   opacityPtr,
				Image:     makeSpec(origB64),
			},
		}, nil
	default: // inpPartIllustrated: [Base, Lineart, Shade] compositing stack
		baseImg := inpExtractFlatBase(finalImg)
		lineImg := inpExtractLineart(finalImg)
		baseB64, err := inpEncodePNGBase64(baseImg)
		if err != nil {
			return nil, fmt.Errorf("encode flat base for %q: %w", p.name, err)
		}
		lineB64, err := inpEncodePNGBase64(lineImg)
		if err != nil {
			return nil, fmt.Errorf("encode lineart for %q: %w", p.name, err)
		}
		marks := []pilot.Mark{
			{
				ID:        lid + "-base",
				Stage:     pilot.Base,
				Color:     inpDominantHex(baseImg),
				BlendMode: p.blendMode,
				Opacity:   opacityPtr,
				Image:     makeSpec(baseB64),
			},
		}
		if inpCountOpaque(lineImg) >= 6 {
			marks = append(marks, pilot.Mark{
				ID:        lid + "-line",
				Stage:     pilot.Lineart,
				Color:     inpDominantHex(lineImg),
				BlendMode: pilot.BlendNormal,
				Opacity:   opacityPtr,
				Image:     makeSpec(lineB64),
			})
		}
		marks = append(marks, pilot.Mark{
			ID:        lid + "-shade",
			Stage:     pilot.Shade,
			Color:     inpShadeAccentHex(finalImg),
			BlendMode: p.blendMode,
			Opacity:   opacityPtr,
			Image:     makeSpec(origB64),
		})
		return marks, nil
	}
}

// inpExtractFlatBase produces a clean flat cel-colored image preserving src's exact
// alpha silhouette while flattening shading gradients toward each local region's
// 70th-percentile bright base tone (bilinearly interpolated across a coarse grid).
func inpExtractFlatBase(src *image.NRGBA) *image.NRGBA {
	w, h := src.Rect.Dx(), src.Rect.Dy()
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	if w <= 0 || h <= 0 {
		return out
	}

	// Global fallback base color (70th percentile luminance sample).
	type rgbSample struct {
		r, g, b uint8
		lum     float64
	}
	var allSamples []rgbSample
	step := max(1, int(math.Sqrt(float64(w*h)/2400.0)))
	for y := 0; y < h; y += step {
		row := src.Pix[y*src.Stride : y*src.Stride+w*4]
		for x := 0; x < w; x += step {
			a := row[x*4+3]
			if a < 96 {
				continue
			}
			r, g, b := row[x*4], row[x*4+1], row[x*4+2]
			lum := 0.299*float64(r) + 0.587*float64(g) + 0.114*float64(b)
			allSamples = append(allSamples, rgbSample{r: r, g: g, b: b, lum: lum})
		}
	}
	if len(allSamples) == 0 {
		copy(out.Pix, src.Pix)
		return out
	}
	slices.SortFunc(allSamples, func(a, b rgbSample) int {
		if a.lum < b.lum {
			return -1
		}
		if a.lum > b.lum {
			return 1
		}
		return 0
	})
	globBase := allSamples[min(len(allSamples)-1, int(float64(len(allSamples))*0.70))]

	// Coarse spatial grid preserving multi-color regions (embroidery, sashes, hair vs ribbons).
	cell := max(18, min(42, max(w, h)/10))
	gw := max(1, (w+cell-1)/cell)
	gh := max(1, (h+cell-1)/cell)
	grid := make([][3]float64, gw*gh)
	valid := make([]bool, gw*gh)

	var bucket []rgbSample
	for gy := range gh {
		y0 := gy * cell
		y1 := min(h, y0+cell)
		for gx := range gw {
			x0 := gx * cell
			x1 := min(w, x0+cell)
			bucket = bucket[:0]
			sStep := max(1, cell/10)
			for y := y0; y < y1; y += sStep {
				row := src.Pix[y*src.Stride : y*src.Stride+w*4]
				for x := x0; x < x1; x += sStep {
					a := row[x*4+3]
					if a < 96 {
						continue
					}
					r, g, b := row[x*4], row[x*4+1], row[x*4+2]
					lum := 0.299*float64(r) + 0.587*float64(g) + 0.114*float64(b)
					bucket = append(bucket, rgbSample{r: r, g: g, b: b, lum: lum})
				}
			}
			idx := gy*gw + gx
			if len(bucket) >= 4 {
				slices.SortFunc(bucket, func(a, b rgbSample) int {
					if a.lum < b.lum {
						return -1
					}
					if a.lum > b.lum {
						return 1
					}
					return 0
				})
				pick := bucket[min(len(bucket)-1, int(float64(len(bucket))*0.68))]
				grid[idx] = [3]float64{float64(pick.r), float64(pick.g), float64(pick.b)}
				valid[idx] = true
			} else {
				grid[idx] = [3]float64{float64(globBase.r), float64(globBase.g), float64(globBase.b)}
			}
		}
	}

	// Fill empty cells from nearest valid neighbor in 2 passes so edges never drift toward fallback.
	for range 3 {
		for gy := range gh {
			for gx := range gw {
				idx := gy*gw + gx
				if valid[idx] {
					continue
				}
				var sr, sg, sb float64
				cnt := 0.0
				for dy := -1; dy <= 1; dy++ {
					ny := gy + dy
					if ny < 0 || ny >= gh {
						continue
					}
					for dx := -1; dx <= 1; dx++ {
						nx := gx + dx
						if nx < 0 || nx >= gw {
							continue
						}
						ni := ny*gw + nx
						if valid[ni] {
							sr += grid[ni][0]
							sg += grid[ni][1]
							sb += grid[ni][2]
							cnt++
						}
					}
				}
				if cnt > 0 {
					grid[idx] = [3]float64{sr / cnt, sg / cnt, sb / cnt}
					valid[idx] = true
				}
			}
		}
	}

	// Bilinear sample grid color and blend gently (82% flat base / 18% subtle chroma hint).
	for y := range h {
		fy := (float64(y)+0.5)/float64(cell) - 0.5
		y0 := max(0, min(gh-1, int(math.Floor(fy))))
		y1 := min(gh-1, y0+1)
		ty := clampFloat(fy-float64(y0), 0, 1)
		srcRow := src.Pix[y*src.Stride : y*src.Stride+w*4]
		outRow := out.Pix[y*out.Stride : y*out.Stride+w*4]
		for x := range w {
			a := srcRow[x*4+3]
			if a == 0 {
				continue
			}
			fx := (float64(x)+0.5)/float64(cell) - 0.5
			x0 := max(0, min(gw-1, int(math.Floor(fx))))
			x1 := min(gw-1, x0+1)
			tx := clampFloat(fx-float64(x0), 0, 1)
			c00 := grid[y0*gw+x0]
			c10 := grid[y0*gw+x1]
			c01 := grid[y1*gw+x0]
			c11 := grid[y1*gw+x1]
			w00 := (1 - tx) * (1 - ty)
			w10 := tx * (1 - ty)
			w01 := (1 - tx) * ty
			w11 := tx * ty
			br := c00[0]*w00 + c10[0]*w10 + c01[0]*w01 + c11[0]*w11
			bg := c00[1]*w00 + c10[1]*w10 + c01[1]*w01 + c11[1]*w11
			bb := c00[2]*w00 + c10[2]*w10 + c01[2]*w01 + c11[2]*w11
			outRow[x*4] = uint8(clampFloat(br*0.85+float64(srcRow[x*4])*0.15+0.5, 0, 255))
			outRow[x*4+1] = uint8(clampFloat(bg*0.85+float64(srcRow[x*4+1])*0.15+0.5, 0, 255))
			outRow[x*4+2] = uint8(clampFloat(bb*0.85+float64(srcRow[x*4+2])*0.15+0.5, 0, 255))
			outRow[x*4+3] = a
		}
	}
	return out
}

// inpExtractLineart extracts crisp warm-ink anime lineart from an unpremultiplied Part:
// outer silhouette contours (skipping flat canvas-edge tuck seams) + interior dark-valley
// feature/fold ink relative to a local 9x9 opaque-neighbor mean luminance via integral image.
func inpExtractLineart(src *image.NRGBA) *image.NRGBA {
	w, h := src.Rect.Dx(), src.Rect.Dy()
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	if w < 3 || h < 3 {
		return out
	}

	// Build luminance & opacity integral images for O(1) 9x9 local mean queries.
	strideI := w + 1
	lumSum := make([]float64, (w+1)*(h+1))
	cntSum := make([]int, (w+1)*(h+1))
	for y := range h {
		row := src.Pix[y*src.Stride : y*src.Stride+w*4]
		var rLum float64
		var rCnt int
		for x := range w {
			a := row[x*4+3]
			if a >= 48 {
				rLum += (0.299*float64(row[x*4]) + 0.587*float64(row[x*4+1]) + 0.114*float64(row[x*4+2])) / 255.0
				rCnt++
			}
			idx := (y+1)*strideI + (x + 1)
			lumSum[idx] = lumSum[y*strideI+(x+1)] + rLum
			cntSum[idx] = cntSum[y*strideI+(x+1)] + rCnt
		}
	}

	const rad = 4 // 9x9 window
	isEdgeCut := func(x, y int) bool {
		// Skip flat rectangular cut edges at image top/bottom/side where limbs tuck under garments.
		return (y == 0 || y == h-1) && x > 2 && x < w-3
	}

	hasTransparentNeighbor := func(x, y int) bool {
		for dy := -2; dy <= 2; dy++ {
			ny := y + dy
			if ny < 0 || ny >= h {
				if !isEdgeCut(x, y) {
					return true
				}
				continue
			}
			nRow := src.Pix[ny*src.Stride : ny*src.Stride+w*4]
			for dx := -2; dx <= 2; dx++ {
				if dx*dx+dy*dy > 5 { // ~2.2 px radius
					continue
				}
				nx := x + dx
				if nx < 0 || nx >= w {
					return true
				}
				if nRow[nx*4+3] < 32 {
					return true
				}
			}
		}
		return false
	}

	for y := range h {
		y0 := max(0, y-rad)
		y1 := min(h, y+rad+1)
		srcRow := src.Pix[y*src.Stride : y*src.Stride+w*4]
		outRow := out.Pix[y*out.Stride : y*out.Stride+w*4]
		for x := range w {
			a := srcRow[x*4+3]
			if a < 48 {
				continue
			}
			r := float64(srcRow[x*4])
			g := float64(srcRow[x*4+1])
			b := float64(srcRow[x*4+2])
			lum := (0.299*r + 0.587*g + 0.114*b) / 255.0

			outerInk := false
			if !isEdgeCut(x, y) && hasTransparentNeighbor(x, y) {
				outerInk = true
			}

			var valleyInk float64
			x0 := max(0, x-rad)
			x1 := min(w, x+rad+1)
			cnt := cntSum[y1*strideI+x1] - cntSum[y0*strideI+x1] - cntSum[y1*strideI+x0] + cntSum[y0*strideI+x0]
			if cnt >= 10 {
				sum := lumSum[y1*strideI+x1] - lumSum[y0*strideI+x1] - lumSum[y1*strideI+x0] + lumSum[y0*strideI+x0]
				meanLum := sum / float64(cnt)
				diff := meanLum - lum
				if diff >= 0.036 {
					valleyInk = clampFloat((diff-0.028)/0.075, 0, 1)
				}
			}

			if !outerInk && valleyInk <= 0.02 {
				continue
			}
			inkAlpha := valleyInk * 0.92
			if outerInk && inkAlpha < 0.86 {
				inkAlpha = 0.86
			}
			outA := uint8(clampFloat(inkAlpha*float64(a), 0, 255))
			if outA < 12 {
				continue
			}
			// Keep authentic warm dark ink; gently deepen very pale pastel silhouette lines into
			// warm sepia-rose anime ink so Stage 1 reads cleanly on #f7f2e6 warm paper.
			ir, ig, ib := r, g, b
			if lum > 0.62 {
				ir = r * 0.54
				ig = g * 0.48
				ib = b * 0.48
			} else if lum > 0.44 {
				ir = r * 0.72
				ig = g * 0.66
				ib = b * 0.65
			}
			outRow[x*4] = uint8(clampFloat(ir+0.5, 0, 255))
			outRow[x*4+1] = uint8(clampFloat(ig+0.5, 0, 255))
			outRow[x*4+2] = uint8(clampFloat(ib+0.5, 0, 255))
			outRow[x*4+3] = outA
		}
	}
	return out
}

// inpShadeAccentHex picks a slightly deeper shadow-midtone pigment hex from src so
// Stage 3 shading brush trails visibly represent shadow sculpting rather than pure highlight.
func inpShadeAccentHex(src *image.NRGBA) string {
	if src == nil {
		return "#8a686e"
	}
	w, h := src.Rect.Dx(), src.Rect.Dy()
	type sample struct {
		r, g, b uint8
		lum     float64
	}
	var list []sample
	step := max(1, int(math.Sqrt(float64(w*h)/1200.0)))
	for y := 0; y < h; y += step {
		row := src.Pix[y*src.Stride : y*src.Stride+w*4]
		for x := 0; x < w; x += step {
			if row[x*4+3] < 96 {
				continue
			}
			r, g, b := row[x*4], row[x*4+1], row[x*4+2]
			lum := 0.299*float64(r) + 0.587*float64(g) + 0.114*float64(b)
			list = append(list, sample{r: r, g: g, b: b, lum: lum})
		}
	}
	if len(list) == 0 {
		return "#8a686e"
	}
	slices.SortFunc(list, func(a, b sample) int {
		if a.lum < b.lum {
			return -1
		}
		if a.lum > b.lum {
			return 1
		}
		return 0
	})
	pick := list[min(len(list)-1, int(float64(len(list))*0.24))]
	return fmt.Sprintf("#%02x%02x%02x", pick.r, pick.g, pick.b)
}
