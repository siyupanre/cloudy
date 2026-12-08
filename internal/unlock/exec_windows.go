package unlock

import (
	"context"
	"os/exec"
	"path/filepath"
	"strconv"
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
// earlier version left behind, and waits for them to be gone, returning
// how many there were. Only browsers are ended, of the name browser has,
// and only those started on the profile: their command lines tell it as
// --user-data-dir (fork; not every command line naming the dir, as
// PowerShell's own does).
func endStale(browser, dir string) int {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
	script := "$p = @(Get-CimInstance Win32_Process | " +
		"Where-Object { $_.ProcessId -ne $PID -and $_.Name -eq " + quote(filepath.Base(browser)) + " -and $_.CommandLine -and " +
		"$_.CommandLine.IndexOf(" + quote("--user-data-dir="+dir) + ", [StringComparison]::OrdinalIgnoreCase) -ge 0 }); " +
		"$p | ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue }; " +
		"$p | ForEach-Object { Wait-Process -Id $_.ProcessId -Timeout 5 -ErrorAction SilentlyContinue }; " +
		"$p.Count"
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script)
	hideWindow(cmd)
	out, _ := cmd.Output()
	n, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		n = -1
	}
	time.Sleep(500 * time.Millisecond) // for the profile's lock to go with them
	return n
}
