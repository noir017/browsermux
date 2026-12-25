// Package proxytest 提供代理测试用的本机替身：假网站、假代理、真实内核的临时副本和假 mihomo。
// 只监听 127.0.0.1，不连外网，账号密码都是假的。只给测试引用。
package proxytest

import (
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	netproxy "golang.org/x/net/proxy"
)

const (
	User     = "fake-user"
	Password = "fake-secret-7f3a"
)

// Origin 是要访问的网站。Hits 只增不减，用来判断有没有请求绕过代理到达。
type Origin struct {
	*httptest.Server
	hits atomic.Int64
}

func NewOrigin(t testing.TB) *Origin { return NewOriginOn(t, "127.0.0.1") }

// NewOriginOn 监听在指定的本机地址上。Chromium 访问 127.0.0.1 不走代理，测浏览器时要用局域网地址。
func NewOriginOn(t testing.TB, host string) *Origin {
	t.Helper()
	listener, err := net.Listen("tcp", net.JoinHostPort(host, "0"))
	if err != nil {
		t.Fatal(err)
	}
	origin := &Origin{}
	origin.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin.hits.Add(1)
		_, _ = io.WriteString(w, "ok")
	}))
	_ = origin.Listener.Close()
	origin.Listener = listener
	origin.Start()
	t.Cleanup(origin.Close)
	return origin
}

func (o *Origin) Hits() int64 { return o.hits.Load() }

// Upstream 是一个要求账号密码的 SOCKS5 代理，充当远端节点。
type Upstream struct {
	Port int
	// Redirect 不为空时，不管请求访问哪里都转到这个地址，用来模拟“直连打不开、经代理能打开”。
	Redirect string
	// Open 表示不要求账号密码，相当于用户自己开的 Clash。
	Open  bool
	conns atomic.Int64

	listener net.Listener
	mu       sync.Mutex
	open     map[net.Conn]struct{}
}

func NewUpstream(t testing.TB) *Upstream {
	t.Helper()
	return startUpstream(t, 0, false)
}

// OpenSocksOn 在指定端口上开一个不要密码的 SOCKS5 程序，模拟端口被别的软件占用。
func OpenSocksOn(t testing.TB, port int) *Upstream {
	t.Helper()
	return startUpstream(t, port, true)
}

// FreePort 返回一个空闲端口。
func FreePort(t testing.TB) int { return FreePorts(t, 1)[0] }

// FreePorts 返回几个互不相同的空闲端口。
func FreePorts(t testing.TB, count int) []int {
	t.Helper()
	ports := make([]int, 0, count)
	for len(ports) < count {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close()
		ports = append(ports, listener.Addr().(*net.TCPAddr).Port)
	}
	return ports
}

func startUpstream(t testing.TB, port int, open bool) *Upstream {
	t.Helper()
	listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		t.Fatal(err)
	}
	upstream := &Upstream{Port: listener.Addr().(*net.TCPAddr).Port, Open: open, listener: listener, open: map[net.Conn]struct{}{}}
	go upstream.serve()
	t.Cleanup(upstream.Close)
	return upstream
}

// URL 带账号密码，程序会为它启动 xray。
func (u *Upstream) URL() string {
	return fmt.Sprintf("socks5://%s:%s@127.0.0.1:%d", User, Password, u.Port)
}

// ChainVia 是经 u 再到 next 的链式代理，localPort 不为 0 时固定本地监听端口。
func (u *Upstream) ChainVia(next *Upstream, localPort int) string {
	hop := func(item *Upstream) string {
		return fmt.Sprintf(`{"protocol":"socks5","server":"127.0.0.1","port":%d,"username":%q,"password":%q}`, item.Port, User, Password)
	}
	return "chain+socks5://" + url.QueryEscape(fmt.Sprintf(`{"first":%s,"second":%s,"localPort":%d}`, hop(u), hop(next), localPort))
}

// Address 是代理的监听地址。
func (u *Upstream) Address() string { return fmt.Sprintf("127.0.0.1:%d", u.Port) }

// Conns 是成功建立的转发次数。
func (u *Upstream) Conns() int64 { return u.conns.Load() }

// Close 模拟节点下线：不再接受新连接，也断开已有连接。
func (u *Upstream) Close() {
	_ = u.listener.Close()
	u.mu.Lock()
	defer u.mu.Unlock()
	for conn := range u.open {
		_ = conn.Close()
	}
}

func (u *Upstream) serve() {
	for {
		conn, err := u.listener.Accept()
		if err != nil {
			return
		}
		u.mu.Lock()
		u.open[conn] = struct{}{}
		u.mu.Unlock()
		go func() {
			defer func() {
				_ = conn.Close()
				u.mu.Lock()
				delete(u.open, conn)
				u.mu.Unlock()
			}()
			u.handle(conn)
		}()
	}
}

func (u *Upstream) handle(conn net.Conn) {
	head := make([]byte, 2)
	if _, err := io.ReadFull(conn, head); err != nil {
		return
	}
	if _, err := io.ReadFull(conn, make([]byte, head[1])); err != nil {
		return
	}
	if u.Open {
		_, _ = conn.Write([]byte{5, 0})
	} else {
		_, _ = conn.Write([]byte{5, 2})
	}
	field := func() string {
		size := make([]byte, 1)
		if _, err := io.ReadFull(conn, size); err != nil {
			return ""
		}
		value := make([]byte, size[0])
		_, _ = io.ReadFull(conn, value)
		return string(value)
	}
	if !u.Open {
		if _, err := io.ReadFull(conn, make([]byte, 1)); err != nil {
			return
		}
		if field() != User || field() != Password {
			_, _ = conn.Write([]byte{1, 1})
			return
		}
		_, _ = conn.Write([]byte{1, 0})
	}
	request := make([]byte, 4)
	if _, err := io.ReadFull(conn, request); err != nil {
		return
	}
	host := ""
	switch request[3] {
	case 1:
		ip := make([]byte, 4)
		_, _ = io.ReadFull(conn, ip)
		host = net.IP(ip).String()
	case 3:
		host = field()
	default:
		return
	}
	portBytes := make([]byte, 2)
	if _, err := io.ReadFull(conn, portBytes); err != nil {
		return
	}
	address := net.JoinHostPort(host, strconv.Itoa(int(binary.BigEndian.Uint16(portBytes))))
	if u.Redirect != "" {
		address = u.Redirect
	}
	target, err := net.DialTimeout("tcp", address, 5*time.Second)
	if err != nil {
		_, _ = conn.Write([]byte{5, 5, 0, 1, 0, 0, 0, 0, 0, 0})
		return
	}
	defer target.Close()
	u.conns.Add(1)
	_, _ = conn.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
	pipe(conn, target)
}

func pipe(a, b net.Conn) {
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(a, b); done <- struct{}{} }()
	go func() { _, _ = io.Copy(b, a); done <- struct{}{} }()
	<-done
}

// Get 经 proxyURL 访问 target，每次都新建连接。
func Get(proxyURL, target string) (string, error) {
	parsed, err := url.Parse(proxyURL)
	if err != nil {
		return "", err
	}
	transport := &http.Transport{Proxy: http.ProxyURL(parsed), DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second}
	resp, err := client.Get(target)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err == nil && resp.StatusCode != http.StatusOK {
		err = fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return string(body), err
}

// Kernel 把仓库自带的 xray 或 sing-box 复制到临时目录，不改动仓库里的文件；本机跑不了就跳过测试。
func Kernel(t testing.TB, name string) string {
	t.Helper()
	_, self, _, _ := runtime.Caller(0)
	exe := ""
	if runtime.GOOS == "windows" {
		exe = ".exe"
	}
	source := filepath.Join(filepath.Dir(self), "..", "..", "bin", runtime.GOOS+"-"+runtime.GOARCH, name+exe)
	if runtime.GOOS == "windows" {
		source = filepath.Join(filepath.Dir(self), "..", "..", "bin", name+exe)
	}
	data, err := os.ReadFile(source)
	if err != nil {
		t.Skipf("没有 %s：%v", name, err)
	}
	target := filepath.Join(t.TempDir(), name+exe)
	if err := os.WriteFile(target, data, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := exec.Command(target, "version").Run(); err != nil {
		t.Skipf("本机不能运行 %s：%v", name, err)
	}
	return target
}

// KillProcess 强制结束进程，模拟内核崩溃。
func KillProcess(t testing.TB, pid int) {
	t.Helper()
	process, err := os.FindProcess(pid)
	if err == nil {
		err = process.Kill()
	}
	if err != nil {
		t.Fatalf("结束进程 %d 失败: %v", pid, err)
	}
}

// Eventually 等待条件成立。
func Eventually(t testing.TB, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("等待超时: %s", what)
}

func dialUpstream(upstream, target string) (net.Conn, error) {
	parsed, err := url.Parse(upstream)
	if err != nil {
		return nil, err
	}
	password, _ := parsed.User.Password()
	dialer, err := netproxy.SOCKS5("tcp", parsed.Host, &netproxy.Auth{User: parsed.User.Username(), Password: password}, &net.Dialer{Timeout: 5 * time.Second})
	if err != nil {
		return nil, err
	}
	if !strings.Contains(target, ":") {
		target += ":80"
	}
	return dialer.Dial("tcp", target)
}
