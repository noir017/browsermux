//go:build linux

package backend

import (
	"os/exec"
	"slices"
	"strings"
	"testing"

	"ant-chrome/mux/kernel/kerneltest"
)

// startControlledUser 打开“工作”用户的原生实例，再让用户自己点开“我”的窗口，这时最近活动的是后者。
func startControlledUser(t *testing.T) (app *App, profile *BrowserProfile, openedURLs func(user string) []string) {
	t.Helper()
	app, _, bin := newNativeTestApp(t)
	logPath := kerneltest.Install(t, bin, "google-chrome", true)
	profile, err := app.NativeProfileCreate("chrome", "Profile 1", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.StartInstance(profile.ProfileId); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = app.BrowserInstanceStop(profile.ProfileId) })
	if output, err := exec.Command("google-chrome", "--profile-directory=Default", "https://personal.example").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, output)
	}
	return app, profile, func(user string) (urls []string) {
		for _, args := range kerneltest.Launches(t, logPath) {
			if slices.Contains(args, "--profile-directory="+user) {
				urls = append(urls, args[len(args)-1])
			}
		}
		return urls
	}
}

func tabURLs(app *App, profile *BrowserProfile) (urls []string) {
	for _, tab := range app.BrowserInstanceGetTabs(profile.ProfileId) {
		urls = append(urls, tab.Url)
	}
	return urls
}

func TestNativeControlStaysInChosenUser(t *testing.T) {
	app, profile, _ := startControlledUser(t)
	if urls := tabURLs(app, profile); len(urls) == 0 || slices.Contains(urls, "https://personal.example") {
		t.Errorf("只应看到选定用户的标签页: %q", urls)
	}

	if ok, err := app.BrowserInstanceOpenUrl(profile.ProfileId, "https://work.example"); !ok || err != nil {
		t.Fatal(err)
	}
	if urls := tabURLs(app, profile); !slices.Contains(urls, "https://work.example") {
		t.Errorf("网址应当开在选定的用户里: %q", urls)
	}

	if err := app.BrowserSetCookies(profile.ProfileId, []CookieInfo{{Name: "work", Value: "1", Domain: "example.com", Path: "/"}}); err != nil {
		t.Fatal(err)
	}
	cookies, err := app.BrowserGetCookies(profile.ProfileId)
	if err != nil || len(cookies) != 1 || cookies[0].Name != "work" {
		t.Errorf("Cookie 应当写进选定的用户: %+v, %v", cookies, err)
	}
	// 关掉选定用户的所有网页后，不能改用别的用户的网页读写。
	for _, tab := range app.BrowserInstanceGetTabs(profile.ProfileId) {
		if _, err := cdpBrowserCallResult(profile.DebugPort, "Target.closeTarget", map[string]any{"targetId": tab.TabId}); err != nil {
			t.Fatal(err)
		}
	}
	if cookies, err := app.BrowserGetCookies(profile.ProfileId); err == nil {
		t.Errorf("选定的用户没有网页时应当报错: %+v", cookies)
	}
}

// 脚本和 MCP 用的 Playwright 在浏览器级会话上新建标签页、读写 Cookie，浏览器都会落到最近活动的用户上。
func TestNativeBrowserLevelCallsStayInChosenUser(t *testing.T) {
	app, profile, _ := startControlledUser(t)
	port := profile.DebugPort
	created, err := cdpBrowserCallResult(port, "Target.createTarget", map[string]any{"url": "https://work.example"})
	if err != nil {
		t.Fatal(err)
	}
	tabs := app.BrowserInstanceGetTabs(profile.ProfileId)
	if !slices.ContainsFunc(tabs, func(tab BrowserTab) bool {
		return tab.TabId == created["targetId"] && tab.Url == "https://work.example"
	}) {
		t.Errorf("新标签页 %v 应当在选定的用户里: %+v", created, tabs)
	}
	if _, err := cdpBrowserCallResult(port, "Storage.setCookies", map[string]any{"cookies": []any{map[string]any{"name": "work"}}}); err != nil {
		t.Fatal(err)
	}
	if cookies, err := app.BrowserGetCookies(profile.ProfileId); err != nil || len(cookies) != 1 {
		t.Errorf("Cookie 应当写进选定的用户: %+v, %v", cookies, err)
	}
	if _, err := cdpBrowserCallResult(port, "Browser.grantPermissions", map[string]any{"permissions": []string{"geolocation"}}); err == nil {
		t.Error("分不清影响哪个用户的操作应当报错")
	}
}

// 确认用户时只在选定的用户里开过临时标签页，并且已经关掉。
func TestNativeProbeTabIsClosed(t *testing.T) {
	app, profile, opened := startControlledUser(t)
	for _, address := range tabURLs(app, profile) {
		if strings.HasPrefix(address, "data:") {
			t.Errorf("临时标签页没有关掉: %s", address)
		}
	}
	if urls := opened("Default"); !slices.Equal(urls, []string{"https://personal.example"}) {
		t.Errorf("不应在别的用户里打开网页: %q", urls)
	}
	if !profile.DebugReady {
		t.Error("调试端口应当已经就绪")
	}
}
