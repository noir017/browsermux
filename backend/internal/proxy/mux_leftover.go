package proxy

import (
	"os"
	"path/filepath"

	"ant-chrome/backend/internal/logger"
)

// stopLeftover 停掉上次运行留下的、同一个节点的 xray。
//
// 程序崩溃或“仅退出应用”后，xray 还开着，浏览器靠它上网。重开程序再启动实例时，固定的本地端口被它占着。
// 只停配置文件相同的：还开着的浏览器会接着用新启动的，端口和节点都没变。占用端口的是别的节点时照旧报错。
func (m *XrayManager) stopLeftover(key string) {
	for _, pid := range processesEndingWith("run -c " + filepath.Join(m.resolveWorkdir(key), "xray-config.json")) {
		process, err := os.FindProcess(pid)
		if err == nil {
			err = process.Kill()
		}
		if err != nil {
			logger.New("Xray").Warn("停止上次运行留下的 xray 失败", logger.F("pid", pid), logger.F("error", err.Error()))
			continue
		}
		logger.New("Xray").Info("停止上次运行留下的 xray，重新启动", logger.F("key", shortBridgeKey(key)), logger.F("pid", pid))
	}
}
