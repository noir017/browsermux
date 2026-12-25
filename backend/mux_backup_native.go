package backend

// 导入全量备份要重新加载数据库和代理，所以先关掉正在运行的实例。
//
// 用户平时使用的浏览器不受影响，让它继续开着；走了本机代理桥接的除外，代理停了它就打不开网页。
// 凡是要关的，都先问过再动手。

// muxStaysOpen 判断停止运行时服务后，这个浏览器能不能继续用。
func (a *App) muxStaysOpen(profileID string) bool {
	return a.db != nil && a.muxIsNative(profileID) && !a.nativeUsesBridge(profileID)
}

// muxConfirmImportClose 有浏览器必须关时先问用户，返回是否继续导入。
func (a *App) muxConfirmImportClose() (bool, error) {
	if a.browserMgr == nil {
		return true, nil
	}
	a.browserMgr.InitData()
	a.browserMgr.Mutex.Lock()
	closing := a.muxRunningProfiles(func(id string) bool { return !a.muxStaysOpen(id) })
	content := []string{}
	for _, profile := range closing {
		line := profile.ProfileName
		if a.db != nil && a.muxIsNative(profile.ProfileId) {
			line += "（你平时用的浏览器，所有窗口都会关掉，网页里没保存的内容会丢失）"
		}
		content = append(content, line)
	}
	a.browserMgr.Mutex.Unlock()
	if len(content) == 0 {
		return true, nil
	}
	a.backupEmitImportProgress("preparing", 15, "等待确认关闭正在运行的实例...")
	return a.muxAsk("导入前要先关掉这些实例", content, "关闭并导入")
}

// muxImportCancelled 是用户取消后的结果，这时还没有改动任何东西。
func (a *App) muxImportCancelled(err error) (map[string]interface{}, error) {
	if err != nil {
		return nil, err
	}
	a.backupEmitImportProgress("cancelled", 0, "已取消导入")
	return map[string]interface{}{"cancelled": true, "message": "已取消导入，没有改动"}, nil
}
