// Package frontend 提供构建好的前端文件，供没有桌面窗口的服务端版本使用。
package frontend

import "embed"

//go:embed all:dist
var Dist embed.FS
