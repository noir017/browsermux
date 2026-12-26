package proxy

import "errors"

// Windows 上不查找，程序启动时会清掉遗留的连接器（见 killResidualRuntimeProcesses），
// 但有浏览器还开着时不清。这时同一个本地端口照旧报被占用，关掉浏览器再重开程序即可。

func processesEndingWith(string) []int { return nil }

func listProcesses() ([]osProcess, error) { return nil, nil }

func processWorkdir(int) string { return "" }

func listeningPorts(int) ([]int, error) { return nil, errors.New("Windows 上不支持") }
