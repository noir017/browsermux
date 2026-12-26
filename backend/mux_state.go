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
	// checkedOnStart 记下启动实例后自动补测过的“内核@版本”，每个版本只试一次。
	checkedOnStart sync.Map

	// events 和 web 在启动前由 AttachWeb 设置，之后不再改变。
	events func(name string, data []any)
	web    WebHost
	webMu  sync.Mutex
	// webListen 不为空表示网页管理页由启动参数开启，这时不能在设置页里关掉或改地址，
	// 否则没有桌面窗口的版本会把用户锁在外面。
	webListen string

	// nativeScopes 是允许控制的原生实例的调试端口，按浏览器进程号存 *native.Scope。
	nativeScopes sync.Map

	// movingData 表示正在搬迁实例数据，这时不能启动实例。由 browserMgr.Mutex 保护。
	movingData bool

	// switchSuggestions 是等用户决定的“切换并重启”，按实例编号存事件内容。
	switchSuggestions sync.Map

	// questions 是等界面回答的提问，按编号存 chan bool。
	questions sync.Map
	network   probeNetwork

	// proxyPoolMu 保护代理池的“读取 → 修改 → 整表保存”。拿着它时不能做网络请求。
	proxyPoolMu sync.Mutex
}

func (s *muxState) publishEvent(name string, data []any) {
	s.trackSwitchSuggestion(name, data)
	if s.events != nil {
		s.events(name, data)
	}
}
