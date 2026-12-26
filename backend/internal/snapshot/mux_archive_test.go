package snapshot

import (
	"archive/zip"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func symlinkOrSkip(t *testing.T, target, path string) {
	t.Helper()
	if err := os.Symlink(target, path); err != nil {
		t.Skipf("当前系统不能创建符号链接: %v", err)
	}
}

func readZip(t *testing.T, path string) map[string]string {
	t.Helper()
	reader, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	files := map[string]string{}
	for _, file := range reader.File {
		if file.FileInfo().IsDir() {
			continue
		}
		content, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(content)
		content.Close()
		if err != nil {
			t.Fatal(err)
		}
		files[file.Name] = string(data)
	}
	return files
}

// 浏览器被强行结束后会留下三个失效的链接，不能因此打包失败；用户自己链接到别处的文件仍要打包。
func TestZipDirSkipsLeftoverLocks(t *testing.T) {
	src := filepath.Join(t.TempDir(), "profile")
	writeTestFile(t, filepath.Join(src, "Default", "Cookies"), "登录状态")
	outside := filepath.Join(t.TempDir(), "Bookmarks")
	writeTestFile(t, outside, "书签")
	symlinkOrSkip(t, "host-1234", filepath.Join(src, "SingletonLock"))
	symlinkOrSkip(t, "5678", filepath.Join(src, "SingletonCookie"))
	symlinkOrSkip(t, filepath.Join(t.TempDir(), "SingletonSocket"), filepath.Join(src, "SingletonSocket"))
	symlinkOrSkip(t, "150.0.0.0:/不存在", filepath.Join(src, "RunningChromeVersion"))
	symlinkOrSkip(t, outside, filepath.Join(src, "Default", "Bookmarks"))

	dest := filepath.Join(t.TempDir(), "snapshot.zip")
	if err := ZipDir(src, dest); err != nil {
		t.Fatal(err)
	}
	got := readZip(t, dest)
	if len(got) != 2 || got["Default/Cookies"] != "登录状态" || got["Default/Bookmarks"] != "书签" {
		t.Errorf("打包内容不对: %v", got)
	}
}

// 打包失败时不留半个文件，也不碰已有的同名文件。
func TestZipDirLeavesNothingOnFailure(t *testing.T) {
	src := filepath.Join(t.TempDir(), "profile")
	writeTestFile(t, filepath.Join(src, "Default", "Cookies"), "登录状态")
	symlinkOrSkip(t, t.TempDir(), filepath.Join(src, "链接到目录"))

	destDir := t.TempDir()
	if err := ZipDir(src, filepath.Join(destDir, "new.zip")); err == nil {
		t.Fatal("读不了的内容应该报错")
	}
	existing := filepath.Join(destDir, "old.zip")
	writeTestFile(t, existing, "原来的快照")
	if err := ZipDir(src, existing); err == nil {
		t.Fatal("读不了的内容应该报错")
	}
	entries, err := os.ReadDir(destDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("留下了多余的文件: %v", entries)
	}
	if data, _ := os.ReadFile(existing); string(data) != "原来的快照" {
		t.Errorf("原来的文件被改了: %q", data)
	}
}
