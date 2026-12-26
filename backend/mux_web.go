package backend

import (
	"fmt"
	"net"
	"strconv"
	"strings"

	"ant-chrome/backend/internal/config"
	"ant-chrome/mux/webui"
)

// muxDownloadFromWeb 让发起这次操作的网页在完成后下载 path。
// 弹“另存为”时本来就会下载；直接写进已经记住的目录时没有对话框，要另外说一声。
func muxDownloadFromWeb(path string) {
	if call := webui.CurrentCall(); call != nil {
		call.Download(path)
	}
}

// muxOpenPathFromWeb 处理网页上的“打开目录”：服务器的文件管理器开了也没人看得到，
// 所以文件交给网页下载，目录显示路径。不是从网页调用时返回 false。
func muxOpenPathFromWeb(path string, isDir bool) bool {
	call := webui.CurrentCall()
	if call == nil {
		return false
	}
	if isDir {
		call.ShowPath(path)
	} else {
		call.Download(path)
	}
	return true
}

type WebUIConfig = config.WebUIConfig

const DefaultWebUIListen = config.DefaultWebUIListen

// WebHost 是网页管理页的监听端，由程序入口提供。
type WebHost interface {
	// Apply 让监听状态与配置一致，返回访问地址；关闭时返回空串。
	Apply(cfg WebUIConfig) (url string, err error)
}

// AttachWeb 把网页管理页接到应用上，必须在 Start 之前调用。
func AttachWeb(a *App, host WebHost, events func(name string, data []any)) {
	a.mux.web, a.mux.events = host, events
}

// StartWeb 按配置启动网页管理页，在 Start 之后调用。
// listen、password 不为空时覆盖配置文件，用于容器部署；password 会保存成摘要。
func StartWeb(a *App, listen, password string) (url string, err error) {
	if a.config == nil {
		return "", fmt.Errorf("配置没有加载，无法启动网页管理页")
	}
	a.mux.webMu.Lock()
	defer a.mux.webMu.Unlock()
	cfg := a.config.WebUI
	if listen != "" {
		cfg.Enabled, cfg.Listen = true, listen
		a.mux.webListen = listen
	}
	if password != "" && !webui.PasswordMatches(cfg.PasswordHash, password) {
		if cfg.PasswordHash, err = webui.HashPassword(password); err != nil {
			return "", err
		}
		a.config.WebUI.PasswordHash = cfg.PasswordHash
		if err := a.config.Save(a.resolveAppPath("config.yaml")); err != nil {
			return "", err
		}
	}
	return a.applyWebUI(cfg)
}

// WebUIHasPassword 表示是否已经设置过网页登录密码。
func WebUIHasPassword(a *App) bool { return a.config != nil && a.config.WebUI.PasswordHash != "" }

func (a *App) applyWebUI(cfg WebUIConfig) (string, error) {
	if a.mux.web == nil {
		return "", fmt.Errorf("当前程序不支持网页管理页")
	}
	if cfg.Listen == "" {
		cfg.Listen = config.DefaultWebUIListen
	}
	if cfg.Enabled && cfg.PasswordHash == "" {
		return "", fmt.Errorf("还没有设置网页登录密码")
	}
	return a.mux.web.Apply(cfg)
}

// WebUISettings 是设置页显示的内容。
type WebUISettings struct {
	Enabled     bool   `json:"enabled"`
	Listen      string `json:"listen"`
	HasPassword bool   `json:"hasPassword"`
	// Locked 表示由启动参数开启，只能修改密码。
	Locked bool `json:"locked"`
}

// GetWebUISettings 返回网页管理页的设置。
func (a *App) GetWebUISettings() WebUISettings {
	settings := WebUISettings{Listen: config.DefaultWebUIListen}
	if a == nil || a.config == nil {
		return settings
	}
	cfg := a.config.WebUI
	settings.Enabled, settings.HasPassword = cfg.Enabled, cfg.PasswordHash != ""
	if cfg.Listen != "" {
		settings.Listen = cfg.Listen
	}
	if a.mux.webListen != "" {
		settings.Enabled, settings.Listen, settings.Locked = true, a.mux.webListen, true
	}
	return settings
}

func checkListenAddress(listen string) error {
	host, port, err := net.SplitHostPort(listen)
	if number, portErr := strconv.Atoi(port); err != nil || portErr != nil || number < 1 || number > 65535 {
		return fmt.Errorf("监听地址格式应为 地址:端口，例如 %s", config.DefaultWebUIListen)
	}
	if host != "" && host != "localhost" && net.ParseIP(host) == nil {
		return fmt.Errorf("监听地址 %s 不是有效的 IP", host)
	}
	return nil
}

// SaveWebUISettings 保存设置并立即生效。password 为空表示不修改密码。
func (a *App) SaveWebUISettings(enabled bool, listen string, password string) (WebUISettings, error) {
	if a == nil || a.config == nil {
		return WebUISettings{}, fmt.Errorf("配置没有加载")
	}
	a.mux.webMu.Lock()
	defer a.mux.webMu.Unlock()
	previous := a.config.WebUI
	next := previous
	if a.mux.webListen == "" {
		listen = strings.TrimSpace(listen)
		if err := checkListenAddress(listen); err != nil {
			return a.GetWebUISettings(), err
		}
		next.Enabled, next.Listen = enabled, listen
	}
	if password != "" {
		hash, err := webui.HashPassword(password)
		if err != nil {
			return a.GetWebUISettings(), err
		}
		next.PasswordHash = hash
	}
	running := next
	if a.mux.webListen != "" {
		running.Enabled, running.Listen = true, a.mux.webListen
	}
	if _, err := a.applyWebUI(running); err != nil {
		return a.GetWebUISettings(), err
	}
	a.config.WebUI = next
	if err := a.config.Save(a.resolveAppPath("config.yaml")); err != nil {
		a.config.WebUI = previous
		_, _ = a.applyWebUI(previous)
		return a.GetWebUISettings(), err
	}
	return a.GetWebUISettings(), nil
}
