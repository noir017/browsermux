package backend

import (
	"os"
	"os/exec"
	"sync/atomic"
	"syscall"
	"testing"

	"ant-chrome/backend/internal/config"
	"ant-chrome/backend/internal/proxy"
	"ant-chrome/mux/proxytest"
)

// bridgeCrashEnv 是一套真实的“实例 → 连接器 → 本机假节点 → 网站”链路。mihomo 和 mieru 用假程序。
type bridgeCrashEnv struct {
	t         *testing.T
	app       *App
	origin    *proxytest.Origin
	binary    string
	node      string
	connector string
	stopNode  func()
	command   func(key string) *exec.Cmd
	pid       func(key string) int
	reclaim   func(key string)
	died      atomic.Int64
	urls      map[string]string
}

func newBridgeCrashEnv(t *testing.T, engine string) *bridgeCrashEnv {
	t.Helper()
	env := &bridgeCrashEnv{t: t, origin: proxytest.NewOrigin(t), connector: config.BrowserConnectorXray, urls: map[string]string{}}
	switch engine {
	case profileProxyBridgeEngineXray, profileProxyBridgeEngineSingBox:
		env.binary = proxytest.Kernel(t, engine)
	case profileProxyBridgeEngineMieru:
		env.binary = proxytest.FakeMieru(t)
	default:
		env.binary, env.connector = proxytest.FakeMihomo(t), config.BrowserConnectorMihomo
	}
	if engine == profileProxyBridgeEngineSingBox {
		env.node, env.stopNode = proxytest.AnyTLSUpstream(t, env.binary)
	} else {
		upstream := proxytest.NewUpstream(t)
		env.node, env.stopNode = upstream.URL(), upstream.Close
		if engine == profileProxyBridgeEngineMieru {
			env.node = proxytest.MieruNode(upstream)
		}
	}
	app := newVirtualGroupIntegrationApp(t, map[string]string{"node": env.node})
	env.app = app
	AttachWeb(app, nil, func(name string, _ []any) {
		if name == "proxy:bridge:died" {
			env.died.Add(1)
		}
	})
	switch engine {
	case profileProxyBridgeEngineXray:
		app.config.Browser.XrayBinaryPath = env.binary
		app.xrayMgr = proxy.NewXrayManager(app.config, app.appRoot)
		t.Cleanup(app.xrayMgr.StopAll)
		env.command = func(key string) *exec.Cmd { return app.xrayMgr.Bridges[key].Cmd }
		env.pid, env.reclaim = app.xrayMgr.BridgePID, app.xrayMgr.ReclaimBridgeIfIdle
	case profileProxyBridgeEngineSingBox:
		app.config.Browser.SingBoxBinaryPath = env.binary
		app.singboxMgr = proxy.NewSingBoxManager(app.config, app.appRoot)
		t.Cleanup(app.singboxMgr.StopAll)
		env.command = func(key string) *exec.Cmd { return app.singboxMgr.Bridges[key].Cmd }
		env.pid, env.reclaim = app.singboxMgr.BridgePID, app.singboxMgr.ReclaimBridgeIfIdle
	case profileProxyBridgeEngineMieru:
		app.config.Browser.MieruBinaryPath = env.binary
		app.mieruMgr = proxy.NewMieruManager(app.config, app.appRoot)
		t.Cleanup(app.mieruMgr.Stop)
		env.command = func(key string) *exec.Cmd { return app.mieruMgr.Bridges[key].Cmd }
		env.pid, env.reclaim = app.mieruMgr.BridgePID, app.mieruMgr.ReclaimBridgeIfIdle
	default:
		app.config.Browser.ClashBinaryPath = env.binary
		app.clashMgr = proxy.NewClashManager(app.config, app.appRoot)
		t.Cleanup(app.clashMgr.StopAll)
		env.command = func(key string) *exec.Cmd { return app.clashMgr.NodeBridges[key].Cmd }
		env.pid, env.reclaim = app.clashMgr.BridgePID, app.clashMgr.ReclaimBridgeIfIdle
	}
	app.startupInitBridgeHooks()
	return env
}

func (env *bridgeCrashEnv) start(profileID string) profileProxyBridgeRef {
	env.t.Helper()
	url, ref, _, err := env.app.acquireBrowserProxyBridge(profileID, profileID, "node", env.node, env.app.getLatestProxies(), env.connector)
	if err != nil {
		env.t.Fatal(err)
	}
	env.app.bindProfileProxyBridge(profileID, ref)
	env.urls[profileID] = url
	return ref
}

// stop 停止实例，并立即做一次空闲回收，代替真等 45 秒。
func (env *bridgeCrashEnv) stop(profileID string, key string) {
	env.app.releaseProfileProxyBridge(profileID)
	env.reclaim(key)
}

func (env *bridgeCrashEnv) online(profileID string) bool {
	body, err := proxytest.Get(env.urls[profileID], env.origin.URL)
	return err == nil && body == "ok"
}

func forEachBridgeEngine(t *testing.T, test func(t *testing.T, env *bridgeCrashEnv)) {
	for _, engine := range []string{profileProxyBridgeEngineXray, profileProxyBridgeEngineSingBox, profileProxyBridgeEngineMihomo, profileProxyBridgeEngineMieru} {
		t.Run(engine, func(t *testing.T) { test(t, newBridgeCrashEnv(t, engine)) })
	}
}

// 崩溃且恢复不了：重启 A 之后再停 B，A 不能跟着断网。
func TestMuxStoppingOldInstanceKeepsRestartedOneOnline(t *testing.T) {
	forEachBridgeEngine(t, func(t *testing.T, env *bridgeCrashEnv) {
		key := env.start("A").Key
		env.start("B")
		if err := os.Rename(env.binary, env.binary+".gone"); err != nil {
			t.Fatal(err)
		}
		proxytest.KillProcess(t, env.pid(key))
		proxytest.Eventually(t, "收到失效通知", func() bool { return env.died.Load() == 1 })
		hits := env.origin.Hits()
		if env.online("A") || env.origin.Hits() != hits {
			t.Fatal("连接器停了以后不应当还能访问")
		}
		if err := os.Rename(env.binary+".gone", env.binary); err != nil {
			t.Fatal(err)
		}

		env.stop("A", key)
		env.start("A")
		env.stop("B", key)
		if !env.online("A") {
			t.Fatal("停止 B 之后 A 断网了")
		}
		env.stop("A", key)
		if env.online("A") {
			t.Fatal("没有实例使用后连接器应当被回收")
		}
	})
}

// 崩溃后自动恢复：已经打开的实例不用重启，之后停止其中一个也不影响另一个。
func TestMuxBridgeRecoversForAllInstances(t *testing.T) {
	forEachBridgeEngine(t, func(t *testing.T, env *bridgeCrashEnv) {
		key := env.start("A").Key
		env.start("B")
		proxytest.KillProcess(t, env.pid(key))
		// 恢复还没完成时又有一个实例启动，不能把另外两个的端口顶掉。
		env.start("C")
		proxytest.Eventually(t, "三个实例都能访问", func() bool { return env.online("A") && env.online("B") && env.online("C") })
		if env.died.Load() != 0 {
			t.Fatalf("已经恢复，不应当通知失效，实际 %d 次", env.died.Load())
		}
		env.stop("A", key)
		env.stop("C", key)
		if !env.online("B") {
			t.Fatal("停止 A 和 C 之后 B 断网了")
		}

		hits := env.origin.Hits()
		env.stopNode()
		if env.online("B") || env.origin.Hits() != hits {
			t.Fatal("节点下线后请求不应当到达网站")
		}
		env.stop("B", key)
	})
}

// 退出程序和恢复备份时，连接器都要停掉，停掉以后也不能直连。
func TestMuxBridgesStopWithTheApp(t *testing.T) {
	for name, stop := range map[string]func(*App) error{
		"退出程序": func(app *App) error { app.stopRuntimeServices(); return nil },
		"恢复备份": (*App).backupStopRuntimeForMaintenance,
	} {
		t.Run(name, func(t *testing.T) {
			forEachBridgeEngine(t, func(t *testing.T, env *bridgeCrashEnv) {
				key := env.start("A").Key
				if !env.online("A") {
					t.Fatal("停止前应当能访问")
				}
				process, err := os.FindProcess(env.pid(key))
				if err != nil {
					t.Fatal(err)
				}
				hits := env.origin.Hits()
				if err := stop(env.app); err != nil {
					t.Fatal(err)
				}
				proxytest.Eventually(t, "连接器进程退出", func() bool { return process.Signal(syscall.Signal(0)) != nil })
				if env.online("A") || env.origin.Hits() != hits {
					t.Fatal("连接器停了以后不应当还能访问")
				}
				if env.died.Load() != 0 {
					t.Fatalf("主动停掉的不应当通知失效，实际 %d 次", env.died.Load())
				}
			})
		})
	}
}
