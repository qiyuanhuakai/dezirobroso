package pet

import (
	"image"
	"math"
)

// Swing turns a rendered frame about the point the pointer grabbed, like a
// body hanging from the cursor. Hosts keep rendering the model at its own
// size and draw that frame into a larger surface through Draw, which leaves
// room for the body to swing without being clipped by the window edge.
type Swing struct {
	Angle, velocity float64
	// Pivot is the grabbed point in surface pixels. Origin is where the
	// unrotated frame sits inside the surface.
	Pivot, Origin image.Point
}

// MaxSwing bounds the resting angle of a carried body.
const MaxSwing = .42

// Pad returns the transparent border a surface needs around a frame so a
// full swing stays inside it.
func Pad(size image.Point) image.Point { return image.Point{X: size.X / 2, Y: size.Y / 2} }

// Step advances the pendulum. VX is the horizontal pointer velocity in frame
// widths per second: the body trails the pointer and overshoots when it
// stops. A released body settles quickly so the landing reads as a landing.
func (s *Swing) Step(dt, vx float64, held bool) {
	target := 0.
	frequency, damping := 12., .75
	if held {
		target = max(-MaxSwing, min(MaxSwing, vx*.55))
		frequency, damping = 8.5, .2
	}
	for remaining := min(.1, dt); remaining > 0; remaining -= 1. / 240 {
		h := min(remaining, 1./240)
		s.velocity += (frequency*frequency*(target-s.Angle) - 2*damping*frequency*s.velocity) * h
		s.Angle += s.velocity * h
	}
	s.Angle = max(-.6, min(.6, s.Angle))
}

// Settled reports whether the body hangs straight and still again.
func (s *Swing) Settled() bool { return math.Abs(s.Angle) < .004 && math.Abs(s.velocity) < .02 }

// Unproject maps a surface pixel back to the frame the model was rendered in.
func (s *Swing) Unproject(x, y int) (int, int) {
	sin, cos := math.Sincos(s.Angle)
	dx, dy := float64(x)-float64(s.Pivot.X), float64(y)-float64(s.Pivot.Y)
	return int(math.Round(cos*dx + sin*dy + float64(s.Pivot.X-s.Origin.X))),
		int(math.Round(-sin*dx + cos*dy + float64(s.Pivot.Y-s.Origin.Y)))
}

// Draw rotates src into dst about the pivot with bilinear sampling of the
// premultiplied pixels. A settled swing copies the frame unchanged.
func (s *Swing) Draw(dst, src *image.RGBA) {
	if s.Settled() && dst.Rect == src.Rect {
		copy(dst.Pix, src.Pix)
		return
	}
	sin, cos := math.Sincos(s.Angle)
	px, py := float64(s.Pivot.X), float64(s.Pivot.Y)
	ox, oy := float64(s.Pivot.X-s.Origin.X), float64(s.Pivot.Y-s.Origin.Y)
	sw, sh := src.Rect.Dx(), src.Rect.Dy()
	for y := dst.Rect.Min.Y; y < dst.Rect.Max.Y; y++ {
		dy := float64(y) + .5 - py
		row := dst.Pix[(y-dst.Rect.Min.Y)*dst.Stride : (y-dst.Rect.Min.Y+1)*dst.Stride]
		for x := dst.Rect.Min.X; x < dst.Rect.Max.X; x++ {
			dx := float64(x) + .5 - px
			sx := cos*dx + sin*dy + ox - .5
			sy := -sin*dx + cos*dy + oy - .5
			o := (x - dst.Rect.Min.X) * 4
			if sx < -1 || sy < -1 || sx > float64(sw) || sy > float64(sh) {
				clear(row[o : o+4])
				continue
			}
			x0, y0 := int(math.Floor(sx)), int(math.Floor(sy))
			fx, fy := sx-float64(x0), sy-float64(y0)
			var acc [4]float64
			for j := range 2 {
				yy := y0 + j
				if yy < 0 || yy >= sh {
					continue
				}
				wy := fy
				if j == 0 {
					wy = 1 - fy
				}
				for i := range 2 {
					xx := x0 + i
					if xx < 0 || xx >= sw {
						continue
					}
					wx := fx
					if i == 0 {
						wx = 1 - fx
					}
					w := wx * wy
					k := (yy*sw + xx) * 4
					acc[0] += w * float64(src.Pix[k])
					acc[1] += w * float64(src.Pix[k+1])
					acc[2] += w * float64(src.Pix[k+2])
					acc[3] += w * float64(src.Pix[k+3])
				}
			}
			for c := range 4 {
				row[o+c] = uint8(min(255, acc[c]+.5))
			}
		}
	}
}
