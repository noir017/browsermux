package proxy

import (
	"context"
	"sync"
	"testing"

	"ant-chrome/backend/internal/config"
	"ant-chrome/mux/proxytest"
)

// raceBridge 是四种连接器管理器里会同时被调用的那些入口。
type raceBridge struct {
	node    string
	acquire func() (proxyURL, key string, err error)
	ensure  func(context.Context) error
	release func(key string, lease ...uint64)
	lease   func(key, proxyURL string) uint64
	uses    func(dir string) bool
	reclaim func(key string)
	delay   func() // 只有 mihomo 有
	pid     func(key string) int
}

func newRaceBridge(t *testing.T, engine string) raceBridge {
	t.Helper()
	cfg := config.DefaultConfig()
	upstream := proxytest.NewUpstream(t)
	switch engine {
	case "xray":
		cfg.Browser.XrayBinaryPath = proxytest.Kernel(t, "xray")
		m, node := NewXrayManager(cfg, t.TempDir()), upstream.URL()
		t.Cleanup(m.StopAll)
		return raceBridge{node, func() (string, string, error) { return m.AcquireBridge(node, nil, "") },
			func(ctx context.Context) error { _, err := m.EnsureBridgeContext(ctx, node, nil, ""); return err },
			m.ReleaseBridge, m.BridgeLease, m.UsesWorkdir, m.ReclaimBridgeIfIdle, func() {}, m.BridgePID}
	case "sing-box":
		cfg.Browser.SingBoxBinaryPath = proxytest.Kernel(t, "sing-box")
		m := NewSingBoxManager(cfg, t.TempDir())
		t.Cleanup(m.StopAll)
		node, _ := proxytest.AnyTLSUpstream(t, cfg.Browser.SingBoxBinaryPath)
		return raceBridge{node, func() (string, string, error) { return m.AcquireBridge(node, nil, "") },
			func(ctx context.Context) error { _, err := m.EnsureBridgeContext(ctx, node, nil, ""); return err },
			m.ReleaseBridge, m.BridgeLease, m.UsesWorkdir, m.ReclaimBridgeIfIdle, func() {}, m.BridgePID}
	case "mihomo":
		cfg.Browser.ClashBinaryPath = proxytest.FakeMihomo(t)
		m, node := NewClashManager(cfg, t.TempDir()), upstream.URL()
		t.Cleanup(m.StopAll)
		return raceBridge{node, func() (string, string, error) { return m.AcquireNodeBridge(node, nil, "") },
			func(ctx context.Context) error { _, err := m.EnsureNodeBridgeContext(ctx, node, nil, ""); return err },
			m.ReleaseNodeBridge, m.BridgeLease, m.UsesWorkdir, m.ReclaimBridgeIfIdle,
			func() { m.TestNodeDelay("node", []config.BrowserProxy{{ProxyId: "node", ProxyConfig: node}}, nil) }, m.BridgePID}
	default:
		cfg.Browser.MieruBinaryPath = proxytest.FakeMieru(t)
		m, node := NewMieruManager(cfg, t.TempDir()), proxytest.MieruNode(upstream)
		t.Cleanup(m.Stop)
		return raceBridge{node, func() (string, string, error) { return m.AcquireBridge(node, nil, "") },
			func(ctx context.Context) error { _, err := m.EnsureBridgeContext(ctx, node, nil, ""); return err },
			m.ReleaseBridge, m.BridgeLease, m.UsesWorkdir, m.ReclaimBridgeIfIdle, func() {}, m.BridgePID}
	}
}

// 连接器崩溃、恢复的同时，别的实例在启动、停止，后台在测速、清理。要带 -race 跑才查得出没加锁的读写。
func TestMuxBridgeStateHasNoRace(t *testing.T) {
	for _, engine := range []string{"xray", "sing-box", "mihomo", "mieru"} {
		t.Run(engine, func(t *testing.T) {
			bridge := newRaceBridge(t, engine)
			origin := proxytest.NewOrigin(t)
			proxyURL, key, err := bridge.acquire()
			if err != nil {
				t.Fatal(err)
			}

			ctx, stop := context.WithCancel(context.Background())
			var busy sync.WaitGroup
			for _, work := range []func(){
				func() {
					if url, key, err := bridge.acquire(); err == nil {
						bridge.release(key, bridge.lease(key, url))
					}
				},
				func() { _ = bridge.ensure(ctx) },
				func() { bridge.reclaim(key); bridge.uses(key) },
				bridge.delay,
			} {
				busy.Go(func() {
					for ctx.Err() == nil {
						work()
					}
				})
			}
			for range 2 {
				pid := bridge.pid(key)
				proxytest.KillProcess(t, pid)
				proxytest.Eventually(t, "在原端口恢复", func() bool {
					now := bridge.pid(key)
					return now != 0 && now != pid
				})
			}
			stop()
			busy.Wait()

			if body, err := proxytest.Get(proxyURL, origin.URL); err != nil || body != "ok" {
				t.Fatalf("恢复后原来的端口应当还能访问: %q, %v", body, err)
			}
		})
	}
}
