package backend

import (
	"fmt"
	"net/url"
	"strings"
	"testing"

	"ant-chrome/backend/internal/browser"
)

func TestMuxSaveRejectsDuplicateChainPort(t *testing.T) {
	chain := func(id, name string, exit, port int) BrowserProxy {
		return BrowserProxy{ProxyId: id, ProxyName: name, ProxyConfig: "chain+socks5://" + url.QueryEscape(fmt.Sprintf(
			`{"first":{"server":"127.0.0.1","port":1},"second":{"server":"127.0.0.1","port":%d},"localPort":%d}`, exit, port))}
	}
	app := newProxyHealTestApp(t, []browser.Proxy{chain("a", "甲", 1, 20001), chain("old1", "旧一", 1, 20009), chain("old2", "旧二", 2, 20009)}, nil)
	pool := func() []BrowserProxy { return app.getLatestProxies() }

	if err := app.SaveBrowserProxies(append(pool(), chain("b", "乙", 2, 20001))); err == nil || !strings.Contains(err.Error(), "甲") || !strings.Contains(err.Error(), "乙") || !strings.Contains(err.Error(), "20001") {
		t.Errorf("新增重复端口应当报错并说明是哪两个: %v", err)
	}
	if containsProxyID(pool(), "b") {
		t.Error("报错以后不应当保存")
	}
	for name, item := range map[string]BrowserProxy{
		"端口不同":   chain("b", "乙", 2, 20002),
		"不填端口":   chain("c", "丙", 2, 0),
		"配置完全相同": chain("d", "丁", 1, 20001),
	} {
		if err := app.SaveBrowserProxies(append(pool(), item)); err != nil {
			t.Errorf("%s 应当能保存: %v", name, err)
		}
	}
	changed := pool()
	for index := range changed {
		if changed[index].ProxyId == "b" {
			changed[index] = chain("b", "乙", 2, 20001)
		}
	}
	if err := app.SaveBrowserProxies(changed); err == nil {
		t.Error("改成重复的端口应当报错")
	}
}
