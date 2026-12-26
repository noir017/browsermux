package backend

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"ant-chrome/backend/internal/browser"
	"ant-chrome/backend/internal/config"
	"ant-chrome/mux/proxytest"
)

// 不带账号的 http、socks5 节点由浏览器直接连，没有连接器。节点坏了也要提醒，并且能切到组里的其他节点。
func TestMuxSwitchWorksForNodesWithoutConnector(t *testing.T) {
	for name, bind := range map[string]func(*BrowserProfile){
		"固定绑定分组":  func(p *BrowserProfile) { p.ProxyMode, p.ProxyId, p.ProxyConfig = browser.ProxyModeFixed, "vg", "" },
		"动态代理选分组": func(p *BrowserProfile) { p.ProxyMode, p.ProxyGroupName = browser.ProxyModeDynamic, "香港组" },
	} {
		t.Run(name, func(t *testing.T) {
			app, profile, _ := newLifecycleTestApp(t, false)
			data := newVirtualGroupHealthTestApp(t).browserMgr
			app.browserMgr.ProxyDAO, app.browserMgr.ProxyVirtualGroupDAO, app.browserMgr.ProxyVirtualGroupMemberStateDAO = data.ProxyDAO, data.ProxyVirtualGroupDAO, data.ProxyVirtualGroupMemberStateDAO
			app.setRuntimeContext(context.Background())
			origin := proxytest.NewOrigin(t)
			app.config.ProxyCheck.SpeedTargetID = "local"
			app.config.ProxyCheck.Targets = []config.ProxyCheckTarget{{ID: "local", Type: "speed", URL: origin.URL, TimeoutMs: 2000}}
			var mu sync.Mutex
			events := map[string][]map[string]interface{}{}
			AttachWeb(app, nil, func(name string, data []any) {
				if payload, ok := firstEventPayload(data); ok {
					mu.Lock()
					defer mu.Unlock()
					events[name] = append(events[name], payload)
				}
			})
			last := func(name string, count int) map[string]interface{} {
				t.Helper()
				proxytest.Eventually(t, name, func() bool { mu.Lock(); defer mu.Unlock(); return len(events[name]) >= count })
				mu.Lock()
				defer mu.Unlock()
				return events[name][count-1]
			}

			nodes := map[string]*proxytest.Upstream{"a": proxytest.OpenSocksOn(t, 0), "b": proxytest.OpenSocksOn(t, 0)}
			address := func(id string) string { return "socks5://" + nodes[id].Address() }
			if err := app.browserMgr.ProxyDAO.ReplaceAll([]BrowserProxy{{ProxyId: "a", ProxyName: "节点甲", ProxyConfig: address("a")}, {ProxyId: "b", ProxyName: "节点乙", ProxyConfig: address("b")}}); err != nil {
				t.Fatal(err)
			}
			if err := app.browserMgr.ProxyVirtualGroupDAO.Upsert(browser.ProxyVirtualGroup{GroupId: "vg", GroupName: "香港组", Strategy: browser.ProxyVirtualGroupStrategySticky, SelectedProxyId: "a", MemberProxyIds: []string{"a", "b"}}); err != nil {
				t.Fatal(err)
			}
			app.invalidateVirtualGroupSnapshot()
			for _, id := range []string{"a", "b"} {
				if result := app.BrowserProxyTestSpeed(id); !result.Ok {
					t.Fatalf("节点 %s 应当能用: %s", id, result.Error)
				}
			}
			bind(profile)
			uses := func(id string) {
				t.Helper()
				app.browserMgr.Mutex.Lock()
				defer app.browserMgr.Mutex.Unlock()
				if now := app.browserMgr.Profiles[profile.ProfileId]; !now.Running || !slices.Contains(now.LastLaunchArgs, "--proxy-server="+address(id)) {
					t.Fatalf("实例应当在用节点 %s，运行中=%v，启动参数 %q", id, now.Running, now.LastLaunchArgs)
				}
			}
			if _, err := app.BrowserInstanceStart(profile.ProfileId); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _, _ = app.BrowserInstanceStop(profile.ProfileId) })
			uses("a")
			pid := profile.Pid

			nodes["a"].Close()
			app.BrowserProxyTestSpeed("a")
			suggestion := last(switchSuggested, 1)
			if suggestion["profileId"] != profile.ProfileId || suggestion["proxyId"] != "a" || suggestion["nextProxyId"] != "b" {
				t.Fatalf("应当提醒把实例从 a 换到 b: %v", suggestion)
			}
			time.Sleep(200 * time.Millisecond)
			uses("a")
			if profile.Pid != pid {
				t.Fatal("测速失败只提醒，不应当重启正在用的浏览器")
			}
			if err := app.BrowserProxySwitchAndRestart(profile.ProfileId, "a"); err != nil {
				t.Fatal(err)
			}
			uses("b")
			if event := last("proxy:virtual-group:failover", 1); event["toProxyId"] != "b" || event["toProxyName"] != "节点乙" {
				t.Fatalf("切换结果不对: %v", event)
			}

			// 全组都坏了：没有可换的，实例留在原来的代理上，不能变成直连。
			nodes["b"].Close()
			app.BrowserProxyTestSpeed("b")
			if suggestion := last(switchSuggested, 2); suggestion["nextProxyId"] != "" {
				t.Fatalf("没有别的节点可换: %v", suggestion)
			}
			if err := app.BrowserProxySwitchAndRestart(profile.ProfileId, "b"); err == nil {
				t.Fatal("没有可换的节点时应当报错")
			}
			uses("b")
			if _, err := app.BrowserInstanceStop(profile.ProfileId); err != nil {
				t.Fatal(err)
			}
			if _, err := app.BrowserInstanceStart(profile.ProfileId); err == nil {
				t.Fatalf("全组都不可用时应当拒绝启动，启动参数 %q", profile.LastLaunchArgs)
			}
			if users := app.profileIDsUsingProxy("b"); len(users) != 0 {
				t.Fatalf("实例停了以后不应当还占着节点: %v", users)
			}
		})
	}
}
