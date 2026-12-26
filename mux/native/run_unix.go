//go:build !windows

package native

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// CurrentRun 返回浏览器现在这次运行，没有开着时 ok 为 false。
// 浏览器开着时，SingletonLock 指向“主机名-主进程号”，SingletonCookie 是这次运行的随机数。
func (b Browser) CurrentRun(int) (run Run, ok bool) {
	if !b.InUse() {
		return Run{}, false
	}
	lock, _ := os.Readlink(filepath.Join(b.DataDir, "SingletonLock"))
	cookie, _ := os.Readlink(filepath.Join(b.DataDir, "SingletonCookie"))
	pid, _ := strconv.Atoi(lock[strings.LastIndex(lock, "-")+1:])
	return Run{PID: pid, Token: cookie}, pid > 0 && cookie != ""
}

// Detach 在启动前调用，让本机浏览器不随本程序退出：在终端里按 Ctrl+C 或关掉终端时，
// 信号会发给同一个会话里的所有进程。不是本机浏览器时什么都不做。
func Detach(cmd *exec.Cmd) {
	if Owns(cmd) {
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	}
}
