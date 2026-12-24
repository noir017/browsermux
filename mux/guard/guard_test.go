// Package guard 在合并上游后检查：上游有没有引入新的、可能只对某种内核有效的依赖。
//
// 这类问题合并时不会冲突，也不会编译失败，只会在用到其他内核时才出错。
// 检查失败不代表代码有错，只表示需要有人看一眼，再把结论写进 inventory.json 或内核描述文件。
package guard

import (
	_ "embed"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"ant-chrome/mux/kernel"
)

//go:embed inventory.json
var inventoryData []byte

type inventory struct {
	// Switches 是主程序用到的启动参数。
	//   browser      Chromium 通用参数，各内核都支持，适配器也要处理或忽略
	//   fingerprint  只对改指纹的内核有意义，每种内核都必须写明怎么处理
	//   other        不是传给浏览器的
	Switches map[string]string `json:"switches"`
	// Commands 是每个文件里启动外部程序的次数。
	Commands map[string]commandInfo `json:"commands"`
	// Dialers 是直接建立 WebSocket 连接的文件。
	Dialers map[string]string `json:"dialers"`
}

type commandInfo struct {
	Count int    `json:"count"`
	Note  string `json:"note"`
}

var (
	cdpPattern     = regexp.MustCompile("[\"'`]((?:Browser|Target|Page|Runtime|Network|Storage|Extensions|Emulation|DOM|Input|Fetch|Security|Log|Performance|SystemInfo|Accessibility|CSS|Overlay|IO|ServiceWorker)\\.[a-z][A-Za-z]+)[\"'`]")
	switchPattern  = regexp.MustCompile("[\"'`](--[a-z][a-z0-9-]+)")
	commandPattern = regexp.MustCompile(`exec\.Command(?:Context)?\(`)
	dialPattern    = regexp.MustCompile(`websocket\.(?:DefaultDialer|Dialer\{|Dial\()`)
)

// scan 返回每个匹配项出现在哪些文件里。
func scan(t *testing.T, pattern *regexp.Regexp) map[string][]string {
	t.Helper()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	found := map[string][]string{}
	visit := func(path string) {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		relative, _ := filepath.Rel(root, path)
		for _, match := range pattern.FindAllStringSubmatch(string(data), -1) {
			name := match[len(match)-1]
			found[name] = append(found[name], filepath.ToSlash(relative))
		}
	}
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, _ := filepath.Rel(root, path)
		name := entry.Name()
		if entry.IsDir() {
			switch filepath.ToSlash(relative) {
			case ".git", ".worktrees", "mux", "frontend", "build", "chrome", "data", "bin", "tools", "test":
				return filepath.SkipDir
			}
			return nil
		}
		// mux_ 开头的是我们自己的接入代码。
		source := strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") && !strings.HasPrefix(name, "mux_") ||
			strings.HasSuffix(name, ".cjs") && !strings.HasSuffix(name, ".test.cjs") ||
			name == "fingerprint_capabilities.json"
		if source {
			visit(path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func loadInventory(t *testing.T) inventory {
	t.Helper()
	var inv inventory
	decoder := json.NewDecoder(strings.NewReader(string(inventoryData)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&inv); err != nil {
		t.Fatal(err)
	}
	return inv
}

func TestEveryCDPMethodBelongsToACapability(t *testing.T) {
	found := scan(t, cdpPattern)
	if len(found) < 5 {
		t.Fatalf("只扫描到 %d 个 CDP 方法，扫描规则可能失效了", len(found))
	}
	for method, files := range found {
		if _, ok := kernel.CapabilityForMethod(method); !ok {
			t.Errorf("新用到的 CDP 方法 %s（%s）：\n"+
				"  请在 mux/kernel/capability.go 把它归到一项能力，并在 mux/kernel/check 里检测；\n"+
				"  再确认内核不支持时，用到它的功能会回退或者说明原因。", method, strings.Join(files, ", "))
		}
	}
}

func TestEverySwitchIsClassified(t *testing.T) {
	inv := loadInventory(t)
	found := scan(t, switchPattern)
	if len(found) < 20 {
		t.Fatalf("只扫描到 %d 个启动参数，扫描规则可能失效了", len(found))
	}
	for name, files := range found {
		if _, ok := inv.Switches[name]; !ok {
			t.Errorf("新用到的启动参数 %s（%s）：\n"+
				"  请在 mux/guard/inventory.json 里归类为 browser、fingerprint 或 other；\n"+
				"  归为 fingerprint 时，还要在每种内核的 kernel.json 里写明支持、改名还是不支持。", name, strings.Join(files, ", "))
		}
	}
	for name, kind := range inv.Switches {
		if !slices.Contains([]string{"browser", "fingerprint", "other"}, kind) {
			t.Errorf("%s 的分类 %q 无效", name, kind)
		}
		if _, ok := found[name]; !ok {
			t.Errorf("%s 已经没有代码使用，请从 inventory.json 删掉", name)
		}
	}
}

func TestEveryKernelHandlesFingerprintSwitches(t *testing.T) {
	inv := loadInventory(t)
	for _, spec := range kernel.NewRegistry().List() {
		if spec.Upstream() {
			continue
		}
		for name, kind := range inv.Switches {
			if kind != "fingerprint" {
				continue
			}
			if _, ok := spec.Rule(name); ok {
				continue
			}
			if spec.Fingerprint.Mode == kernel.FingerprintNone && kernel.IsFingerprintArg(name) {
				continue
			}
			t.Errorf("%s 没有写明怎么处理 %s", spec.ID, name)
		}
	}
}

// 启动浏览器和连接调试端口的位置必须经过内核层，新增一处就要确认它没有绕开。
func TestNoNewWayAroundKernelLayer(t *testing.T) {
	inv := loadInventory(t)
	commands := map[string]int{}
	for _, files := range scan(t, commandPattern) {
		for _, file := range files {
			// 代理模块只启动代理内核，与浏览器无关。
			if !strings.HasPrefix(file, "backend/internal/proxy/") {
				commands[file]++
			}
		}
	}
	for file, count := range commands {
		if known := inv.Commands[file]; count != known.Count {
			t.Errorf("%s 启动外部程序的次数是 %d，记录的是 %d：\n"+
				"  如果启动的是浏览器，要用 kernel.Spec.PrepareLaunch 准备参数；确认后更新 inventory.json。", file, count, known.Count)
		}
	}
	for file := range inv.Commands {
		if commands[file] == 0 {
			t.Errorf("%s 已经不启动外部程序，请从 inventory.json 删掉", file)
		}
	}
	dialers := map[string]bool{}
	for _, files := range scan(t, dialPattern) {
		for _, file := range files {
			dialers[file] = true
			if _, ok := inv.Dialers[file]; !ok {
				t.Errorf("%s 直接建立了 WebSocket 连接：如果连的是浏览器，请改用 app_cookie.go 里的 CDP 函数；确认后更新 inventory.json。", file)
			}
		}
	}
	for file := range inv.Dialers {
		if !dialers[file] {
			t.Errorf("%s 已经不建立 WebSocket 连接，请从 inventory.json 删掉", file)
		}
	}
}
