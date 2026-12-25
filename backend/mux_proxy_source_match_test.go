package backend

import (
	"strings"
	"testing"
	"time"

	"ant-chrome/backend/internal/browser"
)

const testSubURL = "https://sub.example.com/list"

func refreshPool(t *testing.T, pool []BrowserProxy, bound []string, nodes ...clashNode) refreshedSourcePlan {
	t.Helper()
	meta := proxySourceMeta{SourceID: "src-1", SourceURL: testSubURL, BoundProxyIDs: map[string]string{}}
	for _, id := range bound {
		meta.BoundProxyIDs[strings.ToLower(id)] = id
	}
	return buildRefreshedProxyPool(pool, meta, nodes, nil, newTestIDGenerator(), time.Unix(1700000000, 0))
}

func wantRow(t *testing.T, plan refreshedSourcePlan, id, name, server string, missing bool) {
	t.Helper()
	row, ok := findRowByID(plan.merged, id)
	if !ok {
		t.Fatalf("代理 %s 不见了: %+v", id, plan.merged)
	}
	if row.ProxyName != name || !strings.Contains(row.ProxyConfig, "server: "+server) || row.SourceMissing != missing {
		t.Fatalf("代理 %s 变成了 %q（异常=%v）:\n%s\n应当是 %q，服务器 %s，异常=%v", id, row.ProxyName, row.SourceMissing, row.ProxyConfig, name, server, missing)
	}
}

// 改名的节点已经对上了，不能再按国家匹配一遍，换成别的节点。
func TestMuxRefreshRenamedNodeIsNotReplacedAgain(t *testing.T) {
	old := testClashNode(t, "香港 01", map[string]interface{}{"type": "trojan", "server": "1.1.1.1", "password": "a"})
	renamed := testClashNode(t, "香港 A1", map[string]interface{}{"type": "trojan", "server": "1.1.1.1", "password": "a"})
	other := testClashNode(t, "香港 B2", map[string]interface{}{"type": "trojan", "server": "2.2.2.2", "password": "a"})
	plan := refreshPool(t, []BrowserProxy{testProxyRow("p1", "香港 01", old, "src-1")}, nil, renamed, other)
	wantRow(t, plan, "p1", "香港 A1", "1.1.1.1", false)
	if len(plan.merged) != 2+1 || plan.result.Added != 1 || plan.result.CountryMatched != 0 { // 两个节点加内置直连
		t.Fatalf("香港 B2 应当作为新节点加入: %+v\n%+v", plan.result, plan.merged)
	}
}

// 很多订阅所有节点共用一个入口，只靠 SNI、路径或密码区分，不能当成同一个节点改了名。
func TestMuxRefreshSharedEntryIsNotRename(t *testing.T) {
	entry := func(name string, extra map[string]interface{}) clashNode {
		fields := map[string]interface{}{"type": "vless", "server": "cdn.example.com", "uuid": "u-1"}
		for key, value := range extra {
			fields[key] = value
		}
		return testClashNode(t, name, fields)
	}
	cases := map[string][2]map[string]interface{}{
		"servername": {{"servername": "hk.example.com"}, {"servername": "us.example.com"}},
		"sni":        {{"sni": "hk.example.com"}, {"sni": "us.example.com"}},
		"ws 路径":      {{"ws-opts": map[string]interface{}{"path": "/hk"}}, {"ws-opts": map[string]interface{}{"path": "/us"}}},
		"uuid":       {{"uuid": "hk"}, {"uuid": "us"}},
	}
	for name, item := range cases {
		t.Run(name, func(t *testing.T) {
			old := entry("香港 01", item[0])
			plan := refreshPool(t, []BrowserProxy{testProxyRow("p1", "香港 01", old, "src-1")}, []string{"p1"}, entry("美国 05", item[1]))
			wantRow(t, plan, "p1", "香港 01", "cdn.example.com", true)
			if plan.result.EndpointMatched != 0 || plan.result.Added != 1 {
				t.Fatalf("不应当当成改名: %+v", plan.result)
			}
		})
	}
	t.Run("分不清是哪一个", func(t *testing.T) {
		old := entry("香港 01", nil)
		plan := refreshPool(t, []BrowserProxy{testProxyRow("p1", "香港 01", old, "src-1")}, []string{"p1"}, entry("美国 05", nil), entry("日本 02", nil))
		wantRow(t, plan, "p1", "香港 01", "cdn.example.com", true)
	})
}

// 重名的节点先配完全一致的，剩下的再按顺序配。
func TestMuxRefreshDuplicateNamesKeepTheirOwnServer(t *testing.T) {
	node := func(server string) clashNode {
		return testClashNode(t, "HK", map[string]interface{}{"type": "ss", "server": server})
	}
	pool := []BrowserProxy{testProxyRow("p1", "HK", node("1.1.1.1"), "src-1"), testProxyRow("p2", "HK", node("2.2.2.2"), "src-1")}
	plan := refreshPool(t, pool, nil, node("3.3.3.3"), node("1.1.1.1"))
	wantRow(t, plan, "p1", "HK", "1.1.1.1", false)
	wantRow(t, plan, "p2", "HK", "3.3.3.3", false)
}

// 绑定了实例的节点消失后保持原样并标记异常，不换成同国家的；没有绑定的照旧。节点回来后自动恢复。
func TestMuxRefreshBoundNodeIsNotReplacedByCountry(t *testing.T) {
	hk := func(name, server string) clashNode {
		return testClashNode(t, name, map[string]interface{}{"type": "trojan", "server": server, "password": "a"})
	}
	pool := []BrowserProxy{testProxyRow("bound", "香港 01", hk("香港 01", "1.1.1.1"), "src-1")}
	plan := refreshPool(t, pool, []string{"bound"}, hk("香港 09", "9.9.9.9"))
	wantRow(t, plan, "bound", "香港 01", "1.1.1.1", true)
	if plan.result.CountryMatched != 0 || plan.result.MarkedMissing != 1 || plan.result.Added != 1 {
		t.Fatalf("结果不对: %+v", plan.result)
	}
	back := refreshPool(t, plan.merged, []string{"bound"}, hk("香港 09", "9.9.9.9"), hk("香港 01", "1.1.1.1"))
	wantRow(t, back, "bound", "香港 01", "1.1.1.1", false)

	free := refreshPool(t, pool, nil, hk("香港 09", "9.9.9.9"))
	wantRow(t, free, "bound", "香港 09", "9.9.9.9", false)
}

// 走完整的刷新：实例标记异常，通知里写清楚哪个实例怎么了，启动时说明原因。
func TestMuxRefreshTellsWhichProfilesAreAffected(t *testing.T) {
	hk := func(name, server string) clashNode {
		return testClashNode(t, name, map[string]interface{}{"type": "socks5", "server": server, "port": 1080})
	}
	gone, renamed, moved := testProxyRow("gone", "香港 01", hk("香港 01", "1.1.1.1"), "src-1"), testProxyRow("renamed", "香港 02", hk("香港 02", "2.2.2.2"), "src-1"), testProxyRow("moved", "香港 03", hk("香港 03", "3.3.3.3"), "src-1")
	profiles := map[string]*browser.Profile{}
	for id, node := range map[string]BrowserProxy{"A": gone, "B": renamed, "C": moved} {
		profile := &browser.Profile{ProfileId: id, ProfileName: "实例" + id, ProxyMode: browser.ProxyModeFixed}
		browser.BindProfileToProxy(profile, node, true)
		profiles[id] = profile
	}
	app := newProxyHealTestApp(t, []browser.Proxy{gone, renamed, moved}, profiles)
	var notices []string
	AttachWeb(app, nil, func(name string, data []any) {
		if name == "proxy:sources:refreshed" {
			notices, _ = data[0].(map[string]interface{})["profileNotices"].([]string)
		}
	})
	subscription := startSubscription(t, `proxies:
  - {name: 香港 09, type: socks5, server: 9.9.9.9, port: 1080}
  - {name: 香港 02B, type: socks5, server: 2.2.2.2, port: 1080}
  - {name: 香港 03, type: socks5, server: 3.3.3.30, port: 1080}
`)
	for index, row := range app.getLatestProxies() {
		_ = index
		if row.SourceID == "src-1" {
			row.SourceURL = subscription.URL
			if err := app.browserMgr.ProxyDAO.Upsert(row); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := app.BrowserProxyRefreshSource("src-1", ""); err != nil {
		t.Fatal(err)
	}
	all := strings.Join(notices, "\n")
	for _, want := range []string{"实例A", "香港 01", "不在订阅里", "实例B", "香港 02 → 香港 02B", "实例C", "3.3.3.3", "3.3.3.30"} {
		if !strings.Contains(all, want) {
			t.Errorf("通知里没有 %q:\n%s", want, all)
		}
	}
	if len(notices) != 3 {
		t.Errorf("应当有 3 条，实际:\n%s", all)
	}
	if bindError := profiles["A"].ProxyBindError; !strings.Contains(bindError, "香港 01") || profiles["A"].ProxyId != "gone" {
		t.Errorf("实例 A 应当标记异常、绑定不变: %q %q", profiles["A"].ProxyId, bindError)
	}
	if profiles["B"].ProxyBindError != "" || profiles["C"].ProxyBindError != "" {
		t.Errorf("B、C 不应当标记异常: %q %q", profiles["B"].ProxyBindError, profiles["C"].ProxyBindError)
	}
	_, notice, err := app.browserMgr.ApplyDefaults(profiles["A"])
	if err != nil || !strings.Contains(notice, "不在订阅里") || profiles["A"].ProxyBindError == "" {
		t.Errorf("启动时应当说明原因: %q %q %v", notice, profiles["A"].ProxyBindError, err)
	}
	if server, _, _, err := app.resolveBrowserStartProxy(browserStartInput{ProfileID: "A"}, profiles["A"]); err != nil && !strings.Contains(err.Error(), "不在订阅里") || server == "direct://" {
		t.Errorf("仍然要走原来的节点或者说明原因，实际 %q %v", server, err)
	}

	// 再刷新一次，没有新变化就不重复通知。
	if _, err := app.BrowserProxyRefreshSource("src-1", ""); err != nil {
		t.Fatal(err)
	}
	if len(notices) != 0 {
		t.Errorf("没有新变化时不应当再通知: %v", notices)
	}
}
