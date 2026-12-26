//go:build windows

package native

import (
	"os/exec"
	"strconv"

	"golang.org/x/sys/windows"
)

// CurrentRun 返回进程号为 pid 的浏览器现在这次运行，没有开着时 ok 为 false。
// 进程号会重复使用，加上创建时间才能确定是同一个进程。
func (b Browser) CurrentRun(pid int) (run Run, ok bool) {
	if pid <= 0 || !b.InUse() {
		return Run{}, false
	}
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return Run{}, false
	}
	defer func() { _ = windows.CloseHandle(process) }()
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(process, &created, &exited, &kernel, &user); err != nil {
		return Run{}, false
	}
	return Run{PID: pid, Token: strconv.FormatInt(created.Nanoseconds(), 10)}, true
}

// Detach 在 Windows 上不需要做什么：浏览器不是命令行程序，不会收到终端的信号。
func Detach(*exec.Cmd) {}
