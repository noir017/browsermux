// Package webui 把桌面版界面原样搬到网页上。
//
// 前端只通过 window.go 和 window.runtime 两个对象访问后端。这里在页面最前面注入一段脚本实现它们，
// 把函数调用转成 HTTP 请求、把事件转成 WebSocket 消息，所以前端不用改，上游新增的页面和功能也会自动出现。
//
// 本包不引用本仓库的其他包，只要求目标对象的方法能用 JSON 调用。
package webui

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"path"
	"strings"
	"time"
)

const prefix = "/__mux/"

//go:embed assets
var ownAssets embed.FS

type Options struct {
	// Target 的导出方法就是网页能调用的全部功能。
	Target any
	// Assets 是前端构建结果。
	Assets fs.FS
	// Environment 对应 Wails 的 Environment()，前端据此判断服务器的系统。
	Environment map[string]string
	// Keep 判断一个事件要不要留着，给以后打开的网页看。只留通知，不留进度。
	Keep func(name string, data []any) bool
	// UploadDir 存放网页上传的文件，一天后自动删除。
	UploadDir string
	// ExportDir 存放导出的文件，不自动删除。
	ExportDir string
}

type Server struct {
	options   Options
	auth      auth
	methods   methodSet
	pages     pageTable
	jobs      jobTable
	downloads downloadTable
	bridge    []byte
	handler   http.Handler
}

func New(options Options) (*Server, error) {
	s := &Server{
		options:   options,
		auth:      auth{sessions: map[[32]byte]time.Time{}},
		methods:   newMethodSet(options.Target),
		pages:     pageTable{pages: map[string]*page{}, keep: options.Keep},
		jobs:      jobTable{items: map[string]*job{}},
		downloads: downloadTable{items: map[string]download{}},
	}
	boot, err := json.Marshal(map[string]any{"methods": s.methods.names(), "environment": options.Environment, "prefix": prefix})
	if err != nil {
		return nil, err
	}
	script, err := ownAssets.ReadFile("assets/bridge.js")
	if err != nil {
		return nil, err
	}
	s.bridge = bytes.Replace(script, []byte("__BOOT__"), boot, 1)
	s.handler = s.routes()
	return s, nil
}

// SetPasswordHash 设置登录密码摘要。为空时任何人都无法登录。
func (s *Server) SetPasswordHash(hash string) { s.auth.setHash(hash) }

// Publish 把后端事件发给打开的网页。
func (s *Server) Publish(name string, data ...any) { s.pages.publish(name, data) }

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.handler.ServeHTTP(w, r) }

func (s *Server) routes() http.Handler {
	private := http.NewServeMux()
	private.HandleFunc("GET "+prefix+"bridge.js", s.handleBridge)
	private.HandleFunc("GET "+prefix+"socket", s.handleSocket)
	private.HandleFunc("POST "+prefix+"rpc/{method}", s.handleRPC)
	private.HandleFunc("GET "+prefix+"result/{id}", s.handleResult)
	private.HandleFunc("POST "+prefix+"upload", s.handleUpload)
	private.HandleFunc("GET "+prefix+"download/{token}", s.handleDownload)
	private.HandleFunc(prefix, http.NotFound)
	private.HandleFunc("/", s.handleStatic)

	public := http.NewServeMux()
	public.HandleFunc("GET "+prefix+"login", s.handleLoginPage)
	public.HandleFunc("POST "+prefix+"login", s.handleLogin)
	public.HandleFunc("POST "+prefix+"logout", s.handleLogout)
	public.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if s.auth.valid(r) {
			private.ServeHTTP(w, r)
			return
		}
		reason := s.auth.whyEnded(r)
		if r.Method == http.MethodGet && strings.Contains(r.Header.Get("Accept"), "text/html") {
			target := prefix + "login"
			if reason != "" {
				target += "?why=" + reason
			}
			http.Redirect(w, r, target, http.StatusSeeOther)
			return
		}
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "请先登录", "reason": reason})
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := w.Header()
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("X-Frame-Options", "DENY")
		header.Set("Referrer-Policy", "no-referrer")
		public.ServeHTTP(w, r)
	})
}

func (s *Server) handleBridge(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(s.bridge)
}

func (s *Server) handleLoginPage(w http.ResponseWriter, r *http.Request) {
	if s.auth.valid(r) {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	data, _ := ownAssets.ReadFile("assets/login.html")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; connect-src 'self'")
	_, _ = w.Write(data)
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Password string `json:"password"`
	}
	// 只接受 JSON：其他网站的表单无法跨站提交这种内容类型。
	if kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); kind != "application/json" {
		writeJSON(w, http.StatusUnsupportedMediaType, map[string]any{"error": "请求格式错误"})
		return
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求格式错误"})
		return
	}
	token, err := s.auth.login(request.Password)
	if err != nil {
		status := http.StatusUnauthorized
		if err == errTooManyTries {
			status = http.StatusTooManyRequests
		}
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	http.SetCookie(w, newSessionCookie(r, token))
	writeJSON(w, http.StatusOK, map[string]any{"result": true})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	s.auth.logout(r)
	http.SetCookie(w, newSessionCookie(r, ""))
	writeJSON(w, http.StatusOK, map[string]any{"result": true})
}

// handleStatic 提供前端文件；不存在的路径交给前端路由，返回首页。
func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if name != "" && name != "index.html" {
		if info, err := fs.Stat(s.options.Assets, name); err == nil && !info.IsDir() {
			if strings.HasPrefix(name, "assets/") {
				// 文件名带内容哈希，可以长期缓存。
				w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
			}
			http.ServeFileFS(w, r, s.options.Assets, name)
			return
		}
		if path.Ext(name) != "" {
			http.NotFound(w, r)
			return
		}
	}
	index, err := fs.ReadFile(s.options.Assets, "index.html")
	if err != nil {
		http.Error(w, "缺少前端文件", http.StatusInternalServerError)
		return
	}
	// 必须在页面自己的脚本之前执行。
	tag := []byte(`<script src="` + prefix + `bridge.js"></script>`)
	if at := bytes.Index(index, []byte("<head>")); at >= 0 {
		at += len("<head>")
		index = append(append(append([]byte{}, index[:at]...), tag...), index[at:]...)
	} else {
		index = append(tag, index...)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(index)
}

func contentDisposition(name string) string {
	return mime.FormatMediaType("attachment", map[string]string{"filename": name})
}

// Listener 是一个正在监听的网页服务。
type Listener struct {
	server *http.Server
	addr   net.Addr
	stop   chan struct{}
}

// Listen 开始监听。返回后即可访问。
func (s *Server) Listen(address string) (*Listener, error) {
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return nil, fmt.Errorf("监听 %s 失败: %w", address, err)
	}
	l := &Listener{
		// 上传和长时间运行的函数都不能设总超时，只限制读请求头。
		server: &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute},
		addr:   listener.Addr(), stop: make(chan struct{}),
	}
	go func() { _ = l.server.Serve(listener) }()
	go func() {
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		for {
			s.cleanUploads()
			select {
			case <-l.stop:
				return
			case <-ticker.C:
			}
		}
	}()
	return l, nil
}

func (l *Listener) Addr() net.Addr { return l.addr }

func (l *Listener) Close() {
	close(l.stop)
	_ = l.server.Close()
}
