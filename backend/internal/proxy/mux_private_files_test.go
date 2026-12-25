//go:build !windows

package proxy

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"ant-chrome/backend/internal/config"
)

// 连接器的配置里有明文账号密码，只能自己读。以前写过的旧文件重新写入时也要收紧。
func TestMuxKernelConfigsArePrivate(t *testing.T) {
	root := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Browser.UserDataRoot = filepath.Join(root, "data")
	const key = "0123456789abcdef"
	writers := map[string]func() (string, error){
		"_xray": func() (string, error) {
			return (&XrayManager{Config: cfg, AppRoot: root}).buildRuntimeConfigWithRoute(key, []interface{}{map[string]interface{}{"protocol": "freedom"}}, nil, 1, "")
		},
		"_singbox": func() (string, error) {
			return (&SingBoxManager{Config: cfg, AppRoot: root}).buildConfig(key, map[string]interface{}{"type": "direct"}, 1, "")
		},
		"_mihomo": func() (string, error) {
			return (&ClashManager{Config: cfg, AppRoot: root}).buildMihomoNodeConfig(key, map[string]interface{}{"type": "direct"}, 1, 2, "")
		},
		"mieru": func() (string, error) {
			return (&MieruManager{Config: cfg, AppRoot: root}).writeClientConfig(key, map[string]interface{}{})
		},
	}
	for name, write := range writers {
		t.Run(name, func(t *testing.T) {
			path, err := write()
			if err != nil {
				t.Fatal(err)
			}
			for pass, want := range []string{"新建", "已有旧文件"} {
				assertMode(t, want, path, 0o600)
				assertMode(t, want, filepath.Dir(path), 0o700)
				if pass == 0 {
					if err := os.Chmod(path, 0o644); err != nil {
						t.Fatal(err)
					}
					if err := os.Chmod(filepath.Dir(path), 0o755); err != nil {
						t.Fatal(err)
					}
					if _, err := write(); err != nil {
						t.Fatal(err)
					}
				}
			}
		})
	}
	if info, err := os.Stat(cfg.Browser.UserDataRoot); err != nil || info.Mode().Perm()&0o055 == 0 {
		t.Errorf("实例数据的上级目录不应当跟着收紧: %v %v", info, err)
	}
}

func assertMode(t *testing.T, when, path string, want fs.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != want {
		t.Errorf("%s: %s 的权限是 %o，应当是 %o", when, filepath.Base(path), info.Mode().Perm(), want)
	}
}
