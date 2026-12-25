package backend

import (
	"os"
	"path/filepath"
	"testing"

	"ant-chrome/backend/internal/config"
	"ant-chrome/backend/internal/database"
)

// newBackupMachine 准备一台装好程序的电脑，数据库放在平时的位置。
func newBackupMachine(t *testing.T, root string) *App {
	t.Helper()
	app := NewApp(root)
	app.config = config.DefaultConfig()
	if err := os.MkdirAll(filepath.Join(root, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := database.NewDB(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	app.db = db
	if err := app.config.Save(app.resolveAppPath("config.yaml")); err != nil {
		t.Fatal(err)
	}
	if err := app.startupInitManagers(app.config, db); err != nil {
		t.Fatal(err)
	}
	return app
}

func addMachineProfile(t *testing.T, app *App, id, dir string, hasData bool) string {
	t.Helper()
	profile := &BrowserProfile{ProfileId: id, ProfileName: "实例" + id, UserDataDir: dir}
	if err := app.browserMgr.ProfileDAO.Upsert(profile); err != nil {
		t.Fatal(err)
	}
	app.browserMgr.Profiles[id] = profile
	resolved := app.browserMgr.ResolveUserDataDir(profile)
	if hasData {
		writeMuxTestFile(t, filepath.Join(resolved, "Default", "Cookies"), id+" 的登录状态")
	}
	return resolved
}

func exportMachine(t *testing.T, app *App) (string, map[string]interface{}) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "backup.zip")
	result, err := app.backupExportPackageToPath(path)
	if err != nil {
		t.Fatal(err)
	}
	return path, result
}

func importMachine(t *testing.T, app *App, path string) map[string]interface{} {
	t.Helper()
	result, err := app.backupImportFromPathLocked(path)
	if err != nil {
		t.Fatal(err)
	}
	if result["rolledBack"] == true {
		t.Fatalf("导入被回滚: %v", result["failedComponents"])
	}
	return result
}

func machineLogin(t *testing.T, app *App, id string) (login, dir string) {
	t.Helper()
	profile, err := app.browserMgr.ProfileDAO.GetById(id)
	if err != nil {
		t.Fatalf("实例 %s 没有恢复: %v", id, err)
	}
	dir = app.browserMgr.ResolveUserDataDir(profile)
	data, _ := os.ReadFile(filepath.Join(dir, "Default", "Cookies"))
	return string(data), dir
}

// 程序启动时会登记内置插件，它的 ID 不符合 Chrome 的格式，以前会让全量导入每次都回滚。
func TestFullBackupImportWithBuiltinExtension(t *testing.T) {
	source := newBackupMachine(t, t.TempDir())
	addMachineProfile(t, source, "normal", "normal", true)
	path, _ := exportMachine(t, source)

	target := newBackupMachine(t, t.TempDir())
	importMachine(t, target, path)
	if login, _ := machineLogin(t, target, "normal"); login != "normal 的登录状态" {
		t.Errorf("恢复后没有登录状态: %q", login)
	}
	rows, err := target.db.GetConn().Query(`SELECT extension_id, install_dir FROM browser_extensions`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var id, dir string
		if err := rows.Scan(&id, &dir); err != nil {
			t.Fatal(err)
		}
		count++
		if want := target.resolveAppPath("data/extensions/" + id); !backupSamePath(dir, want) {
			t.Errorf("插件 %s 的目录是 %s，应为 %s", id, dir, want)
		}
	}
	if count == 0 {
		t.Error("内置插件没有登记，这个测试没有验到东西")
	}
}
