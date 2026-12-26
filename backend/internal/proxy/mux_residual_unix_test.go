//go:build !windows

package proxy

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"ant-chrome/backend/internal/config"
	"ant-chrome/mux/proxytest"
)

// startIdleOrphan 启动一个不属于测试程序、什么也不做的进程，只是命令行长这样。
func startIdleOrphan(t *testing.T, args ...string) int {
	t.Helper()
	output, err := exec.Command("sh", append([]string{"-c", `sh -c "while :; do sleep 1; done" "$@" >/dev/null 2>&1 & echo $!`, "sh"}, args...)...).Output()
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(output)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	proxytest.Eventually(t, "命令行能查到", func() bool { return slices.Contains(processesEndingWith(strings.Join(args, " ")), pid) })
	return pid
}

func orphanGone(pid int) bool { return syscall.Kill(pid, 0) != nil }

// leftoverConfig 写一份连接器配置，返回节点的 key 和配置路径。
func leftoverConfig(t *testing.T, manager *XrayManager) (key, path string) {
	t.Helper()
	key = strings.Repeat("a", 64)
	path = filepath.Join(manager.resolveWorkdir(key), "xray-config.json")
	if err := makePrivateDir(filepath.Dir(path)); err != nil {
		t.Fatal(err)
	}
	if err := writePrivateFile(path, []byte("{}")); err != nil {
		t.Fatal(err)
	}
	return key, path
}

func newLeftoverManager(t *testing.T) *XrayManager {
	cfg := config.DefaultConfig()
	cfg.Browser.UserDataRoot = filepath.Join(t.TempDir(), "data")
	return &XrayManager{Config: cfg, AppRoot: t.TempDir()}
}

// 用户正用编辑器看着配置文件时，不能把编辑器当成上次留下的 xray 停掉。
func TestMuxViewersOfConnectorConfigAreNotStopped(t *testing.T) {
	manager := newLeftoverManager(t)
	key, path := leftoverConfig(t, manager)
	editor, viewer := startIdleOrphan(t, "vim", path), startIdleOrphan(t, "less", "-f", path)
	leftover := startIdleOrphan(t, "/opt/xray", "run", "-c", path)
	manager.stopLeftover(key)
	proxytest.Eventually(t, "上次留下的 xray 停掉", func() bool { return orphanGone(leftover) })
	StopResidualConnectors([]string{filepath.Dir(filepath.Dir(path))})
	time.Sleep(200 * time.Millisecond)
	if orphanGone(editor) || orphanGone(viewer) {
		t.Fatal("停掉了正在看配置文件的程序")
	}
}

// 端口查出来是空的，说明没查到，不是没人用。有浏览器在用本机代理时，说不准用的就是它，不能停。
func TestMuxConnectorWithUnknownPortsIsKept(t *testing.T) {
	_, path := leftoverConfig(t, newLeftoverManager(t))
	workdirs := []string{filepath.Dir(filepath.Dir(path))}
	connector := startIdleOrphan(t, "/opt/xray", "run", "-c", path)
	browser := startIdleOrphan(t, "chrome", "--proxy-server=socks5://127.0.0.1:1")
	StopResidualConnectors(workdirs)
	time.Sleep(200 * time.Millisecond)
	if orphanGone(connector) {
		t.Fatal("查不到端口，又有浏览器在用本机代理，不应当停")
	}
	if err := syscall.Kill(browser, syscall.SIGKILL); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	proxytest.Eventually(t, "浏览器退出", func() bool { return orphanGone(browser) })
	if processes, _ := listProcesses(); len(browserProxyPorts(processes)) > 0 {
		return // 这台机器上另有浏览器在用本机代理，后半段测不了
	}
	StopResidualConnectors(workdirs)
	proxytest.Eventually(t, "没有浏览器用本机代理时停掉", func() bool { return orphanGone(connector) })
}
