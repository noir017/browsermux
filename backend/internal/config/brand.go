package config

const (
	// DefaultAppName 是窗口标题等处显示的产品名。
	DefaultAppName = "BrowserMux"
	// DefaultUpdateRepo 是应用内更新检查的 GitHub 仓库。
	DefaultUpdateRepo = "noir017/browsermux"

	// 独立前的配置会把上游的名字和更新源写进 config.yaml；读到这两个旧默认值时换成新的，
	// 否则「检查更新」会把上游版本装回来。
	upstreamAppName    = "Ant Browser"
	upstreamUpdateRepo = "black-ant/Ant-Browser"
)
