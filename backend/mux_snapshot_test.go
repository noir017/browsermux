package backend

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ant-chrome/backend/internal/browser"
	"ant-chrome/backend/internal/config"
	"ant-chrome/backend/internal/snapshot"
)

const (
	muxSnapshotProfileID = "snapshot-profile"
	muxSnapshotMarker    = "快照里的登录状态"
)

// newMuxSnapshotApp 准备一个已停止的实例，返回它的数据目录。running 不为空时，表示有浏览器进程在用这个目录。
func newMuxSnapshotApp(t *testing.T, running *bool) (*App, string) {
	t.Helper()
	oldFind := findBrowserUserDataProcesses
	t.Cleanup(func() { findBrowserUserDataProcesses = oldFind })
	findBrowserUserDataProcesses = func(string) ([]browserUserDataProcess, error) {
		if running != nil && *running {
			return []browserUserDataProcess{{PID: 4321}}, nil
		}
		return nil, nil
	}

	root := t.TempDir()
	app := NewApp(root)
	app.config = config.DefaultConfig()
	app.browserMgr = browser.NewManager(app.config, root)
	profile := &BrowserProfile{ProfileId: muxSnapshotProfileID, ProfileName: "测试", UserDataDir: "work"}
	app.browserMgr.Profiles[profile.ProfileId] = profile
	dir := app.browserMgr.ResolveUserDataDir(profile)
	writeMuxTestFile(t, filepath.Join(dir, "Default", "Cookies"), muxSnapshotMarker)
	writeMuxTestFile(t, filepath.Join(dir, "Local State"), "{}")
	return app, dir
}

func writeMuxTestFile(t *testing.T, path string, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// readMuxTestTree 返回目录里所有文件的内容，用来比较前后有没有变化。
func readMuxTestTree(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		rel, _ := filepath.Rel(dir, path)
		files[filepath.ToSlash(rel)] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// createMuxSnapshot 建一份快照，再把现有数据改成新的，返回快照编号和压缩包路径。
func createMuxSnapshot(t *testing.T, app *App, dir string) (string, string) {
	t.Helper()
	info, err := app.BrowserSnapshotCreate(muxSnapshotProfileID, "备份")
	if err != nil {
		t.Fatal(err)
	}
	snapDir, err := app.snapshotDir(muxSnapshotProfileID)
	if err != nil {
		t.Fatal(err)
	}
	_, zipPath, err := snapshot.FindFiles(snapDir, info.SnapshotId)
	if err != nil {
		t.Fatal(err)
	}
	writeMuxTestFile(t, filepath.Join(dir, "Default", "Cookies"), "现在的登录状态")
	writeMuxTestFile(t, filepath.Join(dir, "Default", "Bookmarks"), "快照之后加的书签")
	return info.SnapshotId, zipPath
}

func assertMuxTree(t *testing.T, dir string, want map[string]string) {
	t.Helper()
	got := readMuxTestTree(t, dir)
	if len(got) != len(want) {
		t.Errorf("文件变了: 得到 %v，应为 %v", got, want)
		return
	}
	for name, content := range want {
		if got[name] != content {
			t.Errorf("%s 变了: 得到 %q，应为 %q", name, got[name], content)
		}
	}
}

// assertMuxOnlyChild 确认数据目录旁边没有留下临时目录。
func assertMuxOnlyChild(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(dir))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), filepath.Base(dir)) && entry.Name() != filepath.Base(dir) {
			t.Errorf("留下了临时目录 %s", entry.Name())
		}
	}
}

func TestSnapshotRestoreReplacesData(t *testing.T) {
	app, dir := newMuxSnapshotApp(t, nil)
	id, _ := createMuxSnapshot(t, app, dir)
	if err := app.BrowserSnapshotRestore(muxSnapshotProfileID, id); err != nil {
		t.Fatal(err)
	}
	assertMuxTree(t, dir, map[string]string{"Default/Cookies": muxSnapshotMarker, "Local State": "{}"})
	assertMuxOnlyChild(t, dir)
}

// 快照坏了的时候，现有数据一点都不能动。
func TestSnapshotRestoreKeepsDataWhenSnapshotIsBroken(t *testing.T) {
	cases := map[string]func(data []byte) []byte{
		"只剩一半": func(data []byte) []byte { return data[:len(data)/2] },
		// 目录完好、内容对不上校验值：前面的文件能解出来，解到这里才失败。
		"解压到一半出错": func(data []byte) []byte {
			index := bytes.LastIndex(data, []byte("{}"))
			if index < 0 {
				t.Fatal("快照里没有找到要改的内容")
			}
			data[index] = 'X'
			return data
		},
	}
	for name, damage := range cases {
		t.Run(name, func(t *testing.T) {
			app, dir := newMuxSnapshotApp(t, nil)
			id, zipPath := createMuxSnapshot(t, app, dir)
			before := readMuxTestTree(t, dir)
			data, err := os.ReadFile(zipPath)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(zipPath, damage(data), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := app.BrowserSnapshotRestore(muxSnapshotProfileID, id); err == nil {
				t.Fatal("快照坏了应该报错")
			}
			assertMuxTree(t, dir, before)
			assertMuxOnlyChild(t, dir)
		})
	}
}

// 程序崩溃重开后，记录里是“未运行”，浏览器其实还开着：不能替换它正在用的目录，也不能对着它建快照。
func TestSnapshotRefusesWhenBrowserIsStillOpen(t *testing.T) {
	running := false
	app, dir := newMuxSnapshotApp(t, &running)
	id, _ := createMuxSnapshot(t, app, dir)
	before := readMuxTestTree(t, dir)

	running = true
	if err := app.BrowserSnapshotRestore(muxSnapshotProfileID, id); err == nil {
		t.Error("浏览器开着，不应该能恢复快照")
	}
	assertMuxTree(t, dir, before)
	if _, err := app.BrowserSnapshotCreate(muxSnapshotProfileID, "再来一份"); err == nil {
		t.Error("浏览器开着，不应该能建快照")
	}
}

// 浏览器被强行结束后留下失效的 Singleton 链接，建快照和导出实例都要能用。
func TestSnapshotAndPackageAfterBrowserKilled(t *testing.T) {
	app, dir := newMuxSnapshotApp(t, nil)
	for name, target := range map[string]string{
		"SingletonLock": "host-1234", "SingletonCookie": "5678", "SingletonSocket": filepath.Join(t.TempDir(), "SingletonSocket"),
	} {
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Skipf("当前系统不能创建符号链接: %v", err)
		}
	}

	info, err := app.BrowserSnapshotCreate(muxSnapshotProfileID, "强行结束之后")
	if err != nil {
		t.Errorf("建快照失败: %v", err)
	} else if err := app.BrowserSnapshotRestore(muxSnapshotProfileID, info.SnapshotId); err != nil {
		t.Errorf("恢复快照失败: %v", err)
	}
	app.db = newProfilePackageDatabase(t, app.appRoot)
	zipPath := filepath.Join(t.TempDir(), "package.zip")
	if _, err := app.writeProfilePackage(zipPath, []browser.Profile{*app.browserMgr.Profiles[muxSnapshotProfileID]}); err != nil {
		t.Errorf("导出实例失败: %v", err)
	}
}

// 建快照失败时，快照目录里不能留下看不到也不会清理的文件。
func TestSnapshotCreateLeavesNothingOnFailure(t *testing.T) {
	app, dir := newMuxSnapshotApp(t, nil)
	if err := os.Symlink(t.TempDir(), filepath.Join(dir, "链接到目录")); err != nil {
		t.Skipf("当前系统不能创建符号链接: %v", err)
	}
	if _, err := app.BrowserSnapshotCreate(muxSnapshotProfileID, "会失败"); err == nil {
		t.Fatal("应该报错")
	}
	snapDir, err := app.snapshotDir(muxSnapshotProfileID)
	if err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(snapDir, "*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 0 {
		t.Errorf("快照目录里有残留: %v", files)
	}
}
