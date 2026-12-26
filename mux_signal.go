package main

import (
	"os"
	"os/signal"
	"syscall"

	"ant-chrome/internal/lifecycle"
)

// quitOnSignal 收到 SIGTERM（docker stop、systemd、注销）或 Ctrl+C 时执行 quit，再收到一次就立即结束进程。
// 要在 Wails 的 OnStartup 里调用，换掉 Wails 自己的处理。那个处理有两个问题：
// 和点关闭按钮一样可能弹出确认框，停止服务时没有人会去点；第一次之后的信号全部忽略。
//
// started 关闭之前先等着：启动到一半就退出，会漏掉正在恢复的实例。
func quitOnSignal(started <-chan struct{}, quit func()) {
	signal.Reset(os.Interrupt, syscall.SIGTERM)
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	go func() {
		received := <-signals
		signal.Reset(os.Interrupt, syscall.SIGTERM)
		lifecycle.Log(appRoot, "signal.quit", map[string]interface{}{"signal": received.String()})
		<-started
		quit()
	}()
}
