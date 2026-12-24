package wailshost

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"ant-chrome/mux/webui"
)

// Wails 从 ctx 里取出对象后会做类型断言，接口对不上就会崩溃。升级 Wails 后先看这个测试。
func TestWrapSatisfiesWailsRuntime(t *testing.T) {
	quit := false
	ctx := Wrap(context.Background(), func() *webui.Call { return nil }, func() { quit = true })

	runtime.WindowCenter(ctx)
	runtime.WindowShow(ctx)
	runtime.BrowserOpenURL(ctx, "https://example.com")
	if !runtime.WindowIsNormal(ctx) {
		t.Error("没有桌面窗口时应视为普通窗口")
	}
	if _, err := runtime.OpenFileDialog(ctx, runtime.OpenDialogOptions{}); err == nil {
		t.Error("没有桌面窗口、又不是网页调用时，应当报错而不是返回空路径")
	}
	if _, err := runtime.MessageDialog(ctx, runtime.MessageDialogOptions{Type: runtime.QuestionDialog}); err == nil {
		t.Error("没有人能回答时应当报错")
	}
	runtime.Quit(ctx)
	if !quit {
		t.Error("退出请求没有送达")
	}

	// 已经有桌面窗口时，退出应交给它处理。
	inner := &recorder{}
	ctx = Wrap(context.WithValue(context.Background(), contextKey, desktop(inner)), func() *webui.Call { return nil }, nil)
	runtime.Quit(ctx)
	if path, err := runtime.SaveFileDialog(ctx, runtime.SaveDialogOptions{}); err != nil || path != "desktop" || !inner.quit {
		t.Errorf("应当照常使用桌面窗口: %q %v %v", path, err, inner.quit)
	}
}

type recorder struct {
	noDesktop
	quit bool
}

func (r *recorder) Quit() { r.quit = true }
func (r *recorder) SaveFileDialog(runtime.SaveDialogOptions) (string, error) {
	return "desktop", nil
}

// desktop 多写或少写一个方法，都会让真实的桌面窗口对不上，所以和 Wails 源码逐个核对。
func TestDesktopMatchesWailsFrontend(t *testing.T) {
	output, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/wailsapp/wails/v2").Output()
	if err != nil {
		t.Skipf("找不到 Wails 源码: %v", err)
	}
	path := filepath.Join(strings.TrimSpace(string(output)), "internal", "frontend", "frontend.go")
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	ast.Inspect(file, func(node ast.Node) bool {
		if spec, ok := node.(*ast.TypeSpec); ok && spec.Name.Name == "Frontend" {
			for _, method := range spec.Type.(*ast.InterfaceType).Methods.List {
				want = append(want, method.Names[0].Name)
			}
		}
		return true
	})
	var got []string
	for index := range reflect.TypeFor[desktop]().NumMethod() {
		got = append(got, reflect.TypeFor[desktop]().Method(index).Name)
	}
	slices.Sort(want)
	slices.Sort(got)
	if len(want) == 0 || !slices.Equal(want, got) {
		t.Errorf("与 Wails 的 Frontend 接口不一致\nWails: %v\n本包:  %v", want, got)
	}
}
