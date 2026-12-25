//go:build linux

package backend

import (
	"maps"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"ant-chrome/backend/internal/config"
	"ant-chrome/mux/kernel/kerneltest"
)

// importWithAnswer 导入备份，被问到时按 answer 回答，返回结果和问过的内容。
func importWithAnswer(t *testing.T, app *App, path string, answer bool) (map[string]interface{}, []string) {
	t.Helper()
	asked := []string{}
	app.mux.events = func(name string, data []any) {
		if name != "mux:confirm" {
			return
		}
		question := data[0].(map[string]any)
		asked = append(asked, question["content"].([]string)...)
		go func() { _ = app.AnswerQuestion(question["id"].(string), answer) }()
	}
	result, err := app.backupImportFromPathLocked(path)
	if err != nil {
		t.Fatal(err)
	}
	if result["rolledBack"] == true {
		t.Fatalf("导入被回滚: %v", result["failedComponents"])
	}
	return result, asked
}

// 导入备份不关用户平时用的浏览器，导入后还认得、还能控制；走了代理桥接的必须关，要先问过。
func TestBackupImportKeepsDailyBrowserOpen(t *testing.T) {
	source := newBackupMachine(t, t.TempDir())
	addMachineProfile(t, source, "imported", "imported", true)
	path, _ := exportMachine(t, source)

	for name, test := range map[string]struct{ control, bridged, answer bool }{
		"不允许控制":     {},
		"允许控制":      {control: true},
		"走了桥接并同意关闭": {bridged: true, answer: true},
		"走了桥接并取消":   {bridged: true},
	} {
		t.Run(name, func(t *testing.T) {
			app, dataDir, bin := newNativeTestApp(t)
			if err := app.config.Save(app.resolveAppPath("config.yaml")); err != nil {
				t.Fatal(err)
			}
			if err := app.startupInitManagers(app.config, app.db); err != nil {
				t.Fatal(err)
			}
			if test.control {
				kerneltest.Install(t, bin, "google-chrome", true)
			} else {
				installDailyBrowser(t, bin)
				listenSingleton(t, dataDir)
			}
			profile, err := app.NativeProfileCreate("chrome", "Profile 1", test.control)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := app.BrowserInstanceStart(profile.ProfileId); err != nil {
				t.Fatal(err)
			}
			pid := profile.Pid
			t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
			if test.bridged {
				app.bindProfileProxyBridge(profile.ProfileId, newProfileProxyBridgeRef(profileProxyBridgeEngineXray, "k", "p", ""))
			}

			result, asked := importWithAnswer(t, app, path, test.answer)
			if test.bridged != (len(asked) > 0) || test.bridged && !strings.Contains(asked[0], profile.ProfileName) {
				t.Errorf("只有必须关的才问: %q", asked)
			}
			closed := test.bridged && test.answer
			if isProcessAlive(pid) == closed {
				t.Errorf("浏览器关闭 = %v，应为 %v", !isProcessAlive(pid), closed)
			}
			found := app.browserMgr.Profiles[profile.ProfileId]
			if found == nil || found.Running == closed || !closed && found.Pid != pid {
				t.Errorf("导入后的状态不对: %+v", found)
			}
			cancelled := test.bridged && !test.answer
			if result["cancelled"] != cancelled {
				t.Errorf("取消 = %v，应为 %v", result["cancelled"], cancelled)
			}
			if _, err := app.browserMgr.ProfileDAO.GetById("imported"); (err == nil) == cancelled {
				t.Errorf("备份里的实例导入了 = %v，应为 %v", err == nil, !cancelled)
			}
			if test.control {
				if err := app.BrowserSetCookies(profile.ProfileId, []CookieInfo{{Name: "a", Value: "1", Domain: "example.com", Path: "/"}}); err != nil {
					t.Errorf("导入后应当还能控制: %v", err)
				}
			}
			if !closed {
				if _, err := app.BrowserInstanceStop(profile.ProfileId); err != nil {
					t.Errorf("导入后应当能停止: %v", err)
				}
				for deadline := time.Now().Add(3 * time.Second); isProcessAlive(pid); time.Sleep(20 * time.Millisecond) {
					if time.Now().After(deadline) {
						t.Fatal("停止后浏览器还开着")
					}
				}
			}
		})
	}
}

// 普通实例的数据要一起导入，开着时必须先关，也要先问；取消后什么都不变。
func TestBackupImportAsksBeforeClosingInstances(t *testing.T) {
	source := newBackupMachine(t, t.TempDir())
	path, _ := exportMachine(t, source)
	app := newBackupMachine(t, t.TempDir())
	dir := addMachineProfile(t, app, "busy", "busy", true)
	oldList := muxListBrowserProcesses
	t.Cleanup(func() { muxListBrowserProcesses = oldList })
	muxListBrowserProcesses = func() ([]browserUserDataProcess, error) {
		return []browserUserDataProcess{{PID: 1, CommandLine: "chrome --user-data-dir=" + dir + " --x"}}, nil
	}
	files := machineFiles(t, app)
	result, asked := importWithAnswer(t, app, path, false)
	if result["cancelled"] != true || !slices.ContainsFunc(asked, func(line string) bool { return strings.Contains(line, "实例busy") }) {
		t.Errorf("应该先问再取消: %v, %q", result, asked)
	}
	if after := machineFiles(t, app); !maps.Equal(after, files) {
		t.Errorf("取消后文件变了: %v，应为 %v", slices.Sorted(maps.Keys(after)), slices.Sorted(maps.Keys(files)))
	}
}

func TestImportWithoutUIRefusesToCloseBrowsers(t *testing.T) {
	app := NewApp(t.TempDir())
	app.config = config.DefaultConfig()
	if ok, err := app.muxAsk("标题", []string{"内容"}, "确定"); ok || err == nil {
		t.Errorf("没有界面可以问时不能当作同意: %v, %v", ok, err)
	}
}
