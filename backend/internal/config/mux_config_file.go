package config

import (
	"bytes"
	"errors"
	"io/fs"
	"os"

	"ant-chrome/backend/internal/fsutil"
)

// copySuffix 是副本的后缀。副本和最后一次保存的内容相同，不是更早的版本：
// 刚打开鉴权就断电时，用更早的版本恢复会把鉴权关掉。
const copySuffix = ".bak"

var errEmptyFile = errors.New("文件是空的")

// writeWithCopy 先写副本再写文件，任何时候断电都至少有一份是完整的。
func writeWithCopy(path string, data []byte) error {
	mode := fs.FileMode(0)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm() // 副本里同样有密钥，权限要和原文件一致
	}
	if err := fsutil.CheckWritable(path); err != nil {
		return err
	}
	_ = fsutil.ReplaceFile(path+copySuffix, data, mode) // 副本写不成不影响保存
	return fsutil.ReplaceFile(path, data, mode)
}

// CopyPath 返回副本的位置。
func CopyPath(path string) string { return path + copySuffix }

// checkComplete 找出能读但不完整的文件。写到一半的 YAML 往往仍然合法，只是少了后面的设置，会被悄悄补成默认值。
//
// 只有内容是副本的开头、又断在一行中间时才算写了一半。断在行尾的分不出来，可能是用户自己删掉了后面几段。
func checkComplete(path string, data []byte) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return errEmptyFile
	}
	saved, err := os.ReadFile(path + copySuffix)
	if err == nil && len(data) < len(saved) && bytes.HasPrefix(saved, data) && data[len(data)-1] != '\n' {
		return errors.New("文件只写了一半")
	}
	return nil
}

// LoadBackup 读取最后一次保存时留下的副本，没有副本时返回错误。
func LoadBackup(path string) (*Config, error) {
	if _, err := os.Stat(path + copySuffix); err != nil {
		return nil, err
	}
	return Load(path + copySuffix)
}

// LoadProxies 从独立文件加载代理列表，读不出时改用最后一次保存的副本。
func LoadProxies(path string) ([]BrowserProxy, error) {
	proxies, err := loadProxiesFile(path)
	if err == nil {
		return proxies, nil
	}
	if _, statErr := os.Stat(path + copySuffix); statErr == nil {
		if saved, copyErr := loadProxiesFile(path + copySuffix); copyErr == nil {
			return saved, nil
		}
	}
	if errors.Is(err, errEmptyFile) {
		return nil, nil // 没有副本的空文件照旧当成没有代理
	}
	return nil, err
}
