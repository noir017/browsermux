package launchcode

import "fmt"

// 快捷码跟着实例走：移入回收站时留着，恢复后照旧能用；彻底删除时才清掉。
// 回收站里的实例不挡别人：有实例明确要用这个码时让出来，恢复时再给它分一个新的。

// SetOwnerCheck 设置怎么判断实例还在用（不在回收站，也没有彻底删除）。不设置时都当作在用。
func (s *LaunchCodeService) SetOwnerCheck(inUse func(profileID string) bool) {
	s.mu.Lock()
	s.ownerInUse = inUse
	s.mu.Unlock()
}

// takeOverLocked 把 owner 的码转给 profileID，保存失败时还给 owner。调用时要持有 s.mu。
func (s *LaunchCodeService) takeOverLocked(profileID, owner, code string) (string, error) {
	if s.inUseLocked(owner) {
		return "", fmt.Errorf("launch code already exists")
	}
	if err := s.dao.Delete(owner); err != nil {
		return "", err
	}
	if err := s.dao.Upsert(profileID, code); err != nil {
		_ = s.dao.Upsert(owner, code)
		return "", err
	}
	delete(s.profileToCode, owner)
	if old, ok := s.profileToCode[profileID]; ok {
		delete(s.codeToProfile, old)
	}
	s.profileToCode[profileID] = code
	s.codeToProfile[code] = profileID
	return code, nil
}

func (s *LaunchCodeService) inUseLocked(profileID string) bool {
	return s.ownerInUse == nil || s.ownerInUse(profileID)
}

// RemoveOrphans 清掉没有对应实例的码，返回清掉的数量。known 包括回收站里的实例。
func (s *LaunchCodeService) RemoveOrphans(known map[string]bool) (int, error) {
	s.mu.RLock()
	orphans := []string{}
	for id := range s.profileToCode {
		if !known[id] {
			orphans = append(orphans, id)
		}
	}
	s.mu.RUnlock()
	for i, id := range orphans {
		if err := s.Remove(id); err != nil {
			return i, err
		}
	}
	return len(orphans), nil
}
