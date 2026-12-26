package proxytest

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
)

const fakeMieruEnv = "BROWSERMUX_TEST_FAKE_MIERU"

// 测试程序被当作 mieru 启动时走这里，不进入测试。
func init() {
	if os.Getenv(fakeMieruEnv) != "" && len(os.Args) == 2 && os.Args[1] == "run" {
		fmt.Fprintln(os.Stderr, runFakeMieru(os.Getenv("MIERU_CONFIG_JSON_FILE")))
		os.Exit(1)
	}
}

// FakeMieru 返回一个假 mieru 的路径：按环境变量指定的配置文件监听 socks5Port 和 rpcPort，
// 并经第一个节点（按带账号的 SOCKS5 连接）转发，节点不通时拒绝。删掉这个路径就相当于内核文件丢失。
func FakeMieru(t testing.TB) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("假 mieru 用到符号链接，Windows 上跳过")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Setenv(fakeMieruEnv, "1"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Unsetenv(fakeMieruEnv) })
	path := filepath.Join(t.TempDir(), "mieru")
	if err := os.Symlink(self, path); err != nil {
		t.Fatal(err)
	}
	return path
}

// MieruNode 是经 upstream 转发的 mieru 节点。
func MieruNode(upstream *Upstream) string {
	return fmt.Sprintf("name: fake\ntype: mieru\nserver: 127.0.0.1\nport: %d\ntransport: TCP\nusername: %s\npassword: %s\n", upstream.Port, User, Password)
}

func runFakeMieru(configPath string) error {
	var cfg struct {
		SocksPort int `json:"socks5Port"`
		RPCPort   int `json:"rpcPort"`
		Profiles  []struct {
			User struct {
				Name     string `json:"name"`
				Password string `json:"password"`
			} `json:"user"`
			Servers []struct {
				IPAddress    string `json:"ipAddress"`
				PortBindings []struct {
					Port int `json:"port"`
				} `json:"portBindings"`
			} `json:"servers"`
		} `json:"profiles"`
	}
	data, err := os.ReadFile(configPath)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, &cfg); err != nil || len(cfg.Profiles) == 0 || len(cfg.Profiles[0].Servers) == 0 {
		return fmt.Errorf("配置无效: %v", err)
	}
	user, server := cfg.Profiles[0].User, cfg.Profiles[0].Servers[0]
	upstream := fmt.Sprintf("socks5://%s:%s@%s:%d", user.Name, user.Password, server.IPAddress, server.PortBindings[0].Port)
	rpc, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", cfg.RPCPort))
	if err != nil {
		return err
	}
	go func() { _ = http.Serve(rpc, http.NotFoundHandler()) }()
	socks, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", cfg.SocksPort))
	if err != nil {
		return err
	}
	for {
		conn, err := socks.Accept()
		if err != nil {
			return err
		}
		go func() {
			defer conn.Close()
			address, ok := acceptSocks(conn)
			if !ok {
				return
			}
			target, err := dialUpstream(upstream, address)
			if err != nil {
				_, _ = conn.Write([]byte{5, 5, 0, 1, 0, 0, 0, 0, 0, 0})
				return
			}
			defer target.Close()
			_, _ = conn.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
			pipe(conn, target)
		}()
	}
}

// acceptSocks 完成不带密码的 SOCKS5 握手，返回要访问的地址。
func acceptSocks(conn net.Conn) (address string, ok bool) {
	read := func(size int) []byte {
		data := make([]byte, size)
		if _, err := io.ReadFull(conn, data); err != nil {
			return nil
		}
		return data
	}
	head := read(2)
	if head == nil || read(int(head[1])) == nil {
		return "", false
	}
	_, _ = conn.Write([]byte{5, 0})
	request := read(4)
	if request == nil {
		return "", false
	}
	host := ""
	switch request[3] {
	case 1:
		host = net.IP(read(4)).String()
	case 3:
		if size := read(1); size != nil {
			host = string(read(int(size[0])))
		}
	}
	port := read(2)
	if host == "" || port == nil {
		return "", false
	}
	return net.JoinHostPort(host, strconv.Itoa(int(port[0])<<8|int(port[1]))), true
}
