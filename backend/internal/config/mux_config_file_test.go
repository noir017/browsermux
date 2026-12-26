package config

import (
	"os"
	"path/filepath"
	"testing"
)

func assertOnlyFiles(t *testing.T, dir string, want ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, entry := range entries {
		names[entry.Name()] = true
	}
	for _, name := range want {
		if !names[name] {
			t.Errorf("缺少 %s", name)
		}
		delete(names, name)
	}
	if len(names) > 0 {
		t.Errorf("多出文件: %v", names)
	}
}

func TestSaveKeepsUsableCopy(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	cfg := DefaultConfig()
	if err := cfg.Save(path); err != nil {
		t.Fatal(err)
	}
	// 后一次保存打开了鉴权：副本必须是最新的，用更早的版本恢复会把鉴权关掉。
	cfg.LaunchServer.Auth.Enabled = true
	if err := cfg.Save(path); err != nil {
		t.Fatal(err)
	}
	copied, err := LoadBackup(path)
	if err != nil {
		t.Fatal(err)
	}
	if !copied.LaunchServer.Auth.Enabled {
		t.Error("副本不是最后一次保存的内容")
	}
	assertOnlyFiles(t, dir, "config.yaml", "config.yaml.bak")
}

// 配置里有 API Key。用户收紧了权限，副本也要一样。
func TestSaveCopyUsesSameMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := DefaultConfig().Save(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	want, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := DefaultConfig().Save(path); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{path, path + ".bak"} {
		info, err := os.Stat(name)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode() != want.Mode() {
			t.Errorf("%s 的权限是 %v，应为 %v", filepath.Base(name), info.Mode(), want.Mode())
		}
	}
}

func TestLoadProxiesFallsBackToCopy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "proxies.yaml")
	if err := SaveProxies(path, []BrowserProxy{{ProxyId: "p1", ProxyName: "节点", ProxyConfig: "socks5://127.0.0.1:1080"}}); err != nil {
		t.Fatal(err)
	}
	full, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"空文件": {}, "只有一半": full[:len(full)/2], "断电后全是零": make([]byte, len(full))} {
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
		proxies, err := LoadProxies(path)
		if err != nil || len(proxies) != 1 || proxies[0].ProxyConfig != "socks5://127.0.0.1:1080" {
			t.Errorf("%s: 没有从副本恢复: %+v %v", name, proxies, err)
		}
	}
	// 没有副本的空文件照旧当成没有代理，不能让导入备份等流程报错。
	alone := filepath.Join(t.TempDir(), "proxies.yaml")
	if err := os.WriteFile(alone, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if proxies, err := LoadProxies(alone); err != nil || len(proxies) != 0 {
		t.Errorf("没有副本的空文件: %+v %v", proxies, err)
	}
}
