package backend

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"ant-chrome/backend/internal/config"
	"ant-chrome/backend/internal/launchcode"
)

// mcp.allowed_hosts 对所有接口生效，关掉 MCP 时也一样。
func TestAllowedHostsApplyWithoutMCP(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		cfg := config.DefaultConfig()
		cfg.MCP.Enabled = enabled
		cfg.MCP.AllowedHosts = []string{"10.0.0.31"}
		server := launchcode.NewLaunchServer(nil, nil, nil, 0)
		applyMCPConfigTo(server, cfg, "test")
		front := httptest.NewServer(launchcode.NewTestHandler(server))
		defer front.Close()

		for host, want := range map[string]int{"10.0.0.31:19877": http.StatusOK, "evil.example": http.StatusForbidden} {
			req, err := http.NewRequest(http.MethodGet, front.URL+"/api/health", nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Host = host
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != want {
				t.Errorf("MCP enabled=%v, Host %s: status = %d, want %d", enabled, host, resp.StatusCode, want)
			}
		}
	}
}
