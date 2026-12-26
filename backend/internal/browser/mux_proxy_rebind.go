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

// MissingProxyNotice 说明节点已经不在订阅里；节点正常时返回空。
// 实例绑着这样的节点时，用它标记异常，启动时也显示它。
func MissingProxyNotice(proxy Proxy) string {
	if !proxy.SourceMissing {
		return ""
	}
	since := ""
	if len(proxy.SourceMissingSince) >= len("2006-01-02") {
		since = "（" + proxy.SourceMissingSince[:len("2006-01-02")] + " 起）"
	}
	return fmt.Sprintf("代理节点「%s」已不在订阅里%s，没有自动换成别的节点，仍按原来的配置连接；连不上请重新选择代理", strings.TrimSpace(proxy.ProxyName), since)
}
