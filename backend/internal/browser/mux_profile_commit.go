package browser

// commitProfile 把改好的副本写回实例并保存，保存失败时全部还原。调用时要持有 m.Mutex。
//
// 只改内容、不换指针：监视浏览器进程的地方也拿着同一个指针，换掉会丢运行状态。
func (m *Manager) commitProfile(profile *Profile, draft Profile) error {
	previous := *profile
	previousStored := m.Config.Browser.Profiles
	*profile = draft
	if err := m.saveProfile(profile); err != nil {
		*profile = previous
		m.Config.Browser.Profiles = previousStored
		return err
	}
	return nil
}
