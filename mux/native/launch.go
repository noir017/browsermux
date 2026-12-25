package native

import (
	"os"
	"os/exec"
	goruntime "runtime"
	"slices"
	"strconv"
	"strings"
)

// envMarker 标记由本程序打开的本机浏览器，停止时据此正常关闭，不强行结束。
// 环境变量会传给子进程，所以带上进程号，只认这一次运行打开的。
var envMarker = "BROWSERMUX_NATIVE=" + strconv.Itoa(os.Getpid())

// Controllable 表示当前系统能不能让脚本控制平时使用的浏览器。
//
// Chrome 136 起，使用默认数据目录时不再打开调试端口。Linux 上可以用环境变量改掉“默认目录”的位置，
// 原来的目录就不算默认目录了；Windows 和 macOS 没有这样的设置。
func Controllable() bool { return goruntime.GOOS == "linux" }

// Launch 是一次打开浏览器的选项。
type Launch struct {
	UserDir string
	URLs    []string
	// DebugPort 大于 0 时允许脚本通过这个端口控制浏览器。
	DebugPort int
	// ProxyServer 不为空时让整个浏览器走这个代理，格式同 --proxy-server。
	ProxyServer string
	// OtherConfigDir 是任意一个别的目录，允许控制时当作“默认目录”的位置，里面最多会有崩溃报告。
	OtherConfigDir string
}

// Build 返回打开浏览器的命令。没有允许控制、也没有代理时，和用户平时打开的完全一样，只多指定了用户。
func (b Browser) Build(launch Launch) (path string, args, env []string) {
	path, args = b.Command[0], slices.Clone(b.Command[1:])
	env = append(os.Environ(), envMarker)
	args = append(args, "--profile-directory="+launch.UserDir)
	if launch.DebugPort > 0 {
		args = append(args, "--user-data-dir="+b.DataDir, "--remote-debugging-port="+strconv.Itoa(launch.DebugPort))
		env = append(env, "CHROME_CONFIG_HOME="+launch.OtherConfigDir)
	}
	if launch.ProxyServer != "" {
		// WebRTC 默认会绕过代理，暴露真实 IP。
		args = append(args, "--proxy-server="+launch.ProxyServer, "--webrtc-ip-handling-policy=disable_non_proxied_udp")
	}
	for _, url := range launch.URLs {
		// 网址可能来自接口调用，不能让它变成启动参数。
		if url = strings.TrimSpace(url); url != "" && !strings.HasPrefix(url, "-") {
			args = append(args, url)
		}
	}
	return path, args, env
}

// Owns 表示这个进程是由 Build 的命令启动的。
func Owns(cmd *exec.Cmd) bool { return cmd != nil && slices.Contains(cmd.Env, envMarker) }
