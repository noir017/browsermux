// browsermux-server 是没有桌面窗口的版本：只提供网页管理页、本地 API 和 MCP，不依赖 GTK、WebKit。
//
// 浏览器实例仍然需要能显示窗口的环境（桌面或虚拟桌面）。
//
//	BROWSERMUX_WEB_PASSWORD=... browsermux-server -listen 127.0.0.1:19880
package main

import (
	"context"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"ant-chrome/backend"
	"ant-chrome/frontend"
	"ant-chrome/internal/singleinstance"
	"ant-chrome/mux/webhost"
	"ant-chrome/mux/webui"
)

// version 在构建时用 -ldflags "-X main.version=..." 写入。
var version = "dev"

func main() {
	root := flag.String("root", "", "程序目录，默认是可执行文件所在目录")
	listen := flag.String("listen", "", "网页监听地址，默认读取 "+webhost.EnvListen+" 或配置文件")
	showVersion := flag.Bool("version", false, "显示版本号")
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return
	}
	if err := run(*root, *listen); err != nil {
		log.Fatal(err)
	}
}

func run(root, listen string) error {
	if root == "" {
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		root = filepath.Dir(exe)
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	if err := backend.EnsureRuntimeLayout(root); err != nil {
		return fmt.Errorf("准备数据目录失败: %w", err)
	}
	// 与桌面版共用同一把锁：两个程序同时读写同一份数据会互相覆盖。
	guard, primary, err := singleinstance.Acquire(root)
	if err != nil {
		return fmt.Errorf("单实例检查失败: %w", err)
	}
	if !primary {
		return fmt.Errorf("已经有一个程序在使用这份数据，请先关闭它")
	}
	defer guard.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	assets, err := fs.Sub(frontend.Dist, "dist")
	if err != nil {
		return err
	}
	app := backend.NewApp(root, version)
	appCtx, host, err := webhost.Attach(context.WithoutCancel(ctx), webhost.Options{
		App: app, Target: app, Assets: assets, AppRoot: root, Quit: stop,
	})
	if err != nil {
		return err
	}
	if listen != "" {
		_ = os.Setenv(webhost.EnvListen, listen)
	}
	if os.Getenv(webhost.EnvListen) == "" {
		_ = os.Setenv(webhost.EnvListen, backend.DefaultWebUIListen)
	}
	backend.Start(app, appCtx)
	defer backend.Stop(app, appCtx)

	if os.Getenv(webhost.EnvPassword) == "" && !backend.WebUIHasPassword(app) {
		password := webui.RandomToken()
		_ = os.Setenv(webhost.EnvPassword, password)
		log.Printf("没有设置网页登录密码，已生成一个：%s（只显示这一次，可以用 %s 指定）", password, webhost.EnvPassword)
	}
	url, err := host.Start()
	if err != nil {
		return err
	}
	log.Printf("网页管理页: %s", url)
	<-ctx.Done()
	log.Print("正在退出...")
	return nil
}
