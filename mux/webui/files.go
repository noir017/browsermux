package webui

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	uploadLifetime   = 24 * time.Hour
	downloadLifetime = time.Hour
)

// OpenFiles 让用户在网页上选文件，上传后返回服务器上的路径。取消时返回空列表。
func (c *Call) OpenFiles(title string, filters []DialogFilter, multiple bool) ([]string, error) {
	id := RandomToken()
	dir := filepath.Join(c.server.options.UploadDir, id)
	result, err := c.ask(Dialog{ID: id, Kind: "open-file", Title: title, Filters: filters, Multiple: multiple})
	if err != nil || !result.OK {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	// 只采用服务器自己收到的文件，不相信页面报上来的路径。
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("没有收到上传的文件")
	}
	paths := make([]string, 0, len(entries))
	for _, entry := range entries {
		paths = append(paths, filepath.Join(dir, entry.Name()))
	}
	sort.Strings(paths)
	return paths, nil
}

// OpenDirectory 让用户填写服务器上的目录。浏览器没法把本机目录原样交给服务器。
func (c *Call) OpenDirectory(title, current string) (string, error) {
	result, err := c.ask(Dialog{ID: RandomToken(), Kind: "open-dir", Title: title, Default: current})
	if err != nil || !result.OK {
		return "", err
	}
	path := strings.TrimSpace(result.Value)
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("服务器上没有这个目录: %s", path)
	}
	return filepath.Abs(path)
}

// SaveFile 返回一个可以写入的位置，写完后网页会自动下载它。
//
// 文件保存在固定的导出目录，不放临时目录，也不会自动清理：
// 备份功能会把这里选的目录记下来，以后的备份都存到同一个地方。
func (c *Call) SaveFile(defaultName string) (string, error) {
	if err := os.MkdirAll(c.server.options.ExportDir, 0o700); err != nil {
		return "", fmt.Errorf("创建导出目录失败: %w", err)
	}
	path := unusedPath(c.server.options.ExportDir, safeFilename(defaultName, "export"))
	c.Download(path)
	return path, nil
}

// Download 让网页在这次调用成功后下载 path。
func (c *Call) Download(path string) { c.saves = append(c.saves, path) }

// ShowPath 在网页上显示服务器上的一个位置，代替打开文件管理器。
func (c *Call) ShowPath(path string) { c.notify(map[string]any{"type": "path", "path": path}) }

// Message 在网页上显示消息，返回用户点的按钮。取消时返回空串。
func (c *Call) Message(title, message string, buttons []string) (string, error) {
	result, err := c.ask(Dialog{ID: RandomToken(), Kind: "message", Title: title, Message: message, Buttons: buttons})
	if err != nil || !result.OK {
		return "", err
	}
	return result.Value, nil
}

func safeFilename(name, fallback string) string {
	name = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`/\:*?"<>|`, r) {
			return '_'
		}
		return r
	}, strings.TrimSpace(name))
	name = strings.Trim(name, ". ")
	if name == "" {
		return fallback
	}
	if runes := []rune(name); len(runes) > 120 {
		ext := []rune(filepath.Ext(name))
		if len(ext) > 16 {
			ext = nil
		}
		name = string(runes[:120-len(ext)]) + string(ext)
	}
	return name
}

func unusedPath(dir, name string) string {
	path := filepath.Join(dir, name)
	ext := filepath.Ext(name)
	for index := 1; ; index++ {
		if _, err := os.Lstat(path); os.IsNotExist(err) {
			return path
		}
		path = filepath.Join(dir, fmt.Sprintf("%s-%d%s", strings.TrimSuffix(name, ext), index, ext))
	}
}

// handleUpload 接收某个“选择文件”对话框的文件。只有正在等待选择的页面才能上传。
func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	p := s.pages.get(r.Header.Get(pageHeader))
	dialogID := r.URL.Query().Get("dialog")
	if p == nil || !p.keepWaiting(dialogID) {
		writeJSON(w, http.StatusConflict, map[string]any{"error": errDialogEnded.Error()})
		return
	}
	body := uploadBody{r.Body, func() bool { return p.keepWaiting(dialogID) }}
	if err := s.receiveUpload(dialogID, r.URL.Query().Get("name"), body); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"result": true})
}

var errDialogEnded = errors.New("这次选择已经结束，请重新操作")

// uploadBody 每收到一段就让对话框重新计时。对话框已经结束时停止接收，不能白传完再说成功。
type uploadBody struct {
	io.Reader
	keepWaiting func() bool
}

func (b uploadBody) Read(data []byte) (int, error) {
	count, err := b.Reader.Read(data)
	if !b.keepWaiting() {
		return 0, errDialogEnded
	}
	return count, err
}

func (s *Server) receiveUpload(dialogID, name string, body io.Reader) error {
	dir := filepath.Join(s.options.UploadDir, dialogID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("创建上传目录失败: %w", err)
	}
	path := filepath.Join(dir, safeFilename(name, "upload"))
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("保存上传文件失败: %w", err)
	}
	_, err = io.Copy(file, body)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(path)
		_ = os.Remove(dir) // 同一次选择还有别的文件时删不掉，正好留着
		return fmt.Errorf("上传中断: %w", err)
	}
	return nil
}

// cleanUploads 删除过期的上传文件。上传后可能还要在下一步确认时用到，所以保留一天。
func (s *Server) cleanUploads() {
	entries, _ := os.ReadDir(s.options.UploadDir)
	for _, entry := range entries {
		if info, err := entry.Info(); err == nil && time.Since(info.ModTime()) > uploadLifetime {
			_ = os.RemoveAll(filepath.Join(s.options.UploadDir, entry.Name()))
		}
	}
}

type download struct {
	path    string
	expires time.Time
}

type downloadTable struct {
	mu    sync.Mutex
	items map[string]download
}

func (t *downloadTable) add(path string) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	for token, item := range t.items {
		if now.After(item.expires) {
			delete(t.items, token)
		}
	}
	token := RandomToken()
	t.items[token] = download{path, now.Add(downloadLifetime)}
	return token
}

func (t *downloadTable) get(token string) (string, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	item, ok := t.items[token]
	return item.path, ok && time.Now().Before(item.expires)
}

func (s *Server) offerDownloads(c *Call) {
	for _, path := range c.saves {
		if info, err := os.Stat(path); err != nil || info.IsDir() {
			continue
		}
		c.notify(map[string]any{
			"type": "download", "url": prefix + "download/" + s.downloads.add(path), "name": filepath.Base(path),
		})
	}
}

func (s *Server) handleDownload(w http.ResponseWriter, r *http.Request) {
	path, ok := s.downloads.get(r.PathValue("token"))
	if !ok {
		http.Error(w, "下载链接已过期", http.StatusNotFound)
		return
	}
	file, err := os.Open(path)
	if err != nil {
		http.Error(w, "文件已不存在", http.StatusNotFound)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || info.IsDir() {
		http.Error(w, "文件已不存在", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", contentDisposition(filepath.Base(path)))
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, "", info.ModTime(), file)
}
