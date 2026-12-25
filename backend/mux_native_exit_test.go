//go:build linux

package backend

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"ant-chrome/backend/internal/browser"
	"ant-chrome/backend/internal/launchcode"
	"ant-chrome/mux/kernel/kerneltest"
)

// listenSingleton 补上脚本做不到的一步：真实浏览器开着时，会在数据目录里监听 SingletonSocket。
func listenSingleton(t *testing.T, dataDir string) {
	t.Helper()
	dir, err := os.MkdirTemp("", "s") // 路径太长时不能监听
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	timer := time.AfterFunc(300*time.Millisecond, func() {
		_ = os.Symlink(socket, filepath.Join(dataDir, "SingletonSocket"))
	})
	t.Cleanup(func() { timer.Stop() })
}

// reopenApp 模拟退出后重新打开程序，数据还是原来的。
func reopenApp(t *testing.T, before *App) *App {
	t.Helper()
	before.stopTrackedBrowserProcesses()
	after := NewApp(before.appRoot)
	after.db, after.config = before.db, before.config
	after.browserMgr = browser.NewManager(after.config, after.appRoot)
	after.browserMgr.ProfileDAO = browser.NewSQLiteProfileDAO(after.db.GetConn())
	after.launchServer = launchcode.NewLaunchServer(nil, after, after.browserMgr, 0)
	after.browserMgr.InitData()
	after.recoverBrowserRuntimeStates()
	return after
}

func TestShutdownKeepsNativeBrowserOpen(t *testing.T) {
	for name, bridged := range map[string]bool{"没走代理桥接": false, "走了代理桥接": true} {
		t.Run(name, func(t *testing.T) {
			app, _, bin := newNativeTestApp(t)
			log := installDailyBrowser(t, bin)
			profile, err := app.NativeProfileCreate("chrome", "Default", false)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := app.BrowserInstanceStart(profile.ProfileId); err != nil {
				t.Fatal(err)
			}
			pid := profile.Pid
			t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
			// 在终端里按 Ctrl+C 时，信号会发给同一组的所有进程。
			if group, _ := syscall.Getpgid(pid); group == syscall.Getpgrp() {
				t.Error("浏览器不应和本程序在同一个进程组")
			}
			if bridged {
				app.bindProfileProxyBridge(profile.ProfileId, newProfileProxyBridgeRef(profileProxyBridgeEngineXray, "k", "p", ""))
			}
			// 代理会跟着程序停，只有这种要先问过用户才关。
			if blocked := ShouldBlockClose(app, context.Background()); blocked != bridged {
				t.Errorf("关窗口时先询问 = %v，应为 %v", blocked, bridged)
			}
			app.stopTrackedBrowserProcesses()
			if closed := strings.HasSuffix(log(), "closed\n"); closed != bridged || isProcessAlive(pid) == bridged {
				t.Errorf("退出程序时关闭 = %v，应为 %v: %q", closed, bridged, log())
			}
		})
	}
}

// 退出程序后留下的浏览器，重新打开程序时要认得，不能显示成没有运行。
func TestNativeBrowserIsFoundAfterReopening(t *testing.T) {
	for name, control := range map[string]bool{"不允许控制": false, "允许控制": true} {
		t.Run(name, func(t *testing.T) {
			before, dataDir, bin := newNativeTestApp(t)
			if control {
				kerneltest.Install(t, bin, "google-chrome", true)
			} else {
				installDailyBrowser(t, bin)
				listenSingleton(t, dataDir)
			}
			profile, err := before.NativeProfileCreate("chrome", "Profile 1", control)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := before.BrowserInstanceStart(profile.ProfileId); err != nil {
				t.Fatal(err)
			}
			pid := profile.Pid
			t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })

			after := reopenApp(t, before)
			found := after.browserMgr.Profiles[profile.ProfileId]
			if found == nil || !found.Running || found.Pid != pid || found.DebugReady != control || found.RuntimeWarning != "" {
				t.Fatalf("应当认出还开着的浏览器: %+v", found)
			}
			if again, err := after.BrowserInstanceStart(profile.ProfileId); err != nil || again.Pid != pid {
				t.Errorf("再点打开时应当还是同一个浏览器: %+v, %v", again, err)
			}
			if control {
				if err := after.BrowserSetCookies(profile.ProfileId, []CookieInfo{{Name: "a", Value: "1", Domain: "example.com", Path: "/"}}); err != nil {
					t.Errorf("认回来之后应当还能控制: %v", err)
				}
			}
			if _, err := after.BrowserInstanceStop(profile.ProfileId); err != nil {
				t.Errorf("认回来之后应当能停止: %v", err)
			}
			for deadline := time.Now().Add(3 * time.Second); isProcessAlive(pid); time.Sleep(20 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("停止后浏览器还开着")
				}
			}
		})
	}
}

// 用户自己退出后又从桌面打开的浏览器，不是从这里打开的那个，不能当成它去停止。
func TestNativeBrowserReopenedByUserIsNotClaimed(t *testing.T) {
	before, dataDir, bin := newNativeTestApp(t)
	installDailyBrowser(t, bin)
	listenSingleton(t, dataDir)
	profile, err := before.NativeProfileCreate("chrome", "Default", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := before.BrowserInstanceStart(profile.ProfileId); err != nil {
		t.Fatal(err)
	}
	pid := profile.Pid
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	cookie := filepath.Join(dataDir, "SingletonCookie")
	if err := errors.Join(os.Remove(cookie), os.Symlink("另一次运行", cookie)); err != nil {
		t.Fatal(err)
	}
	after := reopenApp(t, before)
	if found := after.browserMgr.Profiles[profile.ProfileId]; found == nil || found.Running {
		t.Errorf("不应认成从这里打开的: %+v", found)
	}
}

// 认回来的浏览器不是本程序的子进程，它退出后也要更新状态。
func TestFoundNativeBrowserStatusFollowsExit(t *testing.T) {
	before, dataDir, bin := newNativeTestApp(t)
	installDailyBrowser(t, bin)
	listenSingleton(t, dataDir)
	profile, err := before.NativeProfileCreate("chrome", "Default", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := before.BrowserInstanceStart(profile.ProfileId); err != nil {
		t.Fatal(err)
	}
	after := reopenApp(t, before)
	found := after.browserMgr.Profiles[profile.ProfileId]
	if found == nil || !found.Running {
		t.Fatalf("应当认出还开着的浏览器: %+v", found)
	}
	if err := syscall.Kill(found.Pid, syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		after.browserMgr.Mutex.Lock()
		running := found.Running
		after.browserMgr.Mutex.Unlock()
		if !running {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("浏览器退出后仍显示运行中")
		}
	}
}
