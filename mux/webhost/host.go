// Package webhost 把网页管理页接到主程序上，桌面版和纯服务端版共用。
package webhost

import (
	"context"
	"io/fs"
	"net"
	"os"
	"runtime"
	"sync"
	"time"

	"ant-chrome/backend"
	"ant-chrome/mux/webui"
	"ant-chrome/mux/webui/wailshost"
)

// 容器部署时用环境变量设置，优先于配置文件。
const (
	EnvListen   = "BROWSERMUX_WEB_LISTEN"
	EnvPassword = "BROWSERMUX_WEB_PASSWORD"
)

type Options struct {
	App *backend.App
	// Target 是绑定给前端的对象，与桌面版一致。
	Target  any
	Assets  fs.FS
	AppRoot string
	// Quit 在没有桌面窗口、程序要求退出时调用。
	Quit func()
}

type Host struct {
	app    *backend.App
	server *webui.Server

	mu       sync.Mutex
	listener *webui.Listener
	listen   string
}

// Attach 在应用启动之前调用，返回应当传给应用的 ctx。
func Attach(ctx context.Context, options Options) (context.Context, *Host, error) {
	host := &Host{app: options.App}
	server, err := webui.New(webui.Options{
		Target: options.Target, Assets: options.Assets,
		Environment: map[string]string{"buildType": "production", "platform": runtime.GOOS, "arch": runtime.GOARCH},
		Keep:        keepEvent,
		UploadDir:   backend.ResolveRuntimePath(options.AppRoot, "uploads"),
		ExportDir:   backend.ResolveRuntimePath(options.AppRoot, "exports"),
	})
	if err != nil {
		return ctx, nil, err
	}
	host.server = server
	backend.AttachWeb(options.App, host, func(name string, data []any) { server.Publish(name, data...) })
	return wailshost.Wrap(ctx, webui.CurrentCall, options.Quit), host, nil
}

// keepEvent 判断没有网页打开时也要留着的通知。桌面版的窗口一直开着，服务端版平时没有人看。
func keepEvent(name string, data []any) bool {
	switch name {
	case "browser:instance:crashed",
		"proxy:bridge:failed",
		"proxy:bridge:died",
		"proxy:virtual-group:switch-suggested",
		"proxy:virtual-group:failover":
		return true
	case "proxy:sources:refreshed":
		// 定时刷新很频繁，只留有实例换了代理的。
		if len(data) == 0 {
			return false
		}
		payload, _ := data[0].(map[string]any)
		notices, _ := payload["profileNotices"].([]string)
		return len(notices) > 0
	}
	return false
}

// Start 按配置和环境变量开始监听，在应用启动之后调用。没有启用时返回空地址。
func (h *Host) Start() (url string, err error) {
	return backend.StartWeb(h.app, os.Getenv(EnvListen), os.Getenv(EnvPassword))
}

// Apply 实现 backend.WebHost。
func (h *Host) Apply(cfg backend.WebUIConfig) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !cfg.Enabled {
		h.closeLater()
		h.server.SetPasswordHash("")
		return "", nil
	}
	h.server.SetPasswordHash(cfg.PasswordHash)
	if h.listener != nil && h.listen == cfg.Listen {
		return h.url(), nil
	}
	listener, err := h.server.Listen(cfg.Listen)
	if err != nil {
		return "", err
	}
	h.closeLater()
	h.listener, h.listen = listener, cfg.Listen
	return h.url(), nil
}

// closeLater 稍后关闭旧的监听：这次修改可能就是从网页上发起的，要先把结果送回去。
func (h *Host) closeLater() {
	if h.listener == nil {
		return
	}
	listener := h.listener
	h.listener, h.listen = nil, ""
	time.AfterFunc(time.Second, listener.Close)
}

func (h *Host) url() string {
	host, port, _ := net.SplitHostPort(h.listener.Addr().String())
	if ip := net.ParseIP(host); ip == nil || ip.IsUnspecified() {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port)
}
