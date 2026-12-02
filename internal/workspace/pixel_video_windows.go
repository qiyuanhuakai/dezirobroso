package workspace

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

func hideVideoEncoderWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
}
