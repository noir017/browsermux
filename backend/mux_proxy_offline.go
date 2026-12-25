package backend

import (
	"net/http"
	"strings"
	"sync"
	"time"

	"ant-chrome/backend/internal/browser"
	"ant-chrome/backend/internal/logger"
	"ant-chrome/backend/internal/proxy"
)

// 测速失败有两种可能：节点坏了，或者本机没有网络。后一种不能算到节点头上，否则断网几分钟，全组都会被停用。
//
// 直连测速地址不通时先不下结论（有些测速地址本来就要经代理才能打开）：
// 近期有别的节点测通，说明网络正常，照常算失败；否则暂存，之后有节点测通再补记，一直没有就丢掉。

const (
	proxySuccessWindow   = 45 * time.Second
	heldProbeMaxAge      = 2 * time.Minute
	directCheckTimeout   = 5 * time.Second
	directCheckCacheTime = 10 * time.Second
)

type probeNetwork struct {
	mu          sync.Mutex
	lastSuccess time.Time
	held        []heldProbe

	directMu      sync.Mutex
	directAt      time.Time
	directReached bool
}

type heldProbe struct {
	at     time.Time
	result ProxyTestResult
}

// holdProbeFailure 判断失败是不是本机没网引起的。返回 true 时结果已暂存，调用方不要保存，也不要计入节点状态。
func (a *App) holdProbeFailure(result *ProxyTestResult, cfg *proxy.SpeedTestConfig) bool {
	network := &a.mux.network
	if result.Ok {
		if result.Engine != "direct" {
			a.commitHeldProbes()
		}
		return false
	}
	if network.reachesDirectly(cfg) {
		return false
	}
	network.mu.Lock()
	defer network.mu.Unlock()
	if time.Since(network.lastSuccess) < proxySuccessWindow {
		return false
	}
	network.held = append(network.held, heldProbe{at: time.Now(), result: *result})
	result.offline = true
	result.Error = "直连测速地址也不通，可能是本机没有网络，没有算作节点故障（" + result.Error + "）"
	return true
}

// commitHeldProbes 有节点测通了，说明刚才网络是好的，把暂存的失败补记上。
func (a *App) commitHeldProbes() {
	network := &a.mux.network
	network.mu.Lock()
	network.lastSuccess = time.Now()
	held := network.held
	network.held = nil
	network.mu.Unlock()
	for _, item := range held {
		if time.Since(item.at) > heldProbeMaxAge {
			continue
		}
		if err := a.persistProxySpeedResult(item.result); err != nil {
			logger.New("SpeedTest").Warn("测速结果保存失败", logger.F("proxy_id", item.result.ProxyId), logger.F("error", err.Error()))
		}
		a.recordVirtualGroupMemberProbe(item.result.ProxyId, browser.MemberProbeOutcome{
			LatencyMs: item.result.LatencyMs, Error: item.result.Error, Engine: item.result.Engine,
			ConnectorType: item.result.connectorType, At: item.at,
		})
	}
}

// reachesDirectly 不经代理访问测速地址，有任何应答就算本机有网。并发的失败共用一次检查。
func (n *probeNetwork) reachesDirectly(cfg *proxy.SpeedTestConfig) bool {
	n.directMu.Lock()
	defer n.directMu.Unlock()
	if time.Since(n.directAt) < directCheckCacheTime {
		return n.directReached
	}
	urls := []string{proxy.DefaultSpeedTestURL}
	if cfg != nil && len(cfg.URLs) > 0 {
		urls = cfg.URLs
	}
	transport := &http.Transport{DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: directCheckTimeout, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	n.directReached = false
	for _, url := range urls {
		resp, err := client.Get(strings.TrimSpace(url))
		if err == nil {
			_ = resp.Body.Close()
			n.directReached = true
			break
		}
	}
	n.directAt = time.Now()
	return n.directReached
}
