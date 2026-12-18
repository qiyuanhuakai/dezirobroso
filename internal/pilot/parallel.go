package pilot

import (
	"image"
	"runtime"
	"sync"
)

// minParallelPixels is the smallest amount of per-row work (pixels) worth
// splitting across goroutines; below it the scheduling overhead dominates.
const minParallelPixels = 64 * 1024

// parallelRows splits [lo, hi) into contiguous row bands and runs fn on each
// band concurrently. Each output row must depend only on read-only inputs and
// its own pixels, so the result is identical to a sequential loop.
// rowCost is the approximate work per row in pixel-operations.
func parallelRows(lo, hi, rowCost int, fn func(y0, y1 int)) {
	rows := hi - lo
	if rows <= 0 {
		return
	}
	workers := runtime.GOMAXPROCS(0)
	if limit := rows * max(1, rowCost) / minParallelPixels; limit < workers {
		workers = max(1, limit)
	}
	workers = min(workers, rows)
	if workers <= 1 {
		fn(lo, hi)
		return
	}
	// Over-split a little so uneven rows (e.g. sparse layers) balance out.
	tasks := min(rows, workers*4)
	var next int
	var mu sync.Mutex
	var wg sync.WaitGroup
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			for {
				mu.Lock()
				t := next
				next++
				mu.Unlock()
				if t >= tasks {
					return
				}
				y0 := lo + rows*t/tasks
				y1 := lo + rows*(t+1)/tasks
				if y1 > y0 {
					fn(y0, y1)
				}
			}
		}()
	}
	wg.Wait()
}

// rgba64AlphaBounds returns the tight bounds of pixels with non-zero alpha,
// or the empty rectangle. Every pixel outside the result has zero alpha and,
// by the premultiplied invariant, zero color.
func rgba64AlphaBounds(img *image.RGBA64) image.Rectangle {
	if img == nil {
		return image.Rectangle{}
	}
	return rgba64AlphaBoundsIn(img, img.Rect)
}

// rgba64AlphaBoundsIn is rgba64AlphaBounds restricted to the rows and columns
// of within, which must contain every non-zero pixel.
func rgba64AlphaBoundsIn(img *image.RGBA64, within image.Rectangle) image.Rectangle {
	r := within.Intersect(img.Rect)
	if r.Empty() {
		return image.Rectangle{}
	}
	type band struct {
		minX, minY, maxX, maxY int
	}
	var mu sync.Mutex
	acc := band{minX: r.Max.X, minY: r.Max.Y, maxX: r.Min.X, maxY: r.Min.Y}
	parallelRows(r.Min.Y, r.Max.Y, r.Dx(), func(y0, y1 int) {
		local := band{minX: r.Max.X, minY: r.Max.Y, maxX: r.Min.X, maxY: r.Min.Y}
		for y := y0; y < y1; y++ {
			off := img.PixOffset(r.Min.X, y)
			row := img.Pix[off : off+8*r.Dx()]
			first := -1
			for i := 6; i < len(row); i += 8 {
				if row[i]|row[i+1] != 0 {
					first = i / 8
					break
				}
			}
			if first < 0 {
				continue
			}
			last := first
			for i := len(row) - 2; i > 6+8*first; i -= 8 {
				if row[i]|row[i+1] != 0 {
					last = i / 8
					break
				}
			}
			local.minX = min(local.minX, r.Min.X+first)
			local.maxX = max(local.maxX, r.Min.X+last+1)
			local.minY = min(local.minY, y)
			local.maxY = y + 1
		}
		if local.maxY <= local.minY {
			return
		}
		mu.Lock()
		acc.minX = min(acc.minX, local.minX)
		acc.maxX = max(acc.maxX, local.maxX)
		acc.minY = min(acc.minY, local.minY)
		acc.maxY = max(acc.maxY, local.maxY)
		mu.Unlock()
	})
	if acc.maxX <= acc.minX || acc.maxY <= acc.minY {
		return image.Rectangle{}
	}
	return image.Rect(acc.minX, acc.minY, acc.maxX, acc.maxY)
}

// rgba64Pool recycles full-canvas premultiplied layer buffers so offscreen
// compositing does not allocate (and garbage-collect) tens of megabytes per
// layer per frame. Buffers are always handed out fully zeroed.
var rgba64Pool sync.Map // image.Point -> *sync.Pool

func getRGBA64(bounds image.Rectangle) *image.RGBA64 {
	size := bounds.Size()
	p, _ := rgba64Pool.LoadOrStore(size, &sync.Pool{})
	if v := p.(*sync.Pool).Get(); v != nil {
		img := v.(*image.RGBA64)
		img.Rect = bounds
		return img
	}
	return image.NewRGBA64(bounds)
}

// putRGBA64 returns img to the pool. dirty must contain every pixel that may
// be non-zero; only those rows are cleared.
func putRGBA64(img *image.RGBA64, dirty image.Rectangle) {
	if img == nil {
		return
	}
	dirty = dirty.Intersect(img.Rect)
	if !dirty.Empty() {
		if dirty.Dx() == img.Rect.Dx() {
			start := img.PixOffset(dirty.Min.X, dirty.Min.Y)
			end := img.PixOffset(dirty.Min.X, dirty.Max.Y)
			clear(img.Pix[start:end])
		} else {
			for y := dirty.Min.Y; y < dirty.Max.Y; y++ {
				start := img.PixOffset(dirty.Min.X, y)
				clear(img.Pix[start : start+8*dirty.Dx()])
			}
		}
	}
	p, _ := rgba64Pool.LoadOrStore(img.Rect.Size(), &sync.Pool{})
	p.(*sync.Pool).Put(img)
}
