package launchcode

import (
	"net/http"
	"testing"

	"ant-chrome/backend/internal/browser"
	"ant-chrome/backend/internal/config"
)

// 目录和别的实例重复是调用方可以改的问题，不能报成服务器内部错误。
func TestSharedUserDataDirIsConflict(t *testing.T) {
	manager := browser.NewManager(config.DefaultConfig(), t.TempDir())
	server := &LaunchServer{browserMgr: manager}
	input := browser.ProfileInput{ProfileName: "实例", UserDataDir: "same"}
	if _, _, status, errMsg := server.createProfile(input, ""); errMsg != "" {
		t.Fatalf("第一次创建失败: %d %s", status, errMsg)
	}
	if _, _, status, errMsg := server.createProfile(input, ""); status != http.StatusConflict || errMsg == "" {
		t.Fatalf("得到 %d %q，应为 409", status, errMsg)
	}
}
