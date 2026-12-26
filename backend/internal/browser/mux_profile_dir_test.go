package browser

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const muxTestCookie = "登录状态"

// addStoredProfile 直接写库，模拟以前留下的实例（现在新建时会拦住重复的目录）。
func addStoredProfile(t *testing.T, manager *Manager, id, dir string) *Profile {
	t.Helper()
	profile := &Profile{ProfileId: id, ProfileName: "实例" + id, UserDataDir: dir}
	if err := manager.addProfile(profile); err != nil {
		t.Fatal(err)
	}
	return profile
}

func writeCookie(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, "Default", "Cookies")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(muxTestCookie), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func assertCookie(t *testing.T, path string) {
	t.Helper()
	if data, err := os.ReadFile(path); err != nil || string(data) != muxTestCookie {
		t.Errorf("还要用的数据没了: %v", err)
	}
}

// 彻底删除一个实例，不能删到别的实例或程序自己的数据。
func TestPermanentDeleteKeepsSharedData(t *testing.T) {
	cases := []struct{ name, deleted, other string }{
		{"同一个目录", "shared", "shared"},
		{"写法不同的同一个目录", "./shared/", "shared"},
		{"目录里有别的实例", "parent", "parent/child"},
		{"目录在别的实例里", "parent/child", "parent"},
	}
	for _, tc := range cases {
		for _, otherInTrash := range []bool{false, true} {
			name := tc.name
			if otherInTrash {
				name += "，那个实例也在回收站"
			}
			t.Run(name, func(t *testing.T) {
				manager, dao := newMuxTestManager(t)
				deleted := addStoredProfile(t, manager, "a", tc.deleted)
				other := addStoredProfile(t, manager, "b", tc.other)
				cookie := writeCookie(t, manager.ResolveUserDataDir(other))
				inside := writeCookie(t, manager.ResolveUserDataDir(deleted))
				if otherInTrash {
					if err := manager.Delete(other.ProfileId); err != nil {
						t.Fatal(err)
					}
				}
				if err := manager.Delete(deleted.ProfileId); err != nil {
					t.Fatal(err)
				}
				if err := manager.PermanentlyDelete(deleted.ProfileId); err != nil {
					t.Fatal(err)
				}
				assertCookie(t, cookie)
				assertCookie(t, inside)
				if _, err := dao.GetById(deleted.ProfileId); err == nil {
					t.Error("实例记录没有删掉")
				}
				audit, err := os.ReadFile(manager.ResolveRelativePath(profileDeleteAuditPath))
				if err != nil || !strings.Contains(string(audit), "data_dir_kept") || !strings.Contains(string(audit), other.ProfileName) {
					t.Errorf("审计日志没有写明为什么留下目录: %s", audit)
				}
			})
		}
	}
}

// 最后一个用这个目录的实例删除时，目录要一起删掉，不能一直留着。
func TestLastProfileDeletesSharedDir(t *testing.T) {
	manager, _ := newMuxTestManager(t)
	for _, id := range []string{"a", "b"} {
		addStoredProfile(t, manager, id, "shared")
	}
	dir := manager.ResolveUserDataDir(manager.Profiles["a"])
	writeCookie(t, dir)
	for _, id := range []string{"a", "b"} {
		if err := manager.Delete(id); err != nil {
			t.Fatal(err)
		}
		if err := manager.PermanentlyDelete(id); err != nil {
			t.Fatal(err)
		}
	}
	if pathExists(dir) {
		t.Error("没有实例用了，目录还在")
	}
}

func TestExpiredCleanupKeepsSharedData(t *testing.T) {
	manager, dao := newMuxTestManager(t)
	addStoredProfile(t, manager, "a", "shared")
	other := addStoredProfile(t, manager, "b", "shared")
	cookie := writeCookie(t, manager.ResolveUserDataDir(other))
	if err := manager.Delete("a"); err != nil {
		t.Fatal(err)
	}
	if err := dao.SoftDelete("a", time.Now().Add(-2*profileTrashRetention).Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	if err := manager.CleanupExpiredTrash(); err != nil {
		t.Fatal(err)
	}
	if _, err := dao.GetById("a"); err == nil {
		t.Error("过期的实例没有清理")
	}
	assertCookie(t, cookie)
}

func TestPermanentDeleteKeepsProgramData(t *testing.T) {
	for _, dir := range []string{"snapshots", "extensions/some-id", "db-backups", "logs", "app.db"} {
		t.Run(dir, func(t *testing.T) {
			manager, _ := newMuxTestManager(t)
			profile := addStoredProfile(t, manager, "a", dir)
			kept := filepath.Join(manager.ResolveUserDataDir(profile), "别的实例的数据")
			if err := os.MkdirAll(kept, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := manager.Delete("a"); err != nil {
				t.Fatal(err)
			}
			if err := manager.PermanentlyDelete("a"); err != nil {
				t.Fatal(err)
			}
			if !pathExists(kept) {
				t.Error("程序自己的目录被删了")
			}
		})
	}
}

func TestCreateAndUpdateRejectSharedDir(t *testing.T) {
	manager, _ := newMuxTestManager(t)
	createMuxTestProfile(t, manager) // 用的是 origin
	mine, err := manager.Create(ProfileInput{ProfileName: "另一个", UserDataDir: "mine/data", ProxyId: directProxyID})
	if err != nil {
		t.Fatal(err)
	}
	rejected := []string{
		"origin", "./origin/", "origin/sub", manager.ResolveRelativePath("data/origin"),
		"snapshots", "snapshots/x", "extensions", "db-backups", "logs", "kernels", "automation", "fingerprint-check", "app.db", "_xray",
		".", "..", filepath.Dir(manager.ResolveRelativePath("data")),
	}
	for _, dir := range rejected {
		input := ProfileInput{ProfileName: "新名", UserDataDir: dir, ProxyId: directProxyID}
		if _, err := manager.Create(input); err == nil || !strings.Contains(err.Error(), "用户数据目录不能用") {
			t.Errorf("新建时用 %q 应该拒绝，得到 %v", dir, err)
		}
		if _, err := manager.Update(mine.ProfileId, input); err == nil || !strings.Contains(err.Error(), "用户数据目录不能用") {
			t.Errorf("修改成 %q 应该拒绝，得到 %v", dir, err)
		}
	}
	if len(manager.Profiles) != 2 || mine.UserDataDir != "mine/data" || mine.ProfileName != "另一个" {
		t.Errorf("拒绝之后留下了改动: %+v", mine)
	}
	for _, dir := range []string{"mine", "mine/data/sub", "origin2", ""} {
		if _, err := manager.Update(mine.ProfileId, ProfileInput{ProfileName: "新名", UserDataDir: dir, ProxyId: directProxyID}); err != nil {
			t.Errorf("修改成 %q 应该可以，得到 %v", dir, err)
		}
	}
}

// 以前就重复的实例还要能改别的设置；回收站里的不占目录，删掉后用同一个目录重建照旧可以。
func TestSharedDirDoesNotBlockOldProfiles(t *testing.T) {
	manager, _ := newMuxTestManager(t)
	addStoredProfile(t, manager, "a", "shared")
	addStoredProfile(t, manager, "b", "shared")
	if _, err := manager.Update("a", ProfileInput{ProfileName: "改名", UserDataDir: "shared", ProxyId: directProxyID}); err != nil {
		t.Errorf("目录没变，应该能改名: %v", err)
	}
	for _, id := range []string{"a", "b"} {
		if err := manager.Delete(id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := manager.Create(ProfileInput{ProfileName: "重建", UserDataDir: "shared"}); err != nil {
		t.Errorf("回收站里的实例不应该占着目录: %v", err)
	}
}

// 接口和 MCP 修改实例时常常不带目录，编辑页里也可以清空。这时要继续用原来的数据，不能换成空目录。
func TestUpdateWithoutUserDataDirKeepsData(t *testing.T) {
	for _, dir := range []string{"origin", filepath.Join(t.TempDir(), "绝对路径"), ""} {
		manager, dao := newMuxTestManager(t)
		profile := createMuxTestProfile(t, manager)
		profile.UserDataDir = dir
		if err := dao.Upsert(profile); err != nil {
			t.Fatal(err)
		}
		before := manager.ResolveUserDataDir(profile)
		input := muxChangedInput
		input.UserDataDir = "  "
		if _, err := manager.Update(profile.ProfileId, input); err != nil {
			t.Fatal(err)
		}
		stored, err := dao.GetById(profile.ProfileId)
		if err != nil {
			t.Fatal(err)
		}
		if after := manager.ResolveUserDataDir(stored); after != before || stored.ProfileName != input.ProfileName {
			t.Errorf("目录从 %s 变成了 %s，名称 %s", before, after, stored.ProfileName)
		}
	}
}

func TestUpdateRefusesNewDirWhileRunning(t *testing.T) {
	manager, _ := newMuxTestManager(t)
	profile := createMuxTestProfile(t, manager)
	profile.Running = true
	if _, err := manager.Update(profile.ProfileId, muxChangedInput); err == nil || !strings.Contains(err.Error(), "正在运行") {
		t.Errorf("运行中不应该能改目录: %v", err)
	}
	if profile.UserDataDir != "origin" || profile.ProfileName != "原名" {
		t.Errorf("报错后实例变了: %+v", profile)
	}
	input := muxChangedInput
	input.UserDataDir = "origin"
	if _, err := manager.Update(profile.ProfileId, input); err != nil {
		t.Errorf("运行中不改目录时应该能保存: %v", err)
	}
}
