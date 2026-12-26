package backend

import (
	"strings"
	"testing"

	"ant-chrome/backend/internal/browser"
)

// 删掉实例所用的订阅后，不能悄悄换成另一个订阅的同名节点，也不能变成直连。
func TestMuxDeletingSourceAsksToChooseAgain(t *testing.T) {
	own := browser.Proxy{ProxyId: "a-hk", ProxyName: "香港 01", ProxyConfig: "socks5://10.0.0.1:1080", SourceID: "sub-a", SourceURL: "https://a.example.com/sub"}
	other := browser.Proxy{ProxyId: "b-hk", ProxyName: "香港 01", ProxyConfig: "socks5://10.0.0.2:1080", SourceID: "sub-b", SourceURL: "https://b.example.com/sub"}
	profile := &browser.Profile{
		ProfileId: "p1", ProfileName: "实例1", ProxyMode: browser.ProxyModeFixed, ProxyId: own.ProxyId, ProxyConfig: own.ProxyConfig,
		ProxyBindSourceID: own.SourceID, ProxyBindSourceURL: own.SourceURL, ProxyBindName: own.ProxyName,
	}
	app := newProxyHealTestApp(t, []browser.Proxy{own, other}, map[string]*browser.Profile{"p1": profile})
	if err := app.SaveBrowserProxies([]BrowserProxy{other}); err != nil {
		t.Fatal(err)
	}
	// 再走一遍，模拟程序重启后的检查。
	app.ReconcileProxyReferences()
	if profile.ProxyId != "" || !strings.Contains(profile.ProxyBindError, "请重新选择代理") {
		t.Fatalf("应当要求重新选择，实际绑定 %q，提示 %q", profile.ProxyId, profile.ProxyBindError)
	}
	if server, _, _, err := app.resolveBrowserStartProxy(browserStartInput{ProfileID: "p1"}, profile); err == nil {
		t.Fatalf("没有代理时应当拒绝启动，实际得到 %q", server)
	}

	// 节点换了 ID、配置不变，仍然能自动找回。
	own.ProxyId = "a-hk-new"
	if err := app.SaveBrowserProxies([]BrowserProxy{own, other}); err != nil {
		t.Fatal(err)
	}
	if profile.ProxyId != "a-hk-new" || profile.ProxyBindError != "" {
		t.Fatalf("应当恢复到原来的节点，实际 %q，提示 %q", profile.ProxyId, profile.ProxyBindError)
	}
}
