package backend

import (
	"testing"
	"time"

	"ant-chrome/backend/internal/browser"
	"ant-chrome/backend/internal/config"
)

// 有实例在排队时，在设置里调大上限：排队的马上放行，读写上限不能有竞态。
func TestMuxSavingLaunchLimitWakesQueuedStart(t *testing.T) {
	app := NewApp(t.TempDir())
	app.config = config.DefaultConfig()
	app.config.Browser.MaxConcurrentInstances = 1
	app.browserMgr = browser.NewManager(app.config, app.appRoot)
	release, _ := app.acquireInstanceLaunchSlot("running")
	defer release()

	granted := make(chan bool, 1)
	go func() {
		releaseQueued, queued := app.acquireInstanceLaunchSlot("queued")
		releaseQueued()
		granted <- queued
	}()
	gate := app.launchGate()
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		gate.mu.Lock()
		waiting := gate.waiting
		gate.mu.Unlock()
		if waiting == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("第二个启动应当在排队")
		}
	}

	settings := app.GetBrowserSettings()
	settings.MaxConcurrentInstances = 2
	if err := app.SaveBrowserSettings(settings); err != nil {
		t.Fatal(err)
	}
	select {
	case queued := <-granted:
		if !queued {
			t.Fatal("应当记录经历过排队")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("调大上限后没有放行")
	}
	if got := app.GetBrowserSettings().MaxConcurrentInstances; got != 2 {
		t.Fatalf("上限应当是 2，实际 %d", got)
	}

	settings.MaxConcurrentInstances = -1
	if err := app.SaveBrowserSettings(settings); err != nil {
		t.Fatal(err)
	}
	if got := app.config.Browser.MaxConcurrentInstances; got != 0 {
		t.Fatalf("负数应当按不限制保存，实际 %d", got)
	}
}
