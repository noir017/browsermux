package native

import (
	"os"
	"os/exec"
)

// Run 标识浏览器的一次运行。重新打开本程序后，靠它确认还开着的就是当时从这里打开的那个，
// 而不是用户后来自己打开的。
type Run struct {
	PID int `json:"pid"`
	// Token 每次运行都不同，避免把重复使用同一个进程号的别的进程当成它。
	Token string `json:"token"`
}

// Adopt 接管上次从这里打开、现在还开着的浏览器。返回值可以用于 Owns 和 Close，不能用于 Wait。
func Adopt(run Run) (*exec.Cmd, error) {
	process, err := os.FindProcess(run.PID)
	if err != nil {
		return nil, err
	}
	return &exec.Cmd{Env: []string{envMarker}, Process: process}, nil
}
