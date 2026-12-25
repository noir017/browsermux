//go:build linux

package backend

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// 真实 Chrome 158 在没有 DISPLAY 时的错误输出，主进程退出后子进程还会再写一行。
const noDisplayScript = `echo '[1:1:1226/001435.344655:ERROR:ui/ozone/platform/x11/ozone_platform_x11.cc:259] Missing X server or $DISPLAY' >&2
echo '[1:1:1226/001435.344688:ERROR:ui/aura/env.cc:262] The platform failed to initialize.  Exiting.' >&2
echo '[2:2:0100/000000.915885:ERROR:content/zygote/zygote_linux.cc:662] write: Broken pipe (32)' >&2
exit 1`

func TestNativeStartFailureTellsRealReason(t *testing.T) {
	// 名称会出现在临时目录的路径里，不能和要查找的文字相同。
	for name, item := range map[string]struct {
		script    string
		control   bool
		nowInUse  bool
		want, not string
	}{
		"无桌面":         {script: noDisplayScript, want: "没有图形界面", not: "后台运行"},
		"无桌面，允许控制":    {script: noDisplayScript, control: true, want: "没有图形界面", not: "后台运行"},
		"缺系统库":        {script: "echo 'chrome: error while loading shared libraries: libfoo.so' >&2; exit 127", want: "libfoo.so", not: "后台运行"},
		"没有错误输出":      {script: "exit 3", want: "exit status 3", not: "后台运行"},
		"转交给刚好打开的浏览器": {script: "sleep 0.6; exit 0", nowInUse: true, want: "已经开着", not: "图形界面"},
	} {
		t.Run(name, func(t *testing.T) {
			app, dataDir, bin := newNativeTestApp(t)
			if err := os.MkdirAll(bin, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(bin, "google-chrome"), []byte("#!/bin/sh\n"+item.script+"\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			profile, err := app.NativeProfileCreate("chrome", "Default", item.control)
			if err != nil {
				t.Fatal(err)
			}
			if item.nowInUse {
				listenSingleton(t, dataDir)
			}
			_, err = app.BrowserInstanceStart(profile.ProfileId)
			if err == nil || !strings.Contains(err.Error(), item.want) || strings.Contains(err.Error(), item.not) {
				t.Errorf("提示应当包含“%s”、不含“%s”: %v", item.want, item.not, err)
			}
			if err != nil && profile.LastError != err.Error() {
				t.Errorf("实例上记的错误不一致: %q", profile.LastError)
			}
		})
	}
}

// 启动失败的原因在最后几行，浏览器退得再快也不能丢。
func TestStartFailureOutputIsNotLost(t *testing.T) {
	lost := 0
	for range 100 {
		monitor, err := newBrowserProcessMonitor(exec.Command("/bin/sh", "-c", "echo reason >&2; exit 1"))
		if err != nil {
			t.Fatal(err)
		}
		if err := monitor.cmd.Start(); err != nil {
			t.Fatal(err)
		}
		monitor.Start()
		if result := monitor.Result(); result.StderrTail != "reason" || result.Err == nil || result.Err.Error() != "exit status 1" {
			lost++
		}
	}
	if lost > 0 {
		t.Errorf("100 次里有 %d 次丢了错误输出", lost)
	}
}
