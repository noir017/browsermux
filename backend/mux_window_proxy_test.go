//go:build !windows

package backend

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"ant-chrome/backend/internal/browser"
	"ant-chrome/backend/internal/config"
)

// 再开一个窗口时，浏览器如果恰好退出了，这条命令会新开一个浏览器，所以必须带上代理。
func TestMuxNewWindowKeepsProxy(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "chrome"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	app := NewApp(root)
	app.config = config.DefaultConfig()
	app.browserMgr = browser.NewManager(app.config, root)
	app.browserMgr.CoreDAO = &browserCoreDAOStub{list: []browser.Core{{CoreId: "k", CorePath: root, CoreBackend: "chromium", IsDefault: true}}}
	var command []string
	original := startBrowserWindowProcess
	startBrowserWindowProcess = func(_ string, args []string) (*exec.Cmd, error) {
		command = args
		return nil, nil
	}
	t.Cleanup(func() { startBrowserWindowProcess = original })

	const server, webrtc = "--proxy-server=socks5://127.0.0.1:1080", "--webrtc-ip-handling-policy=disable_non_proxied_udp"
	cases := map[string]struct {
		last   []string
		config string
		want   []string
		reject []string
	}{
		"走代理": {[]string{"--user-data-dir=x", server, webrtc, "--lang=ja", "about:blank"}, "socks5://127.0.0.1:1080", []string{server, webrtc}, []string{"--no-proxy-server"}},
		"直连":  {[]string{"--no-proxy-server"}, "direct://", []string{"--no-proxy-server"}, nil},
		"程序重启后不知道原来的参数": {nil, "socks5://127.0.0.1:1080", []string{unreachableProxyArg}, []string{"--no-proxy-server"}},
		"虚拟分组，不知道原来的参数": {nil, "", []string{unreachableProxyArg}, []string{"--no-proxy-server"}},
		"直连，不知道原来的参数":   {nil, "direct://", []string{"--no-proxy-server"}, []string{unreachableProxyArg}},
	}
	for name, item := range cases {
		t.Run(name, func(t *testing.T) {
			profile := &BrowserProfile{ProfileId: "p", CoreId: "k", UserDataDir: "p", ProxyConfig: item.config, LastLaunchArgs: item.last}
			if err := app.openBrowserWindowForRunningProfile(profile, []string{"--no-proxy-server"}, []string{"https://a.test/"}); err != nil {
				t.Fatal(err)
			}
			for _, arg := range item.want {
				if !slices.Contains(command, arg) {
					t.Errorf("命令里没有 %s: %q", arg, command)
				}
			}
			for _, arg := range item.reject {
				if slices.Contains(command, arg) {
					t.Errorf("命令里不应当有 %s: %q", arg, command)
				}
			}
			if command[len(command)-1] != "https://a.test/" {
				t.Errorf("网址应当在最后: %q", command)
			}
		})
	}
}
