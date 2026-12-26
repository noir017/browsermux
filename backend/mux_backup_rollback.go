package backend

import (
	"errors"

	"ant-chrome/backend/internal/config"
)

// 保存设置时会在旁边留一份副本，原文件坏了就用它恢复。导入失败回滚时副本也要还原，
// 否则里面是没有生效的设置。

func (r *backupImportRollback) muxCaptureCopies() error {
	r.copyStates = map[string]backupImportFileState{}
	for _, path := range []string{config.CopyPath(r.configPath), config.CopyPath(r.proxiesPath)} {
		state, err := captureBackupImportFileState(path)
		if err != nil {
			return backupImportError("保存设置的副本失败", err)
		}
		r.copyStates[path] = state
	}
	return nil
}

func (r *backupImportRollback) muxRestoreCopies() error {
	var failed error
	for path, state := range r.copyStates {
		if err := restoreBackupImportFileState(path, state); err != nil {
			failed = errors.Join(failed, backupImportError("恢复设置的副本失败", err))
		}
	}
	return failed
}
