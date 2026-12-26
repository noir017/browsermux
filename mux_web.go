package main

import (
	"context"
	"io/fs"
	"log"

	"ant-chrome/mux/webhost"
)

// startupWithWeb 启动应用，并按设置打开网页管理页。网页部分出错不影响桌面版使用。
func (a *App) startupWithWeb(ctx context.Context) {
	started := make(chan struct{})
	defer close(started)
	quitOnSignal(started, a.ForceQuit)
	dist, err := fs.Sub(assets, "frontend/dist")
	if err != nil {
		log.Printf("读取前端文件失败，网页管理页不可用: %v", err)
		a.startup(ctx)
		return
	}
	ctx, host, err := webhost.Attach(ctx, webhost.Options{App: a.App, Target: a, Assets: dist, AppRoot: appRoot})
	if err != nil {
		log.Printf("网页管理页不可用: %v", err)
		a.startup(ctx)
		return
	}
	a.startup(ctx)
	if url, err := host.Start(); err != nil {
		log.Printf("网页管理页没有启动: %v", err)
	} else if url != "" {
		log.Printf("网页管理页: %s", url)
	}
}
