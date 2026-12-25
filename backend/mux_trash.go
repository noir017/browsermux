package backend

import (
	"ant-chrome/backend/internal/logger"
)

// muxCleanupTrash 清理过期的回收站实例。要在快捷码服务就绪之后执行，否则码会留在库里，
// 别的实例再用同一个码时报“已存在”，界面上又找不到是谁占的。
func (a *App) muxCleanupTrash() {
	log := logger.New("Browser")
	a.launchCodeSvc.SetOwnerCheck(a.muxProfileInUse)
	if err := a.browserMgr.CleanupExpiredTrash(); err != nil {
		log.Error("启动清理回收站失败", logger.F("error", err))
	}
	// 以前清理时留下的码。
	known := map[string]bool{}
	active, err := a.browserMgr.ProfileDAO.List()
	if err != nil {
		log.Warn("读取实例失败，跳过清理快捷码", logger.F("error", err))
		return
	}
	trashed, err := a.browserMgr.ProfileDAO.ListDeleted()
	if err != nil {
		log.Warn("读取回收站失败，跳过清理快捷码", logger.F("error", err))
		return
	}
	for _, profile := range append(active, trashed...) {
		known[profile.ProfileId] = true
	}
	if count, err := a.launchCodeSvc.RemoveOrphans(known); err != nil {
		log.Warn("清理没有实例的快捷码失败", logger.F("error", err))
	} else if count > 0 {
		log.Info("已清理没有实例的快捷码", logger.F("count", count))
	}
}

// muxProfileInUse 判断实例是否存在并且不在回收站。直接查库：调用时持有快捷码的锁，再去等实例锁会互相等。
func (a *App) muxProfileInUse(profileID string) bool {
	var count int
	err := a.db.GetConn().QueryRow(
		`SELECT COUNT(1) FROM browser_profiles WHERE profile_id = ? AND COALESCE(deleted_at, '') = ''`, profileID).Scan(&count)
	return err != nil || count > 0
}
