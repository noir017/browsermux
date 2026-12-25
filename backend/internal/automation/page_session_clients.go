package automation

import (
	"sync"
	"time"
)

// pageClientTTL 是客户端多久没动静就不再记得它，与 MCP 会话的空闲时间一致。
const pageClientTTL = 30 * time.Minute

// pageClientTable 记录每个实例上各个客户端（MCP 会话）的当前标签页。
//
// 平时由 Node 侧管理，这里只留一份底：会话空闲回收、断线重建之后交还给它，
// 每个客户端才能回到自己的标签页，而不是都落到浏览器最近激活的那一个上。
type pageClientTable struct {
	mu    sync.Mutex
	items map[string]map[string]pageClient // 实例 -> 客户端
}

type pageClient struct {
	tab    string // 标签页的 CDP targetId
	usedAt time.Time
}

// touch 记下客户端刚用过这个实例。tab 为空时保留原来的标签页。
func (t *pageClientTable) touch(profileID, client, tab string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	clients := t.items[profileID]
	for id, item := range clients {
		if now.Sub(item.usedAt) > pageClientTTL {
			delete(clients, id)
		}
	}
	if clients == nil {
		clients = make(map[string]pageClient)
		if t.items == nil {
			t.items = make(map[string]map[string]pageClient)
		}
		t.items[profileID] = clients
	}
	if tab == "" {
		tab = clients[client].tab
	}
	clients[client] = pageClient{tab: tab, usedAt: now}
}

// tabs 返回各个客户端的标签页，建立新会话时交给 Node 侧。
func (t *pageClientTable) tabs(profileID string) map[string]string {
	t.mu.Lock()
	defer t.mu.Unlock()
	tabs := make(map[string]string)
	for id, item := range t.items[profileID] {
		if item.tab != "" && time.Since(item.usedAt) <= pageClientTTL {
			tabs[id] = item.tab
		}
	}
	return tabs
}

// release 去掉一个客户端，返回还有没有别的客户端在用。
// 已经离开的不算；超过 idle 没用过的也不算，因为有的客户端离开时不说一声。
func (t *pageClientTable) release(profileID, client string, idle time.Duration, connected func(string) bool) (shared bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.items[profileID], client)
	for id, item := range t.items[profileID] {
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
