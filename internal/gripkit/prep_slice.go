package gripkit

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"sort"
	"strings"
)

// SliceMode selects the anatomical layer-slicing strategy for a painted prop-holding illustration.
type SliceMode string

const (
	SliceGamepadBack     SliceMode = "gamepad_back"
	SliceMicFront        SliceMode = "mic_front"
	SliceSwordThumbFront SliceMode = "sword_thumb_front"
)

// SliceOptions configures border-seeded background removal and PropRig sandwich slicing.
type SliceOptions struct {
	Mode            SliceMode   `json:"mode"`
	BgTolerance     float64     `json:"bg_tolerance,omitempty"`
	InpaintExpandPx int         `json:"inpaint_expand_px,omitempty"`
	CleanPropImage  image.Image `json:"-"`
}

// SliceMetrics reports pixel counts and reconstruction fidelity for a sliced PropRig kit.
type SliceMetrics struct {
	Mode              SliceMode `json:"mode"`
	Width             int       `json:"width"`
	Height            int       `json:"height"`
	CutoutPixels      int       `json:"cutout_pixels"`
	HandBackPixels    int       `json:"hand_back_pixels"`
	PropBodyPixels    int       `json:"prop_body_pixels"`
	HandFrontPixels   int       `json:"hand_front_pixels"`
	HandFrontLPixels  int       `json:"hand_front_l_pixels,omitempty"`
	HandFrontRPixels  int       `json:"hand_front_r_pixels,omitempty"`
	ReconstructionMAE float64   `json:"reconstruction_mae"`
}

// SlicedPropKit holds transparent PNG-ready sandwich layers for Inochi2D PropRig import.
type SlicedPropKit struct {
	Cutout          *image.NRGBA `json:"-"`
	HandBack        *image.NRGBA `json:"-"`
	PropBody        *image.NRGBA `json:"-"`
	HandFront       *image.NRGBA `json:"-"`
	HandFrontL      *image.NRGBA `json:"-"`
	HandFrontR      *image.NRGBA `json:"-"`
	CompositeVerify *image.NRGBA `json:"-"`
	Metrics         SliceMetrics `json:"metrics"`
}

func toNRGBA(img image.Image) *image.NRGBA {
	if n, ok := img.(*image.NRGBA); ok {
		cp := image.NewNRGBA(n.Bounds())
		copy(cp.Pix, n.Pix)
		return cp
	}
	b := img.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), img, b.Min, draw.Src)
	return dst
}

func colorDist(r1, g1, b1, r2, g2, b2 float64) float64 {
	dr := r1 - r2
	dg := g1 - g2
	db := b1 - b2
	return math.Sqrt(dr*dr + dg*dg + db*db)
}

func sampleBorderBgColor(src *image.NRGBA) (float64, float64, float64) {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	pts := [][2]int{
		{2, 2}, {w - 3, 2}, {2, h - 3}, {w - 3, h - 3},
		{w / 2, 2}, {w / 2, h - 3}, {2, h / 2}, {w - 3, h / 2},
	}
	var sr, sg, sb float64
	n := 0.0
	for _, p := range pts {
		x, y := p[0], p[1]
		if x < 0 {
			x = 0
		}
		if y < 0 {
			y = 0
		}
		if x >= w {
			x = w - 1
		}
		if y >= h {
			y = h - 1
		}
		c := src.NRGBAAt(x, y)
		sr += float64(c.R)
		sg += float64(c.G)
		sb += float64(c.B)
		n++
	}
	if n == 0 {
		return 248, 244, 242
	}
	return sr / n, sg / n, sb / n
}

// RemoveFlatBackground strips an exterior flat backdrop using a 4-connected BFS
// seeded ONLY from the image border, preserving enclosed interior light colors
// (such as a white gamepad shell) and bright warm skin rim-highlights, with soft
// alpha fringe decontamination.
func RemoveFlatBackground(img image.Image, tolerance float64) *image.NRGBA {
	if tolerance <= 0 {
		tolerance = 15.0
	}
	src := toNRGBA(img)
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return src
	}
	bgR, bgG, bgB := sampleBorderBgColor(src)

	isBg := make([]bool, w*h)
	queue := make([]int, 0, w*2+h*2)
	push := func(x, y int) {
		idx := y*w + x
		if isBg[idx] {
			return
		}
		c := src.NRGBAAt(x, y)
		if c.A >= 32 && (isWarmPeachSkin(c) || isWarmSkinRimHighlight(c)) {
			return
		}
		if c.A < 8 || colorDist(float64(c.R), float64(c.G), float64(c.B), bgR, bgG, bgB) <= tolerance {
			isBg[idx] = true
			queue = append(queue, idx)
		}
	}

	for x := 0; x < w; x++ {
		push(x, 0)
		push(x, h-1)
	}
	for y := 0; y < h; y++ {
		push(0, y)
		push(w-1, y)
	}

	for head := 0; head < len(queue); head++ {
		idx := queue[head]
		x := idx % w
		y := idx / w
		if x > 0 {
			push(x-1, y)
		}
		if x+1 < w {
			push(x+1, y)
		}
		if y > 0 {
			push(x, y-1)
		}
		if y+1 < h {
			push(x, y+1)
		}
	}

	// Zero out background pixels.
	for i, bg := range isBg {
		if bg {
			off := i * 4
			src.Pix[off] = 0
			src.Pix[off+1] = 0
			src.Pix[off+2] = 0
			src.Pix[off+3] = 0
		}
	}

	// Soft 2px anti-alias fringe decontamination along the flood boundary to kill cream halos.
	softTol := tolerance * 1.9
	for pass := 0; pass < 2; pass++ {
		updates := make([]struct {
			idx int
			a   uint8
		}, 0)
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				idx := y*w + x
				if isBg[idx] {
					continue
				}
				touchesBg := (x > 0 && isBg[idx-1]) || (x+1 < w && isBg[idx+1]) ||
					(y > 0 && isBg[idx-w]) || (y+1 < h && isBg[idx+w])
				if !touchesBg {
					continue
				}
				c := src.NRGBAAt(x, y)
				if c.A == 0 {
					continue
				}
				dist := colorDist(float64(c.R), float64(c.G), float64(c.B), bgR, bgG, bgB)
				if dist < softTol {
					t := (dist - tolerance) / (softTol - tolerance)
					if t < 0 {
						t = 0
					}
					if t > 1 {
						t = 1
					}
					newA := uint8(math.Round(float64(c.A) * t))
					updates = append(updates, struct {
						idx int
						a   uint8
					}{idx, newA})
				}
			}
		}
		for _, u := range updates {
			src.Pix[u.idx*4+3] = u.a
			if u.a == 0 {
				isBg[u.idx] = true
			}
		}
	}

	return src
}

// isWarmSkinRimHighlight detects bright warm anime skin highlights (e.g. forearm
// rim lights and upper-edge pinky highlights) while strictly rejecting cream
// backdrops (R-G <= 7, R-B <= 11), neutral white/silver (R-B < 16), cool pink
// props (G-B < 0), and gold trim (G-B >= 26).
func isWarmSkinRimHighlight(c color.NRGBA) bool {
	if c.A < 32 {
		return false
	}
	r := int(c.R)
	g := int(c.G)
	b := int(c.B)
	rg := r - g
	gb := g - b
	rb := r - b
	return r >= 232 && g >= 216 && b >= 204 && r > g && g > b &&
		rg >= 10 && rg <= 56 && gb >= 4 && gb <= 24 && rb >= 16 && rb <= 68
}

// isWarmPeachSkin detects anime warm peach skin, rosy skin shadow, and warm rim
// highlight pixels while cleanly rejecting cool pink props (G-B < 0), neutral
// white/silver (R-B < 16), and gold/peach triggers/crossguards (G-B >= 26 or R-B >= 66).
func isWarmPeachSkin(c color.NRGBA) bool {
	if c.A < 32 {
		return false
	}
	r := int(c.R)
	g := int(c.G)
	b := int(c.B)
	rg := r - g
	gb := g - b
	rb := r - b
	// Bright warm-peach skin & cel shadow tones calibrated to Shen Hongxue's palette.
	if r >= 185 && g >= 145 && b >= 130 && r > g && g > b {
		if rg >= 16 && rg <= 56 && gb >= 2 && gb <= 24 && rb >= 22 && rb <= 68 {
			return true
		}
	}
	return isWarmSkinRimHighlight(c)
}

func lumaOf(c color.NRGBA) float64 {
	return 0.299*float64(c.R) + 0.587*float64(c.G) + 0.114*float64(c.B)
}

// dilateIntoOutline expands mask by radius pixels ONLY into adjacent dark outline pixels
// (luma < 185) so hands keep crisp dusty-rose-brown ink borders without eating white/pink props.
func dilateIntoOutline(mask []bool, src *image.NRGBA, w, h, radius int) []bool {
	out := make([]bool, len(mask))
	copy(out, mask)
	for pass := 0; pass < radius; pass++ {
		next := make([]bool, len(out))
		copy(next, out)
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				idx := y*w + x
				if out[idx] {
					continue
				}
				c := src.NRGBAAt(x, y)
				if c.A < 24 || lumaOf(c) >= 188 {
					continue
				}
				// Must be adjacent to an already-masked pixel and warmer/darker than pure cool prop fill.
				adj := (x > 0 && out[idx-1]) || (x+1 < w && out[idx+1]) ||
					(y > 0 && out[idx-w]) || (y+1 < h && out[idx+w])
				if adj {
					next[idx] = true
				}
			}
		}
		out = next
	}
	return out
}

// fillSmallHoles closes tiny enclosed gaps (e.g. fingernail highlights or subtle blush marks)
// inside a boolean skin mask so fingers never develop pinholes.
func fillSmallHoles(mask []bool, fg []bool, w, h, maxHoleArea int) []bool {
	out := make([]bool, len(mask))
	copy(out, mask)
	visited := make([]bool, w*h)
	for i := 0; i < w*h; i++ {
		if out[i] || visited[i] || !fg[i] {
			continue
		}
		comp := []int{i}
		visited[i] = true
		touchesOutside := false
		for head := 0; head < len(comp); head++ {
			idx := comp[head]
			x := idx % w
			y := idx / w
			if x == 0 || x == w-1 || y == 0 || y == h-1 {
				touchesOutside = true
			}
			for _, nb := range [4][2]int{{x - 1, y}, {x + 1, y}, {x, y - 1}, {x, y + 1}} {
				nx, ny := nb[0], nb[1]
				if nx < 0 || nx >= w || ny < 0 || ny >= h {
					continue
				}
				nIdx := ny*w + nx
				if !fg[nIdx] {
					touchesOutside = true
					continue
				}
				if !out[nIdx] && !visited[nIdx] {
					visited[nIdx] = true
					comp = append(comp, nIdx)
				}
			}
		}
		if !touchesOutside && len(comp) <= maxHoleArea {
			for _, idx := range comp {
				out[idx] = true
			}
		}
	}
	return out
}

// removeTinySpecks clears isolated disconnected mask islands smaller than minArea.
func removeTinySpecks(mask []bool, w, h, minArea int) []bool {
	out := make([]bool, len(mask))
	copy(out, mask)
	visited := make([]bool, w*h)
	for i := 0; i < w*h; i++ {
		if !out[i] || visited[i] {
			continue
		}
		comp := []int{i}
		visited[i] = true
		for head := 0; head < len(comp); head++ {
			idx := comp[head]
			x := idx % w
			y := idx / w
			for _, nb := range [4][2]int{{x - 1, y}, {x + 1, y}, {x, y - 1}, {x, y + 1}} {
				nx, ny := nb[0], nb[1]
				if nx < 0 || nx >= w || ny < 0 || ny >= h {
					continue
				}
				nIdx := ny*w + nx
				if out[nIdx] && !visited[nIdx] {
					visited[nIdx] = true
					comp = append(comp, nIdx)
				}
			}
		}
		if len(comp) < minArea {
			for _, idx := range comp {
				out[idx] = false
			}
		}
	}
	return out
}

// diffuseInteriorBleed propagates clean interior fill colors (validSeed) across
// optional locked outline borders and into target occluded pixels, writing ONLY to
// dst at pixels where target[idx] && !locked[idx]. This preserves crisp original ink
// outlines in dst while preventing dark-brown outline smudging in under-bleeds.
func diffuseInteriorBleed(dst *image.NRGBA, validSeed, locked, target []bool, w, h, maxDist int) {
	n := w * h
	filled := make([]bool, n)
	buf := make([]color.NRGBA, n)
	hasSeed := false
	for i := 0; i < n; i++ {
		if validSeed[i] {
			c := dst.NRGBAAt(i%w, i/w)
			if c.A > 16 {
				filled[i] = true
				buf[i] = c
				hasSeed = true
			}
		}
	}
	if !hasSeed {
		return
	}
	for pass := 0; pass < maxDist; pass++ {
		type pxWrite struct {
			idx int
			c   color.NRGBA
		}
		var writes []pxWrite
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				idx := y*w + x
				if filled[idx] || (!target[idx] && !locked[idx]) {
					continue
				}
				var sr, sg, sb, sa float64
				cnt := 0.0
				for dy := -1; dy <= 1; dy++ {
					ny := y + dy
					if ny < 0 || ny >= h {
						continue
					}
					for dx := -1; dx <= 1; dx++ {
						if dx == 0 && dy == 0 {
							continue
						}
						nx := x + dx
						if nx < 0 || nx >= w {
							continue
						}
						nIdx := ny*w + nx
						if filled[nIdx] {
							c := buf[nIdx]
							sr += float64(c.R)
							sg += float64(c.G)
							sb += float64(c.B)
							sa += float64(c.A)
							cnt++
						}
					}
				}
				if cnt > 0 {
					writes = append(writes, pxWrite{
						idx: idx,
						c: color.NRGBA{
							R: uint8(math.Round(sr / cnt)),
							G: uint8(math.Round(sg / cnt)),
							B: uint8(math.Round(sb / cnt)),
							A: uint8(math.Round(sa / cnt)),
						},
					})
				}
			}
		}
		if len(writes) == 0 {
			break
		}
		for _, wr := range writes {
			filled[wr.idx] = true
			buf[wr.idx] = wr.c
			if target[wr.idx] && !locked[wr.idx] {
				off := wr.idx * 4
				dst.Pix[off] = wr.c.R
				dst.Pix[off+1] = wr.c.G
				dst.Pix[off+2] = wr.c.B
				dst.Pix[off+3] = wr.c.A
			}
		}
	}
}

func buildSkinInteriorSeed(src *image.NRGBA, skinMask []bool, w, h int) []bool {
	seed := make([]bool, w*h)
	cnt := 0
	for i := 0; i < w*h; i++ {
		if !skinMask[i] {
			continue
		}
		c := src.NRGBAAt(i%w, i/w)
		if isWarmPeachSkin(c) && lumaOf(c) >= 212 {
			seed[i] = true
			cnt++
		}
	}
	if cnt == 0 {
		for i := 0; i < w*h; i++ {
			if !skinMask[i] {
				continue
			}
			c := src.NRGBAAt(i%w, i/w)
			if isWarmPeachSkin(c) && lumaOf(c) >= 180 {
				seed[i] = true
				cnt++
			}
		}
	}
	if cnt == 0 {
		copy(seed, skinMask)
	}
	return seed
}

func smoothTargetOnly(img *image.NRGBA, target, locked []bool, w, h, passes int) {
	for p := 0; p < passes; p++ {
		cp := make([]byte, len(img.Pix))
		copy(cp, img.Pix)
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				idx := y*w + x
				if !target[idx] || locked[idx] {
					continue
				}
				var sr, sg, sb, sa float64
				cnt := 0.0
				for dy := -2; dy <= 2; dy++ {
					ny := y + dy
					if ny < 0 || ny >= h {
						continue
					}
					for dx := -2; dx <= 2; dx++ {
						nx := x + dx
						if nx < 0 || nx >= w {
							continue
						}
						nIdx := ny*w + nx
						if !target[nIdx] && !locked[nIdx] {
							continue
						}
						if locked[nIdx] {
							continue
						}
						off := nIdx * 4
						a := float64(cp[off+3])
						if a > 16 {
							sr += float64(cp[off])
							sg += float64(cp[off+1])
							sb += float64(cp[off+2])
							sa += a
							cnt++
						}
					}
				}
				if cnt > 0 {
					off := idx * 4
					img.Pix[off] = uint8(math.Round(sr / cnt))
					img.Pix[off+1] = uint8(math.Round(sg / cnt))
					img.Pix[off+2] = uint8(math.Round(sb / cnt))
					img.Pix[off+3] = uint8(math.Round(sa / cnt))
				}
			}
		}
	}
}

func buildPropInteriorSeed(src *image.NRGBA, propMask, skinMask []bool, w, h int) []bool {
	// Mark pixels within 3px of skinMask so dark ink strokes bordering fingers are excluded.
	nearSkin := make([]bool, w*h)
	copy(nearSkin, skinMask)
	for pass := 0; pass < 3; pass++ {
		next := make([]bool, w*h)
		copy(next, nearSkin)
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				idx := y*w + x
				if next[idx] {
					continue
				}
				if (x > 0 && nearSkin[idx-1]) || (x+1 < w && nearSkin[idx+1]) ||
					(y > 0 && nearSkin[idx-w]) || (y+1 < h && nearSkin[idx+w]) {
					next[idx] = true
				}
			}
		}
		nearSkin = next
	}
	seed := make([]bool, w*h)
	cnt := 0
	for i := 0; i < w*h; i++ {
		if !propMask[i] {
			continue
		}
		c := src.NRGBAAt(i%w, i/w)
		if nearSkin[i] && lumaOf(c) < 155 {
			continue
		}
		seed[i] = true
		cnt++
	}
	if cnt == 0 {
		copy(seed, propMask)
	}
	return seed
}

func dilateMaskN(mask []bool, w, h, radius int) []bool {
	out := make([]bool, len(mask))
	copy(out, mask)
	for pass := 0; pass < radius; pass++ {
		next := make([]bool, len(out))
		copy(next, out)
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				idx := y*w + x
				if out[idx] {
					continue
				}
				if (x > 0 && out[idx-1]) || (x+1 < w && out[idx+1]) ||
					(y > 0 && out[idx-w]) || (y+1 < h && out[idx+w]) {
					next[idx] = true
				}
			}
		}
		out = next
	}
	return out
}

type pt2 struct{ x, y int }

func cross2(o, a, b pt2) int64 {
	return int64(a.x-o.x)*int64(b.y-o.y) - int64(a.y-o.y)*int64(b.x-o.x)
}

func convexHullPoints(pts []pt2) []pt2 {
	if len(pts) <= 2 {
		return pts
	}
	cp := make([]pt2, len(pts))
	copy(cp, pts)
	sort.Slice(cp, func(i, j int) bool {
		if cp[i].x != cp[j].x {
			return cp[i].x < cp[j].x
		}
		return cp[i].y < cp[j].y
	})
	var lower []pt2
	for _, p := range cp {
		for len(lower) >= 2 && cross2(lower[len(lower)-2], lower[len(lower)-1], p) <= 0 {
			lower = lower[:len(lower)-1]
		}
		lower = append(lower, p)
	}
	var upper []pt2
	for i := len(cp) - 1; i >= 0; i-- {
		p := cp[i]
		for len(upper) >= 2 && cross2(upper[len(upper)-2], upper[len(upper)-1], p) <= 0 {
			upper = upper[:len(upper)-1]
		}
		upper = append(upper, p)
	}
	return append(lower[:len(lower)-1], upper[:len(upper)-1]...)
}

func pointInConvexPoly(poly []pt2, x, y int) bool {
	if len(poly) < 3 {
		return false
	}
	p := pt2{x, y}
	for i := 0; i < len(poly); i++ {
		a := poly[i]
		b := poly[(i+1)%len(poly)]
		if cross2(a, b, p) < 0 {
			return false
		}
	}
	return true
}

func medianInt(vals []int) int {
	if len(vals) == 0 {
		return -1
	}
	cp := make([]int, len(vals))
	copy(cp, vals)
	sort.Ints(cp)
	return cp[len(cp)/2]
}

func countNonZeroAlpha(img *image.NRGBA) int {
	n := 0
	for i := 3; i < len(img.Pix); i += 4 {
		if img.Pix[i] > 16 {
			n++
		}
	}
	return n
}

func computeReconstructionMAE(ref, got *image.NRGBA) float64 {
	if len(ref.Pix) != len(got.Pix) || len(ref.Pix) == 0 {
		return 255
	}
	var sum float64
	for i := 0; i < len(ref.Pix); i++ {
		sum += math.Abs(float64(ref.Pix[i]) - float64(got.Pix[i]))
	}
	return math.Round(sum/float64(len(ref.Pix))*1000) / 1000
}

// SlicePropHandKit cuts a painted anime prop-holding illustration into clean transparent
// Inochi2D PropRig sandwich layers (hand_back / prop_body / hand_front [+ L/R split])
// with border-seeded background removal and occluded under-bleed diffusion.
func SlicePropHandKit(painted image.Image, opts SliceOptions) (*SlicedPropKit, error) {
	if painted == nil {
		return nil, errors.New("gripkit: SlicePropHandKit requires non-nil image")
	}
	mode := SliceMode(strings.ToLower(strings.TrimSpace(string(opts.Mode))))
	if mode != SliceGamepadBack && mode != SliceMicFront && mode != SliceSwordThumbFront {
		return nil, fmt.Errorf("gripkit: unsupported slice mode %q (expected gamepad_back|mic_front|sword_thumb_front)", opts.Mode)
	}
	if opts.BgTolerance <= 0 {
		opts.BgTolerance = 15.0
	}
	if opts.InpaintExpandPx <= 0 {
		opts.InpaintExpandPx = 14
	}

	cutout := RemoveFlatBackground(painted, opts.BgTolerance)
	b := cutout.Bounds()
	w, h := b.Dx(), b.Dy()
	fg := make([]bool, w*h)
	rawSkin := make([]bool, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			idx := y*w + x
			c := cutout.NRGBAAt(x, y)
			if c.A > 16 {
				fg[idx] = true
				if isWarmPeachSkin(c) {
					rawSkin[idx] = true
				}
			}
		}
	}

	// Clean skin mask: remove tiny warm specks on props, close tiny fingernail/blush holes,
	// then expand into adjacent crisp dark-brown ink outlines (radius 7 covers 1024-1152px strokes).
	skinClean := removeTinySpecks(rawSkin, w, h, 350)
	skinClean = fillSmallHoles(skinClean, fg, w, h, 900)
	skinMask := dilateIntoOutline(skinClean, cutout, w, h, 7)

	// Recompute propMask and drop tiny orphaned outline specks left between skin & bg.
	propMask := make([]bool, w*h)
	for i := 0; i < w*h; i++ {
		if fg[i] && !skinMask[i] {
			propMask[i] = true
		}
	}
	propMask = removeTinySpecks(propMask, w, h, 350)
	// Ensure any dropped outline speck attached to skin stays with skin rather than vanishing.
	for i := 0; i < w*h; i++ {
		if fg[i] && !propMask[i] && !skinMask[i] {
			skinMask[i] = true
		}
	}

	handBack := image.NewNRGBA(image.Rect(0, 0, w, h))
	propBody := image.NewNRGBA(image.Rect(0, 0, w, h))
	handFront := image.NewNRGBA(image.Rect(0, 0, w, h))
	var handFrontL, handFrontR *image.NRGBA
	if mode == SliceGamepadBack {
		handFrontL = image.NewNRGBA(image.Rect(0, 0, w, h))
		handFrontR = image.NewNRGBA(image.Rect(0, 0, w, h))
	}

	copyPx := func(dst *image.NRGBA, idx int) {
		off := idx * 4
		dst.Pix[off] = cutout.Pix[off]
		dst.Pix[off+1] = cutout.Pix[off+1]
		dst.Pix[off+2] = cutout.Pix[off+2]
		dst.Pix[off+3] = cutout.Pix[off+3]
	}

	for i := 0; i < w*h; i++ {
		if propMask[i] {
			copyPx(propBody, i)
		}
	}

	propInteriorSeed := buildPropInteriorSeed(cutout, propMask, skinMask, w, h)

	switch mode {
	case SliceGamepadBack:
		cleanSkin := removeTinySpecks(skinMask, w, h, 600)
		// In case a small speck dropped out of cleanSkin, keep its outline locked out of bleed.
		midX := w / 2
		palmFillTarget := dilateMaskN(cleanSkin, w, h, 6)
		for i := 0; i < w*h; i++ {
			palmFillTarget[i] = palmFillTarget[i] && propMask[i] && !cleanSkin[i]
		}

		// Copy cleanSkin into handBack (original crisp outlines locked intact).
		for i := 0; i < w*h; i++ {
			if cleanSkin[i] {
				copyPx(handBack, i)
			}
		}

		// Per half: bridge the occluded semicircular palm behind the pink grip handle using
		// the convex hull of lower-hand skin points intersected with propMask (zero leak outside).
		// Also detect the concave palm bite to keep hand_front cleanly limited to upper fingers.
		biteCutY := [2]int{-1, -1}
		for side := 0; side < 2; side++ {
			x0, x1 := 0, midX
			if side == 1 {
				x0, x1 = midX, w
			}
			minY, maxY := h, -1
			halfMinX, halfMaxX := w, -1
			for y := 0; y < h; y++ {
				for x := x0; x < x1; x++ {
					if cleanSkin[y*w+x] {
						if y < minY {
							minY = y
						}
						if y > maxY {
							maxY = y
						}
						if x < halfMinX {
							halfMinX = x
						}
						if x > halfMaxX {
							halfMaxX = x
						}
					}
				}
			}
			if maxY < minY {
				continue
			}
			handH := float64(maxY - minY + 1)
			handW := float64(halfMaxX - halfMinX + 1)

			// Gather lower-hand skin points (>= 45% down) for convex hull palm bridging.
			hullYStart := minY + int(0.45*handH)
			var lowerPts []pt2
			var hMinX, hMaxX, hMaxY int = x1, x0, hullYStart
			for y := hullYStart; y <= maxY; y++ {
				rowFirst, rowLast := -1, -1
				for x := x0; x < x1; x++ {
					if cleanSkin[y*w+x] {
						if rowFirst < 0 {
							rowFirst = x
						}
						rowLast = x
					}
				}
				if rowFirst >= 0 {
					lowerPts = append(lowerPts, pt2{rowFirst, y})
					if rowLast != rowFirst {
						lowerPts = append(lowerPts, pt2{rowLast, y})
					}
					if rowFirst < hMinX {
						hMinX = rowFirst
					}
					if rowLast > hMaxX {
						hMaxX = rowLast
					}
					if y > hMaxY {
						hMaxY = y
					}
				}
			}
			hull := convexHullPoints(lowerPts)
			if len(hull) >= 3 {
				for y := hullYStart; y <= hMaxY; y++ {
					for x := hMinX; x <= hMaxX; x++ {
						idx := y*w + x
						if propMask[idx] && !cleanSkin[idx] && pointInConvexPoly(hull, x, y) {
							palmFillTarget[idx] = true
						}
					}
				}
			}

			// Detect concave palm bite where pinky inward reach drops sharply inward (>= 25% of hand width).
			bandStart := minY + int(0.48*handH)
			bandEnd := minY + int(0.72*handH)
			if bandEnd > maxY {
				bandEnd = maxY
			}
			innerX := make([]int, h)
			for y := range innerX {
				innerX[y] = -1
			}
			for y := bandStart; y <= maxY; y++ {
				if side == 0 {
					for x := x1 - 1; x >= x0; x-- {
						if cleanSkin[y*w+x] {
							innerX[y] = x
							break
						}
					}
				} else {
					for x := x0; x < x1; x++ {
						if cleanSkin[y*w+x] {
							innerX[y] = x
							break
						}
					}
				}
			}
			pinkyReachY := -1
			pinkyMaxReach := -1
			for y := bandStart; y <= bandEnd; y++ {
				ix := innerX[y]
				if ix < 0 {
					continue
				}
				reach := ix - halfMinX
				if side == 1 {
					reach = halfMaxX - ix
				}
				if reach > pinkyMaxReach {
					pinkyMaxReach = reach
					pinkyReachY = y
				}
			}
			if pinkyReachY >= 0 && pinkyMaxReach > 0 {
				dropThreshold := 0.25 * handW
				for y := pinkyReachY; y <= bandEnd+int(0.08*handH) && y <= maxY; y++ {
					ix := innerX[y]
					if ix < 0 {
						continue
					}
					reach := ix - halfMinX
					if side == 1 {
						reach = halfMaxX - ix
					}
					if float64(pinkyMaxReach-reach) >= dropThreshold {
						biteCutY[side] = y
						break
					}
				}
			}
		}

		// Populate handFront / handFrontL / handFrontR with smooth 8px blend at biteCutY.
		touchesProp := func(x, y int) bool {
			for dy := -2; dy <= 2; dy++ {
				ny := y + dy
				if ny < 0 || ny >= h {
					continue
				}
				for dx := -2; dx <= 2; dx++ {
					nx := x + dx
					if nx < 0 || nx >= w {
						continue
					}
					if propMask[ny*w+nx] {
						return true
					}
				}
			}
			return false
		}
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				idx := y*w + x
				if !cleanSkin[idx] {
					continue
				}
				side := 0
				if x >= midX {
					side = 1
				}
				cutY := biteCutY[side]
				alphaScale := 1.0
				if cutY >= 0 {
					if y > cutY+4 {
						continue
					}
					if y >= cutY-4 && !touchesProp(x, y) {
						alphaScale = float64(cutY+4-y) / 8.0
						if alphaScale < 0 {
							alphaScale = 0
						}
						if alphaScale > 1 {
							alphaScale = 1
						}
					}
				}
				c := cutout.NRGBAAt(x, y)
				if alphaScale < 1.0 {
					c.A = uint8(math.Round(float64(c.A) * alphaScale))
				}
				if c.A == 0 {
					continue
				}
				handFront.SetNRGBA(x, y, c)
				if side == 0 {
					// Character's RIGHT hand sits on viewer's left (screen_left).
					handFrontR.SetNRGBA(x, y, c)
				} else {
					// Character's LEFT hand sits on viewer's right (screen_right).
					handFrontL.SetNRGBA(x, y, c)
				}
			}
		}

		// Flood occluded palm + edge bleed using pure warm peach interior seed (zero brown halo).
		interiorSeed := buildSkinInteriorSeed(cutout, cleanSkin, w, h)
		diffuseInteriorBleed(handBack, interiorSeed, cleanSkin, palmFillTarget, w, h, 140)
		smoothTargetOnly(handBack, palmFillTarget, cleanSkin, w, h, 3)
		diffuseInteriorBleed(propBody, propInteriorSeed, propMask, cleanSkin, w, h, opts.InpaintExpandPx)

	case SliceMicFront:
		// Largest connected skin component (forearm + back of hand + 4 curled fingers) goes IN FRONT;
		// smaller secondary skin islands (if any thumb peeks out behind) go into hand_back.
		mainComp, otherMask := splitLargestComponent(skinMask, w, h)
		backSeed := make([]bool, w*h)
		for i := 0; i < w*h; i++ {
			if mainComp[i] {
				copyPx(handFront, i)
				copyPx(handBack, i)
				backSeed[i] = true
			} else if otherMask[i] {
				copyPx(handBack, i)
				backSeed[i] = true
			}
		}
		interiorSeed := buildSkinInteriorSeed(cutout, backSeed, w, h)
		edgeTarget := dilateMaskN(backSeed, w, h, 10)
		for i := 0; i < w*h; i++ {
			edgeTarget[i] = edgeTarget[i] && propMask[i] && !backSeed[i]
		}
		diffuseInteriorBleed(handBack, interiorSeed, backSeed, edgeTarget, w, h, 10)
		diffuseInteriorBleed(propBody, propInteriorSeed, propMask, skinMask, w, h, opts.InpaintExpandPx)

	case SliceSwordThumbFront:
		// Keep all substantial prop components (both blade/crossguard AND lower hilt severed
		// by the crossing thumb) while discarding tiny floating sparkles/stray ink specks.
		hiltProp := removeTinySpecks(propMask, w, h, 1500)
		hasHiltProp := false
		for _, v := range hiltProp {
			if v {
				hasHiltProp = true
				break
			}
		}
		if !hasHiltProp {
			hiltProp = propMask
		}
		sMinY, sMaxY := h, -1
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				if skinMask[y*w+x] {
					if y < sMinY {
						sMinY = y
					}
					if y > sMaxY {
						sMaxY = y
					}
				}
			}
		}
		// Compute longest contiguous prop run (>= 12px wide) per skin-overlapping row to estimate
		// the median hilt center and half-width.
		rawRowCX := make([]int, h)
		var cxSamples, hwSamples []int
		for y := 0; y < h; y++ {
			rawRowCX[y] = -1
			if y < sMinY || y > sMaxY {
				continue
			}
			runStart := -1
			bestLen := 0
			bestMid := -1
			for x := 0; x <= w; x++ {
				hit := x < w && hiltProp[y*w+x]
				if hit && runStart < 0 {
					runStart = x
				} else if !hit && runStart >= 0 {
					rLen := x - runStart
					if rLen >= 12 && rLen > bestLen {
						bestLen = rLen
						bestMid = runStart + rLen/2
					}
					runStart = -1
				}
			}
			if bestMid >= 0 {
				rawRowCX[y] = bestMid
				cxSamples = append(cxSamples, bestMid)
				hwSamples = append(hwSamples, bestLen/2)
			}
		}
		hiltCX := medianInt(cxSamples)
		hiltHalfW := medianInt(hwSamples)
		if hiltHalfW < 10 {
			hiltHalfW = 24
		}
		// Fit ordinary least-squares line x(y) = slope*y + intercept over inliers within hiltCX ± 45
		// so occluded fingertip/thumb rows along the slanted hilt never drop to -1.
		rowPropX := make([]int, h)
		for y := range rowPropX {
			rowPropX[y] = -1
		}
		if hiltCX >= 0 {
			var sumY, sumX, sumYY, sumYX float64
			var inliers int
			for y := sMinY; y <= sMaxY; y++ {
				cx := rawRowCX[y]
				if cx >= 0 && cx >= hiltCX-45 && cx <= hiltCX+45 {
					fy, fx := float64(y), float64(cx)
					sumY += fy
					sumX += fx
					sumYY += fy * fy
					sumYX += fy * fx
					inliers++
				}
			}
			slope := 0.0
			intercept := float64(hiltCX)
			if inliers >= 2 {
				n := float64(inliers)
				denom := n*sumYY - sumY*sumY
				if math.Abs(denom) > 1e-6 {
					slope = (n*sumYX - sumY*sumX) / denom
					intercept = (sumX - slope*sumY) / n
				}
			}
			for y := sMinY; y <= sMaxY; y++ {
				px := int(math.Round(slope*float64(y) + intercept))
				if px < 0 {
					px = 0
				} else if px >= w {
					px = w - 1
				}
				rowPropX[y] = px
			}
		}
		// Keep forearm/palm in hand_back; keep 4 left peeking fingertips + thumb strictly over hilt in hand_front.
		thumbTopY := sMinY + int(float64(sMaxY-sMinY+1)*0.48)
		frontMask := make([]bool, w*h)
		for y := 0; y < h; y++ {
			cx := rowPropX[y]
			for x := 0; x < w; x++ {
				idx := y*w + x
				if !skinMask[idx] {
					continue
				}
				isLeftTip := cx >= 0 && x <= cx+12
				isThumbZone := cx >= 0 && y <= thumbTopY && x <= cx+hiltHalfW+8
				if isLeftTip || isThumbZone {
					frontMask[idx] = true
				}
				copyPx(handBack, idx)
			}
		}
		frontMask = removeTinySpecks(frontMask, w, h, 400)
		for i := 0; i < w*h; i++ {
			if frontMask[i] {
				copyPx(handFront, i)
			}
		}
		interiorSeed := buildSkinInteriorSeed(cutout, skinMask, w, h)
		edgeTarget := dilateMaskN(skinMask, w, h, 10)
		for i := 0; i < w*h; i++ {
			edgeTarget[i] = edgeTarget[i] && propMask[i] && !skinMask[i]
		}
		diffuseInteriorBleed(handBack, interiorSeed, skinMask, edgeTarget, w, h, 10)
		diffuseInteriorBleed(propBody, propInteriorSeed, propMask, skinMask, w, h, opts.InpaintExpandPx)
	}

	// Reconstruct verification composite strictly from layers: hand_back -> prop_body -> hand_front.
	verify := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(verify, verify.Bounds(), handBack, image.Point{}, draw.Over)
	draw.Draw(verify, verify.Bounds(), propBody, image.Point{}, draw.Over)
	draw.Draw(verify, verify.Bounds(), handFront, image.Point{}, draw.Over)

	metrics := SliceMetrics{
		Mode:              mode,
		Width:             w,
		Height:            h,
		CutoutPixels:      countNonZeroAlpha(cutout),
		HandBackPixels:    countNonZeroAlpha(handBack),
		PropBodyPixels:    countNonZeroAlpha(propBody),
		HandFrontPixels:   countNonZeroAlpha(handFront),
		ReconstructionMAE: computeReconstructionMAE(cutout, verify),
	}
	if handFrontL != nil {
		metrics.HandFrontLPixels = countNonZeroAlpha(handFrontL)
	}
	if handFrontR != nil {
		metrics.HandFrontRPixels = countNonZeroAlpha(handFrontR)
	}

	return &SlicedPropKit{
		Cutout:          cutout,
		HandBack:        handBack,
		PropBody:        propBody,
		HandFront:       handFront,
		HandFrontL:      handFrontL,
		HandFrontR:      handFrontR,
		CompositeVerify: verify,
		Metrics:         metrics,
	}, nil
}

func splitLargestComponent(mask []bool, w, h int) (largest, rest []bool) {
	largest = make([]bool, w*h)
	rest = make([]bool, w*h)
	visited := make([]bool, w*h)
	var best []int
	var allComps [][]int
	for i := 0; i < w*h; i++ {
		if !mask[i] || visited[i] {
			continue
		}
		comp := []int{i}
		visited[i] = true
		for head := 0; head < len(comp); head++ {
			idx := comp[head]
			x := idx % w
			y := idx / w
			for _, nb := range [4][2]int{{x - 1, y}, {x + 1, y}, {x, y - 1}, {x, y + 1}} {
				nx, ny := nb[0], nb[1]
				if nx < 0 || nx >= w || ny < 0 || ny >= h {
					continue
				}
				nIdx := ny*w + nx
				if mask[nIdx] && !visited[nIdx] {
					visited[nIdx] = true
					comp = append(comp, nIdx)
				}
			}
		}
		allComps = append(allComps, comp)
		if len(comp) > len(best) {
			best = comp
		}
	}
	for _, idx := range best {
		largest[idx] = true
	}
	for _, comp := range allComps {
		if len(comp) == len(best) && len(comp) > 0 && comp[0] == best[0] {
			continue
		}
		for _, idx := range comp {
			rest[idx] = true
		}
	}
	return largest, rest
}

// ComposeSliceVerifyBoard renders a 5-panel checkered verification strip:
// CUTOUT | HAND BACK | PROP BODY | HAND FRONT | RECOMPOSED VERIFY.
func ComposeSliceVerifyBoard(title string, cutout, handBack, propBody, handFront, verify *image.NRGBA) *image.NRGBA {
	const panelW, panelH = 340, 340
	const hdrH = 44
	const pad = 12
	tw := pad*6 + panelW*5
	th := hdrH + panelH + pad*2
	dst := image.NewNRGBA(image.Rect(0, 0, tw, th))
	draw.Draw(dst, dst.Bounds(), &image.Uniform{color.NRGBA{28, 28, 34, 255}}, image.Point{}, draw.Src)
	drawSliceText(dst, pad, 14, strings.ToUpper(title), color.NRGBA{245, 242, 240, 255}, 2)

	panels := []struct {
		label string
		img   *image.NRGBA
	}{
		{"CUTOUT", cutout},
		{"HAND BACK", handBack},
		{"PROP BODY", propBody},
		{"HAND FRONT", handFront},
		{"VERIFY COMP", verify},
	}
	c1 := color.NRGBA{238, 236, 238, 255}
	c2 := color.NRGBA{214, 210, 214, 255}
	for i, pn := range panels {
		ox := pad + i*(panelW+pad)
		oy := hdrH
		for y := 0; y < panelH; y++ {
			for x := 0; x < panelW; x++ {
				if ((x/16)+(y/16))%2 == 0 {
					dst.SetNRGBA(ox+x, oy+y, c1)
				} else {
					dst.SetNRGBA(ox+x, oy+y, c2)
				}
			}
		}
		if pn.img != nil {
			b := pn.img.Bounds()
			iw, ih := float64(b.Dx()), float64(b.Dy())
			if iw > 0 && ih > 0 {
				s := math.Min(float64(panelW-14)/iw, float64(panelH-36)/ih)
				dw, dh := iw*s, ih*s
				dx0 := ox + int(math.Round((float64(panelW)-dw)*0.5))
				dy0 := oy + 26 + int(math.Round((float64(panelH-30)-dh)*0.5))
				for y := 0; y < int(dh); y++ {
					sy := b.Min.Y + int(float64(y)/dh*ih)
					for x := 0; x < int(dw); x++ {
						sx := b.Min.X + int(float64(x)/dw*iw)
						src := pn.img.NRGBAAt(sx, sy)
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
		drawSliceText(dst, ox+8, oy+8, pn.label, color.NRGBA{56, 44, 44, 255}, 2)
	}
	return dst
}

var sliceGlyphs = map[rune][5]uint8{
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
	'_': {0b000, 0b000, 0b000, 0b000, 0b111}, '/': {0b001, 0b001, 0b010, 0b100, 0b100},
}

func drawSliceText(img *image.NRGBA, x, y int, text string, col color.NRGBA, scale int) {
	cx := x
	for _, ch := range strings.ToUpper(text) {
		if ch == ' ' {
			cx += 4 * scale
			continue
		}
		g, ok := sliceGlyphs[ch]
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
