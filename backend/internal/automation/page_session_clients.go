package automation

import (
	"sync"
	"time"
)

// pageClientTTL 是客户端多久没动静就不再记得它，与 MCP 会话的空闲时间一致。
const pageClientTTL = 30 * time.Minute

// pageClientTable 记录每个实例上各个客户端（MCP 会话）的当前标签页，以及元素编号排到了几号。
//
// 平时由 Node 侧管理，这里只留一份底：会话空闲回收、断线重建之后交还给它，
// 每个客户端才能回到自己的标签页，手里的旧编号也不会指到别的元素上。
type pageClientTable struct {
	mu    sync.Mutex
	items map[string]*profileClients // 键是实例
}

type profileClients struct {
	clients map[string]pageClient
	nextRef int64
}

type pageClient struct {
	tab    string // 标签页的 CDP targetId
	usedAt time.Time
}

// pageHandover 是建立会话时交给 Node 侧的，上一个会话留下的内容。
type pageHandover struct {
	// Rebuilt 表示这个实例之前有过会话。重连后标签页的顺序会变，旧编号不能直接用。
	Rebuilt    bool              `json:"rebuilt,omitempty"`
	ClientTabs map[string]string `json:"clientTabs,omitempty"` // 客户端 -> 标签页
	FirstRef   int64             `json:"firstRef,omitempty"`
}

// touch 记下客户端刚用过这个实例，position 里为空的项保留原来的值。
func (t *pageClientTable) touch(profileID, client string, position pagePosition) {
	t.mu.Lock()
	defer t.mu.Unlock()
	profile := t.items[profileID]
	if profile == nil {
		profile = &profileClients{clients: make(map[string]pageClient)}
		if t.items == nil {
			t.items = make(map[string]*profileClients)
		}
		t.items[profileID] = profile
	}
	now := time.Now()
	for id, item := range profile.clients {
		if now.Sub(item.usedAt) > pageClientTTL {
			delete(profile.clients, id)
		}
	}
	profile.nextRef = max(profile.nextRef, position.NextRef)
	if position.Tab == "" {
		position.Tab = profile.clients[client].tab
	}
	profile.clients[client] = pageClient{tab: position.Tab, usedAt: now}
}

func (t *pageClientTable) handover(profileID string) pageHandover {
	t.mu.Lock()
	defer t.mu.Unlock()
	profile := t.items[profileID]
	if profile == nil {
		return pageHandover{}
	}
	tabs := make(map[string]string)
	for id, item := range profile.clients {
		if item.tab != "" && time.Since(item.usedAt) <= pageClientTTL {
			tabs[id] = item.tab
		}
	}
	// 有过响应才算有过会话：touch 在建立会话之前就会先记一次。
	return pageHandover{Rebuilt: profile.nextRef > 0, ClientTabs: tabs, FirstRef: profile.nextRef}
}

// release 去掉一个客户端，返回还有没有别的客户端在用。
// 已经离开的不算；超过 idle 没用过的也不算，因为有的客户端离开时不说一声。
func (t *pageClientTable) release(profileID, client string, idle time.Duration, connected func(string) bool) (shared bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	profile := t.items[profileID]
	if profile == nil {
		return false
	}
	delete(profile.clients, client)
	for id, item := range profile.clients {
		if time.Since(item.usedAt) <= idle && connected(id) {
			return true
		}
	}
	return false
}

// ReleasePageSession 结束一个客户端对页面会话的使用。
// 没有别的客户端在用时断开会话，否则留着，返回 true。
func (m *Manager) ReleasePageSession(profileID, client string, idleTimeout time.Duration, connected func(client string) bool) (shared bool) {
	if idleTimeout <= 0 {
		idleTimeout = defaultPageSessionIdle
	}
	if m.pageClients.release(profileID, client, idleTimeout, connected) {
		return true
	}
	m.ClosePageSession(profileID)
	return false
}
