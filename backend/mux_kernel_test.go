package backend

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"ant-chrome/backend/internal/browser"
	"ant-chrome/backend/internal/config"
	"ant-chrome/backend/internal/database"
	"ant-chrome/mux/kernel"
	"ant-chrome/mux/kernel/kerneltest"
)

// 用 init 而不是 TestMain：上游以后可能自己加 TestMain。
func init() {
	if kerneltest.Main() {
		os.Exit(0)
	}
}

const testAdapterKernel = `{"id":"fakefox","name":"FakeFox","protocol":"juggler",
	"executable":{"linux":["fox"],"darwin":["fox"]},"adapter":{"linux":"adapter","darwin":"adapter"},
	"fingerprint":{"mode":"none"}}`

// newKernelTestApp 创建一个只有一个实例的 App，用假内核代替真实浏览器。
func newKernelTestApp(t *testing.T, backend, coreDir string) (*App, *BrowserProfile) {
	t.Helper()
	if goruntime.GOOS == "windows" {
		t.Skip("假内核用 shell 脚本启动")
	}
	root := filepath.Dir(filepath.Dir(coreDir))
	app := NewApp(root)
	app.config = config.DefaultConfig()
	app.config.Browser.DefaultStartURLs = []string{}
	app.config.Browser.StartStableWindowMs = 200
	app.browserMgr = browser.NewManager(app.config, root)
	app.muxInitKernels()
	t.Cleanup(func() { kernel.Default().LoadDir(filepath.Join(root, "none")) })
	app.browserMgr.CoreDAO = &browserCoreDAOStub{list: []browser.Core{{CoreId: "k", CoreName: "K", CorePath: coreDir, CoreBackend: backend, IsDefault: true}}}
	profile := &BrowserProfile{ProfileId: "p1", ProfileName: "实例", CoreId: "k", UserDataDir: "p1", ProxyMode: browser.ProxyModeLocal, ProxyConfig: "direct://"}
	app.browserMgr.Profiles[profile.ProfileId] = profile
	t.Cleanup(func() {
		if profile.Running {
			_, _ = app.BrowserInstanceStop(profile.ProfileId)
		}
	})
	return app, profile
}

// 非 Chromium 内核只要有适配器，就能走完上游的启动、Cookie、发现、停止流程，上游代码不用改。
func TestAdapterKernelRunsThroughUpstreamLifecycle(t *testing.T) {
	root := t.TempDir()
	kernelDir := filepath.Join(root, "data", "kernels", "fakefox")
	logPath := kerneltest.Install(t, kernelDir, "adapter", false)
	if err := os.WriteFile(filepath.Join(kernelDir, "kernel.json"), []byte(testAdapterKernel), 0o644); err != nil {
		t.Fatal(err)
	}
	coreDir := filepath.Join(root, "chrome", "fox")
	kerneltest.Install(t, coreDir, "fox", false)

	app, profile := newKernelTestApp(t, "fakefox", coreDir)
	profile.FingerprintArgs = []string{"--fingerprint-brand=Chrome", "--disable-non-proxied-udp"}
	started, err := app.BrowserInstanceStart(profile.ProfileId)
	if err != nil {
		t.Fatal(err)
	}
	if !started.Running || !started.DebugReady || started.DebugPort == 0 {
		t.Fatalf("实例没有就绪: %+v", started)
	}
	launches := kerneltest.Launches(t, logPath)
	if len(launches) != 1 {
		t.Fatalf("应当只启动一次适配器: %q", launches)
	}
	for _, arg := range launches[0] {
		if strings.HasPrefix(arg, "--fingerprint") {
			t.Errorf("不支持指纹的内核收到了 %s", arg)
		}
	}
	if !slices.Contains(launches[0], "--remote-debugging-port="+strconv.Itoa(started.DebugPort)) || !strings.Contains(strings.Join(launches[0], " "), "--user-data-dir="+root) {
		t.Errorf("适配器需要调试端口和用户目录: %q", launches[0])
	}

	if err := app.BrowserSetCookies(profile.ProfileId, []CookieInfo{{Name: "a", Value: "1", Domain: ".example.com", Path: "/"}}); err != nil {
		t.Errorf("导入 Cookie: %v", err)
	}
	if cookies, err := app.BrowserGetCookies(profile.ProfileId); err != nil || len(cookies) != 1 {
		t.Errorf("读取 Cookie: %+v, %v", cookies, err)
	}
	if detection, ok := detectBrowserRuntimeByUserDataDir(app.browserMgr.ResolveUserDataDir(profile)); !ok || detection.DebugPort != started.DebugPort {
		t.Errorf("主程序重启后应当能找回实例: %+v, %v", detection, ok)
	}
	if stopped, err := app.BrowserInstanceStop(profile.ProfileId); err != nil || stopped.Running {
		t.Fatalf("停止实例: %+v, %v", stopped, err)
	}
}

func TestSilentStartLearnsUnsupportedKernel(t *testing.T) {
	root := t.TempDir()
	coreDir := filepath.Join(root, "chrome", "chromium-146.0.1")
	logPath := kerneltest.Install(t, coreDir, "chrome", false)
	if goruntime.GOOS == "darwin" {
		t.Skip("Cloak 在 macOS 上的程序路径不同")
	}
	app, profile := newKernelTestApp(t, "cloak", coreDir)

	start := func(wantLaunches int) {
		t.Helper()
		before := len(kerneltest.Launches(t, logPath))
		if _, err := app.BrowserInstanceStartSilent(profile.ProfileId); err != nil {
			t.Fatal(err)
		}
		if got := len(kerneltest.Launches(t, logPath)) - before; got != wantLaunches {
			t.Fatalf("启动了 %d 次浏览器，应为 %d 次", got, wantLaunches)
		}
		if _, err := app.BrowserInstanceStop(profile.ProfileId); err != nil {
			t.Fatal(err)
		}
	}
	start(2) // 第一次：静默启动失败，再普通启动
	start(1) // 之后：已经知道不支持，直接普通启动

	// 明确要求后台启动时必须报错，不能偷偷弹出窗口。
	before := len(kerneltest.Launches(t, logPath))
	if _, err := app.browserInstanceStartSilentInternal(profile.ProfileId, nil, nil, false, false, "", ""); !errors.Is(err, errSilentLaunchUnsupported) {
		t.Fatalf("应当返回不支持静默启动，实际 %v", err)
	}
	if len(kerneltest.Launches(t, logPath)) != before {
		t.Fatal("已知不支持时不应再启动浏览器")
	}
}

func TestCapabilityTableFollowsKernel(t *testing.T) {
	root := t.TempDir()
	coreDir := filepath.Join(root, "chrome", "chromium-146.0.7680.177.5")
	kerneltest.Install(t, coreDir, "chrome", false)
	app, profile := newKernelTestApp(t, "cloak", coreDir)

	support := func(table BrowserFingerprintCapabilityTable, arg string) string {
		for _, group := range table.Groups {
			for _, item := range group.Items {
				if item.Arg == arg {
					return item.Support[table.CurrentVersionKey]
				}
			}
		}
		return "（没有列出）"
	}
	for _, args := range [][2]string{{profile.ProfileId, ""}, {"", "k"}} {
		table := app.BrowserProfileFingerprintCapabilityTable(args[0], args[1])
		if table.CurrentMajor != 146 || len(table.Versions) != 1 || table.Versions[0].Label != "Cloak 146" {
			t.Fatalf("应当显示 Cloak 146: %+v", table.Versions)
		}
		for arg, want := range map[string]string{
			"--fingerprint-device-memory":              fingerprintSupportSupportedDocumented,
			"--fingerprinting-canvas-image-data-noise": fingerprintSupportUnsupportedDocumented,
			"--fingerprint-taskbar-height":             fingerprintSupportSupportedDocumented,
		} {
			if got := support(table, arg); got != want {
				t.Errorf("%s = %s，应为 %s", arg, got, want)
			}
		}
	}

	app.browserMgr.CoreDAO = &browserCoreDAOStub{list: []browser.Core{{CoreId: "k", CorePath: coreDir, IsDefault: true}}}
	if table := app.BrowserProfileFingerprintCapabilityTable("", "k"); len(table.Versions) < 2 {
		t.Error("fingerprint-chromium 应当继续使用上游的能力表")
	}
}

func TestFingerprintExpectedFollowsKernel(t *testing.T) {
	root := t.TempDir()
	coreDir := filepath.Join(root, "chrome", "chromium-146.0.1")
	kerneltest.Install(t, coreDir, "chrome", false)
	app, profile := newKernelTestApp(t, "cloak", coreDir)
	args := []string{"--fingerprint-device-memory=16", "--fingerprint-gpu-vendor=NVIDIA", "--fingerprint-timezone=Asia/Tokyo", "--fingerprint-locale=ja-JP"}

	if got := app.muxFingerprintExpected(profile, args); got.DeviceMemory != "16" || got.WebGLVendor != "NVIDIA" || got.Timezone != "Asia/Tokyo" || got.Language != "ja-JP" {
		t.Errorf("Cloak 的期望值: %+v", got)
	}
	if got := app.muxFingerprintExpected(nil, args); got != buildBrowserFingerprintExpected(args) {
		t.Errorf("没有实例时应与上游一致: %+v", got)
	}
}

func TestNewCoreIsCheckedOnce(t *testing.T) {
	root := t.TempDir()
	coreDir := filepath.Join(root, "chrome", "chromium-146.0.1")
	logPath := kerneltest.Install(t, coreDir, "chrome", false)
	app, _ := newKernelTestApp(t, "cloak", coreDir)
	app.ctx = t.Context()
	core, _ := app.browserMgr.GetCore("k")

	app.muxCheckNewCore(core)
	if len(kerneltest.Launches(t, logPath)) != 0 {
		t.Fatal("启动阶段不应自动检测")
	}
	app.startupReady.Store(true)
	app.muxCheckNewCore(core)
	app.backgroundTasks.Wait()
	list := app.BrowserCoreCapabilityList()
	if len(list) != 1 || !list[0].Checked || list[0].Version != "146.0.1" {
		t.Fatalf("新内核应当自动检测: %+v", list)
	}
	if checkedAt, err := time.Parse(time.RFC3339, list[0].CheckedAt); err != nil || time.Since(checkedAt) > time.Minute {
		t.Errorf("检测时间: %q, %v", list[0].CheckedAt, err)
	}
	launches := len(kerneltest.Launches(t, logPath))
	app.muxCheckNewCore(core)
	app.backgroundTasks.Wait()
	if len(kerneltest.Launches(t, logPath)) != launches {
		t.Error("同一版本不应重复检测")
	}
}

// 系统 Chrome 自动更新、Cloak 自己下载新版时不会经过“保存内核”，启动实例时要发现版本变了并补测。
func TestUpgradedKernelIsCheckedAfterStart(t *testing.T) {
	root := t.TempDir()
	coreDir := filepath.Join(root, "chrome", "cloak")
	kerneltest.Install(t, filepath.Join(coreDir, "chromium-146.0.1"), "chrome", false)
	app, profile := newKernelTestApp(t, "cloak", coreDir)
	app.ctx = t.Context()
	app.startupReady.Store(true)
	startAndStop := func() {
		t.Helper()
		if _, err := app.BrowserInstanceStart(profile.ProfileId); err != nil {
			t.Fatal(err)
		}
		app.backgroundTasks.Wait()
		if _, err := app.BrowserInstanceStop(profile.ProfileId); err != nil {
			t.Fatal(err)
		}
	}
	checks := func(logPath string) (count int) {
		for _, args := range kerneltest.Launches(t, logPath) {
			if slices.Contains(args, "--fingerprint=20001") {
				count++
			}
		}
		return count
	}

	newLog := kerneltest.Install(t, filepath.Join(coreDir, "chromium-148.0.2"), "chrome", false)
	for range 2 {
		startAndStop()
		if core := app.BrowserCoreCapabilityList()[0]; !core.Checked || core.Version != "148.0.2" {
			t.Fatalf("启动后应当补测新版本: %+v", core)
		}
	}
	if count := checks(newLog); count != 1 {
		t.Errorf("同一版本只补测一次，实际 %d 次", count)
	}

	// 检测不出结果时不能每次启动实例都再开一次浏览器。
	brokenDir := filepath.Join(coreDir, "chromium-150.0.3")
	brokenLog := kerneltest.Install(t, brokenDir, "real", false)
	script := "#!/bin/sh\ncase \"$*\" in *--headless*) echo check >> '" + brokenLog + ".checks'; exit 1;; esac\nexec '" + filepath.Join(brokenDir, "real") + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(brokenDir, "chrome"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	startAndStop()
	first, _ := os.ReadFile(brokenLog + ".checks")
	startAndStop()
	second, _ := os.ReadFile(brokenLog + ".checks")
	if len(first) == 0 || len(first) != len(second) {
		t.Errorf("检测失败后应当只试一次: 第一次启动 %q，第二次后 %q", first, second)
	}
}

func newKernelTestDB(t *testing.T, name string, cores ...browser.Core) (*database.DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	db, err := database.NewDB(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	for _, core := range cores {
		if err := browser.NewSQLiteCoreDAO(db.GetConn()).Upsert(core); err != nil {
			t.Fatal(err)
		}
	}
	return db, path
}

var licensedCore = browser.Core{
	CoreId: "cloak", CoreName: "Cloak", CorePath: "chrome/cloak", CoreBackend: "cloak", CoreEnv: []string{"CLOAKBROWSER_LICENSE_KEY=secret"},
}

func onlyCore(t *testing.T, db *database.DB) browser.Core {
	t.Helper()
	cores, err := browser.NewSQLiteCoreDAO(db.GetConn()).List()
	if err != nil || len(cores) != 1 {
		t.Fatalf("内核列表: %+v, %v", cores, err)
	}
	return cores[0]
}

func TestBackupMergeKeepsKernelType(t *testing.T) {
	merge := func(source *database.DB, sourcePath string) browser.Core {
		t.Helper()
		if err := source.Close(); err != nil {
			t.Fatal(err)
		}
		app := NewApp(t.TempDir())
		app.db, _ = newKernelTestDB(t, "target.db")
		if _, err := app.backupMergeDatabaseFromSource(sourcePath, nil, &backupMergeStats{}); err != nil {
			t.Fatal(err)
		}
		return onlyCore(t, app.db)
	}
	if core := merge(newKernelTestDB(t, "new.db", licensedCore)); core.CoreBackend != "cloak" || !slices.Equal(core.CoreEnv, licensedCore.CoreEnv) {
		t.Errorf("内核类型和环境变量应当随备份恢复: %+v", core)
	}

	old, oldPath := newKernelTestDB(t, "old.db", licensedCore)
	for _, column := range []string{"core_backend", "core_env"} {
		if _, err := old.GetConn().Exec("ALTER TABLE browser_cores DROP COLUMN " + column); err != nil {
			t.Fatal(err)
		}
	}
	if core := merge(old, oldPath); core.CoreBackend != kernel.FingerprintChromium || core.CoreEnv != nil {
		t.Errorf("旧备份没有这两列，应当按默认内核恢复: %+v", core)
	}
}

func TestProfilePackageKeepsKernelTypeWithoutSecrets(t *testing.T) {
	source, _ := newKernelTestDB(t, "source.db", licensedCore)
	cores, _, err := queryProfilePackageCores(source.GetConn(), []string{licensedCore.CoreId})
	if err != nil {
		t.Fatal(err)
	}
	if data, _ := json.Marshal(cores); strings.Contains(string(data), "secret") {
		t.Fatalf("实例包不能带上授权密钥: %s", data)
	}

	target, _ := newKernelTestDB(t, "target.db")
	tx, err := target.GetConn().Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := NewApp(t.TempDir()).restoreProfilePackageCores(tx, cores, &[]string{}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if core := onlyCore(t, target); core.CoreBackend != "cloak" || core.CoreEnv != nil {
		t.Errorf("导入实例包后的内核: %+v", core)
	}
}
