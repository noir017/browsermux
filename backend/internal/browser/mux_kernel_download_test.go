package browser

import (
	"archive/zip"
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	"ant-chrome/mux/kernel"
)

func kernelArchive(t *testing.T, name string) []byte {
	t.Helper()
	var data bytes.Buffer
	writer := zip.NewWriter(&data)
	header := &zip.FileHeader{Name: "package/" + name}
	header.SetMode(0o755)
	file, err := writer.CreateHeader(header)
	if err == nil {
		_, err = file.Write([]byte("新程序"))
	}
	if err == nil {
		err = writer.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

// 重新下载时类型是已知的，不能按临时目录的名字去猜；猜不出时只认默认内核的程序名，Brave 等会校验失败。
func TestDownloadAcceptsEveryKernel(t *testing.T) {
	if goruntime.GOOS != "linux" {
		t.Skip("程序名按 Linux 写")
	}
	kernels := t.TempDir()
	if err := os.MkdirAll(filepath.Join(kernels, "thorium"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(kernels, "thorium", "kernel.json"), []byte(`{"id":"thorium","name":"Thorium","executable":{"linux":["thorium"]},"fingerprint":{"mode":"none"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if errs := kernel.Default().LoadDir(kernels); len(errs) > 0 {
		t.Fatal(errs)
	}
	t.Cleanup(func() { kernel.Default().LoadDir(filepath.Join(kernels, "none")) })

	manager, root := newKernelTestManager(t,
		Core{CoreId: "brave", CoreName: "平时用的", CorePath: "chrome/daily", CoreBackend: kernel.GenericChromium},
		Core{CoreId: "thorium", CoreName: "我的浏览器", CorePath: "chrome/mine", CoreBackend: "thorium"},
	)
	var archive []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "kernel.zip", time.Time{}, bytes.NewReader(archive))
	}))
	defer server.Close()
	var last DownloadProgress
	manager.EventEmitter = func(_ string, data ...interface{}) { last = data[0].(DownloadProgress) }
	content := func(path string) string {
		data, _ := os.ReadFile(filepath.Join(root, "chrome", filepath.FromSlash(path)))
		return string(data)
	}

	for id, path := range map[string]string{"brave": "daily/brave", "thorium": "mine/thorium"} {
		putExecutable(t, filepath.Join(root, "chrome", filepath.FromSlash(path)))
		archive = kernelArchive(t, filepath.Base(path))
		manager.RedownloadCore(context.Background(), id, server.URL+"/kernel.zip", "")
		if last.Phase != "done" || content(path) != "新程序" {
			t.Errorf("重新下载 %s：%+v，程序内容 %q", id, last, content(path))
		}
	}

	// 压缩包和已登记的类型对不上：不能换掉原来的内核，并说清要找哪些程序。
	archive = kernelArchive(t, "thorium")
	manager.RedownloadCore(context.Background(), "brave", server.URL+"/kernel.zip", "")
	if last.Phase != "error" || !strings.Contains(last.Message, "brave") || content("daily/brave") != "新程序" {
		t.Errorf("类型对不上时应当报错并保留旧内核: %+v", last)
	}

	// 新下载时还没有类型，所有内核的程序名都要试。
	for name, want := range map[string]string{"brave": kernel.GenericChromium, "thorium": "thorium"} {
		archive = kernelArchive(t, name)
		manager.DownloadAndExtractCore(context.Background(), "new-"+name+"-x", server.URL+"/kernel.zip", "")
		if last.Phase != "done" {
			t.Errorf("新下载 %s：%+v", name, last)
			continue
		}
		cores := manager.ListCores()
		for _, core := range cores {
			if core.CoreName == "new-"+name+"-x" && core.CoreBackend != want {
				t.Errorf("新下载的 %s 类型 = %s，应为 %s", name, core.CoreBackend, want)
			}
		}
	}
	archive = kernelArchive(t, "readme.txt")
	manager.DownloadAndExtractCore(context.Background(), "empty", server.URL+"/kernel.zip", "")
	if last.Phase != "error" || !strings.Contains(last.Message, "chrome") || !strings.Contains(last.Message, "brave") || !strings.Contains(last.Message, "thorium") {
		t.Errorf("找不到程序时应当列出全部候选名: %+v", last)
	}
}
