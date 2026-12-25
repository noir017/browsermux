package fsutil

import (
	"os"
	"path/filepath"
	"testing"
)

func readString(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func assertNoTemp(t *testing.T, dir string) {
	t.Helper()
	if left, _ := filepath.Glob(filepath.Join(dir, "*.tmp")); len(left) > 0 {
		t.Errorf("留下了临时文件: %v", left)
	}
}

func TestReplaceFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "file")
	for _, content := range []string{"第一次", "第二次"} {
		if err := ReplaceFile(path, []byte(content), 0); err != nil {
			t.Fatal(err)
		}
		if got := readString(t, path); got != content {
			t.Errorf("内容是 %q，应为 %q", got, content)
		}
	}
	assertNoTemp(t, dir)
}

func TestReplaceFileKeepsSymlink(t *testing.T) {
	dir := t.TempDir()
	target, link := filepath.Join(dir, "real"), filepath.Join(dir, "link")
	if err := os.WriteFile(target, []byte("旧"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("当前系统不能创建符号链接: %v", err)
	}
	if err := ReplaceFile(link, []byte("新"), 0); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Error("链接变成了普通文件")
	}
	if got := readString(t, target); got != "新" {
		t.Errorf("链接指向的文件没有更新: %q", got)
	}
}

func TestReplaceFilePermissions(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 不受文件权限限制")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "file")
	if err := os.WriteFile(path, []byte("旧"), 0o444); err != nil {
		t.Fatal(err)
	}
	if err := ReplaceFile(path, []byte("新"), 0); err == nil || readString(t, path) != "旧" {
		t.Errorf("只读的文件不应该被换掉: %v", err)
	}

	// 目录不能写、文件能写，相当于容器里单独挂载的文件，要照旧能保存。
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o755)
	if err := ReplaceFile(path, []byte("新"), 0); err != nil || readString(t, path) != "新" {
		t.Errorf("目录只读时应该直接写文件: %v", err)
	}
}
