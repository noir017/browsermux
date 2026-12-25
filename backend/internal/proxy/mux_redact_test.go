package proxy

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"ant-chrome/backend/internal/config"
)

const fakeNodeSecret = "FAKESECRET"

// 每种写法的密码都不能出现在诊断信息里，但要留下服务器地址，方便排查。
func TestMuxDiagnosticsHidePasswords(t *testing.T) {
	hop := func(port int) string {
		return fmt.Sprintf(`{"protocol":"socks5","server":"node.example.com","port":%d,"username":"u","password":%q}`, port, fakeNodeSecret)
	}
	encode := func(value string) string { return base64.StdEncoding.EncodeToString([]byte(value)) }
	cases := map[string]string{
		"SOCKS5":        "socks5://u:" + fakeNodeSecret + "@node.example.com:1080",
		"HTTP":          "http://u:" + fakeNodeSecret + "@node.example.com:8080",
		"链式":            "chain+socks5://" + url.QueryEscape(fmt.Sprintf(`{"first":%s,"second":%s}`, hop(1), hop(2))),
		"Clash ss":      "- name: n\n  type: ss\n  server: node.example.com\n  port: 1\n  cipher: aes-128-gcm\n  password: " + fakeNodeSecret,
		"Clash vmess":   "proxies:\n  - {name: n, type: vmess, server: node.example.com, port: 1, uuid: " + fakeNodeSecret + ", cipher: auto}",
		"Clash reality": "- {name: n, type: vless, server: node.example.com, port: 1, uuid: " + fakeNodeSecret + ", reality-opts: {public-key: k, short-id: " + fakeNodeSecret + "}}",
		"Clash 插件":      "- {name: n, type: ss, server: node.example.com, port: 1, cipher: c, password: x, plugin: shadow-tls, plugin-opts: {password: " + fakeNodeSecret + "}}",
		"trojan":        "trojan://" + fakeNodeSecret + "@node.example.com:443?sni=a.test#n",
		"vless":         "vless://" + fakeNodeSecret + "@node.example.com:443?security=tls",
		"hysteria2":     "hysteria2://" + fakeNodeSecret + "@node.example.com:443?obfs=salamander&obfs-password=" + fakeNodeSecret,
		"tuic":          "tuic://u:" + fakeNodeSecret + "@node.example.com:443",
		"anytls":        "anytls://" + fakeNodeSecret + "@node.example.com:443",
		"vmess":         "vmess://" + encode(fmt.Sprintf(`{"add":"node.example.com","port":"443","id":%q,"net":"tcp"}`, fakeNodeSecret)),
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			for _, connector := range []string{config.BrowserConnectorXray, config.BrowserConnectorMihomo} {
				data, err := json.Marshal(BuildProxyDiagnostic(src, nil, "", BuildDiagnosticOptions{ConnectorType: connector}))
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(string(data), fakeNodeSecret) {
					t.Errorf("%s 的诊断信息里有密码: %s", connector, data)
				}
				if !strings.Contains(string(data), "node.example.com") {
					t.Errorf("%s 的诊断信息里应当有服务器地址: %s", connector, data)
				}
			}
		})
	}
	for name, src := range map[string]string{
		"ss 整段编码":    "ss://" + encode("aes-128-gcm:"+fakeNodeSecret+"@node.example.com:1"),
		"ss 账号编码":    "ss://" + encode("aes-128-gcm:"+fakeNodeSecret) + "@node.example.com:1",
		"解析不了的网址":    "socks5://u:" + fakeNodeSecret + "%zz@node.example.com:1",
		"解析不了的 YAML": "name: a: b\n password: " + fakeNodeSecret,
		"不是配置":       fakeNodeSecret,
	} {
		masked := maskProxyConfig(src)
		if strings.Contains(masked, fakeNodeSecret) || strings.Contains(masked, encode("aes-128-gcm:" + fakeNodeSecret)[:20]) {
			t.Errorf("%s: %s", name, masked)
		}
	}
}

// 密码里有没转义的字符时，报错要说清怎么改，不能把密码带出来。
func TestMuxParseErrorsHidePasswords(t *testing.T) {
	mgr := NewXrayManager(config.DefaultConfig(), t.TempDir())
	t.Cleanup(mgr.StopAll)
	singBox := NewSingBoxManager(config.DefaultConfig(), t.TempDir())
	t.Cleanup(singBox.StopAll)
	for _, suffix := range []string{"%zz", " x", "%", "/x", "#x"} {
		for _, scheme := range []string{"http", "https", "socks5", "trojan", "vless", "hysteria2", "tuic", "anytls", "ss"} {
			src := scheme + "://user:" + fakeNodeSecret + suffix + "@127.0.0.1:1"
			proxies := []config.BrowserProxy{{ProxyId: "p", ProxyConfig: src}}
			for _, connector := range []string{config.BrowserConnectorXray, config.BrowserConnectorMihomo} {
				texts := []string{}
				if ok, message := ValidateProxyConfigWithConnector(src, nil, "", connector); !ok {
					texts = append(texts, message)
				}
				speed := SpeedTestWithConnector("p", proxies, mgr, singBox, nil, nil, connector, &SpeedTestConfig{Timeout: 200e6, TCPTimeout: 2e9, URLs: []string{"http://127.0.0.1:1/"}})
				texts = append(texts, speed.Error, TestConnectivity("p", "", proxies, nil).Error)
				if _, err := FetchIPHealthInfo("p", proxies, mgr, singBox, nil, nil, connector, &IPHealthConfig{URL: "http://127.0.0.1:1/", Timeout: 200e6}); err != nil {
					texts = append(texts, err.Error())
				}
				data, _ := json.Marshal(BuildProxyDiagnostic(src, nil, "", BuildDiagnosticOptions{ConnectorType: connector}))
				texts = append(texts, string(data))
				for _, text := range texts {
					if strings.Contains(text, fakeNodeSecret) {
						t.Errorf("%s（%s）带出了密码: %s", src, connector, text)
					}
				}
			}
		}
	}
	if _, err := ParseProxyURL("http://u:a%zz@h:1"); err == nil || !strings.Contains(err.Error(), "转义") {
		t.Errorf("应当说明要转义: %v", err)
	}
}
