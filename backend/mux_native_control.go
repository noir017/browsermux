package backend

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"time"

	"ant-chrome/backend/internal/logger"
	"ant-chrome/mux/native"
)

// muxStartControlledNative 打开时带上调试端口，之后的等待就绪和状态管理与普通实例相同。
//
// 实例记录的调试端口不是浏览器自己的，而是只看得到选定用户的那个，见 native.Scope。
func (a *App) muxStartControlledNative(input browserStartInput, profile *BrowserProfile, item native.Browser, launch native.Launch, bridge profileProxyBridgeRef) (*BrowserProfile, error) {
	port, browserPort, err := nextTwoPorts()
	if err != nil {
		err = fmt.Errorf("实例启动失败：分配调试端口失败：%w", err)
		profile.LastError = err.Error()
		return profile, err
	}
	placeholder := a.browserMgr.ResolveUserDataDir(profile)
	launch.DebugPort, launch.OtherConfigDir = browserPort, filepath.Join(placeholder, "native")
	path, args, env := item.Build(launch)
	readyTimeout, stableWindow := a.browserStartTimingSettings()
	attempts := browserStartAttemptCount()
	scope := openNativeScope(profile.ProfileId, item, launch, port, "")
	defer func() {
		if profile.Running {
			a.mux.nativeScopes.Store(profile.Pid, scope)
			a.muxSaveNativeRun(profile, item, launch)
		} else {
			scope.Close()
		}
	}()
	started, err := a.startBrowserProfileWithPlan(input, &browserStartPlan{
		profile: profile, chromeBinaryPath: path, processEnv: env, userDataDir: placeholder, args: args,
		assignedDebugPort: port, startReadyTimeout: readyTimeout, startStableWindow: stableWindow,
		maxStartAttempts: attempts, totalReadyTimeout: time.Duration(attempts) * readyTimeout,
		effectiveProxy: launch.ProxyServer, acquiredProxyBridge: bridge,
	})
	if err != nil && isNoDisplayOutput(err.Error()) {
		err = fmt.Errorf("实例启动失败：%w", noDisplayError(item))
		profile.LastError = err.Error()
	}
	return started, err
}

func nextTwoPorts() (first, second int, err error) {
	if first, err = nextAvailablePort(); err != nil {
		return 0, 0, err
	}
	for second = first; second == first; {
		if second, err = nextAvailablePort(); err != nil {
			return 0, 0, err
		}
	}
	return first, second, nil
}

// openNativeScope 在 port 上准备只看得到这个用户的调试端口。
func openNativeScope(profileID string, item native.Browser, launch native.Launch, port int, user string) *native.Scope {
	return native.OpenScope(native.ScopeOptions{
		BrowserPort: launch.DebugPort, Port: port, User: user,
		Open: func(url string) error { return openNativeURLs(item, launch, []string{url}) },
		Ready: func(_ string, err error) {
			if err != nil {
				logger.New("Browser").Error("原生实例不能控制", logger.F("profile_id", profileID), logger.F("error", err.Error()))
			}
		},
	})
}

// muxCloseNative 请求本机浏览器正常退出。
func (a *App) muxCloseNative(cmd *exec.Cmd) error {
	if err := native.Close(cmd, muxNativeCloseTimeout, isProcessAlive); err != nil {
		return err
	}
	// 浏览器退出后端口会自动关闭，这里等它关完：调用方马上会检查端口还能不能连上。
	if scope, ok := a.mux.nativeScopes.LoadAndDelete(cmd.Process.Pid); ok {
		scope.(*native.Scope).Close()
	}
	return nil
}

// openNativeURLs 让正开着的本机浏览器打开网址，由浏览器自己转交给现有窗口。
//
// 浏览器如果恰好已经退出，这里会重新打开它，所以要带上同样的代理，不能变成直连。
func openNativeURLs(item native.Browser, launch native.Launch, urls []string) error {
	path, args, env := item.Build(native.Launch{UserDir: launch.UserDir, URLs: urls, ProxyServer: launch.ProxyServer})
	cmd := exec.Command(path, args...)
	cmd.Env = env
	native.Detach(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("%s", describeChromeProcessStartError(path, err))
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
