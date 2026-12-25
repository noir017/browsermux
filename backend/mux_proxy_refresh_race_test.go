package backend

import (
	"net/http"
	"strings"
	"sync"
	"testing"

	"ant-chrome/backend/internal/browser"
)

func newRefreshRaceApp(t *testing.T) (*App, *fakeSubscription) {
	t.Helper()
	sub := startSubscription(t, "proxies:\n  - {name: 香港 01, type: socks5, server: 1.1.1.2, port: 1080}\n  - {name: 日本 01, type: socks5, server: 2.2.2.2, port: 1080}\n")
	node := testProxyRow("sub-hk", "香港 01", testClashNode(t, "香港 01", map[string]interface{}{"type": "socks5", "server": "1.1.1.1", "port": 1080}), "src-1")
	node.SourceURL = sub.URL
	return newProxyHealTestApp(t, []browser.Proxy{
		node,
		{ProxyId: "edited", ProxyName: "会改的", ProxyConfig: "socks5://10.0.0.1:1"},
		{ProxyId: "deleted", ProxyName: "会删的", ProxyConfig: "socks5://10.0.0.2:1"},
	}, nil), sub
}

// 拉取订阅要几秒，这期间改了代理池，刷新完不能变回去。
func TestMuxRefreshKeepsEditsMadeWhileFetching(t *testing.T) {
	for name, status := range map[string]int64{"刷新成功": 0, "刷新失败": http.StatusBadGateway} {
		t.Run(name, func(t *testing.T) {
			app, sub := newRefreshRaceApp(t)
			sub.status.Store(status)
			var once sync.Once
			sub.onHit.Store(func() {
				once.Do(func() {
					pool := []BrowserProxy{}
					for _, item := range app.getLatestProxies() {
						if item.ProxyId == "edited" {
							item.ProxyConfig = "socks5://10.0.0.9:9"
						}
						if item.ProxyId != "deleted" {
							pool = append(pool, item)
						}
					}
					if err := app.SaveBrowserProxies(append(pool, BrowserProxy{ProxyId: "added", ProxyName: "新加的", ProxyConfig: "socks5://10.0.0.3:1"})); err != nil {
						t.Error(err)
					}
				})
			})
			_, err := app.BrowserProxyRefreshSource("src-1", "")
			if (err != nil) != (status != 0) {
				t.Fatal(err)
			}
			pool := app.getLatestProxies()
			if row, ok := findRowByID(pool, "edited"); !ok || row.ProxyConfig != "socks5://10.0.0.9:9" {
				t.Errorf("修改被覆盖了: %+v", row)
			}
			if !containsProxyID(pool, "added") {
				t.Error("新加的不见了")
			}
			if containsProxyID(pool, "deleted") {
				t.Error("删掉的又回来了")
			}
			row, _ := findRowByID(pool, "sub-hk")
			if status == 0 && !strings.Contains(row.ProxyConfig, "1.1.1.2") {
				t.Errorf("订阅节点应当更新: %s", row.ProxyConfig)
			}
			if status != 0 && row.SourceLastRefreshError == "" {
				t.Error("刷新失败应当有记录")
			}
		})
	}
}

// 拉取期间删掉了整个订阅，刷新完不能又把节点加回来。
func TestMuxRefreshDoesNotReviveDeletedSource(t *testing.T) {
	app, sub := newRefreshRaceApp(t)
	var once sync.Once
	sub.onHit.Store(func() {
		once.Do(func() {
			if err := app.SaveBrowserProxies([]BrowserProxy{{ProxyId: "edited", ProxyName: "会改的", ProxyConfig: "socks5://10.0.0.1:1"}}); err != nil {
				t.Error(err)
			}
		})
	})
	if _, err := app.BrowserProxyRefreshSource("src-1", ""); err == nil || !strings.Contains(err.Error(), "已经删除") {
		t.Errorf("应当说明订阅已经删除: %v", err)
	}
	for _, item := range app.getLatestProxies() {
		if item.SourceID != "" {
			t.Errorf("删掉的订阅又回来了: %s", item.ProxyName)
		}
	}
}

// 刷新和保存同时进行，各自的改动都要在。
func TestMuxConcurrentRefreshAndSave(t *testing.T) {
	app, _ := newRefreshRaceApp(t)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, _ = app.BrowserProxyRefreshSource("src-1", "")
		}()
		go func() {
			defer wg.Done()
			_ = app.BrowserProxyUpdateSourceConfig("src-1", true, 30, "")
		}()
	}
	wg.Wait()
	row, ok := findRowByID(app.getLatestProxies(), "sub-hk")
	if !ok || !row.SourceAutoRefresh || !strings.Contains(row.ProxyConfig, "1.1.1.2") {
		t.Errorf("改动丢了: %+v", row)
	}
}
