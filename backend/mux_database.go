package backend

import (
	"context"
	"log"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// DatabaseReplacedNotice 说明当前用的是重建出来的空库，Path 为空表示没有这回事。
type DatabaseReplacedNotice struct {
	Path       string `json:"path"`       // 原来的库现在的位置
	Current    string `json:"current"`    // 当前库的位置
	ReplacedAt string `json:"replacedAt"` // 移走的时间
}

// DatabaseReplacedNotice 给界面查询原来的数据库是不是被换掉了。
//
// 不能只靠启动时的事件：那时界面往往还没加载完，而且用户可能过几次启动才打开界面。
func (a *App) DatabaseReplacedNotice() DatabaseReplacedNotice {
	if a == nil || !a.startupReady.Load() || a.db == nil {
		return DatabaseReplacedNotice{}
	}
	dbPath := a.resolveAppPath(a.config.Database.SQLite.Path)
	replaced, ok := a.db.Replaced(dbPath)
	if !ok {
		return DatabaseReplacedNotice{}
	}
	return DatabaseReplacedNotice{Path: replaced.Path, Current: dbPath, ReplacedAt: replaced.At.Format(time.RFC3339)}
}

// muxFatal 报错并退出。桌面版的用户看不到日志，先弹窗说明；没有桌面时弹窗会立即返回。
// 不用 runtime.LogFatal：服务端版的 ctx 里没有 Wails 的日志对象，它最后只会报“ctx 不对”，把真正的原因盖过去。
func muxFatal(ctx context.Context, message string) {
	_, _ = runtime.MessageDialog(ctx, runtime.MessageDialogOptions{
		Type: runtime.ErrorDialog, Title: "无法启动", Message: message,
	})
	log.Fatal(message)
}
