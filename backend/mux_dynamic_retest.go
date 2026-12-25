package backend

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"ant-chrome/backend/internal/browser"
)

// 动态代理只用近期测速成功的节点。程序关了一阵再打开，或者两轮测速交接时，结果全都过期，
// 这时当场测几个最近能用的，不用等下一轮。只测上次成功的，一直不通的不浪费时间。

const (
	retestMaxProxies = 5
	// retestTotalLimit 是最多等多久。启动实例时占着实例锁，不能等太久。
	retestTotalLimit = 10 * time.Second
	// retestGrace 是第一个测通以后，再等其他节点多久。
	retestGrace = 2 * time.Second
)

// retestDynamicProxies 返回当场测通的节点；一个都没有时，note 说明测过几个。group 为空表示不是虚拟分组。
func (a *App) retestDynamicProxies(proxies []BrowserProxy, groupName string, group *browser.ProxyVirtualGroup) (alive []BrowserProxy, note string) {
	picked := a.pickProxiesToRetest(proxies, groupName, group)
	if len(picked) == 0 {
		return nil, ""
	}
	type outcome struct {
		proxy  BrowserProxy
		result ProxyTestResult
	}
	results := make(chan outcome, len(picked))
	connector, speed := a.defaultProxyConnectorType(), a.proxySpeedTestConfig()
	for _, item := range picked {
		go func() {
			results <- outcome{item, a.testSharedProxySpeedWithOptions(item.ProxyId, true, proxies, connector, speed)}
		}()
	}
	deadline := time.After(retestTotalLimit)
	for range picked {
		select {
		case <-deadline:
		case item := <-results:
			if item.result.Ok {
				item.proxy.LastLatencyMs, item.proxy.LastTestedAt, item.proxy.LastTestConnectorType = item.result.LatencyMs, item.result.TestedAt, connector
				if len(alive) == 0 {
					deadline = time.After(retestGrace)
				}
				alive = append(alive, item.proxy)
			}
			continue
		}
		break
	}
	sort.SliceStable(alive, func(i, j int) bool { return alive[i].LastLatencyMs < alive[j].LastLatencyMs })
	if len(alive) == 0 {
		note = fmt.Sprintf("刚才当场测了 %d 个最近可用的节点，都不通。", len(picked))
	}
	return alive, note
}

// pickProxiesToRetest 选最近成功过的节点。虚拟分组当前选中的和偏好的排在前面，免得测别的节点把它换掉。
func (a *App) pickProxiesToRetest(proxies []BrowserProxy, groupName string, group *browser.ProxyVirtualGroup) []BrowserProxy {
	members := map[string]bool{}
	first := ""
	var states map[string]browser.ProxyVirtualGroupMemberState
	if group != nil {
		groupName = ""
		states = a.virtualGroupMemberStates(group.GroupId)
		for _, member := range browser.ExpandProxyVirtualGroup(*group, proxies) {
			members[strings.ToLower(strings.TrimSpace(member.ProxyId))] = true
		}
		if first = strings.TrimSpace(group.PreferredProxyId); first == "" {
			first = strings.TrimSpace(group.SelectedProxyId)
		}
	}
	picked := []BrowserProxy{}
	for _, item := range proxies {
		key := strings.ToLower(strings.TrimSpace(item.ProxyId))
		if key == "" || !item.LastTestOk || isDirectProxy(item.ProxyConfig) || strings.TrimSpace(item.ProxyConfig) == "" {
			continue
		}
		if group != nil && (!members[key] || a.memberStateDegraded(key, states)) {
			continue
		}
		if groupName != "" && !strings.EqualFold(strings.TrimSpace(item.GroupName), groupName) {
			continue
		}
		picked = append(picked, item)
	}
	rank := func(item BrowserProxy) int64 {
		if first != "" && strings.EqualFold(strings.TrimSpace(item.ProxyId), first) {
			return 1 << 62
		}
		return parseProxyTimestampMs(item.LastTestedAt)
	}
	sort.SliceStable(picked, func(i, j int) bool { return rank(picked[i]) > rank(picked[j]) })
	if len(picked) > retestMaxProxies {
		picked = picked[:retestMaxProxies]
	}
	return picked
}
