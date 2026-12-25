//go:build linux

package backend

import (
	"strings"
	"testing"

	"ant-chrome/backend/internal/browser"
)

// 原生模式的实例绑定的代理被删掉以后，不能当成“没有选代理”直接打开。
func TestMuxNativeRefusesToOpenAfterProxyDeleted(t *testing.T) {
	app, _, bin := newNativeTestApp(t)
	log := installDailyBrowser(t, bin)
	app.browserMgr.ProxyDAO = browser.NewSQLiteProxyDAO(app.db.GetConn())
	node := BrowserProxy{ProxyId: "node", ProxyName: "香港 01", ProxyConfig: "socks5://127.0.0.1:1080"}
	if err := app.SaveBrowserProxies([]BrowserProxy{node}); err != nil {
		t.Fatal(err)
	}
	profile, err := app.NativeProfileCreate("chrome", "Default", false)
	if err != nil {
		t.Fatal(err)
	}
	browser.BindProfileToProxy(profile, node, true)
	if err := app.SaveBrowserProxies(nil); err != nil {
		t.Fatal(err)
	}
	if profile.ProxyBindError == "" {
		t.Fatal("代理删除后应当标记绑定失效")
	}
	if _, err := app.BrowserInstanceStart(profile.ProfileId); err == nil || !strings.Contains(err.Error(), "代理") {
		t.Errorf("应当拒绝启动并说明是代理的问题，实际: %v", err)
	}
	if got := log(); got != "" {
		t.Errorf("浏览器没有带代理就打开了: %s", got)
	}

	// 用户明确改成不走代理以后可以打开。
	browser.BindProfileToProxy(profile, BrowserProxy{ProxyId: temporaryDirectProxyID, ProxyConfig: "direct://"}, true)
	if _, err := app.BrowserInstanceStart(profile.ProfileId); err != nil {
		t.Fatal(err)
	}
	_, _ = app.BrowserInstanceStop(profile.ProfileId)
}
