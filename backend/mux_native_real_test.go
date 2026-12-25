//go:build linux

package backend

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"ant-chrome/backend/internal/browser"
	"ant-chrome/backend/internal/config"
	"ant-chrome/backend/internal/launchcode"
)

// TestRealNativeBrowser 用真实浏览器核对原生模式，默认跳过，需要有桌面或虚拟桌面。
//
//	BROWSERMUX_REAL_NATIVE=/path/chrome go test ./backend -run TestRealNativeBrowser -v
//
// 设置 BROWSERMUX_REAL_PLAYWRIGHT 为 playwright-core 的目录时，也核对脚本和 MCP 用的 Playwright。
func TestRealNativeBrowser(t *testing.T) {
	binary := os.Getenv("BROWSERMUX_REAL_NATIVE")
	if binary == "" {
		t.Skip("没有设置 BROWSERMUX_REAL_NATIVE")
	}
	app := newRealNativeApp(t, binary)
	open := func(user string, urls ...string) {
		t.Helper()
		if output, err := exec.Command("google-chrome", append([]string{"--profile-directory=" + user}, urls...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, output)
		}
		time.Sleep(time.Second)
	}
	profile, err := app.NativeProfileCreate("chrome", "Profile 1", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.StartInstance(profile.ProfileId); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = app.BrowserInstanceStop(profile.ProfileId) })
	if !profile.DebugReady {
		t.Fatalf("调试端口没有就绪: %+v", profile)
	}
	open("Default", "data:text/html,<title>personal</title>")

	urls := func() []string { return tabURLs(app, profile) }
	if got := urls(); len(got) == 0 || slices.ContainsFunc(got, func(url string) bool {
		return strings.Contains(url, "personal") || strings.Contains(url, "browsermux-")
	}) {
		t.Errorf("只应看到选定用户的标签页: %q", got)
	}
	if ok, err := app.BrowserInstanceOpenUrl(profile.ProfileId, "data:text/html,work"); !ok || err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	if got := urls(); !slices.Contains(got, "data:text/html,work") {
		t.Errorf("网址应当开在选定的用户里: %q", got)
	}
	if err := app.BrowserSetCookies(profile.ProfileId, []CookieInfo{{Name: "work", Value: "1", Domain: "example.com", Path: "/", Expires: 4102444800}}); err != nil {
		t.Fatal(err)
	}
	if script := os.Getenv("BROWSERMUX_REAL_PLAYWRIGHT"); script != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
		defer cancel()
		output, err := exec.CommandContext(ctx, "node", "-e", realPlaywrightScript, script, profileCDP(profile.DebugPort)).CombinedOutput()
		if err != nil || strings.TrimSpace(string(output)) != "ok" {
			t.Errorf("Playwright: %v\n%s", err, output)
		}
	}
	cookies, err := app.BrowserGetCookies(profile.ProfileId)
	if err != nil || !slices.ContainsFunc(cookies, func(cookie CookieInfo) bool { return cookie.Name == "work" }) {
		t.Errorf("读取 Cookie: %+v, %v", cookies, err)
	}

	// 退出程序时浏览器继续开着，重新打开程序后认得它，也还是只操作选定的用户。
	pid := profile.Pid
	app = reopenApp(t, app)
	profile = app.browserMgr.Profiles[profile.ProfileId]
	if !profile.Running || profile.Pid != pid || !profile.DebugReady {
		t.Fatalf("应当认出还开着的浏览器: %+v", profile)
	}
	if got := urls(); !slices.Contains(got, "data:text/html,work") || slices.ContainsFunc(got, func(url string) bool { return strings.Contains(url, "personal") }) {
		t.Errorf("认回来之后只应看到选定用户的标签页: %q", got)
	}
	if _, err := app.BrowserInstanceStop(profile.ProfileId); err != nil {
		t.Fatal(err)
	}

	// 换成另一个用户打开，不应看到刚才写入的 Cookie。
	other, err := app.NativeProfileCreate("chrome", "Default", true)
	if err != nil {
		t.Fatal(err)
	}
	other.LastStopAt = time.Now().Format(time.RFC3339) // 等上一次完全退出
	if _, err := app.StartInstance(other.ProfileId); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = app.BrowserInstanceStop(other.ProfileId) })
	if cookies, err := app.BrowserGetCookies(other.ProfileId); err != nil || slices.ContainsFunc(cookies, func(cookie CookieInfo) bool {
		return cookie.Domain == "example.com" || cookie.Domain == ".example.com"
	}) {
		t.Errorf("Cookie 不应写进别的用户: %+v, %v", cookies, err)
	}
}

func profileCDP(port int) string { return fmt.Sprintf("http://127.0.0.1:%d", port) }

const realPlaywrightScript = `
const [, directory, endpoint] = process.argv;
const { chromium } = require(directory);
const fail = message => { console.log(message); process.exit(1) };
(async () => {
  const browser = await chromium.connectOverCDP(endpoint);
  const context = browser.contexts()[0];
  const urls = () => context.pages().map(page => page.url()).join(' ');
  if (urls().includes('personal')) fail('看到了别的用户的网页: ' + urls());
  const page = await context.newPage();
  await page.goto('data:text/html,<title>playwright</title>');
  if (await page.title() !== 'playwright') fail('新标签页不能用');
  const names = async () => (await context.cookies()).filter(c => c.domain.endsWith('example.com')).map(c => c.name).sort().join();
  if (await names() !== 'work') fail('Cookie 应当来自选定的用户: ' + await names());
  await context.addCookies([{ name: 'script', value: '1', domain: 'example.com', path: '/' }]);
  if (await names() !== 'script,work') fail('写入 Cookie: ' + await names());
  const root = await browser.newBrowserCDPSession();
  const { targetInfos } = await root.send('Target.getTargets');
  if (targetInfos.some(target => target.url.includes('personal'))) fail('浏览器级会话看到了别的用户');
  const { targetId } = await root.send('Target.createTarget', { url: 'data:text/html,<title>root</title>' });
  if (!(await root.send('Target.getTargets')).targetInfos.some(target => target.targetId === targetId)) fail('新标签页开到了别的用户里');
  const session = await context.newCDPSession(page);
  const { cookies } = await session.send('Storage.getCookies');
  if (!cookies.some(cookie => cookie.name === 'script')) fail('网页级会话读到了别的用户的 Cookie');
  const isolated = await browser.newContext();
  const blank = await isolated.newPage();
  await blank.goto('data:text/html,<title>isolated</title>');
  if ((await isolated.cookies()).length !== 0) fail('隔离环境里不应有 Cookie');
  await isolated.close();
  await page.close();
  await browser.close();
  console.log('ok');
})().catch(error => fail(error.stack));
`

// newRealNativeApp 准备一个有两个用户的 Chrome 数据目录，里面都没有打开的窗口。
func newRealNativeApp(t *testing.T, binary string) *App {
	t.Helper()
	home := t.TempDir()
	bin := filepath.Join(home, "bin")
	t.Setenv("HOME", home)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	for _, key := range []string{"CHROME_CONFIG_HOME", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_DATA_DIRS"} {
		t.Setenv(key, "")
		_ = os.Unsetenv(key) // 设成空串时，Chrome 会把当前目录当成配置目录
	}
	dataDir := filepath.Join(home, ".config", "google-chrome")
	for _, dir := range []string{bin, filepath.Join(dataDir, "Default"), filepath.Join(dataDir, "Profile 1")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for path, content := range map[string]string{
		filepath.Join(dataDir, "Local State"): `{"profile":{"info_cache":{"Default":{"name":"personal"},"Profile 1":{"name":"work"}}}}`,
		// 数据目录写死，测试版浏览器默认用的是别的目录。
		filepath.Join(bin, "google-chrome"): "#!/bin/sh\ncase \" $* \" in *\" --user-data-dir=\"*) ;; *) set -- \"--user-data-dir=" + dataDir + "\" \"$@\" ;; esac\n" +
			"exec '" + binary + "' --no-sandbox --no-first-run --no-default-browser-check --password-store=basic \"$@\"\n",
	} {
		if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	db, _ := newKernelTestDB(t, "app.db")
	app := NewApp(filepath.Join(home, "app"))
	app.db, app.config = db, config.DefaultConfig()
	app.browserMgr = browser.NewManager(app.config, app.appRoot)
	app.browserMgr.ProfileDAO = browser.NewSQLiteProfileDAO(db.GetConn())
	app.launchServer = launchcode.NewLaunchServer(nil, app, app.browserMgr, 0)
	return app
}

// 没有图形界面时要说明白，不能说成“可能已经在后台运行”。
func TestRealNativeBrowserWithoutDisplay(t *testing.T) {
	binary := os.Getenv("BROWSERMUX_REAL_NATIVE")
	if binary == "" {
		t.Skip("没有设置 BROWSERMUX_REAL_NATIVE")
	}
	app := newRealNativeApp(t, binary)
	for _, key := range []string{"DISPLAY", "WAYLAND_DISPLAY"} {
		t.Setenv(key, "")
	}
	for user, control := range map[string]bool{"Default": false, "Profile 1": true} {
		profile, err := app.NativeProfileCreate("chrome", user, control)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := app.BrowserInstanceStart(profile.ProfileId); err == nil || !strings.Contains(err.Error(), "没有图形界面") {
			t.Errorf("允许控制 = %v: %v", control, err)
		}
	}
}
