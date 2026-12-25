package backend

import (
	"archive/zip"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"

	"ant-chrome/backend/internal/browser"
	"ant-chrome/backend/internal/config"
	"ant-chrome/mux/kernel"
)

func TestImportArchiveOfAnyKernel(t *testing.T) {
	if goruntime.GOOS != "linux" {
		t.Skip("程序名按 Linux 写")
	}
	root := t.TempDir()
	app := NewApp(root)
	app.config = config.DefaultConfig()
	app.browserMgr = browser.NewManager(app.config, root)
	pack := func(name, program string) string {
		t.Helper()
		path := filepath.Join(root, name+".zip")
		file, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		writer := zip.NewWriter(file)
		header := &zip.FileHeader{Name: "package/" + program}
		header.SetMode(0o755)
		if _, err := writer.CreateHeader(header); err != nil {
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		return path
	}
	core, err := app.importLocalBrowserCoreArchive(pack("daily", "brave"))
	if err != nil || core.CoreBackend != kernel.GenericChromium {
		t.Errorf("Brave 的压缩包应当能导入: %+v, %v", core, err)
	}
	if _, err := app.importLocalBrowserCoreArchive(pack("empty", "readme.txt")); err == nil || !strings.Contains(err.Error(), "brave") || !strings.Contains(err.Error(), "chrome") {
		t.Errorf("找不到程序时应当列出全部候选名: %v", err)
	}
}
