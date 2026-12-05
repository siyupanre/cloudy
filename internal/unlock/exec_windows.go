package unlock

import (
	"os/exec"
	"syscall"
)

// hideWindow keeps the browser's window from showing, on top of placing it
// off the screen.
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}
