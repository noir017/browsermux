package backend

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"ant-chrome/backend/internal/browser"
	"ant-chrome/backend/internal/config"
	"ant-chrome/backend/internal/logger"
)

// 启动实例会记录代理配置，日志里只能留协议和主机。
func TestStartLogsHideProxyCredentials(t *testing.T) {
	logger.Init(context.Background(), "info")
	logger.GetMemoryWriter().Clear()
	root := t.TempDir()
	app := NewApp(root)
	app.config = config.DefaultConfig()
	app.browserMgr = browser.NewManager(app.config, root)

	for _, proxyConfig := range []string{
		"http://fake-user:FAKE-PASS@proxy.example:8080",
		"trojan://FAKE-PASS@proxy.example:443?sni=a.example#node",
		"proxies:\n  - {name: n, type: ss, server: proxy.example, port: 443, cipher: aes-128-gcm, password: FAKE-PASS}",
	} {
		profile := &BrowserProfile{ProfileId: "p-1", ProxyConfig: proxyConfig}
		_, _, _, _ = app.resolveBrowserStartProxy(browserStartInput{ProfileID: "p-1"}, profile)
		_, _, _, _ = app.resolveBrowserStartProxy(browserStartInput{ProfileID: "p-1", TemporaryProxyConfig: proxyConfig}, profile)
	}

	entries, err := json.Marshal(logger.GetMemoryWriter().GetEntries())
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"FAKE-PASS", "fake-user"} {
		if strings.Contains(string(entries), secret) {
			t.Errorf("日志里有代理账号密码 %s: %s", secret, entries)
		}
	}
	if !strings.Contains(string(entries), "http://proxy.example:8080") {
		t.Errorf("日志应保留协议和主机，方便排查: %s", entries)
	}
}
