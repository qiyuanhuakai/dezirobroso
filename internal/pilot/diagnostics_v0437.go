package pilot

import (
	"fmt"
	"image"
	"math"
	"sort"
)

const (
	paletteNeutralChromaThreshold = 0.04
	paletteHighChromaThreshold    = 0.15
	paletteOverloadPctThreshold   = 55.0
	paletteMaxSamples             = 16384
	paletteCardWidth              = 640
	paletteCardHeight             = 160
)

// DominantSwatch represents a clustered dominant color extracted in OKLab space.
type DominantSwatch struct {
	Hex         string  `json:"hex"`
	AreaPct     float64 `json:"area_pct"`
	OKLabL      float64 `json:"oklab_l"`
	OKLabC      float64 `json:"oklab_c"`
	HueDeg      float64 `json:"hue_deg"`
	Temperature string  `json:"temperature"`
	Role        string  `json:"role"`
}

// PaletteAuditReport summarizes dominant OKLab palette swatches, warm/cool/neutral
// balance, saturation distribution, and color harmony classification.
type PaletteAuditReport struct {
	Width              int              `json:"width"`
	Height             int              `json:"height"`
	OpaquePixels       int              `json:"opaque_pixels"`
	DominantColors     []DominantSwatch `json:"dominant_colors"`
	WarmPct            float64          `json:"warm_pct"`
	CoolPct            float64          `json:"cool_pct"`
	NeutralPct         float64          `json:"neutral_pct"`
	HighSaturationPct  float64          `json:"high_saturation_pct"`
	MeanChroma         float64          `json:"mean_chroma"`
	HarmonyScheme      string           `json:"harmony_scheme"`
	SaturationOverload bool             `json:"saturation_overload"`
	Notes              []string         `json:"notes,omitempty"`
}

type oklabSample struct {
	l, a, b float64
}

var paletteSRGB8ToLinear [256]float64

func init() {
	for i := range 256 {
		paletteSRGB8ToLinear[i] = SRGBToLinear16(uint16(i) * 257)
	}
}

func paletteRGB8ToOKLab(r, g, b uint8) (float64, float64, float64) {
	return LinearRGBToOKLab(paletteSRGB8ToLinear[r], paletteSRGB8ToLinear[g], paletteSRGB8ToLinear[b])
}

func paletteOKLabToRGB8(L, a, b float64) (uint8, uint8, uint8) {
	lr, lg, lb := OKLabToLinearRGB(L, a, b)
	r16 := LinearToSRGB16(lr)
	g16 := LinearToSRGB16(lg)
	b16 := LinearToSRGB16(lb)
	return uint8((uint32(r16)*255 + 32767) / 65535),
		uint8((uint32(g16)*255 + 32767) / 65535),
		uint8((uint32(b16)*255 + 32767) / 65535)
}

func paletteHueDeg(a, b float64) float64 {
	h := math.Atan2(b, a) * (180.0 / math.Pi)
	if h < 0 {
		h += 360.0
	}
	if h >= 360.0 {
		h -= 360.0
	}
	return h
}

func paletteTemperature(c, hueDeg float64) string {
	if c < paletteNeutralChromaThreshold {
		return "neutral"
	}
	if hueDeg < 125.0 || hueDeg >= 330.0 {
		return "warm"
	}
	return "cool"
}

func paletteHueDiff(h1, h2 float64) float64 {
	d := math.Abs(h1 - h2)
	if d > 180.0 {
		d = 360.0 - d
	}
	return d
}

// AnalyzePaletteHarmony performs deterministic OKLab k-means++ clustering and
// color harmony auditing across opaque pixels (alpha >= 128) of img.
// maxSwatches defaults to 6 when <= 0 and is clamped to [2, 12].
func AnalyzePaletteHarmony(img image.Image, maxSwatches int) PaletteAuditReport {
	if maxSwatches <= 0 {
		maxSwatches = 6
	}
	if maxSwatches < 2 {
		maxSwatches = 2
	} else if maxSwatches > 12 {
		maxSwatches = 12
	}

	if img == nil || img.Bounds().Empty() {
		return PaletteAuditReport{
			HarmonyScheme: "monochromatic",
			Notes:         []string{"image is empty"},
		}
	}

	src := diagToNRGBA(img)
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	rep := PaletteAuditReport{Width: w, Height: h}

	var warmCount, coolCount, neutralCount, highSatCount int
	var chromaSum float64

	// Pass 1: exact full-image pixel statistics over opaque pixels (alpha >= 128).
	for y := range h {
		off := src.PixOffset(b.Min.X, b.Min.Y+y)
		row := src.Pix[off : off+4*w]
		for x := range w {
			p := row[4*x : 4*x+4 : 4*x+4]
			if p[3] < 128 {
				continue
			}
			rep.OpaquePixels++
			_, oa, ob := paletteRGB8ToOKLab(p[0], p[1], p[2])
			c := math.Hypot(oa, ob)
			chromaSum += c
			if c >= paletteHighChromaThreshold {
				highSatCount++
			}
			switch paletteTemperature(c, paletteHueDeg(oa, ob)) {
			case "warm":
				warmCount++
			case "cool":
				coolCount++
			default:
				neutralCount++
			}
		}
	}

	if rep.OpaquePixels == 0 {
		rep.HarmonyScheme = "monochromatic"
		rep.Notes = []string{"no opaque pixels found"}
		return rep
	}

	invN := 1.0 / float64(rep.OpaquePixels)
	rep.WarmPct = float64(warmCount) * invN * 100.0
	rep.CoolPct = float64(coolCount) * invN * 100.0
	rep.NeutralPct = float64(neutralCount) * invN * 100.0
	rep.HighSaturationPct = float64(highSatCount) * invN * 100.0
	rep.MeanChroma = chromaSum * invN
	rep.SaturationOverload = rep.HighSaturationPct > paletteOverloadPctThreshold

	// Pass 2: deterministic fixed-stride opaque sampling for OKLab k-means++.
	stride := max(1, rep.OpaquePixels/paletteMaxSamples)
	samples := make([]oklabSample, 0, min(rep.OpaquePixels, paletteMaxSamples+1))
	opaqueIdx := 0
	for y := range h {
		off := src.PixOffset(b.Min.X, b.Min.Y+y)
		row := src.Pix[off : off+4*w]
		for x := range w {
			p := row[4*x : 4*x+4 : 4*x+4]
			if p[3] < 128 {
				continue
			}
			if opaqueIdx%stride == 0 {
				ol, oa, ob := paletteRGB8ToOKLab(p[0], p[1], p[2])
				samples = append(samples, oklabSample{l: ol, a: oa, b: ob})
			}
			opaqueIdx++
		}
	}

	rep.DominantColors = clusterOKLabSwatches(samples, maxSwatches)
	rep.HarmonyScheme = classifyPaletteHarmony(rep.DominantColors, rep.HighSaturationPct, rep.SaturationOverload)

	if rep.SaturationOverload {
		rep.Notes = append(rep.Notes, "saturation overload (>55% high-chroma pixels); desaturate secondary areas to establish a clear focal hierarchy")
	}
	if rep.HarmonyScheme == "clashing" {
		rep.Notes = append(rep.Notes, "competing high-chroma hues detected; unify toward an analogous, complementary, or triadic palette")
	}
	if rep.NeutralPct < 5.0 && rep.MeanChroma > 0.12 {
		rep.Notes = append(rep.Notes, "very few neutral resting areas (neutral_pct < 5%); add muted tones to ease visual fatigue")
	}
	if rep.WarmPct > 85.0 {
		rep.Notes = append(rep.Notes, "strongly warm-dominant palette (warm_pct > 85%); consider a cool accent for temperature contrast")
	}
	if rep.CoolPct > 85.0 {
		rep.Notes = append(rep.Notes, "strongly cool-dominant palette (cool_pct > 85%); consider a warm accent for temperature contrast")
	}

	return rep
}

func oklabDistSq(a, b oklabSample) float64 {
	dl := a.l - b.l
	da := a.a - b.a
	db := a.b - b.b
	return dl*dl + da*da + db*db
}

func clusterOKLabSwatches(samples []oklabSample, maxK int) []DominantSwatch {
	n := len(samples)
	if n == 0 {
		return nil
	}

	// Deterministic seed 0: sample closest to the global OKLab mean (ties -> lowest index).
	var mean oklabSample
	for _, s := range samples {
		mean.l += s.l
		mean.a += s.a
		mean.b += s.b
	}
	mean.l /= float64(n)
	mean.a /= float64(n)
	mean.b /= float64(n)

	firstIdx := 0
	bestDist := math.Inf(1)
	for i, s := range samples {
		if d := oklabDistSq(s, mean); d < bestDist {
			bestDist = d
			firstIdx = i
		}
	}

	centers := make([]oklabSample, 0, maxK)
	centers = append(centers, samples[firstIdx])
	minDistSq := make([]float64, n)
	for i, s := range samples {
		minDistSq[i] = oklabDistSq(s, centers[0])
	}

	// Deterministic farthest-point k-means++ initialization.
	for len(centers) < maxK {
		farIdx := -1
		farDist := 1e-6
		for i, d := range minDistSq {
			if d > farDist {
				farDist = d
				farIdx = i
			}
		}
		if farIdx < 0 {
			break
		}
		nc := samples[farIdx]
		centers = append(centers, nc)
		for i, s := range samples {
			if d := oklabDistSq(s, nc); d < minDistSq[i] {
				minDistSq[i] = d
			}
		}
	}

	k := len(centers)
	assign := make([]int, n)
	for i := range assign {
		assign[i] = -1
	}

	// Deterministic Lloyd's refinement in OKLab space.
	const maxIter = 25
	sums := make([]oklabSample, k)
	counts := make([]int, k)
	for range maxIter {
		changed := false
		for i, s := range samples {
			bestC := 0
			bestD := oklabDistSq(s, centers[0])
			for c := 1; c < k; c++ {
				if d := oklabDistSq(s, centers[c]); d < bestD {
					bestD = d
					bestC = c
				}
			}
			if assign[i] != bestC {
				assign[i] = bestC
				changed = true
			}
		}

		for c := range k {
			sums[c] = oklabSample{}
			counts[c] = 0
		}
		for i, s := range samples {
			c := assign[i]
			sums[c].l += s.l
			sums[c].a += s.a
			sums[c].b += s.b
			counts[c]++
		}

		maxShiftSq := 0.0
		for c := range k {
			if counts[c] == 0 {
				continue
			}
			inv := 1.0 / float64(counts[c])
			next := oklabSample{l: sums[c].l * inv, a: sums[c].a * inv, b: sums[c].b * inv}
			if shift := oklabDistSq(centers[c], next); shift > maxShiftSq {
				maxShiftSq = shift
			}
			centers[c] = next
		}
		if !changed || maxShiftSq < 1e-10 {
			break
		}
	}

	type rawCluster struct {
		center oklabSample
		count  int
	}
	clusters := make([]rawCluster, 0, k)
	for c := range k {
		if counts[c] > 0 {
			clusters = append(clusters, rawCluster{center: centers[c], count: counts[c]})
		}
	}

	// Sort largest first before merging imperceptibly close clusters (deltaE_OK < 0.025).
	sort.Slice(clusters, func(i, j int) bool {
		if clusters[i].count != clusters[j].count {
			return clusters[i].count > clusters[j].count
		}
		if clusters[i].center.l != clusters[j].center.l {
			return clusters[i].center.l > clusters[j].center.l
		}
		return clusters[i].center.a > clusters[j].center.a
	})

	const mergeDistSq = 0.025 * 0.025
	merged := make([]rawCluster, 0, len(clusters))
	for _, cl := range clusters {
		joined := false
		for i := range merged {
			if oklabDistSq(merged[i].center, cl.center) < mergeDistSq {
				total := merged[i].count + cl.count
				w1 := float64(merged[i].count) / float64(total)
				w2 := float64(cl.count) / float64(total)
				merged[i].center = oklabSample{
					l: merged[i].center.l*w1 + cl.center.l*w2,
					a: merged[i].center.a*w1 + cl.center.a*w2,
					b: merged[i].center.b*w1 + cl.center.b*w2,
				}
				merged[i].count = total
				joined = true
				break
			}
		}
		if !joined {
			merged = append(merged, cl)
		}
	}

	swatches := make([]DominantSwatch, 0, len(merged))
	for _, cl := range merged {
		r, g, b := paletteOKLabToRGB8(cl.center.l, cl.center.a, cl.center.b)
		c := math.Hypot(cl.center.a, cl.center.b)
		hue := paletteHueDeg(cl.center.a, cl.center.b)
		swatches = append(swatches, DominantSwatch{
			Hex:         fmt.Sprintf("#%02X%02X%02X", r, g, b),
			AreaPct:     100.0 * float64(cl.count) / float64(n),
			OKLabL:      cl.center.l,
			OKLabC:      c,
			HueDeg:      hue,
			Temperature: paletteTemperature(c, hue),
		})
	}

	sort.Slice(swatches, func(i, j int) bool {
		if math.Abs(swatches[i].AreaPct-swatches[j].AreaPct) > 1e-9 {
			return swatches[i].AreaPct > swatches[j].AreaPct
		}
		return swatches[i].Hex < swatches[j].Hex
	})

	for i := range swatches {
		switch {
		case i == 0:
			swatches[i].Role = "primary"
		case swatches[i].AreaPct >= 15.0 || (i == 1 && swatches[i].AreaPct >= 10.0):
			swatches[i].Role = "secondary"
		default:
			swatches[i].Role = "accent"
		}
	}
	return swatches
}

type huePeak struct {
	hue    float64
	weight float64
	chroma float64
}

func classifyPaletteHarmony(swatches []DominantSwatch, highSatPct float64, satOverload bool) string {
	// Collect meaningful chromatic swatches.
	var chrom []DominantSwatch
	for _, s := range swatches {
		if s.OKLabC >= paletteNeutralChromaThreshold && s.AreaPct >= 2.0 {
			chrom = append(chrom, s)
		}
	}
	if len(chrom) == 0 {
		for _, s := range swatches {
			if s.OKLabC >= paletteNeutralChromaThreshold {
				chrom = append(chrom, s)
			}
		}
	}
	if len(chrom) <= 1 {
		return "monochromatic"
	}

	// Group nearby hues (within 20 deg) into circularly averaged hue peaks.
	type accumPeak struct {
		sinSum, cosSum float64
		weight         float64
		maxChroma      float64
	}
	var acc []accumPeak
	for _, s := range chrom {
		rad := s.HueDeg * math.Pi / 180.0
		sinH, cosH := math.Sincos(rad)
		placed := false
		for i := range acc {
			curHue := math.Atan2(acc[i].sinSum, acc[i].cosSum) * 180.0 / math.Pi
			if curHue < 0 {
				curHue += 360.0
			}
			if paletteHueDiff(curHue, s.HueDeg) <= 20.0 {
				acc[i].sinSum += sinH * s.AreaPct
				acc[i].cosSum += cosH * s.AreaPct
				acc[i].weight += s.AreaPct
				if s.OKLabC > acc[i].maxChroma {
					acc[i].maxChroma = s.OKLabC
				}
				placed = true
				break
			}
		}
		if !placed {
			acc = append(acc, accumPeak{
				sinSum:    sinH * s.AreaPct,
				cosSum:    cosH * s.AreaPct,
				weight:    s.AreaPct,
				maxChroma: s.OKLabC,
			})
		}
	}

	peaks := make([]huePeak, len(acc))
	var totalChromWeight float64
	for i, a := range acc {
		h := math.Atan2(a.sinSum, a.cosSum) * 180.0 / math.Pi
		if h < 0 {
			h += 360.0
		}
		peaks[i] = huePeak{hue: h, weight: a.weight, chroma: a.maxChroma}
		totalChromWeight += a.weight
	}
	sort.Slice(peaks, func(i, j int) bool {
		if math.Abs(peaks[i].weight-peaks[j].weight) > 1e-9 {
			return peaks[i].weight > peaks[j].weight
		}
		return peaks[i].hue < peaks[j].hue
	})

	if len(peaks) <= 1 {
		return "monochromatic"
	}

	// Compute minimal circular hue span covering all chromatic swatches.
	hues := make([]float64, len(chrom))
	for i, s := range chrom {
		hues[i] = s.HueDeg
	}
	sort.Float64s(hues)
	maxGap := 0.0
	for i := range hues {
		next := hues[(i+1)%len(hues)]
		if i == len(hues)-1 {
			next += 360.0
		}
		if g := next - hues[i]; g > maxGap {
			maxGap = g
		}
	}
	span := 360.0 - maxGap
	if span <= 18.0 {
		return "monochromatic"
	}
	if span <= 70.0 {
		return "analogous"
	}

	if len(peaks) == 2 {
		d := paletteHueDiff(peaks[0].hue, peaks[1].hue)
		if d >= 145.0 {
			return "complementary"
		}
		if satOverload && peaks[0].chroma >= 0.18 && peaks[1].chroma >= 0.18 && d >= 75.0 && d <= 135.0 {
			return "clashing"
		}
		return "balanced"
	}

	if len(peaks) == 3 {
		// Check split-complementary: one base hue with two hues roughly opposite it (120..170 deg)
		// and within 25..85 deg of each other.
		for base := range 3 {
			o1 := (base + 1) % 3
			o2 := (base + 2) % 3
			d1 := paletteHueDiff(peaks[base].hue, peaks[o1].hue)
			d2 := paletteHueDiff(peaks[base].hue, peaks[o2].hue)
			dPair := paletteHueDiff(peaks[o1].hue, peaks[o2].hue)
			if d1 >= 120.0 && d1 <= 170.0 && d2 >= 120.0 && d2 <= 170.0 && dPair >= 25.0 && dPair <= 85.0 {
				return "split-complementary"
			}
		}

		// Check triadic: 3 hues roughly 120 deg apart around the wheel.
		tri := []float64{peaks[0].hue, peaks[1].hue, peaks[2].hue}
		sort.Float64s(tri)
		g0 := tri[1] - tri[0]
		g1 := tri[2] - tri[1]
		g2 := 360.0 + tri[0] - tri[2]
		minG := min(g0, min(g1, g2))
		maxG := max(g0, max(g1, g2))
		if minG >= 80.0 && maxG <= 160.0 && (maxG-minG) <= 75.0 {
			return "triadic"
		}

		// If the top 2 peaks dominate >= 85% of chromatic area and are complementary, still complementary.
		if totalChromWeight > 0 && (peaks[0].weight+peaks[1].weight)/totalChromWeight >= 0.85 &&
			paletteHueDiff(peaks[0].hue, peaks[1].hue) >= 145.0 {
			return "complementary"
		}
	}

	// 4+ hue peaks (or unharmonious 3 peaks): flag clashing when heavily saturated across competing hues.
	highChromaPeaks := 0
	for _, p := range peaks {
		if p.chroma >= paletteHighChromaThreshold {
			highChromaPeaks++
		}
	}
	if highChromaPeaks >= 4 || (highChromaPeaks >= 3 && (satOverload || highSatPct > 45.0)) {
		return "clashing"
	}
	return "balanced"
}

// RenderPaletteCard renders a crisp 640x160 visual palette card PNG with a top
// area-proportion strip and bottom individual swatch blocks.
func RenderPaletteCard(report PaletteAuditReport) *image.NRGBA {
	dst := image.NewNRGBA(image.Rect(0, 0, paletteCardWidth, paletteCardHeight))

	fillRect := func(x0, y0, x1, y1 int, r, g, b, a uint8) {
		x0 = max(0, x0)
		y0 = max(0, y0)
		x1 = min(paletteCardWidth, x1)
		y1 = min(paletteCardHeight, y1)
		for y := y0; y < y1; y++ {
			off := dst.PixOffset(x0, y)
			for x := x0; x < x1; x++ {
				dst.Pix[off] = r
				dst.Pix[off+1] = g
				dst.Pix[off+2] = b
				dst.Pix[off+3] = a
				off += 4
			}
		}
	}

	drawBorder := func(x0, y0, x1, y1 int, r, g, b uint8) {
		fillRect(x0, y0, x1, y0+1, r, g, b, 255)
		fillRect(x0, y1-1, x1, y1, r, g, b, 255)
		fillRect(x0, y0, x0+1, y1, r, g, b, 255)
		fillRect(x1-1, y0, x1, y1, r, g, b, 255)
	}

	// Studio dark neutral backdrop (#181A20).
	fillRect(0, 0, paletteCardWidth, paletteCardHeight, 24, 26, 32, 255)

	const (
		marginX = 16
		innerW  = paletteCardWidth - 2*marginX // 608
		barY0   = 12
		barY1   = 56
		blockY0 = 68
		blockY1 = 148
	)

	swatches := report.DominantColors
	if len(swatches) == 0 {
		fillRect(marginX, barY0, marginX+innerW, barY1, 44, 48, 58, 255)
		drawBorder(marginX, barY0, marginX+innerW, barY1, 70, 76, 92)
		fillRect(marginX, blockY0, marginX+innerW, blockY1, 36, 40, 48, 255)
		drawBorder(marginX, blockY0, marginX+innerW, blockY1, 70, 76, 92)
		return dst
	}

	parseSwatchRGB := func(hex string) (uint8, uint8, uint8) {
		rgb, err := parseColor(hex)
		if err != nil {
			return 128, 128, 128
		}
		return uint8(rgb >> 16), uint8((rgb >> 8) & 0xFF), uint8(rgb & 0xFF)
	}

	// 1. Top proportion bar.
	var totalPct float64
	for _, s := range swatches {
		if s.AreaPct > 0 {
			totalPct += s.AreaPct
		}
	}
	if totalPct <= 0 {
		totalPct = float64(len(swatches))
	}

	curX := marginX
	accumPct := 0.0
	for i, s := range swatches {
		pct := s.AreaPct
		if pct <= 0 {
			pct = totalPct / float64(len(swatches))
		}
		accumPct += pct
		nextX := marginX + int(math.Round(accumPct/totalPct*float64(innerW)))
		if i == len(swatches)-1 {
			nextX = marginX + innerW
		}
		if nextX <= curX && curX < marginX+innerW {
			nextX = min(marginX+innerW, curX+2)
		}
		r, g, b := parseSwatchRGB(s.Hex)
		fillRect(curX, barY0, nextX, barY1, r, g, b, 255)
		curX = nextX
	}
	drawBorder(marginX, barY0, marginX+innerW, barY1, 70, 76, 92)

	// 2. Bottom swatch blocks with role footer indicator.
	n := len(swatches)
	gap := 8
	if n > 8 {
		gap = 4
	}
	usableW := innerW - gap*(n-1)
	for i, s := range swatches {
		x0 := marginX + (usableW*i)/n + gap*i
		x1 := marginX + (usableW*(i+1))/n + gap*i
		if i == n-1 {
			x1 = marginX + innerW
		}
		r, g, b := parseSwatchRGB(s.Hex)
		// Main swatch color area (upper 64px).
		fillRect(x0, blockY0, x1, blockY1-16, r, g, b, 255)
		// Lower studio footer tray with role/temperature accent stripe.
		fillRect(x0, blockY1-16, x1, blockY1, 34, 37, 46, 255)
		var ar, ag, ab uint8
		switch s.Role {
		case "primary":
			ar, ag, ab = 240, 242, 248
		case "secondary":
			ar, ag, ab = 160, 170, 190
		default:
			ar, ag, ab = 235, 175, 75
		}
		fillRect(x0+4, blockY1-10, x1-4, blockY1-6, ar, ag, ab, 255)
		drawBorder(x0, blockY0, x1, blockY1, 70, 76, 92)
	}

	return dst
}
