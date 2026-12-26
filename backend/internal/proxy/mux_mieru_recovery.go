package proxy

import (
	"context"
	"fmt"
	"time"

	"ant-chrome/backend/internal/logger"
)

// mieru 崩溃后的恢复，规则和 xray、sing-box 一样：还有实例在用就在原端口重新启动，恢复不了时通知。

// alive 表示进程还在，可以给新的实例用。
func (b *MieruBridge) alive() bool {
	return b.Running && !b.Stopping && !exitedAfterReady(b.ExitDone)
}

// waitReady 等本地端口就绪。进程提前退出时马上返回，也不把别的程序的应答当成它的。
func (b *MieruBridge) waitReady(ctx context.Context) error {
	waitCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-b.ExitDone:
			cancel()
		case <-waitCtx.Done():
		}
	}()
	err := waitSocks5ReadyContext(waitCtx, "127.0.0.1", b.SocksPort, mieruBridgeStartTTL)
	if ctx.Err() == nil && exitedAfterReady(b.ExitDone) {
		if exitErr := b.exitErr(); exitErr != nil {
			return fmt.Errorf("mieru 进程提前退出: %w", exitErr)
		}
		return fmt.Errorf("mieru 进程提前退出")
	}
	return err
}

func (m *MieruManager) reuseOrWaitBridge(ctx context.Context, key string, pin bool) (string, bool, error) {
	return reuseOrWaitBridge(ctx, func() (string, bool) { return m.tryReuseBridge(key, pin) }, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.Bridges[key] != nil
	})
}

func (m *MieruManager) watchBridge(bridge *MieruBridge, key string) {
	<-bridge.ExitDone
	m.mu.Lock()
	bridge.Running = false
	unexpected := m.Bridges[key] == bridge && !bridge.Stopping
	recovering := unexpected && bridge.RefCount > 0
	if m.Bridges[key] == bridge && !recovering {
		delete(m.Bridges, key)
	}
	m.mu.Unlock()

	if recovering {
		log := logger.New("Mieru")
		log.Warn("mieru 进程退出，尝试同端口恢复", logger.F("key", shortBridgeKey(key)), logger.F("port", bridge.SocksPort))
		err := m.recoverBridge(log, bridge)
		if err == nil {
			return
		}
		log.Error("mieru 同端口恢复失败", logger.F("key", shortBridgeKey(key)), logger.F("port", bridge.SocksPort), logger.F("error", err.Error()))
		m.mu.Lock()
		unexpected = m.Bridges[key] == bridge
		if unexpected {
			delete(m.Bridges, key)
		}
		m.mu.Unlock()
	}
	if unexpected && m.OnBridgeDied != nil {
		m.OnBridgeDied(key, fmt.Errorf("mieru 桥接进程意外退出"))
	}
}

// recoverBridge 用原来的配置文件在原端口重新启动，引用数和编号都接着用。
func (m *MieruManager) recoverBridge(log *logger.Logger, bridge *MieruBridge) error {
	binaryPath, err := m.resolveBinary()
	if err != nil {
		return err
	}
	for _, port := range []int{bridge.SocksPort, bridge.RpcPort} {
		releasePort, err := reserveLocalPort(port, localPortRestartWait)
		if err != nil {
			return err
		}
		defer releasePort()
	}
	restarted, err := m.startBridge(context.Background(), log, bridge.NodeKey, binaryPath, bridge.ConfigPath, bridge.SocksPort, bridge.RpcPort, 1)
	if err != nil {
		return err
	}
	m.mu.Lock()
	if m.Bridges[bridge.NodeKey] != bridge {
		// 恢复期间实例都停了，或者程序正在退出，不再需要。
		restarted.Stopping = true
		m.mu.Unlock()
		m.stopBridgeProcess(restarted)
		return nil
	}
	restarted.RefCount, restarted.Lease, restarted.LastUsedAt = bridge.RefCount, bridge.Lease, time.Now()
	m.Bridges[bridge.NodeKey] = restarted
	m.mu.Unlock()
	log.Info("mieru 已同端口恢复", logger.F("key", shortBridgeKey(bridge.NodeKey)), logger.F("port", restarted.SocksPort), logger.F("pid", restarted.Pid))
	go m.watchBridge(restarted, bridge.NodeKey)
	return nil
}

// StopBridges 停掉所有 mieru，空闲回收继续运行，之后还能再启动。
func (m *MieruManager) StopBridges() {
	m.mu.Lock()
	bridges := make([]*MieruBridge, 0, len(m.Bridges))
	for _, bridge := range m.Bridges {
		if bridge != nil {
			bridge.Stopping = true
			bridges = append(bridges, bridge)
		}
	}
	m.Bridges = make(map[string]*MieruBridge)
	m.mu.Unlock()
	for _, bridge := range bridges {
		m.stopBridgeProcess(bridge)
	}
}
