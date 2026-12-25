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
