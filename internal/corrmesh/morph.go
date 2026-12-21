package corrmesh

import (
	"errors"
	"fmt"
	"image"
	"math"
)

// EvalViewMorph linearly interpolates vertex positions between pair.SrcVerts
// (at t == 0) and pair.DstVerts (at t == 1). t is clamped to [0, 1].
func EvalViewMorph(pair *CorrespondentMesh, t float64) ([][2]float64, error) {
	if pair == nil {
		return nil, errors.New("corrmesh: pair is nil")
	}
	n := len(pair.SrcVerts)
	if n == 0 {
		return nil, errors.New("corrmesh: pair has no vertices")
	}
	if len(pair.DstVerts) != n {
		return nil, fmt.Errorf("corrmesh: SrcVerts length %d != DstVerts length %d", n, len(pair.DstVerts))
	}
	if math.IsNaN(t) || math.IsInf(t, 0) {
		return nil, fmt.Errorf("corrmesh: t must be finite, got %v", t)
	}
	if t <= 0 {
		return clonePts(pair.SrcVerts), nil
	}
	if t >= 1 {
		return clonePts(pair.DstVerts), nil
	}

	oneMinusT := 1.0 - t
	out := make([][2]float64, n)
	for i := 0; i < n; i++ {
		s := pair.SrcVerts[i]
		d := pair.DstVerts[i]
		out[i] = [2]float64{
			oneMinusT*s[0] + t*d[0],
			oneMinusT*s[1] + t*d[1],
		}
	}
	return out, nil
}

// RenderViewMorphPreview renders a crack-free straight-alpha NRGBA preview frame
// at morph parameter t in [0, 1] by piecewise-affine rasterization of the
// isomorphic triangle mesh, sampling srcImg via SrcUVs and dstImg via DstUVs
// and cross-blending in premultiplied RGBA space.
func RenderViewMorphPreview(
	srcImg, dstImg *image.NRGBA,
	pair *CorrespondentMesh,
	t float64,
	outW, outH int,
) (*image.NRGBA, error) {
	if srcImg == nil || srcImg.Bounds().Empty() {
		return nil, errors.New("corrmesh: srcImg is empty")
	}
	if dstImg == nil || dstImg.Bounds().Empty() {
		return nil, errors.New("corrmesh: dstImg is empty")
	}
	if pair == nil {
		return nil, errors.New("corrmesh: pair is nil")
	}
	if outW <= 0 || outH <= 0 {
		return nil, fmt.Errorf("corrmesh: invalid output dimensions %dx%d", outW, outH)
	}
	n := len(pair.SrcVerts)
	if len(pair.SrcUVs) != n || len(pair.DstUVs) != n {
		return nil, fmt.Errorf("corrmesh: UV arrays must match vertex count %d (got src=%d, dst=%d)", n, len(pair.SrcUVs), len(pair.DstUVs))
	}

	verts, err := EvalViewMorph(pair, t)
	if err != nil {
		return nil, err
	}
	ct := clamp01(t)
	oneMinusT := 1.0 - ct

	// Compute uniform aspect-preserving transform from mesh space to [0, outW] x [0, outH].
	sx, sy, offX, offY := computePreviewTransform(srcImg.Bounds(), dstImg.Bounds(), pair, outW, outH)

	screenVerts := make([][2]float64, n)
	for i, v := range verts {
		screenVerts[i] = [2]float64{v[0]*sx + offX, v[1]*sy + offY}
	}

	out := image.NewNRGBA(image.Rect(0, 0, outW, outH))
	// Track best barycentric margin per pixel so shared triangle edges never leave
	// cracks and interior pixels always win without double-blending seams.
	bestMargin := make([]float64, outW*outH)
	for i := range bestMargin {
		bestMargin[i] = -1e9
	}

	const edgeEps = -1e-4

	for _, tri := range pair.Tris {
		ia, ib, ic := tri[0], tri[1], tri[2]
		if ia < 0 || ia >= n || ib < 0 || ib >= n || ic < 0 || ic >= n {
			continue
		}
		pa, pb, pc := screenVerts[ia], screenVerts[ib], screenVerts[ic]
		denom := (pb[0]-pa[0])*(pc[1]-pa[1]) - (pb[1]-pa[1])*(pc[0]-pa[0])
		if math.Abs(denom) <= 1e-10 {
			continue
		}
		invDenom := 1.0 / denom

		minX := int(math.Floor(min(pa[0], min(pb[0], pc[0]))))
		maxX := int(math.Ceil(max(pa[0], max(pb[0], pc[0]))))
		minY := int(math.Floor(min(pa[1], min(pb[1], pc[1]))))
		maxY := int(math.Ceil(max(pa[1], max(pb[1], pc[1]))))
		if minX < 0 {
			minX = 0
		}
		if minY < 0 {
			minY = 0
		}
		if maxX >= outW {
			maxX = outW - 1
		}
		if maxY >= outH {
			maxY = outH - 1
		}

		sUVa, sUVb, sUVc := pair.SrcUVs[ia], pair.SrcUVs[ib], pair.SrcUVs[ic]
		dUVa, dUVb, dUVc := pair.DstUVs[ia], pair.DstUVs[ib], pair.DstUVs[ic]

		for y := minY; y <= maxY; y++ {
			py := float64(y) + 0.5
			rowIdx := y * outW
			for x := minX; x <= maxX; x++ {
				px := float64(x) + 0.5

				w1 := ((px-pa[0])*(pc[1]-pa[1]) - (pc[0]-pa[0])*(py-pa[1])) * invDenom
				w2 := ((pb[0]-pa[0])*(py-pa[1]) - (px-pa[0])*(pb[1]-pa[1])) * invDenom
				w0 := 1.0 - w1 - w2

				margin := min(w0, min(w1, w2))
				if margin < edgeEps {
					continue
				}
				pIdx := rowIdx + x
				if margin <= bestMargin[pIdx] {
					continue
				}
				bestMargin[pIdx] = margin

				// Clamp tiny negative edge epsilons and renormalize before UV interpolation.
				cw0, cw1, cw2 := max(0.0, w0), max(0.0, w1), max(0.0, w2)
				sum := cw0 + cw1 + cw2
				if sum > 0 {
					cw0 /= sum
					cw1 /= sum
					cw2 /= sum
				}

				su := cw0*sUVa[0] + cw1*sUVb[0] + cw2*sUVc[0]
				sv := cw0*sUVa[1] + cw1*sUVb[1] + cw2*sUVc[1]
				du := cw0*dUVa[0] + cw1*dUVb[0] + cw2*dUVc[0]
				dv := cw0*dUVa[1] + cw1*dUVb[1] + cw2*dUVc[1]

				sr, sg, sb, sa := sampleBilinearPremul(srcImg, su, sv)
				dr, dg, db, da := sampleBilinearPremul(dstImg, du, dv)

				paOut := oneMinusT*sa + ct*da
				off := out.PixOffset(x, y)
				if paOut <= 1e-6 {
					out.Pix[off+0] = 0
					out.Pix[off+1] = 0
					out.Pix[off+2] = 0
					out.Pix[off+3] = 0
					continue
				}
				prOut := oneMinusT*sr + ct*dr
				pgOut := oneMinusT*sg + ct*dg
				pbOut := oneMinusT*sb + ct*db

				out.Pix[off+0] = clampByte((prOut / paOut) * 255.0)
				out.Pix[off+1] = clampByte((pgOut / paOut) * 255.0)
				out.Pix[off+2] = clampByte((pbOut / paOut) * 255.0)
				out.Pix[off+3] = clampByte(paOut * 255.0)
			}
		}
	}

	return out, nil
}

func computePreviewTransform(srcRect, dstRect image.Rectangle, pair *CorrespondentMesh, outW, outH int) (sx, sy, offX, offY float64) {
	uMinX := min(pair.SrcBounds[0], pair.DstBounds[0])
	uMinY := min(pair.SrcBounds[1], pair.DstBounds[1])
	uMaxX := max(pair.SrcBounds[2], pair.DstBounds[2])
	uMaxY := max(pair.SrcBounds[3], pair.DstBounds[3])

	refW := float64(max(srcRect.Dx(), dstRect.Dx()))
	refH := float64(max(srcRect.Dy(), dstRect.Dy()))

	var minX, minY, maxX, maxY float64
	if uMinX >= -1e-6 && uMinY >= -1e-6 && uMaxX <= refW+1e-6 && uMaxY <= refH+1e-6 {
		// Preserve native image framing so t=0 and t=1 align 1:1 with source/target pixels.
		minX, minY, maxX, maxY = 0, 0, refW, refH
	} else {
		minX, minY, maxX, maxY = uMinX, uMinY, uMaxX, uMaxY
	}

	spanW := maxX - minX
	spanH := maxY - minY
	if spanW < 1e-9 {
		spanW = 1
	}
	if spanH < 1e-9 {
		spanH = 1
	}
	scale := min(float64(outW)/spanW, float64(outH)/spanH)
	offX = 0.5*(float64(outW)-spanW*scale) - minX*scale
	offY = 0.5*(float64(outH)-spanH*scale) - minY*scale
	return scale, scale, offX, offY
}

// sampleBilinearPremul bilinearly samples an NRGBA image at normalized UV in
// [0, 1]^2 and returns premultiplied (r*a, g*a, b*a, a) in [0, 1].
func sampleBilinearPremul(img *image.NRGBA, u, v float64) (r, g, b, a float64) {
	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if w <= 0 || h <= 0 {
		return 0, 0, 0, 0
	}

	fx := clampFloat(u*float64(w)-0.5, 0, float64(w-1))
	fy := clampFloat(v*float64(h)-0.5, 0, float64(h-1))

	x0 := int(math.Floor(fx))
	y0 := int(math.Floor(fy))
	x1 := x0 + 1
	y1 := y0 + 1
	if x1 >= w {
		x1 = w - 1
	}
	if y1 >= h {
		y1 = h - 1
	}

	tx := fx - float64(x0)
	ty := fy - float64(y0)
	w00 := (1 - tx) * (1 - ty)
	w10 := tx * (1 - ty)
	w01 := (1 - tx) * ty
	w11 := tx * ty

	load := func(x, y int) (pr, pg, pb, pa float64) {
		off := img.PixOffset(bounds.Min.X+x, bounds.Min.Y+y)
		pa = float64(img.Pix[off+3]) / 255.0
		pr = (float64(img.Pix[off+0]) / 255.0) * pa
		pg = (float64(img.Pix[off+1]) / 255.0) * pa
		pb = (float64(img.Pix[off+2]) / 255.0) * pa
		return pr, pg, pb, pa
	}

	r00, g00, b00, a00 := load(x0, y0)
	r10, g10, b10, a10 := load(x1, y0)
	r01, g01, b01, a01 := load(x0, y1)
	r11, g11, b11, a11 := load(x1, y1)

	r = w00*r00 + w10*r10 + w01*r01 + w11*r11
	g = w00*g00 + w10*g10 + w01*g01 + w11*g11
	b = w00*b00 + w10*b10 + w01*b01 + w11*b11
	a = w00*a00 + w10*a10 + w01*a01 + w11*a11
	return r, g, b, a
}

func clampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func clampByte(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(math.Round(v))
}
