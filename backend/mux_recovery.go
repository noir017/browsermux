package backend

import (
	"net"
	"net/url"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"strings"
	"time"

	"ant-chrome/backend/internal/logger"
)

// 程序崩溃，或选了“仅退出应用”后，浏览器还开着。重开时按进程命令行里的用户数据目录把它们找回来。
//
// 不能只看 DevToolsActivePort 文件：指定了固定的调试端口时，Chromium 不写这个文件。

// muxListBrowserProcesses 列出所有带 --user-data-dir 的浏览器主进程，不包括子进程。
var muxListBrowserProcesses = muxListBrowserProcessesOS

type muxRecoverable struct {
	browserRuntimeDetection
	warning string
}

func (a *App) muxStoppedUserDataDirs() []string {
	dirs := make([]string, 0, len(a.browserMgr.Profiles))
	for _, profile := range a.browserMgr.Profiles {
		if profile != nil && !profile.Running {
			dirs = append(dirs, a.browserMgr.ResolveUserDataDir(profile))
		}
	}
	return dirs
}

// muxRunningBrowsers 返回正在使用这些用户数据目录、并且可以接管的浏览器。只查询一次进程。
func muxRunningBrowsers(userDataDirs []string) map[string]muxRecoverable {
	processes, err := muxListBrowserProcesses()
	if err != nil {
		logger.New("Browser").Warn("查找还开着的浏览器失败", logger.F("error", err.Error()))
	}
	found := map[string]muxRecoverable{}
	if len(processes) == 0 {
		return found
	}
	for _, dir := range userDataDirs {
		for _, process := range processes {
			port := parseRemoteDebuggingPort(process.CommandLine)
			if port <= 0 || !muxUsesUserDataDir(process.CommandLine, dir) || probeBrowserDebugPort(port, browserDebugProbeTimeout) != nil {
				continue
			}
			found[dir] = muxRecoverable{
				browserRuntimeDetection{PID: process.PID, DebugPort: port, DebugReady: true},
				muxLostProxyWarning(process.CommandLine),
			}
			break
		}
	}
	return found
}

// muxUsesUserDataDir 判断命令行用的是不是这个用户数据目录。
//
// ps 的输出没有引号，目录里的空格和参数之间的空格分不清，所以整段比较，并且要求后面紧跟下一个参数，
// 免得把“a b”当成“a”。
func muxUsesUserDataDir(commandLine, dir string) bool {
	if strings.TrimSpace(dir) == "" {
		return false
	}
	dir = filepath.Clean(dir)
	if goruntime.GOOS == "windows" {
		commandLine, dir = strings.ToLower(commandLine), strings.ToLower(dir)
	}
	for _, flag := range []string{"--user-data-dir=", `--user-data-dir="`, "--user-data-dir ", `--user-data-dir "`} {
		if _, rest, ok := strings.Cut(commandLine, flag+dir); ok {
			rest = strings.TrimLeft(rest, `/\`)
			if rest == "" || rest[0] == '"' || strings.HasPrefix(rest, " -") {
				return true
			}
		}
	}
	return false
}

// muxLostProxyWarning 检查浏览器使用的本机代理端口还在不在。代理进程跟着上一次运行结束后，
// 浏览器不会改成直连，只是网页都打不开。
func muxLostProxyWarning(commandLine string) string {
	for _, arg := range splitProcessCommandLine(commandLine) {
		value, ok := strings.CutPrefix(arg, "--proxy-server=")
		if !ok {
			continue
		}
		server, err := url.Parse(value)
		if err != nil {
			return ""
		}
		ip := net.ParseIP(server.Hostname())
		port, _ := strconv.Atoi(server.Port())
		if ip == nil || !ip.IsLoopback() || port <= 0 || canConnectDebugPort(port, 250*time.Millisecond) {
			return ""
		}
		return "程序重启后代理已经断开，网页会打不开，请重启这个实例"
	}
	return ""
}
