package backend

import "testing"

// “切换并重启”的按钮在刷新网页、重新打开后还要在，不再适用时要消失。
func TestSwitchSuggestionsOutliveThePage(t *testing.T) {
	app := &App{}
	suggest := func(profileID, next string) {
		app.mux.publishEvent("proxy:virtual-group:switch-suggested", []any{map[string]interface{}{"profileId": profileID, "proxyId": "bad", "nextProxyId": next}})
	}
	waiting := func(want ...string) {
		t.Helper()
		list := app.BrowserProxySwitchSuggestions()
		if len(list) != len(want) {
			t.Fatalf("还有 %v，应为 %v", list, want)
		}
		for i, id := range want {
			if list[i]["profileId"] != id {
				t.Errorf("还有 %v，应为 %v", list, want)
			}
		}
	}
	waiting()
	suggest("nowhere", "") // 没有别的节点可以换，没有按钮
	waiting()

	for name, resolve := range map[string]func(){
		"用户说不切换": func() { app.BrowserProxySwitchDismiss("p1") },
		"已经切换": func() {
			app.mux.publishEvent("proxy:virtual-group:failover", []any{map[string]interface{}{"profileId": "p1"}})
		},
		"实例停了": func() { app.mux.publishEvent("browser:instance:stopped", []any{"p1"}) },
		"实例崩溃": func() {
			app.mux.publishEvent("browser:instance:crashed", []any{map[string]interface{}{"profileId": "p1"}})
		},
	} {
		t.Run(name, func(t *testing.T) {
			suggest("p1", "good")
			suggest("p2", "good")
			waiting("p1", "p2")
			resolve()
			waiting("p2")
		})
	}
	suggest("p1", "good")
	app.mux.publishEvent("proxy:virtual-group:health", []any{map[string]interface{}{"proxyId": "bad", "state": "degraded"}})
	waiting("p1", "p2")
	app.mux.publishEvent("proxy:virtual-group:health", []any{map[string]interface{}{"proxyId": "bad", "state": "healthy"}})
	waiting()
}
