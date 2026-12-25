package database

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"modernc.org/sqlite"
)

const (
	databaseStampLayout  = "20060102-150405"
	databaseParkedSuffix = ".broken-"
)

// databaseFileSuffixes 是一个库的全部文件，按改名的先后排列：主文件最后动。
// 中途断电时，主文件还在就会重新走一遍修复；反过来，主文件先走，下次启动会当成全新安装，把剩下的 -wal 删掉。
var databaseFileSuffixes = []string{"-wal", "-shm", ""}

// isDatabaseCorruptError 只认 SQLite 明确报告的损坏。只有这时才能换成空库：没权限、磁盘满时库是好的。
//
// 没有再用 PRAGMA quick_check 判断：它把非空列里有空值也算作不通过，数据其实都能读，换成空库反而丢数据。
func isDatabaseCorruptError(err error) bool {
	var sqliteErr *sqlite.Error
	if !errors.As(err, &sqliteErr) {
		return false
	}
	code := sqliteErr.Code() & 0xff // 低 8 位是主错误码
	return code == 11 || code == 26 // SQLITE_CORRUPT、SQLITE_NOTADB
}

// checkDatabaseWritable 在打开之前确认已有的库文件能写。
// 不能写时不要让 SQLite 打开：它会留下同样只读的 -wal、-shm，用户改回主文件的权限后仍然打不开。
func checkDatabaseWritable(dbPath string) error {
	for _, suffix := range databaseFileSuffixes {
		file, err := os.OpenFile(dbPath+suffix, os.O_RDWR, 0)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		_ = file.Close()
	}
	return nil
}

func databaseUnusableError(dbPath string, err error) error {
	return fmt.Errorf("数据库暂时不能用，原文件没有改动。请检查 %s 和所在目录的读写权限、磁盘剩余空间，然后重新启动: %w", dbPath, err)
}

// moveDatabaseFiles 把库的全部文件一起改名，任何一个失败就全部放回去。
func moveDatabaseFiles(from, to string) error {
	moved := []string{}
	for _, suffix := range databaseFileSuffixes {
		err := renameWithRetry(from+suffix, to+suffix)
		if suffix != "" && errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			for _, done := range moved {
				err = errors.Join(err, os.Rename(to+done, from+done))
			}
			return err
		}
		moved = append(moved, suffix)
	}
	return nil
}

// renameWithRetry 稍等再试几次：Windows 上连接关闭后，文件可能还会被占用一小会儿。
func renameWithRetry(from, to string) error {
	var err error
	for attempt := 0; attempt < 5; attempt++ {
		if err = os.Rename(from, to); err == nil || errors.Is(err, fs.ErrNotExist) {
			return err
		}
		time.Sleep(100 * time.Millisecond)
	}
	return err
}

// putBackDatabaseFiles 在新库没有建成时删掉它，把原库放回来，下次启动可以重新修复。
func putBackDatabaseFiles(dbPath, parked string) error {
	for _, suffix := range databaseFileSuffixes {
		if err := os.Remove(dbPath + suffix); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return moveDatabaseFiles(parked, dbPath)
}

// ReplacedDatabase 是被移走的原库。
type ReplacedDatabase struct {
	Path string
	At   time.Time
}

// Replaced 查当前库是不是重建出来的，是的话返回最近一次移走的原库。
// 按建库时间判断，重启之后也查得到；用户把原来的库换回来以后就不再返回。
func (db *DB) Replaced(dbPath string) (ReplacedDatabase, bool) {
	entries, err := os.ReadDir(filepath.Dir(dbPath))
	if err != nil {
		return ReplacedDatabase{}, false
	}
	latest := ReplacedDatabase{}
	prefix := filepath.Base(dbPath) + databaseParkedSuffix
	for _, entry := range entries {
		stamp, ok := strings.CutPrefix(entry.Name(), prefix)
		if !ok {
			continue
		}
		at, err := time.ParseInLocation(databaseStampLayout, stamp, time.Local)
		if err != nil || !at.After(latest.At) { // -wal、-shm 解析不了，会跳过
			continue
		}
		latest = ReplacedDatabase{Path: filepath.Join(filepath.Dir(dbPath), entry.Name()), At: at}
	}
	if latest.Path == "" {
		return ReplacedDatabase{}, false
	}
	var created int64
	if err := db.conn.QueryRow(`SELECT CAST(strftime('%s', MIN(applied_at)) AS INTEGER) FROM schema_migrations`).Scan(&created); err != nil {
		return ReplacedDatabase{}, false
	}
	return latest, created >= latest.At.Unix()
}

const reconcileBackupKeep = 5

var backupNamePattern = regexp.MustCompile(`^(app-.+?)-\d{8}-\d{6}.*\.db$`)

// pruneBackups 轮换删除旧备份：每种各保留最近 reconcileBackupKeep 份，刚做好的 created 一定不删。
// 不能混在一起排：文件名以种类开头，坏库的备份总排在最前面，会刚做好就被删掉。
func pruneBackups(backupDir string, created string) {
	entries, err := os.ReadDir(backupDir)
	if err != nil {
		return
	}
	kinds := map[string][]string{}
	for _, entry := range entries {
		if match := backupNamePattern.FindStringSubmatch(entry.Name()); match != nil && !entry.IsDir() {
			kinds[match[1]] = append(kinds[match[1]], entry.Name())
		}
	}
	for _, files := range kinds {
		slices.Sort(files) // 同一种备份的文件名按时间排列
		excess := len(files) - reconcileBackupKeep
		for _, name := range files {
			if excess <= 0 {
				break
			}
			if name == filepath.Base(created) {
				continue
			}
			for _, suffix := range databaseFileSuffixes {
				_ = os.Remove(filepath.Join(backupDir, name+suffix))
			}
			excess--
		}
	}
}
