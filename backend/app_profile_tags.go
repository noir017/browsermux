package backend

import (
	"ant-chrome/backend/internal/logger"
	"fmt"
	"strings"
	"time"
)

// BrowserProfileBatchSetTags 批量为实例设置标签（追加模式：将 tags 加入已有标签；replace 模式：直接替换）
func (a *App) BrowserProfileBatchSetTags(profileIds []string, tags []string, replace bool) error {
	log := logger.New("Browser")
	a.browserMgr.Mutex.Lock()
	defer a.browserMgr.Mutex.Unlock()

	edit := a.browserMgr.BeginEdit()
	for _, profileID := range profileIds {
		profile, exists := a.browserMgr.Profiles[profileID]
		if !exists {
			continue
		}
		profile = edit.Draft(profile)
		if replace {
			profile.Tags = append([]string{}, tags...)
		} else {
			existing := make(map[string]struct{})
			for _, tag := range profile.Tags {
				existing[tag] = struct{}{}
			}
			for _, tag := range tags {
				if _, ok := existing[tag]; !ok {
					profile.Tags = append(profile.Tags, tag)
					existing[tag] = struct{}{}
				}
			}
		}
		profile.UpdatedAt = time.Now().Format(time.RFC3339)
	}
	if err := edit.Commit(); err != nil {
		log.Error("批量设置标签失败", logger.F("error", err))
		return err
	}
	return nil
}

// BrowserProfileBatchRemoveTags 批量从实例移除指定标签
func (a *App) BrowserProfileBatchRemoveTags(profileIds []string, tags []string) error {
	log := logger.New("Browser")
	a.browserMgr.Mutex.Lock()
	defer a.browserMgr.Mutex.Unlock()

	removeSet := make(map[string]struct{})
	for _, tag := range tags {
		removeSet[tag] = struct{}{}
	}

	edit := a.browserMgr.BeginEdit()
	for _, profileID := range profileIds {
		profile, exists := a.browserMgr.Profiles[profileID]
		if !exists {
			continue
		}
		profile = edit.Draft(profile)
		filtered := profile.Tags[:0]
		for _, tag := range profile.Tags {
			if _, ok := removeSet[tag]; !ok {
				filtered = append(filtered, tag)
			}
		}
		profile.Tags = filtered
		profile.UpdatedAt = time.Now().Format(time.RFC3339)
	}
	if err := edit.Commit(); err != nil {
		log.Error("批量移除标签失败", logger.F("error", err))
		return err
	}
	return nil
}

// BrowserRenameTag 重命名所有实例中的指定标签
func (a *App) BrowserRenameTag(oldName string, newName string) error {
	log := logger.New("Browser")
	oldName = strings.TrimSpace(oldName)
	newName = strings.TrimSpace(newName)
	if oldName == "" || newName == "" {
		return fmt.Errorf("标签名称不能为空")
	}

	a.browserMgr.Mutex.Lock()
	defer a.browserMgr.Mutex.Unlock()

	changedCount := 0
	edit := a.browserMgr.BeginEdit()
	for _, profile := range a.browserMgr.Profiles {
		tagChanged := false
		var newTags []string
		for _, tag := range profile.Tags {
			if strings.EqualFold(tag, oldName) {
				newTags = append(newTags, newName)
				tagChanged = true
			} else {
				newTags = append(newTags, tag)
			}
		}

		if tagChanged {
			uniqueTags := make([]string, 0)
			seen := make(map[string]struct{})
			for _, tag := range newTags {
				if _, ok := seen[tag]; !ok {
					uniqueTags = append(uniqueTags, tag)
					seen[tag] = struct{}{}
				}
			}

			profile = edit.Draft(profile)
			profile.Tags = uniqueTags
			profile.UpdatedAt = time.Now().Format(time.RFC3339)
			changedCount++
		}
	}

	if err := edit.Commit(); err != nil {
		log.Error("重命名标签保存失败", logger.F("error", err))
		return err
	}

	if changedCount > 0 {
		log.Info("重命名标签成功", logger.F("old", oldName), logger.F("new", newName), logger.F("changed_profiles", changedCount))
	}
	return nil
}
