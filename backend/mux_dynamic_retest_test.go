package backend

import (
	"strings"
	"testing"
	"time"

	"ant-chrome/backend/internal/browser"
	"ant-chrome/backend/internal/config"
	"ant-chrome/mux/proxytest"
)

// staleProxy 上次测速成功，但结果已经过期 age。
func staleProxy(id string, upstream *proxytest.Upstream, age time.Duration) BrowserProxy {
	return BrowserProxy{
		ProxyId: id, ProxyName: id, ProxyConfig: "socks5://" + upstream.Address(), GroupName: "机场",
		LastTestOk: true, LastLatencyMs: 50, LastTestedAt: time.Now().Add(-age).Format(time.RFC3339), LastTestConnectorType: config.BrowserConnectorXray,
	}
}

func newRetestApp(t *testing.T, proxies []BrowserProxy) *App {
	t.Helper()
	origin := proxytest.NewOrigin(t)
	app := newVirtualGroupHealthTestApp(t)
	app.config.ProxyCheck.SpeedTargetID = "local"
	app.config.ProxyCheck.Targets = []config.ProxyCheckTarget{{ID: "local", Type: "speed", URL: origin.URL, TimeoutMs: 1000}}
	if err := app.browserMgr.ProxyDAO.ReplaceAll(proxies); err != nil {
		t.Fatal(err)
	}
	for _, item := range proxies {
		if item.LastTestedAt == "" {
			continue
		}
		if err := app.persistProxySpeedResult(ProxyTestResult{ProxyId: item.ProxyId, Ok: item.LastTestOk, LatencyMs: item.LastLatencyMs, TestedAt: item.LastTestedAt, connectorType: item.LastTestConnectorType}); err != nil {
			t.Fatal(err)
		}
	}
	return app
}

func startDynamic(app *App, group string) (string, error) {
	profile := &BrowserProfile{ProfileId: "p", ProfileName: "p", ProxyMode: browser.ProxyModeDynamic, ProxyGroupName: group}
	// 真实启动时整个过程都占着实例锁，当场测速不能去等它。
	app.browserMgr.Mutex.Lock()
	defer app.browserMgr.Mutex.Unlock()
	server, _, _, err := app.resolveBrowserStartProxy(browserStartInput{ProfileID: "p"}, profile)
	return server, err
}

// 程序关了一阵再打开，测速结果都过期了：当场测几个最近能用的，不用等两分钟后的第一轮测速。
func TestMuxDynamicProxyRetestsStaleResults(t *testing.T) {
	good, dead := proxytest.OpenSocksOn(t, 0), proxytest.OpenSocksOn(t, 0)
	dead.Close()
	never := staleProxy("never", good, 0)
	never.LastTestOk, never.LastTestedAt = false, ""
	app := newRetestApp(t, []BrowserProxy{never, staleProxy("dead", dead, 31*time.Minute), staleProxy("good", good, 40*time.Minute)})
	for _, group := range []string{"", "机场"} {
		server, err := startDynamic(app, group)
		if err != nil || server != "socks5://"+good.Address() {
			t.Fatalf("分组 %q 应当用当场测通的节点: %q, %v", group, server, err)
		}
	}
	if row, _ := findRowByID(app.getLatestProxies(), "good"); !isDynamicProxyTestFresh(row.LastTestedAt, time.Now(), time.Minute) {
		t.Errorf("当场测的结果应当保存: %+v", row)
	}
}

// 都不通时照旧拒绝启动，不能变成直连，也不能等太久。
func TestMuxDynamicProxyRetestFailureStaysClosed(t *testing.T) {
	dead := proxytest.OpenSocksOn(t, 0)
	dead.Close()
	proxies := []BrowserProxy{}
	for _, id := range []string{"a", "b", "c", "d", "e", "f", "g"} {
		proxies = append(proxies, staleProxy(id, dead, time.Hour))
	}
	app := newRetestApp(t, proxies)
	begin := time.Now()
	server, err := startDynamic(app, "")
	if err == nil || server != "" || !strings.Contains(err.Error(), "当场测了") {
		t.Fatalf("应当拒绝启动并说明当场测过: %q, %v", server, err)
	}
	if spent := time.Since(begin); spent > retestTotalLimit+2*time.Second {
		t.Fatalf("等了 %s", spent)
	}
}

// 虚拟分组选了“保持”，原来的节点还能用就继续用它，不能因为别的节点先测完就换掉。
func TestMuxDynamicRetestKeepsStickyNode(t *testing.T) {
	first, second := proxytest.OpenSocksOn(t, 0), proxytest.OpenSocksOn(t, 0)
	kept := staleProxy("kept", second, 2*time.Hour)
	proxies := []BrowserProxy{kept}
	for _, id := range []string{"a", "b", "c", "d", "e", "f"} {
		proxies = append(proxies, staleProxy(id, first, time.Hour))
	}
	app := newRetestApp(t, proxies)
	members := []string{"a", "b", "c", "d", "e", "f", "kept"}
	if err := app.browserMgr.ProxyVirtualGroupDAO.Upsert(browser.ProxyVirtualGroup{GroupId: "vg", GroupName: "保持组", Strategy: browser.ProxyVirtualGroupStrategySticky, SelectedProxyId: "kept", MemberProxyIds: members}); err != nil {
		t.Fatal(err)
	}
	app.invalidateVirtualGroupSnapshot()
	if server, err := startDynamic(app, "保持组"); err != nil || server != "socks5://"+second.Address() {
		t.Fatalf("应当继续用原来的节点: %q, %v", server, err)
	}
}
