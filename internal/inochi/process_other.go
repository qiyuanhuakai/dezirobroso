//go:build !windows

package inochi

import "os/exec"

func hide(cmd *exec.Cmd) {}
