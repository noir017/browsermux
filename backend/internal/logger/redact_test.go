package logger

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestRedactProxyConfig(t *testing.T) {
	for src, want := range map[string]string{
		"":                                                "",
		"direct://":                                       "direct://",
		"http://proxy.example:8080":                       "http://proxy.example:8080",
		"http://user:PASS@proxy.example:8080":             "http://proxy.example:8080",
		"socks5://user:P@SS/1@10.0.0.1:1080":              "socks5://10.0.0.1:1080",
		"http://user:12/34@proxy.example:80":              "http://proxy.example:80",
		"SOCKS5://user:PASS@[2001:db8::1]:1080":           "socks5://[2001:db8::1]:1080",
		"trojan://PASS@proxy.example:443?password=PASS#n": "trojan://proxy.example:443",
		// 认不出主机的一律不留，宁可少记也不能漏出密码。
		"trojan://PASS@proxy.example:443#name@PASS": "trojan://***",
		"socks5://10.0.0.1:1080:user:PASS":          "socks5://***",
		"vmess://eyJpZCI6IlBBU1MifQ==":              "vmess://***",
		"ss://YWVzLTI1Ni1nY206UEFTUw==":             "ss://***",
		"chain+socks5://%7B%22first%22%3A%7B%7D%7D": "chain+socks5://***",
		"proxies:\n  - {password: PASS}":            "***",
		"proxy.example:8080:user:PASS":              "***",
	} {
		if got := RedactProxyConfig(src); got != want {
			t.Errorf("RedactProxyConfig(%q) = %q, want %q", src, got, want)
		}
	}
}

// 日志在写入前统一处理，调用方不用各自记得去掉密码。
func TestLogEntriesHideCredentials(t *testing.T) {
	Init(context.Background(), "info")
	GetMemoryWriter().Clear()
	New("Test").Info("使用 http://u:PASS@proxy.example:1",
		F("resolved_proxy_config", "proxies: [{password: PASS}]"),
		F("temporary_proxy_config", ""),
		F("proxy", "socks5://u:PASS@proxy.example:2"),
		F("args", "--a --proxy-server=http://u:PASS@proxy.example:3 --b"),
		F("managed_args", []string{"--proxy-server=http://u:PASS@proxy.example:4"}),
		F("error", errors.New(`parse "trojan://PASS@proxy.example:5?x=1": bad vmess://UEFTUw==`)),
		F("url", "https://site.example/@name?mail=a@b.example"),
		F("count", 3),
	)
	entries := GetMemoryWriter().GetEntries()
	raw, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if strings.Contains(text, "PASS") || strings.Contains(text, "UEFTUw") {
		t.Fatalf("日志里有密码: %s", text)
	}
	for _, keep := range []string{"proxy.example:1", "proxy.example:2", "--a --proxy-server=http://***@proxy.example:3 --b", "proxy.example:4", "proxy.example:5", "https://site.example/@name?mail=a@b.example", `"count":3`, `"temporary_proxy_config":""`} {
		if !strings.Contains(text, keep) {
			t.Errorf("日志里应保留 %s: %s", keep, text)
		}
	}
}
