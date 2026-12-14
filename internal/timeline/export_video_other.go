//go:build !windows

package timeline

import "os/exec"

func hideEncoderWindow(_ *exec.Cmd) {}
