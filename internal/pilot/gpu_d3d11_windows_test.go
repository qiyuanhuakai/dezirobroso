//go:build windows

package pilot

import (
	"image"
	"math/rand"
	"os"
	"testing"
	"time"
)

// TestGPUPhaseBreakdown splits GPU blur latency into upload memcpy, GPU
// (copy-in + both passes + copy-out + sync) and readback memcpy.
// Run with DEZIROBROSO_GPU_BENCH=1.
func TestGPUPhaseBreakdown(t *testing.T) {
	if os.Getenv("DEZIROBROSO_GPU_BENCH") == "" {
		t.Skip("set DEZIROBROSO_GPU_BENCH=1 to run")
	}
	gpuTestAvailable(t)
	withGPUMode(t, "on")
	var up, gpu, rb time.Duration
	var calls int
	gpuMu.Lock()
	gpuPhaseHook = func(u, g, r time.Duration) { up += u; gpu += g; rb += r; calls++ }
	gpuMu.Unlock()
	defer func() {
		gpuMu.Lock()
		gpuPhaseHook = nil
		gpuMu.Unlock()
	}()
	t.Logf("%-6s %-4s %10s %10s %10s %10s", "size", "r", "total ms", "upload", "gpu+sync", "readback")
	for _, n := range []int{512, 1024, 2048, 4096} {
		rng := rand.New(rand.NewSource(int64(n)))
		b := image.Rect(0, 0, n, n)
		img := randomPremulImage(rng, b, b, 0.05)
		for _, r := range []int{8, 64} {
			w, _ := kernelForRadius(r)
			gpuBlurRGBA64(img, b, w, r)
			gpuMu.Lock()
			up, gpu, rb, calls = 0, 0, 0, 0
			gpuMu.Unlock()
			total := benchAvg(func() { gpuBlurRGBA64(img, b, w, r) })
			gpuMu.Lock()
			c := time.Duration(max(calls, 1))
			t.Logf("%-6d %-4d %10.3f %10.3f %10.3f %10.3f", n, r, ms(total), ms(up/c), ms(gpu/c), ms(rb/c))
			gpuMu.Unlock()
		}
	}
}
