package launchcode

import (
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
		if status, reason := checkRequestSource(r); reason != "" {
			writeJSON(w, status, map[string]interface{}{"ok": false, "error": reason})
			return
		}
		next.ServeHTTP(w, r)
	})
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
