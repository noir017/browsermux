package proxy

import (
	"fmt"
	"net"
	"sync"
	"time"
)

// xray 在 Linux 上允许多个进程同时监听一个端口，连接随机分给它们；就绪检查只看端口有没有 SOCKS 应答，
// 分不清应答的是不是自己启动的进程。所以启动前先独占监听一次，占不到就不启动。
//
// 同一个端口的启动排队进行：从检查到新进程监听成功之间，不能有另一个启动也通过检查。

// localPortRestartWait 是在原端口重新启动时，等旧进程放开端口的时间。
const localPortRestartWait = 3 * time.Second

var localPortLocks sync.Map // 端口 → *sync.Mutex

func lockLocalPort(port int) (unlock func()) {
	value, _ := localPortLocks.LoadOrStore(port, &sync.Mutex{})
	lock := value.(*sync.Mutex)
	lock.Lock()
	return lock.Unlock
}

func localPortFree(port int) bool {
	listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return false
	}
	_ = listener.Close()
	return true
}

// reserveLocalPort 确认端口没有被占用，并拦住同一端口的其他启动，直到调用 release。
func reserveLocalPort(port int, wait time.Duration) (release func(), err error) {
	unlock := lockLocalPort(port)
	for deadline := time.Now().Add(wait); !localPortFree(port); time.Sleep(50 * time.Millisecond) {
		if !time.Now().Before(deadline) {
			unlock()
			return nil, fmt.Errorf("本地端口 %d 已被占用（可能是别的代理节点或别的程序），请换一个端口，或者先停掉占用它的程序", port)
		}
	}
	return unlock, nil
}

// reservePort 启动 xray 前预留端口。上一个用这个端口的节点已经没有实例在用时，让它先让出来。
func (m *XrayManager) reservePort(key string, port int) (release func(), err error) {
	wait := time.Second // 刚停掉的进程要一点时间才放开端口
	m.mu.Lock()
	for otherKey, bridge := range m.Bridges {
		if bridge == nil || bridge.Port != port {
			continue
		}
		if otherKey == key {
			wait = localPortRestartWait // 在原端口恢复
		} else if bridge.RefCount <= 0 {
			bridge.Stopping = true
			delete(m.Bridges, otherKey)
			m.stopBridgeProcess(bridge)
			wait = localPortRestartWait
		}
	}
	started := m.Bridges[key] != nil
	m.mu.Unlock()
	if !started && !localPortFree(port) {
		m.stopLeftover(key)
	}
	return reserveLocalPort(port, wait)
}

// exitedAfterReady 端口有应答但进程已经退出，说明应答的不是它。
// 判断进程还在不在只能用它，不能看 Cmd.ProcessState：那个字段由等进程退出的协程写，没有锁。
func exitedAfterReady(exitDone <-chan struct{}) bool {
	select {
	case <-exitDone:
		return true
	default:
		return false
	}
}

// CheckChainLocalPorts 检查链式代理的本地端口是否和别的节点重复。只检查新增的和改过的，
// 以前就重复的不拦，免得别的改动也保存不了；它们启动时会报错。
func CheckChainLocalPorts(name func(int) string, configs []string, changed func(int) bool) error {
	users := map[int][]int{}
	for index, src := range configs {
		if !IsChainSocks5Proxy(src) {
			continue
		}
		if cfg, err := ParseChainSocks5Config(src); err == nil && cfg.LocalPort > 0 {
			users[cfg.LocalPort] = append(users[cfg.LocalPort], index)
		}
	}
	for port, indexes := range users {
		for _, index := range indexes {
			if !changed(index) {
				continue
			}
			for _, other := range indexes {
				// 配置完全相同的共用一个进程，不冲突。
				if normalizeNodeScheme(configs[other]) != normalizeNodeScheme(configs[index]) {
					return fmt.Errorf("「%s」和「%s」的本地监听端口都是 %d，请换一个", name(index), name(other), port)
				}
			}
		}
	}
	return nil
}
