package backend

import (
	"fmt"

	"ant-chrome/mux/native"
)

// nativeInUseError 说明浏览器已经开着，不能再从这里打开。
func nativeInUseError(item native.Browser, goos string) error {
	if item.ID == "edge" && goos == "windows" {
		return fmt.Errorf("%s 已经开着，请直接使用。如果看不到窗口，它是在后台运行：在 Edge 里打开 edge://settings/system，关掉“启动增强”和“在 Microsoft Edge 关闭后继续运行后台扩展和应用”，关掉窗口后再从这里打开", item.Name)
	}
	return fmt.Errorf("%s 已经开着（也可能关掉窗口后还在后台运行），请直接使用，或者先退出它再从这里打开", item.Name)
}
