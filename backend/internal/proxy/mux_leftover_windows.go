package proxy

// processesWithArg 在 Windows 上不查找。程序启动时会清掉遗留的 xray（见 killResidualRuntimeProcesses），
// 但有浏览器还开着时不清，这时照旧报端口被占用，关掉浏览器再重开程序即可。
func processesWithArg(string) []int { return nil }
