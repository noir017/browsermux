package backend

import (
	"database/sql"
	"fmt"
	"strings"
)

// 合并导入备份时，处理上游不认识的数据，并说明哪些实例没有真正回来。

// muxMapNativeProfiles 把备份里的原生实例对应到本机已有的：同一个浏览器用户只能有一个实例。
func muxMapNativeProfiles(tx *sql.Tx, mappings *backupImportReferenceMappings) error {
	exists, err := backupSrcTableExists(tx, "mux_native_profiles")
	if err != nil || !exists {
		return err
	}
	rows, err := tx.Query(`
		SELECT s.profile_id, t.profile_id FROM src.mux_native_profiles s
		JOIN main.mux_native_profiles t ON t.browser = s.browser AND t.user_dir = s.user_dir
		JOIN main.browser_profiles p ON p.profile_id = t.profile_id`)
	if err != nil {
		return fmt.Errorf("对应原生模式实例失败: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var source, target string
		if err := rows.Scan(&source, &target); err != nil {
			return err
		}
		if mappings.Profiles[backupImportIDKey(source)].Imported {
			backupImportSetMapping(mappings.Profiles, source, target, false)
		}
	}
	return rows.Err()
}

// muxMergeBackup 在实例合并之后执行，和其他数据在同一个事务里。
func muxMergeBackup(tx *sql.Tx, stats *backupMergeStats) error {
	exists, err := backupSrcTableExists(tx, "mux_native_profiles")
	if err != nil {
		return err
	}
	if exists {
		// 允许控制要在每台电脑上重新确认，运行标记也只对原来的电脑有意义，都不带过来。
		// 用 REPLACE：实例彻底删除后，原来的设置还留在表里。
		if _, err := tx.Exec(`
			INSERT OR REPLACE INTO main.mux_native_profiles (profile_id, browser, user_dir, allow_control)
			SELECT m.target_id, s.browser, s.user_dir, 0 FROM src.mux_native_profiles s
			JOIN temp.backup_import_profile_map m ON m.source_id = lower(trim(s.profile_id)) AND m.imported = 1`); err != nil {
			return fmt.Errorf("导入原生模式实例失败: %w", err)
		}
	}
	return muxNoteTrashedProfiles(tx, stats)
}

// muxNoteTrashedProfiles 点名备份里有、本机却在回收站的实例：它们算作已存在，不会重新导入，过几天还会被彻底删除。
func muxNoteTrashedProfiles(tx *sql.Tx, stats *backupMergeStats) error {
	exists, err := backupSrcTableExists(tx, "browser_profiles")
	if err != nil || !exists {
		return err
	}
	sourceDeleted, err := backupSourceColumnExpression(tx, "browser_profiles", "s", "deleted_at", "''")
	if err != nil {
		return err
	}
	rows, err := tx.Query(`
		SELECT DISTINCT t.profile_name FROM src.browser_profiles s
		JOIN temp.backup_import_profile_map m ON m.source_id = lower(trim(s.profile_id)) AND m.imported = 0
		JOIN main.browser_profiles t ON t.profile_id = m.target_id
		WHERE COALESCE(t.deleted_at, '') <> '' AND ` + sourceDeleted + ` = '' ORDER BY t.profile_name`)
	if err != nil {
		return fmt.Errorf("查找回收站里的实例失败: %w", err)
	}
	defer rows.Close()
	names := []string{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return err
		}
		names = append(names, name)
	}
	if err := rows.Err(); err != nil || len(names) == 0 {
		return err
	}
	stats.Notes = append(stats.Notes, fmt.Sprintf(
		"这些实例在回收站里，没有重复导入：%s。需要的话到回收站恢复，否则移入回收站满 3 天后会被彻底删除。", strings.Join(names, "、")))
	return nil
}

// muxNotify 弹窗说明一次操作里需要用户留意的事。
func (a *App) muxNotify(title string, notes []string) {
	if len(notes) > 0 {
		a.emitRuntimeEvent("mux:notes", map[string]any{"title": title, "notes": notes})
	}
}
