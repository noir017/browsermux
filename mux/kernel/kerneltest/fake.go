// Package kerneltest 提供测试用的假内核：一个只实现最少 CDP 的进程。
//
// 它同时说明了适配器至少要做到什么：在 --remote-debugging-port 上应答 /json/version、/json/list
// 和几个 CDP 方法，收到 Browser.close 后退出。做到这些，主程序的启动、Cookie、停止就能正常工作。
//
// 它也模拟一个浏览器里开着几个用户的情况：不带调试端口再运行一次，会把网址转交给正开着的那个，
// 开在 --profile-directory 指定的用户里。没有指明用户的操作，和真实浏览器一样落在最近活动的用户上。
package kerneltest

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/gorilla/websocket"
)

const (
	envFake       = "BROWSERMUX_FAKE_KERNEL"
	envLog        = "BROWSERMUX_FAKE_LOG"
	envExtensions = "BROWSERMUX_FAKE_EXTENSIONS"
)

// Main 供 TestMain 调用：当前进程是假内核时运行它并返回 true。
func Main() bool {
	if os.Getenv(envFake) != "1" {
		return false
	}
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	return true
}

// Install 在 dir 里放一个会启动假内核的脚本，返回启动记录文件。extensions 决定是否支持运行中加载插件。
func Install(t testing.TB, dir, name string, extensions bool) (logPath string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	logPath = filepath.Join(dir, name+".log")
	support := "0"
	if extensions {
		support = "1"
	}
	script := fmt.Sprintf("#!/bin/sh\n%s=1 %s='%s' %s=%s exec '%s' \"$@\"\n", envFake, envLog, logPath, envExtensions, support, self)
	if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return logPath
}

// Launches 返回每次启动时的命令行参数。
func Launches(t testing.TB, logPath string) [][]string {
	t.Helper()
	data, err := os.ReadFile(logPath)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var launches [][]string
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var args []string
		if err := json.Unmarshal([]byte(line), &args); err != nil {
			t.Fatal(err)
		}
		launches = append(launches, args)
	}
	return launches
}

type fake struct {
	mu      sync.Mutex
	targets []map[string]any
	created int
	// active 是最近活动的用户，cookies 按用户分开存。
	active     string
	cookies    map[string][]any
	extensions bool
	done       chan struct{}
	watchers   map[*link]bool
}

// link 是一条调试连接。sessions 是附着的标签页。
type link struct {
	conn     *websocket.Conn
	writing  sync.Mutex
	page     string
	sessions map[string]string
	attach   bool
}

func (l *link) send(message map[string]any) {
	l.writing.Lock()
	defer l.writing.Unlock()
	_ = l.conn.WriteJSON(message)
}

func userContext(dir string) string { return "ctx-" + dir }

func run(args []string) error {
	if line, err := json.Marshal(args); err == nil && os.Getenv(envLog) != "" {
		file, err := os.OpenFile(os.Getenv(envLog), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		_, _ = file.Write(append(line, '\n'))
		_ = file.Close()
	}
	port, dataDir, user, urls := "", "", "Default", []string{}
	for _, arg := range args {
		if value, ok := strings.CutPrefix(arg, "--remote-debugging-port="); ok {
			port = value
		} else if value, ok := strings.CutPrefix(arg, "--user-data-dir="); ok {
			dataDir = value
		} else if value, ok := strings.CutPrefix(arg, "--profile-directory="); ok {
			user = value
		} else if !strings.HasPrefix(arg, "-") {
			urls = append(urls, arg)
		}
	}
	running := os.Getenv(envLog) + ".running"
	if port == "" {
		addr, err := os.ReadFile(running)
		if err != nil {
			return nil
		}
		response, err := http.PostForm("http://"+string(addr)+"/open", url.Values{"user": {user}, "url": urls})
		if err != nil {
			return err
		}
		return response.Body.Close()
	}
	addr := "127.0.0.1:" + port
	f := &fake{active: user, cookies: map[string][]any{}, extensions: os.Getenv(envExtensions) == "1", done: make(chan struct{}), watchers: map[*link]bool{}}
	f.create("about:blank", user)
	if os.Getenv(envLog) != "" {
		if err := os.WriteFile(running, []byte(addr), 0o644); err != nil {
			return err
		}
		defer os.Remove(running)
	}
	if dataDir != "" {
		release, err := lock(dataDir)
		if err != nil {
			return err
		}
		defer release()
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/open", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		_ = r.ParseForm()
		f.active = r.Form.Get("user")
		if len(r.Form["url"]) == 0 {
			f.create("chrome://newtab/", f.active)
		}
		for _, address := range r.Form["url"] {
			f.create(address, f.active)
		}
	})
	mux.HandleFunc("/json/version", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"Browser": "Fake/1.2.3.4", "webSocketDebuggerUrl": "ws://" + r.Host + "/devtools/browser"})
	})
	list := func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		items := []map[string]any{}
		for _, target := range f.targets {
			items = append(items, map[string]any{
				"id": target["targetId"], "type": target["type"], "url": target["url"],
				"webSocketDebuggerUrl": fmt.Sprintf("ws://%s/devtools/page/%s", r.Host, target["targetId"]),
			})
		}
		_ = json.NewEncoder(w).Encode(items)
	}
	mux.HandleFunc("/json", list)
	mux.HandleFunc("/json/list", list)
	mux.HandleFunc("/devtools/", f.serveWS)
	failed := make(chan error, 1)
	go func() { failed <- http.ListenAndServe(addr, mux) }()
	select {
	case err := <-failed:
		return err
	case <-f.done:
		return nil
	}
}

// lock 和真实浏览器一样，在数据目录里留下进程号、这次运行的随机数和一个能连上的套接字。
// 套接字放在别处，因为路径太长时不能监听。
func lock(dataDir string) (release func(), err error) {
	dir, err := os.MkdirTemp("", "fake")
	if err != nil {
		return nil, err
	}
	socket := filepath.Join(dir, "s")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		return nil, err
	}
	links := map[string]string{
		"SingletonLock": fmt.Sprintf("my-pc-%d", os.Getpid()), "SingletonCookie": rand.Text(), "SingletonSocket": socket,
	}
	release = func() {
		for name := range links {
			_ = os.Remove(filepath.Join(dataDir, name))
		}
		_ = listener.Close()
		_ = os.RemoveAll(dir)
	}
	_ = os.MkdirAll(dataDir, 0o755)
	for name, target := range links {
		path := filepath.Join(dataDir, name)
		_ = os.Remove(path)
		if err := os.Symlink(target, path); err != nil {
			release()
			return nil, err
		}
	}
	return release, nil
}

func (f *fake) create(address, user string) string {
	f.created++
	id := fmt.Sprintf("T%d", f.created)
	target := map[string]any{"id": id, "targetId": id, "type": "page", "url": address, "browserContextId": userContext(user)}
	f.targets = append(f.targets, target)
	for watcher := range f.watchers {
		watcher.attachTo(target)
	}
	return id
}

func (l *link) attachTo(target map[string]any) {
	id := target["targetId"].(string)
	session := "S-" + id
	l.sessions[session] = id
	go l.send(map[string]any{"method": "Target.attachedToTarget", "params": map[string]any{
		"sessionId": session, "targetInfo": maps.Clone(target), "waitingForDebugger": false,
	}})
}

func (f *fake) find(id string) map[string]any {
	for _, target := range f.targets {
		if target["targetId"] == id {
			return target
		}
	}
	return nil
}

func (f *fake) serveWS(w http.ResponseWriter, r *http.Request) {
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	page, _ := strings.CutPrefix(r.URL.Path, "/devtools/page/")
	l := &link{conn: conn, page: page, sessions: map[string]string{}}
	defer func() {
		f.mu.Lock()
		delete(f.watchers, l)
		f.mu.Unlock()
	}()
	for {
		var request struct {
			ID      int            `json:"id"`
			Session string         `json:"sessionId"`
			Method  string         `json:"method"`
			Params  map[string]any `json:"params"`
		}
		if conn.ReadJSON(&request) != nil {
			return
		}
		response := map[string]any{"id": request.ID}
		if request.Session != "" {
			response["sessionId"] = request.Session
		}
		if result, ok := f.handle(l, request.Session, request.Method, request.Params); ok {
			response["result"] = result
		} else {
			response["error"] = map[string]any{"code": -32601, "message": fmt.Sprintf("'%s' wasn't found", request.Method)}
		}
		l.send(response)
		if request.Method == "Browser.close" {
			close(f.done)
			return
		}
	}
}

func (f *fake) handle(l *link, session, method string, params map[string]any) (map[string]any, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	page := f.find(l.page)
	if session != "" {
		page = f.find(l.sessions[session])
	}
	// Network 属于所在的网页，Storage 和没有指明用户的操作属于最近活动的用户。
	user := userContext(f.active)
	if page != nil && strings.HasPrefix(method, "Network.") {
		user = page["browserContextId"].(string)
	}
	switch method {
	case "Browser.close", "Runtime.runIfWaitingForDebugger", "Browser.grantPermissions":
	case "Page.navigate":
		if page != nil {
			page["url"] = params["url"]
		}
	case "Target.closeTarget":
		f.targets = slices.DeleteFunc(f.targets, func(target map[string]any) bool { return target["targetId"] == params["targetId"] })
	case "Target.createTarget":
		address, _ := params["url"].(string)
		return map[string]any{"targetId": f.create(address, f.active)}, true
	case "Target.getTargets":
		infos := []map[string]any{}
		for _, target := range f.targets {
			infos = append(infos, maps.Clone(target))
		}
		return map[string]any{"targetInfos": infos}, true
	case "Target.getTargetInfo":
		return map[string]any{"targetInfo": map[string]any{}}, true
	case "Target.setAutoAttach":
		if attach, _ := params["autoAttach"].(bool); attach && page == nil {
			f.watchers[l] = true
			for _, target := range f.targets {
				l.attachTo(target)
			}
		}
	case "Target.detachFromTarget":
		child, _ := params["sessionId"].(string)
		delete(l.sessions, child)
	case "Network.setCookies", "Storage.setCookies":
		f.cookies[user], _ = params["cookies"].([]any)
	case "Network.getAllCookies", "Storage.getCookies":
		return map[string]any{"cookies": f.cookies[user]}, true
	case "Network.clearBrowserCookies", "Storage.clearCookies":
		delete(f.cookies, user)
	case "Extensions.getExtensions":
		return map[string]any{"extensions": []any{}}, f.extensions
	default:
		return nil, false
	}
	return map[string]any{}, true
}
