package backend

import (
	"fmt"
	goruntime "runtime"
	"strings"

	"ant-chrome/mux/native"
)

// nativeInUseError 说明浏览器已经开着，不能再从这里打开。
func nativeInUseError(item native.Browser, goos string) error {
	if item.ID == "edge" && goos == "windows" {
		return fmt.Errorf("%s 已经开着，请直接使用。如果看不到窗口，它是在后台运行：在 Edge 里打开 edge://settings/system，关掉“启动增强”和“在 Microsoft Edge 关闭后继续运行后台扩展和应用”，关掉窗口后再从这里打开", item.Name)
	}
	return fmt.Errorf("%s 已经开着（也可能关掉窗口后还在后台运行），请直接使用，或者先退出它再从这里打开", item.Name)
}

// nativeExitError 说明浏览器为什么一打开就退出了。
func nativeExitError(item native.Browser, result browserProcessExitResult) error {
	if item.InUse() {
		// 它把请求转交给了刚好在同一时间打开的那个。
		return nativeInUseError(item, goruntime.GOOS)
	}
	if isNoDisplayOutput(result.StderrTail) {
		return noDisplayError(item)
	}
	reason := newBrowserStartupExitError(result).(*browserStartupExitError).Detail()
	if reason == "" {
		reason = "没有说明原因"
		if result.Err != nil {
			reason = result.Err.Error()
		}
	}
	return fmt.Errorf("%s 打开后马上退出了：%s", item.Name, reason)
}

// isNoDisplayOutput 判断浏览器的错误输出是不是在说连不上图形界面。
func isNoDisplayOutput(output string) bool {
	return strings.Contains(output, "Missing X server") || strings.Contains(output, "The platform failed to initialize")
}

func noDisplayError(item native.Browser) error {
	return fmt.Errorf("没有图形界面，或者连不上它，打不开 %s。请在桌面环境里运行 BrowserMux；没有桌面的服务器要先启动虚拟桌面，并设置 DISPLAY", item.Name)
}
