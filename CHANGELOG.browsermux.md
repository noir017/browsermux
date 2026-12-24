# BrowserMux 更新日志

这里只记本项目自己的改动。随上游合并进来的改动见 [CHANGELOG.md](CHANGELOG.md)。

## 未发布

- 独立为 BrowserMux：更换名称、图标、更新源和关于页。程序名、数据目录、请求头和 MCP 工具名保持不变。
- 更新源：旧配置里指向上游的更新源会自动换成本项目，避免「检查更新」装回上游版本。
- 数据库：自己的迁移改用 10001 起的编号，不再和上游撞号；旧库首次启动时自动调整。
- 自动化：内核不支持静默启动时（如 Cloak 146），脚本冷启动自动改用普通方式启动。
- MCP 支持：新增 MCP（Model Context Protocol）服务，Claude Code、Claude Desktop、Cursor 等 AI 客户端可直接管理实例、执行自动化脚本和查看代理池；支持 HTTP 与 stdio 两种传输，复用本地 API 端口与鉴权设置。
- MCP 页面操作：基于 Playwright/CDP 的页面工具（导航、快照、点击、填表、截图、抽取、执行 JS、标签页管理、网络与控制台等）；按实例维护常驻会话，空闲 5 分钟自动回收。
- MCP 转发访问：新增 `mcp.allowed_hosts`，应用放在端口转发之后（容器 relay、`ssh -R`）时可放行对外地址；DNS rebinding 防护保持生效。
- 内核后端：内核管理新增后端类型，支持 fingerprint-chromium 与 Cloak。未标记的历史内核继续按 fingerprint-chromium 处理。
- 内核环境变量：内核可配置 `CLOAKBROWSER_` 前缀的环境变量，启动实例时按所选内核注入。
- CDP：新增按实例的入口 `/cdp/<实例名或ID>/`；开启 API 鉴权后，CDP 转发也校验 key。
