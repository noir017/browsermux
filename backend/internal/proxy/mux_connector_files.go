package proxy

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// 每个节点有自己的工作目录 <存放目录>/<节点的 key>，里面是配置和日志。配置里有明文密码，很久不用的要删掉。

// connectorFiles 是本程序和连接器写在工作目录里的文件，按存放目录的名字区分。清理时只删这些。
var connectorFiles = map[string][]string{
	"_xray":    {"xray-config.json", "xray-stderr.log", "xray-error.log"},
	"_singbox": {"singbox-config.json", "singbox-stderr.log", "singbox.log"},
	"_mihomo":  {"mihomo-config.yaml", "mihomo-stderr.log", "cache.db"},
	"mieru":    {"client.json", "mieru-stderr.log"},
}

var bridgeKeyPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// PruneConnectorFiles 删掉 workdir 里在 cutoff 之前用过的配置和日志，返回清理了几个节点。
// 每次启动连接器都会重写配置，所以看文件的修改时间；目录的时间在覆盖文件时不变，不能用。
func PruneConnectorFiles(workdir string, cutoff time.Time, inUse func(dir string) bool) (int, error) {
	entries, err := os.ReadDir(workdir)
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	pruned := 0
	for _, entry := range entries {
		dir := filepath.Join(workdir, entry.Name())
		if !entry.IsDir() || !bridgeKeyPattern.MatchString(entry.Name()) || inUse(dir) {
			continue
		}
		files, recent := []string{}, false
		for _, name := range connectorFiles[filepath.Base(workdir)] {
			path := filepath.Join(dir, name)
			if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
				files = append(files, path)
				recent = recent || info.ModTime().After(cutoff)
			}
		}
		if len(files) == 0 || recent {
			continue
		}
		for _, path := range files {
			if removeErr := os.Remove(path); removeErr != nil {
				err = removeErr
			}
		}
		_ = os.Remove(dir) // 还有别的文件时删不掉，正好留着
		pruned++
	}
	return pruned, err
}

// UsesWorkdir 表示目录属于这次启动的、还在运行或正在恢复的连接器。
func (m *XrayManager) UsesWorkdir(dir string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return usesWorkdir(m.Bridges, dir)
}

func (m *SingBoxManager) UsesWorkdir(dir string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return usesWorkdir(m.Bridges, dir)
}

func (m *ClashManager) UsesWorkdir(dir string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return usesWorkdir(m.NodeBridges, dir)
}

func (m *MieruManager) UsesWorkdir(dir string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return usesWorkdir(m.Bridges, dir)
}

func usesWorkdir[T any](bridges map[string]*T, dir string) bool {
	for key, bridge := range bridges {
		if bridge != nil && strings.EqualFold(key, filepath.Base(dir)) {
			return true
		}
	}
	return false
}
