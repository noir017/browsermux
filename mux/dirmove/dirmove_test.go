package dirmove

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// tree 记下目录里的一切：内容、权限、修改时间和链接，用来确认前后完全一样。
func tree(t *testing.T, root string) string {
	t.Helper()
	var out strings.Builder
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		fmt.Fprintf(&out, "%s %s", rel, info.Mode())
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			link, _ := os.Readlink(path)
			fmt.Fprintf(&out, " -> %s", link)
		case info.Mode().IsRegular():
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			fmt.Fprintf(&out, " %d %q", info.ModTime().UnixNano(), data)
		}
		out.WriteByte('\n')
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func newSource(t *testing.T) (base, from string) {
	t.Helper()
	base = t.TempDir()
	t.Cleanup(func() { removeAll(base) })
	from = filepath.Join(base, "old", "a")
	write(t, filepath.Join(from, "Default", "Cookies"), strings.Repeat("cookie", 50_000))
	write(t, filepath.Join(from, "Default", "空 格", "x"), "")
	write(t, filepath.Join(from, "Local State"), "{}")
	return base, from
}

func TestMoveCopiesEverythingAndKeepsSource(t *testing.T) {
	base, from := newSource(t)
	if runtime.GOOS != "windows" {
		write(t, filepath.Join(base, "old", "shared"), "外面的文件")
		for link, target := range map[string]string{
			"inside": filepath.Join("Default", "Cookies"), "outside": filepath.Join("..", "shared"), "SingletonLock": "host-1",
		} {
			if err := os.Symlink(target, filepath.Join(from, link)); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Chmod(filepath.Join(from, "Default", "空 格"), 0o555); err != nil {
			t.Fatal(err)
		}
	}
	before := tree(t, from)
	to := filepath.Join(base, "new", "deep", "a")
	var done, total int64
	move, err := Prepare([]Dir{{from, to}}, filepath.Join(base, "new"), func(d, t int64) { done, total = d, t })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(to); err == nil {
		t.Fatal("Place 之前新位置不应该有内容")
	}
	if err := move.Unchanged(); err != nil {
		t.Fatal(err)
	}
	if err := move.Place(); err != nil {
		t.Fatal(err)
	}
	move.Finish()
	if after := tree(t, from); after != before {
		t.Errorf("原目录变了:\n%s\n应为:\n%s", after, before)
	}
	if size, err := Size(from); err != nil || done != total || total != size || size == 0 {
		t.Errorf("进度 %d/%d，大小 %d，%v", done, total, size, err)
	}
	want := before
	if runtime.GOOS != "windows" {
		if data, err := os.ReadFile(filepath.Join(to, "outside")); err != nil || string(data) != "外面的文件" {
			t.Errorf("指向外面的链接断了: %q %v", data, err)
		}
		want = strings.Replace(want, "-> "+filepath.Join("..", "shared"), "-> "+filepath.Join(base, "old", "shared"), 1)
		kept := []string{}
		for _, line := range strings.Split(want, "\n") {
			if !strings.HasPrefix(line, "SingletonLock") {
				kept = append(kept, line)
			}
		}
		want = strings.Join(kept, "\n")
	}
	if got := tree(t, to); got != want {
		t.Errorf("副本不一样:\n%s\n应为:\n%s", got, want)
	}
	if left, _ := filepath.Glob(filepath.Join(base, "new", stagingPrefix+"*")); len(left) > 0 {
		t.Errorf("留下了临时目录 %v", left)
	}
}

func TestRollbackLeavesNoTrace(t *testing.T) {
	base, from := newSource(t)
	second := filepath.Join(base, "old", "b")
	write(t, filepath.Join(second, "x"), "2")
	taken := filepath.Join(base, "new", "b")
	write(t, filepath.Join(taken, "已有"), "不能动")
	if err := os.Mkdir(filepath.Join(base, "new", "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(from, "Default"), 0o555); err != nil {
		t.Fatal(err)
	}
	before := tree(t, base)

	move, err := Prepare([]Dir{{from, filepath.Join(base, "new", "a")}, {second, taken}}, filepath.Join(base, "new"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := move.Place(); err == nil {
		t.Fatal("新位置有内容时应该失败")
	}
	move.Rollback()
	if after := tree(t, base); after != before {
		t.Errorf("没有完全退回:\n%s\n应为:\n%s", after, before)
	}
}

func TestPrepareFailureLeavesNoTrace(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("需要读不了的文件")
	}
	base, from := newSource(t)
	locked := filepath.Join(from, "Default", "locked")
	write(t, locked, "x")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "new", "root")
	if _, err := Prepare([]Dir{{from, filepath.Join(root, "a")}}, root, nil); err == nil {
		t.Fatal("有文件读不了时应该失败")
	}
	if _, err := os.Stat(filepath.Join(base, "new")); !os.IsNotExist(err) {
		t.Errorf("留下了新建的目录: %v", err)
	}
}

func TestUnchangedNoticesEdits(t *testing.T) {
	for name, edit := range map[string]func(from string) error{
		"改内容": func(from string) error { return os.WriteFile(filepath.Join(from, "Local State"), []byte("[]"), 0o644) },
		"加文件": func(from string) error { return os.WriteFile(filepath.Join(from, "new"), nil, 0o644) },
		"删文件": func(from string) error { return os.Remove(filepath.Join(from, "Local State")) },
	} {
		t.Run(name, func(t *testing.T) {
			base, from := newSource(t)
			move, err := Prepare([]Dir{{from, filepath.Join(base, "new", "a")}}, filepath.Join(base, "new"), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer move.Rollback()
			if err := edit(from); err != nil {
				t.Fatal(err)
			}
			if move.Unchanged() == nil {
				t.Error("没有发现改动")
			}
		})
	}
}

func TestPrepareClearsInterruptedMove(t *testing.T) {
	base, from := newSource(t)
	stale := filepath.Join(base, "new", stagingPrefix+"old", "0")
	write(t, filepath.Join(stale, "x"), "上次留下的")
	move, err := Prepare([]Dir{{from, filepath.Join(base, "new", "a")}}, filepath.Join(base, "new"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer move.Rollback()
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Errorf("上次留下的临时目录还在: %v", err)
	}
}
