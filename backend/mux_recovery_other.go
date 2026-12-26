//go:build !windows

package backend

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func muxListBrowserProcessesOS() ([]browserUserDataProcess, error) {
	output, err := muxProcessList()
	if err != nil {
		return nil, err
	}
	var processes []browserUserDataProcess
	for _, line := range strings.Split(output, "\n") {
		if !strings.Contains(line, "--user-data-dir") || isBrowserChildProcessCommandLine(line) {
			continue
		}
		if pid, commandLine, ok := parseProcessListLine(line); ok {
			processes = append(processes, browserUserDataProcess{PID: pid, CommandLine: commandLine})
		}
	}
	return processes, nil
}

// muxProcessList 每行一个进程：编号和命令行。精简的容器里没有 ps，所以有 /proc 时直接读。
func muxProcessList() (string, error) {
	if files, _ := filepath.Glob("/proc/[0-9]*/cmdline"); len(files) > 0 {
		var list strings.Builder
		for _, file := range files {
			if data, err := os.ReadFile(file); err == nil && len(data) > 0 {
				command := strings.NewReplacer("\x00", " ", "\n", " ").Replace(strings.TrimRight(string(data), "\x00"))
				fmt.Fprintf(&list, "%s %s\n", filepath.Base(filepath.Dir(file)), command)
			}
		}
		return list.String(), nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, "ps", "-axo", "pid=,command=").Output()
	if ctx.Err() == context.DeadlineExceeded {
		return "", fmt.Errorf("查询浏览器进程超时")
	}
	if err != nil {
		return "", fmt.Errorf("查询浏览器进程失败: %w", err)
	}
	return string(output), nil
}
