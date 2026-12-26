package proxy

import (
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

// macOS 上没有实机，用 ps 和 lsof 的输出格式检查判断规则；Linux 的真实进程见 backend 的 TestMuxResidualConnectorsAreStopped。
func TestMuxResidualConnectorRules(t *testing.T) {
	const root = "/Users/me/Library/Application Support/BrowserMux/data"
	key := "/0123abcd"
	output := `
    1     0 /sbin/launchd
  100     1 /Apps/Browser Mux/bin/xray run -c ` + root + `/_xray` + key + `/xray-config.json
  101     1 /Apps/Browser Mux/bin/sing-box run -c ` + root + `/_singbox` + key + `/singbox-config.json
  102     1 /Apps/Browser Mux/bin/mihomo -f ` + root + `/_mihomo` + key + `/mihomo-config.yaml -d ` + root + `/_mihomo` + key + `
  103     1 /Apps/Browser Mux/bin/mieru run
  200    50 /Apps/Browser Mux/bin/xray run -c ` + root + `/_xray/0123abce/xray-config.json
  201     1 /usr/local/bin/xray run -c /etc/xray/xray-config.json
  202     1 /usr/local/bin/xray run -c /other/_xray` + key + `/xray-config.json
  203     1 vim ` + root + `/_xray` + key + `/xray-config.json
  204     1 /usr/local/bin/mieru run
  205     1 /bin/sh run
  206     1 tail -f ` + root + `/_mihomo` + key + `/mihomo-config.yaml
  207     1 less -f ` + root + `/_xray` + key + `/xray-config.json
  208     1 less -f ` + root + `/_singbox` + key + `/singbox-config.json
  210    50 /bin/sh /home/me/xray-wrapper run -c ` + root + `/_xray` + key + `/xray-config.json
  211   210 /usr/local/bin/xray run -c ` + root + `/_xray` + key + `/xray-config.json
  300     1 /Applications/Google Chrome.app/Contents/MacOS/Google Chrome --proxy-server=socks5://127.0.0.1:1081 --user-data-dir=/x
  301     1 /Applications/Google Chrome.app/Contents/MacOS/Google Chrome --proxy-server=http://node.example.com:8080
`
	workdirs := []string{root + "/_xray", root + "/_singbox", root + "/_mihomo", filepath.FromSlash("/state/data/tmp/mieru")}
	cwd := func(pid int) string {
		return map[int]string{103: "/state/data/tmp/mieru/0123abcd", 204: "/home/me"}[pid]
	}
	processes := parseProcessList(output)
	pids := []int{}
	for _, item := range residualConnectors(processes, workdirs, 50, cwd) {
		pids = append(pids, item.pid)
	}
	if want := []int{100, 101, 102, 103}; !slices.Equal(pids, want) {
		t.Errorf("认出来的是 %v，应为 %v", pids, want)
	}
	if used := browserProxyPorts(processes); !maps.Equal(used, map[int]bool{1081: true}) {
		t.Errorf("浏览器在用的本机端口是 %v，应为 1081", used)
	}
	if ports := parseLsofPorts("p103\nf5\nn127.0.0.1:1080\nf6\nn[::1]:1080\nf7\nn*:2090\n"); !reflect.DeepEqual(ports, []int{1080, 2090}) {
		t.Errorf("监听的端口是 %v", ports)
	}
	if dir := parseLsofWorkdir("p103\nfcwd\nn" + root + "/x\n"); dir != root+"/x" {
		t.Errorf("工作目录是 %q", dir)
	}
}
