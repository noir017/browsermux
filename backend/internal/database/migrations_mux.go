package database

import "fmt"

// BrowserMux 自己的迁移，编号从 10001 起，与上游 Ant Browser 的编号互不占用。
// 新增本项目独有的表结构时在这里追加；上游的迁移只随合并进入 sqlite.go。

const (
	muxMigrationBase = 10000
	// cloakCoreMigrationDesc 用来认出旧库里占用上游编号的同一条迁移，不能改动。
	cloakCoreMigrationDesc = "内核表添加后端类型与环境变量字段"
)

var muxMigrations = []migration{
	{
		version: 10001,
		desc:    cloakCoreMigrationDesc,
		stmts: []string{
			`ALTER TABLE browser_cores ADD COLUMN core_backend TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE browser_cores ADD COLUMN core_env TEXT NOT NULL DEFAULT '[]'`,
		},
	},
	{
		version: 10002,
		desc:    "原生模式实例",
		stmts: []string{
			`CREATE TABLE IF NOT EXISTS mux_native_profiles (
				profile_id    TEXT PRIMARY KEY,
				browser       TEXT NOT NULL,
				user_dir      TEXT NOT NULL,
				allow_control INTEGER NOT NULL DEFAULT 0
			)`,
		},
	},
	{
		version: 10003,
		desc:    "原生模式实例上一次的运行标记",
		stmts:   []string{`ALTER TABLE mux_native_profiles ADD COLUMN last_run TEXT NOT NULL DEFAULT ''`},
	},
}

func init() {
	migrations = append(migrations, muxMigrations...)
}

// releaseUpstreamMigrationVersions 归还独立前占用的上游编号。
//
// Cloak 迁移曾先后以 33、34、35 号落地。删掉这些旧记录后，上游同编号的迁移会正常执行；
// Cloak 迁移以 10001 重新登记，列已存在时会跳过，数据不受影响。
func (db *DB) releaseUpstreamMigrationVersions() error {
	if _, err := db.conn.Exec(
		`DELETE FROM schema_migrations WHERE version < ? AND desc = ?`,
		muxMigrationBase, cloakCoreMigrationDesc,
	); err != nil {
		return fmt.Errorf("归还上游迁移编号失败: %w", err)
	}
	return nil
}
