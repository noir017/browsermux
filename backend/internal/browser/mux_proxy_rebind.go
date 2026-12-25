package browser

import (
	"fmt"
	"strings"
)

// proxyRebindNotice 是启动时自动找回节点的提示。配置和原来不同（或不知道原来的配置）时，出口可能已经变了，要如实说。
func proxyRebindNotice(profile *Profile, previousConfig string) string {
	name := strings.TrimSpace(profile.ProxyBindName)
	if previous := normalizeProxyBindValue(previousConfig); previous != "" && previous == normalizeProxyBindValue(profile.ProxyConfig) {
		return fmt.Sprintf("代理绑定已自动重新关联到节点「%s」（原节点 ID 已失效，节点配置和原来相同，出口流量未变）", name)
	}
	return fmt.Sprintf("代理绑定已自动重新关联到节点「%s」（原节点 ID 已失效，按订阅和名称找回）。节点配置和原来不同，出口可能变了，请确认", name)
}
