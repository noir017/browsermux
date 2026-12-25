package browser

// ProfileEdit 一次修改多个实例：先改副本，最后一起保存，全部成功才生效。使用期间要持有 m.Mutex。
type ProfileEdit struct {
	manager *Manager
	live    []*Profile
	drafts  []*Profile
}

func (m *Manager) BeginEdit() *ProfileEdit { return &ProfileEdit{manager: m} }

// Draft 返回实例的副本，改它不影响正在用的实例。同一个实例多次取到的是同一个副本。
func (e *ProfileEdit) Draft(profile *Profile) *Profile {
	for i, live := range e.live {
		if live == profile {
			return e.drafts[i]
		}
	}
	draft := *profile
	draft.Tags = append([]string{}, profile.Tags...)
	e.live, e.drafts = append(e.live, profile), append(e.drafts, &draft)
	return &draft
}

// Commit 保存所有副本，失败时内存和库里都和修改前一样。
func (e *ProfileEdit) Commit() error {
	if len(e.live) == 0 {
		return nil
	}
	if e.manager.ProfileDAO != nil {
		if err := e.manager.ProfileDAO.UpsertMany(e.drafts); err != nil {
			return err
		}
	}
	previous, previousStored := make([]Profile, len(e.live)), e.manager.Config.Browser.Profiles
	for i, live := range e.live {
		previous[i] = *live
		// 只改内容、不换指针，见 commitProfile。
		*live = *e.drafts[i]
	}
	if e.manager.ProfileDAO != nil {
		return nil
	}
	if err := e.manager.SaveProfiles(); err != nil {
		for i, live := range e.live {
			*live = previous[i]
		}
		e.manager.Config.Browser.Profiles = previousStored
		return err
	}
	return nil
}
