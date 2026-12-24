package config

// DefaultWebUIListen 只允许本机访问；要从别的机器访问，建议放在 HTTPS 反向代理后面。
const DefaultWebUIListen = "127.0.0.1:19880"

// WebUIConfig 是网页管理页的配置。登录后等于完全控制本程序，所以默认关闭，并且必须设置密码。
type WebUIConfig struct {
	Enabled bool   `yaml:"enabled" json:"enabled"`
	Listen  string `yaml:"listen,omitempty" json:"listen"`
	// PasswordHash 是密码摘要，由设置页或 BROWSERMUX_WEB_PASSWORD 生成，不保存明文。
	PasswordHash string `yaml:"password_hash,omitempty" json:"-"`
}
