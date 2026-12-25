//go:build !windows

package native

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

// InUse 表示浏览器正开着，包括关掉窗口后仍在后台运行的情况。
func (b Browser) InUse() bool {
	socket := filepath.Join(b.DataDir, "SingletonSocket")
	// 它是个链接。数据目录太深时直接连会因为路径太长失败，浏览器也是先读出链接再连。
	if target, err := os.Readlink(socket); err == nil && filepath.IsAbs(target) {
		socket = target
	}
	conn, err := net.DialTimeout("unix", socket, time.Second)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func requestClose(cmd *exec.Cmd) error { return cmd.Process.Signal(syscall.SIGTERM) }
