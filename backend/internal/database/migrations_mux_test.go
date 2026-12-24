package database

import (
	"path/filepath"
	"testing"
)

func TestMuxMigrationsStayInOwnRange(t *testing.T) {
	seen := map[int]bool{}
	for _, m := range migrations {
		if seen[m.version] {
			t.Fatalf("duplicate migration version %d", m.version)
		}
		seen[m.version] = true
	}
	for _, m := range muxMigrations {
		if m.version <= muxMigrationBase {
			t.Fatalf("mux migration %d must be greater than %d", m.version, muxMigrationBase)
		}
	}
}

// 独立前的 dev 库：34 是上游 proxy_bind_error，35 是 Cloak。
func TestMigrateReleasesUpstreamVersionHeldByCloak(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "dev35.db")
	seed := seedMigrationsUpTo(t, dbPath, 34)
	for _, stmt := range []string{
		`ALTER TABLE browser_cores ADD COLUMN core_backend TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE browser_cores ADD COLUMN core_env TEXT NOT NULL DEFAULT '[]'`,
		`INSERT INTO schema_migrations (version, desc) VALUES (35, '内核表添加后端类型与环境变量字段')`,
		`INSERT INTO browser_cores (core_id, core_name, core_path, is_default, core_backend, core_env)
		 VALUES ('cloak-1', 'Cloak', '/opt/cloak', 1, 'cloak', '["CLOAKBROWSER_CACHE_DIR=/tmp/c"]')`,
	} {
		if _, err := seed.GetConn().Exec(stmt); err != nil {
			t.Fatalf("seed (%s) failed: %v", stmt, err)
		}
	}
	_ = seed.Close()

	db, info, err := OpenWithRecovery(dbPath, filepath.Join(dir, "backups"))
	if err != nil {
		t.Fatalf("OpenWithRecovery failed: %v", err)
	}
	defer db.Close()
	if info.Recovered {
		t.Fatalf("must not trigger recovery rebuild: %s", info.Reason)
	}

	applied, err := db.appliedMigrationVersions()
	if err != nil {
		t.Fatal(err)
	}
	if applied[35] || !applied[34] || !applied[10001] {
		t.Fatalf("applied versions wrong: 34=%v 35=%v 10001=%v", applied[34], applied[35], applied[10001])
	}
	var backend, env string
	if err := db.GetConn().QueryRow(`SELECT core_backend, core_env FROM browser_cores WHERE core_id='cloak-1'`).Scan(&backend, &env); err != nil {
		t.Fatal(err)
	}
	if backend != "cloak" || env != `["CLOAKBROWSER_CACHE_DIR=/tmp/c"]` {
		t.Fatalf("core row mutated: %q %q", backend, env)
	}
}
