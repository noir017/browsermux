package backend

import (
	"crypto/sha256"
	"encoding/hex"
	"time"

	"ant-chrome/backend/internal/logger"
	"ant-chrome/mux/kernel/check"
)

// muxCheckOwner 标明检测是这份数据的程序起的。同一份数据同时只能开一个程序（单实例锁），
// 所以刚启动时，带着这个标记的检测都是上次留下的；别的程序的检测标记不同，不会认错。
func (a *App) muxCheckOwner() string {
	sum := sha256.Sum256([]byte(a.resolveAppPath("data")))
	return hex.EncodeToString(sum[:6])
}

const muxLeftoverCheckWait = 2 * time.Second

// muxStopLeftoverChecks 关掉上次检测到一半时留下的浏览器，再删掉临时目录。启动时、还没有新的检测时调用。
// 只关命令行里用着这个目录的，目录名里有标记和随机数，用户平时的浏览器不会用它。
func (a *App) muxStopLeftoverChecks() {
	dirs := check.WorkDirs(a.muxCheckOwner())
	if len(dirs) == 0 {
		return // 平时都是这样，不用查进程
	}
	log := logger.New("Kernel")
	processes, err := muxListBrowserProcesses()
	if err != nil {
		log.Warn("查找上次检测内核留下的浏览器失败，下次启动再清理", logger.F("error", err.Error()))
		return
	}
	for _, dir := range dirs {
		stopped := true
		for _, process := range processes {
			if !check.StartedIn(process.CommandLine, dir) {
				continue
			}
			if err := terminateBrowserUserDataProcess(process.PID, muxLeftoverCheckWait); err != nil {
				stopped = false
				log.Warn("关闭上次检测内核留下的浏览器失败", logger.F("pid", process.PID), logger.F("error", err.Error()))
				continue
			}
			log.Info("已关闭上次检测内核留下的浏览器", logger.F("pid", process.PID))
		}
		if stopped {
			check.RemoveWorkDir(dir)
		}
	}
}
