package backend

import (
	"context"
	"testing"
	"time"
)

// 停止服务通常只给 10 秒。测速、检测内核这类后台任务取消后可能还要跑好几秒，不能让浏览器排在它们后面。
func TestShutdownClosesBrowsersBeforeBackgroundTasksFinish(t *testing.T) {
	app, profile, _ := newLifecycleTestApp(t, false)
	app.setRuntimeContext(context.Background())
	if _, err := app.BrowserInstanceStart(profile.ProfileId); err != nil {
		t.Fatal(err)
	}
	monitor := monitorOf(app, profile.ProfileId)
	t.Cleanup(func() { _ = monitor.cmd.Process.Kill() })
	closedInTime := make(chan bool, 1)
	if err := app.startBackgroundTask(func(ctx context.Context) {
		<-ctx.Done()
		select {
		case <-monitor.Done():
			closedInTime <- true
		case <-time.After(3 * time.Second):
			closedInTime <- false
		}
	}); err != nil {
		t.Fatal(err)
	}

	app.stopRuntimeServices()
	if !<-closedInTime {
		t.Error("后台任务没结束时，浏览器一直没有关")
	}
	assertStopped(t, app)
}
