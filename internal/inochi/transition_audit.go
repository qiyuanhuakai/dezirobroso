package inochi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type TransitionAuditFinding struct {
	Severity string `json:"severity"` // "warn" or "fail"
	Code     string `json:"code"`
	Frame    int    `json:"frame,omitempty"`
	Message  string `json:"message"`
}

type TransitionFrameSample struct {
	Frame         int     `json:"frame"`
	StepDiff      float64 `json:"step_diff"`
	EdgePixels    int     `json:"edge_pixels"`
	EdgeInflation float64 `json:"edge_inflation"`
	AlphaMass     int     `json:"alpha_mass"`
}

type TransitionAuditReport struct {
	Status                 string                   `json:"status"`
	SmoothnessScore        float64                  `json:"smoothness_score"`
	Frames                 int                      `json:"frames"`
	Crop                   [4]int                   `json:"crop"`
	MedianStepDiff         float64                  `json:"median_step_diff"`
	MaxStepDiff            float64                  `json:"max_step_diff"`
	MaxStepFrame           int                      `json:"max_step_frame"`
	PopRatio               float64                  `json:"pop_ratio"`
	BaselineEdgeCount      int                      `json:"baseline_edge_count"`
	PeakEdgeCount          int                      `json:"peak_edge_count"`
	PeakEdgeFrame          int                      `json:"peak_edge_frame"`
	PeakEdgeInflation      float64                  `json:"peak_edge_inflation"`
	MinAlphaRatio          float64                  `json:"min_alpha_ratio"`
	PeakAreaInflation      float64                  `json:"peak_area_inflation"`
	PeakAreaFrame          int                      `json:"peak_area_frame,omitempty"`
	RetainedOldRatio       float64                  `json:"retained_old_ratio,omitempty"`
	AddedNewRatio          float64                  `json:"added_new_ratio,omitempty"`
	EndpointThicknessRatio float64                  `json:"endpoint_thickness_ratio,omitempty"`
	GhostFrames            int                      `json:"ghost_frames,omitempty"`
	PeakMidGhostRatio      float64                  `json:"peak_mid_ghost_ratio,omitempty"`
	Findings               []TransitionAuditFinding `json:"findings,omitempty"`
	Samples                []TransitionFrameSample  `json:"samples,omitempty"`
	StripPath              string                   `json:"strip_path,omitempty"`
	ReportPath             string                   `json:"report_path,omitempty"`
}

func toNRGBA(src image.Image) *image.NRGBA {
	if img, ok := src.(*image.NRGBA); ok {
		return img
	}
	b := src.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	return dst
}

func edgeAndAlphaStats(img *image.NRGBA, crop image.Rectangle) (edges int, alphaMass int, fgPx int) {
	b := crop.Intersect(img.Bounds())
	if b.Dx() < 3 || b.Dy() < 3 {
		return 0, 0, 0
	}
	lum := func(x, y int) float64 {
		c := img.NRGBAAt(x, y)
		a := float64(c.A) / 255.0
		return (0.299*float64(c.R) + 0.587*float64(c.G) + 0.114*float64(c.B)) * a
	}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			a := img.NRGBAAt(x, y).A
			if a > 24 {
				alphaMass += int(a)
				fgPx++
			}
			if x > b.Min.X && x < b.Max.X-1 && y > b.Min.Y && y < b.Max.Y-1 {
				gx := (lum(x+1, y-1) + 2*lum(x+1, y) + lum(x+1, y+1)) -
					(lum(x-1, y-1) + 2*lum(x-1, y) + lum(x-1, y+1))
				gy := (lum(x-1, y+1) + 2*lum(x, y+1) + lum(x+1, y+1)) -
					(lum(x-1, y-1) + 2*lum(x, y-1) + lum(x+1, y-1))
				if math.Hypot(gx, gy) > 62.0 {
					edges++
				}
			}
		}
	}
	return edges, alphaMass, fgPx
}

// medialDiameter estimates rotation-invariant thickness (2 * median local-max interior distance)
// of a binary mask via 2-pass Chamfer 3-4 distance transform.
func medialDiameter(mask []bool, w, h int) float64 {
	const inf = 1 << 20
	dist := make([]int, w*h)
	for i, on := range mask {
		if on {
			dist[i] = inf
		}
	}
	// Forward pass
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			i := y*w + x
			if dist[i] == 0 {
				continue
			}
			v := dist[i]
			if x > 0 && dist[i-1]+3 < v {
				v = dist[i-1] + 3
			}
			if y > 0 && dist[i-w]+3 < v {
				v = dist[i-w] + 3
			}
			if x > 0 && y > 0 && dist[i-w-1]+4 < v {
				v = dist[i-w-1] + 4
			}
			if x+1 < w && y > 0 && dist[i-w+1]+4 < v {
				v = dist[i-w+1] + 4
			}
			dist[i] = v
		}
	}
	// Backward pass
	for y := h - 1; y >= 0; y-- {
		for x := w - 1; x >= 0; x-- {
			i := y*w + x
			if dist[i] == 0 {
				continue
			}
			v := dist[i]
			if x+1 < w && dist[i+1]+3 < v {
				v = dist[i+1] + 3
			}
			if y+1 < h && dist[i+w]+3 < v {
				v = dist[i+w] + 3
			}
			if x+1 < w && y+1 < h && dist[i+w+1]+4 < v {
				v = dist[i+w+1] + 4
			}
			if x > 0 && y+1 < h && dist[i+w-1]+4 < v {
				v = dist[i+w-1] + 4
			}
			dist[i] = v
		}
	}
	// Collect ridge/medial-axis pixels (local maxima in 3x3 neighborhood)
	var radii []float64
	for y := 1; y < h-1; y++ {
		for x := 1; x < w-1; x++ {
			i := y*w + x
			v := dist[i]
			if v < 6 { // ignore 1-2px noise
				continue
			}
			if v >= dist[i-1] && v >= dist[i+1] && v >= dist[i-w] && v >= dist[i+w] {
				radii = append(radii, float64(v)/3.0)
			}
		}
	}
	if len(radii) < 4 {
		return 0
	}
	slices.Sort(radii)
	// Median ridge diameter = 2 * median radius
	return 2.0 * radii[len(radii)/2]
}

// endpointSilhouetteChecks compares frame 0 and frame N-1 inside crop to detect:
// - additive double-limb (old limb never disappeared while a new limb appeared)
// - mismatched limb shaft thickness (rotation-invariant medial-axis diameter ratio)
func endpointSilhouetteChecks(startImg, endImg *image.NRGBA, crop image.Rectangle) (retainedOld, addedNew, thickRatio float64) {
	b := crop.Intersect(startImg.Bounds()).Intersect(endImg.Bounds())
	w, h := b.Dx(), b.Dy()
	if w < 8 || h < 8 {
		return 0, 0, 1.0
	}
	m0 := make([]bool, w*h)
	m1 := make([]bool, w*h)
	only0 := make([]bool, w*h)
	only1 := make([]bool, w*h)
	c0, cInter, cOnly1, cOnly0 := 0, 0, 0, 0
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			a0 := startImg.NRGBAAt(b.Min.X+x, b.Min.Y+y).A > 24
			a1 := endImg.NRGBAAt(b.Min.X+x, b.Min.Y+y).A > 24
			idx := y*w + x
			m0[idx] = a0
			m1[idx] = a1
			if a0 {
				c0++
			}
			if a0 && a1 {
				cInter++
			} else if a0 && !a1 {
				only0[idx] = true
				cOnly0++
			} else if !a0 && a1 {
				only1[idx] = true
				cOnly1++
			}
		}
	}
	if c0 > 0 {
		retainedOld = float64(cInter) / float64(c0)
		addedNew = float64(cOnly1) / float64(c0)
	}
	thickRatio = 1.0
	if cOnly0 >= 200 && cOnly1 >= 200 {
		d0 := medialDiameter(only0, w, h)
		d1 := medialDiameter(only1, w, h)
		if d0 >= 6.0 && d1 >= 4.0 {
			thickRatio = d1 / d0
		}
	}
	return retainedOld, addedNew, thickRatio
}

func frameL1Diff(a, b *image.NRGBA, crop image.Rectangle) float64 {
	r := crop.Intersect(a.Bounds()).Intersect(b.Bounds())
	if r.Empty() {
		return 0
	}
	var sum float64
	n := r.Dx() * r.Dy()
	for y := r.Min.Y; y < r.Max.Y; y++ {
		oa := (y - a.Bounds().Min.Y) * a.Stride
		ob := (y - b.Bounds().Min.Y) * b.Stride
		for x := r.Min.X; x < r.Max.X; x++ {
			ia := (x - a.Bounds().Min.X) * 4
			ib := (x - b.Bounds().Min.X) * 4
			dr := math.Abs(float64(a.Pix[oa+ia]) - float64(b.Pix[ob+ib]))
			dg := math.Abs(float64(a.Pix[oa+ia+1]) - float64(b.Pix[ob+ib+1]))
			db := math.Abs(float64(a.Pix[oa+ia+2]) - float64(b.Pix[ob+ib+2]))
			da := math.Abs(float64(a.Pix[oa+ia+3]) - float64(b.Pix[ob+ib+3]))
			sum += (dr + dg + db + da) * 0.25
		}
	}
	return sum / float64(n)
}

func resizeNearest(src *image.NRGBA, crop image.Rectangle, dstW, dstH int) *image.NRGBA {
	dst := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.NRGBA{18, 16, 26, 255}), image.Point{}, draw.Src)
	b := src.Bounds()
	for dy := 0; dy < dstH; dy++ {
		sy := crop.Min.Y + int(float64(dy)*float64(crop.Dy())/float64(dstH))
		if sy < b.Min.Y || sy >= b.Max.Y {
			continue
		}
		for dx := 0; dx < dstW; dx++ {
			sx := crop.Min.X + int(float64(dx)*float64(crop.Dx())/float64(dstW))
			if sx < b.Min.X || sx >= b.Max.X {
				continue
			}
			c := src.NRGBAAt(sx, sy)
			// Composite over dark background for readable contact strip
			a := float64(c.A) / 255.0
			r := uint8(float64(c.R)*a + 18.0*(1.0-a))
			g := uint8(float64(c.G)*a + 16.0*(1.0-a))
			bl := uint8(float64(c.B)*a + 26.0*(1.0-a))
			dst.SetNRGBA(dx, dy, color.NRGBA{r, g, bl, 255})
		}
	}
	return dst
}

// AuditTransitionImages analyzes a sequence of rendered frames inside crop to detect:
//   - abrupt single-frame swap pops (PopRatio = MaxStepDiff / MedianStepDiff)
//   - double-contour / multi-finger ghosting during crossfades (PeakEdgeInflation)
//   - momentary semi-transparent opacity dips (MinAlphaRatio)
func AuditTransitionImages(imgs []*image.NRGBA, crop image.Rectangle, outDir string) (TransitionAuditReport, error) {
	if len(imgs) < 3 {
		return TransitionAuditReport{}, errors.New("transition-audit requires at least 3 frames")
	}
	b := imgs[0].Bounds()
	if crop.Empty() {
		crop = b
	}
	crop = crop.Intersect(b)
	if crop.Dx() < 8 || crop.Dy() < 8 {
		return TransitionAuditReport{}, errors.New("transition-audit crop is empty or too small")
	}

	n := len(imgs)
	edges := make([]int, n)
	alphas := make([]int, n)
	fgAreas := make([]int, n)
	steps := make([]float64, n)
	for i := 0; i < n; i++ {
		edges[i], alphas[i], fgAreas[i] = edgeAndAlphaStats(imgs[i], crop)
		if i > 0 {
			steps[i] = frameL1Diff(imgs[i-1], imgs[i], crop)
		}
	}

	baseEdge := max(edges[0], edges[n-1])
	if baseEdge < 1 {
		baseEdge = 1
	}
	baseAlpha := min(alphas[0], alphas[n-1])
	baseMaxArea := max(fgAreas[0], fgAreas[n-1])
	if baseMaxArea < 1 {
		baseMaxArea = 1
	}

	peakEdge, peakEdgeFrame := 0, 0
	peakArea, peakAreaFrame := 0, 0
	maxStep, maxStepFrame := 0.0, 0
	minAlphaRatio := 1.0
	activeSteps := make([]float64, 0, n-1)
	samples := make([]TransitionFrameSample, 0, n)

	for i := 0; i < n; i++ {
		infl := float64(edges[i]) / float64(baseEdge)
		if edges[i] > peakEdge {
			peakEdge = edges[i]
			peakEdgeFrame = i
		}
		if fgAreas[i] > peakArea {
			peakArea = fgAreas[i]
			peakAreaFrame = i
		}
		if i > 0 {
			if steps[i] > maxStep {
				maxStep = steps[i]
				maxStepFrame = i
			}
			if steps[i] > 0.05 {
				activeSteps = append(activeSteps, steps[i])
			}
		}
		if baseAlpha > 0 {
			ar := float64(alphas[i]) / float64(baseAlpha)
			if ar < minAlphaRatio {
				minAlphaRatio = ar
			}
		}
		samples = append(samples, TransitionFrameSample{
			Frame:         i,
			StepDiff:      math.Round(steps[i]*1000) / 1000,
			EdgePixels:    edges[i],
			EdgeInflation: math.Round(infl*1000) / 1000,
			AlphaMass:     alphas[i],
		})
	}

	medStep := 0.0
	if len(activeSteps) > 0 {
		slices.Sort(activeSteps)
		medStep = activeSteps[len(activeSteps)/2]
	}
	popRatio := 1.0
	if medStep > 1e-4 {
		popRatio = maxStep / medStep
	}
	peakInfl := float64(peakEdge) / float64(baseEdge)
	peakAreaInfl := float64(peakArea) / float64(baseMaxArea)
	retainedOld, addedNew, thickRatio := endpointSilhouetteChecks(imgs[0], imgs[n-1], crop)

	// RGB-based mid-transition translucent ghosting check (works even in front of 100% opaque hair/dress!).
	// Counts frames where a large fraction of endpoint-differing pixels sit in an intermediate translucent blend
	// far from BOTH start frame and end frame simultaneously.
	endDiffPx := 0
	for y := crop.Min.Y; y < crop.Max.Y; y++ {
		for x := crop.Min.X; x < crop.Max.X; x++ {
			c0 := imgs[0].NRGBAAt(x, y)
			c1 := imgs[n-1].NRGBAAt(x, y)
			d := math.Abs(float64(c0.R)-float64(c1.R)) + math.Abs(float64(c0.G)-float64(c1.G)) + math.Abs(float64(c0.B)-float64(c1.B)) + math.Abs(float64(c0.A)-float64(c1.A))
			if d > 54.0 {
				endDiffPx++
			}
		}
	}
	ghostFrames := 0
	peakMidGhost := 0.0
	peakMidGhostFrame := 0
	if endDiffPx >= 400 {
		for i := 1; i < n-1; i++ {
			midGhost := 0
			for y := crop.Min.Y; y < crop.Max.Y; y++ {
				for x := crop.Min.X; x < crop.Max.X; x++ {
					c0 := imgs[0].NRGBAAt(x, y)
					c1 := imgs[n-1].NRGBAAt(x, y)
					dEnd := math.Abs(float64(c0.R)-float64(c1.R)) + math.Abs(float64(c0.G)-float64(c1.G)) + math.Abs(float64(c0.B)-float64(c1.B)) + math.Abs(float64(c0.A)-float64(c1.A))
					if dEnd <= 54.0 {
						continue
					}
					ci := imgs[i].NRGBAAt(x, y)
					d0 := math.Abs(float64(ci.R)-float64(c0.R)) + math.Abs(float64(ci.G)-float64(c0.G)) + math.Abs(float64(ci.B)-float64(c0.B)) + math.Abs(float64(ci.A)-float64(c0.A))
					d1 := math.Abs(float64(ci.R)-float64(c1.R)) + math.Abs(float64(ci.G)-float64(c1.G)) + math.Abs(float64(ci.B)-float64(c1.B)) + math.Abs(float64(ci.A)-float64(c1.A))
					if d0 > 40.0 && d1 > 40.0 {
						midGhost++
					}
				}
			}
			gr := float64(midGhost) / float64(endDiffPx)
			if gr > peakMidGhost {
				peakMidGhost = gr
				peakMidGhostFrame = i
			}
			if gr >= 0.42 {
				ghostFrames++
			}
		}
	}

	var findings []TransitionAuditFinding
	score := 100.0
	addFinding := func(sev, code string, frame int, msg string, pen float64) {
		findings = append(findings, TransitionAuditFinding{Severity: sev, Code: code, Frame: frame, Message: msg})
		score -= pen
	}
	if maxStep > 0.35 && popRatio > 4.0 {
		addFinding("fail", "FAIL_POP_SPIKE", maxStepFrame, fmt.Sprintf("abrupt transition pop at frame %d: step diff %.2f is %.2fx median %.2f (>4.0x)", maxStepFrame, maxStep, popRatio, medStep), 30)
	} else if maxStep > 0.35 && popRatio > 2.8 {
		addFinding("warn", "WARN_POP_SPIKE", maxStepFrame, fmt.Sprintf("uneven transition velocity at frame %d: step diff %.2f is %.2fx median %.2f (>2.8x)", maxStepFrame, maxStep, popRatio, medStep), 14)
	}
	if peakInfl > 1.24 {
		addFinding("fail", "FAIL_DOUBLE_CONTOUR", peakEdgeFrame, fmt.Sprintf("double-contour/ghosting at frame %d: edge pixels inflated %.2fx vs endpoints (%d vs %d)", peakEdgeFrame, peakInfl, peakEdge, baseEdge), 30)
	} else if peakInfl > 1.13 {
		addFinding("warn", "WARN_DOUBLE_CONTOUR", peakEdgeFrame, fmt.Sprintf("mild double-contour ghosting at frame %d: edge pixels inflated %.2fx vs endpoints (%d vs %d)", peakEdgeFrame, peakInfl, peakEdge, baseEdge), 14)
	}
	if peakAreaInfl > 1.18 {
		addFinding("fail", "FAIL_MID_GHOST_AREA_SWELL", peakAreaFrame, fmt.Sprintf("simultaneous dual-limb ghosting at frame %d: foreground area swells %.2fx vs endpoints (%d vs %d)", peakAreaFrame, peakAreaInfl, peakArea, baseMaxArea), 28)
	} else if peakAreaInfl > 1.10 {
		addFinding("warn", "WARN_MID_GHOST_AREA_SWELL", peakAreaFrame, fmt.Sprintf("mid-transition silhouette area swells %.2fx at frame %d", peakAreaInfl, peakAreaFrame), 12)
	}
	if retainedOld > 0.90 && addedNew > 0.18 {
		addFinding("fail", "FAIL_ADDITIVE_DOUBLE_LIMB", n-1, fmt.Sprintf("unhidden old limb/sleeve at end frame: %.1f%% of start silhouette remained while %.1f%% brand-new silhouette appeared (double-limb clipping)", retainedOld*100, addedNew*100), 35)
	}
	if ghostFrames >= 5 && float64(ghostFrames)/float64(max(1, n-2)) > 0.22 {
		addFinding("fail", "FAIL_PROLONGED_TRANSLUCENT_GHOST", peakMidGhostFrame, fmt.Sprintf("prolonged translucent crossfade ghosting across %d/%d frames (peak %.0f%% of swapped pixels blended mid-fade at frame %d)", ghostFrames, n, peakMidGhost*100, peakMidGhostFrame), 28)
	} else if ghostFrames >= 4 && peakMidGhost > 0.65 {
		addFinding("warn", "WARN_TRANSLUCENT_GHOST", peakMidGhostFrame, fmt.Sprintf("noticeable translucent crossfade across %d frames (peak %.0f%% at frame %d)", ghostFrames, peakMidGhost*100, peakMidGhostFrame), 12)
	}
	if thickRatio < 0.72 || thickRatio > 1.42 {
		addFinding("fail", "FAIL_LIMB_THICKNESS_MISMATCH", n-1, fmt.Sprintf("swapped limb medial thickness ratio %.2fx outside [0.72, 1.42] vs default limb", thickRatio), 26)
	} else if thickRatio < 0.80 || thickRatio > 1.28 {
		addFinding("warn", "WARN_LIMB_THICKNESS_MISMATCH", n-1, fmt.Sprintf("swapped limb medial thickness ratio %.2fx outside ideal [0.80, 1.28]", thickRatio), 10)
	}
	if minAlphaRatio < 0.85 {
		addFinding("warn", "WARN_ALPHA_DIP", 0, fmt.Sprintf("opacity mass dips to %.1f%% of endpoints (translucent crossfade ghosting)", minAlphaRatio*100), 12)
	}
	if score < 0 {
		score = 0
	}
	status := "pass"
	for _, f := range findings {
		if f.Severity == "fail" {
			status = "fail"
			break
		}
		if f.Severity == "warn" {
			status = "warn"
		}
	}

	rep := TransitionAuditReport{
		Status:                 status,
		SmoothnessScore:        math.Round(score*10) / 10,
		Frames:                 n,
		Crop:                   [4]int{crop.Min.X, crop.Min.Y, crop.Dx(), crop.Dy()},
		MedianStepDiff:         math.Round(medStep*1000) / 1000,
		MaxStepDiff:            math.Round(maxStep*1000) / 1000,
		MaxStepFrame:           maxStepFrame,
		PopRatio:               math.Round(popRatio*100) / 100,
		BaselineEdgeCount:      baseEdge,
		PeakEdgeCount:          peakEdge,
		PeakEdgeFrame:          peakEdgeFrame,
		PeakEdgeInflation:      math.Round(peakInfl*1000) / 1000,
		MinAlphaRatio:          math.Round(minAlphaRatio*1000) / 1000,
		PeakAreaInflation:      math.Round(peakAreaInfl*1000) / 1000,
		PeakAreaFrame:          peakAreaFrame,
		RetainedOldRatio:       math.Round(retainedOld*1000) / 1000,
		AddedNewRatio:          math.Round(addedNew*1000) / 1000,
		EndpointThicknessRatio: math.Round(thickRatio*1000) / 1000,
		GhostFrames:            ghostFrames,
		PeakMidGhostRatio:      math.Round(peakMidGhost*1000) / 1000,
		Findings:               findings,
		Samples:                samples,
	}

	if outDir != "" {
		if err := os.MkdirAll(outDir, 0o755); err != nil {
			return TransitionAuditReport{}, err
		}
		// Pick 7 key frames spanning [0..n-1], ensuring peakEdgeFrame & maxStepFrame are included!
		pickSet := map[int]bool{0: true, n - 1: true, peakEdgeFrame: true, maxStepFrame: true}
		for k := 1; k <= 5; k++ {
			pickSet[(k*(n-1))/6] = true
		}
		picks := make([]int, 0, len(pickSet))
		for idx := range pickSet {
			picks = append(picks, idx)
		}
		slices.Sort(picks)
		if len(picks) > 8 {
			picks = picks[:8]
		}
		cellW := 220
		cellH := int(math.Round(float64(cellW) * float64(crop.Dy()) / float64(crop.Dx())))
		if cellH < 120 {
			cellH = 120
		}
		gap := 8
		strip := image.NewNRGBA(image.Rect(0, 0, len(picks)*cellW+(len(picks)+1)*gap, cellH+2*gap))
		draw.Draw(strip, strip.Bounds(), image.NewUniform(color.NRGBA{14, 12, 20, 255}), image.Point{}, draw.Src)
		for ci, fi := range picks {
			tile := resizeNearest(imgs[fi], crop, cellW, cellH)
			x0 := gap + ci*(cellW+gap)
			draw.Draw(strip, image.Rect(x0, gap, x0+cellW, gap+cellH), tile, image.Point{}, draw.Src)
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, strip); err != nil {
			return TransitionAuditReport{}, err
		}
		stripPath := filepath.Join(outDir, "transition-strip.png")
		if err := os.WriteFile(stripPath, buf.Bytes(), 0o644); err != nil {
			return TransitionAuditReport{}, err
		}
		rep.StripPath = stripPath

		raw, err := json.MarshalIndent(rep, "", "  ")
		if err != nil {
			return TransitionAuditReport{}, err
		}
		repPath := filepath.Join(outDir, "transition-audit.json")
		if err := os.WriteFile(repPath, append(raw, '\n'), 0o644); err != nil {
			return TransitionAuditReport{}, err
		}
		rep.ReportPath = repPath
	}
	return rep, nil
}

// AuditTransitionDir audits a directory of rendered PNG frames directly.
func AuditTransitionDir(framesDir string, crop image.Rectangle, outDir string) (TransitionAuditReport, error) {
	entries, err := os.ReadDir(framesDir)
	if err != nil {
		return TransitionAuditReport{}, err
	}
	var paths []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ".png") {
			paths = append(paths, filepath.Join(framesDir, e.Name()))
		}
	}
	slices.Sort(paths)
	imgs := make([]*image.NRGBA, 0, len(paths))
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil {
			return TransitionAuditReport{}, err
		}
		im, err := png.Decode(bytes.NewReader(raw))
		if err != nil {
			return TransitionAuditReport{}, err
		}
		imgs = append(imgs, toNRGBA(im))
	}
	return AuditTransitionImages(imgs, crop, outDir)
}

// AuditTransitionSDK renders a timeline through the native Inochi2D SDK and audits transition smoothness.
func (m *Model) AuditTransitionSDK(ctx context.Context, timeline *Timeline, width, height int, zoom float32, crop image.Rectangle, outDir string) (TransitionAuditReport, error) {
	if timeline == nil || len(timeline.Frames) < 3 {
		return TransitionAuditReport{}, errors.New("transition-audit requires a timeline with at least 3 frames")
	}
	if width <= 0 {
		width = 1024
	}
	if height <= 0 {
		height = 1536
	}
	if zoom <= 0 {
		zoom = 1.0
	}
	poses, err := m.Poses(*timeline)
	if err != nil {
		return TransitionAuditReport{}, err
	}
	r, err := Start(ctx, m)
	if err != nil {
		return TransitionAuditReport{}, err
	}
	defer r.Close()
	dt := float32(1.0 / float64(timeline.FPS))
	imgs := make([]*image.NRGBA, 0, len(poses))
	for i, pose := range poses {
		im, err := r.Render(Frame{
			Width:  width,
			Height: height,
			Zoom:   zoom,
			Reset:  i == 0,
			Delta:  dt,
			Pose:   pose,
		})
		if err != nil {
			return TransitionAuditReport{}, err
		}
		imgs = append(imgs, toNRGBA(im))
	}
	return AuditTransitionImages(imgs, crop, outDir)
}
