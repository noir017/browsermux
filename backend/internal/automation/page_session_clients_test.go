package automation

import (
	"strings"
	"testing"
	"time"
)

// 指令要带上是谁发的；会话重建时要把每个客户端的标签页交还给 Node 侧。
func TestPageClientTabsSurviveSessionRebuild(t *testing.T) {
	m := newReadyTestManager(t)
	proc := newFakeProcess(func(id int64, _ string, args map[string]any) string {
		return `{"id":` + itoaTest(id) + `,"ok":true,"result":{},"tab":"` + args["tab"].(string) + `","nextRef":` + itoaTest(id*10) + `}`
	})
	registerTestSession(m, "p1", proc)

	for client, tab := range map[string]string{"A": "T1", "B": "T2"} {
		req := pageTestRequest(PageCommand{Action: "click", Args: map[string]any{"tab": tab}})
		req.Client = client
		if _, err := m.RunPageCommands(t.Context(), req); err != nil {
			t.Fatal(err)
		}
	}
	for _, line := range proc.sentCommands() {
		if !strings.Contains(line, `"client":"A"`) && !strings.Contains(line, `"client":"B"`) {
			t.Errorf("指令 %s 没有带上客户端标识", line)
		}
	}

	m.ClosePageSession("p1") // 空闲回收、脚本让位都走这里
	left := m.pageClients.handover("p1")
	if !left.Rebuilt || left.ClientTabs["A"] != "T1" || left.ClientTabs["B"] != "T2" || left.FirstRef != 20 {
		t.Errorf("会话断开后留下的内容 = %+v", left)
	}
	m.pageClients.touch("p2", "A", pagePosition{})
	if fresh := m.pageClients.handover("p2"); fresh.Rebuilt || len(fresh.ClientTabs) != 0 {
		t.Errorf("还没有过会话的实例 = %+v，不该算重建", fresh)
	}
}

func TestReleasePageSessionKeepsOthersConnected(t *testing.T) {
	m := newReadyTestManager(t)
	proc := newFakeProcess(func(id int64, _ string, _ map[string]any) string { return okResponse(id, `{}`) })
	session := registerTestSession(m, "p1", proc)
	for _, client := range []string{"A", "B"} {
		req := pageTestRequest(PageCommand{Action: "click"})
		req.Client = client
		if _, err := m.RunPageCommands(t.Context(), req); err != nil {
			t.Fatal(err)
		}
	}

	if shared := m.ReleasePageSession("p1", "B", 0, everyone); !shared || session.isClosed() {
		t.Error("B 释放后 A 还在用，会话不该断开")
	}
	if shared := m.ReleasePageSession("p1", "A", 0, everyone); shared || !session.isClosed() {
		t.Error("最后一个客户端释放后会话应该断开")
	}
}

func everyone(string) bool { return true }

// 只有一个客户端、但重连过（有的每次调用都重新连接）时，它自己以前的会话不能拦着释放。
func TestReleasePageSessionIgnoresGoneClients(t *testing.T) {
	for name, release := range map[string]func(*Manager) bool{
		"结束了的会话": func(m *Manager) bool {
			return m.ReleasePageSession("p1", "重连后", 0, func(client string) bool { return client != "重连前" })
		},
		"没说一声就离开的": func(m *Manager) bool {
			return m.ReleasePageSession("p1", "重连后", 10*time.Millisecond, everyone)
		},
	} {
		t.Run(name, func(t *testing.T) {
			m := newReadyTestManager(t)
			session := registerTestSession(m, "p1", newFakeProcess(func(int64, string, map[string]any) string { return "" }))
			m.pageClients.touch("p1", "重连前", pagePosition{Tab: "T1"})
			time.Sleep(20 * time.Millisecond)
			m.pageClients.touch("p1", "重连后", pagePosition{Tab: "T1"})
			if shared := release(m); shared || !session.isClosed() {
				t.Error("已经离开的客户端不该让会话留着")
			}
		})
	}
}
