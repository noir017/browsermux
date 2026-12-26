//go:build !windows

package backend

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"ant-chrome/mux/kernel/kerneltest"
	"ant-chrome/mux/proxytest"
)

const checkHelperRoot = "BROWSERMUX_TEST_CHECK_ROOT"

// 由下面的测试当作子进程启动：检测到一半时被强行结束。
func TestMuxKernelCheckHelper(t *testing.T) {
	root := os.Getenv(checkHelperRoot)
	if root == "" {
		t.Skip("只作为子进程运行")
	}
	app, _ := newKernelTestApp(t, "chromium", filepath.Join(root, "chrome", "k"))
	_, _ = app.BrowserCoreCheck("k")
}

func browsersUnder(t *testing.T, dir string) []int {
	t.Helper()
	processes, err := muxListBrowserProcesses()
	if err != nil {
		t.Fatal(err)
	}
	pids := []int{}
	for _, process := range processes {
		if strings.Contains(process.CommandLine, "--user-data-dir="+dir) {
			pids = append(pids, process.PID)
		}
	}
	return pids
}

// 检测内核时程序被强行结束，留下的浏览器下次启动时关掉；用户的浏览器和别的程序的检测都不能碰。
func TestMuxKilledKernelCheckIsCleanedUp(t *testing.T) {
	root, temp := t.TempDir(), t.TempDir()
	t.Setenv("TMPDIR", temp)
	kerneltest.Install(t, filepath.Join(root, "chrome", "k"), "chrome", false)

	helper := exec.Command(os.Args[0], "-test.run=^TestMuxKernelCheckHelper$")
	helper.Env = append(os.Environ(), checkHelperRoot+"="+root)
	if err := helper.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, pid := range browsersUnder(t, temp) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})
	proxytest.Eventually(t, "两个检测用的浏览器都启动", func() bool { return len(browsersUnder(t, temp)) == 2 })
	_ = helper.Process.Kill()
	_ = helper.Wait()
	leftover := browsersUnder(t, temp)
	if len(leftover) != 2 {
		t.Fatalf("应当留下两个浏览器，实际 %v", leftover)
	}

	otherCheck := filepath.Join(temp, "browsermux-check-0123456789ab-1")
	commandLineTool := filepath.Join(temp, "browsermux-check-42")
	for _, dir := range []string{otherCheck, commandLineTool} {
		if err := os.MkdirAll(filepath.Join(dir, "main"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	app, _ := newKernelTestApp(t, "chromium", filepath.Join(root, "chrome", "k"))
	mine, err := filepath.Glob(filepath.Join(temp, "browsermux-check-"+app.muxCheckOwner()+"-*"))
	if err != nil || len(mine) != 1 {
		t.Fatalf("应当留下一个检测目录: %v, %v", mine, err)
	}
	strangers := []int{
		startOrphan(t, idleProcess("chrome", "--user-data-dir="+filepath.Join(root, "daily"), "--remote-debugging-port=9222")),
		startOrphan(t, idleProcess("chrome", "--user-data-dir="+filepath.Join(otherCheck, "main"), "--headless=new")),
		startOrphan(t, idleProcess("chrome", "--user-data-dir="+filepath.Join(commandLineTool, "main"), "--headless=new")),
		startOrphan(t, idleProcess("chrome", "--user-data-dir="+mine[0]+"0/main")), // 名字只多一位的另一个目录
		startOrphan(t, idleProcess("editor", filepath.Join(mine[0], "main", "Local State"))),
	}

	app.muxStopLeftoverChecks()
	for _, pid := range leftover {
		proxytest.Eventually(t, "留下的浏览器关掉", func() bool { return processGone(pid) })
	}
	if _, err := os.Stat(mine[0]); !os.IsNotExist(err) {
		t.Fatalf("检测目录应当删掉: %v", err)
	}
	for index, pid := range strangers {
		if processGone(pid) {
			t.Errorf("关掉了不是自己起的程序（第 %d 个）", index+1)
		}
	}
	for _, dir := range []string{otherCheck, commandLineTool} {
		if _, err := os.Stat(dir); err != nil {
			t.Errorf("删掉了别的检测目录: %v", err)
		}
	}
}

// 查不到进程时不能只删目录：目录没了，下次就认不出留下的浏览器了。
func TestMuxLeftoverCheckKeptWhenProcessesUnknown(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	app := NewApp(t.TempDir())
	dir := filepath.Join(os.TempDir(), "browsermux-check-"+app.muxCheckOwner()+"-1")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	original := muxListBrowserProcesses
	t.Cleanup(func() { muxListBrowserProcesses = original })
	muxListBrowserProcesses = func() ([]browserUserDataProcess, error) { return nil, os.ErrPermission }
	app.muxStopLeftoverChecks()
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("应当留着目录: %v", err)
	}
	muxListBrowserProcesses = func() ([]browserUserDataProcess, error) { return nil, nil }
	app.muxStopLeftoverChecks()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("没有浏览器在用时应当删掉: %v", err)
	}
}
