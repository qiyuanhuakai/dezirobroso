//go:build !windows

package pilot

import "image"

func gpuBackendStatus() string {
	return "unavailable: Direct3D 11 compute requires Windows"
}

func gpuBackendBlur(img *image.RGBA64, active, out image.Rectangle, weights []float64, radius int, wait bool) bool {
	return false
}

func gpuBackendRelease() {}
