package backend

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"ant-chrome/backend/internal/browser"
	"ant-chrome/mux/kernel"
	"ant-chrome/mux/kernel/kerneltest"
)

// growProgram 把假内核撑到和浏览器本体差不多大，这样才会判断里面有没有改指纹的功能。
func growProgram(t *testing.T, path, text string) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.WriteString("exit\n# " + text + "\n"); err != nil {
		t.Fatal(err)
	}
	if err := file.Truncate(40 << 20); err != nil {
		t.Fatal(err)
	}
}

// 以前加的原版 Chrome 都存成了 fingerprint-chromium：照样能启动、参数不变，但必须说明没有改指纹。
func TestPlainChromeStoredAsFingerprintChromium(t *testing.T) {
	coreDir := filepath.Join(t.TempDir(), "chrome", "google")
	logPath := kerneltest.Install(t, coreDir, "chrome", false)
	growProgram(t, filepath.Join(coreDir, "chrome"), "")
	for _, backend := range []string{"", kernel.FingerprintChromium, "cloak"} {
		t.Run("类型 "+backend, func(t *testing.T) {
			app, profile := newKernelTestApp(t, backend, coreDir)
			profile.FingerprintArgs = []string{"--fingerprint-brand=Edge", "--timezone=Asia/Tokyo", "--lang=ja-JP"}

			report := app.BrowserProfileFingerprintMatrix(profile.ProfileId, "k", profile.FingerprintArgs)
			if len(report.Warnings) == 0 || !strings.Contains(report.Warnings[0], "没有改指纹") {
				t.Errorf("实例页应当先说明没有改指纹: %q", report.Warnings)
			}
			for _, row := range report.Rows {
				effective := row.Status != "not_effective"
				if want := kernel.ArgKey(row.InputArg) == "--lang"; effective != want {
					t.Errorf("%s 显示为 %s", row.InputArg+row.RuntimeArg, row.Status)
				}
			}
			if !slices.Contains(report.LaunchArgs, "--fingerprint-brand=Edge") {
				t.Errorf("已有实例的启动参数不能变: %q", report.LaunchArgs)
			}
			table := app.BrowserProfileFingerprintCapabilityTable(profile.ProfileId, "")
			if len(table.Warnings) == 0 || !strings.Contains(table.Warnings[0], "没有改指纹") || table.CurrentVersionKey != kernel.GenericChromium {
				t.Errorf("能力表应当按不能改指纹显示: %+v", table)
			}
			if list := app.BrowserCoreCapabilityList(); !strings.Contains(list[0].FingerprintNote, "没有改指纹") || list[0].SuggestKernel != kernel.GenericChromium {
				t.Errorf("内核管理应当提示并给出能改成的类型: %+v", list)
			}

			before := len(kerneltest.Launches(t, logPath))
			started, err := app.BrowserInstanceStart(profile.ProfileId)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Count(started.RuntimeWarning, "这个内核没有改指纹") != 1 {
				t.Errorf("启动后应当提醒一次: %q", started.RuntimeWarning)
			}
			if launches := kerneltest.Launches(t, logPath); !slices.Contains(launches[before], "--fingerprint-brand=Edge") {
				t.Errorf("启动参数: %q", launches[before])
			}
			if _, err := app.BrowserInstanceStop(profile.ProfileId); err != nil {
				t.Error(err)
			}
		})
	}
}

func TestFingerprintDoubt(t *testing.T) {
	root := t.TempDir()
	put := func(name, text string, size int64) string {
		dir := filepath.Join(root, "chrome", name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "chrome")
		if err := os.WriteFile(path, []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Truncate(path, size); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	const big = 40 << 20
	real, plain, wrapper := put("real", "fingerprint-platform", big), put("plain", "", big), put("wrapper", "#!/bin/sh", 9)
	app, _ := newKernelTestApp(t, "", real)
	for name, item := range map[string]struct {
		dir, backend string
		seed         kernel.Status
		want         string
	}{
		"真的改版内核":              {real, "", kernel.StatusUntested, ""},
		"检测没有结论，但程序里有标记":      {real, "", kernel.StatusFailed, ""},
		"检测确认种子无效":            {real, "", kernel.StatusUnsupported, "没有改指纹"},
		"原版程序":                {plain, "", kernel.StatusUntested, "没有改指纹"},
		"同版本号的真内核测过，不能算到原版头上": {plain, "", kernel.StatusSupported, "没有改指纹"},
		"认不出，也没检测过":           {wrapper, "", kernel.StatusUntested, "还没有确认"},
		"认不出，检测也没有结论":         {wrapper, "cloak", kernel.StatusFailed, "还没有确认"},
		"认不出，但检测确认有效":         {wrapper, "cloak", kernel.StatusSupported, ""},
		"本来就不能改指纹的类型":         {plain, kernel.GenericChromium, kernel.StatusUnsupported, ""},
	} {
		core := browser.Core{CoreId: "k", CorePath: item.dir, CoreBackend: item.backend}
		spec := browser.KernelForCore(core)
		err := app.mux.capabilities.Save(kernel.Report{Kernel: spec.ID, Version: app.muxCoreIdentity(core), Results: map[kernel.Capability]kernel.Result{kernel.CapSeed: {Status: item.seed}}})
		if err != nil {
			t.Fatal(err)
		}
		got, unsupported := app.muxFingerprintDoubt(spec, core)
		if item.want == "" && got != "" || !strings.Contains(got, item.want) || unsupported != (item.want == "没有改指纹") {
			t.Errorf("%s：%q（确认没有改 = %v），应包含 %q", name, got, unsupported, item.want)
		}
	}
	if got, _ := app.muxFingerprintDoubt(nil, browser.Core{}); got != "" {
		t.Errorf("缺少描述文件时另有提示: %q", got)
	}
}

// 还没有结论时只提醒，不能说成不支持：能力表仍按原来的类型显示，也不建议改类型。
func TestUnconfirmedKernelOnlyWarns(t *testing.T) {
	coreDir := filepath.Join(t.TempDir(), "chrome", "chromium-146.0.7680.177.5")
	kerneltest.Install(t, coreDir, "chrome", false)
	app, profile := newKernelTestApp(t, "cloak", coreDir)
	table := app.BrowserProfileFingerprintCapabilityTable(profile.ProfileId, "")
	report := app.BrowserProfileFingerprintMatrix(profile.ProfileId, "k", []string{"--fingerprint-brand=Edge"})
	core := app.BrowserCoreCapabilityList()[0]
	if table.CurrentVersionKey != "cloak" || len(table.Warnings) != 1 || core.SuggestKernel != "" || !strings.Contains(core.FingerprintNote, "还没有确认") {
		t.Errorf("能力表 %q %q，内核管理 %+v", table.CurrentVersionKey, table.Warnings, core)
	}
	if row := report.Rows[len(report.Rows)-1]; row.Status != "kept" || !strings.Contains(report.Warnings[0], "还没有确认") {
		t.Errorf("矩阵 %+v %q", row, report.Warnings)
	}
}

// 真的 fingerprint-chromium 必须和以前完全一样。
func TestRealFingerprintChromiumIsUntouched(t *testing.T) {
	coreDir := filepath.Join(t.TempDir(), "chrome", "fp")
	kerneltest.Install(t, coreDir, "chrome", false)
	growProgram(t, filepath.Join(coreDir, "chrome"), "fingerprint-platform")
	app, profile := newKernelTestApp(t, "", coreDir)
	args := []string{"--fingerprint-brand=Edge", "--disable-non-proxied-udp"}
	report := app.BrowserProfileFingerprintMatrix(profile.ProfileId, "k", args)
	plan := buildBrowserFingerprintLaunchPlan(profile.ProfileId, args, report.ChromeVersion)
	if !reflect.DeepEqual(report.LaunchArgs, plan.launchArgs) || !reflect.DeepEqual(report.Rows, plan.rows) || len(report.Warnings) != len(plan.warnings) {
		t.Errorf("能力表变了: %+v", report)
	}
	if list := app.BrowserCoreCapabilityList(); list[0].FingerprintNote != "" || list[0].SuggestKernel != "" {
		t.Errorf("不应有提示: %+v", list[0])
	}
	started, err := app.BrowserInstanceStart(profile.ProfileId)
	if err != nil {
		t.Fatal(err)
	}
	if started.RuntimeWarning != "" {
		t.Errorf("不应有提醒: %q", started.RuntimeWarning)
	}
}
