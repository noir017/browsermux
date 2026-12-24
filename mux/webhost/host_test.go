package webhost

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"ant-chrome/backend"
)

const testPassword = "a long enough password"

// 不启动桌面窗口，完整启动一次应用，再从网页修改设置。
func TestHeadlessAppServesWeb(t *testing.T) {
	root := t.TempDir()
	t.Setenv(EnvListen, "127.0.0.1:0")
	t.Setenv(EnvPassword, testPassword)
	app := backend.NewApp(root, "test")
	ctx, host, err := Attach(context.Background(), Options{
		App: app, Target: app, AppRoot: root, Assets: fstest.MapFS{"index.html": {Data: []byte("<head></head>")}},
	})
	if err != nil {
		t.Fatal(err)
	}
	backend.Start(app, ctx)
	defer backend.Stop(app, ctx)
	url, err := host.Start()
	if err != nil {
		t.Fatal(err)
	}

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 5 * time.Second}
	login := func(base, password string) int {
		body, _ := json.Marshal(map[string]string{"password": password})
		response, err := client.Post(base+"/__mux/login", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		_ = response.Body.Close()
		return response.StatusCode
	}
	if status := login(url, testPassword); status != http.StatusOK {
		t.Fatalf("登录返回 %d", status)
	}

	config, err := os.ReadFile(filepath.Join(root, "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(config), testPassword) || !strings.Contains(string(config), "pbkdf2-sha256$") {
		t.Error("配置文件里只能保存密码摘要")
	}

	// 由启动参数开启时，不能从网页上关掉，否则会把自己锁在外面。
	settings, err := app.SaveWebUISettings(false, "127.0.0.1:1", "another long password")
	if err != nil || !settings.Enabled || !settings.Locked || settings.Listen != "127.0.0.1:0" {
		t.Errorf("应当只修改密码: %+v, %v", settings, err)
	}
	if login(url, testPassword) == http.StatusOK || login(url, "another long password") != http.StatusOK {
		t.Error("修改后应当用新密码登录")
	}
}

func TestSettingsPageControlsListener(t *testing.T) {
	root := t.TempDir()
	app := backend.NewApp(root, "test")
	ctx, host, err := Attach(context.Background(), Options{App: app, Target: app, AppRoot: root, Assets: fstest.MapFS{}})
	if err != nil {
		t.Fatal(err)
	}
	backend.Start(app, ctx)
	defer backend.Stop(app, ctx)
	if url, err := host.Start(); err != nil || url != "" {
		t.Fatalf("默认应当关闭: %q, %v", url, err)
	}
	reachable := func(address string) bool {
		client := &http.Client{Timeout: time.Second}
		response, err := client.Get("http://" + address + "/__mux/login")
		if err != nil {
			return false
		}
		_ = response.Body.Close()
		return response.StatusCode == http.StatusOK
	}
	eventuallyClosed := func(address string) {
		t.Helper()
		for deadline := time.Now().Add(4 * time.Second); reachable(address); time.Sleep(100 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("%s 仍在监听", address)
			}
		}
	}
	first, second := freeAddress(t), freeAddress(t)

	if _, err := app.SaveWebUISettings(true, first, ""); err == nil || app.GetWebUISettings().Enabled {
		t.Error("没有密码时不能开启")
	}
	for _, listen := range []string{"", "19880", "127.0.0.1:0", "127.0.0.1:99999", "example.com:80"} {
		if _, err := app.SaveWebUISettings(true, listen, testPassword); err == nil {
			t.Errorf("应当拒绝监听地址 %q", listen)
		}
	}
	if _, err := app.SaveWebUISettings(true, first, "short"); err == nil {
		t.Error("应当拒绝过短的密码")
	}
	if _, err := app.SaveWebUISettings(true, first, testPassword); err != nil || !reachable(first) {
		t.Fatalf("开启后应当能访问: %v", err)
	}
	if _, err := app.SaveWebUISettings(true, second, ""); err != nil || !reachable(second) {
		t.Fatalf("改地址后应当能访问: %v", err)
	}
	eventuallyClosed(first)
	if settings, err := app.SaveWebUISettings(false, second, ""); err != nil || settings.Enabled {
		t.Fatalf("关闭: %+v, %v", settings, err)
	}
	eventuallyClosed(second)
}

func freeAddress(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().String()
}
