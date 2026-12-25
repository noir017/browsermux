package backend

import (
	"os"
	"path/filepath"
	"testing"

	"ant-chrome/backend/internal/config"
)

func TestDatabaseReplacedNotice(t *testing.T) {
	root := t.TempDir()
	dbPath := filepath.Join(root, "data", "app.db")
	writeMuxTestFile(t, dbPath, "这不是数据库，内容已经损坏")

	app := NewApp(root)
	app.config = config.DefaultConfig()
	if notice := app.DatabaseReplacedNotice(); notice.Path != "" {
		t.Errorf("还没启动完，不应该有结果: %+v", notice)
	}
	db, _, err := app.startupInitDatabase(app.config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	app.db = db
	app.startupReady.Store(true)

	notice := app.DatabaseReplacedNotice()
	if notice.Current != dbPath || notice.ReplacedAt == "" {
		t.Errorf("提示内容不对: %+v", notice)
	}
	if data, err := os.ReadFile(notice.Path); err != nil || string(data) != "这不是数据库，内容已经损坏" {
		t.Errorf("提示里的位置找不到原来的库: %v", err)
	}
}
