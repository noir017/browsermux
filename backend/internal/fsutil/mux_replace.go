package fsutil

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// ReplaceFile 把整个文件换成 data，中途断电或磁盘写满时，原来的内容还在。
//
// 做法是先写临时文件、同步到磁盘，再改名。mode 为 0 表示按新文件处理。
// 已有文件不能写时报错：改名能绕过文件的只读权限，会盖掉用户不想改的文件。
func ReplaceFile(path string, data []byte, mode fs.FileMode) error {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved // 换掉链接指向的文件，不把链接本身变成普通文件
	}
	if err := CheckWritable(path); err != nil {
		return err
	}
	createMode := mode
	if createMode == 0 {
		createMode = 0o644
	}

	tmp := fmt.Sprintf("%s.%d.tmp", path, time.Now().UnixNano())
	file, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, createMode)
	if errors.Is(err, fs.ErrPermission) || errors.Is(err, syscall.EROFS) {
		return os.WriteFile(path, data, createMode) // 目录不能写、文件能写，只能直接写
	}
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	err = errors.Join(err, file.Sync(), file.Close())
	if err == nil && mode != 0 {
		err = os.Chmod(tmp, mode)
	}
	if err != nil {
		return errors.Join(err, os.Remove(tmp))
	}
	if err := os.Rename(tmp, path); err != nil {
		// 单独挂载进容器的文件不能改名替换；Windows 上别的程序正在读时也会失败。
		_ = os.Remove(tmp)
		return os.WriteFile(path, data, createMode)
	}
	if dir, err := os.Open(filepath.Dir(path)); err == nil {
		_ = dir.Sync() // 改名本身也要落盘；有的系统不支持，不影响结果
		_ = dir.Close()
	}
	return nil
}

// CheckWritable 确认已有的文件能写，文件不存在时返回 nil。
func CheckWritable(path string) error {
	file, err := os.OpenFile(path, os.O_WRONLY, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return file.Close()
}
