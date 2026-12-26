package backend

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"ant-chrome/backend/internal/browser"
	"ant-chrome/backend/internal/logger"
)

// 订阅地址里通常带令牌，刷新成功、失败、改设置、清理异常节点的日志里都不能有。
func TestMuxLogsHideSubscriptionToken(t *testing.T) {
	const token = "FAKETOKEN"
	logger.Init(context.Background(), "debug")
	logger.GetMemoryWriter().Clear()
	sub := startSubscription(t, "proxies:\n  - {name: 甲, type: socks5, server: 1.1.1.1, port: 1080}\n")
	url := sub.URL + "/s?token=" + token
	// 只有地址没有 ID 的订阅，日志里用来标识它的就是地址。
	row := testProxyRow("p1", "甲", testClashNode(t, "甲", map[string]interface{}{"type": "socks5"}), "")
	row.SourceURL, row.SourceAutoRefresh, row.SourceFetchProxyID = url, true, "已删除"
	app := newProxyHealTestApp(t, []browser.Proxy{row}, nil)
	app.ReconcileProxyReferences()
	scheduler := newProxySourceRefreshScheduler(app)
	scheduler.refreshDueSources(time.Now())
	if _, err := app.BrowserProxyRefreshSource(url, ""); err != nil {
		t.Fatal(err)
	}
	if err := app.BrowserProxyUpdateSourceConfig(url, true, 5, ""); err != nil {
		t.Fatal(err)
	}
	sub.status.Store(http.StatusBadGateway)
	scheduler.refreshDueSources(time.Now().Add(time.Hour))
	sub.status.Store(0)
	sub.body.Store("proxies:\n  - {name: 乙, type: socks5, server: 2.2.2.2, port: 1080}\n")
	if _, err := app.BrowserProxyRefreshSource(url, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := app.BrowserProxyCleanupMissing(url, false); err != nil {
		t.Fatal(err)
	}
	entries, err := json.Marshal(logger.GetMemoryWriter().GetEntries())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(entries), token) {
		for _, entry := range logger.GetMemoryWriter().GetEntries() {
			if data, _ := json.Marshal(entry); strings.Contains(string(data), token) {
				t.Errorf("日志里有订阅令牌: %s", data)
			}
		}
	}
	for _, want := range []string{"订阅源刷新完成", "订阅源定时刷新失败", "订阅源配置已更新", "订阅异常节点已清理", "127.0.0.1"} {
		if !strings.Contains(string(entries), want) {
			t.Errorf("没有走到要检查的日志: %s", want)
		}
	}
}
