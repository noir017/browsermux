package proxy

import (
	"os"
	"sync/atomic"
	"testing"

	"ant-chrome/backend/internal/config"
	"ant-chrome/mux/proxytest"
)

func newMuxSingBoxManager(t *testing.T) (*SingBoxManager, *atomic.Int64) {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.Browser.SingBoxBinaryPath = proxytest.Kernel(t, "sing-box")
	manager := NewSingBoxManager(cfg, t.TempDir())
	t.Cleanup(manager.StopAll)
	died := &atomic.Int64{}
	manager.OnBridgeDied = func(string, error) { died.Add(1) }
	return manager, died
}

func (m *SingBoxManager) muxSnapshot(key string) (pid, port, refs int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if bridge := m.Bridges[key]; bridge != nil && bridge.Running {
		return bridge.Pid, bridge.Port, bridge.RefCount
	}
	return 0, 0, 0
}

// sing-box 崩溃后要在原端口恢复：浏览器启动后不能换代理地址，换了端口等于断网。
func TestMuxSingBoxRecoversOnSamePortAfterCrash(t *testing.T) {
	manager, died := newMuxSingBoxManager(t)
	node, stopNode := proxytest.AnyTLSUpstream(t, manager.Config.Browser.SingBoxBinaryPath)
	origin := proxytest.NewOrigin(t)

	proxyURL, key, err := manager.AcquireBridge(node, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := manager.AcquireBridge(node, nil, ""); err != nil {
		t.Fatal(err)
	}
	if body, err := proxytest.Get(proxyURL, origin.URL); err != nil || body != "ok" {
		t.Fatalf("崩溃前应当能访问: %q, %v", body, err)
	}
	pid, port, _ := manager.muxSnapshot(key)
	proxytest.KillProcess(t, pid)
	proxytest.Eventually(t, "sing-box 在原端口恢复", func() bool {
		newPID, newPort, refs := manager.muxSnapshot(key)
		return newPID != 0 && newPID != pid && newPort == port && refs == 2
	})
	if body, err := proxytest.Get(proxyURL, origin.URL); err != nil || body != "ok" {
		t.Fatalf("恢复后应当能访问: %q, %v", body, err)
	}
	if died.Load() != 0 {
		t.Fatalf("已经恢复，不应当通知失效，实际 %d 次", died.Load())
	}

	hits := origin.Hits()
	stopNode()
	if body, err := proxytest.Get(proxyURL, origin.URL); err == nil {
		t.Fatalf("节点下线后不应当还能访问: %q", body)
	}
	if origin.Hits() != hits {
		t.Fatal("节点下线后请求直连到了网站")
	}
}

// 恢复不了时要通知，记录也要清掉，并且不能变成直连。
func TestMuxSingBoxReportsUnrecoverableCrash(t *testing.T) {
	manager, died := newMuxSingBoxManager(t)
	node, _ := proxytest.AnyTLSUpstream(t, manager.Config.Browser.SingBoxBinaryPath)
	origin := proxytest.NewOrigin(t)
	proxyURL, key, err := manager.AcquireBridge(node, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	pid, _, _ := manager.muxSnapshot(key)
	if err := os.Remove(manager.Config.Browser.SingBoxBinaryPath); err != nil {
		t.Fatal(err)
	}
	proxytest.KillProcess(t, pid)
	proxytest.Eventually(t, "收到失效通知", func() bool { return died.Load() > 0 })
	manager.mu.Lock()
	left := len(manager.Bridges)
	manager.mu.Unlock()
	if died.Load() != 1 || left != 0 {
		t.Fatalf("应当通知一次并清掉记录，实际通知 %d 次，剩 %d 条", died.Load(), left)
	}
	if body, err := proxytest.Get(proxyURL, origin.URL); err == nil || origin.Hits() != 0 {
		t.Fatalf("连接器停了以后不应当还能访问: %q, 网站收到 %d 次", body, origin.Hits())
	}
}
