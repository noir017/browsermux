package browser

import (
	"fmt"
	"path/filepath"
	"strings"

	"ant-chrome/backend/internal/logger"
)

// 实例的用户数据目录可以随便填，彻底删除实例时又会整个删掉。
// 所以新建、修改时不让它和别人的目录重叠；以前已经重叠的，删除时留下目录。

// programDirs 是程序自己存放数据的位置。以后在 data 下面加新目录，也要写到这里。
func (m *Manager) programDirs() []string {
	dirs := []string{}
	for _, name := range []string{
		"bin", "chrome",
		"data/app.db", "data/automation", "data/db-backups", "data/extension-backups", "data/extensions",
		"data/fingerprint-check", "data/kernels", "data/logs", "data/runtime", "data/snapshots", "data/tmp",
	} {
		dirs = append(dirs, m.ResolveRelativePath(name))
	}
	// 导入实例和代理内核的临时文件放在用户数据根目录下。
	for _, name := range []string{".imports", "_mihomo", "_singbox", "_xray"} {
		dirs = append(dirs, m.ResolveUserDataDir(&Profile{UserDataDir: name}))
	}
	return dirs
}

// userDataDirConflict 说明 dir 和谁的目录相同、包含它或被它包含，没有冲突时返回空。
func (m *Manager) userDataDirConflict(profileID string, dir string, others []*Profile) string {
	target := comparableDir(dir)
	for _, reserved := range m.programDirs() {
		if dirsOverlap(target, comparableDir(reserved)) {
			return "程序自己的目录 " + reserved
		}
	}
	for _, other := range others {
		if other == nil || other.ProfileId == profileID {
			continue
		}
		if dirsOverlap(target, comparableDir(m.ResolveUserDataDir(other))) {
			return fmt.Sprintf("实例「%s」的目录", other.ProfileName)
		}
	}
	return ""
}

// checkUserDataDir 在新建、修改实例时检查目录。目录没有变的不拦，以前就重叠的实例还要能改别的设置；
// 回收站里的实例不占目录，删掉后用同一个目录重建照旧可以。调用时要持有 m.Mutex。
func (m *Manager) checkUserDataDir(current *Profile, userDataDir string) error {
	if strings.TrimSpace(userDataDir) == "" {
		return nil
	}
	dir := m.ResolveUserDataDir(&Profile{ProfileId: current.ProfileId, UserDataDir: userDataDir})
	if comparableDir(dir) == comparableDir(m.ResolveUserDataDir(current)) {
		return nil
	}
	if current.Running {
		return fmt.Errorf("实例正在运行，请先停止再改用户数据目录")
	}
	others := make([]*Profile, 0, len(m.Profiles))
	for _, profile := range m.Profiles {
		others = append(others, profile)
	}
	if conflict := m.userDataDirConflict(current.ProfileId, dir, others); conflict != "" {
		return fmt.Errorf("用户数据目录不能用：%s 与%s重复或互相包含，删除其中一个时会丢掉另一个的数据。请换一个目录，或者留空", userDataDir, conflict)
	}
	return nil
}

// keepUserDataDir 返回修改后的目录。没有给目录时继续用原来的：清空等于换成新的空目录，登录状态像全没了。
func keepUserDataDir(current *Profile, userDataDir string) string {
	if strings.TrimSpace(userDataDir) == "" {
		return current.UserDataDir
	}
	return userDataDir
}

// deleteOwnUserDataDir 删除实例的数据目录。还有别的实例（包括回收站里的）或程序自己在用时留下，并记进审计日志。
func (m *Manager) deleteOwnUserDataDir(log *logger.Logger, profile *Profile, dir string) error {
	active, err := m.ProfileDAO.List()
	if err != nil {
		return fmt.Errorf("确认数据目录有没有别的实例在用失败: %w", err)
	}
	trashed, err := m.ProfileDAO.ListDeleted()
	if err != nil {
		return fmt.Errorf("确认数据目录有没有别的实例在用失败: %w", err)
	}
	conflict := m.userDataDirConflict(profile.ProfileId, dir, append(active, trashed...))
	if conflict == "" {
		return m.deleteProfileUserDataDir(dir)
	}
	log.Warn("实例数据目录还有别处在用，只删除记录", logger.F("profile_id", profile.ProfileId), logger.F("dir", dir), logger.F("used_by", conflict))
	exists := pathExists(dir)
	m.writeProfileDeleteAudit(log, profileDeleteAuditEntry{
		Action:               "data_dir_kept",
		ProfileID:            profile.ProfileId,
		ProfileName:          profile.ProfileName,
		UserDataDir:          profile.UserDataDir,
		ResolvedDir:          dir,
		DeletedAt:            profile.DeletedAt,
		DataDirExistedBefore: exists,
		DataDirExistsAfter:   exists,
		Success:              true,
		Reason:               "与" + conflict + "重复或互相包含",
	})
	return nil
}

// comparableDir 把目录换成能直接比较的写法：解开链接，不分大小写。目录可以还不存在。
func comparableDir(dir string) string {
	dir = filepath.Clean(dir)
	rest := ""
	for current := dir; ; current = filepath.Dir(current) {
		if resolved, err := filepath.EvalSymlinks(current); err == nil {
			dir = filepath.Join(resolved, rest)
			break
		}
		if filepath.Dir(current) == current {
			break
		}
		rest = filepath.Join(filepath.Base(current), rest)
	}
	return strings.ToLower(dir)
}

func dirsOverlap(a, b string) bool {
	return a == b || isPathInside(a, b) || isPathInside(b, a)
}
