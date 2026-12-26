package backend

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ant-chrome/backend/internal/browser"
	"ant-chrome/backend/internal/config"
	"ant-chrome/backend/internal/proxy"
)

func newConnectorFilesApp(t *testing.T) *App {
	t.Helper()
	root := t.TempDir()
	app := NewApp(root)
	app.config = config.DefaultConfig()
	app.config.Browser.UserDataRoot = filepath.Join(root, "profiles")
	app.browserMgr = browser.NewManager(app.config, root)
	app.xrayMgr = proxy.NewXrayManager(app.config, root)
	app.singboxMgr = proxy.NewSingBoxManager(app.config, root)
	app.clashMgr = proxy.NewClashManager(app.config, root)
	app.mieruMgr = proxy.NewMieruManager(app.config, root)
	t.Cleanup(func() { app.xrayMgr.StopAll(); app.singboxMgr.StopAll(); app.clashMgr.StopAll(); app.mieruMgr.Stop() })
	return app
}

// connectorConfigs 给每种连接器写一份 days 天前用过的配置。
func connectorConfigs(t *testing.T, app *App, digit string, days int) []string {
	t.Helper()
	when := time.Now().AddDate(0, 0, -days)
	paths := []string{}
	for name, file := range map[string]string{"profiles/_xray": "xray-config.json", "profiles/_singbox": "singbox-config.json", "profiles/_mihomo": "mihomo-config.yaml", "data/tmp/mieru": "client.json"} {
		path := filepath.Join(app.appRoot, filepath.FromSlash(name), strings.Repeat(digit, 64), file)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("fake-secret"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, when, when); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
	}
	return paths
}

func assertFiles(t *testing.T, exist bool, paths []string) {
	t.Helper()
	for _, path := range paths {
		if _, err := os.Stat(path); os.IsNotExist(err) == exist {
			t.Errorf("%s：应当存在=%v，实际 %v", path, exist, err)
		}
	}
}

// 三个系统都要清掉过期的配置；Windows、macOS 查不到命令行，按这次启动的连接器判断。没有实机，这里只验证规则。
func TestMuxExpiredConfigsAreRemovedOnEverySystem(t *testing.T) {
	for _, goos := range []string{"windows", "darwin", "linux"} {
		t.Run(goos, func(t *testing.T) {
			app := newConnectorFilesApp(t)
			expired, recent, running := connectorConfigs(t, app, "a", 10), connectorConfigs(t, app, "b", 1), connectorConfigs(t, app, "c", 10)
			key := strings.Repeat("c", 64)
			app.xrayMgr.Bridges[key] = &proxy.XrayBridge{NodeKey: key, RefCount: 1}
			app.singboxMgr.Bridges[key] = &proxy.SingBoxBridge{NodeKey: key, RefCount: 1}
			app.clashMgr.NodeBridges[key] = &proxy.MihomoNodeBridge{NodeKey: key, RefCount: 1}
			app.mieruMgr.Bridges[key] = &proxy.MieruBridge{NodeKey: key, RefCount: 1}
			app.muxPruneConnectorFiles(connectorDirInUse(goos))
			assertFiles(t, false, expired)
			assertFiles(t, true, recent)
			assertFiles(t, true, running)
		})
	}
}

// 定时清理整个跑一遍：别人放进来的文件和名字不对的目录都要留着。
func TestMuxRuntimeCleanupKeepsForeignFiles(t *testing.T) {
	app := newConnectorFilesApp(t)
	expired := connectorConfigs(t, app, "a", 10)
	foreign, dirs := []string{}, []string{}
	for _, config := range expired {
		dir := filepath.Dir(config)
		foreign = append(foreign, filepath.Join(dir, "笔记.txt"), filepath.Join(filepath.Dir(dir), "我的目录", "xray-config.json"))
		dirs = append(dirs, dir, filepath.Join(filepath.Dir(dir), "我的目录"))
	}
	old := time.Now().AddDate(0, 0, -10)
	for _, path := range foreign {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range append(foreign, dirs...) {
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
	}
	app.runRuntimeCleanupOnce()
	for _, dir := range dirs { // 第一遍删掉文件会改目录的时间，第二遍才像六小时后那样
		_ = os.Chtimes(dir, old, old)
	}
	app.runRuntimeCleanupOnce()
	assertFiles(t, false, expired)
	assertFiles(t, true, foreign)
}

func TestMuxExpiredConfigsAreRemovedOnExit(t *testing.T) {
	app := newConnectorFilesApp(t)
	expired, recent := connectorConfigs(t, app, "a", 10), connectorConfigs(t, app, "b", 1)
	app.stopRuntimeServices()
	assertFiles(t, false, expired)
	assertFiles(t, true, recent)
}
