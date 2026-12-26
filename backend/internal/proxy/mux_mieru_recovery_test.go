package proxy

import (
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"ant-chrome/backend/internal/config"
	"ant-chrome/mux/proxytest"
)

func newMuxMieruManager(t *testing.T) (*MieruManager, *atomic.Int64) {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.Browser.MieruBinaryPath = proxytest.FakeMieru(t)
	manager := NewMieruManager(cfg, t.TempDir())
	t.Cleanup(manager.Stop)
	died := &atomic.Int64{}
	manager.OnBridgeDied = func(string, error) { died.Add(1) }
	return manager, died
}

func (m *MieruManager) muxSnapshot(key string) (pid, port, refs int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if bridge := m.Bridges[key]; bridge != nil && bridge.alive() {
		return bridge.Pid, bridge.SocksPort, bridge.RefCount
	}
	return 0, 0, 0
}

// mieru 崩溃后要在原端口恢复：浏览器启动后不能换代理地址，换了端口等于断网。
func TestMuxMieruRecoversOnSamePortAfterCrash(t *testing.T) {
	manager, died := newMuxMieruManager(t)
	upstream, origin := proxytest.NewUpstream(t), proxytest.NewOrigin(t)
	node := proxytest.MieruNode(upstream)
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
	proxytest.Eventually(t, "mieru 在原端口恢复", func() bool {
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
	upstream.Close()
	if body, err := proxytest.Get(proxyURL, origin.URL); err == nil || origin.Hits() != hits {
		t.Fatalf("节点下线后不应当还能访问: %q, 网站多收到 %d 次", body, origin.Hits()-hits)
	}
}

// 恢复不了时要通知，记录也要清掉，并且不能变成直连。
func TestMuxMieruReportsUnrecoverableCrash(t *testing.T) {
	for name, crash := range map[string]func(t *testing.T, m *MieruManager, pid, port int){
		"内核文件不见了": func(t *testing.T, m *MieruManager, pid, _ int) {
			if err := os.Remove(m.Config.Browser.MieruBinaryPath); err != nil {
				t.Fatal(err)
			}
			proxytest.KillProcess(t, pid)
		},
		"端口被别的程序占了": func(t *testing.T, _ *MieruManager, pid, port int) {
			unlock := lockLocalPort(port) // 拦住恢复，直到别的程序占好端口
			defer unlock()
			proxytest.KillProcess(t, pid)
			proxytest.Eventually(t, "端口空出来", func() bool { return localPortFree(port) })
			proxytest.OpenSocksOn(t, port)
		},
	} {
		t.Run(name, func(t *testing.T) {
			manager, died := newMuxMieruManager(t)
			upstream, origin := proxytest.NewUpstream(t), proxytest.NewOrigin(t)
			_, key, err := manager.AcquireBridge(proxytest.MieruNode(upstream), nil, "")
			if err != nil {
				t.Fatal(err)
			}
			pid, port, _ := manager.muxSnapshot(key)
			crash(t, manager, pid, port)
			proxytest.Eventually(t, "收到失效通知", func() bool { return died.Load() > 0 })
			manager.mu.Lock()
			left := len(manager.Bridges)
			manager.mu.Unlock()
			if died.Load() != 1 || left != 0 {
				t.Fatalf("应当通知一次并清掉记录，实际通知 %d 次，剩 %d 条", died.Load(), left)
			}
			if origin.Hits() != 0 {
				t.Fatalf("没有人访问网站，网站却收到 %d 次请求", origin.Hits())
			}
		})
	}
}

// 恢复备份时先停掉连接器，之后还要能接着用；退出程序时全部停掉。
func TestMuxMieruStopsAndStartsAgain(t *testing.T) {
	manager, died := newMuxMieruManager(t)
	upstream, origin := proxytest.NewUpstream(t), proxytest.NewOrigin(t)
	node := proxytest.MieruNode(upstream)
	start := func() string {
		t.Helper()
		proxyURL, _, err := manager.AcquireBridge(node, nil, "")
		if err != nil {
			t.Fatal(err)
		}
		if body, err := proxytest.Get(proxyURL, origin.URL); err != nil || body != "ok" {
			t.Fatalf("应当能访问: %q, %v", body, err)
		}
		return proxyURL
	}
	for _, step := range []struct {
		name string
		stop func()
	}{{"恢复备份", manager.StopBridges}, {"退出程序", manager.Stop}} {
		name := step.name
		proxyURL, hits := start(), origin.Hits()
		step.stop()
		if body, err := proxytest.Get(proxyURL, origin.URL); err == nil || origin.Hits() != hits {
			t.Fatalf("%s后 mieru 应当已经停了，实际还能访问: %q", name, body)
		}
		select {
		case <-manager.stopCh:
			if name == "恢复备份" {
				t.Fatal("恢复备份后空闲回收不能停，否则之后起的 mieru 没人回收")
			}
		default:
			if name == "退出程序" {
				t.Fatal("退出程序时空闲回收应当停掉")
			}
		}
	}
	if died.Load() != 0 {
		t.Fatalf("主动停掉的不应当通知失效，实际 %d 次", died.Load())
	}
	if matches, _ := filepath.Glob(filepath.Join(manager.WorkdirRoot(), "*", "client.json")); len(matches) != 1 {
		t.Fatalf("配置文件应当还在，留给定期清理: %v", matches)
	}
}
