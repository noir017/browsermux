package proxy

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"ant-chrome/backend/internal/logger"
)

// 程序崩溃、被强行结束或“仅退出应用”后，连接器还开着。浏览器还在用的不能停，停了它就断网；
// 没有浏览器在用的一直占着内存和端口，要停掉。Windows 由 killResidualRuntimeProcesses 处理。
//
// 只认本程序自己启动的：命令行和启动时的写法一致，并且配置文件在本程序的目录里。

type osProcess struct {
	pid, parent int
	command     string // 各个参数用空格连起来
}

// 四种连接器的启动命令，要整个对上：用户可能正用 tail -f、less -f 看着配置文件。
// mieru 的配置路径不在命令行里，要看它的工作目录。
var (
	connectorCommand = regexp.MustCompile(`^.+ (?:run -c (.+)/[0-9a-f]+/(?:xray|singbox)-config\.json|-f (.+)/[0-9a-f]+/mihomo-config\.yaml -d .+)$`)
	mieruCommand     = regexp.MustCompile(`mieru[^/]* run$`)
	localProxyPort   = regexp.MustCompile(`--proxy-server=\S*?(?:127\.0\.0\.1|localhost|\[::1\]):(\d+)`)
)

// StopResidualConnectors 停掉以前留下的、已经没有浏览器在用的连接器。workdirs 是各个连接器存放配置的目录。
func StopResidualConnectors(workdirs []string) {
	log := logger.New("Proxy")
	processes, err := listProcesses()
	if err != nil {
		log.Warn("查找上次留下的连接器失败", logger.F("error", err.Error()))
		return
	}
	used := browserProxyPorts(processes)
	for _, item := range residualConnectors(processes, workdirs, os.Getpid(), processWorkdir) {
		ports, err := listeningPorts(item.pid)
		if err == nil && len(ports) == 0 && len(used) > 0 {
			err = errors.New("没有查到监听的端口，说不准浏览器用的是不是它")
		}
		if err != nil {
			log.Warn("查不到连接器监听的端口，先不停", logger.F("pid", item.pid), logger.F("error", err.Error()))
			continue
		}
		if slices.ContainsFunc(ports, func(port int) bool { return used[port] }) {
			continue
		}
		process, err := os.FindProcess(item.pid)
		if err == nil {
			err = process.Kill()
		}
		if err != nil {
			log.Warn("停止上次留下的连接器失败", logger.F("pid", item.pid), logger.F("error", err.Error()))
			continue
		}
		log.Info("已停止上次留下的连接器", logger.F("pid", item.pid), logger.F("ports", ports))
	}
}

// residualConnectors 找出以前留下的连接器。这次启动的不算：它们是 self 的子进程，用包装脚本时中间还隔着一层。
func residualConnectors(processes []osProcess, workdirs []string, self int, cwd func(pid int) string) []osProcess {
	found, parents := []osProcess{}, map[int]int{}
	for _, item := range processes {
		parents[item.pid] = item.parent
	}
	startedBySelf := func(pid int) bool {
		for range processes { // 最多走这么多层，免得数据不对时一直转
			if pid == self {
				return true
			}
			pid = parents[pid]
		}
		return false
	}
	for _, item := range processes {
		if startedBySelf(item.pid) {
			continue
		}
		dir := ""
		if match := connectorCommand.FindStringSubmatch(item.command); match != nil {
			dir = match[1] + match[2] // 只有一个不为空
		} else if mieruCommand.MatchString(item.command) {
			dir = filepath.Dir(cwd(item.pid))
		}
		if dir != "" && slices.ContainsFunc(workdirs, func(workdir string) bool { return sameDir(workdir, dir) }) {
			found = append(found, item)
		}
	}
	return found
}

func sameDir(a, b string) bool {
	if a == b {
		return true
	}
	realA, errA := filepath.EvalSymlinks(a)
	realB, errB := filepath.EvalSymlinks(b)
	return errA == nil && errB == nil && realA == realB
}

// browserProxyPorts 返回现在开着的浏览器正在用的本机代理端口。
func browserProxyPorts(processes []osProcess) map[int]bool {
	ports := map[int]bool{}
	for _, item := range processes {
		for _, match := range localProxyPort.FindAllStringSubmatch(item.command, -1) {
			if port, err := strconv.Atoi(match[1]); err == nil {
				ports[port] = true
			}
		}
	}
	return ports
}

// parseProcessList 解析 ps -axo pid=,ppid=,command= 的输出。
func parseProcessList(output string) []osProcess {
	processes := []osProcess{}
	for _, line := range strings.Split(output, "\n") {
		pid, rest, _ := strings.Cut(strings.TrimSpace(line), " ")
		parent, command, _ := strings.Cut(strings.TrimSpace(rest), " ")
		pidValue, pidErr := strconv.Atoi(pid)
		parentValue, parentErr := strconv.Atoi(parent)
		if pidErr == nil && parentErr == nil {
			processes = append(processes, osProcess{pidValue, parentValue, strings.TrimSpace(command)})
		}
	}
	return processes
}

// parseLsofPorts 从 lsof -Fn 的输出里取监听的端口，每行形如 n127.0.0.1:1080。
func parseLsofPorts(output string) []int {
	ports := []int{}
	for _, line := range strings.Split(output, "\n") {
		if !strings.HasPrefix(line, "n") {
			continue
		}
		if port, err := strconv.Atoi(line[strings.LastIndex(line, ":")+1:]); err == nil && !slices.Contains(ports, port) {
			ports = append(ports, port)
		}
	}
	return ports
}

// parseLsofWorkdir 从 lsof -d cwd -Fn 的输出里取工作目录。
func parseLsofWorkdir(output string) string {
	for _, line := range strings.Split(output, "\n") {
		if dir, ok := strings.CutPrefix(line, "n"); ok {
			return dir
		}
	}
	return ""
}
