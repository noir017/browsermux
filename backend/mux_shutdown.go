package backend

import (
	"fmt"
	"os"
	"os/exec"
	goruntime "runtime"
	"slices"
	"sync"
	"syscall"
	"time"

	"ant-chrome/backend/internal/logger"
	"ant-chrome/mux/native"
)

// 退出程序时关闭所有还开着的浏览器。
//
// Chromium 隔几十秒才把 Cookie 写进磁盘，强行结束会丢掉刚登录的状态，所以先请它自己退出。
// 所有实例同时处理，加起来不超过 10 秒：docker stop 默认只等 10 秒，之后会连浏览器一起强行结束。
// 所以排在退出流程的最前面：等后台任务最多要 8 秒，等正在执行的页面操作可能更久。
// 等的时候后台任务又打开的浏览器，在停止其他服务时再关一次。
//
// 用户平时使用的浏览器继续开着，走了本机代理桥接的除外，见 mux_native_run.go。
var (
	muxShutdownCloseWait = 6 * time.Second
	muxShutdownTermWait  = 1500 * time.Millisecond
	muxShutdownKillWait  = 500 * time.Millisecond
	muxBrowserExitWait   = 15 * time.Second
)

const (
	// 连不上调试端口时不马上发 SIGTERM。在终端按 Ctrl+C、systemd 停止服务时，浏览器同时也收到了信号，
	// 正在退出；Chromium 只有第一个信号是正常退出，再收到一个会立即结束。
	muxShutdownNoPortWait = 2 * time.Second
	muxShutdownPoll       = 50 * time.Millisecond
)

type muxOpenBrowser struct {
	profileID   string
	cmd         *exec.Cmd
	monitor     *browserProcessMonitor
	debugPort   int
	userDataDir string
}

func (a *App) muxCloseAllBrowsers() {
	var closing sync.WaitGroup
	for _, browser := range a.muxTakeOpenBrowsers() {
		closing.Go(func() { a.muxCloseBrowser(browser) })
	}
	closing.Wait()
}

// muxTakeOpenBrowsers 列出还开着的浏览器，并停掉对它们的监控，免得把正常退出当成崩溃。
func (a *App) muxTakeOpenBrowsers() []muxOpenBrowser {
	a.browserMgr.Mutex.Lock()
	defer a.browserMgr.Mutex.Unlock()
	browsers := make([]muxOpenBrowser, 0, len(a.browserMgr.BrowserProcesses))
	for id, cmd := range a.browserMgr.BrowserProcesses {
		browsers = append(browsers, muxOpenBrowser{profileID: id, cmd: cmd})
	}
	for id, profile := range a.browserMgr.Profiles {
		if profile != nil && profile.Running && a.browserMgr.BrowserProcesses[id] == nil {
			browsers = append(browsers, muxOpenBrowser{profileID: id})
		}
	}
	for i := range browsers {
		id := browsers[i].profileID
		if profile := a.browserMgr.Profiles[id]; profile != nil {
			browsers[i].debugPort = profile.DebugPort
			browsers[i].userDataDir = a.browserMgr.ResolveUserDataDir(profile)
		}
		if monitor := a.browserProcessMonitors[id]; monitor != nil && monitor.cmd != nil {
			browsers[i].monitor = monitor
		}
		delete(a.browserProcessMonitors, id)
	}
	return browsers
}

// muxCloseBrowser 依次尝试：请浏览器自己关闭、SIGTERM、强行结束。
func (a *App) muxCloseBrowser(browser muxOpenBrowser) {
	log := logger.New("Browser")
	if native.Owns(browser.cmd) {
		if !a.nativeUsesBridge(browser.profileID) {
			log.Info("退出程序，本机浏览器继续开着", logger.F("profile_id", browser.profileID))
			return
		}
		if err := a.stopProcessCmd(browser.cmd); err != nil {
			log.Warn("退出程序时本机浏览器没有关闭", logger.F("profile_id", browser.profileID), logger.F("error", err.Error()))
		}
		return
	}
	pid := 0
	if browser.cmd != nil && browser.cmd.Process != nil {
		pid = browser.cmd.Process.Pid
	} else if a.muxIsNative(browser.profileID) {
		return // 用户平时使用的浏览器，已经不归这里管，让它继续开着。
	} else {
		pid = muxMainBrowserPID(browser.userDataDir)
	}
	running := func() bool {
		switch {
		case browser.monitor != nil:
			return !browser.monitor.HasExited()
		case pid > 0:
			return isProcessAlive(pid)
		default:
			return canConnectDebugPort(browser.debugPort, browserDebugProbeTimeout)
		}
	}
	exitedWithin := func(timeout time.Duration) bool {
		for deadline := time.Now().Add(timeout); running(); time.Sleep(muxShutdownPoll) {
			if time.Now().After(deadline) {
				return false
			}
		}
		return true
	}

	// 浏览器卡住时这个调用要等很久才返回，所以放到一边，不占用等待时间。
	asked := make(chan error, 1)
	go func() { asked <- cdpBrowserCall(browser.debugPort, "Browser.close", nil) }()
	started := time.Now()
	for wait := muxShutdownCloseWait; running() && time.Since(started) < wait; time.Sleep(muxShutdownPoll) {
		select {
		case err := <-asked:
			if err != nil {
				wait = min(wait, muxShutdownNoPortWait)
			}
		default:
		}
	}
	if !running() {
		log.Info("退出程序时关闭实例", logger.F("profile_id", browser.profileID), logger.F("duration_ms", time.Since(started).Milliseconds()))
		return
	}

	log.Warn("退出程序时浏览器没有响应关闭请求，强行结束", logger.F("profile_id", browser.profileID), logger.F("pid", pid))
	if pid <= 0 {
		return
	}
	// Windows 没有 SIGTERM，下面两个函数自己会先温和关闭。
	if goruntime.GOOS != "windows" {
		if process, err := os.FindProcess(pid); err == nil && process.Signal(syscall.SIGTERM) == nil && exitedWithin(muxShutdownTermWait) {
			return
		}
	}
	var err error
	if browser.cmd != nil {
		err = a.stopProcessCmd(browser.cmd)
	} else {
		err = terminateBrowserUserDataProcess(pid, muxShutdownKillWait)
	}
	if err != nil || !exitedWithin(muxShutdownKillWait) {
		log.Error("退出程序时没能结束浏览器", logger.F("profile_id", browser.profileID), logger.F("pid", pid), logger.F("error", errorMessage(err)))
	}
}

// muxMainBrowserPID 按用户数据目录找浏览器主进程，找不到时返回 0。
func muxMainBrowserPID(userDataDir string) int {
	processes, err := findBrowserUserDataProcesses(userDataDir)
	if err != nil {
		logger.New("Browser").Warn("查找浏览器进程失败", logger.F("user_data_dir", userDataDir), logger.F("error", err.Error()))
	}
	for _, process := range processes {
		if !isBrowserChildProcessCommandLine(process.CommandLine) {
			return process.PID
		}
	}
	return 0
}

// muxWaitBrowserExit 等浏览器完全退出。停止实例时只等到调试端口关闭，这时浏览器还在写数据库，
// 马上打包用户数据会遇到文件消失，或者打进去写了一半的内容。
//
// 要等所有进程：主进程被强行结束时，管 Cookie 和存储的子进程还会写一会儿。主进程不在了，
// 剩下的子进程自己会退出；等满时间还在的是卡住了，不再等。
func (a *App) muxWaitBrowserExit(profile *BrowserProfile) error {
	userDataDir := a.browserMgr.ResolveUserDataDir(profile)
	for deadline := time.Now().Add(muxBrowserExitWait); ; time.Sleep(100 * time.Millisecond) {
		processes, err := findBrowserUserDataProcesses(userDataDir)
		if err == nil && len(processes) == 0 {
			return nil
		}
		if time.Now().Before(deadline) {
			continue
		}
		if err != nil {
			return fmt.Errorf("查不到浏览器有没有完全退出: %w", err)
		}
		if slices.ContainsFunc(processes, func(item browserUserDataProcess) bool { return !isBrowserChildProcessCommandLine(item.CommandLine) }) {
			return fmt.Errorf("浏览器还没有完全退出，请稍后再试")
		}
		logger.New("Browser").Warn("浏览器的子进程一直没有退出，不再等", logger.F("profile_id", profile.ProfileId), logger.F("count", len(processes)))
		return nil
	}
}
