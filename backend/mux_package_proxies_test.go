package backend

import (
	"archive/zip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ant-chrome/backend/internal/browser"
	"ant-chrome/backend/internal/config"
)

const (
	packageFakeSecret = "fake-secret-91c2"
	packageFakeToken  = "fake-token-77ab"
)

func newPackageProxyApp(t *testing.T) *App {
	t.Helper()
	root := t.TempDir()
	db := newProfilePackageDatabase(t, root)
	app := NewApp(root)
	app.db, app.config = db, config.DefaultConfig()
	app.config.Browser.UserDataRoot = filepath.Join(root, "user-data")
	app.browserMgr = browser.NewManager(app.config, root)
	app.browserMgr.ProfileDAO = browser.NewSQLiteProfileDAO(db.GetConn())
	app.browserMgr.ProxyDAO = browser.NewSQLiteProxyDAO(db.GetConn())
	app.browserMgr.ProxyVirtualGroupDAO = browser.NewSQLiteProxyVirtualGroupDAO(db.GetConn())
	return app
}

// newPackageSource 有四个实例：绑订阅节点、绑虚拟分组、直接填了带账号的代理、直连。
func newPackageSource(t *testing.T) (*App, []browser.Profile) {
	t.Helper()
	app := newPackageProxyApp(t)
	node := browser.Proxy{
		ProxyId: "node-1", ProxyName: "香港 01", ProxyConfig: "socks5://user:" + packageFakeSecret + "@10.9.8.7:1080", GroupName: "机场",
		SourceID: "sub-1", SourceURL: "https://sub.example.com/s?token=" + packageFakeToken, DnsServers: "https://dns.example.com/" + packageFakeToken,
	}
	direct := browser.Proxy{ProxyId: temporaryDirectProxyID, ProxyName: "直连", ProxyConfig: "direct://"}
	if err := app.browserMgr.ProxyDAO.ReplaceAll([]browser.Proxy{direct, node}); err != nil {
		t.Fatal(err)
	}
	if err := app.browserMgr.ProxyVirtualGroupDAO.Upsert(browser.ProxyVirtualGroup{GroupId: "vg", GroupName: "香港组", MemberProxyIds: []string{"node-1"}}); err != nil {
		t.Fatal(err)
	}
	bound := browser.Profile{ProfileId: "bound", ProfileName: "绑节点", UserDataDir: "bound", ProxyMode: browser.ProxyModeFixed}
	browser.BindProfileToProxy(&bound, node, true)
	plain := browser.Profile{ProfileId: "direct", ProfileName: "直连", UserDataDir: "direct", ProxyMode: browser.ProxyModeFixed}
	browser.BindProfileToProxy(&plain, direct, true)
	return app, []browser.Profile{
		bound,
		{ProfileId: "grouped", ProfileName: "绑分组", UserDataDir: "grouped", ProxyMode: browser.ProxyModeDynamic, ProxyGroupName: "香港组"},
		{ProfileId: "typed", ProfileName: "直接填的", UserDataDir: "typed", ProxyMode: browser.ProxyModeLocal, ProxyConfig: "http://user:" + packageFakeSecret + "@10.9.8.6:8080"},
		plain,
	}
}

// packageContains 在解压后的每个文件里搜。
func packageContains(t *testing.T, path string, words ...string) (found []string) {
	t.Helper()
	reader, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	for _, file := range reader.File {
		content, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(content)
		_ = content.Close()
		if err != nil {
			t.Fatal(err)
		}
		for _, word := range words {
			if strings.Contains(string(data), word) {
				found = append(found, file.Name+": "+word)
			}
		}
	}
	return found
}

var packageSecretWords = []string{packageFakeSecret, packageFakeToken, "sub.example.com", "10.9.8.7", "10.9.8.6"}

func importedProfile(t *testing.T, app *App, result ProfilePackageImportResult, oldID string) *browser.Profile {
	t.Helper()
	profile, err := app.browserMgr.ProfileDAO.GetById(result.ProfileMappings[oldID])
	if err != nil {
		t.Fatal(err)
	}
	return profile
}

func TestMuxPackageLeavesOutProxyCredentialsByDefault(t *testing.T) {
	source, profiles := newPackageSource(t)
	path := filepath.Join(t.TempDir(), "p.zip")
	if _, _, err := source.writeProfilePackageWithPortableSessions(path, profiles, "", false); err != nil {
		t.Fatal(err)
	}
	if found := packageContains(t, path, packageSecretWords...); len(found) > 0 {
		t.Fatalf("实例包里有账号或订阅地址: %q", found)
	}
	if found := packageContains(t, path, "香港 01"); len(found) == 0 {
		t.Fatal("实例包里应当有代理名称")
	}

	t.Run("本机没有同名代理", func(t *testing.T) {
		app := newPackageProxyApp(t)
		result, err := app.importProfilePackageFromPath(path)
		if err != nil {
			t.Fatal(err)
		}
		bound := importedProfile(t, app, result, "bound")
		if bound.ProxyId != "" || !strings.Contains(bound.ProxyBindError, "香港 01") || !strings.Contains(bound.ProxyBindError, "重新选择") {
			t.Errorf("应当要求重新选择: %q %q", bound.ProxyId, bound.ProxyBindError)
		}
		warnings := strings.Join(result.Warnings, "\n")
		if !strings.Contains(warnings, "香港 01") || !strings.Contains(warnings, "直接填的") {
			t.Errorf("导入结果应当说明哪些代理没有带上: %s", warnings)
		}
		// 对照：没有代理时启动都被拒绝，不会直连。
		for _, id := range []string{"bound", "grouped", "typed"} {
			profile := importedProfile(t, app, result, id)
			if server, _, _, err := app.resolveBrowserStartProxy(browserStartInput{ProfileID: profile.ProfileId}, profile); err == nil {
				t.Errorf("%s 没有代理却能启动: %q", id, server)
			}
		}
		if direct := importedProfile(t, app, result, "direct"); direct.ProxyConfig != "direct://" || direct.ProxyBindError != "" {
			t.Errorf("本来就直连的实例不受影响: %+v", direct)
		}
	})

	t.Run("按名称匹配", func(t *testing.T) {
		app := newPackageProxyApp(t)
		if err := app.browserMgr.ProxyDAO.ReplaceAll([]browser.Proxy{{ProxyId: "mine", ProxyName: "香港 01", ProxyConfig: "socks5://127.0.0.1:1"}}); err != nil {
			t.Fatal(err)
		}
		result, err := app.importProfilePackageFromPath(path)
		if err != nil {
			t.Fatal(err)
		}
		if bound := importedProfile(t, app, result, "bound"); bound.ProxyId != "mine" || bound.ProxyConfig != "socks5://127.0.0.1:1" {
			t.Errorf("应当匹配到本机的同名代理: %q %q", bound.ProxyId, bound.ProxyConfig)
		}
		if !strings.Contains(strings.Join(result.Warnings, "\n"), "请确认是同一个出口") {
			t.Errorf("按名称匹配的要提醒确认: %v", result.Warnings)
		}
		groups, err := app.browserMgr.ProxyVirtualGroupDAO.List()
		if err != nil || len(groups) != 1 || len(groups[0].MemberProxyIds) != 1 || groups[0].MemberProxyIds[0] != "mine" {
			t.Errorf("虚拟分组的成员也要匹配上: %+v %v", groups, err)
		}
	})
}

func TestMuxPackageSealsProxyCredentials(t *testing.T) {
	source, profiles := newPackageSource(t)
	path := filepath.Join(t.TempDir(), "sealed.zip")
	writeSealedPackage(t, source, path, profiles, "right-password")
	if found := packageContains(t, path, packageSecretWords...); len(found) > 0 {
		t.Fatalf("加密的实例包里有明文: %q", found)
	}

	app := newPackageProxyApp(t)
	preview, err := app.prepareProfilePackageImportFromPath(path)
	if err != nil || !preview.PortableSessionAvailable {
		t.Fatalf("导入前应当知道要输入密码: %+v, %v", preview, err)
	}
	for _, password := range []string{"", "wrong-password"} {
		if _, err := app.importProfilePackageFromPathWithModeAndPortableSession(path, "new", true, nil, password); err == nil || !strings.Contains(err.Error(), "密码") {
			t.Errorf("密码 %q 应当报错: %v", password, err)
		}
	}
	if list, _ := app.browserMgr.ProfileDAO.List(); len(list) != 0 {
		t.Fatalf("密码不对时不应当导入任何东西: %d 个", len(list))
	}
	result, err := app.importProfilePackageFromPathWithModeAndPortableSession(path, "new", true, nil, "right-password")
	if err != nil {
		t.Fatal(err)
	}
	bound := importedProfile(t, app, result, "bound")
	node, ok := app.browserMgr.GetProxyByID(bound.ProxyId)
	if !ok || !strings.Contains(node.ProxyConfig, packageFakeSecret) || !strings.Contains(node.SourceURL, packageFakeToken) || bound.ProxyBindError != "" {
		t.Errorf("输对密码后应当能直接用: %+v %+v", bound, node)
	}
	if typed := importedProfile(t, app, result, "typed"); !strings.Contains(typed.ProxyConfig, packageFakeSecret) {
		t.Errorf("直接填的代理也要恢复: %q", typed.ProxyConfig)
	}
}

// writeSealedPackage 相当于勾选“带上代理账号”后的导出。真实导出会启动浏览器读取 Cookie，这里只写代理部分，
// 完整流程见 TestRealPackageWithProxyCredentials。
func writeSealedPackage(t *testing.T, app *App, path string, profiles []browser.Profile, password string) {
	t.Helper()
	snapshot, err := app.collectProfilePackageDatabase(profiles)
	if err != nil {
		t.Fatal(err)
	}
	stripped, secrets := stripPackageProxies(&snapshot, profiles)
	sealed, err := sealPackageProxies(secrets, password)
	if err != nil {
		t.Fatal(err)
	}
	out, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(out)
	writeJSONToZip(t, writer, "manifest.json", ProfilePackageManifest{Format: profilePackageFormat, Version: profilePackageVersion, ProfileCount: len(profiles)})
	writeJSONToZip(t, writer, profilePackageDatabasePath, snapshot)
	writeJSONToZip(t, writer, "profiles.json", stripped)
	entry, err := writer.Create(packageProxySecretPath)
	if err == nil {
		_, err = entry.Write(sealed)
	}
	if err == nil {
		err = writer.Close()
	}
	if err == nil {
		err = out.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestMuxPackageRequiresPasswordForCredentials(t *testing.T) {
	app, _ := newPackageSource(t)
	if _, err := app.BrowserProfilePackageExportWithOptions([]string{"bound"}, ProfilePackageExportOptions{IncludeProxyCredentials: true}); err == nil || !strings.Contains(err.Error(), "密码") {
		t.Fatalf("没有密码时不能带上代理账号: %v", err)
	}
}
