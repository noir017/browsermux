package native

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"

	"github.com/gorilla/websocket"
)

const errOtherUser = "没有这个标签页，或者它属于浏览器里的另一个用户"

// userMethods 是整个浏览器范围内、可以放行的操作：要么与用户无关，要么带着 targetId，转发前会检查。
// 不在这里的都会报错，例如授权，浏览器只会把它用在最近活动的用户上。
var userMethods = map[string]bool{
	"Browser.getVersion": true, "Browser.close": true,
	"Browser.getWindowForTarget": true, "Browser.getWindowBounds": true, "Browser.setWindowBounds": true, "Browser.setContentsSize": true,
	"SystemInfo.getInfo": true, "SystemInfo.getProcessInfo": true, "SystemInfo.getFeatureState": true,
	"Target.setDiscoverTargets": true, "Target.setAutoAttach": true, "Target.autoAttachRelated": true,
	"Target.getTargets": true, "Target.getTargetInfo": true, "Target.activateTarget": true, "Target.closeTarget": true,
	"Target.attachToTarget": true, "Target.attachToBrowserTarget": true, "Target.detachFromTarget": true,
	"Target.getBrowserContexts": true, "Target.createBrowserContext": true, "Target.disposeBrowserContext": true,
}

// cookieMethods 把 Storage 的 Cookie 操作换成网页级的：前者即使在网页上调用，也落在最近活动的用户上。
var cookieMethods = map[string]string{
	"Storage.getCookies": "Network.getAllCookies", "Storage.setCookies": "Network.setCookies", "Storage.clearCookies": "Network.clearBrowserCookies",
}

// link 是调用方的一条连接，转发时只放行选定用户的内容。
type link struct {
	scope           *Scope
	client, browser *cdpConn

	mu sync.Mutex
	// sessions 是放行的会话，true 表示它对应整个浏览器而不是某个网页。空字符串是连接本身。
	sessions map[string]bool
	// isolated 是调用方在这条连接上新建的隔离环境（无痕窗口），里面没有用户的数据。
	isolated map[string]bool
	targets  map[string]bool
	waiting  map[linkRequest]string
	lastID   int64
}

type linkRequest struct {
	session string
	id      int64
}

func (s *Scope) serveLink(w http.ResponseWriter, r *http.Request, browserLevel bool) {
	header := http.Header{"Host": {r.Host}}
	if origin := r.Header.Get("Origin"); origin != "" {
		header.Set("Origin", origin)
	}
	dialer := websocket.Dialer{HandshakeTimeout: cdpTimeout}
	browser, response, err := dialer.Dial("ws://"+s.browserAddress()+r.URL.RequestURI(), header)
	if err != nil {
		status := http.StatusBadGateway
		if response != nil && response.StatusCode >= http.StatusBadRequest {
			status = response.StatusCode
		}
		http.Error(w, "浏览器拒绝了连接: "+err.Error(), status)
		return
	}
	defer browser.Close()
	// 来源已经由浏览器检查过。
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	client, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer client.Close()
	stop := context.AfterFunc(s.ctx, func() {
		_ = client.Close()
		_ = browser.Close()
	})
	defer stop()

	l := &link{
		scope: s, client: &cdpConn{Conn: client}, browser: &cdpConn{Conn: browser},
		sessions: map[string]bool{"": browserLevel}, isolated: map[string]bool{}, targets: map[string]bool{}, waiting: map[linkRequest]string{},
	}
	go func() {
		defer browser.Close()
		pump(client, l.fromClient)
	}()
	pump(browser, l.fromBrowser)
}

func pump(conn *websocket.Conn, handle func(cdpMessage) error) {
	for {
		var message cdpMessage
		if conn.ReadJSON(&message) != nil || handle(message) != nil {
			return
		}
	}
}

func (l *link) fromClient(m cdpMessage) error {
	var params struct {
		TargetID  string `json:"targetId"`
		SessionID string `json:"sessionId"`
		Context   string `json:"browserContextId"`
		URL       string `json:"url"`
	}
	_ = json.Unmarshal(m.Params, &params)
	l.mu.Lock()
	browserLevel, attached := l.sessions[m.SessionID]
	_, childAttached := l.sessions[params.SessionID]
	isolated := l.isolated[params.Context]
	l.mu.Unlock()

	domain, _, _ := strings.Cut(m.Method, ".")
	switch replacement := cookieMethods[m.Method]; {
	case !attached || (domain == "Target" && !childAttached):
		return l.reject(m, "没有这个会话")
	case isolated:
		return l.forward(m)
	case m.Method == "Browser.setDownloadBehavior":
		// Playwright 一连上就会改下载目录，报错它就连不上；照做又会改掉用户平时的下载位置，还可能是别的用户的。
		// 所以不改，文件照常下载到用户自己的目录。
		return l.client.send(cdpMessage{ID: m.ID, SessionID: m.SessionID, Result: json.RawMessage("{}")})
	case m.Method == "Target.createTarget":
		go func() {
			id, err := l.scope.createPage(params.URL)
			l.reply(m, map[string]string{"targetId": id}, err)
		}()
		return nil
	case replacement != "" && browserLevel:
		go func() {
			result, err := l.scope.callUserPage(replacement, m.Params)
			l.reply(m, result, err)
		}()
		return nil
	case replacement != "":
		m.Method = replacement
		return l.forward(m)
	case userMethods[m.Method]:
		if params.TargetID != "" && !l.ownsTarget(params.TargetID) {
			return l.reject(m, errOtherUser)
		}
		return l.forward(m)
	case !browserLevel && domain != "Target" && domain != "Browser":
		return l.forward(m) // 网页自己的操作
	}
	return l.reject(m, "原生模式不支持 "+m.Method+"：分不清会影响浏览器里的哪个用户")
}

func (l *link) ownsTarget(id string) bool {
	l.mu.Lock()
	known := l.targets[id]
	l.mu.Unlock()
	return known || l.scope.owns(id)
}

func (l *link) forward(m cdpMessage) error {
	if m.ID != nil {
		switch m.Method {
		case "Target.getTargets", "Target.attachToTarget", "Target.attachToBrowserTarget", "Target.createBrowserContext":
			l.mu.Lock()
			l.waiting[linkRequest{m.SessionID, *m.ID}] = m.Method
			l.mu.Unlock()
		}
	}
	return l.browser.send(m)
}

func (l *link) reply(m cdpMessage, result any, err error) {
	if err != nil {
		_ = l.reject(m, err.Error())
		return
	}
	encoded, _ := json.Marshal(result)
	_ = l.client.send(cdpMessage{ID: m.ID, SessionID: m.SessionID, Result: encoded})
}

func (l *link) reject(m cdpMessage, reason string) error {
	return l.client.send(cdpMessage{ID: m.ID, SessionID: m.SessionID, Error: &cdpError{Code: -32000, Message: reason}})
}

func (l *link) fromBrowser(m cdpMessage) error {
	if m.ID != nil {
		if *m.ID < 0 {
			return nil // 是 dismiss 发出的请求
		}
		m.Result = l.inspectResult(m)
		return l.client.send(m)
	}
	var event struct {
		SessionID string    `json:"sessionId"`
		TargetID  string    `json:"targetId"`
		Info      cdpTarget `json:"targetInfo"`
	}
	if strings.HasPrefix(m.Method, "Target.") {
		_ = json.Unmarshal(m.Params, &event)
	}
	l.mu.Lock()
	browserLevel, visible := l.sessions[m.SessionID]
	owned := event.Info.User == l.scope.user || l.isolated[event.Info.User] || event.Info.Type == "browser"
	dismiss := false
	switch m.Method {
	case "Target.targetCreated", "Target.targetInfoChanged":
		visible = visible && owned
		if visible {
			l.targets[event.Info.ID] = true
		}
	case "Target.targetDestroyed", "Target.targetCrashed":
		visible = visible && l.targets[event.TargetID]
	case "Target.attachedToTarget":
		// 网页自己的框架和后台脚本与网页属于同一个用户。
		if dismiss = visible && browserLevel && !owned; dismiss {
			visible = false
		} else if visible {
			l.sessions[event.SessionID] = event.Info.Type == "browser"
			l.targets[event.Info.ID] = true
		}
	case "Target.detachedFromTarget":
		_, known := l.sessions[event.SessionID]
		visible = visible && known
		delete(l.sessions, event.SessionID)
	}
	l.mu.Unlock()
	if dismiss {
		return l.dismiss(m.SessionID, event.SessionID)
	}
	if !visible {
		return nil
	}
	return l.client.send(m)
}

// inspectResult 记下新建的会话和隔离环境，并从标签页列表里去掉别的用户的。
func (l *link) inspectResult(m cdpMessage) json.RawMessage {
	l.mu.Lock()
	defer l.mu.Unlock()
	request := linkRequest{m.SessionID, *m.ID}
	method := l.waiting[request]
	delete(l.waiting, request)
	if method == "" || m.Error != nil {
		return m.Result
	}
	var result struct {
		SessionID string            `json:"sessionId"`
		Context   string            `json:"browserContextId"`
		Targets   []json.RawMessage `json:"targetInfos"`
	}
	_ = json.Unmarshal(m.Result, &result)
	switch method {
	case "Target.attachToTarget":
		l.sessions[result.SessionID] = false
	case "Target.attachToBrowserTarget":
		l.sessions[result.SessionID] = true
	case "Target.createBrowserContext":
		l.isolated[result.Context] = true
	case "Target.getTargets":
		visible := []json.RawMessage{}
		for _, raw := range result.Targets {
			var target cdpTarget
			_ = json.Unmarshal(raw, &target)
			if target.User == l.scope.user || l.isolated[target.User] || target.Type == "browser" {
				visible = append(visible, raw)
			}
		}
		encoded, _ := json.Marshal(map[string]any{"targetInfos": visible})
		return encoded
	}
	return m.Result
}

// dismiss 断开自动附着到别的用户的网页。网页可能正停着等调试器放行，要先让它继续。
func (l *link) dismiss(parent, child string) error {
	l.mu.Lock()
	l.lastID -= 2
	resume, detach := l.lastID, l.lastID+1
	l.mu.Unlock()
	if err := l.browser.send(cdpMessage{ID: &resume, SessionID: child, Method: "Runtime.runIfWaitingForDebugger"}); err != nil {
		return err
	}
	params, _ := json.Marshal(map[string]string{"sessionId": child})
	return l.browser.send(cdpMessage{ID: &detach, SessionID: parent, Method: "Target.detachFromTarget", Params: params})
}
