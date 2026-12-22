package partinpaint

import (
	"errors"
	"image"
	"math"
)

// Options configures occluded-region texture and gradient inpainting.
type Options struct {
	// ExpandPx is the maximum expansion distance from base's opaque boundary.
	// Clamped to [4, 80]. Defaults to 28 when 0.
	ExpandPx int
	// AlphaThreshold separates opaque from transparent pixels. Defaults to 16 when 0.
	AlphaThreshold uint8
	// ExcludeDarkLineart skips dark outline pixels when seeding and smoothing.
	// If all opaque pixels are dark, the inpainter automatically falls back to all opaque pixels.
	ExcludeDarkLineart bool
	// DarkLumaMax is the Rec. 709 relative luminance threshold [0, 1] below which
	// an opaque pixel is treated as dark lineart. Defaults to 0.22 when <= 0.
	DarkLumaMax float64
	// DiffusionIters is the number of Gauss-Seidel harmonic Laplacian smoothing passes
	// over the filled mask. Clamped to [1, 128]. Defaults to 24 when 0.
	DiffusionIters int
	// FeatherPx controls the smooth alpha falloff width at the outer edge of the
	// expanded region.
	FeatherPx float64
}

// InpaintResult holds the synthesized image, visual review overlay, and metadata.
type InpaintResult struct {
	Filled       *image.NRGBA
	Overlay      *image.NRGBA
	FilledPixels int
	ExpandPx     int
	Bounds       image.Rectangle
}

// DefaultOptions returns sensible defaults for VTuber part occlusion inpainting.
func DefaultOptions() Options {
	return Options{
		ExpandPx:           28,
		AlphaThreshold:     16,
		ExcludeDarkLineart: true,
		DarkLumaMax:        0.22,
		DiffusionIters:     24,
		FeatherPx:          2.0,
	}
}

func normalizeOptions(opts Options) Options {
	if opts.ExpandPx == 0 {
		opts.ExpandPx = 28
	}
	if opts.ExpandPx < 4 {
		opts.ExpandPx = 4
	} else if opts.ExpandPx > 80 {
		opts.ExpandPx = 80
	}

	if opts.AlphaThreshold == 0 {
		opts.AlphaThreshold = 16
	}

	if opts.DarkLumaMax <= 0 {
		opts.DarkLumaMax = 0.22
	} else if opts.DarkLumaMax > 1.0 {
		opts.DarkLumaMax = 1.0
	}

	if opts.DiffusionIters == 0 {
		opts.DiffusionIters = 24
	}
	if opts.DiffusionIters < 1 {
		opts.DiffusionIters = 1
	} else if opts.DiffusionIters > 128 {
		opts.DiffusionIters = 128
	}

	if opts.FeatherPx < 0 {
		opts.FeatherPx = 0
	}
	return opts
}

func relativeLuma(r, g, b uint8) float64 {
	return (0.2126*float64(r) + 0.7152*float64(g) + 0.0722*float64(b)) / 255.0
}

type bfsNode struct {
	x, y int
	ox, oy int
}

var dirs8 = [8][2]int{
	{1, 0}, {-1, 0}, {0, 1}, {0, -1},
	{1, 1}, {1, -1}, {-1, 1}, {-1, -1},
}

var dirs4 = [4][2]int{
	{1, 0}, {-1, 0}, {0, 1}, {0, -1},
}

// InpaintOccluded synthesizes texture and shading gradients into transparent pixels
// of base behind an optional occluder (or within ExpandPx of base's opaque boundary
// when occluder is nil). Original opaque pixels of base are preserved unchanged.
func InpaintOccluded(base, occluder *image.NRGBA, opts Options) (*InpaintResult, error) {
	if base == nil {
		return nil, errors.New("partinpaint: base image is nil")
	}
	bounds := base.Bounds()
	if bounds.Empty() {
		return nil, errors.New("partinpaint: base image is empty")
	}

	opts = normalizeOptions(opts)
	w, h := bounds.Dx(), bounds.Dy()
	n := w * h

	baseOpaque := make([]bool, n)
	baseR := make([]float32, n)
	baseG := make([]float32, n)
	baseB := make([]float32, n)
	baseA := make([]uint8, n)

	isSeed := make([]bool, n)
	opaqueCount := 0
	nonDarkCount := 0

	for y := 0; y < h; y++ {
		gy := bounds.Min.Y + y
		rowOff := y * w
		for x := 0; x < w; x++ {
			gx := bounds.Min.X + x
			pOff := base.PixOffset(gx, gy)
			r := base.Pix[pOff]
			g := base.Pix[pOff+1]
			b := base.Pix[pOff+2]
			a := base.Pix[pOff+3]
			idx := rowOff + x
			baseR[idx] = float32(r)
			baseG[idx] = float32(g)
			baseB[idx] = float32(b)
			baseA[idx] = a
			if a >= opts.AlphaThreshold {
				baseOpaque[idx] = true
				opaqueCount++
				if !opts.ExcludeDarkLineart || relativeLuma(r, g, b) >= opts.DarkLumaMax {
					isSeed[idx] = true
					nonDarkCount++
				}
			}
		}
	}

	// Copy base into outputs so all original pixels stay intact.
	filled := image.NewNRGBA(bounds)
	overlay := image.NewNRGBA(bounds)
	for y := 0; y < h; y++ {
		gy := bounds.Min.Y + y
		for x := 0; x < w; x++ {
			gx := bounds.Min.X + x
			srcOff := base.PixOffset(gx, gy)
			dstOff := filled.PixOffset(gx, gy)
			copy(filled.Pix[dstOff:dstOff+4], base.Pix[srcOff:srcOff+4])
			copy(overlay.Pix[dstOff:dstOff+4], base.Pix[srcOff:srcOff+4])
		}
	}

	if opaqueCount == 0 {
		return &InpaintResult{
			Filled:       filled,
			Overlay:      overlay,
			FilledPixels: 0,
			ExpandPx:     opts.ExpandPx,
			Bounds:       bounds,
		}, nil
	}

	// Fallback when all opaque pixels are dark (e.g. dark hair or dark clothing).
	if opts.ExcludeDarkLineart && nonDarkCount == 0 {
		copy(isSeed, baseOpaque)
	}

	// 1. Multi-source BFS from base's opaque boundary to compute Euclidean distance
	//    up to ExpandPx.
	maxDist := float64(opts.ExpandPx)
	edgeDist := make([]float64, n)
	for i := range edgeDist {
		edgeDist[i] = math.Inf(1)
	}

	queue := make([]bfsNode, 0, opaqueCount)
	for y := 0; y < h; y++ {
		rowOff := y * w
		for x := 0; x < w; x++ {
			idx := rowOff + x
			if !baseOpaque[idx] {
				continue
			}
			edgeDist[idx] = 0
			// Only enqueue boundary opaque pixels that touch at least one transparent pixel.
			isBoundary := false
			for _, d := range dirs8 {
				nx, ny := x+d[0], y+d[1]
				if nx >= 0 && nx < w && ny >= 0 && ny < h && !baseOpaque[ny*w+nx] {
					isBoundary = true
					break
				}
			}
			if isBoundary {
				queue = append(queue, bfsNode{x: x, y: y, ox: x, oy: y})
			}
		}
	}

	for head := 0; head < len(queue); head++ {
		cur := queue[head]
		for _, d := range dirs8 {
			nx, ny := cur.x+d[0], cur.y+d[1]
			if nx < 0 || nx >= w || ny < 0 || ny >= h {
				continue
			}
			nidx := ny*w + nx
			if baseOpaque[nidx] {
				continue
			}
			nd := math.Hypot(float64(nx-cur.ox), float64(ny-cur.oy))
			if nd > maxDist || nd >= edgeDist[nidx] {
				continue
			}
			edgeDist[nidx] = nd
			queue = append(queue, bfsNode{x: nx, y: ny, ox: cur.ox, oy: cur.oy})
		}
	}

	// 2. Build target fillMask.
	fillMask := make([]bool, n)
	fillIndices := make([]int, 0)
	var occBounds image.Rectangle
	hasOccluder := occluder != nil
	if hasOccluder {
		occBounds = occluder.Bounds()
	}

	for y := 0; y < h; y++ {
		gy := bounds.Min.Y + y
		rowOff := y * w
		for x := 0; x < w; x++ {
			idx := rowOff + x
			if baseOpaque[idx] || edgeDist[idx] > maxDist || edgeDist[idx] <= 0 {
				continue
			}
			if hasOccluder {
				gx := bounds.Min.X + x
				if !image.Pt(gx, gy).In(occBounds) {
					continue
				}
				oOff := occluder.PixOffset(gx, gy)
				if occluder.Pix[oOff+3] < opts.AlphaThreshold {
					continue
				}
			}
			fillMask[idx] = true
			fillIndices = append(fillIndices, idx)
		}
	}

	if len(fillIndices) == 0 {
		return &InpaintResult{
			Filled:       filled,
			Overlay:      overlay,
			FilledPixels: 0,
			ExpandPx:     opts.ExpandPx,
			Bounds:       bounds,
		}, nil
	}

	// 3. Nearest-seed RGB propagation via BFS (skipping dark lineart seeds).
	//    The BFS propagates through dark lineart pixels so the inner skin/cloth
	//    gradient bridges smoothly past the outline into fillMask.
	visited := make([]bool, n)
	valR := make([]float32, n)
	valG := make([]float32, n)
	valB := make([]float32, n)

	seedQueue := make([]int, 0, nonDarkCount)
	for y := 0; y < h; y++ {
		rowOff := y * w
		for x := 0; x < w; x++ {
			idx := rowOff + x
			if isSeed[idx] {
				visited[idx] = true
				valR[idx] = baseR[idx]
				valG[idx] = baseG[idx]
				valB[idx] = baseB[idx]
				seedQueue = append(seedQueue, idx)
			}
		}
	}

	for head := 0; head < len(seedQueue); head++ {
		idx := seedQueue[head]
		x := idx % w
		y := idx / w
		for _, d := range dirs4 {
			nx, ny := x+d[0], y+d[1]
			if nx < 0 || nx >= w || ny < 0 || ny >= h {
				continue
			}
			nidx := ny*w + nx
			if visited[nidx] {
				continue
			}
			visited[nidx] = true
			valR[nidx] = valR[idx]
			valG[nidx] = valG[idx]
			valB[nidx] = valB[idx]
			seedQueue = append(seedQueue, nidx)
		}
	}

	// 4. Harmonic Laplacian smoothing (Gauss-Seidel) across ONLY fillMask.
	//    Valid seed pixels act as fixed Dirichlet boundary conditions.
	//    Dark lineart pixels are skipped so dark streaks never bleed in.
	for iter := 0; iter < opts.DiffusionIters; iter++ {
		for _, idx := range fillIndices {
			x := idx % w
			y := idx / w
			var sumR, sumG, sumB float32
			var count float32
			for _, d := range dirs4 {
				nx, ny := x+d[0], y+d[1]
				if nx < 0 || nx >= w || ny < 0 || ny >= h {
					continue
				}
				nidx := ny*w + nx
				if fillMask[nidx] {
					sumR += valR[nidx]
					sumG += valG[nidx]
					sumB += valB[nidx]
					count++
				} else if isSeed[nidx] {
					sumR += baseR[nidx]
					sumG += baseG[nidx]
					sumB += baseB[nidx]
					count++
				}
			}
			if count > 0 {
				valR[idx] = sumR / count
				valG[idx] = sumG / count
				valB[idx] = sumB / count
			}
		}
	}

	// 5. Write synthesized pixels with optional FeatherPx outer-edge alpha falloff,
	//    and render translucent magenta/red review overlay.
	for _, idx := range fillIndices {
		x := idx % w
		y := idx / w
		gx := bounds.Min.X + x
		gy := bounds.Min.Y + y

		r := clampU8(valR[idx])
		g := clampU8(valG[idx])
		b := clampU8(valB[idx])

		alpha := float64(255)
		if opts.FeatherPx > 0 {
			d := edgeDist[idx]
			if d > maxDist-opts.FeatherPx {
				t := (maxDist + 0.5 - d) / opts.FeatherPx
				if t < 0 {
					t = 0
				} else if t > 1 {
					t = 1
				}
				alpha = 255.0 * t
			}
		}
		a := clampU8(float32(alpha))

		off := filled.PixOffset(gx, gy)
		filled.Pix[off] = r
		filled.Pix[off+1] = g
		filled.Pix[off+2] = b
		filled.Pix[off+3] = a

		// Translucent magenta/red highlight over synthesized pixels.
		const (
			tintR = 255.0
			tintG = 48.0
			tintB = 160.0
			blend = 0.60
		)
		overlay.Pix[off] = clampU8(float32((1-blend)*float64(r) + blend*tintR))
		overlay.Pix[off+1] = clampU8(float32((1-blend)*float64(g) + blend*tintG))
		overlay.Pix[off+2] = clampU8(float32((1-blend)*float64(b) + blend*tintB))
		ovA := alpha
		if ovA > 0 && ovA < 180 {
			ovA = 180 * (alpha / 255.0)
			if ovA < 64 {
				ovA = 64
			}
		}
		overlay.Pix[off+3] = clampU8(float32(ovA))
	}

	return &InpaintResult{
		Filled:       filled,
		Overlay:      overlay,
		FilledPixels: len(fillIndices),
		ExpandPx:     opts.ExpandPx,
		Bounds:       bounds,
	}, nil
}

func clampU8(v float32) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(math.Round(float64(v)))
}
