package backend

import (
	"sync"

	"ant-chrome/mux/kernel"
)

// muxState 集中存放 BrowserMux 自己的运行状态，上游的 App 结构体里只占一个字段。
type muxState struct {
	// capabilities 为 nil 时所有查询都返回“未检测”，不影响启动。
	capabilities *kernel.Store
	// checkMu 保证同一时间只检测一个内核，避免批量导入时同时拉起很多浏览器。
	checkMu sync.Mutex
}
