//go:build !windows

package backend

import (
	"context"
	"fmt"
	"os/exec"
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

func muxProcessList() (string, error) {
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
