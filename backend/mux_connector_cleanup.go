package backend

import "ant-chrome/backend/internal/proxy"

// muxStopResidualConnectors 停掉上次运行留下的、已经没有浏览器在用的连接器。
func (a *App) muxStopResidualConnectors() {
	if a.browserMgr == nil || a.config == nil {
		return
	}
	dirs := []string{}
	for _, workdir := range a.proxyWorkdirs(nil) {
		dirs = append(dirs, workdir.path)
	}
	proxy.StopResidualConnectors(dirs)
}
