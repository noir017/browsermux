package proxy

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"ant-chrome/backend/internal/config"
)

// portalProxy 是一个不管访问什么都返回同样内容的代理。
func portalProxy(t *testing.T, status int, contentType, body string) []config.BrowserProxy {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", contentType)
		w.WriteHeader(status)
		if status != http.StatusNoContent {
			_, _ = io.WriteString(w, body)
		}
	}))
	t.Cleanup(server.Close)
	return []config.BrowserProxy{{ProxyId: "p", ProxyConfig: server.URL}}
}

func TestMuxPortalPageIsNotAWorkingProxy(t *testing.T) {
	speed := &SpeedTestConfig{Timeout: 2 * time.Second, TCPTimeout: 2 * time.Second}
	custom := &SpeedTestConfig{Timeout: 2 * time.Second, TCPTimeout: 2 * time.Second, URLs: []string{"http://status.example.com/ping"}}
	cases := []struct {
		name    string
		proxies []config.BrowserProxy
		ok      bool
	}{
		{"登录页", portalProxy(t, 200, "text/html", "<title>Login</title>"), false},
		{"欠费提示", portalProxy(t, 200, "application/json", `{"code":402,"message":"余额不足"}`), false},
		{"正常", portalProxy(t, 204, "", ""), true},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			result := SpeedTestWithConnector("p", item.proxies, nil, nil, nil, nil, config.BrowserConnectorXray, speed)
			if result.Ok != item.ok || !item.ok && !strings.Contains(result.Error, "204") {
				t.Errorf("测速: %+v", result)
			}
			page := ProbeBrowserPageConnectivityWithConnector("p", item.proxies, nil, nil, nil, nil, config.BrowserConnectorXray, &BrowserPageProbeConfig{Timeout: 2 * time.Second, Concurrency: 2})
			if page.Ok != item.ok {
				t.Errorf("并发探测: %+v", page)
			}
			// 真实连通性会依次试 https 地址，假代理不支持 CONNECT，只看有没有被登录页骗过去。
			if real := TestRealConnectivityWithRuntimeConfig("p", item.proxies, nil, nil, nil, nil, config.BrowserConnectorXray, speed); real.Ok != item.ok {
				t.Errorf("真实连通性: %+v", real)
			}
		})
	}
	if result := SpeedTestWithConnector("p", cases[0].proxies, nil, nil, nil, nil, config.BrowserConnectorXray, custom); !result.Ok {
		t.Errorf("自己填的地址返回 200 仍然算成功: %+v", result)
	}
}

func TestMuxIPCheckNeedsAnIP(t *testing.T) {
	cases := []struct{ name, parser, body, ip string }{
		{"标准字段", "", `{"ip":"203.0.113.9"}`, "203.0.113.9"},
		{"别家的字段", "", `{"query":"203.0.113.9","country":"HK"}`, "203.0.113.9"},
		{"经过几层代理", "", `{"origin":"203.0.113.9, 10.0.0.1"}`, "203.0.113.9"},
		{"trace", "cloudflare_trace", "fl=1\nip=2001:db8::9\nloc=HK\n", "2001:db8::9"},
		{"欠费提示", "", `{"code":402,"message":"余额不足"}`, ""},
		{"登录页", "cloudflare_trace", "<a href=\"?a=b\">Login</a>", ""},
		{"ip 字段不是 IP", "", `{"ip":"unknown"}`, ""},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			proxies := portalProxy(t, 200, "text/plain", item.body)
			result, err := FetchIPHealthInfo("p", proxies, nil, nil, nil, nil, config.BrowserConnectorXray, &IPHealthConfig{URL: "http://ip.example.com/", Parser: item.parser, Timeout: 2 * time.Second})
			if item.ip == "" {
				if err == nil {
					t.Fatalf("没有 IP 应当算失败: %v", result)
				}
				return
			}
			if err != nil || result["ip"] != item.ip {
				t.Fatalf("应当得到 %s: %v, %v", item.ip, result, err)
			}
		})
	}
}
