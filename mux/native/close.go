package native

import (
	"errors"
	"os"
	"os/exec"
	"time"
)

// ErrStillOpen 表示浏览器没有在限定时间内关闭。
var ErrStillOpen = errors.New("浏览器还没有关闭，请到浏览器里看看有没有窗口在等你确认，或者稍后再试")

// Close 请求浏览器正常退出并等待，不会强行结束，刚登录的状态和标签页都能存下来。
//
// 浏览器收到请求后直接退出，不会问网页里没保存的内容要不要留，所以界面上要先让用户确认。
// alive 用来判断进程是否还在，由调用方提供，因为等待进程退出的是另一个协程。
func Close(cmd *exec.Cmd, timeout time.Duration, alive func(pid int) bool) error {
	if cmd == nil || cmd.Process == nil || !alive(cmd.Process.Pid) {
		return nil
	}
	if err := requestClose(cmd); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return err
	}
	for deadline := time.Now().Add(timeout); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if !alive(cmd.Process.Pid) {
			return nil
		}
	}
	return ErrStillOpen
}
