package backend

// setInstanceLaunchLimit 修改同时运行的实例数上限，0 表示不限制。
// 排队中的启动会反复读它，所以和闸门用同一把锁；改完叫醒它们重新判断。
func (a *App) setInstanceLaunchLimit(limit int) {
	gate := a.launchGate()
	gate.mu.Lock()
	defer gate.mu.Unlock()
	a.config.Browser.MaxConcurrentInstances = max(limit, 0)
	gate.broadcast()
}
