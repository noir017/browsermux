package backend

import (
	"os"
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
