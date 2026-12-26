package backend

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"ant-chrome/backend/internal/logger"
)

// failoverTriggerUser 表示用户点了“切换并重启”：不受冷却和次数限制，原生模式也可以。
const failoverTriggerUser = "user"

// suggestProxySwitch 测速失败只提醒，由用户决定要不要重启正在用的浏览器；只有连接器自己崩溃才自动切换。
// 调用方可能正占着实例锁（启动过程中），所以放到后台做。
func (a *App) suggestProxySwitch(proxyID string, trigger string, cause error) {
	if err := a.startBackgroundTask(func(context.Context) { a.emitProxySwitchSuggestions(proxyID, trigger, cause) }); err != nil {
		logger.New("VirtualGroup").Warn("提醒切换节点失败", logger.F("proxy_id", proxyID), logger.F("error", err.Error()))
	}
}

func (a *App) emitProxySwitchSuggestions(proxyID string, trigger string, cause error) {
	proxies := a.getLatestProxies()
	for _, profileID := range a.profileIDsUsingProxy(proxyID) {
		group, ok := a.virtualGroupBoundToProfile(profileID)
		if !ok || !a.isProfileRunning(profileID) {
			continue
		}
		payload := map[string]interface{}{
			"profileId": profileID, "profileName": a.profileDisplayName(profileID), "groupName": group.GroupName,
			"proxyId": proxyID, "proxyName": a.proxyDisplayName(proxyID), "nextProxyId": "", "nextProxyName": "",
			"error": errorMessage(cause), "trigger": trigger, "at": time.Now().Format(time.RFC3339),
		}
		if next := firstVirtualGroupCandidateExcept(a.pickVirtualGroupStartProxies(group, proxies, profileID).ordered, proxyID); next != nil {
			payload["nextProxyId"], payload["nextProxyName"] = strings.TrimSpace(next.ProxyId), a.proxyDisplayName(next.ProxyId)
		}
		a.emitRuntimeEvent("proxy:virtual-group:switch-suggested", payload)
	}
}

// trackSwitchSuggestion 记住还有效的建议，网页刷新、重新打开后还能看到。
// 什么时候作废要和 frontend/src/mux/proxy/ProxyNotices.tsx 一致。
func (s *muxState) trackSwitchSuggestion(name string, data []any) {
	if len(data) == 0 {
		return
	}
	payload, _ := data[0].(map[string]interface{})
	switch name {
	case "proxy:virtual-group:switch-suggested":
		if payload["nextProxyId"] != "" {
			s.switchSuggestions.Store(payload["profileId"], payload)
		}
	case "proxy:virtual-group:failover", "browser:instance:crashed":
		s.switchSuggestions.Delete(payload["profileId"])
	case "browser:instance:stopped":
		s.switchSuggestions.Delete(data[0])
	case "proxy:virtual-group:health":
		if payload["state"] != "healthy" {
			return
		}
		s.switchSuggestions.Range(func(profileID, suggestion any) bool {
			if suggestion.(map[string]interface{})["proxyId"] == payload["proxyId"] {
				s.switchSuggestions.Delete(profileID)
			}
			return true
		})
	}
}

// BrowserProxySwitchSuggestions 返回等用户决定的“切换并重启”，内容和事件一样。
func (a *App) BrowserProxySwitchSuggestions() []map[string]interface{} {
	list := []map[string]interface{}{}
	a.mux.switchSuggestions.Range(func(_, suggestion any) bool {
		list = append(list, suggestion.(map[string]interface{}))
		return true
	})
	slices.SortFunc(list, func(left, right map[string]interface{}) int {
		return strings.Compare(fmt.Sprint(left["profileId"]), fmt.Sprint(right["profileId"]))
	})
	return list
}

// BrowserProxySwitchDismiss 表示用户这次不切换。
func (a *App) BrowserProxySwitchDismiss(profileId string) {
	a.mux.switchSuggestions.Delete(profileId)
}

// BrowserProxySwitchAndRestart 把实例切到虚拟分组里的其他节点并重启。failedProxyId 是要避开的节点。
func (a *App) BrowserProxySwitchAndRestart(profileId string, failedProxyId string) error {
	if a == nil || a.browserMgr == nil {
		return fmt.Errorf("程序还没有启动完成")
	}
	return a.handleVirtualGroupProxyFailure(strings.TrimSpace(profileId), strings.TrimSpace(failedProxyId), failoverTriggerUser, nil, "")
}

func (a *App) profileDisplayName(profileID string) string {
	a.browserMgr.Mutex.Lock()
	defer a.browserMgr.Mutex.Unlock()
	if profile := a.browserMgr.Profiles[profileID]; profile != nil && strings.TrimSpace(profile.ProfileName) != "" {
		return strings.TrimSpace(profile.ProfileName)
	}
	return profileID
}

func (a *App) proxyDisplayName(proxyID string) string {
	if item, ok := a.browserMgr.GetProxyByID(proxyID); ok && strings.TrimSpace(item.ProxyName) != "" {
		return strings.TrimSpace(item.ProxyName)
	}
	return proxyID
}
