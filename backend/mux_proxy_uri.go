package backend

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// 有些订阅返回的是一行一个链接，不是 Clash YAML。这里把链接转成 Clash 节点，字段名以
// internal/proxy 读取 Clash 节点时用的为准。转不了的要数出来告诉用户，不能悄悄丢掉。

// skippedNodesKey 记在转换出来的 YAML 里：协议 → 跳过的数量。Clash 会忽略不认识的键。
const skippedNodesKey = "x-skipped-nodes"

var nodeURIPattern = regexp.MustCompile(`^([a-zA-Z][a-zA-Z0-9+.\-]*)://\S`)

// skippedURIKind 返回没有转换成功的链接是什么协议；不是节点链接时返回空。
func skippedURIKind(raw string) string {
	match := nodeURIPattern.FindStringSubmatch(raw)
	if match == nil {
		return ""
	}
	kind := strings.ToLower(match[1])
	if kind == "http" || kind == "https" { // 官网、群组等说明文字
		return ""
	}
	return kind
}

func skippedNodes(payload interface{}) map[string]int {
	skipped := map[string]int{}
	for kind, count := range toStringMap(toStringMap(payload)[skippedNodesKey]) {
		if number, err := strconv.Atoi(fmt.Sprint(count)); err == nil && number > 0 {
			skipped[kind] = number
		}
	}
	return skipped
}

func skippedNodeCount(skipped map[string]int) int {
	total := 0
	for _, count := range skipped {
		total += count
	}
	return total
}

func describeSkippedNodes(skipped map[string]int) string {
	parts := make([]string, 0, len(skipped))
	for kind, count := range skipped {
		parts = append(parts, fmt.Sprintf("%s %d 个", kind, count))
	}
	sort.Strings(parts)
	return strings.Join(parts, "、")
}

// checkSkippedNodes 服务端临时换了格式时，大部分节点认不出来，这时更新会把好好的节点都标成异常。
// 一直就有很多不支持的节点、但能用的没有变少，不算。
func checkSkippedNodes(skipped map[string]int, parsed int, current int) error {
	if count := skippedNodeCount(skipped); count > parsed && parsed < current {
		return fmt.Errorf("订阅里有 %d 个节点的格式不支持（%s），超过一半，没有更新，原来的节点保持不变", count, describeSkippedNodes(skipped))
	}
	return nil
}

func (a *App) activeSourceNodeCount(meta proxySourceMeta) int {
	count := 0
	for _, row := range a.getLatestProxies() {
		if proxySourceKey(row) == proxySourceMetaKey(meta) && !row.SourceMissing {
			count++
		}
	}
	return count
}

// canonicalClashContent 把老格式（Proxy、proxy 作键，或者整个文件就是节点列表）统一成 proxies。
// 导入窗口和刷新都只认 proxies，不统一的话能拉取、却解析出 0 个节点。
func canonicalClashContent(text string, payload interface{}) (string, interface{}) {
	fields := toStringMap(payload)
	if _, ok := fields["proxies"].([]interface{}); ok {
		return text, payload
	}
	result := map[string]interface{}{}
	if list, ok := payload.([]interface{}); ok {
		result["proxies"] = list
	} else {
		for key, value := range fields {
			if key != "proxy" && key != "Proxy" {
				result[key] = value
				continue
			}
			if list, ok := value.([]interface{}); ok {
				result["proxies"] = list
			}
		}
	}
	data, err := yaml.Marshal(result)
	if err != nil {
		return text, payload
	}
	return strings.TrimSpace(string(data)), result
}

// uriToClashNode 转换 vmess、vless、ss、hysteria2、tuic 链接。handled 为 false 表示不是这几种协议。
func uriToClashNode(raw string, index int) (node map[string]interface{}, handled bool) {
	scheme, _, _ := strings.Cut(raw, "://")
	switch strings.ToLower(scheme) {
	case "vmess":
		return vmessToClashNode(raw, index), true
	case "ss":
		return shadowsocksToClashNode(raw, index), true
	case "vless":
		return urlToClashNode(raw, index, "vless", vlessFields), true
	case "hysteria2", "hy2":
		return urlToClashNode(raw, index, "hysteria2", hysteria2Fields), true
	case "tuic":
		return urlToClashNode(raw, index, "tuic", tuicFields), true
	}
	return nil, false
}

func urlToClashNode(raw string, index int, kind string, fill func(node map[string]interface{}, u *url.URL, q url.Values) bool) map[string]interface{} {
	u, err := url.Parse(raw)
	if err != nil || u.User == nil {
		return nil
	}
	port, _ := strconv.Atoi(u.Port())
	if port == 0 && kind == "hysteria2" && u.Port() == "" {
		port = 443 // 规范里的默认端口
	}
	q := u.Query()
	node := clashNodeBase(proxyURIName(u, index), kind, u.Hostname(), port)
	if node == nil || !fill(node, u, q) {
		return nil
	}
	if uriBoolParam(q, "insecure", "allowInsecure", "allow_insecure", "skip-cert-verify") {
		node["skip-cert-verify"] = true
	}
	setNonEmpty(node, "client-fingerprint", firstNonEmptyQueryParam(q, "fp", "client-fingerprint"))
	if alpn := splitNonEmpty(q.Get("alpn")); len(alpn) > 0 {
		node["alpn"] = alpn
	}
	return node
}

func vlessFields(node map[string]interface{}, u *url.URL, q url.Values) bool {
	node["uuid"] = u.User.Username()
	if encryption := q.Get("encryption"); encryption != "" && encryption != "none" {
		return false
	}
	setNonEmpty(node, "flow", q.Get("flow"))
	setNonEmpty(node, "servername", firstNonEmptyQueryParam(q, "sni", "peer", "servername"))
	switch strings.ToLower(q.Get("security")) {
	case "", "none":
	case "tls":
		node["tls"] = true
	case "reality":
		node["tls"] = true
		reality := map[string]interface{}{}
		setNonEmpty(reality, "public-key", firstNonEmptyQueryParam(q, "pbk", "public-key", "publicKey"))
		setNonEmpty(reality, "short-id", firstNonEmptyQueryParam(q, "sid", "short-id", "shortId"))
		node["reality-opts"] = reality
	default:
		return false
	}
	return node["uuid"] != "" && applyURITransport(node, firstNonEmptyQueryParam(q, "type", "network"), q.Get("headerType"), q.Get("host"), q.Get("path"), q.Get("serviceName"))
}

func hysteria2Fields(node map[string]interface{}, u *url.URL, q url.Values) bool {
	password := u.User.Username()
	if extra, ok := u.User.Password(); ok {
		password += ":" + extra
	}
	node["password"] = password
	setNonEmpty(node, "sni", firstNonEmptyQueryParam(q, "sni", "peer"))
	setNonEmpty(node, "ports", firstNonEmptyQueryParam(q, "mport", "ports"))
	switch strings.ToLower(q.Get("obfs")) {
	case "", "none":
	case "salamander":
		node["obfs"], node["obfs-password"] = "salamander", q.Get("obfs-password")
	default:
		return false
	}
	return password != ""
}

func tuicFields(node map[string]interface{}, u *url.URL, q url.Values) bool {
	password, _ := u.User.Password()
	if password == "" {
		password = q.Get("password")
	}
	node["uuid"], node["password"] = u.User.Username(), password
	setNonEmpty(node, "sni", firstNonEmptyQueryParam(q, "sni", "peer", "servername"))
	setNonEmpty(node, "congestion-controller", firstNonEmptyQueryParam(q, "congestion_control", "congestion-control", "congestion_controller"))
	setNonEmpty(node, "udp-relay-mode", firstNonEmptyQueryParam(q, "udp_relay_mode", "udp-relay-mode"))
	return node["uuid"] != "" && password != ""
}

func vmessToClashNode(raw string, index int) map[string]interface{} {
	encoded, fragment, _ := strings.Cut(raw[len("vmess://"):], "#")
	decoded, ok := decodeBase64Text(encoded)
	if !ok {
		return nil
	}
	var fields map[string]interface{}
	if err := json.Unmarshal([]byte(decoded), &fields); err != nil {
		return nil
	}
	name := strings.TrimSpace(getMapString(fields, "ps"))
	if name == "" {
		name = proxyURIName(&url.URL{Fragment: fragment}, index)
	}
	port, _ := strconv.Atoi(getMapString(fields, "port"))
	node := clashNodeBase(name, "vmess", getMapString(fields, "add"), port)
	if node == nil || getMapString(fields, "id") == "" {
		return nil
	}
	node["uuid"], node["cipher"] = getMapString(fields, "id"), "auto"
	setNonEmpty(node, "cipher", getMapString(fields, "scy"))
	alterID, _ := strconv.Atoi(getMapString(fields, "aid"))
	node["alterId"] = alterID
	switch strings.ToLower(getMapString(fields, "tls")) {
	case "", "none", "false":
	case "tls", "true":
		node["tls"] = true
		setNonEmpty(node, "servername", getMapString(fields, "sni"))
		setNonEmpty(node, "client-fingerprint", getMapString(fields, "fp"))
		if alpn := splitNonEmpty(getMapString(fields, "alpn")); len(alpn) > 0 {
			node["alpn"] = alpn
		}
	default:
		return nil
	}
	path := getMapString(fields, "path")
	if !applyURITransport(node, getMapString(fields, "net"), getMapString(fields, "type"), getMapString(fields, "host"), path, path) {
		return nil
	}
	return node
}

// shadowsocksToClashNode 支持 ss://BASE64(加密:密码)@地址、ss://加密:密码@地址 和整段 BASE64 三种写法。
func shadowsocksToClashNode(raw string, index int) map[string]interface{} {
	body, fragment, _ := strings.Cut(raw[len("ss://"):], "#")
	if !strings.Contains(body, "@") {
		decoded, ok := decodeBase64Text(body)
		if !ok {
			return nil
		}
		at := strings.LastIndex(decoded, "@")
		if at < 0 {
			return nil
		}
		// 密码里可能有 / 等字符，不能直接当网址解析。
		body = shadowsocksCredential(decoded[:at]) + "@" + decoded[at+1:]
	}
	u, err := url.Parse("ss://" + body)
	if err != nil || u.User == nil {
		return nil
	}
	method, password := u.User.Username(), ""
	if plain, ok := u.User.Password(); ok {
		password = plain
	} else {
		decoded, ok := decodeBase64Text(method)
		if !ok {
			return nil
		}
		method, password, _ = strings.Cut(decoded, ":")
	}
	port, _ := strconv.Atoi(u.Port())
	node := clashNodeBase(proxyURIName(&url.URL{Fragment: unescapeFragment(fragment)}, index), "ss", u.Hostname(), port)
	if node == nil || method == "" || password == "" {
		return nil
	}
	node["cipher"], node["password"] = method, password
	if plugin := u.Query().Get("plugin"); plugin != "" && !applyShadowsocksPlugin(node, plugin) {
		return nil
	}
	return node
}

func shadowsocksCredential(value string) string {
	method, password, _ := strings.Cut(value, ":")
	return url.UserPassword(method, password).String()
}

func unescapeFragment(value string) string {
	if decoded, err := url.PathUnescape(value); err == nil {
		return decoded
	}
	return value
}

func applyShadowsocksPlugin(node map[string]interface{}, plugin string) bool {
	parts := strings.Split(plugin, ";")
	options := map[string]string{}
	for _, part := range parts[1:] {
		key, value, _ := strings.Cut(part, "=")
		options[key] = value
	}
	opts := map[string]interface{}{}
	switch parts[0] {
	case "obfs-local", "simple-obfs":
		node["plugin"] = "obfs"
		setNonEmpty(opts, "mode", options["obfs"])
		setNonEmpty(opts, "host", options["obfs-host"])
	case "v2ray-plugin":
		node["plugin"] = "v2ray-plugin"
		opts["mode"] = "websocket"
		setNonEmpty(opts, "host", options["host"])
		setNonEmpty(opts, "path", options["path"])
		if _, tls := options["tls"]; tls {
			opts["tls"] = true
		}
	default:
		return false
	}
	node["plugin-opts"] = opts
	return true
}

func clashNodeBase(name, kind, server string, port int) map[string]interface{} {
	if strings.TrimSpace(server) == "" || port < 1 || port > 65535 {
		return nil
	}
	return map[string]interface{}{"name": name, "type": kind, "server": server, "port": port, "udp": true}
}

// applyURITransport 只接受程序能正确处理的传输方式。其他的转过去也连不上，不如当成不支持。
func applyURITransport(node map[string]interface{}, network, header, host, path, service string) bool {
	switch strings.ToLower(network) {
	case "", "tcp", "raw":
		return header == "" || strings.EqualFold(header, "none")
	case "ws":
		opts := map[string]interface{}{}
		setNonEmpty(opts, "path", path)
		if host != "" {
			opts["headers"] = map[string]interface{}{"Host": host}
		}
		node["network"], node["ws-opts"] = "ws", opts
	case "grpc":
		node["network"], node["grpc-opts"] = "grpc", map[string]interface{}{"grpc-service-name": service}
	default:
		return false
	}
	return true
}

func setNonEmpty(target map[string]interface{}, key, value string) {
	if value = strings.TrimSpace(value); value != "" {
		target[key] = value
	}
}

func splitNonEmpty(value string) []interface{} {
	items := []interface{}{}
	for _, item := range strings.Split(value, ",") {
		if item = strings.TrimSpace(item); item != "" {
			items = append(items, item)
		}
	}
	return items
}
