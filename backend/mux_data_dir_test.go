package backend

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ant-chrome/backend/internal/browser"
	"ant-chrome/backend/internal/config"
	"ant-chrome/mux/dirmove"
)

type dataDirFixture struct {
	*App
	t       *testing.T
	running string // 不为空时，表示有浏览器进程在用这个目录
}

// newDataDirApp 准备三个有数据的实例：普通的、回收站里的、自己填了完整路径的，再加一个没打开过的。
func newDataDirApp(t *testing.T) *dataDirFixture {
	t.Helper()
	db, _ := newKernelTestDB(t, "app.db")
	app := NewApp(t.TempDir())
	app.db, app.config = db, config.DefaultConfig()
	app.browserMgr = browser.NewManager(app.config, app.appRoot)
	app.browserMgr.ProfileDAO = browser.NewSQLiteProfileDAO(db.GetConn())
	fixture := &dataDirFixture{App: app, t: t}
	oldList := muxListBrowserProcesses
	t.Cleanup(func() { muxListBrowserProcesses = oldList })
	muxListBrowserProcesses = func() ([]browserUserDataProcess, error) {
		if fixture.running == "" {
			return nil, nil
		}
		return []browserUserDataProcess{{PID: 1, CommandLine: "chrome --user-data-dir=" + fixture.running + " --x"}}, nil
	}
	if err := app.config.Save(app.resolveAppPath("config.yaml")); err != nil {
		t.Fatal(err)
	}
	for _, profile := range []*BrowserProfile{
		{ProfileId: "active", ProfileName: "在用", UserDataDir: "active"},
		{ProfileId: "trashed", ProfileName: "回收站", UserDataDir: "", DeletedAt: "2099-01-01T00:00:00Z"},
		{ProfileId: "custom", ProfileName: "完整路径", UserDataDir: filepath.Join(t.TempDir(), "custom")},
		{ProfileId: "fresh", ProfileName: "没打开过", UserDataDir: "fresh"},
	} {
		if err := app.browserMgr.ProfileDAO.Upsert(profile); err != nil {
			t.Fatal(err)
		}
		if profile.ProfileId != "fresh" {
			writeMuxTestFile(t, filepath.Join(app.browserMgr.ResolveUserDataDir(profile), "Default", "Cookies"), profile.ProfileId+" 的登录状态")
		}
	}
	app.browserMgr.InitData()
	return fixture
}

// dirs 返回数据库里每个实例的目录，并确认内存里的一致。
func (f *dataDirFixture) dirs() map[string]string {
	f.t.Helper()
	rows, err := f.db.GetConn().Query(`SELECT profile_id, user_data_dir FROM browser_profiles`)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	dirs := map[string]string{}
	for rows.Next() {
		var id, dir string
		if err := rows.Scan(&id, &dir); err != nil {
			f.t.Fatal(err)
		}
		dirs[id] = dir
		if profile := f.browserMgr.Profiles[id]; profile != nil && profile.UserDataDir != dir {
			f.t.Errorf("%s 内存里是 %q，数据库里是 %q", id, profile.UserDataDir, dir)
		}
	}
	return dirs
}

// login 按现在的设置读实例的登录状态，和打开实例时看到的一样。
func (f *dataDirFixture) login(id string) string {
	f.t.Helper()
	dir := f.browserMgr.ResolveUserDataDir(&BrowserProfile{ProfileId: id, UserDataDir: f.dirs()[id]})
	data, _ := os.ReadFile(filepath.Join(dir, "Default", "Cookies"))
	return string(data)
}

func (f *dataDirFixture) assertLogins() {
	f.t.Helper()
	for _, id := range []string{"active", "trashed", "custom"} {
		if got := f.login(id); got != id+" 的登录状态" {
			f.t.Errorf("%s 的登录状态没了: %q", id, got)
		}
	}
}

// assertUnchanged 执行 change，要求它失败，并且文件、设置和数据库都和之前一样。
func (f *dataDirFixture) assertUnchanged(want string, change func() error) {
	f.t.Helper()
	files, dirs, root := readMuxTestTree(f.t, f.appRoot), f.dirs(), f.config.Browser.UserDataRoot
	err := change()
	if err == nil || !strings.Contains(err.Error(), want) {
		f.t.Fatalf("应该失败并说明“%s”，得到: %v", want, err)
	}
	assertMuxTree(f.t, f.appRoot, files)
	if after := f.dirs(); !maps.Equal(after, dirs) {
		f.t.Errorf("实例的目录变了: %v，应为 %v", after, dirs)
	}
	if f.config.Browser.UserDataRoot != root {
		f.t.Errorf("根目录变成了 %q", f.config.Browser.UserDataRoot)
	}
	f.assertLogins()
	if f.mux.movingData {
		f.t.Error("结束后仍然不让启动实例")
	}
}

func savedRoot(t *testing.T, app *App) string {
	t.Helper()
	saved, err := config.Load(app.resolveAppPath("config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return saved.Browser.UserDataRoot
}

func TestSaveSettingsDoesNotOrphanData(t *testing.T) {
	app := newDataDirApp(t)
	settings := app.GetBrowserSettings()
	settings.UserDataRoot = "elsewhere"
	app.assertUnchanged("2 个实例", func() error { return app.SaveBrowserSettings(settings) })

	settings.UserDataRoot = "./data/"
	settings.RestoreLastSession = true
	if err := app.SaveBrowserSettings(settings); err != nil {
		t.Errorf("根目录没有变时应该能保存: %v", err)
	}
	app.assertLogins()
}

func TestDataRootMove(t *testing.T) {
	app := newDataDirApp(t)
	target := filepath.Join(t.TempDir(), "新 目录")
	oldFiles := readMuxTestTree(t, app.resolveAppPath("data"))
	plan, err := app.DataRootPlan(target)
	if err != nil || plan.Instances != 2 || plan.Bytes == 0 || plan.MoveBlocked != "" {
		t.Fatalf("计划不对: %+v, %v", plan, err)
	}
	result, err := app.DataRootChange(target, dataRootMove)
	if err != nil || result.Moved != 2 || len(result.Stay) != 0 {
		t.Fatalf("搬迁失败: %+v, %v", result, err)
	}
	app.assertLogins()
	if root := savedRoot(t, app.App); root != target {
		t.Errorf("保存的根目录是 %q", root)
	}
	if _, err := os.Stat(filepath.Join(target, "active", "Default", "Cookies")); err != nil {
		t.Errorf("数据没有搬过去: %v", err)
	}
	assertMuxTree(t, app.resolveAppPath("data"), oldFiles)
	settings := app.GetBrowserSettings()
	if err := app.SaveBrowserSettings(settings); err != nil {
		t.Errorf("搬完后保存其余设置失败: %v", err)
	}
}

func TestDataRootKeep(t *testing.T) {
	app := newDataDirApp(t)
	target := filepath.Join(t.TempDir(), "new")
	files := readMuxTestTree(t, app.resolveAppPath("data"))
	if _, err := app.DataRootChange(target, dataRootKeep); err != nil {
		t.Fatal(err)
	}
	app.assertLogins()
	assertMuxTree(t, app.resolveAppPath("data"), files)
	if root := savedRoot(t, app.App); root != target {
		t.Errorf("保存的根目录是 %q", root)
	}
	created, err := app.browserMgr.Create(BrowserProfileInput{ProfileName: "新实例"})
	if err != nil {
		t.Fatal(err)
	}
	if dir := app.browserMgr.ResolveUserDataDir(created); filepath.Dir(dir) != target {
		t.Errorf("新实例没有用新的根目录: %s", dir)
	}

	// 再换一次并选择搬迁：已经固定在原处的不动，仍然能用。
	second := filepath.Join(t.TempDir(), "second")
	if _, err := app.DataRootChange(second, dataRootMove); err != nil {
		t.Fatal(err)
	}
	app.assertLogins()
}

func TestDataRootChangeFailureKeepsEverything(t *testing.T) {
	target := func(t *testing.T) string { return filepath.Join(t.TempDir(), "new", "root") }

	t.Run("有实例在运行", func(t *testing.T) {
		app := newDataDirApp(t)
		app.running = app.resolveAppPath("data/active")
		for _, mode := range []string{dataRootMove, dataRootKeep} {
			app.assertUnchanged("在用", func() error { _, err := app.DataRootChange(target(t), mode); return err })
		}
		app.assertUnchanged("在用", func() error { _, err := app.DataRootPlan(target(t)); return err })
		settings := app.GetBrowserSettings()
		settings.UserDataRoot = target(t)
		app.assertUnchanged("在用", func() error { return app.SaveBrowserSettings(settings) })
	})
	t.Run("没有选择", func(t *testing.T) {
		app := newDataDirApp(t)
		app.assertUnchanged("请选择", func() error { _, err := app.DataRootChange(target(t), ""); return err })
	})
	t.Run("新位置已有内容", func(t *testing.T) {
		app, root := newDataDirApp(t), target(t)
		writeMuxTestFile(t, filepath.Join(root, "active", "x"), "别人的")
		app.assertUnchanged("已经有内容", func() error { _, err := app.DataRootChange(root, dataRootMove); return err })
		assertMuxTree(t, root, map[string]string{"active/x": "别人的"})
	})
	t.Run("程序自己的目录", func(t *testing.T) {
		app := newDataDirApp(t)
		for _, root := range []string{"data/snapshots", "data/extensions/x", "chrome", "data/active/sub", "."} {
			app.assertUnchanged("不能用", func() error { _, err := app.DataRootChange(root, dataRootMove); return err })
		}
	})
	t.Run("设置保存失败", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root 不受文件权限限制")
		}
		for _, mode := range []string{dataRootMove, dataRootKeep} {
			app, root := newDataDirApp(t), target(t)
			if err := os.Chmod(app.resolveAppPath("config.yaml"), 0o444); err != nil {
				t.Fatal(err)
			}
			app.assertUnchanged("没有改成", func() error { _, err := app.DataRootChange(root, mode); return err })
			if _, err := os.Stat(filepath.Dir(root)); !os.IsNotExist(err) {
				t.Errorf("%s: 新位置留下了内容: %v", mode, err)
			}
			if saved := savedRoot(t, app.App); saved != "data" {
				t.Errorf("%s: 保存的根目录变成了 %q", mode, saved)
			}
		}
	})
	t.Run("新位置写不进", func(t *testing.T) {
		app, parent := newDataDirApp(t), t.TempDir()
		lockMuxTestDir(t, parent)
		app.assertUnchanged("搬迁失败", func() error {
			_, err := app.DataRootChange(filepath.Join(parent, "new"), dataRootMove)
			return err
		})
	})
	t.Run("复制期间数据变了", func(t *testing.T) {
		app, root := newDataDirApp(t), target(t)
		from := app.resolveAppPath("data/active")
		err := app.muxRelocate(muxRelocation{
			moves: []dirmove.Dir{{From: from, To: filepath.Join(root, "active")}},
			root:  root,
			check: func() error {
				writeMuxTestFile(t, filepath.Join(from, "Default", "New"), "刚写的")
				return nil
			},
			commit: func() error { t.Error("不应该切换"); return nil },
		})
		if err == nil || !strings.Contains(err.Error(), "有改动") {
			t.Errorf("应该发现改动: %v", err)
		}
		if _, err := os.Stat(root); !os.IsNotExist(err) {
			t.Errorf("新位置留下了内容: %v", err)
		}
	})
}

// lockMuxTestDir 让目录暂时写不进。
func lockMuxTestDir(t *testing.T, dir string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root 不受目录权限限制")
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
}

func TestStartIsBlockedWhileMoving(t *testing.T) {
	app := newDataDirApp(t)
	app.mux.movingData = true
	if _, err := app.BrowserInstanceStart("active"); err == nil || !strings.Contains(err.Error(), "正在搬迁") {
		t.Errorf("搬迁期间应该不让启动: %v", err)
	}
}

func TestProfileDataDirMove(t *testing.T) {
	app := newDataDirApp(t)
	target := filepath.Join(t.TempDir(), "own")
	old := app.resolveAppPath("data/active")
	files := readMuxTestTree(t, old)
	if plan, err := app.ProfileDataDirPlan("active", target); err != nil || plan.Instances != 1 || plan.From != old || plan.To != target {
		t.Fatalf("计划不对: %+v, %v", plan, err)
	}
	for _, same := range []string{"", "active", old} {
		if plan, err := app.ProfileDataDirPlan("active", same); err != nil || plan.Instances != 0 {
			t.Errorf("目录 %q 没有变，不用问: %+v, %v", same, plan, err)
		}
	}
	app.running = old
	app.assertUnchanged("在用", func() error { return app.ProfileDataDirMove("active", target) })
	app.running = app.browserMgr.ResolveUserDataDir(app.browserMgr.Profiles["custom"])
	if err := app.ProfileDataDirMove("active", target); err != nil {
		t.Fatalf("别的实例在运行不应该影响: %v", err)
	}
	app.assertLogins()
	assertMuxTree(t, old, files)
	assertMuxTree(t, target, files)

	app.running = ""
	app.assertUnchanged("已经有内容", func() error { return app.ProfileDataDirMove("custom", filepath.Dir(old)+"/trashed") })
}
