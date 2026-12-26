package backend

import (
	"slices"
	"testing"
)

func TestMuxLaunchArgsCannotBypassProxy(t *testing.T) {
	cases := []struct {
		name          string
		args          []string
		want, removed []string
	}{
		{"关掉代理", []string{"--no-proxy-server", "--lang=en"}, []string{"--lang=en"}, []string{"--no-proxy-server"}},
		{"PAC 地址", []string{"--proxy-pac-url=http://a.test/x.pac", "--proxy-pac-url", "http://a.test/x.pac"}, nil, []string{"--proxy-pac-url"}},
		{"自动检测", []string{"--Proxy-Auto-Detect"}, nil, []string{"--proxy-auto-detect"}},
		{"单横线", []string{"-no-proxy-server", "-proxy-server=http://a.test:1"}, nil, []string{"--no-proxy-server", "--proxy-server"}},
		{"全部不走代理", []string{"--proxy-bypass-list=*"}, nil, []string{"--proxy-bypass-list"}},
		{"混在里面的星号", []string{"--proxy-bypass-list=localhost;*, http://*;*:443;*.*;*.corp.test"}, []string{"--proxy-bypass-list=localhost;*.corp.test"}, []string{"--proxy-bypass-list"}},
		{"正常使用不受影响", []string{"--proxy-bypass-list=localhost;*.corp.test;10.0.0.0/8", "/tmp/a.html", "https://a.test/"}, []string{"--proxy-bypass-list=localhost;*.corp.test;10.0.0.0/8", "/tmp/a.html", "https://a.test/"}, nil},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			got, removed := sanitizeManagedLaunchArgs(item.args)
			if !slices.Equal(got, item.want) || !slices.Equal(removed, item.removed) {
				t.Fatalf("得到 %q，去掉 %q；应当是 %q，去掉 %q", got, removed, item.want, item.removed)
			}
		})
	}
	report := (&App{}).buildBrowserFingerprintCapabilityReport("", "", []string{"--lang=en-US", "--no-proxy-server"})
	if slices.Contains(report.LaunchArgs, "--no-proxy-server") {
		t.Fatalf("指纹参数里的也要去掉: %q", report.LaunchArgs)
	}
}
