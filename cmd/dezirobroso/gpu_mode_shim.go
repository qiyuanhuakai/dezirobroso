package main

import (
	"fmt"
	"os"
	"strings"

	"dezirobroso/internal/pilot"
)

// gpuRenderModeEnv is read by internal/pilot's GPU accelerator on startup.
const gpuRenderModeEnv = "DEZIROBROSO_GPU"

// gpuRenderModes lists the accepted -gpu values.
var gpuRenderModes = []string{"auto", "on", "off"}

// setGPURenderMode applies the -gpu flag to internal/pilot's GPU accelerator.
func setGPURenderMode(mode string) error {
	m := strings.ToLower(strings.TrimSpace(mode))
	if err := pilot.SetGPUMode(m); err != nil {
		return fmt.Errorf("E_SCHEMA: %w", err)
	}
	_ = os.Setenv(gpuRenderModeEnv, m)
	return nil
}
