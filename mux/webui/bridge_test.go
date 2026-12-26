package webui

import (
	"os/exec"
	"strconv"
	"strings"
	"testing"
)

// 注入脚本在网页里运行，用 Node 测试。
func TestBridgeScript(t *testing.T) {
	version, err := exec.Command("node", "--version").Output()
	if err != nil {
		t.Skipf("没有 Node: %v", err)
	}
	major, _, _ := strings.Cut(strings.TrimPrefix(string(version), "v"), ".")
	if number, _ := strconv.Atoi(major); number < 20 {
		t.Skipf("Node 太旧: %s", version)
	}
	if output, err := exec.Command("node", "--test", "bridge.test.cjs", "frontend.test.cjs").CombinedOutput(); err != nil {
		t.Errorf("%v\n%s", err, output)
	}
}
