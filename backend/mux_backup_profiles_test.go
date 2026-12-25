package backend

import (
	"archive/zip"
	"encoding/json"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"ant-chrome/backend/internal/backup"
)

func notesOf(result map[string]interface{}) string {
	notes, _ := result["notes"].([]string)
	return strings.Join(notes, "\n")
}

func TestFullBackupIncludesEveryProfile(t *testing.T) {
	source := newBackupMachine(t, t.TempDir())
	outside := t.TempDir()
	addMachineProfile(t, source, "normal", "normal", true)
	addMachineProfile(t, source, "absolute", filepath.Join(outside, "absolute"), true)
	addMachineProfile(t, source, "parent", "../../"+filepath.Base(outside)+"/x", false)
	addMachineProfile(t, source, "pinned", source.resolveAppPath("data/pinned"), true)
	addMachineProfile(t, source, "trashed", filepath.Join(outside, "trashed"), true)
	if err := source.browserMgr.ProfileDAO.SoftDelete("trashed", "2099-01-01T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	addMachineProfile(t, source, "unplugged", filepath.Join(outside, "没有插上的硬盘", "p"), false)
	want := []string{"normal", "absolute", "pinned", "trashed"}
	writeMuxTestFile(t, filepath.Join(outside, "linked", "Default", "Cookies"), "linked 的登录状态")
	if err := os.Symlink(filepath.Join(outside, "linked"), source.resolveAppPath("data/linked")); err == nil {
		addMachineProfile(t, source, "linked", "linked", false)
		want = append(want, "linked")
	}
	sourceFiles, outsideFiles := readMuxTestTree(t, source.resolveAppPath("data/normal")), readMuxTestTree(t, outside)

	path, result := exportMachine(t, source)
	if notes := notesOf(result); !strings.Contains(notes, "实例unplugged") || strings.Contains(notes, "实例absolute") || strings.Contains(notes, "实例fresh") {
		t.Errorf("应该只点名没有包含的实例: %q", notes)
	}
	assertMuxTree(t, source.resolveAppPath("data/normal"), sourceFiles)
	assertMuxTree(t, outside, outsideFiles)

	for name, root := range map[string]string{"默认根目录": "data", "根目录不一样": filepath.Join(t.TempDir(), "profiles")} {
		t.Run(name, func(t *testing.T) {
			target := newBackupMachine(t, t.TempDir())
			target.config.Browser.UserDataRoot = root
			if err := target.config.Save(target.resolveAppPath("config.yaml")); err != nil {
				t.Fatal(err)
			}
			importMachine(t, target, path)
			for _, id := range want {
				login, dir := machineLogin(t, target, id)
				if login != id+" 的登录状态" {
					t.Errorf("%s 恢复后没有登录状态，目录 %s", id, dir)
				}
				if strings.HasPrefix(dir, outside) || strings.HasPrefix(dir, source.appRoot) {
					t.Errorf("%s 还指着原来电脑上的位置 %s", id, dir)
				}
			}
			assertMuxTree(t, outside, outsideFiles)
		})
	}
}

// 同一台电脑上恢复：已有的实例和数据都不动，只补上缺的。
func TestFullBackupRestoreKeepsExistingData(t *testing.T) {
	source := newBackupMachine(t, t.TempDir())
	outside := t.TempDir()
	kept := addMachineProfile(t, source, "kept", filepath.Join(outside, "kept"), true)
	lost := addMachineProfile(t, source, "lost", filepath.Join(outside, "lost"), true)
	path, _ := exportMachine(t, source)
	writeMuxTestFile(t, filepath.Join(kept, "Default", "Cookies"), "后来的登录状态")
	if err := os.RemoveAll(lost); err != nil {
		t.Fatal(err)
	}
	before := readMuxTestTree(t, kept)

	importMachine(t, source, path)
	assertMuxTree(t, kept, before)
	if login, dir := machineLogin(t, source, "kept"); login != "后来的登录状态" || dir != kept {
		t.Errorf("已有实例变了: %q %s", login, dir)
	}
	if login, dir := machineLogin(t, source, "lost"); login != "lost 的登录状态" || dir != lost {
		t.Errorf("丢掉的数据没有补回原处: %q %s", login, dir)
	}
}

// rewriteBackup 改写备份包，用来模拟旧版本和损坏的包。
func rewriteBackup(t *testing.T, path string, change func(manifest *backup.Manifest), drop string) string {
	t.Helper()
	reader, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	target := filepath.Join(t.TempDir(), "changed.zip")
	file, err := os.Create(target)
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(file)
	for _, item := range reader.File {
		if drop != "" && strings.HasPrefix(item.Name, drop) {
			continue
		}
		in, err := item.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(in)
		in.Close()
		if err != nil {
			t.Fatal(err)
		}
		if item.Name == "manifest.json" {
			var manifest backup.Manifest
			if err := json.Unmarshal(data, &manifest); err != nil {
				t.Fatal(err)
			}
			change(&manifest)
			if data, err = json.Marshal(manifest); err != nil {
				t.Fatal(err)
			}
		}
		out, err := writer.Create(item.Name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := out.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	return target
}

func TestFullBackupRestoresOldPackages(t *testing.T) {
	source := newBackupMachine(t, t.TempDir())
	outside := t.TempDir()
	addMachineProfile(t, source, "normal", "normal", true)
	addMachineProfile(t, source, "absolute", filepath.Join(outside, "absolute"), true)
	path, _ := exportMachine(t, source)
	old := rewriteBackup(t, path, func(manifest *backup.Manifest) {
		manifest.ProfileDirs = nil
		manifest.Entries = slices.DeleteFunc(manifest.Entries, func(entry backup.ManifestEntry) bool {
			return strings.HasPrefix(entry.ArchivePath, "payload/browser/profiles/")
		})
	}, "payload/browser/profiles/")
	if err := os.RemoveAll(filepath.Join(outside, "absolute")); err != nil {
		t.Fatal(err)
	}

	target := newBackupMachine(t, t.TempDir())
	result := importMachine(t, target, old)
	if login, _ := machineLogin(t, target, "normal"); login != "normal 的登录状态" {
		t.Errorf("旧备份里的实例没有恢复: %q", login)
	}
	if notes := notesOf(result); !strings.Contains(notes, "实例absolute") || strings.Contains(notes, "实例normal") {
		t.Errorf("应该提示旧备份里没有这个实例的数据: %q", notes)
	}
}

func profileDirsOf(t *testing.T, app *App) map[string]string {
	t.Helper()
	profiles, err := app.browserMgr.ProfileDAO.List()
	if err != nil {
		t.Fatal(err)
	}
	dirs := map[string]string{}
	for _, profile := range profiles {
		dirs[profile.ProfileId] = profile.UserDataDir
	}
	return dirs
}

// 包里的位置写成别处时不能照着去读；数据复制完才失败的，复制的也要撤掉。两种情况本机的数据和设置都不变。
func TestFullBackupImportFailureChangesNothing(t *testing.T) {
	source := newBackupMachine(t, t.TempDir())
	addMachineProfile(t, source, "away", filepath.Join(t.TempDir(), "away"), true)
	good, _ := exportMachine(t, source)
	outside := rewriteBackup(t, good, func(manifest *backup.Manifest) {
		manifest.ProfileDirs["away"] = "payload/../../../etc"
	}, "")

	for name, test := range map[string]struct{ path, sql string }{
		"位置写成别处": {outside, `SELECT 1`},
		"保存路径失败": {good, `CREATE TRIGGER refuse BEFORE UPDATE OF user_data_dir ON browser_profiles BEGIN SELECT RAISE(ABORT, '写入失败'); END`},
	} {
		t.Run(name, func(t *testing.T) {
			target := newBackupMachine(t, t.TempDir())
			addMachineProfile(t, target, "mine", "mine", true)
			if _, err := target.db.GetConn().Exec(test.sql); err != nil {
				t.Fatal(err)
			}
			files, profiles := machineFiles(t, target), profileDirsOf(t, target)
			result, err := target.backupImportFromPathLocked(test.path)
			if err != nil || result["rolledBack"] != true {
				t.Fatalf("应该回滚: %v, %v", result, err)
			}
			after := machineFiles(t, target)
			for _, file := range slices.Sorted(maps.Keys(after)) {
				if content, ok := files[file]; !ok || content != after[file] {
					t.Errorf("%s 多出来或变了", file)
				}
				delete(files, file)
			}
			if len(files) > 0 {
				t.Errorf("少了文件: %v", slices.Sorted(maps.Keys(files)))
			}
			if after := profileDirsOf(t, target); !maps.Equal(after, profiles) {
				t.Errorf("实例变了: %v，应为 %v", after, profiles)
			}
		})
	}
}

// machineFiles 返回程序目录里除数据库以外的所有文件。回滚会重写数据库，内容另外比较。
func machineFiles(t *testing.T, app *App) map[string]string {
	t.Helper()
	files := readMuxTestTree(t, app.appRoot)
	maps.DeleteFunc(files, func(name, _ string) bool { return strings.HasPrefix(name, "data/app.db") })
	return files
}

func TestFullBackupNotesReachUser(t *testing.T) {
	app := newBackupMachine(t, filepath.Join(t.TempDir(), "app"))
	addMachineProfile(t, app, "wide", filepath.Dir(app.appRoot), false)
	_, result := exportMachine(t, app)
	if notes := notesOf(result); !strings.Contains(notes, "实例wide") {
		t.Errorf("数据目录包含程序自己的文件时应该说明: %q", notes)
	}

	scheduler := newBackupScheduler(app)
	scheduler.recordSuccess("x.zip")
	scheduler.muxRecordNotes(result)
	status := scheduler.snapshot()
	if message, _ := status["lastError"].(string); status["status"] != backupScheduleStatusSuccess || !strings.Contains(message, "实例wide") {
		t.Errorf("定时备份的状态里应该点名: %v", status)
	}
}
