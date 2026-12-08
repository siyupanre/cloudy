//go:build !windows

package unlock

import (
	"os/exec"
	"time"
)

func hideWindow(cmd *exec.Cmd) {}

func bindToApp(cmd *exec.Cmd) (release func()) { return func() {} }

// endStale ends the browsers still running on the profile dir; how many
// it does not tell (-1).
func endStale(browser, dir string) int {
	exec.Command("pkill", "-f", "--", "--user-data-dir="+dir).Run()
	time.Sleep(time.Second) // for the profile's lock to go with them
	return -1
}
