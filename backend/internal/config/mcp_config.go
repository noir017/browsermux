package config

import "strings"

const (
	DefaultMCPPath = "/mcp"

	// DefaultAutomationPageSessionIdleMs 是常驻页面会话的默认空闲回收时间（5 分钟）。
	DefaultAutomationPageSessionIdleMs = 300000
)

// MCPConfig MCP（Model Context Protocol）服务配置。
//
// 有意不设独立端口和独立 token：MCP 端点挂在 LaunchServer 上，
// 复用其端口、localhost 限制和 API Key 鉴权，减少配置面和认知负担。
type MCPConfig struct {
	Enabled bool   `yaml:"enabled" json:"enabled"`
	Path    string `yaml:"path,omitempty" json:"path"`
	// Stateless 为 true 时不维护会话状态，每个请求独立处理。
	// 适合无状态代理场景；此时 GET / DELETE 会返回 405。
	Stateless bool `yaml:"stateless,omitempty" json:"stateless"`
	// AllowedHosts 列出经转发访问时允许的 Host 主机名（端口不参与比对）。
	// 应用只监听 127.0.0.1，经 relay / 端口转发进来的请求 Host 是对外地址，
	// 默认会被 DNS rebinding 防护拒绝；在这里列出对外地址即可放行。
	// 对 /mcp、/api/* 和 CDP 入口都有效，与 MCP 开没开无关。
	AllowedHosts []string `yaml:"allowed_hosts,omitempty" json:"allowedHosts"`
}

func defaultMCPConfig() MCPConfig {
	return MCPConfig{Enabled: true, Path: DefaultMCPPath}
}

// normalize 在整段缺失时套用默认值，让老配置升级后也能拿到完整的 mcp 段；
// 否则零值会把 MCP 静默关掉，用户很难察觉。
func (c *MCPConfig) normalize() {
	if !c.Enabled && !c.Stateless && strings.TrimSpace(c.Path) == "" && len(c.AllowedHosts) == 0 {
		*c = defaultMCPConfig()
		return
	}
	c.Path = normalizeMCPPath(c.Path)
}

// normalizeMCPPath 保证挂载路径以 / 开头且不以 / 结尾。
//
// 结尾斜杠必须去掉：net/http 的 ServeMux 里 "/mcp/" 是子树模式，会吞掉
// 所有以此为前缀的路径；而 MCP 端点应当是精确匹配的单一路径。
func normalizeMCPPath(value string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return DefaultMCPPath
	}
	if !strings.HasPrefix(trimmed, "/") {
		trimmed = "/" + trimmed
	}
	trimmed = strings.TrimRight(trimmed, "/")
	if trimmed == "" {
		return DefaultMCPPath
	}
	return trimmed
}
