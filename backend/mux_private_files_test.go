//go:build linux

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

func TestMuxCleanupCoversEveryConnector(t *testing.T) {
	root := t.TempDir()
	app := NewApp(root)
	app.config = config.DefaultConfig()
	app.config.Browser.UserDataRoot = filepath.Join(root, "data")
	app.config.Logging.FilePath = "data/logs/app.log"
	app.config.Database.SQLite.Path = "data/app.db"
	app.browserMgr = browser.NewManager(app.config, root)
	app.mieruMgr = proxy.NewMieruManager(app.config, root)
	t.Cleanup(app.mieruMgr.Stop)
	old := time.Now().AddDate(0, 0, -10)
	stale := func(file string, parts ...string) string {
		dir := filepath.Join(append([]string{root}, parts...)...)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, file), []byte("fake-secret"), 0o644); err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{filepath.Join(dir, file), dir} {
			if err := os.Chtimes(path, old, old); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	k1, k2 := strings.Repeat("1", 64), strings.Repeat("2", 64)
	gone := []string{stale("xray-config.json", "data", "_xray", k1), stale("singbox-config.json", "data", "_singbox", k1),
		stale("mihomo-config.yaml", "data", "_mihomo", k1), stale("client.json", "data", "tmp", "mieru", k1)}
	running := stale("client.json", "data", "tmp", "mieru", k2)
	app.mieruMgr.Bridges[k2] = &proxy.MieruBridge{NodeKey: k2, Running: true, RefCount: 1}
	instance := stale("config", "data", "实例数据")

	modes := map[string]os.FileMode{"config.yaml": 0o600, "data/app.db": 0o600, "data/logs/app.log": 0o600, "data/logs/app-2026-12-01.log": 0o600, "proxies.yaml": 0o640,
		// 升级前的备份和换下来的坏库，内容和数据库一样
		"data/db-backups/app-pre-migrate-20261226.db": 0o600, "data/app.db.broken-20261226": 0o600}
	for name := range modes {
		path := filepath.Join(root, name)
		_ = os.MkdirAll(filepath.Dir(path), 0o755)
		mode := os.FileMode(0o644)
		if name == "proxies.yaml" { // 用户自己设的权限，别人读不到，不动
			mode = 0o640
		}
		if err := os.WriteFile(path, []byte("x"), mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}

	app.runRuntimeCleanupOnce()
	for _, dir := range gone {
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Errorf("过期的配置没有清掉: %s", dir)
		}
	}
	for _, dir := range []string{running, instance} {
		if _, err := os.Stat(dir); err != nil {
			t.Errorf("不应当清掉: %v", err)
		}
	}
	for name, want := range modes {
		if info, err := os.Stat(filepath.Join(root, name)); err != nil || info.Mode().Perm() != want {
			t.Errorf("%s 的权限是 %v，应当是 %o（%v）", name, info.Mode().Perm(), want, err)
		}
	}
}
