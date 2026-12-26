package browser

import "strings"

// BuiltinExtensionID 认出内置插件的 ID，不是内置的返回空。
//
// 它们的 ID 不符合 Chrome 的格式（要 32 位），NormalizeExtensionID 会当成无效。
func BuiltinExtensionID(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	for _, spec := range builtinExtensionSpecs {
		if spec.ID == value {
			return value
		}
	}
	return ""
}
