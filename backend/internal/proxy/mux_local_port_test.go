package proxy

import (
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ant-chrome/backend/internal/config"
	"ant-chrome/mux/proxytest"
)

func newMuxXrayManager(t *testing.T) (*XrayManager, *atomic.Int64) {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.Browser.XrayBinaryPath = proxytest.Kernel(t, "xray")
	manager := NewXrayManager(cfg, t.TempDir())
	t.Cleanup(manager.StopAll)
	died := &atomic.Int64{}
	manager.OnBridgeDied = func(string, error) { died.Add(1) }
	return manager, died
}

func (m *XrayManager) muxPID(key string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	if bridge := m.Bridges[key]; bridge != nil && bridge.Running {
		return bridge.Pid
	}
	return 0
}

// 两个链式代理填了同一个本地端口：后启动的要报错，不能让流量在两个节点之间随机分配。
func TestMuxChainPortSharedByTwoNodes(t *testing.T) {
	for name, concurrent := range map[string]bool{"先后启动": false, "同时启动": true} {
		t.Run(name, func(t *testing.T) {
			manager, _ := newMuxXrayManager(t)
			origin := proxytest.NewOrigin(t)
			port := proxytest.FreePort(t)
			var exits [2]*proxytest.Upstream
			var urls [2]string
			var errs [2]error
			var wg sync.WaitGroup
			for i := range exits {
				exits[i] = proxytest.NewUpstream(t)
				node := proxytest.NewUpstream(t).ChainVia(exits[i], port)
				wg.Add(1)
				start := func() {
					defer wg.Done()
					urls[i], _, errs[i] = manager.AcquireBridge(node, nil, "")
				}
				if concurrent {
					go start()
				} else {
					start()
				}
			}
			wg.Wait()
			winner := 0
			if errs[0] != nil {
				winner = 1
			}
			if errs[winner] != nil || errs[1-winner] == nil || !strings.Contains(errs[1-winner].Error(), "端口") {
				t.Fatalf("应当只有一个启动成功，另一个说明端口被占用: %v / %v", errs[0], errs[1])
			}
			for i := 0; i < 6; i++ {
				if body, err := proxytest.Get(urls[winner], origin.URL); err != nil || body != "ok" {
					t.Fatalf("启动成功的应当能用: %q, %v", body, err)
				}
			}
			if exits[winner].Conns() != 6 || exits[1-winner].Conns() != 0 {
				t.Fatalf("流量走错了节点: 自己的 %d 次，别人的 %d 次", exits[winner].Conns(), exits[1-winner].Conns())
			}
		})
	}
}

// 端口被别的 SOCKS 程序占着：要报错，不能把那个程序当成自己的代理。
func TestMuxChainPortTakenByAnotherProgram(t *testing.T) {
	manager, _ := newMuxXrayManager(t)
	other := proxytest.OpenSocksOn(t, 0)
	node := proxytest.NewUpstream(t).ChainVia(proxytest.NewUpstream(t), other.Port)
	if url, _, err := manager.AcquireBridge(node, nil, ""); err == nil || !strings.Contains(err.Error(), "端口") {
		t.Fatalf("应当报端口被占用，实际 %q %v", url, err)
	}
	other.Close()
	if _, _, err := manager.AcquireBridge(node, nil, ""); err != nil {
		t.Fatalf("端口空出来后应当能启动: %v", err)
	}
}

// 固定端口的节点崩溃后照样在原端口恢复；恢复前端口被别的程序占了，要通知而不是当成恢复成功。
func TestMuxFixedPortRecovery(t *testing.T) {
	manager, died := newMuxXrayManager(t)
	origin := proxytest.NewOrigin(t)
	node := proxytest.NewUpstream(t).ChainVia(proxytest.NewUpstream(t), proxytest.FreePort(t))
	proxyURL, key, err := manager.AcquireBridge(node, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	pid := manager.muxPID(key)
	proxytest.KillProcess(t, pid)
	proxytest.Eventually(t, "原端口恢复", func() bool { now := manager.muxPID(key); return now != 0 && now != pid })
	if body, err := proxytest.Get(proxyURL, origin.URL); err != nil || body != "ok" {
		t.Fatalf("恢复后应当能访问: %q, %v", body, err)
	}

	manager.mu.Lock()
	port := manager.Bridges[key].Port
	manager.mu.Unlock()
	release, err := reserveLocalPort(port, 0) // 占住启动名额，让下面的程序先抢到端口
	if err == nil {
		release()
		t.Fatal("端口正被使用，不应当能预留")
	}
	unlock := lockLocalPort(port)
	proxytest.KillProcess(t, manager.muxPID(key))
	var other *proxytest.Upstream
	proxytest.Eventually(t, "端口空出来", func() bool { return localPortFree(port) })
	other = proxytest.OpenSocksOn(t, port)
	unlock()
	proxytest.Eventually(t, "通知失效", func() bool { return died.Load() == 1 })
	other.Close()
}

// 改了节点但没换端口：旧的已经没人用了，要让出端口，不用等 45 秒空闲回收。
func TestMuxIdleBridgeGivesUpItsPort(t *testing.T) {
	manager, _ := newMuxXrayManager(t)
	port := proxytest.FreePort(t)
	first := proxytest.NewUpstream(t)
	_, key, err := manager.AcquireBridge(first.ChainVia(proxytest.NewUpstream(t), port), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	manager.ReleaseBridge(key)
	begin := time.Now()
	if _, _, err := manager.AcquireBridge(first.ChainVia(proxytest.NewUpstream(t), port), nil, ""); err != nil {
		t.Fatalf("旧节点没人用了，应当让出端口: %v", err)
	}
	if spent := time.Since(begin); spent > 10*time.Second {
		t.Fatalf("让出端口花了 %s", spent)
	}
}

// 程序崩溃或“仅退出应用”后，原来的 xray 还占着链式代理的固定端口。重开程序再启动实例时要能接着用，
// 不能一直报端口被占用；换成别的节点时仍然要报错，浏览器可能还在用原来的节点。
func TestMuxChainPortHeldByLeftoverProcess(t *testing.T) {
	previous, _ := newMuxXrayManager(t)
	port := proxytest.FreePort(t)
	exit := proxytest.NewUpstream(t)
	node := proxytest.NewUpstream(t).ChainVia(exit, port)
	_, key, err := previous.AcquireBridge(node, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	leftover := previous.muxPID(key)

	reopened := NewXrayManager(previous.Config, previous.AppRoot)
	t.Cleanup(reopened.StopAll)
	other := proxytest.NewUpstream(t).ChainVia(exit, port)
	if _, _, err := reopened.AcquireBridge(other, nil, ""); err == nil || !strings.Contains(err.Error(), "已被占用") {
		t.Errorf("别的节点不应当抢走端口: %v", err)
	}
	if previous.muxPID(key) != leftover {
		t.Fatal("别的节点启动时把原来的进程停掉了")
	}

	proxyURL, _, err := reopened.AcquireBridge(node, nil, "")
	if err != nil {
		t.Fatalf("同一个节点应当能重新启动: %v", err)
	}
	if body, err := proxytest.Get(proxyURL, proxytest.NewOrigin(t).URL); err != nil || body == "" {
		t.Errorf("重新启动后代理不通: %q %v", body, err)
	}
}
