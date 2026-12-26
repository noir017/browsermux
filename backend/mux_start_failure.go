package backend

import (
	"io"
	"os/exec"
	"strings"
	"time"
)

// muxStderrDrain 是浏览器退出后，最多再等多久把错误输出读完。它的子进程可能还占着输出，所以不能一直等。
const muxStderrDrain = 200 * time.Millisecond

// muxWaitBrowser 等浏览器退出，并把剩下的错误输出读完。
//
// 不用 cmd.Wait：进程一退出它就关掉管道，还没读到的内容会丢，而启动失败的原因正好在最后几行。
func muxWaitBrowser(cmd *exec.Cmd, stderr io.Closer, stderrDone <-chan struct{}) error {
	state, err := cmd.Process.Wait()
	select {
	case <-stderrDone:
	case <-time.After(muxStderrDrain):
	}
	_ = stderr.Close()
	if err == nil && !state.Success() {
		err = &exec.ExitError{ProcessState: state}
	}
	return err
}

// muxIsExitNoise 判断这行输出是不是主进程退出后子进程写的，它不是启动失败的原因。
func muxIsExitNoise(line string) bool { return strings.Contains(line, "/zygote_linux.cc") }

// muxStartupCrashed 判断浏览器是不是真的没启动起来，是的话不用再等。
//
// 启动器先退出、浏览器随后才就绪的内核也存在，所以要同时满足两条：退出码不是 0，
// 并且没有别的进程在用这个用户数据目录。查不了进程时按原来的方式继续等。
func muxStartupCrashed(result browserProcessExitResult, userDataDir string) bool {
	if result.Err == nil {
		return false
	}
	time.Sleep(200 * time.Millisecond) // 留给启动器刚拉起的进程
	processes, err := findBrowserUserDataProcesses(userDataDir)
	return err == nil && len(processes) == 0
}
