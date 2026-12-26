package check

import (
	"os"
	"path/filepath"
	"strings"
)

// 检测时程序被强行结束，浏览器和临时用户目录都会留下。目录名里带着是谁起的，下次启动时才能认出自己的。

func workDirPrefix(owner string) string {
	if owner == "" {
		return "browsermux-check-"
	}
	return "browsermux-check-" + owner + "-"
}

// WorkDirs 列出 owner 的检测目录。检测正常结束时会删掉，所以没有检测在进行时，还在的就是留下的。
func WorkDirs(owner string) []string {
	entries, err := os.ReadDir(os.TempDir())
	if err != nil || owner == "" {
		return nil
	}
	dirs := []string{}
	for _, entry := range entries {
		if entry.IsDir() && strings.HasPrefix(entry.Name(), workDirPrefix(owner)) {
			dirs = append(dirs, filepath.Join(os.TempDir(), entry.Name()))
		}
	}
	return dirs
}

// StartedIn 判断命令行是不是检测时启动的浏览器，它的用户目录在 workDir 里面。
func StartedIn(commandLine, workDir string) bool {
	return strings.Contains(commandLine, "--user-data-dir="+workDir+string(filepath.Separator))
}

// RemoveWorkDir 删除检测目录，要在浏览器关掉以后。
func RemoveWorkDir(workDir string) { removeAll(workDir) }
