package backend

import (
	"slices"
	"testing"

	"ant-chrome/backend/internal/browser"
	"ant-chrome/backend/internal/config"
)

// newTagsApp 准备三个带标签的实例。
func newTagsApp(t *testing.T) *App {
	t.Helper()
	db, _ := newKernelTestDB(t, "app.db")
	app := NewApp(t.TempDir())
	app.db, app.config = db, config.DefaultConfig()
	app.browserMgr = browser.NewManager(app.config, app.appRoot)
	app.browserMgr.ProfileDAO = browser.NewSQLiteProfileDAO(db.GetConn())
	for _, id := range []string{"a", "b", "c"} {
		if err := app.browserMgr.ProfileDAO.Upsert(&BrowserProfile{ProfileId: id, ProfileName: id, UserDataDir: id, Tags: []string{"旧", "共同", id}}); err != nil {
			t.Fatal(err)
		}
	}
	app.browserMgr.InitData()
	return app
}

func assertTags(t *testing.T, app *App, want func(id string) []string) {
	t.Helper()
	stored, err := app.browserMgr.ProfileDAO.List()
	if err != nil {
		t.Fatal(err)
	}
	for _, profile := range stored {
		expected := want(profile.ProfileId)
		if !slices.Equal(profile.Tags, expected) {
			t.Errorf("库里 %s 的标签是 %q，应为 %q", profile.ProfileId, profile.Tags, expected)
		}
		if live := app.browserMgr.Profiles[profile.ProfileId]; !slices.Equal(live.Tags, expected) || live.UpdatedAt != profile.UpdatedAt {
			t.Errorf("内存里 %s 的标签是 %q，应为 %q", profile.ProfileId, live.Tags, expected)
		}
	}
}

var tagEdits = map[string]struct {
	edit func(app *App) error
	want func(id string) []string
}{
	"添加": {
		func(app *App) error {
			return app.BrowserProfileBatchSetTags([]string{"a", "b", "c", "a"}, []string{"新", "共同"}, false)
		},
		func(id string) []string { return []string{"旧", "共同", id, "新"} },
	},
	"替换": {
		func(app *App) error {
			return app.BrowserProfileBatchSetTags([]string{"a", "b", "c"}, []string{"新"}, true)
		},
		func(string) []string { return []string{"新"} },
	},
	"移除": {
		func(app *App) error {
			return app.BrowserProfileBatchRemoveTags([]string{"a", "b", "c"}, []string{"旧"})
		},
		func(id string) []string { return []string{"共同", id} },
	},
	"改名": {
		func(app *App) error { return app.BrowserRenameTag("旧", "共同") },
		func(id string) []string { return []string{"共同", id} },
	},
}

func TestBatchTagEdits(t *testing.T) {
	for name, test := range tagEdits {
		t.Run(name, func(t *testing.T) {
			app := newTagsApp(t)
			if err := test.edit(app); err != nil {
				t.Fatal(err)
			}
			assertTags(t, app, test.want)
		})
	}
}

// 其中一个实例存不进去时，整批都不改；以前前面的已经改了，出错的那个内存和库里还不一致。
func TestFailedBatchTagEditChangesNothing(t *testing.T) {
	for name, test := range tagEdits {
		t.Run(name, func(t *testing.T) {
			app := newTagsApp(t)
			if _, err := app.db.GetConn().Exec(`CREATE TRIGGER refuse BEFORE UPDATE ON browser_profiles WHEN NEW.profile_id = 'b' BEGIN SELECT RAISE(ABORT, '写入失败'); END`); err != nil {
				t.Fatal(err)
			}
			if err := test.edit(app); err == nil {
				t.Fatal("应该报错")
			}
			assertTags(t, app, func(id string) []string { return []string{"旧", "共同", id} })
		})
	}
}

// 整批替换后各实例的标签互不相干，改一个不能带着改别的。
func TestReplacedTagsAreIndependent(t *testing.T) {
	app := newTagsApp(t)
	if err := app.BrowserProfileBatchSetTags([]string{"a", "b"}, []string{"一", "二"}, true); err != nil {
		t.Fatal(err)
	}
	if err := app.BrowserProfileBatchRemoveTags([]string{"a"}, []string{"一"}); err != nil {
		t.Fatal(err)
	}
	if tags := app.browserMgr.Profiles["b"].Tags; !slices.Equal(tags, []string{"一", "二"}) {
		t.Errorf("没有动过的实例标签变成了 %q", tags)
	}
}
