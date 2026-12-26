package native

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// 一个浏览器里可以同时开着几个用户，而它自己的调试端口不区分他们：新建标签页、读写 Cookie
// 都落在最近活动的用户上，调用方也看得到所有用户的网页。
//
// Scope 在它前面加一个只看得到选定用户的端口。主程序、脚本、MCP 和 /cdp/ 入口都只连这个端口，
// 以后新增的功能也一样。分不清会落到哪个用户的操作一律报错，不猜。

const (
	scopeConnectTimeout = 90 * time.Second
	scopeOpenTimeout    = 15 * time.Second
	scopePoll           = 100 * time.Millisecond
)

// ScopeOptions 说明要限制在哪个用户上。
type ScopeOptions struct {
	// BrowserPort 是浏览器自己的调试端口，Port 是给调用方用的端口。
	BrowserPort, Port int
	// User 是这个用户在浏览器这次运行里的编号。留空时会打开一个临时标签页来确认，确认后马上关掉。
	User string
	// Open 让浏览器在这个用户里打开网址，也就是再运行一次带 --profile-directory 的命令。
	Open func(url string) error
	// Ready 在端口可以使用时调用一次；没能准备好时带上原因，端口不会打开。
	Ready func(user string, err error)
}

// Scope 是只看得到一个用户的调试端口。
type Scope struct {
	options ScopeOptions
	ctx     context.Context
	cancel  context.CancelFunc
	done    chan struct{}
	browser *cdpClient
	user    string
	ready   chan struct{} // 关闭之后 user 不再改变
	opening sync.Mutex
}

// OpenScope 开始准备端口并立即返回，准备好之前连不上。浏览器退出后端口自动关闭。
func OpenScope(options ScopeOptions) *Scope {
	ctx, cancel := context.WithCancel(context.Background())
	scope := &Scope{options: options, ctx: ctx, cancel: cancel, done: make(chan struct{}), ready: make(chan struct{}), user: options.User}
	go scope.run()
	return scope
}

// User 返回选定用户在浏览器这次运行里的编号，还没有确认时为空。
func (s *Scope) User() string {
	select {
	case <-s.ready:
		return s.user
	default:
		return ""
	}
}

// Close 关闭端口和上面的连接，返回时已经连不上。不影响浏览器。
func (s *Scope) Close() {
	if s != nil {
		s.cancel()
		<-s.done
	}
}

func (s *Scope) run() {
	defer close(s.done)
	defer s.cancel()
	listener, err := s.prepare()
	if s.browser != nil {
		defer s.browser.conn.Close()
	}
	if s.ctx.Err() != nil {
		if listener != nil {
			_ = listener.Close()
		}
		return
	}
	close(s.ready)
	if s.options.Ready != nil {
		s.options.Ready(s.user, err)
	}
	if err != nil {
		return
	}
	server := &http.Server{Handler: s, ReadHeaderTimeout: cdpTimeout}
	go func() { _ = server.Serve(listener) }()
	select {
	case <-s.ctx.Done():
	case <-s.browser.closed:
	}
	_ = server.Close()
}

func (s *Scope) prepare() (net.Listener, error) {
	for deadline := time.Now().Add(scopeConnectTimeout); s.browser == nil; {
		browser, err := dialBrowser(s.options.BrowserPort)
		if err == nil {
			s.browser = browser
			break
		}
		if time.Now().After(deadline) || !s.sleep() {
			return nil, fmt.Errorf("连不上浏览器的调试端口: %w", err)
		}
	}
	if s.user == "" {
		user, err := s.identify()
		if err != nil {
			return nil, err
		}
		s.user = user
	}
	return net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(s.options.Port)))
}

// sleep 等一小会儿，已经关闭时返回 false。
func (s *Scope) sleep() bool {
	select {
	case <-s.ctx.Done():
		return false
	case <-time.After(scopePoll):
		return true
	}
}

// identify 确认选定的用户在这次运行里的编号。
//
// 不能取第一个标签页的：浏览器打开时可能同时恢复别的用户上次的窗口。
// 所以按用户目录打开一个带随机内容的标签页，它属于哪个编号，就是哪个编号。
func (s *Scope) identify() (string, error) {
	probe := "data:,browsermux-" + strings.ToLower(rand.Text())
	if err := s.options.Open(probe); err != nil {
		return "", err
	}
	found, all, err := s.waitForPage(func(target cdpTarget) bool { return target.URL == probe && target.User != "" })
	if err != nil {
		return "", fmt.Errorf("没有认出浏览器里选定的用户: %w", err)
	}
	if slices.ContainsFunc(all, func(target cdpTarget) bool {
		return target.Type == "page" && target.User == found.User && target.ID != found.ID
	}) {
		_ = s.browser.call("Target.closeTarget", map[string]string{"targetId": found.ID}, nil)
	} else {
		// 只有这一个标签页时，关掉它会把窗口一起关掉。
		_ = s.navigate(found.ID, "chrome://newtab/")
	}
	return found.User, nil
}

func (s *Scope) waitForPage(match func(cdpTarget) bool) (cdpTarget, []cdpTarget, error) {
	for deadline := time.Now().Add(scopeOpenTimeout); ; {
		targets, err := s.targets()
		if err != nil {
			return cdpTarget{}, nil, err
		}
		for _, target := range targets {
			if target.Type == "page" && match(target) {
				return target, targets, nil
			}
		}
		if time.Now().After(deadline) || !s.sleep() {
			return cdpTarget{}, nil, errors.New("浏览器没有打开新标签页")
		}
	}
}

// targets 返回所有用户的网页和后台脚本。
func (s *Scope) targets() ([]cdpTarget, error) {
	var result struct {
		Targets []cdpTarget `json:"targetInfos"`
	}
	// 不写条件时，浏览器不返回 tab 这类内部对象。
	err := s.browser.call("Target.getTargets", map[string]any{"filter": []any{struct{}{}}}, &result)
	return result.Targets, err
}

func (s *Scope) owns(targetID string) bool {
	targets, err := s.targets()
	return err == nil && slices.ContainsFunc(targets, func(target cdpTarget) bool {
		return target.ID == targetID && target.User == s.user
	})
}

// createPage 在选定的用户里新建标签页。
//
// 不用 Target.createTarget：它总是开在最近活动的用户里，指定用户编号时浏览器会拒绝。
func (s *Scope) createPage(address string) (targetID string, err error) {
	s.opening.Lock()
	defer s.opening.Unlock()
	existing, err := s.targets()
	if err != nil {
		return "", err
	}
	const blank = "about:blank"
	if err := s.options.Open(blank); err != nil {
		return "", err
	}
	page, _, err := s.waitForPage(func(target cdpTarget) bool {
		// 网页自己弹出的窗口带有 openerId。
		return target.User == s.user && target.URL == blank && target.Opener == "" &&
			!slices.ContainsFunc(existing, func(old cdpTarget) bool { return old.ID == target.ID })
	})
	if err != nil {
		return "", err
	}
	if address != "" && address != blank {
		err = s.navigate(page.ID, address)
	}
	return page.ID, err
}

func (s *Scope) navigate(targetID, address string) error {
	return s.callPage(targetID, "Page.navigate", map[string]string{"url": address}, nil)
}

func (s *Scope) callPage(targetID, method string, params, result any) error {
	page, err := dialCDP(fmt.Sprintf("ws://127.0.0.1:%d/devtools/page/%s", s.options.BrowserPort, targetID))
	if err != nil {
		return err
	}
	defer page.conn.Close()
	return page.call(method, params, result)
}

// callUserPage 在选定用户的任意一个网页上执行，用于 Cookie 这类属于整个用户的数据。
func (s *Scope) callUserPage(method string, params json.RawMessage) (json.RawMessage, error) {
	targets, err := s.targets()
	if err != nil {
		return nil, err
	}
	for _, target := range targets {
		if target.Type == "page" && target.User == s.user {
			var result json.RawMessage
			err := s.callPage(target.ID, method, params, &result)
			return result, err
		}
	}
	return nil, errors.New("选定的用户没有打开的网页，不能读写 Cookie")
}

// ServeHTTP 应答调试端口的请求。Host 原样转发，由浏览器自己检查来源。
func (s *Scope) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimSuffix(r.URL.Path, "/")
	parent, targetID := path[:strings.LastIndex(path, "/")+1], path[strings.LastIndex(path, "/")+1:]
	switch {
	case websocket.IsWebSocketUpgrade(r):
		browserLevel := strings.HasPrefix(path, "/devtools/browser")
		if !browserLevel && !s.owns(targetID) {
			http.Error(w, errOtherUser, http.StatusNotFound)
			return
		}
		s.serveLink(w, r, browserLevel)
	case path == "/json" || path == "/json/list":
		s.serveList(w, r)
	case path == "/json/new":
		http.Error(w, "原生模式请用 Target.createTarget 新建标签页", http.StatusMethodNotAllowed)
	case (parent == "/json/close/" || parent == "/json/activate/") && !s.owns(targetID):
		http.Error(w, errOtherUser, http.StatusNotFound)
	default:
		proxy := httputil.ReverseProxy{Rewrite: func(request *httputil.ProxyRequest) {
			request.SetURL(&url.URL{Scheme: "http", Host: s.browserAddress()})
			request.Out.Host = request.In.Host
		}}
		proxy.ServeHTTP(w, r)
	}
}

func (s *Scope) browserAddress() string {
	return net.JoinHostPort("127.0.0.1", strconv.Itoa(s.options.BrowserPort))
}

func (s *Scope) serveList(w http.ResponseWriter, r *http.Request) {
	fail := func(err error) { http.Error(w, err.Error(), http.StatusBadGateway) }
	request, err := http.NewRequestWithContext(r.Context(), http.MethodGet, "http://"+s.browserAddress()+"/json/list", nil)
	if err != nil {
		fail(err)
		return
	}
	request.Host = r.Host
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		fail(err)
		return
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		http.Error(w, "浏览器拒绝了请求", response.StatusCode)
		return
	}
	var items []json.RawMessage
	if err := json.NewDecoder(response.Body).Decode(&items); err != nil {
		fail(err)
		return
	}
	targets, err := s.targets()
	if err != nil {
		fail(err)
		return
	}
	owned := []json.RawMessage{}
	for _, item := range items {
		var entry struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(item, &entry)
		if slices.ContainsFunc(targets, func(target cdpTarget) bool { return target.ID == entry.ID && target.User == s.user }) {
			owned = append(owned, item)
		}
	}
	w.Header().Set("Content-Type", "application/json; charset=UTF-8")
	_ = json.NewEncoder(w).Encode(owned)
}
