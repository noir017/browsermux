//go:build !windows

package proxy

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// processesWithArg 返回命令行里带有参数 arg 的进程。
func processesWithArg(arg string) []int {
	pids := []int{}
	add := func(pid string, matched bool) {
		if value, err := strconv.Atoi(pid); matched && err == nil && value != os.Getpid() {
			pids = append(pids, value)
		}
	}
	// 精简的容器里没有 ps，所以有 /proc 时直接读。
	if files, _ := filepath.Glob("/proc/[0-9]*/cmdline"); len(files) > 0 {
		for _, file := range files {
			data, err := os.ReadFile(file)
			args := strings.Split(strings.TrimRight(string(data), "\x00"), "\x00")
			add(filepath.Base(filepath.Dir(file)), err == nil && slices.Contains(args, arg))
		}
		return pids
	}
	output, err := exec.Command("ps", "-axo", "pid=,command=").Output()
	if err != nil {
		return nil
	}
	for _, line := range strings.Split(string(output), "\n") {
		pid, command, _ := strings.Cut(strings.TrimSpace(line), " ")
		add(pid, strings.HasSuffix(command, " "+arg))
	}
	return pids
}
