package webui

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const (
	pageHeader     = "X-Mux-Page"
	eventBacklog   = 256
	keptNotices    = 100
	sendQueue      = 512
	pingInterval   = 25 * time.Second
	readTimeout    = 70 * time.Second
	reconnectGrace = 20 * time.Second
)

// dialogTimeout 是对话框多久没有动静就取消。正在上传时一直重新计时。
var dialogTimeout = 15 * time.Minute

type event struct {
	Seq  uint64 `json:"seq"`
	Name string `json:"name"`
	Data []any  `json:"data"`
	// notice 不为 0 表示这是要留给以后打开的网页的通知。它是发生的时间（毫秒），不重复，重启后也不会变小。
	notice int64
}

// page 是浏览器里打开的一个页面。短暂断线时保留它，重连后继续使用。
type page struct {
	id string

	mu       sync.Mutex
	out      chan any
	names    map[string]bool
	dialogs  map[string]pendingDialog
	offline  *time.Timer
	released bool
}

type pendingDialog struct {
	dialog Dialog
	reply  chan DialogResult
	// active 收到一次，就重新开始计时。
	active chan struct{}
}

type pageTable struct {
	mu     sync.Mutex
	pages  map[string]*page
	seq    uint64
	recent []event

	keep    func(name string, data []any) bool
	notices []event
}

func (t *pageTable) get(id string) *page {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.pages[id]
}

// publish 把后端事件发给订阅了它的页面，并保留最近一段，供断线重连后补发。
func (t *pageTable) publish(name string, data []any) {
	if data == nil {
		data = []any{}
	}
	// 全程持锁，保证页面按序号收到事件；发送不会阻塞，所以不会拖住后端。
	t.mu.Lock()
	defer t.mu.Unlock()
	t.seq++
	item := event{Seq: t.seq, Name: name, Data: data}
	if t.keep != nil && t.keep(name, data) {
		item.notice = time.Now().UnixMilli()
		if count := len(t.notices); count > 0 {
			item.notice = max(item.notice, t.notices[count-1].notice+1)
		}
		t.notices = append(t.notices, item)
		if len(t.notices) > keptNotices {
			t.notices = slices.Clone(t.notices[len(t.notices)-keptNotices:])
		}
	}
	t.recent = append(t.recent, item)
	if len(t.recent) > eventBacklog {
		t.recent = slices.Clone(t.recent[len(t.recent)-eventBacklog:])
	}
	for _, p := range t.pages {
		p.sendEvent(item)
	}
}

// attach 登记一个新连接。同一页面重连时替换旧连接。
func (t *pageTable) attach(id string) (*page, chan any) {
	t.mu.Lock()
	defer t.mu.Unlock()
	p := t.pages[id]
	if p == nil {
		p = &page{id: id, names: map[string]bool{}, dialogs: map[string]pendingDialog{}}
		t.pages[id] = p
	}
	out := make(chan any, sendQueue)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.offline != nil {
		p.offline.Stop()
		p.offline = nil
	}
	if p.out != nil {
		close(p.out)
	}
	p.out = out
	// 重新订阅、补发完错过的事件之前，先不发新事件。否则页面先看到新的，会以为更早的都收到了。
	p.names = map[string]bool{}
	return p, out
}

// detach 在连接断开后等一小段时间再丢弃页面。丢弃时取消它没处理完的对话框，否则后端会一直等着。
func (t *pageTable) detach(p *page, out chan any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.out != nil && p.out != out {
		return // 已经被新连接替换
	}
	if p.out != nil {
		close(p.out)
		p.out = nil
	}
	p.offline = time.AfterFunc(reconnectGrace, func() { t.drop(p) })
}

func (t *pageTable) drop(p *page) {
	t.mu.Lock()
	p.mu.Lock()
	if p.out != nil {
		p.mu.Unlock()
		t.mu.Unlock()
		return
	}
	p.released = true
	delete(t.pages, p.id)
	dialogs := p.dialogs
	p.dialogs = map[string]pendingDialog{}
	p.mu.Unlock()
	t.mu.Unlock()
	for _, pending := range dialogs {
		pending.reply <- DialogResult{}
	}
}

// subscribe 更新页面关心的事件。after 大于 0 表示断线重连，补发这之后错过的事件。
// 刚开始关心的通知，把编号大于 seen 的也补上：发生时可能没有网页开着。页面会按编号去重。
func (t *pageTable) subscribe(p *page, names []string, after uint64, seen int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	p.mu.Lock()
	defer p.mu.Unlock()
	known := p.names
	p.names = map[string]bool{}
	for _, name := range names {
		p.names[name] = true
	}
	for _, item := range t.notices {
		if item.notice > seen && p.names[item.Name] && !known[item.Name] {
			p.sendLocked(eventMessage(item))
		}
	}
	for _, item := range t.recent {
		if after > 0 && item.Seq > after && p.names[item.Name] {
			p.sendLocked(eventMessage(item))
		}
	}
	p.sendLocked(map[string]any{"type": "subscribed", "seq": t.seq, "now": time.Now().UnixMilli()})
	// 断线期间弹出的、还没处理完的对话框重新显示一次，页面会按 id 去重。
	for _, pending := range p.dialogs {
		p.sendLocked(map[string]any{"type": "dialog", "dialog": pending.dialog})
	}
}

func eventMessage(item event) map[string]any {
	message := map[string]any{"type": "event", "seq": item.Seq, "name": item.Name, "data": item.Data}
	if item.notice > 0 {
		message["notice"], message["ago"] = item.notice, max(0, time.Now().UnixMilli()-item.notice)
	}
	return message
}

func (p *page) sendEvent(item event) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.names[item.Name] {
		p.sendLocked(eventMessage(item))
	}
}

func (p *page) send(message any) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.sendLocked(message)
}

// sendLocked 不会阻塞：页面收得太慢时断开它，重连后会补发事件，不能拖住后端。
func (p *page) sendLocked(message any) bool {
	if p.out == nil {
		return false
	}
	select {
	case p.out <- message:
		return true
	default:
		close(p.out)
		p.out = nil
		return false
	}
}

// Dialog 是要在网页上显示的对话框。
type Dialog struct {
	ID       string         `json:"id"`
	Kind     string         `json:"kind"` // open-file、open-dir、message
	Title    string         `json:"title"`
	Message  string         `json:"message,omitempty"`
	Default  string         `json:"default,omitempty"`
	Filters  []DialogFilter `json:"filters,omitempty"`
	Multiple bool           `json:"multiple,omitempty"`
	Buttons  []string       `json:"buttons,omitempty"`
}

type DialogFilter struct {
	Name    string `json:"name"`
	Pattern string `json:"pattern"`
}

// DialogResult 是用户的选择，OK 为 false 表示取消。
type DialogResult struct {
	OK    bool   `json:"ok"`
	Value string `json:"value"`
}

var errPageGone = errors.New("网页已经关闭")

func (p *page) ask(dialog Dialog) (DialogResult, error) {
	pending := pendingDialog{dialog, make(chan DialogResult, 1), make(chan struct{}, 1)}
	p.mu.Lock()
	if p.released {
		p.mu.Unlock()
		return DialogResult{}, errPageGone
	}
	p.dialogs[dialog.ID] = pending
	// 发送失败说明正在重连，重连后会重新显示没处理完的对话框。
	p.sendLocked(map[string]any{"type": "dialog", "dialog": dialog})
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		delete(p.dialogs, dialog.ID)
		p.mu.Unlock()
	}()
	timer := time.NewTimer(dialogTimeout)
	defer timer.Stop()
	for {
		select {
		case result := <-pending.reply:
			return result, nil
		case <-pending.active:
			timer.Reset(dialogTimeout)
		case <-timer.C:
			p.send(map[string]any{"type": "dialog-closed", "id": dialog.ID})
			return DialogResult{}, fmt.Errorf("等待选择超过 %d 分钟，已取消", int(dialogTimeout.Minutes()))
		}
	}
}

// keepWaiting 让对话框重新计时，已经结束时返回 false。
func (p *page) keepWaiting(id string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	pending, ok := p.dialogs[id]
	if ok {
		select {
		case pending.active <- struct{}{}:
		default:
		}
	}
	return ok
}

func (p *page) answer(id string, result DialogResult) {
	p.mu.Lock()
	pending, ok := p.dialogs[id]
	delete(p.dialogs, id)
	p.mu.Unlock()
	if ok {
		pending.reply <- result
	}
}

// upgrader 使用默认的来源检查：Origin 必须和访问地址一致。
var upgrader = websocket.Upgrader{HandshakeTimeout: 10 * time.Second}

func (s *Server) handleSocket(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("page")
	if len(id) < 16 || len(id) > 64 {
		http.Error(w, "页面标识无效", http.StatusBadRequest)
		return
	}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	p, out := s.pages.attach(id)
	defer s.pages.detach(p, out)

	go func() {
		ping := time.NewTicker(pingInterval)
		defer ping.Stop()
		defer conn.Close()
		for {
			_ = conn.SetWriteDeadline(time.Now().Add(15 * time.Second))
			select {
			case message, open := <-out:
				if !open {
					return
				}
				_ = conn.SetWriteDeadline(time.Now().Add(15 * time.Second))
				if conn.WriteJSON(message) != nil {
					return
				}
			case <-ping.C:
				// 密码改了或会话过期后，断开还开着的页面。
				if !s.auth.valid(r) || conn.WriteMessage(websocket.PingMessage, nil) != nil {
					return
				}
			}
		}
	}()

	conn.SetReadLimit(1 << 20)
	extend := func(string) error { return conn.SetReadDeadline(time.Now().Add(readTimeout)) }
	_ = extend("")
	conn.SetPongHandler(extend)
	for {
		var message struct {
			Type   string       `json:"type"`
			Names  []string     `json:"names"`
			After  uint64       `json:"after"`
			Seen   int64        `json:"seen"`
			ID     string       `json:"id"`
			IDs    []string     `json:"ids"`
			Result DialogResult `json:"result"`
		}
		if conn.ReadJSON(&message) != nil {
			return
		}
		_ = extend("")
		switch message.Type {
		case "subscribe":
			s.pages.subscribe(p, message.Names, message.After, message.Seen)
		case "ping":
			p.send(map[string]any{"type": "pong", "now": time.Now().UnixMilli()})
		case "calls":
			for _, id := range message.IDs {
				_, state := s.jobs.find(id)
				p.send(map[string]any{"type": state, "id": id})
			}
		case "dialog-result":
			p.answer(message.ID, message.Result)
		}
	}
}
