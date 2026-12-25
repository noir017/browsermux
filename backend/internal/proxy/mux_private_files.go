package proxy

import (
	"os"
	"path/filepath"
	"strings"
)

// 连接器的配置文件里有明文的账号密码，同目录的日志里也可能有，只允许自己访问。

// makePrivateDir 只收紧目录自己，上级目录按原来的权限创建。旧版本建的目录也会收紧。
func makePrivateDir(dir string) error {
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.Chmod(dir, 0o700)
}

// writePrivateFile 覆盖已有文件时权限不会变，所以要再设一次。
func writePrivateFile(path string, data []byte) error {
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return err
	}
	return os.Chmod(path, 0o600)
}

// WorkdirRoot 是存放 mieru 配置的目录。
func (m *MieruManager) WorkdirRoot() string { return filepath.Dir(m.resolveWorkdir("key")) }

// UsesWorkdir 表示目录属于正在运行的 mieru。配置路径通过环境变量传入，从命令行里看不出来。
func (m *MieruManager) UsesWorkdir(dir string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for key, bridge := range m.Bridges {
		if bridge != nil && strings.EqualFold(key, filepath.Base(dir)) {
			return true
		}
	}
	return false
}
