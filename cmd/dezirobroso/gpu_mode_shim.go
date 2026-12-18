package main

import (
	"fmt"
	"os"
	"strings"
)

// gpuRenderModeEnv is read by internal/pilot's GPU accelerator.
const gpuRenderModeEnv = "DEZIROBROSO_GPU"

// gpuRenderModes lists the accepted -gpu values.
var gpuRenderModes = []string{"auto", "on", "off"}

// setGPURenderMode applies the painting-replay -gpu flag.
//
// TODO(integration): replace the body with `return pilot.SetGPUMode(mode)` and
// gpuRenderModes with pilot's list once internal/pilot/gpu*.go lands, then
// delete this shim. Until then the mode is forwarded through DEZIROBROSO_GPU,
// which the accelerator also honors.
func setGPURenderMode(mode string) error {
	m := strings.ToLower(strings.TrimSpace(mode))
	for _, ok := range gpuRenderModes {
		if m == ok {
			return os.Setenv(gpuRenderModeEnv, m)
		}
	}
	return fmt.Errorf("E_SCHEMA: -gpu must be auto, on or off, got %q", mode)
}
