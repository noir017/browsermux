package backend

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/google/uuid"

	"ant-chrome/backend/internal/snapshot"
)

// muxRestoreSnapshot 先把快照解压到数据目录旁边，全部成功后再替换；中途失败时现有数据不变。
func (a *App) muxRestoreSnapshot(profile *BrowserProfile, zipPath string) error {
	userDataDir := filepath.Clean(a.browserMgr.ResolveUserDataDir(profile))
	stagingDir := userDataDir + ".snapshot-restore-" + uuid.NewString()
	defer os.RemoveAll(stagingDir)
	if err := os.MkdirAll(stagingDir, 0o755); err != nil {
		return fmt.Errorf("创建临时目录失败，现有数据没有改动: %w", err)
	}
	if err := snapshot.UnzipTo(zipPath, stagingDir); err != nil {
		return fmt.Errorf("解压快照失败，现有数据没有改动: %w", err)
	}
	swap, err := a.muxSwapStoppedProfileDir(profile, stagingDir, userDataDir)
	if err != nil {
		return err
	}
	finalizeProfilePackageDirectorySwaps([]profilePackageDirectorySwap{swap})
	return nil
}

// muxSwapStoppedProfileDir 替换数据目录。解压可能要几分钟，期间实例可能被打开，所以替换前再确认一次；
// 启动实例也要拿这把锁，确认之后不会再被打开。
func (a *App) muxSwapStoppedProfileDir(profile *BrowserProfile, stagingDir, userDataDir string) (profilePackageDirectorySwap, error) {
	a.browserMgr.Mutex.Lock()
	defer a.browserMgr.Mutex.Unlock()
	if profile.Running || browserProfileHasRuntime(a, profile, a.browserMgr.BrowserProcesses[profile.ProfileId]) {
		return profilePackageDirectorySwap{}, fmt.Errorf("恢复期间实例被打开了，现有数据没有改动，请先停止实例再恢复快照")
	}
	return replaceProfileUserDataDirWithBackup(stagingDir, userDataDir)
}
