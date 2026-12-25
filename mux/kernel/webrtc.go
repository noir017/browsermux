package kernel

import "slices"

const (
	// nonProxiedUDPArg 是 fingerprint-chromium 文档里的写法，其他内核会直接忽略它。
	nonProxiedUDPArg = "--disable-non-proxied-udp"
	webRTCPolicyArg  = "--webrtc-ip-handling-policy"
	webRTCProxyOnly  = webRTCPolicyArg + "=disable_non_proxied_udp"
)

// keepWebRTCInProxy 给走代理的命令行补上 WebRTC 策略：不写的话 WebRTC 默认会直连，网站能拿到真实 IP。
//
// 所有内核都补，不看类型：类型可能选错；fingerprint-chromium 自己的程序里也没有 --disable-non-proxied-udp，
// 只有 Chromium 的标准写法在哪种内核上都有效。Cloak、Clearcote 自带的 WebRTC 伪装不受影响。
// 用户写明了策略时以用户为准。
func keepWebRTCInProxy(args []string) []string {
	proxy := -1
	for index, arg := range args {
		switch ArgKey(arg) {
		case webRTCPolicyArg:
			return args
		case "--proxy-server", "--proxy-pac-url":
			proxy = index
		}
	}
	if proxy < 0 {
		return args
	}
	return slices.Insert(slices.Clone(args), proxy+1, webRTCProxyOnly)
}
