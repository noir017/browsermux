package launchcode

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"ant-chrome/backend/internal/browser"
)

// /api/launch/logs 会把调用参数原样返回，里面不能有代理密码。
func TestLaunchLogsHideProxyCredentials(t *testing.T) {
	fx := newCDPProfileFixture(t, &browser.Profile{ProfileId: "p-1", ProfileName: "shop-a"})
	fx.server.SetAPIAuthConfig(APIAuthConfig{})
	postJSONForTest(t, fx.server, "/api/launch", map[string]interface{}{
		"profileId":   "p-1",
		"proxyConfig": "socks5://fake-user:FAKE-PASS@proxy.example:1080",
		"launchArgs":  []string{"--proxy-server=http://fake-user:FAKE-PASS@proxy.example:8080"},
	})

	recorder := httptest.NewRecorder()
	NewTestHandler(fx.server).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/launch/logs", nil))
	body := recorder.Body.String()
	if strings.Contains(body, "FAKE-PASS") || strings.Contains(body, "fake-user") {
		t.Errorf("调用记录里有代理账号密码: %s", body)
	}
	if !strings.Contains(body, "socks5://proxy.example:1080") {
		t.Errorf("调用记录应保留协议和主机，方便排查: %s", body)
	}
}
