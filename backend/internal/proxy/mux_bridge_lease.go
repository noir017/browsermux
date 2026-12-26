package proxy

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"time"
)

// 多个实例共用一个连接器进程，靠引用数决定什么时候回收。引用数只对那一次启动有效：
// 进程崩溃后重新启动的是另一个进程，旧实例释放时不能去减它的引用数，否则会把别人正在用的停掉。
// Lease 就是这次启动的编号。在原端口恢复时沿用原编号，因为已经打开的浏览器会继续用它。

var bridgeLeaseSeq atomic.Uint64

func nextBridgeLease() uint64 { return bridgeLeaseSeq.Add(1) }

// bridgeLeaseReleased 表示这个引用属于更早的一次启动，不用再减。没有给编号时按老办法处理。
func bridgeLeaseReleased(current uint64, lease []uint64) bool {
	return len(lease) > 0 && lease[0] != current
}

func bridgeServesURL(port int, proxyURL string) bool {
	return strings.HasSuffix(proxyURL, fmt.Sprintf(":%d", port))
}

// BridgeLease 返回 proxyURL 对应的那次启动的编号，释放时原样带回；进程已经不在时返回 0。
func (m *XrayManager) BridgeLease(key, proxyURL string) uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if bridge := m.Bridges[key]; bridge != nil && bridgeServesURL(bridge.Port, proxyURL) {
		return bridge.Lease
	}
	return 0
}

func (m *SingBoxManager) BridgeLease(key, proxyURL string) uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if bridge := m.Bridges[key]; bridge != nil && bridgeServesURL(bridge.Port, proxyURL) {
		return bridge.Lease
	}
	return 0
}

func (m *ClashManager) BridgeLease(key, proxyURL string) uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if bridge := m.NodeBridges[key]; bridge != nil && bridgeServesURL(bridge.Port, proxyURL) {
		return bridge.Lease
	}
	return 0
}

func (m *MieruManager) BridgeLease(key, proxyURL string) uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if bridge := m.Bridges[key]; bridge != nil && bridgeServesURL(bridge.SocksPort, proxyURL) {
		return bridge.Lease
	}
	return 0
}

// BridgePID 返回正在运行的连接器进程号，没有时返回 0。
func (m *XrayManager) BridgePID(key string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	if bridge := m.Bridges[key]; bridge != nil && bridge.Running {
		return bridge.Pid
	}
	return 0
}

func (m *SingBoxManager) BridgePID(key string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	if bridge := m.Bridges[key]; bridge != nil && bridge.Running {
		return bridge.Pid
	}
	return 0
}

func (m *ClashManager) BridgePID(key string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	if bridge := m.NodeBridges[key]; bridge != nil && bridge.Running {
		return bridge.Pid
	}
	return 0
}

// runningControllerPort 返回 mihomo 控制端口，进程不在时返回 0。
func (m *ClashManager) runningControllerPort(key string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	if bridge := m.NodeBridges[key]; bridge != nil && bridge.Running {
		return bridge.ControllerPort
	}
	return 0
}

func (m *MieruManager) BridgePID(key string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	if bridge := m.Bridges[key]; bridge != nil && bridge.Running {
		return bridge.Pid
	}
	return 0
}

// reuseOrWaitBridge 复用现有进程。进程崩溃但还有实例在用时，等它在原端口恢复，
// 不另起一个：另起的端口不同，已经打开的浏览器换不过去。
// 约定：tryReuse 返回 false 之后记录仍然在，就表示正在恢复。
func reuseOrWaitBridge(ctx context.Context, tryReuse func() (string, bool), recovering func() bool) (string, bool, error) {
	for {
		if proxyURL, reused := tryReuse(); reused {
			return proxyURL, true, nil
		}
		if !recovering() {
			return "", false, nil
		}
		select {
		case <-ctx.Done():
			return "", false, ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func (m *XrayManager) reuseOrWaitBridge(ctx context.Context, key string, pin bool) (string, bool, error) {
	return reuseOrWaitBridge(ctx, func() (string, bool) { return m.tryReuseBridge(key, pin) }, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.Bridges[key] != nil
	})
}

func (m *SingBoxManager) reuseOrWaitBridge(ctx context.Context, key string, pin bool) (string, bool, error) {
	return reuseOrWaitBridge(ctx, func() (string, bool) { return m.tryReuseBridge(key, pin) }, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.Bridges[key] != nil
	})
}

func (m *ClashManager) reuseOrWaitBridge(ctx context.Context, key string, pin bool) (string, bool, error) {
	return reuseOrWaitBridge(ctx, func() (string, bool) {
		proxyURL, reused, _ := m.tryReuseMihomoNodeBridgeContext(ctx, key, pin)
		return proxyURL, reused
	}, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.NodeBridges[key] != nil
	})
}

// recoverMihomoNodeBridge 用原来的配置文件在原端口重新启动，引用数和编号都接着用。
func (m *ClashManager) recoverMihomoNodeBridge(bridge *MihomoNodeBridge) error {
	binaryPath, err := m.resolveMihomoBinary()
	if err != nil {
		return err
	}
	for _, port := range []int{bridge.Port, bridge.ControllerPort} {
		releasePort, err := reserveLocalPort(port, localPortRestartWait)
		if err != nil {
			return err
		}
		defer releasePort()
	}
	restarted, err := m.startMihomoNodeBridge(context.Background(), bridge.NodeKey, binaryPath, bridge.ConfigPath, bridge.Port, bridge.ControllerPort)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.NodeBridges[bridge.NodeKey] != bridge {
		// 恢复期间实例都停了，不再需要。
		restarted.Running = false
		_ = restarted.Cmd.Process.Kill()
		return nil
	}
	if !restarted.Running {
		return fmt.Errorf("mihomo 恢复后又退出了")
	}
	restarted.RefCount, restarted.Lease = bridge.RefCount, bridge.Lease
	m.NodeBridges[bridge.NodeKey] = restarted
	return nil
}
