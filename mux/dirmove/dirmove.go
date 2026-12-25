// Package dirmove 把目录搬到新位置。
//
// 先复制到新位置旁边的临时目录，逐个文件核对，再改名到位。原来的目录只读不写，也不会删除，
// 所以在调用方切换到新位置之前，任何一步失败都能完整退回。
package dirmove

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

const stagingPrefix = ".moving-"

// Dir 是一个要搬的目录。
type Dir struct{ From, To string }

type entry struct {
	mode    fs.FileMode
	size    int64
	modTime time.Time
	link    string
}

// Move 是一次搬迁，零值表示没有要搬的。Prepare 之后依次是 Unchanged、Place、调用方切换、Finish；中途失败用 Rollback 退回。
type Move struct {
	dirs    []Dir
	staging string
	sources []map[string]entry // 与 dirs 一一对应，复制时原目录里的内容

	placed   []string // 已经改名到位的目录
	replaced []string // 到位前就有的空目录
	created  []string // 新建的上级目录
}

// Prepare 把所有目录复制到 root 下的临时目录并核对。失败时已经清理干净。
func Prepare(dirs []Dir, root string, progress func(done, total int64)) (*Move, error) {
	m := &Move{dirs: dirs, staging: filepath.Join(root, stagingPrefix+uuid.NewString())}
	// 上次搬到一半程序被结束时留下的，没有任何地方在用。
	stale, _ := filepath.Glob(filepath.Join(root, stagingPrefix+"*"))
	for _, dir := range stale {
		removeAll(dir)
	}
	if err := m.copyAll(progress); err != nil {
		m.Rollback()
		return nil, err
	}
	return m, nil
}

// Size 返回目录里要复制的字节数。
func Size(dir string) (int64, error) {
	entries, err := scan(dir)
	return sizeOf(entries), err
}

func (m *Move) copyAll(progress func(done, total int64)) error {
	var done, total int64
	for _, dir := range m.dirs {
		entries, err := scan(dir.From)
		if err != nil {
			return fmt.Errorf("读取 %s 失败: %w", dir.From, err)
		}
		m.sources = append(m.sources, entries)
		total += sizeOf(entries)
	}
	if err := m.mkdirAll(m.staging); err != nil {
		return err
	}
	report := func(count int64) {
		done += count
		if progress != nil {
			progress(done, total)
		}
	}
	for i, dir := range m.dirs {
		if err := copyTree(dir.From, m.stagedDir(i), m.sources[i], report); err != nil {
			return err
		}
	}
	return nil
}

func (m *Move) stagedDir(index int) string { return filepath.Join(m.staging, strconv.Itoa(index)) }

// Unchanged 确认复制之后原目录没有再变过，变了说明副本已经旧了。
func (m *Move) Unchanged() error {
	for i, dir := range m.dirs {
		now, err := scan(dir.From)
		if err != nil {
			return fmt.Errorf("读取 %s 失败: %w", dir.From, err)
		}
		before := m.sources[i]
		if len(now) != len(before) {
			return fmt.Errorf("%s 在复制期间有改动", dir.From)
		}
		for name, item := range now {
			old, ok := before[name]
			if !ok || !old.same(item) {
				return fmt.Errorf("%s 在复制期间有改动: %s", dir.From, name)
			}
		}
	}
	return nil
}

// Place 把副本改名到新位置。新位置已经有内容时失败，不会覆盖。
func (m *Move) Place() error {
	for i, dir := range m.dirs {
		if err := m.mkdirAll(filepath.Dir(dir.To)); err != nil {
			return err
		}
		if _, err := os.Lstat(dir.To); err == nil {
			// 只能删掉空目录，有内容时这里会失败。
			if err := os.Remove(dir.To); err != nil {
				return fmt.Errorf("新位置已经有内容: %w", err)
			}
			m.replaced = append(m.replaced, dir.To)
		}
		if err := os.Rename(m.stagedDir(i), dir.To); err != nil {
			return fmt.Errorf("放到新位置失败: %w", err)
		}
		m.placed = append(m.placed, dir.To)
	}
	return nil
}

// Finish 在切换成功后清理临时目录。
func (m *Move) Finish() { removeAll(m.staging) }

// Rollback 删掉这次放到新位置的全部内容，恢复成搬迁之前的样子。
func (m *Move) Rollback() {
	for _, dir := range m.placed {
		removeAll(dir)
	}
	removeAll(m.staging)
	for _, dir := range m.replaced {
		_ = os.Mkdir(dir, 0o755)
	}
	// 从最里层开始；里面有别的内容时删不掉，正好留下。
	slices.SortFunc(m.created, func(a, b string) int { return len(b) - len(a) })
	for _, dir := range m.created {
		_ = os.Remove(dir)
	}
}

// removeAll 删除这次建的副本。副本保留了原来的权限，只读目录要先改成可写才删得掉。
func removeAll(dir string) {
	if dir == "" || os.RemoveAll(dir) == nil {
		return
	}
	_ = filepath.WalkDir(dir, func(path string, item fs.DirEntry, err error) error {
		if err == nil && item.IsDir() {
			_ = os.Chmod(path, 0o700)
		}
		return nil
	})
	_ = os.RemoveAll(dir)
}

func (m *Move) mkdirAll(dir string) error {
	missing := []string{}
	for current := dir; ; current = filepath.Dir(current) {
		if _, err := os.Stat(current); err == nil || filepath.Dir(current) == current {
			break
		}
		missing = append(missing, current)
	}
	m.created = append(m.created, missing...)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("创建目录失败: %w", err)
	}
	return nil
}

func (e entry) same(other entry) bool {
	if e.mode != other.mode || e.link != other.link {
		return false
	}
	return !e.mode.IsRegular() || e.size == other.size && e.modTime.Equal(other.modTime)
}

func sizeOf(entries map[string]entry) (total int64) {
	for _, item := range entries {
		total += item.size
	}
	return total
}

// scan 列出目录里的内容，"." 是目录本身。不包括浏览器运行时的锁文件和管道，它们换个地方就没用了。
func scan(root string) (map[string]entry, error) {
	// 目录本身可以是链接，跟过去；里面的链接照原样复制。
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	entries := map[string]entry{}
	err = filepath.WalkDir(root, func(path string, item fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		info, err := item.Info()
		if err != nil {
			return err
		}
		found := entry{mode: info.Mode(), modTime: info.ModTime()}
		switch {
		case !strings.ContainsRune(rel, filepath.Separator) && strings.HasPrefix(rel, "Singleton"):
			return nil
		case info.Mode().IsRegular():
			found.size = info.Size()
		case info.Mode()&fs.ModeSymlink != 0:
			if found.link, err = os.Readlink(path); err != nil {
				return err
			}
		case !info.IsDir():
			return nil
		}
		entries[rel] = found
		return nil
	})
	return entries, err
}

func copyTree(from, to string, entries map[string]entry, report func(int64)) error {
	from, err := filepath.EvalSymlinks(from)
	if err != nil {
		return err
	}
	names := make([]string, 0, len(entries))
	for name := range entries {
		names = append(names, name)
	}
	// 外层在前，这样写文件时上级目录已经建好。
	slices.SortFunc(names, func(a, b string) int { return depth(a) - depth(b) })
	for _, name := range names {
		item, source, target := entries[name], filepath.Join(from, name), filepath.Join(to, name)
		switch {
		case item.mode.IsDir():
			err = os.Mkdir(target, 0o700)
		case item.link != "":
			err = os.Symlink(linkTarget(from, source, item.link), target)
		default:
			err = copyFile(source, target, item, report)
		}
		if err != nil {
			return fmt.Errorf("复制 %s 失败: %w", source, err)
		}
	}
	// 目录的权限和时间最后再设，先设的话只读目录里写不进文件。
	for _, name := range slices.Backward(names) {
		if item := entries[name]; item.mode.IsDir() {
			target := filepath.Join(to, name)
			if err := os.Chmod(target, item.mode.Perm()); err != nil {
				return err
			}
			_ = os.Chtimes(target, item.modTime, item.modTime)
		}
	}
	return nil
}

// depth 是层数，目录本身是 0。
func depth(name string) int {
	if name == "." {
		return 0
	}
	return strings.Count(name, string(filepath.Separator)) + 1
}

// linkTarget 让指向目录外面的相对链接，搬走后仍指向原来的地方。
func linkTarget(root, path, link string) string {
	if filepath.IsAbs(link) {
		return link
	}
	target := filepath.Join(filepath.Dir(path), link)
	if rel, err := filepath.Rel(root, target); err == nil && filepath.IsLocal(rel) {
		return link
	}
	return target
}

// copyFile 复制一个文件，再读一遍副本，确认内容一致。
func copyFile(from, to string, item entry, report func(int64)) error {
	source, err := os.Open(from)
	if err != nil {
		return err
	}
	defer source.Close()
	target, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	sum := sha256.New()
	written, err := io.Copy(io.MultiWriter(target, sum, reporter(report)), source)
	if closeErr := target.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	copied, err := os.Open(to)
	if err != nil {
		return err
	}
	defer copied.Close()
	check := sha256.New()
	if _, err := io.Copy(check, copied); err != nil {
		return err
	}
	if written != item.size || !bytes.Equal(sum.Sum(nil), check.Sum(nil)) {
		return fmt.Errorf("副本和原文件不一致")
	}
	if err := os.Chmod(to, item.mode.Perm()); err != nil {
		return err
	}
	return os.Chtimes(to, item.modTime, item.modTime)
}

type reporter func(int64)

func (r reporter) Write(data []byte) (int, error) {
	r(int64(len(data)))
	return len(data), nil
}
