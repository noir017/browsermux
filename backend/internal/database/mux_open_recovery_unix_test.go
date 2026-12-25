//go:build !windows

package database

import (
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

const muxFullDiskEnv = "MUX_TEST_FULL_DISK_DB"

// 磁盘写不进：报错退出，原库留在原处。限制子进程能写的文件大小来模拟，写入会返回错误。
func TestOpenWithRecoveryKeepsDatabaseWhenDiskIsFull(t *testing.T) {
	if dbPath := os.Getenv(muxFullDiskEnv); dbPath != "" {
		signal.Ignore(syscall.SIGXFSZ)
		if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: 1024, Max: 1024}); err != nil {
			t.Fatal(err)
		}
		db, info, err := OpenWithRecovery(dbPath, filepath.Join(filepath.Dir(dbPath), "db-backups"))
		if db != nil {
			_ = db.Close()
		}
		if err == nil || info.Recovered {
			t.Fatalf("写不进应该报错: %+v", info)
		}
		t.Logf("报错内容: %v", err)
		return
	}

	dir := t.TempDir()
	dbPath := filepath.Join(dir, "app.db")
	newMuxDatabase(t, dbPath, true)
	before := readMuxFile(t, dbPath)

	command := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$", "-test.v")
	command.Env = append(os.Environ(), muxFullDiskEnv+"="+dbPath)
	output, err := command.CombinedOutput()
	if err != nil || !strings.Contains(string(output), "报错内容") {
		t.Errorf("子进程: %v\n%s", err, output)
	}
	assertMuxUntouched(t, dbPath, before)

	// 腾出空间后照常升级，数据都在。
	db, info, err := OpenWithRecovery(dbPath, filepath.Join(dir, "db-backups"))
	if err != nil || info.Recovered {
		t.Fatalf("能写之后应该正常打开: %+v %v", info, err)
	}
	_ = db.Close()
	if count := countMuxProfiles(t, dbPath); count != 7 {
		t.Errorf("实例剩下 %d 个，应为 7", count)
	}
}
