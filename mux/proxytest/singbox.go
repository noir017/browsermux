package proxytest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// AnyTLSUpstream 用真实 sing-box 在本机起一个 anytls 节点，返回节点地址和停止它的函数。
// 程序只能用 sing-box 连接这种节点。
func AnyTLSUpstream(t testing.TB, singBox string) (node string, stop func()) {
	t.Helper()
	port := FreePort(t)
	stop = startSingBox(t, singBox, func(tls map[string]any) []any {
		return []any{map[string]any{
			"type": "anytls", "listen": "127.0.0.1", "listen_port": port, "tls": tls,
			"users": []any{map[string]any{"name": User, "password": Password}},
		}}
	}, port)
	return fmt.Sprintf("anytls://%s@127.0.0.1:%d?sni=node.example.com&insecure=1", Password, port), stop
}

const fakeUUID = "00000000-0000-4000-8000-000000000001"

// ShareLinks 用真实 sing-box 在本机起各种协议的节点，返回机场常见写法的分享链接：节点名 → 链接。
func ShareLinks(t testing.TB, singBox string) map[string]string {
	t.Helper()
	names := []string{"ss", "vmess", "vless", "trojan", "hy2", "tuic"}
	port := make(map[string]int)
	for index, free := range FreePorts(t, len(names)) {
		port[names[index]] = free
	}
	startSingBox(t, singBox, func(tls map[string]any) []any {
		h3 := map[string]any{"alpn": []string{"h3"}}
		for key, value := range tls {
			h3[key] = value
		}
		websocket := func(path string) map[string]any { return map[string]any{"type": "ws", "path": path} }
		inbound := func(kind, name string, extra map[string]any) any {
			item := map[string]any{"type": kind, "tag": name, "listen": "127.0.0.1", "listen_port": port[name]}
			for key, value := range extra {
				item[key] = value
			}
			return item
		}
		return []any{
			inbound("shadowsocks", "ss", map[string]any{"method": "aes-256-gcm", "password": Password + "/+:@"}),
			inbound("vmess", "vmess", map[string]any{"users": []any{map[string]any{"uuid": fakeUUID}}, "transport": websocket("/vm")}),
			inbound("vless", "vless", map[string]any{"users": []any{map[string]any{"uuid": fakeUUID}}, "tls": tls, "transport": websocket("/vl")}),
			inbound("trojan", "trojan", map[string]any{"users": []any{map[string]any{"password": Password}}, "tls": tls, "transport": websocket("/tr")}),
			inbound("hysteria2", "hy2", map[string]any{"users": []any{map[string]any{"password": Password}}, "tls": h3, "obfs": map[string]any{"type": "salamander", "password": "obfs"}}),
			inbound("tuic", "tuic", map[string]any{"users": []any{map[string]any{"uuid": fakeUUID, "password": Password}}, "tls": h3, "congestion_control": "bbr"}),
		}
	}, port["ss"], port["vmess"], port["vless"], port["trojan"])

	encode := base64.RawURLEncoding.EncodeToString
	vmess := fmt.Sprintf(`{"v":"2","ps":"香港 vmess","add":"127.0.0.1","port":"%d","id":%q,"aid":0,"scy":"auto","net":"ws","type":"none","host":"node.example.com","path":"/vm","tls":""}`, port["vmess"], fakeUUID)
	return map[string]string{
		"香港 ss":     fmt.Sprintf("ss://%s@127.0.0.1:%d#%%E9%%A6%%99%%E6%%B8%%AF%%20ss", encode([]byte("aes-256-gcm:"+Password+"/+:@")), port["ss"]),
		"香港 vmess":  "vmess://" + base64.StdEncoding.EncodeToString([]byte(vmess)),
		"香港 vless":  fmt.Sprintf("vless://%s@127.0.0.1:%d?encryption=none&security=tls&sni=node.example.com&allowInsecure=1&type=ws&path=%%2Fvl&host=node.example.com#%%E9%%A6%%99%%E6%%B8%%AF%%20vless", fakeUUID, port["vless"]),
		"香港 trojan": fmt.Sprintf("trojan://%s@127.0.0.1:%d?sni=node.example.com&allowInsecure=1&type=ws&path=%%2Ftr&host=node.example.com#%%E9%%A6%%99%%E6%%B8%%AF%%20trojan", Password, port["trojan"]),
		"香港 hy2":    fmt.Sprintf("hysteria2://%s@127.0.0.1:%d/?sni=node.example.com&insecure=1&obfs=salamander&obfs-password=obfs#%%E9%%A6%%99%%E6%%B8%%AF%%20hy2", Password, port["hy2"]),
		"香港 tuic":   fmt.Sprintf("tuic://%s:%s@127.0.0.1:%d?congestion_control=bbr&udp_relay_mode=native&alpn=h3&sni=node.example.com&allow_insecure=1#%%E9%%A6%%99%%E6%%B8%%AF%%20tuic", fakeUUID, Password, port["tuic"]),
	}
}

// startSingBox 启动一个服务端，等 tcpPorts 都能连上。
func startSingBox(t testing.TB, singBox string, inbounds func(tls map[string]any) []any, tcpPorts ...int) (stop func()) {
	t.Helper()
	dir := t.TempDir()
	certPath, keyPath := writeCertificate(t, dir)
	config, err := json.Marshal(map[string]any{
		"log":       map[string]any{"level": "fatal"},
		"inbounds":  inbounds(map[string]any{"enabled": true, "certificate_path": certPath, "key_path": keyPath}),
		"outbounds": []any{map[string]any{"type": "direct"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(dir, "server.json")
	if err := os.WriteFile(configPath, config, 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(singBox, "run", "-c", configPath)
	cmd.Dir, cmd.Stderr = dir, os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stopped := false
	stop = func() {
		if !stopped {
			stopped = true
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}
	t.Cleanup(stop)
	Eventually(t, "本机节点启动", func() bool {
		for _, port := range tcpPorts {
			conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), time.Second)
			if err != nil {
				return false
			}
			_ = conn.Close()
		}
		return true
	})
	return stop
}

func writeCertificate(t testing.TB, dir string) (certPath, keyPath string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "node.example.com"}, DNSNames: []string{"node.example.com"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certPath, keyPath = filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	for path, block := range map[string]*pem.Block{certPath: {Type: "CERTIFICATE", Bytes: der}, keyPath: {Type: "PRIVATE KEY", Bytes: keyDER}} {
		if err := os.WriteFile(path, pem.EncodeToMemory(block), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return certPath, keyPath
}
