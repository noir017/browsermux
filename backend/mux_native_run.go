package backend

import (
	"encoding/json"
	goruntime "runtime"
	"time"

	"ant-chrome/backend/internal/logger"
	"ant-chrome/mux/native"
)

// 退出程序时，用户平时使用的浏览器默认继续开着，下次打开程序再认回来。
//
// 走了本机代理桥接的除外：代理会跟着程序停，留着也打不开网页，所以一起关，关窗口前先提示。

// nativeRun 是从这里打开的一次运行，存在数据库里。
type nativeRun struct {
	native.Run
	// Port 是浏览器自己的调试端口，0 表示打开时不允许控制。User 见 native.ScopeOptions。
	Port  int    `json:"port,omitempty"`
	User  string `json:"user,omitempty"`
	Proxy string `json:"proxy,omitempty"`
}

const (
	nativeScopeRecoverWait = 3 * time.Second
	nativeAdoptedPoll      = 500 * time.Millisecond
)

// muxSaveNativeRun 记下刚打开的浏览器。
func (a *App) muxSaveNativeRun(profile *BrowserProfile, item native.Browser, launch native.Launch) {
	log := logger.New("Browser")
	run, ok := item.CurrentRun(profile.Pid)
	if !ok {
		log.Warn("没有找到本机浏览器的运行标记，重新打开程序后将认不出它", logger.F("profile_id", profile.ProfileId))
		return
	}
	record := nativeRun{Run: run, Port: launch.DebugPort, Proxy: launch.ProxyServer}
	if scope, ok := a.mux.nativeScopes.Load(profile.Pid); ok {
		record.User = scope.(*native.Scope).User()
	}
	data, err := json.Marshal(record)
	if err == nil {
		_, err = a.db.GetConn().Exec(`UPDATE mux_native_profiles SET last_run = ? WHERE profile_id = ?`, string(data), profile.ProfileId)
	}
	if err != nil {
		log.Warn("保存本机浏览器的运行标记失败", logger.F("profile_id", profile.ProfileId), logger.F("error", err.Error()))
	}
}

// muxRecoverNative 找回从这里打开、现在还开着的本机浏览器。
func (a *App) muxRecoverNative() {
	settings, err := a.NativeProfiles()
	if err != nil {
		logger.New("Browser").Warn("查找还开着的本机浏览器失败", logger.F("error", err.Error()))
	}
	for _, setting := range settings {
		var data string
		var run nativeRun
		if a.db.GetConn().QueryRow(`SELECT last_run FROM mux_native_profiles WHERE profile_id = ?`, setting.ProfileId).Scan(&data) != nil ||
			json.Unmarshal([]byte(data), &run) != nil {
			continue
		}
		item, ok := native.Find(setting.Browser)
		if !ok {
			continue
		}
		if current, ok := item.CurrentRun(run.PID); ok && current == run.Run {
			a.muxAdoptNative(setting, item, run)
		}
	}
}

func (a *App) muxAdoptNative(setting NativeProfile, item native.Browser, run nativeRun) {
	log := logger.New("Browser")
	cmd, err := native.Adopt(run.Run)
	if err != nil {
		log.Warn("接管本机浏览器失败", logger.F("profile_id", setting.ProfileId), logger.F("error", err.Error()))
		return
	}
	launch := native.Launch{UserDir: setting.UserDir, DebugPort: run.Port, ProxyServer: run.Proxy}
	port, ready := 0, false
	if run.Port > 0 {
		if port, err = nextAvailablePort(); err != nil {
			log.Warn("分配调试端口失败，本机浏览器暂时不能控制", logger.F("profile_id", setting.ProfileId), logger.F("error", err.Error()))
		} else {
			// 导入备份后重新认回来时，原来的端口还开着。
			if old, ok := a.mux.nativeScopes.LoadAndDelete(run.PID); ok {
				old.(*native.Scope).Close()
			}
			a.mux.nativeScopes.Store(run.PID, openNativeScope(setting.ProfileId, item, launch, port, run.User))
			for deadline := time.Now().Add(nativeScopeRecoverWait); !ready && time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
				ready = probeBrowserDebugPort(port, browserDebugProbeTimeout) == nil
			}
		}
	}

	a.browserMgr.Mutex.Lock()
	defer a.browserMgr.Mutex.Unlock()
	profile := a.browserMgr.Profiles[setting.ProfileId]
	if profile == nil || profile.Running {
		return
	}
	_, args, _ := item.Build(launch)
	a.markProfileLastLaunchArgsLocked(profile, args)
	a.markProfileRunningLocked(profile.ProfileId, profile, cmd, run.PID, port, ready, muxLostProxyWarning("--proxy-server="+run.Proxy))
	monitor := watchAdoptedNative(run.PID)
	a.setBrowserProcessMonitorLocked(profile.ProfileId, monitor)
	go a.waitBrowserProcess(profile.ProfileId, monitor)
	if port > 0 && !ready {
		go a.waitBrowserDebugReadyAsync(profile.ProfileId, port, browserAsyncDebugAttachTimeout, monitor)
	}
	log.Info("找回还开着的本机浏览器", logger.F("profile_id", profile.ProfileId), logger.F("pid", run.PID), logger.F("debug_port", port))
}

// watchAdoptedNative 监视不是本程序子进程的浏览器什么时候退出。
func watchAdoptedNative(pid int) *browserProcessMonitor {
	monitor := &browserProcessMonitor{waitDone: make(chan struct{})}
	poll := nativeAdoptedPoll
	if goruntime.GOOS == "windows" {
		poll *= 6 // 每次都要运行 tasklist
	}
	go func() {
		defer close(monitor.waitDone)
		for isProcessAlive(pid) {
			time.Sleep(poll)
		}
	}()
	return monitor
}

func (a *App) nativeUsesBridge(profileID string) bool {
	a.bridgeMu.Lock()
	defer a.bridgeMu.Unlock()
	return a.profileBridgeRefs[profileID].valid()
}

// NativeClosedOnQuit 返回退出程序时会一起关掉的本机浏览器的实例名。
//
// 不能等全局锁：启动实例时会一直占着它，关窗口就没有反应了。
func (a *App) NativeClosedOnQuit() []string {
	names := []string{}
	if a == nil || a.db == nil {
		return names
	}
	rows, err := a.db.GetConn().Query(`
		SELECT n.profile_id, p.profile_name FROM mux_native_profiles n
		JOIN browser_profiles p ON p.profile_id = n.profile_id ORDER BY p.profile_name`)
	if err != nil {
		return names
	}
	defer rows.Close()
	for rows.Next() {
		var id, name string
		if rows.Scan(&id, &name) == nil && a.nativeUsesBridge(id) {
			names = append(names, name)
		}
	}
	return names
}
