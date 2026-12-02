package pilot

import (
	"fmt"
	"image"
	"image/color"
)

// ReferenceSwatch records exact, aligned matches to a reference RGB sample.
type ReferenceSwatch struct {
	RGB                                    color.NRGBA
	ReferenceMatches, DraftMatches, Shared int
	Overlay                                *image.NRGBA
}

func CompareReferenceSwatch(reference, draft *image.NRGBA, area image.Rectangle, at image.Point,
	tolerance uint8, storedRGB bool) (ReferenceSwatch, error) {
	if reference == nil || draft == nil || reference.Bounds() != draft.Bounds() || !area.In(reference.Bounds()) || !at.In(area) {
		return ReferenceSwatch{}, fmt.Errorf("swatch area and sample must fit both aligned images")
	}
	pixel := func(p color.NRGBA) color.NRGBA {
		if storedRGB {
			p.A = 255
			return p
		}
		return compositeReferencePixel(p)
	}
	result := ReferenceSwatch{
		RGB:     pixel(reference.NRGBAAt(at.X, at.Y)),
		Overlay: image.NewNRGBA(image.Rectangle{Max: area.Size()}),
	}
	for y := area.Min.Y; y < area.Max.Y; y++ {
		for x := area.Min.X; x < area.Max.X; x++ {
			r := swatchMatch(pixel(reference.NRGBAAt(x, y)), result.RGB, int(tolerance))
			d := swatchMatch(pixel(draft.NRGBAAt(x, y)), result.RGB, int(tolerance))
			if r {
				result.ReferenceMatches++
			}
			if d {
				result.DraftMatches++
			}
			switch {
			case r && d:
				result.Shared++
			case r:
				result.Overlay.SetNRGBA(x-area.Min.X, y-area.Min.Y, color.NRGBA{R: 49, G: 219, B: 202, A: 255})
			case d:
				result.Overlay.SetNRGBA(x-area.Min.X, y-area.Min.Y, color.NRGBA{R: 255, G: 83, B: 123, A: 255})
			}
		}
	}
	return result, nil
}

func swatchMatch(p, q color.NRGBA, tolerance int) bool {
	r, g, b := int(p.R)-int(q.R), int(p.G)-int(q.G), int(p.B)-int(q.B)
	return max(r, -r, g, -g, b, -b) <= tolerance
}
