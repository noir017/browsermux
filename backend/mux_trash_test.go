package backend

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"ant-chrome/backend/internal/browser"
	"ant-chrome/backend/internal/config"
	"ant-chrome/backend/internal/launchcode"
)

// startTrashApp 用同一个数据库走一遍启动时和实例、快捷码有关的步骤。
func startTrashApp(t *testing.T, root string, previous *App) *App {
	t.Helper()
	app := NewApp(root)
	app.config = config.DefaultConfig()
	if previous == nil {
		app.db, _ = newKernelTestDB(t, "app.db")
	} else {
		app.db = previous.db
	}
	if err := app.startupInitManagers(app.config, app.db); err != nil {
		t.Fatal(err)
	}
	app.startupInitLaunchCode(nil)
	return app
}

func createWithCode(t *testing.T, app *App, name, code string) *browser.Profile {
	t.Helper()
	profile, err := app.browserMgr.Create(BrowserProfileInput{ProfileName: name})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.launchCodeSvc.SetCode(profile.ProfileId, code); err != nil {
		t.Fatalf("%s 不能使用 %s: %v", name, code, err)
	}
	return profile
}

func TestStartupCleanupFreesLaunchCodes(t *testing.T) {
	root := t.TempDir()
	app := startTrashApp(t, root, nil)
	expired := createWithCode(t, app, "过期", "EXPIRED")
	recent := createWithCode(t, app, "刚删", "RECENT")
	dao := app.browserMgr.ProfileDAO
	for id, age := range map[string]time.Duration{expired.ProfileId: 30 * 24 * time.Hour, recent.ProfileId: time.Hour} {
		if err := dao.SoftDelete(id, time.Now().Add(-age).Format(time.RFC3339)); err != nil {
			t.Fatal(err)
		}
	}
	// 以前的版本清理后留下的。
	codes := launchcode.NewSQLiteLaunchCodeDAO(app.db.GetConn())
	if err := codes.Upsert("gone-long-ago", "ORPHAN"); err != nil {
		t.Fatal(err)
	}

	app = startTrashApp(t, root, app)
	left, err := codes.LoadAll()
	if err != nil || len(left) != 1 || left[recent.ProfileId] != "RECENT" {
		t.Errorf("应该只剩回收站里没过期的码: %v, %v", left, err)
	}
	createWithCode(t, app, "新的1", "EXPIRED")
	createWithCode(t, app, "新的2", "ORPHAN")
}

func TestAPIDeleteKeepsLaunchCodeForRestore(t *testing.T) {
	app := startTrashApp(t, t.TempDir(), nil)
	profile := createWithCode(t, app, "买家", "BUYER_001")
	server := launchcode.NewLaunchServer(app.launchCodeSvc, app, app.browserMgr, 0)
	call := func(method, path, body string) int {
		request := httptest.NewRequest(method, "http://127.0.0.1"+path, bytes.NewBufferString(body))
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		launchcode.NewTestHandler(server).ServeHTTP(response, request)
		return response.Code
	}
	if status := call(http.MethodDelete, "/api/profiles/"+profile.ProfileId, ""); status != http.StatusOK {
		t.Fatalf("删除返回 %d", status)
	}
	if _, err := app.browserMgr.Restore(profile.ProfileId); err != nil {
		t.Fatal(err)
	}
	if code, err := app.launchCodeSvc.EnsureCode(profile.ProfileId); err != nil || code != "BUYER_001" {
		t.Errorf("恢复后快捷码变成了 %q, %v", code, err)
	}

	// 在用的不能抢；删掉以后，脚本常常马上用同一个码重建，不能报已存在。
	create := `{"profile":{"profileName":"重建"},"launchCode":"BUYER_001"}`
	if status := call(http.MethodPost, "/api/profiles", create); status != http.StatusConflict {
		t.Errorf("码还在用时应该冲突，返回 %d", status)
	}
	if status := call(http.MethodDelete, "/api/profiles/"+profile.ProfileId, ""); status != http.StatusOK {
		t.Fatalf("删除返回 %d", status)
	}
	if status := call(http.MethodGet, "/api/launch/BUYER_001", ""); status != http.StatusNotFound {
		t.Errorf("回收站里的实例按码启动返回 %d", status)
	}
	if status := call(http.MethodPost, "/api/profiles", create); status != http.StatusCreated {
		t.Errorf("删除后用同一个码重建返回 %d", status)
	}
	if _, err := app.browserMgr.Restore(profile.ProfileId); err != nil {
		t.Fatal(err)
	}
	if code, err := app.launchCodeSvc.EnsureCode(profile.ProfileId); err != nil || code == "BUYER_001" || code == "" {
		t.Errorf("码已经给了别人，恢复后应该分一个新的: %q, %v", code, err)
	}
}
