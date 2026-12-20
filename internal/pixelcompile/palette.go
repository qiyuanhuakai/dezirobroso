package pixelcompile

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"sort"
	"strconv"
	"strings"
)

// OKLab represents a color in Björn Ottosson's perceptual OKLab color space.
type OKLab struct {
	L float64
	A float64
	B float64
}

// SRGBToLinear converts an 8-bit sRGB channel value to linear light in [0, 1].
func SRGBToLinear(c uint8) float64 {
	v := float64(c) / 255.0
	if v <= 0.04045 {
		return v / 12.92
	}
	return math.Pow((v+0.055)/1.055, 2.4)
}

// LinearToSRGB converts a linear light value in [0, 1] to an 8-bit sRGB channel value.
func LinearToSRGB(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 1 {
		return 255
	}
	var s float64
	if v <= 0.0031308 {
		s = 12.92 * v
	} else {
		s = 1.055*math.Pow(v, 1.0/2.4) - 0.055
	}
	n := math.Round(s * 255.0)
	if n < 0 {
		return 0
	}
	if n > 255 {
		return 255
	}
	return uint8(n)
}

// LinearRGBToOKLab converts linear sRGB components in [0, 1] directly to OKLab.
func LinearRGBToOKLab(r, g, b float64) OKLab {
	l := 0.4122214708*r + 0.5363325363*g + 0.0514459929*b
	m := 0.2119034982*r + 0.6806995451*g + 0.1073969566*b
	s := 0.0883024619*r + 0.2817188376*g + 0.6299787005*b

	l_ := math.Cbrt(l)
	m_ := math.Cbrt(m)
	s_ := math.Cbrt(s)

	return OKLab{
		L: 0.2104542553*l_ + 0.7936177850*m_ - 0.0040720468*s_,
		A: 1.9779984951*l_ - 2.4285922050*m_ + 0.4505937099*s_,
		B: 0.0259040371*l_ + 0.7827717662*m_ - 0.8086757660*s_,
	}
}

// RGBToOKLab converts an sRGB color.NRGBA to perceptual OKLab coordinates.
func RGBToOKLab(c color.NRGBA) OKLab {
	return LinearRGBToOKLab(
		SRGBToLinear(c.R),
		SRGBToLinear(c.G),
		SRGBToLinear(c.B),
	)
}

// OKLabToRGB converts perceptual OKLab coordinates back to an opaque sRGB color.NRGBA.
func OKLabToRGB(lab OKLab) color.NRGBA {
	l_ := lab.L + 0.3963377774*lab.A + 0.2158037573*lab.B
	m_ := lab.L - 0.1055613458*lab.A - 0.0638541728*lab.B
	s_ := lab.L - 0.0894841775*lab.A - 1.2914855480*lab.B

	l := l_ * l_ * l_
	m := m_ * m_ * m_
	s := s_ * s_ * s_

	r := +4.0767416621*l - 3.3077115913*m + 0.2309699292*s
	g := -1.2684380046*l + 2.6097574011*m - 0.3413193965*s
	b := -0.0041960863*l - 0.7034186147*m + 1.7076147010*s

	return color.NRGBA{
		R: LinearToSRGB(r),
		G: LinearToSRGB(g),
		B: LinearToSRGB(b),
		A: 255,
	}
}

// OKLabDistSq returns the squared Euclidean distance between two OKLab colors.
func OKLabDistSq(a, b OKLab) float64 {
	dL := a.L - b.L
	dA := a.A - b.A
	dB := a.B - b.B
	return dL*dL + dA*dA + dB*dB
}

type okPaletteEntry struct {
	rgb color.NRGBA
	lab OKLab
}

type okPalette struct {
	entries []okPaletteEntry
}

func newOKPalette(colors []color.NRGBA) okPalette {
	seen := make(map[uint32]struct{}, len(colors))
	entries := make([]okPaletteEntry, 0, len(colors))
	for _, c := range colors {
		opaque := color.NRGBA{R: c.R, G: c.G, B: c.B, A: 255}
		k := rgbKey(opaque)
		if _, ok := seen[k]; ok {
			continue
		}
		seen[k] = struct{}{}
		entries = append(entries, okPaletteEntry{
			rgb: opaque,
			lab: RGBToOKLab(opaque),
		})
	}
	return okPalette{entries: entries}
}

func (p okPalette) colors() []color.NRGBA {
	out := make([]color.NRGBA, len(p.entries))
	for i, e := range p.entries {
		out[i] = e.rgb
	}
	return out
}

func (p okPalette) nearestLab(target OKLab) color.NRGBA {
	if len(p.entries) == 0 {
		return OKLabToRGB(target)
	}
	bestIdx := 0
	bestDist := OKLabDistSq(target, p.entries[0].lab)
	for i := 1; i < len(p.entries); i++ {
		if d := OKLabDistSq(target, p.entries[i].lab); d < bestDist {
			bestDist = d
			bestIdx = i
		}
	}
	return p.entries[bestIdx].rgb
}

func (p okPalette) darkest() color.NRGBA {
	if len(p.entries) == 0 {
		return color.NRGBA{R: 20, G: 20, B: 28, A: 255}
	}
	bestIdx := 0
	bestL := p.entries[0].lab.L
	for i := 1; i < len(p.entries); i++ {
		if p.entries[i].lab.L < bestL {
			bestL = p.entries[i].lab.L
			bestIdx = i
		}
	}
	return p.entries[bestIdx].rgb
}

// NearestPaletteColor returns the perceptually nearest color in palette to c using OKLab distance.
func NearestPaletteColor(c color.NRGBA, palette []color.NRGBA) color.NRGBA {
	p := newOKPalette(palette)
	return p.nearestLab(RGBToOKLab(c))
}

// ParseHexPalette parses a slice of hex color strings (#RGB, #RRGGBB, or #RRGGBBAA with optional '#')
// into deduplicated opaque color.NRGBA palette entries.
func ParseHexPalette(tokens []string) ([]color.NRGBA, error) {
	if len(tokens) == 0 {
		return nil, errors.New("pixelcompile: hex palette cannot be empty")
	}
	seen := make(map[uint32]struct{}, len(tokens))
	out := make([]color.NRGBA, 0, len(tokens))
	for i, raw := range tokens {
		s := strings.TrimSpace(raw)
		s = strings.TrimPrefix(s, "#")
		var r, g, b, a uint8
		switch len(s) {
		case 3:
			v, err := strconv.ParseUint(s, 16, 16)
			if err != nil {
				return nil, fmt.Errorf("pixelcompile: invalid hex color at index %d (%q): %w", i, raw, err)
			}
			r = uint8(((v >> 8) & 0xF) * 17)
			g = uint8(((v >> 4) & 0xF) * 17)
			b = uint8((v & 0xF) * 17)
			a = 255
		case 6:
			v, err := strconv.ParseUint(s, 16, 32)
			if err != nil {
				return nil, fmt.Errorf("pixelcompile: invalid hex color at index %d (%q): %w", i, raw, err)
			}
			r = uint8((v >> 16) & 0xFF)
			g = uint8((v >> 8) & 0xFF)
			b = uint8(v & 0xFF)
			a = 255
		case 8:
			v, err := strconv.ParseUint(s, 16, 32)
			if err != nil {
				return nil, fmt.Errorf("pixelcompile: invalid hex color at index %d (%q): %w", i, raw, err)
			}
			r = uint8((v >> 24) & 0xFF)
			g = uint8((v >> 16) & 0xFF)
			b = uint8((v >> 8) & 0xFF)
			a = uint8(v & 0xFF)
			if a != 255 {
				return nil, fmt.Errorf("pixelcompile: palette color at index %d (%q) must be opaque (alpha=FF)", i, raw)
			}
		default:
			return nil, fmt.Errorf("pixelcompile: invalid hex color length at index %d (%q)", i, raw)
		}
		c := color.NRGBA{R: r, G: g, B: b, A: a}
		k := rgbKey(c)
		if _, dup := seen[k]; dup {
			continue
		}
		seen[k] = struct{}{}
		out = append(out, c)
	}
	return out, nil
}

func rgbKey(c color.NRGBA) uint32 {
	return uint32(c.R)<<16 | uint32(c.G)<<8 | uint32(c.B)
}

type weightedOKColor struct {
	rgb    color.NRGBA
	key    uint32
	lab    OKLab
	weight int
}

type medianCutBucket struct {
	items       []weightedOKColor
	totalWeight int
	axis        int     // 0=L, 1=A, 2=B
	maxRange    float64 // widest OKLab span in this bucket
}

func newMedianCutBucket(items []weightedOKColor) medianCutBucket {
	b := medianCutBucket{items: items}
	if len(items) == 0 {
		return b
	}
	minL, maxL := items[0].lab.L, items[0].lab.L
	minA, maxA := items[0].lab.A, items[0].lab.A
	minB, maxB := items[0].lab.B, items[0].lab.B
	total := 0
	for _, it := range items {
		total += it.weight
		if it.lab.L < minL {
			minL = it.lab.L
		}
		if it.lab.L > maxL {
			maxL = it.lab.L
		}
		if it.lab.A < minA {
			minA = it.lab.A
		}
		if it.lab.A > maxA {
			maxA = it.lab.A
		}
		if it.lab.B < minB {
			minB = it.lab.B
		}
		if it.lab.B > maxB {
			maxB = it.lab.B
		}
	}
	b.totalWeight = total
	rL := maxL - minL
	rA := maxA - minA
	rB := maxB - minB
	b.axis = 0
	b.maxRange = rL
	if rA > b.maxRange {
		b.axis = 1
		b.maxRange = rA
	}
	if rB > b.maxRange {
		b.axis = 2
		b.maxRange = rB
	}
	return b
}

func (b *medianCutBucket) averageColor() color.NRGBA {
	if len(b.items) == 0 {
		return color.NRGBA{A: 255}
	}
	if len(b.items) == 1 {
		return b.items[0].rgb
	}
	var sumL, sumA, sumB, sumW float64
	for _, it := range b.items {
		w := float64(it.weight)
		sumL += it.lab.L * w
		sumA += it.lab.A * w
		sumB += it.lab.B * w
		sumW += w
	}
	if sumW <= 0 {
		return b.items[0].rgb
	}
	return OKLabToRGB(OKLab{
		L: sumL / sumW,
		A: sumA / sumW,
		B: sumB / sumW,
	})
}

// ExtractPalette deterministically extracts up to maxColors representative opaque colors
// from imgs using median-cut quantization in perceptual OKLab space.
func ExtractPalette(imgs []*image.NRGBA, maxColors int) []color.NRGBA {
	if maxColors <= 0 {
		maxColors = 16
	}
	counts := make(map[uint32]int)
	for _, img := range imgs {
		if img == nil || img.Bounds().Empty() {
			continue
		}
		b := img.Bounds()
		for y := b.Min.Y; y < b.Max.Y; y++ {
			row := (y - img.Rect.Min.Y) * img.Stride
			for x := b.Min.X; x < b.Max.X; x++ {
				off := row + (x-img.Rect.Min.X)*4
				if img.Pix[off+3] < 128 {
					continue
				}
				k := uint32(img.Pix[off])<<16 | uint32(img.Pix[off+1])<<8 | uint32(img.Pix[off+2])
				counts[k]++
			}
		}
	}
	if len(counts) == 0 {
		return nil
	}

	items := make([]weightedOKColor, 0, len(counts))
	for k, w := range counts {
		c := color.NRGBA{
			R: uint8((k >> 16) & 0xFF),
			G: uint8((k >> 8) & 0xFF),
			B: uint8(k & 0xFF),
			A: 255,
		}
		items = append(items, weightedOKColor{
			rgb:    c,
			key:    k,
			lab:    RGBToOKLab(c),
			weight: w,
		})
	}
	// Deterministic base order independent of Go map iteration.
	sort.Slice(items, func(i, j int) bool {
		return items[i].key < items[j].key
	})

	if len(items) <= maxColors {
		out := make([]color.NRGBA, len(items))
		for i, it := range items {
			out[i] = it.rgb
		}
		sortPaletteDeterministically(out)
		return out
	}

	buckets := make([]medianCutBucket, 1, maxColors)
	buckets[0] = newMedianCutBucket(items)

	for len(buckets) < maxColors {
		// Pick the splittable bucket with the largest perceptual OKLab extent.
		bestIdx := -1
		for i := range buckets {
			if len(buckets[i].items) <= 1 {
				continue
			}
			if bestIdx == -1 ||
				buckets[i].maxRange > buckets[bestIdx].maxRange ||
				(buckets[i].maxRange == buckets[bestIdx].maxRange && buckets[i].totalWeight > buckets[bestIdx].totalWeight) ||
				(buckets[i].maxRange == buckets[bestIdx].maxRange && buckets[i].totalWeight == buckets[bestIdx].totalWeight && buckets[i].items[0].key < buckets[bestIdx].items[0].key) {
				bestIdx = i
			}
		}
		if bestIdx == -1 {
			break
		}

		b := buckets[bestIdx]
		axis := b.axis
		sort.Slice(b.items, func(i, j int) bool {
			var vi, vj float64
			switch axis {
			case 0:
				vi, vj = b.items[i].lab.L, b.items[j].lab.L
			case 1:
				vi, vj = b.items[i].lab.A, b.items[j].lab.A
			default:
				vi, vj = b.items[i].lab.B, b.items[j].lab.B
			}
			if vi != vj {
				return vi < vj
			}
			return b.items[i].key < b.items[j].key
		})

		// Split at weighted median while guaranteeing both halves are non-empty.
		half := b.totalWeight / 2
		acc := 0
		split := 1
		for i := 0; i < len(b.items)-1; i++ {
			acc += b.items[i].weight
			split = i + 1
			if acc >= half {
				break
			}
		}

		left := newMedianCutBucket(b.items[:split])
		right := newMedianCutBucket(b.items[split:])
		buckets[bestIdx] = left
		buckets = append(buckets, right)
	}

	seen := make(map[uint32]struct{}, len(buckets))
	out := make([]color.NRGBA, 0, len(buckets))
	for i := range buckets {
		c := buckets[i].averageColor()
		k := rgbKey(c)
		if _, dup := seen[k]; dup {
			continue
		}
		seen[k] = struct{}{}
		out = append(out, c)
	}
	sortPaletteDeterministically(out)
	return out
}

func sortPaletteDeterministically(colors []color.NRGBA) {
	sort.Slice(colors, func(i, j int) bool {
		li := RGBToOKLab(colors[i])
		lj := RGBToOKLab(colors[j])
		if li.L != lj.L {
			return li.L < lj.L
		}
		if li.A != lj.A {
			return li.A < lj.A
		}
		if li.B != lj.B {
			return li.B < lj.B
		}
		return rgbKey(colors[i]) < rgbKey(colors[j])
	})
}

var bayer2x2 = [2][2]float64{
	{0, 2},
	{3, 1},
}

var bayer4x4 = [4][4]float64{
	{0, 8, 2, 10},
	{12, 4, 14, 6},
	{3, 11, 1, 9},
	{15, 7, 13, 5},
}

// bayerThreshold returns a zero-centered ordered dithering offset in (-0.5, +0.5).
func bayerThreshold(x, y, size int) float64 {
	if size == 2 {
		return (bayer2x2[y&1][x&1]+0.5)/4.0 - 0.5
	}
	return (bayer4x4[y&3][x&3]+0.5)/16.0 - 0.5
}

func applyOKLabDither(lab OKLab, x, y int, strength float64, bayerSize int) OKLab {
	if strength <= 0 {
		return lab
	}
	if strength > 1 {
		strength = 1
	}
	t := bayerThreshold(x, y, bayerSize) * strength
	lab.L = math.Max(0, math.Min(1, lab.L+t*0.25))
	lab.A += t * 0.12
	lab.B += t * 0.12
	return lab
}
