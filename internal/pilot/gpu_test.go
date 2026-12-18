package pilot

import (
	"fmt"
	"image"
	"math/rand"
	"os"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// refBlurActive is a self-contained float64 copy of the blurRGBA64 algorithm
// (separable Gaussian, zero padding, skip zero-alpha samples, clamp and keep
// premultiplied invariant) operating on a given active rectangle.
func refBlurActive(img *image.RGBA64, active image.Rectangle, weights []float64, radius int) {
	b := img.Bounds()
	out := active.Inset(-radius).Intersect(b)
	ow := out.Dx()
	tmp := make([]float64, active.Dy()*ow*4)
	for y := active.Min.Y; y < active.Max.Y; y++ {
		for ox := out.Min.X; ox < out.Max.X; ox++ {
			var acc [4]float64
			for sx := max(active.Min.X, ox-radius); sx <= min(active.Max.X-1, ox+radius); sx++ {
				p := img.RGBA64At(sx, y)
				if p.A == 0 {
					continue
				}
				w := weights[sx-ox+radius]
				acc[0] += float64(p.R) * w
				acc[1] += float64(p.G) * w
				acc[2] += float64(p.B) * w
				acc[3] += float64(p.A) * w
			}
			copy(tmp[((y-active.Min.Y)*ow+ox-out.Min.X)*4:], acc[:])
		}
	}
	for oy := out.Min.Y; oy < out.Max.Y; oy++ {
		for i := range ow {
			var acc [4]float64
			for sy := max(active.Min.Y, oy-radius); sy <= min(active.Max.Y-1, oy+radius); sy++ {
				w := weights[sy-oy+radius]
				idx := ((sy-active.Min.Y)*ow + i) * 4
				for c := range 4 {
					acc[c] += tmp[idx+c] * w
				}
			}
			px := img.PixOffset(out.Min.X+i, oy)
			a := clampU16Float(acc[3])
			var v [4]uint16
			if a != 0 {
				v = [4]uint16{min(a, clampU16Float(acc[0])), min(a, clampU16Float(acc[1])), min(a, clampU16Float(acc[2])), a}
			}
			for c := range 4 {
				img.Pix[px+2*c] = uint8(v[c] >> 8)
				img.Pix[px+2*c+1] = uint8(v[c])
			}
		}
	}
}

func gpuTestAvailable(t testing.TB) {
	t.Helper()
	prev := GPUMode()
	_ = SetGPUMode("on")
	st := GPUStatus()
	_ = SetGPUMode(prev)
	if !strings.HasPrefix(st, "d3d11: ") {
		t.Skipf("GPU unavailable: %s", st)
	}
}

func withGPUMode(t testing.TB, mode string) {
	t.Helper()
	prev := GPUMode()
	if err := SetGPUMode(mode); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = SetGPUMode(prev) })
}

// randomPremulImage returns an image with bounds b whose non-zero pixels are
// confined to active (with active's edges touched so it is tight).
func randomPremulImage(rng *rand.Rand, b, active image.Rectangle, zeroFrac float64) *image.RGBA64 {
	img := image.NewRGBA64(b)
	for y := active.Min.Y; y < active.Max.Y; y++ {
		for x := active.Min.X; x < active.Max.X; x++ {
			if rng.Float64() < zeroFrac {
				continue
			}
			a := uint16(rng.Intn(65536))
			if rng.Intn(4) == 0 {
				a = 65535
			}
			var c [3]uint16
			for i := range c {
				if a > 0 {
					c[i] = uint16(rng.Intn(int(a) + 1))
				}
			}
			px := img.PixOffset(x, y)
			for i, v := range []uint16{c[0], c[1], c[2], a} {
				img.Pix[px+2*i] = uint8(v >> 8)
				img.Pix[px+2*i+1] = uint8(v)
			}
		}
	}
	return img
}

func kernelForRadius(radius int) ([]float64, float64) {
	sigma := (float64(radius) - 0.5) / 3
	if radius == 1 {
		sigma = 0.3
	}
	w, r := gaussianKernel(sigma)
	if r != radius {
		panic(fmt.Sprintf("kernel radius %d != %d", r, radius))
	}
	return w, sigma
}

var gpuParityMaxDiff struct {
	sync.Mutex
	v int
}

func comparePix(t *testing.T, label string, got, want *image.RGBA64, tol int) {
	t.Helper()
	defer func() {
		gpuParityMaxDiff.Lock()
		t.Logf("%s: max diff so far %d (16-bit units)", label, gpuParityMaxDiff.v)
		gpuParityMaxDiff.Unlock()
	}()
	maxDiff := 0
	for i := 0; i+1 < len(want.Pix); i += 2 {
		g := int(got.Pix[i])<<8 | int(got.Pix[i+1])
		w := int(want.Pix[i])<<8 | int(want.Pix[i+1])
		maxDiff = max(maxDiff, abs(g-w))
	}
	gpuParityMaxDiff.Lock()
	gpuParityMaxDiff.v = max(gpuParityMaxDiff.v, maxDiff)
	gpuParityMaxDiff.Unlock()
	if maxDiff > tol {
		t.Errorf("%s: max |GPU-CPU| = %d > %d", label, maxDiff, tol)
	}
	b := got.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			p := got.RGBA64At(x, y)
			if p.R > p.A || p.G > p.A || p.B > p.A {
				t.Fatalf("%s: premultiplied invariant broken at (%d,%d): %+v", label, x, y, p)
			}
		}
	}
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func TestGPUModeControl(t *testing.T) {
	prev := GPUMode()
	defer func() { _ = SetGPUMode(prev) }()
	for in, want := range map[string]string{"auto": "auto", " ON ": "on", "off": "off", "": "auto", "0": "off", "1": "on"} {
		if err := SetGPUMode(in); err != nil {
			t.Fatalf("SetGPUMode(%q): %v", in, err)
		}
		if got := GPUMode(); got != want {
			t.Fatalf("SetGPUMode(%q) -> %q, want %q", in, got, want)
		}
	}
	_ = SetGPUMode("on")
	if err := SetGPUMode("turbo"); err == nil {
		t.Fatal("expected error for invalid mode")
	}
	if GPUMode() != "on" {
		t.Fatal("invalid mode must not change the current mode")
	}
	_ = SetGPUMode("off")
	if st := GPUStatus(); !strings.HasPrefix(st, "disabled") {
		t.Fatalf("status in off mode = %q", st)
	}
	_ = SetGPUMode("auto")
	st := GPUStatus()
	if !strings.HasPrefix(st, "d3d11: ") && !strings.HasPrefix(st, "unavailable: ") {
		t.Fatalf("unexpected status %q", st)
	}
	t.Logf("GPU status: %s", st)
}

func TestGPUBlurOffAndRejects(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	b := image.Rect(0, 0, 64, 64)
	active := image.Rect(10, 10, 50, 50)
	img := randomPremulImage(rng, b, active, 0)
	orig := append([]uint8(nil), img.Pix...)
	w, _ := kernelForRadius(4)

	withGPUMode(t, "off")
	if gpuBlurRGBA64(img, active, w, 4) {
		t.Fatal("off mode must not use the GPU")
	}
	_ = SetGPUMode("on")
	for _, tc := range []struct {
		name   string
		img    *image.RGBA64
		active image.Rectangle
		w      []float64
		r      int
	}{
		{"nil", nil, active, w, 4},
		{"bad weights", img, active, w[:3], 4},
		{"radius 0", img, active, []float64{1}, 0},
		{"empty active", img, image.Rectangle{}, w, 4},
		{"active outside", img, image.Rect(60, 60, 80, 80), w, 4},
	} {
		if gpuBlurRGBA64(tc.img, tc.active, tc.w, tc.r) {
			t.Fatalf("%s: expected rejection", tc.name)
		}
	}
	_ = SetGPUMode("auto")
	if gpuBlurRGBA64(img, active, w, 4) {
		t.Fatal("auto mode must leave tiny regions on the CPU")
	}
	if string(orig) != string(img.Pix) {
		t.Fatal("rejected calls modified img")
	}
}

func TestGPUBlurAutoEngagesAboveThreshold(t *testing.T) {
	gpuTestAvailable(t)
	withGPUMode(t, "auto")
	rng := rand.New(rand.NewSource(99))
	b := image.Rect(0, 0, 512, 512)
	w, _ := kernelForRadius(24) // 512*512*24 = 6 Mi >= gpuAutoMinWork (4 Mi)
	img := randomPremulImage(rng, b, b, 0.1)
	if !gpuBlurRGBA64(img, b, w, 24) {
		t.Fatal("expected auto mode to engage GPU at 512x512 r=24")
	}
}

func TestGPUBlurParity(t *testing.T) {
	gpuTestAvailable(t)
	withGPUMode(t, "on")
	rng := rand.New(rand.NewSource(42))
	radii := make([]int, 0, 140)
	for r := 1; r <= MaxBlurRadius; r++ {
		radii = append(radii, r)
	}
	maxSide := 150
	if testing.Short() {
		radii = []int{1, 2, 3, 8, 24, 64, 128}
	}
	for _, r := range radii {
		w, _ := kernelForRadius(r)
		bw, bh := 16+rng.Intn(maxSide), 16+rng.Intn(maxSide)
		ox, oy := rng.Intn(41)-20, rng.Intn(41)-20
		b := image.Rect(ox, oy, ox+bw, oy+bh)
		ax0, ay0 := b.Min.X+rng.Intn(bw/2), b.Min.Y+rng.Intn(bh/2)
		active := image.Rect(ax0, ay0, ax0+1+rng.Intn(b.Max.X-ax0), ay0+1+rng.Intn(b.Max.Y-ay0))
		src := randomPremulImage(rng, b, active, rng.Float64()*0.5)
		// A sub-image exercises Stride != width and a non-zero Pix offset.
		if rng.Intn(2) == 0 {
			big := image.NewRGBA64(b.Inset(-7))
			for y := b.Min.Y; y < b.Max.Y; y++ {
				copy(big.Pix[big.PixOffset(b.Min.X, y):big.PixOffset(b.Max.X, y)], src.Pix[src.PixOffset(b.Min.X, y):src.PixOffset(b.Max.X, y)])
			}
			src = big.SubImage(b).(*image.RGBA64)
		}
		want := &image.RGBA64{Pix: append([]uint8(nil), src.Pix...), Stride: src.Stride, Rect: src.Rect}
		refBlurActive(want, active, w, r)
		got := &image.RGBA64{Pix: append([]uint8(nil), src.Pix...), Stride: src.Stride, Rect: src.Rect}
		if !gpuBlurRGBA64(got, active, w, r) {
			t.Fatalf("r=%d: GPU path declined (%s)", r, GPUStatus())
		}
		comparePix(t, fmt.Sprintf("r=%d bounds=%v active=%v", r, b, active), got, want, 257)
	}
}

// TestGPUBlurMatchesBlurRGBA64 ties the GPU result to the production CPU blur.
func TestGPUBlurMatchesBlurRGBA64(t *testing.T) {
	gpuTestAvailable(t)
	rng := rand.New(rand.NewSource(7))
	for _, r := range []int{1, 5, 24, 70} {
		w, sigma := kernelForRadius(r)
		b := image.Rect(0, 0, 300, 220)
		active := image.Rect(40, 30, 250, 200)
		src := randomPremulImage(rng, b, active, 0.2)
		want := &image.RGBA64{Pix: append([]uint8(nil), src.Pix...), Stride: src.Stride, Rect: src.Rect}
		withGPUMode(t, "off")
		blurRGBA64(want, sigma)
		_ = SetGPUMode("on")
		got := &image.RGBA64{Pix: append([]uint8(nil), src.Pix...), Stride: src.Stride, Rect: src.Rect}
		if !gpuBlurRGBA64(got, active, w, r) {
			t.Fatalf("r=%d: GPU path declined", r)
		}
		comparePix(t, fmt.Sprintf("blurRGBA64 r=%d", r), got, want, 257)
		par := &image.RGBA64{Pix: append([]uint8(nil), src.Pix...), Stride: src.Stride, Rect: src.Rect}
		parallelCPUBlurBaseline(par, active, w, r)
		if string(par.Pix) != string(want.Pix) {
			t.Fatalf("r=%d: parallel CPU baseline is not bit-exact with blurRGBA64", r)
		}
	}
}

func TestGPUBlurLeavesOutsideUntouched(t *testing.T) {
	gpuTestAvailable(t)
	withGPUMode(t, "on")
	rng := rand.New(rand.NewSource(3))
	b := image.Rect(0, 0, 200, 200)
	active := image.Rect(80, 80, 120, 120)
	img := randomPremulImage(rng, b, active, 0)
	// Sentinels outside active+radius must survive (GPU reads only active).
	sentinel := []image.Point{{0, 0}, {199, 199}, {0, 199}, {150, 10}}
	for _, p := range sentinel {
		copy(img.Pix[img.PixOffset(p.X, p.Y):], []uint8{1, 2, 3, 4, 5, 6, 0xff, 0xff})
	}
	w, _ := kernelForRadius(10)
	if !gpuBlurRGBA64(img, active, w, 10) {
		t.Fatal("GPU path declined")
	}
	for _, p := range sentinel {
		if got := img.Pix[img.PixOffset(p.X, p.Y)]; got != 1 {
			t.Fatalf("sentinel at %v overwritten", p)
		}
	}
}

func TestGPUBlurConcurrent(t *testing.T) {
	gpuTestAvailable(t)
	withGPUMode(t, "on")
	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan string, workers)
	for g := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rng := rand.New(rand.NewSource(int64(100 + g)))
			r := 3 + g*5
			w, _ := kernelForRadius(r)
			b := image.Rect(0, 0, 120+g*10, 90+g*7)
			active := image.Rect(5, 7, b.Max.X-9, b.Max.Y-4)
			src := randomPremulImage(rng, b, active, 0.1)
			for iter := range 3 {
				want := &image.RGBA64{Pix: append([]uint8(nil), src.Pix...), Stride: src.Stride, Rect: src.Rect}
				refBlurActive(want, active, w, r)
				got := &image.RGBA64{Pix: append([]uint8(nil), src.Pix...), Stride: src.Stride, Rect: src.Rect}
				if !gpuBlurRGBA64(got, active, w, r) {
					errs <- fmt.Sprintf("worker %d iter %d declined", g, iter)
					return
				}
				for i := 0; i+1 < len(got.Pix); i += 2 {
					d := abs((int(got.Pix[i])<<8 | int(got.Pix[i+1])) - (int(want.Pix[i])<<8 | int(want.Pix[i+1])))
					if d > 257 {
						errs <- fmt.Sprintf("worker %d iter %d diff %d", g, iter, d)
						return
					}
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
}

// TestGPUBenchmarkTable prints GPU (incl. upload/readback) vs CPU blurRGBA64
// timings. Run with DEZIROBROSO_GPU_BENCH=1 go test ./internal/pilot -run GPUBenchmarkTable -v
func TestGPUBenchmarkTable(t *testing.T) {
	if os.Getenv("DEZIROBROSO_GPU_BENCH") == "" {
		t.Skip("set DEZIROBROSO_GPU_BENCH=1 to run")
	}
	gpuTestAvailable(t)
	sizes := []int{128, 256, 512, 1024, 2048, 4096}
	radii := []int{2, 3, 4, 8, 24, 64}
	t.Logf("GPU: %s", GPUStatus())
	t.Logf("GOMAXPROCS=%d", runtime.GOMAXPROCS(0))
	t.Logf("%-6s %-4s %12s %12s %12s %10s %10s %14s", "size", "r", "blurRGBA64", "par-cpu ms", "gpu ms", "vs blur", "vs par", "area*r (Mi)")
	for _, n := range sizes {
		rng := rand.New(rand.NewSource(int64(n)))
		b := image.Rect(0, 0, n, n)
		src := randomPremulImage(rng, b, b, 0.05)
		for _, r := range radii {
			w, sigma := kernelForRadius(r)
			work := &image.RGBA64{Pix: append([]uint8(nil), src.Pix...), Stride: src.Stride, Rect: src.Rect}
			// Blurring a full-canvas layer in place repeatedly keeps the work
			// identical, so iterations can be batched (Windows timer granularity
			// is ~0.5 ms, too coarse for single small runs).
			// GPU first, after a ~150 ms warm-up so clocks have ramped and the
			// laptop's shared CPU/GPU power budget is not drained by the CPU runs.
			_ = SetGPUMode("on")
			gpuRun := func() {
				if !gpuBlurRGBA64(work, b, w, r) {
					t.Fatal("GPU declined")
				}
			}
			for warm := time.Now(); time.Since(warm) < 150*time.Millisecond; {
				gpuRun()
			}
			gpu := benchAvg(gpuRun)
			copy(work.Pix, src.Pix)
			_ = SetGPUMode("off")
			cpu := benchAvg(func() { blurRGBA64(work, sigma) })
			par := benchAvg(func() { parallelCPUBlurBaseline(work, b, w, r) })
			t.Logf("%-6d %-4d %12.3f %12.3f %12.3f %9.2fx %9.2fx %14.2f", n, r, ms(cpu), ms(par), ms(gpu),
				float64(cpu)/float64(gpu), float64(par)/float64(gpu), float64(n*n*r)/(1<<20))
		}
	}
	_ = SetGPUMode("auto")
}

// parallelCPUBlurBaseline is a benchmark-only multi-core float64 separable
// blur with direct Pix access, row-band parallel H pass and row-sweep V pass.
// It stands in for a well-optimized 24-core CPU path when picking the auto
// threshold.
func parallelCPUBlurBaseline(img *image.RGBA64, active image.Rectangle, weights []float64, radius int) {
	out := active.Inset(-radius).Intersect(img.Bounds())
	aw, ah, ow := active.Dx(), active.Dy(), out.Dx()
	workers := runtime.GOMAXPROCS(0)
	parFor := func(n int, fn func(lo, hi int)) {
		var wg sync.WaitGroup
		per := max(1, (n+workers*4-1)/(workers*4))
		sem := make(chan struct{}, workers)
		for lo := 0; lo < n; lo += per {
			hi := min(n, lo+per)
			wg.Add(1)
			sem <- struct{}{}
			go func() {
				defer func() { <-sem; wg.Done() }()
				fn(lo, hi)
			}()
		}
		wg.Wait()
	}
	tmp := make([]float64, ah*ow*4)
	parFor(ah, func(lo, hi int) {
		row := make([]float64, aw*4)
		for y := lo; y < hi; y++ {
			pix := img.Pix[img.PixOffset(active.Min.X, active.Min.Y+y):]
			for x := range aw {
				p := pix[x*8 : x*8+8]
				if p[6] == 0 && p[7] == 0 {
					row[x*4], row[x*4+1], row[x*4+2], row[x*4+3] = 0, 0, 0, 0
					continue
				}
				for c := range 4 {
					row[x*4+c] = float64(uint16(p[2*c])<<8 | uint16(p[2*c+1]))
				}
			}
			dst := tmp[y*ow*4 : (y+1)*ow*4]
			for i := range ow {
				a := out.Min.X + i - active.Min.X
				var r, g, b, al float64
				for s := max(0, a-radius); s <= min(aw-1, a+radius); s++ {
					w := weights[s-a+radius]
					q := row[s*4 : s*4+4]
					r += q[0] * w
					g += q[1] * w
					b += q[2] * w
					al += q[3] * w
				}
				dst[i*4], dst[i*4+1], dst[i*4+2], dst[i*4+3] = r, g, b, al
			}
		}
	})
	parFor(out.Dy(), func(lo, hi int) {
		acc := make([]float64, ow*4)
		for j := lo; j < hi; j++ {
			clear(acc)
			b := out.Min.Y + j - active.Min.Y
			for s := max(0, b-radius); s <= min(ah-1, b+radius); s++ {
				w := weights[s-b+radius]
				src := tmp[s*ow*4 : (s+1)*ow*4]
				for k, v := range src {
					acc[k] += v * w
				}
			}
			pix := img.Pix[img.PixOffset(out.Min.X, out.Min.Y+j):]
			for i := range ow {
				a := clampU16Float(acc[i*4+3])
				var v [4]uint16
				if a != 0 {
					v = [4]uint16{min(a, clampU16Float(acc[i*4])), min(a, clampU16Float(acc[i*4+1])), min(a, clampU16Float(acc[i*4+2])), a}
				}
				for c := range 4 {
					pix[i*8+2*c] = uint8(v[c] >> 8)
					pix[i*8+2*c+1] = uint8(v[c])
				}
			}
		}
	})
}

// benchAvg returns the mean duration of f after one warm-up run, batching
// enough iterations to span at least ~250 ms (at most 500 iterations).
func benchAvg(f func()) time.Duration {
	start := time.Now()
	f()
	first := time.Since(start)
	reps := 1
	if first < 250*time.Millisecond {
		reps = min(500, int(250*time.Millisecond/max(first, 50*time.Microsecond))+1)
	}
	if first > 2*time.Second {
		return first
	}
	start = time.Now()
	for range reps {
		f()
	}
	return time.Since(start) / time.Duration(reps)
}

func ms(d time.Duration) float64 { return float64(d.Nanoseconds()) / 1e6 }

func BenchmarkGPUBlurRGBA64(b *testing.B) {
	gpuTestAvailable(b)
	for _, n := range []int{512, 1024, 2048} {
		for _, r := range []int{8, 24, 64} {
			b.Run(fmt.Sprintf("%d/r%d", n, r), func(b *testing.B) {
				withGPUMode(b, "on")
				rng := rand.New(rand.NewSource(1))
				rect := image.Rect(0, 0, n, n)
				img := randomPremulImage(rng, rect, rect, 0.05)
				w, _ := kernelForRadius(r)
				b.ResetTimer()
				for range b.N {
					if !gpuBlurRGBA64(img, rect, w, r) {
						b.Fatal("GPU declined")
					}
				}
			})
		}
	}
}

func BenchmarkCPUBlurRGBA64(b *testing.B) {
	for _, n := range []int{512, 1024, 2048} {
		for _, r := range []int{8, 24, 64} {
			b.Run(fmt.Sprintf("%d/r%d", n, r), func(b *testing.B) {
				withGPUMode(b, "off")
				rng := rand.New(rand.NewSource(1))
				rect := image.Rect(0, 0, n, n)
				src := randomPremulImage(rng, rect, rect, 0.05)
				img := image.NewRGBA64(rect)
				_, sigma := kernelForRadius(r)
				b.ResetTimer()
				for range b.N {
					copy(img.Pix, src.Pix)
					blurRGBA64(img, sigma)
				}
			})
		}
	}
}
