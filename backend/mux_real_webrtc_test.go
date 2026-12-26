package backend

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ant-chrome/backend/internal/browser"
	"ant-chrome/backend/internal/config"
	"ant-chrome/mux/kernel"
	"ant-chrome/mux/proxytest"
)

// TestRealKernelsWebRTC 用真实内核确认走代理时 WebRTC 不会直连，环境变量的用法见 TestRealKernels。
//
// 只看命令行不够：不认识的参数内核会直接忽略。这里数本机 UDP 服务器实际收到的包，
// 并先测一次直连：直连时收不到包，说明测法失效，后面的 0 没有意义。
func TestRealKernelsWebRTC(t *testing.T) {
	list := os.Getenv("BROWSERMUX_REAL_KERNELS")
	if list == "" {
		t.Skip("没有设置 BROWSERMUX_REAL_KERNELS")
	}
	for _, entry := range strings.Split(list, ",") {
		id, dir, ok := strings.Cut(strings.TrimSpace(entry), "=")
		if !ok {
			t.Fatalf("BROWSERMUX_REAL_KERNELS 格式错误: %q", entry)
		}
		t.Run(id, func(t *testing.T) { testRealKernelWebRTC(t, id, dir) })
	}
}

func testRealKernelWebRTC(t *testing.T, id, coreDir string) {
	root := realKernelRoot(t)
	// 照 docs/kernels.md 的例子写的描述文件，没有提到 WebRTC。
	kernelDir := filepath.Join(root, "data", "kernels", "mine")
	if err := os.MkdirAll(kernelDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(kernelDir, "kernel.json"), []byte(`{"id":"mine","name":"Mine",
		"executable":{"linux":["chrome"],"windows":["chrome.exe"],"darwin":["Chromium.app/Contents/MacOS/Chromium","Google Chrome.app/Contents/MacOS/Google Chrome"]},
		"version":{"command":true},"fingerprint":{"mode":"none"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	app := NewApp(root)
	app.config = config.DefaultConfig()
	app.config.Browser.DefaultStartURLs = []string{}
	app.browserMgr = browser.NewManager(app.config, root)
	app.muxInitKernels()
	t.Cleanup(func() { kernel.Default().LoadDir(filepath.Join(root, "none")) })

	var proxied atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Host != "webrtc.test" {
			http.Error(w, "测试代理不转发其他网址", http.StatusBadGateway)
			return
		}
		proxied.Add(1)
		_, _ = io.WriteString(w, "<!doctype html><title>webrtc</title>")
	}))
	defer proxy.Close()

	generic := []string{"--disable-non-proxied-udp"}
	none := []string{"--lang=en-US"} // 一个参数都不填时会补上默认参数，其中就有 WebRTC 的
	for _, item := range []struct {
		name, backend, proxy string
		args                 []string
		leaks                bool
	}{
		{"直连对照", id, "direct://", []string{"--webrtc-ip-handling-policy=default"}, true},
		{"默认参数", id, proxy.URL, generic, false},
		{"没有写 WebRTC 参数", id, proxy.URL, none, false},
		{"类型错认成 fingerprint-chromium", kernel.FingerprintChromium, proxy.URL, generic, false},
		{"照文档加的内核", "mine", proxy.URL, generic, false},
		{"照文档加的内核，没有写 WebRTC 参数", "mine", proxy.URL, none, false},
		// 实例自己选了会直连的策略，走代理时也不能露出 IP。
		{"选了只用默认网卡", id, proxy.URL, []string{"--webrtc-ip-handling-policy=default_public_interface_only"}, false},
		{"选了默认网卡加内网地址", id, proxy.URL, []string{"--webrtc-ip-handling-policy=default_public_and_private_interfaces"}, false},
		{"选了不限制", id, proxy.URL, []string{"--webrtc-ip-handling-policy=default"}, false},
		{"值写错了", id, proxy.URL, []string{"--webrtc-ip-handling-policy=disable-non-proxied-udp"}, false},
		{"单横线", id, proxy.URL, []string{"-webrtc-ip-handling-policy=default"}, false},
		{"写了两次", id, proxy.URL, []string{"--webrtc-ip-handling-policy=disable_non_proxied_udp", "--webrtc-ip-handling-policy=default"}, false},
		{"旧写法", id, proxy.URL, []string{"--force-webrtc-ip-handling-policy=default"}, false},
		{"代理断开以后", id, proxy.URL, []string{"--webrtc-ip-handling-policy=default_public_interface_only"}, false}, // 会关掉代理，放在最后
	} {
		t.Run(item.name, func(t *testing.T) {
			app.browserMgr.CoreDAO = &browserCoreDAOStub{list: []browser.Core{{CoreId: "k", CoreName: id, CorePath: coreDir, CoreBackend: item.backend, IsDefault: true}}}
			profile := &BrowserProfile{
				ProfileId: "p", ProfileName: "p", CoreId: "k", UserDataDir: "p", ProxyMode: browser.ProxyModeLocal, ProxyConfig: item.proxy,
				LaunchArgs:      append(append([]string{}, app.config.Browser.DefaultLaunchArgs...), strings.Fields(os.Getenv("BROWSERMUX_REAL_KERNEL_ARGS"))...),
				FingerprintArgs: item.args,
			}
			app.browserMgr.Profiles[profile.ProfileId] = profile
			started, err := app.BrowserInstanceStart(profile.ProfileId)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if _, err := app.BrowserInstanceStop(profile.ProfileId); err != nil {
					t.Error(err)
				}
			}()
			before := proxied.Load()
			packets, leaked, detail := countDirectUDP(t, started.DebugPort, item.proxy != "direct://")
			if item.proxy != "direct://" && proxied.Load() == before {
				t.Fatal("网页没有走测试代理，结果没有意义")
			}
			t.Logf("直连 UDP 包 %d 个，网页拿到的本机地址 %v，%s", packets, leaked, detail)
			if item.leaks && (packets == 0 || len(leaked) == 0) {
				t.Fatal("直连时也收不到 UDP 包，或者网页拿不到地址，测法失效")
			}
			if !item.leaks && (packets > 0 || len(leaked) > 0) {
				t.Errorf("走代理时 WebRTC 仍然直连，真实 IP 会暴露\n启动参数: %q", started.LastLaunchArgs)
			}
			if item.name != "代理断开以后" {
				return
			}
			proxy.CloseClientConnections()
			proxy.Close()
			if packets, leaked, detail := countDirectUDP(t, started.DebugPort, false); packets > 0 || len(leaked) > 0 {
				t.Errorf("代理断开以后 WebRTC 直连了：%d 个包，%s", packets, detail)
			}
		})
	}
}

// realKernelRoot 返回临时数据目录。浏览器退出后子进程还会写一会儿文件，t.TempDir 只删一次，会误报失败。
func realKernelRoot(t *testing.T) string {
	t.Helper()
	root, err := os.MkdirTemp("", "browsermux-real-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for range 50 {
			if err = os.RemoveAll(root); err == nil {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Errorf("删除临时目录: %v", err)
	})
	return root
}

// countDirectUDP 让网页向本机的假 STUN 建立 WebRTC 连接，返回绕过代理直接到达的包数，和网页因此拿到的本机地址。
func countDirectUDP(t *testing.T, debugPort int, throughProxy bool) (packets int32, leaked []string, detail string) {
	t.Helper()
	stun := proxytest.NewSTUN(t)
	servers, local := []string{fmt.Sprintf("'stun:127.0.0.1:%d'", stun.Port)}, []string{}
	addrs, _ := net.InterfaceAddrs()
	for _, addr := range addrs {
		if ip, ok := addr.(*net.IPNet); ok && ip.IP.To4() != nil && !ip.IP.IsLoopback() {
			servers = append(servers, fmt.Sprintf("'stun:%s:%d'", ip.IP, stun.Port))
			local = append(local, ip.IP.String())
		}
	}
	if throughProxy {
		if _, err := cdpCall(debugPort, "Page.navigate", map[string]any{"url": "http://webrtc.test/"}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Second)
	}
	result, err := cdpCall(debugPort, "Runtime.evaluate", map[string]any{"awaitPromise": true, "returnByValue": true, "expression": `new Promise(resolve => {
		const found = []
		const pc = new RTCPeerConnection({ iceServers: [{ urls: [` + strings.Join(servers, ",") + `] }] })
		pc.onicecandidate = event => { if (event.candidate) found.push(event.candidate.candidate.split(' ').slice(2, 8).join(' ')) }
		pc.createDataChannel('x')
		pc.createOffer().then(offer => pc.setLocalDescription(offer))
		setTimeout(() => { pc.close(); resolve('候选地址 ' + JSON.stringify(found)) }, 3000)
	})`})
	if err != nil {
		t.Fatal(err)
	}
	detail = fmt.Sprint(result)
	for _, ip := range local {
		if strings.Contains(detail, " "+ip+" ") {
			leaked = append(leaked, ip)
		}
	}
	return stun.Packets(), leaked, detail
}
