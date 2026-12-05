//go:build !windows

package unlock

import "os/exec"

func hideWindow(cmd *exec.Cmd) {}
