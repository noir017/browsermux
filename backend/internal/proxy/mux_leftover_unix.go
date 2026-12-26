//go:build !windows

package proxy

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// 精简的容器里没有 ps 和 lsof，所以有 /proc 时直接读；macOS 没有 /proc，用自带的 ps 和 lsof。

// processesEndingWith 返回命令行以这几个参数结尾的进程。
func processesEndingWith(args string) []int {
	processes, _ := listProcesses()
	pids := []int{}
	for _, item := range processes {
		if item.pid != os.Getpid() && strings.HasSuffix(item.command, " "+args) {
			pids = append(pids, item.pid)
		}
	}
	return pids
}

func listProcesses() ([]osProcess, error) {
	files, _ := filepath.Glob("/proc/[0-9]*/cmdline")
	if len(files) == 0 {
		output, err := runTool("ps", "-axo", "pid=,ppid=,command=")
		return parseProcessList(output), err
	}
	processes := []osProcess{}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil || len(data) == 0 {
			continue
		}
		pid, _ := strconv.Atoi(filepath.Base(filepath.Dir(file)))
		command := strings.ReplaceAll(strings.TrimRight(string(data), "\x00"), "\x00", " ")
		processes = append(processes, osProcess{pid, parentPID(pid), command})
	}
	return processes, nil
}

func parentPID(pid int) int {
	status, _ := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	_, rest, _ := strings.Cut(string(status), "\nPPid:")
	line, _, _ := strings.Cut(rest, "\n")
	parent, _ := strconv.Atoi(strings.TrimSpace(line))
	return parent
}

func processWorkdir(pid int) string {
	if dir, err := os.Readlink(fmt.Sprintf("/proc/%d/cwd", pid)); err == nil {
		return dir
	}
	output, _ := runTool("lsof", "-a", "-p", strconv.Itoa(pid), "-d", "cwd", "-Fn")
	return parseLsofWorkdir(output)
}

// listeningPorts 返回进程正在监听的 TCP 端口。
func listeningPorts(pid int) ([]int, error) {
	if _, err := os.Stat("/proc/self/net/tcp"); err != nil {
		output, err := runTool("lsof", "-nP", "-a", "-p", strconv.Itoa(pid), "-iTCP", "-sTCP:LISTEN", "-Fn")
		return parseLsofPorts(output), err
	}
	fds, err := os.ReadDir(fmt.Sprintf("/proc/%d/fd", pid))
	if err != nil {
		return nil, err
	}
	sockets := map[string]bool{}
	for _, fd := range fds {
		if link, err := os.Readlink(fmt.Sprintf("/proc/%d/fd/%s", pid, fd.Name())); err == nil {
			if inode, ok := strings.CutPrefix(link, "socket:["); ok {
				sockets[strings.TrimSuffix(inode, "]")] = true
			}
		}
	}
	ports := []int{}
	for _, table := range []string{"tcp", "tcp6"} {
		data, _ := os.ReadFile(fmt.Sprintf("/proc/%d/net/%s", pid, table))
		ports = append(ports, parseListenTable(string(data), sockets)...)
	}
	return ports, nil
}

// parseListenTable 从 /proc/<pid>/net/tcp 里找出 sockets 正在监听的端口。0A 表示正在监听。
func parseListenTable(table string, sockets map[string]bool) []int {
	ports := []int{}
	for _, line := range strings.Split(table, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 10 || fields[3] != "0A" || !sockets[fields[9]] {
			continue
		}
		if port, err := strconv.ParseInt(fields[1][strings.LastIndex(fields[1], ":")+1:], 16, 32); err == nil {
			ports = append(ports, int(port))
		}
	}
	return ports
}

func runTool(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, name, args...).Output()
	return string(output), err
}
