package backend

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ant-chrome/backend/internal/browser"
	"ant-chrome/backend/internal/config"
	"ant-chrome/mux/kernel"
)

// TestRealKernels 用真实内核走一遍主程序的完整流程，默认跳过。
//
//	BROWSERMUX_REAL_KERNELS="cloak=/path/a,clearcote=/path/b" \
//	BROWSERMUX_REAL_KERNEL_ARGS="--no-sandbox --headless=new" go test ./backend -run TestRealKernels -v
func TestRealKernels(t *testing.T) {
	list := os.Getenv("BROWSERMUX_REAL_KERNELS")
	if list == "" {
		t.Skip("没有设置 BROWSERMUX_REAL_KERNELS")
	}
	for _, entry := range strings.Split(list, ",") {
		id, dir, ok := strings.Cut(strings.TrimSpace(entry), "=")
		if !ok {
			t.Fatalf("BROWSERMUX_REAL_KERNELS 格式错误: %q", entry)
		}
		t.Run(id, func(t *testing.T) {
			t.Parallel()
			testRealKernel(t, id, dir)
		})
	}
}

func testRealKernel(t *testing.T, id, coreDir string) {
	root := realKernelRoot(t)
	app := NewApp(root)
	app.config = config.DefaultConfig()
	app.config.Browser.DefaultStartURLs = []string{}
	app.config.Browser.DefaultLaunchArgs = append(app.config.Browser.DefaultLaunchArgs, strings.Fields(os.Getenv("BROWSERMUX_REAL_KERNEL_ARGS"))...)
	app.browserMgr = browser.NewManager(app.config, root)
	store, err := kernel.OpenStore(filepath.Join(root, "capabilities.json"))
	if err != nil {
		t.Fatal(err)
	}
	app.mux.capabilities = store
	app.browserMgr.CoreDAO = &browserCoreDAOStub{list: []browser.Core{{CoreId: "k", CoreName: id, CorePath: coreDir, CoreBackend: id, IsDefault: true}}}

	extension := filepath.Join(root, "ext")
	if err := os.MkdirAll(extension, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(extension, "manifest.json"), []byte(`{"manifest_version":3,"name":"mux-e2e","version":"1.0","background":{"service_worker":"mux-e2e.js"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(extension, "mux-e2e.js"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	capabilities, err := app.BrowserCoreCheck("k")
	if err != nil {
		t.Fatal(err)
	}
	can := map[string]bool{}
	for _, result := range capabilities.Results {
		can[result.Id] = result.Status == string(kernel.StatusSupported)
		if result.Status == string(kernel.StatusFailed) {
			t.Errorf("能力 %s 没有测出结论: %s", result.Label, result.Detail)
		}
	}
	t.Logf("%s %s 能力: %v", id, capabilities.Version, can)
	// 自动识别靠程序里的标记，不启动浏览器；它的结论必须和实际换种子的结果一致。
	core, _ := app.browserMgr.GetCore("k")
	exe, err := app.browserMgr.ResolveCoreExecutable(core)
	if err != nil {
		t.Fatal(err)
	}
	fingerprintChromium, _ := kernel.Default().Get(kernel.FingerprintChromium)
	if evidence := fingerprintChromium.Evidence(exe); evidence == kernel.EvidenceUnknown || (evidence == kernel.EvidenceFound) != can["seed"] {
		t.Errorf("程序里的标记 = %s，种子实际有效 = %v", evidence, can["seed"])
	}

	newProfile := func(name string) *BrowserProfile {
		profile := &BrowserProfile{
			ProfileId: name, ProfileName: name, CoreId: "k", UserDataDir: name, ProxyMode: browser.ProxyModeLocal, ProxyConfig: "direct://",
			LaunchArgs:      append([]string{}, app.config.Browser.DefaultLaunchArgs...),
			FingerprintArgs: []string{"--fingerprint-hardware-concurrency=12", "--fingerprint-platform=windows", "--timezone=America/Sao_Paulo", "--lang=ja-JP", "--disable-non-proxied-udp"},
		}
		app.browserMgr.Profiles[name] = profile
		t.Cleanup(func() {
			if profile.Running {
				_, _ = app.BrowserInstanceStop(name)
			}
		})
		return profile
	}

	profile := newProfile("visible")
	started, err := app.BrowserInstanceStart(profile.ProfileId)
	if err != nil {
		t.Fatalf("%v\n启动参数: %q", err, profile.LastLaunchArgs)
	}
	for _, arg := range started.LastLaunchArgs {
		if spec, _ := kernel.Default().Get(id); !spec.Upstream() && spec.EffectiveRule(kernel.ArgKey(arg)).Action == kernel.ArgDrop {
			t.Errorf("命令行里有内核不支持的参数 %s", arg)
		}
	}
	checked, err := app.BrowserProfileFingerprintCheck(profile.ProfileId)
	if err != nil {
		t.Fatal(err)
	}
	if can["seed"] && (checked.Runtime.HardwareConcurrency != 12 || checked.Runtime.Platform != "Win32") {
		t.Errorf("指纹参数没有生效: CPU=%d 平台=%s", checked.Runtime.HardwareConcurrency, checked.Runtime.Platform)
	}
	if can["seed"] && (checked.Runtime.Timezone != "America/Sao_Paulo" || checked.Expected.Timezone != "America/Sao_Paulo") {
		t.Errorf("时区没有生效: 网页读到 %q，期望值 %q", checked.Runtime.Timezone, checked.Expected.Timezone)
	}
	if err := app.BrowserSetCookies(profile.ProfileId, []CookieInfo{{Name: "a", Value: "1", Domain: "example.com", Path: "/", Expires: 4102444800}}); err != nil {
		t.Errorf("写入 Cookie: %v", err)
	}
	if cookies, err := app.BrowserGetCookies(profile.ProfileId); err != nil || len(cookies) != 1 {
		t.Errorf("读取 Cookie: %+v, %v", cookies, err)
	}
	if warning := app.ensureProfileExtensionsLoaded(profile.ProfileId, started.DebugPort, []string{extension}); warning != "" {
		t.Errorf("加载插件: %s", warning)
	}
	if can[string(kernel.CapExtensions)] {
		loaded, err := cdpBrowserCallResult(started.DebugPort, cdpMethodExtensionsGet, nil)
		if err != nil || !strings.Contains(fmt.Sprint(loaded), "mux-e2e") {
			t.Errorf("插件没有加载: %v, %v", loaded, err)
		}
	}
	if _, err := app.BrowserInstanceStop(profile.ProfileId); err != nil {
		t.Fatal(err)
	}

	// 静默启动：支持的内核应当在后台打开，不支持的应当回退到普通启动，两种情况都要能用。
	silent := newProfile("silent")
	started, err = app.BrowserInstanceStartSilent(silent.ProfileId)
	if err != nil {
		t.Fatal(err)
	}
	if started.Background != can[string(kernel.CapExtensions)] {
		t.Errorf("后台启动 = %v，内核支持 = %v", started.Background, can[string(kernel.CapExtensions)])
	}
	if _, err := cdpCall(started.DebugPort, "Runtime.evaluate", map[string]any{"expression": "1"}); err != nil {
		t.Errorf("静默启动后无法接管: %v", err)
	}
	if _, err := app.BrowserInstanceStop(silent.ProfileId); err != nil {
		t.Error(err)
	}
}
