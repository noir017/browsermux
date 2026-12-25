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
