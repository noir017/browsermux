//go:build linux

package native

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

func write(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

// newHome 准备一个只装了 Chrome 的用户目录，返回数据目录和程序目录。
func newHome(t *testing.T) (dataDir, bin string) {
	t.Helper()
	home := t.TempDir()
	bin = filepath.Join(home, "bin")
	t.Setenv("HOME", home)
	t.Setenv("PATH", bin)
	t.Setenv("CHROME_CONFIG_HOME", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("XDG_DATA_DIRS", filepath.Join(home, "system"))
	dataDir = filepath.Join(home, ".config", "google-chrome")
	for _, dir := range []string{"Default", "Profile 2", "Profile 10"} {
		if err := os.MkdirAll(filepath.Join(dataDir, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write(t, filepath.Join(dataDir, "Local State"), `{"profile":{"info_cache":{
		"Profile 10":{"name":"十"},"Profile 2":{"name":"二","user_name":"two@example.com"},"Default":{"name":"一"},
		"Profile 3":{"name":"目录已删除"},"../evil":{"name":"越界"}}}}`, 0o644)
	write(t, filepath.Join(bin, "google-chrome"), "#!/bin/sh\n", 0o755)
	return dataDir, bin
}

func TestListFindsInstalledBrowsersAndUsers(t *testing.T) {
	dataDir, bin := newHome(t)
	browsers := List()
	if len(browsers) != 1 || browsers[0].ID != "chrome" || browsers[0].DataDir != dataDir {
		t.Fatalf("浏览器列表: %+v", browsers)
	}
	if !slices.Equal(browsers[0].Command, []string{filepath.Join(bin, "google-chrome")}) {
		t.Errorf("没有桌面菜单时应使用 PATH 里的程序: %q", browsers[0].Command)
	}
	users := browsers[0].Users()
	want := []User{{"Default", "一", ""}, {"Profile 2", "二", "two@example.com"}, {"Profile 10", "十", ""}}
	if !slices.Equal(users, want) {
		t.Errorf("用户列表: %+v", users)
	}

	if err := os.Remove(filepath.Join(bin, "google-chrome")); err != nil {
		t.Fatal(err)
	}
	if browser, ok := Find("chrome"); ok {
		t.Errorf("只剩数据目录、程序已卸载时不应列出: %+v", browser)
	}
}

func TestCommandComesFromDesktopEntry(t *testing.T) {
	newHome(t)
	home := os.Getenv("HOME")
	command := func() []string {
		browser, _ := Find("chrome")
		return browser.Command
	}
	write(t, filepath.Join(home, "system", "applications", "google-chrome.desktop"),
		"[Desktop Entry]\nExec=/usr/bin/google-chrome-stable %U\n", 0o644)
	if got := command(); !slices.Equal(got, []string{"/usr/bin/google-chrome-stable"}) {
		t.Errorf("系统菜单: %q", got)
	}
	write(t, filepath.Join(home, ".local", "share", "applications", "google-chrome.desktop"),
		"[Desktop Action new]\nExec=/usr/bin/google-chrome-stable --incognito\n[Desktop Entry]\nName=x\nExec=\"/usr/bin/google-chrome-stable\" --a=1 \"--b=x y\" 100%% %U\n", 0o644)
	if got := command(); !slices.Equal(got, []string{"/usr/bin/google-chrome-stable", "--a=1", "--b=x y", "100%"}) {
		t.Errorf("用户自己的菜单应当优先，并保留参数: %q", got)
	}
	write(t, filepath.Join(home, ".local", "share", "applications", "google-chrome.desktop"),
		"[Desktop Entry]\nExec=/usr/bin/flatpak run com.google.Chrome\n", 0o644)
	if got := command(); !slices.Equal(got, []string{"/usr/bin/google-chrome-stable"}) {
		t.Errorf("Flatpak 版数据目录不同，应当跳过: %q", got)
	}
}

func TestBuild(t *testing.T) {
	browser := Browser{DataDir: "/data", Command: []string{"/bin/chrome", "--ime"}}
	path, args, env := browser.Build(Launch{UserDir: "Profile 2", URLs: []string{"https://example.com", "--remote-debugging-port=1", " "}})
	if path != "/bin/chrome" || !slices.Equal(args, []string{"--ime", "--profile-directory=Profile 2", "https://example.com"}) {
		t.Errorf("没有允许控制时不能多出参数，网址也不能变成参数: %q %q", path, args)
	}
	if slices.ContainsFunc(env, func(item string) bool {
		return strings.HasPrefix(item, "CHROME_CONFIG_HOME=") && item != "CHROME_CONFIG_HOME="+os.Getenv("CHROME_CONFIG_HOME")
	}) {
		t.Error("没有允许控制时不应改环境变量")
	}
	_, args, env = browser.Build(Launch{UserDir: "Default", DebugPort: 9333, OtherConfigDir: "/other"})
	if !slices.Equal(args, []string{"--ime", "--profile-directory=Default", "--user-data-dir=/data", "--remote-debugging-port=9333"}) || !slices.Contains(env, "CHROME_CONFIG_HOME=/other") {
		t.Errorf("允许控制时的参数: %q", args)
	}
	if _, args, _ := browser.Build(Launch{UserDir: "Default", ProxyServer: "socks5://127.0.0.1:1080"}); !slices.Equal(args[2:], []string{"--proxy-server=socks5://127.0.0.1:1080", "--webrtc-ip-handling-policy=disable_non_proxied_udp"}) {
		t.Errorf("走代理时的参数: %q", args)
	}
	if !Owns(&exec.Cmd{Env: env}) || Owns(&exec.Cmd{Env: []string{"BROWSERMUX_NATIVE=1"}}) || Owns(&exec.Cmd{}) {
		t.Error("只能认出这次运行打开的浏览器")
	}
}

func TestInUse(t *testing.T) {
	browser := Browser{DataDir: t.TempDir()}
	if browser.InUse() {
		t.Error("没有运行时不应报告占用")
	}
	socket := filepath.Join(browser.DataDir, "SingletonSocket")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	if !browser.InUse() {
		t.Error("浏览器开着时应报告占用")
	}
	listener.(*net.UnixListener).SetUnlinkOnClose(false)
	_ = listener.Close()
	if browser.InUse() {
		t.Error("异常退出后留下的文件不应算占用")
	}
}

func TestCloseNeverKills(t *testing.T) {
	alive := func(pid int) bool { return syscall.Kill(pid, 0) == nil }
	start := func(script string) *exec.Cmd {
		cmd := exec.Command("/bin/sh", "-c", script)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		go func() { _ = cmd.Wait() }()
		t.Cleanup(func() { _ = cmd.Process.Kill() })
		time.Sleep(200 * time.Millisecond)
		return cmd
	}
	if err := Close(start("trap 'exit 0' TERM; while :; do sleep 0.05; done"), 3*time.Second, alive); err != nil {
		t.Errorf("正常退出: %v", err)
	}
	stubborn := start("trap '' TERM; while :; do sleep 0.05; done")
	if err := Close(stubborn, 500*time.Millisecond, alive); err != ErrStillOpen || !alive(stubborn.Process.Pid) {
		t.Errorf("不肯退出时应当报错并保留进程: %v", err)
	}
}
