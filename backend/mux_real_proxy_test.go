package backend

import (
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"ant-chrome/backend/internal/browser"
	"ant-chrome/mux/proxytest"
)

// realProxyEnv 用真实浏览器检查“代理不可用时有没有变成直连”，环境变量的用法见 TestRealKernels。
//
// Chromium 访问 127.0.0.1 从来不走代理，所以网站要监听在本机的局域网地址上。
type realProxyEnv struct {
	*App
	t      *testing.T
	origin *proxytest.Origin
}

func newRealProxyEnv(t *testing.T) *realProxyEnv {
	t.Helper()
	id, dir, ok := strings.Cut(strings.Split(os.Getenv("BROWSERMUX_REAL_KERNELS"), ",")[0], "=")
	if !ok {
		t.Skip("没有设置 BROWSERMUX_REAL_KERNELS")
	}
	root, err := os.MkdirTemp("", "browsermux-proxy-")
	if err != nil {
		t.Fatal(err)
	}
	// 浏览器退出后子进程还会写一会儿文件，要多删几次。
	t.Cleanup(func() {
		for i := 0; i < 50 && os.RemoveAll(root) != nil; i++ {
			time.Sleep(100 * time.Millisecond)
		}
	})
	app := newVirtualGroupHealthTestApp(t)
	app.appRoot = root
	app.config.Browser.DefaultStartURLs = []string{}
	app.config.Browser.UserDataRoot = root
	app.browserMgr.AppRoot = root
	app.browserMgr.CoreDAO = &browserCoreDAOStub{list: []browser.Core{{CoreId: "k", CoreName: id, CorePath: dir, CoreBackend: id, IsDefault: true}}}
	return &realProxyEnv{App: app, t: t, origin: proxytest.NewOriginOn(t, lanAddress(t))}
}

func lanAddress(t *testing.T) string {
	t.Helper()
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	for _, addr := range addrs {
		if network, ok := addr.(*net.IPNet); ok && network.IP.To4() != nil && !network.IP.IsLoopback() {
			return network.IP.String()
		}
	}
	t.Skip("本机没有局域网地址")
	return ""
}

func (env *realProxyEnv) profile(name, proxyConfig string) *BrowserProfile {
	profile := &BrowserProfile{
		ProfileId: name, ProfileName: name, CoreId: "k", UserDataDir: name, ProxyMode: browser.ProxyModeLocal, ProxyConfig: proxyConfig,
		LaunchArgs:      append([]string{"--disable-sync", "--no-first-run"}, strings.Fields(os.Getenv("BROWSERMUX_REAL_KERNEL_ARGS"))...),
		FingerprintArgs: []string{"--lang=en-US"},
	}
	env.browserMgr.Profiles[name] = profile
	env.t.Cleanup(func() { _, _ = env.BrowserInstanceStop(name) })
	return profile
}

// visit 用真实浏览器打开网站，返回网站是否收到请求。
func (env *realProxyEnv) visit(profile *BrowserProfile) bool {
	env.t.Helper()
	before := env.origin.Hits()
	if err := createBrowserStartTarget(profile.DebugPort, env.origin.URL+"/"+profile.ProfileId); err != nil {
		env.t.Fatal(err)
	}
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if env.origin.Hits() > before {
			return true
		}
	}
	return false
}

func (env *realProxyEnv) start(profile *BrowserProfile) {
	env.t.Helper()
	if _, err := env.BrowserInstanceStart(profile.ProfileId); err != nil {
		env.t.Fatalf("%v\n启动参数: %q", err, profile.LastLaunchArgs)
	}
}

func (env *realProxyEnv) stop(profile *BrowserProfile) {
	env.t.Helper()
	if _, err := env.BrowserInstanceStop(profile.ProfileId); err != nil {
		env.t.Error(err)
	}
}

// 启动参数不能让浏览器绕过绑定的代理。先测直连，确认测法有效。
func TestRealProxyLaunchArgsCannotBypass(t *testing.T) {
	env := newRealProxyEnv(t)
	direct := env.profile("direct", "direct://")
	env.start(direct)
	if !env.visit(direct) {
		t.Fatal("直连时网站也收不到请求，测法失效")
	}
	env.stop(direct)

	upstream := proxytest.OpenSocksOn(t, 0)
	pac := "data:application/x-ns-proxy-autoconfig,function%20FindProxyForURL(){return%20'DIRECT'}"
	for name, set := range map[string]func(*BrowserProfile){
		"正常":                func(*BrowserProfile) {},
		"no-proxy-server":   func(p *BrowserProfile) { p.LaunchArgs = append(p.LaunchArgs, "--no-proxy-server") },
		"单横线":               func(p *BrowserProfile) { p.LaunchArgs = append(p.LaunchArgs, "-no-proxy-server") },
		"proxy-bypass-list": func(p *BrowserProfile) { p.LaunchArgs = append(p.LaunchArgs, "--proxy-bypass-list=a.test;*") },
		"proxy-pac-url":     func(p *BrowserProfile) { p.LaunchArgs = append(p.LaunchArgs, "--proxy-pac-url="+pac) },
		"proxy-auto-detect": func(p *BrowserProfile) { p.LaunchArgs = append(p.LaunchArgs, "--proxy-auto-detect") },
		"写在指纹参数里":           func(p *BrowserProfile) { p.FingerprintArgs = append(p.FingerprintArgs, "--no-proxy-server") },
	} {
		t.Run(name, func(t *testing.T) {
			profile := env.profile("bypass", "socks5://"+upstream.Address())
			set(profile)
			before := upstream.Conns()
			env.start(profile)
			defer env.stop(profile)
			if !env.visit(profile) {
				t.Fatalf("经代理应当能打开\n启动参数: %q", profile.LastLaunchArgs)
			}
			if upstream.Conns() == before {
				t.Errorf("没有走代理，直连了\n启动参数: %q", profile.LastLaunchArgs)
			}
		})
	}

	dead := env.profile("dead", "socks5://"+upstream.Address())
	upstream.Close()
	env.start(dead)
	if env.visit(dead) {
		t.Error("代理不可用时直连到了网站")
	}
}
