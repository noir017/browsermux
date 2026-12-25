package launchcode

import (
	"net/url"

	"ant-chrome/backend/internal/browser"
)

// ExplicitTargetPolicy 可选接口：有些实例只能在调用方写明时才控制。
type ExplicitTargetPolicy interface {
	ExplicitTargetOnly(profileId string) bool
}

// ExplicitTargetOnly 供 MCP 判断实例能不能成为省略 selector 时的目标。
func (s *LaunchServer) ExplicitTargetOnly(profileID string) bool {
	return s.explicitTargetOnly(profileID)
}

// explicitTargetOnly 表示该实例不能成为 "/" 的默认目标。
// 没写明实例的调用会落到默认目标上，用户平时使用的浏览器不能这样被误操作。
func (s *LaunchServer) explicitTargetOnly(profileID string) bool {
	policy, ok := s.starter.(ExplicitTargetPolicy)
	return ok && policy.ExplicitTargetOnly(profileID)
}

// profileCDPURL 返回指定实例自己的 CDP 入口 /cdp/<实例ID>，服务未就绪时返回空串。
//
// 调用方指定了实例时都返回它，不返回统一入口：统一入口跟着“最近激活的实例”走，
// 原生实例从不会成为活动实例，别人也可能在调用方连接之前激活另一个实例。
func (s *LaunchServer) profileCDPURL(profile *browser.Profile) string {
	base := s.CDPURL()
	if base == "" || profile == nil || profile.ProfileId == "" {
		return base
	}
	return base + cdpProfilePrefix + url.PathEscape(profile.ProfileId)
}
