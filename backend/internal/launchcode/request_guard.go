package launchcode

import (
	"fmt"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
)

// 请求防护，在所有路径前面统一检查，不管有没有开启 API Key。
//
// 服务只监听回环地址，但本机浏览器里打开的任何网页都能向它发请求，而接口可以带任意
// 启动参数启动浏览器，CDP 入口可以控制浏览器，所以网页发来的请求一律拒绝。
// 命令行工具、脚本和 Playwright 不带 Origin、Sec-Fetch-Site，不受影响。
func (s *LaunchServer) requestGuardMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		status, reason := s.checkRequestHost(r)
		if reason == "" {
			status, reason = checkRequestSource(r)
		}
		// 要求鉴权却没有 Key，多半是漏填了配置。按没开处理会把接口完全放开，所以全部拒绝。
		if auth := s.apiAuthConfig(); reason == "" && auth.Requested() && !auth.Configured() {
			status, reason = http.StatusServiceUnavailable, "launch_server.auth is enabled but api_key is empty: set api_key in config.yaml, or set auth.enabled to false"
		}
		if reason != "" {
			writeJSON(w, status, map[string]interface{}{"ok": false, "error": reason})
			return
		}
		next.ServeHTTP(w, r)
	})
}

// checkRequestHost 防 DNS rebinding：攻击者把自己的域名解析到 127.0.0.1 后，他的网页对
// 浏览器来说就是同源的，能读写全部接口，只有 Host 仍是他的域名。
//
// 应用放在转发之后（容器 relay、ssh -R）时，请求也从回环地址进来，Host 是对外地址，
// 要用 SetAllowedHosts 列出来才放行。
func (s *LaunchServer) checkRequestHost(r *http.Request) (status int, reason string) {
	localAddr, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if !ok || localAddr == nil || !isLoopbackHost(localAddr.String()) || isLoopbackHost(r.Host) {
		return http.StatusOK, ""
	}
	if allowed := s.allowedHosts.Load(); allowed != nil {
		if _, ok := (*allowed)[hostnameOf(r.Host)]; ok {
			return http.StatusOK, ""
		}
	}
	return http.StatusForbidden, fmt.Sprintf("forbidden: invalid Host header %q; to allow access through this address, add it to mcp.allowed_hosts in config.yaml", r.Host)
}

// SetAllowedHosts 设置除本机地址外允许的 Host 主机名，端口不参与比对：
// 转发的对外端口与实际监听端口本来就不同。
func (s *LaunchServer) SetAllowedHosts(hosts []string) {
	allowed := make(map[string]struct{}, len(hosts))
	for _, host := range hosts {
		if name := hostnameOf(host); name != "" {
			allowed[name] = struct{}{}
		}
	}
	s.allowedHosts.Store(&allowed)
}

// checkRequestSource 判断请求是不是网页发来的，允许时返回空原因。
func checkRequestSource(r *http.Request) (status int, reason string) {
	const fromWebPage = "forbidden: requests from web pages are not allowed"
	// 图片、链接等 GET 请求不带 Origin，只能靠 Sec-Fetch-Site 识别。在地址栏打开时它是 none。
	switch r.Header.Get("Sec-Fetch-Site") {
	case "cross-site", "same-site":
		return http.StatusForbidden, fromWebPage
	}
	if origin := r.Header.Get("Origin"); origin != "" && !originAllowed(origin, r.Host) {
		return http.StatusForbidden, fromWebPage
	}
	// 网页不经过预检就能发送的正文类型里没有 JSON。
	if r.ContentLength != 0 && r.Method != http.MethodGet && r.Method != http.MethodHead {
		if kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); kind != "application/json" {
			return http.StatusUnsupportedMediaType, "Content-Type must be application/json"
		}
	}
	return http.StatusOK, ""
}

// originAllowed 只接受本机地址，以及与请求地址相同的主机（经转发访问时打开的调试页面）。
func originAllowed(origin, requestHost string) bool {
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return false
	}
	return isLoopbackHost(u.Host) || hostnameOf(u.Host) == hostnameOf(requestHost)
}

// hostnameOf 从 "host"、"host:port"、"[v6]"、"[v6]:port" 里取出小写主机名。
func hostnameOf(value string) string {
	value = strings.TrimSpace(value)
	if host, _, err := net.SplitHostPort(value); err == nil {
		value = host
	}
	return strings.ToLower(strings.Trim(value, "[]"))
}

// isLoopbackHost 判断是不是 localhost 或回环 IP。
func isLoopbackHost(value string) bool {
	host := hostnameOf(value)
	if host == "localhost" {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.IsLoopback()
}
