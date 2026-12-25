package browser

import (
	"testing"

	"ant-chrome/backend/internal/config"
)

// 接口和 MCP 创建、修改实例时可以不写标签和启动参数。列表传到界面上不能是空值，否则实例编辑页会白屏。
func TestProfileListsAreNeverNil(t *testing.T) {
	manager := NewManager(config.DefaultConfig(), t.TempDir())
	profile, err := manager.Create(ProfileInput{ProfileName: "接口创建"})
	if err != nil {
		t.Fatal(err)
	}
	check := func(when string, profile *Profile) {
		t.Helper()
		if profile.Tags == nil || profile.LaunchArgs == nil || profile.Keywords == nil {
			t.Errorf("%s: 标签 %v，启动参数 %v，关键字 %v", when, profile.Tags, profile.LaunchArgs, profile.Keywords)
		}
	}
	check("创建后", profile)
	if profile, err = manager.Update(profile.ProfileId, ProfileInput{ProfileName: "改名", ProxyId: profile.ProxyId}); err != nil {
		t.Fatal(err)
	}
	check("修改后", profile)
}
