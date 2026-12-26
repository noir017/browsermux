package kernel

import (
	"slices"
	"strings"
)

const (
	// nonProxiedUDPArg 是 fingerprint-chromium 文档里的写法，其他内核会直接忽略它。
	nonProxiedUDPArg = "--disable-non-proxied-udp"
	webRTCPolicyArg  = "--webrtc-ip-handling-policy"
	webRTCProxyOnly  = webRTCPolicyArg + "=disable_non_proxied_udp"
)

// keepWebRTCInProxy 保证走代理时 WebRTC 也不直连。不写策略时默认会直连，网站能拿到真实 IP。
//
// 所有内核都补，不看类型：类型可能选错；fingerprint-chromium 自己的程序里也没有 --disable-non-proxied-udp，
// 只有 Chromium 的标准写法在哪种内核上都有效。Cloak、Clearcote 自带的 WebRTC 伪装不受影响。
//
// 实例自己写的其他策略一律换掉：用真实 Chromium 和假 STUN 测过，default、default_public_interface_only、
// default_public_and_private_interfaces 和写错的值都会绕过代理，网页能拿到本机地址。写了几遍时最后一个生效，
// 所以只留一个。不走代理时不动，以实例为准。
func keepWebRTCInProxy(args []string) []string {
	proxy := slices.IndexFunc(args, func(arg string) bool {
		return ArgKey(arg) == "--proxy-server" || ArgKey(arg) == "--proxy-pac-url"
	})
	if proxy < 0 {
		return args
	}
	if policies := slices.DeleteFunc(slices.Clone(args), func(arg string) bool { return !isWebRTCPolicy(arg) }); slices.Equal(policies, []string{webRTCProxyOnly}) {
		return args
	}
	kept := make([]string, 0, len(args)+1)
	for index, arg := range args {
		if !isWebRTCPolicy(arg) {
			kept = append(kept, arg)
		}
		if index == proxy {
			kept = append(kept, webRTCProxyOnly)
		}
	}
	return kept
}

// isWebRTCPolicy 认出所有写法。-name 和 --name 一样，/name 在 Windows 上也认；--force- 开头的是旧版本的写法。
func isWebRTCPolicy(arg string) bool {
	arg = strings.TrimSpace(arg)
	if !strings.HasPrefix(arg, "-") && !strings.HasPrefix(arg, "/") {
		return false
	}
	key := ArgKey("--" + strings.TrimLeft(arg, "-/"))
	return key == webRTCPolicyArg || key == "--force-webrtc-ip-handling-policy"
}
