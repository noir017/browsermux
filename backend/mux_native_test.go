//go:build linux

package backend

import (
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"ant-chrome/backend/internal/browser"
	"ant-chrome/backend/internal/config"
	"ant-chrome/backend/internal/launchcode"
	"ant-chrome/mux/kernel/kerneltest"
)

// 模拟平时打开的浏览器：一直运行，收到关闭请求后正常退出。带网址时转交给已有窗口，自己退出。
const dailyBrowserScript = `#!/bin/sh
echo "open $*" >>"$HOME/daily.log"
case "$*" in *https://*) exit 0 ;; esac
trap 'echo closed >>"$HOME/daily.log"; exit 0' TERM
while :; do sleep 0.05; done
`

// newNativeTestApp 准备一个装了 Chrome 的用户目录，返回应用和 Chrome 的数据目录。
func newNativeTestApp(t *testing.T) (app *App, dataDir, bin string) {
	t.Helper()
	home := t.TempDir()
	bin = filepath.Join(home, "bin")
	for key, value := range map[string]string{
		"HOME": home, "PATH": bin + ":" + os.Getenv("PATH"), "CHROME_CONFIG_HOME": "", "XDG_CONFIG_HOME": "",
		"XDG_DATA_HOME": "", "XDG_DATA_DIRS": filepath.Join(home, "system"),
	} {
		t.Setenv(key, value)
	}
	dataDir = filepath.Join(home, ".config", "google-chrome")
	for path, content := range map[string]string{
		"Local State":         `{"profile":{"info_cache":{"Default":{"name":"我"},"Profile 1":{"name":"工作"}}}}`,
		"Default/Bookmarks":   `{"roots":{"bookmark_bar":{"children":[],"type":"folder"}}}`,
		"Default/Preferences": `{"intl":{"accept_languages":"zh-CN"}}`,
		"Default/Sessions/1":  "上次的标签页",
		"Profile 1/x":         "x",
	} {
		path = filepath.Join(dataDir, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	db, _ := newKernelTestDB(t, "app.db")
	app = NewApp(filepath.Join(home, "app"))
	app.db, app.config = db, config.DefaultConfig()
	app.config.Browser.StartStableWindowMs = 200
	app.browserMgr = browser.NewManager(app.config, app.appRoot)
	app.browserMgr.ProfileDAO = browser.NewSQLiteProfileDAO(db.GetConn())
	app.launchServer = launchcode.NewLaunchServer(nil, app, app.browserMgr, 0)
	return app, dataDir, bin
}

func installDailyBrowser(t *testing.T, bin string) (log func() string) {
	t.Helper()
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "google-chrome"), []byte(dailyBrowserScript), 0o755); err != nil {
		t.Fatal(err)
	}
	return func() string {
		data, _ := os.ReadFile(filepath.Join(filepath.Dir(bin), "daily.log"))
		return string(data)
	}
}

func snapshotDir(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	if err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		files[path] = string(data)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return files
}

func assertUntouched(t *testing.T, dir string, before map[string]string) {
	t.Helper()
	after := snapshotDir(t, dir)
	for path, content := range before {
		if after[path] != content {
			t.Errorf("改动了用户的文件 %s: %q", path, after[path])
		}
	}
	if len(after) != len(before) {
		t.Errorf("用户的数据目录里多了或少了文件: %d -> %d", len(before), len(after))
	}
}

func TestNativeProfileOpensDailyBrowserUntouched(t *testing.T) {
	app, dataDir, bin := newNativeTestApp(t)
	log := installDailyBrowser(t, bin)
	before := snapshotDir(t, dataDir)

	list, err := app.NativeBrowsers()
	if err != nil || len(list.Browsers) != 1 || len(list.Browsers[0].Users) != 2 || list.Browsers[0].Running {
		t.Fatalf("本机浏览器: %+v, %v", list, err)
	}
	profile, err := app.NativeProfileCreate("chrome", "Default", false)
	if err != nil {
		t.Fatal(err)
	}
	if profile.ProfileName != "Google Chrome - 我" || strings.Contains(profile.UserDataDir, "google-chrome") {
		t.Errorf("实例: %q %q", profile.ProfileName, profile.UserDataDir)
	}
	if _, err := app.NativeProfileCreate("chrome", "Default", false); err == nil {
		t.Error("同一个用户不能重复添加")
	}
	if _, err := app.NativeProfileCreate("chrome", "../x", false); err == nil {
		t.Error("不存在的用户不能添加")
	}

	// 没有允许控制时，接口和脚本都不能打开它。
	if _, err := app.StartInstance(profile.ProfileId); err == nil {
		t.Error("接口不应能打开")
	}
	if _, err := app.BrowserInstanceStartSilent(profile.ProfileId); err == nil {
		t.Error("脚本不应能打开")
	}
	if log() != "" {
		t.Fatalf("被拒绝时不应打开浏览器: %s", log())
	}

	started, err := app.BrowserInstanceStart(profile.ProfileId)
	if err != nil {
		t.Fatal(err)
	}
	if !started.Running || started.DebugPort != 0 || started.LastError != "" {
		t.Errorf("启动后的状态: %+v", started)
	}
	if got := log(); got != "open --profile-directory=Default\n" {
		t.Errorf("应当和平时打开一样，不带其他参数: %q", got)
	}
	if _, err := app.StopInstance(profile.ProfileId); err == nil || !started.Running {
		t.Error("接口不应能关掉")
	}
	if _, err := app.BrowserInstanceStop(profile.ProfileId); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(log(), "closed\n") || started.Running {
		t.Errorf("应当请求浏览器正常退出: %q", log())
	}
	assertUntouched(t, dataDir, before)

	if err := app.BrowserProfileDelete(profile.ProfileId); err != nil {
		t.Fatal(err)
	}
	if err := app.BrowserProfilePermanentlyDelete(profile.ProfileId); err != nil {
		t.Fatal(err)
	}
	assertUntouched(t, dataDir, before)
	if profiles, err := app.NativeProfiles(); err != nil || len(profiles) != 0 {
		t.Errorf("删除后不应再列出: %+v, %v", profiles, err)
	}
}

func TestNativeProfileWithControl(t *testing.T) {
	app, dataDir, bin := newNativeTestApp(t)
	logPath := kerneltest.Install(t, bin, "google-chrome", true)
	before := snapshotDir(t, dataDir)
	profile, err := app.NativeProfileCreate("chrome", "Profile 1", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.NativeProfileSetControl(profile.ProfileId, true); err != nil {
		t.Fatal(err)
	}
	if err := app.NativeProfileSetControl("别的实例", true); err == nil {
		t.Error("普通实例没有这个开关")
	}

	started, err := app.StartInstance(profile.ProfileId)
	if err != nil {
		t.Fatal(err)
	}
	if !started.Running || !started.DebugReady {
		t.Fatalf("启动后的状态: %+v", started)
	}
	args := kerneltest.Launches(t, logPath)[0]
	if !slices.Contains(args, "--user-data-dir="+dataDir) || !slices.Contains(args, "--profile-directory=Profile 1") || len(args) != 3 {
		t.Errorf("启动参数: %q", args)
	}
	app.launchServer.SetActiveProfile(started)
	if active, _, _ := app.launchServer.ActiveProfile(); active != "" {
		t.Errorf("不能成为没写明实例时的默认目标: %s", active)
	}
	// 重启时要等上一次完全退出，不能误报“已经开着”。
	if _, err := app.BrowserInstanceRestart(profile.ProfileId); err != nil {
		t.Fatal(err)
	}
	if _, err := app.StopInstance(profile.ProfileId); err != nil {
		t.Fatal(err)
	}
	assertUntouched(t, dataDir, before)
}

func TestNativeProfileRefusesUnsafeStarts(t *testing.T) {
	app, dataDir, bin := newNativeTestApp(t)
	log := installDailyBrowser(t, bin)
	profile, err := app.NativeProfileCreate("chrome", "Default", true)
	if err != nil {
		t.Fatal(err)
	}
	refuse := func(name string, start func() (*BrowserProfile, error)) {
		t.Helper()
		if _, err := start(); err == nil {
			t.Errorf("%s：应当拒绝", name)
			_, _ = app.BrowserInstanceStop(profile.ProfileId)
		}
		if log() != "" {
			t.Fatalf("%s：不应打开浏览器", name)
		}
	}
	start := func() (*BrowserProfile, error) { return app.BrowserInstanceStart(profile.ProfileId) }

	refuse("导出登录状态", func() (*BrowserProfile, error) {
		return app.browserInstanceStartFreshInternal(profile.ProfileId, nil, nil, true, false, true, "", "")
	})
	profile.ProxyId, profile.ProxyConfig = "已删除", "无法识别的代理"
	refuse("代理不能用时不能改成直连", start)
	profile.ProxyId, profile.ProxyConfig = temporaryDirectProxyID, "direct://"

	listener, err := net.Listen("unix", filepath.Join(dataDir, "SingletonSocket"))
	if err != nil {
		t.Fatal(err)
	}
	refuse("浏览器已经开着", start)
	if list, _ := app.NativeBrowsers(); len(list.Browsers) != 1 || !list.Browsers[0].Running {
		t.Error("应当显示浏览器正开着")
	}
	// 刚从这里关掉的浏览器还在退出时，等它退出再打开。
	profile.LastStopAt = time.Now().Format(time.RFC3339)
	time.AfterFunc(300*time.Millisecond, func() { _ = listener.Close() })
	if err := app.NativeProfileSetControl(profile.ProfileId, false); err != nil {
		t.Fatal(err)
	}
	if _, err := start(); err != nil {
		t.Errorf("等浏览器退出后应当能打开: %v", err)
	}
	_, _ = app.BrowserInstanceStop(profile.ProfileId)
}

func TestNativeProfileThroughProxy(t *testing.T) {
	const proxyArgs = " --proxy-server=socks5://127.0.0.1:1080 --webrtc-ip-handling-policy=disable_non_proxied_udp"
	app, dataDir, bin := newNativeTestApp(t)
	log := installDailyBrowser(t, bin)
	before := snapshotDir(t, dataDir)
	profile, err := app.NativeProfileCreate("chrome", "Default", false)
	if err != nil {
		t.Fatal(err)
	}
	profile.ProxyId, profile.ProxyConfig = "", "socks5://127.0.0.1:1080"
	if _, err := app.BrowserInstanceStart(profile.ProfileId); err != nil {
		t.Fatal(err)
	}
	if got := log(); got != "open --profile-directory=Default"+proxyArgs+"\n" {
		t.Errorf("应当让浏览器走代理，并限制 WebRTC: %q", got)
	}
	// 虚拟分组换节点时会重启实例，用户平时使用的浏览器不能自动关掉重开。
	if !app.muxIsNative(profile.ProfileId) || app.muxIsNative("普通实例") {
		t.Error("应当能认出原生模式的实例")
	}
	if ok, err := app.BrowserInstanceOpenUrl(profile.ProfileId, "https://example.com"); !ok || err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(3 * time.Second); strings.Count(log(), "open") < 2 && time.Now().Before(deadline); {
		time.Sleep(50 * time.Millisecond)
	}
	if !strings.HasSuffix(log(), "open --profile-directory=Default"+proxyArgs+" https://example.com\n") {
		t.Errorf("再打开网址时也要带上代理: %q", log())
	}
	if _, err := app.BrowserInstanceStop(profile.ProfileId); err != nil {
		t.Fatal(err)
	}
	assertUntouched(t, dataDir, before)
}

// 用户平时使用的浏览器只请求退出，做法和点“停止”一样。
func TestShutdownAsksNativeBrowserToClose(t *testing.T) {
	app, dataDir, bin := newNativeTestApp(t)
	log := installDailyBrowser(t, bin)
	before := snapshotDir(t, dataDir)
	profile, err := app.NativeProfileCreate("chrome", "Default", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.BrowserInstanceStart(profile.ProfileId); err != nil {
		t.Fatal(err)
	}
	app.stopTrackedBrowserProcesses()
	if !strings.HasSuffix(log(), "closed\n") {
		t.Errorf("应当请求浏览器正常退出: %q", log())
	}
	if profile.Running {
		t.Errorf("退出后的状态: %+v", profile)
	}
	assertUntouched(t, dataDir, before)
}
