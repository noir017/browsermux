package webhost

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/gorilla/websocket"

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

func TestKeepEvent(t *testing.T) {
	for _, item := range []struct {
		name string
		data any
		want bool
	}{
		{"browser:instance:crashed", map[string]any{"profileId": "p"}, true},
		{"proxy:virtual-group:failover", map[string]any{}, true},
		{"proxy:sources:refreshed", map[string]any{"profileNotices": []string{"甲从 A 换到 B"}}, true},
		// 定时刷新订阅很频繁，没有实例受影响时不算通知，否则会把别的挤掉。
		{"proxy:sources:refreshed", map[string]any{"profileNotices": []string{}}, false},
		{"proxy:speed:result", map[string]any{}, false},
		{"backup:export:progress", map[string]any{}, false},
	} {
		if got := keepEvent(item.name, []any{item.data}); got != item.want {
			t.Errorf("%s %v = %v", item.name, item.data, got)
		}
	}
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

// webPage 登录并打开一个页面，用来调用后端函数、接收服务器发来的消息。
type webPage struct {
	t        *testing.T
	url      string
	client   *http.Client
	conn     *websocket.Conn
	messages chan map[string]any
}

const testPage = "0123456789abcdef0123456789abcdef"

func openPage(t *testing.T) (*backend.App, *webPage) {
	t.Helper()
	root := t.TempDir()
	t.Setenv(EnvListen, "127.0.0.1:0")
	t.Setenv(EnvPassword, testPassword)
	app := backend.NewApp(root, "test")
	ctx, host, err := Attach(context.Background(), Options{App: app, Target: app, AppRoot: root, Assets: fstest.MapFS{}})
	if err != nil {
		t.Fatal(err)
	}
	backend.Start(app, ctx)
	t.Cleanup(func() { backend.Stop(app, ctx) })
	url, err := host.Start()
	if err != nil {
		t.Fatal(err)
	}
	jar, _ := cookiejar.New(nil)
	page := &webPage{t: t, url: url, client: &http.Client{Jar: jar, Timeout: 30 * time.Second}, messages: make(chan map[string]any, 100)}
	body, _ := json.Marshal(map[string]string{"password": testPassword})
	response, err := page.client.Post(url+"/__mux/login", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	header := http.Header{}
	for _, cookie := range jar.Cookies(response.Request.URL) {
		header.Add("Cookie", cookie.String())
	}
	conn, _, err := websocket.DefaultDialer.Dial(strings.Replace(url, "http", "ws", 1)+"/__mux/socket?page="+testPage, header)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	page.conn = conn
	go func() {
		for {
			var message map[string]any
			if conn.ReadJSON(&message) != nil {
				return
			}
			page.messages <- message
		}
	}()
	_ = conn.WriteJSON(map[string]any{"type": "subscribe"})
	page.next("subscribed")
	return app, page
}

func (p *webPage) next(kind string) map[string]any {
	p.t.Helper()
	for timeout := time.After(5 * time.Second); ; {
		select {
		case message := <-p.messages:
			if message["type"] == kind {
				return message
			}
		case <-timeout:
			p.t.Fatalf("没有收到 %s", kind)
		}
	}
}

func (p *webPage) call(method string, args ...any) any {
	p.t.Helper()
	if args == nil {
		args = []any{}
	}
	body, _ := json.Marshal(args)
	request, _ := http.NewRequest("POST", p.url+"/__mux/rpc/"+method, bytes.NewReader(body))
	request.Header.Set("X-Mux-Page", testPage)
	response, err := p.client.Do(request)
	if err != nil {
		p.t.Fatal(err)
	}
	defer response.Body.Close()
	var reply map[string]any
	if err := json.NewDecoder(response.Body).Decode(&reply); err != nil || reply["error"] != nil {
		p.t.Fatalf("%s: %v %v", method, reply["error"], err)
	}
	return reply["result"]
}

// download 收下一个下载，返回文件名和大小。
func (p *webPage) download() (string, int64) {
	p.t.Helper()
	message := p.next("download")
	response, err := p.client.Get(p.url + message["url"].(string))
	if err != nil {
		p.t.Fatal(err)
	}
	defer response.Body.Close()
	size, _ := io.Copy(io.Discard, response.Body)
	if response.StatusCode != http.StatusOK {
		p.t.Fatalf("下载返回 %d", response.StatusCode)
	}
	return message["name"].(string), size
}

// 第一次备份后程序记住了目录，以后不再弹“另存为”，这时也要下载到用户的电脑上。
func TestEveryBackupIsDownloaded(t *testing.T) {
	_, page := openPage(t)
	for range 2 {
		result := page.call("BackupExportPackage").(map[string]any)
		name, size := page.download()
		if path, _ := result["zipPath"].(string); filepath.Base(path) != name || size == 0 {
			t.Errorf("下载了 %s（%d 字节），备份是 %v", name, size, path)
		}
	}
}

// choose 回答下一个选文件的对话框，上传 content。
func (p *webPage) choose(name, content string) {
	p.t.Helper()
	id := p.next("dialog")["dialog"].(map[string]any)["id"].(string)
	request, _ := http.NewRequest("POST", p.url+"/__mux/upload?dialog="+id+"&name="+name, strings.NewReader(content))
	request.Header.Set("X-Mux-Page", testPage)
	response, err := p.client.Do(request)
	if err != nil {
		p.t.Fatal(err)
	}
	_ = response.Body.Close()
	_ = p.conn.WriteJSON(map[string]any{"type": "dialog-result", "id": id, "result": map[string]any{"ok": true}})
}

// 从网页导入的脚本，服务器上只有一份临时副本。重新导入时要让用户重新选，不能又读那份旧的。
func TestReimportingAnUploadedScriptAsksForTheFile(t *testing.T) {
	_, page := openPage(t)
	run := func(content, method string, args ...any) map[string]any {
		done := make(chan any, 1)
		go func() { done <- page.call(method, args...) }()
		page.choose("demo.js", content)
		return (<-done).(map[string]any)
	}
	imported := run("console.log('第一版')", "AutomationScriptImportLocalFile")
	again := run("console.log('第二版')", "AutomationScriptRefresh", imported["id"])
	if again["id"] != imported["id"] {
		t.Errorf("应当更新原来的脚本: %v → %v", imported["id"], again["id"])
	}
	if text, _ := json.Marshal(again); !strings.Contains(string(text), "第二版") || strings.Contains(string(text), "第一版") {
		t.Errorf("重新导入后的内容: %s", text)
	} else if old := imported["source"].(map[string]any)["uri"].(string); old == "" || strings.Contains(string(text), old) {
		t.Errorf("来源应当换成新选的文件: %s", text)
	}
}

// “打开目录”在网页上不能打开服务器的文件管理器：文件改为下载，目录显示路径。
func TestOpeningPathsFromWeb(t *testing.T) {
	app, page := openPage(t)
	backup := page.call("BackupExportPackage").(map[string]any)["zipPath"].(string)
	page.download()
	page.call("OpenBackupPath", backup)
	if name, size := page.download(); name != filepath.Base(backup) || size == 0 {
		t.Errorf("备份历史里打开位置，下载到的是 %s（%d 字节）", name, size)
	}

	page.call("BrowserExtensionOpenManualDownloadDir")
	guide, err := app.BrowserExtensionManualInstallGuide("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	if err != nil {
		t.Fatal(err)
	}
	if message := page.next("path"); message["path"] != guide.DownloadDir {
		t.Errorf("应当显示目录 %s: %v", guide.DownloadDir, message)
	}
}
