//go:build linux

package backend

import (
	"errors"
	"strings"
	"syscall"
	"testing"
	"time"

	"ant-chrome/mux/proxytest"
)

// 停止实例后要等浏览器完全退出才能打包。主进程被强行结束时，管 Cookie 和存储的子进程还会写一会儿。
func TestMuxPackagingWaitsForEveryBrowserProcess(t *testing.T) {
	app := newConnectorFilesApp(t)
	profile := &BrowserProfile{ProfileId: "p", UserDataDir: "p"}
	flag := "--user-data-dir=" + app.browserMgr.ResolveUserDataDir(profile)
	for name, item := range map[string]struct {
		args  []string
		setup func(t *testing.T)
	}{
		"主进程":      {[]string{"chrome", flag}, func(*testing.T) {}},
		"子进程":      {[]string{"chrome", "--type=utility", "--utility-sub-type=network.mojom.NetworkService", flag}, func(*testing.T) {}},
		"系统里没有 ps": {[]string{"chrome", flag}, func(t *testing.T) { t.Setenv("PATH", t.TempDir()) }},
	} {
		t.Run(name, func(t *testing.T) {
			pid := startOrphan(t, idleProcess(item.args...))
			other := startOrphan(t, idleProcess("chrome", flag+"-other")) // 别的实例不用等
			proxytest.Eventually(t, "进程启动", func() bool { return !processGone(pid) && !processGone(other) })
			item.setup(t)
			done := make(chan error, 1)
			go func() { done <- app.muxWaitBrowserExit(profile) }()
			select {
			case err := <-done:
				t.Fatalf("进程还在就不等了: %v", err)
			case <-time.After(500 * time.Millisecond):
			}
			if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("进程退出后应当马上继续")
			}
		})
	}
}

// 查不到进程时不能当成已经退出，否则打进去的可能是写了一半的内容。
func TestMuxPackagingStopsWhenExitIsUnknown(t *testing.T) {
	app := newConnectorFilesApp(t)
	oldFind, oldWait := findBrowserUserDataProcesses, muxBrowserExitWait
	t.Cleanup(func() { findBrowserUserDataProcesses, muxBrowserExitWait = oldFind, oldWait })
	muxBrowserExitWait = 300 * time.Millisecond
	for name, item := range map[string]struct {
		found []browserUserDataProcess
		err   error
		want  string
	}{
		"查找失败":     {nil, errors.New("查询失败"), "查询失败"},
		"主进程一直在":   {[]browserUserDataProcess{{PID: 1, CommandLine: "chrome"}}, nil, "还没有完全退出"},
		"只剩卡住的子进程": {[]browserUserDataProcess{{PID: 1, CommandLine: "chrome --type=crashpad-handler"}}, nil, ""},
	} {
		t.Run(name, func(t *testing.T) {
			findBrowserUserDataProcesses = func(string) ([]browserUserDataProcess, error) { return item.found, item.err }
			err := app.muxWaitBrowserExit(&BrowserProfile{ProfileId: "p", UserDataDir: "p"})
			if (err != nil) != (item.want != "") || err != nil && !strings.Contains(err.Error(), item.want) {
				t.Errorf("得到 %v，应当包含 %q", err, item.want)
			}
		})
	}
}
