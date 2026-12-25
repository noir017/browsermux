//go:build !windows

package backend

import (
	"strings"
	"testing"

	"ant-chrome/mux/native"
)

// Edge 关掉窗口后默认会在后台重新运行，用户看不到它，只说“先退出它”是找不到地方的。
func TestNativeInUseExplainsEdgeOnWindows(t *testing.T) {
	const setting = "启动增强"
	for _, item := range []struct {
		id, goos string
		want     bool
	}{{"edge", "windows", true}, {"edge", "linux", false}, {"chrome", "windows", false}} {
		browser := native.Browser{ID: item.id, Name: native.NameOf(item.id)}
		message := nativeInUseError(browser, item.goos).Error()
		if !strings.Contains(message, browser.Name+" 已经开着") || strings.Contains(message, setting) != item.want {
			t.Errorf("%s/%s: %s", item.id, item.goos, message)
		}
	}
}
