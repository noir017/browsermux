package proxy

import (
	"encoding/json"
	"errors"
	"net/url"
	"strings"

	"gopkg.in/yaml.v3"
)

const maskedValue = "***"

// errProxyURL 不带原因：标准库的报错里有完整地址，只取原因也可能带出密码的一部分，
// 例如密码里有 / 时会说端口 ":密码前半段" 无效。
var errProxyURL = errors.New("地址格式不对。账号或密码里有 %、空格、@、/、#、? 等字符时要先转义，例如 % 写成 %25、@ 写成 %40")

// ParseProxyURL 解析代理地址，失败时的报错不带出账号密码。报错会显示在界面、写进日志，也会随测速结果返回。
func ParseProxyURL(raw string) (*url.URL, error) {
	parsed, err := url.Parse(raw)
	if err != nil {
		return nil, errProxyURL
	}
	return parsed, nil
}

// SubscriptionHost 只留订阅地址的主机名，订阅地址里通常带令牌。
func SubscriptionHost(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Hostname() == "" {
		return maskedValue
	}
	return parsed.Hostname()
}

// isSecretNodeKey 是节点配置里整个键名才算敏感的字段。
func isSecretNodeKey(key string) bool {
	switch key {
	case "pass", "id", "uuid", "psk", "secret", "short-id", "short_id", "shortid":
		return true
	}
	return false
}

// maskNonURLConfig 处理不是普通网址的配置：Clash YAML、链式代理和把密码编码在正文里的链接。
// handled 为 false 时按网址处理。
func maskNonURLConfig(src string) (masked string, handled bool) {
	scheme, body, isURL := strings.Cut(src, "://")
	if !isURL || strings.ContainsAny(scheme, " \t\r\n:{\"'") {
		var payload interface{}
		if err := yaml.Unmarshal([]byte(src), &payload); err != nil {
			return maskedValue, true
		}
		if _, plain := payload.(string); plain || payload == nil {
			return maskedValue, true
		}
		data, err := yaml.Marshal(sanitizeDiagnosticValue(normalizeYAMLForMask(payload)))
		if err != nil {
			return maskedValue, true
		}
		return strings.TrimSpace(string(data)), true
	}
	scheme = strings.ToLower(scheme)
	switch scheme {
	case "http", "https", "socks5", "socks":
		return "", false // 只有密码敏感，账号保留，方便核对
	case "chain+socks5":
		if decoded, err := url.QueryUnescape(body); err == nil {
			return scheme + "://" + maskJSON([]byte(decoded)), true
		}
		return scheme + "://" + maskedValue, true
	case "vmess", "clash", "ssr":
		if decoded, err := decodeBase64String(strings.TrimSpace(body)); err == nil {
			return scheme + "://" + maskJSON(decoded), true
		}
		return scheme + "://" + maskedValue, true
	}
	// 其他协议 @ 前面整段都是密码或 UUID。
	at := strings.LastIndex(body, "@")
	if at < 0 {
		return scheme + "://" + maskedValue, true
	}
	parsed, err := url.Parse(scheme + "://" + body[at+1:])
	if err != nil {
		return scheme + "://" + maskedValue, true
	}
	query := parsed.Query()
	for key := range query {
		if isSensitiveDiagnosticKey(key) {
			query.Set(key, maskedValue)
		}
	}
	parsed.RawQuery = strings.ReplaceAll(query.Encode(), "%2A%2A%2A", maskedValue)
	return strings.Replace(parsed.String(), "://", "://"+maskedValue+"@", 1), true
}

func maskJSON(data []byte) string {
	var payload interface{}
	if err := json.Unmarshal(data, &payload); err != nil {
		return maskedValue
	}
	if _, ok := payload.(map[string]interface{}); !ok {
		return maskedValue
	}
	masked, err := json.Marshal(sanitizeDiagnosticValue(payload))
	if err != nil {
		return maskedValue
	}
	return string(masked)
}

// normalizeYAMLForMask 把 YAML 解出来的各种 map 统一成 map[string]interface{}，否则嵌套的字段打不了码。
func normalizeYAMLForMask(value interface{}) interface{} {
	switch item := value.(type) {
	case []interface{}:
		out := make([]interface{}, len(item))
		for index, child := range item {
			out[index] = normalizeYAMLForMask(child)
		}
		return out
	case map[string]interface{}, map[interface{}]interface{}:
		out := map[string]interface{}{}
		for key, child := range toStringMap(item) {
			out[key] = normalizeYAMLForMask(child)
		}
		return out
	}
	return value
}
