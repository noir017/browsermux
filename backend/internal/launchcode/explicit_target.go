package launchcode

// ExplicitTargetPolicy 可选接口：有些实例只能在调用方写明时才控制。
type ExplicitTargetPolicy interface {
	ExplicitTargetOnly(profileId string) bool
}

// explicitTargetOnly 表示该实例不能成为 "/" 的默认目标。
// 没写明实例的调用会落到默认目标上，用户平时使用的浏览器不能这样被误操作。
func (s *LaunchServer) explicitTargetOnly(profileID string) bool {
	policy, ok := s.starter.(ExplicitTargetPolicy)
	return ok && policy.ExplicitTargetOnly(profileID)
}
