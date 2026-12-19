package pixel

import (
	"image"
	"image/color"
	"math"
	"math/rand/v2"
)

// CreekSize is the output resolution of the creek camera plates.
var CreekSize = Pt{640, 360}

// CreekStone is an elliptical stepping stone (X, Y, RX, RY) in world coordinates.
type CreekStone struct {
	X, Y, RX, RY float64
}

// CreekStones matches STONES in peach_story_creek.py.
var CreekStones = []CreekStone{
	{274.5, 117.5, 5.5, 2.6},
	{280.5, 146.7, 10.3, 3.4},
	{299.0, 150.0, 7.7, 3.2},
	{318.4, 151.0, 10.4, 4.0},
	{340.7, 150.5, 9.2, 3.6},
	{347.2, 174.4, 6.4, 3.4},
}

// Camera describes a viewport (Left, Top, Zoom) in world coordinates.
type Camera struct {
	Left, Top, Zoom float64
}

// CreekCenter returns the world X coordinate of the creek centerline at y.
func CreekCenter(y float64) float64 {
	return 235 + (y-92)*1.53 + 7.0*math.Sin((y-88)/13.0)
}

// CreekWidth returns the half-width of the creek at y.
func CreekWidth(y float64) float64 {
	d := y - 94
	if d < 0 {
		d = 0
	}
	return 11.5 + d*0.29 + 1.6*math.Sin(y*0.27)
}

// InsideWater reports whether (x, y) is inside flowing water (not bank or stone).
func InsideWater(x, y float64) bool {
	if y < 92 || math.Abs(x-CreekCenter(y)) > CreekWidth(y)-1 {
		return false
	}
	for _, s := range CreekStones {
		dx := (x - s.X) / s.RX
		dy := (y - s.Y) / s.RY
		if dx*dx+dy*dy <= 1.05 {
			return false
		}
	}
	return true
}

// Projector maps world coordinates to screen pixel coordinates for camera.
func Projector(cam Camera) func(x, y float64) Pt {
	return func(x, y float64) Pt {
		return Pt{
			X: int(math.Round((x - cam.Left) * 2 * cam.Zoom)),
			Y: int(math.Round((y - cam.Top) * 2 * cam.Zoom)),
		}
	}
}

func strokeProjected(img *image.NRGBA, pts []PtF, toScreen func(float64, float64) Pt, c color.NRGBA, thickness int) {
	out := make([]Pt, len(pts))
	for i, p := range pts {
		out[i] = toScreen(p.X, p.Y)
	}
	DrawLine(img, out, c, thickness)
}

func drawSlab(img *image.NRGBA, toScreen func(float64, float64) Pt, shape CreekStone, detail int, tint color.NRGBA, index int) {
	x, y, rx, ry := shape.X, shape.Y, shape.RX, shape.RY
	profiles := [3][]PtF{
		{{-1, .14}, {-.81, -.56}, {-.34, -.86}, {.20, -.96}, {.70, -.67}, {1, -.12}, {.83, .46}, {.45, .85}, {-.37, .92}, {-.85, .58}},
		{{-1, .19}, {-.90, -.27}, {-.48, -.89}, {.11, -1}, {.47, -.81}, {.89, -.55}, {1, .14}, {.60, .68}, {-.17, .88}, {-.83, .63}},
		{{-1, -.07}, {-.75, -.72}, {-.43, -.92}, {.32, -.78}, {.78, -.61}, {1, .03}, {.72, .75}, {.17, 1}, {-.35, .85}, {-.77, .53}},
	}
	edge := profiles[index%3]
	mapEdge := func(fn func(u, v float64) (float64, float64)) []Pt {
		out := make([]Pt, len(edge))
		for i, p := range edge {
			px, py := fn(p.X, p.Y)
			out[i] = toScreen(px, py)
		}
		return out
	}
	FillPolygon(img, mapEdge(func(u, v float64) (float64, float64) {
		return x + u*rx*1.09 + 1, y + v*ry + 1.35
	}), MustHex("#58878c"))
	for _, layer := range []struct {
		dy float64
		c  string
	}{{0.8, "#547c83"}, {0, "#7c7080"}} {
		dy := layer.dy
		FillPolygon(img, mapEdge(func(u, v float64) (float64, float64) {
			return x + u*rx, y + v*ry + dy
		}), MustHex(layer.c))
	}
	FillPolygon(img, mapEdge(func(u, v float64) (float64, float64) {
		return x + u*rx*0.94, y + (v*0.74-0.27)*ry
	}), tint)
	topHex := "#d1c2bb"
	if index%3 == 2 {
		topHex = "#bcb3b4"
	}
	mapLocal := func(pts []PtF) []Pt {
		out := make([]Pt, len(pts))
		for i, p := range pts {
			out[i] = toScreen(x+p.X*rx, y+p.Y*ry)
		}
		return out
	}
	FillPolygon(img, mapLocal([]PtF{{-.72, -.22}, {-.25, -.67}, {.33, -.66}, {.51, -.23}, {.21, -.05}, {-.12, .18}, {-.49, .05}}), MustHex(topHex))
	FillPolygon(img, mapLocal([]PtF{{-.55, .19}, {-.18, -.08}, {.04, .21}, {.53, .13}, {.73, .35}, {.28, .55}, {-.34, .52}}), MustHex("#a99aa0"))

	strokeProjected(img, []PtF{{x - rx*.77, y - ry*.30}, {x - rx*.45, y - ry*.66}, {x + rx*.24, y - ry*.72}, {x + rx*.62, y - ry*.50}}, toScreen, MustHex("#ded4bf"), detail)
	strokeProjected(img, []PtF{{x - rx*.7, y + ry*.40}, {x - rx*.34, y + ry*.50}, {x + rx*.1, y + ry*.37}}, toScreen, MustHex("#a995a1"), detail)
	strokeProjected(img, []PtF{{x + rx*.28, y - ry*.02}, {x + rx*.49, y + ry*.01}, {x + rx*.72, y - ry*.11}}, toScreen, MustHex("#c2babc"), detail)
	strokeProjected(img, []PtF{{x - rx*.22, y + ry*.72}, {x + rx*.21, y + ry*.82}, {x + rx*.57, y + ry*.54}}, toScreen, MustHex("#655e72"), detail)
	if index%2 == 0 {
		strokeProjected(img, []PtF{{x - rx*.52, y + ry*.27}, {x - rx*.33, y + ry*.26}, {x - rx*.22, y + ry*.15}}, toScreen, MustHex("#88997e"), detail)
	}
	strokeProjected(img, []PtF{{x - rx*.88, y + ry*.62}, {x - rx*.78, y + ry*.86}, {x - rx*.44, y + ry*1.09}}, toScreen, MustHex("#aacfc5"), detail)
	strokeProjected(img, []PtF{{x + rx*.10, y + ry*1.27}, {x + rx*.63, y + ry*1.07}, {x + rx*.94, y + ry*.63}}, toScreen, MustHex("#c0dbca"), detail)
}

func randRange(rng *rand.Rand, lo, hi float64) float64 {
	return lo + rng.Float64()*(hi-lo)
}

// ShorelinePlate paints the creek banks, riverbed, stepping stones and vegetation for camera.
func ShorelinePlate(cam Camera, close bool) *image.NRGBA {
	plate := NewRGBA(CreekSize.X, CreekSize.Y)
	type lawnPatch struct {
		cx, cy, rx, ry, tilt, weight float64
	}
	var patches []lawnPatch
	if close {
		prng := rand.New(rand.NewPCG(209, 0))
		choices := [4]float64{-1, -0.55, 0.73, 1}
		patches = make([]lawnPatch, 26)
		for i := range patches {
			patches[i] = lawnPatch{
				cx:     randRange(prng, 245, 367),
				cy:     randRange(prng, 93, 160),
				rx:     randRange(prng, 1.5, 10),
				ry:     randRange(prng, 1, 5),
				tilt:   randRange(prng, -1.4, 0.8),
				weight: choices[prng.IntN(4)],
			}
		}
	}

	cGrass := MustHex("#a6b98d")
	cSoil := MustHex("#b4b892")
	cLawnHi := MustHex("#afc094")
	cLawnLo := MustHex("#9fb58a")
	cLawnSpec := MustHex("#c9c69b")
	cMarg0 := MustHex("#a2a37f")
	cMarg1 := MustHex("#bea98b")
	cMarg2 := MustHex("#7f9486")
	cMargSpeck := MustHex("#d8c5a2")
	cWBase := MustHex("#8cb8b9")
	cWHi := MustHex("#92bec0")
	cWLo := MustHex("#79acb4")
	cWDeep := MustHex("#6a99ae")
	cWBank := MustHex("#a8c4b4")
	cWEdge := MustHex("#b9d2bc")
	cWGrain := MustHex("#a1bec0")
	cWGlint := MustHex("#c3cab6")

	invScale := 1.0 / (2 * cam.Zoom)
	for yy := 0; yy < CreekSize.Y; yy++ {
		y := float64(yy)*invScale + cam.Top
		cy := CreekCenter(y)
		wy := CreekWidth(y)
		sin45 := 0.13 * math.Sin(y*0.45)
		sin71 := 0.10 * math.Sin(y*0.71)
		fy := int(math.Floor(y * 9))
		for xx := 0; xx < CreekSize.X; xx++ {
			x := float64(xx)*invScale + cam.Left
			normal := (x - cy) / wy
			lat := math.Abs(normal)
			h := int(math.Floor(x*11))*73241 + fy*17299
			grain := (h ^ (h >> 5)) % 97
			if grain < 0 {
				grain += 97
			}
			var c color.NRGBA
			if close {
				c = cGrass
				soil := lat < 1.5+sin45+sin71
				if soil {
					c = cSoil
				} else {
					var lawn float64
					for _, p := range patches {
						tilted := x - p.cx + (y-p.cy)*p.tilt
						d := (tilted/p.rx)*(tilted/p.rx) + ((y-p.cy)/p.ry)*((y-p.cy)/p.ry)
						if d < 1 {
							lawn += (1 - d) * p.weight
						}
					}
					if lawn > 0.30 {
						c = cLawnHi
					} else if lawn < -0.32 {
						c = cLawnLo
					}
					if lat >= 1.32 && grain == 7 && lawn > 0.44 {
						c = cLawnSpec
					}
				}
			}
			if y > 92 && lat < 1.27 {
				c = cMarg0
				if lat < 1.12 {
					c = cMarg1
				}
				if lat < 1.045 {
					c = cMarg2
				}
				if lat >= 1 && grain < 13 {
					c = cMargSpeck
				}
			}
			if y > 92 && lat < 1.0 {
				c = cWBase
				ribbons := math.Sin(y*0.35+normal*6+math.Sin(y*0.2)) + math.Sin(y*0.73+normal*9)*0.44
				if ribbons > 0.57 {
					c = cWHi
				}
				if ribbons < -0.48 {
					c = cWLo
				}
				if ribbons < -0.85 && lat < 0.64 {
					c = cWDeep
				}
				if lat > 0.69 {
					c = cWBank
				}
				if lat > 0.88 && grain < 46 {
					c = cWEdge
				}
				if lat < 0.84 && grain < 2 {
					c = cWGrain
				}
				if lat > 0.4 && grain == 4 {
					c = cWGlint
				}
			}
			if c.A != 0 {
				SetPoint(plate, xx, yy, c)
			}
		}
	}

	project := Projector(cam)
	sharp := int(cam.Zoom / 2)
	if sharp < 1 {
		sharp = 1
	}
	rnd := rand.New(rand.NewPCG(72, 0))
	gravelColors := []string{"#9c8f7f", "#d3c2a1", "#bab194", "#808e7d", "#c0b39a"}
	for i := 0; i < 80; i++ {
		sy := randRange(rnd, 94, 186)
		sign := 1.0
		if rnd.IntN(2) == 0 {
			sign = -1.0
		}
		ratio := sign * randRange(rnd, 0.98, 1.22)
		sx := CreekCenter(sy) + ratio*CreekWidth(sy)
		dw := randRange(rnd, 0.18, 1.45)
		dh := randRange(rnd, 0.2, 0.6)
		poly := []Pt{
			project(sx-dw, sy),
			project(sx-dw*0.45, sy-dh),
			project(sx+dw*0.65, sy-dh),
			project(sx+dw, sy+dh),
			project(sx, sy+dh*1.55),
		}
		FillPolygon(plate, poly, MustHex(gravelColors[rnd.IntN(len(gravelColors))]))
	}
	stoneTints := []string{"#b6abac", "#c2b5b2", "#a99fa9"}
	for i, stone := range CreekStones {
		drawSlab(plate, project, stone, sharp, MustHex(stoneTints[i%3]), i)
	}
	reedColors := []string{"#678475", "#759883", "#91aa79", "#b0b477"}
	for i, y0 := range []float64{101, 106, 114, 125, 132, 143, 156, 169, 175, 183} {
		for _, side := range []float64{-1, 1} {
			if side < 0 && (i == 4 || i == 5) {
				continue
			}
			x0 := CreekCenter(y0) + side*(1.15*CreekWidth(y0)+2)
			for j := 0; j < 4; j++ {
				dx := (float64(j) - 1.4) * 0.9
				h := float64(2 + (j*3+i)%7)
				sx, sy := x0+dx, y0+float64(j)*0.35
				strokeProjected(plate, []PtF{{sx, sy}, {sx + dx*0.55, sy - h*0.61}, {sx + dx, sy - h}},
					project, MustHex(reedColors[(j+i)%4]), sharp)
				if j == 2 {
					p := project(sx+dx, sy-h)
					SetPoint(plate, p.X, p.Y, MustHex("#e3cf9a"))
				}
			}
		}
	}
	bushColors := []string{"#718f77", "#8b9f72", "#a8aa74"}
	for i, y0 := range []float64{105, 116, 127, 136, 149, 159, 170} {
		for _, side := range []float64{-1, 1} {
			x0 := CreekCenter(y0) + side*(1.45*CreekWidth(y0)+2)
			FillPolygon(plate, []Pt{
				project(x0-2.4, y0),
				project(x0-1.8, y0-1.1),
				project(x0+0.3, y0-1.9),
				project(x0+2.9, y0-1.6),
				project(x0+3.3, y0-0.3),
				project(x0+1.8, y0+0.6),
			}, MustHex("#94a77b"))
			for stem := 0; stem < 3; stem++ {
				sx := x0 + float64(stem-1)*1.35
				tip := PtF{sx + float64(stem-1)*0.45, y0 - 2.2 - float64((stem+i)%3)*0.75}
				strokeProjected(plate, []PtF{{sx, y0}, tip}, project, MustHex(bushColors[stem]), sharp)
				if (i+stem)%3 == 0 {
					dx := 0.45
					if cam.Zoom > 1 {
						dx = 0.25
					}
					tl := project(tip.X-dx, tip.Y-dx)
					br := project(tip.X+dx, tip.Y+dx)
					FillEllipse(plate, tl.X, tl.Y, br.X, br.Y, MustHex("#eed7a4"), nil)
				}
			}
		}
	}
	return plate
}

// Surface draws recurring current highlights along the creek for tick.
func Surface(cam Camera, tick int) *image.NRGBA {
	img := NewRGBA(CreekSize.X, CreekSize.Y)
	project := Projector(cam)
	sharp := int(cam.Zoom / 2)
	if sharp < 1 {
		sharp = 1
	}
	rnd := rand.New(rand.NewPCG(218, 0))
	colors := []string{"#d1e5cb", "#b2d5cb", "#c3dfd5", "#9ccdd4", "#e9eed5"}
	for i := 0; i < 52; i++ {
		y := 94 + math.Mod(rnd.Float64()*92+float64(tick)*0.33, 92)
		offset := randRange(rnd, -0.86, 0.86)
		length := randRange(rnd, 0.9, 4.2)
		x := CreekCenter(y) + offset*CreekWidth(y)
		if y < 96 || !InsideWater(x, y) {
			continue
		}
		dx := length * 0.87
		if InsideWater(x+dx, y+length*0.42) {
			strokeProjected(img, []PtF{
				{x, y},
				{x + dx*0.57, y + length*0.15},
				{x + dx, y + length*0.42},
			}, project, MustHex(colors[i%5]), sharp)
		}
	}
	return img
}

// Ripple draws the drifting seed's wake and fading entry rings.
func Ripple(cam Camera, loc PtF, tAfterSplash float64, detail bool) *image.NRGBA {
	img := NewRGBA(CreekSize.X, CreekSize.Y)
	project := Projector(cam)
	size := 1.65
	thick := 1
	if detail {
		size = 1.2
		thick = 2
	}
	for _, w := range []struct {
		ds float64
		c  string
	}{{0, "#d6ead0"}, {0.78, "#baded6"}} {
		strokeProjected(img, []PtF{
			{loc.X - 2.2*size - w.ds, loc.Y - 0.30},
			{loc.X - 0.81, loc.Y + 0.69 + w.ds*0.27},
			{loc.X + 0.90, loc.Y + 0.50 + w.ds*0.32},
		}, project, MustHex(w.c), thick)
	}
	if tAfterSplash < 0.57 {
		r := 0.7 + 6.0*tAfterSplash
		tl := project(loc.X-r, loc.Y-r*0.29)
		br := project(loc.X+r, loc.Y+r*0.29)
		if br.X > tl.X && br.Y > tl.Y {
			DrawArc(img, tl.X, tl.Y, br.X, br.Y, 11, 173, MustHex("#e4eacf"))
		}
		if tAfterSplash < 0.27 {
			for i, dx := range []float64{-2, -1, 1, 2} {
				p := project(loc.X+dx*(1+2*tAfterSplash), loc.Y-0.5-float64(i)*0.31-2*tAfterSplash)
				SetPoint(img, p.X, p.Y, MustHex("#f5efce"))
			}
		}
	}
	return img
}

// GeneratePeachStoryCreek renders preview creek plates and overlays into outDir.
func GeneratePeachStoryCreek(outDir string) error {
	wide := Camera{121, 0, 1}
	closeCam := Camera{254, 94, 3}
	if err := SavePNG(outDir+"/creek-wide.png", ShorelinePlate(wide, false)); err != nil {
		return err
	}
	if err := SavePNG(outDir+"/creek-close.png", ShorelinePlate(closeCam, true)); err != nil {
		return err
	}
	if err := SavePNG(outDir+"/creek-surface.png", Surface(wide, 0)); err != nil {
		return err
	}
	if err := SavePNG(outDir+"/creek-ripple.png", Ripple(closeCam, PtF{291.5, 134.0}, 0.1, true)); err != nil {
		return err
	}
	return nil
}
