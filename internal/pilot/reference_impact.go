package pilot

import (
	"context"
	"fmt"
	"image"
	"image/color"
)

// ReferenceEditImpact describes RGB error over pixels whose rendered RGBA changed.
type ReferenceEditImpact struct {
	Lower, Higher, Equal int
	HigherBounds         image.Rectangle
	beforeSum, afterSum  int64
}

type ReferenceEditReview struct {
	Composite, StoredRGB               ReferenceEditImpact
	CompositeOverlay, StoredRGBOverlay *image.NRGBA
}

func (i ReferenceEditImpact) MeanErrors() (before, after float64) {
	channels := float64(i.Lower+i.Higher+i.Equal) * 3
	if channels == 0 {
		return 0, 0
	}
	return float64(i.beforeSum) / channels, float64(i.afterSum) / channels
}

// MeasureReferenceEdit compares renders in document coordinates. Area must
// contain the entire edit footprint. The two results use the same policies as
// analyze_reference.py: #a18b92 compositing and stored RGB, respectively.
func MeasureReferenceEdit(ctx context.Context, reference, before, after *image.NRGBA, area image.Rectangle) (composite, storedRGB ReferenceEditImpact, err error) {
	return measureReferenceEdit(ctx, reference, before, after, area, image.Point{}, nil, nil)
}

// BuildReferenceEditReview adds transparent, crop-aligned error markers for both RGB policies.
func BuildReferenceEditReview(ctx context.Context, reference, before, after *image.NRGBA, area, crop image.Rectangle) (ReferenceEditReview, error) {
	if !area.In(crop) || !crop.In(before.Bounds()) {
		return ReferenceEditReview{}, fmt.Errorf("reference review crop must contain the edit footprint and fit the document")
	}
	bounds := image.Rectangle{Max: crop.Size()}
	result := ReferenceEditReview{CompositeOverlay: image.NewNRGBA(bounds), StoredRGBOverlay: image.NewNRGBA(bounds)}
	var err error
	result.Composite, result.StoredRGB, err = measureReferenceEdit(ctx, reference, before, after, area, crop.Min,
		result.CompositeOverlay, result.StoredRGBOverlay)
	if err != nil {
		return ReferenceEditReview{}, err
	}
	return result, nil
}

func measureReferenceEdit(ctx context.Context, reference, before, after *image.NRGBA, area image.Rectangle,
	origin image.Point, compositeOverlay, storedOverlay *image.NRGBA) (composite, storedRGB ReferenceEditImpact, err error) {
	bounds := before.Bounds()
	if reference.Bounds() != bounds || after.Bounds() != bounds || !area.In(bounds) {
		return composite, storedRGB, fmt.Errorf("reference and edit renders must share document bounds")
	}
	for y := area.Min.Y; y < area.Max.Y; y++ {
		if err := ctx.Err(); err != nil {
			return ReferenceEditImpact{}, ReferenceEditImpact{}, err
		}
		for x := area.Min.X; x < area.Max.X; x++ {
			p, q := before.NRGBAAt(x, y), after.NRGBAAt(x, y)
			if p == q {
				continue
			}
			r := reference.NRGBAAt(x, y)
			storedMark := storedRGB.add(x, y, rgbError(r, p), rgbError(r, q))
			bg := compositeReferencePixel(r)
			compositeMark := composite.add(x, y, rgbError(bg, compositeReferencePixel(p)), rgbError(bg, compositeReferencePixel(q)))
			if storedOverlay != nil {
				storedOverlay.SetNRGBA(x-origin.X, y-origin.Y, storedMark)
				compositeOverlay.SetNRGBA(x-origin.X, y-origin.Y, compositeMark)
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return ReferenceEditImpact{}, ReferenceEditImpact{}, err
	}
	return composite, storedRGB, nil
}

func (i *ReferenceEditImpact) add(x, y, before, after int) color.NRGBA {
	i.beforeSum += int64(before)
	i.afterSum += int64(after)
	switch {
	case after < before:
		i.Lower++
		return color.NRGBA{R: 49, G: 219, B: 202, A: 255}
	case after > before:
		i.Higher++
		i.HigherBounds = i.HigherBounds.Union(image.Rect(x, y, x+1, y+1))
		return color.NRGBA{R: 255, G: 83, B: 123, A: 255}
	default:
		i.Equal++
		return color.NRGBA{}
	}
}

func rgbError(p, q color.NRGBA) int {
	r := int(p.R) - int(q.R)
	g := int(p.G) - int(q.G)
	b := int(p.B) - int(q.B)
	return max(r, -r) + max(g, -g) + max(b, -b)
}

func compositeReferencePixel(p color.NRGBA) color.NRGBA {
	// One source over an opaque sRGB background, rounded to the nearest byte.
	a, inverse := uint32(p.A), 255-uint32(p.A)
	return color.NRGBA{
		R: byte((uint32(p.R)*a + 161*inverse + 127) / 255),
		G: byte((uint32(p.G)*a + 139*inverse + 127) / 255),
		B: byte((uint32(p.B)*a + 146*inverse + 127) / 255),
		A: 255,
	}
}
