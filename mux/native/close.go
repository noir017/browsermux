package native

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"time"
)

// ErrStillOpen 表示浏览器没有在限定时间内关闭。
var ErrStillOpen = errors.New("浏览器还没有关闭，可能有网页在等你确认，请到浏览器里处理")

// Close 请求浏览器正常退出并等待，不会强行结束，避免丢失没保存的内容。
// alive 用来判断进程是否还在，由调用方提供，因为等待进程退出的是另一个协程。
func Close(cmd *exec.Cmd, timeout time.Duration, alive func(pid int) bool) error {
	return closeWith(cmd, timeout, alive, requestClose)
}

// requestFailedGrace 是请求报错后再等一会儿的时间：浏览器可能已经在退出了。
const requestFailedGrace = 2 * time.Second

func closeWith(cmd *exec.Cmd, timeout time.Duration, alive func(pid int) bool, request func(*exec.Cmd) error) error {
	if cmd == nil || cmd.Process == nil || !alive(cmd.Process.Pid) {
		return nil
	}
	failure := ErrStillOpen
	if err := request(cmd); err != nil && !errors.Is(err, os.ErrProcessDone) {
		failure = fmt.Errorf("没有关掉浏览器，请到浏览器里退出：%w", err)
		timeout = min(timeout, requestFailedGrace)
	}
	for deadline := time.Now().Add(timeout); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if !alive(cmd.Process.Pid) {
			return nil
		}
	}
	return failure
}

// taskkillArgs 是 Windows 上请求浏览器关闭的参数，相当于点窗口的关闭按钮。
//
// 不带 /T：那会连子进程一起请求，而子进程没有窗口、关不掉，主进程又因为“还有子进程在运行”被拒绝，最后什么都没关。
// 不带 /F：那是强行结束，会丢失没保存的内容。
func taskkillArgs(pid int) []string { return []string{"/PID", strconv.Itoa(pid)} }
