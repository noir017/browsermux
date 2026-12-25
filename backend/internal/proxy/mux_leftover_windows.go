package proxy

// processesWithArg 在 Windows 上不查找：遗留的 xray 占着端口时照旧报错，由用户在任务管理器里结束它。
func processesWithArg(string) []int { return nil }
