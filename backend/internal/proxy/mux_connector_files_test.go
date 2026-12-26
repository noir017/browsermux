package proxy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ant-chrome/backend/internal/config"
)

// 过期的配置要删掉，里面有明文密码；刚用过的、正在用的、别人放进来的不动。各个系统规则一样。
func TestMuxExpiredConnectorFilesAreRemoved(t *testing.T) {
	root := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Browser.UserDataRoot = filepath.Join(root, "data")
	key := func(digit string) string { return strings.Repeat(digit, 64) }
	xray, singbox := &XrayManager{Config: cfg, AppRoot: root}, &SingBoxManager{Config: cfg, AppRoot: root}
	mihomo, mieru := &ClashManager{Config: cfg, AppRoot: root}, &MieruManager{Config: cfg, AppRoot: root}
	expired, now := time.Now().AddDate(0, 0, -10), time.Now()
	age := func(dir string, when time.Time) {
		t.Helper()
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			_ = os.Chtimes(filepath.Join(dir, entry.Name()), when, when)
		}
		_ = os.Chtimes(dir, expired, expired) // 覆盖已有文件时，目录的时间不会变
	}
	put := func(path string) string {
		t.Helper()
		_ = os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}

	for name, item := range map[string]struct {
		write func(key string) (string, error)
		logs  []string
		use   func(key string)
		uses  func(dir string) bool
	}{
		"_xray": {func(key string) (string, error) {
			return xray.buildRuntimeConfigWithRoute(key, []interface{}{map[string]interface{}{"protocol": "freedom"}}, nil, 1, "")
		}, []string{"xray-stderr.log", "xray-error.log"}, func(key string) { xray.Bridges = map[string]*XrayBridge{key: {}} }, xray.UsesWorkdir},
		"_singbox": {func(key string) (string, error) {
			return singbox.buildConfig(key, map[string]interface{}{"type": "direct"}, 1, "")
		}, []string{"singbox-stderr.log"}, func(key string) { singbox.Bridges = map[string]*SingBoxBridge{key: {}} }, singbox.UsesWorkdir},
		"_mihomo": {func(key string) (string, error) {
			return mihomo.buildMihomoNodeConfig(key, map[string]interface{}{"type": "direct"}, 1, 2, "")
		}, []string{"mihomo-stderr.log", "cache.db"}, func(key string) { mihomo.NodeBridges = map[string]*MihomoNodeBridge{key: {}} }, mihomo.UsesWorkdir},
		"mieru": {func(key string) (string, error) {
			return mieru.writeClientConfig(key, map[string]interface{}{})
		}, []string{"mieru-stderr.log"}, func(key string) { mieru.Bridges = map[string]*MieruBridge{key: {}} }, mieru.UsesWorkdir},
	} {
		t.Run(name, func(t *testing.T) {
			dirs := map[string]string{}
			for digit, when := range map[string]time.Time{"a": expired, "b": now, "c": expired, "d": expired} {
				path, err := item.write(key(digit))
				if err != nil {
					t.Fatal(err)
				}
				dirs[digit] = filepath.Dir(path)
				for _, log := range item.logs {
					put(filepath.Join(dirs[digit], log))
				}
				age(dirs[digit], when)
			}
			workdir := filepath.Dir(dirs["a"])
			item.use(key("c"))
			notes := put(filepath.Join(dirs["d"], "我的笔记.txt"))
			age(dirs["d"], expired)
			kept := []string{notes, put(filepath.Join(workdir, "别的目录", "xray-config.json")), put(filepath.Join(workdir, "client.json"))}
			age(filepath.Join(workdir, "别的目录"), expired)

			count, err := PruneConnectorFiles(workdir, now.AddDate(0, 0, -3), item.uses)
			if err != nil || count != 2 {
				t.Errorf("应当清理 2 个，实际 %d 个，%v", count, err)
			}
			if _, err := os.Stat(dirs["a"]); !os.IsNotExist(err) {
				entries, _ := os.ReadDir(dirs["a"])
				t.Errorf("过期的没有删干净: %v", entries)
			}
			if entries, _ := os.ReadDir(dirs["d"]); len(entries) != 1 {
				t.Errorf("应当只剩别人放进来的文件: %v", entries)
			}
			for digit, why := range map[string]string{"b": "刚用过", "c": "正在用"} {
				if entries, _ := os.ReadDir(dirs[digit]); len(entries) != len(item.logs)+1 {
					t.Errorf("%s的不应当动: %v", why, entries)
				}
			}
			for _, path := range kept {
				if _, err := os.Stat(path); err != nil {
					t.Errorf("不是本程序写的，不应当删: %v", err)
				}
			}
		})
	}
	if count, err := PruneConnectorFiles(filepath.Join(root, "没有这个目录", "_xray"), now, nil); err != nil || count != 0 {
		t.Errorf("目录不存在时应当什么也不做: %d, %v", count, err)
	}
}
