package backend

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"ant-chrome/backend/internal/browser"
	"ant-chrome/backend/internal/logger"
	"ant-chrome/mux/native"
)

// 原生模式：实例直接使用本机 Chrome、Edge 等浏览器平时的数据目录，相当于平时打开它。
//
// 原来的数据目录只出现在启动命令里，实例自己的 UserDataDir 仍是一个空的占位目录。
// 写书签、清理会话、备份、快照、删除等功能都按 UserDataDir 工作，所以碰不到用户的数据，
// 以后新加的功能也一样。

const (
	muxNativeCloseTimeout = 8 * time.Second
	// muxNativeSettle 内就退出，说明没有真正打开。
	muxNativeSettle = 1500 * time.Millisecond
)

// NativeBrowser 是本机安装的一个浏览器。
type NativeBrowser struct {
	Id      string              `json:"id"`
	Name    string              `json:"name"`
	Running bool                `json:"running"`
	Users   []NativeBrowserUser `json:"users"`
}

// NativeBrowserUser 是浏览器里的一个用户，profileId 不为空表示已经添加过。
type NativeBrowserUser struct {
	Dir       string `json:"dir"`
	Name      string `json:"name"`
	Email     string `json:"email"`
	ProfileId string `json:"profileId"`
}

// NativeBrowserList 是可以添加的本机浏览器。
type NativeBrowserList struct {
	// Controllable 表示当前系统支持“允许 agent 控制”。
	Controllable bool            `json:"controllable"`
	Browsers     []NativeBrowser `json:"browsers"`
}

// NativeProfile 是一个原生模式实例的设置。
type NativeProfile struct {
	ProfileId    string `json:"profileId"`
	Browser      string `json:"browser"`
	BrowserName  string `json:"browserName"`
	UserDir      string `json:"userDir"`
	AllowControl bool   `json:"allowControl"`
}

// NativeBrowsers 列出本机浏览器和里面的用户。
func (a *App) NativeBrowsers() (NativeBrowserList, error) {
	list := NativeBrowserList{Controllable: native.Controllable(), Browsers: []NativeBrowser{}}
	profiles, err := a.NativeProfiles()
	if err != nil {
		return list, err
	}
	added := make(map[string]string, len(profiles))
	for _, profile := range profiles {
		added[profile.Browser+"/"+profile.UserDir] = profile.ProfileId
	}
	for _, item := range native.List() {
		entry := NativeBrowser{Id: item.ID, Name: item.Name, Running: item.InUse(), Users: []NativeBrowserUser{}}
		for _, user := range item.Users() {
			entry.Users = append(entry.Users, NativeBrowserUser{
				Dir: user.Dir, Name: user.Name, Email: user.Email, ProfileId: added[item.ID+"/"+user.Dir],
			})
		}
		list.Browsers = append(list.Browsers, entry)
	}
	return list, nil
}

// NativeProfiles 返回所有原生模式实例，不包括回收站里的。
func (a *App) NativeProfiles() ([]NativeProfile, error) {
	profiles := []NativeProfile{}
	if a == nil || a.db == nil {
		return profiles, nil
	}
	rows, err := a.db.GetConn().Query(`
		SELECT n.profile_id, n.browser, n.user_dir, n.allow_control
		FROM mux_native_profiles n JOIN browser_profiles p ON p.profile_id = n.profile_id
		WHERE COALESCE(p.deleted_at, '') = ''`)
	if err != nil {
		return profiles, fmt.Errorf("读取原生模式实例失败: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		profile, err := scanNativeProfile(rows)
		if err != nil {
			return profiles, err
		}
		profiles = append(profiles, profile)
	}
	return profiles, rows.Err()
}

func scanNativeProfile(row interface{ Scan(...any) error }) (NativeProfile, error) {
	var profile NativeProfile
	err := row.Scan(&profile.ProfileId, &profile.Browser, &profile.UserDir, &profile.AllowControl)
	profile.BrowserName = native.NameOf(profile.Browser)
	return profile, err
}

func (a *App) muxNativeProfile(profileID string) (NativeProfile, bool, error) {
	if a == nil || a.db == nil {
		return NativeProfile{}, false, nil
	}
	profile, err := scanNativeProfile(a.db.GetConn().QueryRow(
		`SELECT profile_id, browser, user_dir, allow_control FROM mux_native_profiles WHERE profile_id = ?`, profileID))
	if errors.Is(err, sql.ErrNoRows) {
		return NativeProfile{}, false, nil
	}
	if err != nil {
		return NativeProfile{}, false, fmt.Errorf("读取原生模式设置失败: %w", err)
	}
	return profile, true, nil
}

// NativeProfileCreate 把本机浏览器里的一个用户添加成实例。
func (a *App) NativeProfileCreate(browserID string, userDir string, allowControl bool) (*BrowserProfile, error) {
	if a == nil || a.db == nil || a.browserMgr == nil {
		return nil, fmt.Errorf("程序还没有启动完成")
	}
	if allowControl && !native.Controllable() {
		return nil, errNativeNotControllable
	}
	item, user, err := findNativeUser(browserID, userDir)
	if err != nil {
		return nil, err
	}
	existing, err := a.NativeProfiles()
	if err != nil {
		return nil, err
	}
	for _, profile := range existing {
		if profile.Browser == browserID && profile.UserDir == userDir {
			return nil, fmt.Errorf("%s 的用户“%s”已经添加过了", item.Name, user.Name)
		}
	}
	name := item.Name
	if user.Name != "" {
		name += " - " + user.Name
	}
	profile, err := a.browserMgr.Create(BrowserProfileInput{ProfileName: name})
	if err != nil {
		return nil, err
	}
	if _, err := a.db.GetConn().Exec(
		`INSERT INTO mux_native_profiles (profile_id, browser, user_dir, allow_control) VALUES (?, ?, ?, ?)`,
		profile.ProfileId, browserID, userDir, allowControl,
	); err != nil {
		_ = a.browserMgr.Delete(profile.ProfileId)
		return nil, fmt.Errorf("保存原生模式设置失败: %w", err)
	}
	return profile, nil
}

// NativeProfileSetControl 修改是否允许 agent 和脚本控制，下次打开时生效。
func (a *App) NativeProfileSetControl(profileId string, allowControl bool) error {
	if a == nil || a.db == nil {
		return fmt.Errorf("程序还没有启动完成")
	}
	if allowControl && !native.Controllable() {
		return errNativeNotControllable
	}
	result, err := a.db.GetConn().Exec(`UPDATE mux_native_profiles SET allow_control = ? WHERE profile_id = ?`, allowControl, profileId)
	if err != nil {
		return fmt.Errorf("保存原生模式设置失败: %w", err)
	}
	if count, _ := result.RowsAffected(); count == 0 {
		return fmt.Errorf("这不是原生模式的实例")
	}
	return nil
}

var errNativeNotControllable = errors.New("当前系统不支持让 agent 控制平时使用的浏览器，目前只支持 Linux")

func findNativeUser(browserID, userDir string) (native.Browser, native.User, error) {
	item, ok := native.Find(browserID)
	if !ok {
		return item, native.User{}, fmt.Errorf("没有找到 %s，可能已经卸载", native.NameOf(browserID))
	}
	user, ok := item.FindUser(userDir)
	if !ok {
		return item, user, fmt.Errorf("%s 里没有找到用户 %s，可能已经被删除", item.Name, userDir)
	}
	return item, user, nil
}

// muxCheckNativeControl 没有允许控制时，不让接口和 agent 打开或关闭用户平时使用的浏览器。
func (a *App) muxCheckNativeControl(profileID string) error {
	profile, ok, err := a.muxNativeProfile(profileID)
	if err != nil || !ok || profile.AllowControl {
		return err
	}
	return fmt.Errorf("这是用户平时使用的 %s，没有允许 agent 控制。可以在实例的配置页里打开", profile.BrowserName)
}

// ExplicitTargetOnly 实现 launchcode.ExplicitTargetPolicy。
func (a *App) ExplicitTargetOnly(profileId string) bool { return a.muxIsNative(profileId) }

// muxIsNative 判断是不是原生模式的实例。读不到设置时也返回 true，按更谨慎的方式处理。
func (a *App) muxIsNative(profileID string) bool {
	_, ok, err := a.muxNativeProfile(profileID)
	return ok || err != nil
}

// muxStartNative 打开本机浏览器，不经过普通实例的启动准备。
func (a *App) muxStartNative(input browserStartInput, profile *BrowserProfile, settings NativeProfile, lookupErr error) (*BrowserProfile, error) {
	item, err := a.muxCheckNativeStart(input, profile, settings, lookupErr)
	if err != nil {
		if !errors.Is(err, errSilentLaunchUnsupported) {
			err = fmt.Errorf("实例启动失败：%w", err)
		}
		profile.LastError = err.Error()
		return profile, err
	}
	launch := native.Launch{UserDir: settings.UserDir, URLs: input.StartURLs}
	var bridge profileProxyBridgeRef
	if input.hasTemporaryProxy() || nativeProfileUsesProxy(profile) {
		server, ref, _, err := a.resolveBrowserStartProxy(input, profile)
		if err != nil {
			return profile, err
		}
		if bridge = ref; server != "direct://" {
			launch.ProxyServer = server
		}
	}
	// 启动成功后代理归实例所有，停止时释放；没有启动成功就在这里释放。
	defer func() {
		if !profile.Running {
			a.releaseProxyBridgeRef(bridge)
		}
	}()
	if settings.AllowControl {
		return a.muxStartControlledNative(input, profile, item, launch, bridge)
	}

	path, args, env := item.Build(launch)
	cmd := exec.Command(path, args...)
	cmd.Env = env
	cmd.Dir, _ = os.UserHomeDir()
	fail := func(err error) (*BrowserProfile, error) {
		err = fmt.Errorf("实例启动失败：%w", err)
		profile.LastError = err.Error()
		logger.New("Browser").Error("打开本机浏览器失败", logger.F("profile_id", profile.ProfileId), logger.F("error", err.Error()))
		return profile, err
	}
	monitor, err := newBrowserProcessMonitor(cmd)
	if err != nil {
		return fail(err)
	}
	if err := cmd.Start(); err != nil {
		return fail(fmt.Errorf("%s", describeChromeProcessStartError(path, err)))
	}
	monitor.Start()
	select {
	case <-monitor.Done():
		return fail(fmt.Errorf("%s 打开后马上退出了，可能已经在后台运行", item.Name))
	case <-time.After(muxNativeSettle):
	}
	a.markProfileLastLaunchArgsLocked(profile, args)
	a.markProfileRunningLocked(profile.ProfileId, profile, cmd, cmd.Process.Pid, 0, false, profile.ProxyBindError)
	a.setBrowserProcessMonitorLocked(profile.ProfileId, monitor)
	a.bindProfileProxyBridge(profile.ProfileId, bridge)
	logger.New("Browser").Info("打开本机浏览器", logger.F("profile_id", profile.ProfileId), logger.F("browser", item.ID), logger.F("pid", cmd.Process.Pid), logger.F("proxy", launch.ProxyServer))
	a.emitBrowserInstanceStarted(profile, false)
	go a.waitBrowserProcess(profile.ProfileId, monitor)
	return profile, nil
}

func (a *App) muxCheckNativeStart(input browserStartInput, profile *BrowserProfile, settings NativeProfile, lookupErr error) (native.Browser, error) {
	if lookupErr != nil {
		return native.Browser{}, lookupErr
	}
	if input.Silent {
		// 静默启动只会来自脚本和接口，没有允许控制时不能回退成打开窗口。
		if err := a.muxCheckNativeControl(profile.ProfileId); err != nil {
			return native.Browser{}, err
		}
		return native.Browser{}, fmt.Errorf("%w：原生模式只能正常打开窗口", errSilentLaunchUnsupported)
	}
	if input.RejectExistingRuntime {
		return native.Browser{}, fmt.Errorf("原生模式的登录状态属于本机浏览器，不能随实例导出或导入")
	}
	item, _, err := findNativeUser(settings.Browser, settings.UserDir)
	if err != nil {
		return item, err
	}
	if nativeInUse(item, profile) {
		return item, fmt.Errorf("%s 已经开着（也可能关掉窗口后还在后台运行），请直接使用，或者先退出它再从这里打开", item.Name)
	}
	if len(input.ExtraLaunchArgs) > 0 {
		logger.New("Browser").Warn("原生模式忽略额外的启动参数", logger.F("profile_id", profile.ProfileId), logger.F("args", input.ExtraLaunchArgs))
	}
	return item, nil
}

// nativeInUse 检查浏览器是否开着。刚从这里关掉时给它一点时间退出，否则“重启”总会失败。
func nativeInUse(item native.Browser, profile *BrowserProfile) bool {
	stopped, err := time.Parse(time.RFC3339, profile.LastStopAt)
	if err == nil && time.Since(stopped) < muxNativeCloseTimeout {
		for deadline := time.Now().Add(muxNativeCloseTimeout); time.Now().Before(deadline) && item.InUse(); {
			time.Sleep(100 * time.Millisecond)
		}
	}
	return item.InUse()
}

// nativeProfileUsesProxy 表示实例绑定了代理。没有绑定时什么都不加，沿用浏览器和系统自己的网络设置。
func nativeProfileUsesProxy(profile *BrowserProfile) bool {
	isDirect := func(value, direct string) bool {
		value = strings.TrimSpace(value)
		return value == "" || strings.EqualFold(value, direct)
	}
	return !isDirect(profile.ProxyId, temporaryDirectProxyID) || !isDirect(profile.ProxyConfig, "direct://") ||
		strings.TrimSpace(profile.ProxyGroupName) != "" ||
		strings.TrimSpace(profile.ProxyBindError) != "" // 选过的代理被删除了，还没有重新选择
}

// muxStartControlledNative 打开时带上调试端口，之后的等待就绪和状态管理与普通实例相同。
func (a *App) muxStartControlledNative(input browserStartInput, profile *BrowserProfile, item native.Browser, launch native.Launch, bridge profileProxyBridgeRef) (*BrowserProfile, error) {
	port, err := nextAvailablePort()
	if err != nil {
		err = fmt.Errorf("实例启动失败：分配调试端口失败：%w", err)
		profile.LastError = err.Error()
		return profile, err
	}
	placeholder := a.browserMgr.ResolveUserDataDir(profile)
	launch.DebugPort, launch.OtherConfigDir = port, filepath.Join(placeholder, "native")
	path, args, env := item.Build(launch)
	readyTimeout, stableWindow := a.browserStartTimingSettings()
	attempts := browserStartAttemptCount()
	return a.startBrowserProfileWithPlan(input, &browserStartPlan{
		profile: profile, chromeBinaryPath: path, processEnv: env, userDataDir: placeholder, args: args,
		assignedDebugPort: port, startReadyTimeout: readyTimeout, startStableWindow: stableWindow,
		maxStartAttempts: attempts, totalReadyTimeout: time.Duration(attempts) * readyTimeout,
		effectiveProxy: launch.ProxyServer, acquiredProxyBridge: bridge,
	})
}

// muxOpenNativeWindow 在已经打开的本机浏览器里打开网址，由浏览器自己转交给现有窗口。
func (a *App) muxOpenNativeWindow(profile *browser.Profile, urls []string) (handled bool, err error) {
	settings, ok, err := a.muxNativeProfile(profile.ProfileId)
	if err != nil || !ok {
		return err != nil, err
	}
	item, _, err := findNativeUser(settings.Browser, settings.UserDir)
	if err != nil {
		return true, err
	}
	// 浏览器如果恰好已经退出，这里会重新打开它，所以要带上同样的代理，不能变成直连。
	proxyServer := ""
	for _, arg := range profile.LastLaunchArgs {
		if value, ok := strings.CutPrefix(arg, "--proxy-server="); ok {
			proxyServer = value
		}
	}
	path, args, env := item.Build(native.Launch{UserDir: settings.UserDir, URLs: urls, ProxyServer: proxyServer})
	cmd := exec.Command(path, args...)
	cmd.Env = env
	if err := cmd.Start(); err != nil {
		return true, fmt.Errorf("%s", describeChromeProcessStartError(path, err))
	}
	go func() { _ = cmd.Wait() }()
	return true, nil
}
