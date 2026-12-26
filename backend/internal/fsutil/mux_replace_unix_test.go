//go:build !windows

package fsutil

import (
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// 磁盘写不进时原来的内容不变。限制子进程能写的文件大小来模拟，写入会返回错误。
func TestReplaceFileKeepsOldContentWhenDiskIsFull(t *testing.T) {
	const env = "MUX_TEST_FULL_DISK_FILE"
	if path := os.Getenv(env); path != "" {
		signal.Ignore(syscall.SIGXFSZ)
		if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: 1024, Max: 1024}); err != nil {
			t.Fatal(err)
		}
		err := ReplaceFile(path, []byte(strings.Repeat("新", 1000)), 0)
		if err == nil {
			t.Fatal("写不进应该报错")
		}
		t.Logf("报错内容: %v", err)
		return
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "file")
	if err := os.WriteFile(path, []byte("原来的内容"), 0o644); err != nil {
		t.Fatal(err)
	}
	command := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$", "-test.v")
	command.Env = append(os.Environ(), env+"="+path)
	if output, err := command.CombinedOutput(); err != nil || !strings.Contains(string(output), "报错内容") {
		t.Errorf("子进程: %v\n%s", err, output)
	}
	if got := readString(t, path); got != "原来的内容" {
		t.Errorf("原来的内容没了，剩下 %d 字节", len(got))
	}
	assertNoTemp(t, dir)
}
