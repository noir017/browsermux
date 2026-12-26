package backend

import (
	"fmt"
	"path/filepath"
	"strings"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// WebUploadDir 是网页上传的文件存放的目录，一天后自动清理。
func WebUploadDir(appRoot string) string { return ResolveRuntimePath(appRoot, "uploads") }

// muxScriptFile 返回重新导入脚本时要读的文件。
//
// 从网页导入的，记下的路径是服务器上的临时副本：内容不会变，一天后还会被清掉，所以让用户重新选一次。
func (a *App) muxScriptFile(path string) (string, error) {
	if inside, err := filepath.Rel(WebUploadDir(a.appRoot), path); err != nil || !filepath.IsLocal(inside) || a.ctx == nil {
		return path, nil
	}
	chosen, err := wailsruntime.OpenFileDialog(a.ctx, wailsruntime.OpenDialogOptions{
		Title: "重新选择脚本文件：" + filepath.Base(path),
		Filters: []wailsruntime.FileFilter{
			{DisplayName: "脚本文件", Pattern: "*.zip;*.json;*.js;*.cjs;*.mjs;*.ts;*.cts;*.mts"},
			{DisplayName: "所有文件 (*.*)", Pattern: "*.*"},
		},
	})
	if err != nil {
		return "", fmt.Errorf("打开文件对话框失败: %w", err)
	}
	if strings.TrimSpace(chosen) == "" {
		return "", fmt.Errorf("没有选择文件，脚本没有变")
	}
	return chosen, nil
}
