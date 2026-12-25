package proxytest

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"gopkg.in/yaml.v3"
)

const fakeMihomoEnv = "BROWSERMUX_TEST_FAKE_MIHOMO"

// 测试程序被当作 mihomo 启动时走这里，不进入测试。
func init() {
	if os.Getenv(fakeMihomoEnv) != "" && len(os.Args) > 2 && os.Args[1] == "-f" {
		fmt.Fprintln(os.Stderr, runFakeMihomo(os.Args[2]))
		os.Exit(1)
	}
}

// FakeMihomo 返回一个假 mihomo 的路径：按配置文件监听 mixed-port 和控制端口，
// 并经第一个 socks5 节点转发，节点不通时返回 502。删掉这个路径就相当于内核文件丢失。
func FakeMihomo(t testing.TB) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("假 mihomo 用到符号链接，Windows 上跳过")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Setenv(fakeMihomoEnv, "1"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Unsetenv(fakeMihomoEnv) })
	path := filepath.Join(t.TempDir(), "mihomo")
	if err := os.Symlink(self, path); err != nil {
		t.Fatal(err)
	}
	return path
}

// MihomoNode 是经 upstream 转发的 Clash 节点。
func MihomoNode(upstream *Upstream) string {
	return fmt.Sprintf("name: fake\ntype: socks5\nserver: 127.0.0.1\nport: %d\nusername: %s\npassword: %s\n", upstream.Port, User, Password)
}

func runFakeMihomo(configPath string) error {
	var cfg struct {
		MixedPort  int    `yaml:"mixed-port"`
		Controller string `yaml:"external-controller"`
		Proxies    []struct {
			Server   string `yaml:"server"`
			Port     int    `yaml:"port"`
			Username string `yaml:"username"`
			Password string `yaml:"password"`
		} `yaml:"proxies"`
	}
	data, err := os.ReadFile(configPath)
	if err != nil {
		return err
	}
	if err := yaml.Unmarshal(data, &cfg); err != nil || len(cfg.Proxies) == 0 {
		return fmt.Errorf("配置无效: %v", err)
	}
	node := cfg.Proxies[0]
	upstream := fmt.Sprintf("socks5://%s:%s@%s:%d", node.Username, node.Password, node.Server, node.Port)
	controller, err := net.Listen("tcp", cfg.Controller)
	if err != nil {
		return err
	}
	go func() { _ = http.Serve(controller, http.NotFoundHandler()) }()
	return http.ListenAndServe(fmt.Sprintf("127.0.0.1:%d", cfg.MixedPort), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		target, err := dialUpstream(upstream, r.Host)
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		defer target.Close()
		client, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer client.Close()
		if r.Method == http.MethodConnect {
			_, _ = client.Write([]byte("HTTP/1.1 200 OK\r\n\r\n"))
		} else {
			r.Header.Set("Connection", "close")
			_ = r.Write(target)
		}
		pipe(client, target)
	}))
}
