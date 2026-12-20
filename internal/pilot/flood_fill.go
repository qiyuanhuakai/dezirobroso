package pilot

import (
	"context"
	"fmt"
	"image"
	"math"
	"slices"
	"strconv"
	"strings"
)

const (
	MaxFloodGapClosePx        = 16
	MinFloodExpandPx          = -4
	MaxFloodExpandPx          = 8
	defaultFloodAlphaThresh   = 32
	defaultFloodSimplifyTol   = 0.5
	maxFloodColorTolerance    = 512.0
)

// FloodFillOptions configures reference lineart flood fill with morphological
// gap closing, expansion/contraction, and closed SVG contour extraction.
type FloodFillOptions struct {
	SeedX             float64  `json:"seed_x"`
	SeedY             float64  `json:"seed_y"`
	SourceLayers      []string `json:"source_layers,omitempty"`
	GapClosePx        int      `json:"gap_close_px,omitempty"`
	AlphaThreshold    uint8    `json:"alpha_threshold,omitempty"`
	ColorTolerance    float64  `json:"color_tolerance,omitempty"`
	ExpandPx          int      `json:"expand_px,omitempty"`
	SimplifyTolerance float64  `json:"simplify_tolerance,omitempty"`
	AllowBorder       bool     `json:"allow_border,omitempty"`
}

// FloodFillResult holds the traced closed SVG contour path and region metrics
// produced by FloodFillFromImage or FloodFillFromRevision.
type FloodFillResult struct {
	Path          string     `json:"path"`
	PixelCount    int        `json:"pixel_count"`
	Bounds        BoundsInfo `json:"bounds"`
	TouchedBorder bool       `json:"touched_border"`
}

// FloodFillFromRevision renders the requested source layers (or all visible
// non-reference layers when SourceLayers is empty) at scale 1 and runs
// FloodFillFromImage on the resulting reference image.
func FloodFillFromRevision(ctx context.Context, rev Revision, opts FloodFillOptions) (FloodFillResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return FloodFillResult{}, err
	}
	if err := floodValidateOptions(opts); err != nil {
		return FloodFillResult{}, err
	}

	var ref *image.NRGBA
	var err error
	if len(opts.SourceLayers) == 0 {
		if err := rev.CheckRender("full", ""); err != nil {
			return FloodFillResult{}, err
		}
		ref, err = RenderDrawingAtScale(ctx, rev, "", 1)
		if err != nil {
			return FloodFillResult{}, err
		}
	} else {
		want := make(map[string]bool, len(opts.SourceLayers))
		for _, id := range opts.SourceLayers {
			if err := rev.CheckRender("full", id); err != nil {
				return FloodFillResult{}, err
			}
			want[id] = true
		}
		ref, err = renderDrawing(ctx, rev, "full", func(layer Layer, _ int) bool {
			return want[layer.ID]
		})
		if err != nil {
			return FloodFillResult{}, err
		}
	}
	return FloodFillFromImage(ctx, ref, opts)
}

// FloodFillFromImage runs morphological gap-closing flood fill from
// (opts.SeedX, opts.SeedY) on ref and traces exact closed SVG contours (outer
// boundary plus interior holes) via Marching Squares and Douglas-Peucker
// simplification.
func FloodFillFromImage(ctx context.Context, ref *image.NRGBA, opts FloodFillOptions) (FloodFillResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return FloodFillResult{}, err
	}
	if err := floodValidateOptions(opts); err != nil {
		return FloodFillResult{}, err
	}
	if ref == nil || ref.Bounds().Empty() {
		return FloodFillResult{}, fmt.Errorf("E_SCHEMA: flood fill reference image is empty")
	}

	b := ref.Bounds()
	w, h := b.Dx(), b.Dy()
	sx := int(math.Floor(opts.SeedX))
	sy := int(math.Floor(opts.SeedY))
	if sx < b.Min.X || sx >= b.Max.X || sy < b.Min.Y || sy >= b.Max.Y {
		return FloodFillResult{}, fmt.Errorf("E_SCHEMA: flood fill seed (%.2f, %.2f) is outside image bounds [%d,%d)x[%d,%d)",
			opts.SeedX, opts.SeedY, b.Min.X, b.Max.X, b.Min.Y, b.Max.Y)
	}
	lx, ly := sx-b.Min.X, sy-b.Min.Y

	alphaThresh := opts.AlphaThreshold
	if alphaThresh == 0 {
		alphaThresh = defaultFloodAlphaThresh
	}
	simplifyTol := opts.SimplifyTolerance
	if simplifyTol == 0 {
		simplifyTol = defaultFloodSimplifyTol
	}

	seedOff := ref.PixOffset(sx, sy)
	seedR := float64(ref.Pix[seedOff])
	seedG := float64(ref.Pix[seedOff+1])
	seedB := float64(ref.Pix[seedOff+2])
	seedA := ref.Pix[seedOff+3]

	// Build initial binary barrier mask.
	// - When seed is transparent (seedA < alphaThresh): standard lineart mode,
	//   where any pixel with alpha >= alphaThresh is a barrier.
	// - When seed is opaque/filled (seedA >= alphaThresh): color-region mode if
	//   ColorTolerance > 0 (pixels with alpha < alphaThresh or RGB Euclidean
	//   distance > ColorTolerance are barriers); otherwise seed sits on a barrier.
	colorMode := seedA >= alphaThresh
	if colorMode && opts.ColorTolerance <= 0 {
		return FloodFillResult{}, fmt.Errorf("E_FLOOD_SEED_BLOCKED: seed (%.2f, %.2f) lies on a barrier pixel (alpha=%d >= threshold=%d); set color_tolerance > 0 to fill opaque color regions",
			opts.SeedX, opts.SeedY, seedA, alphaThresh)
	}
	tolSq := opts.ColorTolerance * opts.ColorTolerance

	barrier := make([]uint8, w*h)
	for y := range h {
		if y&63 == 0 {
			if err := ctx.Err(); err != nil {
				return FloodFillResult{}, err
			}
		}
		rowOff := ref.PixOffset(b.Min.X, b.Min.Y+y)
		rowIdx := y * w
		for x := range w {
			p := ref.Pix[rowOff+4*x : rowOff+4*x+4 : rowOff+4*x+4]
			a := p[3]
			if !colorMode {
				if a >= alphaThresh {
					barrier[rowIdx+x] = 1
				}
			} else {
				if a < alphaThresh {
					barrier[rowIdx+x] = 1
					continue
				}
				dr := float64(p[0]) - seedR
				dg := float64(p[1]) - seedG
				db := float64(p[2]) - seedB
				if dr*dr+dg*dg+db*db > tolSq {
					barrier[rowIdx+x] = 1
				}
			}
		}
	}

	// 4-connected BFS flood fill with optional gap closing.
	// When GapClosePx > 0, we dilate the barrier in L_inf (Chebyshev) by r to
	// seal gaps up to 2*r px even on 1px-thin lineart, flood-fill the sealed
	// core, and then reclaim the r-pixel margin up to the exact original
	// barrier via L_inf dilation masked by !barrier. Because every pixel in the
	// core has L_inf distance > r from every barrier pixel, reclaiming cannot
	// jump over 1px walls, preserves sharp 90° interior corners, and stops
	// cleanly along the straight chord across sealed gaps.
	filled := make([]uint8, w*h)
	touchedBorder := false

	if opts.GapClosePx == 0 {
		if barrier[ly*w+lx] != 0 {
			return FloodFillResult{}, fmt.Errorf("E_FLOOD_SEED_BLOCKED: seed (%.2f, %.2f) lies on a barrier pixel", opts.SeedX, opts.SeedY)
		}
		var err error
		touchedBorder, err = floodBFS4(ctx, barrier, filled, w, h, lx, ly, opts.AllowBorder, opts.SeedX, opts.SeedY)
		if err != nil {
			return FloodFillResult{TouchedBorder: touchedBorder}, err
		}
	} else {
		if err := ctx.Err(); err != nil {
			return FloodFillResult{}, err
		}
		r := opts.GapClosePx
		dilatedBarrier := floodMorphDilateChebyshev(barrier, w, h, r)
		coreSeedX, coreSeedY := lx, ly
		foundCore := dilatedBarrier[ly*w+lx] == 0

		if !foundCore {
			// Seed is open in the original barrier but within r pixels of a wall.
			// Search within !barrier for the nearest core pixel, or fill directly
			// if the entire enclosed pocket is narrower than 2*r.
			pocket, pocketClosed, pocketBorder, cx, cy, okCore, err := floodFindCoreOrPocket(ctx, barrier, dilatedBarrier, w, h, lx, ly, r)
			if err != nil {
				return FloodFillResult{}, err
			}
			if okCore {
				coreSeedX, coreSeedY = cx, cy
				foundCore = true
			} else if pocketClosed {
				if pocketBorder && !opts.AllowBorder {
					return FloodFillResult{TouchedBorder: true}, fmt.Errorf(
						"E_FLOOD_OPEN_REGION: flood fill from (%.2f, %.2f) reached canvas border; close the lineart gap, increase gap_close_px, or set allow_border=true",
						opts.SeedX, opts.SeedY)
				}
				filled = pocket
				touchedBorder = pocketBorder
			} else {
				return FloodFillResult{}, fmt.Errorf("E_FLOOD_SEED_BLOCKED: seed (%.2f, %.2f) is blocked after gap closing (gap_close_px=%d)",
					opts.SeedX, opts.SeedY, opts.GapClosePx)
			}
		}

		if foundCore {
			coreFilled := make([]uint8, w*h)
			var err error
			touchedBorder, err = floodBFS4(ctx, dilatedBarrier, coreFilled, w, h, coreSeedX, coreSeedY, opts.AllowBorder, opts.SeedX, opts.SeedY)
			if err != nil {
				return FloodFillResult{TouchedBorder: touchedBorder}, err
			}
			filled = floodMorphDilateChebyshev(coreFilled, w, h, r)
			for i, bVal := range barrier {
				if bVal != 0 {
					filled[i] = 0
				}
			}
			// Re-check border contact after reclaiming the r-pixel margin.
			if !touchedBorder {
				for x := range w {
					if filled[x] != 0 || filled[(h-1)*w+x] != 0 {
						touchedBorder = true
						break
					}
				}
			}
			if !touchedBorder {
				for y := range h {
					if filled[y*w] != 0 || filled[y*w+w-1] != 0 {
						touchedBorder = true
						break
					}
				}
			}
			if touchedBorder && !opts.AllowBorder {
				return FloodFillResult{TouchedBorder: true}, fmt.Errorf(
					"E_FLOOD_OPEN_REGION: flood fill from (%.2f, %.2f) reached canvas border; close the lineart gap, increase gap_close_px, or set allow_border=true",
					opts.SeedX, opts.SeedY)
			}
		}
	}

	// Optional expand/contract pass.
	if opts.ExpandPx > 0 {
		filled = floodMorphDilate(filled, w, h, opts.ExpandPx)
	} else if opts.ExpandPx < 0 {
		filled = floodMorphErodeZeroOutside(filled, w, h, -opts.ExpandPx)
	}

	if err := ctx.Err(); err != nil {
		return FloodFillResult{}, err
	}

	// Compute region count, bounds, and centroid.
	pixelCount := 0
	minX, minY := w, h
	maxX, maxY := -1, -1
	var sumX, sumY float64
	for y := range h {
		row := filled[y*w : (y+1)*w]
		for x, v := range row {
			if v == 0 {
				continue
			}
			pixelCount++
			if x < minX {
				minX = x
			}
			if x > maxX {
				maxX = x
			}
			if y < minY {
				minY = y
			}
			if y > maxY {
				maxY = y
			}
			sumX += float64(b.Min.X+x) + 0.5
			sumY += float64(b.Min.Y+y) + 0.5
		}
	}
	if pixelCount == 0 {
		return FloodFillResult{TouchedBorder: touchedBorder}, fmt.Errorf("E_FLOOD_EMPTY: flood fill region collapsed to zero pixels")
	}

	bounds := BoundsInfo{
		MinX:     float64(b.Min.X + minX),
		MinY:     float64(b.Min.Y + minY),
		MaxX:     float64(b.Min.X + maxX + 1),
		MaxY:     float64(b.Min.Y + maxY + 1),
		X:        float64(b.Min.X + minX),
		Y:        float64(b.Min.Y + minY),
		Width:    float64(maxX - minX + 1),
		Height:   float64(maxY - minY + 1),
		Centroid: [2]float64{sumX / float64(pixelCount), sumY / float64(pixelCount)},
	}

	// Trace closed contours (outer + holes) with Marching Squares + Douglas-Peucker.
	contours := floodTraceMarchingSquares(filled, w, h, minX, minY, maxX+1, maxY+1, b.Min.X, b.Min.Y)
	if len(contours) == 0 {
		return FloodFillResult{TouchedBorder: touchedBorder}, fmt.Errorf("E_FLOOD_EMPTY: contour tracing produced no closed loops")
	}

	simplified := make([][]vec2, 0, len(contours))
	for _, loop := range contours {
		clean := floodRemoveCollinear(loop)
		simp := floodSimplifyClosedLoop(clean, simplifyTol)
		if len(simp) < 3 {
			simp = clean
		}
		if len(simp) >= 3 {
			simplified = append(simplified, simp)
		}
	}
	if len(simplified) == 0 {
		return FloodFillResult{TouchedBorder: touchedBorder}, fmt.Errorf("E_FLOOD_EMPTY: simplified contours collapsed")
	}

	// Sort deterministically: largest absolute area first (outer boundaries before holes).
	slices.SortFunc(simplified, func(a, b []vec2) int {
		aa := math.Abs(vec2SignedArea(a))
		ab := math.Abs(vec2SignedArea(b))
		if aa != ab {
			if aa > ab {
				return -1
			}
			return 1
		}
		if a[0].y != b[0].y {
			if a[0].y < b[0].y {
				return -1
			}
			return 1
		}
		if a[0].x < b[0].x {
			return -1
		}
		if a[0].x > b[0].x {
			return 1
		}
		return 0
	})

	svgPath := floodContoursToSVGPath(simplified)
	return FloodFillResult{
		Path:          svgPath,
		PixelCount:    pixelCount,
		Bounds:        bounds,
		TouchedBorder: touchedBorder,
	}, nil
}

func floodValidateOptions(opts FloodFillOptions) error {
	if math.IsNaN(opts.SeedX) || math.IsInf(opts.SeedX, 0) || math.IsNaN(opts.SeedY) || math.IsInf(opts.SeedY, 0) {
		return fmt.Errorf("E_SCHEMA: flood fill seed coordinates must be finite")
	}
	if opts.GapClosePx < 0 || opts.GapClosePx > MaxFloodGapClosePx {
		return fmt.Errorf("E_SCHEMA: gap_close_px must be in [0, %d], got %d", MaxFloodGapClosePx, opts.GapClosePx)
	}
	if opts.ExpandPx < MinFloodExpandPx || opts.ExpandPx > MaxFloodExpandPx {
		return fmt.Errorf("E_SCHEMA: expand_px must be in [%d, %d], got %d", MinFloodExpandPx, MaxFloodExpandPx, opts.ExpandPx)
	}
	if math.IsNaN(opts.ColorTolerance) || math.IsInf(opts.ColorTolerance, 0) || opts.ColorTolerance < 0 || opts.ColorTolerance > maxFloodColorTolerance {
		return fmt.Errorf("E_SCHEMA: color_tolerance must be finite and in [0, %g]", maxFloodColorTolerance)
	}
	if math.IsNaN(opts.SimplifyTolerance) || math.IsInf(opts.SimplifyTolerance, 0) || opts.SimplifyTolerance < 0 || opts.SimplifyTolerance > 64 {
		return fmt.Errorf("E_SCHEMA: simplify_tolerance must be finite and in [0, 64]")
	}
	return nil
}

// floodSquaredEDT computes the exact 2D squared Euclidean distance from every
// pixel to the nearest pixel where target == true, in O(w*h) time using the
// Felzenszwalb-Huttenlocher separable lower-envelope parabola algorithm.
func floodSquaredEDT(mask []uint8, w, h int, targetVal uint8) []float64 {
	const inf = 1e18
	n := w * h
	tmp := make([]float64, n)

	// Pass 1: 1D EDT along each column.
	fCol := make([]float64, h)
	dCol := make([]float64, h)
	v := make([]int, max(w, h))
	z := make([]float64, max(w, h)+1)

	for x := range w {
		for y := range h {
			if mask[y*w+x] == targetVal {
				fCol[y] = 0
			} else {
				fCol[y] = inf
			}
		}
		floodEDT1D(fCol, dCol, v, z, h)
		for y := range h {
			tmp[y*w+x] = dCol[y]
		}
	}

	// Pass 2: 1D EDT along each row.
	out := make([]float64, n)
	for y := range h {
		row := tmp[y*w : (y+1)*w]
		dst := out[y*w : (y+1)*w]
		floodEDT1D(row, dst, v, z, w)
	}
	return out
}

func floodEDT1D(f, d []float64, v []int, z []float64, n int) {
	const inf = 1e18
	k := 0
	v[0] = 0
	z[0] = -inf
	z[1] = inf
	for q := 1; q < n; q++ {
		if f[q] >= inf {
			continue
		}
		for {
			r := v[k]
			if f[r] >= inf {
				v[k] = q
				break
			}
			s := ((f[q] + float64(q*q)) - (f[r] + float64(r*r))) / float64(2*(q-r))
			if s <= z[k] {
				k--
				if k < 0 {
					k = 0
					v[0] = q
					break
				}
				continue
			}
			k++
			v[k] = q
			z[k] = s
			z[k+1] = inf
			break
		}
	}
	if f[v[0]] >= inf {
		for q := range n {
			d[q] = inf
		}
		return
	}
	k = 0
	for q := range n {
		for z[k+1] < float64(q) {
			k++
		}
		dx := float64(q - v[k])
		d[q] = dx*dx + f[v[k]]
	}
}

// floodMorphDilate dilates non-zero pixels in mask by a Euclidean disk of radius r.
func floodMorphDilate(mask []uint8, w, h, r int) []uint8 {
	if r <= 0 {
		out := make([]uint8, len(mask))
		copy(out, mask)
		return out
	}
	distSq := floodSquaredEDT(mask, w, h, 1)
	thresh := float64(r*r) + 1e-6
	out := make([]uint8, w*h)
	for i, d := range distSq {
		if d <= thresh {
			out[i] = 1
		}
	}
	return out
}

func floodBFS4(ctx context.Context, barrier, filled []uint8, w, h, lx, ly int, allowBorder bool, seedX, seedY float64) (bool, error) {
	queue := make([]int, 0, 1024)
	seedIdx := ly*w + lx
	filled[seedIdx] = 1
	queue = append(queue, seedIdx)
	touchedBorder := false

	for head := 0; head < len(queue); head++ {
		if head&4095 == 0 {
			if err := ctx.Err(); err != nil {
				return touchedBorder, err
			}
		}
		idx := queue[head]
		y := idx / w
		x := idx - y*w
		if x == 0 || x == w-1 || y == 0 || y == h-1 {
			touchedBorder = true
			if !allowBorder {
				return true, fmt.Errorf(
					"E_FLOOD_OPEN_REGION: flood fill from (%.2f, %.2f) reached canvas border; close the lineart gap, increase gap_close_px, or set allow_border=true",
					seedX, seedY)
			}
		}
		if x > 0 {
			n := idx - 1
			if filled[n] == 0 && barrier[n] == 0 {
				filled[n] = 1
				queue = append(queue, n)
			}
		}
		if x+1 < w {
			n := idx + 1
			if filled[n] == 0 && barrier[n] == 0 {
				filled[n] = 1
				queue = append(queue, n)
			}
		}
		if y > 0 {
			n := idx - w
			if filled[n] == 0 && barrier[n] == 0 {
				filled[n] = 1
				queue = append(queue, n)
			}
		}
		if y+1 < h {
			n := idx + w
			if filled[n] == 0 && barrier[n] == 0 {
				filled[n] = 1
				queue = append(queue, n)
			}
		}
	}
	return touchedBorder, nil
}

// floodFindCoreOrPocket walks from an open seed that falls inside the r-pixel
// dilated wall margin to locate the nearest core pixel (!dilatedBarrier), or
// detects when the entire enclosed pocket is narrower than 2*r.
func floodFindCoreOrPocket(ctx context.Context, barrier, dilatedBarrier []uint8, w, h, lx, ly, r int) (
	pocket []uint8, pocketClosed bool, touchedBorder bool, coreX, coreY int, foundCore bool, err error,
) {
	maxSteps := 2*r + 2
	visited := make([]uint8, w*h)
	type node struct{ idx, dist int }
	queue := make([]node, 0, 128)
	start := ly*w + lx
	visited[start] = 1
	queue = append(queue, node{start, 0})
	hitCap := false

	for head := 0; head < len(queue); head++ {
		if head&1023 == 0 {
			if err = ctx.Err(); err != nil {
				return nil, false, false, 0, 0, false, err
			}
		}
		cur := queue[head]
		y := cur.idx / w
		x := cur.idx - y*w
		if x == 0 || x == w-1 || y == 0 || y == h-1 {
			touchedBorder = true
		}
		if dilatedBarrier[cur.idx] == 0 {
			return nil, false, touchedBorder, x, y, true, nil
		}
		if cur.dist >= maxSteps {
			hitCap = true
			continue
		}
		nd := cur.dist + 1
		push := func(n int) {
			if visited[n] == 0 && barrier[n] == 0 {
				visited[n] = 1
				queue = append(queue, node{n, nd})
			}
		}
		if x > 0 {
			push(cur.idx - 1)
		}
		if x+1 < w {
			push(cur.idx + 1)
		}
		if y > 0 {
			push(cur.idx - w)
		}
		if y+1 < h {
			push(cur.idx + w)
		}
	}
	return visited, !hitCap, touchedBorder, 0, 0, false, nil
}

// floodMorphDilateChebyshev dilates non-zero pixels in mask by a (2r+1)x(2r+1)
// square structuring element (L_inf ball of radius r) in exact O(w*h) time via
// separable horizontal + vertical prefix-sum passes.
func floodMorphDilateChebyshev(mask []uint8, w, h, r int) []uint8 {
	if r <= 0 {
		out := make([]uint8, len(mask))
		copy(out, mask)
		return out
	}
	tmp := make([]uint8, w*h)
	// Horizontal sliding window count.
	for y := range h {
		row := mask[y*w : (y+1)*w]
		dst := tmp[y*w : (y+1)*w]
		cnt := 0
		hiInit := min(w-1, r)
		for x := 0; x <= hiInit; x++ {
			if row[x] != 0 {
				cnt++
			}
		}
		for x := range w {
			if cnt > 0 {
				dst[x] = 1
			}
			if x-r >= 0 && row[x-r] != 0 {
				cnt--
			}
			if x+r+1 < w && row[x+r+1] != 0 {
				cnt++
			}
		}
	}
	// Vertical sliding window count.
	out := make([]uint8, w*h)
	for x := range w {
		cnt := 0
		hiInit := min(h-1, r)
		for y := 0; y <= hiInit; y++ {
			if tmp[y*w+x] != 0 {
				cnt++
			}
		}
		for y := range h {
			if cnt > 0 {
				out[y*w+x] = 1
			}
			if y-r >= 0 && tmp[(y-r)*w+x] != 0 {
				cnt--
			}
			if y+r+1 < h && tmp[(y+r+1)*w+x] != 0 {
				cnt++
			}
		}
	}
	return out
}

// floodMorphErodeZeroOutside erodes non-zero pixels in mask by a Euclidean disk
// of radius r, treating out-of-bounds pixels as 0.
func floodMorphErodeZeroOutside(mask []uint8, w, h, r int) []uint8 {
	if r <= 0 {
		out := make([]uint8, len(mask))
		copy(out, mask)
		return out
	}
	// Pad with a 1-pixel ring of zeros so canvas borders also erode inward.
	pw, ph := w+2, h+2
	padded := make([]uint8, pw*ph)
	for y := range h {
		copy(padded[(y+1)*pw+1:(y+1)*pw+1+w], mask[y*w:(y+1)*w])
	}
	distSq := floodSquaredEDT(padded, pw, ph, 0)
	thresh := float64(r*r) + 1e-6
	out := make([]uint8, w*h)
	for y := range h {
		for x := range w {
			if distSq[(y+1)*pw+(x+1)] > thresh {
				out[y*w+x] = 1
			}
		}
	}
	return out
}

type floodGridPt struct {
	x2, y2 int // exact half-pixel coordinates (2*x, 2*y)
}

// floodTraceMarchingSquares extracts exact closed loops (outer boundaries
// clockwise, holes counter-clockwise in screen +Y-down coordinates) using
// Marching Squares on pixel centers. Every vertex lies on an exact half-integer
// coordinate so edge stitching is topologically exact with zero tolerance error.
func floodTraceMarchingSquares(filled []uint8, w, h, minX, minY, maxX, maxY, offX, offY int) [][]vec2 {
	inside := func(x, y int) bool {
		if x < 0 || x >= w || y < 0 || y >= h {
			return false
		}
		return filled[y*w+x] != 0
	}

	nextOf := make(map[floodGridPt]floodGridPt, (maxX-minX+maxY-minY)*4)
	addEdge := func(ax2, ay2, bx2, by2 int) {
		nextOf[floodGridPt{ax2, ay2}] = floodGridPt{bx2, by2}
	}

	// Cells span [minX-1 .. maxX-1] x [minY-1 .. maxY-1].
	// For cell (cx, cy), corners are pixel centers (cx+0.5, cy+0.5) .. (cx+1.5, cy+1.5).
	// Doubled edge midpoint coordinates:
	//   T = (2*cx + 2, 2*cy + 1)
	//   R = (2*cx + 3, 2*cy + 2)
	//   B = (2*cx + 2, 2*cy + 3)
	//   L = (2*cx + 1, 2*cy + 2)
	for cy := minY - 1; cy < maxY; cy++ {
		for cx := minX - 1; cx < maxX; cx++ {
			var code uint8
			if inside(cx, cy) {
				code |= 8 // TL
			}
			if inside(cx+1, cy) {
				code |= 4 // TR
			}
			if inside(cx+1, cy+1) {
				code |= 2 // BR
			}
			if inside(cx, cy+1) {
				code |= 1 // BL
			}
			if code == 0 || code == 15 {
				continue
			}

			tx, ty := 2*cx+2, 2*cy+1
			rx, ry := 2*cx+3, 2*cy+2
			bx, by := 2*cx+2, 2*cy+3
			lx, ly := 2*cx+1, 2*cy+2

			// Oriented with filled region on the RIGHT in screen coords (+X right, +Y down).
			// Saddle cases 5 and 10 separate diagonal 1s to match 4-connected BFS.
			switch code {
			case 1:
				addEdge(lx, ly, bx, by)
			case 2:
				addEdge(bx, by, rx, ry)
			case 3:
				addEdge(lx, ly, rx, ry)
			case 4:
				addEdge(rx, ry, tx, ty)
			case 5:
				addEdge(lx, ly, bx, by)
				addEdge(rx, ry, tx, ty)
			case 6:
				addEdge(bx, by, tx, ty)
			case 7:
				addEdge(lx, ly, tx, ty)
			case 8:
				addEdge(tx, ty, lx, ly)
			case 9:
				addEdge(tx, ty, bx, by)
			case 10:
				addEdge(tx, ty, lx, ly)
				addEdge(bx, by, rx, ry)
			case 11:
				addEdge(tx, ty, rx, ry)
			case 12:
				addEdge(rx, ry, lx, ly)
			case 13:
				addEdge(rx, ry, bx, by)
			case 14:
				addEdge(bx, by, lx, ly)
			}
		}
	}

	// Walk directed cycles deterministically by sorting start vertices.
	keys := make([]floodGridPt, 0, len(nextOf))
	for k := range nextOf {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b floodGridPt) int {
		if a.y2 != b.y2 {
			return a.y2 - b.y2
		}
		return a.x2 - b.x2
	})

	visited := make(map[floodGridPt]bool, len(nextOf))
	var loops [][]vec2
	ox, oy := float64(offX), float64(offY)

	for _, start := range keys {
		if visited[start] {
			continue
		}
		var loop []vec2
		cur := start
		for !visited[cur] {
			visited[cur] = true
			loop = append(loop, vec2{ox + float64(cur.x2)*0.5, oy + float64(cur.y2)*0.5})
			nxt, ok := nextOf[cur]
			if !ok {
				break
			}
			cur = nxt
		}
		if len(loop) >= 3 && cur == start {
			loops = append(loops, loop)
		}
	}
	return loops
}

func floodRemoveCollinear(pts []vec2) []vec2 {
	n := len(pts)
	if n < 3 {
		return pts
	}
	out := make([]vec2, 0, n)
	for i := range n {
		prev := pts[(i+n-1)%n]
		cur := pts[i]
		next := pts[(i+1)%n]
		if math.Abs(crossVec2(prev, cur, next)) > 1e-9 {
			out = append(out, cur)
		}
	}
	if len(out) < 3 {
		return pts
	}
	return out
}

func floodSimplifyClosedLoop(pts []vec2, eps float64) []vec2 {
	n := len(pts)
	if n <= 3 || eps <= 0 {
		return pts
	}
	// Pick two antipodal anchor vertices to split the closed ring cleanly.
	idxA := 0
	idxB := 1
	maxDistSq := -1.0
	for i := 1; i < n; i++ {
		dx := pts[i].x - pts[idxA].x
		dy := pts[i].y - pts[idxA].y
		if d2 := dx*dx + dy*dy; d2 > maxDistSq {
			maxDistSq = d2
			idxB = i
		}
	}

	// First half: idxA -> idxB
	half1 := make([]vec2, idxB-idxA+1)
	copy(half1, pts[idxA:idxB+1])
	// Second half: idxB -> idxA (wrapping around)
	half2 := make([]vec2, 0, n-(idxB-idxA)+1)
	half2 = append(half2, pts[idxB:]...)
	half2 = append(half2, pts[:idxA+1]...)

	s1 := floodDouglasPeucker(half1, eps)
	s2 := floodDouglasPeucker(half2, eps)

	res := make([]vec2, 0, len(s1)+len(s2)-2)
	res = append(res, s1[:len(s1)-1]...)
	res = append(res, s2[:len(s2)-1]...)
	if len(res) < 3 {
		return pts
	}
	return res
}

func floodDouglasPeucker(pts []vec2, eps float64) []vec2 {
	n := len(pts)
	if n <= 2 {
		return pts
	}
	a, b := pts[0], pts[n-1]
	maxDist := -1.0
	maxIdx := 0
	for i := 1; i < n-1; i++ {
		d := floodPointLineDist(pts[i], a, b)
		if d > maxDist {
			maxDist = d
			maxIdx = i
		}
	}
	if maxDist > eps {
		left := floodDouglasPeucker(pts[:maxIdx+1], eps)
		right := floodDouglasPeucker(pts[maxIdx:], eps)
		out := make([]vec2, 0, len(left)+len(right)-1)
		out = append(out, left[:len(left)-1]...)
		out = append(out, right...)
		return out
	}
	return []vec2{a, b}
}

func floodPointLineDist(p, a, b vec2) float64 {
	dx, dy := b.x-a.x, b.y-a.y
	lenSq := dx*dx + dy*dy
	if lenSq <= 1e-18 {
		return math.Hypot(p.x-a.x, p.y-a.y)
	}
	return math.Abs((p.x-a.x)*dy-(p.y-a.y)*dx) / math.Sqrt(lenSq)
}

func floodContoursToSVGPath(contours [][]vec2) string {
	var sb strings.Builder
	for ci, loop := range contours {
		if len(loop) < 3 {
			continue
		}
		if ci > 0 {
			sb.WriteByte(' ')
		}
		sb.WriteString("M ")
		sb.WriteString(floodFormatCoord(loop[0].x))
		sb.WriteByte(' ')
		sb.WriteString(floodFormatCoord(loop[0].y))
		for _, p := range loop[1:] {
			sb.WriteString(" L ")
			sb.WriteString(floodFormatCoord(p.x))
			sb.WriteByte(' ')
			sb.WriteString(floodFormatCoord(p.y))
		}
		sb.WriteString(" Z")
	}
	return sb.String()
}

func floodFormatCoord(v float64) string {
	if math.Abs(v) < 1e-7 {
		v = 0
	}
	return strconv.FormatFloat(float64(float32(v)), 'f', -1, 32)
}
