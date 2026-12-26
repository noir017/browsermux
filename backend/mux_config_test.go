package backend

import (
	"os"
	"path/filepath"
	"testing"
)

// saveMuxTestConfig 保存一份打开了鉴权、改过数据根目录的配置，返回文件内容。
func saveMuxTestConfig(t *testing.T, path string) []byte {
	t.Helper()
	cfg := DefaultConfig()
	cfg.Browser.UserDataRoot = "my-data"
	cfg.LaunchServer.Auth.Enabled = true
	cfg.LaunchServer.Auth.APIKey = "test-key"
	if err := cfg.Save(path); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func assertMuxConfigKept(t *testing.T, when string, path string) {
	t.Helper()
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Errorf("%s: %v", when, err)
		return
	}
	if cfg.Browser.UserDataRoot != "my-data" || !cfg.LaunchServer.Auth.Enabled || cfg.LaunchServer.Auth.APIKey != "test-key" {
		t.Errorf("%s: 设置变了，数据根目录 %q，鉴权 %v", when, cfg.Browser.UserDataRoot, cfg.LaunchServer.Auth.Enabled)
	}
}

// 写到一半断电，不能悄悄恢复默认设置：数据根目录会变，本地接口的鉴权会关闭。
func TestLoadConfigRecoversFromDamagedFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	full := saveMuxTestConfig(t, path)
	damaged := map[string][]byte{"空文件": {}, "只有空行": []byte("\n\n"), "全是零": make([]byte, len(full)), "内容写坏": []byte("browser: [未闭合")}
	for name, data := range damaged {
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
		assertMuxConfigKept(t, name, path)
		assertMuxConfigKept(t, name+"，再次启动", path)
	}
	if broken, _ := filepath.Glob(path + ".broken-*"); len(broken) == 0 {
		t.Error("写坏的内容没有留下")
	}

	// 从任意位置断开都要能恢复。很多位置断开后仍是合法的 YAML，只是少了后面的设置。
	dir := t.TempDir()
	path = filepath.Join(dir, "config.yaml")
	saveMuxTestConfig(t, path)
	for cut := 1; cut < len(full); cut += 7 {
		if full[cut-1] == '\n' {
			continue // 正好断在行尾时，和用户自己删掉后面几段分不开
		}
		if err := os.WriteFile(path, full[:cut], 0o644); err != nil {
			t.Fatal(err)
		}
		assertMuxConfigKept(t, "断在中间", path)
		if t.Failed() {
			t.Fatalf("断在第 %d 字节", cut)
		}
	}
}

// 用户自己删掉最后几段（比如忘了网页密码，删掉 web_ui）是正常修改，不能改回去。
func TestLoadConfigRespectsManualEdit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	full := saveMuxTestConfig(t, path)
	edited := full
	for cut := len(full) / 2; ; cut++ {
		if full[cut] == '\n' && full[cut+1] != ' ' {
			edited = full[:cut+1]
			break
		}
	}
	if err := os.WriteFile(path, edited, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfig(path); err != nil {
		t.Fatal(err)
	}
	if after, err := os.ReadFile(path); err != nil || string(after) != string(edited) {
		t.Errorf("用户的修改被改回去了: %v", err)
	}
}

// 没有读写权限时，不能用默认设置盖掉原来的文件。
func TestLoadConfigKeepsUnreadableFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 不受文件权限限制")
	}
	path := filepath.Join(t.TempDir(), "config.yaml")
	full := saveMuxTestConfig(t, path)
	for _, removeCopy := range []bool{false, true} {
		if removeCopy {
			if err := os.Remove(path + ".bak"); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Chmod(path, 0); err != nil {
			t.Fatal(err)
		}
		cfg, err := LoadConfig(path)
		if removeCopy && err == nil {
			t.Error("读不了又没有副本，应该报错")
		}
		if !removeCopy && (err != nil || !cfg.LaunchServer.Auth.Enabled) {
			t.Errorf("应该改用副本: %v", err)
		}
		if err := os.Chmod(path, 0o644); err != nil {
			t.Fatal(err)
		}
		if after, err := os.ReadFile(path); err != nil || string(after) != string(full) {
			t.Fatalf("原来的配置被盖掉了: %v", err)
		}
	}
}
