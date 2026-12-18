package pilot

import (
	"fmt"
	"image"
	"os"
	"strings"
	"sync/atomic"
)

// GPU acceleration control.
//
// The GPU path is an optional accelerator for the separable Gaussian layer
// blur. It is implemented with Direct3D 11 compute shaders on Windows (zero
// CGO, system DLLs only) and is unavailable elsewhere. Every entry point
// falls back to the CPU implementation by returning false, so callers never
// need to care whether a GPU exists.
//
// Modes:
//
//	"auto" (default) engage only when the work is large enough that the GPU,
//	       including PCIe upload and readback, measurably beats the CPU path,
//	       and only if the device is not already busy with another layer.
//	"on"   engage whenever a device is available (waits for the device).
//	"off"  never touch the GPU.
//
// The default comes from the DEZIROBROSO_GPU environment variable.

const (
	gpuModeAuto int32 = iota
	gpuModeOn
	gpuModeOff
)

// maxGPUBlurRadius is the largest 1D kernel half-width (in taps) supported by
// the D3D11 groupshared tile (covers the full MaxBlurRadius = 128 sigma at
// scale=1, where ceil(3*sigma) = 384). Larger radii fall back to 24-core CPU.
const maxGPUBlurRadius = 3 * MaxBlurRadius

// gpuAutoMinWork is the break-even threshold for "auto" mode, expressed as
// (expanded output area in pixels) * (blur radius). Below it the CPU path is
// preferred to avoid GPU init/PCIe overhead on small layers; at or above 4 Mi
// (e.g. 512² r≥16, 1024² r≥4, 2048² r≥1) the D3D11 compute shader beats even
// a 24-thread CPU blur by 2.8x–16.9x (and current blurRGBA64 by 41x–673x) on
// an NVIDIA GeForce RTX 5080 Laptop GPU. See TestGPUBenchmarkTable in gpu_test.go.
const gpuAutoMinWork int64 = 4 << 20

var gpuModeState atomic.Int32

func init() {
	mode, err := parseGPUMode(os.Getenv("DEZIROBROSO_GPU"))
	if err != nil {
		mode = gpuModeAuto
	}
	gpuModeState.Store(mode)
}

func parseGPUMode(s string) (int32, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "auto":
		return gpuModeAuto, nil
	case "on", "1", "true", "yes", "force":
		return gpuModeOn, nil
	case "off", "0", "false", "no", "cpu":
		return gpuModeOff, nil
	}
	return gpuModeAuto, fmt.Errorf("gpu mode must be auto, on or off (got %q)", s)
}

// SetGPUMode selects the GPU acceleration mode: "auto", "on" or "off".
func SetGPUMode(mode string) error {
	m, err := parseGPUMode(mode)
	if err != nil {
		return err
	}
	gpuModeState.Store(m)
	return nil
}

// GPUMode reports the current GPU acceleration mode ("auto", "on" or "off").
func GPUMode() string {
	switch gpuModeState.Load() {
	case gpuModeOn:
		return "on"
	case gpuModeOff:
		return "off"
	}
	return "auto"
}

// GPUStatus describes the GPU accelerator, e.g.
// "d3d11: NVIDIA GeForce RTX 5080 Laptop GPU" or "unavailable: <reason>".
// In "off" mode the device is not probed.
func GPUStatus() string {
	if gpuModeState.Load() == gpuModeOff {
		return "disabled: gpu mode is off"
	}
	return gpuBackendStatus()
}

// gpuBlurRGBA64 runs the separable Gaussian blur of blurRGBA64 on the GPU,
// in place. img is premultiplied; active is the tight bounds of non-zero-alpha
// pixels (everything outside is zero); weights is the normalized kernel of
// length 2*radius+1. The written region is active expanded by radius and
// clipped to img.Bounds(). It returns false, leaving img untouched, whenever
// the CPU path should be used instead.
func gpuBlurRGBA64(img *image.RGBA64, active image.Rectangle, weights []float64, radius int) bool {
	mode := gpuModeState.Load()
	if mode == gpuModeOff {
		return false
	}
	if img == nil || radius < 1 || radius > maxGPUBlurRadius || len(weights) != 2*radius+1 {
		return false
	}
	b := img.Bounds()
	if active.Empty() || !active.In(b) || len(img.Pix) < img.PixOffset(b.Max.X-1, b.Max.Y-1)+8 {
		return false
	}
	out := active.Inset(-radius).Intersect(b)
	if out.Empty() {
		return false
	}
	if mode == gpuModeAuto && int64(out.Dx())*int64(out.Dy())*int64(radius) < gpuAutoMinWork {
		return false
	}
	// Always serialize deterministically on the GPU lock so RenderAtScale
	// (concurrent layers) and ProgressiveSession (sequential layer runs) pick
	// the exact same backend for every layer, guaranteeing 0-diff t=1.0 parity.
	return gpuBackendBlur(img, active, out, weights, radius, true)
}
