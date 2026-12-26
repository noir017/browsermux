package backend

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"ant-chrome/backend/internal/logger"
)

type proxyWorkdir struct {
	path  string
	inUse func(string) bool
}

// proxyWorkdirs 列出各个连接器存放配置的目录。里面有明文账号密码，过期的都要清掉。
// inUse 按命令行判断目录有没有进程在用；mieru 的命令行里没有路径，另外按运行记录判断。
func (a *App) proxyWorkdirs(inUse func(string) bool) []proxyWorkdir {
	root := a.browserMgr.ResolveRelativePath(a.config.Browser.UserDataRoot)
	dirs := []proxyWorkdir{}
	add := func(path string, managed func(string) bool) {
		dirs = append(dirs, proxyWorkdir{path, func(dir string) bool { return inUse(dir) || managed(dir) }})
	}
	unmanaged := func(string) bool { return false }
	xray, singbox, mihomo := unmanaged, unmanaged, unmanaged
	if a.xrayMgr != nil {
		xray = a.xrayMgr.UsesWorkdir
	}
	if a.singboxMgr != nil {
		singbox = a.singboxMgr.UsesWorkdir
	}
	if a.clashMgr != nil {
		mihomo = a.clashMgr.UsesWorkdir
	}
	add(filepath.Join(root, "_xray"), xray)
	add(filepath.Join(root, "_singbox"), singbox)
	add(filepath.Join(root, "_mihomo"), mihomo)
	if a.mieruMgr != nil {
		add(a.mieruMgr.WorkdirRoot(), a.mieruMgr.UsesWorkdir)
	}
	return dirs
}

// tightenPrivateFiles 收紧以前按默认权限写的文件：配置、代理列表、数据库和日志里都有代理账号。
// 只处理别人能读的，用户自己改过的其他权限不动。
func (a *App) tightenPrivateFiles() {
	if runtime.GOOS == "windows" {
		return
	}
	paths := []string{a.resolveAppPath("config.yaml"), a.resolveAppPath("config.yaml.bak"), a.resolveAppPath("proxies.yaml"), a.resolveAppPath("proxies.yaml.bak")}
	if database := strings.TrimSpace(a.config.Database.SQLite.Path); database != "" {
		database = a.resolveAppPath(database)
		paths = append(paths, database, database+"-wal", database+"-shm")
		for _, pattern := range []string{database + ".broken-*", a.resolveAppPath("data/db-backups/app-*")} {
			copies, _ := filepath.Glob(pattern) // 升级前的备份和换下来的坏库
			paths = append(paths, copies...)
		}
	}
	if logFile := strings.TrimSpace(a.config.Logging.FilePath); logFile != "" {
		logFile = a.resolveAppPath(logFile)
		extension := filepath.Ext(logFile)
		rotated, _ := filepath.Glob(strings.TrimSuffix(logFile, extension) + "*" + extension + "*")
		paths = append(append(paths, logFile), rotated...)
	}
	for _, path := range paths {
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o004 == 0 {
			continue
		}
		if err := os.Chmod(path, info.Mode().Perm()&^0o077); err != nil {
			logger.New("Cleanup").Warn("收紧文件权限失败", logger.F("file", filepath.Base(path)), logger.F("error", err.Error()))
		}
	}
}
