//go:build windows

package native

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
)

// InUse 表示浏览器正开着，包括关掉窗口后仍在后台运行的情况。
// 浏览器运行时独占 lockfile，其他进程打不开它。
func (b Browser) InUse() bool {
	file, err := os.OpenFile(filepath.Join(b.DataDir, "lockfile"), os.O_RDWR, 0)
	if err == nil {
		_ = file.Close()
		return false
	}
	return !errors.Is(err, fs.ErrNotExist)
}

// requestClose 相当于点窗口的关闭按钮，不带 /F。
func requestClose(cmd *exec.Cmd) error {
	kill := exec.Command("taskkill", "/PID", strconv.Itoa(cmd.Process.Pid), "/T")
	kill.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return kill.Run()
}
