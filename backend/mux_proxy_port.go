package backend

import (
	"strings"

	"ant-chrome/backend/internal/proxy"
)

func (a *App) checkChainProxyPorts(proxies []BrowserProxy) error {
	configs := make([]string, len(proxies))
	hasChain := false
	for index, item := range proxies {
		configs[index] = item.ProxyConfig
		hasChain = hasChain || proxy.IsChainSocks5Proxy(item.ProxyConfig)
	}
	if !hasChain {
		return nil
	}
	saved := map[string]string{}
	for _, item := range a.getLatestProxies() {
		saved[strings.ToLower(strings.TrimSpace(item.ProxyId))] = strings.TrimSpace(item.ProxyConfig)
	}
	return proxy.CheckChainLocalPorts(
		func(index int) string { return proxies[index].ProxyName },
		configs,
		func(index int) bool {
			return saved[strings.ToLower(strings.TrimSpace(proxies[index].ProxyId))] != strings.TrimSpace(configs[index])
		},
	)
}
