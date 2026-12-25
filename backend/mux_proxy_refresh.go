package backend

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"ant-chrome/backend/internal/browser"
	"ant-chrome/backend/internal/logger"
	"ant-chrome/backend/internal/proxy"
)

// 这些字段决定连到哪个节点。很多订阅所有节点共用同一个域名和端口，只看地址分不出来。
var proxyNodeRouteFields = []string{"type", "server", "port", "sni", "servername", "ws-opts", "h2-opts", "http-opts", "grpc-opts", "xhttp-opts", "reality-opts", "obfs-password"}

var proxyNodeCredentialFields = []string{"uuid", "username", "password", "auth", "auth-str", "auth_str", "token", "psk"}

func proxyNodeFields(configText string) map[string]interface{} {
	parsed, ok := parseClashPayload(configText)
	if !ok {
		return nil
	}
	list, ok := parsed.([]interface{})
	if !ok || len(list) != 1 {
		return nil
	}
	return toStringMap(list[0])
}

func pickProxyNodeFields(fields map[string]interface{}, names ...[]string) string {
	picked := map[string]interface{}{}
	for _, group := range names {
		for _, name := range group {
			if value, ok := fields[name]; ok && value != nil && value != "" {
				picked[name] = normalizeYAMLValue(value)
			}
		}
	}
	data, err := json.Marshal(picked)
	if err != nil {
		return ""
	}
	return string(data)
}

// proxyNodeIdentity 相同才算同一个节点改了名。
func proxyNodeIdentity(configText string) string {
	fields := proxyNodeFields(configText)
	if strings.TrimSpace(getMapString(fields, "server")) == "" || strings.TrimSpace(getMapString(fields, "type")) == "" {
		return ""
	}
	return pickProxyNodeFields(fields, proxyNodeRouteFields, proxyNodeCredentialFields)
}

// matchRenamedProxyNodes 把改了名的节点对上：旧行下标 → 新节点下标。有多个对得上时分不清是哪个，都不配。
func matchRenamedProxyNodes(oldRows []int, oldConfig func(int) string, fresh []int, freshConfig func(int) string) map[int]int {
	group := func(indexes []int, config func(int) string) map[string][]int {
		groups := map[string][]int{}
		for _, index := range indexes {
			if identity := proxyNodeIdentity(config(index)); identity != "" {
				groups[identity] = append(groups[identity], index)
			}
		}
		return groups
	}
	candidates := group(fresh, freshConfig)
	matched := map[int]int{}
	for identity, rows := range group(oldRows, oldConfig) {
		if nodes := candidates[identity]; len(rows) == 1 && len(nodes) == 1 {
			matched[rows[0]] = nodes[0]
		}
	}
	return matched
}

// sourceLogID 是写进日志的订阅标识。没有 ID 的订阅用地址代替，地址里通常有令牌，只记主机名。
func sourceLogID(id string) string {
	if strings.Contains(id, "://") {
		return proxy.SubscriptionHost(id)
	}
	return id
}

func findProxySourceMeta(pool []BrowserProxy, key string) (proxySourceMeta, bool) {
	for _, meta := range collectProxySourceMetas(pool) {
		if proxySourceMetaKey(meta) == key {
			return meta, true
		}
	}
	return proxySourceMeta{}, false
}

type proxyBoundProfile struct{ name, proxyID string }

// proxyBoundProfiles 列出固定绑定了代理的实例，按名称排序。
func (a *App) proxyBoundProfiles() []proxyBoundProfile {
	if a == nil || a.browserMgr == nil {
		return nil
	}
	a.browserMgr.Mutex.Lock()
	defer a.browserMgr.Mutex.Unlock()
	bound := make([]proxyBoundProfile, 0, len(a.browserMgr.Profiles))
	for _, profile := range a.browserMgr.Profiles {
		if profile == nil || browser.NormalizeProxyMode(profile.ProxyMode) != browser.ProxyModeFixed || strings.TrimSpace(profile.ProxyId) == "" {
			continue
		}
		name := strings.TrimSpace(profile.ProfileName)
		if name == "" {
			name = profile.ProfileId
		}
		bound = append(bound, proxyBoundProfile{name: name, proxyID: strings.ToLower(strings.TrimSpace(profile.ProxyId))})
	}
	sort.Slice(bound, func(i, j int) bool { return bound[i].name < bound[j].name })
	return bound
}

// proxyBoundIDs 是不能换成别的节点的代理。回收站里的实例也算，恢复以后还要用原来的节点。
func (a *App) proxyBoundIDs(profiles []proxyBoundProfile) map[string]string {
	ids := make(map[string]string, len(profiles))
	for _, profile := range profiles {
		ids[profile.proxyID] = profile.name
	}
	if a.browserMgr == nil || a.browserMgr.ProfileDAO == nil {
		return ids
	}
	deleted, err := a.browserMgr.ProfileDAO.ListDeleted()
	if err != nil {
		logger.New("ProxySource").Warn("读取回收站失败，其中实例绑定的节点可能被同国家的节点顶替", logger.F("error", err.Error()))
	}
	for _, profile := range deleted {
		if id := strings.ToLower(strings.TrimSpace(profile.ProxyId)); id != "" {
			ids[id] = profile.ProfileName
		}
	}
	return ids
}

// proxyRefreshNotices 对比刷新前后，说清楚哪个实例的节点没了、哪个从哪换到了哪。
func proxyRefreshNotices(profiles []proxyBoundProfile, before, after []BrowserProxy) []string {
	index := func(pool []BrowserProxy) map[string]BrowserProxy {
		rows := make(map[string]BrowserProxy, len(pool))
		for _, row := range pool {
			rows[strings.ToLower(strings.TrimSpace(row.ProxyId))] = row
		}
		return rows
	}
	oldRows, newRows := index(before), index(after)
	notices := []string{}
	for _, profile := range profiles {
		old, hadOld := oldRows[profile.proxyID]
		now, hasNew := newRows[profile.proxyID]
		if !hadOld || !hasNew {
			continue
		}
		if now.SourceMissing {
			if !old.SourceMissing {
				notices = append(notices, fmt.Sprintf("「%s」：节点「%s」已不在订阅里，没有换成别的节点，仍按原来的配置连接；连不上请重新选择代理", profile.name, now.ProxyName))
			}
			continue
		}
		if change := describeProxyNodeChange(old, now); change != "" {
			notices = append(notices, fmt.Sprintf("「%s」：%s → %s（%s）", profile.name, old.ProxyName, now.ProxyName, change))
		}
	}
	return notices
}

func describeProxyNodeChange(old, now BrowserProxy) string {
	oldFields, newFields := proxyNodeFields(old.ProxyConfig), proxyNodeFields(now.ProxyConfig)
	address := func(fields map[string]interface{}) string {
		return fmt.Sprintf("%v:%v", fields["server"], fields["port"])
	}
	switch {
	case address(oldFields) != address(newFields):
		return fmt.Sprintf("服务器 %s → %s", address(oldFields), address(newFields))
	case pickProxyNodeFields(oldFields, proxyNodeRouteFields) != pickProxyNodeFields(newFields, proxyNodeRouteFields):
		return "服务器地址相同，连接参数变了"
	case strings.TrimSpace(old.ProxyName) != strings.TrimSpace(now.ProxyName):
		return "同一个节点改了名字"
	}
	return ""
}
