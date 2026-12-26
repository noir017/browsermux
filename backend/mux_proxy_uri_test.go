package backend

import (
	"encoding/base64"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"

	"ant-chrome/backend/internal/browser"
	"ant-chrome/backend/internal/config"
	"ant-chrome/backend/internal/proxy"
	"ant-chrome/mux/proxytest"
)

// 用真实内核起六种协议的节点，把分享链接当订阅导入，每个节点都要能真的打开网页。
func TestMuxShareLinkSubscriptionWorksEndToEnd(t *testing.T) {
	singBox := proxytest.Kernel(t, "sing-box")
	links := proxytest.ShareLinks(t, singBox)
	origin := proxytest.NewOrigin(t)
	lines := []string{"官网 https://example.com", "https://t.me/example"}
	for _, link := range links {
		lines = append(lines, link)
	}
	sub := startSubscription(t, base64.StdEncoding.EncodeToString([]byte(strings.Join(lines, "\n"))))
	app := newProxyHealTestApp(t, nil, nil)
	app.config.Browser.SingBoxBinaryPath, app.config.Browser.XrayBinaryPath = singBox, proxytest.Kernel(t, "xray")
	app.xrayMgr, app.singboxMgr = proxy.NewXrayManager(app.config, app.appRoot), proxy.NewSingBoxManager(app.config, app.appRoot)
	t.Cleanup(app.xrayMgr.StopAll)
	t.Cleanup(app.singboxMgr.StopAll)

	result, err := app.BrowserProxyFetchClashByURL(sub.URL)
	if err != nil {
		t.Fatal(err)
	}
	if result["proxyCount"] != len(links) || len(result["skipped"].(map[string]int)) != 0 {
		t.Fatalf("应当导入 %d 个、没有跳过，实际 %v 个，跳过 %v", len(links), result["proxyCount"], result["skipped"])
	}
	payload, _ := parseClashPayload(result["content"].(string))
	for _, node := range parseClashNodes(payload) {
		t.Run(node.Name, func(t *testing.T) {
			if links[node.Name] == "" {
				t.Fatalf("节点名不对: %q", node.Name)
			}
			nodeConfig, err := clashNodeConfigYAML(node)
			if err != nil {
				t.Fatal(err)
			}
			url, _, _, err := app.acquireBrowserProxyBridge("p", "p", "", nodeConfig, nil, config.BrowserConnectorXray)
			if err != nil {
				t.Fatalf("%v\n%s", err, nodeConfig)
			}
			if body, err := proxytest.Get(url, origin.URL); err != nil || body != "ok" {
				t.Fatalf("节点不通: %q, %v\n%s", body, err, nodeConfig)
			}
		})
	}
}

func TestMuxShareLinkFields(t *testing.T) {
	const uuid = "00000000-0000-4000-8000-000000000001"
	cases := map[string]struct {
		link string
		want map[string]interface{}
	}{
		"vless reality": {
			"vless://" + uuid + "@[2001:db8::1]:443?security=reality&sni=a.test&fp=chrome&pbk=KEY&sid=ab&flow=xtls-rprx-vision&type=tcp#R",
			map[string]interface{}{"name": "R", "type": "vless", "server": "2001:db8::1", "port": 443, "uuid": uuid, "tls": true, "servername": "a.test", "client-fingerprint": "chrome", "flow": "xtls-rprx-vision", "reality-opts": map[string]interface{}{"public-key": "KEY", "short-id": "ab"}},
		},
		"vless grpc": {
			"vless://" + uuid + "@a.test:443?security=tls&type=grpc&serviceName=svc&alpn=h2,http/1.1#G",
			map[string]interface{}{"name": "G", "type": "vless", "server": "a.test", "port": 443, "uuid": uuid, "tls": true, "network": "grpc", "grpc-opts": map[string]interface{}{"grpc-service-name": "svc"}, "alpn": []interface{}{"h2", "http/1.1"}},
		},
		"ss 整段编码": {
			"ss://" + base64.StdEncoding.EncodeToString([]byte("chacha20-ietf-poly1305:p@/s:s@a.test:8388")) + "#S",
			map[string]interface{}{"name": "S", "type": "ss", "server": "a.test", "port": 8388, "cipher": "chacha20-ietf-poly1305", "password": "p@/s:s"},
		},
		"ss 明文和插件": {
			"ss://aes-128-gcm:p%2Fw@a.test:8388/?plugin=obfs-local%3Bobfs%3Dhttp%3Bobfs-host%3Db.test#P",
			map[string]interface{}{"name": "P", "type": "ss", "server": "a.test", "port": 8388, "cipher": "aes-128-gcm", "password": "p/w", "plugin": "obfs", "plugin-opts": map[string]interface{}{"mode": "http", "host": "b.test"}},
		},
		"hy2 默认端口和跳跃端口": {
			"hy2://user:pw@a.test?mport=20000-30000&insecure=1#H",
			map[string]interface{}{"name": "H", "type": "hysteria2", "server": "a.test", "port": 443, "password": "user:pw", "ports": "20000-30000", "skip-cert-verify": true},
		},
		"trojan 的 ws 参数": {
			"trojan://pw@a.test:443?type=ws&path=%2Fp&host=b.test#T",
			map[string]interface{}{"name": "T", "type": "trojan", "server": "a.test", "port": 443, "password": "pw", "network": "ws", "ws-opts": map[string]interface{}{"path": "/p", "headers": map[string]interface{}{"Host": "b.test"}}},
		},
	}
	for name, item := range cases {
		t.Run(name, func(t *testing.T) {
			node, ok := proxyURIToClashNode(item.link, 0)
			delete(node, "udp")
			if !ok || !reflect.DeepEqual(node, item.want) {
				t.Fatalf("得到 %v\n应当是 %v", node, item.want)
			}
		})
	}
}

// 转不了的要数出来，不能悄悄丢掉。
func TestMuxUnsupportedLinksAreReported(t *testing.T) {
	sub := startSubscription(t, strings.Join([]string{
		"trojan://pw@a.test:443#ok", "ssr://abc", "ssr://def", "vless://u@a.test:443?type=xhttp#x", "vmess://%%%", "剩余流量：88 GB", "https://t.me/x",
	}, "\n"))
	app := newProxyHealTestApp(t, nil, nil)
	result, err := app.BrowserProxyFetchClashByURL(sub.URL)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]int{"ssr": 2, "vless": 1, "vmess": 1}; result["proxyCount"] != 1 || !reflect.DeepEqual(result["skipped"], want) {
		t.Fatalf("导入 %v 个，跳过 %v，应当是 1 个和 %v", result["proxyCount"], result["skipped"], want)
	}
	sub.body.Store("ssr://abc\nssr://def")
	if _, err := app.BrowserProxyFetchClashByURL(sub.URL); err == nil || !strings.Contains(err.Error(), "ssr 2 个") {
		t.Fatalf("一个都不支持时应当说明是什么格式: %v", err)
	}
}

func sourceRows(app *App) (names []string) {
	for _, row := range app.getLatestProxies() {
		if row.SourceID != "" {
			names = append(names, fmt.Sprintf("%s 异常=%v", row.ProxyName, row.SourceMissing))
		}
	}
	sort.Strings(names)
	return names
}

// 服务端临时改了返回格式，大部分节点认不出来：按失败处理，不能把好好的节点标成异常。
func TestMuxRefreshStopsWhenMostNodesUnsupported(t *testing.T) {
	sub := startSubscription(t, "trojan://pw@a.test:443#甲\nssr://1\nssr://2\nssr://3")
	rows := []browser.Proxy{}
	for _, name := range []string{"甲", "乙", "丙"} {
		row := testProxyRow(name, name, testClashNode(t, name, map[string]interface{}{"type": "trojan", "password": "pw"}), "src-1")
		row.SourceURL = sub.URL
		rows = append(rows, row)
	}
	app := newProxyHealTestApp(t, rows, nil)
	before := sourceRows(app)
	if _, err := app.BrowserProxyRefreshSource("src-1", ""); err == nil || !strings.Contains(err.Error(), "ssr 3 个") {
		t.Errorf("应当按失败处理并说明原因: %v", err)
	}
	if after := sourceRows(app); !reflect.DeepEqual(before, after) {
		t.Errorf("原来的节点变了: %v → %v", before, after)
	}

	// 一直就只有一个能用的订阅，不受影响。
	if err := app.SaveBrowserProxies([]BrowserProxy{rows[0]}); err != nil {
		t.Fatal(err)
	}
	result, err := app.BrowserProxyRefreshSource("src-1", "")
	if err != nil || result.Skipped != 3 || result.NameMatched != 1 {
		t.Errorf("应当正常刷新并告诉跳过了几个: %+v, %v", result, err)
	}
}

// 用 Proxy 作键的老格式：能拉取，刷新也要能认。
func TestMuxLegacyProxyKeyCanRefresh(t *testing.T) {
	for name, body := range map[string]string{
		"Proxy":  "Proxy:\n  - {name: 甲, type: trojan, server: a.test, port: 443, password: pw}\ndns: {nameserver: [1.1.1.1]}\n",
		"proxy":  "proxy:\n  - {name: 甲, type: trojan, server: a.test, port: 443, password: pw}\n",
		"只有节点列表": "- {name: 甲, type: trojan, server: a.test, port: 443, password: pw}\n",
	} {
		t.Run(name, func(t *testing.T) {
			sub := startSubscription(t, body)
			row := testProxyRow("p1", "甲", testClashNode(t, "甲", map[string]interface{}{"type": "trojan", "password": "old"}), "src-1")
			row.SourceURL = sub.URL
			app := newProxyHealTestApp(t, []browser.Proxy{row}, nil)
			if result, err := app.BrowserProxyRefreshSource("src-1", ""); err != nil || result.NameMatched != 1 {
				t.Fatalf("应当能刷新: %+v, %v", result, err)
			}
			result, err := app.BrowserProxyFetchClashByURL(sub.URL)
			if err != nil || !strings.HasPrefix(result["content"].(string), "dns:") && !strings.HasPrefix(result["content"].(string), "proxies:") {
				t.Fatalf("导入窗口只认 proxies: %v, %v", result["content"], err)
			}
			if name == "Proxy" && !strings.Contains(fmt.Sprint(result["dnsServers"]), "1.1.1.1") {
				t.Errorf("dns 段丢了: %v", result["dnsServers"])
			}
		})
	}
}
