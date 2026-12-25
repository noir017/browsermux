package backend

import "time"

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
