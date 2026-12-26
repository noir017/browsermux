//go:build linux

package native

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"ant-chrome/mux/kernel/kerneltest"

	"github.com/gorilla/websocket"
)

func TestMain(m *testing.M) {
	if kerneltest.Main() {
		return
	}
	os.Exit(m.Run())
}

func freePort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port
}

// openTestScope 打开一个浏览器：先有“Default”的窗口，再限制在“Profile 1”上，最后最近活动的是“Default”。
func openTestScope(t *testing.T) (scope *Scope, base string) {
	t.Helper()
	dir := t.TempDir()
	kerneltest.Install(t, dir, "chrome", false)
	browser := Browser{DataDir: dir, Command: []string{filepath.Join(dir, "chrome")}}
	run := func(launch Launch) *exec.Cmd {
		path, args, env := browser.Build(launch)
		cmd := exec.Command(path, args...)
		cmd.Env = env
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		return cmd
	}
	browserPort, port := freePort(t), freePort(t)
	main := run(Launch{UserDir: "Default", DebugPort: browserPort})
	t.Cleanup(func() { _, _ = main.Process.Kill(), main.Wait() })

	open := func(user, url string) error { return run(Launch{UserDir: user, URLs: []string{url}}).Wait() }
	ready := make(chan error, 1)
	scope = OpenScope(ScopeOptions{
		BrowserPort: browserPort, Port: port,
		Open:  func(url string) error { return open("Profile 1", url) },
		Ready: func(_ string, err error) { ready <- err },
	})
	t.Cleanup(scope.Close)
	select {
	case err := <-ready:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("没有准备好")
	}
	if err := open("Default", "https://personal.example"); err != nil {
		t.Fatal(err)
	}
	return scope, fmt.Sprintf("127.0.0.1:%d", port)
}

func TestScopeIdentifiesUserWhenAnotherOpenedFirst(t *testing.T) {
	scope, base := openTestScope(t)
	if scope.User() != "ctx-Profile 1" {
		t.Errorf("认成了别的用户: %q", scope.User())
	}
	response, err := http.Get("http://" + base + "/json/list")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var pages []struct{ URL string }
	if err := json.NewDecoder(response.Body).Decode(&pages); err != nil || len(pages) != 1 || pages[0].URL != "chrome://newtab/" {
		t.Errorf("只剩临时标签页时应当换成新标签页，不能关掉: %+v, %v", pages, err)
	}
}

func TestScopeHidesOtherUsers(t *testing.T) {
	scope, base := openTestScope(t)
	targets, err := scope.targets()
	if err != nil {
		t.Fatal(err)
	}
	index := slices.IndexFunc(targets, func(target cdpTarget) bool { return target.URL == "https://personal.example" })
	foreign := targets[index]
	for _, path := range []string{"/json/close/" + foreign.ID, "/json/activate/" + foreign.ID, "/json/new?about:blank"} {
		if response, err := http.Get("http://" + base + path); err != nil || response.StatusCode < 400 {
			t.Errorf("%s 应当拒绝: %v, %v", path, response, err)
		}
	}
	if page, err := dialCDP("ws://" + base + "/devtools/page/" + foreign.ID); err == nil {
		page.conn.Close()
		t.Error("不应能连接别的用户的网页")
	}

	browser, err := dialCDP("ws://" + base + "/devtools/browser")
	if err != nil {
		t.Fatal(err)
	}
	defer browser.conn.Close()
	for _, method := range []string{"Target.attachToTarget", "Target.closeTarget", "Target.activateTarget", "Target.getTargetInfo"} {
		if err := browser.call(method, map[string]string{"targetId": foreign.ID}, nil); err == nil || err.Error() != errOtherUser {
			t.Errorf("%s 不应能操作别的用户的网页: %v", method, err)
		}
	}
	for _, method := range []string{"Target.sendMessageToTarget", "Target.exposeDevToolsProtocol", "Browser.resetPermissions", "Fetch.enable", "Tracing.start"} {
		if err := browser.call(method, map[string]string{}, nil); err == nil || !strings.Contains(err.Error(), "原生模式不支持") {
			t.Errorf("%s 分不清影响哪个用户，应当拒绝: %v", method, err)
		}
	}
}

func TestScopeAttachesOnlyToChosenUser(t *testing.T) {
	_, base := openTestScope(t)
	client, err := dialCDP("ws://" + base + "/devtools/browser")
	if err != nil {
		t.Fatal(err)
	}
	defer client.conn.Close()
	// 直接读连接：cdpClient 只看回应，不看事件。
	raw, _, err := websocket.DefaultDialer.Dial("ws://"+base+"/devtools/browser", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	id := int64(1)
	if err := (&cdpConn{Conn: raw}).send(cdpMessage{ID: &id, Method: "Target.setAutoAttach", Params: json.RawMessage(`{"autoAttach":true,"flatten":true}`)}); err != nil {
		t.Fatal(err)
	}
	if err := client.call("Target.createTarget", map[string]string{"url": "https://work.example"}, nil); err != nil {
		t.Fatal(err)
	}
	attached := []string{}
	_ = raw.SetReadDeadline(time.Now().Add(time.Second))
	for {
		var message cdpMessage
		if raw.ReadJSON(&message) != nil {
			break
		}
		if message.ID != nil && *message.ID < 0 {
			t.Errorf("内部请求的回应不应转发: %+v", message)
		}
		var event struct {
			Info cdpTarget `json:"targetInfo"`
		}
		if message.Method == "Target.attachedToTarget" && json.Unmarshal(message.Params, &event) == nil {
			attached = append(attached, event.Info.User)
		}
	}
	if !slices.Equal(attached, []string{"ctx-Profile 1", "ctx-Profile 1"}) {
		t.Errorf("只应附着到选定用户的网页: %q", attached)
	}
}

func TestScopeClosesWithBrowser(t *testing.T) {
	scope, base := openTestScope(t)
	if err := scope.browser.call("Browser.close", struct{}{}, nil); err != nil {
		t.Fatal(err)
	}
	<-scope.done
	if conn, err := net.Dial("tcp", base); err == nil {
		conn.Close()
		t.Error("浏览器退出后端口应当关闭")
	}
}
