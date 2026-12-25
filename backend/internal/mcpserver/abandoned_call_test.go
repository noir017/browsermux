package mcpserver

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"ant-chrome/backend/internal/launchcode"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// 客户端放弃一次调用有两种方式：发取消通知，或者直接断开连接。
// 两种都要传到页面操作那里，排队中的操作才不会过一会儿又执行。

// waitingProvider 的页面操作一直等到 ctx 取消，用来观察取消有没有传到。
func waitingProvider() (provider *fakeProvider, started, cancelled chan struct{}) {
	started, cancelled = make(chan struct{}), make(chan struct{})
	return &fakeProvider{onPageSteps: func(ctx context.Context, _ launchcode.PageRequest) (*launchcode.PageResult, error) {
		close(started)
		select {
		case <-ctx.Done():
			close(cancelled)
		case <-time.After(3 * time.Second):
		}
		return &launchcode.PageResult{ProfileID: "p1"}, nil
	}}, started, cancelled
}

func expectCancelled(t *testing.T, cancelled <-chan struct{}) {
	t.Helper()
	select {
	case <-cancelled:
	case <-time.After(2 * time.Second):
		t.Error("客户端已经放弃，页面操作没有收到取消")
	}
}

func TestCancelNotificationReachesPageSteps(t *testing.T) {
	provider, started, cancelled := waitingProvider()
	session := connectOverHTTP(t, newHTTPTestServer(t, provider, Options{}))

	ctx, cancel := context.WithCancel(t.Context())
	go func() { _, _ = session.CallTool(ctx, &mcp.CallToolParams{Name: "ant_page_snapshot"}) }()
	<-started
	cancel() // 标准客户端会发 notifications/cancelled
	expectCancelled(t, cancelled)
}

func TestDisconnectReachesPageSteps(t *testing.T) {
	for name, opts := range map[string]Options{"有会话": {}, "无状态": {Stateless: true}} {
		t.Run(name, func(t *testing.T) {
			provider, started, cancelled := waitingProvider()
			endpoint := newHTTPTestServer(t, provider, opts)
			sessionID := ""
			if !opts.Stateless {
				sessionID = connectOverHTTP(t, endpoint).ID()
			}

			// 只断开这一次请求，不发取消通知：进程被杀、客户端自己超时都是这样。
			ctx, cancel := context.WithCancel(t.Context())
			go postToolCall(ctx, endpoint, sessionID, "ant_page_snapshot")
			<-started
			cancel()
			expectCancelled(t, cancelled)
		})
	}
}

// postToolCall 直接发一次工具调用，不经过客户端 SDK。
func postToolCall(ctx context.Context, endpoint, sessionID, tool string) {
	body := `{"jsonrpc":"2.0","id":99,"method":"tools/call","params":{"name":"` + tool + `","arguments":{}}}`
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(body))
	if err != nil {
		return
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	request.Header.Set("MCP-Protocol-Version", "2025-06-18")
	if sessionID != "" {
		request.Header.Set("Mcp-Session-Id", sessionID)
	}
	if response, err := http.DefaultClient.Do(request); err == nil {
		_, _ = io.Copy(io.Discard, response.Body)
		_ = response.Body.Close()
	}
}
