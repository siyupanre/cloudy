package unlock

import (
	"context"
	"os/exec"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// hideWindow keeps the browser's window from showing, on top of placing it
// off the screen.
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}

// bindToApp puts the browser, and what it starts from now, in a job that
// ends with the app: the app quitting halfway, closed by its installer
// say, left the browser running, unseen but in the taskbar, holding the
// profile, so that every refresh after failed. Closing what it returns,
// once the browser is done, ends whatever of it is left too.
func bindToApp(cmd *exec.Cmd) (release func()) {
	release = func() {}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		windows.CloseHandle(job)
		return
	}
	proc, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		windows.CloseHandle(job)
		return
	}
	defer windows.CloseHandle(proc)
	if err := windows.AssignProcessToJobObject(job, proc); err != nil {
		windows.CloseHandle(job)
		return
	}
	// The handle stays open while the app does: when the app ends, however
	// it ends, Windows closes it, and the job's processes with it.
	return func() { windows.CloseHandle(job) }
}

// endStale ends the browsers still running on the profile dir, as one an
// earlier version left behind: their command lines name it.
func endStale(dir string) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	quoted := strings.ReplaceAll(dir, "'", "''")
	script := "Get-CimInstance Win32_Process | Where-Object { $_.CommandLine -and $_.CommandLine.Contains('" + quoted + "') } | ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue }"
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script)
	hideWindow(cmd)
	cmd.Run()
	time.Sleep(time.Second) // for the profile's lock to go with them
}
