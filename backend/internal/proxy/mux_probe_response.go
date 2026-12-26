package proxy

import (
	"bytes"
	"fmt"
	"net"
	"net/url"
	"strings"
)

// 代理欠费或要求登录时，常对所有请求返回 200 加一个提示页。只看“有没有正常应答”会把它当成好节点，
// 而且它的延迟还特别低，会被优先选中。

// checkProbeStatus 检查测速地址的状态码。generate_204 这类地址正常只会返回 204。
func checkProbeStatus(targetURL string, status int) error {
	parsed, err := url.Parse(strings.TrimSpace(targetURL))
	if err == nil && (strings.HasSuffix(parsed.Path, "/generate_204") || strings.HasSuffix(parsed.Path, "/gen_204")) {
		if status == 204 {
			return nil
		}
		return fmt.Errorf("HTTP %d，正常应当是 204，可能是代理的登录页或欠费页", status)
	}
	if status < 200 || status >= 300 {
		return fmt.Errorf("HTTP %d", status)
	}
	return nil
}

// checkProbeBody 检查内置的几个地址返回的内容，其他地址不知道应当返回什么，不检查。
func checkProbeBody(targetURL string, body []byte) error {
	want := ""
	switch {
	case strings.HasSuffix(targetURL, "/cdn-cgi/trace"):
		want = "ip="
	case strings.HasSuffix(targetURL, "/connecttest.txt"):
		want = "Microsoft Connect Test"
	}
	if want != "" && !bytes.Contains(body, []byte(want)) {
		return fmt.Errorf("返回的内容不对，可能是代理的登录页或欠费页")
	}
	return nil
}

func speedTestStatusError(targetURL string, status int, cfg *SpeedTestConfig) error {
	if cfg == nil || len(cfg.ExpectedStatus) == 0 {
		return checkProbeStatus(targetURL, status)
	}
	if speedTestStatusOK(status, cfg) {
		return nil
	}
	return fmt.Errorf("HTTP %d", status)
}

// requireIP 出口检测的返回里必须有 IP。各家接口的字段名不同，统一放到 ip 里。
func requireIP(result map[string]interface{}) error {
	for _, key := range []string{"ip", "query", "origin", "ipAddress", "ip_address", "ip_addr", "address"} {
		value := strings.TrimSpace(mapString(result, key))
		if first, _, ok := strings.Cut(value, ","); ok {
			value = strings.TrimSpace(first)
		}
		if net.ParseIP(value) != nil {
			result["ip"] = value
			return nil
		}
	}
	return fmt.Errorf("返回的内容里没有 IP，可能是代理的登录页或欠费页，或者检测地址不对")
}
