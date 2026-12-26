package database

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func insertMuxProfiles(t *testing.T, db *DB, from, count int) {
	t.Helper()
	for i := from; i < from+count; i++ {
		if _, err := db.GetConn().Exec(`
			INSERT INTO browser_profiles
				(profile_id, profile_name, user_data_dir, core_id, fingerprint_args, proxy_id, proxy_config, launch_args, tags, keywords, created_at, updated_at)
			VALUES (?, '实例', '', '', '[]', '', '', '[]', '[]', '[]', datetime('now'), datetime('now'))`, fmt.Sprint("p", i)); err != nil {
			t.Fatal(err)
		}
	}
}

func countMuxProfiles(t *testing.T, dbPath string) int {
	t.Helper()
	db, err := NewDB(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	count := 0
	if err := db.GetConn().QueryRow(`SELECT COUNT(*) FROM browser_profiles`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

// newMuxDatabase 建一个有 7 个实例、已经正常关闭的库。pending 表示还有一条迁移没执行，相当于升级后第一次启动。
func newMuxDatabase(t *testing.T, dbPath string, pending bool) {
	t.Helper()
	db, err := NewDB(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	insertMuxProfiles(t, db, 0, 7)
	if pending {
		if _, err := db.GetConn().Exec(`DELETE FROM schema_migrations WHERE version = 10002`); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}

// assertMuxUntouched 确认原库一个字节没变，旁边也没有多出 .broken-*。
func assertMuxUntouched(t *testing.T, dbPath string, before []byte) {
	t.Helper()
	after, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatalf("原库不见了: %v", err)
	}
	if !bytes.Equal(before, after) {
		t.Error("原库的内容变了")
	}
	if parked, _ := filepath.Glob(dbPath + ".broken-*"); len(parked) > 0 {
		t.Errorf("原库没坏，却被移走了: %v", parked)
	}
}

func readMuxFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// 库是好的，只是当前没有写权限（比如用 sudo 跑过一次）：报错退出，不能换成空库。
func TestOpenWithRecoveryKeepsReadOnlyDatabase(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 不受文件权限限制")
	}
	for _, pending := range []bool{false, true} {
		t.Run(fmt.Sprintf("有待执行的迁移=%v", pending), func(t *testing.T) {
			dir := t.TempDir()
			dbPath := filepath.Join(dir, "app.db")
			newMuxDatabase(t, dbPath, pending)
			before := readMuxFile(t, dbPath)
			if err := os.Chmod(dbPath, 0o444); err != nil {
				t.Fatal(err)
			}

			db, info, err := OpenWithRecovery(dbPath, filepath.Join(dir, "db-backups"))
			if db != nil {
				_ = db.Close()
			}
			if err == nil || info.Recovered {
				t.Errorf("应该报错，不能重建: %+v", info)
			} else if !strings.Contains(err.Error(), dbPath) || !strings.Contains(err.Error(), "权限") {
				t.Errorf("要说清是哪个文件、该怎么办: %v", err)
			}
			assertMuxUntouched(t, dbPath, before)

			if err := os.Chmod(dbPath, 0o644); err != nil {
				t.Fatal(err)
			}
			db, info, err = OpenWithRecovery(dbPath, filepath.Join(dir, "db-backups"))
			if err != nil || info.Recovered {
				t.Fatalf("恢复权限后应该能正常打开: %+v %v", info, err)
			}
			_ = db.Close()
			if count := countMuxProfiles(t, dbPath); count != 7 {
				t.Errorf("实例剩下 %d 个，应为 7", count)
			}
		})
	}
}

// 文件头损坏时才重建。留下的现场要能读出全部数据，包括强行结束后还没合并进主文件的部分。
func TestOpenWithRecoveryKeepsEverythingOfCorruptDatabase(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "source.db")
	newMuxDatabase(t, source, false)
	live, err := NewDB(source)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	insertMuxProfiles(t, live, 7, 4)

	dbPath := filepath.Join(dir, "work", "app.db")
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		t.Fatal(err)
	}
	main, wal := readMuxFile(t, source), readMuxFile(t, source+"-wal")
	header := append([]byte{}, main[:100]...)
	copy(main, make([]byte, 100))
	for path, data := range map[string][]byte{dbPath: main, dbPath + "-wal": wal} {
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	db, info, err := OpenWithRecovery(dbPath, filepath.Join(dir, "db-backups"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if !info.Recovered {
		t.Fatalf("损坏的库应该重建: %+v", info)
	}
	for name, kept := range map[string]string{"现场": info.BrokenParkedPath, "备份": info.BrokenBackupPath} {
		data := readMuxFile(t, kept)
		copy(data, header)
		if err := os.WriteFile(kept, data, 0o644); err != nil {
			t.Fatal(err)
		}
		if count := countMuxProfiles(t, kept); count != 11 {
			t.Errorf("%s里读出 %d 个实例，应为 11", name, count)
		}
	}
}

// 移走时 -wal、-shm 要跟着走：里面可能有还没合并的数据，删掉就没了。
func TestParkDatabaseFilesKeepsWAL(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "app.db")
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := os.WriteFile(dbPath+suffix, []byte("内容"+suffix), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	parked, err := parkDatabaseFiles(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if data, err := os.ReadFile(parked + suffix); err != nil || string(data) != "内容"+suffix {
			t.Errorf("%s 没有留下: %v", suffix, err)
		}
		if _, err := os.Stat(dbPath + suffix); !os.IsNotExist(err) {
			t.Errorf("%s 还在原处，新库会误用", suffix)
		}
	}
}

func writeMuxCorruptDatabase(t *testing.T, dbPath string) []byte {
	t.Helper()
	data := bytes.Repeat([]byte("坏掉的内容"), 500)
	if err := os.WriteFile(dbPath, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return data
}

// 备份没有做成，就不能动原库。
func TestOpenWithRecoveryNeedsBackupFirst(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "app.db")
	before := writeMuxCorruptDatabase(t, dbPath)
	backupDir := filepath.Join(dir, "db-backups")
	if err := os.WriteFile(backupDir, []byte("占住名字，建不了目录"), 0o644); err != nil {
		t.Fatal(err)
	}
	db, info, err := OpenWithRecovery(dbPath, backupDir)
	if db != nil {
		_ = db.Close()
	}
	if err == nil || info.Recovered {
		t.Errorf("备份失败应该报错: %+v", info)
	}
	assertMuxUntouched(t, dbPath, before)
}

// 移走之后新库没有建成，要把原库放回来；否则下次启动会当成全新安装，得到空库还没有任何提示。
func TestOpenWithRecoveryPutsBackWhenRebuildFails(t *testing.T) {
	old := migrations
	t.Cleanup(func() { migrations = old })
	migrations = append(append([]migration{}, old...), migration{version: 99999, desc: "必定失败", stmts: []string{`这不是 SQL`}})

	dir := t.TempDir()
	dbPath := filepath.Join(dir, "app.db")
	before := writeMuxCorruptDatabase(t, dbPath)
	db, info, err := OpenWithRecovery(dbPath, filepath.Join(dir, "db-backups"))
	if db != nil {
		_ = db.Close()
	}
	if err == nil || info.Recovered {
		t.Errorf("新库建不成应该报错: %+v", info)
	}
	assertMuxUntouched(t, dbPath, before)
}

// 每种备份各留 5 份，刚做好的不能被删：以前按文件名混在一起排，坏库备份总排最前，做好就删。
func TestPruneBackupsKeepsEachKind(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "app.db")
	backupDir := filepath.Join(dir, "db-backups")
	for i := 0; i < 5; i++ {
		for _, kind := range []string{"app-pre-reconcile", "app-pre-migrate"} {
			if err := writeBackupFile(filepath.Join(backupDir, fmt.Sprintf("%s-20300101-00000%d.db", kind, i))); err != nil {
				t.Fatal(err)
			}
		}
	}
	writeMuxCorruptDatabase(t, dbPath)
	db, info, err := OpenWithRecovery(dbPath, backupDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(info.BrokenBackupPath); err != nil {
		t.Errorf("刚做好的坏库备份被删了: %v", err)
	}
	// 时间戳比已有的都早（比如系统时间调回来了），也不能删刚做好的。
	path, err := db.BackupTo(backupDir, "app-pre-migrate")
	if err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	if _, err := os.Stat(path); err != nil {
		t.Errorf("刚做好的升级备份被删了: %v", err)
	}
	for kind, want := range map[string]int{"app-pre-reconcile": 5, "app-pre-migrate": 5, "app-db-broken": 1} {
		if files, _ := filepath.Glob(filepath.Join(backupDir, kind+"-*.db")); len(files) != want {
			t.Errorf("%s 剩 %d 份，应为 %d", kind, len(files), want)
		}
	}
}

// 换成新库之后要一直查得到，直到用户把原来的库换回来。
func TestReplacedDatabase(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "app.db")
	open := func() *DB {
		db, _, err := OpenWithRecovery(dbPath, filepath.Join(dir, "db-backups"))
		if err != nil {
			t.Fatal(err)
		}
		return db
	}
	db := open()
	if replaced, ok := db.Replaced(dbPath); ok {
		t.Errorf("全新安装不应该提示: %+v", replaced)
	}
	_ = db.Close()

	// 以前建的库，旁边又有更晚移走的坏库，说明用户已经换回来了。
	later := dbPath + ".broken-" + time.Now().Add(time.Hour).Format("20060102-150405")
	writeMuxCorruptDatabase(t, later)
	db = open()
	if replaced, ok := db.Replaced(dbPath); ok {
		t.Errorf("当前库更早，不应该提示: %+v", replaced)
	}
	_ = db.Close()
	if err := os.Remove(later); err != nil {
		t.Fatal(err)
	}

	writeMuxCorruptDatabase(t, dbPath)
	for i := 0; i < 2; i++ { // 重启之后还要查得到
		db = open()
		replaced, ok := db.Replaced(dbPath)
		if !ok || !strings.HasPrefix(replaced.Path, dbPath+".broken-") || time.Since(replaced.At) > time.Minute {
			t.Errorf("第 %d 次启动没有查到被换掉的库: %+v", i+1, replaced)
		}
		_ = db.Close()
	}
}
