package launchcode

import (
	"net/http"
	"strings"
	"testing"

	"ant-chrome/backend/internal/browser"
)

// newGuardFixture 是默认配置的服务：没有开启 API Key，shop-a 没有运行，统一入口指向 bound。
func newGuardFixture(t *testing.T) *cdpProfileFixture {
	t.Helper()
	fx := newCDPProfileFixture(t,
		&browser.Profile{ProfileId: "p-0", ProfileName: "bound", Running: true},
		&browser.Profile{ProfileId: "p-1", ProfileName: "shop-a"},
	)
	fx.server.SetAPIAuthConfig(APIAuthConfig{})
	fx.server.SetActiveProfile(&browser.Profile{ProfileId: "p-0", DebugPort: fx.starter.debugPort, DebugReady: true})
	return fx
}

type guardCase struct {
	name, method, path, body string
	header                   map[string]string
	want                     int
}

func (c guardCase) run(t *testing.T, fx *cdpProfileFixture) {
	t.Helper()
	req, err := http.NewRequest(c.method, fx.front.URL+c.path, strings.NewReader(c.body))
	if err != nil {
		t.Fatal(err)
	}
	for key, value := range c.header {
		if key == "Host" {
			req.Host = value
			continue
		}
		req.Header.Set(key, value)
	}
	if status := doJSON(t, req, nil); status != c.want {
		t.Errorf("%s %s %v: status = %d, want %d", c.method, c.path, c.header, status, c.want)
	}
}

const (
	guardLaunchBody = `{"profileId":"p-1","launchArgs":["--from-web-page"]}`
	jsonType        = "application/json"
)

// 网页能发出的请求都要拒绝，而且不能启动浏览器。
func TestGuardRejectsRequestsFromWebPages(t *testing.T) {
	cases := []guardCase{
		{name: "自动提交的表单", method: http.MethodPost, path: "/api/launch", body: guardLaunchBody,
			header: map[string]string{"Origin": "https://evil.example", "Content-Type": "text/plain", "Sec-Fetch-Site": "cross-site"}, want: http.StatusForbidden},
		{name: "较老内核没有 Sec-Fetch-Site", method: http.MethodPost, path: "/api/launch", body: guardLaunchBody,
			header: map[string]string{"Origin": "https://evil.example", "Content-Type": "text/plain"}, want: http.StatusForbidden},
		{name: "沙盒 iframe", method: http.MethodPost, path: "/api/launch", body: guardLaunchBody,
			header: map[string]string{"Origin": "null", "Content-Type": "text/plain"}, want: http.StatusForbidden},
		{name: "插件或本地协议", method: http.MethodPost, path: "/api/launch", body: guardLaunchBody,
			header: map[string]string{"Origin": "chrome-extension://localhost", "Content-Type": jsonType}, want: http.StatusForbidden},
		{name: "主机名以本机地址开头", method: http.MethodPost, path: "/api/launch", body: guardLaunchBody,
			header: map[string]string{"Origin": "http://127.0.0.1.evil.example", "Content-Type": jsonType}, want: http.StatusForbidden},
		{name: "新建实例", method: http.MethodPost, path: "/api/profiles", body: `{"profile":{"profileName":"x"},"autoLaunch":true}`,
			header: map[string]string{"Origin": "https://evil.example", "Content-Type": "text/plain"}, want: http.StatusForbidden},
		{name: "图片", method: http.MethodGet, path: "/api/launch/CODE",
			header: map[string]string{"Sec-Fetch-Site": "cross-site", "Sec-Fetch-Mode": "no-cors"}, want: http.StatusForbidden},
		{name: "本机其他端口上的网页", method: http.MethodGet, path: "/api/launch/CODE",
			header: map[string]string{"Sec-Fetch-Site": "same-site"}, want: http.StatusForbidden},
		{name: "实例入口会拉起浏览器", method: http.MethodGet, path: "/cdp/shop-a/json/version",
			header: map[string]string{"Sec-Fetch-Site": "cross-site"}, want: http.StatusForbidden},
		{name: "统一入口", method: http.MethodPut, path: "/json/new?about:blank",
			header: map[string]string{"Origin": "https://evil.example"}, want: http.StatusForbidden},
		{name: "正文不是 JSON", method: http.MethodPost, path: "/api/launch", body: guardLaunchBody,
			header: map[string]string{"Content-Type": "text/plain"}, want: http.StatusUnsupportedMediaType},
		{name: "正文没有类型", method: http.MethodPost, path: "/api/launch", body: guardLaunchBody, want: http.StatusUnsupportedMediaType},
		{name: "表单类型", method: http.MethodPut, path: "/api/profiles/p-1", body: guardLaunchBody,
			header: map[string]string{"Content-Type": "application/x-www-form-urlencoded"}, want: http.StatusUnsupportedMediaType},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx := newGuardFixture(t)
			tc.run(t, fx)
			if n := fx.starter.starts.Load(); n != 0 {
				t.Errorf("被拒绝的请求启动了浏览器 %d 次", n)
			}
		})
	}
}

func TestGuardRejectsWebSocketFromWebPages(t *testing.T) {
	fx := newGuardFixture(t)
	for _, path := range []string{"/devtools/browser/b-1", "/cdp/p-0/devtools/browser/b-1"} {
		wsURL := "ws" + strings.TrimPrefix(fx.front.URL, "http") + path
		if status := dialWS(t, wsURL, http.Header{"Origin": {"https://evil.example"}}); status != http.StatusForbidden {
			t.Errorf("%s: status = %d, want 403", path, status)
		}
		if status := dialWS(t, wsURL, nil); status != http.StatusSwitchingProtocols {
			t.Errorf("%s without Origin: status = %d, want 101", path, status)
		}
	}
}

// 没有开启 API Key 时，本机的命令行工具、脚本和 Playwright 照常可用。
func TestGuardAllowsLocalClients(t *testing.T) {
	cases := []guardCase{
		{name: "curl 查询", method: http.MethodGet, path: "/api/launch/logs", want: http.StatusOK},
		{name: "curl 启动", method: http.MethodPost, path: "/api/launch", body: guardLaunchBody,
			header: map[string]string{"Content-Type": jsonType}, want: http.StatusOK},
		{name: "带字符集", method: http.MethodPost, path: "/api/launch", body: guardLaunchBody,
			header: map[string]string{"Content-Type": "application/json; charset=utf-8"}, want: http.StatusOK},
		// 没有正文就不要求类型；这里没有注入停止能力，503 说明请求已经到达处理函数。
		{name: "没有正文的 POST", method: http.MethodPost, path: "/api/profiles/p-0/stop", want: http.StatusServiceUnavailable},
		{name: "没有正文的 DELETE", method: http.MethodDelete, path: "/api/profiles/missing", want: http.StatusNotFound},
		{name: "Playwright 接管统一入口", method: http.MethodGet, path: "/json/version/", want: http.StatusOK},
		{name: "Playwright 接管指定实例", method: http.MethodGet, path: "/cdp/shop-a/json/version/", want: http.StatusOK},
		{name: "在地址栏打开", method: http.MethodGet, path: "/json/list",
			header: map[string]string{"Sec-Fetch-Site": "none", "Sec-Fetch-Mode": "navigate"}, want: http.StatusOK},
		{name: "调试页面自己的请求", method: http.MethodGet, path: "/json/list",
			header: map[string]string{"Sec-Fetch-Site": "same-origin", "Origin": "http://127.0.0.1:19876"}, want: http.StatusOK},
		{name: "本机程序带了 Origin", method: http.MethodGet, path: "/json/list",
			header: map[string]string{"Origin": "http://localhost:3000"}, want: http.StatusOK},
		{name: "IPv6 本机地址", method: http.MethodGet, path: "/json/list",
			header: map[string]string{"Origin": "http://[::1]:19876"}, want: http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) { tc.run(t, newGuardFixture(t)) })
	}
}

// DNS rebinding：攻击者把自己的域名解析到 127.0.0.1，网页就成了同源，只有 Host 会露馅。
func TestGuardRejectsUnknownHostOnEveryPath(t *testing.T) {
	for _, path := range []string{"/api/launch/logs", "/api/launch/CODE", "/cdp/shop-a/json/list", "/json/list", "/mcp"} {
		for _, host := range []string{"evil.example", "evil.example:19876", "127.0.0.1.evil.example", "10.0.0.31:19877"} {
			t.Run(path+" "+host, func(t *testing.T) {
				fx := newGuardFixture(t)
				guardCase{method: http.MethodGet, path: path,
					header: map[string]string{"Host": host, "Sec-Fetch-Site": "same-origin"}, want: http.StatusForbidden}.run(t, fx)
				if n := fx.starter.starts.Load(); n != 0 {
					t.Errorf("被拒绝的请求启动了浏览器 %d 次", n)
				}
			})
		}
	}
}

func TestGuardAllowsLoopbackHost(t *testing.T) {
	for _, host := range []string{"localhost:19876", "LOCALHOST", "127.0.0.1", "[::1]:19876"} {
		for _, path := range []string{"/api/launch/logs", "/cdp/shop-a/json/list", "/json/list"} {
			guardCase{method: http.MethodGet, path: path, header: map[string]string{"Host": host}, want: http.StatusOK}.run(t, newGuardFixture(t))
		}
	}
}

// 经转发访问时把对外地址列入白名单，所有接口都可用；没列出的地址仍然拒绝。
func TestGuardAllowedHostsCoverEveryPath(t *testing.T) {
	for _, path := range []string{"/api/launch/logs", "/cdp/shop-a/json/list", "/json/list"} {
		for host, want := range map[string]int{
			"10.0.0.31:19877": http.StatusOK, "Browser.Example": http.StatusOK, "localhost": http.StatusOK,
			"10.0.0.32:19877": http.StatusForbidden, "browser.example.evil.example": http.StatusForbidden,
		} {
			fx := newGuardFixture(t)
			fx.server.SetAllowedHosts([]string{"10.0.0.31", " browser.example:19877 ", ""})
			guardCase{method: http.MethodGet, path: path, header: map[string]string{"Host": host}, want: want}.run(t, fx)
		}
	}
	// 从转发地址打开的调试页面，Origin 就是这个地址；别的网站仍然拒绝。
	for origin, want := range map[string]int{"http://10.0.0.31:19877": http.StatusOK, "https://evil.example": http.StatusForbidden} {
		fx := newGuardFixture(t)
		fx.server.SetAllowedHosts([]string{"10.0.0.31"})
		guardCase{method: http.MethodGet, path: "/json/list", header: map[string]string{"Host": "10.0.0.31:19877", "Origin": origin}, want: want}.run(t, fx)
	}
}

// 写了开启鉴权却没填 Key，多半是漏了配置。不能当成没开，要全部拒绝并说明原因。
func TestGuardRejectsEverythingWhenAuthHasNoKey(t *testing.T) {
	for _, path := range []string{"/api/health", "/api/launch/logs", "/cdp/shop-a/json/version", "/json/version", "/mcp"} {
		for _, key := range []string{"", "guess"} {
			fx := newGuardFixture(t)
			fx.server.SetMCPHandler("/mcp", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusOK, nil) }))
			fx.front.Config.Handler = NewTestHandler(fx.server)
			fx.server.SetAPIAuthConfig(APIAuthConfig{Enabled: true, APIKey: "  "})
			var body map[string]interface{}
			if status := getJSON(t, fx.front.URL+path, keyHeader(key), &body); status != http.StatusServiceUnavailable {
				t.Errorf("%s key=%q: status = %d, want 503", path, key, status)
			}
			if reason, _ := body["error"].(string); !strings.Contains(reason, "api_key") {
				t.Errorf("%s: error = %q, 应说明缺少 api_key", path, reason)
			}
			if n := fx.starter.starts.Load(); n != 0 {
				t.Errorf("%s: 启动了浏览器 %d 次", path, n)
			}
		}
	}
	fx := newGuardFixture(t)
	fx.server.SetAPIAuthConfig(APIAuthConfig{Enabled: true})
	if status := dialWS(t, "ws"+strings.TrimPrefix(fx.front.URL, "http")+"/devtools/browser/b-1", nil); status != http.StatusServiceUnavailable {
		t.Errorf("WebSocket: status = %d, want 503", status)
	}
}
