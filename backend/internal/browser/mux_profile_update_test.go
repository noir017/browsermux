package browser

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"ant-chrome/backend/internal/config"
	"ant-chrome/backend/internal/database"
)

// failingProfileDAO 可以按需让写入失败，模拟磁盘满或数据库被占用。
type failingProfileDAO struct {
	*SQLiteProfileDAO
	fail bool
}

func (d *failingProfileDAO) Upsert(profile *Profile) error {
	if d.fail {
		return errors.New("写入失败")
	}
	return d.SQLiteProfileDAO.Upsert(profile)
}

func newMuxTestManager(t *testing.T) (*Manager, *failingProfileDAO) {
	t.Helper()
	root := t.TempDir()
	db, err := database.NewDB(filepath.Join(root, "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	manager := NewManager(config.DefaultConfig(), root)
	dao := &failingProfileDAO{SQLiteProfileDAO: NewSQLiteProfileDAO(db.GetConn())}
	manager.ProfileDAO = dao
	return manager, dao
}

func createMuxTestProfile(t *testing.T, manager *Manager) *Profile {
	t.Helper()
	profile, err := manager.Create(ProfileInput{
		ProfileName:     "原名",
		UserDataDir:     "origin",
		ProxyId:         directProxyID,
		FingerprintArgs: []string{"--fingerprint=1"},
		LaunchArgs:      []string{"--lang=zh-CN"},
		Tags:            []string{"旧标签"},
		Keywords:        []string{"旧关键字"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return profile
}

var muxChangedInput = ProfileInput{
	ProfileName:     "新名",
	UserDataDir:     "other",
	ProxyId:         directProxyID,
	FingerprintArgs: []string{"--fingerprint=2"},
	Keywords:        []string{"新关键字"},
}

// 修改报错时，内存和数据库都要和修改前一样；否则下次随便改一项，就会把没改成的内容一起存进去。
func TestFailedUpdateChangesNothing(t *testing.T) {
	withoutProxy := muxChangedInput
	withoutProxy.ProxyId = ""
	cases := []struct {
		name   string
		fail   bool
		update func(m *Manager, id string) error
	}{
		{"没有给代理", false, func(m *Manager, id string) error {
			_, err := m.Update(id, withoutProxy)
			return err
		}},
		{"数据库写不进", true, func(m *Manager, id string) error {
			_, err := m.Update(id, muxChangedInput)
			return err
		}},
		{"设置关键字时数据库写不进", true, func(m *Manager, id string) error {
			_, err := m.SetKeywords(id, []string{"新关键字"})
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			manager, dao := newMuxTestManager(t)
			profile := createMuxTestProfile(t, manager)
			before := *profile
			stored, err := dao.GetById(profile.ProfileId)
			if err != nil {
				t.Fatal(err)
			}

			dao.fail = tc.fail
			if err := tc.update(manager, profile.ProfileId); err == nil {
				t.Fatal("应该报错")
			}
			if after := *manager.Profiles[profile.ProfileId]; !reflect.DeepEqual(after, before) {
				t.Errorf("内存里的实例被改了\n修改前 %+v\n修改后 %+v", before, after)
			}
			storedAfter, err := dao.GetById(profile.ProfileId)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(storedAfter, stored) {
				t.Errorf("数据库里的实例被改了\n修改前 %+v\n修改后 %+v", stored, storedAfter)
			}
		})
	}
}

// 没有数据库时存在 config.yaml 里，写不进同样要还原。
func TestFailedUpdateChangesNothingWithoutDatabase(t *testing.T) {
	root := t.TempDir()
	manager := NewManager(config.DefaultConfig(), root)
	profile := createMuxTestProfile(t, manager)
	before := *profile
	storedBefore := manager.Config.Browser.Profiles

	configPath := filepath.Join(root, "config.yaml")
	if err := os.Remove(configPath); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(configPath, "占位"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Update(profile.ProfileId, muxChangedInput); err == nil {
		t.Fatal("应该报错")
	}
	if after := *manager.Profiles[profile.ProfileId]; !reflect.DeepEqual(after, before) {
		t.Errorf("内存里的实例被改了\n修改前 %+v\n修改后 %+v", before, after)
	}
	if !reflect.DeepEqual(manager.Config.Browser.Profiles, storedBefore) {
		t.Errorf("待保存的配置被改了: %+v", manager.Config.Browser.Profiles)
	}
}

// 实例运行时也能修改，运行状态要保留；其他地方拿着的指针也要看到新内容。
func TestUpdateKeepsRuntimeState(t *testing.T) {
	manager, _ := newMuxTestManager(t)
	profile := createMuxTestProfile(t, manager)
	profile.Running, profile.Pid, profile.DebugPort, profile.DebugReady = true, 4321, 9333, true

	input := muxChangedInput
	input.UserDataDir = profile.UserDataDir // 运行中不能换目录
	updated, err := manager.Update(profile.ProfileId, input)
	if err != nil {
		t.Fatal(err)
	}
	if !updated.Running || updated.Pid != 4321 || updated.DebugPort != 9333 || !updated.DebugReady {
		t.Errorf("运行状态丢了: %+v", updated)
	}
	if manager.Profiles[profile.ProfileId] != profile || profile.ProfileName != "新名" {
		t.Errorf("原来的指针看不到修改: %+v", profile)
	}
}
