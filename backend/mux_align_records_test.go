package backend

import (
	"path/filepath"
	"sync"
	"testing"

	"ant-chrome/backend/internal/config"
)

// 写对齐记录和保存配置同时进行：以前没有加锁，保存时遍历 map 可能让整个程序崩溃。
func TestMuxAlignRecordsAreLocked(t *testing.T) {
	root := t.TempDir()
	app := NewApp(root)
	app.config = config.DefaultConfig()
	var wg sync.WaitGroup
	for worker := 0; worker < 4; worker++ {
		wg.Add(3)
		id := string(rune('a' + worker))
		go func() {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				app.appendSourceAlignRecord(id, config.SourceAlignRecord{At: "now", Added: i})
			}
		}()
		go func() {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				_ = app.config.Save(filepath.Join(root, "config.yaml"))
			}
		}()
		go func() {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				_ = app.BrowserProxyAlignRecords(id)
			}
		}()
	}
	wg.Wait()
	if records := app.BrowserProxyAlignRecords("a"); len(records) != maxSourceAlignRecords || records[0].Added != 19 {
		t.Fatalf("应当保留最近 %d 条: %+v", maxSourceAlignRecords, records)
	}
}
