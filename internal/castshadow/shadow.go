package castshadow

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"
	"math"
)

// ShadowArtifact is a stock Inochi2D v0.8.7 compatible cast-shadow texture and
// placement specification ready to be emitted as a Multiply + Mask Part node.
type ShadowArtifact struct {
	Rule         CastRule        `json:"rule"`
	Image        *image.NRGBA    `json:"-"`
	PNG          []byte          `json:"-"`
	PadLeft      int             `json:"pad_left"`
	PadTop       int             `json:"pad_top"`
	BlendMode    string          `json:"blend_mode"`
	MaskTargetID string          `json:"mask_target_id"`
	ZSortOffset  float64         `json:"zsort_offset"`
	SourceBounds image.Rectangle `json:"-"`
}

// BlurPadPx returns the outward border padding in pixels needed so a Gaussian
// blur of radiusPx never clips against the output image border:
// ceil(2.5 * radiusPx) for radiusPx > 0, or 0 otherwise.
func BlurPadPx(radiusPx int) int {
	if radiusPx <= 0 {
		return 0
	}
	return int(math.Ceil(2.5 * float64(radiusPx)))
}

// BlurAlphaGaussian applies an exact separable 1D Gaussian blur to a single-channel
// alpha plane of size width*height (values in [0, 1]), expanding the canvas
// outward by pad = ceil(2.5 * radiusPx) on all four sides so blurred edges
// decay smoothly to zero without clipping.
func BlurAlphaGaussian(alpha []float64, width, height, radiusPx int) (blurred []float64, outW, outH, pad int, err error) {
	if width <= 0 || height <= 0 {
		return nil, 0, 0, 0, fmt.Errorf("castshadow: invalid alpha dimensions %dx%d", width, height)
	}
	if len(alpha) < width*height {
		return nil, 0, 0, 0, fmt.Errorf("castshadow: alpha buffer length %d < %d", len(alpha), width*height)
	}
	if radiusPx < 0 {
		return nil, 0, 0, 0, fmt.Errorf("castshadow: blur radius %d must be >= 0", radiusPx)
	}

	if radiusPx == 0 {
		out := make([]float64, width*height)
		for i := 0; i < width*height; i++ {
			out[i] = clamp01(alpha[i])
		}
		return out, width, height, 0, nil
	}

	pad = BlurPadPx(radiusPx)
	outW = width + 2*pad
	outH = height + 2*pad

	// Use sigma = 0.8 * radiusPx with kernel half-width = pad = ceil(2.5 * radiusPx),
	// giving > 3.125*sigma tail coverage so even a solid caster touching the input
	// edge decays cleanly to 0 before hitting the padded image border.
	sigma := 0.8 * float64(radiusPx)
	kernel := gaussianKernel1D(pad, sigma)

	// Place input alpha into padded buffer (zero outside input bounds).
	padded := make([]float64, outW*outH)
	for y := 0; y < height; y++ {
		dstRow := (y + pad) * outW
		srcRow := y * width
		for x := 0; x < width; x++ {
			padded[dstRow+x+pad] = clamp01(alpha[srcRow+x])
		}
	}

	// Horizontal 1D pass: only rows [pad, pad+height) are non-zero in padded.
	horiz := make([]float64, outW*outH)
	for y := pad; y < pad+height; y++ {
		rowOff := y * outW
		for x := 0; x < outW; x++ {
			kMin := -pad
			if x+kMin < 0 {
				kMin = -x
			}
			kMax := pad
			if x+kMax >= outW {
				kMax = outW - 1 - x
			}
			var sum float64
			for k := kMin; k <= kMax; k++ {
				sum += padded[rowOff+x+k] * kernel[k+pad]
			}
			horiz[rowOff+x] = sum
		}
	}

	// Vertical 1D pass over full output height.
	out := make([]float64, outW*outH)
	for y := 0; y < outH; y++ {
		kMin := -pad
		if y+kMin < 0 {
			kMin = -y
		}
		kMax := pad
		if y+kMax >= outH {
			kMax = outH - 1 - y
		}
		outRow := y * outW
		for x := 0; x < outW; x++ {
			var sum float64
			for k := kMin; k <= kMax; k++ {
				sum += horiz[(y+k)*outW+x] * kernel[k+pad]
			}
			out[outRow+x] = clamp01(sum)
		}
	}

	return out, outW, outH, pad, nil
}

func gaussianKernel1D(halfWidth int, sigma float64) []float64 {
	size := 2*halfWidth + 1
	k := make([]float64, size)
	denom := 2.0 * sigma * sigma
	var sum float64
	for i := -halfWidth; i <= halfWidth; i++ {
		w := math.Exp(-float64(i*i) / denom)
		k[i+halfWidth] = w
		sum += w
	}
	inv := 1.0 / sum
	for i := range k {
		k[i] *= inv
	}
	return k
}

// SynthesizeShadow builds a soft, warm-tinted, straight-alpha cast-shadow
// texture with outward blur padding and PNG encoding from casterImg and rule.
func SynthesizeShadow(casterImg *image.NRGBA, rule CastRule) (*ShadowArtifact, error) {
	if casterImg == nil || casterImg.Bounds().Empty() {
		return nil, errors.New("castshadow: caster image is nil or empty")
	}

	normRule := rule.Normalized()
	if err := normRule.Validate(); err != nil {
		return nil, err
	}

	b := casterImg.Bounds()
	w, h := b.Dx(), b.Dy()
	alpha := make([]float64, w*h)
	for y := 0; y < h; y++ {
		srcRow := y * casterImg.Stride
		dstRow := y * w
		for x := 0; x < w; x++ {
			alpha[dstRow+x] = float64(casterImg.Pix[srcRow+x*4+3]) / 255.0
		}
	}

	blurred, outW, outH, pad, err := BlurAlphaGaussian(alpha, w, h, normRule.BlurRadiusPx)
	if err != nil {
		return nil, err
	}

	tint := normRule.ShadowColor
	colorAlphaScale := float64(tint.A) / 255.0
	shadowImg := image.NewNRGBA(image.Rect(0, 0, outW, outH))
	for y := 0; y < outH; y++ {
		srcRow := y * outW
		dstRow := y * shadowImg.Stride
		for x := 0; x < outW; x++ {
			a := uint8(math.Round(clamp01(blurred[srcRow+x]*colorAlphaScale) * 255.0))
			if a == 0 {
				continue
			}
			off := dstRow + x*4
			shadowImg.Pix[off+0] = tint.R
			shadowImg.Pix[off+1] = tint.G
			shadowImg.Pix[off+2] = tint.B
			shadowImg.Pix[off+3] = a
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, shadowImg); err != nil {
		return nil, fmt.Errorf("castshadow: encode shadow png: %w", err)
	}

	return &ShadowArtifact{
		Rule:         normRule,
		Image:        shadowImg,
		PNG:          buf.Bytes(),
		PadLeft:      pad,
		PadTop:       pad,
		BlendMode:    DefaultBlendMode,
		MaskTargetID: normRule.ReceiverID,
		ZSortOffset:  DefaultZSortOffset,
		SourceBounds: b,
	}, nil
}

// CompositeShadowPreview renders a pure-Go preview of receiverImg +
// Multiply-blended cast shadow strictly masked to receiverImg's alpha +
// optional casterImg composited on top.
//
// lightShift specifies the normalized (Light::X, Light::Y) parameter pair
// driving dynamic shadow translation around (Rule.OffsetX, Rule.OffsetY).
func CompositeShadowPreview(receiverImg, casterImg *image.NRGBA, artifact *ShadowArtifact, lightShift [2]float64) (*image.NRGBA, error) {
	if receiverImg == nil || receiverImg.Bounds().Empty() {
		return nil, errors.New("castshadow: receiver image is nil or empty")
	}
	if artifact == nil || artifact.Image == nil || artifact.Image.Bounds().Empty() {
		return nil, errors.New("castshadow: shadow artifact image is nil or empty")
	}

	rb := receiverImg.Bounds()
	w, h := rb.Dx(), rb.Dy()
	out := image.NewNRGBA(image.Rect(0, 0, w, h))

	rule := artifact.Rule.Normalized()
	dx, dy := ShadowOffset(rule, lightShift)
	opacity := clamp01(rule.Opacity)

	shadowImg := artifact.Image
	sb := shadowImg.Bounds()
	sw, sh := sb.Dx(), sb.Dy()

	// Align shadow origin to caster's canvas origin (defaulting to SourceBounds or receiver origin).
	casterOriginX := rb.Min.X
	casterOriginY := rb.Min.Y
	if casterImg != nil && !casterImg.Bounds().Empty() {
		casterOriginX = casterImg.Bounds().Min.X
		casterOriginY = casterImg.Bounds().Min.Y
	} else if !artifact.SourceBounds.Empty() {
		casterOriginX = artifact.SourceBounds.Min.X
		casterOriginY = artifact.SourceBounds.Min.Y
	}

	tintR := float64(rule.ShadowColor.R) / 255.0
	tintG := float64(rule.ShadowColor.G) / 255.0
	tintB := float64(rule.ShadowColor.B) / 255.0

	for y := 0; y < h; y++ {
		canvasY := rb.Min.Y + y
		recRow := y * receiverImg.Stride
		outRow := y * out.Stride

		for x := 0; x < w; x++ {
			canvasX := rb.Min.X + x
			recOff := recRow + x*4
			rA := float64(receiverImg.Pix[recOff+3]) / 255.0

			var dstR, dstG, dstB, dstA float64
			if rA > 0 {
				dstR = float64(receiverImg.Pix[recOff+0]) / 255.0
				dstG = float64(receiverImg.Pix[recOff+1]) / 255.0
				dstB = float64(receiverImg.Pix[recOff+2]) / 255.0
				dstA = rA

				// Sample shifted cast shadow strictly inside receiver mask (rA > 0).
				sx := (float64(canvasX) - dx) - float64(casterOriginX) + float64(artifact.PadLeft)
				sy := (float64(canvasY) - dy) - float64(casterOriginY) + float64(artifact.PadTop)
				sR, sG, sB, sA := sampleShadowBilinear(shadowImg, sw, sh, sx, sy, tintR, tintG, tintB)
				effA := clamp01(sA * opacity)
				if effA > 0 {
					// Multiply blend clipped source-atop onto receiver:
					// receiver alpha stays strictly unchanged (0 bleed outside receiver).
					dstR *= 1.0 - effA + effA*sR
					dstG *= 1.0 - effA + effA*sG
					dstB *= 1.0 - effA + effA*sB
				}
			}

			// Composite caster on top using exact straight-alpha source-over.
			if casterImg != nil {
				cb := casterImg.Bounds()
				if canvasX >= cb.Min.X && canvasX < cb.Max.X && canvasY >= cb.Min.Y && canvasY < cb.Max.Y {
					cOff := (canvasY-cb.Min.Y)*casterImg.Stride + (canvasX-cb.Min.X)*4
					cA := float64(casterImg.Pix[cOff+3]) / 255.0
					if cA > 0 {
						cR := float64(casterImg.Pix[cOff+0]) / 255.0
						cG := float64(casterImg.Pix[cOff+1]) / 255.0
						cB := float64(casterImg.Pix[cOff+2]) / 255.0
						newA := cA + dstA*(1.0-cA)
						if newA > 0 {
							invA := 1.0 / newA
							dstR = (cR*cA + dstR*dstA*(1.0-cA)) * invA
							dstG = (cG*cA + dstG*dstA*(1.0-cA)) * invA
							dstB = (cB*cA + dstB*dstA*(1.0-cA)) * invA
							dstA = newA
						}
					}
				}
			}

			outOff := outRow + x*4
			a8 := uint8(math.Round(clamp01(dstA) * 255.0))
			if a8 == 0 {
				continue
			}
			out.Pix[outOff+0] = uint8(math.Round(clamp01(dstR) * 255.0))
			out.Pix[outOff+1] = uint8(math.Round(clamp01(dstG) * 255.0))
			out.Pix[outOff+2] = uint8(math.Round(clamp01(dstB) * 255.0))
			out.Pix[outOff+3] = a8
		}
	}

	return out, nil
}

// sampleShadowBilinear samples straight-alpha shadow color and alpha with
// zero-outside-bounds extension and premultiplied-alpha RGB weighting so
// transparent border texels never introduce dark fringes.
func sampleShadowBilinear(img *image.NRGBA, w, h int, sx, sy, fallbackR, fallbackG, fallbackB float64) (r, g, b, a float64) {
	if sx <= -1 || sy <= -1 || sx >= float64(w) || sy >= float64(h) {
		return fallbackR, fallbackG, fallbackB, 0
	}
	x0 := int(math.Floor(sx))
	y0 := int(math.Floor(sy))
	fx := sx - float64(x0)
	fy := sy - float64(y0)

	var sumA, sumRA, sumGA, sumBA float64
	sample := func(px, py int, weight float64) {
		if weight <= 0 || px < 0 || py < 0 || px >= w || py >= h {
			return
		}
		off := py*img.Stride + px*4
		pa := float64(img.Pix[off+3]) / 255.0
		if pa <= 0 {
			return
		}
		wa := weight * pa
		sumA += wa
		sumRA += wa * (float64(img.Pix[off+0]) / 255.0)
		sumGA += wa * (float64(img.Pix[off+1]) / 255.0)
		sumBA += wa * (float64(img.Pix[off+2]) / 255.0)
	}

	sample(x0, y0, (1-fx)*(1-fy))
	sample(x0+1, y0, fx*(1-fy))
	sample(x0, y0+1, (1-fx)*fy)
	sample(x0+1, y0+1, fx*fy)

	if sumA <= 0 {
		return fallbackR, fallbackG, fallbackB, 0
	}
	inv := 1.0 / sumA
	return clamp01(sumRA * inv), clamp01(sumGA * inv), clamp01(sumBA * inv), clamp01(sumA)
}

func clamp01(v float64) float64 {
	if v <= 0 || math.IsNaN(v) {
		return 0
	}
	if v >= 1 {
		return 1
	}
	return v
}
