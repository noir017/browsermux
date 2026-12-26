package webui

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/gorilla/websocket"
)

const testPassword = "correct horse battery"

var testHash = sync.OnceValue(func() string {
	hash, err := hashPassword(testPassword, 1000) // 次数少一点，测试才跑得快
	if err != nil {
		panic(err)
	}
	return hash
})

type target struct {
	server *Server
	saved  string
	// release 让 Slow 结束，started 数它被调用了几次。
	release chan string
	started atomic.Int32
}

type point struct{ X, Y int }

func (t *target) Add(a int, p point) point         { return point{a + p.X, p.Y} }
func (t *target) Fail(text string) (string, error) { return "", errors.New(text) }
func (t *target) Nothing()                         {}
func (t *target) Panic()                           { panic("坏了") }
func (t *target) Bad() any                         { return func() {} }
func (t *target) unexported()                      {} //nolint:unused // 确认不会暴露
func (t *target) PickFile() (string, error) {
	return first(CurrentCall().OpenFiles("选文件", nil, false))
}
func (t *target) PickDir() (string, error) {
	return CurrentCall().OpenDirectory("选目录", "/x")
}
func (t *target) Ask() (string, error) {
	return CurrentCall().Message("问", "继续？", []string{"是", "否"})
}
func (t *target) OutsideCall() bool {
	done := make(chan bool)
	go func() { done <- CurrentCall() == nil }()
	return <-done
}
func (t *target) Slow() (string, error) {
	t.started.Add(1)
	name := <-t.release
	return t.Export(name)
}
func (t *target) Export(name string) (string, error) {
	path, err := CurrentCall().SaveFile(name)
	if err != nil {
		return "", err
	}
	t.saved = path
	return path, os.WriteFile(path, []byte("exported"), 0o600)
}

func first(items []string, err error) (string, error) {
	if len(items) == 0 {
		return "", err
	}
	return items[0], err
}

type client struct {
	t    *testing.T
	base string
	http *http.Client
	page string
	conn *websocket.Conn
	in   chan map[string]any
}

func newTestServer(t *testing.T) (*Server, *target, *httptest.Server) {
	t.Helper()
	dir := t.TempDir()
	goal := &target{release: make(chan string)}
	server, err := New(Options{
		Target: goal, UploadDir: filepath.Join(dir, "uploads"), ExportDir: filepath.Join(dir, "exports"),
		Environment: map[string]string{"platform": "linux"},
		Keep:        func(name string, _ []any) bool { return name == "crashed" },
		Assets: fstest.MapFS{
			"index.html":    {Data: []byte("<!doctype html><html><head><title>x</title></head></html>")},
			"assets/a-1.js": {Data: []byte("1")},
			"secret/.env":   {Data: []byte("nope")},
			"favicon.png":   {Data: []byte("png")},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	goal.server = server
	server.SetPasswordHash(testHash())
	web := httptest.NewServer(server)
	t.Cleanup(web.Close)
	return server, goal, web
}

func newClient(t *testing.T, web *httptest.Server) *client {
	jar, _ := cookiejar.New(nil)
	return &client{t: t, base: web.URL, page: RandomToken(), http: &http.Client{
		Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (c *client) do(method, path, body string, headers ...string) (int, string, http.Header) {
	c.t.Helper()
	request, err := http.NewRequest(method, c.base+path, strings.NewReader(body))
	if err != nil {
		c.t.Fatal(err)
	}
	for i := 0; i < len(headers); i += 2 {
		request.Header.Set(headers[i], headers[i+1])
	}
	response, err := c.http.Do(request)
	if err != nil {
		c.t.Fatal(err)
	}
	defer response.Body.Close()
	data, _ := io.ReadAll(response.Body)
	return response.StatusCode, string(data), response.Header
}

func (c *client) login(password string) int {
	body, _ := json.Marshal(map[string]string{"password": password})
	status, _, _ := c.do("POST", "/__mux/login", string(body), "Content-Type", "application/json")
	return status
}

func (c *client) connect(names ...string) {
	c.t.Helper()
	header := http.Header{}
	request, _ := http.NewRequest("GET", c.base, nil)
	for _, cookie := range c.http.Jar.Cookies(request.URL) {
		header.Add("Cookie", cookie.String())
	}
	conn, _, err := websocket.DefaultDialer.Dial(strings.Replace(c.base, "http", "ws", 1)+"/__mux/socket?page="+c.page, header)
	if err != nil {
		c.t.Fatal(err)
	}
	c.t.Cleanup(func() { _ = conn.Close() })
	c.conn, c.in = conn, make(chan map[string]any, 100)
	in := c.in
	go func() {
		defer close(in)
		for {
			var message map[string]any
			if conn.ReadJSON(&message) != nil {
				return
			}
			in <- message
		}
	}()
	c.subscribe(0, names...)
}

func (c *client) subscribe(after int, names ...string) {
	c.t.Helper()
	if err := c.conn.WriteJSON(map[string]any{"type": "subscribe", "names": names, "after": after}); err != nil {
		c.t.Fatal(err)
	}
}

func (c *client) next(kinds ...string) map[string]any {
	c.t.Helper()
	timeout := time.After(3 * time.Second)
	for {
		select {
		case message, open := <-c.in:
			if !open {
				c.t.Fatalf("等待 %v 时连接断开", kinds)
			}
			if kind, _ := message["type"].(string); slices.Contains(kinds, kind) {
				return message
			}
		case <-timeout:
			c.t.Fatalf("没有收到 %v", kinds)
		}
	}
}

func (c *client) rpc(method, args string) map[string]any {
	c.t.Helper()
	_, body, _ := c.do("POST", "/__mux/rpc/"+method, args, pageHeader, c.page)
	var result map[string]any
	if err := json.Unmarshal([]byte(body), &result); err != nil {
		c.t.Fatalf("%s 返回 %q", method, body)
	}
	return result
}

func (c *client) rpcAsync(method, args string) chan map[string]any {
	done := make(chan map[string]any, 1)
	go func() { done <- c.rpc(method, args) }()
	return done
}

func ready(t *testing.T) (*Server, *target, *client) {
	t.Helper()
	server, goal, web := newTestServer(t)
	c := newClient(t, web)
	if status := c.login(testPassword); status != http.StatusOK {
		t.Fatalf("登录失败: %d", status)
	}
	c.connect()
	c.next("subscribed")
	return server, goal, c
}

func TestNothingIsReachableWithoutLogin(t *testing.T) {
	_, _, web := newTestServer(t)
	c := newClient(t, web)
	for _, path := range []string{"/", "/index.html", "/assets/a-1.js", "/__mux/bridge.js", "/__mux/socket?page=0123456789abcdef", "/__mux/download/x"} {
		if status, body, _ := c.do("GET", path, ""); status != http.StatusUnauthorized || strings.Contains(body, "<title>x") {
			t.Errorf("%s 未登录时返回 %d", path, status)
		}
	}
	for _, path := range []string{"/__mux/rpc/Nothing", "/__mux/upload"} {
		if status, _, _ := c.do("POST", path, "[]", pageHeader, c.page); status != http.StatusUnauthorized {
			t.Errorf("%s 未登录时返回 %d", path, status)
		}
	}
	if status, _, header := c.do("GET", "/browser/list", "", "Accept", "text/html"); status != http.StatusSeeOther || header.Get("Location") != "/__mux/login" {
		t.Errorf("打开页面应当转到登录页: %d %s", status, header.Get("Location"))
	}
}

func TestLoginLogoutAndPasswordChange(t *testing.T) {
	server, _, web := newTestServer(t)
	c := newClient(t, web)
	if status := c.login("wrong password"); status != http.StatusUnauthorized {
		t.Fatalf("错误密码返回 %d", status)
	}
	// 跨站表单只能提交这几种内容类型，必须拒绝。
	if status, _, _ := c.do("POST", "/__mux/login", `{"password":"`+testPassword+`"}`, "Content-Type", "text/plain"); status != http.StatusUnsupportedMediaType {
		t.Errorf("非 JSON 登录返回 %d", status)
	}
	if status := c.login(testPassword); status != http.StatusOK {
		t.Fatalf("登录返回 %d", status)
	}
	status, body, header := c.do("GET", "/browser/list", "", "Accept", "text/html")
	if status != http.StatusOK || !strings.Contains(body, `<head><script src="/__mux/bridge.js"></script>`) || header.Get("X-Frame-Options") != "DENY" {
		t.Errorf("前端路由应当返回注入了脚本的首页: %d %q", status, body)
	}
	if status, _, _ := c.do("GET", "/missing.js", ""); status != http.StatusNotFound {
		t.Errorf("不存在的文件返回 %d", status)
	}
	if status, _, _ := c.do("GET", "/..%2f..%2fetc%2fpasswd", ""); status != http.StatusOK && status != http.StatusNotFound {
		t.Errorf("越界路径返回 %d", status)
	}

	// 改密码后，已经登录的页面必须退出。
	other, err := hashPassword("another password", 1000)
	if err != nil {
		t.Fatal(err)
	}
	server.SetPasswordHash(other)
	if status, _, _ := c.do("GET", "/__mux/bridge.js", ""); status != http.StatusUnauthorized {
		t.Errorf("改密码后旧会话仍然有效: %d", status)
	}
	server.SetPasswordHash("")
	if c.login("") == http.StatusOK || c.login("another password") == http.StatusOK {
		t.Error("没有设置密码时不能登录")
	}
}

// 登录失效时要说明原因，不然像是出了错。
func TestLoginSaysWhyTheSessionEnded(t *testing.T) {
	server, _, web := newTestServer(t)
	why := func(c *client) (reason, location string) {
		_, body, _ := c.do("GET", "/__mux/bridge.js", "")
		var reply map[string]string
		_ = json.Unmarshal([]byte(body), &reply)
		_, _, header := c.do("GET", "/", "", "Accept", "text/html")
		return reply["reason"], header.Get("Location")
	}
	expect := func(c *client, want string) {
		t.Helper()
		location := "/__mux/login"
		if want != "" {
			location += "?why=" + want
		}
		if reason, got := why(c); reason != want || got != location {
			t.Errorf("原因 %q，转到 %q，应为 %q", reason, got, want)
		}
	}
	c := newClient(t, web)
	expect(c, "")
	c.login(testPassword)

	server.auth.mu.Lock()
	for key := range server.auth.sessions {
		server.auth.sessions[key] = time.Now().Add(-time.Second)
	}
	server.auth.mu.Unlock()
	expect(c, "expired")
	other := newClient(t, web)
	other.login(testPassword) // 会顺便清理过期的会话
	expect(c, "expired")

	hash, err := hashPassword("another password", 1000)
	if err != nil {
		t.Fatal(err)
	}
	server.SetPasswordHash(hash)
	expect(other, "password")
	server.auth = auth{hash: hash, sessions: map[[32]byte]time.Time{}} // 会话只存在内存里，重启后都没了
	expect(other, "restarted")
}

func TestLoginIsRateLimited(t *testing.T) {
	a := &auth{hash: "pbkdf2-sha256$1$AAAA$AAAA", sessions: map[[32]byte]time.Time{}}
	for range maxFailuresPerMinute {
		if _, err := a.login("x"); err != errWrongPassword {
			t.Fatal(err)
		}
	}
	if _, err := a.login("x"); err != errTooManyTries {
		t.Fatalf("连续输错后应当暂停登录: %v", err)
	}
	for index := range a.failures {
		a.failures[index] = time.Now().Add(-2 * time.Minute)
	}
	if _, err := a.login("x"); err != errWrongPassword {
		t.Fatalf("一分钟后应当恢复: %v", err)
	}
}

func TestPasswordHash(t *testing.T) {
	if _, err := HashPassword("short"); err == nil {
		t.Error("应当拒绝过短的密码")
	}
	if hash, err := HashPassword(testPassword); err != nil || !PasswordMatches(hash, testPassword) {
		t.Errorf("生成的摘要应当能通过校验: %v", err)
	}
	if !PasswordMatches(testHash(), testPassword) || PasswordMatches(testHash(), "x") || PasswordMatches("", "") {
		t.Error("密码校验结果不对")
	}
	for _, hash := range []string{"plain", "pbkdf2-sha256$0$AAAA$AAAA", "pbkdf2-sha256$99999999999$AAAA$AAAA", "pbkdf2-sha256$1$!$AAAA", "pbkdf2-sha256$1$AAAA$"} {
		if verifyPassword(hash, "") {
			t.Errorf("损坏的摘要 %q 不能通过", hash)
		}
	}
}

func TestRPC(t *testing.T) {
	_, _, c := ready(t)
	if got := c.rpc("Add", `[1,{"X":2,"Y":3}]`)["result"].(map[string]any); got["X"] != 3.0 || got["Y"] != 3.0 {
		t.Errorf("Add = %v", got)
	}
	if got := c.rpc("Nothing", `[]`); got["error"] != nil || got["result"] != nil {
		t.Errorf("Nothing = %v", got)
	}
	for _, item := range []struct{ method, args, want string }{
		{"Fail", `["原样返回"]`, "原样返回"},
		{"Panic", `[]`, "坏了"},
		{"Bad", `[]`, "JSON"},
		{"Add", `[1]`, "需要 2 个参数"},
		{"Add", `["x",{}]`, "第 1 个参数无效"},
		{"unexported", `[]`, "没有这个功能"},
		{"Missing", `[]`, "没有这个功能"},
		{"Add", `{`, "格式错误"},
	} {
		if got, _ := c.rpc(item.method, item.args)["error"].(string); !strings.Contains(got, item.want) {
			t.Errorf("%s(%s) 的错误是 %q，应包含 %q", item.method, item.args, got, item.want)
		}
	}
	// 缺少自定义请求头说明不是从我们的页面发起的。
	if status, _, _ := c.do("POST", "/__mux/rpc/Nothing", "[]"); status != http.StatusConflict {
		t.Errorf("没有页面标识时返回 %d", status)
	}
	if got := c.rpc("OutsideCall", `[]`)["result"]; got != true {
		t.Error("其他协程不应被当成网页调用")
	}
}

// 网络断开时堆在路上的操作，恢复后才送到，不能再执行。
func TestLateCallsAreRefused(t *testing.T) {
	_, _, c := ready(t)
	call := func(expires time.Time) map[string]any {
		_, body, _ := c.do("POST", "/__mux/rpc/Add", `[1,{"X":2}]`, pageHeader, c.page, expiresHeader, strconv.FormatInt(expires.UnixMilli(), 10))
		var result map[string]any
		_ = json.Unmarshal([]byte(body), &result)
		return result
	}
	if got := call(time.Now().Add(-time.Second)); got["result"] != nil || got["expired"] != true || got["error"] == nil {
		t.Errorf("过期的调用应当拒绝: %v", got)
	}
	if got := call(time.Now().Add(3 * time.Second)); got["result"] == nil {
		t.Errorf("没有过期的调用应当执行: %v", got)
	}
	// 网页据此知道连接还通，以及服务器的时间。
	if err := c.conn.WriteJSON(map[string]any{"type": "ping"}); err != nil {
		t.Fatal(err)
	}
	if now, _ := c.next("pong")["now"].(float64); time.Since(time.UnixMilli(int64(now))).Abs() > time.Minute {
		t.Errorf("服务器时间 = %v", now)
	}
}

// begin 像网页那样带上编号调用一个函数，返回第一次回复。
func (c *client) begin(id, method string) map[string]any {
	c.t.Helper()
	_, body, _ := c.do("POST", "/__mux/rpc/"+method, "[]", pageHeader, c.page, callHeader, id)
	var reply map[string]any
	if err := json.Unmarshal([]byte(body), &reply); err != nil {
		c.t.Fatalf("%s 返回 %q", method, body)
	}
	return reply
}

func (c *client) result(id string) (int, map[string]any) {
	c.t.Helper()
	status, body, _ := c.do("GET", "/__mux/result/"+id, "", pageHeader, c.page)
	var reply map[string]any
	_ = json.Unmarshal([]byte(body), &reply)
	return status, reply
}

func (c *client) ask(ids ...string) {
	c.t.Helper()
	if err := c.conn.WriteJSON(map[string]any{"type": "calls", "ids": ids}); err != nil {
		c.t.Fatal(err)
	}
}

// 反向代理会断开太久没有响应的请求，所以执行得久的调用要先回复，结果另外取。
func TestLongCallsReplyEarly(t *testing.T) {
	_, goal, c := ready(t)
	const id = "call-0000000000000001"
	started := time.Now()
	if reply := c.begin(id, "Slow"); reply["pending"] != true || time.Since(started) > 4*time.Second {
		t.Fatalf("%s 后回复 %v", time.Since(started), reply)
	}
	if status, _ := c.result(id); status != http.StatusNotFound {
		t.Errorf("还没有执行完，取结果返回 %d", status)
	}
	goal.release <- "a.zip"
	if message := c.next("done"); message["id"] != id {
		t.Fatalf("完成后应当通知: %v", message)
	}
	status, reply := c.result(id)
	if path, _ := reply["result"].(string); status != http.StatusOK || filepath.Base(path) != "a.zip" {
		t.Errorf("取到的结果 %d %v", status, reply)
	}
	if message := c.next("download"); message["name"] != "a.zip" {
		t.Errorf("导出的文件没有下载: %v", message)
	}
	// 很快就完成的，直接带回结果。
	if reply := c.begin("call-0000000000000002", "Nothing"); reply["pending"] != nil || reply["error"] != nil {
		t.Errorf("Nothing = %v", reply)
	}
}

// 断线期间完成的，重连后要能知道，断开很久、页面已经清理也一样。
func TestCallsFinishedWhileOffline(t *testing.T) {
	server, goal, c := ready(t)
	const id = "call-0000000000000003"
	c.begin(id, "Slow")
	p := server.pages.get(c.page)
	_ = c.conn.Close()
	for deadline := time.Now().Add(3 * time.Second); server.pages.get(c.page) != nil; time.Sleep(10 * time.Millisecond) {
		server.pages.drop(p) // 相当于断开了很久
		if time.Now().After(deadline) {
			t.Fatal("页面没有清理")
		}
	}
	goal.release <- "b.zip"
	c.connect()
	c.next("subscribed")
	for {
		c.ask(id, "call-unknown-0000000")
		message := c.next("done", "running")
		if lost := c.next("lost"); lost["id"] != "call-unknown-0000000" {
			t.Fatalf("不认识的编号: %v", lost)
		}
		if message["type"] == "done" {
			break
		}
	}
	if status, reply := c.result(id); status != http.StatusOK || reply["error"] != nil {
		t.Errorf("重连后取结果: %d %v", status, reply)
	}
	if message := c.next("download"); message["name"] != "b.zip" {
		t.Errorf("重连后没有下载: %v", message)
	}
}

// 连接刚好断开时，浏览器会自己把同一个请求再发一遍。
func TestResentCallRunsOnce(t *testing.T) {
	_, goal, c := ready(t)
	const id = "call-0000000000000004"
	c.begin(id, "Slow")
	c.begin(id, "Slow")
	goal.release <- "c.zip"
	c.next("done")
	if times := goal.started.Load(); times != 1 {
		t.Errorf("执行了 %d 次", times)
	}
}

func TestEventsAndReplay(t *testing.T) {
	server, _, c := ready(t)
	c.subscribe(0, "a")
	c.next("subscribed")
	server.Publish("b", 1)
	server.Publish("a", "x", 2)
	message := c.next("event")
	if message["name"] != "a" || len(message["data"].([]any)) != 2 {
		t.Fatalf("应当只收到订阅的事件: %v", message)
	}
	seq := int(message["seq"].(float64))

	_ = c.conn.Close()
	server.Publish("a", "离线")
	c.connect()
	c.next("subscribed")
	c.subscribe(seq, "a")
	if message := c.next("event"); message["data"].([]any)[0] != "离线" {
		t.Fatalf("重连后应当补发: %v", message)
	}
	// 平时新增监听不能收到以前的事件。
	c.next("subscribed")
	c.subscribe(0, "a", "b")
	c.next("subscribed")
	server.Publish("a", "新的")
	if message := c.next("event"); message["data"].([]any)[0] != "新的" {
		t.Fatalf("不应收到旧事件: %v", message)
	}
}

func (c *client) subscribeSeen(seen int64, names ...string) {
	c.t.Helper()
	if err := c.conn.WriteJSON(map[string]any{"type": "subscribe", "names": names, "seen": seen}); err != nil {
		c.t.Fatal(err)
	}
}

// notices 收下补发的通知，直到服务器说订阅完成。
func (c *client) notices() (texts []string, last int64) {
	c.t.Helper()
	for {
		message := c.next("event", "subscribed")
		if message["type"] == "subscribed" {
			return texts, last
		}
		last = int64(message["notice"].(float64))
		texts = append(texts, message["data"].([]any)[0].(string))
	}
}

// 服务端版平时没有人开着网页，这时的崩溃、换节点通知要留着，下次打开时补上。
func TestNoticesWaitForPages(t *testing.T) {
	server, _, web := newTestServer(t)
	server.Publish("progress", "50%")
	for _, text := range []string{"甲", "乙"} {
		server.Publish("crashed", text)
	}
	c := newClient(t, web)
	c.login(testPassword)
	c.connect()
	c.next("subscribed")
	c.subscribeSeen(0, "crashed", "progress")
	texts, seen := c.notices()
	if strings.Join(texts, "") != "甲乙" {
		t.Fatalf("补发了 %v", texts)
	}
	// 看过的不再补发；连着的时候照常收到，也带上编号。
	server.Publish("crashed", "丙")
	live := c.next("event")
	if latest, _ := live["notice"].(float64); int64(latest) <= seen {
		t.Errorf("新通知的编号 %v 应当大于 %d", live["notice"], seen)
	}
	c.connect()
	c.next("subscribed")
	c.subscribeSeen(seen, "crashed")
	if texts, _ := c.notices(); strings.Join(texts, "") != "丙" {
		t.Errorf("只应补发没看过的: %v", texts)
	}
	for range keptNotices + 20 {
		server.Publish("crashed", "x")
	}
	c.connect()
	c.next("subscribed")
	c.subscribeSeen(0, "crashed")
	if texts, _ := c.notices(); len(texts) != keptNotices {
		t.Errorf("应当只留 %d 条，实际 %d", keptNotices, len(texts))
	}
}

// 重连后、重新订阅前来了新事件：先发它的话，页面会以为更早的都收到了。
func TestReconnectReplaysInOrder(t *testing.T) {
	table := pageTable{pages: map[string]*page{}}
	p, _ := table.attach("page")
	table.subscribe(p, []string{"a"}, 0, 0)
	table.publish("a", nil)
	_, out := table.attach("page")
	table.publish("a", nil)
	table.publish("a", nil)
	table.subscribe(p, []string{"a"}, 1, 0)
	for _, want := range []uint64{2, 3} {
		if message := (<-out).(map[string]any); message["seq"] != want {
			t.Fatalf("应当先收到 %d: %v", want, message)
		}
	}
}

func (c *client) dialog() map[string]any { return c.next("dialog")["dialog"].(map[string]any) }

func (c *client) reply(dialog map[string]any, ok bool, value string) {
	c.t.Helper()
	if err := c.conn.WriteJSON(map[string]any{"type": "dialog-result", "id": dialog["id"], "result": DialogResult{ok, value}}); err != nil {
		c.t.Fatal(err)
	}
}

func TestDialogs(t *testing.T) {
	server, goal, c := ready(t)

	// 上传：文件名不能逃出上传目录，返回的路径由服务器决定。
	call := c.rpcAsync("PickFile", "[]")
	dialog := c.dialog()
	id := dialog["id"].(string)
	if status, body, _ := c.do("POST", "/__mux/upload?dialog="+id+"&name=..%2F..%2Fevil.zip", "zip", pageHeader, c.page); status != http.StatusOK {
		t.Fatalf("上传返回 %d %s", status, body)
	}
	c.reply(dialog, true, "/etc/passwd")
	path, _ := (<-call)["result"].(string)
	if filepath.Dir(path) != filepath.Join(server.options.UploadDir, id) || filepath.Base(path) != ".._.._evil.zip" && !strings.HasSuffix(path, "evil.zip") {
		t.Errorf("上传后的路径 = %q", path)
	}
	if status, _, _ := c.do("POST", "/__mux/upload?dialog="+id+"&name=x", "late", pageHeader, c.page); status != http.StatusConflict {
		t.Errorf("对话框结束后还能上传: %d", status)
	}

	// 取消
	call = c.rpcAsync("PickFile", "[]")
	c.reply(c.dialog(), false, "")
	if got := <-call; got["error"] != nil || got["result"] != "" {
		t.Errorf("取消选择应返回空路径: %v", got)
	}

	// 目录必须存在
	call = c.rpcAsync("PickDir", "[]")
	if dialog = c.dialog(); dialog["default"] != "/x" {
		t.Errorf("默认目录 = %v", dialog["default"])
	}
	c.reply(dialog, true, server.options.UploadDir)
	if got := <-call; got["result"] != server.options.UploadDir {
		t.Errorf("选择目录: %v", got)
	}
	call = c.rpcAsync("PickDir", "[]")
	c.reply(c.dialog(), true, filepath.Join(server.options.UploadDir, "missing"))
	if got := <-call; got["error"] == nil {
		t.Errorf("不存在的目录应当报错: %v", got)
	}

	call = c.rpcAsync("Ask", "[]")
	c.reply(c.dialog(), true, "否")
	if got := <-call; got["result"] != "否" {
		t.Errorf("提问: %v", got)
	}

	// 导出：放进固定目录，不覆盖已有文件，并提供下载。
	for range 2 {
		c.rpc("Export", `["报告/1.zip"]`)
		message := c.next("download")
		status, body, header := c.do("GET", message["url"].(string), "")
		if status != http.StatusOK || body != "exported" || !strings.Contains(header.Get("Content-Disposition"), "attachment") {
			t.Errorf("下载返回 %d %q", status, body)
		}
	}
	if files, _ := os.ReadDir(server.options.ExportDir); len(files) != 2 || filepath.Dir(goal.saved) != server.options.ExportDir {
		t.Errorf("导出目录里应有两个文件: %v", files)
	}
	if status, _, _ := c.do("GET", "/__mux/download/unknown", ""); status != http.StatusNotFound {
		t.Errorf("未知下载返回 %d", status)
	}
}

// upload 往对话框上传，chunks 里每个元素是等多久再送下一块。返回状态码。
func (c *client) upload(id string, chunks ...time.Duration) chan int {
	reader, writer := io.Pipe()
	go func() {
		for _, wait := range chunks {
			time.Sleep(wait)
			if _, err := writer.Write([]byte("0123456789")); err != nil {
				return
			}
		}
		_ = writer.Close()
	}()
	done := make(chan int, 1)
	go func() {
		request, _ := http.NewRequest("POST", c.base+"/__mux/upload?dialog="+id+"&name=big.zip", reader)
		request.Header.Set(pageHeader, c.page)
		response, err := c.http.Do(request)
		if err != nil {
			done <- 0
			return
		}
		_ = response.Body.Close()
		done <- response.StatusCode
	}()
	return done
}

// 大文件要传很久，只要还在传就不能算超时；真的超时了，上传也要说没有成功。
func TestUploadKeepsDialogWaiting(t *testing.T) {
	timeout := dialogTimeout
	dialogTimeout = 400 * time.Millisecond
	t.Cleanup(func() { dialogTimeout = timeout })
	server, _, c := ready(t)

	call := c.rpcAsync("PickFile", "[]")
	dialog := c.dialog()
	id := dialog["id"].(string)
	step := 150 * time.Millisecond
	if status := <-c.upload(id, step, step, step, step, step, step); status != http.StatusOK {
		t.Fatalf("传得慢但一直在传，返回 %d", status)
	}
	c.reply(dialog, true, "")
	path, _ := (<-call)["result"].(string)
	if data, _ := os.ReadFile(path); len(data) != 60 {
		t.Errorf("收到 %q（%d 字节）", path, len(data))
	}

	call = c.rpcAsync("PickFile", "[]")
	id = c.dialog()["id"].(string)
	uploading := c.upload(id, 0, 1200*time.Millisecond, 0)
	if got := <-call; got["error"] == nil {
		t.Errorf("一直没有进展应当超时: %v", got)
	}
	if status := <-uploading; status == http.StatusOK {
		t.Error("已经取消的上传不能返回成功")
	}
	if _, err := os.Stat(filepath.Join(server.options.UploadDir, id)); err == nil {
		t.Error("没有人要的文件应当删掉")
	}
}

// 用户直接关掉网页时，正在等待选择的后端函数必须结束，否则它持有的锁永远不会释放。
func TestClosingPageCancelsDialog(t *testing.T) {
	server, _, c := ready(t)
	call := c.rpcAsync("PickFile", "[]")
	c.dialog()
	p := server.pages.get(c.page)

	// 短暂断线后，对话框应当重新显示。
	_ = c.conn.Close()
	c.connect()
	if dialog := c.dialog(); dialog["kind"] != "open-file" {
		t.Fatalf("重连后没有重新显示对话框: %v", dialog)
	}

	_ = c.conn.Close()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		p.mu.Lock()
		offline := p.offline != nil
		p.mu.Unlock()
		if offline {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	server.pages.drop(p) // 相当于等过了重连时限
	select {
	case got := <-call:
		if got["result"] != "" {
			t.Errorf("关闭网页应按取消处理: %v", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("关闭网页后，后端函数仍在等待")
	}
	if server.pages.get(c.page) != nil {
		t.Error("页面没有清理")
	}
}

// 页面会丢掉序号不增加的事件，所以并发发布时也必须按顺序送达。
func TestConcurrentEventsArriveInOrder(t *testing.T) {
	table := pageTable{pages: map[string]*page{}}
	p, out := table.attach("page")
	table.subscribe(p, []string{"a"}, 0, 0)
	<-out // subscribed
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 50 {
				table.publish("a", nil)
			}
		}()
	}
	wg.Wait()
	last := uint64(0)
	for range 400 {
		seq := (<-out).(map[string]any)["seq"].(uint64)
		if seq != last+1 {
			t.Fatalf("收到 %d 之后收到 %d", last, seq)
		}
		last = seq
	}
}

func TestSlowPageDoesNotBlockBackend(t *testing.T) {
	table := pageTable{pages: map[string]*page{}}
	p, out := table.attach("slow")
	table.subscribe(p, []string{"a"}, 0, 0)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range sendQueue * 2 {
			table.publish("a", nil)
		}
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("页面不接收消息时，后端被卡住了")
	}
	table.detach(p, out)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.offline == nil {
		t.Fatal("断开后应当安排清理")
	}
	p.offline.Stop()
}

func TestCleanUploadsKeepsRecentFiles(t *testing.T) {
	dir := t.TempDir()
	server := &Server{options: Options{UploadDir: dir}}
	for name, age := range map[string]time.Duration{"old": 48 * time.Hour, "new": time.Hour} {
		if err := os.Mkdir(filepath.Join(dir, name), 0o700); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(-age)
		if err := os.Chtimes(filepath.Join(dir, name), at, at); err != nil {
			t.Fatal(err)
		}
	}
	server.cleanUploads()
	if entries, _ := os.ReadDir(dir); len(entries) != 1 || entries[0].Name() != "new" {
		t.Errorf("清理后剩下 %v", entries)
	}
}

func TestSafeFilename(t *testing.T) {
	for input, want := range map[string]string{
		"a.zip": "a.zip", "../../etc/passwd": "_.._etc_passwd", "": "fallback", "...": "fallback", "a\x00b\\c:d": "a_b_c_d",
	} {
		if got := safeFilename(input, "fallback"); got != want {
			t.Errorf("safeFilename(%q) = %q，应为 %q", input, got, want)
		}
	}
	if got := safeFilename(strings.Repeat("长", 300)+".zip", "x"); len([]rune(got)) != 120 || !strings.HasSuffix(got, ".zip") {
		t.Errorf("过长的文件名: %d", len([]rune(got)))
	}
}
