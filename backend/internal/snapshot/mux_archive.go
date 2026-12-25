package snapshot

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// ZipDir 把 src 打包成 dest。先写临时文件，全部成功后再改名，失败时不留半个压缩包。
func ZipDir(src, dest string) error {
	tmp := dest + ".tmp"
	if err := zipDirTo(src, tmp); err != nil {
		return errors.Join(err, removeIfExists(tmp))
	}
	if err := os.Rename(tmp, dest); err != nil {
		return errors.Join(err, removeIfExists(tmp))
	}
	return nil
}

func removeIfExists(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// SkipEntry 判断打包用户数据时要不要跳过 path。
//
// 浏览器被强行结束后，会留下 SingletonLock 等只对当时那个进程有意义的链接，打开必然失败。
// 链接到普通文件的照常打包；其他读不了的内容不跳过，让打包报错，免得用户以为备份是完整的。
func SkipEntry(path string, entry fs.DirEntry) bool {
	if entry.Type()&(fs.ModeSymlink|fs.ModeSocket|fs.ModeNamedPipe) == 0 {
		return false
	}
	if strings.HasPrefix(filepath.Base(path), "Singleton") {
		return true
	}
	info, err := os.Stat(path)
	if err != nil {
		return errors.Is(err, fs.ErrNotExist)
	}
	return info.Mode()&(fs.ModeSocket|fs.ModeNamedPipe) != 0
}
