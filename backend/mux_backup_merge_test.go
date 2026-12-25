package backend

import (
	"slices"
	"strings"
	"testing"

	"ant-chrome/backend/internal/browser"
	"ant-chrome/backend/internal/database"
)

type nativeRow struct {
	id, browser, user string
	control           bool
}

func addBackupProfiles(t *testing.T, db *database.DB, deletedAt string, ids ...string) {
	t.Helper()
	for _, id := range ids {
		if err := browser.NewSQLiteProfileDAO(db.GetConn()).Upsert(&BrowserProfile{
			ProfileId: id, ProfileName: "实例" + id, UserDataDir: id, DeletedAt: deletedAt,
		}); err != nil {
			t.Fatal(err)
		}
	}
}

func addNativeRows(t *testing.T, db *database.DB, rows ...nativeRow) {
	t.Helper()
	for _, row := range rows {
		if _, err := db.GetConn().Exec(`INSERT INTO mux_native_profiles (profile_id, browser, user_dir, allow_control, last_run) VALUES (?, ?, ?, ?, '{"pid":1}')`,
			row.id, row.browser, row.user, row.control); err != nil {
			t.Fatal(err)
		}
	}
}

func mergeBackup(t *testing.T, app *App, source *database.DB, path string) *backupMergeStats {
	t.Helper()
	if err := source.Close(); err != nil {
		t.Fatal(err)
	}
	stats := &backupMergeStats{}
	if _, err := app.backupMergeDatabaseFromSource(path, nil, stats); err != nil {
		t.Fatal(err)
	}
	return stats
}

func TestBackupMergeKeepsNativeProfiles(t *testing.T) {
	source, path := newKernelTestDB(t, "source.db")
	addBackupProfiles(t, source, "", "plain", "chrome", "same-user", "known", "purged")
	addNativeRows(t, source,
		nativeRow{"chrome", "chrome", "Default", true},
		nativeRow{"same-user", "chrome", "Profile 1", true},
		nativeRow{"known", "edge", "Default", false},
		nativeRow{"purged", "edge", "Profile 1", true},
	)
	app := NewApp(t.TempDir())
	app.db, _ = newKernelTestDB(t, "target.db")
	addBackupProfiles(t, app.db, "", "mine", "known")
	addNativeRows(t, app.db,
		nativeRow{"mine", "chrome", "Profile 1", true},
		nativeRow{"known", "edge", "Default", true},
		nativeRow{"purged", "brave", "Default", true}, // 实例早已彻底删除，只剩这一行
	)
	mergeBackup(t, app, source, path)

	got, err := app.NativeProfiles()
	if err != nil {
		t.Fatal(err)
	}
	slices.SortFunc(got, func(a, b NativeProfile) int { return strings.Compare(a.ProfileId, b.ProfileId) })
	want := []nativeRow{
		{"chrome", "chrome", "Default", false}, // 换了电脑，要重新允许控制
		{"known", "edge", "Default", true},     // 本机已有的不变
		{"mine", "chrome", "Profile 1", true},
		{"purged", "edge", "Profile 1", false},
	}
	for i, profile := range got {
		if row := (nativeRow{profile.ProfileId, profile.Browser, profile.UserDir, profile.AllowControl}); i >= len(want) || row != want[i] {
			t.Errorf("第 %d 个原生实例: %+v", i, row)
		}
	}
	if len(got) != len(want) {
		t.Errorf("原生实例有 %d 个，应为 %d 个", len(got), len(want))
	}
	profiles, err := browser.NewSQLiteProfileDAO(app.db.GetConn()).List()
	if err != nil {
		t.Fatal(err)
	}
	for _, profile := range profiles {
		if profile.ProfileId == "same-user" {
			t.Error("同一个浏览器用户导入成了第二个实例")
		}
	}
	var run string
	if err := app.db.GetConn().QueryRow(`SELECT last_run FROM mux_native_profiles WHERE profile_id = 'chrome'`).Scan(&run); err != nil || run != "" {
		t.Errorf("别的电脑上的运行标记不该带过来: %q %v", run, err)
	}
}

func TestBackupMergeListsProfilesInTrash(t *testing.T) {
	source, path := newKernelTestDB(t, "source.db")
	addBackupProfiles(t, source, "", "lost", "kept", "new")
	addBackupProfiles(t, source, "2026-01-01T00:00:00Z", "both")
	app := NewApp(t.TempDir())
	app.db, _ = newKernelTestDB(t, "target.db")
	addBackupProfiles(t, app.db, "", "kept")
	addBackupProfiles(t, app.db, "2026-01-02T00:00:00Z", "lost", "both")

	stats := mergeBackup(t, app, source, path)
	if len(stats.Notes) != 1 || !strings.Contains(stats.Notes[0], "实例lost") || strings.Contains(stats.Notes[0], "实例both") || strings.Contains(stats.Notes[0], "实例kept") {
		t.Errorf("应该只点名备份里有、本机在回收站的实例: %q", stats.Notes)
	}
}

func TestBackupMergeAcceptsOldBackups(t *testing.T) {
	source, path := newKernelTestDB(t, "source.db")
	addBackupProfiles(t, source, "", "lost")
	for _, statement := range []string{`DROP INDEX idx_browser_profiles_deleted_at`, `DROP TABLE mux_native_profiles`, `ALTER TABLE browser_profiles DROP COLUMN deleted_at`} {
		if _, err := source.GetConn().Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	app := NewApp(t.TempDir())
	app.db, _ = newKernelTestDB(t, "target.db")
	addBackupProfiles(t, app.db, "2026-01-02T00:00:00Z", "lost")
	if stats := mergeBackup(t, app, source, path); len(stats.Notes) != 1 {
		t.Errorf("旧备份也应该提示回收站里的实例: %q", stats.Notes)
	}
}

// 合并到最后一步才失败，前面已经导入的实例也要全部撤回。
func TestBackupMergeFailureChangesNothing(t *testing.T) {
	source, path := newKernelTestDB(t, "source.db")
	addBackupProfiles(t, source, "", "new")
	for _, statement := range []string{
		`DROP TABLE mux_native_profiles`,
		`CREATE TABLE mux_native_profiles (profile_id TEXT, browser TEXT, user_dir TEXT)`,
		`INSERT INTO mux_native_profiles VALUES ('new', NULL, 'Default')`,
	} {
		if _, err := source.GetConn().Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := source.Close(); err != nil {
		t.Fatal(err)
	}
	app := NewApp(t.TempDir())
	app.db, _ = newKernelTestDB(t, "target.db")
	addBackupProfiles(t, app.db, "", "mine")
	addNativeRows(t, app.db, nativeRow{"mine", "chrome", "Default", true})
	if _, err := app.backupMergeDatabaseFromSource(path, nil, &backupMergeStats{}); err == nil || !strings.Contains(err.Error(), "原生模式") {
		t.Fatalf("应该导入失败: %v", err)
	}
	profiles, err := browser.NewSQLiteProfileDAO(app.db.GetConn()).List()
	if err != nil || len(profiles) != 1 || profiles[0].ProfileId != "mine" {
		t.Errorf("本机的实例变了: %v, %v", profiles, err)
	}
	if native, err := app.NativeProfiles(); err != nil || len(native) != 1 || !native[0].AllowControl {
		t.Errorf("本机的原生设置变了: %v, %v", native, err)
	}
}
