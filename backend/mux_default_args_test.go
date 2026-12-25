package backend

import (
	"slices"
	"strings"
	"testing"

	"ant-chrome/mux/kernel/kerneltest"
)

// 新实例第一次启动就要带上设置里的默认启动参数。容器里少了 --no-sandbox，第一次一定启动不了。
func TestFirstStartUsesDefaultLaunchArgs(t *testing.T) {
	app, profile, logPath := newLifecycleTestApp(t, false)
	app.config.Browser.DefaultLaunchArgs = []string{"--disable-sync", "--no-sandbox"}
	for range 2 {
		if _, err := app.BrowserInstanceStart(profile.ProfileId); err != nil {
			t.Fatal(err)
		}
		if _, err := app.BrowserInstanceStop(profile.ProfileId); err != nil {
			t.Fatal(err)
		}
	}
	// 读内核版本时也会运行一次。
	launches := slices.DeleteFunc(kerneltest.Launches(t, logPath), func(args []string) bool { return slices.Contains(args, "--version") })
	if len(launches) != 2 {
		t.Fatalf("启动了 %d 次", len(launches))
	}
	for i, args := range launches {
		// 每次分配的调试端口不同。
		launches[i] = slices.DeleteFunc(args, func(arg string) bool { return strings.HasPrefix(arg, "--remote-debugging-port=") })
	}
	if !slices.Contains(launches[0], "--no-sandbox") || !slices.Equal(launches[0], launches[1]) {
		t.Errorf("两次启动的参数应当一样，并带上默认参数:\n%q\n%q", launches[0], launches[1])
	}
}
