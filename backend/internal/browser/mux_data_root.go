package browser

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"ant-chrome/mux/dirmove"
)

// 实例的数据目录多数存成相对路径，跟着用户数据根目录走。改根目录前要先算清楚：
// 哪些实例的数据在旧位置，搬到哪里，不搬的话怎么让它们继续用原来的数据。

// DataRootPlan 是改用户数据根目录时要处理的内容。
type DataRootPlan struct {
	From    string
	To      string
	Changed bool
	// Follow 是数据跟着根目录走的实例：ID → 现在的目录。不搬时要改成完整路径，才不会换成空目录。
	Follow map[string]string
	// Moves 是搬迁时要复制的目录。Follow 里不在旧根目录下的（例如 ../x）不搬。
	Moves []dirmove.Dir
	// Stay 是搬迁之后仍然用旧根目录里数据的实例，它们填的是完整路径。
	Stay []string
	// MoveBlocked 说明为什么不能搬，空表示可以。
	MoveBlocked string
}

// Pins 返回切换后要改成完整路径的实例。
func (p DataRootPlan) Pins(move bool) map[string]string {
	pins := map[string]string{}
	for id, dir := range p.Follow {
		if !move || !isPathInside(comparableDir(dir), comparableDir(p.From)) {
			pins[id] = dir
		}
	}
	return pins
}

// PlanDataRoot 计算把用户数据根目录改成 root 要做什么，不修改任何东西。包括回收站里的实例。
// 调用时要持有 m.Mutex。
func (m *Manager) PlanDataRoot(root string) (DataRootPlan, error) {
	plan := DataRootPlan{
		From:   m.resolveDataRoot(m.Config.Browser.UserDataRoot),
		To:     m.resolveDataRoot(root),
		Follow: map[string]string{},
	}
	from, to := comparableDir(plan.From), comparableDir(plan.To)
	if from == to {
		return plan, nil
	}
	plan.Changed = true
	if !filepath.IsAbs(plan.To) {
		return plan, fmt.Errorf("用户数据根目录不能用：%s，请换一个目录", root)
	}
	if info, err := os.Stat(plan.To); err == nil && !info.IsDir() {
		return plan, fmt.Errorf("用户数据根目录不能用：%s 是一个文件", plan.To)
	}
	for _, dir := range m.programDirs() {
		if reserved := comparableDir(dir); to == reserved || isPathInside(to, reserved) {
			return plan, fmt.Errorf("用户数据根目录不能用：%s 是程序自己的目录，请换一个目录", root)
		}
	}
	profiles, err := m.allProfiles()
	if err != nil {
		return plan, err
	}
	for _, profile := range profiles {
		dir := m.ResolveUserDataDir(profile)
		target := comparableDir(dir)
		if to == target || isPathInside(to, target) {
			return plan, fmt.Errorf("用户数据根目录不能用：它在实例「%s」的数据目录里，请换一个目录", profile.ProfileName)
		}
		if !HasFiles(dir) {
			continue
		}
		inside := isPathInside(target, from)
		if filepath.IsAbs(strings.TrimSpace(profile.UserDataDir)) {
			if inside {
				plan.Stay = append(plan.Stay, profile.ProfileName)
			}
			continue
		}
		plan.Follow[profile.ProfileId] = dir
		if !inside {
			continue
		}
		rel, err := filepath.Rel(plan.From, dir)
		if err != nil {
			return plan, err
		}
		moved := filepath.Join(plan.To, rel)
		if plan.MoveBlocked == "" {
			plan.MoveBlocked = m.moveBlocked(profile, moved, profiles)
		}
		plan.Moves = append(plan.Moves, dirmove.Dir{From: dir, To: moved})
	}
	plan.Moves = withoutNested(plan.Moves)
	return plan, nil
}

// PlanProfileDir 计算把实例的数据目录改成 dir 要做什么。目录没有变时 From 和 To 相同。
// 调用时要持有 m.Mutex。
func (m *Manager) PlanProfileDir(profileID, dir string) (move dirmove.Dir, blocked string, err error) {
	profile, ok := m.Profiles[profileID]
	if !ok {
		return move, "", fmt.Errorf("profile not found")
	}
	move.From = m.ResolveUserDataDir(profile)
	move.To = move.From
	if strings.TrimSpace(dir) == "" {
		return move, "", nil
	}
	to := m.ResolveUserDataDir(&Profile{ProfileId: profileID, UserDataDir: dir})
	if comparableDir(to) == comparableDir(move.From) {
		return move, "", nil
	}
	if err := m.checkUserDataDir(profile, dir); err != nil {
		return move, "", err
	}
	move.To = to
	return move, m.moveBlocked(profile, to, []*Profile{profile}), nil
}

// RelocateProfile 让实例改用另一个数据目录，保存失败时还原。调用时要持有 m.Mutex。
func (m *Manager) RelocateProfile(profileID, dir string) error {
	profile, ok := m.Profiles[profileID]
	if !ok {
		return fmt.Errorf("profile not found")
	}
	draft := *profile
	draft.UserDataDir = strings.TrimSpace(dir)
	draft.UpdatedAt = time.Now().Format(time.RFC3339)
	return m.commitProfile(profile, draft)
}

// moveBlocked 说明为什么不能把 profile 的数据放到 to。
func (m *Manager) moveBlocked(profile *Profile, to string, profiles []*Profile) string {
	if HasFiles(to) {
		return fmt.Sprintf("新位置 %s 里已经有内容，搬过去会盖掉它", to)
	}
	target := comparableDir(to)
	for _, other := range profiles {
		if dirsOverlap(target, comparableDir(m.ResolveUserDataDir(other))) {
			return fmt.Sprintf("新位置 %s 和实例「%s」现在的目录互相包含", to, other.ProfileName)
		}
	}
	if conflict := m.userDataDirConflict(profile.ProfileId, to, nil); conflict != "" {
		return fmt.Sprintf("新位置 %s 与%s互相包含", to, conflict)
	}
	return ""
}

// AllProfiles 返回所有实例，包括回收站里的，按 ID 排序。
func (m *Manager) AllProfiles() ([]*Profile, error) {
	m.InitData()
	m.Mutex.Lock()
	defer m.Mutex.Unlock()
	return m.allProfiles()
}

// allProfiles 返回所有实例，包括回收站里的，按 ID 排序。
func (m *Manager) allProfiles() ([]*Profile, error) {
	profiles := make([]*Profile, 0, len(m.Profiles))
	for _, profile := range m.Profiles {
		profiles = append(profiles, profile)
	}
	if m.ProfileDAO != nil {
		trashed, err := m.ProfileDAO.ListDeleted()
		if err != nil {
			return nil, fmt.Errorf("读取回收站里的实例失败: %w", err)
		}
		profiles = append(profiles, trashed...)
	}
	slices.SortFunc(profiles, func(a, b *Profile) int { return strings.Compare(a.ProfileId, b.ProfileId) })
	return profiles, nil
}

func (m *Manager) resolveDataRoot(root string) string {
	if root = strings.TrimSpace(root); root == "" {
		root = "data"
	}
	return m.ResolveRelativePath(root)
}

// HasFiles 判断目录里有没有内容，目录不存在算没有。读不了的当作有，免得误以为可以不管。
func HasFiles(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return !os.IsNotExist(err)
	}
	return len(entries) > 0
}

// withoutNested 去掉重复的和已经包含在别的目录里的，以前的实例可能共用目录。
func withoutNested(moves []dirmove.Dir) []dirmove.Dir {
	result := []dirmove.Dir{}
	for i, move := range moves {
		from, covered := comparableDir(move.From), false
		for j, other := range moves {
			outer := comparableDir(other.From)
			covered = covered || isPathInside(from, outer) || j < i && from == outer
		}
		if !covered {
			result = append(result, move)
		}
	}
	return result
}
