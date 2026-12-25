//go:build !windows

package native

import (
	"net"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

// InUse 表示浏览器正开着，包括关掉窗口后仍在后台运行的情况。
func (b Browser) InUse() bool {
	conn, err := net.DialTimeout("unix", filepath.Join(b.DataDir, "SingletonSocket"), time.Second)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func requestClose(cmd *exec.Cmd) error { return cmd.Process.Signal(syscall.SIGTERM) }
