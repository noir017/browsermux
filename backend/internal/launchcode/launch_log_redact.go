package launchcode

import "ant-chrome/backend/internal/logger"

// redactLaunchLog 去掉调用记录里的代理账号密码：/api/launch/logs 会把记录原样返回。
func redactLaunchLog(params LaunchRequestParams, errMsg string) (LaunchRequestParams, string) {
	params.ProxyConfig = logger.RedactProxyConfig(params.ProxyConfig)
	// 换成新切片，不能改到启动时用的参数。
	args := make([]string, len(params.LaunchArgs))
	for i, arg := range params.LaunchArgs {
		args[i] = logger.RedactText(arg)
	}
	if params.LaunchArgs != nil {
		params.LaunchArgs = args
	}
	return params, logger.RedactText(errMsg)
}
