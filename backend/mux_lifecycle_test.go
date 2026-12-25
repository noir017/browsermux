package backend

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ant-chrome/backend/internal/browser"
	"ant-chrome/mux/kernel/kerneltest"
)

// 本文件测试实例的启动、退出和重新接管，浏览器用 kerneltest 的假内核代替。

// newLifecycleTestApp 创建一个使用假内核的 App，返回启动记录文件。
func newLifecycleTestApp(t *testing.T, extensions bool) (*App, *BrowserProfile, string) {
	t.Helper()
	coreDir := filepath.Join(t.TempDir(), "chrome", "chromium")
	logPath := kerneltest.Install(t, coreDir, "chrome", extensions)
	app, profile := newKernelTestApp(t, "chromium", coreDir)
	return app, profile, logPath
}

type startResult struct {
	profile *BrowserProfile
	err     error
}

func startAsync(app *App, profileID string) <-chan startResult {
	done := make(chan startResult, 1)
	go func() {
		profile, err := app.BrowserInstanceStart(profileID)
		done <- startResult{profile, err}
	}()
	return done
}

// 新内核会拒绝 Manifest V2 的老插件。插件没加载上只应当给出提示，不能卡住整个程序。
func TestStartSurvivesExtensionLoadFailure(t *testing.T) {
	app, profile, _ := newLifecycleTestApp(t, true)
	db, _ := newKernelTestDB(t, "app.db")
	app.browserMgr.ExtensionDAO = browser.NewSQLiteExtensionDAO(db.GetConn())
	extension := filepath.Join(t.TempDir(), "old-extension")
	if err := os.MkdirAll(extension, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(extension, "manifest.json"), []byte(`{"manifest_version":2,"name":"old","version":"1"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := app.browserMgr.ExtensionDAO.Upsert(browser.Extension{
		ExtensionID: "old", Name: "old", InstallDir: extension, Enabled: true, DefaultInstall: true,
	}); err != nil {
		t.Fatal(err)
	}

	select {
	case result := <-startAsync(app, profile.ProfileId):
		if result.err != nil {
			t.Fatal(result.err)
		}
		if !result.profile.Running || !strings.Contains(result.profile.RuntimeWarning, "插件加载失败") {
			t.Errorf("应当启动成功并提示插件没有加载: %+v", result.profile)
		}
	case <-time.After(10 * time.Second):
		// 卡死后锁不会再放开，清理时不能走正常的停止流程。
		if cmd := app.browserMgr.BrowserProcesses[profile.ProfileId]; cmd != nil {
			_ = cmd.Process.Kill()
		}
		profile.Running = false
		t.Fatal("插件加载失败后启动卡死")
	}
	if list := app.browserMgr.List(); len(list) != 1 || !list[0].Running {
		t.Errorf("实例列表: %+v", list)
	}
}

// addProfiles 再加几个和 profile 设置相同的实例，返回所有实例的 ID。
func addProfiles(app *App, profile *BrowserProfile, count int) []string {
	ids := []string{profile.ProfileId}
	for i := range count {
		extra := *profile
		extra.ProfileId = fmt.Sprintf("extra%d", i)
		extra.UserDataDir = extra.ProfileId
		app.browserMgr.Profiles[extra.ProfileId] = &extra
		ids = append(ids, extra.ProfileId)
	}
	return ids
}

func monitorOf(app *App, profileID string) *browserProcessMonitor {
	app.browserMgr.Mutex.Lock()
	defer app.browserMgr.Mutex.Unlock()
	return app.browserProcessMonitors[profileID]
}

func assertStopped(t *testing.T, app *App) {
	t.Helper()
	for _, profile := range app.browserMgr.List() {
		if profile.Running || profile.Pid != 0 || profile.DebugPort != 0 || profile.LastError != "" {
			t.Errorf("退出后的实例状态: %+v", profile)
		}
	}
}

// 强杀浏览器会丢掉刚写入的 Cookie，退出程序时要让它自己关闭，包括重新接管回来、没有进程句柄的实例。
func TestShutdownLetsBrowsersExitByThemselves(t *testing.T) {
	app, profile, _ := newLifecycleTestApp(t, false)
	monitors := map[string]*browserProcessMonitor{}
	for _, id := range addProfiles(app, profile, 2) {
		if _, err := app.BrowserInstanceStart(id); err != nil {
			t.Fatal(err)
		}
		monitors[id] = monitorOf(app, id)
	}
	app.browserMgr.Mutex.Lock()
	recovered := app.browserMgr.Profiles["extra1"]
	delete(app.browserMgr.BrowserProcesses, recovered.ProfileId)
	app.markProfileRunningLocked(recovered.ProfileId, recovered, nil, 0, recovered.DebugPort, true, "")
	app.browserMgr.Mutex.Unlock()

	app.stopTrackedBrowserProcesses()
	for id, monitor := range monitors {
		if !monitor.HasExited() {
			t.Errorf("%s：退出后浏览器还开着", id)
			_ = monitor.cmd.Process.Kill()
		} else if err := monitor.Wait(); err != nil {
			t.Errorf("%s：浏览器应当自己退出，实际 %v", id, err)
		}
	}
	assertStopped(t, app)
}

// 浏览器没有反应时才强行结束。所有实例同时处理，总时间不随实例数增加。
func TestShutdownForcesUnresponsiveBrowsers(t *testing.T) {
	app, profile, _ := newLifecycleTestApp(t, false)
	if total := muxShutdownCloseWait + muxShutdownTermWait + muxShutdownKillWait; total > 9*time.Second {
		t.Errorf("docker stop 默认只等 10 秒，这里最长要 %s", total)
	}
	closeWait, termWait := muxShutdownCloseWait, muxShutdownTermWait
	muxShutdownCloseWait, muxShutdownTermWait = 600*time.Millisecond, 300*time.Millisecond
	t.Cleanup(func() { muxShutdownCloseWait, muxShutdownTermWait = closeWait, termWait })

	// 能连上但从不应答的调试端口。
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port

	termLog := filepath.Join(t.TempDir(), "term")
	monitors := map[string]*browserProcessMonitor{}
	for i, id := range addProfiles(app, profile, 9) {
		// 一半收到 SIGTERM 后退出，另一半不理会。
		script := "trap '' TERM; echo ready >&2; while :; do sleep 0.05; done"
		if i%2 == 0 {
			script = "trap 'echo x >>" + termLog + "; exit 0' TERM; echo ready >&2; while :; do sleep 0.05; done"
		}
		cmd := exec.Command("/bin/sh", "-c", script)
		monitor, err := newBrowserProcessMonitor(cmd)
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Process.Kill() })
		monitor.Start()
		for deadline := time.Now().Add(5 * time.Second); monitor.stderrTail.String() == "" && time.Now().Before(deadline); {
			time.Sleep(10 * time.Millisecond)
		}
		app.browserMgr.Mutex.Lock()
		app.markProfileRunningLocked(id, app.browserMgr.Profiles[id], cmd, cmd.Process.Pid, port, true, "")
		app.setBrowserProcessMonitorLocked(id, monitor)
		app.browserMgr.Mutex.Unlock()
		monitors[id] = monitor
	}

	started := time.Now()
	app.stopTrackedBrowserProcesses()
	if elapsed := time.Since(started); elapsed > 3*time.Second {
		t.Errorf("10 个实例用了 %s，应当同时处理", elapsed)
	}
	for id, monitor := range monitors {
		if !monitor.HasExited() {
			t.Errorf("%s：退出后浏览器还开着", id)
		}
	}
	if data, _ := os.ReadFile(termLog); strings.Count(string(data), "x") != 5 {
		t.Errorf("强行结束前应当先发 SIGTERM，收到 %q", data)
	}
	assertStopped(t, app)
}

// restartLifecycleApp 模拟程序崩溃后重开：浏览器还开着，新的 App 什么都不知道。
func restartLifecycleApp(t *testing.T, app *App) (*App, *BrowserProfile) {
	t.Helper()
	core, _ := app.browserMgr.GetCore("k")
	next, profile := newKernelTestApp(t, "chromium", core.CorePath)
	profile.UserDataDir = app.browserMgr.Profiles[profile.ProfileId].UserDataDir
	return next, profile
}

func TestRestartTakesOverRunningBrowser(t *testing.T) {
	// macOS 的默认数据目录在 Application Support 下，路径里有空格。
	for name, userDataDir := range map[string]string{"普通目录": "p1", "目录带空格": "Application Support p1"} {
		for _, recover := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/启动时恢复=%v", name, recover), func(t *testing.T) {
				before, profile, logPath := newLifecycleTestApp(t, false)
				profile.UserDataDir = userDataDir
				if _, err := before.BrowserInstanceStart(profile.ProfileId); err != nil {
					t.Fatal(err)
				}
				started := before.browserMgr.List()[0]
				monitor := monitorOf(before, profile.ProfileId)
				t.Cleanup(func() { _ = monitor.cmd.Process.Kill() })

				after, recovered := restartLifecycleApp(t, before)
				if recover {
					after.recoverBrowserRuntimeStates()
					if !recovered.Running || recovered.Pid != started.Pid || recovered.DebugPort != started.DebugPort {
						t.Fatalf("重开后应当显示运行中: %+v", recovered)
					}
				}
				again, err := after.BrowserInstanceStart(profile.ProfileId)
				if err != nil {
					t.Fatal(err)
				}
				if !again.Running || again.DebugPort != started.DebugPort {
					t.Errorf("应当返回已经开着的实例: %+v", again)
				}
				opened := 0
				for _, args := range kerneltest.Launches(t, logPath) {
					if strings.Contains(strings.Join(args, " "), "--user-data-dir=") {
						opened++ // 其余是查询版本号
					}
				}
				if opened != 1 {
					t.Errorf("不应再开第二个浏览器，实际启动了 %d 次", opened)
				}
				if _, err := after.BrowserInstanceStop(profile.ProfileId); err != nil {
					t.Fatal(err)
				}
				select {
				case <-monitor.Done():
				case <-time.After(5 * time.Second):
					t.Error("停止后浏览器还开着")
				}
				// 等原来的 App 也发现浏览器关了，再做清理。
				for deadline := time.Now().Add(5 * time.Second); before.browserMgr.List()[0].Running && time.Now().Before(deadline); {
					time.Sleep(20 * time.Millisecond)
				}
			})
		}
	}
}

// 实例很多时，开机恢复不能每个实例查一次进程：Windows 上每次要将近一秒。
func TestRecoveryListsProcessesOnce(t *testing.T) {
	app, profile, _ := newLifecycleTestApp(t, false)
	addProfiles(app, profile, 30)
	calls := 0
	original := muxListBrowserProcesses
	muxListBrowserProcesses = func() ([]browserUserDataProcess, error) {
		calls++
		return nil, nil
	}
	t.Cleanup(func() { muxListBrowserProcesses = original })
	app.recoverBrowserRuntimeStates()
	if calls != 1 {
		t.Errorf("查询了 %d 次进程", calls)
	}
}

func TestUsesUserDataDir(t *testing.T) {
	for _, item := range []struct {
		commandLine, dir string
		want             bool
	}{
		{"chrome --user-data-dir=/data/p1 --remote-debugging-port=1", "/data/p1", true},
		{"chrome --user-data-dir=/data/p1", "/data/p1", true},
		{"chrome --user-data-dir=/data/p10 --remote-debugging-port=1", "/data/p1", false},
		{"chrome --user-data-dir=/data/p1/ --remote-debugging-port=1", "/data/p1", true},
		{"chrome --user-data-dir=/data/p1/sub --remote-debugging-port=1", "/data/p1", false},
		// ps 的输出没有引号。
		{"chrome --user-data-dir=/Application Support/p 1 --remote-debugging-port=1", "/Application Support/p 1", true},
		{"chrome --user-data-dir=/Application Support/p 1 --remote-debugging-port=1", "/Application Support/p", false},
		{"chrome --user-data-dir=/Application Support/p 1 --remote-debugging-port=1", "/Application", false},
		// Windows 会把带空格的参数整个放进引号。
		{`"chrome.exe" "--user-data-dir=/Ant Browser/p 1" --remote-debugging-port=1`, "/Ant Browser/p 1", true},
		{`"chrome.exe" --user-data-dir="/Ant Browser/p 1" --remote-debugging-port=1`, "/Ant Browser/p 1", true},
	} {
		if got := muxUsesUserDataDir(item.commandLine, item.dir); got != item.want {
			t.Errorf("%s 用的是 %s = %v", item.commandLine, item.dir, got)
		}
	}
}

// Windows 上重开程序会清掉上次留下的代理进程，接管回来的浏览器就断网了，要告诉用户。
func TestRecoveryWarnsAboutLostProxy(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	args := "chrome --user-data-dir=/data/p1 --proxy-server=socks5://" + listener.Addr().String() + " --remote-debugging-port=1"
	if warning := muxLostProxyWarning(args); warning != "" {
		t.Errorf("代理还在时不应提示: %s", warning)
	}
	_ = listener.Close()
	if muxLostProxyWarning(args) == "" {
		t.Error("本机代理已经断开，应当提示")
	}
	for _, args := range []string{"chrome --user-data-dir=/data/p1", "chrome --proxy-server=http://proxy.example.com:8080"} {
		if warning := muxLostProxyWarning(args); warning != "" {
			t.Errorf("%s：不应提示 %s", args, warning)
		}
	}
}

// newLauncherTestApp 的内核是一段启动脚本，脚本里用 $BROWSER 表示真正的（假）浏览器。
func newLauncherTestApp(t *testing.T, script string) (*App, *BrowserProfile) {
	t.Helper()
	root := t.TempDir()
	kerneltest.Install(t, filepath.Join(root, "real"), "browser", false)
	coreDir := filepath.Join(root, "chrome", "chromium")
	if err := os.MkdirAll(coreDir, 0o755); err != nil {
		t.Fatal(err)
	}
	script = "#!/bin/sh\n[ \"$1\" = --version ] && exit 0\nBROWSER='" + filepath.Join(root, "real", "browser") + "'\n" + script + "\n"
	if err := os.WriteFile(filepath.Join(coreDir, "chrome"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return newKernelTestApp(t, "chromium", coreDir)
}

// 内核缺文件或缺系统库时会马上退出，不应当再等 15 秒。
func TestStartFailsFastWhenBrowserCrashes(t *testing.T) {
	app, profile := newLauncherTestApp(t, "echo 'error while loading shared libraries: libfoo.so' >&2; exit 127")
	started := time.Now()
	_, err := app.BrowserInstanceStart(profile.ProfileId)
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Errorf("用了 %s 才报错", elapsed)
	}
	if err == nil || !strings.Contains(err.Error(), "libfoo.so") {
		t.Errorf("应当说明原因: %v", err)
	}
}

// 有些内核是启动器先退出、浏览器随后才就绪，这时仍然要等。
func TestStartWaitsForDetachedBrowser(t *testing.T) {
	for name, script := range map[string]string{
		"启动器正常退出":           `(sleep 1.5; exec "$BROWSER" "$@") >/dev/null 2>&1 & exit 0`,
		"启动器返回错误码，但浏览器已经打开": `(sleep 1.5; exec "$BROWSER" "$@") >/dev/null 2>&1 & exit 1`,
	} {
		t.Run(name, func(t *testing.T) {
			app, profile := newLauncherTestApp(t, script)
			started, err := app.BrowserInstanceStart(profile.ProfileId)
			if err != nil {
				t.Fatal(err)
			}
			if !started.Running || !started.DebugReady {
				t.Errorf("启动后的状态: %+v", started)
			}
		})
	}
}
