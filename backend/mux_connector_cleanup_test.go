//go:build !windows

package backend

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"ant-chrome/mux/proxytest"
)

// startOrphan 启动一个不属于本程序的进程，就像上次运行留下的一样。
func startOrphan(t *testing.T, like *exec.Cmd) int {
	t.Helper()
	cmd := exec.Command("sh", append([]string{"-c", `"$0" "$@" >/dev/null 2>&1 & echo $!`}, like.Args...)...)
	cmd.Dir, cmd.Env = like.Dir, like.Env
	output, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(output)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	return pid
}

// idleProcess 什么也不做，只是命令行里带着这些参数。
func idleProcess(args ...string) *exec.Cmd {
	return &exec.Cmd{Args: append([]string{"sh", "-c", "while :; do sleep 1; done"}, args...)}
}

func processGone(pid int) bool { return syscall.Kill(pid, 0) != nil }

// 程序崩溃后留下的连接器：浏览器还在用的不能停，没人用的要停，不能碰别的程序。
func TestMuxResidualConnectorsAreStopped(t *testing.T) {
	forEachBridgeEngine(t, func(t *testing.T, env *bridgeCrashEnv) {
		key := env.start("A").Key
		cmd := *env.command(key)
		env.stop("A", key)
		if env.online("A") {
			t.Fatal("连接器应当已经停了")
		}
		leftover := startOrphan(t, &cmd)
		proxytest.Eventually(t, "留下的连接器还能用", func() bool { return env.online("A") })

		// 别的程序：打开了配置文件的，和用户自己在别的目录里开的 mieru。
		config := cmd.Args[len(cmd.Args)-1]
		strangers := []int{
			startOrphan(t, idleProcess("editor", config)),
			startOrphan(t, idleProcess("/opt/mieru", "run")),
		}

		port := env.urls["A"][strings.LastIndex(env.urls["A"], ":")+1:]
		browser := startOrphan(t, idleProcess("chrome", "--proxy-server="+env.urls["A"], "--user-data-dir=/x"))
		env.app.runRuntimeCleanupOnce()
		if processGone(leftover) || !env.online("A") {
			t.Fatalf("浏览器还在用端口 %s，不应当停掉连接器", port)
		}

		if err := syscall.Kill(browser, syscall.SIGKILL); err != nil {
			t.Fatal(err)
		}
		proxytest.Eventually(t, "浏览器退出", func() bool { return processGone(browser) })
		env.start("B") // 这次启动的不能停
		env.app.runRuntimeCleanupOnce()
		proxytest.Eventually(t, "没人用的连接器停掉", func() bool { return processGone(leftover) })
		if !env.online("B") {
			t.Fatal("这次启动的连接器被停掉了")
		}
		for _, pid := range strangers {
			if processGone(pid) {
				t.Fatal("停掉了别的程序")
			}
		}
		hits := env.origin.Hits()
		if env.online("A") || env.origin.Hits() != hits {
			t.Fatal("连接器停了以后不应当还能访问")
		}

		// 退出程序时也清，这时浏览器已经关了。
		again := startOrphan(t, &cmd)
		time.Sleep(200 * time.Millisecond)
		env.app.stopRuntimeServices()
		proxytest.Eventually(t, "退出程序时停掉", func() bool { return processGone(again) })
	})
}

// 配置被清掉以后，同一个节点再启动时重新生成，照样走代理；节点不通时不能直连。
func TestMuxConnectorsStartAfterConfigsAreRemoved(t *testing.T) {
	forEachBridgeEngine(t, func(t *testing.T, env *bridgeCrashEnv) {
		key := env.start("A").Key
		dir := env.command(key).Dir
		env.stop("A", key)
		old := time.Now().AddDate(0, 0, -10)
		files, err := os.ReadDir(dir)
		if err != nil || len(files) == 0 {
			t.Fatal(files, err)
		}
		for _, file := range files {
			if err := os.Chtimes(filepath.Join(dir, file.Name()), old, old); err != nil {
				t.Fatal(err)
			}
		}
		env.app.muxPruneConnectorFiles(connectorDirInUse("windows"))
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			left, _ := os.ReadDir(dir)
			t.Fatalf("过期的配置应当删干净，还剩 %v", left)
		}
		env.start("A")
		if !env.online("A") {
			t.Fatal("清理后再启动应当能访问")
		}
		hits := env.origin.Hits()
		env.stopNode()
		if env.online("A") || env.origin.Hits() != hits {
			t.Fatal("节点下线后请求不应当到达网站")
		}
	})
}
