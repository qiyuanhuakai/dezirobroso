package pilot

import (
	"fmt"
	"image"
	"image/color"
)

// PixelFrameDifference describes two one-based source frames on their native pixel grid.
type PixelFrameDifference struct {
	Reference int     `json:"reference_frame"`
	Current   int     `json:"current_frame"`
	Added     int     `json:"added_pixels"`
	Removed   int     `json:"removed_pixels"`
	Changed   int     `json:"changed_color_or_opacity_pixels"`
	Bounds    *[4]int `json:"changed_bounds_xyxy,omitempty"`
}

func (d PixelFrameDifference) Total() int { return d.Added + d.Removed + d.Changed }

// CompareFrames overlays changes on an independent copy of the current composited frame.
func (p *PixelAnimation) CompareFrames(reference, current int) (*image.NRGBA, PixelFrameDifference, error) {
	if min(reference, current) < 1 || max(reference, current) > len(p.Frames) {
		return nil, PixelFrameDifference{}, fmt.Errorf("请选择 1–%d 内的原稿帧。", len(p.Frames))
	}
	before, overlay := p.FrameImage(reference-1), p.FrameImage(current-1)
	report := PixelFrameDifference{Reference: reference, Current: current}
	var changed image.Rectangle
	for y := range p.Size.Y {
		for x := range p.Size.X {
			old, shown := before.NRGBAAt(x, y), overlay.NRGBAAt(x, y)
			if old == shown || old.A == 0 && shown.A == 0 {
				continue
			}
			changed = changed.Union(image.Rect(x, y, x+1, y+1))
			switch {
			case old.A == 0:
				report.Added++
				shown = tintFramePixel(shown, color.NRGBA{R: 107, G: 231, B: 187}, 142)
			case shown.A == 0:
				report.Removed++
				shown = tintFramePixel(old, color.NRGBA{R: 249, G: 129, B: 157}, 191)
				shown.A = byte((int(old.A)*192 + 127) / 255)
			default:
				report.Changed++
				// Keep small colour shifts readable without obscuring larger movements.
				strength := 12 + min(166, pixelChangeMagnitude(old, shown)*3)
				shown = tintFramePixel(shown, color.NRGBA{R: 255, G: 208, B: 113}, strength)
			}
			overlay.SetNRGBA(x, y, shown)
		}
	}
	if !changed.Empty() {
		report.Bounds = &[4]int{changed.Min.X, changed.Min.Y, changed.Max.X, changed.Max.Y}
	}
	return overlay, report, nil
}

func pixelChangeMagnitude(old, current color.NRGBA) int {
	alpha := int(old.A) - int(current.A)
	difference := func(a, b byte) int {
		value := int(a)*int(old.A) - int(b)*int(current.A)
		return (max(value, -value) + 127) / 255
	}
	return max(alpha, -alpha, difference(old.R, current.R), difference(old.G, current.G), difference(old.B, current.B))
}

func tintFramePixel(pixel, tint color.NRGBA, strength int) color.NRGBA {
	channel := func(value, overlay byte) byte {
		return byte((int(value)*(255-strength) + int(overlay)*strength + 127) / 255)
	}
	return color.NRGBA{R: channel(pixel.R, tint.R), G: channel(pixel.G, tint.G),
		B: channel(pixel.B, tint.B), A: pixel.A}
}
