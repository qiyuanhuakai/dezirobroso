//go:build !windows

package workspace

import "os/exec"

func hideVideoEncoderWindow(_ *exec.Cmd) {}
