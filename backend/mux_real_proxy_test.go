package backend

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ant-chrome/backend/internal/browser"
	"ant-chrome/backend/internal/config"
	"ant-chrome/backend/internal/proxy"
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
	app := newPackageProxyApp(t)
	app.appRoot = root
	app.config.Browser.DefaultStartURLs = []string{}
	app.config.Browser.UserDataRoot = root
	app.config.Browser.DefaultLaunchArgs = append([]string{"--disable-sync", "--no-first-run"}, strings.Fields(os.Getenv("BROWSERMUX_REAL_KERNEL_ARGS"))...)
	app.browserMgr.AppRoot = root
	app.browserMgr.CoreDAO = &browserCoreDAOStub{list: []browser.Core{{CoreId: "k", CoreName: id, CorePath: dir, CoreBackend: id, IsDefault: true}}}
	return &realProxyEnv{App: app, t: t, origin: proxytest.NewOriginOn(t, lanAddress(t))}
}

// useXray 让带账号的代理能启动。
func (env *realProxyEnv) useXray() {
	env.config.Browser.XrayBinaryPath = proxytest.Kernel(env.t, "xray")
	env.xrayMgr = proxy.NewXrayManager(env.config, env.appRoot)
	env.t.Cleanup(env.xrayMgr.StopAll)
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
		LaunchArgs:      append([]string{}, env.config.Browser.DefaultLaunchArgs...),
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

// 勾选“带上代理账号”后，换一台电脑导入能直接用，而且走的是原来的代理。
func TestRealPackageWithProxyCredentials(t *testing.T) {
	source, target := newRealProxyEnv(t), newRealProxyEnv(t)
	source.useXray()
	target.useXray()
	upstream := proxytest.NewUpstream(t)
	node := browser.Proxy{ProxyId: "node", ProxyName: "香港 01", ProxyConfig: upstream.URL()}
	if err := source.browserMgr.ProxyDAO.ReplaceAll([]browser.Proxy{node}); err != nil {
		t.Fatal(err)
	}
	profile := source.profile("exported", "")
	profile.ProxyMode = browser.ProxyModeFixed
	browser.BindProfileToProxy(profile, node, true)

	path := filepath.Join(t.TempDir(), "p.zip")
	if _, sessions, err := source.writeProfilePackageWithPortableSessions(path, []browser.Profile{*profile}, "right-password", true); err != nil || sessions != 1 {
		t.Fatalf("导出失败: %d 个登录态, %v", sessions, err)
	}
	if found := packageContains(t, path, proxytest.Password, proxytest.User); len(found) > 0 {
		t.Fatalf("实例包里有明文账号: %q", found)
	}
	result, err := target.importProfilePackageFromPathWithModeAndPortableSession(path, "new", true, nil, "right-password")
	if err != nil {
		t.Fatal(err)
	}
	imported := target.browserMgr.Profiles[result.ProfileMappings["exported"]]
	target.start(imported)
	defer target.stop(imported)
	before := upstream.Conns()
	if !target.visit(imported) || upstream.Conns() == before {
		t.Fatalf("导入后应当经原来的代理打开网页\n启动参数: %q\n导入结果: %v", imported.LastLaunchArgs, result.Warnings)
	}
	upstream.Close()
	if target.visit(imported) {
		t.Fatal("代理不可用时直连到了网站")
	}
}

// 浏览器恰好已经退出时“再开一个窗口”，新开的浏览器也要走代理；不知道代理时宁可打不开。
func TestRealProxyNewWindowAfterExit(t *testing.T) {
	env := newRealProxyEnv(t)
	upstream := proxytest.OpenSocksOn(t, 0)
	profile := env.profile("window", "socks5://"+upstream.Address())
	env.start(profile)
	snapshot := *profile
	env.stop(profile)

	open := func(args []string, wait time.Duration) (hits, conns int64) {
		t.Helper()
		var cmd *exec.Cmd
		original := startBrowserWindowProcess
		startBrowserWindowProcess = func(path string, args []string) (*exec.Cmd, error) {
			started, err := original(path, args)
			cmd = started
			return started, err
		}
		defer func() { startBrowserWindowProcess = original }()
		hits, conns = env.origin.Hits(), upstream.Conns()
		snapshot.LastLaunchArgs = args
		if err := env.openBrowserWindowForRunningProfile(&snapshot, env.config.Browser.DefaultLaunchArgs, []string{env.origin.URL}); err != nil {
			t.Fatal(err)
		}
		for deadline := time.Now().Add(wait); time.Now().Before(deadline) && env.origin.Hits() == hits; time.Sleep(50 * time.Millisecond) {
		}
		if cmd != nil && cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		return env.origin.Hits() - hits, upstream.Conns() - conns
	}
	if hits, conns := open(append([]string{}, snapshot.LastLaunchArgs...), 8*time.Second); hits == 0 || conns == 0 {
		t.Errorf("新开的浏览器应当走原来的代理: 网站收到 %d 次，代理转发 %d 次", hits, conns)
	}
	if hits, _ := open(nil, 5*time.Second); hits != 0 {
		t.Errorf("不知道代理时直连了 %d 次", hits)
	}
}

// 走完整个切换：测速失败时浏览器不动，用户点了按钮才换节点重启；连接器崩溃又恢复不了时自动换。
func TestRealProxySwitchAndCrash(t *testing.T) {
	env := newRealProxyEnv(t)
	env.useXray()
	env.setRuntimeContext(context.Background())
	env.startupInitBridgeHooks()
	env.browserMgr.ProxyVirtualGroupMemberStateDAO = browser.NewSQLiteProxyVirtualGroupMemberStateDAO(env.db.GetConn())
	env.config.ProxyCheck.SpeedTargetID = "local"
	env.config.ProxyCheck.Targets = []config.ProxyCheckTarget{{ID: "local", Type: "speed", URL: env.origin.URL, TimeoutMs: 2000}}
	events := make(chan string, 64)
	AttachWeb(env.App, nil, func(name string, _ []any) {
		if strings.HasPrefix(name, "proxy:virtual-group:switch") || name == "proxy:virtual-group:failover" || name == "proxy:bridge:died" {
			events <- name
		}
	})
	upstreams := map[string]*proxytest.Upstream{}
	proxies, members := []browser.Proxy{}, []string{"a", "b", "c"}
	for _, id := range members {
		upstreams[id] = proxytest.NewUpstream(t)
		proxies = append(proxies, browser.Proxy{ProxyId: id, ProxyName: id, ProxyConfig: upstreams[id].URL()})
	}
	if err := env.browserMgr.ProxyDAO.ReplaceAll(proxies); err != nil {
		t.Fatal(err)
	}
	if err := env.browserMgr.ProxyVirtualGroupDAO.Upsert(browser.ProxyVirtualGroup{GroupId: "vg", GroupName: "组", Strategy: browser.ProxyVirtualGroupStrategySticky, SelectedProxyId: "a", MemberProxyIds: members}); err != nil {
		t.Fatal(err)
	}
	env.invalidateVirtualGroupSnapshot()
	for _, id := range members {
		env.BrowserProxyTestSpeed(id)
	}
	profile := env.profile("switch", "")
	profile.ProxyMode, profile.ProxyId = browser.ProxyModeFixed, "vg"
	env.start(profile)
	exit := func() string {
		t.Helper()
		before := map[string]int64{}
		for id, upstream := range upstreams {
			before[id] = upstream.Conns()
		}
		if !env.visit(env.browserMgr.Profiles["switch"]) {
			return ""
		}
		for id, upstream := range upstreams {
			if upstream.Conns() > before[id] {
				return id
			}
		}
		return "直连"
	}
	if got := exit(); got != "a" {
		t.Fatalf("应当先用节点 a，实际 %q", got)
	}

	pid := env.browserMgr.Profiles["switch"].Pid
	upstreams["a"].Close()
	env.BrowserProxyTestSpeed("a")
	proxytest.Eventually(t, "收到提醒", func() bool { return len(events) > 0 })
	if name := <-events; name != "proxy:virtual-group:switch-suggested" {
		t.Fatalf("应当是切换提醒，实际 %s", name)
	}
	time.Sleep(time.Second)
	if now := env.browserMgr.Profiles["switch"]; !now.Running || now.Pid != pid {
		t.Fatal("测速失败时浏览器被重启了")
	}
	if got := exit(); got != "" {
		t.Fatalf("节点坏了应当打不开网页，实际从 %q 出去了", got)
	}
	if err := env.BrowserProxySwitchAndRestart("switch", "a"); err != nil {
		t.Fatal(err)
	}
	second := exit()
	if second != "b" && second != "c" {
		t.Fatalf("点了切换以后应当换到别的节点，实际 %q", second)
	}

	// 连接器崩溃，内核文件又不见了，恢复不了；换节点时文件已经回来。
	for len(events) > 0 {
		<-events
	}
	env.bridgeMu.Lock()
	ref := env.profileBridgeRefs["switch"]
	env.bridgeMu.Unlock()
	env.proxyFailoverMu.Lock()
	env.proxyFailoverLastAt = nil // 刚才点按钮算过一次，这里不等冷却
	env.proxyFailoverMu.Unlock()
	binary := env.config.Browser.XrayBinaryPath
	if err := os.Rename(binary, binary+".gone"); err != nil {
		t.Fatal(err)
	}
	proxytest.KillProcess(t, env.xrayMgr.Bridges[ref.Key].Pid)
	proxytest.Eventually(t, "连接器失效", func() bool { return len(events) > 0 && <-events == "proxy:bridge:died" })
	if err := os.Rename(binary+".gone", binary); err != nil {
		t.Fatal(err)
	}
	proxytest.Eventually(t, "自动切换", func() bool { return len(events) > 0 && <-events == "proxy:virtual-group:failover" })
	if got := exit(); got == "" || got == "直连" || got == second || got == "a" {
		t.Fatalf("崩溃后应当自动换到剩下的节点，实际 %q", got)
	}
}

// 直接连的节点没有连接器，坏了以后只提醒；点了切换才换节点，全程不能直连。
func TestRealProxySwitchWithoutConnector(t *testing.T) {
	env := newRealProxyEnv(t)
	env.setRuntimeContext(context.Background())
	env.browserMgr.ProxyVirtualGroupMemberStateDAO = browser.NewSQLiteProxyVirtualGroupMemberStateDAO(env.db.GetConn())
	env.config.ProxyCheck.SpeedTargetID = "local"
	env.config.ProxyCheck.Targets = []config.ProxyCheckTarget{{ID: "local", Type: "speed", URL: env.origin.URL, TimeoutMs: 2000}}
	suggested := make(chan struct{}, 8)
	AttachWeb(env.App, nil, func(name string, _ []any) {
		if name == switchSuggested {
			suggested <- struct{}{}
		}
	})
	a, b := proxytest.OpenSocksOn(t, 0), proxytest.OpenSocksOn(t, 0)
	if err := env.browserMgr.ProxyDAO.ReplaceAll([]browser.Proxy{{ProxyId: "a", ProxyName: "a", ProxyConfig: "socks5://" + a.Address()}, {ProxyId: "b", ProxyName: "b", ProxyConfig: "socks5://" + b.Address()}}); err != nil {
		t.Fatal(err)
	}
	if err := env.browserMgr.ProxyVirtualGroupDAO.Upsert(browser.ProxyVirtualGroup{GroupId: "vg", GroupName: "组", Strategy: browser.ProxyVirtualGroupStrategySticky, SelectedProxyId: "a", MemberProxyIds: []string{"a", "b"}}); err != nil {
		t.Fatal(err)
	}
	env.invalidateVirtualGroupSnapshot()
	for _, id := range []string{"a", "b"} {
		env.BrowserProxyTestSpeed(id)
	}
	profile := env.profile("direct-node", "")
	profile.ProxyMode, profile.ProxyId = browser.ProxyModeFixed, "vg"
	env.start(profile)
	pid, before := profile.Pid, a.Conns()
	if !env.visit(profile) || a.Conns() == before {
		t.Fatal("应当经节点 a 打开网页")
	}

	a.Close()
	env.BrowserProxyTestSpeed("a")
	proxytest.Eventually(t, "收到提醒", func() bool { return len(suggested) > 0 })
	if env.visit(profile) || profile.Pid != pid {
		t.Fatal("节点坏了应当打不开网页，浏览器也不应当重启")
	}
	if err := env.BrowserProxySwitchAndRestart(profile.ProfileId, "a"); err != nil {
		t.Fatal(err)
	}
	before = b.Conns()
	if !env.visit(env.browserMgr.Profiles[profile.ProfileId]) || b.Conns() == before {
		t.Fatal("点了切换以后应当经节点 b 打开网页")
	}
	b.Close()
	if env.visit(env.browserMgr.Profiles[profile.ProfileId]) {
		t.Fatal("节点都坏了以后直连到了网站")
	}
}
