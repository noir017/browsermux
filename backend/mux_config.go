package backend

import (
	"log"

	appconfig "ant-chrome/backend/internal/config"
)

// muxRestoreConfig 在配置文件读不出时改用最后一次保存的副本，没有可用的副本时返回 nil。
// 这时日志模块还没启动，所以用标准日志。
func muxRestoreConfig(path string, cause error) *Config {
	cfg, err := appconfig.LoadBackup(path)
	if err != nil {
		return nil
	}
	log.Printf("配置文件 %s 读不出，已改用最后一次保存的副本: %v", path, cause)
	if err := cfg.Save(path); err != nil {
		log.Printf("恢复配置文件失败，本次仍使用副本里的设置: %v", err)
	}
	return cfg
}
