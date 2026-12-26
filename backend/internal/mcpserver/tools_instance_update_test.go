package mcpserver

import (
	"reflect"
	"testing"

	"ant-chrome/backend/internal/browser"
)

// 工具里没有的字段，客户端没法填，更新后要保持原样；工具里有的字段仍是整体替换。
func TestInstanceUpdateKeepsFieldsNotExposed(t *testing.T) {
	provider := &fakeProvider{profiles: []browser.Profile{{
		ProfileId:          "p1",
		ProfileName:        "旧名",
		RestoreLastSession: browser.RestoreLastSessionEnabled,
		FingerprintArgs:    []string{"--fingerprint=1"},
		LaunchArgs:         []string{"--lang=zh-CN"},
		ProxyMode:          browser.ProxyModeFixed,
		ProxyId:            "proxy-1",
		ProxyConfig:        "socks5://127.0.0.1:1080",
		Tags:               []string{"旧标签"},
	}}}
	session := newTestClient(t, provider)
	result := callTool(t, session, "ant_instance_update", map[string]any{
		"selector": map[string]any{"profileId": "p1"},
		"config":   map[string]any{"profileName": "新名", "proxyId": "proxy-2"},
	})
	if result.IsError {
		t.Fatalf("更新失败: %v", result.Content)
	}
	want := browser.ProfileInput{
		ProfileName:        "新名",
		RestoreLastSession: browser.RestoreLastSessionEnabled,
		FingerprintArgs:    []string{"--fingerprint=1"},
		LaunchArgs:         []string{"--lang=zh-CN"},
		ProxyId:            "proxy-2",
	}
	if !reflect.DeepEqual(provider.lastUpdate, want) {
		t.Errorf("传下去的配置\n得到 %+v\n应为 %+v", provider.lastUpdate, want)
	}
}

// 动态代理、本地代理在工具里表达不出来：没有另选代理节点时保持原样，另选了才改成固定代理。
func TestInstanceUpdateKeepsProxyMode(t *testing.T) {
	dynamic := browser.Profile{ProfileId: "p1", ProxyMode: browser.ProxyModeDynamic, ProxyGroupName: "mobile"}
	local := browser.Profile{ProfileId: "p1", ProxyMode: browser.ProxyModeLocal, ProxyConfig: "http://127.0.0.1:8080"}
	custom := browser.Profile{ProfileId: "p1", ProxyMode: browser.ProxyModeFixed, ProxyConfig: "http://127.0.0.1:8080"}
	fixed := browser.Profile{ProfileId: "p1", ProxyMode: browser.ProxyModeFixed, ProxyId: "proxy-1", ProxyConfig: "http://127.0.0.1:8080"}
	type proxyInput struct{ Mode, ID, Config, Group string }
	cases := []struct {
		name    string
		profile browser.Profile
		proxyID string
		want    proxyInput
	}{
		{"动态代理，没给节点", dynamic, "", proxyInput{Mode: browser.ProxyModeDynamic, Group: "mobile"}},
		{"动态代理，改选节点", dynamic, "proxy-2", proxyInput{ID: "proxy-2"}},
		{"本地代理，没给节点", local, "", proxyInput{Mode: browser.ProxyModeLocal, Config: "http://127.0.0.1:8080"}},
		{"本地代理，改选节点", local, "proxy-2", proxyInput{ID: "proxy-2"}},
		{"固定代理只有地址，没给节点", custom, "", proxyInput{Mode: browser.ProxyModeFixed, Config: "http://127.0.0.1:8080"}},
		// 原来绑了节点却没给：不替用户决定，交给下层报错。
		{"固定代理，没给节点", fixed, "", proxyInput{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			provider := &fakeProvider{profiles: []browser.Profile{tc.profile}}
			session := newTestClient(t, provider)
			config := map[string]any{"profileName": "新名"}
			if tc.proxyID != "" {
				config["proxyId"] = tc.proxyID
			}
			callTool(t, session, "ant_instance_update", map[string]any{
				"selector": map[string]any{"profileId": "p1"}, "config": config,
			})
			in := provider.lastUpdate
			if got := (proxyInput{in.ProxyMode, in.ProxyId, in.ProxyConfig, in.ProxyGroupName}); got != tc.want {
				t.Errorf("得到 %+v，应为 %+v", got, tc.want)
			}
		})
	}
}
