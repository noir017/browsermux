package kernel

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Evidence 说明能不能从程序文件确认它真的会改指纹。
// 目录名和用户选的类型都可能是错的：原版 Chrome 也叫 chrome，而它会直接忽略所有指纹参数。
type Evidence string

const (
	EvidenceFound   Evidence = "found"
	EvidenceMissing Evidence = "missing"
	// EvidenceUnknown 表示没法判断：描述文件没有写 marker，或者找到的不是浏览器本体（例如启动脚本）。
	EvidenceUnknown Evidence = "unknown"
)

// minProgramSize 是浏览器本体的最小体积。读到的内容比它还少，说明没找对文件，不能断定没有标记。
const minProgramSize = 32 << 20

// Evidence 在程序文件里查找描述文件写明的标记。
func (s *Spec) Evidence(exe string) Evidence {
	if s == nil || s.Fingerprint.Marker == "" || strings.TrimSpace(exe) == "" {
		return EvidenceUnknown
	}
	var size int64
	for _, file := range programFiles(exe) {
		result := findMarker(file, s.Fingerprint.Marker)
		if result.found {
			return EvidenceFound
		}
		size += result.size
	}
	if size < minProgramSize {
		return EvidenceUnknown
	}
	return EvidenceMissing
}

// programFiles 返回浏览器代码所在的文件。Windows 和 macOS 的主程序只是一个壳，代码在旁边的库里。
func programFiles(exe string) []string {
	dir := filepath.Dir(exe)
	files := []string{exe}
	for _, pattern := range []string{
		filepath.Join(dir, "chrome.dll"),
		filepath.Join(dir, "*", "chrome.dll"),
		filepath.Join(filepath.Dir(dir), "Frameworks", "*.framework", "Versions", "[0-9]*", "* Framework"),
	} {
		matches, _ := filepath.Glob(pattern)
		files = append(files, matches...)
	}
	return files
}

type markerKey struct {
	versionCacheKey
	marker string
}

type markerResult struct {
	found bool
	size  int64
}

var markerCache sync.Map // markerKey -> markerResult

// findMarker 在文件里查找一段文字。浏览器本体有几百 MB，所以按文件大小和修改时间缓存结果。
func findMarker(path, marker string) markerResult {
	file, err := os.Open(path)
	if err != nil {
		return markerResult{}
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return markerResult{}
	}
	key := markerKey{versionCacheKey{path, info.Size(), info.ModTime().UnixNano()}, marker}
	if cached, ok := markerCache.Load(key); ok {
		return cached.(markerResult)
	}
	found, err := containsText(file, []byte(marker))
	if err != nil {
		return markerResult{} // 没读完就下不了结论，下次再试
	}
	result := markerResult{found, info.Size()}
	markerCache.Store(key, result)
	return result
}

func containsText(reader io.Reader, text []byte) (bool, error) {
	buffer := make([]byte, 1<<20)
	kept := 0
	for {
		n, err := io.ReadFull(reader, buffer[kept:])
		if bytes.Contains(buffer[:kept+n], text) {
			return true, nil
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		// 留下末尾一小段，避免标记正好被切成两半。
		kept = copy(buffer, buffer[len(buffer)-len(text)+1:])
	}
}
