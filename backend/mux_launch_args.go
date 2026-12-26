package backend

import (
	"regexp"
	"strings"
)

const proxyBypassListSwitch = "--proxy-bypass-list"

// 匹配所有网址的写法，例如 *、*.*、http://*、*:443。
var bypassEverythingPattern = regexp.MustCompile(`^(?:[a-z][a-z0-9+.\-]*://)?[*.]+(?::[\d*]+)?$`)

// normalizeSwitchPrefix 把 -name 和 /name 统一成 --name，Chromium 都认（/ 只在 Windows 上）。
func normalizeSwitchPrefix(arg string) string {
	if strings.HasPrefix(arg, "-") || strings.HasPrefix(arg, "/") {
		return "--" + strings.TrimLeft(arg, "-/")
	}
	return arg
}

// limitProxyBypass 去掉“不走代理的网址”里匹配所有网址的项，否则等于没有代理；其他项照常保留。
func limitProxyBypass(arg string) (limited string, changed bool) {
	name, value, ok := strings.Cut(normalizeSwitchPrefix(arg), "=")
	if !ok || !strings.EqualFold(name, proxyBypassListSwitch) {
		return arg, false
	}
	kept := []string{}
	for _, rule := range strings.FieldsFunc(value, func(r rune) bool { return r == ';' || r == ',' }) {
		if rule = strings.TrimSpace(rule); rule == "" {
			continue
		}
		if bypassEverythingPattern.MatchString(strings.ToLower(rule)) {
			changed = true
			continue
		}
		kept = append(kept, rule)
	}
	if !changed {
		return arg, false
	}
	if len(kept) == 0 {
		return "", true
	}
	return proxyBypassListSwitch + "=" + strings.Join(kept, ";"), true
}

// unreachableProxyArg 指向一个没有服务的端口。不知道该用哪个代理时用它：
// 浏览器还开着就由它自己接手，参数不起作用；已经退出的话，新开的浏览器打不开网页，但不会直连。
const unreachableProxyArg = "--proxy-server=socks5://127.0.0.1:9"

// runningProxyArgs 返回实例正在使用的代理参数，再开窗口时带上。
func runningProxyArgs(profile *BrowserProfile) []string {
	args, known := []string{}, false
	for _, arg := range profile.LastLaunchArgs {
		name, _, _ := strings.Cut(normalizeSwitchPrefix(arg), "=")
		switch strings.ToLower(name) {
		case "--proxy-server", "--no-proxy-server":
			known = true
		case proxyBypassListSwitch, "--webrtc-ip-handling-policy", "--force-webrtc-ip-handling-policy", "--disable-non-proxied-udp":
		default:
			continue
		}
		args = append(args, arg)
	}
	switch {
	case known:
		return args
	case isDirectProxy(profile.ProxyConfig):
		return append(args, "--no-proxy-server")
	default:
		return append(args, unreachableProxyArg)
	}
}
