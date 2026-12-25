package backend

import (
	"database/sql"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/google/uuid"

	"ant-chrome/backend/internal/backup"
	"ant-chrome/backend/internal/browser"
)

// 全量备份原来只收程序的 data 目录和用户数据根目录。实例的数据目录可以填在别处，也可以是链接，这些都漏掉了。
//
// 现在漏掉的按实例 ID 另外收进包里，并在清单里记下每个实例的数据在包里的位置。恢复时按这个位置找，
// 不依赖原来电脑上的路径。旧版备份包没有这份记录，仍按原来的办法恢复。

const muxProfileArchiveRoot = "payload/browser/profiles/"

var (
	muxSafeFolder = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	muxDriveOrUNC = regexp.MustCompile(`^([A-Za-z]:|\\\\)`)
)

// muxAddProfileDirs 补上范围里漏掉的实例数据，收不了的记进 Notes。
func (a *App) muxAddProfileDirs(scope *backup.Scope) error {
	if a.browserMgr == nil {
		return nil
	}
	profiles, err := a.browserMgr.AllProfiles()
	if err != nil {
		return err
	}
	covered := slices.Clone(scope.Entries)
	scope.ProfileDirs = map[string]string{}
	missing, tooWide, used := []string{}, []string{}, map[string]bool{}
	for index, profile := range profiles {
		dir := a.browserMgr.ResolveUserDataDir(profile)
		if !browser.HasFiles(dir) {
			// 没打开过的实例没有数据，不用提；连上级目录都没有，多半是硬盘没接上。
			if muxLeavesDataRoot(profile.UserDataDir) && !backupPathExists(filepath.Dir(dir)) {
				missing = append(missing, fmt.Sprintf("%s（%s）", profile.ProfileName, dir))
			}
			continue
		}
		if dir, err = filepath.EvalSymlinks(dir); err != nil {
			return fmt.Errorf("读取实例「%s」的数据目录失败: %w", profile.ProfileName, err)
		}
		if archive := muxArchivePathOf(covered, dir); archive != "" {
			scope.ProfileDirs[profile.ProfileId] = archive
			continue
		}
		if muxInside(dir, muxRealPath(scope.AppRoot)) || slices.ContainsFunc(covered, func(entry backup.ScopeEntry) bool { return muxInside(dir, muxRealPath(entry.SourcePath)) }) {
			tooWide = append(tooWide, fmt.Sprintf("%s（%s）", profile.ProfileName, dir))
			continue
		}
		folder := profile.ProfileId
		if !muxSafeFolder.MatchString(folder) || used[strings.ToLower(folder)] {
			folder = fmt.Sprintf("profile-%04d", index)
		}
		used[strings.ToLower(folder)] = true
		archive := muxProfileArchiveRoot + folder
		scope.ProfileDirs[profile.ProfileId] = archive
		scope.Entries = append(scope.Entries, backup.ScopeEntry{
			ID:          "browser_profile_" + folder,
			Category:    backup.CategoryBrowserData,
			EntryType:   backup.EntryTypeDir,
			SourcePath:  dir,
			ArchivePath: archive + "/",
			Exists:      true,
			Description: fmt.Sprintf("实例「%s」的数据目录", profile.ProfileName),
		})
	}
	if len(missing) > 0 {
		scope.Notes = append(scope.Notes, "这些实例的数据目录找不到，备份里没有它们的登录状态："+strings.Join(missing, "、")+"。如果在移动硬盘或网络盘上，请接上后重新备份。")
	}
	if len(tooWide) > 0 {
		scope.Notes = append(scope.Notes, "这些实例的数据目录里还有程序自己的文件，没法单独备份，备份里没有它们的登录状态："+strings.Join(tooWide, "、")+"。请给它们换一个单独的目录。")
	}
	return nil
}

// muxArchivePathOf 返回目录在包里的位置，没有收进去时为空。dir 是解开链接后的路径：备份会跳过链接。
func muxArchivePathOf(entries []backup.ScopeEntry, dir string) string {
	for _, entry := range entries {
		if entry.EntryType != backup.EntryTypeDir || (entry.ID != "app_data_root" && entry.ID != "browser_user_data_root") {
			continue
		}
		rel, err := filepath.Rel(muxRealPath(entry.SourcePath), dir)
		if err == nil && filepath.IsLocal(rel) {
			return path.Join(entry.ArchivePath, filepath.ToSlash(rel))
		}
	}
	return ""
}

// muxRealPath 解开链接，路径不存在时原样返回。
func muxRealPath(path string) string {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	return path
}

// muxInside 判断 dir 是不是在 root 里面或者就是它。
func muxInside(root, dir string) bool {
	rel, err := filepath.Rel(root, dir)
	return err == nil && filepath.IsLocal(rel)
}

// muxLeavesDataRoot 判断实例填的目录是不是在用户数据根目录之外。备份可能来自别的系统，两种写法的绝对路径都要认。
func muxLeavesDataRoot(dir string) bool {
	dir = strings.TrimSpace(dir)
	return filepath.IsAbs(dir) || strings.HasPrefix(dir, "/") || muxDriveOrUNC.MatchString(dir) || dir != "" && !filepath.IsLocal(dir)
}

type muxImportedProfile struct {
	id, name, dir string
	imported      bool
}

// muxImportProfileDirs 在其他文件都同步完之后，补上还没到位的实例数据，并把别的电脑上的路径换成本机的。
func (a *App) muxImportProfileDirs(payloadRoot string, manifest backup.Manifest, mappings *backupImportReferenceMappings, stats *backupMergeStats, report func(id, name string, err error), rollback *backupImportRollback) {
	if mappings == nil || a.browserMgr == nil {
		return
	}
	archives := map[string]string{}
	for id, archive := range manifest.ProfileDirs {
		clean, err := backupNormalizeManifestPath(archive)
		if err != nil {
			report("browser_profiles", "实例数据目录", err)
			return
		}
		archives[backupImportIDKey(id)] = filepath.Join(filepath.Dir(payloadRoot), filepath.FromSlash(clean))
	}
	withoutData := []string{}
	for _, sourceKey := range backupSortedMappingKeys(mappings.Profiles) {
		mapping := mappings.Profiles[sourceKey]
		source := archives[sourceKey]
		if source == "" && !mapping.Imported {
			continue
		}
		profile := muxImportedProfile{id: mapping.TargetID, imported: mapping.Imported}
		err := a.db.GetConn().QueryRow(`SELECT profile_name, user_data_dir FROM browser_profiles WHERE profile_id = ?`, profile.id).Scan(&profile.name, &profile.dir)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err == nil {
			err = a.muxImportProfileDir(profile, source, payloadRoot, stats, rollback)
		}
		if errors.Is(err, errNoProfileData) {
			withoutData = append(withoutData, profile.name)
		} else if err != nil {
			report("browser_profile_"+profile.id, fmt.Sprintf("实例「%s」的数据目录", profile.name), err)
		}
	}
	if len(withoutData) > 0 {
		slices.Sort(withoutData)
		stats.Notes = append(stats.Notes, "备份里没有这些实例的数据，打开后要重新登录："+strings.Join(withoutData, "、")+"。它们的数据目录原来填在别处，做备份的版本没有收进去。")
	}
}

var errNoProfileData = errors.New("备份里没有这个实例的数据")

func (a *App) muxImportProfileDir(profile muxImportedProfile, source, payloadRoot string, stats *backupMergeStats, rollback *backupImportRollback) error {
	current := a.browserMgr.ResolveUserDataDir(&BrowserProfile{ProfileId: profile.id, UserDataDir: profile.dir})
	hasSource := source != "" && browser.HasFiles(source)
	if !profile.imported {
		// 本机已有的实例不覆盖，只在数据整个不见时补回原处。
		if !hasSource || browser.HasFiles(current) || !backupPathExists(filepath.Dir(current)) {
			return nil
		}
		return backupSyncDir(source, current, stats, nil, rollback)
	}
	if !muxLeavesDataRoot(profile.dir) {
		// 通常已经随根目录同步好了；本机的根目录和备份里的不一样时，还要再放一份到位。
		if browser.HasFiles(current) {
			return nil
		}
		for _, folder := range []string{"browser/user-data", "app/data"} {
			if fallback := filepath.Join(payloadRoot, filepath.FromSlash(folder), filepath.FromSlash(profile.dir)); !hasSource && profile.dir != "" && browser.HasFiles(fallback) {
				source, hasSource = fallback, true
			}
		}
		if !hasSource {
			return nil // 没打开过
		}
		return backupSyncDir(source, current, stats, nil, rollback)
	}
	if !hasSource {
		if source != "" || filepath.IsAbs(profile.dir) && browser.HasFiles(current) {
			return nil // 在原来的电脑上恢复，数据还在原处
		}
		return errNoProfileData
	}
	// 路径是原来电脑上的，在这里可能不存在，也可能是别的东西，所以放到本机的根目录下。
	folder := profile.id
	target := func() string { return a.browserMgr.ResolveUserDataDir(&BrowserProfile{UserDataDir: folder}) }
	if !muxSafeFolder.MatchString(folder) || browser.HasFiles(target()) {
		folder = uuid.NewString()
	}
	if err := backupSyncDir(source, target(), stats, nil, rollback); err != nil {
		return err
	}
	if _, err := a.db.GetConn().Exec(`UPDATE browser_profiles SET user_data_dir = ? WHERE profile_id = ?`, folder, profile.id); err != nil {
		return fmt.Errorf("保存实例的数据目录失败: %w", err)
	}
	return nil
}

// muxRecordNotes 把没有备份到的内容写进定时备份的状态，不弹窗：没人在看，而且每天都会重复。
func (s *backupScheduler) muxRecordNotes(result map[string]interface{}) {
	notes, _ := result["notes"].([]string)
	s.mu.Lock()
	s.state.LastError = strings.Join(notes, "\n")
	s.mu.Unlock()
}

// muxNotifyExport 弹窗说明没有备份到的内容，定时备份除外。
func (a *App) muxNotifyExport(notes []string) {
	if scheduler := a.backupScheduler; scheduler != nil {
		scheduler.mu.RLock()
		running := scheduler.running
		scheduler.mu.RUnlock()
		if running {
			return
		}
	}
	a.muxNotify("备份已生成", notes)
}
