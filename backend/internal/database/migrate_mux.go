package database

import (
	"database/sql"
	"fmt"
	"strings"
)

// 按“已记录的版本集合”执行迁移所需的函数，由 sqlite.go 的 Migrate 调用。

type sqlQuerier interface {
	Query(query string, args ...any) (*sql.Rows, error)
}

// parseAddColumnStmt 解析形如 ALTER TABLE <table> ADD COLUMN <col> ... 的语句。
func parseAddColumnStmt(stmt string) (tableName, colName string, ok bool) {
	trimmed := strings.TrimSpace(strings.TrimRight(strings.TrimSpace(stmt), ";"))
	matches := alterAddColumnPattern.FindStringSubmatch(trimmed)
	if matches == nil {
		return "", "", false
	}
	return matches[1], matches[2], true
}

// tableColumns 通过 PRAGMA table_info 返回指定表的列名集合（小写）；表不存在时返回空集合。
func tableColumns(q sqlQuerier, tableName string) (map[string]bool, error) {
	rows, err := q.Query(fmt.Sprintf(`PRAGMA table_info(%q)`, tableName))
	if err != nil {
		return nil, fmt.Errorf("读取表 %s 列结构失败: %w", tableName, err)
	}
	defer rows.Close()

	cols := make(map[string]bool)
	for rows.Next() {
		var (
			cid, notNull, pk int
			name, colType    string
			dfltValue        any
		)
		if err := rows.Scan(&cid, &name, &colType, &notNull, &dfltValue, &pk); err != nil {
			return nil, fmt.Errorf("解析表 %s 列结构失败: %w", tableName, err)
		}
		cols[strings.ToLower(name)] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历表 %s 列结构失败: %w", tableName, err)
	}
	return cols, nil
}

// ensureMigrationColumns 检查已记录迁移中声明的 ADD COLUMN 是否都已存在，缺则补齐。
// 若所有列均已存在则直接返回，不开启写事务。
func (db *DB) ensureMigrationColumns(m migration) error {
	var missing []string
	colsByTable := make(map[string]map[string]bool)

	for _, stmt := range m.stmts {
		tableName, colName, ok := parseAddColumnStmt(stmt)
		if !ok {
			continue
		}
		cols, cached := colsByTable[tableName]
		if !cached {
			var err error
			cols, err = tableColumns(db.conn, tableName)
			if err != nil {
				return err
			}
			colsByTable[tableName] = cols
		}
		// 表不存在时不强行 ALTER（应由建表迁移或启动期 Reconcile 处理）。
		if len(cols) == 0 {
			continue
		}
		if cols[strings.ToLower(colName)] {
			continue
		}
		missing = append(missing, stmt)
		cols[strings.ToLower(colName)] = true
	}

	if len(missing) == 0 {
		return nil
	}

	tx, err := db.conn.Begin()
	if err != nil {
		return fmt.Errorf("开启补列事务失败: %w", err)
	}
	defer tx.Rollback()

	for _, stmt := range missing {
		if _, err := tx.Exec(stmt); err != nil {
			if isColumnExistsError(err) {
				continue
			}
			return fmt.Errorf("补齐缺失列失败 [%s]: %w", truncate(stmt, 60), err)
		}
	}
	return tx.Commit()
}

// appliedMigrationVersions 返回 schema_migrations 中已记录的全部版本号。
func (db *DB) appliedMigrationVersions() (map[int]bool, error) {
	rows, err := db.conn.Query(`SELECT version FROM schema_migrations`)
	if err != nil {
		return nil, fmt.Errorf("查询已执行的 schema 版本失败: %w", err)
	}
	defer rows.Close()

	applied := make(map[int]bool)
	for rows.Next() {
		var version int
		if err := rows.Scan(&version); err != nil {
			return nil, fmt.Errorf("读取 schema 版本失败: %w", err)
		}
		applied[version] = true
	}
	return applied, rows.Err()
}
