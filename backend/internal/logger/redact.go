package logger

import (
	"fmt"
	"regexp"
	"strings"
)

// 日志写入前统一去掉代理的账号密码，新增的日志也会经过这里，不用每个调用方各自处理。

const redacted = "***"

var (
	proxyHostPattern = regexp.MustCompile(`^(?:[A-Za-z0-9._-]+|\[[0-9A-Fa-f:.]+\]):\d{1,5}$`)
	// userinfoPattern 匹配网址里 @ 前面的账号密码。
	userinfoPattern = regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://)[^\s/?#"']*@`)
	// encodedProxyPattern 匹配把密码编码在正文里的代理地址。
	encodedProxyPattern = regexp.MustCompile(`(?i)\b(?:vmess|ssr|ss|clash|chain\+socks5)://[^\s"']+`)
)

// RedactProxyConfig 只留下代理的协议和主机，其余都去掉。
// 代理配置有网址、编码后的正文、YAML 等多种写法，认不出主机时只留协议。
func RedactProxyConfig(proxyConfig string) string {
	proxyConfig = strings.TrimSpace(proxyConfig)
	if proxyConfig == "" {
		return ""
	}
	scheme, rest, ok := strings.Cut(proxyConfig, "://")
	if !ok || strings.ContainsAny(scheme, " \t\r\n:{\"'") {
		return redacted
	}
	prefix := strings.ToLower(scheme) + "://"
	if rest == "" {
		return prefix
	}
	// 先去掉最后一个 @ 前面的内容：没有编码的密码里可能有 / 和 @。
	host := rest[strings.LastIndexByte(rest, '@')+1:]
	if end := strings.IndexAny(host, "/?#"); end >= 0 {
		host = host[:end]
	}
	if !proxyHostPattern.MatchString(host) {
		return prefix + redacted
	}
	return prefix + host
}

// RedactText 去掉一段文字里各个网址带的账号密码，其余内容不变。
func RedactText(text string) string {
	if !strings.Contains(text, "://") {
		return text
	}
	text = userinfoPattern.ReplaceAllString(text, "${1}"+redacted+"@")
	return encodedProxyPattern.ReplaceAllStringFunc(text, func(match string) string {
		if strings.Contains(match, "@") {
			return match // 账号密码写在 @ 前面，上面已经处理
		}
		scheme, _, _ := strings.Cut(match, "://")
		return scheme + "://" + redacted
	})
}

func redactEntry(entry *LogEntry) {
	if entry == nil {
		return
	}
	entry.Message = RedactText(entry.Message)
	entry.Error = RedactText(entry.Error)
	for key, value := range entry.Fields {
		entry.Fields[key] = redactField(key, value)
	}
}

func redactField(key string, value interface{}) interface{} {
	switch v := value.(type) {
	case string:
		if strings.Contains(strings.ToLower(key), "proxy_config") {
			return RedactProxyConfig(v)
		}
		return RedactText(v)
	case error:
		return RedactText(fmt.Sprint(v))
	case []string:
		out := make([]string, len(v))
		for i, item := range v {
			out[i] = RedactText(item)
		}
		return out
	}
	return value
}
