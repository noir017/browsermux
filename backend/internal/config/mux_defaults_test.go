package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// 内核只认 windows、linux、macos。写成别的会被忽略，露出本机的真实平台。
func TestDefaultPlatformIsKnownToKernels(t *testing.T) {
	known := []string{"--fingerprint-platform=windows", "--fingerprint-platform=linux", "--fingerprint-platform=macos"}
	for goos, want := range map[string]string{"windows": known[0], "linux": known[1], "darwin": known[2]} {
		if args := defaultFingerprintArgsForOS(goos); !slices.Contains(args, want) {
			t.Errorf("%s 的默认参数 %q，应包含 %s", goos, args, want)
		}
	}
	files, err := filepath.Glob("../../../publish/config.init*.yaml")
	if err != nil || len(files) == 0 {
		t.Fatalf("没有找到发布用的初始配置: %v", err)
	}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(data), "\n") {
			arg := strings.Trim(strings.TrimPrefix(strings.TrimSpace(line), "- "), `"' `)
			if strings.HasPrefix(arg, "--fingerprint-platform=") && !slices.Contains(known, arg) {
				t.Errorf("%s 里的 %s 没有内核认识", filepath.Base(file), arg)
			}
		}
	}
}
