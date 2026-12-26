package backend

import (
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"ant-chrome/backend/internal/config"
	"ant-chrome/backend/internal/launchcode"
)

func TestRestartLaunchServerRestoresPreviousServerWhenNewPortFails(t *testing.T) {
	app := NewApp(t.TempDir())
	app.config = &config.Config{}

	previousServer := launchcode.NewLaunchServer(nil, nil, nil, 0)
	if err := previousServer.Start(); err != nil {
		t.Fatalf("previous LaunchServer.Start returned error: %v", err)
	}
	defer previousServer.Stop()
	app.launchServer = previousServer

	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen returned error: %v", err)
	}
	defer occupied.Close()
	occupiedPort := occupied.Addr().(*net.TCPAddr).Port

	if err := app.restartLaunchServer(occupiedPort); err == nil {
		t.Fatal("restartLaunchServer should fail when the requested port is occupied")
	}
	if app.launchServer != previousServer {
		t.Fatal("restartLaunchServer did not restore the previous LaunchServer pointer")
	}
	if previousServer.Port() <= 0 {
		t.Fatal("restored LaunchServer does not have a bound port")
	}

	conn, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(previousServer.Port())))
	if err != nil {
		t.Fatalf("restored LaunchServer is not accepting connections: %v", err)
	}
	_ = conn.Close()
}

// MCP 客户端会一直挂着事件流。这时重启接口不能失败，更不能让接口停在关掉的状态。
func TestRestartLaunchServerDropsLongLivedStreams(t *testing.T) {
	app := NewApp(t.TempDir())
	app.config = config.DefaultConfig()
	previous := launchcode.NewLaunchServer(nil, nil, nil, 0)
	applyMCPConfigTo(previous, app.config, "test")
	if err := previous.Start(); err != nil {
		t.Fatal(err)
	}
	app.launchServer = previous
	port := previous.Port()
	defer func() { _ = app.launchServer.Stop() }()

	closed := openMCPEventStream(t, previous.MCPURL())
	if err := app.restartLaunchServer(port); err != nil {
		t.Fatalf("有客户端连着时重启失败: %v", err)
	}
	if app.launchServer == previous || app.launchServer.Port() != port {
		t.Fatalf("重启后应该是同一端口 %d 上的新服务", port)
	}
	resp, err := http.Get(app.launchServer.CDPURL() + "/api/health")
	if err != nil {
		t.Fatalf("重启后接口连不上: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("重启后 /api/health 返回 %d", resp.StatusCode)
	}
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("旧的事件流没有断开，客户端不会重连")
	}
}

// openMCPEventStream 建立一个 MCP 会话并挂上事件流，流断开时关闭返回的通道。
func openMCPEventStream(t *testing.T, endpoint string) <-chan struct{} {
	t.Helper()
	request := func(method, session, body string) *http.Response {
		req, err := http.NewRequest(method, endpoint, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Accept", "application/json, text/event-stream")
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if session != "" {
			req.Header.Set("Mcp-Session-Id", session)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode >= 300 {
			t.Fatalf("%s %s: status = %d", method, endpoint, resp.StatusCode)
		}
		return resp
	}
	init := request(http.MethodPost, "", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"stream-test","version":"0"}}}`)
	session := init.Header.Get("Mcp-Session-Id")
	_, _ = io.Copy(io.Discard, init.Body)
	init.Body.Close()
	request(http.MethodPost, session, `{"jsonrpc":"2.0","method":"notifications/initialized"}`).Body.Close()

	stream := request(http.MethodGet, session, "")
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		defer stream.Body.Close()
		_, _ = io.Copy(io.Discard, stream.Body)
	}()
	return closed
}
