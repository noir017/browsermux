package backend

import (
	"path/filepath"
	"runtime"
	"time"

	"ant-chrome/backend/internal/logger"
	"ant-chrome/backend/internal/proxy"
)

// muxCleanConnectors 停掉上次留下的连接器，删掉过期的配置。启动时、运行中每 6 小时、退出时各做一次。
func (a *App) muxCleanConnectors() {
	if a.browserMgr == nil || a.config == nil {
		return
	}
	a.muxStopResidualConnectors()
	a.muxPruneConnectorFiles(connectorDirInUse(runtime.GOOS))
}

// connectorDirInUse 按进程的命令行判断目录有没有人在用。只有 Linux 能很快查到；其他系统只看这次启动的连接器：
// 连接器只在启动时读配置，上次留下的那个还开着时，删掉配置也不影响它。
func connectorDirInUse(goos string) func(dir string) bool {
	if goos == "linux" {
		return newRuntimePathMatcher().InUse
	}
	return func(string) bool { return false }
}

func (a *App) muxPruneConnectorFiles(inUse func(dir string) bool) {
	log := logger.New("Cleanup")
	cutoff := time.Now().AddDate(0, 0, -a.proxyWorkdirRetentionDays())
	for _, workdir := range a.proxyWorkdirs(inUse) {
		count, err := proxy.PruneConnectorFiles(workdir.path, cutoff, workdir.inUse)
		if err != nil {
			log.Warn("清理过期的连接器配置失败", logger.F("dir", workdir.path), logger.F("error", err.Error()))
		}
		if count > 0 {
			log.Info("已清理过期的连接器配置", logger.F("dir", filepath.Base(workdir.path)), logger.F("count", count))
		}
	}
}

func (a *App) muxStopResidualConnectors() {
	dirs := []string{}
	for _, workdir := range a.proxyWorkdirs(nil) {
		dirs = append(dirs, workdir.path)
	}
	proxy.StopResidualConnectors(dirs)
}
