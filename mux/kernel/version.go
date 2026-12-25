package kernel

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"strings"
	"sync"
	"time"
)

const (
	versionCommandTimeout = 5 * time.Second
	versionFailureTTL     = time.Minute
)

var (
	versionPattern    = regexp.MustCompile(`\d+(?:\.\d+){1,4}`)
	versionDirPattern = regexp.MustCompile(`^\d+\.\d+\.\d+\.\d+$`)
)

// DetectVersion 识别内核目录里的版本号，识别不出时返回空串。
func (s *Spec) DetectVersion(dir string) string {
	return s.DetectVersionWith(dir, func() string {
		exe, _, _ := s.FindExecutable(dir)
		return exe
	})
}

// DetectVersionWith 与 DetectVersion 相同，但由调用方找程序：fingerprint-chromium 的程序名由上游决定，不在描述文件里。
func (s *Spec) DetectVersionWith(dir string, findExecutable func() string) string {
	if s == nil || strings.TrimSpace(dir) == "" {
		return ""
	}
	if _, version, ok := s.versionDir(dir); ok {
		return version
	}
	if s.Version.Manifest {
		if version := manifestVersion(dir); version != "" {
			return version
		}
	}
	exe := findExecutable()
	if exe == "" {
		return ""
	}
	if s.Version.Command && goruntime.GOOS != "windows" {
		if version := versionByCommand(exe); version != "" {
			return version
		}
	}
	return versionBesideProgram(exe)
}

// versionBesideProgram 取程序旁边以版本号命名的目录，有多个时取最高的。安装到 Windows 里的 Chrome、Edge 这样存放。
func versionBesideProgram(exe string) string {
	best := ""
	for _, name := range childDirNames(filepath.Dir(exe)) {
		if versionDirPattern.MatchString(name) && (best == "" || CompareVersions(name, best) > 0) {
			best = name
		}
	}
	return best
}

func manifestVersion(dir string) string {
	if data, err := os.ReadFile(filepath.Join(dir, "manifest.json")); err == nil {
		var manifest struct {
			Version string `json:"version"`
		}
		if json.Unmarshal(data, &manifest) == nil && manifest.Version != "" {
			return manifest.Version
		}
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "*.manifest"))
	for _, match := range matches {
		if name := strings.TrimSuffix(filepath.Base(match), ".manifest"); versionPattern.FindString(name) == name {
			return name
		}
	}
	return ""
}

type versionCacheKey struct {
	path    string
	size    int64
	modTime int64
}

type versionCacheEntry struct {
	version string
	at      time.Time
}

var versionCache sync.Map // versionCacheKey -> versionCacheEntry

// versionByCommand 运行“内核 --version”。界面会反复读取版本，所以按文件大小和修改时间缓存结果；
// 失败结果只缓存一小段时间，补齐系统依赖后不用重启程序。
func versionByCommand(exe string) string {
	info, err := os.Stat(exe)
	if err != nil {
		return ""
	}
	key := versionCacheKey{exe, info.Size(), info.ModTime().UnixNano()}
	if cached, ok := versionCache.Load(key); ok {
		entry := cached.(versionCacheEntry)
		if entry.version != "" || time.Since(entry.at) < versionFailureTTL {
			return entry.version
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), versionCommandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "--version")
	cmd.Dir = filepath.Dir(exe)
	cmd.WaitDelay = time.Second
	output, err := cmd.Output()
	version := ""
	if err == nil {
		version = versionPattern.FindString(string(output))
	}
	versionCache.Store(key, versionCacheEntry{version, time.Now()})
	return version
}

// FileIdentity 用文件大小和修改时间标识一个识别不出版本号的内核程序。
func FileIdentity(exe string) string {
	info, err := os.Stat(exe)
	if err != nil {
		return ""
	}
	return fmt.Sprintf(fileIdentityPrefix+"%d-%d", info.Size(), info.ModTime().Unix())
}

const fileIdentityPrefix = "file-"

// IsFileIdentity 表示这不是真正的版本号，而是 FileIdentity 的结果。
func IsFileIdentity(version string) bool { return strings.HasPrefix(version, fileIdentityPrefix) }
